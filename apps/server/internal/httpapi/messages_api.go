package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"airoute/server/internal/catalog"
	"airoute/server/internal/guardrails"
	"airoute/server/internal/oauthflow"
	"airoute/server/internal/provider/adapt"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/routeplan"
	"airoute/server/internal/store"
	"airoute/server/internal/wire"
)

func (s *Server) gatewayMessages(w http.ResponseWriter, r *http.Request) {
	s.gatewayTranslated(w, r, "anthropic")
}

func (s *Server) countTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeScope(w, r, "chat"); !ok {
		return
	}
	body, err := readBody(r, 2<<20)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	n := utf8.RuneCount(body) / 4
	if n < 1 {
		n = 1
	}
	writeJSON(w, http.StatusOK, map[string]int{"input_tokens": n})
}

func (s *Server) gatewayResponses(w http.ResponseWriter, r *http.Request) {
	s.gatewayResponsesStored(w, r)
}

func (s *Server) gatewayTranslated(w http.ResponseWriter, r *http.Request, format string) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	started := time.Now()
	raw, err := readBody(r, 20<<20)
	if err != nil {
		s.failChat(w, "gateway", keyID, "", http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return
	}
	var chatBody []byte
	var model string
	var stream bool
	if format == "anthropic" {
		chatBody, model, stream, err = wire.AnthropicToOpenAI(raw)
	} else {
		chatBody, model, stream, err = wire.ResponsesToOpenAI(raw)
	}
	if err != nil || strings.TrimSpace(model) == "" {
		s.failChat(w, "gateway", keyID, model, http.StatusBadRequest, "invalid_request_error", "model_required", "The model field is required.", started)
		return
	}
	// Idempotency on the raw client body (Anthropic/Responses shape),
	// then the admission lane; a replay consumes neither. The stored
	// replay payload is the translated response in this wire format,
	// scoped by endpoint path in the idempotency key.
	releaseIdempotency, handled := s.beginIdempotency(w, r, "gateway", keyID, model, raw, started)
	if handled {
		return
	}
	defer releaseIdempotency()
	releaseAdmission, admissionOK := s.acquireAdmissionOrFail(w, r, "gateway", keyID, model, started)
	if !admissionOK {
		return
	}
	defer releaseAdmission()
	// Rank facts from the converted chat body; the session fallback
	// also honours a "user" field on the raw body.
	opts := rankOptionsFor(r, chatBody)
	if opts.SessionID == "" {
		opts.SessionID = RoutingSessionID(r, bodyUserField(raw))
	}
	plan, err := s.resolveAskedFor(model, opts)
	if errors.Is(err, store.ErrNotFound) {
		s.failChat(w, "gateway", keyID, model, http.StatusNotFound, "invalid_request_error", "model_not_found", "The model `"+model+"` does not exist.", started)
		return
	}
	if errors.Is(err, store.ErrFallbackEmpty) || errors.Is(err, store.ErrNoAutoCandidates) || errors.Is(err, store.ErrStrictZeroCost) {
		s.failChat(w, "gateway", keyID, model, http.StatusBadRequest, "invalid_request_error", "model_not_found", err.Error(), started)
		return
	}
	if err != nil {
		s.failChat(w, "gateway", keyID, model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	// Key allow-lists, including combo synthesizer/judge routes.
	if status, code, message := s.filterPlanForKey(keyID, model, &plan); status != 0 {
		typ := "permission_error"
		if status >= 500 {
			typ = "server_error"
		}
		s.failChat(w, "gateway", keyID, model, status, typ, code, message, started)
		return
	}
	if err := s.checkKeyLimits(keyID); err != nil {
		status, code := keyPolicyStatus(err)
		if status == http.StatusForbidden {
			status, code = http.StatusInternalServerError, "internal_error"
		}
		s.failChat(w, "gateway", keyID, model, status, "rate_limit_error", code, err.Error(), started)
		return
	}
	tee := newTeeCapture(w, !stream)
	w = tee
	var guardrailCfg guardrails.Config
	var guardrailOK bool
	chatBody, guardrailCfg, guardrailOK = s.applyGuardrails(w, r, "gateway", keyID, plan.Asked, chatBody, started)
	if !guardrailOK {
		return
	}
	var finishGuardrail func()
	if wrapped, gw := guardrailResponseWriter(w, guardrailCfg); gw != nil {
		w = wrapped
		finishGuardrail = func() { gw.finish(tee, guardrailCfg) }
	}
	defer s.finalizeChat(r, keyID, raw, plan.SessionID, plan, tee, finishGuardrail)
	chatBody = s.decorateChatFor(r, chatBody, plan.Asked)
	r = r.WithContext(withDecision(r.Context(), routeDecision{Asked: plan.Asked, Strategy: plan.Strategy}))
	if routeplan.IsMultiModel(plan.Strategy) {
		s.annotatePromptCache(w, plan, promptCacheBody(format, raw, chatBody))
		// Run the combo in OpenAI shape, then translate the buffered result.
		rec := newCapture()
		s.proxyMultiModel(rec, r, "gateway", keyID, plan, forceStream(chatBody, false), started)
		for _, header := range []string{"X-WowRouter-Strategy", "X-WowRouter-Asked", "X-WowRouter-Model", "X-WowRouter-Fusion-Panel", "X-WowRouter-Jev-Scores", "X-WowRouter-Jev-Fallback"} {
			if value := rec.Header().Get(header); value != "" {
				w.Header().Set(header, value)
			}
		}
		if rec.Code >= 400 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.buf.Bytes())
			return
		}
		s.writeTranslated(w, format, plan.Asked, rec.buf.Bytes(), stream)
		return
	}
	if hit, kind := s.cacheLookupForKey(r, keyID, plan.Asked, chatBody); hit != nil && !stream {
		w.Header().Set("X-WowRouter-Cache", kind)
		s.writeTranslated(w, format, plan.Asked, hit, false)
		return
	}
	// Exactly one prompt-cache annotation per dispatched request.
	s.annotatePromptCache(w, plan, promptCacheBody(format, raw, chatBody))
	routes, err := s.expandRoutes(plan.Routes)
	if err != nil {
		s.failChat(w, "gateway", keyID, model, http.StatusInternalServerError, "server_error", "internal_error", err.Error(), started)
		return
	}
	for i, route := range routes {
		more := i < len(routes)-1
		route.APIKey = providerCredential(route.Model.ProviderSlug, route.APIKey)
		if !routeReady(route) {
			if more {
				continue
			}
			s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusNotFound, "invalid_request_error", "model_not_found", routeBlockedMessage(model, route), started)
			return
		}
		if s.writeTranslatedRoute(w, r, keyID, format, raw, chatBody, route, stream, more, started, plan.Asked) {
			return
		}
	}
	s.failChat(w, "gateway", keyID, model, http.StatusBadGateway, "server_error", "upstream_error", "No model in this route accepted the request.", started)
}

