package httpapi

import (
	"net/http"
	"strings"

	"airoute/server/internal/assist"
)

// Compression status/preview/download endpoints. Mode readiness and model
// download progress are reported here so the panel can show what really runs
// (local, sidecar, or fallback) and how to enable the rest. Weights are
// downloaded on demand into the data dir, never bundled.

func (s *Server) compressor() *assist.Compressor {
	assist.SetDataDir(s.DataDir)
	return assist.Shared()
}

func (s *Server) compressionStatus(w http.ResponseWriter, _ *http.Request) {
	features, _ := s.Store.Features()
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":  features.Compression,
		"modes": s.compressor().Statuses(),
	})
}

func (s *Server) compressionDownload(w http.ResponseWriter, r *http.Request) {
	mode := r.PathValue("mode")
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.compressor().Download(mode))
		return
	}
	state, err := s.compressor().StartDownload(mode)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.noteConsole("compression model download started: " + mode)
	writeJSON(w, http.StatusAccepted, state)
}

// compressionPreview replaces the plain-text preview: same {text,before,after}
// shape the panel already reads, plus the backend that really ran, every
// mode's readiness, and download progress. A configured sidecar that fails,
// or omniglyph without a sidecar, is an error with setup instructions.
func (s *Server) compressionPreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string  `json:"mode"`
		Text string  `json:"text"`
		Rate float64 `json:"rate"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	body.Mode = strings.TrimSpace(body.Mode)
	if !assist.KnownMode(body.Mode) {
		writeAPIError(w, http.StatusBadRequest, "unknown compression mode. Use "+strings.Join(assist.Modes, ", ")+".")
		return
	}
	compressor := s.compressor()
	out, status, err := compressor.RewriteE(r.Context(), body.Text, body.Mode, body.Rate)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":  map[string]string{"message": err.Error()},
			"status": status,
			"modes":  compressor.Statuses(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"text": out, "before": len(body.Text), "after": len(out),
		"status": status, "modes": compressor.Statuses(),
	})
}
