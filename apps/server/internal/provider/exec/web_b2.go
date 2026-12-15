package exec

// Web-login executors for notion-web, notrack-web and perplexity-web.
// Wire shapes follow OmniRoute (MIT): cookie-authenticated internal
// endpoints, browser-like headers, NDJSON/SSE stream parsing. None of
// these providers has a public inference API, so a missing/expired
// session surfaces as a clear error instead of a fake success.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- shared b2 helpers ----------

type b2Message struct {
	role string
	text string
}

// b2Messages keeps every role (chatText only keeps system+user).
func b2Messages(body []byte) []b2Message {
	var doc struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var out []b2Message
	for _, m := range doc.Messages {
		text := messageText(m.Content)
		if strings.TrimSpace(text) == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "developer" {
			role = "system"
		}
		out = append(out, b2Message{role: role, text: text})
	}
	return out
}

func b2BodyDoc(body []byte) map[string]any {
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return map[string]any{}
	}
	return doc
}

// b2SecretFields reads a JSON credential blob ({cookie, token_v2, ...});
// a plain secret returns nil.
func b2SecretFields(secret string) map[string]string {
	secret = strings.TrimSpace(secret)
	if !strings.HasPrefix(secret, "{") {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal([]byte(secret), &doc) != nil {
		return nil
	}
	out := map[string]string{}
	for key, value := range doc {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			out[key] = strings.TrimSpace(text)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func b2Field(fields map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := fields[key]; value != "" {
			return value
		}
	}
	return ""
}

// b2CookieValue reads name=value from a Cookie header (case-insensitive).
func b2CookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		part = strings.TrimSpace(part)
		eq := strings.Index(part, "=")
		if eq <= 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(part[:eq]), name) {
			value := strings.TrimSpace(part[eq+1:])
			if decoded, err := url.QueryUnescape(value); err == nil {
				return decoded
			}
			return value
		}
	}
	return ""
}

func b2StripCookiePrefix(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 7 && strings.EqualFold(raw[:7], "cookie:") {
		return strings.TrimSpace(raw[7:])
	}
	return raw
}

// b2UUID formats randomID's 32 hex chars as a UUID.
func b2UUID() string {
	hexID := randomID()
	if len(hexID) != 32 {
		return hexID
	}
	return hexID[:8] + "-" + hexID[8:12] + "-" + hexID[12:16] + "-" + hexID[16:20] + "-" + hexID[20:]
}

func b2Post(ctx context.Context, endpoint string, payload any, setHeaders func(*http.Request)) (int, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	setHeaders(req)
	resp, err := webClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body := streamDoBody(req.Context(), resp.Body, resp.StatusCode, 16<<20)
	return resp.StatusCode, body, nil
}

// ---------- notion-web ----------

const (
	b2NotionBase          = "https://app.notion.com"
	b2NotionInferenceURL  = b2NotionBase + "/api/v3/runInferenceTranscript"
	b2NotionSpacesURL     = b2NotionBase + "/api/v3/getSpaces"
	b2NotionClientVersion = "23.13.20260720.1949"
	b2NotionUserAgent     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"
)

// Friendly picker slug -> internal food codename Notion accepts on the wire.
var b2NotionCodenames = map[string]string{
	"gpt-5.6-sol": "orange-mousse", "gpt-5.6-terra": "orchid-muffin",
	"gpt-5.6-luna": "olive-jellyroll", "gpt-5.5": "opal-quince-medium",
	"gpt-5.4": "oval-kumquat-medium", "gpt-5.4-mini": "oregon-grape-medium",
	"gpt-5.4-nano": "otaheite-apple-medium", "gpt-5.2": "oatmeal-cookie",
	"gemini-3.7-flash": "grapefruit-zeppole", "gemini-3.6-flash": "vertex-gemini-3.6-flash",
	"gemini-3.5-flash": "vertex-gemini-3.5-flash", "gemini-3-flash": "gingerbread",
	"gemini-3.1-pro": "galette-medium-thinking", "fable-5": "acai-budino-high",
	"opus-5.5": "albuquerque-quinn", "opus-5": "agave-flan",
	"opus-4.8": "ambrosia-tart-high", "opus-4.7": "apricot-sorbet-high",
	"opus-4.6": "avocado-froyo-medium", "sonnet-5.5": "achira-donut",
	"sonnet-5": "angel-cake-high", "sonnet-4.6": "almond-croissant-low",
	"haiku-5.5": "amla-jam", "haiku-4.5": "anthropic-haiku-4.5",
}

func b2NotionCodename(model string) string {
	model = strings.TrimSpace(model)
	model = strings.TrimPrefix(model, "notion-web/")
	model = strings.TrimPrefix(model, "nw/")
	if model == "" || model == "notion-ai" {
		return ""
	}
	if codename, ok := b2NotionCodenames[strings.ToLower(model)]; ok {
		return codename
	}
	// Unknown ids pass through: a freshly discovered codename still works.
	return model
}

type b2NotionCreds struct {
	cookie, spaceID, userID, workflowID, contextPageID string
}

func b2NotionCredentials(secret string) b2NotionCreds {
	var creds b2NotionCreds
	if fields := b2SecretFields(secret); fields != nil {
		creds.cookie = b2StripCookiePrefix(b2Field(fields, "cookie"))
		if creds.cookie == "" {
			parts := []string{}
			if token := b2Field(fields, "token_v2", "tokenV2", "access_token", "accessToken", "token", "api_key", "apiKey"); token != "" {
				if strings.Contains(token, "=") {
					parts = append(parts, token)
				} else {
					parts = append(parts, "token_v2="+token)
				}
			}
			if space := b2Field(fields, "space_id", "spaceId"); space != "" {
				parts = append(parts, "space_id="+space)
			}
			if user := b2Field(fields, "notion_user_id", "notionUserId", "user_id", "userId"); user != "" {
				parts = append(parts, "notion_user_id="+user)
			}
			if browser := b2Field(fields, "notion_browser_id", "notionBrowserId"); browser != "" {
				parts = append(parts, "notion_browser_id="+browser)
			}
			creds.cookie = strings.Join(parts, "; ")
		}
		creds.workflowID = b2Field(fields, "workflow_id", "workflowId", "notion_workflow_id", "agent_id")
		creds.contextPageID = b2Field(fields, "context_page_id", "contextPageId")
	} else {
		creds.cookie = b2StripCookiePrefix(secret)
		if creds.cookie != "" && !strings.Contains(creds.cookie, "=") {
			creds.cookie = "token_v2=" + creds.cookie
		}
	}
	creds.spaceID = b2CookieValue(creds.cookie, "space_id")
	if creds.spaceID == "" {
		creds.spaceID = b2CookieValue(creds.cookie, "spaceId")
	}
	for _, name := range []string{"notion_user_id", "notion_user_id_v2", "user_id"} {
		if creds.userID = b2CookieValue(creds.cookie, name); creds.userID != "" {
			break
		}
	}
	if creds.workflowID == "" {
		creds.workflowID = b2CookieValue(creds.cookie, "workflow_id")
	}
	if creds.workflowID == "" {
		creds.workflowID = b2CookieValue(creds.cookie, "notion_workflow_id")
	}
	if creds.contextPageID == "" {
		creds.contextPageID = b2CookieValue(creds.cookie, "context_page_id")
	}
	creds.workflowID = b2NotionWorkflowID(creds.workflowID)
	return creds
}

