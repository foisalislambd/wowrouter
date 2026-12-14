package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"airoute/server/internal/routeplan"
	"airoute/server/internal/store"
)

// Multi-model combo strategies: fusion (parallel panel + synthesizer),
// pipeline (sequential chain with per-step templates and combo-refs), jev
// (System One chooser, then preference-ordered attempts), and judge (parallel
// candidates scored by a judge, best answer wins). Buffered sub-calls run
// through the same dispatchChat path as a normal call, so the circuit
// breaker, model lockout, quota notes, account touching, Activity logging,
// and token/cost accounting all apply per sub-call. The final step streams
// straight to the client when the client asked for streaming.

const (
	// defaultPanelTimeout caps a fusion/jev fan-out when the combo sets no
	// timeoutMs, so one hung model cannot stall the request forever.
	defaultPanelTimeout = 90 * time.Second
	// panelGrace is how long stragglers get once a quorum of answers is in.
	panelGrace = 8 * time.Second
	// panelQuorum is the number of answers that starts the grace window.
	panelQuorum = 2
)

// capturedResult is one buffered sub-call outcome.
type capturedResult struct {
	Route            store.Route
	Status           int
	Text             string
	Payload          []byte
	PromptTokens     int
	CompletionTokens int
	Err              string
}

func (c capturedResult) ok() bool {
	return c.Err == "" && c.Status >= 200 && c.Status < 400 && strings.TrimSpace(c.Text) != ""
}

// subcallNoteKey carries the Activity route note for one sub-call, e.g.
// "fusion panel 2/3 → openai/gpt-4o (parent fallback/team)".
type subcallNoteKey struct{}

func withSubcallNote(ctx context.Context, note string) context.Context {
	return context.WithValue(ctx, subcallNoteKey{}, note)
}

func subcallNote(ctx context.Context) string {
	note, _ := ctx.Value(subcallNoteKey{}).(string)
	return note
}

// runCapturedRoute runs one route with a non-streaming body and captures the
// result instead of writing it to the client. It is the shared helper the
// multi-model strategies use for every buffered step; the underlying
// dispatchChat call logs the sub-call in Activity (with the note from ctx),
// notes quota, touches the account, and feeds the circuit breaker exactly
// like a direct call. Budget is re-checked before the call because earlier
// sub-calls of the same parent request already added spend.
func (s *Server) runCapturedRoute(ctx context.Context, r *http.Request, source, keyID string, route store.Route, body []byte, started time.Time) capturedResult {
	result := capturedResult{Route: route, Status: http.StatusBadGateway}
	route.APIKey = providerCredential(route.Model.ProviderSlug, route.APIKey)
	result.Route = route
	note := subcallNote(ctx)
	logSkip := func(status int, message string) capturedResult {
		result.Status = status
		result.Err = message
		_ = s.addRouteLog(r.WithContext(ctx), store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
			StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()),
			ErrorMessage: message, RouteNote: note,
		})
		return result
	}
	if !routeReady(route) {
		return logSkip(http.StatusNotFound, routeBlockedMessage(route.Model.ID, route))
	}
	if strings.TrimSpace(route.BaseURL) == "" || !comboChat(route) {
		return logSkip(http.StatusBadRequest, route.Model.ID+" cannot be used in a combo. Combo steps are chat models.")
	}
	if open, reason := s.gates().Open(route.Model.ProviderSlug, route.Model.ID, time.Now()); open {
		return logSkip(http.StatusServiceUnavailable, reason)
	}
	if err := s.Store.RejectIfOverBudget(keyID); err != nil {
		return logSkip(http.StatusTooManyRequests, err.Error())
	}
	if err := s.Store.RejectIfTeamBudget(keyID); err != nil {
		return logSkip(http.StatusTooManyRequests, err.Error())
	}
	// Clone (deep-copies Header/URL) so parallel panel members never
	// share mutable request state with each other or the parent.
	sub := r.Clone(ctx)
	rec := newCapture()
	done := s.dispatchChat(rec, sub, source, keyID, route, forceStream(body, false), started, true)
	if rec.overflow {
		result.Status = http.StatusBadGateway
		result.Err = "upstream response too large to buffer"
		return result
	}
	result.Payload = rec.buf.Bytes()
	result.Status = rec.Code
	if result.Status == 0 {
		result.Status = http.StatusOK
	}
	if !done || result.Status >= 400 {
		if result.Status < 400 {
			result.Status = http.StatusBadGateway
		}
		result.Err = upstreamErrorMessage(result.Payload)
		if result.Err == "" {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				result.Err = "timed out"
			} else if ctx.Err() != nil {
				result.Err = "dropped after the panel quorum was reached"
			} else {
				result.Err = "the provider returned an error"
			}
		}
		return result
	}
	result.Text = extractCapturedText(result.Payload)
	result.PromptTokens, result.CompletionTokens = capturedUsage(result.Payload)
	if strings.TrimSpace(result.Text) == "" {
		result.Err = "returned empty content"
	}
	return result
}

