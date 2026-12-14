package httpapi

// Integration wiring shared by proxyChat (server.go) and
// gatewayTranslated (messages_api.go): admission lanes, session-affinity
// rank options, idempotency replay, the MCP budget guard, key-policy
// plan filtering (including synthesizer/judge), and the tee capture
// writer used to learn the final status/body without buffering the
// client response.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"airoute/server/internal/assist"
	"airoute/server/internal/routeplan"
	"airoute/server/internal/store"
)

// teeCaptureWriter forwards everything to the real writer as it is
// written (streaming and Flush pass through) while recording the status
// and, when captureBody is set, a copy of the body for idempotency
// storage. Capture stops at maxTeeCapture bytes; a longer body is marked
// overflowed and simply not stored for replay.
type teeCaptureWriter struct {
	http.ResponseWriter
	status      int
	buf         bytes.Buffer
	captureBody bool
	overflow    bool
}

const maxTeeCapture = 20 << 20

func newTeeCapture(w http.ResponseWriter, captureBody bool) *teeCaptureWriter {
	return &teeCaptureWriter{ResponseWriter: w, captureBody: captureBody}
}

func (t *teeCaptureWriter) WriteHeader(status int) {
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		t.ResponseWriter.WriteHeader(status)
		return
	}
	if t.status != 0 {
		return
	}
	t.status = status
	t.ResponseWriter.WriteHeader(status)
}

func (t *teeCaptureWriter) Write(p []byte) (int, error) {
	if t.status == 0 {
		t.status = http.StatusOK
	}
	if t.captureBody && !t.overflow {
		if t.buf.Len()+len(p) > maxTeeCapture {
			t.overflow = true
			t.buf.Reset()
		} else {
			t.buf.Write(p)
		}
	}
	return t.ResponseWriter.Write(p)
}