// b2NotionWorkflowID normalizes a custom-agent id (URL segment or bare hex).
func b2NotionWorkflowID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, "/agent/"); idx >= 0 {
		raw = raw[idx+len("/agent/"):]
		if cut := strings.IndexAny(raw, "?/"); cut >= 0 {
			raw = raw[:cut]
		}
	}
	hexOnly := strings.ReplaceAll(raw, "-", "")
	if len(hexOnly) == 32 && b2IsHex(hexOnly) {
		hexOnly = strings.ToLower(hexOnly)
		return hexOnly[:8] + "-" + hexOnly[8:12] + "-" + hexOnly[12:16] + "-" + hexOnly[16:20] + "-" + hexOnly[20:]
	}
	return strings.ToLower(raw)
}

func b2IsHex(text string) bool {
	for _, r := range text {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return len(text) > 0
}

func b2NotionHeaders(req *http.Request, creds b2NotionCreds, accept string) {
	browserHeaders(req, b2NotionBase)
	req.Header.Set("User-Agent", b2NotionUserAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Sec-Ch-Ua", `"Chromium";v="149", "Not)A;Brand";v="24"`)
	req.Header.Set("Sec-Ch-Ua-Platform", `"Windows"`)
	req.Header.Set("Priority", "u=1, i")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Cookie", creds.cookie)
	req.Header.Set("Notion-Client-Version", b2NotionClientVersion)
	req.Header.Set("Notion-Audit-Log-Platform", "web")
	if creds.spaceID != "" {
		req.Header.Set("X-Notion-Space-Id", creds.spaceID)
	}
	if creds.userID != "" {
		req.Header.Set("X-Notion-Active-User-Header", creds.userID)
	}
	referer := b2NotionBase + "/ai"
	if creds.workflowID != "" {
		referer = b2NotionBase + "/agent/" + strings.ReplaceAll(creds.workflowID, "-", "") + "?wfv=chat"
	}
	req.Header.Set("Referer", referer)
}

// b2NotionResolveSpace fills space/user from POST /api/v3/getSpaces,
// whose shape is {userId: {space: {spaceId: {...}}}}.
func b2NotionResolveSpace(ctx context.Context, creds *b2NotionCreds) {
	status, raw, err := b2Post(ctx, b2NotionSpacesURL, map[string]any{}, func(req *http.Request) {
		b2NotionHeaders(req, *creds, "*/*")
	})
	if err != nil || status >= 400 {
		return
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	// Sorted keys keep the pick deterministic when several spaces exist.
	keys := make([]string, 0, len(doc))
	for key := range doc {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		entry, _ := doc[key].(map[string]any)
		spaces, _ := entry["space"].(map[string]any)
		if len(spaces) == 0 {
			continue
		}
		if creds.userID == "" && !strings.Contains(key, " ") {
			creds.userID = key
		}
		if creds.spaceID == "" {
			spaceIDs := make([]string, 0, len(spaces))
			for id := range spaces {
				spaceIDs = append(spaceIDs, id)
			}
			sort.Strings(spaceIDs)
			creds.spaceID = spaceIDs[0]
		}
		return
	}
	if creds.spaceID == "" {
		if spaces, ok := doc["spaces"].([]any); ok && len(spaces) > 0 {
			if first, ok := spaces[0].(map[string]any); ok {
				creds.spaceID, _ = first["id"].(string)
			}
		}
		if ids, ok := doc["spaceIds"].([]any); ok && len(ids) > 0 {
			creds.spaceID, _ = ids[0].(string)
		}
	}
}

func b2NotionTranscript(messages []b2Message, codename string, creds b2NotionCreds, isFollowUp bool) []any {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	isCustom := creds.workflowID != ""
	config := map[string]any{
		"type": "workflow", "enableAgentAutomations": true,
		"enableAgentIntegrations": true, "enableCustomAgents": true,
		"enableScriptAgent": true, "enableAgentDiffs": true,
		"enableCsvAttachmentSupport": true, "enableComputer": true,
		"enableCreateAndRunThread": true, "enableAgentGenerateImage": !isCustom,
		"useWebSearch": true, "searchScopes": []any{map[string]any{"type": "everything"}},
		"availableConnectors": []any{}, "enableUserSessionContext": false,
		"isCustomAgent": isCustom, "isCustomAgentBuilder": false,
		"isCustomAgentCreate": false, "isAgentResearchRequest": false,
		"useCustomAgentDraft": isCustom, "modelFromUser": !isCustom && codename != "",
		"databaseAgentConfigMode": false, "isOnboardingAgent": false, "isMobile": false,
	}
	if isCustom {
		config["workflowId"] = creds.workflowID
	} else if codename != "" {
		config["model"] = codename
	}
	surface := "ai_module"
	if isCustom {
		surface = "custom_agent"
	}
	contextValue := map[string]any{
		"timezone": "UTC", "surface": surface, "currentDatetime": now,
		"spaceId": creds.spaceID,
	}
	if creds.userID != "" {
		contextValue["userId"] = creds.userID
	}
	if isCustom {
		contextValue["workflowId"] = creds.workflowID
		if creds.contextPageID != "" {
			contextValue["context_page_id"] = creds.contextPageID
		}
	}
	entries := []any{
		map[string]any{"id": b2UUID(), "type": "config", "value": config},
		map[string]any{"id": b2UUID(), "type": "context", "value": contextValue},
	}
	msgs := messages
	if isFollowUp {
		// Partial transcript: only steps after the last assistant turn.
		for i := len(messages) - 1; i >= 0; i-- {
			if messages[i].role == "assistant" {
				msgs = messages[i+1:]
				break
			}
		}
		if len(msgs) == 0 {
			msgs = messages[len(messages)-1:]
		}
	}
	for _, message := range msgs {
		switch message.role {
		case "system":
			if existing, _ := contextValue["instructions"].(string); existing != "" {
				contextValue["instructions"] = existing + "\n" + message.text
			} else {
				contextValue["instructions"] = message.text
			}
		case "assistant":
			entries = append(entries, map[string]any{
				"id": b2UUID(), "type": "agent-inference",
				"value": []any{map[string]any{"type": "text", "content": message.text}},
			})
		default:
			step := map[string]any{
				"id": b2UUID(), "type": "user",
				"value": []any{[]any{message.text}}, "createdAt": now,
			}
			if creds.userID != "" {
				step["userId"] = creds.userID
			}
			entries = append(entries, step)
		}
	}
	return entries
}

func notionWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	creds := b2NotionCredentials(secret)
	if b2CookieValue(creds.cookie, "token_v2") == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("notion web needs the token_v2 cookie: log in at app.notion.com, open DevTools > Application > Cookies, and paste token_v2 (optionally with space_id and notion_user_id)")
	}
	messages := b2Messages(body)
	hasUser := false
	for _, message := range messages {
		if message.role == "user" {
			hasUser = true
		}
	}
	if !hasUser {
		return http.StatusBadRequest, "", fmt.Errorf("notion web needs a user message")
	}
	if instruction := b2StructuredOutputInstruction(b2BodyDoc(body)["response_format"]); instruction != "" {
		messages = append([]b2Message{{role: "system", text: instruction}}, messages...)
	}
	if creds.spaceID == "" || creds.userID == "" {
		b2NotionResolveSpace(ctx, &creds)
	}
	if creds.spaceID == "" {
		return http.StatusBadRequest, "", fmt.Errorf("notion web could not resolve the workspace spaceId: paste space_id from the app.notion.com cookies next to token_v2, or check the token can call getSpaces")
	}
	doc := b2BodyDoc(body)
	threadID, _ := doc["notion_thread_id"].(string)
	if threadID == "" {
		threadID, _ = doc["thread_id"].(string)
	}
	createThread := threadID == ""
	if createThread {
		threadID = b2UUID()
	}
	codename := b2NotionCodename(model)

	attempt := func(create bool) (int, string, bool, error) {
		isCustom := creds.workflowID != ""
		createdSource := "ai_module"
		parent := map[string]any{"table": "space", "id": creds.spaceID, "spaceId": creds.spaceID}
		if isCustom {
			createdSource = "custom_agent"
			parent = map[string]any{"table": "workflow", "id": creds.workflowID, "spaceId": creds.spaceID}
		}
		payload := map[string]any{
			"traceId": b2UUID(), "spaceId": creds.spaceID, "threadId": threadID,
			"createThread": create, "generateTitle": create,
			"asPatchResponse": true, "patchResponseVersion": 2,
			"isPartialTranscript": !create, "saveAllThreadOperations": true,
			"setUnreadState": create, "createdSource": createdSource,
			"threadType": "workflow", "supportsCustomAgentNudgeTranscriptStep": true,
			"isUserInAnySalesAssistedSpace": false, "isSpaceSalesAssisted": false,
			"transcript":          b2NotionTranscript(messages, codename, creds, !create),
			"threadParentPointer": parent,
			"debugOverrides": map[string]any{
				"annotationInferences": map[string]any{}, "cachedInferences": map[string]any{},
				"emitAgentSearchExtractedResults": true, "emitInferences": false,
			},
		}
		status, raw, err := b2Post(withLineDelta(ctx, cumulativeLineDelta(b2NotionParseStream)), b2NotionInferenceURL, payload, func(req *http.Request) {
			b2NotionHeaders(req, creds, "application/x-ndjson")
		})
		if err != nil {
			return 0, "", false, fmt.Errorf("notion web request failed: %w", err)
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return status, "", false, fmt.Errorf("notion web session expired or invalid (HTTP %d): re-paste token_v2 from app.notion.com", status)
		}
		if status >= 400 {
			retryable := status == http.StatusTooManyRequests || status >= 500
			return status, "", retryable, fmt.Errorf("notion web returned HTTP %d: %s", status, clip(raw))
		}
		if message, subType, retryable, found := b2NotionUpstreamError(raw); found {
			code := http.StatusBadGateway
			if retryable {
				code = http.StatusServiceUnavailable
			}
			return code, "", retryable, fmt.Errorf("notion web %s: %s", subType, message)
		}
		text := b2NotionParseStream(raw)
		if text == "" {
			return http.StatusBadGateway, "", true, fmt.Errorf("notion web returned no assistant text (the session may lack AI access, or Notion's edge rejected this client's TLS fingerprint with temporarily-unavailable)")
		}
		return status, text, false, nil
	}

	status, text, retryable, err := attempt(createThread)
	if err != nil && retryable {
		// One retry on the same thread, never re-creating it.
		select {
		case <-ctx.Done():
			return status, "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		status, text, _, err = attempt(false)
	}
	return status, text, err
}

func b2StructuredOutputInstruction(format any) string {
	doc, ok := format.(map[string]any)
	if !ok {
		return ""
	}
	kind, _ := doc["type"].(string)
	if kind != "json_object" && kind != "json_schema" {
		return ""
	}
	lines := []string{
		"Structured output requirement:", "- Return only valid JSON.",
		"- Do not wrap the JSON in markdown fences.",
		"- Do not add prose before or after the JSON.",
	}
	if kind == "json_schema" && doc["json_schema"] != nil {
		if raw, err := json.Marshal(doc["json_schema"]); err == nil {
			lines = append(lines, "- Match this JSON schema: "+string(raw))
		}
	}
	return strings.Join(lines, "\n")
}

// b2NotionParseStream reads the NDJSON patch/record-map response; the
// longest candidate wins (terminal record-map is authoritative).
func b2NotionParseStream(raw []byte) string {
	var legacy, patchFinal, incremental, recordMap string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
		if line == "" || line == "[DONE]" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["type"] {
		case "markdown-chat":
			if value, ok := rec["value"].(string); ok && value != "" {
				patchFinal = value
			}
		case "agent-inference":
			if text := b2NotionAgentText(rec["value"]); text != "" {
				patchFinal = text
			}
		case "patch":
			ops, _ := rec["v"].([]any)
			for _, rawOp := range ops {
				op, _ := rawOp.(map[string]any)
				kind, _ := op["o"].(string)
				path, _ := op["p"].(string)
				switch {
				case kind == "a" && strings.HasSuffix(path, "/value/-"):
					if part, ok := op["v"].(map[string]any); ok {
						if part["type"] == "text" {
							if content, ok := part["content"].(string); ok && content != "" {
								patchFinal = content
							}
						}
						if part["type"] == "markdown-chat" {
							if value, ok := part["value"].(string); ok && value != "" {
								patchFinal = value
							}
						}
					}
				case kind == "a" && strings.HasSuffix(path, "/s/-"):
					if step, ok := op["v"].(map[string]any); ok {
						if text := b2NotionStepText(step); text != "" {
							patchFinal = text
						}
					}
				case (kind == "x" || kind == "p") && strings.Contains(path, "/value"):
					if value, ok := op["v"].(string); ok {
						incremental += value
					}
				}
			}
		default:
			if rec["type"] == "record-map" || rec["recordMap"] != nil {
				source := rec["recordMap"]
				if source == nil {
					source = rec
				}
				if text := b2NotionRecordMapText(source); text != "" {
					recordMap = text
				}
				continue
			}
			if text := b2NotionRichText(rec["value"]); text != "" {
				legacy = text
			}
		}
	}
	best := ""
	for _, candidate := range []string{recordMap, patchFinal, incremental, legacy} {
		candidate = b2NotionSanitize(candidate)
		if len(candidate) > len(best) {
			best = candidate
		}
	}
	return best
}