// extractCapturedText pulls assistant text out of a captured completion in
// whichever shape the route produced: OpenAI chat JSON, Anthropic/Gemini
// native JSON, Responses JSON, or an SSE chunk stream (playground source).
func extractCapturedText(payload []byte) string {
	trimmed := strings.TrimSpace(string(payload))
	if strings.HasPrefix(trimmed, "data:") {
		var b strings.Builder
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
			if line == "" || line == "[DONE]" {
				continue
			}
			b.WriteString(extractCapturedText([]byte(line)))
		}
		return b.String()
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Delta struct {
				Content json.RawMessage `json:"content"`
			} `json:"delta"`
			Text string `json:"text"`
		} `json:"choices"`
		Content    json.RawMessage `json:"content"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if json.Unmarshal(payload, &parsed) != nil {
		return ""
	}
	if len(parsed.Choices) > 0 {
		if text := contentText(parsed.Choices[0].Message.Content); strings.TrimSpace(text) != "" {
			return text
		}
		if text := contentText(parsed.Choices[0].Delta.Content); strings.TrimSpace(text) != "" {
			return text
		}
		if strings.TrimSpace(parsed.Choices[0].Text) != "" {
			return parsed.Choices[0].Text
		}
	}
	if text := contentText(parsed.Content); strings.TrimSpace(text) != "" {
		return text
	}
	if len(parsed.Candidates) > 0 {
		var b strings.Builder
		for _, part := range parsed.Candidates[0].Content.Parts {
			b.WriteString(part.Text)
		}
		if strings.TrimSpace(b.String()) != "" {
			return b.String()
		}
	}
	var b strings.Builder
	for _, item := range parsed.Output {
		for _, part := range item.Content {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

// contentText reads a message content value that is either a plain string or
// an array of {type:"text", text:"..."} parts.
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(part.Text)
	}
	return b.String()
}

func capturedUsage(payload []byte) (prompt, completion int) {
	var parsed struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
		} `json:"usage"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if json.Unmarshal(payload, &parsed) != nil {
		return 0, 0
	}
	prompt = parsed.Usage.PromptTokens + parsed.Usage.InputTokens + parsed.UsageMetadata.PromptTokenCount
	completion = parsed.Usage.CompletionTokens + parsed.Usage.OutputTokens + parsed.UsageMetadata.CandidatesTokenCount
	return prompt, completion
}

// proxyMultiModel runs a fusion, pipeline, or jev combo.
func (s *Server) proxyMultiModel(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, body []byte, started time.Time) {
	if plan.Strategy == routeplan.StrategyPipeline {
		s.runPipeline(w, r, source, keyID, plan, body, started)
		return
	}
	routes, err := s.firstAccountRoutes(plan.Routes)
	if err != nil {
		s.failChat(w, source, keyID, plan.Asked, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	if len(routes) == 0 {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadGateway, "server_error", "upstream_error", "Every model in this combo failed.", started)
		return
	}
	plan.Routes = routes
	if plan.Synthesizer != nil {
		if aux, err := s.firstAccountRoutes([]store.Route{*plan.Synthesizer}); err == nil && len(aux) == 1 {
			plan.Synthesizer = &aux[0]
		}
	}
	if plan.Judge != nil {
		if aux, err := s.firstAccountRoutes([]store.Route{*plan.Judge}); err == nil && len(aux) == 1 {
			plan.Judge = &aux[0]
		}
	}
	switch plan.Strategy {
	case routeplan.StrategyFusion:
		s.runFusion(w, r, source, keyID, plan, body, started)
	case routeplan.StrategyPipeline:
		s.runPipeline(w, r, source, keyID, plan, body, started)
	case routeplan.StrategyJev:
		s.runJev(w, r, source, keyID, plan, body, started)
	case routeplan.StrategyJudge:
		s.runJudge(w, r, source, keyID, plan, body, started)
	default:
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "unknown_strategy", "Unknown combo strategy "+plan.Strategy+".", started)
	}
}

