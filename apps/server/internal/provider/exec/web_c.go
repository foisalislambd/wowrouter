package exec

// Web-login executors, batch C: uc, v0-vercel-web, venice-web,
// veoaifree-web, yuanbao-web, zai-web, zed-hosted, gemini-web,
// chatgpt-web, chatgpt-web-codex and cloudflare-playground. Endpoints,
// payload shapes and stream formats follow OmniRoute (MIT); see
// THIRD_PARTY_NOTICES.md. Secrets are the pasted cookie/token the panel
// collected; nothing here logs or stores them.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// webPrompt flattens a chat body the way the web sites expect: system
// first, then the conversation. Single-turn stays a plain prompt.
func webPrompt(body []byte) string {
	user, system := chatText(body)
	if system != "" && user != "" {
		return system + "\n\n" + user
	}
	return user + system
}

// rolePrompt flattens every message with a role marker, for sites that
// take one prompt string but keep multi-turn context (yuanbao, zai).
func rolePrompt(body []byte) string {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	var blocks []string
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		if text != "" {
			blocks = append(blocks, "#["+message.Role+"]\n"+text)
		}
	}
	if len(blocks) == 1 {
		return strings.TrimPrefix(blocks[0], "#["+doc.Messages[0].Role+"]\n")
	}
	return strings.Join(blocks, "\n\n")
}

func lastUserText(body []byte) string {
	user, _ := chatText(body)
	// chatText joins every user turn; sites that sign the prompt sign
	// only the latest one.
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) == nil {
		for i := len(doc.Messages) - 1; i >= 0; i-- {
			if doc.Messages[i].Role == "user" {
				if text := messageText(doc.Messages[i].Content); text != "" {
					return text
				}
			}
		}
	}
	return user
}

// secretField reads one string field from a JSON secret, or "".
func secretField(secret string, keys ...string) string {
	var doc map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(secret)), &doc) != nil {
		return ""
	}
	for _, key := range keys {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		if nested, ok := doc[key].(map[string]any); ok {
			for _, inner := range keys {
				if value, ok := nested[inner].(string); ok && strings.TrimSpace(value) != "" {
					return strings.TrimSpace(value)
				}
			}
		}
	}
	return ""
}

// pastedCookie normalizes a pasted cookie secret: strips a leading
// "Cookie:"/"Bearer", unwraps JSON {"cookie": "..."} and cookie-editor
// exports ([{"name":..,"value":..}]).
func pastedCookie(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if strings.HasPrefix(secret, "[") {
		var list []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(secret), &list) == nil && len(list) > 0 {
			var pairs []string
			for _, item := range list {
				if item.Name != "" {
					pairs = append(pairs, item.Name+"="+item.Value)
				}
			}
			return strings.Join(pairs, "; ")
		}
	}
	if strings.HasPrefix(secret, "{") {
		if value := secretField(secret, "cookie", "cookies", "session", "sessionKey", "token"); value != "" {
			secret = value
		}
	}
	for _, prefix := range []string{"cookie:", "Cookie:", "Bearer ", "bearer "} {
		secret = strings.TrimSpace(strings.TrimPrefix(secret, prefix))
	}
	return secret
}

func base64RawURLDecode(text string) ([]byte, error) {
	if raw, err := base64.RawURLEncoding.DecodeString(text); err == nil {
		return raw, nil
	}
	return base64.URLEncoding.DecodeString(text)
}

func randRead(buf []byte) { rand.Read(buf) }

func cookieValue(header, name string) string {
	for _, pair := range parseCookieHeader(header) {
		if pair[0] == name {
			return pair[1]
		}
	}
	return ""
}

func newUUID() string {
	var buf [16]byte
	rand.Read(buf[:])
	buf[6] = (buf[6] & 0x0F) | 0x40
	buf[8] = (buf[8] & 0x3F) | 0x80
	raw := hex.EncodeToString(buf[:])
	return raw[0:8] + "-" + raw[8:12] + "-" + raw[12:16] + "-" + raw[16:20] + "-" + raw[20:32]
}

