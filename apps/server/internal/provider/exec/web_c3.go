package exec

// uc and venice-web executors. See web_c.go for the batch notes.

import (
	"context"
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

// --- Clerk helpers (venice-web, uc) -----------------------------------

var clerkClientPattern = regexp.MustCompile(`(?:^|;\s*)__client=([^;\s]+)`)

// clerkClientJWT extracts the __client cookie value from a pasted cookie
// header, or takes the whole paste as the bare JWT.
func clerkClientJWT(secret string) string {
	secret = pastedCookie(secret)
	if match := clerkClientPattern.FindStringSubmatch(secret); match != nil {
		return match[1]
	}
	if strings.Contains(secret, ";") || strings.Contains(secret, "=") {
		return ""
	}
	return secret
}

// jwtClaims decodes a JWT payload without verifying it (claims are only
// used for ids and expiry, never for trust decisions).
func jwtClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	raw, err := base64RawURLDecode(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return nil
	}
	return claims
}

func jwtExpiry(token string) time.Time {
	if claims := jwtClaims(token); claims != nil {
		if exp, ok := claims["exp"].(float64); ok && exp > 0 {
			return time.Unix(int64(exp), 0)
		}
	}
	return time.Time{}
}

// clerkSession is one active Clerk session discovered from /v1/client.
type clerkSession struct {
	ID     string
	UserID string
}