func (s *Server) resolveAsked(model string) (store.Plan, error) {
	return s.resolveAskedFor(model, routeplan.RankOptions{})
}

// resolveAskedFor is resolveAsked with per-request rank options
// (session affinity, query facts) for ResolvePlanFor.
func (s *Server) resolveAskedFor(model string, opts routeplan.RankOptions) (store.Plan, error) {
	plan, err := s.Store.ResolvePlanFor(model, opts)
	if errors.Is(err, store.ErrNotFound) && !strings.Contains(model, "/") {
		if alt, err2 := s.Store.ResolvePlanFor("anthropic/"+model, opts); err2 == nil {
			return alt, nil
		}
	}
	return plan, err
}

func (s *Server) writeTranslatedRoute(w http.ResponseWriter, r *http.Request, keyID, format string, raw, chatBody []byte, route store.Route, stream, more bool, started time.Time, combo string) bool {
	if route.Protocol == catalog.ProtocolAnthropic && format == "anthropic" {
		return s.passAnthropic(w, r, keyID, raw, route, stream, more, started, combo)
	}
	if route.Protocol != catalog.ProtocolOpenAIChat {
		return s.bufferTranslated(w, r, keyID, format, chatBody, route, stream, more, started)
	}
	endpoint, upstream, header, _, _, err := s.prepareOpenAI(r.Context(), route, chatBody)
	if err != nil {
		if more {
			return false
		}
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return true
	}
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, endpoint, upstream, header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		if more {
			return false
		}
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", err.Error(), started)
		return true
	}
	defer resp.Body.Close()
	s.noteQuota(route, resp.StatusCode, resp.Header)
	if resp.StatusCode >= 400 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if more {
			return false
		}
		writeOpenAIError(w, resp.StatusCode, upstreamErrorMessage(payload), "server_error", "upstream_error")
		return true
	}
	s.noteAccount(route)
	stampDecision(w, r, route, 0, 0)
	if stream && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "event-stream") {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		var err error
		if format == "anthropic" {
			err = wire.RelayAnthropic(w, resp.Body, route.Model.ID)
		} else {
			err = wire.RelayResponses(w, resp.Body)
		}
		if err != nil {
			_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		} else {
			_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusOK, LatencyMS: int(time.Since(started).Milliseconds())})
		}
		return true
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		if more {
			return false
		}
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadGateway, "server_error", "upstream_error", err.Error(), started)
		return true
	}
	prompt, completion := openai.UsageFromCompletion(payload)
	stampDecision(w, r, route, prompt, completion)
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), PromptTokens: prompt, CompletionTokens: completion})
	s.rememberCacheForKey(r, keyID, askedModel(r, route), chatBody, payload, resp.StatusCode, false)
	s.writeTranslated(w, format, route.Model.ID, payload, stream)
	return true
}

