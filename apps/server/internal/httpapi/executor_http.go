package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"airoute/server/internal/provider/exec"
	"airoute/server/internal/sse"
	"airoute/server/internal/store"
)

func (s *Server) finishExecutor(w http.ResponseWriter, r *http.Request, source, keyID string, route store.Route, body []byte, started time.Time, retry bool) bool {
	var incoming struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &incoming)
	streaming := incoming.Stream || source == "playground"

	sent := false
	var result exec.Result
	var err error
	ctx := exec.WithProviderBaseURL(s.withLocalCLI(r.Context()), route.BaseURL)
	if streaming {
		flusher, _ := w.(http.Flusher)
		result, err = exec.ChatStream(ctx, route.Model.ProviderSlug, route.Model.UpstreamID, route.APIKey, body, func(delta string) {
			if delta == "" {
				return
			}
			if !sent {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-cache")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(http.StatusOK)
				sent = true
			}
			chunk, _ := json.Marshal(map[string]any{
				"object": "chat.completion.chunk",
				"model":  route.Model.ID,
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"content": delta},
				}},
			})
			_ = sse.WriteEvent(w, sse.Event{Data: string(chunk)})
			if flusher != nil {
				flusher.Flush()
			}
		})
	} else {
		result, err = exec.Chat(ctx, route.Model.ProviderSlug, route.Model.UpstreamID, route.APIKey, body)
	}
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
		if retry && !sent {
			_ = s.addRouteLog(r, store.LogInput{
				Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
				StatusCode: status, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error(),
			})
			return false
		}
		if sent {
			// Headers already went out; close the stream with an error event.
			payload, _ := json.Marshal(map[string]any{"error": map[string]any{
				"message": err.Error(), "type": "server_error", "code": "upstream_error",
			}})
			_ = sse.WriteEvent(w, sse.Event{Data: string(payload)})
			_ = sse.WriteEvent(w, sse.Event{Data: "[DONE]"})
			return true
		}
		s.failChat(w, source, keyID, route.Model.ID, status, "server_error", "upstream_error", err.Error(), started)
		return true
	}
	s.observe(route, result.Status, false)
	_ = s.addRouteLog(r, store.LogInput{
		Source: source, RouterKeyID: keyID, ModelID: route.Model.ID,
		StatusCode: result.Status, LatencyMS: int(time.Since(started).Milliseconds()),
	})
	if streaming {
		if !sent {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			sent = true
		}
		delta := map[string]any{}
		finish := "stop"
		if len(result.ToolCalls) > 0 {
			delta["tool_calls"] = toolCallsJSON(result.ToolCalls)
			finish = "tool_calls"
		}
		chunk, _ := json.Marshal(map[string]any{
			"object": "chat.completion.chunk",
			"model":  route.Model.ID,
			"choices": []any{map[string]any{
				"index": 0, "delta": delta, "finish_reason": finish,
			}},
		})
		_ = sse.WriteEvent(w, sse.Event{Data: string(chunk)})
		_ = sse.WriteEvent(w, sse.Event{Data: "[DONE]"})
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		return true
	}
	completion := openAICompletion(route.Model.ID, result.Text, 0, 0)
	if len(result.ToolCalls) > 0 {
		choice := completion["choices"].([]any)[0].(map[string]any)
		choice["finish_reason"] = "tool_calls"
		choice["message"].(map[string]any)["tool_calls"] = toolCallsJSON(result.ToolCalls)
	}
	writeJSON(w, http.StatusOK, completion)
	return true
}

func toolCallsJSON(calls []exec.ToolCall) []any {
	out := make([]any, 0, len(calls))
	for i, c := range calls {
		out = append(out, map[string]any{
			"index": i,
			"id":    c.ID,
			"type":  "function",
			"function": map[string]any{
				"name":      c.Name,
				"arguments": c.Arguments,
			},
		})
	}
	return out
}
