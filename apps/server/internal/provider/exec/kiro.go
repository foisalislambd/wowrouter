package exec

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Kiro and Amazon Q share generateAssistantResponse. The body is the
// conversationState OmniRoute's openai-to-kiro translator builds. The
// response is AWS EventStream; assistant text is assistantResponseEvent.content.

func kiroChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("kiro needs an access token")
	}
	user, system := chatText(body)
	if strings.TrimSpace(user) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("kiro needs a user message")
	}
	content := "[Context: Current time is " + time.Now().UTC().Format(time.RFC3339) + "]\n\n"
	if system != "" {
		content += system + "\n\n"
	}
	content += user
	if model == "" {
		model = "auto"
	}
	payload := map[string]any{
		"conversationState": map[string]any{
			"chatTriggerType": "MANUAL",
			"conversationId":  randomID(),
			"currentMessage": map[string]any{
				"userInputMessage": map[string]any{
					"content": content,
					"modelId": model,
					"origin":  "AI_EDITOR",
				},
			},
			"history": []any{},
		},
	}
	if arn := profileArn(secret); arn != "" {
		payload["profileArn"] = arn
	}
	raw, _ := json.Marshal(payload)
	hosts := []string{
		"https://codewhisperer.us-east-1.amazonaws.com/generateAssistantResponse",
		"https://q.us-east-1.amazonaws.com/generateAssistantResponse",
	}
	var lastStatus int
	var lastBody []byte
	for _, endpoint := range hosts {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("x-amzn-codewhisperer-optout", "true")
		req.Header.Set("Amz-Sdk-Request", "attempt=1; max=3")
		req.Header.Set("Amz-Sdk-Invocation-Id", randomID())
		resp, err := httpClient().Do(req)
		if err != nil {
			return 0, "", err
		}
		lastBody = streamChunks(ctx, resp.Body, resp.StatusCode, 8<<20, kiroText)
		resp.Body.Close()
		lastStatus = resp.StatusCode
		if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
			continue
		}
		if resp.StatusCode >= 400 {
			return resp.StatusCode, "", fmt.Errorf("kiro returned HTTP %d: %s", resp.StatusCode, clip(lastBody))
		}
		return resp.StatusCode, kiroText(lastBody), nil
	}
	return lastStatus, "", fmt.Errorf("kiro returned HTTP %d: %s", lastStatus, clip(lastBody))
}

func kiroText(body []byte) string {
	var out strings.Builder
	for _, payload := range eventPayloads(body) {
		out.WriteString(assistantContent(payload))
	}
	if out.Len() == 0 {
		out.WriteString(assistantContent(body))
	}
	return out.String()
}

func assistantContent(payload []byte) string {
	var doc any
	if json.Unmarshal(payload, &doc) != nil {
		return ""
	}
	var text strings.Builder
	walkContent(doc, &text)
	return text.String()
}

func walkContent(value any, text *strings.Builder) {
	switch typed := value.(type) {
	case map[string]any:
		if event, ok := typed["assistantResponseEvent"].(map[string]any); ok {
			if content, ok := event["content"].(string); ok {
				text.WriteString(content)
			}
			return
		}
		if content, ok := typed["content"].(string); ok {
			text.WriteString(content)
			return
		}
		for _, child := range typed {
			walkContent(child, text)
		}
	case []any:
		for _, child := range typed {
			walkContent(child, text)
		}
	}
}

func eventPayloads(body []byte) [][]byte {
	var out [][]byte
	for len(body) >= 16 {
		total := int(binary.BigEndian.Uint32(body[0:4]))
		headersLen := int(binary.BigEndian.Uint32(body[4:8]))
		if total < 16 || total > len(body) {
			return out
		}
		start := 12 + headersLen
		end := total - 4
		if start >= 0 && start <= end && end <= total {
			out = append(out, append([]byte(nil), body[start:end]...))
		}
		body = body[total:]
	}
	return out
}

func profileArn(secret string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		return ""
	}
	for _, key := range []string{"profileArn", "profile_arn"} {
		if value, ok := doc[key].(string); ok {
			return value
		}
	}
	return ""
}