func (s *Server) passAnthropic(w http.ResponseWriter, r *http.Request, keyID string, raw []byte, route store.Route, stream, more bool, started time.Time, combo string) bool {
	raw = s.decorateAnthropicFor(r, raw, combo)
	upstream, err := rewriteAnthropicModel(raw, route.Model.UpstreamID)
	if err != nil {
		if more {
			return false
		}
		s.failChat(w, "gateway", keyID, route.Model.ID, http.StatusBadRequest, "invalid_request_error", "invalid_body", err.Error(), started)
		return true
	}
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("anthropic-version", "2023-06-01")
	if claudeOAuth(route.APIKey) {
		header.Set("anthropic-beta", "claude-code-20250219,oauth-2025-04-20")
	}
	for key, value := range route.CustomHeaders {
		header.Set(key, value)
	}
	secret := route.APIKey
	if access := oauthflow.Decode(secret).AccessToken; access != "" {
		secret = access
	}
	if catalog.UsesSessionCookie(route.Model.ProviderSlug) {
		openai.ApplyCredential(header, secret, true)
	} else {
		header.Set("x-api-key", secret)
		header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, adapt.AnthropicURL(route.BaseURL), upstream, header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		return !more
	}
	defer resp.Body.Close()
	s.noteQuota(route, resp.StatusCode, resp.Header)
	if resp.StatusCode >= 400 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: upstreamErrorMessage(payload)})
		if more {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(payload)
		return true
	}
	s.noteAccount(route)
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, resp.Body)
		// Log so RPM/budget accounting sees the call (tokens unknown
		// for a relayed stream).
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: http.StatusOK, LatencyMS: int(time.Since(started).Milliseconds())})
		return true
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return !more
	}
	_, prompt, completion := adapt.TextFromAnthropic(payload)
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: route.Model.ID, StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), PromptTokens: prompt, CompletionTokens: completion})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
	return true
}

