package exec

// gemini-web, chatgpt-web, chatgpt-web-codex and cloudflare-playground.
// See web_c.go for the batch notes.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// --- gemini-web -------------------------------------------------------
// Google's batchexecute page protocol, the same StreamGenerate call the
// Gemini web page itself makes (OmniRoute captures this response from
// its browser session; here it is spoken directly):
//  1. GET gemini.google.com/app with the pasted Google cookies and read
//     the page tokens (SNlM0e = the `at` form token, cfb2h = build id).
//  2. POST .../BardFrontendService/StreamGenerate with f.req carrying
//     the prompt, form-encoded.
//  3. Parse the wrb.fr frames; each frame is a cumulative snapshot, the
//     last non-empty one is the answer.

const (
	geminiAppURL    = "https://gemini.google.com/app"
	geminiStreamURL = "https://gemini.google.com/_/BardChatUi/data/assistant.lamda.BardFrontendService/StreamGenerate"
)

var (
	geminiAtPattern    = regexp.MustCompile(`"SNlM0e":"([^"]+)"`)
	geminiBuildPattern = regexp.MustCompile(`"cfb2h":"([^"]+)"`)
	geminiSIDPattern   = regexp.MustCompile(`"FdrFJe":"([^"]+)"`)
	geminiCitePattern  = regexp.MustCompile(`\[cite_(?:start|end)\]| ?\[cite: ?[\d, ]+\]`)
)

// geminiCookie normalizes the pasted Google cookie secret. The pair that
// matters is __Secure-1PSID (+ __Secure-1PSIDTS); a full Cookie header
// is forwarded as-is.
func geminiCookie(secret string) string {
	// Separate fields, as OmniRoute also accepts. Check these first:
	// pastedCookie returns raw JSON unchanged, which would otherwise
	// shadow the field form.
	var pairs []string
	for _, name := range []string{"__Secure-1PSID", "__Secure-1PSIDTS", "__Secure-1PSIDCC"} {
		if value := secretField(secret, name); value != "" {
			pairs = append(pairs, name+"="+value)
		}
	}
	cookie := strings.Join(pairs, "; ")
	if cookie == "" {
		cookie = pastedCookie(secret)
	}
	if cookie != "" && !strings.Contains(cookie, "=") {
		cookie = "__Secure-1PSID=" + cookie
	}
	return cookie
}

// geminiPrompt flattens the chat the way OmniRoute's browser flow does.
func geminiPrompt(body []byte) string {
	messages := chatMessages(body)
	var system, turns []string
	var lastUser string
	userTurns := 0
	for _, message := range messages {
		content := strings.TrimSpace(message["content"])
		if content == "" {
			continue
		}
		switch message["role"] {
		case "system":
			system = append(system, content)
		case "user":
			userTurns++
			lastUser = content
			turns = append(turns, "User: "+content)
		case "assistant":
			turns = append(turns, "Assistant: "+content)
		}
	}
	if lastUser == "" {
		return ""
	}
	var out strings.Builder
	if len(system) > 0 {
		out.WriteString("System:\n" + strings.Join(system, "\n") + "\n\n")
	}
	if len(turns) > 1 {
		out.WriteString("Previous conversation:\n" + strings.Join(turns[:len(turns)-1], "\n\n") +
			"\n\nCurrent user message:\n" + lastUser)
	} else {
		out.WriteString(lastUser)
	}
	return out.String()
}

// geminiRequestBody builds the batchexecute form body: f.req is a JSON
// array whose second element is itself a JSON string carrying the
// prompt and the (empty, new-chat) conversation ids.
func geminiRequestBody(prompt, at string) url.Values {
	inner, _ := json.Marshal([]any{
		[]any{prompt},
		nil,
		[]any{"", "", ""},
	})
	outer, _ := json.Marshal([]any{nil, string(inner)})
	return url.Values{
		"f.req": {string(outer)},
		"at":    {at},
	}
}

