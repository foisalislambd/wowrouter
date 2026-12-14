package exec

// Web-login executors for Adapta, Blackbox, ChatPlayground and Command Code.
// Endpoints, headers and payload shapes follow OmniRoute (MIT); see
// THIRD_PARTY_NOTICES.md. Each returns the finished assistant text; upstream
// streaming bodies are collected and parsed here.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Adapta (agent.adapta.one, Clerk __client cookie -> session JWT)
// ---------------------------------------------------------------------------

const (
	adaptaAppURL    = "https://agent.adapta.one"
	adaptaClerkURL  = "https://clerk.agent.adapta.one"
	adaptaStreamURL = adaptaAppURL + "/api/chat/stream/v1"
	adaptaUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

// All registry models (adapta-one/gpt/claude/gemini/grok/deepseek/llama)
// currently map to Adapta's internal "ONE" auto model id.
const adaptaDefaultModelID = 14

type adaptaCachedSession struct {
	jwt       string
	expiresAt time.Time
}

var (
	adaptaSessionMu    sync.Mutex
	adaptaSessionCache = map[string]adaptaCachedSession{}
)

func adaptaWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	clientJWT := adaptaClientJWT(secret)
	if clientJWT == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("adapta web needs your __client cookie from clerk.agent.adapta.one (log in at agent.adapta.one, then copy the __client cookie value)")
	}
	messages := adaptaMessages(body)
	if len(messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("adapta web needs a user message")
	}
	sessionJWT, status, err := adaptaSessionJWT(ctx, clientJWT)
	if err != nil {
		return status, "", err
	}
	payload, _ := json.Marshal(map[string]any{
		"messages":  messages,
		"aiModelId": adaptaDefaultModelID,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, adaptaStreamURL, bytes.NewReader(payload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Authorization", "Bearer "+sessionJWT)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", adaptaUserAgent)
	req.Header.Set("Origin", adaptaAppURL)
	req.Header.Set("Referer", adaptaAppURL+"/agentic-chat")
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
		if delta, _ := adaptaParseStream([]byte(line)); delta != "" {
			emitDelta(ctx, delta)
		}
	})
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			adaptaEvictSession(clientJWT)
			return resp.StatusCode, "", fmt.Errorf("adapta session expired or invalid (HTTP %d) — re-paste your __client cookie from clerk.agent.adapta.one: %s", resp.StatusCode, clip(raw))
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return resp.StatusCode, "", fmt.Errorf("adapta rate limited — wait and retry: %s", clip(raw))
		}
		return resp.StatusCode, "", fmt.Errorf("adapta web returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	if adaptaLooksLikeChallenge(raw) {
		return http.StatusForbidden, "", fmt.Errorf("adapta returned a captcha/challenge page instead of a reply — open agent.adapta.one in a browser, pass the check, then re-paste your __client cookie")
	}
	text, streamErr := adaptaParseStream(raw)
	if streamErr != "" {
		return http.StatusBadGateway, "", fmt.Errorf("adapta upstream error: %s", streamErr)
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("adapta web returned an empty reply: %s", clip(raw))
	}
	return resp.StatusCode, text, nil
}