func (s *Server) bufferTranslated(w http.ResponseWriter, r *http.Request, keyID, format string, chatBody []byte, route store.Route, stream, more bool, started time.Time) bool {
	quiet := *r
	quiet.Body = io.NopCloser(bytes.NewReader(forceStream(chatBody, false)))
	rec := newCapture()
	switch route.Protocol {
	case catalog.ProtocolAnthropic, catalog.ProtocolGemini:
		if !s.proxyNativeChat(rec, &quiet, "gateway", keyID, route, forceStream(chatBody, false), started, more) && more {
			return false
		}
	case catalog.ProtocolOllama, catalog.ProtocolCohere, catalog.ProtocolSearch, catalog.ProtocolEmbedding:
		if !s.proxySpecial(rec, &quiet, "gateway", keyID, route, forceStream(chatBody, false), started, more) && more {
			return false
		}
	default:
		return false
	}
	if rec.Code >= 400 {
		if more {
			return false
		}
		for key, values := range rec.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.buf.Bytes())
		return true
	}
	s.writeTranslated(w, format, route.Model.ID, rec.buf.Bytes(), stream)
	return true
}

func (s *Server) writeTranslated(w http.ResponseWriter, format, model string, completion []byte, stream bool) {
	if format == "responses" {
		text := openai.ResponsesText(completion)
		if text == "" {
			var parsed struct {
				Choices []struct {
					Message struct {
						Content string `json:"content"`
					} `json:"message"`
				} `json:"choices"`
			}
			_ = json.Unmarshal(completion, &parsed)
			if len(parsed.Choices) > 0 {
				text = parsed.Choices[0].Message.Content
			}
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_ = wire.RelayResponses(w, strings.NewReader("data: "+string(mustChunk(text))+"\n\ndata: [DONE]\n\n"))
			return
		}
		raw, err := wire.OpenAIToResponse(model, text, 0, 0)
		if err != nil {
			writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "internal_error")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_ = wire.RelayAnthropic(w, strings.NewReader("data: "+string(mustChunk(assistantText(completion)))+"\n\ndata: [DONE]\n\n"), model)
		return
	}
	raw, err := wire.OpenAIToAnthropic(model, completion)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "internal_error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func assistantText(completion []byte) string {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	_ = json.Unmarshal(completion, &parsed)
	if len(parsed.Choices) == 0 {
		return ""
	}
	return parsed.Choices[0].Message.Content
}

func mustChunk(text string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{"content": text}}},
	})
	return raw
}

func forceStream(body []byte, stream bool) []byte {
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		return body
	}
	parsed["stream"] = stream
	out, err := json.Marshal(parsed)
	if err != nil {
		return body
	}
	return out
}

type capture struct {
	header   http.Header
	buf      bytes.Buffer
	Code     int
	overflow bool
}

// maxCaptureBuffer bounds a buffered sub-call response; an upstream
// streaming without limit must not grow memory without bound.
const maxCaptureBuffer = 32 << 20

func newCapture() *capture {
	return &capture{header: http.Header{}}
}

func (c *capture) Header() http.Header { return c.header }
func (c *capture) Write(p []byte) (int, error) {
	if c.Code == 0 {
		c.Code = http.StatusOK
	}
	if c.overflow {
		return len(p), nil
	}
	if c.buf.Len()+len(p) > maxCaptureBuffer {
		c.overflow = true
		c.buf.Reset()
		return len(p), nil
	}
	return c.buf.Write(p)
}
func (c *capture) WriteHeader(status int) {
	if c.Code == 0 {
		c.Code = status // first status wins, like net/http
	}
}
func (c *capture) Flush() {}

func rewriteAnthropicModel(raw []byte, model string) ([]byte, error) {
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	parsed["model"] = model
	return json.Marshal(parsed)
}

// promptCacheBody picks the body that still carries cache_control for
// prompt-cache annotation: the raw Anthropic body, or the converted
// chat body for the Responses format.
func promptCacheBody(format string, raw, chatBody []byte) []byte {
	if format == "anthropic" {
		return raw
	}
	return chatBody
}

func askedModel(r *http.Request, route store.Route) string {
	if decision, ok := decisionFrom(r.Context()); ok && decision.Asked != "" {
		return decision.Asked
	}
	return route.Model.ID
}
