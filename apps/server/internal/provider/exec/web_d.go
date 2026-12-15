package exec

// Web-login executors for HuggingChat, HyperAgent, Inner.ai and Kimi Web.
// Endpoints, headers and stream shapes follow OmniRoute (MIT); see
// THIRD_PARTY_NOTICES.md. Each provider keeps its own prefixed helpers so
// parallel web_a.go / web_b.go workers cannot collide in this package.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// HuggingChat (huggingface.co/chat) — hf-chat session cookie.
// Flow: POST /chat/conversation {model, preprompt?} -> {conversationId}
// (merge Set-Cookie), GET /chat/api/v2/conversations/{id} -> rootMessageId,
// POST /chat/conversation/{id} multipart data=JSON -> JSONL token stream.
// ---------------------------------------------------------------------------

const (
	huggingchatBase          = "https://huggingface.co"
	huggingchatDefaultModel  = "baidu/ERNIE-4.5-VL-424B-A47B-Base-PT"
	huggingchatCookieName    = "hf-chat"
	huggingchatUserAgent     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	huggingchatRePasteAdvice = "log in to huggingface.co/chat, open DevTools > Application > Cookies, and re-paste the hf-chat cookie value (or the full Cookie header)"
)

type huggingchatMessage struct {
	Role    string
	Content string
}

func huggingchatMessages(body []byte) []huggingchatMessage {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	out := make([]huggingchatMessage, 0, len(doc.Messages))
	for _, m := range doc.Messages {
		out = append(out, huggingchatMessage{Role: strings.ToLower(strings.TrimSpace(m.Role)), Content: strings.TrimSpace(messageText(m.Content))})
	}
	return out
}

// huggingchatCookieHeader accepts a bare hf-chat value, a full Cookie
// header, a "Cookie:"/"Bearer" prefixed paste, a JSON cookie-editor array,
// or a JSON object carrying the cookie under a known field.
func huggingchatCookieHeader(secret string) string {
	raw := strings.TrimSpace(secret)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "[") {
		var entries []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &entries) == nil {
			parts := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.Name != "" {
					parts = append(parts, e.Name+"="+e.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	if strings.HasPrefix(raw, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			for _, key := range []string{"cookie", "Cookie", "hf-chat", "sessionCookie", "access_token", "accessToken", "token", "apiKey", "api_key"} {
				if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
					raw = strings.TrimSpace(v)
					break
				}
			}
		}
	}
	raw = huggingchatStripPastePrefix(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "=") {
		return raw
	}
	return huggingchatCookieName + "=" + raw
}

func huggingchatStripPastePrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 7 && strings.EqualFold(raw[:7], "bearer ") {
		raw = strings.TrimSpace(raw[7:])
	}
	if len(raw) > 7 && strings.EqualFold(raw[:7], "cookie:") {
		raw = strings.TrimSpace(raw[7:])
	}
	return raw
}

func huggingchatPrompt(messages []huggingchatMessage) (inputs, systemPrompt string) {
	var system []string
	var convo []huggingchatMessage
	for _, m := range messages {
		if m.Content == "" {
			continue
		}
		switch m.Role {
		case "system", "developer":
			system = append(system, m.Content)
		case "user", "assistant":
			convo = append(convo, m)
		}
	}
	systemPrompt = strings.Join(system, "\n\n")
	if len(convo) == 0 {
		return systemPrompt, ""
	}
	if len(convo) == 1 && convo[0].Role == "user" {
		return convo[0].Content, systemPrompt
	}
	lines := make([]string, 0, len(convo)+1)
	for _, m := range convo {
		label := "User"
		if m.Role == "assistant" {
			label = "Assistant"
		}
		lines = append(lines, label+": "+m.Content)
	}
	lines = append(lines, "Assistant:")
	return strings.Join(lines, "\n\n"), systemPrompt
}

func huggingchatHeaders(req *http.Request, cookie string) {
	browserHeaders(req, huggingchatBase)
	req.Header.Set("Referer", huggingchatBase+"/chat/")
	req.Header.Set("User-Agent", huggingchatUserAgent)
	req.Header.Set("Cookie", cookie)
}

func huggingchatChallenge(body []byte) bool {
	lower := strings.ToLower(string(body))
	for _, marker := range []string{"captcha", "cf-challenge", "challenge-platform", "just a moment", "verify you are human", "are you a robot"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func huggingchatUpstreamError(what string, status int, raw []byte) error {
	switch {
	case huggingchatChallenge(raw):
		return fmt.Errorf("huggingchat %s hit a captcha/challenge page (HTTP %d); open huggingface.co/chat in a browser, pass the check, then re-paste the hf-chat cookie: %s", what, status, clip(raw))
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("huggingchat %s auth failed (HTTP %d) — the hf-chat session cookie may be missing or expired; %s: %s", what, status, huggingchatRePasteAdvice, clip(raw))
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("huggingchat %s rate limited (HTTP 429), wait a moment and retry: %s", what, clip(raw))
	default:
		return fmt.Errorf("huggingchat %s returned HTTP %d: %s", what, status, clip(raw))
	}
}

func huggingchatDo(req *http.Request) (int, http.Header, []byte, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw := streamDoBody(req.Context(), resp.Body, resp.StatusCode, 8<<20)
	return resp.StatusCode, resp.Header, raw, nil
}

// huggingchatMergeSetCookie folds response Set-Cookie pairs into the
// Cookie header sent on later calls (the create call rotates hf-chat).
func huggingchatMergeSetCookie(cookie string, header http.Header) string {
	order := []string{}
	values := map[string]string{}
	add := func(name, value string) {
		if name == "" || value == "" {
			return
		}
		if _, seen := values[name]; !seen {
			order = append(order, name)
		}
		values[name] = value
	}
	for _, part := range strings.Split(cookie, ";") {
		part = strings.TrimSpace(part)
		if eq := strings.Index(part, "="); eq > 0 {
			add(strings.TrimSpace(part[:eq]), part[eq+1:])
		}
	}
	resp := &http.Response{Header: header}
	for _, c := range resp.Cookies() {
		add(c.Name, c.Value)
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+values[name])
	}
	return strings.Join(parts, "; ")
}

func huggingchatParentID(raw []byte) string {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	if inner := mapAt(doc, "json"); inner != nil {
		doc = inner
	}
	if id := dig(doc, "rootMessageId"); id != "" {
		return id
	}
	if messages, ok := doc["messages"].([]any); ok && len(messages) > 0 {
		if last, ok := messages[len(messages)-1].(map[string]any); ok {
			return dig(last, "id")
		}
	}
	return ""
}

// huggingchatParseJSONL collects {type:"stream",token} deltas (tokens are
// NUL-padded), prefers a {type:"finalAnswer",text}, and surfaces
// {type:"status",status:"error"} as an error.
func huggingchatParseJSONL(raw []byte) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch dig(event, "type") {
		case "stream":
			out.WriteString(strings.ReplaceAll(dig(event, "token"), "\x00", ""))
		case "finalAnswer":
			if text := dig(event, "text"); text != "" {
				return text, nil
			}
		case "status":
			if dig(event, "status") == "error" {
				msg := dig(event, "message")
				if msg == "" {
					msg = "generation error"
				}
				return "", fmt.Errorf("huggingchat generation failed: %s", msg)
			}
		}
	}
	return out.String(), nil
}