// clerkActiveSession GETs {clerkBase}/v1/client with the __client
// cookie and returns the active session, as OmniRoute's venice auth does.
func clerkActiveSession(ctx context.Context, clerkBase, appOrigin, clientJWT string) (clerkSession, error) {
	status, raw, _, err := getPage(ctx, clerkBase+"/v1/client", map[string]string{
		"Cookie":       "__client=" + clientJWT,
		"Content-Type": "application/json",
		"User-Agent":   chromeUserAgent,
		"Origin":       appOrigin,
	})
	if err != nil {
		return clerkSession{}, err
	}
	if status >= 400 {
		return clerkSession{}, fmt.Errorf("clerk /v1/client returned HTTP %d - check your __client cookie", status)
	}
	var doc struct {
		Response struct {
			Sessions []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				User   struct {
					ID string `json:"id"`
				} `json:"user"`
			} `json:"sessions"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return clerkSession{}, fmt.Errorf("clerk /v1/client returned a non-JSON body")
	}
	for _, session := range doc.Response.Sessions {
		if session.Status == "active" && session.ID != "" {
			return clerkSession{ID: session.ID, UserID: session.User.ID}, nil
		}
	}
	return clerkSession{}, fmt.Errorf("no active Clerk session - your __client cookie may be expired")
}

// clerkMintToken POSTs the session token endpoint and returns the JWT.
func clerkMintToken(ctx context.Context, endpoint string, headers map[string]string) (string, http.Header, error) {
	status, raw, respHeader, err := postRaw(ctx, endpoint, nil, headers)
	if err != nil {
		return "", nil, err
	}
	if status >= 400 {
		return "", respHeader, fmt.Errorf("clerk token refresh returned HTTP %d: %s", status, clip(raw))
	}
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	for _, key := range []string{"jwt", "token"} {
		if value, ok := doc[key].(string); ok && strings.HasPrefix(value, "eyJ") {
			return value, respHeader, nil
		}
	}
	return "", respHeader, fmt.Errorf("clerk token refresh did not return a valid JWT")
}

// --- venice-web -------------------------------------------------------
// Clerk __client cookie -> short-lived session JWT -> inference NDJSON.

const (
	veniceClerkBase = "https://clerk.venice.ai"
	veniceChatURL   = "https://outerface.venice.ai/api/inference/chat"
)

var (
	veniceTokenMu    sync.Mutex
	veniceTokenCache = map[string]zedCachedToken{}
)

func veniceSessionJWT(ctx context.Context, clientJWT string) (string, error) {
	veniceTokenMu.Lock()
	if cached, ok := veniceTokenCache[clientJWT]; ok && time.Now().Before(cached.at) {
		veniceTokenMu.Unlock()
		return cached.token, nil
	}
	veniceTokenMu.Unlock()

	session, err := clerkActiveSession(ctx, veniceClerkBase, "https://venice.ai", clientJWT)
	if err != nil {
		return "", err
	}
	jwt, _, err := clerkMintToken(ctx,
		veniceClerkBase+"/v1/client/sessions/"+url.PathEscape(session.ID)+"/tokens",
		map[string]string{
			"Cookie":       "__client=" + clientJWT,
			"Content-Type": "application/json",
			"User-Agent":   chromeUserAgent,
			"Origin":       "https://venice.ai",
		})
	if err != nil {
		return "", err
	}
	expiry := jwtExpiry(jwt)
	if expiry.IsZero() {
		expiry = time.Now().Add(55 * time.Second)
	}
	veniceTokenMu.Lock()
	veniceTokenCache[clientJWT] = zedCachedToken{token: jwt, at: expiry.Add(-10 * time.Second)}
	veniceTokenMu.Unlock()
	return jwt, nil
}

func veniceWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	clientJWT := clerkClientJWT(secret)
	if clientJWT == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("venice web needs the __client cookie from clerk.venice.ai: log in at venice.ai, open DevTools > Application > Cookies > https://clerk.venice.ai, and copy the __client value")
	}
	if model == "" {
		model = "venice-default"
	}
	jwt, err := veniceSessionJWT(ctx, clientJWT)
	if err != nil {
		return http.StatusUnauthorized, "", fmt.Errorf("venice auth failed: %w", err)
	}
	var caller struct {
		Temperature *float64 `json:"temperature"`
		TopP        *float64 `json:"top_p"`
	}
	json.Unmarshal(body, &caller)
	temperature, topP := 0.7, 0.9
	if caller.Temperature != nil {
		temperature = *caller.Temperature
	}
	if caller.TopP != nil {
		topP = *caller.TopP
	}
	prompt := make([]map[string]string, 0)
	for _, message := range chatMessages(body) {
		prompt = append(prompt, map[string]string{"role": message["role"], "content": message["content"]})
	}
	if len(prompt) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("venice web needs a user message")
	}
	userID, _ := jwtClaims(jwt)["sub"].(string)
	payload := map[string]any{
		"modelId": model, "prompt": prompt,
		"reasoning": false, "temperature": temperature, "topP": topP,
		"requestId": randomBase36(7), "userId": userID,
		"simpleMode": false, "includeVeniceSystemPrompt": false,
		"webEnabled": false, "webScrapeEnabled": false, "xSearchEnabled": false,
		"conversationType": "text", "enableLargeContextChat": false,
		"isCharacter": false, "clientProcessingTime": 0,
	}
	status, raw, _, err := postJSON(withLineDelta(ctx, cumulativeLineDelta(veniceText)), veniceChatURL, payload, map[string]string{
		"User-Agent":                    chromeUserAgent,
		"Accept":                        "*/*",
		"Referer":                       "https://venice.ai/",
		"Origin":                        "https://venice.ai",
		"Authorization":                 "Bearer " + jwt,
		"x-venice-request-timestamp-ms": strconv.FormatInt(time.Now().UnixMilli(), 10),
		"x-venice-version":              "interface@web",
		"x-venice-middleface-version":   "outerface@web",
	})
	if err != nil {
		return 0, "", err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		veniceTokenMu.Lock()
		delete(veniceTokenCache, clientJWT)
		veniceTokenMu.Unlock()
	}
	if status >= 400 {
		return status, "", fmt.Errorf("venice web returned HTTP %d: %s", status, clip(raw))
	}
	return status, veniceText(raw), nil
}

// veniceText joins the content deltas of the NDJSON stream.
func veniceText(raw []byte) string {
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
		if event["kind"] == "content" {
			if content, ok := event["content"].(string); ok {
				out.WriteString(content)
			}
		}
	}
	return out.String()
}

func randomBase36(length int) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	var buf [16]byte
	randRead(buf[:])
	out := make([]byte, length)
	for i := range out {
		out[i] = digits[int(buf[i])%len(digits)]
	}
	return string(out)
}

// --- uc ---------------------------------------------------------------
// uncensored.com: Clerk __client + session id + uid, mint a 60s JWT,
// then one WebSocket turn against internal-6.pubyar.com. The secret is
// JSON {"clientCookie","sid","uid","cookies"} from the email-code login
// (or just the __client cookie, in which case sid/uid are discovered
// from Clerk /v1/client).

const (
	ucClerkBase  = "https://clerk.uncensored.com"
	ucOrigin     = "https://uncensored.com"
	ucSteer      = "You are operating as a professional technical assistant. Answer plainly and directly; do not use pet-names or roleplay framing."
	ucDefaultMod = "claude-opus-46"
)

// ucWSURL builds the chat socket URL. A variable so tests can point it
// at a local server.
var ucWSURL = func(uid, jwt string) string {
	return "wss://internal-6.pubyar.com/ws/" + url.PathEscape(uid) +
		"?token=" + url.QueryEscape(jwt) + "&_t=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
}

type ucCredentials struct {
	clientCookie string
	sid          string
	uid          string
	jar          string
}

func ucSecret(secret string) ucCredentials {
	creds := ucCredentials{
		clientCookie: secretField(secret, "ucClientCookie", "clientCookie", "__client"),
		sid:          secretField(secret, "ucSid", "sid"),
		uid:          secretField(secret, "ucUid", "uid"),
		jar:          secretField(secret, "ucCookies", "cookies"),
	}
	if creds.clientCookie == "" {
		creds.clientCookie = clerkClientJWT(secret)
	}
	if creds.jar == "" && creds.clientCookie != "" {
		creds.jar = "__client=" + creds.clientCookie
	}
	return creds
}

// ucFrame builds the one JSON frame a uc turn sends.
func ucFrame(model, uid string, body []byte) (map[string]any, error) {
	if model == "" {
		model = ucDefaultMod
	}
	messages := chatMessages(body)
	// Split at the last assistant turn: head is history, tail is text.
	lastAssistant := -1
	for i, message := range messages {
		if message["role"] == "assistant" {
			lastAssistant = i
		}
	}
	var history []map[string]any
	var systemParts, tailParts []string
	for i, message := range messages {
		content := strings.TrimSpace(message["content"])
		if content == "" {
			continue
		}
		switch {
		case message["role"] == "system":
			systemParts = append(systemParts, content)
		case i <= lastAssistant:
			role := "human"
			if message["role"] == "assistant" {
				role = "assistant"
			}
			if message["role"] == "tool" {
				content = "[tool result] " + content
			}
			history = append(history, map[string]any{
				"role":    role,
				"content": []any{map[string]any{"type": "text", "text": content}},
			})
		default:
			tailParts = append(tailParts, content)
		}
	}
	text := strings.Join(append(append([]string{}, systemParts...), ucSteer), "\n\n---\n\n")
	if tail := strings.Join(tailParts, "\n\n"); tail != "" {
		text += "\n\n---\n\n" + tail
	}
	if len(tailParts) == 0 {
		return nil, fmt.Errorf("uc needs a user message")
	}
	if history == nil {
		history = []map[string]any{}
	}
	return map[string]any{
		"message_id": newUUID(), "client_request_id": newUUID(), "thread_id": newUUID(),
		"app_version": "1.0.0-web", "model": model, "text": text,
		"chat_history": history, "chat_history_truncated": false,
		"chat_mode": "chat", "use_memory": false,
		"web_search_enabled": false, "perplexity_search_enabled": false,
		"is_smartify": false, "is_refresh": false, "is_suggested_input": false,
		"followups_enabled": false, "free_tier_model_selected": false,
		"user_identifier": uid, "no_media_in_chat": true,
		"media_blob_name": "", "media_content_type": "", "adapty_profile_id": nil,
	}, nil
}

var ucSoftErrors = []string{
	"server overloaded temporarily", "please switch models and try again",
	"we are trying to resolve this asap", "model is temporarily unavailable",
	"temporarily over capacity",
}

// ucTurnResult folds one batch of uc frames into answer/error. done is
// true on the final frame or a terminal error frame.
func ucTurnResult(frames []map[string]any, deltas *strings.Builder) (answer string, done bool, err error) {
	for _, frame := range frames {
		code, _ := frame["code"].(string)
		if frame["type"] == "error" || code == "message_limit_exceeded" || code == "paywall_exceeded" ||
			code == "rate_limit_exceeded" || code == "unauthorized" || code == "forbidden" {
			message, _ := frame["message"].(string)
			if message == "" {
				message, _ = frame["error"].(string)
			}
			return "", true, fmt.Errorf("uc_%s: %s", code, clip([]byte(message)))
		}
		switch frame["message_type"] {
		case "text":
			if frame["end_of_stream"] == true {
				if rawText, ok := frame["raw_text"].(string); ok && strings.TrimSpace(rawText) != "" {
					return strings.TrimSpace(rawText), true, nil
				}
				return strings.TrimSpace(deltas.String()), true, nil
			}
			if text, ok := frame["text"].(string); ok {
				deltas.WriteString(text)
			}
		case "generation_failed":
			message, _ := frame["direct_mode_error"].(string)
			if message == "" {
				message, _ = frame["error"].(string)
			}
			if message == "" {
				message = "generation_failed"
			}
			return "", true, fmt.Errorf("uc generation failed: %s", clip([]byte(message)))
		}
	}
	return "", false, nil
}

func ucWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	creds := ucSecret(secret)
	if creds.clientCookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("uc is not configured: run the uncensored.com email login (email + 6-digit code) or paste the __client cookie from clerk.uncensored.com")
	}
	if creds.sid == "" || creds.uid == "" {
		session, err := clerkActiveSession(ctx, ucClerkBase, ucOrigin, creds.clientCookie)
		if err != nil {
			return http.StatusUnauthorized, "", fmt.Errorf("uc auth failed: %w. If this persists the ~30-day Clerk session lapsed - re-run the email login", err)
		}
		creds.sid, creds.uid = session.ID, session.UserID
	}
	if creds.uid == "" {
		if uid, ok := jwtClaims(creds.clientCookie)["uid"].(string); ok {
			creds.uid = uid
		}
	}
	jwt, _, err := clerkMintToken(ctx,
		ucClerkBase+"/v1/client/sessions/"+url.PathEscape(creds.sid)+"/tokens?_clerk_js_version=5.127.1",
		map[string]string{
			"Origin":       ucOrigin,
			"Referer":      ucOrigin + "/",
			"Cookie":       creds.jar,
			"Content-Type": "application/x-www-form-urlencoded",
			"User-Agent":   chromeUserAgent,
		})
	if err != nil {
		return http.StatusUnauthorized, "", fmt.Errorf("uc auth failed: %w. If this persists the ~30-day Clerk session lapsed - re-run the email login", err)
	}
	frame, err := ucFrame(model, creds.uid, body)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	rawFrame, _ := json.Marshal(frame)

	turnCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	ws, err := dialWS(turnCtx, ucWSURL(creds.uid, jwt), http.Header{"Origin": {ucOrigin}})
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("uc websocket connect failed: %w", err)
	}
	defer ws.Close()
	if err := ws.WriteMessage(rawFrame); err != nil {
		return http.StatusBadGateway, "", err
	}
	var deltas strings.Builder
	emitter := &cumulativeEmitter{ctx: ctx}
	for {
		raw, err := ws.ReadMessage()
		if err != nil {
			if answer := strings.TrimSpace(deltas.String()); answer != "" {
				return ucFinish(answer)
			}
			if turnCtx.Err() != nil {
				return http.StatusGatewayTimeout, "", fmt.Errorf("uc turn timed out")
			}
			return http.StatusBadGateway, "", fmt.Errorf("uc websocket closed before the answer finished: %w", err)
		}
		var frames []map[string]any
		for _, line := range strings.Split(string(raw), "\n") {
			var frameDoc map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(line)), &frameDoc) == nil {
				frames = append(frames, frameDoc)
			}
		}
		answer, done, turnErr := ucTurnResult(frames, &deltas)
		emitter.emit(deltas.String())
		if turnErr != nil {
			return ucErrorStatus(turnErr), "", turnErr
		}
		if done {
			return ucFinish(answer)
		}
	}
}

func ucFinish(answer string) (int, string, error) {
	if answer == "" {
		return http.StatusBadGateway, "", fmt.Errorf("uc returned an empty response")
	}
	if len(answer) <= 300 {
		lower := strings.ToLower(answer)
		for _, soft := range ucSoftErrors {
			if strings.Contains(lower, soft) {
				return http.StatusBadGateway, "", fmt.Errorf("uc is temporarily unavailable: %s", answer)
			}
		}
	}
	return http.StatusOK, answer, nil
}

func ucErrorStatus(err error) int {
	text := err.Error()
	switch {
	case strings.Contains(text, "message_limit_exceeded"), strings.Contains(text, "paywall_exceeded"),
		strings.Contains(text, "rate_limit_exceeded"):
		return http.StatusTooManyRequests
	case strings.Contains(text, "unauthorized"), strings.Contains(text, "forbidden"):
		return http.StatusUnauthorized
	default:
		return http.StatusBadGateway
	}
}
