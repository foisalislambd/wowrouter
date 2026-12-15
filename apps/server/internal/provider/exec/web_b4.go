package exec

// Web-login executors for Tencent AI Studio, TinyCMS and Twinmind,
// following the private HTTP shapes OmniRoute implements for
// tencent-aistudio-web, tinycms-web and twinmind. None of these is an
// official API: each needs a credential the user copies out of the
// provider's own web app, and each fails with a clear error when that
// credential is missing or rejected. No success is faked.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	b4TencentBase   = "https://aistudio.tencent.ai"
	b4TinyCmsChat   = "https://gov.freegpt.win/api/openai/oneapi/v1/chat/completions"
	b4TinyCmsChal   = "https://gov.freegpt.win/api/challenge"
	b4TinyCmsOrigin = "https://gov.freegpt.win"
	b4TwinmindChat  = "https://api2.twinmind.com/api/v3/chat"
	b4FirebaseToken = "https://securetoken.googleapis.com/v1/token"
	// OmniRoute maps auto/default/empty Twinmind models to this one.
	b4TwinmindDefaultModel = "gpt-5.6-sol-thinking"
)

// b4SecretFields flattens a pasted credential into string fields. The
// secret may be a bare token/cookie, or JSON such as Firebase's
// stsTokenManager object ({"accessToken":...,"refreshToken":...}),
// optionally nested under "stsTokenManager" or "providerSpecificData".
// A bare secret is returned under the empty key.
func b4SecretFields(secret string) map[string]string {
	fields := map[string]string{}
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return fields
	}
	if !strings.HasPrefix(secret, "{") {
		fields[""] = secret
		return fields
	}
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		fields[""] = secret
		return fields
	}
	var walk func(map[string]any)
	walk = func(m map[string]any) {
		for key, value := range m {
			switch typed := value.(type) {
			case string:
				if _, seen := fields[key]; !seen && strings.TrimSpace(typed) != "" {
					fields[key] = strings.TrimSpace(typed)
				}
			case map[string]any:
				if key == "stsTokenManager" || key == "providerSpecificData" {
					walk(typed)
				}
			}
		}
	}
	walk(doc)
	return fields
}

func b4Field(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := fields[key]; value != "" {
			return value
		}
	}
	return ""
}