func huggingchatUUID() string {
	id := randomID()
	return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:32]
}

func huggingchatWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	if strings.HasPrefix(strings.TrimSpace(secret), "enc:v1:") {
		return http.StatusUnauthorized, "", fmt.Errorf("huggingchat credentials are encrypted but the storage key is not loaded; re-save the hf-chat cookie")
	}
	cookie := huggingchatCookieHeader(secret)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("huggingchat needs a session cookie; %s", huggingchatRePasteAdvice)
	}
	messages := huggingchatMessages(body)
	if len(messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("huggingchat needs a non-empty messages array")
	}
	inputs, systemPrompt := huggingchatPrompt(messages)
	if strings.TrimSpace(inputs) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("huggingchat needs a user message")
	}
	model = strings.TrimSpace(strings.TrimPrefix(model, "huggingchat/"))
	if model == "" {
		model = huggingchatDefaultModel
	}

	// 1. Create the conversation.
	createBody := map[string]any{"model": model}
	if systemPrompt != "" {
		createBody["preprompt"] = systemPrompt
	}
	rawCreate, _ := json.Marshal(createBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, huggingchatBase+"/chat/conversation", bytes.NewReader(rawCreate))
	if err != nil {
		return 0, "", err
	}
	huggingchatHeaders(req, cookie)
	status, header, raw, err := huggingchatDo(req)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat conversation creation failed: %w", err)
	}
	if status >= 400 {
		return status, "", huggingchatUpstreamError("conversation creation", status, raw)
	}
	var created map[string]any
	_ = json.Unmarshal(raw, &created)
	conversationID := dig(created, "conversationId")
	if conversationID == "" {
		conversationID = dig(created, "id")
	}
	if conversationID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat did not return a conversationId: %s", clip(raw))
	}
	cookie = huggingchatMergeSetCookie(cookie, header)

	// 2. Resolve the initial parent (root) message id.
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, huggingchatBase+"/chat/api/v2/conversations/"+url.PathEscape(conversationID), nil)
	if err != nil {
		return 0, "", err
	}
	huggingchatHeaders(req, cookie)
	req.Header.Del("Content-Type")
	status, _, raw, err = huggingchatDo(req)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat conversation lookup failed: %w", err)
	}
	if status >= 400 {
		return status, "", huggingchatUpstreamError("conversation lookup", status, raw)
	}
	parentID := huggingchatParentID(raw)
	if parentID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat did not return an initial parent message id: %s", clip(raw))
	}

	// 3. Send the message as multipart form data; reply is JSONL.
	timezone := os.Getenv("TZ")
	if timezone == "" {
		timezone = "UTC"
	}
	sendData, _ := json.Marshal(map[string]any{
		"inputs":                 inputs,
		"is_retry":               false,
		"is_continue":            false,
		"generationId":           huggingchatUUID(),
		"selectedMcpServerNames": []any{},
		"selectedMcpServers":     []any{},
		"timezone":               timezone,
		"id":                     parentID,
	})
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	if err := writer.WriteField("data", string(sendData)); err != nil {
		return 0, "", err
	}
	if err := writer.Close(); err != nil {
		return 0, "", err
	}
	req, err = http.NewRequestWithContext(withLineDelta(ctx, func(line string) string { t, _ := huggingchatParseJSONL([]byte(line)); return t }), http.MethodPost, huggingchatBase+"/chat/conversation/"+url.PathEscape(conversationID), &form)
	if err != nil {
		return 0, "", err
	}
	huggingchatHeaders(req, cookie)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	status, _, raw, err = huggingchatDo(req)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat message send failed: %w", err)
	}
	if status >= 400 {
		if status == http.StatusNotFound {
			return status, "", fmt.Errorf("huggingchat model not found: %s (HTTP 404), check the model id: %s", model, clip(raw))
		}
		return status, "", huggingchatUpstreamError("message send", status, raw)
	}
	text, err := huggingchatParseJSONL(raw)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("huggingchat returned an empty reply: %s", clip(raw))
	}
	return status, text, nil
}

// ---------------------------------------------------------------------------
// HyperAgent (hyperagent.com) — full browser Cookie header.
// Flow: POST /api/threads {} -> {id} (fallback GET /threads/new redirect),
// PATCH /api/threads/{id} {modelId, defaultSubagentModel, runtimeId,
// executionMode:"auto"}, POST /api/threads/{id}/chat -> SSE text events.
// Multi-turn reuses a sticky thread+session keyed by cookie + first user
// turn, or explicit hyperagent_thread_id / session_id in the request body.
// ---------------------------------------------------------------------------

const (
	hyperagentOrigin    = "https://hyperagent.com"
	hyperagentUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
	hyperagentRePaste   = "paste the full Cookie header from hyperagent.com (DevTools > Network > any document request > Request Headers > Cookie)"
)

var (
	hyperagentThreadIDPattern = regexp.MustCompile(`(?i)/thread/([A-Za-z0-9_-]{10,})`)
	hyperagentCUIDPattern     = regexp.MustCompile(`(?i)cm[a-z0-9]{20,}`)
	hyperagentModelAliases    = map[string]string{
		"fable": "fable-latest", "fable-5": "fable-latest", "fable5": "fable-latest",
		"claude-fable": "fable-latest", "fable-latest": "fable-latest", "claude-fable-5": "claude-fable-5",
		"opus": "opus-latest", "opus-latest": "opus-latest", "opus-4-8": "claude-opus-4-8",
		"opus-4.8": "claude-opus-4-8", "claude-opus-4-8": "claude-opus-4-8",
		"claude-opus-4.8": "claude-opus-4-8", "claude-opus-latest": "opus-latest",
		"sonnet": "sonnet-latest", "sonnet-latest": "sonnet-latest", "sonnet-5": "claude-sonnet-5",
		"claude-sonnet-5": "claude-sonnet-5", "claude-sonnet-latest": "sonnet-latest",
		"haiku": "sonnet-latest", "haiku-4": "sonnet-latest", "claude-haiku-4": "sonnet-latest",
	}
)

type hyperagentBinding struct {
	threadID  string
	sessionID string
	updatedAt time.Time
}

var (
	hyperagentMu      sync.Mutex
	hyperagentThreads = map[string]hyperagentBinding{}
)

