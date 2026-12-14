package exec

// Web-session executors for Arena (lmarena), MaxAI (maxai) and Meta AI
// Muse Spark (muse-spark-web). Request shapes, endpoints and stream
// formats follow OmniRoute's executors for the same providers (MIT);
// see THIRD_PARTY_NOTICES.md. None of these has a public API: each one
// replays the provider's own web-app protocol with a credential the user
// captured from a signed-in browser session, and each fails with a
// concrete re-capture instruction when that credential is missing,
// expired, or stopped by a bot check instead of faking a reply.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Shared helpers (b1-prefixed: sibling web_b*.go files land in this package)
// ---------------------------------------------------------------------------

type b1Message struct {
	Role      string
	Text      string
	Parts     []map[string]any // raw content parts, nil for string content
	ToolCalls []map[string]any
	ToolID    string
}

func b1Messages(body []byte) []b1Message {
	var doc struct {
		Messages []struct {
			Role      string           `json:"role"`
			Content   json.RawMessage  `json:"content"`
			ToolCalls []map[string]any `json:"tool_calls"`
			ToolID    string           `json:"tool_call_id"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	out := make([]b1Message, 0, len(doc.Messages))
	for _, m := range doc.Messages {
		msg := b1Message{Role: m.Role, ToolCalls: m.ToolCalls, ToolID: m.ToolID}
		if msg.Role == "" {
			msg.Role = "user"
		}
		if msg.Role == "developer" {
			msg.Role = "system"
		}
		var text string
		if json.Unmarshal(m.Content, &text) == nil {
			msg.Text = text
		} else {
			var parts []map[string]any
			if json.Unmarshal(m.Content, &parts) == nil {
				msg.Parts = parts
				var texts []string
				for _, part := range parts {
					kind, _ := part["type"].(string)
					if kind == "text" || kind == "input_text" || kind == "" {
						if t, ok := part["text"].(string); ok && t != "" {
							texts = append(texts, t)
						}
					}
				}
				msg.Text = strings.Join(texts, "\n")
			}
		}
		out = append(out, msg)
	}
	return out
}

// b1SecretFields flattens a JSON secret (top level plus a nested
// providerSpecificData object) into string fields. A non-JSON secret
// yields an empty map; callers then treat the raw secret as the cookie
// or token itself.
func b1SecretFields(secret string) map[string]string {
	fields := map[string]string{}
	secret = strings.TrimSpace(secret)
	if !strings.HasPrefix(secret, "{") {
		return fields
	}
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		return fields
	}
	var add func(map[string]any)
	add = func(m map[string]any) {
		for key, value := range m {
			switch v := value.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					if _, exists := fields[key]; !exists {
						fields[key] = strings.TrimSpace(v)
					}
				}
			case float64:
				if _, exists := fields[key]; !exists {
					fields[key] = strconv.FormatInt(int64(v), 10)
				}
			case map[string]any:
				if key == "providerSpecificData" {
					add(v)
				}
			}
		}
	}
	add(doc)
	return fields
}

func b1Field(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(fields[key]); value != "" {
			return value
		}
	}
	return ""
}

func b1UUID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return b1FormatUUID(buf)
}

// b1UUIDv7 is a time-ordered UUID, the shape Arena's web client sends
// for evaluation and message ids.
func b1UUIDv7() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	ms := uint64(time.Now().UnixMilli())
	buf[0] = byte(ms >> 40)
	buf[1] = byte(ms >> 32)
	buf[2] = byte(ms >> 24)
	buf[3] = byte(ms >> 16)
	buf[4] = byte(ms >> 8)
	buf[5] = byte(ms)
	buf[6] = (buf[6] & 0x0f) | 0x70
	buf[8] = (buf[8] & 0x3f) | 0x80
	return b1FormatUUID(buf)
}

func b1FormatUUID(buf [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

var b1UUIDRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// b1Do performs req through the web client (Chrome TLS fingerprint in
// production, the SetRoundTripper fixture in tests) and reads the body.
func b1Do(req *http.Request, limit int64) (int, http.Header, []byte, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw := streamDoBody(req.Context(), resp.Body, resp.StatusCode, limit)
	return resp.StatusCode, resp.Header, raw, nil
}

func b1PostJSON(ctx context.Context, endpoint string, payload any, setHeaders func(*http.Request)) (int, http.Header, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, nil, err
	}
	if setHeaders != nil {
		setHeaders(req)
	}
	return b1Do(req, 8<<20)
}

// ---------------------------------------------------------------------------
// Arena (lmarena) — arena.ai create-evaluation, session cookie auth
// ---------------------------------------------------------------------------

const (
	b1ArenaBase      = "https://arena.ai"
	b1ArenaStreamURL = b1ArenaBase + "/nextjs-api/stream/create-evaluation"
	b1ArenaAuthName  = "arena-auth-prod-v1"
)

// b1ArenaCookie resolves the Cookie header from the stored secret: a
// JSON secret may carry cookie/apiKey plus optional recaptchaV3Token and
// cx fields; a bare secret is the cookie line itself (or just the
// arena-auth-prod-v1 value). Supabase SSR splits the auth cookie into
// arena-auth-prod-v1.0/.1/... chunks; Arena's API wants them rejoined
// into the single cookie, other cookies (cf_clearance, __cf_bm) kept.
func b1ArenaCookie(secret string, fields map[string]string) string {
	raw := b1Field(fields, "cookie", "apiKey", "api_key", "accessToken", "access_token", "token")
	if raw == "" && !strings.HasPrefix(strings.TrimSpace(secret), "{") {
		raw = strings.TrimSpace(secret)
	}
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "Cookie:"))
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "=") {
		raw = b1ArenaAuthName + "=" + raw
	}
	type pair struct{ name, value string }
	var pairs []pair
	for _, part := range strings.Split(raw, ";") {
		eq := strings.Index(part, "=")
		if eq < 0 {
			continue
		}
		name := strings.TrimSpace(part[:eq])
		if name != "" {
			pairs = append(pairs, pair{name, strings.TrimSpace(part[eq+1:])})
		}
	}
	for _, p := range pairs {
		if p.name == b1ArenaAuthName && p.value != "" {
			return raw
		}
	}
	chunks := map[int]string{}
	for _, p := range pairs {
		if rest, ok := strings.CutPrefix(p.name, b1ArenaAuthName+"."); ok {
			if idx, err := strconv.Atoi(rest); err == nil {
				chunks[idx] = p.value
			}
		}
	}
	var joined strings.Builder
	for i := 0; ; i++ {
		value, ok := chunks[i]
		if !ok {
			break
		}
		joined.WriteString(value)
	}
	if joined.Len() == 0 {
		return raw
	}
	parts := []string{b1ArenaAuthName + "=" + joined.String()}
	for _, p := range pairs {
		if p.name != b1ArenaAuthName && !strings.HasPrefix(p.name, b1ArenaAuthName+".") {
			parts = append(parts, p.name+"="+p.value)
		}
	}
	return strings.Join(parts, "; ")
}

func b1ArenaModelID(model string) string {
	name := strings.TrimSpace(model)
	for _, prefix := range []string{"lmarena/", "lma/", "arena/"} {
		if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			name = strings.TrimSpace(name[len(prefix):])
			break
		}
	}
	if b1UUIDRe.MatchString(name) {
		return name
	}
	if id, ok := b1ArenaModels[strings.ToLower(name)]; ok {
		return id
	}
	return name
}

// b1ArenaPrompt folds the transcript the way Arena's direct chat does:
// a lone user turn goes verbatim, anything else is role-labelled.
func b1ArenaPrompt(messages []b1Message) string {
	var rendered []string
	nonEmpty := 0
	var only b1Message
	for _, m := range messages {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			continue
		}
		nonEmpty++
		only = m
		label := "User"
		switch m.Role {
		case "system":
			label = "System"
		case "assistant":
			label = "Assistant"
		}
		rendered = append(rendered, label+": "+text)
	}
	if nonEmpty == 1 && only.Role == "user" {
		return strings.TrimSpace(only.Text)
	}
	return strings.Join(rendered, "\n\n")
}

// b1ArenaText parses Arena's AI-SDK style stream: lines like
// a0:"delta" (text), ag:"..." (thinking, dropped), ae:"..." / a3:...
// (error), ad:{...} (done), a2:... (heartbeat); the participant prefix
// (a/b) is optional and a "data: " SSE prefix may precede each line.
func b1ArenaText(raw []byte) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "ae:") || strings.HasPrefix(line, "be:") {
			return out.String(), fmt.Errorf("arena stream error: %s", b1ArenaValue(line[3:], "error", "message"))
		}
		payload := line
		if len(payload) >= 2 && (payload[0] == 'a' || payload[0] == 'b') && strings.ContainsRune("023dfg", rune(payload[1])) {
			payload = payload[1:]
		}
		sep := strings.Index(payload, ":")
		if sep < 0 {
			continue
		}
		code, value := payload[:sep], payload[sep+1:]
		switch code {
		case "0":
			out.WriteString(b1ArenaValue(value, "text", "textDelta"))
		case "3":
			return out.String(), fmt.Errorf("arena stream error: %s", b1ArenaValue(value, "error", "message"))
		case "d":
			var doc map[string]any
			if json.Unmarshal([]byte(value), &doc) == nil && doc["finishReason"] == "error" {
				return out.String(), fmt.Errorf("arena stream finished with an error")
			}
			return out.String(), nil
		}
	}
	return out.String(), nil
}

func b1ArenaValue(raw string, keys ...string) string {
	raw = strings.TrimSpace(raw)
	var text string
	if json.Unmarshal([]byte(raw), &text) == nil {
		return text
	}
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) == nil {
		for _, key := range keys {
			if value, ok := doc[key].(string); ok {
				return value
			}
		}
	}
	return raw
}

func lmarenaWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	fields := b1SecretFields(secret)
	cookie := b1ArenaCookie(secret, fields)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("arena needs a session cookie: sign in at arena.ai, open DevTools > Network, and paste the full Cookie header (include arena-auth-prod-v1.0/.1 chunks and cf_clearance when present)")
	}
	prompt := b1ArenaPrompt(b1Messages(body))
	if prompt == "" {
		return http.StatusBadRequest, "", fmt.Errorf("arena needs a user message")
	}
	// Optional browser-issued reCAPTCHA v3 token, from the secret JSON
	// or the request body; null when the operator supplied none.
	var recaptcha any
	if token := b1Field(fields, "recaptchaV3Token", "recaptchaToken"); token != "" {
		recaptcha = token
	} else {
		var doc map[string]any
		if json.Unmarshal(body, &doc) == nil {
			if token, ok := doc["recaptchaV3Token"].(string); ok && strings.TrimSpace(token) != "" {
				recaptcha = strings.TrimSpace(token)
			} else if token, ok := doc["recaptchaToken"].(string); ok && strings.TrimSpace(token) != "" {
				recaptcha = strings.TrimSpace(token)
			}
		}
	}
	payload := map[string]any{
		"id":               b1UUIDv7(),
		"mode":             "direct-battle",
		"modelAId":         b1ArenaModelID(model),
		"userMessageId":    b1UUIDv7(),
		"modelAMessageId":  b1UUIDv7(),
		"userMessage":      map[string]any{"content": prompt, "experimental_attachments": []any{}, "metadata": map[string]any{}},
		"modality":         "chat",
		"recaptchaV3Token": recaptcha,
	}
	// cx is Arena's client-interaction telemetry blob. OmniRoute sends
	// it only when the operator captured one from a real browser; we do
	// the same rather than fabricating interaction signals.
	if cx := b1Field(fields, "cx"); cx != "" {
		payload["cx"] = cx
	}
	status, _, raw, err := b1PostJSON(withLineDelta(ctx, func(line string) string { t, _ := b1ArenaText([]byte(line)); return t }), b1ArenaStreamURL, payload, func(req *http.Request) {
		browserHeaders(req, b1ArenaBase)
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("Pragma", "no-cache")
		req.Header.Set("Cookie", cookie)
	})
	if err != nil {
		return 0, "", fmt.Errorf("arena request failed: %w", err)
	}
	lower := strings.ToLower(string(raw))
	cloudflare := strings.Contains(lower, "just a moment") || strings.Contains(lower, "cf-challenge") ||
		strings.Contains(lower, "attention required") || strings.HasPrefix(strings.TrimSpace(lower), "<!doctype")
	if status == http.StatusForbidden || cloudflare {
		return http.StatusForbidden, "", fmt.Errorf("arena blocked the request (Cloudflare/bot check, HTTP %d): paste a fresh full Cookie header from arena.ai including cf_clearance/__cf_bm, use a residential/browser-grade network, and if it persists add a browser reCAPTCHA v3 token as recaptchaV3Token in the secret JSON", status)
	}
	if status == http.StatusUnauthorized {
		return status, "", fmt.Errorf("arena rejected the session cookie (HTTP 401): it has expired — sign in at arena.ai again and re-paste the full Cookie header")
	}
	if status < 200 || status >= 300 {
		if status == http.StatusNotFound || status == http.StatusGone || status == http.StatusBadGateway {
			return status, "", fmt.Errorf("arena returned HTTP %d for model %q: the model id is unknown or retired in Arena direct chat — pick a current catalog model or paste its Arena UUID", status, model)
		}
		return status, "", fmt.Errorf("arena returned HTTP %d: %s", status, clip(raw))
	}
	text, streamErr := b1ArenaText(raw)
	if streamErr != nil {
		return http.StatusBadGateway, "", streamErr
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("arena returned an empty stream (the session may need a fresh cookie or a reCAPTCHA v3 token)")
	}
	return status, text, nil
}

// Arena direct-chat catalog id / public name / display name -> Arena
// model UUID (Text + Search rows of OmniRoute's static allowlist,
// scraped from arena.ai; image rows are not chat models).
var b1ArenaModels = map[string]string{
	"amazon.nova-pro-v1:0":                    "a14546b5-d78d-4cf6-bb61-ab5b8510a9d6",
	"claude-haiku-4-5-20251001":               "0199e8e9-01ed-73e0-96ba-cf43b286bf10",
	"claude-sonnet-5":                         "019f19f2-41f1-7c6d-9891-48d02fd9952c",
	"claude-sonnet-5-high":                    "019f19f2-41f1-7c6d-9891-48d02fd9952c",
	"claude-sonnet-5-search":                  "019f1a07-de72-7fbe-8d82-56dbd7348360",
	"deepseek-v4-pro-thinking":                "019dc1c1-c62d-7b70-85a1-e0565e29fce1",
	"dola-seed-2.0-preview-vision":            "019c6453-641a-74f8-a689-a8a67175a359",
	"ernie-5.0-preview-1220":                  "019d44f1-26da-729f-a4ea-ddddfe7b4eae",
	"gemini-2.5-pro-grounding":                "b222be23-bd55-4b20-930b-a30cc84d3afd",
	"gemini-3-flash-grounding":                "019bda1f-3abc-783f-aac0-1ee102b247ba",
	"gemini-3.1-flash-lite":                   "019f408a-186c-7f3a-9595-4e079e42a613",
	"gemini-3.1-pro-preview":                  "019c7820-5480-78b6-9fef-04c0d7004054",
	"gemini-3.6-flash":                        "019f90b1-c0ac-71ce-b295-487f261bf0f4",
	"gemma-4-26b-a4b":                         "019d2cd3-2641-7628-94bd-67ecb0a7134e",
	"gemma-4-31b":                             "019d2cd2-dd83-75ab-a421-d0ba2e22b1e3",
	"glm-5.1":                                 "019ebf6a-94d4-7649-b704-1dbbd5eb0942",
	"glm-5.2 (max)":                           "019ebf6a-94d4-7649-b704-1dbbd5eb0942",
	"glm-5v-turbo":                            "019d4a09-9651-78cb-86ea-bb0fa5ec77f4",
	"gpt-5.2-high":                            "019b1449-0313-7911-b836-419e2ed79b2e",
	"gpt-5.2-search":                          "019b1448-f74a-72de-b25d-8666618f8c5a",
	"gpt-5.4-mini-high":                       "019cfcdd-5426-777e-8314-04619cb92cc4",
	"gpt-5.4-nano-high":                       "019cfcdd-0bca-706f-92b5-a4c4cbd022d8",
	"gpt-5.5-instant":                         "019e71ea-1e1d-740f-9c2d-dab5869ff108",
	"gpt-oss-120b":                            "6ee9f901-17b5-4fbe-9cc2-13c16497c23b",
	"grok-4.3":                                "019f42aa-9c3b-76d1-8bdf-2e883b1ca227",
	"grok-4.3/search":                         "019de22d-1445-7296-9c88-a5877bc66ef8",
	"grok-4.3/text":                           "019f42aa-9c3b-76d1-8bdf-2e883b1ca227",
	"grok-4.5":                                "019f42aa-9c3b-76d1-8bdf-2e883b1ca227",
	"hunyuan-vision-1.5-thinking":             "6a3a1e04-050e-4cb4-9052-b9ac4bec0c38",
	"hy3":                                     "019f3911-ba1c-7e36-b631-01893e557290",
	"kimi-k2.6":                               "019dac54-e8a4-7c54-904a-ff0ecd82af42",
	"ling-2.5-1t":                             "019c6e76-fbbc-7e92-b0ba-784c7ef3ad8b",
	"longcat-2.0":                             "019f3a0a-bd19-7b19-9eed-a98453759b48",
	"march26-chatbot1-public":                 "019cd9e3-c3ff-7225-92f2-c392259b1fbe",
	"may26-chatbot4-public":                   "019e8ea8-2052-7f2e-b1b6-59bd94be5203",
	"mercury-2":                               "019cc65f-c1e3-7574-b332-898ab71c8211",
	"mimo-v2.5":                               "019db651-bd2f-7d80-ab12-d69c6bb623df",
	"mimo-v2.5-pro":                           "019db650-909d-7dec-8711-1907d7233cd4",
	"minimax-m3":                              "019e809d-f62d-7192-bb7f-1657e066b5f2",
	"mistral-large-3":                         "019acbac-df7c-73dc-9716-ebe040daaa4e",
	"mistral-medium-3.5":                      "019f30a4-044d-7a14-9d3b-2e7299159e36",
	"mistral-small-2603":                      "019cf983-532b-73fa-a057-7658e1e1c5ee",
	"nova-2-lite":                             "019ae300-83b7-7717-a1e0-31accd1ff6fa",
	"nvidia-nemotron-3-nano-30b-a3b-bf16":     "019b0aa7-334a-78e8-b2a8-885f31f4fc0c",
	"nvidia-nemotron-3-super-120b-a12b":       "019cd9e3-c3ff-7225-92f2-c392259b1fbe",
	"nvidia-nemotron-3-ultra-550b-a55b-nvfp4": "019e8ea8-2052-7f2e-b1b6-59bd94be5203",
	"o3-2025-04-16":                           "cb0f1e24-e8e9-4745-aabc-b926ffde7475",
	"o3-search":                               "fbe08e9a-3805-4f9f-a085-7bc38e4b51d1",
	"pteronura":                               "019d2cd2-dd83-75ab-a421-d0ba2e22b1e3",
	"qwen3.5-397b-a17b":                       "019c6918-1d2a-7e3f-88ec-ada000b6ab16",
	"qwen3.7-max":                             "019e6530-f140-77b1-b6b8-5c859829d992",
	"qwen3.7-plus":                            "019e86fe-167d-77bd-94a8-df7aee4f4551",
	"ring-2.5-1t":                             "019c6e77-1b9f-7649-9136-43d07566c6c5",
	"significant-otter":                       "019d2cd3-2641-7628-94bd-67ecb0a7134e",
	"step-3.5-flash":                          "019d22bb-fcf5-7866-9c07-de74fe05c9cc",
	"trinity-large-thinking":                  "019d50aa-447d-74d6-8661-405b4b6de5de",
}

// ---------------------------------------------------------------------------
// MaxAI (maxai) — api.maxai.me signed web-app protocol, Bearer token auth
// ---------------------------------------------------------------------------

const (
	b1MaxaiBase       = "https://api.maxai.me"
	b1MaxaiChatPath   = "/gpt/cwc/chat"
	b1MaxaiRefreshPth = "/oauth/refresh_access_token"
	b1MaxaiUploadPath = "/app/upload_document"
	b1MaxaiWebOrigin  = "https://www.maxai.co"
	b1MaxaiFirefoxUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:150.0) Gecko/20100101 Firefox/150.0"
)

// MaxAI chat models offered by the web app (all paid tiers); the first
// is the default when the caller names none.
var b1MaxaiModels = []string{
	"gpt-5.6-luna", "claude-haiku-4-5", "gemini-3-1-flash-lite",
	"grok-4-1-fast-non-reasoning", "llama-3.3-70b", "deepseek-v3.2",
	"gpt-5.6", "claude-5-sonnet", "grok-4-1-fast-reasoning",
	"gpt-5.6-thinking", "gemini-3.1-pro-preview", "grok-4.5", "deepseek-r1",
}

type b1MaxaiCred struct {
	accessToken  string
	refreshToken string
	deviceID     string
	userID       string
}

// b1MaxaiCredential reads the secret JSON minted by the MaxAI sign-in
// flow: {"accessToken","refreshToken","deviceId","userId"} (maxai-prefixed
// and snake_case spellings also accepted). The device id is bound to the
// token at mint time and folded into every request signature, so a bare
// access token alone cannot sign — that is reported, not worked around.
func b1MaxaiCredential(secret string) (b1MaxaiCred, error) {
	fields := b1SecretFields(secret)
	cred := b1MaxaiCred{
		accessToken:  b1Field(fields, "maxaiAccessToken", "accessToken", "access_token", "token", "apiKey", "api_key"),
		refreshToken: b1Field(fields, "maxaiRefreshToken", "refreshToken", "refresh_token"),
		deviceID:     strings.Trim(b1Field(fields, "maxaiDeviceId", "deviceId", "device_id"), `"`),
		userID:       b1Field(fields, "maxaiUserId", "userId", "user_id"),
	}
	if cred.accessToken == "" && !strings.HasPrefix(strings.TrimSpace(secret), "{") {
		cred.accessToken = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(secret), "Bearer "))
	}
	if cred.userID == "" {
		cred.userID = b1JWTUserID(cred.accessToken)
	}
	if cred.userID == "" {
		cred.userID = b1JWTUserID(cred.refreshToken)
	}
	if cred.deviceID == "" || cred.userID == "" || (cred.accessToken == "" && cred.refreshToken == "") {
		return cred, fmt.Errorf("maxai is not configured: the secret must be JSON with accessToken, deviceId and userId (refreshToken optional) from the MaxAI sign-in mint — a bare access token cannot sign requests because the signature is bound to the minting device")
	}
	return cred, nil
}

