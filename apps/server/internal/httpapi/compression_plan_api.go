package httpapi

// Compression plans API: stacked pipelines per combo, plan preview, the
// eval harness, and the CCR chunk store.
//
// All routes live under /api/, so the panel password / OIDC middleware
// (allowPanel, applied in Server.Handler) protects them whenever panel
// auth is on, exactly like the safety routes. The lead registers these by
// calling s.compressionPlanRoutes(mux) next to s.safetyRoutes(mux).
//
// JSON contract for the panel (readJSON rejects unknown fields). A plan
// may be sent as an object ({"steps":[{"mode":"dedup","rate":0}],
// "minFidelity":0.8,"maxRisk":0.3,"cacheAware":true,"ccr":false,
// "ccrMinBytes":2000,"ccrTtlSeconds":86400,"budget":{"maxTokens":8000,
// "targetRatio":0.5}}) or as the compact string "dedup>light>llmlingua:0.5".
//
//	GET    /api/compression/plans
//	       -> {"default": Plan|null, "combos": {name: Plan}, "modes": [..]}
//	PUT    /api/compression/plans  body {"combo": name|"default"|"",
//	                                     "plan": Plan|string}
//	       -> same shape as GET, plus "saved": {"combo": name, "plan": Plan}
//	DELETE /api/compression/plans?combo=name
//	DELETE /api/compression/plans/{combo}   ("default" clears the default)
//	       -> same shape as GET, plus "deleted": name; 404 when absent
//	POST   /api/compression/plans/preview
//	       body {"text": string, "plan": Plan|string} or {"text","combo"}
//	       -> {"text": final, "attemptedText": attempt, "before": bytes,
//	           "after": bytes, "plan": Plan, "report": PlanReport}
//	          text is the original when the fidelity/risk gate rejected
//	          the attempt; report.gateReason says why.
//	POST   /api/compression/eval  body {"cases": [EvalCase]} (empty or
//	       missing cases run the built-in corpus)
//	       -> EvalReport {cases,total,passed,failed,avgRatio,
//	          avgFidelity,maxRisk}
//	POST   /api/compression/ccr  body {"text": string, "ttlSeconds": int}
//	       -> {"hash","token","bytes","ttlSeconds"}
//	GET    /api/compression/ccr/{hash} -> {"hash","text","bytes"}; 404
//	       when missing or expired
//	DELETE /api/compression/ccr/{hash} -> {"deleted": hash}; 404 absent
//	DELETE /api/compression/ccr -> {"deletedExpired": n}

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"airoute/server/internal/assist"
	"airoute/server/internal/store"
)

func (s *Server) compressionPlanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/compression/plans", s.listCompressionPlans)
	mux.HandleFunc("PUT /api/compression/plans", s.saveCompressionPlan)
	mux.HandleFunc("DELETE /api/compression/plans", s.deleteCompressionPlan)
	mux.HandleFunc("DELETE /api/compression/plans/{combo}", s.deleteCompressionPlan)
	mux.HandleFunc("POST /api/compression/plans/preview", s.previewCompressionPlan)
	mux.HandleFunc("POST /api/compression/eval", s.evalCompression)
	mux.HandleFunc("POST /api/compression/ccr", s.storeCCRChunk)
	mux.HandleFunc("GET /api/compression/ccr/{hash}", s.getCCRChunk)
	mux.HandleFunc("DELETE /api/compression/ccr/{hash}", s.deleteCCRChunk)
	mux.HandleFunc("DELETE /api/compression/ccr", s.cleanupCCRChunks)
}

// compressionPlanFor resolves the plan that should govern a combo: the
// combo's saved plan, else the saved global default, else a single-step
// plan from the global Features.Compression mode. The bool is false only
// when no plan and no global mode are set. The lead wires this into
// decorateChat/decorateAnthropic in place of the bare assist.Apply call:
//
//	if plan, ok := s.compressionPlanFor(combo); ok {
//		body, _ = assist.ApplyPlanChecked(body, plan)
//	}
//
// and expands CCR references before a follow-up call that needs the full
// context via s.expandCompressionCCR(body).
func (s *Server) compressionPlanFor(combo string) (assist.Plan, bool) {
	if s.Store == nil {
		return assist.Plan{}, false
	}
	if plan, ok, err := s.Store.CompressionPlanFor(combo); err == nil && ok {
		return plan, true
	}
	features, err := s.Store.Features()
	if err != nil || features.Compression == "" || features.Compression == "off" {
		return assist.Plan{}, false
	}
	return assist.Plan{Steps: []assist.Step{{Mode: features.Compression}}}, true
}