func hyperagentCookie(secret string) string {
	raw := strings.TrimSpace(secret)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "[") {
		var entries []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &entries) == nil {
			parts := make([]string, 0, len(entries))
			for _, e := range entries {
				if e.Name != "" {
					parts = append(parts, e.Name+"="+e.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	if strings.HasPrefix(raw, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			for _, key := range []string{"cookie", "Cookie", "sessionCookie", "authCookie", "accessToken", "access_token", "token", "apiKey", "api_key"} {
				if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
					raw = strings.TrimSpace(v)
					break
				}
			}
			if ps := mapAt(doc, "providerSpecificData"); ps != nil && strings.HasPrefix(raw, "{") {
				for _, key := range []string{"cookie", "sessionCookie", "authCookie", "Cookie"} {
					if v, ok := ps[key].(string); ok && strings.TrimSpace(v) != "" {
						raw = strings.TrimSpace(v)
						break
					}
				}
			}
		}
	}
	if len(raw) > 7 && strings.EqualFold(raw[:7], "cookie:") {
		raw = strings.TrimSpace(raw[7:])
	}
	return raw
}

func hyperagentWireModel(model string) string {
	m := strings.TrimSpace(model)
	for _, prefix := range []string{"hyperagent/", "hyper/", "ha/"} {
		m = strings.TrimPrefix(m, prefix)
	}
	if m == "" {
		return "opus-latest"
	}
	compact := strings.NewReplacer(" ", "-", "_", "-").Replace(strings.ToLower(m))
	if wire, ok := hyperagentModelAliases[compact]; ok {
		return wire
	}
	if wire, ok := hyperagentModelAliases[strings.ToLower(m)]; ok {
		return wire
	}
	return m
}

func hyperagentSubagentModel(wire string) string {
	lower := strings.ToLower(wire)
	switch {
	case strings.Contains(lower, "fable"):
		return "fable"
	case strings.Contains(lower, "sonnet"):
		return "sonnet"
	case strings.Contains(lower, "haiku"):
		return "haiku"
	default:
		return "opus"
	}
}

func hyperagentHeaders(req *http.Request, cookie string) {
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", hyperagentOrigin)
	req.Header.Set("Referer", hyperagentOrigin+"/")
	req.Header.Set("User-Agent", hyperagentUserAgent)
}

func hyperagentUUID() string {
	id := randomID()
	return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:32]
}

