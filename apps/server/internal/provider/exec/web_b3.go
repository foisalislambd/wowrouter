package exec

// Batch B3 web-login executors: Poe (poe.com), PromptQL (prompt.ql.app)
// and SYNTX (syntx.ai). Endpoints, headers and payload shapes follow the
// OmniRoute executors poe-web.ts, promptql.ts (+ promptql/) and
// syntx.ts/syntxChat.ts/syntxExecute.ts (MIT); see THIRD_PARTY_NOTICES.md.
//
// All three are stateless per call, like the other web executors here:
// PromptQL starts a fresh thread and SYNTX a fresh chat each time, with the
// conversation history flattened into the first message. OmniRoute's sticky
// thread/chat reuse, tool-call emulation and image upload are not ported;
// the returned value is assistant text only.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Poe

const (
	b3PoeBase   = "https://www.poe.com"
	b3PoeGQLURL = b3PoeBase + "/api/gql_POST"
	b3PoeUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

// b3PoeModels maps client model ids to Poe bot names; unknown ids pass
// through unchanged, so any Poe bot handle works as the model.
var b3PoeModels = map[string]string{
	"gpt-4o":            "GPT-4o",
	"gpt-4-turbo":       "GPT-4-Turbo",
	"claude-3.5-sonnet": "Claude-3.5-Sonnet",
	"claude-3-opus":     "Claude-3-Opus",
	"gemini-2.0-flash":  "Gemini-2.0-Flash",
	"llama-3-70b":       "Llama-3-70B",
	"mixtral-8x22b":     "Mixtral-8x22B",
	"poe-default":       "Assistant",
	"default":           "Assistant",
	"auto":              "Assistant",
}

var b3PoeCookieRe = regexp.MustCompile(`p-b=([^;\s]+)`)

// b3PoeCookie extracts the p-b value from a bare value, a full Cookie header
// or a JSON secret wrapper.
func b3PoeCookie(secret string) string {
	raw := strings.TrimSpace(accessToken(secret))
	if m := b3PoeCookieRe.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	return raw
}

func poeWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	pb := b3PoeCookie(secret)
	if pb == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("poe web needs the p-b cookie from poe.com (DevTools → Application → Cookies → p-b)")
	}
	_, system := chatText(body)
	prompt := b3LastUserText(body)
	if system != "" && prompt != "" {
		prompt = system + "\n\n" + prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("poe web needs a user message")
	}
	bot := b3PoeModels[strings.ToLower(strings.TrimSpace(model))]
	if bot == "" {
		bot = strings.TrimSpace(model)
	}
	if bot == "" {
		bot = "Assistant"
	}
	payload := map[string]any{
		"operationName": "ChatViewQuery",
		"query": "query ChatViewQuery($bot: String!, $query: String!) {\n" +
			"  chatWithBot(bot: $bot, query: $query) {\n    messageId\n    text\n    state\n  }\n}",
		"variables": map[string]any{"bot": bot, "query": prompt},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b3PoeGQLURL, bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	browserHeaders(req, b3PoeBase)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", b3PoeUA)
	req.Header.Set("Cookie", "p-b="+pb)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("poe web returned HTTP %d: %s", resp.StatusCode, clip(rawBody))
	}
	// GraphQL errors ride in a 200 body; b3PoeParse surfaces them.
	text, err := b3PoeParse(rawBody)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	return resp.StatusCode, text, nil
}