// postJSON sends one JSON request through the Chrome-fingerprint client
// and returns status + body. A non-2xx status is not an error here;
// callers phrase it for their provider.
func postJSON(ctx context.Context, endpoint string, payload any, headers map[string]string) (int, []byte, http.Header, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body := streamDoBody(ctx, resp.Body, resp.StatusCode, 16<<20)
	return resp.StatusCode, body, resp.Header, nil
}

// postRaw sends one request with a pre-encoded body (form posts, empty
// Clerk token mints).
func postRaw(ctx context.Context, endpoint string, payload []byte, headers map[string]string) (int, []byte, http.Header, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body := streamDoBody(ctx, resp.Body, resp.StatusCode, 16<<20)
	return resp.StatusCode, body, resp.Header, nil
}

func getPage(ctx context.Context, endpoint string, headers map[string]string) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body := streamDoBody(ctx, resp.Body, resp.StatusCode, 16<<20)
	return resp.StatusCode, body, resp.Header, nil
}

// sseDataLines returns the payload of every `data:` line in a stream body.
func sseDataLines(body []byte) []string {
	var out []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			out = append(out, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	return out
}

// --- v0-vercel-web ----------------------------------------------------
// POST https://v0.dev/api/chat with the v0.dev session cookie; the site
// answers OpenAI-shaped JSON/SSE.

const v0ChatURL = "https://v0.dev/api/chat"

func v0Web(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	if model == "" {
		model = "v0-default"
	}
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil || len(doc.Messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("v0 web needs a chat body")
	}
	messages := make([]map[string]string, 0, len(doc.Messages))
	for _, message := range doc.Messages {
		messages = append(messages, map[string]string{
			"role": message.Role, "content": messageText(message.Content),
		})
	}
	status, raw, _, err := postJSON(withLineDelta(ctx, cumulativeLineDelta(v0Text)), v0ChatURL, map[string]any{
		"messages": messages, "model": model, "stream": false,
	}, map[string]string{
		"User-Agent": chromeUserAgent,
		"Accept":     "application/json",
		"Referer":    "https://v0.dev/",
		"Origin":     "https://v0.dev",
		"Cookie":     pastedCookie(secret),
	})
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("v0 web returned HTTP %d: %s (paste a fresh v0.dev session cookie if this is an auth error)", status, clip(raw))
	}
	return status, v0Text(raw), nil
}

func v0Text(raw []byte) string {
	if text := openAIText(raw); text != "" {
		return text
	}
	var out strings.Builder
	for _, line := range sseDataLines(raw) {
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		if choices, ok := doc["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if delta, ok := choice["delta"].(map[string]any); ok {
					if content, ok := delta["content"].(string); ok {
						out.WriteString(content)
					}
				}
			}
		}
	}
	if out.Len() == 0 {
		collectKey(raw, "content", &out)
	}
	return out.String()
}

// --- yuanbao-web ------------------------------------------------------
// Tencent Yuanbao: create a conversation, then POST the chat and read
// the SSE answer. Auth is the hy_user/hy_token cookie pair.

const (
	yuanbaoBase    = "https://yuanbao.tencent.com"
	yuanbaoAgentID = "naQivTmsDa"
)

func yuanbaoCookie(secret string) string {
	cookie := pastedCookie(secret)
	user := cookieValue(cookie, "hy_user")
	token := cookieValue(cookie, "hy_token")
	if user != "" && token != "" {
		return "hy_source=web; hy_user=" + user + "; hy_token=" + token
	}
	return cookie
}

func yuanbaoModel(model string) (chatModelID string, search bool) {
	search = strings.HasSuffix(model, "-search")
	base := strings.TrimSuffix(model, "-search")
	switch base {
	case "deepseek-r1":
		return "deep_seek", search
	case "hunyuan":
		return "hunyuan_gpt_175B_0404", search
	case "hunyuan-t1":
		return "hunyuan_t1", search
	default: // deepseek-v3 and anything unknown
		return "deep_seek_v3", search
	}
}

func yuanbaoWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie := yuanbaoCookie(secret)
	if !strings.Contains(cookie, "hy_token=") {
		return http.StatusUnauthorized, "", fmt.Errorf("yuanbao web needs the yuanbao.tencent.com cookie containing hy_user and hy_token: log in, open DevTools > Application > Cookies, and paste the full Cookie header")
	}
	prompt := rolePrompt(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("yuanbao web needs a user message")
	}
	headers := map[string]string{
		"Cookie":     cookie,
		"User-Agent": chromeUserAgent,
		"Origin":     yuanbaoBase,
		"Referer":    yuanbaoBase + "/chat/" + yuanbaoAgentID,
		"X-Agentid":  yuanbaoAgentID,
		"Accept":     "application/json",
	}
	status, raw, _, err := postJSON(ctx, yuanbaoBase+"/api/user/agent/conversation/create",
		map[string]any{"agentId": yuanbaoAgentID}, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", yuanbaoError(status, raw)
	}
	var created map[string]any
	json.Unmarshal(raw, &created)
	conversationID := ""
	switch id := created["id"].(type) {
	case string:
		conversationID = id
	case float64:
		conversationID = fmt.Sprintf("%.0f", id)
	}
	if conversationID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("yuanbao web did not return a conversation id: %s", clip(raw))
	}
	chatModelID, search := yuanbaoModel(model)
	payload := map[string]any{
		"model":             "gpt_175B_0404",
		"prompt":            prompt,
		"plugin":            "Adaptive",
		"displayPrompt":     prompt,
		"displayPromptType": 1,
		"options": map[string]any{
			"imageIntention": map[string]any{
				"needIntentionModel": true, "backendUpdateFlag": 2, "intentionStatus": true,
			},
		},
		"multimedia":  []any{},
		"agentId":     yuanbaoAgentID,
		"supportHint": 1,
		"version":     "v2",
		"chatModelId": chatModelID,
	}
	if search {
		payload["supportFunctions"] = []string{"supportInternetSearch"}
	}
	headers["Accept"] = "text/event-stream"
	status, raw, _, err = postJSON(withLineDelta(ctx, cumulativeLineDelta(yuanbaoText)), yuanbaoBase+"/api/chat/"+url.PathEscape(conversationID), payload, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", yuanbaoError(status, raw)
	}
	return status, yuanbaoText(raw), nil
}

func yuanbaoError(status int, raw []byte) error {
	hint := ""
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		hint = " (cookie missing or expired: paste a fresh hy_user/hy_token cookie)"
	}
	if status == http.StatusTooManyRequests {
		hint = " (rate limited)"
	}
	return fmt.Errorf("yuanbao web returned HTTP %d: %s%s", status, clip(raw), hint)
}

// yuanbaoText joins the `text` events of the SSE stream; `think` events
// are the reasoning trace and stay out of the answer.
func yuanbaoText(raw []byte) string {
	var out strings.Builder
	for _, line := range sseDataLines(raw) {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		if event["type"] != "text" {
			continue
		}
		if msg, ok := event["msg"].(string); ok {
			out.WriteString(msg)
		} else if content, ok := event["content"].(string); ok {
			out.WriteString(content)
		}
	}
	return out.String()
}

// --- veoaifree-web ----------------------------------------------------
// WordPress AJAX tool site (video/image/prompt-enhance), not a chat API.
// The chat-shaped executor returns the enhanced prompt for enhance
// models and the generated media URL for video/image models, matching
// OmniRoute's intent routing. Optional wordpress_logged_in_* cookie.

const (
	veoBase = "https://veoaifree.com"
	veoAJAX = "https://veoaifree.com/wp-admin/admin-ajax.php"
)

var (
	veoNoncePattern = regexp.MustCompile(`nonce":"([a-f0-9]+)"`)
	veoURLPattern   = regexp.MustCompile(`https?://[^\s"',]+`)
)

