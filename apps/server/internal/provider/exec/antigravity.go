package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Antigravity chat is Cloud Code Assist streamGenerateContent, the call
// OmniRoute's AntigravityExecutor posts. The Google OAuth token is the
// bearer. A project id is read from the saved token JSON (project_id or
// projectId) or discovered with loadCodeAssist.

var antigravityHosts = []string{
	"https://cloudcode-pa.googleapis.com",
	"https://daily-cloudcode-pa.googleapis.com",
}

func antigravityChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("antigravity needs a Google access token")
	}
	user, system := chatText(body)
	if strings.TrimSpace(user) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("antigravity needs a user message")
	}
	project := projectID(secret)
	if project == "" {
		found, err := loadProject(ctx, token)
		if err != nil {
			return http.StatusUnprocessableEntity, "", err
		}
		project = found
	}
	if model == "" {
		model = "gemini-2.5-pro"
	}
	request := map[string]any{
		"contents": []any{map[string]any{
			"role":  "user",
			"parts": []any{map[string]any{"text": user}},
		}},
	}
	if system != "" {
		request["systemInstruction"] = map[string]any{
			"parts": []any{map[string]any{"text": system}},
		}
	}
	envelope := map[string]any{
		"project":     project,
		"requestId":   randomID(),
		"model":       model,
		"userAgent":   "antigravity",
		"requestType": "agent",
		"request":     request,
	}
	raw, _ := json.Marshal(envelope)
	var last error
	for _, host := range antigravityHosts {
		status, text, err := postAntigravity(ctx, host+"/v1internal:streamGenerateContent?alt=sse", token, raw)
		if err == nil && status < 400 {
			return status, text, nil
		}
		last = err
		if status == 401 || status == 403 {
			return status, "", err
		}
	}
	if last == nil {
		last = fmt.Errorf("antigravity did not return a reply")
	}
	return http.StatusBadGateway, "", last
}

func postAntigravity(ctx context.Context, endpoint, token string, raw []byte) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "antigravity/1.0")
	resp, err := httpClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	delta := cumulativeLineDelta(geminiText)
	body := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) { emitDelta(ctx, delta(line)) })
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("antigravity returned HTTP %d: %s", resp.StatusCode, clip(body))
	}
	return resp.StatusCode, geminiText(body), nil
}

func loadProject(ctx context.Context, token string) (string, error) {
	raw := []byte(`{"metadata":{"ideType":9,"pluginType":2,"platform":3}}`)
	for _, host := range antigravityHosts {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/v1internal:loadCodeAssist", bytes.NewReader(raw))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := httpClient().Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			continue
		}
		if id := findProject(body); id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("antigravity needs a Cloud Code project id. Save it as project_id in the token JSON, or sign in again after the Google account has a project")
}

func projectID(secret string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		return ""
	}
	for _, key := range []string{"project_id", "projectId", "project"} {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func findProject(body []byte) string {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	return findStringKey(doc, "clouedProjectId", "project")
}

func findStringKey(value any, keys ...string) string {
	switch typed := value.(type) {
	case map[string]any:
		for _, key := range keys {
			if text, ok := typed[key].(string); ok && text != "" && !strings.Contains(text, " ") {
				if key == "id" && len(text) < 4 {
					continue
				}
				if key == "id" {
					continue
				}
				return text
			}
		}
		for _, child := range typed {
			if found := findStringKey(child, keys...); found != "" {
				return found
			}
		}
	case []any:
		for _, child := range typed {
			if found := findStringKey(child, keys...); found != "" {
				return found
			}
		}
	}
	return ""
}

func geminiText(body []byte) string {
	var out strings.Builder
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
		if line == "" || line == "[DONE]" || line[0] != '{' {
			continue
		}
		var doc any
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		out.WriteString(partText(doc))
	}
	if out.Len() == 0 && len(body) > 0 && body[0] == '{' {
		var doc any
		if json.Unmarshal(body, &doc) == nil {
			out.WriteString(partText(doc))
		}
	}
	return out.String()
}

func partText(value any) string {
	var out strings.Builder
	switch typed := value.(type) {
	case map[string]any:
		if text, ok := typed["text"].(string); ok {
			out.WriteString(text)
		}
		for key, child := range typed {
			if key == "text" {
				continue
			}
			out.WriteString(partText(child))
		}
	case []any:
		for _, child := range typed {
			out.WriteString(partText(child))
		}
	}
	return out.String()
}