// firstAccountRoutes expands accounts but keeps one route per combo model
// (the account the provider strategy ranks first), so a panel member with
// three accounts still runs once per request.
func (s *Server) firstAccountRoutes(routes []store.Route) ([]store.Route, error) {
	out := make([]store.Route, 0, len(routes))
	for _, route := range routes {
		parts, err := s.Store.ExpandAccounts(route)
		if err != nil {
			return nil, err
		}
		if len(parts) > 0 {
			out = append(out, parts[0])
		}
	}
	return out, nil
}

// dispatchFinal sends the final step straight to the client, keeping the
// client's stream flag and tools. The route note names the step in Activity.
func (s *Server) dispatchFinal(w http.ResponseWriter, r *http.Request, source, keyID string, route store.Route, body []byte, started time.Time, note string) {
	route.APIKey = providerCredential(route.Model.ProviderSlug, route.APIKey)
	if !routeReady(route) {
		s.failChat(w, source, keyID, route.Model.ID, http.StatusNotFound, "invalid_request_error", "model_not_found", routeBlockedMessage(route.Model.ID, route), started)
		return
	}
	if strings.TrimSpace(route.BaseURL) == "" || !comboChat(route) {
		s.failChat(w, source, keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "invalid_body", route.Model.ID+" cannot be used in a combo. Combo steps are chat models.", started)
		return
	}
	if err := s.Store.RejectIfOverBudget(keyID); err != nil {
		s.failChat(w, source, keyID, route.Model.ID, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error(), started)
		return
	}
	if err := s.Store.RejectIfTeamBudget(keyID); err != nil {
		s.failChat(w, source, keyID, route.Model.ID, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", err.Error(), started)
		return
	}
	sub := r.WithContext(withSubcallNote(r.Context(), note))
	s.dispatchChat(w, sub, source, keyID, route, body, started, false)
}

// emitCaptured writes a buffered result to the client: SSE chunks for a
// streaming (or playground) client, normal OpenAI JSON otherwise. extra is
// merged into the JSON object as top-level metadata when present.
func emitCaptured(w http.ResponseWriter, r *http.Request, source string, result capturedResult, body []byte, extra map[string]any) {
	if streamAsked(body) || source == "playground" {
		writeChatChunk(w, result.Route.Model.ID, result.Text, nil)
		return
	}
	var object map[string]any
	if json.Unmarshal(result.Payload, &object) == nil && object["choices"] != nil {
		for key, value := range extra {
			object[key] = value
		}
		writeJSON(w, http.StatusOK, object)
		return
	}
	completion := openAICompletion(result.Route.Model.ID, result.Text, result.PromptTokens, result.CompletionTokens)
	for key, value := range extra {
		completion[key] = value
	}
	writeJSON(w, http.StatusOK, completion)
}

// collectParallel runs one buffered call per route with a max-parallel cap
// and a hard timeout. Once panelQuorum answers are in, stragglers get a
// short grace window and are then dropped (their context is cancelled), so
// the slowest model does not dominate wall time.
func (s *Server) collectParallel(r *http.Request, source, keyID string, plan store.Plan, routes []store.Route, body []byte, started time.Time, label string) []capturedResult {
	timeout := defaultPanelTimeout
	if plan.Config.TimeoutMS > 0 {
		timeout = time.Duration(plan.Config.TimeoutMS) * time.Millisecond
	}
	maxParallel := plan.Config.MaxParallel
	if maxParallel <= 0 || maxParallel > len(routes) {
		maxParallel = len(routes)
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	type outcome struct {
		index  int
		result capturedResult
	}
	results := make([]capturedResult, len(routes))
	for i, route := range routes {
		results[i] = capturedResult{Route: route, Status: http.StatusGatewayTimeout, Err: "timed out"}
	}
	done := make(chan outcome, len(routes))
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	for i, route := range routes {
		wg.Add(1)
		go func(index int, route store.Route) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				done <- outcome{index, capturedResult{Route: route, Status: http.StatusGatewayTimeout, Err: "timed out"}}
				return
			}
			note := fmt.Sprintf("%s %s %d/%d → %s (parent %s)", plan.Strategy, label, index+1, len(routes), route.Model.ID, plan.Asked)
			done <- outcome{index, s.runCapturedRoute(withSubcallNote(ctx, note), r, source, keyID, route, body, started)}
		}(i, route)
	}
	quorum := panelQuorum
	if quorum > len(routes) {
		quorum = len(routes)
	}
	successes, settled := 0, 0
	var grace <-chan time.Time
	hard := time.NewTimer(timeout)
	defer hard.Stop()
collect:
	for settled < len(routes) {
		select {
		case item := <-done:
			results[item.index] = item.result
			settled++
			if item.result.ok() {
				successes++
				if successes >= quorum && settled < len(routes) && grace == nil {
					grace = time.After(panelGrace)
				}
			}
		case <-grace:
			break collect
		case <-hard.C:
			break collect
		case <-r.Context().Done():
			break collect
		}
	}
	cancel()
	// Let cancelled stragglers finish logging before returning; their
	// contexts are dead so this is bounded by the upstream client.
	wg.Wait()
	for {
		select {
		case item := <-done:
			if results[item.index].Err == "timed out" && item.result.Err != "" {
				results[item.index] = item.result
			}
		default:
			return results
		}
	}
}

