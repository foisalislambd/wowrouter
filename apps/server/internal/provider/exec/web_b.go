package exec

// Executors for conol-web, copilot-m365-web, devin-desktop and doubao-web.
// Endpoints, payload shapes and auth handling follow OmniRoute (MIT); see
// THIRD_PARTY_NOTICES.md. Each returns assistant text only, like web.go.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- conol-web

const (
	conolOrigin       = "https://conol.ai"
	conolSessionsURL  = conolOrigin + "/api/sessions"
	conolCookieName   = "__Secure-better-auth.session_token"
	conolUserAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
	conolDefaultModel = "claude-sonnet-5"
)

// conolEffortLadders mirrors the fallback catalog efforts OmniRoute observed
// on /api/agent-servers; the default request effort (xhigh) is clamped onto
// the ladder a model actually advertises.
var conolEffortLadders = map[string][]string{
	"claude-opus-5":                 {"low", "medium", "high", "xhigh"},
	"claude-opus-4-8":               {"low", "medium", "high", "xhigh"},
	"claude-fable-5":                {"low", "medium", "high", "xhigh"},
	"claude-sonnet-5":               {"low", "medium", "high"},
	"claude-sonnet-4-6":             {"low", "medium", "high"},
	"claude-haiku-4-5":              {"minimal", "low", "medium", "high"},
	"gpt-5.5":                       {"low", "medium", "high", "xhigh"},
	"gpt-5.5-pro":                   {"medium", "high", "xhigh"},
	"gpt-5.6-sol":                   {"low", "medium", "high", "xhigh"},
	"gpt-5.6-terra":                 {"low", "medium", "high", "xhigh"},
	"gpt-5.6-luna":                  {"low", "medium", "high", "xhigh"},
	"deepseek/deepseek-v4-pro":      {"high", "xhigh"},
	"openrouter/fusion":             {},
	"z-ai/glm-5.2":                  {"minimal", "low", "medium", "high"},
	"tencent/hy3":                   {"minimal", "low", "medium", "high"},
	"moonshotai/kimi-k3":            {"minimal", "low", "medium", "high"},
	"moonshotai/kimi-k2.7-code":     {"minimal", "low", "medium", "high"},
	"qwen/qwen3.7-plus":             {"minimal", "low", "medium", "high"},
	"qwen/qwen3.7-max":              {"minimal", "low", "medium", "high"},
	"minimax/minimax-m3":            {"minimal", "low", "medium", "high"},
	"stepfun/step-3.7-flash":        {"minimal", "low", "medium", "high"},
	"google/gemini-3.7-flash":       {"minimal", "low", "medium", "high"},
	"google/gemini-3.1-pro-preview": {"minimal", "low", "medium", "high"},
	"google/gemini-3.1-flash-lite":  {"minimal", "low", "medium", "high"},
	"x-ai/grok-4.3":                 {"minimal", "low", "medium", "high"},
	"deepseek/deepseek-v4-flash":    {"high", "xhigh"},
	"xiaomi/mimo-v2.5":              {"minimal", "low", "medium", "high"},
	"xiaomi/mimo-v2.5-pro":          {"minimal", "low", "medium", "high"},
}

// conolPresets maps the web picker's preset ids to their text model.
var conolPresets = map[string]string{
	"flash":    "deepseek/deepseek-v4-flash",
	"moderate": "deepseek/deepseek-v4-pro",
	"pro":      "z-ai/glm-5.2",
	"ultra":    "claude-fable-5",
}

type conolSessionBinding struct {
	id       string
	preset   bool
	model    string
	effort   string
	lastUsed time.Time
}

var (
	conolBindingsMu sync.Mutex
	conolBindings   = map[string]*conolSessionBinding{}
)

func conolCookie(secret string) string {
	raw := strings.TrimSpace(secret)
	if strings.HasPrefix(raw, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			for _, key := range []string{"cookie", conolCookieName, "sessionToken", "session_token"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					raw = strings.TrimSpace(value)
					break
				}
			}
		}
	}
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "Cookie:"), "cookie:"))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "=") {
		return raw
	}
	return conolCookieName + "=" + raw
}

func conolModelSelection(model string) (string, string, string) {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"conol-web/", "conol/", "cnl/"} {
		model = strings.TrimPrefix(model, prefix)
	}
	if model == "" {
		model = conolDefaultModel
	}
	effort := "xhigh"
	for _, suffix := range []string{"xhigh", "high", "medium", "low", "minimal"} {
		if strings.HasSuffix(model, "-"+suffix) {
			effort = suffix
			model = strings.TrimSuffix(model, "-"+suffix)
			break
		}
	}
	preset := "pro"
	if text, ok := conolPresets[model]; ok {
		preset = model
		model = text
	}
	return model, conolClampEffort(model, effort), preset
}

func conolClampEffort(model, effort string) string {
	ladder, known := conolEffortLadders[model]
	if !known {
		return effort
	}
	if len(ladder) == 0 {
		return ""
	}
	order := []string{"minimal", "low", "medium", "high", "xhigh"}
	rank := func(value string) int {
		for i, name := range order {
			if name == value {
				return i
			}
		}
		return len(order) - 1
	}
	below := ""
	for _, candidate := range ladder {
		if candidate == effort {
			return effort
		}
		if rank(candidate) <= rank(effort) {
			below = candidate
		}
	}
	if below != "" {
		return below
	}
	return ladder[0]
}

type conolTurn struct {
	latest   string
	history  string
	timezone string
	bindKey  string
}

func conolParseBody(body []byte) conolTurn {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Timezone        string `json:"timezone"`
		ConversationID  string `json:"conversation_id"`
		ConversationAlt string `json:"conversationId"`
		SessionID       string `json:"session_id"`
		SessionAlt      string `json:"sessionId"`
		PromptCacheKey  string `json:"prompt_cache_key"`
		Metadata        struct {
			SessionID  string `json:"session_id"`
			SessionAlt string `json:"sessionId"`
		} `json:"metadata"`
	}
	_ = json.Unmarshal(body, &doc)
	turn := conolTurn{timezone: "UTC"}
	if regexp.MustCompile(`^[A-Za-z_+-]+(?:/[A-Za-z0-9_+-]+)*$`).MatchString(doc.Timezone) {
		turn.timezone = doc.Timezone
	}
	for _, candidate := range []string{doc.Metadata.SessionID, doc.Metadata.SessionAlt,
		doc.ConversationID, doc.ConversationAlt, doc.SessionID, doc.SessionAlt, doc.PromptCacheKey} {
		if candidate != "" && len(candidate) <= 4096 {
			turn.bindKey = candidate
			break
		}
	}
	var lines []string
	for _, message := range doc.Messages {
		text := strings.TrimSpace(messageText(message.Content))
		if text == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(message.Role))
		if role == "" {
			role = "user"
		}
		lines = append(lines, role+": "+text)
		if role == "user" {
			turn.latest = text
		}
	}
	if len(lines) > 1 {
		turn.history = strings.Join(lines, "\n\n")
	}
	return turn
}

func conolHeaders(req *http.Request, cookie, sessionID string) {
	browserHeaders(req, conolOrigin)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", conolUserAgent)
	req.Header.Set("Cookie", cookie)
	referer := conolOrigin + "/home"
	if sessionID != "" {
		referer += "?chat_session=" + url.QueryEscape(sessionID)
	}
	req.Header.Set("Referer", referer)
}

func conolUpstreamError(what string, status int, raw []byte) error {
	body := strings.ToLower(string(raw))
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("conol %s returned HTTP %d: session cookie expired or invalid — sign in at conol.ai again and re-paste the %s cookie: %s",
			what, status, conolCookieName, clip(raw))
	}
	if strings.Contains(body, "captcha") || strings.Contains(body, "challenge") ||
		strings.Contains(body, "cloudflare") || strings.Contains(body, "verify you are human") {
		return fmt.Errorf("conol %s hit a browser challenge (HTTP %d) — open conol.ai in a browser, pass the check, then re-paste the cookie: %s",
			what, status, clip(raw))
	}
	return fmt.Errorf("conol %s returned HTTP %d: %s", what, status, clip(raw))
}

func conolPost(ctx context.Context, cookie, endpoint, sessionID string, payload any) (int, []byte, error) {
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	conolHeaders(req, cookie, sessionID)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, nil
}

func conolWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie := conolCookie(secret)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"conol web needs the %s session cookie from conol.ai (bare value, full Cookie header, or JSON {\"cookie\": ...})", conolCookieName)
	}
	turn := conolParseBody(body)
	if strings.TrimSpace(turn.latest) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("conol web needs a user message")
	}
	modelID, effort, preset := conolModelSelection(model)

	// Reuse the upstream session for a bound client conversation so follow-up
	// turns keep context; an unbound request folds its history into one turn.
	bindHash := ""
	var binding *conolSessionBinding
	if turn.bindKey != "" {
		sum := sha256.Sum256([]byte(cookie + "\x00" + turn.bindKey))
		bindHash = hex.EncodeToString(sum[:])
		conolBindingsMu.Lock()
		if existing, ok := conolBindings[bindHash]; ok &&
			time.Since(existing.lastUsed) < 6*time.Hour {
			binding = existing
			existing.lastUsed = time.Now()
		}
		conolBindingsMu.Unlock()
	}
	sessionID := ""
	if binding != nil {
		sessionID = binding.id
	}
	if sessionID == "" {
		// Session creation ignores model/effort and starts on the account
		// default, so create empty and pin via /model before the first turn.
		status, raw, err := conolPost(ctx, cookie, conolSessionsURL, "", map[string]any{
			"source":   map[string]string{"type": "home"},
			"messages": []any{},
			"timezone": turn.timezone,
		})
		if err != nil {
			return 0, "", err
		}
		if status >= 400 {
			return status, "", conolUpstreamError("session creation", status, raw)
		}
		var created map[string]any
		_ = json.Unmarshal(raw, &created)
		sessionID, _ = created["sessionId"].(string)
		if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(sessionID) {
			return http.StatusBadGateway, "", fmt.Errorf("conol returned an invalid session identifier: %s", clip(raw))
		}
		binding = &conolSessionBinding{id: sessionID}
	}

	// Pin preset → model → effort, in that order (the model call nulls the
	// effort). Non-auth failures are non-fatal upstream: the turn still runs.
	modelURL := conolSessionsURL + "/" + url.PathEscape(sessionID) + "/model"
	if !binding.preset || binding.model != modelID || binding.effort != effort {
		steps := []map[string]any{}
		if !binding.preset {
			steps = append(steps, map[string]any{"modelPreset": preset, "hasImageHistory": false})
		}
		steps = append(steps, map[string]any{"agentModel": modelID, "agentEffort": nil})
		if effort != "" {
			steps = append(steps, map[string]any{"agentEffort": effort})
		}
		for _, step := range steps {
			status, raw, err := conolPost(ctx, cookie, modelURL, sessionID, step)
			if err != nil {
				return 0, "", err
			}
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return status, "", conolUpstreamError("session model update", status, raw)
			}
		}
		binding.preset = true
		binding.model = modelID
		binding.effort = effort
	}

	prompt := turn.latest
	if binding.lastUsed.IsZero() && turn.history != "" {
		prompt = turn.history
	}
	messagesURL := conolSessionsURL + "/" + url.PathEscape(sessionID) + "/messages"
	status, raw, err := conolPost(ctx, cookie, messagesURL, sessionID, map[string]any{
		"messages": []map[string]string{{"type": "text", "content": prompt}},
		"timezone": turn.timezone,
	})
	if err != nil {
		return 0, "", err
	}
	if status >= 400 {
		if bindHash != "" && (status == http.StatusNotFound || status == http.StatusGone) {
			conolBindingsMu.Lock()
			delete(conolBindings, bindHash)
			conolBindingsMu.Unlock()
			return status, "", fmt.Errorf("conol session no longer exists (HTTP %d) — retry to start a new session", status)
		}
		return status, "", conolUpstreamError("message submission", status, raw)
	}
	if bindHash != "" {
		binding.lastUsed = time.Now()
		conolBindingsMu.Lock()
		conolBindings[bindHash] = binding
		conolBindingsMu.Unlock()
	}

	// The reply streams as cumulative NDJSON; the terminal done event arrives
	// while the socket stays open, so stop reading at done.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, messagesURL+"?logDeltas=1", nil)
	if err != nil {
		return 0, "", err
	}
	conolHeaders(req, cookie, sessionID)
	req.Header.Set("Accept", "text/event-stream, application/x-ndjson")
	req.Header.Del("Content-Type")
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, "", conolUpstreamError("message stream", resp.StatusCode, raw)
	}
	text, err := conolReadStream(ctx, resp.Body)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("conol returned no assistant response")
	}
	return http.StatusOK, text, nil
}