func b1JWTClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		if raw, err = base64.URLEncoding.DecodeString(parts[1]); err != nil {
			return nil
		}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return nil
	}
	return claims
}

func b1JWTUserID(token string) string {
	claims := b1JWTClaims(token)
	if claims == nil {
		return ""
	}
	if subject, ok := claims["subject"].(map[string]any); ok {
		if id, ok := subject["user_id"].(string); ok && id != "" {
			return id
		}
	}
	if sub, ok := claims["sub"].(string); ok {
		return sub
	}
	return ""
}

func b1JWTExpiry(token string) int64 {
	claims := b1JWTClaims(token)
	if claims == nil {
		return 0
	}
	exp, _ := claims["exp"].(float64)
	return int64(exp)
}

// --- Signing constants, extracted live from MaxAI's public JS bundle ---
//
// The X-Authorization signature is keyed by client-side constants the
// web app ships verbatim in its public bundle. Following OmniRoute,
// nothing key-shaped is hardcoded: the constants are extracted from
// www.maxai.co/app/ chunks at runtime, shape-validated, and cached in
// process. If extraction fails the request is not signed with a guess.

type b1MaxaiConstants struct {
	hmacKey    string
	aesKey     string
	docIDKey   string
	ctxKey     string
	appVersion string
}