func failuresDetail(results []capturedResult) string {
	parts := make([]string, 0, len(results))
	for _, result := range results {
		if !result.ok() {
			reason := result.Err
			if reason == "" {
				reason = "failed"
			}
			parts = append(parts, result.Route.Model.ID+"="+reason)
		}
	}
	return strings.Join(parts, ", ")
}

// --- fusion ---

func (s *Server) runFusion(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, body []byte, started time.Time) {
	routes := plan.Routes
	if len(routes) > store.MaxPanelModels {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "panel_too_large",
			fmt.Sprintf("Fusion panel too large (%d models, max %d) — reduce the combo's models.", len(routes), store.MaxPanelModels), started)
		return
	}
	synthesizer := plan.Synthesizer
	// Tool-bearing requests skip synthesis: panel members have no tool
	// access and the synthesis prompt steers the synthesizer away from
	// emitting a tool call, so route straight to one model with tools intact.
	if toolBearing(body) {
		route := routes[0]
		if synthesizer != nil {
			route = *synthesizer
		}
		s.dispatchFinal(w, r, source, keyID, route, body, started,
			fmt.Sprintf("fusion tool request → %s (parent %s)", route.Model.ID, plan.Asked))
		return
	}
	if len(routes) == 1 && synthesizer == nil {
		s.dispatchFinal(w, r, source, keyID, routes[0], body, started,
			fmt.Sprintf("fusion single model → %s (parent %s)", routes[0].Model.ID, plan.Asked))
		return
	}
	panelBody := stripTools(body)
	results := s.collectParallel(r, source, keyID, plan, routes, panelBody, started, "panel")
	var answers []capturedResult
	for _, result := range results {
		if result.ok() {
			answers = append(answers, result)
		}
	}
	w.Header().Set("X-WowRouter-Fusion-Panel", strconv.Itoa(len(answers))+"/"+strconv.Itoa(len(routes)))
	if len(answers) == 0 {
		detail := failuresDetail(results)
		message := "All fusion panel models failed"
		if detail != "" {
			message += ": " + detail
		}
		s.failChat(w, source, keyID, plan.Asked, http.StatusServiceUnavailable, "server_error", "upstream_error", message, started)
		return
	}
	if len(answers) == 1 && synthesizer == nil {
		// Nothing to fuse and no configured synthesizer to polish it.
		stampDecision(w, r, answers[0].Route, answers[0].PromptTokens, answers[0].CompletionTokens)
		emitCaptured(w, r, source, answers[0], body, nil)
		return
	}
	route := answers[0].Route
	if synthesizer != nil {
		route = *synthesizer
	}
	judgeBody := appendUserTurn(body, fusionPrompt(answers))
	s.dispatchFinal(w, r, source, keyID, route, judgeBody, started,
		fmt.Sprintf("fusion synthesizer → %s (parent %s)", route.Model.ID, plan.Asked))
}