func conolReadStream(ctx context.Context, body io.Reader) (string, error) {
	reader := bufio.NewReader(body)
	emitter := &cumulativeEmitter{ctx: ctx}
	var lines []string
	total := 0
	for {
		line, err := reader.ReadString('\n')
		total += len(line)
		if total > 16<<20 {
			return "", fmt.Errorf("conol message stream exceeded the safety limit")
		}
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
			emitter.emit(conolParseStream(lines))
			if conolEventType(line) == "done" {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return conolParseStream(lines), nil
}

func conolEvent(line string) map[string]any {
	line = strings.TrimSpace(line)
	line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	line = strings.TrimPrefix(line, "message\t")
	if line == "[DONE]" {
		return map[string]any{"type": "done"}
	}
	if !strings.HasPrefix(line, "{") {
		return nil
	}
	var event map[string]any
	if json.Unmarshal([]byte(line), &event) != nil {
		return nil
	}
	return event
}

func conolEventType(line string) string {
	event := conolEvent(line)
	kind, _ := event["type"].(string)
	return kind
}

func conolStageText(event map[string]any, field string) string {
	stages, _ := event["stages"].([]any)
	result := ""
	for _, rawStage := range stages {
		stage, _ := rawStage.(map[string]any)
		entries, _ := stage[field].([]any)
		for _, rawEntry := range entries {
			entry, _ := rawEntry.(map[string]any)
			if role, _ := entry["role"].(string); !strings.EqualFold(role, "assistant") {
				continue
			}
			if text := strings.TrimSpace(messageText(conolRawJSON(entry["content"]))); text != "" {
				result = text
			}
		}
	}
	return result
}

// conolRawJSON re-encodes a decoded JSON value for messageText; the conol
// prefix keeps it out of the shared namespace.
func conolRawJSON(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func conolParseStream(lines []string) string {
	finalized, preview := "", ""
	var streamed strings.Builder
	for _, line := range lines {
		event := conolEvent(line)
		if event == nil {
			continue
		}
		if text := conolStageText(event, "logs"); text != "" {
			finalized = text
		}
		if text := conolStageText(event, "preview"); text != "" {
			preview = text
		}
		switch event["type"] {
		case "assistant":
			for _, key := range []string{"content", "message", "text"} {
				if text := strings.TrimSpace(messageText(conolRawJSON(event[key]))); text != "" {
					finalized = text
					break
				}
			}
		case "stream_event":
			for _, key := range []string{"delta", "content", "text"} {
				if text := messageText(conolRawJSON(event[key])); text != "" {
					streamed.WriteString(text)
					break
				}
			}
		}
	}
	if finalized != "" {
		return finalized
	}
	if preview != "" {
		return preview
	}
	return strings.TrimSpace(streamed.String())
}

// ---------------------------------------------------------------- doubao-web
// The doubao-web id now runs through the global Dola service (dola.com).

const (
	doubaoBaseURL   = "https://www.dola.com"
	doubaoChatURL   = doubaoBaseURL + "/chat/completion"
	doubaoBotID     = "7339470689562525703"
	doubaoUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
)

func doubaoUUID() string {
	id := randomID()
	return id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-8" + id[17:20] + "-" + id[20:]
}

func doubaoNumericID(length int) string {
	raw := randomID() + randomID()
	digits := make([]byte, 0, length)
	for i := 0; len(digits) < length && i < len(raw); i++ {
		n, err := strconv.ParseUint(raw[i:i+1], 16, 8)
		if err != nil {
			continue
		}
		digits = append(digits, byte('0'+n%10))
	}
	if len(digits) > 0 && digits[0] == '0' {
		digits[0] = '7'
	}
	return string(digits)
}

func doubaoCookieValue(header, name string) string {
	for _, part := range strings.Split(header, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && key == name {
			if decoded, err := url.QueryUnescape(strings.TrimSpace(value)); err == nil {
				return strings.TrimSpace(decoded)
			}
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// doubaoCredential resolves the cookie header, fingerprint and JSON extras
// from a bare sessionid, a full Cookie header, or a JSON object carrying
// cookie fields (sessionid, ttwid, s_v_web_id, fp, ...).
func doubaoCredential(secret string) (string, string, map[string]any) {
	raw := strings.TrimSpace(secret)
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(raw, "Cookie:"), "cookie:"))
	data := map[string]any{}
	cookie := ""
	if strings.HasPrefix(raw, "{") {
		if json.Unmarshal([]byte(raw), &data) == nil {
			if value, ok := data["cookie"].(string); ok {
				cookie = strings.TrimSpace(value)
			}
		} else {
			data = map[string]any{}
		}
	}
	if cookie == "" && !strings.HasPrefix(raw, "{") {
		cookie = raw
	}
	if !strings.Contains(cookie, "=") {
		names := []string{"sessionid", "ttwid", "s_v_web_id", "fp", "sessionid_ss",
			"sid_guard", "sid_tt", "uid_tt", "uid_tt_ss", "passport_auth_status",
			"passport_auth_status_ss", "odin_tt"}
		var parts []string
		for _, name := range names {
			if value, ok := data[name].(string); ok && strings.TrimSpace(value) != "" {
				parts = append(parts, name+"="+strings.TrimSpace(value))
			}
		}
		if len(parts) > 0 {
			cookie = strings.Join(parts, "; ")
		} else if cookie != "" {
			cookie = "sessionid=" + cookie
		}
	}
	fingerprint := ""
	for _, key := range []string{"s_v_web_id", "sVWebId"} {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			fingerprint = strings.TrimSpace(value)
		}
	}
	if fingerprint == "" {
		fingerprint = doubaoCookieValue(cookie, "s_v_web_id")
	}
	if fingerprint == "" {
		if value, ok := data["fp"].(string); ok {
			fingerprint = strings.TrimSpace(value)
		}
	}
	if fingerprint == "" {
		fingerprint = doubaoCookieValue(cookie, "fp")
	}
	if fingerprint == "" && (strings.Contains(raw, "?") || strings.Contains(raw, "&")) {
		if parsed, err := url.Parse(raw); err == nil {
			fingerprint = parsed.Query().Get("fp")
		}
	}
	return cookie, fingerprint, data
}

func doubaoString(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func doubaoFoldPrompt(body []byte) string {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &doc)
	var lines []string
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		role := strings.TrimSpace(message.Role)
		if role == "" {
			role = "user"
		}
		lines = append(lines, role+": "+text)
	}
	return strings.Join(lines, "\n\n")
}

func doubaoWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie, fingerprint, data := doubaoCredential(secret)
	if doubaoCookieValue(cookie, "sessionid") == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"doubao web (Dola) needs a www.dola.com Cookie header containing at least sessionid, ttwid and s_v_web_id (bare sessionid value or JSON cookie fields also work)")
	}
	if fingerprint == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"doubao web (Dola) needs the browser fingerprint: add s_v_web_id=... from Cookies or fp=verify_... from a Network chat/completion request URL")
	}
	prompt := doubaoFoldPrompt(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("doubao web needs a user message")
	}
	modelID := strings.TrimSpace(model)
	if i := strings.LastIndex(modelID, "/"); i >= 0 {
		modelID = modelID[i+1:]
	}
	if modelID == "" {
		modelID = "dola-speed"
	}
	deepThink := 0
	if configured := doubaoString(data, "use_deep_think", "useDeepThink"); configured == "3" {
		deepThink = 3
	} else if configured != "0" &&
		(data["deepThink"] == true || modelID == "dola-pro" || modelID == "dola-deep-think") {
		deepThink = 3
	}

	deviceID := doubaoString(data, "device_id", "deviceId")
	if deviceID == "" {
		deviceID = doubaoNumericID(19)
	}
	query := url.Values{
		"aid": {"495671"}, "real_aid": {"495671"}, "device_platform": {"web"},
		"device_id":  {deviceID},
		"web_id":     {doubaoFirstNonEmpty(doubaoString(data, "web_id", "webId"), deviceID)},
		"tea_uuid":   {doubaoFirstNonEmpty(doubaoString(data, "tea_uuid", "teaUuid"), deviceID)},
		"web_tab_id": {doubaoUUID()},
		"pc_version": {doubaoFirstNonEmpty(doubaoString(data, "pc_version", "pcVersion"), "3.25.3")},
		"pkg_type":   {"release_version"}, "version_code": {"20800"},
		"samantha_web": {"1"}, "web_platform": {"browser"},
		"use-olympus-account": {"1"},
		"language":            {doubaoFirstNonEmpty(doubaoString(data, "language"), "en")},
		"region":              {doubaoFirstNonEmpty(doubaoString(data, "region"), "US")},
		"sys_region":          {doubaoFirstNonEmpty(doubaoString(data, "sys_region", "sysRegion"), "US")},
		"fp":                  {fingerprint},
	}
	now := time.Now()
	localConversation := doubaoString(data, "local_conversation_id", "localConversationId")
	if localConversation == "" {
		localConversation = "local_" + doubaoNumericID(16)
	}
	botID := doubaoFirstNonEmpty(doubaoString(data, "bot_id", "botId"), doubaoBotID)
	payload := map[string]any{
		"client_meta": map[string]any{
			"local_conversation_id": localConversation,
			"conversation_id":       "",
			"bot_id":                botID,
			"last_section_id":       "",
			"last_message_index":    nil,
		},
		"messages": []any{map[string]any{
			"local_message_id": doubaoUUID(),
			"content_block": []any{map[string]any{
				"block_type": 10000,
				"content": map[string]any{
					"text_block": map[string]any{
						"text": prompt, "icon_url": "", "icon_url_dark": "", "summary": "",
					},
					"pc_event_block": "",
				},
				"block_id": doubaoUUID(), "parent_id": "",
				"meta_info": []any{}, "append_fields": []any{},
			}},
			"message_status": 0,
		}},
		"option": map[string]any{
			"send_message_scene": "", "create_time_ms": now.UnixMilli(),
			"collect_id": "", "is_audio": false, "answer_with_suggest": false,
			"tts_switch": false, "need_deep_think": deepThink,
			"click_clear_context": false, "from_suggest": false, "is_regen": false,
			"is_replace": false, "is_from_click_option": false,
			"is_from_click_softlink": false, "disable_sse_cache": false,
			"select_text_action": "", "is_select_text": false,
			"resend_for_regen": false, "scene_type": 0,
			"unique_key": doubaoUUID(), "start_seq": 0,
			"need_create_conversation": true,
			"conversation_init_option": map[string]any{"need_ack_conversation": true},
			"regen_query_id":           []any{},
			"edit_query_id":            []any{},
			"regen_instruction":        "",
			"no_replace_for_regen":     false,
			"message_from":             0,
			"shared_app_name":          "",
			"shared_app_id":            "",
			"sse_recv_event_options":   map[string]any{"support_chunk_delta": true},
			"is_ai_playground":         false,
			"is_old_user":              false,
			"recovery_option": map[string]any{
				"is_recovery": false, "req_create_time_sec": now.Unix(),
				"append_sse_event_scene": 0,
			},
			"message_storage_type": 0,
		},
		"user_context": []any{},
		"ext": map[string]any{
			"use_deep_think":                strconv.Itoa(deepThink),
			"fp":                            fingerprint,
			"sub_conv_firstmet_type":        "1",
			"collection_id":                 "",
			"conversation_init_option":      `{"need_ack_conversation":true}`,
			"commerce_credit_config_enable": "0",
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		doubaoChatURL+"?"+query.Encode(), bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, doubaoBaseURL)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Referer", doubaoBaseURL+"/chat/")
	req.Header.Set("User-Agent", doubaoUserAgent)
	req.Header.Set("Agw-Js-Conv", "str")
	req.Header.Set("Cookie", cookie)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	var block []string
	flushBlock := func() {
		if len(block) == 0 {
			return
		}
		if delta, _ := doubaoParseSSE([]byte(strings.Join(block, "\n")), false); delta != "" && deepThink != 3 {
			emitDelta(ctx, delta)
		}
		block = nil
	}
	bodyRaw := streamBody(ctx, resp.Body, resp.StatusCode, 16<<20, func(line string) {
		if strings.TrimSpace(line) == "" {
			flushBlock()
			return
		}
		block = append(block, line)
	})
	flushBlock()
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return resp.StatusCode, "", fmt.Errorf(
				"doubao web returned HTTP %d: dola.com session expired or challenged — sign in again and re-paste the Cookie header (sessionid, ttwid, s_v_web_id): %s",
				resp.StatusCode, clip(bodyRaw))
		}
		return resp.StatusCode, "", fmt.Errorf("doubao web returned HTTP %d: %s", resp.StatusCode, clip(bodyRaw))
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		lower := strings.ToLower(string(bodyRaw))
		if strings.Contains(lower, "captcha") || strings.Contains(lower, "verify") {
			return http.StatusForbidden, "", fmt.Errorf(
				"doubao web hit a verification challenge — open www.dola.com in a browser, pass it, then re-paste the Cookie header: %s", clip(bodyRaw))
		}
		return http.StatusBadGateway, "", fmt.Errorf("doubao web returned a non-SSE response: %s", clip(bodyRaw))
	}
	text, streamErr := doubaoParseSSE(bodyRaw, deepThink == 3)
	if streamErr != "" {
		return http.StatusBadGateway, "", fmt.Errorf("doubao web stream error: %s", streamErr)
	}
	lowerText := strings.ToLower(text)
	if strings.Contains(lowerText, "a lot of people are using the app right now") &&
		strings.Contains(lowerText, "try again later") {
		return http.StatusTooManyRequests, "", fmt.Errorf("doubao web (Dola) is temporarily busy, try again later")
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("doubao web returned no assistant text")
	}
	return resp.StatusCode, text, nil
}

func doubaoFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// doubaoParseSSE folds content_block text deltas. Reasoning models stream
// thinking first; deltas before the finished 10040 boundary block are held
// back and only used if no answer boundary ever arrives.
func doubaoParseSSE(raw []byte, reasoning bool) (string, string) {
	answerStarted := !reasoning
	var buffered, deltas []string
	streamErr := ""
	for _, block := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n\n") {
		event, dataLine := "", ""
		for _, line := range strings.Split(block, "\n") {
			if strings.HasPrefix(line, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			if strings.HasPrefix(line, "data:") {
				if dataLine != "" {
					dataLine += "\n"
				}
				dataLine += strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		if dataLine == "" || dataLine == "[DONE]" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(dataLine), &doc) != nil {
			continue
		}
		if event == "STREAM_ERROR" {
			streamErr = doubaoErrorText(doc)
			if streamErr == "" {
				streamErr = "Dola stream error"
			}
			continue
		}
		for _, text := range doubaoBlockTexts(doc, &answerStarted, &buffered) {
			deltas = append(deltas, text)
		}
	}
	if !answerStarted {
		deltas = append(deltas, buffered...)
	}
	return strings.Join(deltas, ""), streamErr
}

func doubaoErrorText(doc map[string]any) string {
	for _, candidate := range []map[string]any{doc, mapAt(doc, "data")} {
		for _, key := range []string{"message", "error_msg", "errorMessage"} {
			if value, ok := candidate[key].(string); ok && value != "" {
				return value
			}
		}
	}
	return ""
}

func doubaoBlockTexts(doc map[string]any, answerStarted *bool, buffered *[]string) []string {
	var out []string
	collect := func(blocks []any) {
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			if intFrom(block["block_type"]) == 10040 && block["is_finish"] == true {
				*answerStarted = true
				*buffered = nil
				continue
			}
			content := mapAt(block, "content")
			textBlock := mapAt(content, "text_block")
			text, _ := textBlock["text"].(string)
			if text == "" {
				continue
			}
			if *answerStarted {
				out = append(out, text)
			} else {
				*buffered = append(*buffered, text)
			}
		}
	}
	for _, root := range []map[string]any{doc, mapAt(doc, "data")} {
		if root == nil {
			continue
		}
		if blocks, ok := mapAt(root, "content")["content_block"].([]any); ok {
			collect(blocks)
		}
		if ops, ok := root["patch_op"].([]any); ok {
			for _, rawOp := range ops {
				op, _ := rawOp.(map[string]any)
				if blocks, ok := mapAt(op, "patch_value")["content_block"].([]any); ok {
					collect(blocks)
				}
			}
		}
	}
	return out
}

// ---------------------------------------------------------- copilot-m365-web
// Microsoft 365 Copilot BizChat: SignalR JSON frames over a WebSocket to
// substrate.office.com. Auth is the browser access_token (query parameter)
// plus the <user-oid>@<tenant-id> Chathub path segment; there is no
// cookie-to-token exchange upstream, so a pasted Cookie header is rejected
// with guidance. A stored refresh_token is redeemed when the access token
// is missing or near expiry.

