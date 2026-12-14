// Package exec speaks the private provider protocols OmniRoute implements
// outside OpenAI chat: Cursor's Connect protobuf RPC, Kiro and Amazon Q
// EventStream, Antigravity's Cloud Code Assist call, and the web-login
// providers whose HTTP shape is stable. Field layouts and endpoints follow
// OmniRoute (MIT). See THIRD_PARTY_NOTICES.md.
package exec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Result is a finished chat turn translated into assistant text.
type Result struct {
	Status int
	Text   string
	// UpdatedSecret, when set, is a rotated credential the caller must
	// persist back to the stored account (copilot-m365 refresh rotation).
	UpdatedSecret string
	// ToolCalls holds emulated function calls parsed from the reply text
	// when the request carried tools (see stream.go). Text has the
	// <tool_call> blocks removed in that case.
	ToolCalls []ToolCall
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
		return &http.Client{Transport: current, CheckRedirect: redirectGuard}
	}
	return &http.Client{Transport: http.DefaultTransport, CheckRedirect: redirectGuard}
}

// redirectGuard bounds executor redirects: at most 5, never https ->
// http, never to a private/loopback/link-local literal unless the
// original target was one, and credential headers are stripped when
// the host changes (Go only strips Authorization/Cookie itself, not
// x-api-key and friends).
func redirectGuard(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if len(via) == 0 {
		return nil
	}
	orig := via[0].URL
	if orig.Scheme == "https" && req.URL.Scheme != "https" {
		return errors.New("refusing redirect from https to an insecure URL")
	}
	if isPrivateLiteral(req.URL) && !isPrivateLiteral(orig) {
		return errors.New("refusing redirect to a private address")
	}
	if !sameHostPort(orig, req.URL) {
		for name := range req.Header {
			lower := strings.ToLower(name)
			if lower == "authorization" || lower == "cookie" ||
				strings.Contains(lower, "api-key") || strings.Contains(lower, "apikey") ||
				strings.Contains(lower, "token") || strings.Contains(lower, "secret") ||
				lower == "x-key" || lower == "xi-api-key" {
				req.Header.Del(name)
			}
		}
	}
	return nil
}