// fusionPrompt builds the synthesizer directive. Sources are anonymized so
// the synthesizer weighs substance, not model brand.
func fusionPrompt(answers []capturedResult) string {
	var panel strings.Builder
	for i, answer := range answers {
		if i > 0 {
			panel.WriteString("\n\n")
		}
		fmt.Fprintf(&panel, "[Source %d]\n%s", i+1, answer.Text)
	}
	return fmt.Sprintf(`You are synthesizing one final answer from %d expert responses to the user's most recent request. The responses are below, anonymized by source.

Do not mention that multiple models were used and do not refer to the sources. Address the user directly with one authoritative answer.

Before writing, weigh where the sources agree, where they contradict each other (resolve disagreements with your own judgment), what only one source covered, and what every source missed. The panel is evidence, not a ceiling: if the consensus is wrong or incomplete, say what is correct instead, and add anything important the sources missed. Do not assert facts you are not confident about.

=== PANEL RESPONSES ===
%s
=== END PANEL RESPONSES ===

Now write the final answer to the user's original request.`, len(answers), panel.String())
}

// --- pipeline ---

func (s *Server) runPipeline(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, body []byte, started time.Time) {
	ctx, err := pushCombo(r.Context(), plan.Asked)
	if err != nil {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "combo_cycle", err.Error(), started)
		return
	}
	r = r.WithContext(ctx)
	hops := plan.Pipeline
	if len(hops) == 0 {
		for i, route := range plan.Routes {
			template := ""
			if i < len(plan.Config.StepTemplates) {
				template = plan.Config.StepTemplates[i]
			}
			hops = append(hops, store.PipelineHop{Route: route, Template: template, Model: true})
		}
	}
	if len(hops) == 0 {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "invalid_body", "Pipeline combo has no steps.", started)
		return
	}
	input := lastUserText(body)
	previous := ""
	for i, hop := range hops {
		stepBody := pipelineStepBody(body, hop.Template, input, previous, i == 0)
		label := hop.ComboRef
		if hop.Model {
			label = hop.Route.Model.ID
		}
		note := fmt.Sprintf("pipeline step %d/%d → %s (parent %s)", i+1, len(hops), label, plan.Asked)
		final := i == len(hops)-1
		if final {
			s.runPipelineHop(w, r, source, keyID, plan, hop, stepBody, started, note, true)
			return
		}
		text, status, ok := s.runPipelineHop(w, r, source, keyID, plan, hop, stripTools(stepBody), started, note, false)
		if !ok {
			if status < 400 || status > 599 {
				status = http.StatusBadGateway
			}
			s.failChat(w, source, keyID, plan.Asked, status, "server_error", "upstream_error",
				fmt.Sprintf("Pipeline step %d (%s) failed", i+1, label), started)
			return
		}
		previous = text
	}
}

func pipelineRetryDelay(plan store.Plan) time.Duration {
	if plan.Config.RetryDelayMS > 0 {
		return time.Duration(plan.Config.RetryDelayMS) * time.Millisecond
	}
	return time.Second
}

func transientPipelineStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// runPipelineHop runs one step. final writes to w and returns ok=true after
// dispatch. Intermediate steps return captured text and retry 429/502/503/504.
func (s *Server) runPipelineHop(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, hop store.PipelineHop, body []byte, started time.Time, note string, final bool) (text string, status int, ok bool) {
	attempts := 1
	if !final && plan.Config.MaxRetries > 0 {
		attempts += plan.Config.MaxRetries
	}
	var last capturedResult
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(pipelineRetryDelay(plan))
			select {
			case <-r.Context().Done():
				timer.Stop()
				return "", http.StatusGatewayTimeout, false
			case <-timer.C:
			}
		}
		if hop.ComboRef != "" {
			if final {
				s.execComboRef(w, r, source, keyID, hop.ComboRef, body, started, note, true)
				return "", http.StatusOK, true
			}
			last = s.execComboRef(w, r, source, keyID, hop.ComboRef, body, started, note, false)
		} else if final {
			routes, err := s.firstAccountRoutes([]store.Route{hop.Route})
			route := hop.Route
			if err == nil && len(routes) == 1 {
				route = routes[0]
			}
			s.dispatchFinal(w, r, source, keyID, route, body, started, note)
			return "", http.StatusOK, true
		} else {
			ctx := withSubcallNote(r.Context(), note)
			cancel := context.CancelFunc(func() {})
			if plan.Config.TimeoutMS > 0 {
				ctx, cancel = context.WithTimeout(ctx, time.Duration(plan.Config.TimeoutMS)*time.Millisecond)
			}
			routes, err := s.firstAccountRoutes([]store.Route{hop.Route})
			route := hop.Route
			if err == nil && len(routes) == 1 {
				route = routes[0]
			}
			last = s.runCapturedRoute(ctx, r, source, keyID, route, body, started)
			cancel()
		}
		if last.ok() || final || !transientPipelineStatus(last.Status) {
			break
		}
	}
	if !last.ok() {
		return "", last.Status, false
	}
	return last.Text, last.Status, true
}