const (
	copilotM365Host          = "substrate.office.com"
	copilotM365OAuthClientID = "c0ab8ce9-e9a0-42e7-b064-33d422df41f1" // public SPA client id
	copilotM365OAuthScope    = "openid profile offline_access https://substrate.office.com/sydney/M365Chat.Read https://substrate.office.com/sydney/sydney.readwrite"
	copilotM365UserAgent     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	copilotM365MaxText       = 1_000_000
)

// copilotM365WSURL overrides the dial target in tests: when set, its scheme
// and host replace the real substrate.office.com endpoint (path and query
// are kept), so a local ws:// httptest server can stand in.
var copilotM365WSURL string

var copilotM365Variants = []string{
	"EnableMcpServerWidgets", "feature.EnableMcpServerWidgets",
	"feature.EnableLuForChatCIQ", "feature.enableChatCIQPlugin",
	"EnableRequestPlugins", "feature.EnableSensitivityLabels",
	"EnableUnsupportedUrlDetector", "feature.IsCustomEngineCopilotEnabled",
	"feature.bizchatfluxv3", "feature.enablechatpages",
	"feature.enableCodeCanvas", "feature.turnOnDARecommendation",
	"feature.IsStreamingModeInChatRequestEnabled",
	"IncludeSourceAttributionsConcise", "SkipPublishEmptyMessage",
	"feature.EnableDeduplicatingSourceAttributions",
	"Enable3PActionProgressMessages", "feature.enableClientWebRtc",
	"feature.EnableMeetingRecapOfSeriesMeetingWithCiq", "feature.cwcfluxv3fe",
	"feature.cwcfluxv3fem", "feature.EnableReferencesListCompleteSignal",
	"feature.StorageMessageSplitDisabled", "feature.EnableCuaTakeControlApi",
	"SingletonEnvOn", "EnableComposeWidget", "feature.cwcallowedos",
	"feature.EnableMergingPureDeltas", "feature.disabledisallowedmsgs",
	"feature.enableCitationsForSynthesisData",
	"feature.EnableConversationShareApis",
	"feature.enableGenerateGraphicArtOptionsSet", "cdximagen",
	"feature.EnableUpdatedUXForConfirmationDialog",
	"feature.EnableContentApiandDocTypeHtmlInRichAnswers",
	"cdxgrounding_api_v2_rich_web_answers_reference_bottom_force",
	"cdxenablerenderforisocomp",
	"feature.EnableClientFileURLSupportForOfficeWebPaidCopilot",
	"feature.EnableDesignEditorImageGrounding", "feature.EnableDesignerEditor",
	"feature.EnableSkipRehydrationForSpeCIdImages",
	"feature.EnablePersonalizationForMSA", "agt_bizchat_enableRichResponses",
	"feature.EnableBase64DataInMessageAnnotations",
	"feature.EnableSkipEmittingMessageOnFlush",
	"feature.EnableRemoveEmptySourceAttributions",
	"feature.EnableRemoveStreamingMode",
}

var copilotM365AllowedTypes = []string{
	"Chat", "Suggestion", "InternalSearchQuery", "Disengaged",
	"InternalLoaderMessage", "Progress", "GeneratedCode", "RenderCardRequest",
	"AdsQuery", "SemanticSerp", "GenerateContentQuery", "GenerateGraphicArt",
	"SearchQuery", "ConfirmationCard", "AuthError", "DeveloperLogs",
	"TriggerPlugin", "HintInvocation", "MemoryUpdate", "EndOfRequest",
	"TriggerConfirmation", "ResumeInvokeAction", "ResumeUserInputRequest",
	"TriggerUserInputRequest", "EscapeHatch", "TriggerPluginAuth",
	"ResumePluginAuth", "SideBySide", "ReferencesListComplete",
	"SwitchRespondingEndpoint",
}

var copilotM365DefaultOptionSets = []string{
	"search_result_progress_messages_with_search_queries",
	"update_textdoc_response_after_streaming",
	"deepleo_networking_timeout_10minutes_canmore", "cwc_flux_image",
	"cwc_code_interpreter", "cwc_code_interpreter_amsfix", "cwcfluxgptv",
	"flux_v3_gptv_enable_upload_multi_image_in_turn_wo_ch", "gptvnorm2048",
	"cwc_code_interpreter_citation_fix", "code_interpreter_interactive_charts",
	"cwc_code_interpreter_interactive_charts_inline_image",
	"code_interpreter_matplotlib_patching", "cwc_fileupload_odb",
	"update_memory_plugin", "add_custom_instructions", "cwc_flux_v3",
	"flux_v3_progress_messages", "enable_batch_token_processing",
	"enable_gg_gpt", "async_client_interaction", "flux_v3_references",
	"flux_v3_references_entities", "flux_v3_references_ci",
	"add_filestore_filetype",
	"cwc_code_interpreter_citation_sourceannotations",
	"cdxcwc_code_interpreter_hallucinated_url_filter",
	"flux_v3_image_gen_enable_dimensions",
	"flux_v3_image_gen_enable_non_watermarked_storage",
	"flux_v3_image_gen_enable_icon_dimensions",
	"flux_v3_image_gen_enable_system_text_with_params",
	"flux_v3_image_gen_enable_designer_dimensions_meta_prompting_in_system_prompts",
	"flux_v3_image_gen_enable_story", "rich_responses",
}

var copilotM365EnterpriseOptionSets = []string{
	"enterprise_flux_image", "enterprise_flux_web", "enterprise_flux_work",
	"enterprise_toolbox_with_skdsstore", "enterprise_pagination_support",
	"enterprise_flux_work_code_interpreter",
	"enterprise_code_interpreter_citation_fix",
	"bizchat_enable_federated_connectors", "at_mention_plugins_enable",
}

type copilotM365Profile struct {
	tone        string
	scenario    string
	licenseType string
}