var b2NotionLangTag = regexp.MustCompile(`(?i)</?lang\b[^>]*/?>`)

func b2NotionSanitize(text string) string {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	text = b2NotionLangTag.ReplaceAllString(text, "")
	return strings.TrimSpace(text)
}

func b2NotionRichText(value any) string {
	segments, ok := value.([]any)
	if !ok {
		return ""
	}
	var out strings.Builder
	for _, segment := range segments {
		if tuple, ok := segment.([]any); ok && len(tuple) > 0 {
			if text, ok := tuple[0].(string); ok {
				out.WriteString(text)
			}
		}
	}
	return out.String()
}

func b2NotionAgentText(value any) string {
	parts, ok := value.([]any)
	if !ok {
		return ""
	}
	var out strings.Builder
	for _, rawPart := range parts {
		part, _ := rawPart.(map[string]any)
		if part["type"] == "text" {
			if content, ok := part["content"].(string); ok {
				out.WriteString(content)
			}
		}
	}
	return out.String()
}

func b2NotionStepText(step map[string]any) string {
	switch step["type"] {
	case "agent-inference":
		return b2NotionAgentText(step["value"])
	case "markdown-chat":
		value, _ := step["value"].(string)
		return value
	}
	return ""
}

func b2NotionRecordMapText(source any) string {
	recordMap, _ := source.(map[string]any)
	threadMessages, _ := recordMap["thread_message"].(map[string]any)
	best := ""
	for _, rawMsg := range threadMessages {
		msg, _ := rawMsg.(map[string]any)
		wrapper, _ := msg["value"].(map[string]any)
		inner, _ := wrapper["value"].(map[string]any)
		step, _ := inner["step"].(map[string]any)
		if text := b2NotionStepText(step); len(text) >= len(best) {
			best = text
		}
	}
	return best
}