// hyperagentClient does not follow redirects: thread creation answers with
// a Location the executor must read itself.
func hyperagentClient() *http.Client {
	base := webClient()
	return &http.Client{
		Transport: base.Transport,
		Timeout:   base.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func hyperagentDo(req *http.Request) (int, http.Header, []byte, error) {
	resp, err := hyperagentClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw := streamDoBody(req.Context(), resp.Body, resp.StatusCode, 8<<20)
	return resp.StatusCode, resp.Header, raw, nil
}

func hyperagentChallenge(body []byte) bool {
	lower := strings.ToLower(string(body))
	for _, marker := range []string{"captcha", "cf-challenge", "challenge-platform", "just a moment", "verify you are human"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func hyperagentUpstreamError(what string, status int, raw []byte) error {
	switch {
	case hyperagentChallenge(raw):
		return fmt.Errorf("hyperagent %s hit a captcha/challenge page (HTTP %d); open hyperagent.com in a browser, pass the check, then %s: %s", what, status, hyperagentRePaste, clip(raw))
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("hyperagent %s auth failed (HTTP %d) — the session cookie may be expired; %s: %s", what, status, hyperagentRePaste, clip(raw))
	default:
		return fmt.Errorf("hyperagent %s returned HTTP %d: %s", what, status, clip(raw))
	}
}

func hyperagentThreadIDFromURL(value string) string {
	if m := hyperagentThreadIDPattern.FindStringSubmatch(value); m != nil {
		return m[1]
	}
	if m := hyperagentCUIDPattern.FindString(value); m != "" {
		return m
	}
	return ""
}

func hyperagentCreateThread(ctx context.Context, cookie string) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hyperagentOrigin+"/api/threads", strings.NewReader(`{}`))
	if err != nil {
		return "", 0, err
	}
	hyperagentHeaders(req, cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", hyperagentUUID())
	status, header, raw, err := hyperagentDo(req)
	if err == nil {
		if id := hyperagentThreadIDFromURL(header.Get("Location")); id != "" {
			return id, status, nil
		}
		if status >= 200 && status < 300 {
			var doc map[string]any
			if json.Unmarshal(raw, &doc) == nil {
				for _, key := range []string{"id", "threadId", "thread_id"} {
					if id := dig(doc, key); id != "" {
						return id, status, nil
					}
				}
				if id := dig(doc, "thread", "id"); id != "" {
					return id, status, nil
				}
			}
			if id := hyperagentCUIDPattern.FindString(string(raw)); id != "" {
				return id, status, nil
			}
		}
	}

	// Fallback: the Next.js new-thread page redirects to /thread/{id}.
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, hyperagentOrigin+"/threads/new", nil)
	if err != nil {
		return "", 0, err
	}
	hyperagentHeaders(req, cookie)
	req.Header.Set("Rsc", "1")
	req.Header.Set("Next-Url", "/")
	req.Header.Set("X-Request-Id", hyperagentUUID())
	status, header, raw, err = hyperagentDo(req)
	if err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("hyperagent thread creation failed: %w", err)
	}
	for _, loc := range []string{header.Get("Location"), header.Get("X-Middleware-Rewrite")} {
		if id := hyperagentThreadIDFromURL(loc); id != "" {
			return id, status, nil
		}
	}
	if status >= 200 && status < 400 {
		if id := hyperagentThreadIDFromURL(string(raw)); id != "" {
			return id, status, nil
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || hyperagentChallenge(raw) {
		return "", status, hyperagentUpstreamError("thread creation", status, raw)
	}
	return "", status, fmt.Errorf("hyperagent could not create a thread (HTTP %d); ensure the session cookie is valid and not expired — %s: %s", status, hyperagentRePaste, clip(raw))
}

func hyperagentConfigureThread(ctx context.Context, cookie, threadID, wireModel string) (int, error) {
	payload, _ := json.Marshal(map[string]any{
		"modelId":              wireModel,
		"defaultSubagentModel": hyperagentSubagentModel(wireModel),
		"runtimeId":            "claude-agents-sdk",
		"executionMode":        "auto",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, hyperagentOrigin+"/api/threads/"+url.PathEscape(threadID), bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	hyperagentHeaders(req, cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", hyperagentUUID())
	req.Header.Set("Referer", hyperagentOrigin+"/thread/"+threadID)
	status, _, raw, err := hyperagentDo(req)
	if err != nil {
		return http.StatusBadGateway, fmt.Errorf("hyperagent configure thread failed: %w", err)
	}
	if status >= 400 {
		return status, hyperagentUpstreamError("configure thread", status, raw)
	}
	return status, nil
}

func hyperagentChatBody(content string, sessionID *string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"sessionId":               sessionID,
		"unifiedStream":           true,
		"searchMode":              "exa",
		"enableExecuteScript":     false,
		"enablePersistentSandbox": true,
		"enableWebpage":           true,
		"enableSlides":            true,
		"tablesEnabled":           true,
		"enableWebSearch":         true,
		"enableBrowser":           true,
		"enableImageGeneration":   true,
		"enableVideoGeneration":   true,
		"enableAudioGeneration":   true,
		"enableTranscription":     true,
		"enableAvatarVideo":       true,
		"enableExaFindSimilar":    true,
		"enableExaAnswer":         true,
		"enableExaResearch":       true,
		"enableExaWebsets":        true,
		"enableGeoTools":          true,
		"hyperAppsEnabled":        false,
		"documentsEnabled":        true,
		"enableThreadSearch":      true,
		"residentialProxyEnabled": false,
		"solveCaptchasEnabled":    true,
		"content":                 content,
		"debug":                   false,
		"enabledIntegrations":     []any{},
		"integrationMode":         "open",
		"globalTablesEnabled":     true,
	})
	return raw
}

// hyperagentParseSSE accumulates type:"text" content, captures the
// session_start id, ignores thinking, and surfaces stream errors.
func hyperagentParseSSE(raw []byte) (text, sessionID string, events int, err error) {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(payload), &event) != nil {
			continue
		}
		events++
		switch dig(event, "type") {
		case "text":
			out.WriteString(dig(event, "content"))
		case "session_start":
			if id := dig(event, "sessionId"); id != "" {
				sessionID = id
			}
		case "error", "stream_error":
			msg := dig(event, "content")
			if msg == "" {
				msg = dig(event, "message")
			}
			if msg == "" {
				msg = dig(event, "error")
			}
			if msg == "" {
				msg = "stream error"
			}
			return "", "", events, fmt.Errorf("hyperagent stream error: %s", msg)
		}
	}
	return out.String(), sessionID, events, nil
}

func hyperagentLastUserText(messages []huggingchatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		switch messages[i].Role {
		case "user", "human", "tool", "function":
			if messages[i].Content != "" {
				return messages[i].Content
			}
		}
	}
	return ""
}

func hyperagentStickyKey(cookie string, messages []huggingchatMessage) string {
	for _, m := range messages {
		if (m.Role == "user" || m.Role == "human") && len(strings.TrimSpace(m.Content)) >= 2 {
			sum := sha256.Sum256([]byte(cookie + "\x00" + strings.TrimSpace(m.Content)))
			return hex.EncodeToString(sum[:16])
		}
	}
	return ""
}

func hyperagentLookupBinding(key string) (hyperagentBinding, bool) {
	hyperagentMu.Lock()
	defer hyperagentMu.Unlock()
	binding, ok := hyperagentThreads[key]
	return binding, ok
}

func hyperagentStoreBinding(key string, binding hyperagentBinding) {
	if key == "" {
		return
	}
	binding.updatedAt = time.Now()
	hyperagentMu.Lock()
	defer hyperagentMu.Unlock()
	hyperagentThreads[key] = binding
	for len(hyperagentThreads) > 200 {
		oldestKey := ""
		var oldest time.Time
		for k, v := range hyperagentThreads {
			if oldestKey == "" || v.updatedAt.Before(oldest) {
				oldestKey, oldest = k, v.updatedAt
			}
		}
		delete(hyperagentThreads, oldestKey)
	}
}

func hyperagentSendChat(ctx context.Context, cookie, threadID, content string, sessionID *string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(withLineDelta(ctx, func(line string) string { t, _, _, _ := hyperagentParseSSE([]byte(line)); return t }), http.MethodPost, hyperagentOrigin+"/api/threads/"+url.PathEscape(threadID)+"/chat", bytes.NewReader(hyperagentChatBody(content, sessionID)))
	if err != nil {
		return 0, nil, err
	}
	hyperagentHeaders(req, cookie)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Referer", hyperagentOrigin+"/thread/"+threadID)
	req.Header.Set("X-Request-Id", hyperagentUUID())
	status, _, raw, err := hyperagentDo(req)
	return status, raw, err
}

func hyperagentWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie := hyperagentCookie(secret)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("hyperagent needs a session cookie; %s", hyperagentRePaste)
	}
	messages := huggingchatMessages(body)
	userText := hyperagentLastUserText(messages)
	if userText == "" {
		return http.StatusBadRequest, "", fmt.Errorf("hyperagent needs a user message")
	}
	var bodyDoc map[string]any
	_ = json.Unmarshal(body, &bodyDoc)
	if model == "" {
		model = dig(bodyDoc, "model")
	}
	wireModel := hyperagentWireModel(model)

	threadID := dig(bodyDoc, "hyperagent_thread_id")
	if threadID == "" {
		threadID = dig(bodyDoc, "thread_id")
	}
	sessionID := dig(bodyDoc, "hyperagent_session_id")
	if sessionID == "" {
		sessionID = dig(bodyDoc, "session_id")
	}
	stickyKey := hyperagentStickyKey(cookie, messages)
	hasAssistant := false
	for _, m := range messages {
		if m.Role == "assistant" {
			hasAssistant = true
		}
	}
	if threadID == "" && hasAssistant && stickyKey != "" {
		if binding, ok := hyperagentLookupBinding(stickyKey); ok && binding.threadID != "" {
			threadID = binding.threadID
			if sessionID == "" {
				sessionID = binding.sessionID
			}
		}
	}

	run := func() (int, string, string, error) {
		// Returns status, text, session id, error. Retries once on a stale thread.
		for attempt := 0; attempt < 2; attempt++ {
			if threadID == "" {
				id, status, err := hyperagentCreateThread(ctx, cookie)
				if err != nil {
					if status == 0 {
						status = http.StatusBadGateway
					}
					return status, "", "", err
				}
				threadID = id
				sessionID = ""
			}
			if status, err := hyperagentConfigureThread(ctx, cookie, threadID, wireModel); err != nil {
				return status, "", "", err
			}
			var sessionPtr *string
			if sessionID != "" {
				sessionPtr = &sessionID
			}
			status, raw, err := hyperagentSendChat(ctx, cookie, threadID, userText, sessionPtr)
			if err != nil {
				return http.StatusBadGateway, "", "", fmt.Errorf("hyperagent chat failed: %w", err)
			}
			if status >= 400 {
				lower := strings.ToLower(string(raw))
				if attempt == 0 && (status == http.StatusNotFound || strings.Contains(lower, "not found") || strings.Contains(lower, "unknown thread")) {
					threadID = ""
					sessionID = ""
					continue
				}
				return status, "", "", hyperagentUpstreamError("chat", status, raw)
			}
			text, streamSession, events, err := hyperagentParseSSE(raw)
			if err != nil {
				return http.StatusBadGateway, "", "", err
			}
			if strings.TrimSpace(text) == "" {
				return http.StatusBadGateway, "", "", fmt.Errorf("hyperagent returned empty content (events=%d): %s", events, clip(raw))
			}
			if streamSession == "" {
				streamSession = sessionID
			}
			return status, text, streamSession, nil
		}
		return http.StatusBadGateway, "", "", fmt.Errorf("hyperagent chat failed after thread retry")
	}

	status, text, finalSession, err := run()
	if err != nil {
		return status, "", err
	}
	hyperagentStoreBinding(stickyKey, hyperagentBinding{threadID: threadID, sessionID: finalSession})
	return status, text, nil
}

