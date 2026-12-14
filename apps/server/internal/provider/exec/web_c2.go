package exec

// zai-web and zed-hosted executors. See web_c.go for the batch notes.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- zai-web ----------------------------------------------------------
// chat.z.ai. The signed API needs a short-lived captcha_verify_param
// that only the site's own page can mint, so OmniRoute's default is a
// browser session. Here: if the secret carries a captcha proof, use the
// signed HTTP API exactly as OmniRoute does; otherwise drive the site
// through the optional browser transport. Auth is the localStorage
// "token" JWT from chat.z.ai.

const (
	zaiBase         = "https://chat.z.ai"
	zaiSignatureKey = "key-@@@@)))()((9))-xxxx&&&%%%%%"
	zaiUserAgent    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
)

func zaiToken(secret string) string {
	secret = strings.TrimSpace(secret)
	if value := secretField(secret, "token", "accessToken", "access_token"); value != "" {
		return value
	}
	for _, prefix := range []string{"Authorization: Bearer ", "authorization: bearer ", "Bearer ", "bearer "} {
		secret = strings.TrimSpace(strings.TrimPrefix(secret, prefix))
	}
	if strings.Contains(secret, "token=") {
		return cookieValue(secret, "token")
	}
	if strings.Contains(secret, ";") || strings.Contains(secret, "=") {
		return "" // cookie paste without a token entry
	}
	return secret
}

func zaiCaptchaProof(secret string, body []byte) string {
	if value := secretField(secret, "captcha_verify_param", "captchaVerifyParam", "zaiCaptchaVerifyParam"); value != "" {
		return value
	}
	if strings.Contains(secret, "captcha_verify_param=") {
		if value := cookieValue(secret, "captcha_verify_param"); value != "" {
			return value
		}
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		for _, key := range []string{"captcha_verify_param", "captchaVerifyParam", "zaiCaptchaVerifyParam"} {
			if value, ok := doc[key].(string); ok && value != "" {
				return value
			}
		}
	}
	return ""
}

// zaiUserID reads the `id` claim from the (unverified) JWT payload.
func zaiUserID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return ""
		}
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	id, _ := claims["id"].(string)
	return id
}

func zaiUpstreamModel(model string) string {
	if idx := strings.LastIndex(model, "/"); idx >= 0 {
		model = model[idx+1:]
	}
	if model == "" {
		model = "glm-5.3"
	}
	if model == "glm-5.3-flash" {
		return "x-preview-l"
	}
	return model
}

func zaiDisplayModel(model string) string {
	switch zaiUpstreamModel(model) {
	case "x-preview-l":
		return "GLM-5.3-Flash"
	case "glm-5.2":
		return "GLM-5.2"
	default:
		return "GLM-5.3"
	}
}

// zaiSignature reproduces OmniRoute's X-Signature: a 5-minute bucketed
// HMAC key over the sorted request identity, the base64 prompt and the
// timestamp.
func zaiSignature(timestampMs int64, requestID, userID, prompt string) string {
	bucket := timestampMs / 300000
	derived := hmacHex([]byte(zaiSignatureKey), []byte(strconv.FormatInt(bucket, 10)))
	sorted := fmt.Sprintf("requestId,%s,timestamp,%d,user_id,%s", requestID, timestampMs, userID)
	message := sorted + "|" + base64.StdEncoding.EncodeToString([]byte(prompt)) + "|" + strconv.FormatInt(timestampMs, 10)
	return hmacHex([]byte(derived), []byte(message))
}

func hmacHex(key, message []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	return hex.EncodeToString(mac.Sum(nil))
}

var (
	zaiFEVersionMu    sync.Mutex
	zaiFEVersionCache string
	zaiFEVersionAt    time.Time
	zaiFEPattern      = regexp.MustCompile(`/frontend/(prod-fe-\d+(?:\.\d+)*)/assets/`)
)