// b2NotionUpstreamError finds in-band errors, including ones nested in
// patch-start data.s[] (often shipped with HTTP 200).
func b2NotionUpstreamError(raw []byte) (string, string, bool, bool) {
	var flat []map[string]any
	var collect func(map[string]any)
	collect = func(rec map[string]any) {
		flat = append(flat, rec)
		if data, ok := rec["data"].(map[string]any); ok {
			if steps, ok := data["s"].([]any); ok {
				for _, rawStep := range steps {
					if step, ok := rawStep.(map[string]any); ok {
						flat = append(flat, step)
					}
				}
			}
		}
		if steps, ok := rec["s"].([]any); ok {
			for _, rawStep := range steps {
				if step, ok := rawStep.(map[string]any); ok {
					flat = append(flat, step)
				}
			}
		}
	}
	var whole map[string]any
	if json.Unmarshal(bytes.TrimSpace(raw), &whole) == nil {
		collect(whole)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &rec) == nil {
			collect(rec)
		}
	}
	for _, rec := range flat {
		kind, _ := rec["type"].(string)
		subType, _ := rec["subType"].(string)
		message, _ := rec["message"].(string)
		if message == "" {
			message, _ = rec["error"].(string)
		}
		isRetryableFlag, _ := rec["isRetryable"].(bool)
		isError := strings.EqualFold(kind, "error") || subType != "" ||
			(isRetryableFlag && strings.Contains(strings.ToLower(message), "went wrong"))
		if !isError {
			continue
		}
		sub := strings.ToLower(subType)
		retryable := isRetryableFlag || strings.Contains(sub, "temporarily") ||
			strings.Contains(sub, "unavailable") || strings.Contains(sub, "rate") ||
			strings.Contains(sub, "timeout") || strings.Contains(sub, "overloaded")
		if message == "" {
			message = subType
		}
		if subType == "" {
			subType = "error"
		}
		return message, subType, retryable, true
	}
	return "", "", false, false
}

// ---------- notrack-web ----------

const (
	b2NotrackBase        = "https://notrack.ai"
	b2NotrackDispatchURL = b2NotrackBase + "/api/dispatch"
	b2NotrackUserAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36 Edg/150.0.0.0"
	b2NotrackMaxInput    = 3800
)

// b2NotrackCookie rebuilds a clean header from the named session cookies
// when all are present (keeping nt_session); otherwise forwards raw.
func b2NotrackCookie(secret string) string {
	raw := secret
	if fields := b2SecretFields(secret); fields != nil {
		raw = b2Field(fields, "cookie", "api_key", "apiKey", "token")
	}
	raw = b2StripCookiePrefix(raw)
	if raw == "" {
		return ""
	}
	uid := b2CookieValue(raw, "uid")
	usr := b2CookieValue(raw, "si_usr_id")
	ses := b2CookieValue(raw, "si_ses_id")
	if uid != "" && usr != "" && ses != "" {
		parts := []string{"uid=" + uid, "si_usr_id=" + usr, "si_ses_id=" + ses}
		if nt := b2CookieValue(raw, "nt_session"); nt != "" {
			parts = append(parts, "nt_session="+nt)
		}
		return strings.Join(parts, "; ")
	}
	return raw
}

func b2TruncateMiddle(text string, maxLen int) string {
	runes := []rune(text)
	if len(runes) <= maxLen {
		return text
	}
	head := maxLen * 7 / 10
	tail := maxLen - head - 20
	if tail < 0 {
		tail = 0
	}
	return string(runes[:head]) + "\n[…truncated…]\n" + string(runes[len(runes)-tail:])
}

func b2Capitalize(role string) string {
	if role == "" {
		return ""
	}
	return strings.ToUpper(role[:1]) + role[1:]
}

// b2NotrackInput flattens messages into notrack's single user_input string.
func b2NotrackInput(messages []b2Message) string {
	if len(messages) == 1 && messages[0].role == "user" {
		return b2TruncateMiddle(messages[0].text, b2NotrackMaxInput)
	}
	if len(messages) == 2 && messages[0].role == "system" && messages[1].role == "user" {
		joined := "(请遵循以下指引回答：" + strings.TrimSpace(messages[0].text) + ")\n\n" + strings.TrimSpace(messages[1].text)
		if len([]rune(joined)) <= b2NotrackMaxInput {
			return joined
		}
	}
	// Multi-turn: system lines, then most recent turns that fit, latest user last.
	var systemParts []string
	var rest []b2Message
	for _, message := range messages {
		if message.role == "system" {
			systemParts = append(systemParts, "[System]\n"+strings.TrimSpace(message.text))
		} else {
			rest = append(rest, message)
		}
	}
	latestIdx := -1
	for i := len(rest) - 1; i >= 0; i-- {
		if rest[i].role == "user" {
			latestIdx = i
			break
		}
	}
	var latestLine string
	if latestIdx >= 0 {
		latestLine = "[" + b2Capitalize(rest[latestIdx].role) + "]\n" + strings.TrimSpace(rest[latestIdx].text)
	}
	budget := b2NotrackMaxInput - len([]rune(strings.Join(systemParts, "\n\n"))) - len([]rune(latestLine)) - 4
	var recent []string
	for i := len(rest) - 1; i >= 0 && budget > 100; i-- {
		if i == latestIdx {
			continue
		}
		line := "[" + b2Capitalize(rest[i].role) + "]\n" + strings.TrimSpace(rest[i].text)
		if len([]rune(line)) > budget {
			keep := budget - 30
			if keep <= 80 {
				break
			}
			content := []rune(strings.TrimSpace(rest[i].text))
			head, tail := keep*6/10, keep*4/10
			if head+tail > len(content) {
				break
			}
			line = "[" + b2Capitalize(rest[i].role) + "]\n" + string(content[:head]) +
				"\n[…truncated…]\n" + string(content[len(content)-tail:])
			recent = append([]string{line}, recent...)
			break
		}
		recent = append([]string{line}, recent...)
		budget -= len([]rune(line)) + 4
	}
	parts := append(systemParts, recent...)
	if latestLine != "" {
		parts = append(parts, latestLine)
	}
	return b2TruncateMiddle(strings.Join(parts, "\n\n"), b2NotrackMaxInput)
}

