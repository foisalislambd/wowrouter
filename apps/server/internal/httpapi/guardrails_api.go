package httpapi

// Guardrails: PII masking, credential masking, and prompt-injection
// detection on chat requests and responses (OmniRoute src/lib/guardrails
// behaviour). Injection detection defaults to warn-only; masking is opt-in;
// blocking requires injectionMode "block" in settings.
//
// JSON contract for the panel (readJSON rejects unknown fields):
//
//	GET    /api/guardrails/settings            -> {"settings": Config, "piiTypes": [string]}
//	PUT    /api/guardrails/settings            body: Config -> same as GET
//	GET    /api/guardrails/keys/{id}           -> {"override": Override|null, "resolved": Config}
//	PUT    /api/guardrails/keys/{id}           body: Override -> same as GET
//	DELETE /api/guardrails/keys/{id}           -> 204
//	GET    /api/guardrails/combos/{name}       -> {"override": Override|null, "resolved": Config}
//	PUT    /api/guardrails/combos/{name}       body: Override -> same as GET
//	DELETE /api/guardrails/combos/{name}       -> 204
//	POST   /api/guardrails/test                body: {"text": string, "config"?: Config}
//	                                           -> {"report": Report, "masked": string}
//
// All routes live under /api/, so allowPanel (loopback Host/Origin checks +
// panel password when set) protects them like the other settings routes.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"airoute/server/internal/guardrails"
	"airoute/server/internal/store"
)

func (s *Server) guardrailRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/guardrails/settings", s.getGuardrailSettings)
	mux.HandleFunc("PUT /api/guardrails/settings", s.saveGuardrailSettings)
	mux.HandleFunc("GET /api/guardrails/keys/{id}", s.getGuardrailKeyOverride)
	mux.HandleFunc("PUT /api/guardrails/keys/{id}", s.saveGuardrailKeyOverride)
	mux.HandleFunc("DELETE /api/guardrails/keys/{id}", s.deleteGuardrailKeyOverride)
	mux.HandleFunc("GET /api/guardrails/combos/{name}", s.getGuardrailComboOverride)
	mux.HandleFunc("PUT /api/guardrails/combos/{name}", s.saveGuardrailComboOverride)
	mux.HandleFunc("DELETE /api/guardrails/combos/{name}", s.deleteGuardrailComboOverride)
	mux.HandleFunc("POST /api/guardrails/test", s.testGuardrails)
}

func (s *Server) getGuardrailSettings(w http.ResponseWriter, _ *http.Request) {
	cfg, err := s.Store.GuardrailSettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": cfg, "piiTypes": guardrails.PIITypeNames()})
}

func (s *Server) saveGuardrailSettings(w http.ResponseWriter, r *http.Request) {
	var in guardrails.Config
	if err := readJSON(r, &in); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.Store.SaveGuardrailSettings(in)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": cfg, "piiTypes": guardrails.PIITypeNames()})
}

func (s *Server) guardrailOverrideResponse(w http.ResponseWriter, override guardrails.Override, present bool, keyID, asked string) {
	resolved, err := s.Store.ResolveGuardrails(keyID, asked)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var overrideJSON any
	if present {
		overrideJSON = override
	}
	writeJSON(w, http.StatusOK, map[string]any{"override": overrideJSON, "resolved": resolved})
}