func zaiFEVersion(ctx context.Context) string {
	zaiFEVersionMu.Lock()
	defer zaiFEVersionMu.Unlock()
	if zaiFEVersionCache != "" && time.Since(zaiFEVersionAt) < 15*time.Minute {
		return zaiFEVersionCache
	}
	version := "prod-fe-1.1.92"
	if _, page, _, err := getPage(ctx, zaiBase+"/", map[string]string{
		"Accept": "text/html", "User-Agent": zaiUserAgent,
	}); err == nil {
		if match := zaiFEPattern.FindSubmatch(page); match != nil {
			version = string(match[1])
		}
	}
	zaiFEVersionCache, zaiFEVersionAt = version, time.Now()
	return version
}

func zaiWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := zaiToken(secret)
	if token == "" || zaiUserID(token) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("zai web needs the chat.z.ai login token: log in at chat.z.ai, open DevTools > Application > Local Storage > https://chat.z.ai, and copy the \"token\" value")
	}
	prompt := lastUserText(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("zai web needs a user message")
	}
	if proof := zaiCaptchaProof(secret, body); proof != "" {
		return zaiSignedChat(ctx, model, token, proof, body, prompt)
	}
	if !browserTransportEnabled() {
		return http.StatusServiceUnavailable, "", fmt.Errorf("zai web needs a captcha proof from the chat.z.ai page, which only a browser session can mint: %s (or paste a fresh captcha_verify_param with the token as JSON)", browserDisabledHint)
	}
	return zaiBrowserChat(ctx, model, token, body)
}

func zaiSignedChat(ctx context.Context, model, token, proof string, body []byte, prompt string) (int, string, error) {
	upstreamModel := zaiUpstreamModel(model)
	userID := zaiUserID(token)
	userMsgID := newUUID()
	now := time.Now()
	headers := map[string]string{
		"Accept":          "application/json",
		"Accept-Language": "en-US",
		"User-Agent":      zaiUserAgent,
		"Origin":          zaiBase,
		"Referer":         zaiBase + "/",
		"Authorization":   "Bearer " + token,
	}
	create := map[string]any{
		"chat": map[string]any{
			"id": "", "title": "New Chat", "models": []string{upstreamModel}, "params": map[string]any{},
			"history": map[string]any{
				"messages": map[string]any{
					userMsgID: map[string]any{
						"id": userMsgID, "parentId": nil, "childrenIds": []any{},
						"role": "user", "content": prompt, "timestamp": now.Unix(),
						"models": []string{upstreamModel},
					},
				},
				"currentId": userMsgID,
			},
			"tags": []any{}, "flags": []any{},
			"features":    []any{map[string]any{"server": "tool_selector_h", "status": "hidden", "type": "tool_selector"}},
			"mcp_servers": []any{}, "enable_thinking": true, "reasoning_effort": "max",
			"auto_web_search": false, "message_version": 1,
			"extra":     map[string]any{"vlm_tools_enable": false, "vlm_web_search_enable": false, "vlm_website_mode": false},
			"timestamp": now.UnixMilli(), "type": "default",
		},
	}
	status, raw, _, err := postJSON(ctx, zaiBase+"/api/v1/chats/new", create, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("zai web chat create returned HTTP %d: %s (token expired? paste a fresh localStorage token)", status, clip(raw))
	}
	var created map[string]any
	json.Unmarshal(raw, &created)
	chatID, _ := created["id"].(string)
	if chatID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("zai web did not return a chat id: %s", clip(raw))
	}

	timestampMs := time.Now().UnixMilli()
	requestID := newUUID()
	query := zaiCompletionQuery(timestampMs, requestID, userID, token)
	messages := chatMessages(body)
	payload := map[string]any{
		"stream": true, "model": upstreamModel, "messages": messages,
		"signature_prompt": prompt, "params": map[string]any{},
		"extra": map[string]any{"vlm_tools_enable": false, "vlm_web_search_enable": false, "vlm_website_mode": false},
		"features": map[string]any{
			"image_generation": false, "web_search": false, "auto_web_search": false,
			"preview_mode": true, "flags": []any{},
			"vlm_tools_enable": false, "vlm_web_search_enable": false, "vlm_website_mode": false,
			"enable_thinking": true, "reasoning_effort": "max",
		},
		"variables": map[string]any{}, "chat_id": chatID, "id": newUUID(),
		"current_user_message_id": userMsgID, "current_user_message_parent_id": nil,
		"background_tasks":     map[string]any{"title_generation": true, "tags_generation": true},
		"captcha_verify_param": proof,
	}
	headers["Accept"] = "text/event-stream"
	headers["X-FE-Version"] = zaiFEVersion(ctx)
	headers["X-Signature"] = zaiSignature(timestampMs, requestID, userID, prompt)
	status, raw, _, err = postJSON(withLineDelta(ctx, cumulativeLineDelta(func(raw []byte) string { t, _ := zaiText(raw); return t })), zaiBase+"/api/v2/chat/completions?"+query, payload, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("zai web completion returned HTTP %d: %s (captcha proof or token expired)", status, clip(raw))
	}
	text, streamErr := zaiText(raw)
	if streamErr != nil {
		return http.StatusBadGateway, "", streamErr
	}
	return status, text, nil
}