type comboStackKey struct{}

func pushCombo(ctx context.Context, id string) (context.Context, error) {
	stack, _ := ctx.Value(comboStackKey{}).([]string)
	if len(stack) >= 4 {
		return ctx, fmt.Errorf("combo nesting is deeper than 4")
	}
	for _, item := range stack {
		if item == id {
			return ctx, fmt.Errorf("combo cycle through %s", id)
		}
	}
	next := append(append([]string{}, stack...), id)
	return context.WithValue(ctx, comboStackKey{}, next), nil
}

// execComboRef runs one nested combo as a pipeline step. final streams to w.
// Otherwise the assistant text is captured.
func (s *Server) execComboRef(w http.ResponseWriter, r *http.Request, source, keyID, ref string, body []byte, started time.Time, note string, final bool) capturedResult {
	child, err := s.Store.ResolvePlan(ref)
	if err != nil {
		return capturedResult{Status: http.StatusBadRequest, Err: err.Error()}
	}
	// Nested combo: the parent ask was already allow-list checked, but
	// the child's routes/synthesizer/judge must still respect the key's
	// provider allow-list (filterPlanForKey with the child ref as asked
	// would wrongly demand the ref itself be in the model allow-list).
	if keyID != "" {
		if policy, perr := s.Store.KeyPolicyFor(keyID); perr == nil {
			kept := child.Routes[:0]
			for _, route := range child.Routes {
				if policy.ProviderAllowed(route.Model.ProviderSlug) {
					kept = append(kept, route)
				}
			}
			child.Routes = kept
			for _, hop := range child.Pipeline {
				if hop.Model && !policy.ProviderAllowed(hop.Route.Model.ProviderSlug) {
					return capturedResult{Status: http.StatusForbidden, Err: store.ErrKeyProviderNotAllowed.Error()}
				}
			}
			for _, aux := range []*store.Route{child.Synthesizer, child.Judge} {
				if aux != nil && (!policy.ProviderAllowed(aux.Model.ProviderSlug) || !policy.ModelAllowed(aux.Model.ID)) {
					return capturedResult{Status: http.StatusForbidden, Err: store.ErrKeyProviderNotAllowed.Error()}
				}
			}
			if len(child.Routes) == 0 && len(child.Pipeline) == 0 {
				return capturedResult{Status: http.StatusForbidden, Err: store.ErrKeyProviderNotAllowed.Error()}
			}
		} else {
			return capturedResult{Status: http.StatusInternalServerError, Err: perr.Error()}
		}
	}
	ctx := withSubcallNote(r.Context(), note+" combo-ref "+ref)
	childReq := r.WithContext(ctx)
	if final {
		if routeplan.IsMultiModel(child.Strategy) {
			s.proxyMultiModel(w, childReq, source, keyID, child, body, started)
			return capturedResult{Status: http.StatusOK, Text: "streamed"}
		}
		routes, err := s.expandRoutes(child.Routes)
		if err != nil || len(routes) == 0 {
			s.failChat(w, source, keyID, ref, http.StatusBadGateway, "server_error", "upstream_error", "combo-ref "+ref+" has no models", started)
			return capturedResult{Status: http.StatusBadGateway, Err: "empty combo-ref"}
		}
		if len(routes) == 1 {
			s.dispatchFinal(w, childReq, source, keyID, routes[0], body, started, note)
			return capturedResult{Status: http.StatusOK, Text: "streamed"}
		}
		s.tryChatRoutes(w, childReq, source, keyID, routes, body, started)
		return capturedResult{Status: http.StatusOK, Text: "streamed"}
	}
	rec := newCapture()
	if routeplan.IsMultiModel(child.Strategy) {
		s.proxyMultiModel(rec, childReq, source, keyID, child, body, started)
	} else {
		routes, err := s.expandRoutes(child.Routes)
		if err != nil || len(routes) == 0 {
			return capturedResult{Status: http.StatusBadGateway, Err: "combo-ref " + ref + " has no models"}
		}
		if len(routes) == 1 {
			return s.runCapturedRoute(ctx, r, source, keyID, routes[0], body, started)
		}
		s.tryChatRoutes(rec, childReq, source, keyID, routes, body, started)
	}
	result := capturedResult{Status: rec.Code, Payload: rec.buf.Bytes()}
	if result.Status == 0 {
		result.Status = http.StatusOK
	}
	result.Text = extractCapturedText(result.Payload)
	if result.Status >= 400 || strings.TrimSpace(result.Text) == "" {
		if result.Status < 400 {
			result.Status = http.StatusBadGateway
		}
		result.Err = upstreamErrorMessage(result.Payload)
		if result.Err == "" {
			result.Err = "combo-ref returned no text"
		}
	}
	return result
}