// geminiText parses a StreamGenerate body: skip the )]}' guard and the
// length lines, keep wrb.fr frames, take the last snapshot's text at
// inner[4][0][1].
func geminiStreamText(raw []byte) string {
	answer := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == ")]}'" || !strings.Contains(line, "wrb.fr") {
			continue
		}
		if _, err := strconv.Atoi(line); err == nil {
			continue
		}
		var frames []any
		if json.Unmarshal([]byte(line), &frames) != nil || len(frames) == 0 {
			continue
		}
		frame, ok := frames[0].([]any)
		if !ok || len(frame) < 3 || frame[0] != "wrb.fr" {
			continue
		}
		payload, ok := frame[2].(string)
		if !ok || payload == "" {
			continue
		}
		var inner []any
		if json.Unmarshal([]byte(payload), &inner) != nil {
			continue
		}
		if text := geminiInnerText(inner); text != "" {
			answer = text
		}
	}
	return strings.TrimSpace(geminiCitePattern.ReplaceAllString(answer, ""))
}

func geminiInnerText(inner []any) string {
	if len(inner) < 5 {
		return ""
	}
	candidates, ok := inner[4].([]any)
	if !ok || len(candidates) == 0 {
		return ""
	}
	first, ok := candidates[0].([]any)
	if !ok || len(first) < 2 {
		return ""
	}
	parts, ok := first[1].([]any)
	if !ok {
		if text, ok := first[1].(string); ok {
			return text
		}
		return ""
	}
	var out strings.Builder
	for _, part := range parts {
		if text, ok := part.(string); ok {
			out.WriteString(text)
		}
	}
	return out.String()
}

func geminiWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie := geminiCookie(secret)
	if !strings.Contains(cookie, "__Secure-1PSID=") {
		return http.StatusUnauthorized, "", fmt.Errorf("gemini web needs the gemini.google.com cookies: log in, open DevTools > Application > Cookies, and paste the full Cookie header (at least __Secure-1PSID and __Secure-1PSIDTS)")
	}
	prompt := geminiPrompt(body)
	if prompt == "" {
		return http.StatusBadRequest, "", fmt.Errorf("gemini web needs a user message")
	}
	headers := map[string]string{
		"User-Agent":      chromeUserAgent,
		"Accept-Language": "en-US,en;q=0.9",
		"Cookie":          cookie,
	}
	status, page, _, err := getPage(ctx, geminiAppURL, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("gemini web page returned HTTP %d (cookies expired?)", status)
	}
	atMatch := geminiAtPattern.FindSubmatch(page)
	if atMatch == nil {
		return http.StatusUnauthorized, "", fmt.Errorf("gemini web is signed out: the page returned no session token - paste fresh __Secure-1PSID/__Secure-1PSIDTS cookies")
	}
	at := string(atMatch[1])
	build := ""
	if match := geminiBuildPattern.FindSubmatch(page); match != nil {
		build = string(match[1])
	}
	sid := ""
	if match := geminiSIDPattern.FindSubmatch(page); match != nil {
		sid = string(match[1])
	}
	query := url.Values{
		"bl":     {build},
		"_reqid": {strconv.Itoa(100000 + rand.IntN(900000))},
		"rt":     {"c"},
	}
	if sid != "" {
		query.Set("f.sid", sid)
	}
	form := geminiRequestBody(prompt, at)
	status, raw, _, err := postRaw(withLineDelta(ctx, cumulativeLineDelta(geminiStreamText)), geminiStreamURL+"?"+query.Encode(),
		[]byte(form.Encode()), map[string]string{
			"Content-Type":    "application/x-www-form-urlencoded;charset=UTF-8",
			"User-Agent":      chromeUserAgent,
			"Accept-Language": "en-US,en;q=0.9",
			"Origin":          "https://gemini.google.com",
			"Referer":         geminiAppURL,
			"X-Same-Domain":   "1",
			"Cookie":          cookie,
		})
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("gemini web StreamGenerate returned HTTP %d: %s (cookies expired or rate limited)", status, clip(raw))
	}
	text := geminiStreamText(raw)
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("gemini web returned no parseable answer (signed out, captcha, or the page protocol changed)")
	}
	return status, text, nil
}

