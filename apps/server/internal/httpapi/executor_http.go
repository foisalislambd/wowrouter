package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"airoute/server/internal/provider/exec"
	"airoute/server/internal/store"
)

func (s *Server) finishExecutor(w http.ResponseWriter, r *http.Request, source, keyID string, route store.Route, body []byte, started time.Time, retry bool) bool {
	result, err := exec.Chat(s.withLocalCLI(r.Context()), route.Model.ProviderSlug, route.Model.UpstreamID, route.APIKey, body)
	if result.UpdatedSecret != "" && route.AccountID != "" {
		// Rotated credential (copilot-m365 refresh): persist it back to
		// the account it came from. Failure is logged, not fatal.
		updated := result.UpdatedSecret
		if _, uerr := s.Store.UpdateAccount(route.Model.ProviderSlug, route.AccountID, store.AccountInput{APIKey: &updated}); uerr != nil {
			s.noteConsole("credential write-back failed for " + route.Model.ProviderSlug + ": " + uerr.Error())
		}
	}
	if err != nil {
		status := result.Status
		if status < 400 {
			status = http.StatusBadGateway
		}
		s.observe(route, status, status == http.StatusBadGateway && result.Status == 0)
		if retry {
			_ = s.addRouteLog(r, store.LogInput{
				Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
				StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(),
			})
			return false
		}
		s.failChat(w, source, keyID, route.Model.ID, status, "server_error", "upstream_error", err.Error(), started)
		return true
	}
	s.observe(route, result.Status, false)
	_ = s.addRouteLog(r, store.LogInput{
		Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
		StatusCode: result.Status, LatencyMS: int(time.Since(started).Milliseconds()),
	})
	var incoming struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &incoming)
	if incoming.Stream || source == "playground" {
		writeChatChunk(w, route.Model.ID, result.Text, nil)
		return true
	}
	writeJSON(w, http.StatusOK, openAICompletion(route.Model.ID, result.Text, 0, 0))
	return true
}