// pipelineStepBody builds one step's request. Step 1 keeps the client's
// conversation; later steps are transforms of the previous output. A
// template with {{input}}/{{previous}} placeholders is rendered and used
// as the system instruction on step 1, or as the whole user turn on later
// steps. A template without placeholders is a system instruction, with the
// previous output as the user turn on later steps.
func pipelineStepBody(body []byte, template, input, previous string, first bool) []byte {
	template = strings.TrimSpace(template)
	rendered := renderTemplate(template, input, previous)
	hasPlaceholders := strings.Contains(template, "{{input}}") || strings.Contains(template, "{{previous}}")
	if first {
		if rendered == "" {
			return body
		}
		return prependSystem(body, rendered)
	}
	if hasPlaceholders {
		return replaceMessages(body, []map[string]any{{"role": "user", "content": rendered}})
	}
	messages := []map[string]any{}
	if rendered != "" {
		messages = append(messages, map[string]any{"role": "system", "content": rendered})
	}
	messages = append(messages, map[string]any{"role": "user", "content": previous})
	return replaceMessages(body, messages)
}

func renderTemplate(template, input, previous string) string {
	out := strings.ReplaceAll(template, "{{input}}", input)
	out = strings.ReplaceAll(out, "{{previous}}", previous)
	return out
}

// --- jev ---

type jevScore struct {
	Model string  `json:"model"`
	Score float64 `json:"score"`
}

func (s *Server) runJudge(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, body []byte, started time.Time) {
	routes := plan.Routes
	if len(routes) > store.MaxPanelModels {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "panel_too_large",
			fmt.Sprintf("Judge candidate list too large (%d models, max %d) — reduce the combo's models.", len(routes), store.MaxPanelModels), started)
		return
	}
	if toolBearing(body) {
		route := routes[0]
		if plan.Judge != nil {
			route = *plan.Judge
		}
		s.dispatchFinal(w, r, source, keyID, route, body, started,
			fmt.Sprintf("judge tool request → %s (parent %s)", route.Model.ID, plan.Asked))
		return
	}
	results := s.collectParallel(r, source, keyID, plan, routes, stripTools(body), started, "candidate")
	var candidates []capturedResult
	for _, result := range results {
		if result.ok() {
			candidates = append(candidates, result)
		}
	}
	if len(candidates) == 0 {
		detail := failuresDetail(results)
		message := "All judge candidate models failed"
		if detail != "" {
			message += ": " + detail
		}
		s.failChat(w, source, keyID, plan.Asked, http.StatusServiceUnavailable, "server_error", "upstream_error", message, started)
		return
	}
	if len(candidates) == 1 {
		stampDecision(w, r, candidates[0].Route, candidates[0].PromptTokens, candidates[0].CompletionTokens)
		emitCaptured(w, r, source, candidates[0], body, nil)
		return
	}
	judgeRoute := candidates[0].Route
	if plan.Judge != nil {
		judgeRoute = *plan.Judge
	}
	judgeBody := replaceMessages(body, []map[string]any{
		{"role": "user", "content": jevJudgePrompt(lastUserText(body), candidates)},
	})
	ctx := withSubcallNote(r.Context(), fmt.Sprintf("judge → %s (parent %s)", judgeRoute.Model.ID, plan.Asked))
	cancel := context.CancelFunc(func() {})
	if plan.Config.TimeoutMS > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(plan.Config.TimeoutMS)*time.Millisecond)
	}
	judged := s.runCapturedRoute(ctx, r, source, keyID, judgeRoute, stripTools(judgeBody), started)
	cancel()

	best := 0
	scores := []jevScore{}
	fallback := ""
	if !judged.ok() {
		fallback = "judge_failed"
	} else if parsed, ok := parseJevScores(judged.Text, len(candidates)); ok {
		for i, candidate := range candidates {
			scores = append(scores, jevScore{Model: candidate.Route.Model.ID, Score: parsed[i]})
			if parsed[i] > parsed[best] {
				best = i
			}
		}
	} else {
		fallback = "judge_unparseable"
	}
	if fallback != "" {
		// Fall open to the user's preference order: first candidate wins.
		w.Header().Set("X-WowRouter-Jev-Fallback", fallback)
		scores = []jevScore{}
	}
	if raw, err := json.Marshal(scores); err == nil {
		w.Header().Set("X-WowRouter-Jev-Scores", string(raw))
	}
	winner := candidates[best]
	stampDecision(w, r, winner.Route, winner.PromptTokens, winner.CompletionTokens)
	emitCaptured(w, r, source, winner, body, map[string]any{
		"wowrouter": map[string]any{"strategy": "judge", "scores": scores},
	})
}