var (
	b1MaxaiConstMu     sync.Mutex
	b1MaxaiConstCached *b1MaxaiConstants
)

func b1MaxaiResetConstants() {
	b1MaxaiConstMu.Lock()
	b1MaxaiConstCached = nil
	b1MaxaiConstMu.Unlock()
}

var (
	b1MaxaiChunkRe   = regexp.MustCompile(`/_next/static/chunks/[A-Za-z0-9/_-]+\.js`)
	b1MaxaiAppRe     = regexp.MustCompile(`(?i)/pages/_app-[a-z0-9]+\.js$`)
	b1MaxaiCandRe    = regexp.MustCompile(`(?i)/chunks/[A-Za-z0-9]+-[a-z0-9]+\.js$`)
	b1MaxaiVersionRe = regexp.MustCompile(`"(webpage_\d+\.\d+\.\d+)"`)
	b1MaxaiCtxRe     = regexp.MustCompile(`"([0-9a-f]{40})"\s*:\s*\{\s*a\s*:`)
	b1MaxaiNJRe      = regexp.MustCompile("nj\\)\\(\"([0-9a-f]+)\"\\)")
	b1MaxaiHexKeyRe  = regexp.MustCompile(`^[0-9a-f]{40,}$`)
)

func b1MaxaiFetchText(ctx context.Context, endpoint string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", b1MaxaiFirefoxUA)
	req.Header.Set("Accept", "*/*")
	status, _, raw, err := b1Do(req, 16<<20)
	if err != nil || status < 200 || status >= 300 {
		return ""
	}
	return string(raw)
}

// b1MaxaiGetter resolves a webpack export getter `Name:function(){return
// VAR}` (or arrow form) to the VAR="..." literal in the same chunk.
func b1MaxaiGetter(src, exportName string) string {
	patterns := []string{
		exportName + `\s*:\s*function\s*\(\s*\)\s*\{\s*return\s+([A-Za-z_$][\w$]*)\s*\}`,
		exportName + `\s*:\s*\(\s*\)\s*=>\s*([A-Za-z_$][\w$]*)`,
	}
	for _, pattern := range patterns {
		match := regexp.MustCompile(pattern).FindStringSubmatch(src)
		if match == nil {
			continue
		}
		assign := regexp.MustCompile(`\b` + regexp.QuoteMeta(match[1]) + `\s*=\s*"([^"]+)"`).FindStringSubmatch(src)
		if assign != nil {
			return assign[1]
		}
	}
	return ""
}

func b1MaxaiParseConstants(appChunk, signerChunk string) *b1MaxaiConstants {
	constants := &b1MaxaiConstants{
		hmacKey:  b1MaxaiGetter(appChunk, "Mn"),
		aesKey:   b1MaxaiGetter(appChunk, "Rl"),
		docIDKey: b1MaxaiGetter(appChunk, "U0"),
	}
	if match := b1MaxaiVersionRe.FindStringSubmatch(appChunk); match != nil {
		constants.appVersion = match[1]
	}
	if match := b1MaxaiCtxRe.FindStringSubmatch(signerChunk); match != nil {
		constants.ctxKey = match[1]
	}
	if !b1MaxaiHexKeyRe.MatchString(constants.hmacKey) || !b1MaxaiHexKeyRe.MatchString(constants.aesKey) ||
		!b1MaxaiHexKeyRe.MatchString(constants.ctxKey) || !b1UUIDRe.MatchString(constants.docIDKey) ||
		constants.appVersion == "" {
		return nil
	}
	return constants
}

func b1MaxaiEnsureConstants(ctx context.Context) (*b1MaxaiConstants, error) {
	b1MaxaiConstMu.Lock()
	defer b1MaxaiConstMu.Unlock()
	if b1MaxaiConstCached != nil {
		return b1MaxaiConstCached, nil
	}
	html := b1MaxaiFetchText(ctx, b1MaxaiWebOrigin+"/app/")
	if html == "" {
		return nil, fmt.Errorf("maxai signing constants unavailable: could not load %s/app/ to extract them from the public bundle", b1MaxaiWebOrigin)
	}
	var appChunk string
	var candidates []string
	seen := map[string]bool{}
	for _, path := range b1MaxaiChunkRe.FindAllString(html, -1) {
		if seen[path] {
			continue
		}
		seen[path] = true
		if b1MaxaiAppRe.MatchString(path) {
			appChunk = path
		} else if b1MaxaiCandRe.MatchString(path) {
			candidates = append(candidates, path)
		}
	}
	if appChunk == "" {
		return nil, fmt.Errorf("maxai signing constants unavailable: no pages/_app chunk referenced by %s/app/", b1MaxaiWebOrigin)
	}
	appJS := b1MaxaiFetchText(ctx, b1MaxaiWebOrigin+appChunk)
	// The signer chunk is found by content fingerprint (ctx slot plus
	// hex header-name decoders), never by its build-specific number.
	var signerJS string
	for i, candidate := range candidates {
		if i >= 80 {
			break
		}
		js := b1MaxaiFetchText(ctx, b1MaxaiWebOrigin+candidate)
		if js != "" && b1MaxaiCtxRe.MatchString(js) && b1MaxaiNJRe.MatchString(js) {
			signerJS = js
			break
		}
	}
	constants := b1MaxaiParseConstants(appJS, signerJS)
	if constants == nil {
		return nil, fmt.Errorf("maxai signing constants unavailable: bundle extraction did not yield a valid key set (MaxAI may have rotated its web bundle)")
	}
	b1MaxaiConstCached = constants
	return constants, nil
}

// --- X-Authorization signature ---
//
//	sign_str = appVersion:reqTimeMs:path:userId   (userId blank on the
//	           pre-login /oauth routes)
//	p        = SM3_hex(reqTimeMs:HMAC_SHA1_hex(sign_str, reqTimeMs:hmacKey):hmacKey)
//	blob     = base64("Salted__" + salt8 + AES-256-CBC(payloadJSON))
//	           with key/iv from OpenSSL EVP_BytesToKey(MD5, aesKey, salt)

func b1MaxaiProof(path string, reqTimeMs int64, userID string, constants *b1MaxaiConstants) string {
	path = strings.TrimSuffix(path, "?")
	uid := userID
	switch path {
	case "/oauth/signin_with_email", "/oauth/signin_with_google", "/oauth/verify_secret_code":
		uid = ""
	}
	signStr := fmt.Sprintf("%s:%d:%s:%s", constants.appVersion, reqTimeMs, path, uid)
	mac := hmac.New(sha1.New, []byte(fmt.Sprintf("%d:%s", reqTimeMs, constants.hmacKey)))
	mac.Write([]byte(signStr))
	sha1Hex := hex.EncodeToString(mac.Sum(nil))
	return hex.EncodeToString(b1SM3([]byte(fmt.Sprintf("%d:%s:%s", reqTimeMs, sha1Hex, constants.hmacKey))))
}

func b1MaxaiAESEncrypt(plaintext, passphrase string) (string, error) {
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	var derived, block []byte
	for len(derived) < 48 {
		hash := md5.New()
		hash.Write(block)
		hash.Write([]byte(passphrase))
		hash.Write(salt)
		block = hash.Sum(nil)
		derived = append(derived, block...)
	}
	cipherBlock, err := aes.NewCipher(derived[:32])
	if err != nil {
		return "", err
	}
	plain := []byte(plaintext)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	for i := 0; i < pad; i++ {
		plain = append(plain, byte(pad))
	}
	encrypted := make([]byte, len(plain))
	cipher.NewCBCEncrypter(cipherBlock, derived[32:48]).CryptBlocks(encrypted, plain)
	envelope := append([]byte("Salted__"), salt...)
	envelope = append(envelope, encrypted...)
	return base64.StdEncoding.EncodeToString(envelope), nil
}

func b1MaxaiSignedHeaders(req *http.Request, path, userID, deviceID string, constants *b1MaxaiConstants) error {
	reqTimeMs := time.Now().UnixMilli()
	var randomBuf [4]byte
	_, _ = rand.Read(randomBuf[:])
	randomSlot := 100000 + int(binary.BigEndian.Uint32(randomBuf[:])%900000)
	// Key order is part of the signed payload; build it by hand.
	payload := fmt.Sprintf(
		`{"X-Client-Domain":"maxai.co","X-Client-Path":"https://www.maxai.co/app/","X-Random":%q,"t":%d,"p":%q,"d":%q,%q:{"a":""}}`,
		strconv.Itoa(randomSlot), reqTimeMs,
		b1MaxaiProof(path, reqTimeMs, userID, constants), deviceID, constants.ctxKey)
	blob, err := b1MaxaiAESEncrypt(payload, constants.aesKey)
	if err != nil {
		return err
	}
	req.Header.Set("X-Browser-Name", "Firefox")
	req.Header.Set("X-Browser-Version", "150.0")
	req.Header.Set("X-Browser-Major", "150")
	req.Header.Set("X-App-Version", constants.appVersion)
	req.Header.Set("X-App-Env", "MaxAI-Browser-Extension")
	req.Header.Set("X-Authorization", blob)
	return nil
}

func b1MaxaiStaticHeaders(req *http.Request) {
	req.Header.Set("User-Agent", b1MaxaiFirefoxUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-CA,en;q=0.9")
	req.Header.Set("Origin", b1MaxaiWebOrigin)
	req.Header.Set("Referer", b1MaxaiWebOrigin+"/")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "application/json")
}

// b1MaxaiRefresh mints a fresh access token from the refresh token via
// one signed POST. The new token is used for this request only; the
// caller owns persisting it back into the stored secret.
func b1MaxaiRefresh(ctx context.Context, cred b1MaxaiCred, constants *b1MaxaiConstants) (string, error) {
	status, _, raw, err := b1PostJSON(ctx, b1MaxaiBase+b1MaxaiRefreshPth,
		map[string]string{"app": "maxai_webapp"}, func(req *http.Request) {
			b1MaxaiStaticHeaders(req)
			_ = b1MaxaiSignedHeaders(req, b1MaxaiRefreshPth, cred.userID, cred.deviceID, constants)
			req.Header.Set("Authorization", "Bearer "+cred.refreshToken)
			req.Header.Set("noAuthLogout", "true")
		})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("maxai token refresh returned HTTP %d: %s", status, clip(raw))
	}
	var doc struct {
		Data *struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "", fmt.Errorf("maxai token refresh returned a non-JSON body")
	}
	token := doc.AccessToken
	if doc.Data != nil && doc.Data.AccessToken != "" {
		token = doc.Data.AccessToken
	}
	if token == "" {
		return "", fmt.Errorf("maxai token refresh response had no access_token")
	}
	return token, nil
}