func zaiCompletionQuery(timestampMs int64, requestID, userID, token string) string {
	now := time.UnixMilli(timestampMs).UTC()
	values := url.Values{}
	set := func(key, value string) { values.Set(key, value) }
	set("timestamp", strconv.FormatInt(timestampMs, 10))
	set("requestId", requestID)
	set("user_id", userID)
	set("version", "0.0.1")
	set("platform", "web")
	set("token", token)
	set("user_agent", zaiUserAgent)
	set("language", "en-US")
	set("languages", "en-US,en")
	set("timezone", "UTC")
	set("cookie_enabled", "true")
	set("screen_width", "1280")
	set("screen_height", "800")
	set("screen_resolution", "1280x800")
	set("viewport_height", "800")
	set("viewport_width", "1280")
	set("viewport_size", "1280x800")
	set("color_depth", "24")
	set("pixel_ratio", "1")
	set("current_url", zaiBase+"/")
	set("pathname", "/")
	set("search", "")
	set("hash", "")
	set("host", "chat.z.ai")
	set("hostname", "chat.z.ai")
	set("protocol", "https:")
	set("referrer", "")
	set("title", "Z.ai - Advanced AI Chatbot & Agent powered by GLM-5.3")
	set("timezone_offset", "0")
	set("local_time", now.Format(time.RFC3339))
	set("utc_time", now.Format("Mon, 02 Jan 2006 15:04:05 GMT"))
	set("is_mobile", "false")
	set("is_touch", "false")
	set("max_touch_points", "0")
	set("browser_name", "Chrome")
	set("os_name", "Mac OS")
	set("signature_timestamp", strconv.FormatInt(timestampMs, 10))
	return values.Encode()
}

// chatMessages returns OpenAI-shaped text messages from a chat body.
func chatMessages(body []byte) []map[string]string {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	json.Unmarshal(body, &doc)
	out := make([]map[string]string, 0, len(doc.Messages))
	for _, message := range doc.Messages {
		out = append(out, map[string]string{"role": message.Role, "content": messageText(message.Content)})
	}
	return out
}

// zaiText parses the completion SSE: OpenAI-shaped deltas or the
// internal envelope. Thinking-phase text is reasoning, not the answer.
func zaiText(raw []byte) (string, error) {
	var out strings.Builder
	for _, line := range sseDataLines(raw) {
		if line == "[DONE]" {
			continue
		}
		var frame map[string]any
		if json.Unmarshal([]byte(line), &frame) != nil {
			continue
		}
		if message := zaiFrameError(frame); message != "" {
			return "", fmt.Errorf("zai web rejected the request: %s (captcha proof, signature or token expired)", message)
		}
		if choices, ok := frame["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if delta, ok := choice["delta"].(map[string]any); ok {
					if content, ok := delta["content"].(string); ok {
						out.WriteString(content)
					}
					continue
				}
			}
		}
		data := frame
		if nested, ok := frame["data"].(map[string]any); ok {
			data = nested
		}
		if data["phase"] == "thinking" {
			continue
		}
		for _, key := range []string{"delta_content", "edit_content", "content"} {
			if content, ok := data[key].(string); ok && content != "" {
				out.WriteString(content)
				break
			}
		}
	}
	return out.String(), nil
}