// expandCompressionCCR substitutes <<ccr:hash>> references in a chat body
// with their stored originals. Missing/expired chunks leave their token in
// place (fail-open) and are returned so the caller can log them.
func (s *Server) expandCompressionCCR(body []byte) ([]byte, []string) {
	if s.Store == nil {
		return body, nil
	}
	out, missing, err := assist.Expand(body, s.Store)
	if err != nil {
		return body, missing
	}
	return out, missing
}

func (s *Server) writeCompressionPlans(w http.ResponseWriter, plans store.CompressionPlans, extra map[string]any) {
	payload := map[string]any{
		"default": plans.Default,
		"combos":  plans.Combos,
		"modes":   assist.Modes,
	}
	for key, value := range extra {
		payload[key] = value
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) listCompressionPlans(w http.ResponseWriter, _ *http.Request) {
	plans, err := s.Store.CompressionPlans()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeCompressionPlans(w, plans, nil)
}

func (s *Server) saveCompressionPlan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Combo string      `json:"combo"`
		Plan  assist.Plan `json:"plan"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	plans, err := s.Store.SaveCompressionPlan(body.Combo, body.Plan)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	combo := strings.TrimSpace(body.Combo)
	if combo == "" {
		combo = "default"
	}
	s.writeCompressionPlans(w, plans, map[string]any{
		"saved": map[string]any{"combo": combo, "plan": body.Plan.Normalized()},
	})
}

func (s *Server) deleteCompressionPlan(w http.ResponseWriter, r *http.Request) {
	combo := r.PathValue("combo")
	if combo == "" {
		combo = r.URL.Query().Get("combo")
	}
	plans, err := s.Store.DeleteCompressionPlan(combo)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "no compression plan saved for that combo")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	deleted := strings.TrimSpace(combo)
	if deleted == "" {
		deleted = "default"
	}
	s.writeCompressionPlans(w, plans, map[string]any{"deleted": deleted})
}

func (s *Server) previewCompressionPlan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text  string       `json:"text"`
		Combo string       `json:"combo"`
		Plan  *assist.Plan `json:"plan"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	var plan assist.Plan
	switch {
	case body.Plan != nil:
		plan = *body.Plan
	case strings.TrimSpace(body.Combo) != "" || body.Combo == "default":
		resolved, ok := s.compressionPlanFor(body.Combo)
		if !ok {
			writeAPIError(w, http.StatusNotFound, "no compression plan saved for that combo and no global default")
			return
		}
		plan = resolved
	default:
		writeAPIError(w, http.StatusBadRequest, "preview needs a plan or a combo name")
		return
	}
	if err := plan.Validate(); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	attempted, report := assist.ApplyPlanText(body.Text, plan)
	final := attempted
	if !report.GatePassed {
		final = body.Text
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"text":          final,
		"attemptedText": attempted,
		"before":        len(body.Text),
		"after":         len(final),
		"plan":          plan.Normalized(),
		"report":        report,
	})
}

func (s *Server) evalCompression(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cases []assist.EvalCase `json:"cases"`
	}
	// An empty body runs the built-in corpus.
	if r.ContentLength != 0 {
		if err := readJSON(r, &body); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}
	cases := body.Cases
	if len(cases) == 0 {
		cases = assist.BuiltInEvalCases()
	}
	if len(cases) > 100 {
		writeAPIError(w, http.StatusBadRequest, "at most 100 eval cases per request")
		return
	}
	for _, evalCase := range cases {
		if err := evalCase.Plan.Validate(); err != nil {
			writeAPIError(w, http.StatusBadRequest, "case "+evalCase.Name+": "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, assist.Evaluate(cases))
}

func (s *Server) storeCCRChunk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text       string `json:"text"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if body.Text == "" {
		writeAPIError(w, http.StatusBadRequest, "text is required")
		return
	}
	if body.TTLSeconds < 0 {
		writeAPIError(w, http.StatusBadRequest, "ttlSeconds must not be negative")
		return
	}
	ttl := assist.DefaultCCRTTL
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
	}
	hash := assist.CCRHash(body.Text)
	if err := s.Store.PutCCR(hash, body.Text, ttl); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hash": hash, "token": assist.CCRToken(hash),
		"bytes": len(body.Text), "ttlSeconds": int(ttl / time.Second),
	})
}

func (s *Server) getCCRChunk(w http.ResponseWriter, r *http.Request) {
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	text, ok, err := s.Store.GetCCR(hash)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "ccr chunk not found or expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hash": hash, "text": text, "bytes": len(text),
	})
}

func (s *Server) deleteCCRChunk(w http.ResponseWriter, r *http.Request) {
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	if err := s.Store.DeleteCCR(hash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "ccr chunk not found")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": hash})
}

func (s *Server) cleanupCCRChunks(w http.ResponseWriter, _ *http.Request) {
	deleted, err := s.Store.CleanupExpiredCCR(time.Now())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deletedExpired": deleted})
}