// Flush forwards to the underlying writer so SSE stays token-by-token.
func (t *teeCaptureWriter) Flush() {
	if t.status == 0 {
		t.status = http.StatusOK // Flush sends the implicit 200
	}
	if flusher, ok := t.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Hijack forwards for completeness (the WebSocket gateway does not pass
// through proxyChat, but ResponseController-style callers may ask).
func (t *teeCaptureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := t.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	if t.status == 0 {
		t.status = http.StatusSwitchingProtocols
	}
	return conn, rw, nil
}

func (t *teeCaptureWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// success reports whether the captured response was a 2xx/3xx.
func (t *teeCaptureWriter) success() bool {
	return t.status >= 200 && t.status < 400
}

// acquireAdmissionOrFail takes a slot in the request's admission lane
// (X-WowRouter-Lane, default interactive). A queue-wait timeout is a
// 429 admission_timeout with Retry-After; any other admission failure
// (including client cancellation surfacing as a store/context error
// that is not the queue timeout) is a 503. The caller must defer the
// returned release func. When admission is disabled in routing
// settings AcquireAdmission returns immediately with a no-op release.
func (s *Server) acquireAdmissionOrFail(w http.ResponseWriter, r *http.Request, source, keyID, model string, started time.Time) (func(), bool) {
	if s.Store == nil {
		return func() {}, true
	}
	release, err := s.AcquireAdmission(r.Context(), AdmissionLane(r))
	if err == nil {
		return release, true
	}
	if errors.Is(err, routeplan.ErrAdmissionTimeout) {
		w.Header().Set("Retry-After", "1")
		s.failChat(w, source, keyID, model, http.StatusTooManyRequests,
			"rate_limit_error", "admission_timeout",
			"Admission queue wait timed out for lane "+AdmissionLane(r)+"; retry shortly.", started)
		return nil, false
	}
	s.failChat(w, source, keyID, model, http.StatusServiceUnavailable,
		"server_error", "admission_unavailable", err.Error(), started)
	return nil, false
}

// bodyUserField extracts the OpenAI/Anthropic "user" field used as the
// sticky-session fallback.
func bodyUserField(body []byte) string {
	var meta struct {
		User string `json:"user"`
	}
	_ = json.Unmarshal(body, &meta)
	return strings.TrimSpace(meta.User)
}

// rankOptionsFor builds the per-request facts ResolvePlanFor ranks
// with: the sticky session (X-WowRouter-Session, else body "user"),
// the prompt text for query-contains rules, an approximate context
// need (body bytes/4) for min-context rules, and a reasoning flag when
// the client explicitly asked for reasoning/thinking.
func rankOptionsFor(r *http.Request, body []byte) routeplan.RankOptions {
	opts := routeplan.RankOptions{
		SessionID:  RoutingSessionID(r, bodyUserField(body)),
		Query:      rankPromptText(body),
		MinContext: len(body) / 4,
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(body, &probe) == nil {
		for _, field := range []string{"reasoning_effort", "reasoning", "thinking"} {
			if raw, ok := probe[field]; ok && string(raw) != "null" && string(raw) != `""` {
				reasoning := true
				opts.Reasoning = &reasoning
				break
			}
		}
	}
	return opts
}

// rankPromptText concatenates message text (string content and text parts)
// for rule matching, capped so a huge prompt stays cheap to scan.
func rankPromptText(body []byte) string {
	var parsed struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		System json.RawMessage `json:"system"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	var out strings.Builder
	appendText := func(raw json.RawMessage) {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			out.WriteString(text)
			out.WriteByte('\n')
			return
		}
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &parts) == nil {
			for _, part := range parts {
				out.WriteString(part.Text)
				out.WriteByte('\n')
			}
		}
	}
	appendText(parsed.System)
	for _, message := range parsed.Messages {
		appendText(message.Content)
		if out.Len() > 8192 {
			break
		}
	}
	text := out.String()
	if len(text) > 8192 {
		text = text[:8192]
	}
	return text
}

// beginIdempotency runs the lookup -> acquire -> lookup sequence on the
// raw client body. handled=true means a response was already written
// (replay, 409 conflict/in-flight, or 400 invalid key) and the caller
// must return. Otherwise the caller defers release and, after a
// successful non-streaming dispatch, stores the captured response with
// idempotencyStore. No key / feature off / streaming: no-op.
func (s *Server) beginIdempotency(w http.ResponseWriter, r *http.Request, source, keyID, model string, raw []byte, started time.Time) (release func(), handled bool) {
	writeResult := func(result idempotencyResult) bool {
		switch {
		case result.Invalid:
			s.failChat(w, source, keyID, model, http.StatusBadRequest,
				"invalid_request_error", "idempotency_key_invalid",
				"Idempotency-Key must be printable ASCII, at most 255 characters.", started)
			return true
		case result.Conflict:
			s.failChat(w, source, keyID, model, http.StatusConflict,
				"invalid_request_error", "idempotency_conflict",
				"This Idempotency-Key was already used with a different request body.", started)
			return true
		case result.Replay:
			status := result.Status
			if status < 200 || status >= 300 {
				status = http.StatusOK
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-WowRouter-Idempotency", "replay")
			w.WriteHeader(status)
			_, _ = w.Write(result.Payload)
			return true
		}
		return false
	}
	// A replay must not resurrect a model the key is no longer allowed
	// to use.
	if keyID != "" && model != "" {
		if policy, err := s.Store.KeyPolicyFor(keyID); err == nil && !policy.ModelAllowed(model) {
			s.failChat(w, source, keyID, model, http.StatusForbidden, "permission_error", "model_not_allowed", store.ErrKeyModelNotAllowed.Error(), started)
			return func() {}, true
		}
	}
	result, active := s.idempotencyLookup(r, keyID, raw)
	if !active {
		return func() {}, false
	}
	if writeResult(result) {
		return func() {}, true
	}
	release, ok := s.idempotencyAcquire(r, keyID)
	if !ok {
		w.Header().Set("Retry-After", "1")
		s.failChat(w, source, keyID, model, http.StatusConflict,
			"invalid_request_error", "idempotency_in_flight",
			"A request with this Idempotency-Key is already in flight; retry shortly.", started)
		return func() {}, true
	}
	// The in-flight twin may have stored its response just before we
	// acquired the key; check once more before dispatching upstream.
	if result, _ := s.idempotencyLookup(r, keyID, raw); writeResult(result) {
		release()
		return func() {}, true
	}
	return release, false
}

// filterPlanForKey enforces the key's model/provider allow-lists on a
// resolved plan: the asked model, every route (disallowed routes are
// dropped), and the multi-model synthesizer/judge auxiliary routes
// (a disallowed auxiliary rejects the call, because silently swapping
// the synthesizer/judge would change the combo's meaning). It returns
// an HTTP status/code/message when the call must be rejected.
func (s *Server) filterPlanForKey(keyID, asked string, plan *store.Plan) (status int, code, message string) {
	if keyID == "" {
		return 0, "", ""
	}
	policy, err := s.Store.KeyPolicyFor(keyID)
	if err != nil {
		return http.StatusInternalServerError, "internal_error", err.Error()
	}
	if !policy.ModelAllowed(asked) {
		return http.StatusForbidden, "model_not_allowed", store.ErrKeyModelNotAllowed.Error()
	}
	// Direct asks: every resolved route model must itself be allowed
	// (an auto/fallback ask that was explicitly allowed carries its
	// members, but provider filtering below still applies to them).
	direct := !strings.HasPrefix(asked, "fallback/") && !strings.HasPrefix(asked, "auto")
	kept := plan.Routes[:0]
	for _, route := range plan.Routes {
		if direct && route.Model.ID != asked && !policy.ModelAllowed(route.Model.ID) {
			continue
		}
		if policy.ProviderAllowed(route.Model.ProviderSlug) {
			kept = append(kept, route)
		}
	}
	plan.Routes = kept
	// Pipeline hops run every step, so a disallowed hop cannot be
	// dropped silently: reject. Combo-ref hops are checked when the
	// nested combo resolves (execComboRef).
	for _, hop := range plan.Pipeline {
		if !hop.Model {
			continue
		}
		if !policy.ProviderAllowed(hop.Route.Model.ProviderSlug) {
			return http.StatusForbidden, "provider_not_allowed",
				"a pipeline step provider is not allowed for this API key"
		}
		if direct && !policy.ModelAllowed(hop.Route.Model.ID) {
			return http.StatusForbidden, "model_not_allowed",
				"a pipeline step model is not allowed for this API key"
		}
	}
	if len(plan.Routes) == 0 && len(plan.Pipeline) == 0 {
		return http.StatusForbidden, "provider_not_allowed", store.ErrKeyProviderNotAllowed.Error()
	}
	for _, aux := range []struct {
		name  string
		route *store.Route
	}{{"synthesizer", plan.Synthesizer}, {"judge", plan.Judge}} {
		if aux.route == nil {
			continue
		}
		if !policy.ModelAllowed(aux.route.Model.ID) {
			return http.StatusForbidden, "model_not_allowed",
				"the combo " + aux.name + " model is not allowed for this API key"
		}
		if !policy.ProviderAllowed(aux.route.Model.ProviderSlug) {
			return http.StatusForbidden, "provider_not_allowed",
				"the combo " + aux.name + " provider is not allowed for this API key"
		}
	}
	return 0, "", ""
}

// budgetGuardAction evaluates the MCP session budget guard (set via the
// set_budget_guard MCP tool, stored by store/mcp_parity.go) against
// today's spend. It returns "", "alert", "degrade", or "block" when
// today's cost has crossed the configured limit. Enforcement in
// proxyChat: block rejects with 429 budget_guard; degrade continues
// with X-WowRouter-Budget-Guard: degraded and the cheapest route
// first; alert continues with X-WowRouter-Budget-Guard: alert only.
// A store error fails open (no action) so a broken guard read cannot
// take chat down; the per-key/team budgets still apply separately.
func (s *Server) budgetGuardAction() string {
	if s.Store == nil {
		return ""
	}
	guard, err := s.Store.BudgetGuard()
	if err != nil || guard.LimitUSD <= 0 {
		return ""
	}
	today, err := s.Store.Today()
	if err != nil || today.CostUSD < guard.LimitUSD {
		return ""
	}
	switch guard.Action {
	case "block", "degrade":
		return guard.Action
	default:
		return "alert"
	}
}

// sortRoutesCheapestFirst reorders routes by blended price for the
// budget-guard degrade path. Multi-model plans are left alone by the
// caller: a panel runs every member, so order saves nothing there.
func sortRoutesCheapestFirst(routes []store.Route) {
	sort.SliceStable(routes, func(i, j int) bool {
		left := routes[i].Model.InputUSDPerMillion + routes[i].Model.OutputUSDPerMillion
		right := routes[j].Model.InputUSDPerMillion + routes[j].Model.OutputUSDPerMillion
		return left < right
	})
}

// annotatePromptCache sets X-WowRouter-Prompt-Cache from
// promptCacheAnnotate. Call it exactly once per dispatched request
// (not per retry route, not on a cache hit): annotate records the
// prefix sighting, so a second call would report a self-hit.
func (s *Server) annotatePromptCache(w http.ResponseWriter, plan store.Plan, body []byte) {
	provider, model := "", plan.Asked
	if len(plan.Routes) > 0 {
		provider = plan.Routes[0].Model.ProviderSlug
		model = plan.Routes[0].Model.ID
	}
	if value := s.promptCacheAnnotate(provider, model, body); value != "" {
		w.Header().Set("X-WowRouter-Prompt-Cache", value)
	}
}

// finalizeChat is deferred by proxyChat/gatewayTranslated after the
// guardrail writer (if any) is installed over the tee: it flushes the
// guardrail buffer into the tee, then records session affinity and
// stores the idempotency replay payload for a successful
// non-streaming response. raw is the raw client body (idempotency
// hash input); session is the effective sticky session.
func (s *Server) finalizeChat(r *http.Request, keyID string, raw []byte, session string, plan store.Plan, tee *teeCaptureWriter, finishGuardrail func()) {
	if finishGuardrail != nil {
		finishGuardrail()
	}
	if tee == nil || !tee.success() {
		return
	}
	if session != "" && s.Store != nil {
		model := tee.Header().Get("X-WowRouter-Model")
		if model == "" && len(plan.Routes) > 0 {
			model = plan.Routes[0].Model.ID
		}
		if model != "" {
			s.Store.NoteAffinitySuccess(session, model)
		}
	}
	if !tee.overflow && tee.buf.Len() > 0 && !assist.StreamAsked(raw) {
		s.idempotencyStore(r, keyID, raw, tee.buf.Bytes(), tee.status)
	}
}