func zaiFrameError(frame map[string]any) string {
	for _, holder := range []map[string]any{frame, mapAt(frame, "data")} {
		if holder == nil {
			continue
		}
		switch errValue := holder["error"].(type) {
		case string:
			if errValue != "" {
				return errValue
			}
		case map[string]any:
			for _, key := range []string{"detail", "message", "msg"} {
				if text, ok := errValue[key].(string); ok && text != "" {
					return text
				}
			}
		}
	}
	return ""
}

// zaiBrowserChat drives chat.z.ai in the optional browser transport:
// plant the localStorage token, type into #chat-input, send, and read
// the assistant reply from the DOM. OmniRoute intercepts the completion
// response instead; DOM reading is the CDP equivalent without a proxy.
func zaiBrowserChat(ctx context.Context, model, token string, body []byte) (int, string, error) {
	page, err := openBrowserPage(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, "", err
	}
	defer page.Close()
	if err := page.Navigate(ctx, zaiBase+"/"); err != nil {
		return http.StatusBadGateway, "", err
	}
	tokenJSON, _ := json.Marshal(token)
	if _, err := page.Eval(ctx, "localStorage.setItem('token', "+string(tokenJSON)+")"); err != nil {
		return http.StatusBadGateway, "", err
	}
	target := zaiBase + "/?model=" + url.QueryEscape(zaiDisplayModel(model))
	if err := page.Navigate(ctx, target); err != nil {
		return http.StatusBadGateway, "", err
	}
	if err := page.waitForEval(ctx, "!!document.querySelector('#chat-input')", 45*time.Second); err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("zai web: chat input never appeared (token expired, or a captcha wall is up): %w", err)
	}
	prompt := rolePrompt(body)
	promptJSON, _ := json.Marshal(prompt)
	script := `(() => {
		const input = document.querySelector('#chat-input');
		input.focus();
		document.execCommand('insertText', false, ` + string(promptJSON) + `);
		input.dispatchEvent(new InputEvent('input', {bubbles: true}));
		return input.value || input.textContent || '';
	})()`
	if _, err := page.Eval(ctx, script); err != nil {
		return http.StatusBadGateway, "", err
	}
	send := `(() => {
		const btn = document.querySelector('[aria-label="Send Message"] button:not([disabled])')
			|| document.querySelector('button[aria-label="Send Message"]:not([disabled])');
		if (btn) { btn.click(); return true; }
		return false;
	})()`
	if err := page.waitForEval(ctx, send, 15*time.Second); err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("zai web: send button never enabled (captcha required?)")
	}
	text, err := waitStableAssistantText(ctx, page, zaiAssistantScript, 180*time.Second)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("zai web: no assistant reply appeared (captcha required or token expired)")
	}
	return http.StatusOK, text, nil
}

const zaiAssistantScript = `(() => {
	const nodes = document.querySelectorAll('.chat-assistant, [data-role="assistant"], .message-assistant');
	if (!nodes.length) return '';
	return (nodes[nodes.length - 1].innerText || '').trim();
})()`