// --- chatgpt-web / chatgpt-web-codex ----------------------------------
// OmniRoute drives ChatGPT temporary chat in a real browser; there is
// no HTTP protocol to speak. Both slugs run one browser turn through
// the optional browser transport. chatgpt-web-codex additionally
// accepts OmniRoute's JSON credential ({"version":2,"storageState"|
// "cookie"}) and its fixed model names; its tool tunnel is out of scope
// for a chat executor and is reported, not faked.

const chatGPTTemporaryURL = "https://chatgpt.com/?temporary-chat=true"

// chatGPTCookie unwraps a cookie paste or a storage-state JSON secret.
func chatGPTCookie(secret string) string {
	secret = strings.TrimSpace(secret)
	if strings.HasPrefix(secret, "{") {
		if cookie := secretField(secret, "cookie"); cookie != "" {
			return pastedCookie(cookie)
		}
		var doc struct {
			StorageState struct {
				Cookies []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"cookies"`
			} `json:"storageState"`
		}
		if json.Unmarshal([]byte(secret), &doc) == nil && len(doc.StorageState.Cookies) > 0 {
			var pairs []string
			for _, cookie := range doc.StorageState.Cookies {
				if cookie.Name != "" {
					pairs = append(pairs, cookie.Name+"="+cookie.Value)
				}
			}
			return strings.Join(pairs, "; ")
		}
	}
	cookie := pastedCookie(secret)
	if cookie != "" && !strings.Contains(cookie, "=") {
		cookie = "__Secure-next-auth.session-token=" + cookie
	}
	return cookie
}

func chatGPTWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	return chatGPTBrowserTurn(ctx, secret, body, "chatgpt web")
}

func chatGPTWebCodex(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	switch model {
	case "", "luna", "think", "instant", "medium", "high", "extra-high", "pro":
		// OmniRoute's fixed effort ladder; the browser turn itself is
		// the same temporary-chat flow. Model/effort picking in the UI
		// needs the account's model menu, so the account default runs.
	default:
		return http.StatusBadRequest, "", fmt.Errorf("chatgpt-web-codex model must be one of luna, think, instant, medium, high, extra-high, pro")
	}
	return chatGPTBrowserTurn(ctx, secret, body, "chatgpt-web-codex")
}

func chatGPTBrowserTurn(ctx context.Context, secret string, body []byte, label string) (int, string, error) {
	cookie := chatGPTCookie(secret)
	if !strings.Contains(cookie, "__Secure-next-auth.session-token") {
		return http.StatusUnauthorized, "", fmt.Errorf("%s needs the chatgpt.com session cookie: log in, open DevTools > Application > Cookies, and paste the full Cookie header (it must contain __Secure-next-auth.session-token)", label)
	}
	prompt := webPrompt(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("%s needs a user message", label)
	}
	if !browserTransportEnabled() {
		return http.StatusServiceUnavailable, "", fmt.Errorf("%s runs in a real browser session: %s", label, browserDisabledHint)
	}
	page, err := openBrowserPage(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, "", err
	}
	defer page.Close()
	if err := page.SetCookieHeader(ctx, "https://chatgpt.com", cookie); err != nil {
		return http.StatusBadGateway, "", err
	}
	if err := page.Navigate(ctx, chatGPTTemporaryURL); err != nil {
		return http.StatusBadGateway, "", err
	}
	// Cloudflare / login walls have no composer.
	composer := `!!document.querySelector('#prompt-textarea, div[contenteditable="true"][data-virtualkeyboard], textarea[data-id]')`
	if err := page.waitForEval(ctx, composer, 45*time.Second); err != nil {
		wall, _ := page.EvalString(ctx, `document.title + ' ' + (document.body ? document.body.innerText.slice(0, 200) : '')`)
		if strings.Contains(strings.ToLower(wall), "verify") || strings.Contains(strings.ToLower(wall), "captcha") ||
			strings.Contains(strings.ToLower(wall), "attention required") {
			return http.StatusBadGateway, "", fmt.Errorf("%s hit a captcha/Cloudflare wall in the browser session", label)
		}
		return http.StatusUnauthorized, "", fmt.Errorf("%s: no chat composer appeared - the session cookie is probably expired, paste a fresh one", label)
	}
	promptJSON, _ := json.Marshal(prompt)
	insert := `(() => {
		const box = document.querySelector('#prompt-textarea')
			|| document.querySelector('div[contenteditable="true"]')
			|| document.querySelector('textarea');
		box.focus();
		document.execCommand('insertText', false, ` + string(promptJSON) + `);
		box.dispatchEvent(new InputEvent('input', {bubbles: true}));
		return true;
	})()`
	if _, err := page.Eval(ctx, insert); err != nil {
		return http.StatusBadGateway, "", err
	}
	send := `(() => {
		const btn = document.querySelector('[data-testid="send-button"]:not([disabled])')
			|| document.querySelector('button[aria-label*="Send" i]:not([disabled])');
		if (btn) { btn.click(); return true; }
		return false;
	})()`
	if err := page.waitForEval(ctx, send, 15*time.Second); err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("%s: send button never enabled", label)
	}
	assistant := `(() => {
		const nodes = document.querySelectorAll('[data-message-author-role="assistant"]');
		if (!nodes.length) return '';
		return (nodes[nodes.length - 1].innerText || '').trim();
	})()`
	text, err := waitStableAssistantText(ctx, page, assistant, 240*time.Second)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("%s: %w", label, err)
	}
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("%s: no assistant reply appeared (rate limited or session expired)", label)
	}
	return http.StatusOK, text, nil
}

// --- cloudflare-playground --------------------------------------------
// Anonymous cf_agent WebSocket protocol. OmniRoute opens the socket
// inside a browser page because only a real browser TLS stack passes
// the upgrade; here the socket is dialed directly with the Chrome TLS
// fingerprint (ws.go), and if that upgrade is refused and the browser
// transport is on, the socket is opened inside the page instead.

const (
	cfPlaygroundPage = "https://playground.ai.cloudflare.com/"
	cfDefaultModel   = "zai-org/glm-4.7-flash"
)

// cfWSURL builds the agent socket URL. A variable so tests can point it
// at a local server.
var cfWSURL = func() string {
	room := "playground-" + strings.ReplaceAll(newUUID(), "-", "")[:25]
	return "wss://playground.ai.cloudflare.com/agents/playground/" + room + "?_pk=" + newUUID()
}

// cfFrames builds the three frames a playground turn sends, in order.
func cfFrames(model string, body []byte) ([][]byte, string, error) {
	if model == "" {
		model = cfDefaultModel
	}
	if !strings.HasPrefix(model, "@cf/") {
		model = "@cf/" + model
	}
	var caller struct {
		Temperature *float64 `json:"temperature"`
	}
	json.Unmarshal(body, &caller)
	temperature := 0.7
	if caller.Temperature != nil {
		temperature = *caller.Temperature
	}
	var messages []map[string]any
	for i, message := range chatMessages(body) {
		if message["role"] != "user" && message["role"] != "assistant" {
			continue // system prompt is server-side on the playground
		}
		messages = append(messages, map[string]any{
			"role":  message["role"],
			"parts": []any{map[string]any{"type": "text", "text": message["content"]}},
			"id":    "m" + strconv.Itoa(i+1),
		})
	}
	if len(messages) == 0 {
		return nil, "", fmt.Errorf("cloudflare playground needs a user message")
	}
	chatID := newUUID()
	inner, _ := json.Marshal(map[string]any{"messages": messages, "trigger": "submit-message"})
	frames := []any{
		map[string]any{"type": "cf_agent_stream_resume_request"},
		map[string]any{"type": "rpc", "id": "cfp-config", "method": "setConfig",
			"args": []any{map[string]any{"model": model, "temperature": temperature, "stream": true}}},
		map[string]any{"id": chatID, "type": "cf_agent_use_chat_request",
			"init": map[string]any{"method": "POST", "body": string(inner)}},
	}
	out := make([][]byte, len(frames))
	for i, frame := range frames {
		out[i], _ = json.Marshal(frame)
	}
	return out, chatID, nil
}

// cfTurn folds playground frames into answer text. done on the outer
// done frame or an error frame.
type cfTurn struct {
	chatID string
	text   strings.Builder
	seen   map[int]bool
}

func (t *cfTurn) feed(raw []byte) (done bool, err error) {
	var frame map[string]any
	if json.Unmarshal(raw, &frame) != nil {
		return false, nil
	}
	if frame["id"] != t.chatID || frame["type"] != "cf_agent_use_chat_response" {
		if frame["error"] == true && frame["id"] == t.chatID {
			return true, cfFrameError(frame)
		}
		return false, nil
	}
	if frame["error"] == true {
		return true, cfFrameError(frame)
	}
	if frame["replay"] == true {
		return false, nil
	}
	if seq, ok := frame["seq"].(float64); ok {
		if t.seen == nil {
			t.seen = map[int]bool{}
		}
		if t.seen[int(seq)] {
			return false, nil
		}
		t.seen[int(seq)] = true
	}
	body := frame["body"]
	if text, ok := body.(string); ok {
		var parsed map[string]any
		if json.Unmarshal([]byte(text), &parsed) == nil {
			body = parsed
		}
	}
	if inner, ok := body.(map[string]any); ok && inner["replay"] != true {
		if inner["type"] == "text-delta" {
			if delta, ok := inner["delta"].(string); ok {
				t.text.WriteString(delta)
			}
		}
	}
	return frame["done"] == true, nil
}

func cfFrameError(frame map[string]any) error {
	message := ""
	switch body := frame["body"].(type) {
	case string:
		var parsed map[string]any
		if json.Unmarshal([]byte(body), &parsed) == nil {
			message, _ = parsed["message"].(string)
		}
		if message == "" {
			message = body
		}
	case map[string]any:
		message, _ = body["message"].(string)
	}
	if message == "" {
		message = "cloudflare playground error"
	}
	return fmt.Errorf("cloudflare playground: %s", clip([]byte(message)))
}

func cfErrorStatus(err error) int {
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "rate") || strings.Contains(lower, "limit") ||
		strings.Contains(lower, "quota") || strings.Contains(lower, "throttl") {
		return http.StatusTooManyRequests
	}
	return http.StatusBadGateway
}

func cloudflarePlayground(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	frames, chatID, err := cfFrames(model, body)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	turnCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	ws, err := dialWS(turnCtx, cfWSURL(), http.Header{
		"Origin":     {"https://playground.ai.cloudflare.com"},
		"User-Agent": {chromeUserAgent},
	})
	if err != nil {
		if browserTransportEnabled() {
			return cfBrowserTurn(ctx, frames, chatID)
		}
		return http.StatusBadGateway, "", fmt.Errorf("cloudflare playground websocket upgrade was refused (%w): %s", err, browserDisabledHint)
	}
	defer ws.Close()
	for _, frame := range frames {
		if err := ws.WriteMessage(frame); err != nil {
			return http.StatusBadGateway, "", err
		}
	}
	turn := &cfTurn{chatID: chatID}
	emitter := &cumulativeEmitter{ctx: ctx}
	for {
		raw, err := ws.ReadMessage()
		if err != nil {
			if turn.text.Len() > 0 {
				return http.StatusOK, turn.text.String(), nil
			}
			if turnCtx.Err() != nil {
				return http.StatusGatewayTimeout, "", fmt.Errorf("cloudflare playground turn timed out")
			}
			return http.StatusBadGateway, "", fmt.Errorf("cloudflare playground socket closed early: %w", err)
		}
		done, turnErr := turn.feed(raw)
		emitter.emit(turn.text.String())
		if turnErr != nil {
			return cfErrorStatus(turnErr), "", turnErr
		}
		if done {
			break
		}
	}
	if turn.text.Len() == 0 {
		return http.StatusBadGateway, "", fmt.Errorf("cloudflare playground returned an empty answer")
	}
	return http.StatusOK, turn.text.String(), nil
}

// cfBrowserTurn opens the cf_agent socket inside the playground page
// (OmniRoute's transport) and polls the frames it collects.
func cfBrowserTurn(ctx context.Context, frames [][]byte, chatID string) (int, string, error) {
	page, err := openBrowserPage(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, "", err
	}
	defer page.Close()
	if err := page.Navigate(ctx, cfPlaygroundPage); err != nil {
		return http.StatusBadGateway, "", err
	}
	if title, _ := page.EvalString(ctx, "document.title"); strings.Contains(title, "Attention Required") {
		return http.StatusBadGateway, "", fmt.Errorf("cloudflare playground is blocked by a Cloudflare challenge in this browser session")
	}
	framesJSON, _ := json.Marshal(frames)
	// Frames arrive as base64 in JSON; decode in the page.
	script := `(() => {
		window.__cfpFrames = [];
		window.__cfpDone = false;
		window.__cfpError = '';
		const room = 'playground-' + crypto.randomUUID().replaceAll('-', '').slice(0, 25);
		const ws = new WebSocket('wss://playground.ai.cloudflare.com/agents/playground/'
			+ room + '?_pk=' + crypto.randomUUID());
		ws.onopen = () => {
			for (const frame of ` + string(framesJSON) + `) {
				ws.send(new TextDecoder().decode(Uint8Array.from(atob(frame), c => c.charCodeAt(0))));
			}
		};
		ws.onmessage = (event) => { window.__cfpFrames.push(String(event.data)); };
		ws.onerror = () => { window.__cfpError = 'websocket error'; };
		ws.onclose = () => { window.__cfpDone = true; };
		return true;
	})()`
	if _, err := page.Eval(ctx, script); err != nil {
		return http.StatusBadGateway, "", err
	}
	turn := &cfTurn{chatID: chatID}
	emitter := &cumulativeEmitter{ctx: ctx}
	consumed := 0
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := page.Eval(ctx, `JSON.stringify({
			frames: window.__cfpFrames.slice(`+strconv.Itoa(consumed)+`),
			done: window.__cfpDone, error: window.__cfpError})`)
		if err == nil {
			var snapshot struct {
				Frames []string `json:"frames"`
				Done   bool     `json:"done"`
				Error  string   `json:"error"`
			}
			var asString string
			if json.Unmarshal(raw, &asString) == nil {
				json.Unmarshal([]byte(asString), &snapshot)
			}
			for _, frame := range snapshot.Frames {
				consumed++
				done, turnErr := turn.feed([]byte(frame))
				emitter.emit(turn.text.String())
				if turnErr != nil {
					return cfErrorStatus(turnErr), "", turnErr
				}
				if done {
					return http.StatusOK, turn.text.String(), nil
				}
			}
			if snapshot.Error != "" && turn.text.Len() == 0 {
				return http.StatusBadGateway, "", fmt.Errorf("cloudflare playground %s in the browser session", snapshot.Error)
			}
			if snapshot.Done {
				break
			}
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if turn.text.Len() > 0 {
		return http.StatusOK, turn.text.String(), nil
	}
	return http.StatusGatewayTimeout, "", fmt.Errorf("cloudflare playground turn timed out")
}