// b1MaxaiContext flattens the transcript into the single text block the
// web app sends: system text first, prior turns labelled under a
// history header, the last user turn fenced as the current request.
func b1MaxaiContext(messages []b1Message) string {
	currentIdx := -1
	current := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			currentIdx = i
			current = strings.TrimSpace(messages[i].Text)
			break
		}
	}
	var system, history []string
	for i, m := range messages {
		if i == currentIdx {
			continue
		}
		text := strings.TrimSpace(m.Text)
		if m.Role == "system" {
			if text != "" {
				system = append(system, text)
			}
			continue
		}
		switch {
		case m.Role == "tool":
			id := ""
			if m.ToolID != "" {
				id = fmt.Sprintf(" tool_call_id=%q", m.ToolID)
			}
			history = append(history, fmt.Sprintf("<tool_response%s>\n%s\n</tool_response>", id, text))
		case m.Role == "assistant" && len(m.ToolCalls) > 0:
			var calls []string
			for _, call := range m.ToolCalls {
				fn, _ := call["function"].(map[string]any)
				if fn == nil {
					continue
				}
				name, _ := fn["name"].(string)
				args, _ := fn["arguments"].(string)
				if args == "" {
					raw, _ := json.Marshal(fn["arguments"])
					args = string(raw)
				}
				encoded, _ := json.Marshal(map[string]string{"name": name, "arguments": args})
				calls = append(calls, "<tool_call>"+string(encoded)+"</tool_call>")
			}
			history = append(history, "Assistant: "+strings.TrimSpace(text+"\n"+strings.Join(calls, "\n")))
		case text != "":
			label := "User"
			if m.Role == "assistant" {
				label = "Assistant"
			}
			history = append(history, label+": "+text)
		}
	}
	var out []string
	out = append(out, system...)
	if len(history) > 0 && current != "" {
		out = append(out, "=== Conversation so far (for context) ===\n\n"+strings.Join(history, "\n\n"))
	} else {
		out = append(out, history...)
	}
	if current != "" {
		if len(history) > 0 {
			out = append(out, "=== Current request (respond to THIS) ===\n\n"+current)
		} else {
			out = append(out, current)
		}
	}
	return strings.Join(out, "\n\n")
}

func b1MaxaiCurrentParts(messages []b1Message) []map[string]any {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Parts
		}
	}
	return nil
}

func b1MaxaiImages(messages []b1Message) []string {
	var urls []string
	for _, part := range b1MaxaiCurrentParts(messages) {
		if part["type"] != "image_url" {
			continue
		}
		switch imageURL := part["image_url"].(type) {
		case string:
			if imageURL != "" {
				urls = append(urls, imageURL)
			}
		case map[string]any:
			if u, ok := imageURL["url"].(string); ok && u != "" {
				urls = append(urls, u)
			}
		}
	}
	return urls
}

type b1MaxaiDoc struct {
	filename string
	mimeType string
	bytes    []byte
}

func b1MaxaiParseDataURL(raw string) (string, []byte, bool) {
	rest, ok := strings.CutPrefix(raw, "data:")
	if !ok {
		return "", nil, false
	}
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return "", nil, false
	}
	meta, data := rest[:comma], rest[comma+1:]
	mimeType := strings.TrimSuffix(meta, ";base64")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if strings.HasSuffix(meta, ";base64") {
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil || len(decoded) == 0 {
			return "", nil, false
		}
		return mimeType, decoded, true
	}
	decoded, err := url.PathUnescape(data)
	if err != nil || decoded == "" {
		return "", nil, false
	}
	return mimeType, []byte(decoded), true
}

func b1MaxaiDocs(messages []b1Message) []b1MaxaiDoc {
	var docs []b1MaxaiDoc
	for _, part := range b1MaxaiCurrentParts(messages) {
		switch part["type"] {
		case "file":
			file, _ := part["file"].(map[string]any)
			if file == nil {
				continue
			}
			filename, _ := file["filename"].(string)
			if filename == "" {
				filename = "upload.bin"
			}
			raw, _ := file["file_data"].(string)
			if raw == "" {
				raw, _ = file["data"].(string)
			}
			if mimeType, data, ok := b1MaxaiParseDataURL(raw); ok {
				docs = append(docs, b1MaxaiDoc{filename, mimeType, data})
			}
		case "input_file":
			filename, _ := part["filename"].(string)
			if filename == "" {
				filename = "upload.bin"
			}
			raw, _ := part["file_data"].(string)
			if mimeType, data, ok := b1MaxaiParseDataURL(raw); ok {
				docs = append(docs, b1MaxaiDoc{filename, mimeType, data})
			}
		case "document":
			source, _ := part["source"].(map[string]any)
			if source == nil || source["type"] != "base64" {
				continue
			}
			data, _ := source["data"].(string)
			decoded, err := base64.StdEncoding.DecodeString(data)
			if err != nil || len(decoded) == 0 {
				continue
			}
			mimeType, _ := source["media_type"].(string)
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
			filename, _ := part["title"].(string)
			if filename == "" {
				ext := "bin"
				if mimeType == "application/pdf" {
					ext = "pdf"
				} else if strings.HasPrefix(mimeType, "text/") {
					ext = "txt"
				}
				filename = "document." + ext
			}
			docs = append(docs, b1MaxaiDoc{filename, mimeType, decoded})
		}
	}
	return docs
}

var (
	b1MaxaiCodeExtRe = regexp.MustCompile(`(?i)\.(py|ipynb|js|jsx|ts|tsx|html?|css|java|cs|php|c|cpp|cxx|h|hpp|go|rs|rb|swift|kt|sh|sql)$`)
	b1MaxaiTextExtRe = regexp.MustCompile(`(?i)\.(txt|md|markdown|csv|json|log|xml|yaml|yml|tsv)$`)
)

func b1MaxaiDocType(doc b1MaxaiDoc) string {
	if strings.HasSuffix(strings.ToLower(doc.filename), ".pdf") || doc.mimeType == "application/pdf" {
		return "page_content__pdf"
	}
	if b1MaxaiCodeExtRe.MatchString(doc.filename) {
		return "chat_file_code"
	}
	return "chat_file"
}

// b1MaxaiUploadDoc uploads one inline document to /app/upload_document
// (signed like every MaxAI call) and returns its doc_list entry. The
// doc_id is content-addressed: HMAC-SHA1(file bytes, docIdKey) hex.
// Failures are non-fatal — the chat proceeds without the document.
func b1MaxaiUploadDoc(ctx context.Context, doc b1MaxaiDoc, cred b1MaxaiCred, accessToken string, constants *b1MaxaiConstants) (map[string]string, bool) {
	mac := hmac.New(sha1.New, []byte(constants.docIDKey))
	mac.Write(doc.bytes)
	docID := hex.EncodeToString(mac.Sum(nil))
	docType := b1MaxaiDocType(doc)
	pureText := ""
	if (docType == "chat_file" || docType == "chat_file_code") &&
		(b1MaxaiTextExtRe.MatchString(doc.filename) || b1MaxaiCodeExtRe.MatchString(doc.filename) || strings.HasPrefix(doc.mimeType, "text/")) {
		pureText = string(doc.bytes)
	}
	tokens := 0
	if pureText != "" {
		tokens = (len(pureText) + 3) / 4
		if tokens < 1 {
			tokens = 1
		}
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("doc_id", docID)
	_ = writer.WriteField("doc_type", docType)
	_ = writer.WriteField("pure_text", pureText)
	_ = writer.WriteField("tokens", strconv.Itoa(tokens))
	_ = writer.WriteField("doc_type_dependent_data", "{}")
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, strings.ReplaceAll(doc.filename, `"`, "")))
	header.Set("Content-Type", doc.mimeType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, false
	}
	if _, err := part.Write(doc.bytes); err != nil {
		return nil, false
	}
	if err := writer.Close(); err != nil {
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b1MaxaiBase+b1MaxaiUploadPath, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return nil, false
	}
	b1MaxaiStaticHeaders(req)
	if err := b1MaxaiSignedHeaders(req, b1MaxaiUploadPath, cred.userID, cred.deviceID, constants); err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	status, _, raw, err := b1Do(req, 4<<20)
	if err != nil || status < 200 || status >= 300 || !strings.Contains(string(raw), "upload_done") {
		return nil, false
	}
	return map[string]string{"doc_id": docID, "doc_type": docType, "file_name": doc.filename}, true
}

// b1MaxaiChatBody builds the /gpt/cwc/chat body. Field order is pinned
// (it is part of the web app's request fingerprint), so a struct with
// ordered fields is used instead of a map.
func b1MaxaiChatBody(conversationID, text, modelName string, constants *b1MaxaiConstants, imageURLs []string, docList []map[string]string) any {
	type contentPart struct {
		Type     string         `json:"type"`
		Text     string         `json:"text,omitempty"`
		ImageURL map[string]any `json:"image_url,omitempty"`
	}
	content := []contentPart{{Type: "text", Text: text}}
	for _, imageURL := range imageURLs {
		content = append(content, contentPart{Type: "image_url", ImageURL: map[string]any{"url": imageURL}})
	}
	if docList == nil {
		docList = []map[string]string{}
	}
	return struct {
		ChatMode               string              `json:"chat_mode"`
		ConversationID         string              `json:"conversation_id"`
		ChatHistory            []any               `json:"chat_history"`
		MessageContent         []contentPart       `json:"message_content"`
		ChromeExtensionVersion string              `json:"chrome_extension_version"`
		ModelName              string              `json:"model_name"`
		PromptID               string              `json:"prompt_id"`
		PromptName             string              `json:"prompt_name"`
		PromptInputs           map[string]string   `json:"prompt_inputs"`
		DocList                []map[string]string `json:"doc_list"`
		EventSource            string              `json:"event_source"`
		Streaming              bool                `json:"streaming"`
		PromptType             string              `json:"prompt_type"`
		FeatureName            string              `json:"feature_name"`
		SourceType             string              `json:"source_type"`
		PlatformFeature        string              `json:"platform_feature"`
	}{
		ChatMode:               "pro_chat",
		ConversationID:         conversationID,
		ChatHistory:            []any{},
		MessageContent:         content,
		ChromeExtensionVersion: constants.appVersion,
		ModelName:              modelName,
		PromptID:               "chat",
		PromptName:             "chat",
		PromptInputs:           map[string]string{"RELATED_QUESTION_CNT": "5", "AI_RESPONSE_LANGUAGE": "English"},
		DocList:                docList,
		EventSource:            "web",
		Streaming:              true,
		PromptType:             "freestyle",
		FeatureName:            "immersive_chat",
		SourceType:             "NA",
		PlatformFeature:        "web_app",
	}
}