// ---------------------------------------------------------------------------
// Inner.ai (app.innerai.com) — `token` cookie (JWT) plus optional email.
// Flow: GET platformapi.../users/profile (email, non-fatal),
// GET platformapi.../ai_models (resolve llm_model -> UUID, cached 1h),
// POST chatapi.innerai.com/chat -> SSE {type:"text",item:"..."}.
// ---------------------------------------------------------------------------

const (
	innerAIChatURL    = "https://chatapi.innerai.com/chat"
	innerAIProfileURL = "https://platformapi.innerai.com/api/v1/users/profile"
	innerAIModelsURL  = "https://platformapi.innerai.com/api/v1/ai_models"
	innerAIUserAgent  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	innerAIRePaste    = "re-paste your token cookie from DevTools > Application > Cookies > .innerai.com (cookie name: token)"
)

var innerAINonTextPattern = regexp.MustCompile(`(?i)image|video|audio|img|vid|sound|music|voice|tts|stt|track|clip|avatar|cartoon|flux|stable.diff|recraft|ideogram|leonardo|magnific|bria|seedream|luma|kling|pika|veo|wan-|heygen|did-|vidu|pixverse|sora-|gen-[0-9]|playground|gemini-fal|gamma|lyria|clothes|whisper`)

type innerAIModel struct {
	ID          string
	LLMModel    string
	Enable      *bool
	Unavailable bool
	ProOnly     bool
	UltraOnly   bool
	Categories  []string
}

type innerAICredential struct {
	email    string
	deviceID string
}

var (
	innerAIMu          sync.Mutex
	innerAICredCache   = map[string]innerAICredential{}
	innerAIModelsCache = map[string]struct {
		models    []innerAIModel
		expiresAt time.Time
	}{}
)

// innerAIParseCredential accepts a bare JWT, "token=<jwt>", a full cookie
// header carrying the token pair, "<jwt> user@example.com", or a JSON
// object with token/access_token and email fields.
func innerAIParseCredential(secret string) (token, email string) {
	raw := strings.TrimSpace(secret)
	if raw == "" {
		return "", ""
	}
	if strings.HasPrefix(raw, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			for _, key := range []string{"token", "access_token", "accessToken", "apiKey", "api_key", "cookie"} {
				if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
					raw = strings.TrimSpace(v)
					break
				}
			}
			if v, ok := doc["email"].(string); ok {
				email = strings.TrimSpace(v)
			}
		}
	}
	if idx := strings.LastIndex(raw, " "); idx > 0 {
		suffix := strings.TrimSpace(raw[idx+1:])
		if strings.Contains(suffix, "@") && !strings.ContainsAny(suffix, "=;") {
			if email == "" {
				email = suffix
			}
			raw = strings.TrimSpace(raw[:idx])
		}
	}
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if eq := strings.Index(part, "="); eq > 0 && strings.EqualFold(strings.TrimSpace(part[:eq]), "token") {
			return strings.TrimSpace(part[eq+1:]), email
		}
	}
	if eq := strings.Index(raw, "="); eq > 0 && !strings.HasPrefix(raw, "eyJ") {
		raw = strings.TrimSpace(raw[eq+1:])
	}
	return strings.TrimSpace(strings.Split(raw, ";")[0]), email
}

func innerAIJWTPayload(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil
		}
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc
}

func innerAIHeaders(req *http.Request, token, email, deviceID string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", innerAIUserAgent)
	req.Header.Set("Cookie", "token="+token)
	req.Header.Set("USER-TOKEN", token)
	req.Header.Set("DEVICE-ID", deviceID)
	req.Header.Set("Origin", "https://app.innerai.com")
	req.Header.Set("Referer", "https://app.innerai.com/")
	if email != "" {
		req.Header.Set("USER-EMAIL", email)
	}
}

func innerAIDo(req *http.Request) (int, []byte, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw := streamDoBody(req.Context(), resp.Body, resp.StatusCode, 8<<20)
	return resp.StatusCode, raw, nil
}

func innerAICacheKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func innerAIResolveCredential(ctx context.Context, token, credEmail string) innerAICredential {
	key := innerAICacheKey(token)
	innerAIMu.Lock()
	cached, ok := innerAICredCache[key]
	innerAIMu.Unlock()
	if ok {
		return cached
	}
	payload := innerAIJWTPayload(token)
	deviceID := ""
	for _, field := range []string{"device_id", "deviceId", "device-id", "did"} {
		if v, ok := payload[field].(string); ok && strings.TrimSpace(v) != "" {
			deviceID = strings.TrimSpace(v)
			break
		}
	}
	email := ""
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, innerAIProfileURL, nil); err == nil {
		innerAIHeaders(req, token, "", deviceID)
		req.Header.Del("Content-Type")
		if deviceID == "" {
			req.Header.Del("DEVICE-ID")
		}
		if status, raw, err := innerAIDo(req); err == nil && status >= 200 && status < 300 {
			var doc map[string]any
			if json.Unmarshal(raw, &doc) == nil {
				for _, path := range [][]string{{"data", "email"}, {"user", "email"}, {"profile", "email"}, {"email"}} {
					if v := dig(doc, path...); v != "" {
						email = v
						break
					}
				}
			}
		}
	}
	if email == "" {
		email = credEmail
	}
	if email == "" {
		if sub, ok := payload["sub"].(string); ok && strings.Contains(sub, "@") {
			email = sub
		}
	}
	cred := innerAICredential{email: email, deviceID: deviceID}
	innerAIMu.Lock()
	if len(innerAICredCache) >= 1000 {
		innerAICredCache = map[string]innerAICredential{}
	}
	innerAICredCache[key] = cred
	innerAIMu.Unlock()
	return cred
}

func innerAIForgetCredential(token string) {
	innerAIMu.Lock()
	delete(innerAICredCache, innerAICacheKey(token))
	innerAIMu.Unlock()
}