// b2SamplingPrefix mirrors the upstream proxy: sampling params have no
// wire field on notrack, so they ride as a textual hint prefix.
func b2SamplingPrefix(doc map[string]any) string {
	var hints []string
	num := func(key string) (float64, bool) {
		value, ok := doc[key].(float64)
		return value, ok
	}
	format := func(value float64) string {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}
	if temp, ok := num("temperature"); ok {
		tag := "balance focus and creativity"
		if temp < 0.5 {
			tag = "be focused and deterministic"
		} else if temp > 1.2 {
			tag = "be creative and varied"
		}
		hints = append(hints, "(temperature="+format(temp)+": "+tag+")")
	}
	if topP, ok := num("top_p"); ok {
		tag := "consider diverse options"
		if topP < 0.5 {
			tag = "stick to highest-probability responses"
		}
		hints = append(hints, "(top_p="+format(topP)+": "+tag+")")
	}
	if maxTokens, ok := num("max_tokens"); ok {
		hints = append(hints, "(max_tokens="+format(maxTokens)+": keep response under ~"+format(maxTokens)+" tokens)")
	}
	if penalty, ok := num("frequency_penalty"); ok && penalty != 0 {
		hints = append(hints, "(frequency_penalty="+format(penalty)+": reduce repetition of frequent tokens)")
	}
	if penalty, ok := num("presence_penalty"); ok && penalty != 0 {
		hints = append(hints, "(presence_penalty="+format(penalty)+": encourage new topics, reduce repetition)")
	}
	if seed, ok := num("seed"); ok {
		hints = append(hints, "(seed="+format(seed)+": be as deterministic as possible)")
	}
	if instruction := b2StructuredOutputInstruction(doc["response_format"]); instruction != "" {
		hints = append(hints, "("+strings.ReplaceAll(instruction, "\n", " ")+")")
	}
	switch stop := doc["stop"].(type) {
	case string:
		if stop != "" {
			hints = append(hints, "(stop: end your response before: "+stop+")")
		}
	case []any:
		var parts []string
		for _, item := range stop {
			if text, ok := item.(string); ok {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			hints = append(hints, "(stop: end your response before any of these sequences: "+strings.Join(parts, " / ")+")")
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return strings.Join(hints, " ") + "\n\n"
}

func notrackWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	_ = model // notrack always serves its single "C" model on the wire
	if strings.HasPrefix(strings.TrimSpace(secret), "enc:v1:") {
		return http.StatusUnauthorized, "", fmt.Errorf("notrack web credentials are encrypted but the encryption key is not loaded: restore the key or re-save the notrack cookie")
	}
	cookie := b2NotrackCookie(secret)
	if cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("notrack web needs a session cookie: log in at notrack.ai, open DevTools > Network > any /api request > Request Headers > Cookie, and paste the full Cookie header (it must contain uid, si_usr_id and si_ses_id)")
	}
	messages := b2Messages(body)
	if len(messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("notrack web needs a user message")
	}
	doc := b2BodyDoc(body)
	userInput := b2SamplingPrefix(doc) + b2NotrackInput(messages)
	if strings.TrimSpace(userInput) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("notrack web needs a user message")
	}
	mode, _ := doc["notrack_mode"].(string)
	if mode == "" {
		mode = "usual"
	}
	maxTurns := 6
	if value, ok := doc["notrack_max_turns"].(float64); ok {
		maxTurns = int(value)
	}
	var chatID any
	if value, ok := doc["notrack_chat_id"].(string); ok && value != "" {
		chatID = value
	}
	attachments := doc["notrack_attachments"]
	if _, ok := attachments.([]any); !ok {
		attachments = []any{}
	}
	payload := map[string]any{
		"user_input": userInput, "mode": mode, "model": "C", "persona": "normal",
		"max_turns": maxTurns, "chat_id": chatID, "attachments": attachments,
		"regenerate": doc["notrack_regenerate"] == true, "edit": false, "edit_mid": nil,
	}
	status, raw, err := b2Post(withLineDelta(ctx, cumulativeLineDelta(func(raw []byte) string { t, _ := b2NotrackParseStream(raw); return t })), b2NotrackDispatchURL, payload, func(req *http.Request) {
		browserHeaders(req, b2NotrackBase)
		req.Header.Set("User-Agent", b2NotrackUserAgent)
		req.Header.Set("Accept-Language", "zh-TW,zh;q=0.9,en-US;q=0.8,en;q=0.7")
		req.Header.Set("Referer", b2NotrackBase+"/zh-CN/chat")
		req.Header.Set("Cookie", cookie)
	})
	if err != nil {
		return 0, "", fmt.Errorf("notrack web request failed: %w", err)
	}
	if status >= 400 {
		code := status
		message := fmt.Sprintf("notrack web returned HTTP %d", status)
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			message = "notrack web auth failed: the uid/si_usr_id/si_ses_id cookies may be missing or expired; log in at notrack.ai and re-paste the Cookie header"
		case status == http.StatusTooManyRequests:
			message = "notrack web rate limited: wait a moment and retry"
		case status >= 500:
			code = http.StatusBadGateway
			message = "notrack web upstream is currently unavailable: try again in a moment"
		}
		if detail := clip(raw); detail != "" {
			message += ": " + detail
		}
		return code, "", fmt.Errorf("%s", message)
	}
	text, streamErr := b2NotrackParseStream(raw)
	if streamErr != "" {
		return http.StatusBadGateway, "", fmt.Errorf("notrack web stream error: %s", streamErr)
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("notrack web returned no assistant text (the session may be anonymous or expired; re-paste the full Cookie header)")
	}
	return status, text, nil
}

// b2NotrackParseStream collects SSE delta chunks; a message event is the
// full-snapshot fallback when no delta arrived.
func b2NotrackParseStream(raw []byte) (string, string) {
	var content strings.Builder
	fallback := ""
	anyDelta := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[len("data:"):])
		if payload == "" || payload == "[DONE]" || !strings.HasPrefix(payload, "{") {
			continue
		}
		var event map[string]any
		if json.Unmarshal([]byte(payload), &event) != nil {
			continue
		}
		switch event["type"] {
		case "delta":
			if chunk, ok := event["chunk"].(string); ok {
				anyDelta = true
				content.WriteString(chunk)
			}
		case "message":
			if text, ok := event["content"].(string); ok {
				fallback = text
			}
		case "error":
			message, _ := event["message"].(string)
			if message == "" {
				message, _ = event["error"].(string)
			}
			if message == "" {
				message = "unknown upstream error"
			}
			return "", message
		}
	}
	if anyDelta {
		return content.String(), ""
	}
	return fallback, ""
}

// ---------- perplexity-web ----------

const (
	b2PplxEndpoint  = "https://www.perplexity.ai/rest/sse/perplexity_ask"
	b2PplxOrigin    = "https://www.perplexity.ai"
	b2PplxVersion   = "2.18"
	b2PplxUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:140.0) Gecko/20100101 Firefox/140.0"
)

var b2PplxBlockUseCases = []string{
	"answer_modes", "media_items", "knowledge_cards", "inline_entity_cards",
	"place_widgets", "finance_widgets", "sports_widgets", "news_widgets",
	"shopping_widgets", "jobs_widgets", "search_result_widgets", "inline_images",
	"inline_assets", "placeholder_cards", "diff_blocks", "inline_knowledge_cards",
	"entity_group_v2", "refinement_filters", "canvas_mode", "maps_preview",
	"answer_tabs", "price_comparison_widgets", "preserve_latex",
	"generic_onboarding_widgets", "in_context_suggestions", "pending_followups",
	"inline_claims", "unified_assets", "workflow_steps", "workflow_widgets",
	"navigation_results", "background_agents",
}

