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

const (
	grokChatURL     = "https://grok.com/rest/app-chat/conversations/new"
	deepseekBase    = "https://chat.deepseek.com/api"
	claudeAPI       = "https://claude.ai/api"
	t3ChatURL       = "https://t3.chat/api/chat"
	chromeUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

func grokWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	user, system := chatText(body)
	message := user
	if system != "" {
		message = system + "\n\n" + user
	}
	if strings.TrimSpace(message) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("grok web needs a user message")
	}
	mode := "expert"
	if strings.Contains(strings.ToLower(model), "fast") {
		mode = "fast"
	}
	payload := map[string]any{
		"temporary":       true,
		"modeId":          mode,
		"message":         message,
		"fileAttachments": []any{}, "imageAttachments": []any{},
		"disableSearch": false, "enableImageGeneration": false,
		"disableMemory": true, "isAsyncChat": false, "isReasoning": false,
		"sendFinalMetadata": true,
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, grokChatURL, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, "https://grok.com")
	req.Header.Set("Cookie", cookieHeader(secret))
	return readWebKeys(req, "token", "message")
}

func grokText(body []byte) string {
	var out strings.Builder
	collectKey(body, "token", &out)
	if out.Len() == 0 {
		collectKey(body, "message", &out)
	}
	return out.String()
}

func deepseekWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("deepseek web needs the session token")
	}
	user, system := chatText(body)
	prompt := user
	if system != "" {
		prompt = system + "\n\n" + user
	}
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("deepseek web needs a user message")
	}
	session, err := deepseekJSON(ctx, token, deepseekBase+"/v0/chat_session/create", []byte(`{}`))
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	sessionID := dig(session, "chat_session", "id")
	if sessionID == "" {
		sessionID = dig(session, "id")
	}
	challengeDoc, err := deepseekJSON(ctx, token, deepseekBase+"/v0/chat/create_pow_challenge", []byte(`{"target_path":"/api/v0/chat/completion"}`))
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	challenge := mapAt(challengeDoc, "challenge")
	if challenge == nil {
		challenge = challengeDoc
	}
	algorithm, _ := challenge["algorithm"].(string)
	digest, _ := challenge["challenge"].(string)
	salt, _ := challenge["salt"].(string)
	signature, _ := challenge["signature"].(string)
	target, _ := challenge["target_path"].(string)
	if target == "" {
		target = "/api/v0/chat/completion"
	}
	difficulty := intFrom(challenge["difficulty"])
	expire := int64(intFrom(challenge["expire_at"]))
	answer, err := solveDeepSeekPow(salt, expire, digest, difficulty)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	completion, _ := json.Marshal(map[string]any{
		"chat_session_id":   sessionID,
		"parent_message_id": nil,
		"model_type":        deepseekModel(model),
		"prompt":            prompt,
		"ref_file_ids":      []any{},
		"thinking_enabled":  false,
		"search_enabled":    false,
		"preempt":           false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deepseekBase+"/v0/chat/completion", bytes.NewReader(completion))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", chromeUserAgent)
	req.Header.Set("X-Ds-Pow-Response", powAnswer(algorithm, digest, salt, signature, target, expire, answer))
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
		var delta strings.Builder
		collectKey([]byte(line), "content", &delta)
		emitDelta(ctx, delta.String())
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("deepseek web returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	var text strings.Builder
	collectKey(raw, "content", &text)
	return resp.StatusCode, text.String(), nil
}

func deepseekModel(model string) string {
	if strings.Contains(strings.ToLower(model), "reasoner") || strings.Contains(strings.ToLower(model), "think") {
		return "reasoner"
	}
	return "deepseek"
}

func deepseekJSON(ctx context.Context, token, endpoint string, body []byte) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", chromeUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("deepseek web returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil, fmt.Errorf("deepseek web returned a non-JSON body")
	}
	if biz := mapAt(doc, "biz_data"); biz != nil {
		return biz, nil
	}
	if data, ok := doc["data"].(map[string]any); ok {
		if biz := mapAt(data, "biz_data"); biz != nil {
			return biz, nil
		}
		return data, nil
	}
	return doc, nil
}

func claudeWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	user, _ := chatText(body)
	if strings.TrimSpace(user) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("claude web needs a user message")
	}
	if model == "" {
		model = "claude-sonnet-4-5"
	}
	org, err := claudeOrg(ctx, secret)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	payload := map[string]any{
		"prompt": user, "model": model, "timezone": "UTC", "locale": "en-US",
		"tools": []any{}, "files": []any{}, "sync_sources": []any{},
		"rendering_mode": "messages", "thinking_mode": "off", "effort": "low",
		"turn_message_uuids": map[string]string{
			"human_message_uuid":     randomID(),
			"assistant_message_uuid": randomID(),
		},
		"create_conversation_params": map[string]any{
			"name": "", "model": model, "is_temporary": true,
		},
	}
	raw, _ := json.Marshal(payload)
	endpoint := claudeAPI + "/organizations/" + org + "/chat_conversations/" + randomID() + "/completion"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, "https://claude.ai")
	req.Header.Set("Cookie", cookieHeader(secret))
	return readWebKeys(req, "completion", "text")
}

func claudeOrg(ctx context.Context, secret string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeAPI+"/organizations", nil)
	if err != nil {
		return "", err
	}
	browserHeaders(req, "https://claude.ai")
	req.Header.Set("Cookie", cookieHeader(secret))
	resp, err := webClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("claude web returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	var list []map[string]any
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		if id, ok := list[0]["uuid"].(string); ok && id != "" {
			return id, nil
		}
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		if id, ok := doc["uuid"].(string); ok && id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("claude web did not return an organization id")
}

func t3Web(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	if model == "" {
		model = "gpt-4o"
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return http.StatusBadRequest, "", fmt.Errorf("t3 web needs a chat body")
	}
	doc["model"] = model
	doc["stream"] = false
	raw, _ := json.Marshal(doc)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t3ChatURL, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, "https://t3.chat")
	req.Header.Set("Cookie", cookieHeader(secret))
	return readWeb(req, openAIText)
}

func browserHeaders(req *http.Request, origin string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", chromeUserAgent)
	req.Header.Set("Sec-Ch-Ua", `"Google Chrome";v="131", "Chromium";v="131", "Not_A Brand";v="24"`)
	req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	req.Header.Set("Sec-Ch-Ua-Platform", `"Linux"`)
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
}

func readWeb(req *http.Request, parse func([]byte) string) (int, string, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	ctx := req.Context()
	delta := cumulativeLineDelta(parse)
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
		emitDelta(ctx, delta(line))
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("%s returned HTTP %d: %s", req.URL.Host, resp.StatusCode, clip(raw))
	}
	return resp.StatusCode, parse(raw), nil
}

func openAIText(body []byte) string {
	var out strings.Builder
	var doc map[string]any
	if json.Unmarshal(bytes.TrimSpace(body), &doc) == nil {
		if choices, ok := doc["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if message, ok := choice["message"].(map[string]any); ok {
					if content, ok := message["content"].(string); ok {
						return content
					}
				}
			}
		}
	}
	collectKey(body, "content", &out)
	return out.String()
}

func collectKey(body []byte, key string, out *strings.Builder) {
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "data:")
		line = strings.TrimSpace(line)
		if line == "" || line == "[DONE]" || line[0] != '{' && line[0] != '[' {
			continue
		}
		var doc any
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		writeKey(doc, key, out)
	}
}

func writeKey(value any, key string, out *strings.Builder) {
	switch typed := value.(type) {
	case map[string]any:
		if text, ok := typed[key].(string); ok {
			out.WriteString(text)
		}
		for _, child := range typed {
			writeKey(child, key, out)
		}
	case []any:
		for _, child := range typed {
			writeKey(child, key, out)
		}
	}
}

func mapAt(doc map[string]any, key string) map[string]any {
	if doc == nil {
		return nil
	}
	child, _ := doc[key].(map[string]any)
	return child
}

func dig(doc map[string]any, keys ...string) string {
	var current any = doc
	for _, key := range keys {
		mapped, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = mapped[key]
	}
	text, _ := current.(string)
	return text
}

func intFrom(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	default:
		return 0
	}
}

// readWebKeys streams an NDJSON/SSE chat response, emitting the primary
// key's deltas as lines arrive. The fallback key is only used when the
// primary never appears, so it is held until EOF (then emitted whole).
func readWebKeys(req *http.Request, primary, fallback string) (int, string, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	ctx := req.Context()
	sawPrimary := false
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
		var delta strings.Builder
		collectKey([]byte(line), primary, &delta)
		if delta.Len() > 0 {
			sawPrimary = true
			emitDelta(ctx, delta.String())
		}
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("%s returned HTTP %d: %s", req.URL.Host, resp.StatusCode, clip(raw))
	}
	var out strings.Builder
	collectKey(raw, primary, &out)
	if out.Len() == 0 {
		collectKey(raw, fallback, &out)
		if !sawPrimary {
			emitDelta(ctx, out.String())
		}
	}
	return resp.StatusCode, out.String(), nil
}