// copilotM365DocumentedModels maps registry model ids to tone/scenario/
// license. Registration does not assert account entitlement; Microsoft
// decides, and a licence refusal surfaces as an upstream error.
var copilotM365DocumentedModels = map[string]copilotM365Profile{
	"m365-copilot":               {"Magic", "OfficeWebIncludedCopilot", "Starter"},
	"auto":                       {"Magic", "OfficeWebIncludedCopilot", "Starter"},
	"quick":                      {"Gpt_5_5_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"think-deeper":               {"Gpt_5_5_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"claude":                     {"Claude_Sonnet", "OfficeWebIncludedCopilot", "Starter"},
	"claude-sonnet":              {"Claude_Sonnet", "OfficeWebIncludedCopilot", "Starter"},
	"claude-sonnet-4.5":          {"Claude_Sonnet", "OfficeWebIncludedCopilot", "Starter"},
	"claude-sonnet-4.6":          {"Claude_Sonnet", "OfficeWebIncludedCopilot", "Starter"},
	"claude-sonnet-5.5":          {"Claude_Sonnet", "OfficeWebPaidCopilot", "Premium"},
	"claude-sonnet-5":            {"Claude_Sonnet_5", "OfficeWebPaidCopilot", "Premium"},
	"claude-sonnet-think-deeper": {"Claude_Sonnet_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"claude-opus":                {"Claude_Opus", "OfficeWebPaidCopilot", "Premium"},
	"claude-opus-5":              {"Claude_Opus", "OfficeWebPaidCopilot", "Premium"},
	"claude-opus-5.5":            {"Claude_Opus", "OfficeWebPaidCopilot", "Premium"},
	"claude-opus-4.8":            {"Claude_Opus", "OfficeWebIncludedCopilot", "Starter"},
	"claude-opus-4.5":            {"Claude_Opus", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.5":                    {"Gpt_5_5_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.5-quick":              {"Gpt_5_5_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.5-think-deeper":       {"Gpt_5_5_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.6":                    {"Gpt_5_6_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.6-quick":              {"Gpt_5_6_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.6-think-deeper":       {"Gpt_5_6_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-6-think-deeper":         {"Gpt_6_Reasoning", "OfficeWebPaidCopilot", "Premium"},
	"gpt-6-sol":                  {"Gpt_6_Sol_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-6.1-sol":                {"Gpt_61_Sol_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.4":                    {"Gpt_5_4_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.4-think-deeper":       {"Gpt_5_4_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.4-quick":              {"Gpt_5_4_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.3":                    {"Gpt_5_3_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.3-quick":              {"Gpt_5_3_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.3-think-deeper":       {"Gpt_5_3_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.2":                    {"Gpt_5_2_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.2-quick":              {"Gpt_5_2_Chat", "OfficeWebIncludedCopilot", "Starter"},
	"gpt-5.2-think-deeper":       {"Gpt_5_2_Reasoning", "OfficeWebIncludedCopilot", "Starter"},
}

// Legacy ids select only the tone; scenario/license stay on the tier route.
var copilotM365LegacyTones = map[string]string{
	"copilot-m365-claude-opus":       "Claude_Opus",
	"copilot-m365-gpt-5-6-reasoning": "Gpt_5_6_Reasoning",
	"copilot-m365-gpt-5-5-chat":      "Gpt_5_5_Chat",
}

type copilotM365Credential struct {
	accessToken  string
	refreshToken string
	rotated      bool
	chathubPath  string
	host         string
	tier         string
	scenario     string
	licenseType  string
	agent        string
	isEdu        string
	variants     string
}

func copilotM365UUID() string {
	id := randomID()
	return id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-8" + id[17:20] + "-" + id[20:]
}

var copilotM365TrustedHost = regexp.MustCompile(
	`(?i)^(?:(?:[a-z0-9-]+\.)*(?:m365\.cloud\.microsoft|copilot\.microsoft\.com|substrate\.office\.com)|substrate\.svc\.cloud\.microsoft)$`)

func copilotM365ParseCredential(secret string) copilotM365Credential {
	cred := copilotM365Credential{host: copilotM365Host}
	raw := strings.TrimSpace(secret)
	var apply func(data map[string]any)
	apply = func(data map[string]any) {
		get := func(keys ...string) string {
			for _, key := range keys {
				if value, ok := data[key].(string); ok && strings.TrimSpace(value) != "" {
					return strings.TrimSpace(value)
				}
			}
			return ""
		}
		if v := get("access_token", "accessToken", "token"); v != "" {
			cred.accessToken = v
		}
		if v := get("refresh_token", "refreshToken"); v != "" {
			cred.refreshToken = v
		}
		if v := get("chathubPath", "userTenant"); v != "" {
			cred.chathubPath = v
		}
		if v := get("host"); v != "" {
			cred.host = v
		}
		if v := get("tier"); v != "" {
			cred.tier = v
		}
		if v := get("scenario"); v != "" {
			cred.scenario = v
		}
		if v := get("licenseType"); v != "" {
			cred.licenseType = v
		}
		if v := get("agent"); v != "" {
			cred.agent = v
		}
		if v := get("isEdu"); v != "" {
			cred.isEdu = v
		}
		if v := get("variants"); v != "" {
			cred.variants = v
		}
		if nested, ok := data["providerSpecificData"].(map[string]any); ok {
			apply(nested)
		}
	}
	switch {
	case strings.HasPrefix(raw, "{"):
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			apply(doc)
		}
	case strings.Contains(raw, "://"):
		// A pasted Chathub WebSocket URL carries token, path and host.
		if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "wss" &&
			copilotM365TrustedHost.MatchString(parsed.Hostname()) &&
			strings.HasPrefix(parsed.Path, "/m365Copilot/Chathub/") {
			cred.accessToken = parsed.Query().Get("access_token")
			cred.chathubPath = strings.TrimPrefix(parsed.Path, "/m365Copilot/Chathub/")
			cred.host = parsed.Hostname()
		}
	case strings.Contains(raw, "="):
		// access_token=...;chathubPath=<oid>@<tid> pasted pair.
		data := map[string]any{}
		for _, segment := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == '\n' }) {
			if key, value, ok := strings.Cut(segment, "="); ok {
				data[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
		apply(data)
	default:
		cred.accessToken = strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))
	}
	cred.accessToken = strings.TrimSpace(strings.TrimPrefix(cred.accessToken, "Bearer "))
	if cred.chathubPath == "" {
		claims := copilotM365JWTClaims(cred.accessToken)
		oid, _ := claims["oid"].(string)
		tid, _ := claims["tid"].(string)
		if copilotM365IsGUID(oid) && copilotM365IsGUID(tid) {
			cred.chathubPath = oid + "@" + tid
		}
	}
	return cred
}

func copilotM365IsGUID(value string) bool {
	return regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(value)
}

// copilotM365JWTClaims decodes a JWT payload without verification; exp/tid
// are routing hints only, never authorization.
func copilotM365JWTClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	return claims
}

func copilotM365TokenNeedsRefresh(token string) bool {
	if token == "" {
		return true
	}
	claims := copilotM365JWTClaims(token)
	exp, ok := claims["exp"].(float64)
	if !ok {
		return true
	}
	return int64(exp) <= time.Now().Unix()+300
}

func copilotM365Refresh(ctx context.Context, cred *copilotM365Credential) error {
	tid := "common"
	if claims := copilotM365JWTClaims(cred.accessToken); claims != nil {
		if value, ok := claims["tid"].(string); ok && copilotM365IsGUID(value) {
			tid = value
		}
	}
	form := url.Values{
		"client_id":     {copilotM365OAuthClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {cred.refreshToken},
		"scope":         {copilotM365OAuthScope},
	}
	endpoint := "https://login.microsoftonline.com/" + tid + "/oauth2/v2.0/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("copilot m365 credential refresh failed — reconnect this account")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	token, _ := doc["access_token"].(string)
	if resp.StatusCode >= 400 || token == "" {
		// Only the OAuth error code is surfaced; bodies can echo credentials.
		code, _ := doc["error"].(string)
		if code == "" {
			code = "refresh_failed"
		}
		return fmt.Errorf("copilot m365 credential refresh failed (%s) — reconnect this account", code)
	}
	cred.accessToken = token
	if rotated, ok := doc["refresh_token"].(string); ok && rotated != "" && rotated != cred.refreshToken {
		// Rotated: Chat() returns this as Result.UpdatedSecret and the
		// HTTP layer persists it back to the stored account.
		cred.refreshToken = rotated
		cred.rotated = true
	}
	if cred.chathubPath == "" {
		claims := copilotM365JWTClaims(token)
		oid, _ := claims["oid"].(string)
		tenant, _ := claims["tid"].(string)
		if copilotM365IsGUID(oid) && copilotM365IsGUID(tenant) {
			cred.chathubPath = oid + "@" + tenant
		}
	}
	return nil
}

func copilotM365Prompt(body []byte) string {
	var doc struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &doc)
	var parts []string
	for _, message := range doc.Messages {
		role := strings.TrimSpace(message.Role)
		if role == "" {
			role = "user"
		}
		content := messageText(message.Content)
		item := "[" + role
		if role == "tool" {
			item += " result id=" + message.ToolCallID
		}
		item += "]\n" + content
		if len(message.ToolCalls) > 0 && string(message.ToolCalls) != "null" {
			item += "\n[assistant tool_calls]\n" + string(message.ToolCalls)
		}
		if content != "" || len(message.ToolCalls) > 0 {
			parts = append(parts, item)
		}
	}
	return strings.Join(parts, "\n\n")
}

func copilotM365ResolveProfile(model string, cred copilotM365Credential) (copilotM365Profile, string, string, []string) {
	model = strings.TrimSpace(model)
	for _, prefix := range []string{"copilot-m365-web/", "m365copilot/"} {
		model = strings.TrimPrefix(model, prefix)
	}
	if model == "" {
		model = "copilot-m365"
	}
	tier := strings.ToLower(cred.tier)
	if tier == "work" {
		tier = "enterprise"
	}
	// Tier route defaults (individual consumer unless edu/enterprise).
	scenario, license, agent, isEdu := "OfficeWebPaidConsumerCopilot", "Starter", "web", "false"
	optionSets := copilotM365DefaultOptionSets
	switch tier {
	case "enterprise":
		scenario, license, agent = "officeweb", "Premium", "work"
		optionSets = copilotM365EnterpriseOptionSets
	case "edu", "included":
		scenario, isEdu = "OfficeWebIncludedCopilot", "true"
	}
	profile := copilotM365Profile{tone: "Magic", scenario: scenario, licenseType: license}
	if documented, ok := copilotM365DocumentedModels[model]; ok {
		profile = documented
	} else if tone, ok := copilotM365LegacyTones[model]; ok {
		profile.tone = tone
	}
	if cred.scenario != "" {
		profile.scenario = cred.scenario
	}
	if cred.licenseType != "" {
		profile.licenseType = cred.licenseType
	}
	if cred.agent != "" {
		agent = cred.agent
	}
	if cred.isEdu != "" {
		isEdu = cred.isEdu
	}
	return profile, agent, isEdu, optionSets
}

func copilotM365Web(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	status, text, _, err := copilotM365WebUpdated(ctx, model, secret, body)
	return status, text, err
}

// copilotM365WebUpdated also returns the rotated credential JSON when the
// refresh redeemed a new refresh_token, so the caller can persist it.

// copilotM365UpdatedSecret renders the credential to persist after a refresh rotation,
// or "" when nothing rotated.
func copilotM365UpdatedSecret(cred copilotM365Credential) string {
	if !cred.rotated {
		return ""
	}
	doc := map[string]string{
		"access_token":  cred.accessToken,
		"refresh_token": cred.refreshToken,
		"chathubPath":   cred.chathubPath,
		"host":          cred.host,
	}
	for key, value := range map[string]string{
		"tier": cred.tier, "scenario": cred.scenario, "licenseType": cred.licenseType,
		"agent": cred.agent, "isEdu": cred.isEdu, "variants": cred.variants,
	} {
		if value != "" {
			doc[key] = value
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	return string(raw)
}

func copilotM365WebUpdated(ctx context.Context, model, secret string, body []byte) (int, string, string, error) {
	if strings.TrimSpace(secret) == "" {
		return http.StatusUnauthorized, "", "", fmt.Errorf(
			"copilot m365 web needs the access_token from the m365.cloud.microsoft Chathub WebSocket URL (paste the whole wss:// URL, or JSON with access_token and chathubPath)")
	}
	cred := copilotM365ParseCredential(secret)
	if cred.refreshToken != "" && copilotM365TokenNeedsRefresh(cred.accessToken) {
		if err := copilotM365Refresh(ctx, &cred); err != nil {
			return http.StatusUnauthorized, "", "", err
		}
	}
	if cred.accessToken == "" {
		return http.StatusUnauthorized, "", "", fmt.Errorf(
			"copilot m365 web needs an access_token, not cookies: open m365.cloud.microsoft/chat, copy the wss://substrate.office.com/m365Copilot/Chathub/... URL from DevTools Network (it carries access_token), and paste that")
	}
	if !regexp.MustCompile(`^[\w.-]+@[\w.-]+$`).MatchString(cred.chathubPath) {
		return http.StatusUnauthorized, "", "", fmt.Errorf(
			"copilot m365 web needs the Chathub path: paste the whole wss://substrate.office.com/m365Copilot/Chathub/<user-oid>@<tenant-id>?access_token=... URL, or JSON {\"access_token\":...,\"chathubPath\":\"<user-oid>@<tenant-id>\"}")
	}
	if !copilotM365TrustedHost.MatchString(cred.host) {
		return http.StatusBadRequest, "", "", fmt.Errorf("copilot m365 web: untrusted Chathub host %q", cred.host)
	}
	prompt := copilotM365Prompt(body)
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", "", fmt.Errorf("copilot m365 web needs a user message")
	}
	if len(prompt) > copilotM365MaxText {
		return http.StatusBadRequest, "", "", fmt.Errorf("copilot m365 web input exceeded the size limit")
	}
	profile, agent, isEdu, optionSets := copilotM365ResolveProfile(model, cred)

	// One retry in a fresh conversation for a content-less InternalError,
	// which Copilot drops and tends to keep dropping in that conversation.
	text, status, err := copilotM365Turn(ctx, cred, profile, agent, isEdu, optionSets, prompt)
	if err != nil && status == http.StatusBadGateway && text == "" &&
		strings.Contains(err.Error(), "could not complete the turn") {
		text, status, err = copilotM365Turn(ctx, cred, profile, agent, isEdu, optionSets, prompt)
	}
	if err != nil {
		return status, "", copilotM365UpdatedSecret(cred), err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", copilotM365UpdatedSecret(cred), fmt.Errorf(
			"copilot m365 web turn completed with no content in any known frame shape")
	}
	return http.StatusOK, text, copilotM365UpdatedSecret(cred), nil
}

func copilotM365Turn(ctx context.Context, cred copilotM365Credential,
	profile copilotM365Profile, agent, isEdu string, optionSets []string,
	prompt string) (string, int, error) {
	sessionKey := randomID()
	sessionID := copilotM365UUID()
	conversationID := copilotM365UUID()
	variants := cred.variants
	if variants == "" {
		variants = strings.Join(copilotM365Variants, ",")
	}
	query := url.Values{
		"chatsessionid":               {sessionKey},
		"XRoutingParameterSessionKey": {sessionKey},
		"clientrequestid":             {sessionKey},
		"X-SessionId":                 {sessionID},
		"ConversationId":              {conversationID},
		"access_token":                {cred.accessToken},
		"variants":                    {variants},
		"source":                      {"officeweb"},
		"product":                     {"Office"},
		"agentHost":                   {"Bizchat.FullScreen"},
		"licenseType":                 {profile.licenseType},
		"isEdu":                       {isEdu},
		"agent":                       {agent},
		"scenario":                    {profile.scenario},
		"disableMemory":               {"1"},
	}
	wsURL := "wss://" + cred.host + "/m365Copilot/Chathub/" + cred.chathubPath + "?" + query.Encode()
	if copilotM365WSURL != "" {
		if override, err := url.Parse(copilotM365WSURL); err == nil && override.Host != "" {
			parsed, _ := url.Parse(wsURL)
			parsed.Scheme = override.Scheme
			parsed.Host = override.Host
			wsURL = parsed.String()
		}
	}
	headers := http.Header{
		"Origin":                        {"https://m365.cloud.microsoft"},
		"User-Agent":                    {copilotM365UserAgent},
		"X-Routingparameter-Sessionkey": {conversationID},
	}
	turnCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	conn, err := wsBDial(turnCtx, wsURL, headers)
	if err != nil {
		var handshake *wsBHandshakeError
		if errors.As(err, &handshake) {
			switch handshake.Status {
			case http.StatusUnauthorized, http.StatusForbidden:
				return "", http.StatusUnauthorized, fmt.Errorf(
					"copilot m365 web rejected the sign-in (HTTP %d) — the access_token is expired or revoked; copy a fresh Chathub URL from m365.cloud.microsoft", handshake.Status)
			case http.StatusTooManyRequests:
				return "", http.StatusTooManyRequests, fmt.Errorf("copilot m365 web request throttled (HTTP 429)")
			default:
				return "", http.StatusBadGateway, fmt.Errorf(
					"copilot m365 web handshake failed (HTTP %d)", handshake.Status)
			}
		}
		return "", http.StatusBadGateway, fmt.Errorf("copilot m365 web connection failed")
	}
	defer conn.wsBClose()
	// A cancelled turn unblocks the pending read by closing the socket.
	stop := context.AfterFunc(turnCtx, func() { conn.conn.Close() })
	defer stop()

	const separator = "\x1e"
	if err := conn.wsBWriteText([]byte(`{"protocol":"json","version":1}` + separator)); err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("copilot m365 web connection failed")
	}
	composer := &copilotM365Composer{messages: map[string]string{}, blocked: map[string]bool{}}
	emitter := &cumulativeEmitter{ctx: ctx}
	handshakeDone := false
	pending := ""
	for {
		message, err := conn.wsBReadMessage(120 * time.Second)
		if err != nil {
			if turnCtx.Err() != nil {
				return "", http.StatusGatewayTimeout, fmt.Errorf("copilot m365 web turn timed out or was cancelled")
			}
			return "", http.StatusBadGateway, fmt.Errorf(
				"copilot m365 web connection closed before completion")
		}
		pending += string(message)
		for {
			index := strings.Index(pending, separator)
			if index < 0 {
				break
			}
			rawFrame := strings.TrimSpace(pending[:index])
			pending = pending[index+1:]
			if rawFrame == "" {
				continue
			}
			var frame map[string]any
			if json.Unmarshal([]byte(rawFrame), &frame) != nil {
				return "", http.StatusBadGateway, fmt.Errorf("copilot m365 web protocol error")
			}
			if !handshakeDone {
				if len(frame) != 0 {
					return "", http.StatusBadGateway, fmt.Errorf("copilot m365 web handshake failed")
				}
				handshakeDone = true
				invocation := copilotM365Invocation(profile, optionSets, prompt,
					sessionID, sessionKey, conversationID)
				metrics := `{"arguments":[{"Timestamps":{"ConnectionEstablished":"","ConnectionStart":"","UserInputStart":"","UserInputSubmit":""}}],"target":"Metrics","type":1}`
				// The Metrics frame must ride in the same socket write or the
				// invocation is silently dropped.
				if err := conn.wsBWriteText([]byte(invocation + separator + metrics + separator)); err != nil {
					return "", http.StatusBadGateway, fmt.Errorf("copilot m365 web connection failed")
				}
				continue
			}
			frameType := intFrom(frame["type"])
			if status, turnErr := copilotM365FrameError(frame); turnErr != nil {
				return composer.copilotM365Text(), status, turnErr
			}
			switch frameType {
			case 6: // SignalR keepalive ping
				_ = conn.wsBWriteText([]byte(`{"type":6}` + separator))
			case 1:
				if frame["target"] == "update" {
					if args, ok := frame["arguments"].([]any); ok && len(args) > 0 {
						if arg, ok := args[0].(map[string]any); ok {
							composer.copilotM365Consume(arg)
							emitter.emit(composer.copilotM365Text())
						}
					}
				}
			case 2, 3:
				if frameType == 2 {
					composer.copilotM365ConsumeFinal(frame)
				}
				return composer.copilotM365Text(), http.StatusOK, nil
			default:
				return composer.copilotM365Text(), http.StatusBadGateway,
					fmt.Errorf("copilot m365 web protocol error (frame type %d)", frameType)
			}
		}
	}
}

func copilotM365Invocation(profile copilotM365Profile, optionSets []string,
	prompt, sessionID, requestID, conversationID string) string {
	clientInfo := map[string]any{
		"clientAppName": "Office", "clientPlatform": "mcmcopilot-web",
		"clientEntrypoint": "mcmcopilot-officeweb", "clientSessionId": sessionID,
		"ProductCategory": "Chat", "clientAppType": "Web",
		"productEntryPoint": "ChatPanel", "deviceOS": "Windows",
		"deviceType": "Desktop", "clientPlatformVersion": "10",
	}
	traceID := copilotM365UUID()
	invocation := map[string]any{
		"type": 4, "target": "chat", "invocationId": "0",
		"arguments": []any{map[string]any{
			"allowedMessageTypes":      copilotM365AllowedTypes,
			"clientCorrelationId":      traceID,
			"clientInfo":               clientInfo,
			"conversationId":           conversationID,
			"extraExtensionParameters": map[string]any{},
			"isStartOfSession":         true,
			"message": map[string]any{
				"adaptiveCards": []any{}, "attachments": nil, "author": "user",
				"clientInfo": clientInfo, "clientPreferences": map[string]any{},
				"connectedFederatedConnections": []string{"dummyId"},
				"entityAnnotationTypes":         []string{"People", "File", "Event", "Email", "TeamsMessage"},
				"experienceType":                "Default", "inputMethod": "Keyboard",
				"locale":       "en-us",
				"locationInfo": map[string]any{"timeZone": "UTC", "timeZoneOffset": 0},
				"messageType":  "Chat", "requestId": requestID, "text": prompt,
			},
			"isSbsSupported": true, "options": map[string]any{},
			"optionsSets":               optionSets,
			"plugins":                   []any{map[string]any{"Id": "BingWebSearch", "Source": "BuiltIn"}},
			"productThreadType":         "Office",
			"renderReferencesBehindEOS": true,
			"sessionId":                 sessionID,
			"sliceIds":                  []any{},
			"source":                    "officeweb",
			"streamingMode":             "ConciseWithPadding",
			"threadLevelGptId":          map[string]any{},
			"tone":                      profile.tone,
			"toolChoice":                nil,
			"traceId":                   traceID,
			"disconnectBehavior":        "continue",
		}},
	}
	raw, _ := json.Marshal(invocation)
	return string(raw)
}

// copilotM365FrameError maps terminal result/error frames to status+error.
func copilotM365FrameError(frame map[string]any) (int, error) {
	frameType := intFrom(frame["type"])
	if frameType == 7 {
		return http.StatusBadGateway, fmt.Errorf("copilot m365 web turn failed")
	}
	if frameType == 3 {
		if rawErr, ok := frame["error"]; ok && rawErr != nil && rawErr != "" {
			return http.StatusBadGateway, fmt.Errorf("copilot m365 web turn failed")
		}
		return 0, nil
	}
	// Disengaged (safety refusal) can ride on update or final frames.
	var containers []map[string]any
	if frameType == 1 {
		if args, ok := frame["arguments"].([]any); ok {
			for _, arg := range args {
				if mapped, ok := arg.(map[string]any); ok {
					containers = append(containers, mapped)
				}
			}
		}
	}
	item := copilotM365FinalItem(frame)
	if frameType == 2 && item != nil {
		containers = append(containers, item)
	}
	for _, container := range containers {
		messages, _ := container["messages"].([]any)
		for _, rawMessage := range messages {
			message, _ := rawMessage.(map[string]any)
			if message["messageType"] == "Disengaged" {
				return http.StatusBadRequest, fmt.Errorf("copilot m365 web declined this request")
			}
			if message["messageType"] == "AuthError" {
				return http.StatusUnauthorized, fmt.Errorf(
					"copilot m365 web rejected the sign-in — copy a fresh Chathub URL from m365.cloud.microsoft")
			}
		}
	}
	if frameType != 2 {
		if rawErr, ok := frame["error"]; ok && rawErr != nil && rawErr != "" {
			return http.StatusBadGateway, fmt.Errorf("copilot m365 web turn failed")
		}
		return 0, nil
	}
	result := mapAt(item, "result")
	if result == nil {
		return http.StatusBadGateway, fmt.Errorf("copilot m365 web turn failed")
	}
	if code, _ := result["errorCode"].(string); code != "" {
		switch code {
		case "PremiumModelUnavailableForLicense", "ClaudeUnavailableForLicense",
			"ForbiddenRequest", "InvalidCopilotLicense":
			return http.StatusForbidden, fmt.Errorf(
				"copilot m365 web access denied for this model/account (%s)", code)
		case "ReasoningTurnExhausted":
			return http.StatusTooManyRequests, fmt.Errorf(
				"copilot m365 web reasoning (Think deeper) turns are used up; quick-response models may still work")
		}
	}
	switch result["value"] {
	case "Success":
		return 0, nil
	case "Throttled", "PerUserThrottled":
		return http.StatusTooManyRequests, fmt.Errorf("copilot m365 web request throttled")
	case "OutOfCredits":
		return http.StatusTooManyRequests, fmt.Errorf("copilot m365 web credits exhausted")
	case "ForbiddenRequest", "InvalidCopilotLicense":
		return http.StatusForbidden, fmt.Errorf("copilot m365 web access denied")
	case "Disengaged":
		return http.StatusBadRequest, fmt.Errorf("copilot m365 web declined this request")
	case "InternalError":
		return http.StatusBadGateway, fmt.Errorf("copilot m365 web could not complete the turn")
	default:
		return http.StatusBadGateway, fmt.Errorf("copilot m365 web turn failed")
	}
}

func copilotM365FinalItem(frame map[string]any) map[string]any {
	if item, ok := frame["item"].(map[string]any); ok {
		return item
	}
	if items, ok := frame["item"].([]any); ok && len(items) > 0 {
		if item, ok := items[0].(map[string]any); ok {
			return item
		}
	}
	if args, ok := frame["arguments"].([]any); ok && len(args) > 0 {
		if arg, ok := args[0].(map[string]any); ok {
			if item, ok := arg["item"].(map[string]any); ok {
				return item
			}
		}
	}
	return nil
}

// copilotM365Composer folds accumulated message snapshots (keyed by
// messageId) and writeAtCursor increments into the final answer text.
// Progress/search/code/reasoning messages never enter the answer.
type copilotM365Composer struct {
	order    []string
	messages map[string]string
	blocked  map[string]bool
	cursorID string
}

func (c *copilotM365Composer) copilotM365Text() string {
	var parts []string
	for _, id := range c.order {
		if text := c.messages[id]; text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (c *copilotM365Composer) copilotM365Set(id, text string) {
	if _, ok := c.messages[id]; !ok {
		c.order = append(c.order, id)
	}
	c.messages[id] = text
}

func (c *copilotM365Composer) copilotM365Consume(arg map[string]any) {
	if cursor, ok := arg["cursor"].(map[string]any); ok {
		if target, ok := cursor["j"].(string); ok {
			if match := regexp.MustCompile(`^\$\['([^']+)'\]`).FindStringSubmatch(target); match != nil {
				c.cursorID = match[1]
			}
		}
	}
	progress := false
	if messages, ok := arg["messages"].([]any); ok {
		for _, rawMessage := range messages {
			message, ok := rawMessage.(map[string]any)
			if !ok {
				continue
			}
			id, _ := message["messageId"].(string)
			if id == "" {
				id = "__anonymous__"
			}
			hidden := false
			if kind, ok := message["messageType"].(string); ok && kind != "Chat" {
				hidden = true
			}
			if message["contentOrigin"] == "ChainOfThoughtSummary" ||
				message["addToChainOfThought"] == true {
				hidden = true
			}
			switch message["contentType"] {
			case "SearchResults", "Code", "ToolCall", "EarlyProgress":
				hidden = true
			}
			if author, ok := message["author"].(string); ok && author != "bot" {
				hidden = true
			}
			if hidden {
				c.blocked[id] = true
				progress = true
				continue
			}
			if text, ok := message["text"].(string); ok && !c.blocked[id] {
				c.copilotM365Set(id, text)
			}
		}
	}
	if delta, ok := arg["writeAtCursor"].(string); ok && delta != "" {
		id := c.cursorID
		if id == "" {
			id = "__anonymous__"
		}
		if !c.blocked[id] && !(progress && c.cursorID == "") {
			c.copilotM365Set(id, c.messages[id]+delta)
		}
	}
}

func (c *copilotM365Composer) copilotM365ConsumeFinal(frame map[string]any) {
	item := copilotM365FinalItem(frame)
	if item == nil {
		return
	}
	c.copilotM365Consume(item)
	if c.copilotM365Text() == "" {
		if result := mapAt(item, "result"); result != nil {
			if message, ok := result["message"].(string); ok && message != "" {
				c.copilotM365Set("__final__", message)
			}
		}
	}
}

// ------------------------------------------------------------- devin-desktop
// Direct Devin Desktop (Codeium) Connect-protobuf chat: GetUserJwt
// preflight exchanges the imported session token/API key for a user JWT,
// then GetChatMessage streams the reply. The upstream still identifies the
// client as Windsurf; that compatibility identity stays in this transport.

const (
	devinDesktopBaseURL      = "https://server.codeium.com"
	devinDesktopAuthURL      = devinDesktopBaseURL + "/exa.auth_pb.AuthService/GetUserJwt"
	devinDesktopChatURL      = devinDesktopBaseURL + "/exa.api_server_pb.ApiServerService/GetChatMessage"
	devinDesktopVersion      = "3.6.27"
	devinDesktopExtensionVer = "1.48.2"
	devinDesktopTokenPrefix  = "devin-session-token$"
)

func devinDesktopUUID() string {
	id := randomID()
	return id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-8" + id[17:20] + "-" + id[20:]
}

func devinDesktopVersionFromEnv(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(value) {
		return value
	}
	return fallback
}

// devinDesktopToken accepts a bare imported token (with or without the
// devin-session-token$ prefix), a Bearer value, or JSON token fields.
func devinDesktopToken(secret string) string {
	token := strings.TrimSpace(accessToken(secret))
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bearer "))
	return token
}

func devinDesktopMetadata(apiKey, sessionID, userJWT string) []byte {
	var out []byte
	add := func(field int, value string) {
		if value != "" {
			out = append(out, encodeString(field, value)...)
		}
	}
	add(1, "windsurf")
	add(2, devinDesktopVersionFromEnv("DEVIN_DESKTOP_EXTENSION_VERSION", devinDesktopExtensionVer))
	add(3, apiKey)
	add(4, "en-US")
	add(7, devinDesktopVersionFromEnv("DEVIN_DESKTOP_VERSION", devinDesktopVersion))
	add(10, sessionID)
	add(12, "windsurf")
	add(21, userJWT)
	return out
}

type devinDesktopPrompt struct {
	messageID  string
	source     uint64
	text       string
	toolCalls  []devinDesktopToolCall
	toolCallID string
}

type devinDesktopToolCall struct {
	id, name, arguments string
}

func devinDesktopConvert(body []byte) (string, []devinDesktopPrompt, []byte) {
	var doc struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
				Strict      bool            `json:"strict"`
			} `json:"function"`
		} `json:"tools"`
		ToolChoice        json.RawMessage `json:"tool_choice"`
		ParallelToolCalls *bool           `json:"parallel_tool_calls"`
		ConversationID    string          `json:"conversation_id"`
	}
	_ = json.Unmarshal(body, &doc)
	var system []string
	var prompts []devinDesktopPrompt
	for _, message := range doc.Messages {
		role := strings.ToLower(strings.TrimSpace(message.Role))
		text := messageText(message.Content)
		if role == "system" || role == "developer" {
			if text != "" {
				system = append(system, text)
			}
			continue
		}
		source := uint64(1)
		switch role {
		case "assistant":
			source = 2
		case "tool":
			source = 4
		}
		prompt := devinDesktopPrompt{source: source, text: text}
		if source == 2 {
			prompt.messageID = "bot-" + devinDesktopUUID()
			for _, call := range message.ToolCalls {
				if call.Type == "function" && call.ID != "" && call.Function.Name != "" {
					prompt.toolCalls = append(prompt.toolCalls, devinDesktopToolCall{
						id: call.ID, name: call.Function.Name,
						arguments: call.Function.Arguments,
					})
				}
			}
		} else {
			prompt.messageID = devinDesktopUUID()
		}
		if source == 4 {
			prompt.toolCallID = message.ToolCallID
		}
		prompts = append(prompts, prompt)
	}
	// Tool definitions / choice ride in request fields 10-12.
	var toolFields []byte
	for _, tool := range doc.Tools {
		if tool.Type != "function" || tool.Function.Name == "" {
			continue
		}
		params := string(tool.Function.Parameters)
		if params == "" || params == "null" {
			params = "{}"
		}
		definition := encodeString(1, tool.Function.Name)
		if tool.Function.Description != "" {
			definition = append(definition, encodeString(2, tool.Function.Description)...)
		}
		definition = append(definition, encodeString(3, params)...)
		if tool.Function.Strict {
			definition = append(definition, encodeVarintField(12, 1)...)
		}
		toolFields = append(toolFields, encodeBytes(10, definition)...)
	}
	if doc.ParallelToolCalls != nil && !*doc.ParallelToolCalls {
		toolFields = append(toolFields, encodeVarintField(11, 1)...)
	}
	if len(doc.ToolChoice) > 0 {
		var choice string
		if json.Unmarshal(doc.ToolChoice, &choice) == nil {
			if choice == "auto" || choice == "none" || choice == "required" {
				toolFields = append(toolFields, encodeMessage(12, encodeString(1, choice))...)
			}
		} else {
			var named struct {
				Type     string `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			}
			if json.Unmarshal(doc.ToolChoice, &named) == nil &&
				named.Type == "function" && named.Function.Name != "" {
				toolFields = append(toolFields,
					encodeMessage(12, encodeString(2, named.Function.Name))...)
			}
		}
	}
	_ = doc.ConversationID
	return strings.Join(system, "\n\n"), prompts, toolFields
}

func devinDesktopCascadeID(body []byte) string {
	var doc struct {
		ConversationID string `json:"conversation_id"`
	}
	_ = json.Unmarshal(body, &doc)
	if doc.ConversationID != "" {
		return doc.ConversationID
	}
	return devinDesktopUUID()
}

func devinDesktopWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	apiKey := devinDesktopToken(secret)
	if apiKey == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"devin desktop needs an imported Devin session token/API key (paste the token from the Devin CLI/Desktop sign-in, with or without the %s prefix)", devinDesktopTokenPrefix)
	}
	modelID := strings.TrimSpace(model)
	modelID = strings.TrimPrefix(modelID, "devin-desktop/")
	if modelID == "" {
		modelID = "adaptive"
	}
	system, prompts, toolFields := devinDesktopConvert(body)
	hasUser := false
	for _, prompt := range prompts {
		if prompt.source == 1 && strings.TrimSpace(prompt.text) != "" {
			hasUser = true
		}
	}
	if !hasUser {
		return http.StatusBadRequest, "", fmt.Errorf("devin desktop needs a user message")
	}
	sessionID := devinDesktopUUID()

	// GetUserJwt preflight: raw protobuf (field 1 = Metadata), no envelope.
	authBody := encodeBytes(1, devinDesktopMetadata(apiKey, sessionID, ""))
	authReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		devinDesktopAuthURL, bytes.NewReader(authBody))
	if err != nil {
		return 0, "", err
	}
	authReq.Header.Set("Content-Type", "application/proto")
	authReq.Header.Set("Accept", "*/*")
	authReq.Header.Set("Connect-Protocol-Version", "1")
	authResp, err := httpClient().Do(authReq)
	if err != nil {
		return 0, "", fmt.Errorf("devin desktop authentication failed: %v", err)
	}
	authRaw, _ := io.ReadAll(io.LimitReader(authResp.Body, 1<<20))
	authResp.Body.Close()
	if authResp.StatusCode >= 400 {
		if authResp.StatusCode == http.StatusUnauthorized ||
			authResp.StatusCode == http.StatusForbidden {
			return authResp.StatusCode, "", fmt.Errorf(
				"devin desktop authentication returned HTTP %d: session token expired or invalid — sign in again and re-paste the imported token", authResp.StatusCode)
		}
		return authResp.StatusCode, "", fmt.Errorf(
			"devin desktop authentication returned HTTP %d: %s", authResp.StatusCode, clip(authRaw))
	}
	userJWT := ""
	for _, field := range decodeFields(authRaw) {
		if field.num == 1 && field.wire == wtLen {
			userJWT = string(field.b)
		}
		// Field 2 (custom_api_server_url) is deliberately not followed: an
		// unchecked credential-derived URL would be an SSRF path.
	}
	if userJWT == "" {
		return http.StatusBadGateway, "", fmt.Errorf(
			"devin desktop authentication returned an empty user JWT")
	}

	var request []byte
	request = append(request, encodeBytes(1,
		devinDesktopMetadata(apiKey, sessionID, userJWT))...)
	if system != "" {
		request = append(request, encodeString(2, system)...)
	}
	for _, prompt := range prompts {
		var encoded []byte
		encoded = append(encoded, encodeString(1, prompt.messageID)...)
		encoded = append(encoded, encodeVarintField(2, prompt.source)...)
		if prompt.text != "" {
			encoded = append(encoded, encodeString(3, prompt.text)...)
		}
		for _, call := range prompt.toolCalls {
			encoded = append(encoded, encodeMessage(6,
				encodeString(1, call.id),
				encodeString(2, call.name),
				encodeString(3, call.arguments))...)
		}
		if prompt.toolCallID != "" {
			encoded = append(encoded, encodeString(7, prompt.toolCallID)...)
		}
		request = append(request, encodeBytes(3, encoded)...)
	}
	request = append(request, encodeVarintField(7, 5)...) // cascade request type
	request = append(request, toolFields...)
	request = append(request, encodeString(14, modelID)...)
	request = append(request, encodeString(16, devinDesktopCascadeID(body))...)
	request = append(request, encodeString(21, modelID)...)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		devinDesktopChatURL, bytes.NewReader(wrapConnect(request)))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/connect+proto")
	req.Header.Set("Accept", "application/connect+proto")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Connect-Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", "windsurf/"+
		devinDesktopVersionFromEnv("DEVIN_DESKTOP_VERSION", devinDesktopVersion))
	resp, err := httpClient().Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("devin desktop upstream connection failed: %v", err)
	}
	defer resp.Body.Close()
	raw := streamChunks(ctx, resp.Body, resp.StatusCode, 16<<20, func(acc []byte) string {
		t, _, _, _ := devinDesktopParseStream(acc)
		return t
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf(
			"devin desktop upstream returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	text, toolCalls, status, err := devinDesktopParseStream(raw)
	if err != nil {
		return status, "", err
	}
	if strings.TrimSpace(text) == "" {
		if len(toolCalls) > 0 {
			// Text-only executor surface: surface the calls rather than
			// faking an empty success. The lead should wire tool_calls.
			var lines []string
			for _, call := range toolCalls {
				lines = append(lines, fmt.Sprintf("tool_call %s %s", call.name, call.arguments))
			}
			return resp.StatusCode, strings.Join(lines, "\n"), nil
		}
		return http.StatusBadGateway, "", fmt.Errorf("devin desktop returned no assistant text")
	}
	return resp.StatusCode, text, nil
}

func devinDesktopParseStream(raw []byte) (string, []devinDesktopToolCall, int, error) {
	var text strings.Builder
	var toolCalls []devinDesktopToolCall
	sawEnd := false
	for len(raw) >= 5 {
		flags := raw[0]
		length := int(raw[1])<<24 | int(raw[2])<<16 | int(raw[3])<<8 | int(raw[4])
		if length < 0 || 5+length > len(raw) {
			return "", nil, http.StatusBadGateway,
				fmt.Errorf("devin desktop connect frame is truncated")
		}
		payload := raw[5 : 5+length]
		raw = raw[5+length:]
		if flags&^0x03 != 0 {
			return "", nil, http.StatusBadGateway,
				fmt.Errorf("devin desktop connect frame has invalid flags")
		}
		if flags&0x01 != 0 {
			plain, err := gunzip(payload)
			if err != nil {
				return "", nil, http.StatusBadGateway,
					fmt.Errorf("devin desktop connect frame gunzip failed")
			}
			payload = plain
		}
		if flags&0x02 != 0 { // end-stream trailer
			sawEnd = true
			var trailer struct {
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(payload, &trailer) != nil {
				return "", nil, http.StatusBadGateway,
					fmt.Errorf("devin desktop connect trailer is invalid")
			}
			if trailer.Error != nil {
				status := http.StatusBadGateway
				switch trailer.Error.Code {
				case "unauthenticated":
					status = http.StatusUnauthorized
				case "permission_denied":
					status = http.StatusForbidden
				case "resource_exhausted":
					status = http.StatusTooManyRequests
				}
				return "", nil, status, fmt.Errorf("devin desktop stream error %s: %s",
					trailer.Error.Code, clip([]byte(trailer.Error.Message)))
			}
			continue
		}
		for _, field := range decodeFields(payload) {
			switch {
			case field.num == 3 && field.wire == wtLen:
				text.Write(field.b)
			case field.num == 6 && field.wire == wtLen:
				call := devinDesktopToolCall{}
				for _, inner := range decodeFields(field.b) {
					if inner.wire != wtLen {
						continue
					}
					switch inner.num {
					case 1:
						call.id = string(inner.b)
					case 2:
						call.name = string(inner.b)
					case 3:
						call.arguments += string(inner.b)
					}
				}
				if call.id != "" || call.name != "" || call.arguments != "" {
					toolCalls = append(toolCalls, call)
				}
			}
		}
	}
	if len(raw) != 0 {
		return "", nil, http.StatusBadGateway,
			fmt.Errorf("devin desktop connect stream has trailing bytes")
	}
	if !sawEnd {
		return "", nil, http.StatusBadGateway,
			fmt.Errorf("devin desktop connect stream ended without trailers")
	}
	return text.String(), toolCalls, http.StatusOK, nil
}