func veoIntent(model, prompt string) string {
	name := strings.ToLower(model)
	switch {
	case strings.Contains(name, "tts") || strings.Contains(name, "speech") || strings.Contains(name, "audio"):
		return "tts"
	case strings.Contains(name, "image") || strings.Contains(name, "banana") || strings.Contains(name, "imagen"):
		return "image"
	case strings.Contains(name, "enhance") || strings.Contains(name, "prompt"):
		return "enhance"
	case strings.Contains(name, "video") || strings.Contains(name, "veo") || strings.Contains(name, "seedance"):
		return "video"
	}
	lower := strings.ToLower(strings.TrimSpace(prompt))
	switch {
	case strings.HasPrefix(lower, "generate image") || strings.HasPrefix(lower, "create image") || strings.HasPrefix(lower, "draw "):
		return "image"
	case strings.HasPrefix(lower, "enhance") || strings.HasPrefix(lower, "improve prompt"):
		return "enhance"
	default:
		return "video"
	}
}

func veoaifreeWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	prompt := lastUserText(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("veoaifree web needs a user message")
	}
	if model == "" {
		model = "veo-3.1"
	}
	intent := veoIntent(model, prompt)
	cookie := pastedCookie(secret)
	if cookie != "" && !strings.Contains(cookie, "=") {
		cookie = "wordpress_logged_in=" + cookie
	}
	headers := map[string]string{
		"User-Agent": chromeUserAgent,
		"Referer":    veoBase + "/",
		"Cookie":     cookie,
	}
	if intent == "tts" {
		return veoTTS(ctx, prompt, headers)
	}
	// Scrape the CSRF nonce (and merge any session cookies the site sets).
	status, page, respHeader, err := getPage(ctx, veoBase, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("veoaifree web returned HTTP %d", status)
	}
	if jar := mergeSetCookies(cookie, respHeader); jar != "" {
		headers["Cookie"] = jar
	}
	match := veoNoncePattern.FindSubmatch(page)
	if match == nil {
		return http.StatusBadGateway, "", fmt.Errorf("veoaifree web: could not extract the CSRF nonce from the page (site layout changed or a captcha wall is up)")
	}
	nonce := string(match[1])
	_, system := chatText(body)
	aspect := "VIDEO_ASPECT_RATIO_LANDSCAPE"
	if found := regexp.MustCompile(`aspect[_-]?ratio:\s*(\S+)`).FindStringSubmatch(system); found != nil {
		aspect = found[1]
	}
	form := url.Values{
		"action": {"veo_video_generator"},
		"nonce":  {nonce},
	}
	switch intent {
	case "image":
		form.Set("promptIMG", prompt)
		form.Set("totalVariationsIMG", "1")
		form.Set("aspectRatioIMG", strings.Replace(aspect, "VIDEO_", "IMAGE_", 1))
		form.Set("actionType", "banan-image-generator")
	case "enhance":
		form.Set("prompt", prompt)
		form.Set("actionType", "main-prompt-generation")
	default: // video
		form.Set("prompt", prompt)
		form.Set("totalVariations", "1")
		form.Set("aspectRatio", aspect)
		form.Set("actionType", "full-video-generate")
	}
	status, raw, respHeader, err := postForm(ctx, veoAJAX, form, headers)
	if err != nil {
		return 0, "", err
	}
	if jar := mergeSetCookies(headers["Cookie"], respHeader); jar != "" {
		headers["Cookie"] = jar
	}
	if err := veoCheck(status, raw); err != nil {
		return status, "", err
	}
	text := strings.TrimSpace(string(raw))
	switch intent {
	case "enhance":
		return status, text, nil
	case "image":
		for _, part := range strings.Split(text, ",") {
			if part = strings.TrimSpace(part); strings.HasPrefix(part, "http") {
				return status, part, nil
			}
		}
		return status, text, nil
	default:
		return veoPollVideo(ctx, nonce, text, headers)
	}
}

func veoPollVideo(ctx context.Context, nonce, sceneData string, headers map[string]string) (int, string, error) {
	if strings.Contains(strings.ToLower(sceneData), "rate-limit-exceed") || strings.Contains(strings.ToLower(sceneData), "rate limit") {
		return http.StatusTooManyRequests, "", fmt.Errorf("veoaifree web rate limit exceeded (about 6 requests/hour per IP)")
	}
	// Poll for the finished artifact. OmniRoute polls 20s x 30; the
	// interval is a variable so tests do not wait.
	for attempt := 0; attempt < 30; attempt++ {
		form := url.Values{
			"action":     {"veo_video_generator"},
			"nonce":      {nonce},
			"sceneData":  {sceneData},
			"actionType": {"final-video-results"},
		}
		status, raw, _, err := postForm(ctx, veoAJAX, form, headers)
		if err != nil {
			return 0, "", err
		}
		if err := veoCheck(status, raw); err != nil {
			return status, "", err
		}
		if found := veoURLPattern.FindString(string(raw)); found != "" {
			return status, found, nil
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case <-time.After(veoPollInterval):
		}
	}
	return http.StatusGatewayTimeout, "", fmt.Errorf("veoaifree web: video artifact was not ready after polling (VIDEO_ARTIFACT_NOT_READY)")
}