// b4Messages returns the raw messages array of an OpenAI chat body.
func b4Messages(body []byte) ([]map[string]any, error) {
	var doc struct {
		Messages []map[string]any `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil || len(doc.Messages) == 0 {
		return nil, fmt.Errorf("needs a chat body with messages")
	}
	return doc.Messages, nil
}

func b4UUID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	buf[6] = buf[6]&0x0f | 0x40
	buf[8] = buf[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

// --- Tencent AI Studio (aistudio.tencent.ai) -------------------------------

var b4TencentModels = map[string]string{
	"hy3-g":           "HunyuanDefault",
	"hunyuan-default": "HunyuanDefault",
	"hunyuan-3d":      "Hunyuan3D",
	"HunyuanDefault":  "HunyuanDefault",
	"Hunyuan3D":       "Hunyuan3D",
	"":                "HunyuanDefault",
}

// tencentAIStudioWeb posts {model, messages} to
// /api/chat/<HunyuanDefault|Hunyuan3D> with the user's web Cookie header.
// Guided setup: log in at aistudio.tencent.ai, open DevTools > Network,
// copy the Cookie request header of any /api/chat call, paste it as the
// credential (a leading "Cookie:" is stripped).
func tencentAIStudioWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	fields := b4SecretFields(secret)
	cookie := b4Field(fields, "", "cookie", "Cookie", "apiKey", "api_key", "accessToken", "token")
	cookie = strings.TrimSpace(cookie)
	if lower := strings.ToLower(cookie); strings.HasPrefix(lower, "cookie:") {
		cookie = strings.TrimSpace(cookie[len("cookie:"):])
	}
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("tencent ai studio web needs your Cookie header: log in at aistudio.tencent.ai, copy the Cookie header from a /api/chat request in DevTools > Network, and paste it as the credential")
	}
	messages, err := b4Messages(body)
	if err != nil {
		return http.StatusBadRequest, "", fmt.Errorf("tencent ai studio web %w", err)
	}
	target, ok := b4TencentModels[strings.TrimSpace(model)]
	if !ok {
		// OmniRoute falls back to HunyuanDefault for unknown ids.
		target = "HunyuanDefault"
	}
	raw, _ := json.Marshal(map[string]any{"model": target, "messages": messages})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b4TencentBase+"/api/chat/"+target, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, b4TencentBase)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Cookie", cookie)
	status, text, err := readWeb(req, b4TencentText)
	if err == nil && strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("tencent ai studio web returned no assistant text (cookie may be expired; copy a fresh Cookie header from aistudio.tencent.ai)")
	}
	return status, text, err
}

// b4TencentText reads an OpenAI-shaped JSON/SSE reply, falling back to
// content/text delta fields and finally to a non-HTML plain-text body.
func b4TencentText(body []byte) string {
	if text := openAIText(body); strings.TrimSpace(text) != "" {
		return text
	}
	var out strings.Builder
	collectKey(body, "text", &out)
	if strings.TrimSpace(out.String()) != "" {
		return out.String()
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed != "" && !strings.HasPrefix(trimmed, "<") && !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return trimmed
	}
	return ""
}

// --- TinyCMS (gov.freegpt.win) ---------------------------------------------
//
// The upstream web client signs every chat call with a WASM signer:
// it fetches a challenge, solves a SHA-256 proof of work, and sends
// x-secure-* headers carrying an HMAC-SHA256 signature. The formulas
// below reproduce that signer exactly (verified against its output):
//
//	pow hash  = sha256("<challenge>:<uuid>:<timestampMs>:<seedNonce><nonce>")
//	            with <difficulty> leading hex zeroes (difficulty >= 3)
//	signature = HMAC-SHA256(key="<challenge>_"+signerSuffix,
//	            msg="<uuid>:<timestampMs>:<nonceJs>:<fingerprint>:" +
//	                "<powHash>:<powNonce>:<clientIp>")
//	fingerprint = sha256 hex of the canvas data URL the client draws.
//
// There is no canvas server-side; OmniRoute's Node DOM mock yields the
// constant data URL below, so its fingerprint is that hash. The
// signature covers the fingerprint either way.

// b4TinyCmsSignerSuffix is the constant key suffix the upstream signer
// appends to the challenge when keying the HMAC.
var b4TinyCmsSignerSuffix = []byte{
	0x78, 0x7c, 0x73, 0x7f, 0x70, 0x67, 0x6c, 0x77, 0x6e, 0x61, 0x65, 0x61,
	0x79, 0x65, 0x76, 0x61, 0x61, 0x40, 0x70, 0x7e, 0x69, 0x6e, 0x7d, 0x65,
	0x6d, 0x75,
}

func b4TinyCmsFingerprint() string {
	sum := sha256.Sum256([]byte("data:image/png;base64,MOCK_DATA"))
	return hex.EncodeToString(sum[:])
}

type b4TinyCmsSigned struct {
	signature   string
	fingerprint string
	seedNonce   uint32
	powNonce    uint64
	powHash     string
	difficulty  int
}

// b4TinyCmsSign solves the proof of work and signs, mirroring the WASM
// signer. Difficulty is clamped to at least 3 leading hex zeroes, and
// the search is capped at the signer's 5,000,000 attempts.
func b4TinyCmsSign(uuid, timestampMs, nonceJs, challenge, clientIP, fingerprint string, difficulty int, seedNonce uint32) (b4TinyCmsSigned, error) {
	if difficulty < 3 {
		difficulty = 3
	}
	prefix := strings.Repeat("0", difficulty)
	base := challenge + ":" + uuid + ":" + timestampMs + ":" + strconv.FormatUint(uint64(seedNonce), 10)
	var powNonce uint64
	var powHash string
	for powNonce = 1; powNonce <= 5_000_000; powNonce++ {
		sum := sha256.Sum256([]byte(base + strconv.FormatUint(powNonce, 10)))
		powHash = hex.EncodeToString(sum[:])
		if strings.HasPrefix(powHash, prefix) {
			break
		}
	}
	if powNonce > 5_000_000 {
		return b4TinyCmsSigned{}, fmt.Errorf("tinycms proof of work timed out at difficulty %d after 5000000 attempts", difficulty)
	}
	key := append([]byte(challenge+"_"), b4TinyCmsSignerSuffix...)
	mac := hmac.New(sha256.New, key)
	msg := strings.Join([]string{
		uuid, timestampMs, nonceJs, fingerprint, powHash,
		strconv.FormatUint(powNonce, 10), clientIP,
	}, ":")
	mac.Write([]byte(msg))
	return b4TinyCmsSigned{
		signature:   hex.EncodeToString(mac.Sum(nil)),
		fingerprint: fingerprint,
		seedNonce:   seedNonce,
		powNonce:    powNonce,
		powHash:     powHash,
		difficulty:  difficulty,
	}, nil
}

var (
	b4TinyCmsIPMu     sync.Mutex
	b4TinyCmsIP       string
	b4TinyCmsIPExpiry time.Time
)

// b4TinyCmsPublicIP mirrors OmniRoute: the signer's client_ip is the
// caller's public IP from ipify, cached 5 minutes, 127.0.0.1 on failure.
func b4TinyCmsPublicIP(ctx context.Context) string {
	b4TinyCmsIPMu.Lock()
	if b4TinyCmsIP != "" && time.Now().Before(b4TinyCmsIPExpiry) {
		ip := b4TinyCmsIP
		b4TinyCmsIPMu.Unlock()
		return ip
	}
	b4TinyCmsIPMu.Unlock()

	ip := "127.0.0.1"
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://api64.ipify.org?format=json", nil)
	if err == nil {
		if resp, err := webClient().Do(req); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			var doc struct {
				IP string `json:"ip"`
			}
			if resp.StatusCode < 400 && json.Unmarshal(raw, &doc) == nil && doc.IP != "" {
				ip = doc.IP
				b4TinyCmsIPMu.Lock()
				b4TinyCmsIP = ip
				b4TinyCmsIPExpiry = time.Now().Add(5 * time.Minute)
				b4TinyCmsIPMu.Unlock()
			}
		}
	}
	return ip
}

// tinycmsWeb runs the challenge + PoW + signed OpenAI chat flow against
// gov.freegpt.win. Guided setup: open site.tinycms.xyz, read the device
// UUID from localStorage key "app-config-uuid" (it starts with "R"),
// paste it as the credential. A JSON credential may also carry "userid".
func tinycmsWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	fields := b4SecretFields(secret)
	uuid := b4Field(fields, "", "uuid", "apiKey", "api_key", "accessToken", "token")
	if !strings.HasPrefix(uuid, "R") {
		return http.StatusUnauthorized, "", fmt.Errorf("tinycms web needs the device UUID starting with 'R' from site.tinycms.xyz localStorage key app-config-uuid")
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return http.StatusBadRequest, "", fmt.Errorf("tinycms web needs a chat body")
	}
	if _, err := b4Messages(body); err != nil {
		return http.StatusBadRequest, "", fmt.Errorf("tinycms web %w", err)
	}
	if model != "" {
		doc["model"] = model
	}
	doc["stream"] = false

	challenge, err := b4TinyCmsChallenge(ctx, uuid)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	timestampMs := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonceJs := b4UUID()
	var seedBytes [4]byte
	_, _ = rand.Read(seedBytes[:])
	seedNonce := binary.BigEndian.Uint32(seedBytes[:])
	clientIP := b4TinyCmsPublicIP(ctx)
	signed, err := b4TinyCmsSign(uuid, timestampMs, nonceJs,
		challenge.challenge, clientIP, b4TinyCmsFingerprint(), challenge.difficulty, seedNonce)
	if err != nil {
		return http.StatusBadGateway, "", err
	}

	raw, _ := json.Marshal(doc)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b4TinyCmsChat, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	userid := b4Field(fields, "userid", "userId", "user_id")
	if userid == "" {
		userid = uuid
		if len(userid) > 20 {
			userid = userid[:20]
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36")
	req.Header.Set("uuid", uuid)
	req.Header.Set("userid", userid)
	req.Header.Set("x-origin", b4TinyCmsOrigin)
	req.Header.Set("Referer", b4TinyCmsOrigin+"/")
	req.Header.Set("x-secure-challenge-id", challenge.id)
	req.Header.Set("x-secure-challenge-expires-at", challenge.expiresAt)
	req.Header.Set("x-secure-challenge-version", challenge.version)
	req.Header.Set("x-secure-signature", signed.signature)
	req.Header.Set("x-secure-fingerprint", signed.fingerprint)
	req.Header.Set("x-secure-client-ip", clientIP)
	req.Header.Set("x-secure-pow-seed-nonce", strconv.FormatUint(uint64(signed.seedNonce), 10))
	req.Header.Set("x-secure-pow-nonce", strconv.FormatUint(signed.powNonce, 10))
	req.Header.Set("x-secure-pow-hash", signed.powHash)
	req.Header.Set("x-secure-pow-difficulty", strconv.Itoa(signed.difficulty))
	req.Header.Set("x-secure-timestamp", timestampMs)
	req.Header.Set("x-secure-nonce", nonceJs)
	req.Header.Set("x-secure-version", "3.0")
	req.Header.Set("x-session-id", nonceJs)
	status, text, err := readWeb(req, openAIText)
	if err == nil && strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("tinycms web returned no assistant text (device UUID may be rejected; copy a fresh app-config-uuid from site.tinycms.xyz)")
	}
	return status, text, err
}

type b4TinyCmsChallengeDoc struct {
	challenge  string
	id         string
	expiresAt  string
	version    string
	difficulty int
}

func b4TinyCmsChallenge(ctx context.Context, uuid string) (b4TinyCmsChallengeDoc, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b4TinyCmsChal, nil)
	if err != nil {
		return b4TinyCmsChallengeDoc{}, err
	}
	req.Header.Set("uuid", uuid)
	req.Header.Set("x-origin", b4TinyCmsOrigin)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36")
	resp, err := webClient().Do(req)
	if err != nil {
		return b4TinyCmsChallengeDoc{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return b4TinyCmsChallengeDoc{}, fmt.Errorf("tinycms challenge returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return b4TinyCmsChallengeDoc{}, fmt.Errorf("tinycms challenge returned a non-JSON body")
	}
	out := b4TinyCmsChallengeDoc{
		challenge:  b4StringValue(doc["challenge"]),
		id:         b4StringValue(doc["challengeId"]),
		expiresAt:  b4StringValue(doc["expiresAt"]),
		version:    b4StringValue(doc["version"]),
		difficulty: intFrom(doc["difficulty"]),
	}
	if out.challenge == "" || out.id == "" {
		return b4TinyCmsChallengeDoc{}, fmt.Errorf("tinycms challenge response is missing challenge/challengeId: %s", clip(raw))
	}
	return out, nil
}

func b4StringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

// --- Twinmind (api2.twinmind.com) ------------------------------------------
//
// Chat is POST /api/v3/chat {type:"app", query, model:{model_name},
// mode:"private", ...} answering SSE text_start/text_delta events.
// Auth is a Firebase ID token (Bearer JWT, ~1h). Guided setup: sign in
// at app.twinmind.com, then paste either a current Bearer JWT, or the
// stsTokenManager JSON from browser storage (accessToken +
// refreshToken). Refreshing an expired token also needs Twinmind's
// public Firebase web API key: supply it as "firebaseApiKey" in the
// JSON credential or via the TWINMIND_FIREBASE_API_KEY environment
// variable. OmniRoute embeds that public key; this executor does not
// ship a copy, so without it an expired token is a clear 401 instead
// of a silent failure. A rotated refresh token cannot be persisted
// through this text-only executor interface.

func b4TwinmindModel(model string) string {
	model = strings.TrimSpace(model)
	model = strings.TrimPrefix(model, "twinmind/")
	model = strings.TrimPrefix(model, "tm/")
	if model == "" || model == "auto" || model == "default" {
		return b4TwinmindDefaultModel
	}
	return model
}

func b4LooksLikeJWT(token string) bool {
	token = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer "))
	return strings.HasPrefix(token, "eyJ") && len(strings.Split(token, ".")) == 3
}

func b4JWTExp(token string) time.Time {
	parts := strings.Split(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer ")), ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var doc struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(doc.Exp, 0)
}

func b4TwinmindFresh(token string) bool {
	if !b4LooksLikeJWT(token) {
		return false
	}
	exp := b4JWTExp(token)
	return exp.IsZero() || time.Until(exp) > 5*time.Minute
}

// b4TwinmindQuery flattens the transcript the way OmniRoute does:
// system + last user for a plain turn, and role markup when there is
// earlier history or tools (tools are prompt-emulated via <tool_call>
// blocks, which are returned verbatim in the text).
func b4TwinmindQuery(body []byte) string {
	messages, err := b4Messages(body)
	if err != nil {
		return ""
	}
	var doc struct {
		Tools []map[string]any `json:"tools"`
	}
	_ = json.Unmarshal(body, &doc)

	textOf := func(m map[string]any) string {
		raw, _ := json.Marshal(m["content"])
		return messageText(raw)
	}
	hasHistory := false
	seenUser := false
	for _, m := range messages {
		role, _ := m["role"].(string)
		if role == "assistant" || role == "tool" || role == "function" {
			hasHistory = true
		}
		if role == "user" {
			if seenUser {
				hasHistory = true
			}
			seenUser = true
		}
	}
	if len(doc.Tools) == 0 && !hasHistory {
		user, system := chatText(body)
		if system != "" {
			return strings.TrimSpace(system + "\n\n" + user)
		}
		return strings.TrimSpace(user)
	}

	var out strings.Builder
	if len(doc.Tools) > 0 {
		out.WriteString("# Tool Calling\n\nYou have live local tools injected by a proxy. Twinmind's built-in calendar, email, notes, artifacts, and web search are disabled. To call a tool, output EXACTLY:\n\n<tool_call>\n{\"name\": \"tool_name\", \"arguments\": {\"param\": \"value\"}}\n</tool_call>\n\nIf you do NOT need any tool, respond with regular text only.\n\n## Available tools:\n\n")
		for _, tool := range doc.Tools {
			fn, _ := tool["function"].(map[string]any)
			if fn == nil {
				fn = tool
			}
			name, _ := fn["name"].(string)
			if name == "" {
				continue
			}
			out.WriteString("### " + name + "\n")
			if desc, _ := fn["description"].(string); desc != "" {
				out.WriteString(desc + "\n")
			}
			if params, ok := fn["parameters"].(map[string]any); ok {
				raw, _ := json.Marshal(params)
				out.WriteString("Parameters schema: " + string(raw) + "\n")
			}
			out.WriteString("\n")
		}
	}
	for _, m := range messages {
		role, _ := m["role"].(string)
		text := textOf(m)
		switch role {
		case "system", "developer":
			out.WriteString("<system>\n" + text + "\n</system>\n\n")
		case "user":
			out.WriteString("<user>\n" + text + "\n</user>\n\n")
		case "assistant":
			if calls, ok := m["tool_calls"]; ok {
				raw, _ := json.Marshal(calls)
				text += "\n<tool_call>\n" + string(raw) + "\n</tool_call>"
			}
			out.WriteString("<assistant>\n" + text + "\n</assistant>\n\n")
		case "tool", "function":
			name, _ := m["name"].(string)
			if name == "" {
				name, _ = m["tool_call_id"].(string)
			}
			if name == "" {
				name = "tool"
			}
			out.WriteString("<tool_result name=\"" + name + "\">\n" + text + "\n</tool_result>\n\n")
		}
	}
	return strings.TrimSpace(out.String())
}

func b4TwinmindText(body []byte) string {
	var out strings.Builder
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" || line == "[DONE]" || !strings.HasPrefix(line, "{") {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(line), &doc) != nil {
			continue
		}
		kind, _ := doc["type"].(string)
		if kind == "text_start" || kind == "text_delta" {
			if content, ok := doc["content"].(string); ok {
				out.WriteString(content)
			}
		}
	}
	return out.String()
}

// b4TwinmindRefresh exchanges a Firebase refresh token for a fresh ID
// token. It needs Twinmind's public Firebase web API key.
func b4TwinmindRefresh(ctx context.Context, refreshToken, firebaseKey string) (string, error) {
	if refreshToken == "" {
		return "", fmt.Errorf("no refresh token")
	}
	if firebaseKey == "" {
		return "", fmt.Errorf("twinmind token refresh needs the public Firebase web API key: add \"firebaseApiKey\" to the JSON credential or set TWINMIND_FIREBASE_API_KEY, or paste a fresh Bearer JWT from app.twinmind.com")
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	endpoint := b4FirebaseToken + "?key=" + url.QueryEscape(firebaseKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := webClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	token := b4StringValue(doc["id_token"])
	if token == "" {
		token = b4StringValue(doc["access_token"])
	}
	if resp.StatusCode >= 400 || !b4LooksLikeJWT(token) {
		return "", fmt.Errorf("twinmind Firebase refresh returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	return token, nil
}

func twinmindWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	query := b4TwinmindQuery(body)
	if query == "" {
		return http.StatusBadRequest, "", fmt.Errorf("twinmind needs a non-empty user message")
	}
	fields := b4SecretFields(secret)
	access := b4Field(fields, "accessToken", "access_token")
	if !b4LooksLikeJWT(access) {
		access = b4Field(fields, "", "apiKey", "api_key", "token")
	}
	access = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(access), "Bearer "))
	refresh := b4Field(fields, "refreshToken", "refresh_token", "firebaseRefreshToken")
	if refresh == "" {
		// A bare non-JWT credential is treated as a refresh token.
		if bare := fields[""]; bare != "" && !b4LooksLikeJWT(bare) {
			refresh = bare
		}
	}
	firebaseKey := b4Field(fields, "firebaseApiKey", "firebase_api_key", "firebaseKey")
	if firebaseKey == "" {
		firebaseKey = strings.TrimSpace(os.Getenv("TWINMIND_FIREBASE_API_KEY"))
	}

	if !b4TwinmindFresh(access) && refresh != "" {
		token, err := b4TwinmindRefresh(ctx, refresh, firebaseKey)
		if err != nil {
			return http.StatusUnauthorized, "", err
		}
		access = token
	}
	if !b4LooksLikeJWT(access) {
		return http.StatusUnauthorized, "", fmt.Errorf("twinmind needs a Firebase Bearer JWT or stsTokenManager JSON (accessToken + refreshToken) copied from app.twinmind.com browser storage")
	}

	timezone := strings.TrimSpace(os.Getenv("TZ"))
	if timezone == "" {
		timezone = "UTC"
	}
	payload := map[string]any{
		"type":             "app",
		"version":          1,
		"response_version": 1,
		"query":            query,
		"model":            map[string]any{"model_name": b4TwinmindModel(model)},
		"context":          nil,
		"client": map[string]any{
			"platform":    "web",
			"timezone":    timezone,
			"client_time": time.Now().UTC().Format(time.RFC3339),
			"locale":      "en",
		},
		"capabilities": map[string]any{
			"allow_web_search":   false,
			"allow_notes_access": false,
		},
		"mode": "private",
	}
	raw, _ := json.Marshal(payload)

	post := func(token string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b4TwinmindChat, bytes.NewReader(raw))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("User-Agent", chromeUserAgent)
		resp, err := webClient().Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		data := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
			emitDelta(ctx, b4TwinmindText([]byte(line)))
		})
		return resp.StatusCode, data, nil
	}

	status, data, err := post(access)
	if err != nil {
		return 0, "", err
	}
	if status == http.StatusUnauthorized && refresh != "" {
		token, refreshErr := b4TwinmindRefresh(ctx, refresh, firebaseKey)
		if refreshErr != nil {
			return http.StatusUnauthorized, "", refreshErr
		}
		status, data, err = post(token)
		if err != nil {
			return 0, "", err
		}
	}
	if status >= 400 {
		return status, "", fmt.Errorf("twinmind returned HTTP %d: %s", status, clip(data))
	}
	text := b4TwinmindText(data)
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("twinmind returned no assistant text: %s", clip(data))
	}
	return status, text, nil
}