func b3PoeParse(body []byte) (string, error) {
	var doc struct {
		Data struct {
			ChatWithBot struct {
				Text  string `json:"text"`
				State string `json:"state"`
			} `json:"chatWithBot"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &doc) != nil {
		return "", fmt.Errorf("poe web returned a non-JSON body: %s", clip(body))
	}
	if len(doc.Errors) > 0 {
		msgs := make([]string, 0, len(doc.Errors))
		for _, e := range doc.Errors {
			if e.Message != "" {
				msgs = append(msgs, e.Message)
			}
		}
		return "", fmt.Errorf("poe web GraphQL error: %s", strings.Join(msgs, "; "))
	}
	if strings.TrimSpace(doc.Data.ChatWithBot.Text) == "" {
		return "", fmt.Errorf("poe web returned empty content (check the p-b cookie is still logged in)")
	}
	return doc.Data.ChatWithBot.Text, nil
}

// ------------------------------------------------------------ PromptQL

const (
	b3PromptqlGQLURL     = "https://data.prompt.ql.app/promptql/playground-v2-hge/v1/graphql"
	b3PromptqlRefreshURL = "https://auth.pro.ql.app/ddn/project/token"
	b3PromptqlOrigin     = "https://prompt.ql.app"
	b3PromptqlUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
	b3PromptqlPollTotal  = 180 * time.Second
)

// b3PromptqlPollEvery is a var so tests can poll without real delays.
var b3PromptqlPollEvery = 1200 * time.Millisecond

const b3PromptqlStartWithModel = `
mutation StartThreadWithModel(
  $message: String!
  $projectId: String!
  $timezone: String!
  $llmConfigId: String!
  $uploads: [UserUploadInput!]
  $agentResponseConfig: String
) {
  start_thread(
    message: $message
    projectId: $projectId
    timezone: $timezone
    llmConfigId: $llmConfigId
    roomless: true
    uploads: $uploads
    agentResponseConfig: $agentResponseConfig
  ) {
    thread_id
    title
    created_at
    thread_events { thread_event_id created_at event_data }
  }
}`

const b3PromptqlStartRoomless = `
mutation StartThreadRoomless(
  $message: String!
  $projectId: String!
  $timezone: String!
  $uploads: [UserUploadInput!]
  $agentResponseConfig: String
) {
  start_thread(
    message: $message
    projectId: $projectId
    timezone: $timezone
    roomless: true
    uploads: $uploads
    agentResponseConfig: $agentResponseConfig
  ) {
    thread_id
    title
    created_at
    thread_events { thread_event_id created_at event_data }
  }
}`

const b3PromptqlThreadEvents = `
query QueryThreadEvents($thread_id: uuid!, $after_event_id: bigint!) {
  thread_events(
    where: {
      thread_id: {_eq: $thread_id}
      thread_event_id: {_gt: $after_event_id}
    }
    order_by: {thread_event_id: asc}
  ) {
    thread_event_id
    thread_id
    event_data
    created_at
    user_id
  }
}`

// b3PromptqlModels is OmniRoute's offline FetchLlmConfigs seed:
// client model id -> llm_config uuid used as llmConfigId on start_thread.
var b3PromptqlModels = map[string]string{
	"bedrock-claude-fable-5":    "c47a1e57-2fca-4cfe-913a-5fb821079f50",
	"bedrock-claude-opus-5":     "8aed42aa-f7c8-48f9-8238-5046bbc0f4f7",
	"bedrock-claude-sonnet-4-5": "0abcbc61-dbef-4958-96b9-e0cde7e3ad8f",
	"deepseek-v4-pro-0813":      "255de820-3615-4921-a5fe-85b4af9e37a4",
	"deepseek-v4-flash-0731":    "22d8bd9a-3c48-4e27-a4f8-dc67ad2242b7",
	"gemini-3.1-pro-preview":    "17703a97-41a4-469d-b5d4-7356f1c28948",
	"gemini-3.7-flash":          "60754535-a5e8-4ae7-acf2-43d046771700",
	"gpt-5.6-sol":               "4914e63d-ea29-45dc-9a85-c367b1ad0be5",
	"gpt-5.6-terra":             "4e627eb9-a199-4a90-8050-b734b6ee5fda",
	"gpt-5.6-luna":              "5eac2efb-7951-4da6-9a32-bfb31b1a7788",
	"xai-grok-4-6":              "673e97ba-7b15-4213-8984-9b2477ee3409",
	"kimi-k3":                   "2a751e62-e281-4ab0-9be0-b05a6f8603db",
	"glm-5.2":                   "d2694d4d-4285-4d3c-ada5-aea5956375d4",
	"minimax-m3":                "c4028069-0eb9-4a31-825c-a1cff9e5a085",
}

type b3PromptqlCreds struct {
	token     string
	projectID string
	cookie    string
	timezone  string
}

// b3PromptqlSecret accepts a bare JWT, "Bearer <jwt>", or a JSON wrapper
// {token|access_token|jwt, projectId|project_id, cookie, timezone}.
func b3PromptqlSecret(secret string) b3PromptqlCreds {
	creds := b3PromptqlCreds{timezone: "UTC"}
	raw := strings.TrimSpace(secret)
	if strings.HasPrefix(raw, "{") {
		var doc map[string]any
		if json.Unmarshal([]byte(raw), &doc) == nil {
			creds.token = b3FirstString(doc, "token", "access_token", "accessToken", "jwt", "bearer", "api_key", "apiKey")
			creds.projectID = b3FirstString(doc, "projectId", "project_id", "x-hasura-project-id")
			creds.cookie = b3FirstString(doc, "cookie", "sessionCookie", "authCookie")
			if tz := b3FirstString(doc, "timezone", "tz"); tz != "" {
				creds.timezone = tz
			}
		}
	}
	if creds.token == "" {
		creds.token = accessToken(secret)
	}
	creds.token = b3StripBearer(creds.token)
	if creds.projectID == "" {
		creds.projectID = b3PromptqlProjectID(creds.token)
	}
	return creds
}

func b3FirstString(doc map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := doc[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func b3StripBearer(token string) string {
	token = strings.TrimSpace(token)
	if len(token) > 7 && strings.EqualFold(token[:7], "bearer ") {
		return strings.TrimSpace(token[7:])
	}
	return token
}

func b3JWTPayload(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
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

var b3UUIDRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// b3PromptqlProjectID reads the project id from a playground enrich-token
// (https://promptql.hasura.io claims) or a DDN token (aud = project uuid).
func b3PromptqlProjectID(token string) string {
	payload := b3JWTPayload(token)
	if payload == nil {
		return ""
	}
	if hasura, ok := payload["https://promptql.hasura.io"].(map[string]any); ok {
		if id := b3FirstString(hasura, "x-hasura-project-id"); id != "" {
			return id
		}
	}
	if id := b3FirstString(payload, "project_id", "projectId"); id != "" {
		return id
	}
	switch aud := payload["aud"].(type) {
	case string:
		if b3UUIDRe.MatchString(strings.TrimSpace(aud)) {
			return strings.TrimSpace(aud)
		}
	case []any:
		for _, item := range aud {
			if text, ok := item.(string); ok && b3UUIDRe.MatchString(strings.TrimSpace(text)) {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

// b3PromptqlTokenKind reports "playground" (chat-capable enrich-token),
// "ddn" (credits-only project token) or "" when it cannot tell.
func b3PromptqlTokenKind(token string) string {
	payload := b3JWTPayload(token)
	if payload == nil {
		return ""
	}
	if hasura, ok := payload["https://promptql.hasura.io"].(map[string]any); ok {
		if b3FirstString(hasura, "x-hasura-project-id") != "" {
			return "playground"
		}
	}
	iss := strings.ToLower(b3FirstString(payload, "iss"))
	if strings.Contains(iss, "enrich-token") {
		return "playground"
	}
	if aud, ok := payload["aud"].(string); ok && strings.EqualFold(aud, "promptql.hasura.io") {
		return "playground"
	}
	if parsed, err := url.Parse(iss); err == nil {
		host := strings.ToLower(parsed.Hostname())
		for _, trusted := range []string{"auth.pro.hasura.io", "auth.pro.ql.app"} {
			if host == trusted || strings.HasSuffix(host, "."+trusted) {
				return "ddn"
			}
		}
	}
	if aud, ok := payload["aud"].(string); ok && b3UUIDRe.MatchString(strings.TrimSpace(aud)) {
		return "ddn"
	}
	return ""
}

func b3JWTExpired(token string) bool {
	payload := b3JWTPayload(token)
	if payload == nil {
		return false
	}
	exp, ok := payload["exp"].(float64)
	if !ok || exp == 0 {
		return false
	}
	return time.Now().Unix() >= int64(exp)-30
}

// b3PromptqlRefresh is OmniRoute's best-effort token refresh: it needs the
// browser session cookies, supplied via the JSON secret wrapper.
func b3PromptqlRefresh(ctx context.Context, creds b3PromptqlCreds) string {
	if creds.cookie == "" || creds.projectID == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b3PromptqlRefreshURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("X-Hasura-Project-Id", creds.projectID)
	req.Header.Set("Origin", b3PromptqlOrigin)
	req.Header.Set("Referer", b3PromptqlOrigin+"/")
	req.Header.Set("Cookie", creds.cookie)
	req.Header.Set("User-Agent", b3PromptqlUA)
	resp, err := webClient().Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return ""
	}
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if strings.HasPrefix(text, "eyJ") {
		return b3StripBearer(text)
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		return b3StripBearer(b3FirstString(doc, "token", "accessToken", "access_token", "jwt"))
	}
	return ""
}

func b3PromptqlConfigID(model string) string {
	id := strings.TrimSpace(model)
	id = strings.TrimPrefix(id, "promptql/")
	id = strings.TrimPrefix(id, "pql/")
	if b3UUIDRe.MatchString(id) {
		return id
	}
	return b3PromptqlModels[strings.ToLower(id)]
}

// b3PromptqlGQL runs one GraphQL document and returns its data object.
func b3PromptqlGQL(ctx context.Context, token, operation, query string, variables map[string]any) (map[string]any, int, error) {
	raw, _ := json.Marshal(map[string]any{
		"query": query, "variables": variables, "operationName": operation,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b3PromptqlGQLURL, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", b3PromptqlOrigin)
	req.Header.Set("Referer", b3PromptqlOrigin+"/")
	req.Header.Set("User-Agent", b3PromptqlUA)
	resp, err := webClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var doc struct {
		Data   map[string]any `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &doc) != nil {
		return nil, resp.StatusCode, fmt.Errorf("promptql returned a non-JSON GraphQL body (HTTP %d): %s", resp.StatusCode, clip(body))
	}
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, fmt.Errorf("promptql GraphQL HTTP %d: %s", resp.StatusCode, clip(body))
	}
	if len(doc.Errors) > 0 {
		msgs := make([]string, 0, len(doc.Errors))
		for _, e := range doc.Errors {
			if e.Message != "" {
				msgs = append(msgs, e.Message)
			}
		}
		return nil, http.StatusBadGateway, fmt.Errorf("promptql GraphQL error: %s", strings.Join(msgs, "; "))
	}
	return doc.Data, resp.StatusCode, nil
}