func (s *Server) getGuardrailKeyOverride(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	override, present, err := s.Store.GuardrailKeyOverride(id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.guardrailOverrideResponse(w, override, present, id, "")
}

func (s *Server) saveGuardrailKeyOverride(w http.ResponseWriter, r *http.Request) {
	var in guardrails.Override
	if err := readJSON(r, &in); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	override, err := s.Store.SaveGuardrailKeyOverride(id, in)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.guardrailOverrideResponse(w, override, true, id, "")
}

func (s *Server) deleteGuardrailKeyOverride(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteGuardrailKeyOverride(r.PathValue("id")); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getGuardrailComboOverride(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	override, present, err := s.Store.GuardrailComboOverride(name)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.guardrailOverrideResponse(w, override, present, "", name)
}

func (s *Server) saveGuardrailComboOverride(w http.ResponseWriter, r *http.Request) {
	var in guardrails.Override
	if err := readJSON(r, &in); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := r.PathValue("name")
	override, err := s.Store.SaveGuardrailComboOverride(name, in)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.guardrailOverrideResponse(w, override, true, "", name)
}

func (s *Server) deleteGuardrailComboOverride(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteGuardrailComboOverride(r.PathValue("name")); err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testGuardrails(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text   string             `json:"text"`
		Config *guardrails.Config `json:"config,omitempty"`
	}
	if err := readJSON(r, &in); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := guardrails.DefaultConfig()
	// The preview always shows every masker, unless a config is supplied.
	cfg.MaskPIIRequest = true
	cfg.MaskCredentialsRequest = true
	if in.Config != nil {
		cfg = *in.Config
		if err := cfg.Validate(); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	body, _ := json.Marshal(map[string]any{
		"model":    "guardrail-test",
		"messages": []map[string]string{{"role": "user", "content": in.Text}},
	})
	masked, report := guardrails.ApplyRequest(body, cfg)
	maskedText := in.Text
	var decoded struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(masked, &decoded); err == nil && len(decoded.Messages) > 0 {
		maskedText = decoded.Messages[0].Content
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": report, "masked": maskedText})
}

// applyGuardrails resolves the effective config for key+combo, runs the
// request-side pass, and writes the SECURITY_001 block response when the
// injection guard blocks. ok=false means the response is already written.
func (s *Server) applyGuardrails(w http.ResponseWriter, r *http.Request, source, keyID, asked string, body []byte, started time.Time) ([]byte, guardrails.Config, bool) {
	cfg, err := s.Store.ResolveGuardrails(keyID, asked)
	if err != nil {
		// Settings read failure must not silently disable a block policy
		// the operator configured, but it also must not take chat down:
		// fall back to env defaults and continue.
		cfg = guardrails.DefaultConfig()
	}
	next, report := guardrails.ApplyRequest(body, cfg)
	if header := report.HeaderValue(); header != "" {
		w.Header().Set("X-WowRouter-Guardrails", header)
	}
	if report.Blocked {
		rules := make([]map[string]string, len(report.Detections))
		for i, d := range report.Detections {
			rules[i] = map[string]string{"pattern": d.Pattern, "severity": d.Severity}
		}
		_ = s.addRouteLog(r, store.LogInput{
			Source: source, RouterKeyID: keyID, ModelID: asked,
			StatusCode: http.StatusBadRequest, LatencyMS: int(time.Since(started).Milliseconds()),
			ErrorMessage: "Request blocked: potential prompt injection detected",
			RouteNote:    "guardrails: " + report.HeaderValue(),
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message":    "Request blocked: potential prompt injection detected",
				"type":       "injection_detected",
				"code":       "SECURITY_001",
				"detections": len(report.Detections),
				"rules":      rules,
			},
		})
		return body, cfg, false
	}
	return next, cfg, true
}

// guardrailWriter buffers a response so response-side masking can rewrite
// it. It is only installed when response masking is enabled, so the
// default streaming path is untouched. Trade-off, documented in the panel:
// with response masking on, streamed responses are delivered after the
// upstream finishes instead of token-by-token.
type guardrailWriter struct {
	header   http.Header
	status   int
	buf      bytes.Buffer
	overflow bool
}

// maxGuardrailBuffer bounds the masked-response buffer. Beyond it the
// response is refused rather than buffered without limit (or, worse,
// forwarded unmasked).
const maxGuardrailBuffer = 32 << 20

func newGuardrailWriter() *guardrailWriter {
	return &guardrailWriter{header: http.Header{}}
}

func (g *guardrailWriter) Header() http.Header { return g.header }

func (g *guardrailWriter) WriteHeader(status int) {
	if g.status == 0 {
		g.status = status // first status wins, like net/http
	}
}

func (g *guardrailWriter) Write(p []byte) (int, error) {
	if g.overflow {
		return len(p), nil
	}
	if g.buf.Len()+len(p) > maxGuardrailBuffer {
		g.overflow = true
		g.buf.Reset()
		return len(p), nil
	}
	return g.buf.Write(p)
}

// Flush is a no-op: the body is buffered for masking.
func (g *guardrailWriter) Flush() {}

// finish masks the buffered body and writes it to the real writer.
func (g *guardrailWriter) finish(w http.ResponseWriter, cfg guardrails.Config) {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	if g.overflow {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"response too large to mask with guardrails enabled","type":"server_error","code":"guardrail_buffer_overflow"}}`))
		return
	}
	body := g.buf.Bytes()
	contentType := g.header.Get("Content-Type")
	var masked []byte
	var report guardrails.Report
	if strings.Contains(contentType, "text/event-stream") {
		masked, report = guardrails.ApplyResponseSSE(body, cfg)
	} else {
		masked, report = guardrails.ApplyResponseText(body, cfg)
	}
	for key, values := range g.header {
		if strings.EqualFold(key, "Content-Length") {
			continue
		}
		// Replace, not Add: guardrailResponseWriter seeded g.header
		// from w's headers, so Add duplicated every pre-set header.
		w.Header()[key] = append([]string(nil), values...)
	}
	if header := report.HeaderValue(); header != "" {
		if existing := w.Header().Get("X-WowRouter-Guardrails"); existing != "" {
			w.Header().Set("X-WowRouter-Guardrails", existing+"; "+header)
		} else {
			w.Header().Set("X-WowRouter-Guardrails", header)
		}
	}
	w.WriteHeader(g.status)
	_, _ = w.Write(masked)
}

// guardrailResponseWriter wraps w when response masking is on. The caller
// must call finish on the returned writer (nil when not wrapped) after the
// handler path completes.
func guardrailResponseWriter(w http.ResponseWriter, cfg guardrails.Config) (http.ResponseWriter, *guardrailWriter) {
	if !cfg.ResponseMasking() {
		return w, nil
	}
	gw := newGuardrailWriter()
	// Preserve headers already set on the real writer (guardrail flag header).
	for key, values := range w.Header() {
		for _, value := range values {
			gw.header.Add(key, value)
		}
	}
	return gw, gw
}