// waitStableAssistantText polls a script that returns the latest
// assistant text until it stops changing (streaming finished).
func waitStableAssistantText(ctx context.Context, page *browserPage, script string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	last := ""
	stable := 0
	for time.Now().Before(deadline) {
		text, err := page.EvalString(ctx, script)
		if err == nil && text != "" {
			if text == last {
				stable++
				if stable >= 3 {
					return text, nil
				}
			} else {
				last, stable = text, 0
			}
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
	if last != "" {
		return last, nil
	}
	return "", fmt.Errorf("timed out waiting for the assistant reply")
}

// --- zed-hosted -------------------------------------------------------
// cloud.zed.dev aggregator. Sign-in is Zed's native-app RSA flow; the
// stored secret is JSON {"accessToken","userId","systemId",
// "organizationId"} (the panel OAuth flow produces it). Each chat
// exchanges the long-lived token for a short-lived LLM token, then
// POSTs the provider-shaped request and reads the NDJSON stream.

const (
	zedCloudBase     = "https://cloud.zed.dev"
	zedClientVersion = "0.200.0"
	zedLLMTokenTTL   = 50 * time.Minute
)

type zedCredentials struct {
	AccessToken    string `json:"accessToken"`
	UserID         string `json:"userId"`
	SystemID       string `json:"systemId"`
	OrganizationID string `json:"organizationId"`
}

func zedSecret(secret string) zedCredentials {
	creds := zedCredentials{
		AccessToken:    secretField(secret, "accessToken", "access_token", "token"),
		UserID:         secretField(secret, "userId", "user_id"),
		SystemID:       secretField(secret, "systemId", "system_id"),
		OrganizationID: secretField(secret, "organizationId", "organization_id"),
	}
	if creds.AccessToken == "" {
		creds.AccessToken = accessToken(secret)
	}
	return creds
}

func (c zedCredentials) userHeaders() map[string]string {
	headers := map[string]string{
		"Authorization": c.UserID + " " + c.AccessToken,
		"Accept":        "application/json",
	}
	if c.SystemID != "" {
		headers["x-zed-system-id"] = c.SystemID
	}
	return headers
}

var (
	zedTokenMu    sync.Mutex
	zedTokenCache = map[string]zedCachedToken{}
)

type zedCachedToken struct {
	token string
	at    time.Time
}

func zedLLMToken(ctx context.Context, creds zedCredentials, force bool) (string, error) {
	org := creds.OrganizationID
	if org == "" {
		var err error
		org, err = zedDefaultOrg(ctx, creds)
		if err != nil {
			return "", err
		}
	}
	key := creds.UserID + ":" + org
	zedTokenMu.Lock()
	if cached, ok := zedTokenCache[key]; ok && !force && time.Since(cached.at) < zedLLMTokenTTL {
		zedTokenMu.Unlock()
		return cached.token, nil
	}
	zedTokenMu.Unlock()

	status, raw, _, err := postJSON(ctx, zedCloudBase+"/client/llm_tokens",
		map[string]any{"organization_id": org}, creds.userHeaders())
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", fmt.Errorf("zed hosted token exchange returned HTTP %d: %s (sign in again)", status, clip(raw))
	}
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	token := ""
	switch value := doc["token"].(type) {
	case string:
		token = value
	case []any:
		if len(value) > 0 {
			token, _ = value[0].(string)
		}
	case map[string]any:
		token, _ = value["value"].(string)
	}
	if token == "" {
		return "", fmt.Errorf("zed hosted did not return an LLM token: %s", clip(raw))
	}
	zedTokenMu.Lock()
	zedTokenCache[key] = zedCachedToken{token: token, at: time.Now()}
	zedTokenMu.Unlock()
	return token, nil
}

func zedDefaultOrg(ctx context.Context, creds zedCredentials) (string, error) {
	status, raw, _, err := getPage(ctx, zedCloudBase+"/client/users/me", creds.userHeaders())
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", fmt.Errorf("zed hosted user lookup returned HTTP %d: %s (sign in again)", status, clip(raw))
	}
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	if org, ok := doc["default_organization_id"].(string); ok && org != "" {
		return org, nil
	}
	if orgs, ok := doc["organizations"].([]any); ok {
		for _, entry := range orgs {
			if org, ok := entry.(map[string]any); ok && org["is_personal"] == true {
				if id, ok := org["id"].(string); ok && id != "" {
					return id, nil
				}
			}
		}
		if len(orgs) > 0 {
			if org, ok := orgs[0].(map[string]any); ok {
				if id, ok := org["id"].(string); ok {
					return id, nil
				}
			}
		}
	}
	return "", fmt.Errorf("zed hosted account has no organization")
}