// b1MaxaiText collects the SSE text deltas (frames with
// data_key="text" and need_merge set) and strips inline <think>
// reasoning, returning the visible answer.
func b1MaxaiText(raw []byte) string {
	var full strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame struct {
			DataKey   string `json:"data_key"`
			NeedMerge any    `json:"need_merge"`
			Text      string `json:"text"`
		}
		if json.Unmarshal([]byte(payload), &frame) != nil {
			continue
		}
		if frame.DataKey == "text" && frame.NeedMerge != nil && frame.NeedMerge != false {
			full.WriteString(frame.Text)
		}
	}
	text := full.String()
	var answer, reasoning strings.Builder
	for {
		open := strings.Index(text, "<think>")
		if open < 0 {
			answer.WriteString(text)
			break
		}
		answer.WriteString(text[:open])
		rest := text[open+len("<think>"):]
		closeIdx := strings.Index(rest, "</think>")
		if closeIdx < 0 {
			reasoning.WriteString(rest)
			break
		}
		reasoning.WriteString(rest[:closeIdx])
		text = rest[closeIdx+len("</think>"):]
	}
	if strings.TrimSpace(answer.String()) != "" {
		return answer.String()
	}
	return reasoning.String()
}

func maxaiWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cred, err := b1MaxaiCredential(secret)
	if err != nil {
		return http.StatusUnauthorized, "", err
	}
	messages := b1Messages(body)
	text := b1MaxaiContext(messages)
	if strings.TrimSpace(text) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("maxai needs a user message")
	}
	modelName := strings.TrimSpace(model)
	for _, prefix := range []string{"maxai/", "mx/"} {
		if strings.HasPrefix(strings.ToLower(modelName), prefix) {
			modelName = modelName[len(prefix):]
			break
		}
	}
	if modelName == "" {
		modelName = b1MaxaiModels[0]
	}
	constants, err := b1MaxaiEnsureConstants(ctx)
	if err != nil {
		return http.StatusUnauthorized, "", err
	}
	accessToken := cred.accessToken
	// Proactively refresh a missing/near-expiry access token (~24h life)
	// when a refresh token (~1y) is stored. Failure is non-fatal while
	// an access token exists; a dead one surfaces as 401/418 below.
	if cred.refreshToken != "" && (accessToken == "" || b1JWTExpiry(accessToken)-time.Now().Unix() <= 3600) {
		if fresh, refreshErr := b1MaxaiRefresh(ctx, cred, constants); refreshErr == nil {
			accessToken = fresh
		} else if accessToken == "" {
			return http.StatusUnauthorized, "", fmt.Errorf("maxai access token is missing and refresh failed: %v — sign in again to mint a new token", refreshErr)
		}
	}
	var docList []map[string]string
	for _, doc := range b1MaxaiDocs(messages) {
		if entry, ok := b1MaxaiUploadDoc(ctx, doc, cred, accessToken, constants); ok {
			docList = append(docList, entry)
		}
	}
	chatBody := b1MaxaiChatBody(b1UUID(), text, modelName, constants, b1MaxaiImages(messages), docList)
	status, _, raw, err := b1PostJSON(withLineDelta(ctx, cumulativeLineDelta(b1MaxaiText)), b1MaxaiBase+b1MaxaiChatPath, chatBody, func(req *http.Request) {
		b1MaxaiStaticHeaders(req)
		_ = b1MaxaiSignedHeaders(req, b1MaxaiChatPath, cred.userID, cred.deviceID, constants)
		req.Header.Set("Authorization", "Bearer "+accessToken)
	})
	if err != nil {
		return 0, "", fmt.Errorf("maxai request failed: %w", err)
	}
	if status != http.StatusOK {
		detail := clip(raw)
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "too long") || strings.Contains(lower, "context") && (strings.Contains(lower, "exceed") || strings.Contains(lower, "limit")) {
			return http.StatusBadRequest, "", fmt.Errorf("maxai request exceeds the context limit: %s", detail)
		}
		if status == http.StatusUnauthorized || status == 418 {
			// A rotated bundle also lands here; drop cached constants so
			// the next request re-extracts before signing.
			b1MaxaiResetConstants()
			return http.StatusUnauthorized, "", fmt.Errorf("maxai rejected the access token (HTTP %d): it has expired or the device binding no longer matches — sign in again to mint a fresh token/device pair", status)
		}
		if status == http.StatusForbidden {
			return status, "", fmt.Errorf("maxai returned HTTP 403 (bot/IP block): MaxAI bans datacenter IPs, so this needs residential egress: %s", detail)
		}
		return status, "", fmt.Errorf("maxai returned HTTP %d: %s", status, detail)
	}
	answer := b1MaxaiText(raw)
	if strings.TrimSpace(answer) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("maxai returned an empty stream: %s", clip(raw))
	}
	return status, answer, nil
}

// b1SM3 is the SM3 hash (GB/T 32905-2016), which Go's standard library
// does not provide but MaxAI's signature proof requires.
func b1SM3(message []byte) []byte {
	iv := [8]uint32{0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600, 0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e}
	bitLen := uint64(len(message)) * 8
	padded := append([]byte{}, message...)
	padded = append(padded, 0x80)
	for len(padded)%64 != 56 {
		padded = append(padded, 0)
	}
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], bitLen)
	padded = append(padded, lenBuf[:]...)
	rotl := func(x uint32, n uint) uint32 { return x<<n | x>>(32-n) }
	p0 := func(x uint32) uint32 { return x ^ rotl(x, 9) ^ rotl(x, 17) }
	p1 := func(x uint32) uint32 { return x ^ rotl(x, 15) ^ rotl(x, 23) }
	for blockStart := 0; blockStart < len(padded); blockStart += 64 {
		var w [68]uint32
		var wp [64]uint32
		for i := 0; i < 16; i++ {
			w[i] = binary.BigEndian.Uint32(padded[blockStart+i*4:])
		}
		for i := 16; i < 68; i++ {
			w[i] = p1(w[i-16]^w[i-9]^rotl(w[i-3], 15)) ^ rotl(w[i-13], 7) ^ w[i-6]
		}
		for i := 0; i < 64; i++ {
			wp[i] = w[i] ^ w[i+4]
		}
		a, b, c, d, e, f, g, h := iv[0], iv[1], iv[2], iv[3], iv[4], iv[5], iv[6], iv[7]
		for i := 0; i < 64; i++ {
			var t uint32
			if i < 16 {
				t = 0x79cc4519
			} else {
				t = 0x7a879d8a
			}
			ss1 := rotl(rotl(a, 12)+e+rotl(t, uint(i%32)), 7)
			ss2 := ss1 ^ rotl(a, 12)
			var ff, gg uint32
			if i < 16 {
				ff = a ^ b ^ c
				gg = e ^ f ^ g
			} else {
				ff = (a & b) | (a & c) | (b & c)
				gg = (e & f) | (^e & g)
			}
			tt1 := ff + d + ss2 + wp[i]
			tt2 := gg + h + ss1 + w[i]
			d = c
			c = rotl(b, 9)
			b = a
			a = tt1
			h = g
			g = rotl(f, 19)
			f = e
			e = p0(tt2)
		}
		iv[0] ^= a
		iv[1] ^= b
		iv[2] ^= c
		iv[3] ^= d
		iv[4] ^= e
		iv[5] ^= f
		iv[6] ^= g
		iv[7] ^= h
	}
	out := make([]byte, 32)
	for i, v := range iv {
		binary.BigEndian.PutUint32(out[i*4:], v)
	}
	return out
}

// ---------------------------------------------------------------------------
// Muse Spark Web (muse-spark-web) — meta.ai GraphQL warmup + clippy WS
// ---------------------------------------------------------------------------

const (
	b1MetaGraphQLURL  = "https://www.meta.ai/api/graphql"
	b1MetaHome        = "https://www.meta.ai/"
	b1MetaWarmupDoc   = "e7f802582dbfed8e181b012e010993eb"
	b1MetaModeDoc     = "c32bbe999c48e64e855dc63177d5153f"
	b1MetaHeisenberg  = "954e9b193487fa4af750af87906e4313"
	b1MetaUA          = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	b1MetaCookieName  = "ecto_1_sess"
	b1MetaIntroType   = 0x0f
	b1MetaPromptType  = 0x0d
	b1MetaPromptFlag  = 0x80
	b1MetaRejectType  = 0x0e
	b1MetaTokenTTL    = 4 * time.Minute
	b1MetaConvTTL     = 30 * time.Minute
	b1MetaConvMax     = 5000
	b1MetaWSIdleLimit = 30 * time.Second
)

// b1MetaWSBase is a var so tests can point the dialer at a local WS
// fixture; production always uses Meta's gateway.
var b1MetaWSBase = "wss://gateway.meta.ai/ws/clippy"

var b1MetaModes = map[string]string{
	"muse-spark":               "think_fast",
	"muse-spark-thinking":      "think_hard",
	"muse-spark-contemplating": "think_hard",
}

var b1MetaEctoRe = regexp.MustCompile(`(?i)ecto1:[^\s;"]+`)
var b1MetaAccessTokenRe = regexp.MustCompile(`accessToken[\\"]+:\s*[\\"]+(ecto1:[A-Za-z0-9_-]+)[\\"]+`)

// b1MetaCredentials splits the stored secret into the ecto_1_sess cookie
// header and the ecto1: WebSocket auth token. Accepted shapes: JSON
// {"cookie": "...", "authorization": "ecto1:..."} (providerSpecificData
// too), a pasted line "ecto_1_sess=...; ecto1:...", a full Cookie header,
// or the bare ecto_1_sess value.
func b1MetaCredentials(secret string) (cookie, authorization string) {
	fields := b1SecretFields(secret)
	raw := b1Field(fields, "cookie", "apiKey", "api_key", "accessToken", "access_token", "token")
	authorization = b1Field(fields, "authorization", "wsAuthorization", "ecto1Token")
	if raw == "" && !strings.HasPrefix(strings.TrimSpace(secret), "{") {
		raw = strings.TrimSpace(secret)
	}
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "Cookie:"))
	if authorization == "" {
		if match := b1MetaEctoRe.FindString(raw); match != "" {
			authorization = match
		}
	}
	if authorization != "" && !strings.HasPrefix(strings.ToLower(authorization), "ecto1:") {
		authorization = "ecto1:" + authorization
	}
	// The ecto1: token is not a cookie pair; keep it out of the header.
	cookie = b1MetaEctoRe.ReplaceAllString(raw, "")
	cookie = strings.Trim(cookie, " ;")
	cookie = regexp.MustCompile(`;\s*;`).ReplaceAllString(cookie, "; ")
	if cookie != "" && !strings.Contains(cookie, "=") {
		cookie = b1MetaCookieName + "=" + cookie
	}
	return cookie, authorization
}

func b1MetaHeaders(req *http.Request, cookie, accept string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", b1MetaUA)
	req.Header.Set("Origin", "https://meta.ai")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
}

// b1MetaGraphQL posts one persisted-query operation. GraphQL reports
// failures in the body with HTTP 200, so errors[] is checked too.
func b1MetaGraphQL(ctx context.Context, docID string, variables any, cookie, label string) (int, http.Header, error) {
	status, header, raw, err := b1PostJSON(ctx, b1MetaGraphQLURL,
		map[string]any{"doc_id": docID, "variables": variables},
		func(req *http.Request) { b1MetaHeaders(req, cookie, "multipart/mixed, application/json") })
	if err != nil {
		return 0, nil, fmt.Errorf("meta ai %s fetch failed: %w", label, err)
	}
	if status < 200 || status >= 300 {
		return status, header, fmt.Errorf("meta ai %s failed: HTTP %d: %s", label, status, clip(raw))
	}
	var doc struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &doc) == nil && len(doc.Errors) > 0 {
		return status, header, fmt.Errorf("meta ai %s failed: %s", label, doc.Errors[0].Message)
	}
	return status, header, nil
}