// innerAIResolveModels returns the filtered live catalog. A 401/403 is
// fatal (expired token); other failures return an empty list so the caller
// can still try a synthetic model entry, matching OmniRoute.
func innerAIResolveModels(ctx context.Context, token string, cred innerAICredential) ([]innerAIModel, int, error) {
	key := innerAICacheKey(token)
	innerAIMu.Lock()
	if cached, ok := innerAIModelsCache[key]; ok && time.Now().Before(cached.expiresAt) {
		models := cached.models
		innerAIMu.Unlock()
		return models, http.StatusOK, nil
	}
	innerAIMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, innerAIModelsURL, nil)
	if err != nil {
		return nil, 0, nil
	}
	innerAIHeaders(req, token, cred.email, cred.deviceID)
	req.Header.Del("Content-Type")
	status, raw, err := innerAIDo(req)
	if err != nil {
		return nil, 0, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		innerAIForgetCredential(token)
		return nil, status, fmt.Errorf("inner-ai /ai-models authentication failed (HTTP %d) — %s: %s", status, innerAIRePaste, clip(raw))
	}
	if status >= 400 {
		return nil, status, nil
	}
	var list []map[string]any
	if json.Unmarshal(raw, &list) != nil {
		var doc map[string]any
		if json.Unmarshal(raw, &doc) == nil {
			for _, field := range []string{"data", "ai_models"} {
				if arr, ok := doc[field].([]any); ok {
					for _, item := range arr {
						if entry, ok := item.(map[string]any); ok {
							list = append(list, entry)
						}
					}
					break
				}
			}
		}
	}
	payload := innerAIJWTPayload(token)
	plan := ""
	for _, field := range []string{"plan", "tier", "subscription"} {
		if v, ok := payload[field].(string); ok && v != "" {
			plan = strings.ToLower(v)
			break
		}
	}
	isUltra := strings.Contains(plan, "ultra") || strings.Contains(plan, "enterprise")
	isPro := isUltra || strings.Contains(plan, "pro") || strings.Contains(plan, "plus")

	models := []innerAIModel{}
	for _, entry := range list {
		m := innerAIModel{
			ID:          dig(entry, "id"),
			LLMModel:    dig(entry, "llm_model"),
			Unavailable: entry["unavailable_api"] == true,
			ProOnly:     entry["pro_only"] == true,
			UltraOnly:   entry["ultra_only"] == true,
		}
		if enable, ok := entry["enable"].(bool); ok {
			m.Enable = &enable
		}
		if cats, ok := entry["ai_model_categories"].([]any); ok {
			for _, c := range cats {
				if cat, ok := c.(map[string]any); ok {
					name := dig(cat, "unique_identifier")
					if name == "" {
						name = dig(cat, "name")
					}
					m.Categories = append(m.Categories, strings.ToLower(name))
				}
			}
		}
		if m.Enable != nil && !*m.Enable {
			continue
		}
		if m.Unavailable || (m.UltraOnly && !isUltra) || (m.ProOnly && !isPro) {
			continue
		}
		if len(m.Categories) > 0 {
			isText := false
			for _, c := range m.Categories {
				if c == "text" {
					isText = true
				}
			}
			if !isText {
				continue
			}
		} else if innerAINonTextPattern.MatchString(m.LLMModel) {
			continue
		}
		models = append(models, m)
	}
	innerAIMu.Lock()
	if len(innerAIModelsCache) >= 1000 {
		innerAIModelsCache = map[string]struct {
			models    []innerAIModel
			expiresAt time.Time
		}{}
	}
	innerAIModelsCache[key] = struct {
		models    []innerAIModel
		expiresAt time.Time
	}{models: models, expiresAt: time.Now().Add(time.Hour)}
	innerAIMu.Unlock()
	return models, status, nil
}

func innerAIFindModel(models []innerAIModel, requested string) *innerAIModel {
	lower := strings.ToLower(requested)
	for i := range models {
		if models[i].LLMModel == requested {
			return &models[i]
		}
	}
	for i := range models {
		if strings.ToLower(models[i].LLMModel) == lower {
			return &models[i]
		}
	}
	for i := range models {
		if models[i].LLMModel != "" && strings.Contains(strings.ToLower(models[i].LLMModel), lower) {
			return &models[i]
		}
	}
	return nil
}

func innerAIMessageContent(messages []huggingchatMessage) string {
	parts := []string{}
	for _, m := range messages {
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		switch m.Role {
		case "system":
			parts = append(parts, "[Instructions]\n"+m.Content)
		case "assistant":
			parts = append(parts, "[Assistant]\n"+m.Content)
		default:
			parts = append(parts, m.Content)
		}
	}
	return strings.Join(parts, "\n\n")
}

func innerAIParseSSE(raw []byte) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(payload), &event) != nil {
			continue
		}
		switch dig(event, "type") {
		case "text":
			out.WriteString(dig(event, "item"))
		case "missing_credits":
			return "", fmt.Errorf("inner-ai: not enough credits")
		case "reached_limit":
			return "", fmt.Errorf("inner-ai: usage limit reached")
		case "rate_limit_reached", "rate_limit_longer_reached":
			return "", fmt.Errorf("inner-ai: rate limit reached, try again later")
		}
	}
	return out.String(), nil
}

func innerAIUUID() string {
	id := randomID()
	return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:32]
}

func innerAIWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token, credEmail := innerAIParseCredential(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("inner-ai needs a token; %s", innerAIRePaste)
	}
	cred := innerAIResolveCredential(ctx, token, credEmail)

	var bodyDoc map[string]any
	_ = json.Unmarshal(body, &bodyDoc)
	requested := strings.TrimSpace(model)
	for _, prefix := range []string{"inner-ai/", "in-ai/"} {
		requested = strings.TrimPrefix(requested, prefix)
	}
	if requested == "" {
		requested = dig(bodyDoc, "model")
	}
	if requested == "" {
		requested = "gpt-4o"
	}

	models, status, err := innerAIResolveModels(ctx, token, cred)
	if err != nil {
		return status, "", err
	}
	matched := innerAIFindModel(models, requested)
	if matched == nil && len(models) > 0 {
		hasNamed := false
		for _, m := range models {
			if strings.TrimSpace(m.LLMModel) != "" {
				hasNamed = true
			}
		}
		if !hasNamed {
			return http.StatusBadGateway, "", fmt.Errorf("inner-ai catalog did not include a usable model id")
		}
	}
	modelEntry := innerAIModel{LLMModel: requested}
	if matched != nil {
		modelEntry = *matched
	}

	content := innerAIMessageContent(huggingchatMessages(body))
	if strings.TrimSpace(content) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("inner-ai needs a user message")
	}
	aiModel := map[string]any{"llm_model": modelEntry.LLMModel}
	if modelEntry.ID != "" {
		aiModel["id"] = modelEntry.ID
	}
	payload, _ := json.Marshal(map[string]any{
		"message":        content,
		"session_id":     innerAIUUID(),
		"context_type":   "no_context",
		"ai_model":       aiModel,
		"is_extension":   false,
		"env":            "production",
		"temporary":      true,
		"use_web_search": false,
		"knowledge_list": []any{},
	})
	req, err := http.NewRequestWithContext(withLineDelta(ctx, func(line string) string { t, _ := innerAIParseSSE([]byte(line)); return t }), http.MethodPost, innerAIChatURL, bytes.NewReader(payload))
	if err != nil {
		return 0, "", err
	}
	innerAIHeaders(req, token, cred.email, cred.deviceID)
	status, raw, err := innerAIDo(req)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("inner-ai request failed: %w", err)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		innerAIForgetCredential(token)
		return status, "", fmt.Errorf("inner-ai authentication failed (HTTP %d) — %s: %s", status, innerAIRePaste, clip(raw))
	}
	if status >= 400 {
		if huggingchatChallenge(raw) {
			return status, "", fmt.Errorf("inner-ai hit a captcha/challenge page (HTTP %d); open app.innerai.com in a browser, pass the check, then %s: %s", status, innerAIRePaste, clip(raw))
		}
		return status, "", fmt.Errorf("inner-ai returned HTTP %d: %s", status, clip(raw))
	}
	text, err := innerAIParseSSE(raw)
	if err != nil {
		return http.StatusTooManyRequests, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("inner-ai returned an empty reply: %s", clip(raw))
	}
	return status, text, nil
}