// zedProviderWire maps a model id to Zed's provider wire value. A wrong
// value makes cloud.zed.dev answer a bare 500.
func zedProviderWire(model string) string {
	name := strings.ToLower(model)
	switch {
	case strings.Contains(name, "claude"):
		return "anthropic"
	case strings.Contains(name, "gemini"):
		return "google"
	case strings.Contains(name, "grok") || strings.Contains(name, "xai") || strings.Contains(name, "x-ai"):
		return "x_ai"
	default:
		return "open_ai"
	}
}

// zedProviderRequest builds the provider-shaped streaming request.
func zedProviderRequest(wire, model string, body []byte) map[string]any {
	messages := chatMessages(body)
	_, system := chatText(body)
	switch wire {
	case "anthropic":
		var turns []map[string]any
		for _, message := range messages {
			if message["role"] == "system" {
				continue
			}
			turns = append(turns, map[string]any{"role": message["role"], "content": message["content"]})
		}
		request := map[string]any{
			"model": model, "max_tokens": 8192, "stream": true, "messages": turns,
		}
		if system != "" {
			request["system"] = system
		}
		return request
	case "google":
		var contents []map[string]any
		for _, message := range messages {
			if message["role"] == "system" {
				continue
			}
			role := "user"
			if message["role"] == "assistant" {
				role = "model"
			}
			contents = append(contents, map[string]any{
				"role": role, "parts": []any{map[string]any{"text": message["content"]}},
			})
		}
		request := map[string]any{"contents": contents}
		if system != "" {
			request["systemInstruction"] = map[string]any{
				"parts": []any{map[string]any{"text": system}},
			}
		}
		return request
	case "x_ai":
		var doc map[string]any
		json.Unmarshal(body, &doc)
		if doc == nil {
			doc = map[string]any{}
		}
		doc["model"] = model
		doc["stream"] = true
		return doc
	default: // open_ai: Responses shape, developer role becomes system
		var input []map[string]any
		for _, message := range messages {
			role := message["role"]
			if role == "developer" {
				role = "system"
			}
			input = append(input, map[string]any{"role": role, "content": message["content"]})
		}
		return map[string]any{"model": model, "input": input, "stream": true}
	}
}

func zedHosted(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	creds := zedSecret(secret)
	if creds.AccessToken == "" || creds.UserID == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("zed hosted needs the Zed sign-in credential (user id + access token from the zed.dev native sign-in flow)")
	}
	if model == "" {
		return http.StatusBadRequest, "", fmt.Errorf("zed hosted needs a model id from the cloud.zed.dev catalog")
	}
	wire := zedProviderWire(model)
	payload := map[string]any{
		"provider":         wire,
		"model":            model,
		"provider_request": zedProviderRequest(wire, model, body),
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := zedLLMToken(ctx, creds, attempt > 0)
		if err != nil {
			return http.StatusBadGateway, "", err
		}
		status, raw, header, err := postJSON(withLineDelta(ctx, cumulativeLineDelta(func(raw []byte) string { t, _ := zedText(wire, raw); return t })), zedCloudBase+"/completions", payload, map[string]string{
			"Accept":                                "application/x-ndjson, text/event-stream, */*",
			"User-Agent":                            "OmniRoute/zed-hosted",
			"x-zed-version":                         zedClientVersion,
			"x-zed-client-supports-status-messages": "true",
			"x-zed-client-supports-stream-ended-request-completion-status": "true",
			"Authorization": "Bearer " + token,
		})
		if err != nil {
			return 0, "", err
		}
		expired := status == http.StatusUnauthorized ||
			header.Get("x-zed-expired-token") != "" || header.Get("x-zed-outdated-token") != ""
		if expired && attempt == 0 {
			continue // force-refresh the LLM token and retry once
		}
		if status >= 400 {
			return status, "", zedHTTPError(status, raw)
		}
		text, streamErr := zedText(wire, raw)
		if streamErr != nil {
			return http.StatusBadGateway, "", streamErr
		}
		return status, text, nil
	}
	return http.StatusBadGateway, "", fmt.Errorf("zed hosted token kept expiring")
}