// adaptaClientJWT pulls the Clerk __client value out of whatever was pasted:
// bare value, "__client=...", a full Cookie header, a cookie-editor JSON
// array, or a JSON object carrying cookie/token fields.
func adaptaClientJWT(secret string) string {
	secret = strings.TrimSpace(secret)
	secret = strings.TrimSpace(strings.TrimPrefix(secret, "Cookie:"))
	secret = strings.TrimSpace(strings.TrimPrefix(secret, "cookie:"))
	if secret == "" {
		return ""
	}
	if strings.HasPrefix(secret, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(secret), &doc) == nil {
			for _, key := range []string{"__client", "cookie", "access_token", "accessToken", "token", "api_key", "apiKey"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					if key == "__client" {
						return strings.TrimSpace(value)
					}
					return adaptaClientJWT(value)
				}
			}
			return ""
		}
	}
	if strings.HasPrefix(secret, "[") {
		var cookies []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(secret), &cookies) == nil {
			for _, cookie := range cookies {
				if cookie.Name == "__client" {
					return cookie.Value
				}
			}
			return ""
		}
	}
	if strings.Contains(secret, ";") {
		for _, part := range strings.Split(secret, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if ok && name == "__client" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	if eq := strings.Index(secret, "="); eq > 0 && !strings.HasPrefix(secret, "eyJ") {
		return strings.TrimSpace(secret[eq+1:])
	}
	return secret
}

func adaptaSessionJWT(ctx context.Context, clientJWT string) (string, int, error) {
	key := clientJWT
	if len(key) > 32 {
		key = key[:32]
	}
	adaptaSessionMu.Lock()
	if cached, ok := adaptaSessionCache[key]; ok && time.Now().Before(cached.expiresAt.Add(-30*time.Second)) {
		adaptaSessionMu.Unlock()
		return cached.jwt, 0, nil
	}
	adaptaSessionMu.Unlock()

	// Step 1: GET clerk /v1/client -> active session id.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adaptaClerkURL+"/v1/client", nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Cookie", "__client="+clientJWT)
	req.Header.Set("User-Agent", adaptaUserAgent)
	req.Header.Set("Origin", adaptaAppURL)
	resp, err := webClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", resp.StatusCode, fmt.Errorf("adapta auth failed: Clerk /v1/client returned HTTP %d — check or re-paste your __client cookie from clerk.agent.adapta.one: %s", resp.StatusCode, clip(raw))
	}
	var clientDoc struct {
		Response struct {
			Sessions []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"sessions"`
		} `json:"response"`
	}
	sessionID := ""
	if json.Unmarshal(raw, &clientDoc) == nil {
		for _, session := range clientDoc.Response.Sessions {
			if session.Status == "active" && session.ID != "" {
				sessionID = session.ID
				break
			}
		}
	}
	if sessionID == "" {
		return "", http.StatusUnauthorized, fmt.Errorf("adapta auth failed: no active Clerk session — your __client cookie may be expired, re-paste it from clerk.agent.adapta.one")
	}

	// Step 2: POST /v1/client/sessions/{id}/tokens -> fresh session JWT.
	req, err = http.NewRequestWithContext(ctx, http.MethodPost,
		adaptaClerkURL+"/v1/client/sessions/"+url.PathEscape(sessionID)+"/tokens", nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Cookie", "__client="+clientJWT)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", adaptaUserAgent)
	req.Header.Set("Origin", adaptaAppURL)
	resp, err = webClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	raw, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", resp.StatusCode, fmt.Errorf("adapta auth failed: Clerk token refresh returned HTTP %d — re-paste your __client cookie: %s", resp.StatusCode, clip(raw))
	}
	var tokenDoc struct {
		JWT string `json:"jwt"`
	}
	if json.Unmarshal(raw, &tokenDoc) != nil || !strings.HasPrefix(tokenDoc.JWT, "eyJ") {
		return "", http.StatusBadGateway, fmt.Errorf("adapta auth failed: Clerk token refresh did not return a valid JWT")
	}
	expires := adaptaJWTExpiry(tokenDoc.JWT)
	if expires.IsZero() {
		expires = time.Now().Add(55 * time.Second)
	}
	adaptaSessionMu.Lock()
	if len(adaptaSessionCache) >= 100 {
		for old := range adaptaSessionCache {
			delete(adaptaSessionCache, old)
			break
		}
	}
	adaptaSessionCache[key] = adaptaCachedSession{jwt: tokenDoc.JWT, expiresAt: expires}
	adaptaSessionMu.Unlock()
	return tokenDoc.JWT, 0, nil
}

func adaptaEvictSession(clientJWT string) {
	key := clientJWT
	if len(key) > 32 {
		key = key[:32]
	}
	adaptaSessionMu.Lock()
	delete(adaptaSessionCache, key)
	adaptaSessionMu.Unlock()
}

func adaptaJWTExpiry(jwt string) time.Time {
	parts := strings.Split(jwt, ".")
	if len(parts) < 2 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

// adaptaMessages converts OpenAI messages to Adapta parts, folding the
// system prompt into the first user turn and keeping multi-turn history.
func adaptaMessages(body []byte) []map[string]any {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var system []string
	type turn struct{ role, text string }
	var turns []turn
	for _, message := range doc.Messages {
		text := messageText(message.Content)
		switch message.Role {
		case "system", "developer":
			if strings.TrimSpace(text) != "" {
				system = append(system, text)
			}
		case "user", "assistant":
			if strings.TrimSpace(text) != "" {
				turns = append(turns, turn{message.Role, text})
			}
		}
	}
	systemText := strings.Join(system, "\n")
	injected := false
	var out []map[string]any
	for _, t := range turns {
		text := t.text
		if !injected && systemText != "" && t.role == "user" {
			text = systemText + "\n\n" + text
			injected = true
		}
		out = append(out, map[string]any{
			"role":  t.role,
			"parts": []map[string]any{{"type": "text", "text": text}},
		})
	}
	return out
}

func adaptaParseStream(raw []byte) (text, streamErr string) {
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
		var event struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Delta string `json:"delta"`
			Error any    `json:"error"`
		}
		if json.Unmarshal([]byte(payload), &event) != nil {
			continue
		}
		switch event.Type {
		case "text-delta":
			if event.ID != "quick-response" {
				out.WriteString(event.Delta)
			}
		case "error":
			if event.Error != nil {
				streamErr = fmt.Sprint(event.Error)
			} else {
				streamErr = "stream error event"
			}
			return out.String(), streamErr
		}
	}
	return out.String(), ""
}

func adaptaLooksLikeChallenge(raw []byte) bool {
	lower := strings.ToLower(string(raw))
	for _, marker := range []string{"captcha", "cf-chl", "challenge-platform", "just a moment", "turnstile", "hcaptcha", "verify you are human"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Blackbox (app.blackbox.ai, next-auth.session-token cookie)
// ---------------------------------------------------------------------------

const (
	blackboxChatURL    = "https://app.blackbox.ai/api/chat"
	blackboxSessionURL = "https://app.blackbox.ai/api/auth/session"
	blackboxSubURL     = "https://app.blackbox.ai/api/check-subscription"
	blackboxOrigin     = "https://app.blackbox.ai"
	blackboxUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	blackboxCookieName = "next-auth.session-token"
)

type blackboxCachedSession struct {
	session      map[string]any
	subscription map[string]any
	teamAccount  string
	fetchedAt    time.Time
}

var (
	blackboxSessionMu    sync.Mutex
	blackboxSessionCache = map[string]blackboxCachedSession{}
)

func blackboxWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	cookie := blackboxCookieHeader(secret)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("blackbox web needs your next-auth.session-token cookie from app.blackbox.ai (log in, then copy that cookie value)")
	}
	chatID := randomID()[:7]
	messages := blackboxMessages(body, chatID)
	if len(messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("blackbox web needs a user message")
	}
	var requestDoc map[string]any
	_ = json.Unmarshal(body, &requestDoc)
	maxTokens := intFrom(requestDoc["max_tokens"])
	if maxTokens <= 0 {
		maxTokens = 1024
	}

	session, subscription, teamAccount := blackboxSessionData(ctx, cookie)
	isPremium := true
	if subscription != nil {
		isPremium = subscription["status"] == "PREMIUM"
	}
	var userSelectedModel any
	if model != "" {
		userSelectedModel = model
	}
	payload, _ := json.Marshal(map[string]any{
		"messages":              messages,
		"id":                    chatID,
		"previewToken":          nil,
		"userId":                nil,
		"codeModelMode":         true,
		"trendingAgentMode":     map[string]any{},
		"isMicMode":             false,
		"userSystemPrompt":      nil,
		"maxTokens":             maxTokens,
		"playgroundTopP":        nil,
		"playgroundTemperature": nil,
		"isChromeExt":           false,
		"githubToken":           "",
		"clickedAnswer2":        false,
		"clickedAnswer3":        false,
		"clickedForceWebSearch": false,
		"visitFromDelta":        false,
		"isMemoryEnabled":       false,
		"mobileClient":          false,
		"userSelectedModel":     userSelectedModel,
		"userSelectedAgent":     "VscodeAgent",
		"validated":             blackboxValidatedToken(),
		"imageGenerationMode":   false,
		"imageGenMode":          "autoMode",
		"webSearchModePrompt":   false,
		"deepSearchMode":        false,
		"promptSelection":       "",
		"domains":               nil,
		"vscodeClient":          false,
		"codeInterpreterMode":   false,
		"customProfile": map[string]any{
			"name": "", "occupation": "", "traits": []any{},
			"additionalInfo": "", "enableNewChats": false,
		},
		"webSearchModeOption": map[string]any{
			"autoMode": true, "webMode": false, "offlineMode": false,
		},
		"session":           session,
		"isPremium":         isPremium,
		"teamAccount":       teamAccount,
		"subscriptionCache": subscription,
		"beastMode":         false,
		"reasoningMode":     false,
		"designerMode":      false,
		"workspaceId":       "",
		"asyncMode":         false,
		"integrations":      map[string]any{},
		"isTaskPersistent":  false,
		"selectedElement":   nil,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, blackboxChatURL, bytes.NewReader(payload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", "text/plain, */*")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", blackboxOrigin)
	req.Header.Set("Referer", blackboxOrigin+"/chat/"+chatID)
	req.Header.Set("User-Agent", blackboxUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		lower := strings.ToLower(string(raw))
		switch {
		case resp.StatusCode == http.StatusForbidden &&
			(strings.Contains(lower, "invalid validated") || strings.Contains(lower, "validation token") || strings.Contains(lower, "invalid token")):
			return resp.StatusCode, "", fmt.Errorf("blackbox rejected the request with an invalid `validated` token (HTTP 403) — if you have the frontend `tk` value from app.blackbox.ai's Next.js bundle, set BLACKBOX_WEB_VALIDATED_TOKEN and restart: %s", clip(raw))
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return resp.StatusCode, "", fmt.Errorf("blackbox web auth failed (HTTP %d) — your app.blackbox.ai session cookie may be missing or expired, re-paste next-auth.session-token: %s", resp.StatusCode, clip(raw))
		case resp.StatusCode == http.StatusTooManyRequests:
			return resp.StatusCode, "", fmt.Errorf("blackbox web rate limited the session — wait a moment and retry: %s", clip(raw))
		default:
			return resp.StatusCode, "", fmt.Errorf("blackbox web returned HTTP %d: %s", resp.StatusCode, clip(raw))
		}
	}
	text := strings.TrimSpace(string(raw))
	if blackboxLooksLikeChallenge(text) {
		return http.StatusForbidden, "", fmt.Errorf("blackbox returned a captcha/challenge page instead of a reply — open app.blackbox.ai in a browser, pass the check, then re-paste next-auth.session-token")
	}
	// Blackbox reports some failures in-band on HTTP 200.
	lower := strings.ToLower(text)
	isSubscription := strings.Contains(lower, "not upgraded") ||
		strings.Contains(lower, "upgrade to a premium plan") ||
		strings.Contains(lower, "upgrade required") ||
		strings.Contains(lower, "please upgrade")
	switch {
	case isSubscription:
		return http.StatusPaymentRequired, "", fmt.Errorf("blackbox reports your account lacks a premium subscription — if you have a paid plan, re-paste your session cookie from app.blackbox.ai")
	case strings.Contains(lower, "please login") || strings.Contains(lower, "login required") ||
		strings.Contains(lower, "authentication required"):
		return http.StatusUnauthorized, "", fmt.Errorf("blackbox session is not authenticated — re-paste next-auth.session-token from app.blackbox.ai")
	case strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests"):
		return http.StatusTooManyRequests, "", fmt.Errorf("blackbox web rate limited the session — wait a moment and retry")
	}
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("blackbox web returned an empty reply")
	}
	return resp.StatusCode, text, nil
}

func blackboxCookieHeader(secret string) string {
	secret = strings.TrimSpace(secret)
	for _, prefix := range []string{"Bearer ", "bearer ", "Cookie:", "cookie:"} {
		secret = strings.TrimSpace(strings.TrimPrefix(secret, prefix))
	}
	if secret == "" {
		return ""
	}
	if strings.HasPrefix(secret, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(secret), &doc) == nil {
			for _, key := range []string{"cookie", "next-auth.session-token", "access_token", "accessToken", "token", "api_key", "apiKey"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					return blackboxCookieHeader(value)
				}
			}
			return ""
		}
	}
	if strings.HasPrefix(secret, "[") {
		var cookies []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(secret), &cookies) == nil {
			var parts []string
			for _, cookie := range cookies {
				if cookie.Name != "" {
					parts = append(parts, cookie.Name+"="+cookie.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	if strings.Contains(secret, "=") {
		return secret
	}
	return blackboxCookieName + "=" + secret
}

// blackboxValidatedToken mirrors OmniRoute: operator env override, else a
// random UUID (works only while Blackbox does not enforce its frontend tk).
func blackboxValidatedToken() string {
	if explicit := strings.TrimSpace(os.Getenv("BLACKBOX_WEB_VALIDATED_TOKEN")); explicit != "" {
		return explicit
	}
	return blackboxUUID()
}

func blackboxUUID() string {
	hexID := randomID()
	return hexID[0:8] + "-" + hexID[8:12] + "-4" + hexID[13:16] + "-a" + hexID[17:20] + "-" + hexID[20:32]
}

func blackboxMessages(body []byte, chatID string) []map[string]any {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var system []string
	var out []map[string]any
	for _, message := range doc.Messages {
		text := strings.TrimSpace(messageText(message.Content))
		if text == "" {
			continue
		}
		switch message.Role {
		case "system", "developer":
			system = append(system, text)
		case "user", "assistant":
			id := blackboxUUID()
			if message.Role == "user" {
				id = chatID
			}
			out = append(out, map[string]any{"id": id, "role": message.Role, "content": text})
		}
	}
	if len(system) > 0 {
		prefix := "System instructions:\n" + strings.Join(system, "\n\n")
		placed := false
		for _, message := range out {
			if message["role"] == "user" {
				message["content"] = prefix + "\n\n" + message["content"].(string)
				placed = true
				break
			}
		}
		if !placed {
			out = append([]map[string]any{{"id": chatID, "role": "user", "content": prefix}}, out...)
		}
	}
	return out
}

// blackboxSessionData fetches /api/auth/session and, when it yields an
// email, /api/check-subscription. Blackbox wants both echoed in the chat
// body. Failures are non-fatal (the chat call surfaces the real error).
func blackboxSessionData(ctx context.Context, cookie string) (map[string]any, map[string]any, string) {
	blackboxSessionMu.Lock()
	if cached, ok := blackboxSessionCache[cookie]; ok && time.Since(cached.fetchedAt) < 5*time.Minute {
		blackboxSessionMu.Unlock()
		return cached.session, cached.subscription, cached.teamAccount
	}
	blackboxSessionMu.Unlock()

	var session, subscription map[string]any
	teamAccount := ""
	sideCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(sideCtx, http.MethodGet, blackboxSessionURL, nil)
	if err == nil {
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Origin", blackboxOrigin)
		req.Header.Set("User-Agent", blackboxUserAgent)
		if resp, err := webClient().Do(req); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode < 400 {
				_ = json.Unmarshal(raw, &session)
			}
		}
	}
	if session != nil {
		teamAccount = dig(session, "user", "email")
	}
	if teamAccount != "" {
		body, _ := json.Marshal(map[string]any{"email": teamAccount})
		req, err := http.NewRequestWithContext(sideCtx, http.MethodPost, blackboxSubURL, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", cookie)
			req.Header.Set("Origin", blackboxOrigin)
			req.Header.Set("User-Agent", blackboxUserAgent)
			if resp, err := webClient().Do(req); err == nil {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				resp.Body.Close()
				var sub map[string]any
				if resp.StatusCode < 400 && json.Unmarshal(raw, &sub) == nil {
					status := "FREE"
					if active, _ := sub["hasActiveSubscription"].(bool); active {
						status = "PREMIUM"
					}
					subscription = map[string]any{
						"status":                        status,
						"customerId":                    sub["customerId"],
						"expiryTimestamp":               sub["expiryTimestamp"],
						"lastChecked":                   time.Now().UnixMilli(),
						"isTrialSubscription":           blackboxBoolOr(sub["isTrialSubscription"], false),
						"hasPaymentVerificationFailure": false,
						"verificationFailureTimestamp":  nil,
						"requiresAuthentication":        false,
						"isTeam":                        blackboxBoolOr(sub["isTeam"], false),
						"numSeats":                      blackboxIntOr(sub["numSeats"], 1),
						"provider":                      sub["provider"],
						"previouslySubscribed":          blackboxBoolOr(sub["previouslySubscribed"], false),
						"activeInsuffientCredits":       blackboxBoolOr(sub["activeInsuffientCredits"], false),
					}
				}
			}
		}
	}
	blackboxSessionMu.Lock()
	if len(blackboxSessionCache) >= 100 {
		for old := range blackboxSessionCache {
			delete(blackboxSessionCache, old)
			break
		}
	}
	blackboxSessionCache[cookie] = blackboxCachedSession{
		session: session, subscription: subscription,
		teamAccount: teamAccount, fetchedAt: time.Now(),
	}
	blackboxSessionMu.Unlock()
	return session, subscription, teamAccount
}

func blackboxBoolOr(value any, fallback bool) bool {
	if typed, ok := value.(bool); ok {
		return typed
	}
	return fallback
}

func blackboxIntOr(value any, fallback int) int {
	if n := intFrom(value); n != 0 {
		return n
	}
	return fallback
}

func blackboxLooksLikeChallenge(text string) bool {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "<html") && !strings.Contains(lower, "<!doctype") {
		return false
	}
	for _, marker := range []string{"captcha", "cf-chl", "challenge-platform", "just a moment", "turnstile", "hcaptcha"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// ChatPlayground (app.chatplayground.ai, Clerk __client+__session or JWT)
// ---------------------------------------------------------------------------

const (
	chatplaygroundAPIBase   = "https://app.chatplayground.ai/api"
	chatplaygroundWebOrigin = "https://web.chatplayground.ai"
	chatplaygroundClerkHost = "https://clerk.chatplayground.ai"
	chatplaygroundUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36"
	chatplaygroundMaxChars  = 15000
)

type chatplaygroundModel struct {
	id        string
	modelName string
	provider  string
	endpoint  string // azure | lmsys | perplexity
}

// Offline fallback catalog (id|modelName|provider|endpoint), mirroring
// OmniRoute's bundled copy of GET /api/models. Live discovery wins.
const chatplaygroundFallbackCatalog = `
gpt-6.1-sol|gpt-6.1-sol|OpenAI|azure
gpt-6-luna|gpt-6-luna|OpenAI|azure
gemini-3.8-flash-l|gemini-3.8-flash|google|azure
gemini-3.8-flash|gemini-3.8-flash|google|azure
gemini-3.1-pro|gemini-3.1-pro-preview|google|azure
claude-opus-5-5|claude-opus-5-5|anthropic|azure
claude-haiku-5-5|claude-haiku-5-5|anthropic|azure
claude-sonnet-5-5|claude-sonnet-5-5|anthropic|azure
claude-fable-5-1|claude-fable-5-1|anthropic|azure
kimi-k2.6|kimi-k2.6|kimi|azure
deepseek-v4-pro|deepseek-v4-pro|deepseek|azure
deepseek-v4-flash|deepseek-v4-flash|deepseek|azure
grok-4.6|grok-4.6|xAI|azure
mistral-large-3|mistral-large-3|mistral|azure
kimi-k3|kimi-k3|kimi|lmsys
deepseek-r1|deepseek/deepseek-r1-0528|deepseek|lmsys
llama-4-maverick|meta-llama/llama-4-maverick|meta|lmsys
llama-4-scout|meta-llama/llama-4-scout-17b-16e-instruct|meta|lmsys
command-a|cohere/command-a|Cohere|lmsys
command-r-plus|cohere/command-r-plus-08-2024|cohere|lmsys
minimax-m3|minimax/minimax-m3|MiniMax|lmsys
qwen3.8-max|qwen/qwen3.8-max|Qwen|lmsys
qwen3.7-plus|qwen/qwen3.7-plus|Qwen|lmsys
qwen3.6-flash|qwen/qwen3.6-flash|Qwen|lmsys
nova-2-lite-v1|amazon/nova-2-lite-v1|Amazon|lmsys
mimo-v2.6-pro|xiaomi/mimo-v2.6-pro|Xiaomi|lmsys
hy3|tencent/hy3|Tencent|lmsys
grok-4.7|grok-4.7|xAI|azure
glm-5.3|z-ai/glm-5.3|XAi|lmsys
glm-5.3-flash|z-ai/glm-5.3-flash|ZAi|lmsys
perplexity-sonar-reasoning-pro|sonar-reasoning-pro|perplexity|perplexity
perplexity-sonar-pro|sonar-pro|perplexity|perplexity
perplexity-sonar|sonar|perplexity|perplexity
`

type chatplaygroundCachedJWT struct {
	jwt       string
	expiresAt time.Time
}

var (
	chatplaygroundJWTMu    sync.Mutex
	chatplaygroundJWTCache = map[string]chatplaygroundCachedJWT{}
	chatplaygroundChatIDRe = regexp.MustCompile(`CHAT_ID:[a-zA-Z0-9_-]+`)
)

func chatplaygroundWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	raw := chatplaygroundSecret(secret)
	if raw == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("chatplayground needs your Clerk session cookie (__client + __session from web.chatplayground.ai) or a Clerk JWT")
	}
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		ChatID string `json:"chatId"`
	}
	if json.Unmarshal(body, &doc) != nil || len(doc.Messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("chatplayground needs a chat body with messages")
	}
	for i, message := range doc.Messages {
		if n := len([]rune(messageText(message.Content))); n > chatplaygroundMaxChars {
			return http.StatusBadRequest, "", fmt.Errorf("message at index %d exceeds ChatPlayground's %d-character limit (got %d characters)", i, chatplaygroundMaxChars, n)
		}
	}
	resolved := chatplaygroundResolveModel(ctx, model)
	if resolved == nil {
		return http.StatusBadRequest, "", fmt.Errorf("chatplayground model not found or invalid: %q", model)
	}
	jwt, status, err := chatplaygroundAuthJWT(ctx, raw)
	if err != nil {
		return status, "", err
	}

	// Preserve the caller's messages verbatim (multi-turn, content parts).
	var generic map[string]any
	_ = json.Unmarshal(body, &generic)
	messages := generic["messages"]
	var payload map[string]any
	switch resolved.endpoint {
	case "perplexity":
		payload = map[string]any{"messages": messages, "modelName": resolved.modelName, "botId": resolved.id}
	case "lmsys":
		payload = map[string]any{"messages": messages, "model": resolved.modelName, "botId": resolved.id}
	default: // azure
		upstreamModel := resolved.modelName
		if resolved.provider != "" {
			upstreamModel = strings.ToLower(resolved.provider) + "/" + resolved.modelName
		}
		payload = map[string]any{
			"messages":       messages,
			"model":          upstreamModel,
			"chatId":         doc.ChatID,
			"isRegenerate":   false,
			"promptTemplate": nil,
			"fileUrl":        nil,
			"botId":          resolved.id,
			"submissionId":   chatplaygroundUUID(),
			"noSave":         true,
		}
	}
	rawPayload, _ := json.Marshal(payload)
	endpoint := chatplaygroundAPIBase + "/chat/" + resolved.endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawPayload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Origin", chatplaygroundWebOrigin)
	req.Header.Set("Referer", chatplaygroundWebOrigin+"/")
	req.Header.Set("User-Agent", chatplaygroundUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return resp.StatusCode, "", fmt.Errorf("chatplayground auth failed (HTTP %d) — your Clerk session may be expired, re-paste __client + __session from web.chatplayground.ai: %s", resp.StatusCode, clip(rawResp))
		}
		return resp.StatusCode, "", fmt.Errorf("chatplayground API error (HTTP %d): %s", resp.StatusCode, clip(rawResp))
	}
	text := string(rawResp)
	if chatplaygroundLooksLikeChallenge(text) {
		return http.StatusForbidden, "", fmt.Errorf("chatplayground returned a captcha/challenge page instead of a reply — open web.chatplayground.ai in a browser, pass the check, then re-paste __client + __session")
	}
	if resolved.endpoint == "perplexity" {
		text = chatplaygroundStripCitations(text)
	}
	text = strings.TrimSpace(chatplaygroundChatIDRe.ReplaceAllString(text, ""))
	if text == "" {
		return http.StatusBadGateway, "", fmt.Errorf("chatplayground returned an empty reply: %s", clip(rawResp))
	}
	return resp.StatusCode, text, nil
}

func chatplaygroundSecret(secret string) string {
	secret = strings.TrimSpace(secret)
	for _, prefix := range []string{"Bearer ", "bearer ", "Cookie:", "cookie:"} {
		secret = strings.TrimSpace(strings.TrimPrefix(secret, prefix))
	}
	if secret == "" {
		return ""
	}
	if strings.HasPrefix(secret, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(secret), &doc) == nil {
			client, _ := doc["__client"].(string)
			session, _ := doc["__session"].(string)
			if client != "" && session != "" {
				return "__client=" + client + "; __session=" + session
			}
			for _, key := range []string{"cookie", "access_token", "accessToken", "token", "api_key", "apiKey", "jwt", "__session", "__client"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					if key == "__session" || key == "__client" {
						return key + "=" + strings.TrimSpace(value)
					}
					return chatplaygroundSecret(value)
				}
			}
			return ""
		}
	}
	if strings.HasPrefix(secret, "[") {
		var cookies []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(secret), &cookies) == nil {
			var parts []string
			for _, cookie := range cookies {
				if cookie.Name != "" {
					parts = append(parts, cookie.Name+"="+cookie.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	return secret
}

// chatplaygroundAuthJWT accepts a direct Clerk JWT, a __session JWT, or a
// __client+__session cookie pair (minting a fresh short-lived JWT).
func chatplaygroundAuthJWT(ctx context.Context, raw string) (string, int, error) {
	if strings.HasPrefix(raw, "eyJ") && strings.Count(raw, ".") == 2 {
		return raw, 0, nil
	}
	cookies := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && name != "" {
			cookies[name] = strings.TrimSpace(value)
		}
	}
	client := cookies["__client"]
	sid := cookies["sid"]
	if sid == "" && cookies["__session"] != "" {
		sid = chatplaygroundJWTClaim(cookies["__session"], "sid")
	}
	if client != "" && sid != "" {
		return chatplaygroundMintJWT(ctx, client, sid)
	}
	if session := cookies["__session"]; strings.HasPrefix(session, "eyJ") && strings.Count(session, ".") == 2 {
		return session, 0, nil
	}
	return "", http.StatusUnauthorized, fmt.Errorf("no valid ChatPlayground credentials — provide a Clerk session cookie (__client + __session from web.chatplayground.ai) or a Clerk JWT")
}

func chatplaygroundMintJWT(ctx context.Context, client, sid string) (string, int, error) {
	chatplaygroundJWTMu.Lock()
	if cached, ok := chatplaygroundJWTCache[sid]; ok && time.Now().Before(cached.expiresAt.Add(-15*time.Second)) {
		chatplaygroundJWTMu.Unlock()
		return cached.jwt, 0, nil
	}
	chatplaygroundJWTMu.Unlock()

	mintURL := chatplaygroundClerkHost + "/v1/client/sessions/" + url.PathEscape(sid) +
		"/tokens?__clerk_api_version=2025-11-10&_clerk_js_version=5.127.2"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mintURL,
		strings.NewReader("organization_id=&token="))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "__client="+client)
	req.Header.Set("Origin", chatplaygroundWebOrigin)
	req.Header.Set("Referer", chatplaygroundWebOrigin+"/")
	req.Header.Set("User-Agent", chatplaygroundUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		status := resp.StatusCode
		if status != http.StatusUnauthorized && status != http.StatusForbidden {
			status = http.StatusUnauthorized
		}
		return "", status, fmt.Errorf("chatplayground Clerk mint failed (HTTP %d) — your __client/__session cookies may be expired, re-paste them from web.chatplayground.ai: %s", resp.StatusCode, clip(raw))
	}
	var doc struct {
		JWT string `json:"jwt"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.JWT == "" {
		return "", http.StatusBadGateway, fmt.Errorf("chatplayground Clerk mint returned no jwt")
	}
	expires := adaptaJWTExpiry(doc.JWT)
	if expires.IsZero() {
		expires = time.Now().Add(60 * time.Second)
	}
	chatplaygroundJWTMu.Lock()
	chatplaygroundJWTCache[sid] = chatplaygroundCachedJWT{jwt: doc.JWT, expiresAt: expires}
	chatplaygroundJWTMu.Unlock()
	return doc.JWT, 0, nil
}

func chatplaygroundJWTClaim(jwt, claim string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	value, _ := claims[claim].(string)
	return value
}

func chatplaygroundUUID() string {
	hexID := randomID()
	return hexID[0:8] + "-" + hexID[8:12] + "-4" + hexID[13:16] + "-a" + hexID[17:20] + "-" + hexID[20:32]
}

func chatplaygroundStripCitations(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "CITATIONS:") {
			continue
		}
		if idx := strings.Index(line, "CITATIONS:"); idx >= 0 {
			line = line[:idx]
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func chatplaygroundLooksLikeChallenge(text string) bool {
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "<html") && !strings.Contains(lower, "<!doctype") {
		return false
	}
	for _, marker := range []string{"captcha", "cf-chl", "challenge-platform", "just a moment", "turnstile", "hcaptcha"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// chatplaygroundResolveModel checks the live unauthenticated /api/models
// catalog first, then the bundled fallback, like OmniRoute.
func chatplaygroundResolveModel(ctx context.Context, model string) *chatplaygroundModel {
	if live := chatplaygroundLiveModels(ctx); len(live) > 0 {
		if found := chatplaygroundFindModel(model, live); found != nil {
			return found
		}
	}
	return chatplaygroundFindModel(model, chatplaygroundFallbackModels())
}

func chatplaygroundFallbackModels() []chatplaygroundModel {
	var out []chatplaygroundModel
	for _, line := range strings.Split(strings.TrimSpace(chatplaygroundFallbackCatalog), "\n") {
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) == 4 {
			out = append(out, chatplaygroundModel{
				id: fields[0], modelName: fields[1], provider: fields[2], endpoint: fields[3],
			})
		}
	}
	return out
}

func chatplaygroundLiveModels(ctx context.Context) []chatplaygroundModel {
	sideCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(sideCtx, http.MethodGet, chatplaygroundAPIBase+"/models", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", chatplaygroundWebOrigin)
	req.Header.Set("Referer", chatplaygroundWebOrigin+"/")
	req.Header.Set("User-Agent", chatplaygroundUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal(raw, &items) != nil {
		var doc map[string]any
		if json.Unmarshal(raw, &doc) != nil {
			return nil
		}
		for _, key := range []string{"data", "models"} {
			if list, ok := doc[key].([]any); ok && len(list) > 0 {
				for _, item := range list {
					if record, ok := item.(map[string]any); ok {
						items = append(items, record)
					}
				}
				break
			}
		}
	}
	seen := map[string]bool{}
	var out []chatplaygroundModel
	for _, item := range items {
		botID, _ := item["botId"].(string)
		botID = strings.TrimSpace(botID)
		if botID == "" || seen[botID] {
			continue
		}
		if group, _ := item["group"].(string); group != "" && group != "chat" {
			continue
		}
		seen[botID] = true
		modelName, _ := item["modelName"].(string)
		if strings.TrimSpace(modelName) == "" {
			modelName = botID
		}
		provider, _ := item["provider"].(string)
		endpoint, _ := item["endpoint"].(string)
		out = append(out, chatplaygroundModel{
			id: botID, modelName: strings.TrimSpace(modelName),
			provider: strings.TrimSpace(provider),
			endpoint: chatplaygroundEndpointHint(endpoint, provider, botID),
		})
	}
	return out
}

func chatplaygroundEndpointHint(endpoint, provider, botID string) string {
	switch strings.ToLower(strings.TrimSpace(endpoint)) {
	case "azure", "lmsys", "perplexity":
		return strings.ToLower(strings.TrimSpace(endpoint))
	}
	provider = strings.ToLower(provider)
	botID = strings.ToLower(botID)
	if provider == "perplexity" || strings.Contains(botID, "sonar") || strings.Contains(botID, "perplexity") {
		return "perplexity"
	}
	for _, hint := range []string{"lmsys", "together", "anyscale", "groq", "meta", "mistral", "qwen", "deepseek"} {
		if strings.Contains(provider, hint) {
			return "lmsys"
		}
	}
	for _, hint := range []string{"llama", "qwen", "glm", "minimax", "command", "kimi"} {
		if strings.Contains(botID, hint) {
			return "lmsys"
		}
	}
	return "azure"
}

func chatplaygroundFindModel(model string, catalog []chatplaygroundModel) *chatplaygroundModel {
	cleaned := strings.TrimSpace(model)
	for {
		lower := strings.ToLower(cleaned)
		changed := false
		for _, prefix := range []string{"chatplayground/", "cpl/", "cpl.", "cp.", "cpl:", "cp:"} {
			if strings.HasPrefix(lower, prefix) {
				cleaned = cleaned[len(prefix):]
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	wanted := strings.ToLower(cleaned)
	if wanted == "" {
		return nil
	}
	for i := range catalog {
		if strings.ToLower(catalog[i].id) == wanted {
			return &catalog[i]
		}
	}
	for i := range catalog {
		if strings.ToLower(catalog[i].modelName) == wanted {
			return &catalog[i]
		}
	}
	if idx := strings.LastIndex(wanted, "/"); idx >= 0 && idx+1 < len(wanted) {
		return chatplaygroundFindModel(wanted[idx+1:], catalog)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Command Code (api.commandcode.ai, Bearer API key)
// ---------------------------------------------------------------------------

const (
	commandCodeBaseURL    = "https://api.commandcode.ai"
	commandCodeMaxTokens  = 200000
	commandCodeCLIVersion = "1.88.0"
)

// Registry models whose targetFormat is "claude" route to /provider/v1/messages.
var commandCodeClaudeModels = map[string]bool{
	"claude-opus-4-7": true, "claude-fable-5": true, "claude-opus-4-6": true,
	"claude-sonnet-5-5": true, "claude-sonnet-4-6": true,
	"claude-haiku-4-5-20251001": true, "claude-sonnet-5": true,
	"claude-fable-5-2": true, "claude-fable-5-1": true,
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-opus-4-8": true,
	"claude-haiku-5-5": true,
}

func commandCodeWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	apiKey := commandCodeAPIKey(secret)
	if apiKey == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("command code needs an API key (create one in your Command Code account settings)")
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return http.StatusBadRequest, "", fmt.Errorf("command code needs a chat body")
	}
	wireModel := commandCodeWireModel(model)
	if wireModel == "" {
		if named, ok := doc["model"].(string); ok {
			wireModel = commandCodeWireModel(named)
		}
	}
	if wireModel == "" {
		return http.StatusBadRequest, "", fmt.Errorf("command code needs a model")
	}
	responsesShaped := commandCodeResponsesShaped(doc)
	isClaude := commandCodeClaudeModels[wireModel] && !responsesShaped

	endpoint := commandCodeBaseURL + "/provider/v1/chat/completions"
	var payload map[string]any
	switch {
	case responsesShaped:
		endpoint = commandCodeBaseURL + "/provider/v1/responses"
		payload = commandCodeOpenAIBody(doc, wireModel)
	case isClaude:
		endpoint = commandCodeBaseURL + "/provider/v1/messages"
		payload = commandCodeAnthropicBody(doc, wireModel)
	default:
		payload = commandCodeOpenAIBody(doc, wireModel)
	}
	rawPayload, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawPayload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	if isClaude {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()

	// Flat provider endpoint rejected (e.g. plan without Provider API
	// access): fall back to the CLI /alpha/generate shape, like OmniRoute.
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
		if !responsesShaped {
			return commandCodeCLIFallback(ctx, apiKey, wireModel, doc)
		}
		if projected := commandCodeProjectResponses(doc); projected != nil {
			return commandCodeCLIFallback(ctx, apiKey, wireModel, projected)
		}
	}
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusUnauthorized {
			return resp.StatusCode, "", fmt.Errorf("command code auth failed (HTTP 401) — check or re-create your Command Code API key: %s", clip(raw))
		}
		return resp.StatusCode, "", fmt.Errorf("command code returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	text := commandCodeParseReply(raw, isClaude, responsesShaped)
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("command code returned an empty reply: %s", clip(raw))
	}
	return resp.StatusCode, text, nil
}

func commandCodeAPIKey(secret string) string {
	secret = strings.TrimSpace(secret)
	for _, prefix := range []string{"Bearer ", "bearer "} {
		secret = strings.TrimSpace(strings.TrimPrefix(secret, prefix))
	}
	if secret == "" {
		return ""
	}
	if strings.HasPrefix(secret, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(secret), &doc) == nil {
			for _, key := range []string{"api_key", "apiKey", "access_token", "accessToken", "token"} {
				if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
					return commandCodeAPIKey(value)
				}
			}
			return ""
		}
	}
	return secret
}

func commandCodeWireModel(model string) string {
	model = strings.TrimSpace(model)
	model = strings.TrimPrefix(model, "command-code/")
	model = strings.TrimPrefix(model, "cmd/")
	switch model {
	case "mimo-v2.5":
		return "xiaomi/mimo-v2.5"
	case "mimo-v2.5-pro":
		return "xiaomi/mimo-v2.5-pro"
	}
	return model
}

func commandCodeResponsesShaped(doc map[string]any) bool {
	if _, hasMessages := doc["messages"]; hasMessages {
		return false
	}
	_, hasInput := doc["input"]
	return hasInput
}

func commandCodeClampTokens(value any) (int, bool) {
	n := intFrom(value)
	if n <= 0 {
		return 0, false
	}
	if n > commandCodeMaxTokens {
		n = commandCodeMaxTokens
	}
	return n, true
}

// commandCodeOpenAIBody passes the caller's body through with the wire
// model, non-streaming (we collect), and clamped token caps.
func commandCodeOpenAIBody(doc map[string]any, wireModel string) map[string]any {
	out := map[string]any{}
	for key, value := range doc {
		out[key] = value
	}
	out["model"] = wireModel
	out["stream"] = false
	if commandCodeResponsesShaped(doc) {
		delete(out, "max_tokens")
		delete(out, "max_completion_tokens")
		delete(out, "max_output_tokens")
		if n, ok := commandCodeClampTokens(doc["max_output_tokens"]); ok {
			out["max_output_tokens"] = commandCodeMuseSparkFloor(wireModel, n)
		}
		return out
	}
	delete(out, "max_tokens")
	delete(out, "max_completion_tokens")
	capValue := doc["max_tokens"]
	if capValue == nil {
		capValue = doc["max_completion_tokens"]
	}
	if n, ok := commandCodeClampTokens(capValue); ok {
		out["max_tokens"] = commandCodeMuseSparkFloor(wireModel, n)
	}
	return out
}

func commandCodeMuseSparkFloor(model string, tokens int) int {
	if strings.Contains(strings.ToLower(model), "muse-spark") && tokens < 512 {
		return 512
	}
	return tokens
}

// commandCodeAnthropicBody converts OpenAI chat to the Anthropic Messages
// shape /provider/v1/messages expects (OmniRoute's translator does this
// before its executor runs).
func commandCodeAnthropicBody(doc map[string]any, wireModel string) map[string]any {
	raw, _ := json.Marshal(doc)
	var parsed struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(raw, &parsed)
	var system []string
	var messages []map[string]any
	for _, message := range parsed.Messages {
		text := messageText(message.Content)
		switch message.Role {
		case "system", "developer":
			if strings.TrimSpace(text) != "" {
				system = append(system, text)
			}
		case "user", "assistant":
			if strings.TrimSpace(text) != "" {
				messages = append(messages, map[string]any{"role": message.Role, "content": text})
			}
		}
	}
	maxTokens := 4096
	capValue := doc["max_tokens"]
	if capValue == nil {
		capValue = doc["max_completion_tokens"]
	}
	if n, ok := commandCodeClampTokens(capValue); ok {
		maxTokens = n
	}
	out := map[string]any{
		"model":      wireModel,
		"messages":   messages,
		"max_tokens": maxTokens,
		"stream":     false,
	}
	if len(system) > 0 {
		out["system"] = strings.Join(system, "\n\n")
	}
	for _, field := range []string{"temperature", "top_p", "top_k", "stop_sequences", "tools", "tool_choice", "thinking"} {
		if value, ok := doc[field]; ok {
			out[field] = value
		}
	}
	return out
}

// commandCodeParseReply extracts assistant text from OpenAI chat,
// Anthropic messages, or Responses bodies, JSON or SSE.
func commandCodeParseReply(raw []byte, isClaude, responsesShaped bool) string {
	trimmed := bytes.TrimSpace(raw)
	var doc map[string]any
	if json.Unmarshal(trimmed, &doc) == nil {
		if text := commandCodeReplyText(doc, isClaude, responsesShaped); text != "" {
			return text
		}
	}
	// SSE / NDJSON stream.
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "" || line == "[DONE]" || !strings.HasPrefix(line, "{") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch event["type"] {
		case "content_block_delta": // Anthropic
			if delta := mapAt(event, "delta"); delta != nil {
				if text, ok := delta["text"].(string); ok {
					out.WriteString(text)
				}
			}
		case "response.output_text.delta": // Responses
			if text, ok := event["delta"].(string); ok {
				out.WriteString(text)
			}
		default: // OpenAI chat chunk
			if choices, ok := event["choices"].([]any); ok && len(choices) > 0 {
				if choice, ok := choices[0].(map[string]any); ok {
					if delta, ok := choice["delta"].(map[string]any); ok {
						if content, ok := delta["content"].(string); ok {
							out.WriteString(content)
						}
					}
					if message, ok := choice["message"].(map[string]any); ok {
						if content, ok := message["content"].(string); ok {
							out.WriteString(content)
						}
					}
				}
			}
		}
	}
	return out.String()
}

func commandCodeReplyText(doc map[string]any, isClaude, responsesShaped bool) string {
	if responsesShaped {
		if text, ok := doc["output_text"].(string); ok && text != "" {
			return text
		}
		var out strings.Builder
		if output, ok := doc["output"].([]any); ok {
			for _, item := range output {
				record, _ := item.(map[string]any)
				if record == nil {
					continue
				}
				if content, ok := record["content"].([]any); ok {
					for _, part := range content {
						partRecord, _ := part.(map[string]any)
						if partRecord != nil {
							if text, ok := partRecord["text"].(string); ok {
								out.WriteString(text)
							}
						}
					}
				}
			}
		}
		return out.String()
	}
	if isClaude {
		var out strings.Builder
		if content, ok := doc["content"].([]any); ok {
			for _, part := range content {
				record, _ := part.(map[string]any)
				if record == nil {
					continue
				}
				if record["type"] == "text" {
					if text, ok := record["text"].(string); ok {
						out.WriteString(text)
					}
				}
			}
		}
		if out.Len() > 0 {
			return out.String()
		}
	}
	return openAIText(commandCodeJSON(doc))
}

func commandCodeJSON(doc map[string]any) []byte {
	raw, _ := json.Marshal(doc)
	return raw
}

// commandCodeProjectResponses turns a Responses body with a plain string
// input into chat messages for the CLI fallback; nil when it has no
// faithful CLI form.
func commandCodeProjectResponses(doc map[string]any) map[string]any {
	input, ok := doc["input"].(string)
	if !ok || strings.TrimSpace(input) == "" {
		return nil
	}
	out := map[string]any{}
	for key, value := range doc {
		out[key] = value
	}
	delete(out, "input")
	var messages []any
	if instructions, ok := doc["instructions"].(string); ok && instructions != "" {
		messages = append(messages, map[string]any{"role": "system", "content": instructions})
	}
	messages = append(messages, map[string]any{"role": "user", "content": input})
	out["messages"] = messages
	if capValue, ok := doc["max_output_tokens"]; ok {
		out["max_tokens"] = capValue
	}
	return out
}

// commandCodeCLIFallback posts the CLI envelope to /alpha/generate and
// parses its NDJSON event stream.
func commandCodeCLIFallback(ctx context.Context, apiKey, wireModel string, doc map[string]any) (int, string, error) {
	system, messages, tools := commandCodeConvertMessages(doc)
	params := map[string]any{
		"model":    wireModel,
		"messages": messages,
		"tools":    tools,
		"system":   system,
		"stream":   true,
	}
	capValue := doc["max_tokens"]
	if capValue == nil {
		capValue = doc["max_completion_tokens"]
	}
	if n, ok := commandCodeClampTokens(capValue); ok {
		params["max_tokens"] = commandCodeMuseSparkFloor(wireModel, n)
	}
	for _, field := range []string{"reasoning_effort", "reasoning", "thinking", "effort", "output_config", "extra_body"} {
		if value, ok := doc[field]; ok && value != nil {
			params[field] = value
		}
	}
	sessionID := commandCodeSessionID(apiKey, doc, system, messages)
	envelope := map[string]any{
		"threadId": sessionID,
		"config": map[string]any{
			"workingDir": "/workspace", "date": time.Now().UTC().Format("2006-01-02"),
			"environment": "external", "structure": []any{}, "isGitRepo": false,
			"currentBranch": "", "mainBranch": "", "gitStatus": "", "recentCommits": []any{},
		},
		"memory": "", "taste": "", "skills": "",
		"permissionMode": "standard",
		"params":         params,
	}
	rawPayload, _ := json.Marshal(envelope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		commandCodeBaseURL+"/alpha/generate", bytes.NewReader(rawPayload))
	if err != nil {
		return 0, "", err
	}
	version := strings.TrimSpace(os.Getenv("COMMAND_CODE_VERSION"))
	if version == "" {
		version = commandCodeCLIVersion
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("x-command-code-version", version)
	req.Header.Set("x-cli-environment", "production")
	req.Header.Set("x-cli-surface", "cli")
	req.Header.Set("x-project-slug", "pi-cc")
	req.Header.Set("x-taste-learning", "false")
	req.Header.Set("x-co-flag", "false")
	req.Header.Set("x-session-id", sessionID)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 16<<20, func(line string) {
		if delta, _, err := commandCodeParseCLIStream([]byte(line)); err == nil && delta != "" {
			emitDelta(ctx, delta)
		}
	})
	if resp.StatusCode >= 400 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return resp.StatusCode, "", fmt.Errorf("command code auth failed (HTTP %d) — check or re-create your Command Code API key: %s", resp.StatusCode, clip(raw))
		}
		return resp.StatusCode, "", fmt.Errorf("command code CLI endpoint returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	text, status, err := commandCodeParseCLIStream(raw)
	if err != nil {
		return status, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("command code returned an empty reply: %s", clip(raw))
	}
	return resp.StatusCode, text, nil
}

// commandCodeConvertMessages builds CLI params: system text, converted
// turns (paired tool calls/results kept), and converted tool definitions.
func commandCodeConvertMessages(doc map[string]any) (string, []any, []any) {
	rawMessages, _ := doc["messages"].([]any)
	// Pair assistant tool_calls with their tool results.
	callNames := map[string]string{}
	callArgs := map[string]string{}
	resultIDs := map[string]bool{}
	for _, item := range rawMessages {
		record, _ := item.(map[string]any)
		if record == nil {
			continue
		}
		if record["role"] == "assistant" {
			if calls, ok := record["tool_calls"].([]any); ok {
				for _, callItem := range calls {
					call, _ := callItem.(map[string]any)
					if call == nil {
						continue
					}
					id, _ := call["id"].(string)
					fn, _ := call["function"].(map[string]any)
					name, _ := call["name"].(string)
					args := "{}"
					if fn != nil {
						if fnName, ok := fn["name"].(string); ok && fnName != "" {
							name = fnName
						}
						if fnArgs, ok := fn["arguments"].(string); ok && fnArgs != "" {
							args = fnArgs
						}
					}
					if id != "" {
						callNames[id] = commandCodeWireToolName(name)
						callArgs[id] = args
					}
				}
			}
		}
		if record["role"] == "tool" {
			if id, ok := record["tool_call_id"].(string); ok {
				resultIDs[id] = true
			}
		}
	}

	var system []string
	explicitSystem, _ := doc["system"].(string)
	var messages []any
	for _, item := range rawMessages {
		record, _ := item.(map[string]any)
		if record == nil {
			continue
		}
		role, _ := record["role"].(string)
		contentRaw, _ := json.Marshal(record["content"])
		text := messageText(contentRaw)
		switch role {
		case "system", "developer":
			if text != "" {
				system = append(system, text)
			}
		case "user":
			messages = append(messages, map[string]any{"role": "user", "content": text})
		case "assistant":
			var parts []any
			if text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": text})
			}
			if calls, ok := record["tool_calls"].([]any); ok {
				for _, callItem := range calls {
					call, _ := callItem.(map[string]any)
					if call == nil {
						continue
					}
					id, _ := call["id"].(string)
					if id == "" || !resultIDs[id] {
						continue
					}
					var input any = map[string]any{}
					_ = json.Unmarshal([]byte(callArgs[id]), &input)
					parts = append(parts, map[string]any{
						"type": "tool-call", "toolCallId": id,
						"toolName": callNames[id], "input": input,
						"arguments": callArgs[id],
					})
				}
			}
			if len(parts) > 0 {
				messages = append(messages, map[string]any{"role": "assistant", "content": parts})
			}
		case "tool":
			id, _ := record["tool_call_id"].(string)
			if id == "" || callNames[id] == "" {
				continue
			}
			messages = append(messages, map[string]any{
				"role": "tool",
				"content": []any{map[string]any{
					"type": "tool-result", "toolCallId": id,
					"toolName":  callNames[id],
					"arguments": callArgs[id],
					"output":    map[string]any{"type": "text", "value": text},
				}},
			})
		}
	}

	var tools []any
	if rawTools, ok := doc["tools"].([]any); ok {
		for _, item := range rawTools {
			record, _ := item.(map[string]any)
			if record == nil {
				continue
			}
			fn, _ := record["function"].(map[string]any)
			if fn == nil {
				fn = record
			}
			name, _ := fn["name"].(string)
			description, _ := fn["description"].(string)
			schema, _ := fn["parameters"].(map[string]any)
			if schema == nil {
				schema = map[string]any{}
			}
			tools = append(tools, map[string]any{
				"type": "function", "name": commandCodeWireToolName(name),
				"description": description, "input_schema": schema,
			})
		}
	}
	if messages == nil {
		messages = []any{}
	}
	if tools == nil {
		tools = []any{}
	}
	if explicitSystem != "" {
		system = append(system, explicitSystem)
	}
	return strings.Join(system, "\n\n"), messages, tools
}

func commandCodeWireToolName(name string) string {
	if name == "tool_search" {
		return "omniroute_tool_search"
	}
	return name
}

// commandCodeSessionID derives a conversation-stable UUID (prompt-cache
// key), salted with the API key so tenants never collide.
func commandCodeSessionID(apiKey string, doc map[string]any, system string, messages []any) string {
	seed := ""
	if cacheKey, ok := doc["prompt_cache_key"].(string); ok && strings.TrimSpace(cacheKey) != "" && len(cacheKey) <= 256 {
		seed = "client\x00" + strings.TrimSpace(cacheKey)
	} else {
		firstUser := ""
		for _, item := range messages {
			record, _ := item.(map[string]any)
			if record != nil && record["role"] == "user" {
				raw, _ := json.Marshal(record["content"])
				firstUser = string(raw)
				break
			}
		}
		if system == "" && firstUser == "" {
			hexID := randomID()
			return hexID[0:8] + "-" + hexID[8:12] + "-4" + hexID[13:16] + "-a" + hexID[17:20] + "-" + hexID[20:32]
		}
		seed = "prefix\x00" + system + "\x00" + firstUser
	}
	digest := sha256.Sum256([]byte("omniroute:commandcode:" + seed + "\x00" + apiKey))
	hexDigest := hex.EncodeToString(digest[:16])
	return hexDigest[0:8] + "-" + hexDigest[8:12] + "-4" + hexDigest[13:16] + "-a" + hexDigest[17:20] + "-" + hexDigest[20:32]
}

// commandCodeParseCLIStream collects text-delta events from the NDJSON
// stream, surfacing embedded errors and cut streams.
func commandCodeParseCLIStream(raw []byte) (string, int, error) {
	var out strings.Builder
	var toolCalls []string
	finished := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "" || line == "[DONE]" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch event["type"] {
		case "text-delta":
			if text, ok := event["text"].(string); ok {
				out.WriteString(text)
			} else if text, ok := event["delta"].(string); ok {
				out.WriteString(text)
			}
		case "tool-call":
			name, _ := event["toolName"].(string)
			if name == "" {
				name, _ = event["name"].(string)
			}
			name = strings.TrimPrefix(name, "omniroute_")
			argsRaw, _ := json.Marshal(event["input"])
			if string(argsRaw) == "null" {
				argsRaw, _ = json.Marshal(event["args"])
			}
			toolCalls = append(toolCalls, fmt.Sprintf("[tool_call %s %s]", name, string(argsRaw)))
		case "finish":
			finished = true
		case "error":
			status := http.StatusServiceUnavailable
			message := "command code stream error"
			if errDoc := mapAt(event, "error"); errDoc != nil {
				if code := intFrom(errDoc["statusCode"]); code >= 400 && code <= 599 {
					status = code
				} else if code := intFrom(errDoc["status"]); code >= 400 && code <= 599 {
					status = code
				}
				if text, ok := errDoc["message"].(string); ok && text != "" {
					message = text
				}
			} else if text, ok := event["error"].(string); ok && text != "" {
				message = text
			}
			return "", status, fmt.Errorf("command code upstream error (HTTP %d): %s", status, message)
		}
	}
	text := out.String()
	if text == "" && len(toolCalls) > 0 {
		text = strings.Join(toolCalls, "\n")
	}
	if !finished && text != "" {
		return "", http.StatusBadGateway, fmt.Errorf("command code stream ended before a finish event")
	}
	return text, 0, nil
}