func sameHostPort(a, b *url.URL) bool {
	return strings.EqualFold(a.Hostname(), b.Hostname()) && effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func isPrivateLiteral(u *url.URL) bool {
	ip := net.ParseIP(u.Hostname())
	if ip == nil {
		return strings.EqualFold(u.Hostname(), "localhost")
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

type providerBaseURLKey struct{}

// WithProviderBaseURL attaches the operator-configured provider base URL
// (the panel's Base URL field, already validated on save) to ctx.
// Executors whose upstream host is operator-configurable — GitLab Duo
// self-hosted instances — read it as their instance root when the
// credential JSON and environment do not name one.
func WithProviderBaseURL(ctx context.Context, baseURL string) context.Context {
	return context.WithValue(ctx, providerBaseURLKey{}, strings.TrimSpace(baseURL))
}

func providerBaseURL(ctx context.Context) string {
	baseURL, _ := ctx.Value(providerBaseURLKey{}).(string)
	return baseURL
}

// Chat runs one provider executor. slug is the catalog id.
func Chat(ctx context.Context, slug, model, secret string, body []byte) (Result, error) {
	body, allowedTools := prepareToolEmulation(body)
	result, err := chatDispatch(ctx, slug, model, secret, body)
	if err == nil && allowedTools != nil {
		if calls, cleaned := parseToolCalls(result.Text, allowedTools); len(calls) > 0 {
			result.ToolCalls = calls
			result.Text = cleaned
		}
	}
	return result, err
}

func chatDispatch(ctx context.Context, slug, model, secret string, body []byte) (Result, error) {
	var status int
	var text string
	var err error
	var updatedSecret string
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
	case "adapta-web", "adp-web":
		status, text, err = adaptaWeb(ctx, model, secret, body)
	case "blackbox-web", "bb-web":
		status, text, err = blackboxWeb(ctx, model, secret, body)
	case "chatplayground", "cpl":
		status, text, err = chatplaygroundWeb(ctx, model, secret, body)
	case "command-code", "cmd":
		status, text, err = commandCodeWeb(ctx, model, secret, body)
	case "conol-web":
		status, text, err = conolWeb(ctx, model, secret, body)
	case "copilot-m365-web":
		var updated string
		status, text, updated, err = copilotM365WebUpdated(ctx, model, secret, body)
		updatedSecret = updated
	case "devin-desktop":
		status, text, err = devinDesktopWeb(ctx, model, secret, body)
	case "doubao-web":
		status, text, err = doubaoWeb(ctx, model, secret, body)
	case "huggingchat":
		status, text, err = huggingchatWeb(ctx, model, secret, body)
	case "hyperagent":
		status, text, err = hyperagentWeb(ctx, model, secret, body)
	case "inner-ai":
		status, text, err = innerAIWeb(ctx, model, secret, body)
	case "kimi-web":
		status, text, err = kimiWeb(ctx, model, secret, body)
	case "lmarena":
		status, text, err = lmarenaWeb(ctx, model, secret, body)
	case "maxai":
		status, text, err = maxaiWeb(ctx, model, secret, body)
	case "muse-spark-web":
		status, text, err = museSparkWeb(ctx, model, secret, body)
	case "notion-web":
		status, text, err = notionWeb(ctx, model, secret, body)
	case "notrack-web":
		status, text, err = notrackWeb(ctx, model, secret, body)
	case "perplexity-web":
		status, text, err = perplexityWeb(ctx, model, secret, body)
	case "poe-web":
		status, text, err = poeWeb(ctx, model, secret, body)
	case "promptql":
		status, text, err = promptqlWeb(ctx, model, secret, body)
	case "syntx":
		status, text, err = syntxWeb(ctx, model, secret, body)
	case "tencent-aistudio-web":
		status, text, err = tencentAIStudioWeb(ctx, model, secret, body)
	case "tinycms-web":
		status, text, err = tinycmsWeb(ctx, model, secret, body)
	case "twinmind":
		status, text, err = twinmindWeb(ctx, model, secret, body)
	case "uc":
		status, text, err = ucWeb(ctx, model, secret, body)
	case "v0-vercel-web":
		status, text, err = v0Web(ctx, model, secret, body)
	case "venice-web":
		status, text, err = veniceWeb(ctx, model, secret, body)
	case "veoaifree-web":
		status, text, err = veoaifreeWeb(ctx, model, secret, body)
	case "yuanbao-web":
		status, text, err = yuanbaoWeb(ctx, model, secret, body)
	case "zai-web":
		status, text, err = zaiWeb(ctx, model, secret, body)
	case "zed-hosted":
		status, text, err = zedHosted(ctx, model, secret, body)
	case "gemini-web":
		status, text, err = geminiWeb(ctx, model, secret, body)
	case "chatgpt-web":
		status, text, err = chatGPTWeb(ctx, model, secret, body)
	case "chatgpt-web-codex":
		status, text, err = chatGPTWebCodex(ctx, model, secret, body)
	case "cloudflare-playground":
		status, text, err = cloudflarePlayground(ctx, model, secret, body)
	case "auggie":
		status, text, err = auggieChat(ctx, model, secret, body)
	case "codex-app-server":
		status, text, err = codexAppChat(ctx, model, secret, body)
	case "devin-cli":
		status, text, err = devinChat(ctx, model, secret, body)
	case "devin-cli-agentic":
		status, text, err = devinAgenticChat(ctx, model, secret, body)
	case "zcode":
		status, text, err = zcodeChat(ctx, model, secret, body)
	case "qwenwork", "qwenwork-enterprise":
		status, text, err = qwenworkChat(ctx, slug, model, secret, body)
	case "replicate":
		status, text, err = replicateChat(ctx, model, secret, body)
	case "nlpcloud":
		status, text, err = nlpcloudChat(ctx, model, secret, body)
	case "oneminai":
		status, text, err = oneminaiChat(ctx, model, secret, body)
	case "trae":
		status, text, err = traeChat(ctx, model, secret, body)
	case "freebuff":
		status, text, err = freebuffChat(ctx, model, secret, body)
	case "kie":
		status, text, err = kieChat(ctx, model, secret, body)
	case "qoder":
		status, text, err = qoderChat(ctx, model, secret, body)
	case "dario":
		status, text, err = darioChat(ctx, model, secret, body)
	case "grok-cli":
		status, text, err = grokCLIChat(ctx, model, secret, body)
	case "minimax-code", "mmcode":
		status, text, err = minimaxCodeChat(ctx, model, secret, body)
	case "gitlab", "gitlab-duo":
		status, text, err = gitlabChat(ctx, model, secret, body)
	case "renderhour", "adobe-firefly":
		return Result{Status: http.StatusBadRequest}, fmt.Errorf(
			"%s is a media-generation provider and does not support chat completions. Use POST /v1/images/generations (or /v1/videos/generations for renderhour)", slug)
	case "zed":
		return Result{Status: http.StatusBadRequest}, fmt.Errorf(
			"zed is a credential-import provider, not a chat provider. Use POST /api/providers/zed/discover then /api/providers/zed/import to save its keychain keys on their own providers")
	default:
		return Result{}, fmt.Errorf("no executor for %s", slug)
	}
	if err != nil && status == 0 {
		status = http.StatusBadGateway
	}
	return Result{Status: status, Text: text, UpdatedSecret: updatedSecret}, err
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
		return &http.Client{Transport: current, CheckRedirect: redirectGuard}
	}
	base := chromeHTTPClient()
	return &http.Client{Transport: base.Transport, Timeout: base.Timeout, CheckRedirect: redirectGuard}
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