var (
	b1MetaTokenMu    sync.Mutex
	b1MetaTokenCache = map[string]b1MetaCachedToken{}
)

type b1MetaCachedToken struct {
	token     string
	expiresAt time.Time
}

func b1MetaResetCaches() {
	b1MetaTokenMu.Lock()
	b1MetaTokenCache = map[string]b1MetaCachedToken{}
	b1MetaTokenMu.Unlock()
	b1MetaConvMu.Lock()
	b1MetaConvCache = map[string]b1MetaCachedConv{}
	b1MetaConvMu.Unlock()
}

// b1MetaFreshToken tries to mint a fresh ecto1: token the way the web
// client gets one: a Heisenberg GraphQL check that refreshes the
// ecto_1_sess cookie, then the meta.ai homepage HTML, which embeds
// accessToken:"ecto1:...". Meta usually answers plain HTTP with a JS
// challenge (OmniRoute uses headless Chromium here), so failure is
// expected on many networks — the caller falls back to the pasted
// token and only errors when there is none. A 401 from Heisenberg means
// the session itself is dead and is reported as such.
func b1MetaFreshToken(ctx context.Context, cookie string) (token, updatedCookie string, sessionDead bool) {
	cacheKeyBytes := sha256.Sum256([]byte(cookie))
	cacheKey := hex.EncodeToString(cacheKeyBytes[:8])
	b1MetaTokenMu.Lock()
	if cached, ok := b1MetaTokenCache[cacheKey]; ok && time.Now().Before(cached.expiresAt) {
		b1MetaTokenMu.Unlock()
		return cached.token, cookie, false
	}
	b1MetaTokenMu.Unlock()

	updatedCookie = cookie
	status, header, err := b1MetaGraphQL(ctx, b1MetaHeisenberg, map[string]any{}, cookie, "session check")
	if status == http.StatusUnauthorized {
		return "", cookie, true
	}
	if err == nil && header != nil {
		for _, setCookie := range header.Values("Set-Cookie") {
			if match := regexp.MustCompile(`ecto_1_sess=([^;]+)`).FindStringSubmatch(setCookie); match != nil && match[1] != "" {
				if strings.Contains(updatedCookie, b1MetaCookieName+"=") {
					updatedCookie = regexp.MustCompile(`ecto_1_sess=[^;]+`).ReplaceAllString(updatedCookie, b1MetaCookieName+"="+match[1])
				} else {
					updatedCookie = b1MetaCookieName + "=" + match[1]
				}
			}
		}
	}
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, b1MetaHome, nil)
	if reqErr != nil {
		return "", updatedCookie, false
	}
	req.Header.Set("User-Agent", b1MetaUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if updatedCookie != "" {
		req.Header.Set("Cookie", updatedCookie)
	}
	homeStatus, _, raw, homeErr := b1Do(req, 4<<20)
	if homeErr != nil || homeStatus < 200 || homeStatus >= 300 {
		return "", updatedCookie, false
	}
	match := b1MetaAccessTokenRe.FindStringSubmatch(string(raw))
	if match == nil {
		return "", updatedCookie, false
	}
	token = match[1]
	b1MetaTokenMu.Lock()
	b1MetaTokenCache[cacheKey] = b1MetaCachedToken{token: token, expiresAt: time.Now().Add(b1MetaTokenTTL)}
	b1MetaTokenMu.Unlock()
	return token, updatedCookie, false
}

// Conversation continuity: meta.ai conversations are server-side trees.
// Caching the conversation we created, keyed by a hash of the cookie +
// model + history prefix through the last assistant turn, lets the next
// turn append to the same conversation instead of folding the whole
// transcript into a new one. The cookie itself is never stored, only
// its hash as part of the key.
type b1MetaCachedConv struct {
	conversationID string
	branchPath     string
	expiresAt      time.Time
}

var (
	b1MetaConvMu    sync.Mutex
	b1MetaConvCache = map[string]b1MetaCachedConv{}
)

func b1MetaConvKey(cookie, model string, messages []b1Message) string {
	var canonical strings.Builder
	for _, m := range messages {
		canonical.WriteString(m.Role)
		canonical.WriteByte(0x1e)
		canonical.WriteString(strings.TrimSpace(m.Text))
		canonical.WriteByte(0x1f)
	}
	cookieHash := sha256.Sum256([]byte(cookie))
	sum := sha256.Sum256([]byte(hex.EncodeToString(cookieHash[:]) + "\x1f" + model + "\x1f" + canonical.String()))
	return hex.EncodeToString(sum[:])
}

func b1MetaLookupConv(key string) (b1MetaCachedConv, bool) {
	b1MetaConvMu.Lock()
	defer b1MetaConvMu.Unlock()
	entry, ok := b1MetaConvCache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		delete(b1MetaConvCache, key)
		return b1MetaCachedConv{}, false
	}
	return entry, true
}