// Catalog id -> model_preference; mode is always "copilot" (mode:"search"
// is downgraded to CONCISE upstream and drops the preference).
var b2PplxModels = map[string]string{
	"pplx-auto": "pplx_pro", "pplx-sonar": "turbo",
	"pplx-gpt-5.6-terra": "gpt56_terra", "pplx-gpt-5.6-sol": "gpt56_sol",
	"pplx-gemini": "gemini37flash", "pplx-sonnet": "claude50sonnet",
	"pplx-opus": "claude50opus", "pplx-glm": "glm_5_2",
	"pplx-kimi": "kimik3thinking", "pplx-grok-4.6": "grok46low",
	"pplx-nemotron": "nv_nemotron_3_ultra",
}

var b2PplxThinkingModels = map[string]string{
	"pplx-gpt-5.6-terra": "gpt56_terra_thinking",
	"pplx-gpt-5.6-sol":   "gpt56_sol_thinking",
	"pplx-gemini":        "gemini37flashthinking",
	"pplx-sonnet":        "claude50sonnetthinking",
	"pplx-opus":          "claude50opusthinking",
	"pplx-kimi":          "kimik3thinking",
	"pplx-grok-4.6":      "grok46medium",
}

var (
	b2PplxLegacyCookie  = regexp.MustCompile(`^__Secure-next-auth\.session-token(\.\d+)?$`)
	b2PplxAccountCookie = regexp.MustCompile(`(?i)^__Secure-pplx\.session\.[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// b2PplxCookie keeps a real session header as pasted (current
// __Secure-pplx.session.<uuid> + pplx.session-id, or legacy NextAuth
// incl. chunked names); only a bare legacy token gets the cookie name.
func b2PplxCookie(raw string) string {
	header := b2StripCookiePrefix(raw)
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		eq := strings.Index(part, "=")
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(part[:eq])
		if b2PplxLegacyCookie.MatchString(name) || b2PplxAccountCookie.MatchString(name) {
			return header
		}
	}
	return "__Secure-next-auth.session-token=" + header
}

func perplexityWeb(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(model), "perplexity-web/"))
	if model == "" {
		model = "pplx-auto"
	}
	doc := b2BodyDoc(body)
	thinking := doc["thinking"] == true ||
		(doc["reasoning_effort"] != nil && doc["reasoning_effort"] != "none")
	modelPref, ok := b2PplxModels[model]
	if thinking {
		if pref, found := b2PplxThinkingModels[model]; found {
			modelPref, ok = pref, true
		}
	}
	if !ok {
		return http.StatusNotFound, "", fmt.Errorf("perplexity web unknown model %q (known: pplx-auto, pplx-sonar, pplx-gpt-5.6-terra, pplx-gpt-5.6-sol, pplx-gemini, pplx-sonnet, pplx-opus, pplx-glm, pplx-kimi, pplx-grok-4.6, pplx-nemotron)", model)
	}
	bearer, cookie := "", ""
	if fields := b2SecretFields(secret); fields != nil {
		bearer = b2Field(fields, "access_token", "accessToken")
		if rawCookie := b2Field(fields, "cookie", "api_key", "apiKey", "token"); rawCookie != "" {
			cookie = b2PplxCookie(rawCookie)
		}
	} else if strings.TrimSpace(secret) != "" {
		cookie = b2PplxCookie(secret)
	}
	if bearer == "" && cookie == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("perplexity web needs a session cookie: log in at perplexity.ai (Pro/Max for the model catalog), open DevTools > Network > a perplexity_ask request > Request Headers > Cookie, and paste it (__Secure-pplx.session.<uuid> plus pplx.session-id, or the legacy __Secure-next-auth.session-token)")
	}
	messages := b2Messages(body)
	var systemParts []string
	var history []b2Message
	for _, message := range messages {
		if message.role == "system" {
			systemParts = append(systemParts, message.text)
		} else if message.role == "user" || message.role == "assistant" {
			history = append(history, message)
		}
	}
	current := ""
	if len(history) > 0 && history[len(history)-1].role == "user" {
		current = history[len(history)-1].text
		history = history[:len(history)-1]
	}
	if strings.TrimSpace(current) == "" && len(history) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("perplexity web needs a user message")
	}
	queryDoc := map[string]any{}
	if system := strings.TrimSpace(strings.Join(systemParts, "\n")); system != "" {
		queryDoc["instructions"] = []string{system}
	}
	if len(history) > 0 {
		turns := make([]any, 0, len(history))
		for _, turn := range history {
			turns = append(turns, map[string]any{"role": turn.role, "content": turn.text})
		}
		queryDoc["history"] = turns
	}
	queryDoc["query"] = current
	queryRaw, _ := json.Marshal(queryDoc)
	query := string(queryRaw)
	if len(query) > 96000 {
		query = query[len(query)-96000:]
	}
	requestID := b2UUID()
	payload := map[string]any{
		"query_str": query,
		"params": map[string]any{
			"attachments": []any{}, "language": "en-US", "timezone": "UTC",
			"search_focus": "internet", "sources": []string{"web"},
			"frontend_uuid": requestID, "mode": "copilot",
			"model_preference": modelPref, "is_related_query": false,
			"is_sponsored": false, "frontend_context_uuid": b2UUID(),
			"prompt_source": "user", "query_source": "home",
			"is_incognito": true, "local_search_enabled": false,
			"use_schematized_api": true, "send_back_text_in_streaming_api": false,
			"supported_block_use_cases": b2PplxBlockUseCases,
			"client_coordinates":        nil, "mentions": []any{},
			"dsl_query": current, "skip_search_enabled": true,
			"is_nav_suggestions_disabled": false, "source": "default",
			"always_search_override": false, "override_no_search": false,
			"client_search_results_cache_key":      requestID,
			"should_ask_for_mcp_tool_confirmation": true,
			"supports_tool_approval_modal":         true,
			"browser_agent_allow_once_from_toggle": false,
			"force_enable_browser_agent":           false,
			"supported_features":                   []string{"browser_agent_permission_banner_v1.1"},
			"extended_context":                     false,
			"version":                              b2PplxVersion,
			"rum_session_id":                       b2UUID(),
		},
	}
	status, raw, err := b2Post(withLineDelta(ctx, cumulativeLineDelta(func(raw []byte) string { t, _, _ := b2PplxParseStream(raw); return b2PplxClean(t) })), b2PplxEndpoint, payload, func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Origin", b2PplxOrigin)
		req.Header.Set("Referer", b2PplxOrigin+"/")
		req.Header.Set("User-Agent", b2PplxUserAgent)
		req.Header.Set("X-Perplexity-Request-Endpoint", b2PplxEndpoint)
		req.Header.Set("X-Perplexity-Request-Reason", "ask-query-state-provider")
		req.Header.Set("X-Perplexity-Request-Try-Number", "1")
		req.Header.Set("X-Request-Id", requestID)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		} else {
			req.Header.Set("Cookie", cookie)
		}
	})
	if err != nil {
		return 0, "", fmt.Errorf("perplexity web request failed: %w", err)
	}
	if status >= 400 {
		message := fmt.Sprintf("perplexity web returned HTTP %d", status)
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			if b2PplxCloudflare(raw) {
				message = "perplexity web blocked by Cloudflare: the edge rejected this server's TLS fingerprint (common on VPS/datacenter IPs); route perplexity-web through a residential proxy or a browser-fingerprinted TLS client"
			} else {
				message = "perplexity web auth failed: the session cookie may be expired; re-paste the current __Secure-pplx.session.<uuid> and pplx.session-id cookie header (or the legacy __Secure-next-auth.session-token)"
			}
		case status == http.StatusTooManyRequests:
			message = "perplexity web rate limited: wait a moment and retry"
		default:
			if detail := clip(raw); detail != "" {
				message += ": " + detail
			}
		}
		return status, "", fmt.Errorf("%s", message)
	}
	text, code, streamErr := b2PplxParseStream(raw)
	if streamErr != "" {
		return code, "", fmt.Errorf("perplexity web %s", streamErr)
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("perplexity web returned no answer text (the account may lack Pro/Max access to %s, or the stream was cut before the answer block)", model)
	}
	return status, b2PplxClean(text), nil
}

func b2PplxCloudflare(raw []byte) bool {
	text := strings.ToLower(string(raw))
	return strings.Contains(text, "challenge-platform") ||
		strings.Contains(text, "cf-chl") ||
		strings.Contains(text, "attention required") ||
		strings.Contains(text, "just a moment")
}

var (
	b2PplxCitation   = regexp.MustCompile(` ?\[\d+\]`)
	b2PplxGrokTag    = regexp.MustCompile(`(?s)<grok:[^>]*>.*?</grok:[^>]*>`)
	b2PplxGrokSelf   = regexp.MustCompile(`<grok:[^>]*/>`)
	b2PplxXMLDecl    = regexp.MustCompile(`<\?xml[^?]*\?>`)
	b2PplxResponse   = regexp.MustCompile(`(?i)</?response\b[^>]*>`)
	b2PplxMultiNL    = regexp.MustCompile(`\n{3,}`)
	b2PplxCodeSpan   = regexp.MustCompile("(?s)(```.*?```|<tool>.*?</tool>|```.*$|<tool>.*$|`[^`\n]+`)")
	b2PplxChunkPath  = regexp.MustCompile(`^/chunks/(\d+)$`)
	b2PplxStepPath   = regexp.MustCompile(`^/steps/(\d+)$`)
	b2PplxItemPath   = regexp.MustCompile(`^/steps/(\d+)/items/(\d+)$`)
	b2PplxWChunkPath = regexp.MustCompile(`^/steps/(\d+)/items/(\d+)/payload/text_payload/chunks/(\d+)$`)
	b2PplxWTextPath  = regexp.MustCompile(`^/steps/(\d+)/items/(\d+)/payload/text_payload/text$`)
)

// b2PplxClean strips citation markers (outside code), grok/response tags.
func b2PplxClean(text string) string {
	text = b2PplxXMLDecl.ReplaceAllString(text, "")
	parts := b2PplxCodeSpan.Split(text, -1)
	spans := b2PplxCodeSpan.FindAllString(text, -1)
	var out strings.Builder
	for i, part := range parts {
		out.WriteString(b2PplxCitation.ReplaceAllString(part, ""))
		if i < len(spans) {
			out.WriteString(spans[i])
		}
	}
	text = out.String()
	text = b2PplxGrokTag.ReplaceAllString(text, "")
	text = b2PplxGrokSelf.ReplaceAllString(text, "")
	text = b2PplxResponse.ReplaceAllString(text, "")
	text = b2PplxMultiNL.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

// b2PplxParseStream reconstructs the answer from schematized SSE events:
// markdown_block diffs/materialized chunks, workflow_block answer items,
// and the COMPLETED frame's FINAL step blob as a safety net.
func b2PplxParseStream(raw []byte) (string, int, string) {
	tracks := map[string][]string{}
	primary := ""
	answer := ""
	lastText := ""
	upsellQuota := false

	longest := func() string {
		best := ""
		if primary != "" {
			best = strings.Join(tracks[primary], "")
		}
		for _, chunks := range tracks {
			if joined := strings.Join(chunks, ""); len(joined) > len(best) {
				best = joined
			}
		}
		return best
	}
	seed := func(key string, chunks []string) {
		tracks[key] = chunks
	}

	for _, event := range b2PplxEvents(raw) {
		if code, _ := event["error_code"].(string); code != "" {
			message, _ := event["error_message"].(string)
			if message == "" {
				message = "error: " + code
			}
			if code == "quota_exhausted" || strings.Contains(strings.ToLower(message), "quota exhausted") {
				return "", http.StatusTooManyRequests, "quota exhausted: " + message
			}
			return "", http.StatusBadGateway, "stream error: " + message
		}
		if message, _ := event["error_message"].(string); message != "" {
			return "", http.StatusBadGateway, "stream error: " + message
		}
		if text, ok := event["text"].(string); ok && text != "" {
			lastText = text
		}
		if upsell, ok := event["upsell_information"].(map[string]any); ok {
			name, _ := upsell["name"].(string)
			kind, _ := upsell["upsell_type"].(string)
			if strings.Contains(name, "quota") || strings.Contains(strings.ToUpper(kind), "UPGRADE") {
				upsellQuota = true
			}
		}
		blocks, _ := event["blocks"].([]any)
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			usage, _ := block["intended_usage"].(string)
			if workflow, ok := block["workflow_block"].(map[string]any); ok {
				b2PplxApplyWorkflowBlock(tracks, workflow)
				continue
			}
			if diff, ok := block["diff_block"].(map[string]any); ok && diff["field"] == "workflow_block" {
				b2PplxApplyWorkflowDiff(tracks, diff)
				continue
			}
			if !b2PplxAnswerUsage(usage) {
				continue
			}
			if diff, ok := block["diff_block"].(map[string]any); ok {
				if field, _ := diff["field"].(string); field != "" && field != "markdown_block" {
					continue
				}
				seed(usage, b2PplxApplyMarkdownDiff(tracks[usage], diff))
			} else if markdown, ok := block["markdown_block"].(map[string]any); ok {
				if chunks := b2StringList(markdown["chunks"]); len(chunks) > 0 {
					seed(usage, chunks)
				} else if text, ok := markdown["answer"].(string); ok && text != "" {
					seed(usage, []string{text})
				}
			}
			if usage == "ask_text" || primary == "" {
				primary = usage
			}
		}
		if current := longest(); len(current) > len(answer) {
			answer = current
		}
		if len(blocks) == 0 && primary == "" && len(tracks) == 0 {
			if text, ok := event["text"].(string); ok {
				trimmed := strings.TrimSpace(text)
				if trimmed != "" && !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") && len(trimmed) > len(answer) {
					answer = trimmed
				}
			}
		}
		if event["status"] == "COMPLETED" {
			if strings.TrimSpace(answer) == "" {
				if fromText := b2PplxFinalText(lastText); fromText != "" {
					answer = fromText
				}
			}
			break
		}
	}
	if strings.TrimSpace(answer) == "" && lastText != "" {
		answer = b2PplxFinalText(lastText)
	}
	if strings.TrimSpace(answer) == "" && upsellQuota {
		return "", http.StatusTooManyRequests, "advanced model quota exhausted for this account this week: use pplx-auto/pplx-sonar, wait for the weekly reset, or upgrade (Perplexity Max)"
	}
	return answer, http.StatusOK, ""
}

func b2PplxEvents(raw []byte) []map[string]any {
	var events []map[string]any
	var dataLines []string
	flush := func() {
		if len(dataLines) == 0 {
			return
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = nil
		if payload == "" || payload == "[DONE]" {
			return
		}
		var event map[string]any
		if json.Unmarshal([]byte(payload), &event) == nil {
			events = append(events, event)
		}
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "event: end_of_stream" {
			flush()
			return events
		}
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(line[len("data:"):]))
		}
	}
	flush()
	return events
}

func b2PplxAnswerUsage(usage string) bool {
	if usage == "ask_text" || strings.Contains(usage, "markdown") {
		return true
	}
	return regexp.MustCompile(`^ask_text_\d+_markdown$`).MatchString(usage)
}

func b2StringList(value any) []string {
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, fmt.Sprint(item))
	}
	return out
}

func b2PplxApplyMarkdownDiff(chunks []string, diff map[string]any) []string {
	patches, _ := diff["patches"].([]any)
	for _, rawPatch := range patches {
		patch, _ := rawPatch.(map[string]any)
		path, _ := patch["path"].(string)
		if path == "" {
			value, _ := patch["value"].(map[string]any)
			if list := b2StringList(value["chunks"]); list != nil {
				chunks = list
			} else if text, ok := value["answer"].(string); ok && text != "" {
				chunks = []string{text}
			} else {
				chunks = nil
			}
			continue
		}
		if match := b2PplxChunkPath.FindStringSubmatch(path); match != nil {
			if text, ok := patch["value"].(string); ok {
				idx, _ := strconv.Atoi(match[1])
				for len(chunks) <= idx {
					chunks = append(chunks, "")
				}
				chunks[idx] = text
			}
		}
	}
	return chunks
}

func b2PplxAnswerItem(item map[string]any) bool {
	payload, _ := item["payload"].(map[string]any)
	textPayload, _ := payload["text_payload"].(map[string]any)
	variant, _ := textPayload["variant"].(string)
	if variant == "" {
		variant, _ = item["variant"].(string)
	}
	return variant == "answer"
}

func b2PplxSeedItem(tracks map[string][]string, key string, item map[string]any) {
	payload, _ := item["payload"].(map[string]any)
	textPayload, _ := payload["text_payload"].(map[string]any)
	if chunks := b2StringList(textPayload["chunks"]); len(chunks) > 0 {
		tracks[key] = chunks
	} else if text, ok := textPayload["text"].(string); ok && text != "" {
		tracks[key] = []string{text}
	} else if _, exists := tracks[key]; !exists {
		tracks[key] = nil
	}
}

func b2PplxApplyWorkflowBlock(tracks map[string][]string, workflow map[string]any) {
	steps, _ := workflow["steps"].([]any)
	for stepIdx, rawStep := range steps {
		step, _ := rawStep.(map[string]any)
		items, _ := step["items"].([]any)
		for itemIdx, rawItem := range items {
			item, _ := rawItem.(map[string]any)
			if b2PplxAnswerItem(item) {
				b2PplxSeedItem(tracks, fmt.Sprintf("workflow_root:%d:%d", stepIdx, itemIdx), item)
			}
		}
	}
}

func b2PplxApplyWorkflowDiff(tracks map[string][]string, diff map[string]any) {
	patches, _ := diff["patches"].([]any)
	for _, rawPatch := range patches {
		patch, _ := rawPatch.(map[string]any)
		path, _ := patch["path"].(string)
		switch {
		case b2PplxStepPath.MatchString(path):
			match := b2PplxStepPath.FindStringSubmatch(path)
			step, _ := patch["value"].(map[string]any)
			items, _ := step["items"].([]any)
			for itemIdx, rawItem := range items {
				item, _ := rawItem.(map[string]any)
				if b2PplxAnswerItem(item) {
					b2PplxSeedItem(tracks, "workflow_root:"+match[1]+":"+strconv.Itoa(itemIdx), item)
				}
			}
		case b2PplxItemPath.MatchString(path):
			match := b2PplxItemPath.FindStringSubmatch(path)
			item, _ := patch["value"].(map[string]any)
			if b2PplxAnswerItem(item) {
				b2PplxSeedItem(tracks, "workflow_root:"+match[1]+":"+match[2], item)
			}
		case b2PplxWChunkPath.MatchString(path):
			match := b2PplxWChunkPath.FindStringSubmatch(path)
			key := "workflow_root:" + match[1] + ":" + match[2]
			chunks, seeded := tracks[key]
			text, isText := patch["value"].(string)
			if !seeded || !isText {
				continue // unseeded track could be a thinking item
			}
			idx, _ := strconv.Atoi(match[3])
			for len(chunks) <= idx {
				chunks = append(chunks, "")
			}
			chunks[idx] = text
			tracks[key] = chunks
		case b2PplxWTextPath.MatchString(path):
			match := b2PplxWTextPath.FindStringSubmatch(path)
			key := "workflow_root:" + match[1] + ":" + match[2]
			chunks, seeded := tracks[key]
			text, isText := patch["value"].(string)
			if seeded && isText && text != "" && strings.Join(chunks, "") == "" {
				tracks[key] = []string{text}
			}
		}
	}
}

// b2PplxFinalText extracts the answer from the COMPLETED frame's
// double-encoded FINAL step blob.
func b2PplxFinalText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return trimmed
	}
	var parsed any
	if json.Unmarshal([]byte(trimmed), &parsed) != nil {
		return ""
	}
	steps, ok := parsed.([]any)
	if !ok {
		steps = []any{parsed}
	}
	for _, rawStep := range steps {
		step, _ := rawStep.(map[string]any)
		stepType, _ := step["step_type"].(string)
		if stepType == "" {
			stepType, _ = step["stepType"].(string)
		}
		if stepType != "" && stepType != "FINAL" {
			continue
		}
		var rawAnswer any
		switch content := step["content"].(type) {
		case string:
			rawAnswer = content
		case map[string]any:
			rawAnswer = content["answer"]
		}
		if rawAnswer == nil {
			rawAnswer = step["answer"]
		}
		answer, ok := rawAnswer.(string)
		if !ok || strings.TrimSpace(answer) == "" {
			continue
		}
		inner := strings.TrimSpace(answer)
		if strings.HasPrefix(inner, "{") || strings.HasPrefix(inner, "[") {
			var obj map[string]any
			if json.Unmarshal([]byte(inner), &obj) == nil {
				if text, ok := obj["answer"].(string); ok && strings.TrimSpace(text) != "" {
					return text
				}
				if chunks := b2StringList(obj["chunks"]); len(chunks) > 0 {
					return strings.Join(chunks, "")
				}
				if structured, ok := obj["structured_answer"].([]any); ok {
					var out strings.Builder
					for _, rawBlock := range structured {
						block, _ := rawBlock.(map[string]any)
						if text, ok := block["text"].(string); ok {
							out.WriteString(text)
						}
					}
					if strings.TrimSpace(out.String()) != "" {
						return out.String()
					}
				}
			}
		}
		return inner
	}
	return ""
}
