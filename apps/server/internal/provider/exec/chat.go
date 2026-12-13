// Package exec speaks the private provider protocols OmniRoute implements
// outside OpenAI chat: Cursor's Connect protobuf RPC, Kiro and Amazon Q
// EventStream, Antigravity's Cloud Code Assist call, and the web-login
// providers whose HTTP shape is stable. Field layouts and endpoints follow
// OmniRoute (MIT). See THIRD_PARTY_NOTICES.md.
package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// Result is a finished chat turn translated into assistant text.
type Result struct {
	Status int
	Text   string
}

var (
	tripMu sync.RWMutex
	trip   http.RoundTripper
)

// SetRoundTripper replaces the HTTP transport. Tests use it. A nil value
// restores the default client.
func SetRoundTripper(next http.RoundTripper) {
	tripMu.Lock()
	trip = next
	tripMu.Unlock()
}

func httpClient() *http.Client {
	tripMu.RLock()
	current := trip
	tripMu.RUnlock()
	if current != nil {
		return &http.Client{Transport: current}
	}
	return &http.Client{Transport: http.DefaultTransport}
}

// Chat runs one provider executor. slug is the catalog id.
func Chat(ctx context.Context, slug, model, secret string, body []byte) (Result, error) {
	var status int
	var text string
	var err error
	switch slug {
	case "cursor", "cursor-api":
		status, text, err = cursorChat(ctx, model, secret, body)
	case "kiro", "amazon-q":
		status, text, err = kiroChat(ctx, model, secret, body)
	case "antigravity", "agy":
		status, text, err = antigravityChat(ctx, model, secret, body)
	case "grok-web":
		status, text, err = grokWeb(ctx, model, secret, body)
	case "deepseek-web":
		status, text, err = deepseekWeb(ctx, model, secret, body)
	case "claude-web":
		status, text, err = claudeWeb(ctx, model, secret, body)
	case "t3-web":
		status, text, err = t3Web(ctx, model, secret, body)
	default:
		return Result{}, fmt.Errorf("no executor for %s", slug)
	}
	if err != nil && status == 0 {
		status = http.StatusBadGateway
	}
	return Result{Status: status, Text: text}, err
}

func accessToken(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if !strings.HasPrefix(secret, "{") {
		return secret
	}
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		return secret
	}
	for _, key := range []string{"access_token", "accessToken", "token", "api_key", "apiKey"} {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return secret
}

func chatText(body []byte) (user, system string) {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "", ""
	}
	var users []string
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		switch message.Role {
		case "system":
			if system != "" {
				system += "\n"
			}
			system += text
		case "user":
			if text != "" {
				users = append(users, text)
			}
		}
	}
	return strings.Join(users, "\n\n"), system
}

func messageText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var out []string
		for _, part := range parts {
			if part.Text != "" {
				out = append(out, part.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

func clip(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 280 {
		return text[:280]
	}
	return text
}

func webClient() *http.Client {
	tripMu.RLock()
	current := trip
	tripMu.RUnlock()
	if current != nil {
		return &http.Client{Transport: current}
	}
	return chromeHTTPClient()
}

func cookieHeader(secret string) string {
	secret = strings.TrimSpace(accessToken(secret))
	if secret == "" {
		return ""
	}
	if strings.Contains(secret, "=") {
		return secret
	}
	return "sessionKey=" + secret
}