type b3PromptqlEvent struct {
	ID   string
	Data any
}

func b3PromptqlEvents(value any) []b3PromptqlEvent {
	rows, _ := value.([]any)
	events := make([]b3PromptqlEvent, 0, len(rows))
	for _, row := range rows {
		rec, ok := row.(map[string]any)
		if !ok {
			continue
		}
		events = append(events, b3PromptqlEvent{
			ID:   b3EventID(rec["thread_event_id"]),
			Data: rec["event_data"],
		})
	}
	return events
}

func b3EventID(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return fmt.Sprintf("%d", int64(typed))
	case json.Number:
		return typed.String()
	default:
		return "0"
	}
}

// b3PromptqlFinalText extracts the assistant reply from one AgentMessage
// event: the final_response.message leaf, or <final_response> XML embedded
// in response_text on older builds.
func b3PromptqlFinalText(eventData any) string {
	var hits []string
	var responseText string
	var walk func(node any, path string)
	walk = func(node any, path string) {
		switch typed := node.(type) {
		case string:
			lower := strings.ToLower(path)
			if strings.HasSuffix(lower, "final_response.message") {
				hits = append(hits, typed)
			} else if strings.HasSuffix(lower, "response_text") && responseText == "" {
				responseText = typed
			}
		case map[string]any:
			for key, child := range typed {
				next := key
				if path != "" {
					next = path + "." + key
				}
				walk(child, next)
			}
		case []any:
			for i, child := range typed {
				walk(child, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(eventData, "")
	if len(hits) > 0 {
		return hits[len(hits)-1]
	}
	if start := strings.Index(responseText, "<final_response>"); start >= 0 {
		rest := responseText[start+len("<final_response>"):]
		if end := strings.Index(rest, "</final_response>"); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	return ""
}

func b3PromptqlIsAgent(eventData any) bool {
	rec, ok := eventData.(map[string]any)
	if !ok {
		return false
	}
	_, has := rec["AgentMessage"]
	return has
}

func promptqlWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	creds := b3PromptqlSecret(secret)
	if creds.token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("promptql needs the Bearer JWT from prompt.ql.app (DevTools → Network → graphql on data.prompt.ql.app → Authorization); use the enrich-token JWT, not the DDN/project token")
	}
	if b3JWTExpired(creds.token) {
		if refreshed := b3PromptqlRefresh(ctx, creds); refreshed != "" {
			creds.token = refreshed
			if creds.projectID == "" {
				creds.projectID = b3PromptqlProjectID(creds.token)
			}
		}
	}
	if creds.projectID == "" {
		return http.StatusBadRequest, "", fmt.Errorf("promptql missing projectId: use a playground JWT carrying x-hasura-project-id, or a JSON secret {\"token\":…,\"projectId\":…}")
	}
	if b3PromptqlTokenKind(creds.token) == "ddn" {
		return http.StatusUnauthorized, "", fmt.Errorf("promptql: this JWT is a DDN/project token (credits only); copy the Authorization Bearer JWT from a graphql request on data.prompt.ql.app (iss=enrich-token) instead")
	}
	message := b3Transcript(body)
	if strings.TrimSpace(message) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("promptql needs a user message")
	}
	if !strings.Contains(message, "<agent_mention") {
		message = "<agent_mention /> " + message
	}

	start := func(operation, query string, variables map[string]any) (map[string]any, int, error) {
		data, status, err := b3PromptqlGQL(ctx, creds.token, operation, query, variables)
		if err != nil {
			return nil, status, err
		}
		thread, _ := data["start_thread"].(map[string]any)
		if thread == nil || b3FirstString(thread, "thread_id") == "" {
			return nil, http.StatusBadGateway, fmt.Errorf("promptql start_thread returned no thread_id")
		}
		return thread, status, nil
	}
	roomlessVars := map[string]any{
		"message": message, "projectId": creds.projectID, "timezone": creds.timezone,
		"uploads": []any{}, "agentResponseConfig": "force_respond",
	}
	var thread map[string]any
	var status int
	var err error
	if configID := b3PromptqlConfigID(model); configID != "" {
		vars := map[string]any{}
		for key, value := range roomlessVars {
			vars[key] = value
		}
		vars["llmConfigId"] = configID
		thread, status, err = start("StartThreadWithModel", b3PromptqlStartWithModel, vars)
		if err != nil {
			// OmniRoute falls back to the roomless mutation when the
			// configured llmConfigId is stale.
			thread, status, err = start("StartThreadRoomless", b3PromptqlStartRoomless, roomlessVars)
		}
	} else {
		thread, status, err = start("StartThreadRoomless", b3PromptqlStartRoomless, roomlessVars)
	}
	if err != nil {
		return b3PromptqlStatus(status, err), "", err
	}
	threadID := b3FirstString(thread, "thread_id")
	after := "0"
	if seed := b3PromptqlEvents(thread["thread_events"]); len(seed) > 0 {
		after = seed[len(seed)-1].ID
	}

	text, err := b3PromptqlPoll(ctx, creds.token, threadID, after)
	if err != nil {
		return b3PromptqlStatus(0, err), "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("promptql returned empty content")
	}
	return http.StatusOK, text, nil
}

func b3PromptqlStatus(status int, err error) int {
	if status != 0 {
		return status
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "jwt") || strings.Contains(msg, "expired") ||
		strings.Contains(msg, "unauthorized") || strings.Contains(msg, "401"):
		return http.StatusUnauthorized
	case strings.Contains(msg, "timeout"):
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}

// b3PromptqlPoll waits for the AgentMessage final response on thread_events;
// the start_thread mutation itself only returns the user message.
func b3PromptqlPoll(ctx context.Context, token, threadID, after string) (string, error) {
	deadline := time.Now().Add(b3PromptqlPollTotal)
	cursor := after
	best := ""
	sawFinal := false
	seen := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		data, _, err := b3PromptqlGQL(ctx, token, "QueryThreadEvents", b3PromptqlThreadEvents,
			map[string]any{"thread_id": threadID, "after_event_id": cursor})
		if err != nil {
			return "", err
		}
		for _, event := range b3PromptqlEvents(data["thread_events"]) {
			seen++
			cursor = event.ID
			if !b3PromptqlIsAgent(event.Data) {
				continue
			}
			if msg := b3PromptqlFinalText(event.Data); msg != "" {
				best = msg
				sawFinal = true
			}
			raw, _ := json.Marshal(event.Data)
			if strings.Contains(string(raw), "final_response_sent") && best != "" {
				return best, nil
			}
		}
		if sawFinal && best != "" {
			return best, nil
		}
		if time.Now().After(deadline) {
			if best != "" {
				return best, nil
			}
			return "", fmt.Errorf("promptql stream timeout after %s (thread %s, events=%d)", b3PromptqlPollTotal, threadID, seen)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(b3PromptqlPollEvery):
		}
	}
}

// ---------------------------------------------------------------- SYNTX

const (
	b3SyntxAPIBase    = "https://api.syntx.ai"
	b3SyntxSSEOrigin  = "https://sse.syntx.ai"
	b3SyntxSite       = "https://syntx.ai/"
	b3SyntxChatsURL   = b3SyntxAPIBase + "/api/v1/chats"
	b3SyntxGenerate   = b3SyntxAPIBase + "/api/v1/llm/generate"
	b3SyntxUA         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
	b3SyntxDefault    = "gpt-5-nano-2025-08-07"
	b3SyntxMaxChars   = 200_000
	b3SyntxNativeTool = "search,code,shell"
)

func b3SyntxToken(secret string) string {
	return b3StripBearer(accessToken(secret))
}

func b3LooksLikeJWT(token string) bool {
	return strings.HasPrefix(token, "eyJ") && len(strings.Split(token, ".")) == 3
}

func b3SyntxModel(model string) string {
	id := strings.TrimSpace(model)
	id = strings.TrimPrefix(id, "syntx/")
	id = strings.TrimPrefix(id, "stx/")
	if id == "" || id == "auto" || id == "default" {
		return b3SyntxDefault
	}
	return id
}

// b3SyntxAIName is the ?ai_name= family SYNTX routes the generate call to.
func b3SyntxAIName(model string) string {
	id := strings.ToLower(b3SyntxModel(model))
	switch {
	case id == "sonar" || strings.Contains(id, "perplexity") || strings.HasPrefix(id, "pplx"):
		return "perplexity"
	case strings.HasPrefix(id, "claude"):
		return "claude"
	case strings.HasPrefix(id, "gemini"):
		return "gemini"
	case strings.HasPrefix(id, "qwen"):
		return "qwen"
	case strings.HasPrefix(id, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(id, "grok"):
		return "grok"
	case strings.HasPrefix(id, "glm") || strings.HasPrefix(id, "zai"):
		return "zai"
	default:
		return "chatgpt"
	}
}

func b3SyntxHeaders(req *http.Request, token string) {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", "https://syntx.ai")
	req.Header.Set("Referer", b3SyntxSite)
	req.Header.Set("User-Agent", b3SyntxUA)
}

// b3SyntxJSON posts one JSON step and returns the decoded object.
func b3SyntxJSON(ctx context.Context, token, endpoint string, payload map[string]any) (map[string]any, int, error) {
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	b3SyntxHeaders(req, token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := webClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, fmt.Errorf("syntx %s returned HTTP %d: %s", req.URL.Path, resp.StatusCode, clip(body))
	}
	var doc map[string]any
	if json.Unmarshal(bytes.TrimSpace(body), &doc) != nil {
		return nil, resp.StatusCode, fmt.Errorf("syntx %s returned a non-JSON body: %s", req.URL.Path, clip(body))
	}
	return doc, resp.StatusCode, nil
}

func b3SyntxThinking(body []byte, model string) bool {
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		if doc["thinking"] == true {
			return true
		}
		if thinking, ok := doc["thinking"].(map[string]any); ok {
			kind := strings.ToLower(b3FirstString(thinking, "type"))
			if kind == "enabled" || kind == "auto" {
				return true
			}
			if budget, ok := thinking["budget_tokens"].(float64); ok && budget > 0 {
				return true
			}
		}
		effort := b3FirstString(doc, "reasoning_effort")
		if reasoning, ok := doc["reasoning"].(map[string]any); ok && effort == "" {
			effort = b3FirstString(reasoning, "effort")
		}
		switch strings.ToLower(effort) {
		case "", "none", "minimal", "disabled", "false":
		default:
			return true
		}
	}
	return strings.Contains(strings.ToLower(model), "thinking")
}

func b3SyntxDeepResearch(body []byte) bool {
	var doc map[string]any
	return json.Unmarshal(body, &doc) == nil && doc["syntx_deep_research"] == true
}

// b3SyntxNativeTools mirrors OmniRoute: SYNTX's own search/code/shell tools
// stay on unless the client explicitly sent an empty tools array.
func b3SyntxNativeTools(body []byte) []string {
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		if tools, ok := doc["tools"].([]any); ok && len(tools) == 0 {
			return []string{}
		}
	}
	return strings.Split(b3SyntxNativeTool, ",")
}