func jevJudgePrompt(request string, candidates []capturedResult) string {
	var panel strings.Builder
	for i, candidate := range candidates {
		if i > 0 {
			panel.WriteString("\n\n")
		}
		fmt.Fprintf(&panel, "[Candidate %d]\n%s", i+1, candidate.Text)
	}
	return fmt.Sprintf(`You are judging %d candidate answers to a user request. Score each candidate from 0 to 10 for correctness, completeness, and clarity. Judge the substance only; the candidates are anonymized.

User request:
%s

=== CANDIDATES ===
%s
=== END CANDIDATES ===

Reply with ONLY a JSON object in exactly this shape, no other text:
{"scores":[{"candidate":1,"score":8.5},{"candidate":2,"score":6}]}`, len(candidates), request, panel.String())
}

// parseJevScores extracts per-candidate scores from the judge's reply. It
// accepts the documented {"scores":[...]} shape (possibly wrapped in prose
// or code fences) and requires a score for every candidate.
func parseJevScores(text string, count int) ([]float64, bool) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, false
	}
	var parsed struct {
		Scores []struct {
			Candidate int     `json:"candidate"`
			Score     float64 `json:"score"`
		} `json:"scores"`
	}
	if json.Unmarshal([]byte(text[start:end+1]), &parsed) != nil {
		return nil, false
	}
	scores := make([]float64, count)
	seen := make([]bool, count)
	for _, entry := range parsed.Scores {
		index := entry.Candidate - 1
		if index < 0 || index >= count {
			return nil, false
		}
		score := entry.Score
		if score < 0 {
			score = 0
		}
		if score > 10 {
			score = 10
		}
		scores[index] = score
		seen[index] = true
	}
	for _, ok := range seen {
		if !ok {
			return nil, false
		}
	}
	return scores, true
}

// --- request body helpers ---

func toolBearing(body []byte) bool {
	var parsed struct {
		Tools      []json.RawMessage `json:"tools"`
		ToolChoice json.RawMessage   `json:"tool_choice"`
	}
	if json.Unmarshal(body, &parsed) != nil || len(parsed.Tools) == 0 {
		return false
	}
	return strings.TrimSpace(string(parsed.ToolChoice)) != `"none"`
}

// stripTools removes tools/tool_choice so a buffered step returns prose.
func stripTools(body []byte) []byte {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		return body
	}
	delete(parsed, "tools")
	delete(parsed, "tool_choice")
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

func appendUserTurn(body []byte, text string) []byte {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		parsed = map[string]any{}
	}
	messages, _ := parsed["messages"].([]any)
	parsed["messages"] = append(messages, map[string]any{"role": "user", "content": text})
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

func prependSystem(body []byte, text string) []byte {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		parsed = map[string]any{}
	}
	messages, _ := parsed["messages"].([]any)
	parsed["messages"] = append([]any{map[string]any{"role": "system", "content": text}}, messages...)
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

func replaceMessages(body []byte, messages []map[string]any) []byte {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		parsed = map[string]any{}
	}
	parsed["messages"] = messages
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

// lastUserText returns the text of the last user message, which pipeline
// templates see as {{input}} and the jev judge sees as the request.
func lastUserText(body []byte) string {
	var parsed struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	for i := len(parsed.Messages) - 1; i >= 0; i-- {
		if parsed.Messages[i].Role == "user" {
			if text := contentText(parsed.Messages[i].Content); strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}