func b1MetaRememberConv(key, conversationID, branchPath string) {
	b1MetaConvMu.Lock()
	defer b1MetaConvMu.Unlock()
	if len(b1MetaConvCache) >= b1MetaConvMax {
		if _, exists := b1MetaConvCache[key]; !exists {
			keys := make([]string, 0, len(b1MetaConvCache))
			for k := range b1MetaConvCache {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			delete(b1MetaConvCache, keys[0])
		}
	}
	b1MetaConvCache[key] = b1MetaCachedConv{conversationID, branchPath, time.Now().Add(b1MetaConvTTL)}
}

func b1MetaEvictConv(key string) {
	if key == "" {
		return
	}
	b1MetaConvMu.Lock()
	delete(b1MetaConvCache, key)
	b1MetaConvMu.Unlock()
}

const b1Base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func b1EncodeBase62(value *big.Int, pad int) string {
	encoded := ""
	remaining := new(big.Int).Set(value)
	base := big.NewInt(62)
	mod := new(big.Int)
	for remaining.Sign() > 0 {
		remaining.QuoRem(remaining, base, mod)
		encoded = string(b1Base62[mod.Int64()]) + encoded
	}
	for len(encoded) < pad {
		encoded = "0" + encoded
	}
	return encoded
}

func b1RandomBigInt(byteLen int) *big.Int {
	buf := make([]byte, byteLen)
	_, _ = rand.Read(buf)
	return new(big.Int).SetBytes(buf)
}

// b1MetaConversationID mints a c.<base62> id packing a 44-bit ms
// timestamp over 64 random bits, the shape meta.ai itself generates.
func b1MetaConversationID() string {
	timestamp := big.NewInt(time.Now().UnixMilli() & ((1 << 44) - 1))
	packed := new(big.Int).Lsh(timestamp, 64)
	packed.Or(packed, b1RandomBigInt(8))
	return "c." + b1EncodeBase62(packed, 19)
}

// b1MetaFoldedPrompt renders history for a fresh conversation: the last
// user turn verbatim, earlier turns role-labelled.
func b1MetaFoldedPrompt(messages []b1Message) (folded, latestUser string, lastAssistant int) {
	var kept []b1Message
	for _, m := range messages {
		if strings.TrimSpace(m.Text) != "" {
			kept = append(kept, m)
		}
	}
	lastUser := -1
	lastAssistant = -1
	for i, m := range kept {
		if m.Role == "user" {
			lastUser = i
		}
		if m.Role == "assistant" {
			lastAssistant = i
		}
	}
	var parts []string
	for i, m := range kept {
		if i == lastUser {
			parts = append(parts, strings.TrimSpace(m.Text))
		} else {
			parts = append(parts, m.Role+": "+strings.TrimSpace(m.Text))
		}
	}
	if lastUser >= 0 {
		latestUser = strings.TrimSpace(kept[lastUser].Text)
	}
	return strings.Join(parts, "\n\n"), latestUser, lastAssistant
}

// --- Clippy WebSocket framing ---
//
// Meta's gateway speaks a small binary framing over WS binary messages:
// a 6-byte header (type, sub-session u16le, body length u24le) plus a
// body. The intro frame (0x0f) carries JSON naming the conversation;
// the prompt frame (0x0d) carries a sequence byte, a flag byte, and
// JSON {"req-id", "payload": base64(protobuf)} where the protobuf is a
// captured web-client template patched with this turn's ids, prompt
// text and timestamps.

func b1MetaIntroFrame(conversationID string) []byte {
	payload, _ := json.Marshal(map[string]string{
		"x-dgw-app-x-ecto-conversation-id": conversationID,
		"x-dgw-app-client-payload-type":    "PROTO_INSIDE_JSON",
	})
	frame := make([]byte, 6+len(payload))
	frame[0] = b1MetaIntroType
	frame[3] = byte(len(payload))
	frame[4] = byte(len(payload) >> 8)
	frame[5] = byte(len(payload) >> 16)
	copy(frame[6:], payload)
	return frame
}

// Protobuf templates captured from the meta.ai web client (static
// app-level fields; per-turn values are patched in below). HOME starts
// a conversation, CHAT continues one. They differ only in the entry
// point string. Source: OmniRoute muse-spark-web ws-templates (MIT).
const b1MetaHomeTemplateB64 = "CsAGCswDCiBLQURBQlJBX19IT01FX19VTklGSUVEX0lOUFVUX0JBUhIQMTUyMjc2Mzg1NTQ3MjU0MyInNWE1Yi04ZDRlLWYwNTQtOTllZi1iMmRlLWRiMDItMGQwNS01MmM3KigqJgokNWIxMzk4YmEtZDdmYi00ZjczLWI5MTYtY2JhMzE4ODBjODVmMAU6C0hVTUFOX0FHRU5UQiIKDzg2NzA1MTMxNDc2NzY5NhIPODY3MDUxMzE0NzY3Njk2UgVFQ1RPMVoRQWJyYSBXZWIgTWFpbiBLZXliGBoSCOkHEg1tb2RlX3RoaW5raW5nIgIIAWoHV2luZG93c3IKdXNlcl9pbnB1dHpvTW96aWxsYS81LjAgKFdpbmRvd3MgTlQgMTAuMDsgV2luNjQ7IHg2NCkgQXBwbGVXZWJLaXQvNTM3LjM2IChLSFRNTCwgbGlrZSBHZWNrbykgQ2hyb21lLzE1Mi4wLjAuMCBTYWZhcmkvNTM3LjM2ggELZGVza3RvcF93ZWKaAUcKQDNlNjRlN2IwYzI4MmZiNTY3NzI0ODIxNTljZjAzMTcxNjkxYWQxYjM0ODBkNjk5M2E4NDJiMDQwMjIxZTM4YzEVAACAPxIUCPSTqtzR+oYCEPSTqtzR+oYCGAIaAiABIgAqDgip9tKHhzQY5/XSh4c0MiQ3NWExMDhlZS1hZjFiLTQyZTUtOTFhMi1jYjVkZmNhOTEwOTA6BGABaAFKBxIFemgtQ05ScgokZTc4ZWFhZjUtZTY3MC00MjczLWE1NjktZjgwMTkyNDc4MTNhGiRjZjQ4N2QyNi05MDBhLTQ3ZjYtODhjMS1iMmNkMGEwNjM4NWQiJDViMTM5OGJhLWQ3ZmItNGY3My1iOTE2LWNiYTMxODgwYzg1ZnoMIgpBc2lhL1Rva3lvggEDsAEBkgEMCgZzdG9ja3MSAggBkgENCgd3ZWF0aGVyEgIIAZIBJAoebWV0YV9rbm93bGVkZ2Vfc2VhcmNoX2Nhcm91c2VsEgIIAZIBIgocbWV0YV9jYXRhbG9nX3NlYXJjaF9jYXJvdXNlbBICCAGSARMKDW1lZGlhX2dhbGxlcnkSAggBogEBA9ABABJsCmEKJDM4NzlmMDJlLWZkNDUtNGJjNS04YjgyLTlhNDkxMDFkYjRjNhI3CiQ1YjEzOThiYS1kN2ZiLTRmNzMtYjkxNi1jYmEzMTg4MGM4NWYQqvbSh4c0GJ3ApOrrpY+OaCgBEgJIaSIDCgEw"
const b1MetaChatTemplateB64 = "CsAGCswDCiBLQURBQlJBX19DSEFUX19VTklGSUVEX0lOUFVUX0JBUhIQMTUyMjc2Mzg1NTQ3MjU0MyInNWE1Yi04ZDRlLWYwNTQtOTllZi1iMmRlLWRiMDItMGQwNS01MmM3KigqJgokNWIxMzk4YmEtZDdmYi00ZjczLWI5MTYtY2JhMzE4ODBjODVmMAU6C0hVTUFOX0FHRU5UQiIKDzg2NzA1MTMxNDc2NzY5NhIPODY3MDUxMzE0NzY3Njk2UgVFQ1RPMVoRQWJyYSBXZWIgTWFpbiBLZXliGBoSCOkHEg1tb2RlX3RoaW5raW5nIgIIAWoHV2luZG93c3IKdXNlcl9pbnB1dHpvTW96aWxsYS81LjAgKFdpbmRvd3MgTlQgMTAuMDsgV2luNjQ7IHg2NCkgQXBwbGVXZWJLaXQvNTM3LjM2IChLSFRNTCwgbGlrZSBHZWNrbykgQ2hyb21lLzE1Mi4wLjAuMCBTYWZhcmkvNTM3LjM2ggELZGVza3RvcF93ZWKaAUcKQDNlNjRlN2IwYzI4MmZiNTY3NzI0ODIxNTljZjAzMTcxNjkxYWQxYjM0ODBkNjk5M2E4NDJiMDQwMjIxZTM4YzEVAACAPxIUCPSTqtzR+oYCEPSTqtzR+oYCGAIaAiABIgAqDgip9tKHhzQY5/XSh4c0MiQ3NWExMDhlZS1hZjFiLTQyZTUtOTFhMi1jYjVkZmNhOTEwOTA6BGABaAFKBxIFemgtQ05ScgokZTc4ZWFhZjUtZTY3MC00MjczLWE1NjktZjgwMTkyNDc4MTNhGiRjZjQ4N2QyNi05MDBhLTQ3ZjYtODhjMS1iMmNkMGEwNjM4NWQiJDViMTM5OGJhLWQ3ZmItNGY3My1iOTE2LWNiYTMxODgwYzg1ZnoMIgpBc2lhL1Rva3lvggEDsAEBkgEMCgZzdG9ja3MSAggBkgENCgd3ZWF0aGVyEgIIAZIBJAoebWV0YV9rbm93bGVkZ2Vfc2VhcmNoX2Nhcm91c2VsEgIIAZIBIgocbWV0YV9jYXRhbG9nX3NlYXJjaF9jYXJvdXNlbBICCAGSARMKDW1lZGlhX2dhbGxlcnkSAggBogEBA9ABABJsCmEKJDM4NzlmMDJlLWZkNDUtNGJjNS04YjgyLTlhNDkxMDFkYjRjNhI3CiQ1YjEzOThiYS1kN2ZiLTRmNzMtYjkxNi1jYmEzMTg4MGM4NWYQqvbSh4c0GJ3ApOrrpY+OaCgBEgJIaSIDCgEw"

// b1ProtoField preserves every wire type verbatim so a patched template
// re-serializes byte-identically apart from the patched fields. (The
// shared decodeFields in proto.go drops fixed32/64 values.)
type b1ProtoField struct {
	number int
	wire   int
	varint uint64
	raw    []byte // length-delimited payload, or fixed32/64 bytes
}

func b1ParseProto(data []byte) ([]b1ProtoField, error) {
	var fields []b1ProtoField
	offset := 0
	readVarint := func() (uint64, error) {
		var value uint64
		var shift uint
		for offset < len(data) && shift < 70 {
			b := data[offset]
			offset++
			value |= uint64(b&0x7f) << shift
			if b&0x80 == 0 {
				return value, nil
			}
			shift += 7
		}
		return 0, fmt.Errorf("truncated varint")
	}
	for offset < len(data) {
		tag, err := readVarint()
		if err != nil {
			return nil, err
		}
		field := b1ProtoField{number: int(tag >> 3), wire: int(tag & 7)}
		switch field.wire {
		case 0:
			if field.varint, err = readVarint(); err != nil {
				return nil, err
			}
		case 1:
			if offset+8 > len(data) {
				return nil, fmt.Errorf("truncated fixed64")
			}
			field.raw = append([]byte{}, data[offset:offset+8]...)
			offset += 8
		case 2:
			length, err := readVarint()
			if err != nil || offset+int(length) > len(data) {
				return nil, fmt.Errorf("truncated length-delimited field")
			}
			field.raw = append([]byte{}, data[offset:offset+int(length)]...)
			offset += int(length)
		case 5:
			if offset+4 > len(data) {
				return nil, fmt.Errorf("truncated fixed32")
			}
			field.raw = append([]byte{}, data[offset:offset+4]...)
			offset += 4
		default:
			return nil, fmt.Errorf("unsupported wire type %d", field.wire)
		}
		fields = append(fields, field)
	}
	return fields, nil
}

func b1SerializeProto(fields []b1ProtoField) []byte {
	var out []byte
	appendVarint := func(value uint64) {
		for value >= 0x80 {
			out = append(out, byte(value&0x7f)|0x80)
			value >>= 7
		}
		out = append(out, byte(value))
	}
	for _, field := range fields {
		appendVarint(uint64(field.number<<3 | field.wire))
		switch field.wire {
		case 0:
			appendVarint(field.varint)
		case 2:
			appendVarint(uint64(len(field.raw)))
			out = append(out, field.raw...)
		default:
			out = append(out, field.raw...)
		}
	}
	return out
}

// b1MutateProto walks a field-number path, applying mutate to the final
// field, and re-serializes each envelope on the way back up.
func b1MutateProto(fields []b1ProtoField, path []int, mutate func(*b1ProtoField)) bool {
	if len(path) == 0 {
		return false
	}
	for i := range fields {
		if fields[i].number != path[0] || fields[i].wire != 2 {
			continue
		}
		if len(path) == 1 {
			mutate(&fields[i])
			return true
		}
		nested, err := b1ParseProto(fields[i].raw)
		if err != nil {
			return false
		}
		if b1MutateProto(nested, path[1:], mutate) {
			fields[i].raw = b1SerializeProto(nested)
			return true
		}
		return false
	}
	return false
}

func b1PatchProtoString(fields []b1ProtoField, path []int, value string) {
	b1MutateProto(fields, path, func(field *b1ProtoField) { field.raw = []byte(value) })
}

// b1PatchProtoNested patches sub-fields of the message at path:
// strings by field number and varints by field number.
func b1PatchProtoNested(fields []b1ProtoField, path []int, stringsByField map[int]string, varintsByField map[int]uint64) {
	b1MutateProto(fields, path, func(field *b1ProtoField) {
		nested, err := b1ParseProto(field.raw)
		if err != nil {
			return
		}
		for i := range nested {
			if value, ok := stringsByField[nested[i].number]; ok && nested[i].wire == 2 {
				nested[i].raw = []byte(value)
			}
			if value, ok := varintsByField[nested[i].number]; ok && nested[i].wire == 0 {
				nested[i].varint = value
			}
		}
		field.raw = b1SerializeProto(nested)
	})
}

func b1MetaPromptFrame(prompt, conversationID, requestID, templateB64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(templateB64)
	if err != nil {
		return nil, err
	}
	fields, err := b1ParseProto(raw)
	if err != nil {
		return nil, err
	}
	submittedMs := uint64(time.Now().UnixMilli())
	var randomSuffix [2]byte
	_, _ = rand.Read(randomSuffix[:])
	uniqueMessageID := submittedMs*10000 + uint64(binary.BigEndian.Uint16(randomSuffix[:])%10000)
	// Field paths recovered from the live web client (see OmniRoute):
	// conversation id is double-wrapped at 1.1.5.5.1 and repeated at
	// 2.1.2.1 and 1.10.4; user message id at 2.1.1; prompt at 2.2;
	// timestamps at 2.1.2.2/.3 and 1.5.1/.3; request id at 1.6.
	b1PatchProtoString(fields, []int{1, 1, 5, 5, 1}, conversationID)
	b1PatchProtoNested(fields, []int{2, 1}, map[int]string{1: b1UUID()}, nil)
	b1PatchProtoNested(fields, []int{2, 1, 2}, map[int]string{1: conversationID},
		map[int]uint64{2: submittedMs, 3: uniqueMessageID})
	b1PatchProtoNested(fields, []int{2}, map[int]string{2: prompt}, nil)
	b1PatchProtoNested(fields, []int{1, 5}, nil, map[int]uint64{1: submittedMs + 1, 3: submittedMs})
	b1PatchProtoNested(fields, []int{1}, map[int]string{6: requestID}, nil)
	b1PatchProtoNested(fields, []int{1, 10}, map[int]string{4: conversationID}, nil)

	outer, _ := json.Marshal(map[string]string{
		"req-id":  requestID,
		"payload": base64.StdEncoding.EncodeToString(b1SerializeProto(fields)),
	})
	body := make([]byte, 2+len(outer))
	body[0] = 0 // message sequence
	body[1] = b1MetaPromptFlag
	copy(body[2:], outer)
	frame := make([]byte, 6+len(body))
	frame[0] = b1MetaPromptType
	frame[3] = byte(len(body))
	frame[4] = byte(len(body) >> 8)
	frame[5] = byte(len(body) >> 16)
	copy(frame[6:], body)
	return frame, nil
}

// --- Minimal WebSocket client (stdlib only, RFC 6455) ---

type b1WSConn struct {
	conn   net.Conn
	reader *bufio.Reader
}

func b1WSDial(ctx context.Context, rawURL, cookie string) (*b1WSConn, int, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, 0, err
	}
	host := parsed.Host
	port := parsed.Port()
	if port == "" {
		if parsed.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(parsed.Hostname(), port)
	var conn net.Conn
	if parsed.Scheme == "wss" {
		// Chrome TLS fingerprint, same as the web HTTP client.
		conn, err = dialChrome(ctx, "tcp", addr)
	} else {
		conn, err = (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, 0, err
	}
	keyBytes := make([]byte, 16)
	_, _ = rand.Read(keyBytes)
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := parsed.RequestURI()
	var handshake strings.Builder
	fmt.Fprintf(&handshake, "GET %s HTTP/1.1\r\n", path)
	fmt.Fprintf(&handshake, "Host: %s\r\n", host)
	handshake.WriteString("Upgrade: websocket\r\nConnection: Upgrade\r\n")
	fmt.Fprintf(&handshake, "Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", key)
	fmt.Fprintf(&handshake, "User-Agent: %s\r\nOrigin: https://meta.ai\r\n", b1MetaUA)
	if cookie != "" {
		fmt.Fprintf(&handshake, "Cookie: %s\r\n", cookie)
	}
	handshake.WriteString("\r\n")
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := io.WriteString(conn, handshake.String()); err != nil {
		conn.Close()
		return nil, 0, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		conn.Close()
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		conn.Close()
		return nil, resp.StatusCode, fmt.Errorf("meta ai websocket handshake rejected (HTTP %d): %s", resp.StatusCode, clip(body))
	}
	acceptHash := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(acceptHash[:]) {
		conn.Close()
		return nil, resp.StatusCode, fmt.Errorf("meta ai websocket handshake failed accept validation")
	}
	_ = conn.SetDeadline(time.Time{})
	return &b1WSConn{conn: conn, reader: reader}, resp.StatusCode, nil
}

func (ws *b1WSConn) writeFrame(opcode byte, payload []byte) error {
	mask := make([]byte, 4)
	_, _ = rand.Read(mask)
	header := []byte{0x80 | opcode}
	switch {
	case len(payload) < 126:
		header = append(header, 0x80|byte(len(payload)))
	case len(payload) <= 0xffff:
		header = append(header, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 0x80|127)
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(payload)))
		header = append(header, lenBuf[:]...)
	}
	header = append(header, mask...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	_, err := ws.conn.Write(append(header, masked...))
	return err
}

// readMessage returns one complete (reassembled) data message, answering
// pings along the way. A close frame yields io.EOF.
func (ws *b1WSConn) readMessage() ([]byte, error) {
	var message []byte
	for {
		var head [2]byte
		if _, err := io.ReadFull(ws.reader, head[:]); err != nil {
			return nil, err
		}
		fin := head[0]&0x80 != 0
		opcode := head[0] & 0x0f
		masked := head[1]&0x80 != 0
		length := uint64(head[1] & 0x7f)
		if length == 126 {
			var ext [2]byte
			if _, err := io.ReadFull(ws.reader, ext[:]); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		} else if length == 127 {
			var ext [8]byte
			if _, err := io.ReadFull(ws.reader, ext[:]); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}
		if length > 32<<20 {
			return nil, fmt.Errorf("meta ai websocket frame too large (%d bytes)", length)
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(ws.reader, mask[:]); err != nil {
				return nil, err
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(ws.reader, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		switch opcode {
		case 0x9: // ping
			_ = ws.writeFrame(0xA, payload)
			continue
		case 0xA: // pong
			continue
		case 0x8: // close
			return message, io.EOF
		default:
			message = append(message, payload...)
			if fin {
				return message, nil
			}
		}
	}
}

func (ws *b1WSConn) close() {
	_ = ws.writeFrame(0x8, nil)
	_ = ws.conn.Close()
}

// b1MetaWSEvents extracts the JSON events embedded in a gateway frame
// payload (binary framing bytes may precede them).
func b1MetaWSEvents(payload string) []map[string]any {
	var events []map[string]any
	start := -1
	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(payload); i++ {
		ch := payload[i]
		if start < 0 {
			if ch == '{' {
				start = i
				depth = 1
				inString = false
				escaped = false
			}
			continue
		}
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var event map[string]any
				if json.Unmarshal([]byte(payload[start:i+1]), &event) == nil {
					events = append(events, event)
				}
				start = -1
			}
		}
	}
	return events
}

func b1MetaWSChat(ctx context.Context, prompt, conversationID, authorization, cookie, templateB64 string) (string, int, error) {
	requestID := b1UUID()
	params := url.Values{
		"x-dgw-appid":                 {"1522763855472543"},
		"x-dgw-appversion":            {"1.0.0"},
		"x-dgw-authtype":              {"15:0"},
		"x-dgw-version":               {"5"},
		"x-dgw-uuid":                  {"0"},
		"x-dgw-tier":                  {"prod"},
		"Authorization":               {authorization},
		"x-dgw-app-origin":            {"meta.ai"},
		"x-dgw-app-clippy-request-id": {requestID},
		"x-dgw-app-clippy-async":      {"true"},
	}
	ws, status, err := b1WSDial(ctx, b1MetaWSBase+"?"+params.Encode(), cookie)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return "", http.StatusUnauthorized, fmt.Errorf("%v — the ecto1: token or ecto_1_sess cookie is stale; re-capture both from meta.ai (DevTools > Network > WS > clippy request > Authorization query param, plus the ecto_1_sess cookie)", err)
		}
		return "", http.StatusBadGateway, err
	}
	defer ws.close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			ws.conn.Close()
		case <-done:
		}
	}()
	if err := ws.writeFrame(0x2, b1MetaIntroFrame(conversationID)); err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("meta ai websocket intro frame failed: %w", err)
	}
	promptFrame, err := b1MetaPromptFrame(prompt, conversationID, requestID, templateB64)
	if err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("meta ai prompt frame build failed: %w", err)
	}
	if err := ws.writeFrame(0x2, promptFrame); err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("meta ai websocket prompt frame failed: %w", err)
	}
	var accumulated strings.Builder
	for {
		// Idle timeout re-armed per frame: a long thinking turn that
		// keeps streaming is not cut, a silent gateway is.
		_ = ws.conn.SetReadDeadline(time.Now().Add(b1MetaWSIdleLimit))
		message, err := ws.readMessage()
		if err != nil {
			if ctx.Err() != nil {
				return "", 0, ctx.Err()
			}
			if accumulated.Len() > 0 {
				return accumulated.String(), http.StatusOK, nil
			}
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				return "", http.StatusBadGateway, fmt.Errorf("meta ai websocket timed out waiting for a reply (the ecto1: token may be stale — re-capture it from a fresh meta.ai session)")
			}
			return "", http.StatusBadGateway, fmt.Errorf("meta ai websocket closed with no reply: %w", err)
		}
		if len(message) > 0 && message[0] == b1MetaRejectType {
			return "", http.StatusUnauthorized, fmt.Errorf("meta ai gateway rejected the turn (0x0e frame): the ecto1: token is stale — re-capture it and the ecto_1_sess cookie from a fresh meta.ai session")
		}
		for _, event := range b1MetaWSEvents(string(message)) {
			switch event["type"] {
			case "full":
				response, _ := event["response"].(map[string]any)
				sections, _ := response["sections"].([]any)
				for _, rawSection := range sections {
					section, _ := rawSection.(map[string]any)
					viewModel, _ := section["view_model"].(map[string]any)
					primitive, _ := viewModel["primitive"].(map[string]any)
					text, _ := primitive["text"].(string)
					if text != "" && text != accumulated.String() {
						accumulated.Reset()
						accumulated.WriteString(text)
					}
				}
			case "patch":
				operations, _ := event["operations"].([]any)
				for _, rawOp := range operations {
					op, _ := rawOp.(map[string]any)
					if op["op"] == "delta" && op["path"] == "/sections/0/view_model/primitive/text" {
						if value, ok := op["value"].(string); ok {
							accumulated.WriteString(value)
						}
					}
				}
			}
		}
	}
}

func museSparkWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	messages := b1Messages(body)
	folded, latestUser, lastAssistant := b1MetaFoldedPrompt(messages)
	if folded == "" {
		return http.StatusBadRequest, "", fmt.Errorf("muse spark web needs a user message")
	}
	modelName := strings.TrimSpace(model)
	for _, prefix := range []string{"muse-spark-web/", "ms-web/"} {
		if strings.HasPrefix(strings.ToLower(modelName), prefix) {
			modelName = modelName[len(prefix):]
			break
		}
	}
	mode, known := b1MetaModes[strings.ToLower(modelName)]
	if !known {
		mode = "think_fast"
		modelName = "muse-spark"
	}
	cookie, authorization := b1MetaCredentials(secret)
	if cookie == "" && authorization == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("muse spark web needs your meta.ai session: paste the ecto_1_sess cookie AND the ecto1: websocket token (DevTools > Network > WS > clippy request > Authorization query param), e.g. ecto_1_sess=...; ecto1:...")
	}
	// Try for a fresh token (they live ~5 minutes); fall back to the
	// pasted one. Only a dead session with no pasted token is fatal
	// here — the gateway gives the final verdict on a stale token.
	if fresh, updatedCookie, sessionDead := b1MetaFreshToken(ctx, cookie); fresh != "" {
		authorization = fresh
		cookie = updatedCookie
	} else {
		cookie = updatedCookie
		if authorization == "" && sessionDead {
			return http.StatusUnauthorized, "", fmt.Errorf("meta ai rejected the session cookie (HTTP 401): your ecto_1_sess cookie has expired — sign in at meta.ai again and re-paste it with a fresh ecto1: token")
		}
		if authorization == "" {
			return http.StatusBadRequest, "", fmt.Errorf("muse spark web is missing the ecto1: websocket token and a fresh one could not be minted over plain HTTP (meta.ai serves a JS challenge; minting needs a real browser) — paste ecto_1_sess=...; ecto1:... captured from DevTools > Network > WS > clippy")
		}
	}

	// Continuation: reuse the cached conversation when this history
	// extends the turn we last answered.
	var kept []b1Message
	for _, m := range messages {
		if strings.TrimSpace(m.Text) != "" {
			kept = append(kept, m)
		}
	}
	continuationKey := ""
	var cached b1MetaCachedConv
	continuing := false
	if lastAssistant >= 0 && latestUser != "" && lastAssistant < len(kept) {
		continuationKey = b1MetaConvKey(cookie, modelName, kept[:lastAssistant+1])
		cached, continuing = b1MetaLookupConv(continuationKey)
	}
	conversationID := b1MetaConversationID()
	branchPath := "0"
	prompt := folded
	template := b1MetaHomeTemplateB64
	if continuing {
		conversationID = cached.conversationID
		branchPath = cached.branchPath
		prompt = latestUser
		template = b1MetaChatTemplateB64
	}

	// Warmup initialises the conversation, then the mode switch sets
	// its reasoning level; the message itself goes over the websocket.
	if status, _, err := b1MetaGraphQL(ctx, b1MetaWarmupDoc,
		map[string]any{"conversationId": conversationID}, cookie, "warmup"); err != nil {
		b1MetaEvictConv(continuationKey)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return http.StatusUnauthorized, "", fmt.Errorf("%v — your meta.ai ecto_1_sess cookie may be missing or expired; re-paste it from DevTools", err)
		}
		return http.StatusBadGateway, "", err
	}
	if status, _, err := b1MetaGraphQL(ctx, b1MetaModeDoc,
		map[string]any{"input": map[string]any{"conversationId": conversationID, "mode": mode}}, cookie, "mode switch"); err != nil {
		b1MetaEvictConv(continuationKey)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return http.StatusUnauthorized, "", fmt.Errorf("%v — your meta.ai ecto_1_sess cookie may be missing or expired; re-paste it from DevTools", err)
		}
		return http.StatusBadGateway, "", err
	}
	content, status, err := b1MetaWSChat(ctx, prompt, conversationID, authorization, cookie, template)
	if err != nil {
		b1MetaEvictConv(continuationKey)
		if status == 0 {
			status = http.StatusBadGateway
		}
		return status, "", err
	}
	if strings.TrimSpace(content) == "" {
		b1MetaEvictConv(continuationKey)
		return http.StatusBadGateway, "", fmt.Errorf("meta ai returned no assistant content")
	}
	writePrefix := append(append([]b1Message{}, kept...), b1Message{Role: "assistant", Text: content})
	b1MetaRememberConv(b1MetaConvKey(cookie, modelName, writePrefix), conversationID, branchPath)
	return http.StatusOK, content, nil
}