func b3SyntxTitle(text string) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	if cleaned == "" {
		return "New chat"
	}
	if len(cleaned) > 80 {
		return cleaned[:77] + "..."
	}
	return cleaned
}

// b3SyntxCap keeps the flattened transcript inside SYNTX's ~200k input cap
// with a head+tail strip, as OmniRoute does.
func b3SyntxCap(text string) string {
	if len(text) <= b3SyntxMaxChars {
		return text
	}
	omitted := len(text) - b3SyntxMaxChars
	marker := fmt.Sprintf("\n...[logical strip: %d chars omitted to fit SYNTX %d cap]...\n", omitted, b3SyntxMaxChars)
	budget := b3SyntxMaxChars - len(marker)
	head := budget * 55 / 100
	tail := budget - head
	return strings.TrimRight(text[:head], " \t\n") + marker + strings.TrimLeft(text[len(text)-tail:], " \t\n")
}

func b3SyntxStreamURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" &&
		parsed.Scheme+"://"+parsed.Host == b3SyntxSSEOrigin &&
		strings.HasPrefix(parsed.Path, "/stream/")
}

// b3SyntxSSEText decodes the generate stream: {type:"content"} deltas,
// {type:"usage_final"} (ignored here), {type:"error"}, then [DONE].
func b3SyntxSSEText(body []byte) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(string(body), "\n") {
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
		switch b3FirstString(event, "type") {
		case "content":
			if content, ok := event["content"].(string); ok {
				out.WriteString(content)
			}
		case "error":
			msg := b3FirstString(event, "message", "content")
			if msg == "" {
				msg = "syntx stream error"
			}
			return out.String(), fmt.Errorf("syntx stream error: %s", msg)
		}
	}
	return out.String(), nil
}

func syntxWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := b3SyntxToken(secret)
	if !b3LooksLikeJWT(token) {
		return http.StatusUnauthorized, "", fmt.Errorf("syntx needs the Authorization Bearer JWT from syntx.ai (DevTools → Network → any api.syntx.ai request)")
	}
	text := b3SyntxCap(b3SyntxFlatten(body))
	if strings.TrimSpace(text) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("syntx needs a non-empty user message")
	}
	modelID := b3SyntxModel(model)

	chat, status, err := b3SyntxJSON(ctx, token, b3SyntxChatsURL, map[string]any{
		"title": b3SyntxTitle(b3FirstUserText(body)), "scope": "text",
	})
	if err != nil {
		if status == 0 {
			status = http.StatusBadGateway
		}
		return status, "", fmt.Errorf("syntx create chat failed: %w", err)
	}
	chatUUID := b3FirstString(chat, "uuid")
	if chatUUID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("syntx create chat returned no uuid")
	}

	generateURL := b3SyntxGenerate + "?ai_name=" + url.QueryEscape(b3SyntxAIName(modelID))
	job, status, err := b3SyntxJSON(ctx, token, generateURL, map[string]any{
		"chat_uuid":     chatUUID,
		"text":          text,
		"model":         modelID,
		"thinking":      b3SyntxThinking(body, modelID),
		"plan":          false,
		"deep_research": b3SyntxDeepResearch(body),
		"tools":         b3SyntxNativeTools(body),
	})
	if err != nil {
		if status == 0 {
			status = http.StatusBadGateway
		}
		return status, "", fmt.Errorf("syntx generate failed: %w", err)
	}
	streamURL := b3FirstString(job, "stream_url")
	if !b3SyntxStreamURL(streamURL) {
		return http.StatusBadGateway, "", fmt.Errorf("syntx generate returned an invalid stream URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return 0, "", err
	}
	// The stream URL is self-authorizing; OmniRoute sends no Bearer here.
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Referer", b3SyntxSite)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw := streamBody(ctx, resp.Body, resp.StatusCode, 8<<20, func(line string) {
		if delta, err := b3SyntxSSEText([]byte(line)); err == nil {
			emitDelta(ctx, delta)
		}
	})
	if resp.StatusCode >= 400 {
		return resp.StatusCode, "", fmt.Errorf("syntx stream returned HTTP %d: %s", resp.StatusCode, clip(raw))
	}
	answer, err := b3SyntxSSEText(raw)
	if err != nil {
		return http.StatusBadGateway, "", err
	}
	if strings.TrimSpace(answer) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("syntx stream returned empty content")
	}
	return http.StatusOK, answer, nil
}