var veoPollInterval = 20 * time.Second

func veoTTS(ctx context.Context, prompt string, headers map[string]string) (int, string, error) {
	if len(prompt) > 10000 {
		prompt = prompt[:10000]
	}
	headers["Origin"] = veoBase
	headers["Referer"] = veoBase + "/free-ai-text-to-speech/"
	delete(headers, "Cookie")
	status, raw, respHeader, err := postJSON(ctx, veoBase+"/video/googletts.php", map[string]any{
		"text": prompt, "voice": "en-US-AvaNeural", "lang": "en-US", "pitch": "0", "speed": "1.0",
	}, headers)
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		return status, "", fmt.Errorf("veoaifree web TTS returned HTTP %d: %s", status, clip(raw))
	}
	if strings.HasPrefix(respHeader.Get("Content-Type"), "audio/") {
		// The executor contract is text; hand back a data URL so the
		// audio is not silently dropped.
		return status, "data:" + respHeader.Get("Content-Type") + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		for _, key := range []string{"url", "audio_data"} {
			if value, ok := doc[key].(string); ok && value != "" {
				return status, value, nil
			}
		}
	}
	return status, strings.TrimSpace(string(raw)), nil
}

func veoCheck(status int, raw []byte) error {
	text := strings.TrimSpace(string(raw))
	lower := strings.ToLower(text)
	if status == http.StatusTooManyRequests || strings.Contains(lower, "rate-limit-exceed") {
		return fmt.Errorf("veoaifree web rate limit exceeded (about 6 requests/hour per IP)")
	}
	if text == "-1" || status == http.StatusUnauthorized || status == http.StatusForbidden ||
		strings.Contains(lower, "login to create") || strings.Contains(lower, "log in to create") ||
		strings.Contains(lower, "please login") || strings.Contains(lower, "please log in") {
		return fmt.Errorf("veoaifree web needs a signed-in session: log in at veoaifree.com and paste the wordpress_logged_in_* cookie (DevTools > Application > Cookies)")
	}
	if status >= 400 {
		return fmt.Errorf("veoaifree web returned HTTP %d: %s", status, clip(raw))
	}
	if text == "" || text == "0" || strings.HasPrefix(text, "<") {
		return fmt.Errorf("veoaifree web returned an empty or HTML response (nonce rejected or captcha required)")
	}
	return nil
}

func postForm(ctx context.Context, endpoint string, form url.Values, headers map[string]string) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", veoBase)
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body := streamDoBody(ctx, resp.Body, resp.StatusCode, 16<<20)
	return resp.StatusCode, body, resp.Header, nil
}

// mergeSetCookies folds Set-Cookie response headers into a cookie jar
// string, later values winning.
func mergeSetCookies(jar string, header http.Header) string {
	values := map[string]string{}
	var order []string
	add := func(name, value string) {
		if _, seen := values[name]; !seen {
			order = append(order, name)
		}
		values[name] = value
	}
	for _, pair := range parseCookieHeader(jar) {
		add(pair[0], pair[1])
	}
	for _, setCookie := range header.Values("Set-Cookie") {
		first := strings.SplitN(setCookie, ";", 2)[0]
		if name, value, ok := strings.Cut(strings.TrimSpace(first), "="); ok {
			add(strings.TrimSpace(name), strings.TrimSpace(value))
		}
	}
	var pairs []string
	for _, name := range order {
		pairs = append(pairs, name+"="+values[name])
	}
	return strings.Join(pairs, "; ")
}