// ---------------------------------------------------------------------------
// Kimi Web (www.kimi.ai, international) — localStorage access_token JWT.
// POST /apiv2/kimi.gateway.chat.v1.ChatService/Chat with Connect-RPC
// framing (5-byte header + JSON) in both directions; deltas arrive as
// op set/append on block.text(.content). The mainland kimi.moonshot.cn /
// kimi.com consumer API is a different surface and is not used here.
// A refresh_token, when pasted alongside, is exchanged once on HTTP 401.
// ---------------------------------------------------------------------------

const (
	kimiBaseURL   = "https://www.kimi.ai"
	kimiChatURL   = kimiBaseURL + "/apiv2/kimi.gateway.chat.v1.ChatService/Chat"
	kimiUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	kimiRePaste   = "log in at www.kimi.ai and re-paste the access_token from localStorage (DevTools > Application > Local Storage > www.kimi.ai)"
)

// kimiExtractTokens accepts a bare JWT, "Bearer <jwt>", a cookie header
// carrying access_token= or the legacy kimi-auth= pair, a JSON cookie
// array, or a localStorage JSON dump {access_token, refresh_token}.
func kimiExtractTokens(secret string) (accessToken, refreshToken string) {
	raw := strings.TrimSpace(secret)
	if raw == "" {
		return "", ""
	}
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			for _, key := range []string{"access_token", "accessToken", "token", "apiKey", "api_key"} {
				if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
					accessToken = strings.TrimSpace(v)
					break
				}
			}
			for _, key := range []string{"refresh_token", "refreshToken"} {
				if v, ok := doc[key].(string); ok && strings.TrimSpace(v) != "" {
					refreshToken = strings.TrimSpace(v)
					break
				}
			}
			if accessToken != "" {
				return accessToken, refreshToken
			}
		}
	}
	if strings.HasPrefix(raw, "[") {
		var entries []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &entries) == nil {
			for _, e := range entries {
				switch e.Name {
				case "access_token", "kimi-auth":
					if accessToken == "" {
						accessToken = strings.TrimSpace(e.Value)
					}
				case "refresh_token":
					refreshToken = strings.TrimSpace(e.Value)
				}
			}
			if accessToken != "" {
				return accessToken, refreshToken
			}
		}
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "authorization:") {
		raw = strings.TrimSpace(raw[len("authorization:"):])
		lower = strings.ToLower(raw)
	}
	if strings.HasPrefix(lower, "bearer ") {
		return strings.Fields(raw)[1], refreshToken
	}
	raw = huggingchatStripPastePrefix(raw)
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
		eq := strings.Index(part, "=")
		if eq <= 0 {
			continue
		}
		name, value := part[:eq], part[eq+1:]
		switch name {
		case "access_token", "kimi-auth":
			if accessToken == "" {
				accessToken = value
			}
		case "refresh_token":
			refreshToken = value
		}
	}
	if accessToken != "" {
		return accessToken, refreshToken
	}
	if !strings.ContainsAny(raw, "=;") {
		return raw, refreshToken
	}
	return "", refreshToken
}