// ------------------------------------------------------- shared helpers

type b3Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Name    string          `json:"name"`
}

func b3Messages(body []byte) []b3Message {
	var doc struct {
		Messages []b3Message `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	return doc.Messages
}

func b3LastUserText(body []byte) string {
	messages := b3Messages(body)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" || messages[i].Role == "human" {
			return strings.TrimSpace(messageText(messages[i].Content))
		}
	}
	return ""
}

func b3FirstUserText(body []byte) string {
	for _, message := range b3Messages(body) {
		if message.Role == "user" || message.Role == "human" {
			if text := strings.TrimSpace(messageText(message.Content)); text != "" {
				return text
			}
		}
	}
	return ""
}

// b3Transcript flattens history for a fresh PromptQL thread: a lone user
// turn (plus system) goes as-is, longer histories keep role labels so the
// agent still sees the earlier turns.
func b3Transcript(body []byte) string {
	messages := b3Messages(body)
	_, system := chatText(body)
	turns := 0
	for _, message := range messages {
		if message.Role == "user" || message.Role == "assistant" {
			turns++
		}
	}
	if turns <= 1 {
		text := b3LastUserText(body)
		if system != "" && text != "" {
			return system + "\n\n" + text
		}
		return text
	}
	var parts []string
	if system != "" {
		parts = append(parts, "System: "+system)
	}
	for _, message := range messages {
		text := strings.TrimSpace(messageText(message.Content))
		if text == "" {
			continue
		}
		switch message.Role {
		case "user", "human":
			parts = append(parts, "User: "+text)
		case "assistant":
			parts = append(parts, "Assistant: "+text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// b3SyntxFlatten is OmniRoute's role-tagged flatten for a fresh SYNTX chat.
func b3SyntxFlatten(body []byte) string {
	var parts []string
	for _, message := range b3Messages(body) {
		text := messageText(message.Content)
		switch message.Role {
		case "system", "developer":
			parts = append(parts, "<system>\n"+text+"\n</system>")
		case "user", "human":
			parts = append(parts, "<user>\n"+text+"\n</user>")
		case "assistant":
			parts = append(parts, "<assistant>\n"+text+"\n</assistant>")
		case "tool", "function":
			name := message.Name
			if name == "" {
				name = "tool"
			}
			parts = append(parts, fmt.Sprintf("<tool_result name=%q>\n%s\n</tool_result>", name, text))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}