func zedHTTPError(status int, raw []byte) error {
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	message, _ := doc["message"].(string)
	code, _ := doc["code"].(string)
	if errDoc := mapAt(doc, "error"); errDoc != nil {
		if message == "" {
			message, _ = errDoc["message"].(string)
		}
		if code == "" {
			code, _ = errDoc["code"].(string)
		}
	}
	if code == "trial_blocked" {
		return fmt.Errorf("zed hosted: this account can list models but completions are refused until the Zed trial or billing is enabled")
	}
	if code != "" && message != "" {
		return fmt.Errorf("zed hosted returned HTTP %d (%s): %s", status, code, message)
	}
	return fmt.Errorf("zed hosted returned HTTP %d: %s", status, clip(raw))
}

// zedText parses the NDJSON stream: each line is a status frame, an
// {"event": {...}} wrapper, or a bare provider event.
func zedText(wire string, raw []byte) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" || line == "[DONE]" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		if status, ok := doc["status"]; ok {
			if message := zedStatusFailure(status); message != "" {
				return "", fmt.Errorf("zed hosted stream failed: %s", message)
			}
			continue
		}
		event := doc
		if nested, ok := doc["event"].(map[string]any); ok {
			event = nested
		}
		out.WriteString(zedEventText(wire, event))
	}
	return out.String(), nil
}

func zedStatusFailure(status any) string {
	switch typed := status.(type) {
	case string:
		if typed == "failed" {
			return "failed"
		}
	case map[string]any:
		if typed["type"] == "failed" {
			return zedFailureMessage(typed)
		}
		if failed, ok := typed["failed"].(map[string]any); ok {
			return zedFailureMessage(failed)
		}
	}
	return ""
}

func zedFailureMessage(failed map[string]any) string {
	if message, ok := failed["message"].(string); ok && message != "" {
		return message
	}
	if errDoc := mapAt(failed, "error"); errDoc != nil {
		if message, ok := errDoc["message"].(string); ok && message != "" {
			return message
		}
	}
	if code, ok := failed["code"].(string); ok && code != "" {
		return code
	}
	return "failed"
}

func zedEventText(wire string, event map[string]any) string {
	switch wire {
	case "anthropic":
		if event["type"] == "content_block_delta" {
			if delta := mapAt(event, "delta"); delta != nil && delta["type"] == "text_delta" {
				text, _ := delta["text"].(string)
				return text
			}
		}
	case "google":
		var out strings.Builder
		if candidates, ok := event["candidates"].([]any); ok && len(candidates) > 0 {
			if candidate, ok := candidates[0].(map[string]any); ok {
				if content := mapAt(candidate, "content"); content != nil {
					if parts, ok := content["parts"].([]any); ok {
						for _, part := range parts {
							if mapped, ok := part.(map[string]any); ok && mapped["thought"] != true {
								if text, ok := mapped["text"].(string); ok {
									out.WriteString(text)
								}
							}
						}
					}
				}
			}
		}
		return out.String()
	case "x_ai":
		if choices, ok := event["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if delta := mapAt(choice, "delta"); delta != nil {
					text, _ := delta["content"].(string)
					return text
				}
			}
		}
	default: // open_ai Responses
		if event["type"] == "response.output_text.delta" {
			text, _ := event["delta"].(string)
			return text
		}
	}
	return ""
}