func kimiFoldMessages(body []byte) (prompt, systemPrompt string, err error) {
	var doc struct {
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
		Tools     json.RawMessage `json:"tools"`
		Functions json.RawMessage `json:"functions"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "", "", fmt.Errorf("kimi web needs a chat body")
	}
	for _, raw := range []json.RawMessage{doc.Tools, doc.Functions} {
		if len(raw) > 0 && string(raw) != "null" && string(raw) != "[]" {
			return "", "", fmt.Errorf("kimi web does not support OpenAI function tools")
		}
	}
	var system, convo []string
	for _, m := range doc.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "tool" || role == "function" {
			return "", "", fmt.Errorf("kimi web does not support tool result messages")
		}
		if len(m.ToolCalls) > 0 && string(m.ToolCalls) != "null" {
			return "", "", fmt.Errorf("kimi web does not support assistant tool calls")
		}
		text, textErr := kimiTextContent(m.Content)
		if textErr != nil {
			return "", "", textErr
		}
		switch role {
		case "system", "developer":
			if text != "" {
				system = append(system, text)
			}
		case "user":
			if text != "" {
				if len(convo) > 0 {
					text = "User: " + text
				}
				convo = append(convo, text)
			}
		case "assistant":
			if text != "" {
				convo = append(convo, "Assistant: "+text)
			}
		default:
			return "", "", fmt.Errorf("kimi web does not support message role %s", role)
		}
	}
	return strings.TrimSpace(strings.Join(convo, "\n\n")), strings.TrimSpace(strings.Join(system, "\n\n")), nil
}

func kimiTextContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, nil
	}
	var parts []map[string]any
	if json.Unmarshal(raw, &parts) != nil {
		return "", fmt.Errorf("kimi web only supports text message content")
	}
	var out strings.Builder
	for _, part := range parts {
		kind := dig(part, "type")
		if (kind == "text" || kind == "input_text") && dig(part, "text") != "" || kind == "text" || kind == "input_text" {
			out.WriteString(dig(part, "text"))
			continue
		}
		return "", fmt.Errorf("kimi web does not support image, audio, file, or tool content")
	}
	return out.String(), nil
}

func kimiFrame(payload []byte) []byte {
	framed := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(framed[1:5], uint32(len(payload)))
	copy(framed[5:], payload)
	return framed
}

// kimiParseConnect decodes the Connect stream: set/append deltas on
// block.text(.content) are the answer, block.think is reasoning (dropped),
// and a successful EndStream frame (flag 0x02) must terminate the stream.
func kimiParseConnect(raw []byte) (string, error) {
	var answer strings.Builder
	offset := 0
	for offset < len(raw) {
		if offset+5 > len(raw) {
			return "", fmt.Errorf("kimi connect stream ended mid-frame")
		}
		flags := raw[offset]
		length := int(binary.BigEndian.Uint32(raw[offset+1 : offset+5]))
		if length > 8<<20 {
			return "", fmt.Errorf("kimi connect frame exceeded the maximum supported size")
		}
		if offset+5+length > len(raw) {
			return "", fmt.Errorf("kimi connect stream ended mid-frame")
		}
		if flags&^0x03 != 0 {
			return "", fmt.Errorf("kimi connect frame used unsupported flags: %d", flags)
		}
		if flags&0x01 != 0 {
			return "", fmt.Errorf("kimi connect compressed frames are not supported")
		}
		payload := raw[offset+5 : offset+5+length]
		offset += 5 + length
		var message map[string]any
		if length > 0 && json.Unmarshal(payload, &message) != nil {
			return "", fmt.Errorf("kimi connect frame contained invalid JSON")
		}
		if flags&0x02 != 0 {
			if errDoc := mapAt(message, "error"); errDoc != nil {
				code := dig(errDoc, "code")
				if code == "" {
					code = "unknown"
				}
				msg := dig(errDoc, "message")
				if msg == "" {
					msg = "upstream error"
				}
				return "", fmt.Errorf("kimi connect end-stream error: %s: %s", code, msg)
			}
			return answer.String(), nil
		}
		op, mask := dig(message, "op"), dig(message, "mask")
		block := mapAt(message, "block")
		if block == nil {
			continue
		}
		isText := (op == "append" && mask == "block.text.content") || (op == "set" && mask == "block.text")
		if isText {
			answer.WriteString(dig(block, "text", "content"))
		}
	}
	return "", fmt.Errorf("kimi connect stream ended without a successful end-stream frame")
}

func kimiHeaders(req *http.Request, accessToken string) {
	req.Header.Set("Content-Type", "application/connect+json")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", kimiUserAgent)
	req.Header.Set("Origin", kimiBaseURL)
	req.Header.Set("Referer", kimiBaseURL+"/")
	req.Header.Set("Connect-Protocol-Version", "1")
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
}

func kimiDo(req *http.Request) (int, []byte, error) {
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	ctx := req.Context()
	if resp.StatusCode >= 400 || !hasDeltaSink(ctx) {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		return resp.StatusCode, raw, nil
	}
	// Connect+JSON frames: emit each frame's text delta as it arrives,
	// keeping the full body for the existing parser/validation.
	var raw []byte
	header := make([]byte, 5)
	for {
		if _, err := io.ReadFull(resp.Body, header); err != nil {
			break
		}
		length := int(binary.BigEndian.Uint32(header[1:5]))
		if length > 8<<20 {
			break
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(resp.Body, payload); err != nil {
			raw = append(raw, header...)
			break
		}
		frame := append(append([]byte{}, header...), payload...)
		raw = append(raw, frame...)
		if header[0]&0x02 == 0 {
			// Parse single frame plus a synthetic end frame.
			probe := append(append([]byte{}, frame...), 0x02, 0, 0, 0, 2, '{', '}')
			if delta, err := kimiParseConnect(probe); err == nil {
				emitDelta(ctx, delta)
			}
		}
		if int64(len(raw)) > 16<<20 {
			break
		}
	}
	return resp.StatusCode, raw, nil
}

// kimiRefreshAccessToken exchanges a refresh_token once, as OmniRoute does
// after a 401: GET /api/auth/token/refresh with the refresh token as Bearer.
func kimiRefreshAccessToken(ctx context.Context, refreshToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kimiBaseURL+"/api/auth/token/refresh", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+refreshToken)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", kimiBaseURL)
	req.Header.Set("Referer", kimiBaseURL+"/")
	req.Header.Set("User-Agent", kimiUserAgent)
	status, raw, err := kimiDo(req)
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", fmt.Errorf("kimi refresh returned HTTP %d: %s", status, clip(raw))
	}
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	token := dig(doc, "access_token")
	if token == "" {
		return "", fmt.Errorf("kimi refresh response was missing access_token")
	}
	return token, nil
}

func kimiWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	accessToken, refreshToken := kimiExtractTokens(secret)
	if accessToken == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("kimi web needs an access_token; %s", kimiRePaste)
	}
	var bodyDoc map[string]any
	_ = json.Unmarshal(body, &bodyDoc)
	modelID := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(model, "kimi-web/")))
	if modelID == "" {
		modelID = strings.ToLower(dig(bodyDoc, "model"))
	}
	if modelID == "" {
		modelID = "k2d6"
	}
	// Registry models k3 and k2d6 both route to SCENARIO_K2D5 with
	// REASONING_EFFORT_NONE/LOW and no selectable context length.
	if modelID != "k3" && modelID != "k2d6" {
		return http.StatusBadRequest, "", fmt.Errorf("unsupported kimi web model: %s (supported: k3, k2d6)", modelID)
	}
	reasoningEffort := "REASONING_EFFORT_NONE"
	if requested := strings.TrimSpace(dig(bodyDoc, "reasoning_effort")); requested != "" {
		normalized := strings.ToUpper(requested)
		if !strings.HasPrefix(normalized, "REASONING_EFFORT_") {
			normalized = "REASONING_EFFORT_" + normalized
		}
		if normalized != "REASONING_EFFORT_NONE" && normalized != "REASONING_EFFORT_LOW" {
			return http.StatusBadRequest, "", fmt.Errorf("kimi web model does not support reasoning_effort=%s", requested)
		}
		reasoningEffort = normalized
	}
	if requested := strings.TrimSpace(dig(bodyDoc, "context_length")); requested != "" {
		return http.StatusBadRequest, "", fmt.Errorf("kimi web model does not support context_length=%s", requested)
	}
	prompt, systemPrompt, err := kimiFoldMessages(body)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	if prompt == "" {
		return http.StatusBadRequest, "", fmt.Errorf("kimi web needs a non-empty user message")
	}

	options := map[string]any{
		"thinking":         true,
		"enable_plugin":    false,
		"reasoning_effort": reasoningEffort,
	}
	if systemPrompt != "" {
		options["system_prompt"] = systemPrompt
	}
	requestJSON, _ := json.Marshal(map[string]any{
		"chat_id":  "",
		"scenario": "SCENARIO_K2D5",
		"tools":    []any{},
		"message": map[string]any{
			"id":                   "",
			"parent_id":            "",
			"children_message_ids": []any{},
			"role":                 "user",
			"blocks":               []any{map[string]any{"id": "", "message_id": "", "text": map[string]any{"content": prompt}}},
			"scenario":             "SCENARIO_K2D5",
			"labels":               []any{},
			"references":           []any{},
			"is_goal":              false,
		},
		"options":    options,
		"project_id": "",
	})
	framed := kimiFrame(requestJSON)

	send := func(token string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, kimiChatURL, bytes.NewReader(framed))
		if err != nil {
			return 0, nil, err
		}
		kimiHeaders(req, token)
		return kimiDo(req)
	}
	status, raw, err := send(accessToken)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("kimi web request failed: %w", err)
	}
	if status == http.StatusUnauthorized && refreshToken != "" {
		if fresh, refreshErr := kimiRefreshAccessToken(ctx, refreshToken); refreshErr == nil {
			accessToken = fresh
			if retryStatus, retryRaw, retryErr := send(accessToken); retryErr == nil {
				status, raw = retryStatus, retryRaw
			}
		}
	}
	if status >= 400 {
		switch {
		case huggingchatChallenge(raw):
			return status, "", fmt.Errorf("kimi web hit a captcha/challenge page (HTTP %d); open www.kimi.ai in a browser, pass the check, then %s: %s", status, kimiRePaste, clip(raw))
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			return status, "", fmt.Errorf("kimi web auth failed (HTTP %d) — the access_token may be expired; %s: %s", status, kimiRePaste, clip(raw))
		default:
			return status, "", fmt.Errorf("kimi web returned HTTP %d: %s", status, clip(raw))
		}
	}
	text, err := kimiParseConnect(raw)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("kimi web protocol error: %w", err)
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("kimi web returned an empty reply")
	}
	return status, text, nil
}
