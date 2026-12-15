package exec

// Bespoke executors for grok-cli (Grok Build), minimax-code and gitlab-duo,
// ported in behaviour from OmniRoute (MIT): open-sse/executors/grok-cli.ts,
// minimax-code.ts + minimaxCodeGateway.ts, gitlab.ts + gitlabResponses.ts and
// src/lib/oauth/gitlab.ts. See THIRD_PARTY_NOTICES.md.
//
// Scope is the core chat path of each provider. Dropped extras, on purpose:
//   - grok-cli: namespace/custom/additional_tools conversion and tool-call
//     name restoration, tool-schema normalization, foreign-reasoning replay
//     stripping, and OAuth refresh rotation (the catalog OAuth layer owns the
//     refresh token; this executor uses the stored access token as-is).
//     Function calls in a reply are surfaced as <tool>{...}</tool> text, the
//     web-tool emulation shape, because the exec contract returns text only.
//   - minimax-code: dashboard device-code sign-in that writes the profile,
//     multi-record fallback on a consumed refresh token, gateway retry
//     backoff, and OpenAI SSE relay (the exec contract returns text only;
//     both the JSON and the Anthropic SSE gateway answers are parsed).
//   - gitlab-duo: direct_access cache persistence in the stored credential
//     (the exchange runs per request; any failure falls back to the public
//     Code Suggestions endpoint, as upstream), OAuth refresh rotation, and
//     synthesized OpenAI SSE (text-only contract). Tool emulation is a
//     prompt hint plus the bounded tool-exchange serialization.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// suspectCMessage is one OpenAI chat message with the tool fields the three
// providers need beyond chatText.
type suspectCMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCalls  []suspectCCall  `json:"tool_calls"`
	ToolCallID string          `json:"tool_call_id"`
	Name       string          `json:"name"`
}

type suspectCCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type suspectCRequest struct {
	Messages            []suspectCMessage `json:"messages"`
	Tools               []map[string]any  `json:"tools"`
	ToolChoice          json.RawMessage   `json:"tool_choice"`
	Temperature         *float64          `json:"temperature"`
	TopP                *float64          `json:"top_p"`
	MaxTokens           int               `json:"max_tokens"`
	MaxCompletionTokens int               `json:"max_completion_tokens"`
	ReasoningEffort     string            `json:"reasoning_effort"`
	Reasoning           *struct {
		Effort *string `json:"effort"`
	} `json:"reasoning"`
}

func suspectCParseRequest(body []byte) suspectCRequest {
	var req suspectCRequest
	_ = json.Unmarshal(body, &req)
	return req
}

// suspectCDo performs one HTTP call through httpClient() (the test
// RoundTripper hook) and returns status, headers and the bounded body.
func suspectCDo(ctx context.Context, method, target string, headers map[string]string, payload []byte) (int, http.Header, []byte, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	for key, value := range headers {
		if value != "" {
			req.Header.Set(key, value)
		}
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	return resp.StatusCode, resp.Header, data, nil
}

func suspectCPostJSON(ctx context.Context, target string, headers map[string]string, payload any) (int, http.Header, []byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, err
	}
	if headers == nil {
		headers = map[string]string{}
	}
	if headers["Content-Type"] == "" {
		headers["Content-Type"] = "application/json"
	}
	return suspectCDo(ctx, http.MethodPost, target, headers, raw)
}

// suspectCErrorText pulls a human message out of an upstream error body.
func suspectCErrorText(data []byte) string {
	var doc map[string]any
	if json.Unmarshal(data, &doc) == nil {
		if raw, ok := doc["error"]; ok {
			if text, ok := raw.(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
			if record, ok := raw.(map[string]any); ok {
				if text, ok := record["message"].(string); ok && strings.TrimSpace(text) != "" {
					return strings.TrimSpace(text)
				}
			}
		}
		for _, key := range []string{"message", "detail", "error_description"} {
			if text, ok := doc[key].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return clip(data)
}

// suspectCSSEPayloads returns the data: payloads of an SSE body.
func suspectCSSEPayloads(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload != "" && payload != "[DONE]" {
				out = append(out, payload)
			}
		}
	}
	return out
}

// suspectCToolCallText renders one tool call in the <tool> emulation shape.
func suspectCToolCallText(name, arguments string) string {
	args := json.RawMessage(strings.TrimSpace(arguments))
	if len(args) == 0 || !json.Valid(args) {
		quoted, _ := json.Marshal(arguments)
		args = quoted
	}
	doc, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
	return "<tool>" + string(doc) + "</tool>"
}

func suspectCRecord(value any) map[string]any {
	if record, ok := value.(map[string]any); ok {
		return record
	}
	return nil
}

func suspectCString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

// ---------------------------------------------------------------------------
// grok-cli (Grok Build): OAuth access token against the Responses API on
// cli-chat-proxy.grok.com. The catalog base .../v1/chat/completions is only
// the generic translate-path contract; the executor always calls /responses.
// ---------------------------------------------------------------------------

const (
	suspectCGrokResponsesURL   = "https://cli-chat-proxy.grok.com/v1/responses"
	suspectCGrokDefaultModel   = "grok-4.7"
	suspectCGrokDefaultVersion = "1.0.41"
	suspectCGrokMaxTools       = 200
)

var suspectCGrokVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// suspectCGrokModels is the registry model list, for the catalog wiring.
var suspectCGrokModels = []string{"grok-4.7", "grok-4.7-build-fast", "grok-4.6", "grok-4.5", "grok-code-fast-1"}

// suspectCGrokCredential extracts the access token plus the identity fields
// the session headers carry. The secret may be a bare JWT, the OAuth JSON the
// catalog stores, or a pasted ~/.grok/auth.json whose entries are keyed by
// "issuer::clientId" and hold the JWT under "key".
func suspectCGrokCredential(secret string) (token, userID, email, principalType string) {
	token = accessToken(secret)
	userID = secretField(secret, "userId", "user_id")
	email = secretField(secret, "email")
	principalType = secretField(secret, "principalType", "principal_type")
	if token != "" && !strings.HasPrefix(token, "{") {
		return token, userID, email, principalType
	}
	var doc map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(secret)), &doc) != nil {
		return "", userID, email, principalType
	}
	keys := make([]string, 0, len(doc))
	for key := range doc {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		entry := suspectCRecord(doc[key])
		if entry == nil {
			continue
		}
		candidate := suspectCString(entry["key"])
		if candidate == "" {
			candidate = suspectCString(entry["access_token"])
		}
		if candidate == "" {
			continue
		}
		if userID == "" {
			userID = suspectCString(entry["user_id"])
		}
		if email == "" {
			email = suspectCString(entry["email"])
		}
		return candidate, userID, email, principalType
	}
	return "", userID, email, principalType
}

func suspectCGrokClientVersion() string {
	raw := os.Getenv("GROK_CLI_CLIENT_VERSION")
	if strings.ContainsAny(raw, "\r\n") {
		return suspectCGrokDefaultVersion
	}
	version := strings.TrimSpace(raw)
	if version == "" || len(version) > 128 || !suspectCGrokVersionPattern.MatchString(version) {
		return suspectCGrokDefaultVersion
	}
	return version
}

func suspectCGrokHeaders(token, model, userID, email, principalType string) map[string]string {
	version := suspectCGrokClientVersion()
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	} else if platform == "windows" {
		platform = "windows"
	}
	arch := runtime.GOARCH
	if arch == "arm64" {
		arch = "aarch64"
	} else if arch == "amd64" {
		arch = "x86_64"
	}
	headers := map[string]string{
		"Authorization":            "Bearer " + token,
		"Content-Type":             "application/json",
		"Accept":                   "text/event-stream",
		"x-grok-client-version":    version,
		"x-grok-client-identifier": "grok-shell",
		"x-grok-client-mode":       "headless",
		"User-Agent":               fmt.Sprintf("grok-shell/%s (%s; %s)", version, platform, arch),
		"X-XAI-Token-Auth":         "xai-grok-cli",
		"x-authenticateresponse":   "authenticate-response",
		"x-grok-model-override":    model,
	}
	if userID != "" {
		headers["x-userid"] = userID
		headers["x-grok-user-id"] = userID
	}
	// Team/organization principals must not carry a personal email upstream.
	if email != "" && !strings.EqualFold(principalType, "team") && !strings.EqualFold(principalType, "organization") {
		headers["x-email"] = email
	}
	return headers
}

// suspectCGrokPayload builds the Responses request: system text becomes
// instructions, unsupported chat params never enter the payload, reasoning
// defaults to high unless the caller explicitly turned it off.
func suspectCGrokPayload(model string, req suspectCRequest) map[string]any {
	var instructions []string
	input := []any{}
	for _, message := range req.Messages {
		text := messageText(message.Content)
		switch message.Role {
		case "system", "developer":
			if strings.TrimSpace(text) != "" {
				instructions = append(instructions, text)
			}
		case "assistant":
			if strings.TrimSpace(text) != "" {
				input = append(input, map[string]any{"role": "assistant", "content": text})
			}
			for _, call := range message.ToolCalls {
				input = append(input, map[string]any{
					"type": "function_call", "call_id": call.ID,
					"name": call.Function.Name, "arguments": call.Function.Arguments,
				})
			}
		case "tool":
			input = append(input, map[string]any{
				"type": "function_call_output", "call_id": message.ToolCallID,
				"output": suspectCGrokToolOutput(text),
			})
		default:
			if strings.TrimSpace(text) != "" {
				input = append(input, map[string]any{"role": "user", "content": text})
			}
		}
	}
	payload := map[string]any{
		"model":   model,
		"input":   input,
		"stream":  true,
		"store":   false,
		"include": []string{"reasoning.encrypted_content"},
	}
	if len(instructions) > 0 {
		payload["instructions"] = strings.Join(instructions, "\n\n")
	}
	effort, explicit := "", false
	if req.Reasoning != nil && req.Reasoning.Effort != nil {
		effort, explicit = *req.Reasoning.Effort, true
	} else if req.ReasoningEffort != "" {
		effort, explicit = req.ReasoningEffort, true
	}
	switch effort {
	case "low", "medium", "high", "xhigh":
		payload["reasoning"] = map[string]any{"effort": effort}
	default:
		// An explicit unsupported effort ("none"/"off") is the off-switch;
		// only its absence gets the model default.
		if !explicit && model != "grok-composer-2.5-fast" {
			payload["reasoning"] = map[string]any{"effort": "high"}
		}
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	if maxTokens := suspectCMaxTokens(req); maxTokens > 0 {
		payload["max_output_tokens"] = maxTokens
	}
	if tools := suspectCGrokTools(req.Tools); len(tools) > 0 {
		payload["tools"] = tools
	}
	return payload
}

// suspectCGrokToolOutput repairs tool results Grok's strict JSON parser
// rejects: valid JSON is re-serialized, broken \u escapes are dropped.
func suspectCGrokToolOutput(output string) string {
	var decoded any
	if json.Unmarshal([]byte(output), &decoded) == nil {
		if raw, err := json.Marshal(decoded); err == nil {
			return string(raw)
		}
	}
	repaired := regexp.MustCompile(`\\u[0-9A-Fa-f]{0,3}([^0-9A-Fa-f]|$)`).
		ReplaceAllString(output, "$1")
	if json.Unmarshal([]byte(repaired), &decoded) == nil {
		if raw, err := json.Marshal(decoded); err == nil {
			return string(raw)
		}
	}
	return strings.ToValidUTF8(repaired, "�")
}

// suspectCGrokTools passes tools through, minus the OpenAI-only web_search
// arguments Grok Build rejects, capped at the upstream limit.
func suspectCGrokTools(tools []map[string]any) []map[string]any {
	if len(tools) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		if suspectCString(tool["type"]) == "web_search" {
			cleaned := map[string]any{}
			for key, value := range tool {
				if key != "external_web_access" && key != "search_context_size" {
					cleaned[key] = value
				}
			}
			tool = cleaned
		}
		out = append(out, tool)
		if len(out) >= suspectCGrokMaxTools {
			break
		}
	}
	return out
}

func suspectCMaxTokens(req suspectCRequest) int {
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return req.MaxCompletionTokens
}

// suspectCGrokResponseText extracts assistant text (and tool calls as
// <tool> text) from a Responses SSE stream or a plain JSON answer.
func suspectCGrokResponseText(data []byte) (string, error) {
	if payloads := suspectCSSEPayloads(data); len(payloads) > 0 {
		var deltas, completed strings.Builder
		for _, payload := range payloads {
			var event map[string]any
			if json.Unmarshal([]byte(payload), &event) != nil {
				continue
			}
			switch suspectCString(event["type"]) {
			case "response.output_text.delta":
				deltas.WriteString(suspectCString(event["delta"]))
			case "response.completed", "response.done":
				completed.WriteString(suspectCGrokOutputText(suspectCRecord(event["response"])))
			case "error", "response.failed":
				message := suspectCString(event["message"])
				if record := suspectCRecord(event["error"]); record != nil {
					message = suspectCString(record["message"])
				}
				if resp := suspectCRecord(event["response"]); resp != nil {
					if record := suspectCRecord(resp["error"]); record != nil {
						message = suspectCString(record["message"])
					}
				}
				if message == "" {
					message = "grok build stream failed"
				}
				return "", fmt.Errorf("%s", message)
			}
		}
		if deltas.Len() > 0 {
			return deltas.String(), nil
		}
		return completed.String(), nil
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return "", fmt.Errorf("grok build returned an unreadable answer: %s", clip(data))
	}
	if record := suspectCRecord(doc["error"]); record != nil {
		return "", fmt.Errorf("%s", suspectCString(record["message"]))
	}
	return suspectCGrokOutputText(doc), nil
}

func suspectCGrokOutputText(doc map[string]any) string {
	if doc == nil {
		return ""
	}
	if text := suspectCString(doc["output_text"]); text != "" {
		return text
	}
	var out strings.Builder
	if output, ok := doc["output"].([]any); ok {
		for _, raw := range output {
			item := suspectCRecord(raw)
			switch suspectCString(item["type"]) {
			case "function_call":
				out.WriteString(suspectCToolCallText(
					suspectCString(item["name"]), suspectCString(item["arguments"])))
			default:
				if content, ok := item["content"].([]any); ok {
					for _, rawPart := range content {
						part := suspectCRecord(rawPart)
						if kind := suspectCString(part["type"]); kind == "output_text" || kind == "text" {
							out.WriteString(suspectCString(part["text"]))
						}
					}
				}
			}
		}
	}
	if out.Len() == 0 {
		// Chat-completions shape, in case the proxy answers that way.
		if choices, ok := doc["choices"].([]any); ok && len(choices) > 0 {
			choice := suspectCRecord(choices[0])
			if message := suspectCRecord(choice["message"]); message != nil {
				out.WriteString(suspectCString(message["content"]))
			}
			out.WriteString(suspectCString(choice["text"]))
		}
	}
	return out.String()
}

func grokCLIChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token, userID, email, principalType := suspectCGrokCredential(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"grok-cli needs a Grok Build sign-in: use Sign in (xAI OAuth, grok-cli:access scope) or paste the full contents of ~/.grok/auth.json from the Grok Build CLI")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = suspectCGrokDefaultModel
	}
	req := suspectCParseRequest(body)
	user, _ := chatText(body)
	if strings.TrimSpace(user) == "" && len(req.Messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("grok-cli needs a user message")
	}
	ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	status, _, data, err := suspectCPostJSON(ctx, suspectCGrokResponsesURL,
		suspectCGrokHeaders(token, model, userID, email, principalType),
		suspectCGrokPayload(model, req))
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("grok build connection failed: %w", err)
	}
	if status < 200 || status >= 300 {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return status, "", fmt.Errorf(
				"grok build rejected the access token (%d): %s — sign in again or re-paste ~/.grok/auth.json",
				status, suspectCErrorText(data))
		}
		return status, "", fmt.Errorf("grok build request failed (%d): %s", status, suspectCErrorText(data))
	}
	text, err := suspectCGrokResponseText(data)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("grok build stream error: %w", err)
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("grok build returned an empty answer: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

// ---------------------------------------------------------------------------
// minimax-code: the managed MiniMax subscription gateway speaks the
// Anthropic Messages contract. Auth stays in the local MiniMax Code profile
// (~/.minimax); a pasted access token in the stored secret overrides it.
// The catalog base minimax-code://gateway is a placeholder, never called.
// ---------------------------------------------------------------------------

const (
	suspectCMinimaxGatewayURL   = "https://agent.minimax.io/mavis/api/v1/llm/v1/messages"
	suspectCMinimaxDefaultModel = "MiniMax-M3.1-Flash"
	suspectCMinimaxMaxWindow    = 1_000_000
)

var suspectCMinimaxModels = []string{"MiniMax-M3.1-Flash", "MiniMax-M3"}

func suspectCMinimaxResolveModel(model string) (string, error) {
	requested := strings.TrimSpace(model)
	if requested == "" {
		return suspectCMinimaxDefaultModel, nil
	}
	if strings.HasPrefix(requested, "-") {
		return "", fmt.Errorf("invalid MiniMax Code model %q: model must not start with \"-\"", requested)
	}
	for _, prefix := range []string{"minimax-code/", "mmcode/"} {
		requested = strings.TrimPrefix(requested, prefix)
	}
	for _, known := range suspectCMinimaxModels {
		if requested == known {
			return known, nil
		}
	}
	return "", fmt.Errorf("unknown MiniMax Code model %q. Supported models: %s",
		model, strings.Join(suspectCMinimaxModels, ", "))
}

// suspectCMinimaxProfile is one credential record of the local profile.
type suspectCMinimaxProfile struct {
	AccessToken  string
	RefreshToken string
	ClientID     string
	Scopes       []string
	Audience     string
	ExpiresAtMs  int64
	Generation   int64
	Path         string
	RecordKey    string
}

var suspectCMinimaxProfileMu sync.Mutex

func suspectCMinimaxRegion() string {
	region := strings.ToLower(strings.TrimSpace(os.Getenv("MINIMAX_CODE_REGION")))
	if region == "" {
		return "en"
	}
	return region
}

func suspectCMinimaxAuthFile() string {
	if override := strings.TrimSpace(os.Getenv("MINIMAX_CODE_AUTH_FILE")); override != "" {
		return override
	}
	dir := strings.TrimSpace(os.Getenv("MINIMAX_CODE_PROFILE_DIR"))
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		dir = filepath.Join(home, ".minimax")
	}
	return filepath.Join(dir, "auth", "prod", suspectCMinimaxRegion(), "mcode-public", "auth.json")
}

// suspectCMinimaxReadProfile reads the newest credential record (highest
// generation, then latest expiry), or the record MINIMAX_CODE_AUTH_RECORD
// pins. A missing/unreadable profile yields nil, not an error.
func suspectCMinimaxReadProfile(path string) *suspectCMinimaxProfile {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	records := suspectCRecord(doc["records"])
	var profiles []*suspectCMinimaxProfile
	for key, rawRecord := range records {
		record := suspectCRecord(rawRecord)
		if record == nil || suspectCString(record["accessToken"]) == "" {
			continue
		}
		profile := &suspectCMinimaxProfile{
			AccessToken:  suspectCString(record["accessToken"]),
			RefreshToken: suspectCString(record["refreshToken"]),
			ClientID:     suspectCString(record["clientId"]),
			Audience:     suspectCString(record["audience"]),
			Path:         path,
			RecordKey:    key,
		}
		if profile.Audience == "" {
			profile.Audience = "agent-backend"
		}
		if scopes, ok := record["scopes"].([]any); ok {
			for _, scope := range scopes {
				if text := suspectCString(scope); text != "" {
					profile.Scopes = append(profile.Scopes, text)
				}
			}
		}
		if len(profile.Scopes) == 0 {
			profile.Scopes = []string{"agent.default"}
		}
		if value, ok := record["expiresAtMs"].(float64); ok {
			profile.ExpiresAtMs = int64(value)
		}
		if value, ok := record["generation"].(float64); ok {
			profile.Generation = int64(value)
		}
		profiles = append(profiles, profile)
	}
	if len(profiles) == 0 {
		return nil
	}
	sort.Slice(profiles, func(i, j int) bool {
		if profiles[i].Generation != profiles[j].Generation {
			return profiles[i].Generation > profiles[j].Generation
		}
		return profiles[i].ExpiresAtMs > profiles[j].ExpiresAtMs
	})
	if pinned := strings.TrimSpace(os.Getenv("MINIMAX_CODE_AUTH_RECORD")); pinned != "" {
		for _, profile := range profiles {
			if profile.RecordKey == pinned {
				return profile
			}
		}
		return nil
	}
	return profiles[0]
}

func suspectCMinimaxAccountBase() string {
	if suspectCMinimaxRegion() == "cn" {
		return "https://account.minimax.cn"
	}
	return "https://account.minimax.io"
}

// suspectCMinimaxRefresh exchanges the refresh token at the account endpoint
// and writes the rotated credential back into the profile (best effort: a
// read-only profile must not break the request). A 4xx refusal is a dead
// credential (401); an account-endpoint failure is a 500, not a model outage.
func suspectCMinimaxRefresh(ctx context.Context, profile *suspectCMinimaxProfile) (int, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {profile.RefreshToken},
		"client_id":     {profile.ClientID},
		"scope":         {strings.Join(profile.Scopes, " ")},
		"audience":      {profile.Audience},
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	status, _, data, err := suspectCDo(ctx, http.MethodPost,
		suspectCMinimaxAccountBase()+"/oauth2/token",
		map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"User-Agent":   "minimax-code-cli",
		}, []byte(form.Encode()))
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("MiniMax token refresh failed: %w", err)
	}
	if status < 200 || status >= 300 {
		if status >= 400 && status < 500 {
			return http.StatusUnauthorized, fmt.Errorf(
				"MiniMax token refresh rejected (%d): %s — run `mcode login` again", status, suspectCErrorText(data))
		}
		return http.StatusInternalServerError, fmt.Errorf(
			"MiniMax token endpoint failed (%d): %s", status, suspectCErrorText(data))
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil || suspectCString(doc["access_token"]) == "" {
		return http.StatusInternalServerError, fmt.Errorf("MiniMax token refresh returned no access token")
	}
	profile.AccessToken = suspectCString(doc["access_token"])
	if rotated := suspectCString(doc["refresh_token"]); rotated != "" {
		profile.RefreshToken = rotated
	}
	expiresIn := int64(3600)
	if value, ok := doc["expires_in"].(float64); ok && value > 0 {
		expiresIn = int64(value)
	}
	profile.ExpiresAtMs = time.Now().UnixMilli() + expiresIn*1000
	suspectCMinimaxWriteProfile(profile)
	return http.StatusOK, nil
}

// suspectCMinimaxWriteProfile persists the rotated credential into its own
// record with a raised generation and keeps the CLI auth-state in sync.
func suspectCMinimaxWriteProfile(profile *suspectCMinimaxProfile) {
	suspectCMinimaxProfileMu.Lock()
	defer suspectCMinimaxProfileMu.Unlock()
	raw, err := os.ReadFile(profile.Path)
	if err != nil {
		return
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	records := suspectCRecord(doc["records"])
	if records == nil {
		return
	}
	record := suspectCRecord(records[profile.RecordKey])
	if record == nil {
		return
	}
	generation := profile.Generation
	for _, rawRecord := range records {
		if other := suspectCRecord(rawRecord); other != nil {
			if value, ok := other["generation"].(float64); ok && int64(value) > generation {
				generation = int64(value)
			}
		}
	}
	statePath := filepath.Join(filepath.Dir(profile.Path), "auth-state.json")
	var state map[string]any
	if stateRaw, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(stateRaw, &state)
		if value, ok := state["generation"].(float64); ok && int64(value) > generation {
			generation = int64(value)
		}
	}
	generation++
	profile.Generation = generation
	record["accessToken"] = profile.AccessToken
	if profile.RefreshToken != "" {
		record["refreshToken"] = profile.RefreshToken
	}
	record["expiresAtMs"] = profile.ExpiresAtMs
	record["generation"] = generation
	records[profile.RecordKey] = record
	doc["records"] = records
	if encoded, err := json.MarshalIndent(doc, "", "  "); err == nil {
		tmp := profile.Path + ".tmp"
		if os.WriteFile(tmp, append(encoded, '\n'), 0o600) == nil {
			_ = os.Rename(tmp, profile.Path)
			_ = os.Chmod(profile.Path, 0o600)
		}
	}
	if state != nil {
		if _, ok := state["generation"].(float64); ok {
			state["generation"] = generation
			state["expiresAtMs"] = profile.ExpiresAtMs
			state["status"] = "authenticated"
			if encoded, err := json.MarshalIndent(state, "", "  "); err == nil {
				tmp := statePath + ".tmp"
				if os.WriteFile(tmp, append(encoded, '\n'), 0o600) == nil {
					_ = os.Rename(tmp, statePath)
					_ = os.Chmod(statePath, 0o600)
				}
			}
		}
	}
}

// suspectCMinimaxPayload converts the OpenAI request into the Anthropic
// Messages payload the gateway expects.
func suspectCMinimaxPayload(model string, req suspectCRequest) map[string]any {
	var system []any
	messages := []any{}
	var pendingResults []any
	toolNames := map[string]string{}
	flushResults := func() {
		if len(pendingResults) > 0 {
			messages = append(messages, map[string]any{"role": "user", "content": pendingResults})
			pendingResults = nil
		}
	}
	for _, message := range req.Messages {
		text := messageText(message.Content)
		switch message.Role {
		case "system", "developer":
			if strings.TrimSpace(text) != "" {
				system = append(system, map[string]any{"type": "text", "text": strings.TrimSpace(text)})
			}
		case "assistant":
			flushResults()
			blocks := []any{}
			if text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
			for _, call := range message.ToolCalls {
				if call.ID == "" || call.Function.Name == "" {
					continue
				}
				toolNames[call.ID] = call.Function.Name
				var input any = map[string]any{}
				if json.Unmarshal([]byte(call.Function.Arguments), &input) != nil {
					input = map[string]any{}
				}
				blocks = append(blocks, map[string]any{
					"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": input,
				})
			}
			if len(blocks) > 0 {
				messages = append(messages, map[string]any{"role": "assistant", "content": blocks})
			}
		case "tool", "function":
			if message.ToolCallID == "" {
				continue
			}
			block := map[string]any{
				"type": "tool_result", "tool_use_id": message.ToolCallID, "content": text,
			}
			if name := message.Name; name != "" {
				block["name"] = name
			} else if name := toolNames[message.ToolCallID]; name != "" {
				block["name"] = name
			}
			pendingResults = append(pendingResults, block)
		default:
			flushResults()
			blocks := []any{}
			if text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": text})
			}
			blocks = append(blocks, suspectCMinimaxImageBlocks(message.Content)...)
			if len(blocks) > 0 {
				messages = append(messages, map[string]any{"role": "user", "content": blocks})
			}
		}
	}
	flushResults()
	// The gateway requires the conversation to start with a user turn.
	for len(messages) > 0 && suspectCString(suspectCRecord(messages[0])["role"]) != "user" {
		messages = messages[1:]
	}
	if len(messages) == 0 {
		messages = append(messages, map[string]any{
			"role": "user", "content": []any{map[string]any{"type": "text", "text": "(continue)"}},
		})
	}
	maxTokens := suspectCMaxTokens(req)
	if maxTokens <= 0 {
		if env, err := strconv.Atoi(strings.TrimSpace(os.Getenv("MINIMAX_CODE_MAX_TOKENS"))); err == nil && env > 0 {
			maxTokens = env
		} else {
			maxTokens = 8192
		}
	}
	payload := map[string]any{
		"model": model, "max_tokens": maxTokens, "messages": messages, "stream": false,
	}
	if len(system) > 0 {
		payload["system"] = system
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	choice := strings.Trim(strings.TrimSpace(string(req.ToolChoice)), `"`)
	if len(req.Tools) > 0 && choice != "none" {
		tools := []any{}
		for _, tool := range req.Tools {
			fn := suspectCRecord(tool["function"])
			schema := suspectCRecord(fn["parameters"])
			if len(schema) == 0 {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name": suspectCString(fn["name"]), "description": suspectCString(fn["description"]),
				"input_schema": schema,
			})
		}
		payload["tools"] = tools
		if choice == "required" || choice == "any" {
			payload["tool_choice"] = map[string]any{"type": "any"}
		} else if choice != "" {
			payload["tool_choice"] = map[string]any{"type": "auto"}
		}
	}
	if strings.TrimSpace(os.Getenv("MINIMAX_CODE_CONTEXT_WINDOW")) == "512000" {
		payload["context_window"] = 512000
	}
	return payload
}

func suspectCMinimaxImageBlocks(content json.RawMessage) []any {
	var parts []map[string]any
	if json.Unmarshal(content, &parts) != nil {
		return nil
	}
	var blocks []any
	for _, part := range parts {
		if suspectCString(part["type"]) != "image_url" {
			continue
		}
		url := suspectCString(suspectCRecord(part["image_url"])["url"])
		rest, ok := strings.CutPrefix(url, "data:")
		if !ok {
			continue
		}
		mediaType, data, found := strings.Cut(rest, ";base64,")
		if !found || mediaType == "" || data == "" {
			continue
		}
		blocks = append(blocks, map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": mediaType, "data": data},
		})
	}
	return blocks
}

// suspectCMinimaxEstimateTokens is a deliberately pessimistic script-aware
// estimate for the oversize guard (wide ~1, Cyrillic ~2, Latin ~3.5 chars).
func suspectCMinimaxEstimateTokens(payload map[string]any) int {
	raw, _ := json.Marshal(map[string]any{
		"messages": payload["messages"], "system": payload["system"], "tools": payload["tools"],
	})
	wide, cyrillic, total := 0, 0, 0
	for _, r := range string(raw) {
		total++
		switch {
		case (r >= 0x3000 && r <= 0x9fff) || (r >= 0xac00 && r <= 0xd7af) || (r >= 0xf900 && r <= 0xfaff):
			wide++
		case r >= 0x0400 && r <= 0x052f:
			cyrillic++
		}
	}
	latin := total - wide - cyrillic
	return wide + (cyrillic+1)/2 + int(float64(latin)/3.5+0.999)
}

func suspectCMinimaxInputLimit() int {
	limit := suspectCMinimaxMaxWindow
	if strings.TrimSpace(os.Getenv("MINIMAX_CODE_CONTEXT_WINDOW")) == "512000" {
		limit = 512000
	}
	if env, err := strconv.Atoi(strings.TrimSpace(os.Getenv("MINIMAX_CODE_MAX_INPUT_TOKENS"))); err == nil && env > 0 && env < limit {
		limit = env
	}
	return limit
}

var suspectCMinimaxContextError = regexp.MustCompile(
	`(?i)context window exceeds limit|prompt is too long|maximum context length|input is too long|context[_ ]length[_ ]exceeded|model_context_window_exceeded|too many tokens|token limit exceeded|exceeds the maximum allowed input length|exceeded model token limit`)

// suspectCMinimaxErrorStatus maps a gateway error carried in a 200 body.
func suspectCMinimaxErrorStatus(kind, message string) int {
	if suspectCMinimaxContextError.MatchString(message) {
		return http.StatusRequestEntityTooLarge
	}
	lower := strings.ToLower(kind)
	switch {
	case strings.Contains(lower, "invalid_request"), strings.Contains(lower, "not_found_error"),
		strings.Contains(lower, "request_too_large"), strings.Contains(lower, "permission_error"):
		return http.StatusBadRequest
	case strings.Contains(lower, "rate_limit"), strings.Contains(lower, "quota"),
		strings.Contains(lower, "overloaded"):
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// suspectCMinimaxGatewayText parses a JSON Messages answer or an Anthropic
// SSE stream. A refusal carried in a 200 body is an error, never empty text.
func suspectCMinimaxGatewayText(data []byte) (string, int, error) {
	if payloads := suspectCSSEPayloads(data); len(payloads) > 0 {
		var out strings.Builder
		for _, payload := range payloads {
			var event map[string]any
			if json.Unmarshal([]byte(payload), &event) != nil {
				continue
			}
			switch suspectCString(event["type"]) {
			case "content_block_delta":
				delta := suspectCRecord(event["delta"])
				if suspectCString(delta["type"]) == "text_delta" {
					out.WriteString(suspectCString(delta["text"]))
				}
			case "content_block_start":
				block := suspectCRecord(event["content_block"])
				if suspectCString(block["type"]) == "tool_use" {
					out.WriteString(suspectCToolCallText(suspectCString(block["name"]), "{}"))
				}
			case "error":
				record := suspectCRecord(event["error"])
				kind, message := suspectCString(record["type"]), suspectCString(record["message"])
				if message == "" {
					message = "the gateway answered with an error"
				}
				return "", suspectCMinimaxErrorStatus(kind, message),
					fmt.Errorf("MiniMax gateway error: %s", message)
			}
		}
		return out.String(), http.StatusOK, nil
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return "", http.StatusBadGateway,
			fmt.Errorf("MiniMax gateway returned an unreadable answer: %s", clip(data))
	}
	if raw, present := doc["error"]; present && raw != nil {
		record := suspectCRecord(raw)
		kind := suspectCString(record["type"])
		message := suspectCString(record["message"])
		if text, ok := raw.(string); ok {
			kind, message = "error", text
		}
		if message == "" {
			message = suspectCString(doc["message"])
		}
		if message == "" {
			message = "the gateway answered with an error"
		}
		return "", suspectCMinimaxErrorStatus(kind, message),
			fmt.Errorf("MiniMax gateway error: %s", message)
	}
	var out strings.Builder
	if content, ok := doc["content"].([]any); ok {
		for _, raw := range content {
			part := suspectCRecord(raw)
			switch suspectCString(part["type"]) {
			case "text":
				out.WriteString(suspectCString(part["text"]))
			case "tool_use":
				arguments, _ := json.Marshal(part["input"])
				out.WriteString(suspectCToolCallText(suspectCString(part["name"]), string(arguments)))
			}
		}
	}
	return out.String(), http.StatusOK, nil
}

func minimaxCodeChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	resolvedModel, err := suspectCMinimaxResolveModel(model)
	if err != nil {
		return http.StatusBadRequest, "", err
	}
	req := suspectCParseRequest(body)
	if len(req.Messages) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("minimax-code needs a user message")
	}
	payload := suspectCMinimaxPayload(resolvedModel, req)
	if tokens := suspectCMinimaxEstimateTokens(payload); tokens > suspectCMinimaxInputLimit() {
		return http.StatusRequestEntityTooLarge, "", fmt.Errorf(
			"MiniMax Code request is too large for the managed gateway transport: ~%d input tokens (limit %d). Trim the conversation and retry",
			tokens, suspectCMinimaxInputLimit())
	}

	// A pasted access token wins; otherwise the local profile owns auth.
	token := accessToken(secret)
	var profile *suspectCMinimaxProfile
	if token == "" || strings.HasPrefix(token, "{") {
		token = ""
		profile = suspectCMinimaxReadProfile(suspectCMinimaxAuthFile())
		if profile == nil {
			return http.StatusUnauthorized, "", fmt.Errorf(
				"MiniMax Code auth profile not found (%s) — install MiniMax Code and run `mcode login` first, or paste a MiniMax Code access token as the account key",
				suspectCMinimaxAuthFile())
		}
		token = profile.AccessToken
		expired := profile.ExpiresAtMs > 0 && profile.ExpiresAtMs-time.Now().UnixMilli() <= 60_000
		if expired && profile.RefreshToken != "" && profile.ClientID != "" {
			if status, refreshErr := suspectCMinimaxRefresh(ctx, profile); refreshErr != nil {
				return status, "", refreshErr
			}
			token = profile.AccessToken
		}
	}

	gatewayURL := strings.TrimSpace(os.Getenv("MINIMAX_CODE_GATEWAY_URL"))
	if gatewayURL == "" {
		gatewayURL = suspectCMinimaxGatewayURL
	}
	timeout := 100 * time.Second
	if env, err := strconv.Atoi(strings.TrimSpace(os.Getenv("MINIMAX_CODE_GATEWAY_TIMEOUT_MS"))); err == nil && env > 0 {
		timeout = time.Duration(env) * time.Millisecond
	}
	call := func(accessToken string) (int, []byte, error) {
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		status, _, data, err := suspectCPostJSON(callCtx, gatewayURL, map[string]string{
			"Authorization":     "Bearer " + accessToken,
			"anthropic-version": "2023-06-01",
			"User-Agent":        "MiniMaxAgent",
			"Accept":            "application/json",
		}, payload)
		return status, data, err
	}
	status, data, err := call(token)
	if err == nil && status == http.StatusUnauthorized && profile != nil &&
		profile.RefreshToken != "" && profile.ClientID != "" {
		// The token expired mid-flight: refresh once and repeat the call.
		if refreshStatus, refreshErr := suspectCMinimaxRefresh(ctx, profile); refreshErr != nil {
			return refreshStatus, "", refreshErr
		}
		status, data, err = call(profile.AccessToken)
	}
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("MiniMax managed gateway unavailable: %w", err)
	}
	if status < 200 || status >= 300 {
		message := suspectCErrorText(data)
		if suspectCMinimaxContextError.MatchString(message) {
			return http.StatusRequestEntityTooLarge, "", fmt.Errorf("MiniMax gateway error: %s", message)
		}
		if status == http.StatusUnauthorized {
			return status, "", fmt.Errorf(
				"MiniMax gateway rejected the access token (401): %s — run `mcode login` again", message)
		}
		return status, "", fmt.Errorf("MiniMax gateway rejected the request (%d): %s", status, message)
	}
	text, errStatus, err := suspectCMinimaxGatewayText(data)
	if err != nil {
		return errStatus, "", err
	}
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("MiniMax gateway returned an empty answer: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

// ---------------------------------------------------------------------------
// gitlab-duo (GitLab Duo): OAuth access token or PAT against the Code
// Suggestions API. OAuth tries the direct_access gateway first and falls
// back to the public completions endpoint on any failure, as upstream.
// ---------------------------------------------------------------------------

const (
	suspectCGitlabMaxExchangeChars    = 24_000
	suspectCGitlabMaxToolResultChars  = 8_000
	suspectCGitlabMaxInstructionChars = 4_000
)

var suspectCGitlabModels = []string{"claude-sonnet-4-6", "claude-haiku-4-5"}

func suspectCGitlabCapText(text string, max int) string {
	if len(text) <= max {
		return text
	}
	return fmt.Sprintf("%s\n…[truncated %d chars]", text[:max], len(text)-max)
}

// suspectCGitlabRoot resolves the instance root from the credential JSON
// (baseUrl/instanceUrl/host), the environment, the operator-configured
// provider base URL, or gitlab.com.
func suspectCGitlabRoot(secret, providerBase string) string {
	root := secretField(secret, "baseUrl", "base_url", "instanceUrl", "instance_url", "host")
	if root == "" {
		for _, env := range []string{"GITLAB_DUO_BASE_URL", "GITLAB_BASE_URL", "GITLAB_INSTANCE_URL"} {
			if value := strings.TrimSpace(os.Getenv(env)); value != "" {
				root = value
				break
			}
		}
	}
	if root == "" {
		root = strings.TrimSpace(providerBase)
	}
	if root == "" {
		root = "https://gitlab.com"
	}
	if !strings.Contains(root, "://") {
		root = "https://" + root
	}
	root = strings.TrimSuffix(root, "/")
	root = strings.TrimSuffix(root, "/api/v4")
	return strings.TrimSuffix(root, "/")
}

func suspectCGitlabGatewayURL(baseURL string) string {
	normalized := strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	switch {
	case strings.HasSuffix(normalized, "/ai/v2/completions"):
		return normalized
	case strings.HasSuffix(normalized, "/ai/v2"):
		return normalized + "/completions"
	default:
		return normalized + "/ai/v2/completions"
	}
}

func suspectCGitlabHasToolExchange(messages []suspectCMessage) bool {
	for _, message := range messages {
		if message.Role == "tool" {
			return true
		}
		if message.Role == "assistant" && len(message.ToolCalls) > 0 {
			return true
		}
	}
	return false
}

// suspectCGitlabPrompt flattens the conversation: Code Suggestions is a
// single-prompt completion API with no chat roles. Simple turns keep system
// + latest user; a tool exchange serializes the bounded recent history so
// the model continues instead of re-emitting the same tool call.
func suspectCGitlabPrompt(messages []suspectCMessage) string {
	if !suspectCGitlabHasToolExchange(messages) {
		var system, latestUser []string
		for _, message := range messages {
			text := strings.TrimSpace(messageText(message.Content))
			if text == "" {
				continue
			}
			switch message.Role {
			case "system", "developer":
				system = append(system, text)
			case "user":
				latestUser = []string{text}
			}
		}
		if len(system) == 0 {
			return strings.Join(latestUser, "")
		}
		return strings.TrimSpace("System instructions:\n" + strings.Join(system, "\n\n") +
			"\n\n" + strings.Join(latestUser, ""))
	}
	lastUser, lastToolRound := -1, -1
	for i, message := range messages {
		if message.Role == "user" {
			lastUser = i
		}
		if message.Role == "assistant" && len(message.ToolCalls) > 0 {
			lastToolRound = i
		}
	}
	tailStart := lastToolRound
	if tailStart < 0 {
		tailStart = lastUser
	}
	var system, convo []string
	for i, message := range messages {
		text := strings.TrimSpace(messageText(message.Content))
		switch message.Role {
		case "system", "developer":
			if text != "" {
				system = append(system, text)
			}
			continue
		}
		if i != lastUser && i < tailStart {
			continue
		}
		switch message.Role {
		case "user":
			if text != "" {
				convo = append(convo, "User: "+text)
			}
		case "assistant":
			lines := []string{}
			if text != "" {
				lines = append(lines, text)
			}
			for _, call := range message.ToolCalls {
				id := ""
				if call.ID != "" {
					id = " [" + call.ID + "]"
				}
				name := call.Function.Name
				if name == "" {
					name = "tool"
				}
				lines = append(lines, fmt.Sprintf("Called tool %s%s with arguments: %s",
					name, id, call.Function.Arguments))
			}
			if len(lines) > 0 {
				convo = append(convo, "Assistant: "+strings.Join(lines, "\n"))
			}
		case "tool":
			id, name := "", ""
			if message.ToolCallID != "" {
				id = " for " + message.ToolCallID
			}
			if message.Name != "" {
				name = " (" + message.Name + ")"
			}
			convo = append(convo, fmt.Sprintf("Tool result%s%s: %s",
				name, id, suspectCGitlabCapText(text, suspectCGitlabMaxToolResultChars)))
		}
	}
	header := ""
	if len(system) > 0 {
		header = "System instructions:\n" + strings.Join(system, "\n\n") + "\n\n"
	}
	body := strings.TrimSpace(header + strings.Join(convo, "\n\n") +
		"\n\nContinue the response using the tool result above; do not repeat the tool call.")
	return suspectCGitlabCapText(body, suspectCGitlabMaxExchangeChars)
}

func suspectCGitlabLatestInstruction(messages []suspectCMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			if text := strings.TrimSpace(messageText(messages[i].Content)); text != "" {
				return suspectCGitlabCapText(text, suspectCGitlabMaxInstructionChars)
			}
		}
	}
	return ""
}

// suspectCGitlabToolHint serializes the tool contract into the prompt: Duo
// has no native function calling, so calls come back as <tool> blocks.
func suspectCGitlabToolHint(tools []map[string]any) string {
	if len(tools) == 0 {
		return ""
	}
	var lines []string
	for _, tool := range tools {
		fn := suspectCRecord(tool["function"])
		name := suspectCString(fn["name"])
		if name == "" {
			continue
		}
		schema, _ := json.Marshal(fn["parameters"])
		lines = append(lines, fmt.Sprintf("- %s: %s Parameters: %s",
			name, suspectCString(fn["description"]), schema))
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\nAvailable tools:\n" + strings.Join(lines, "\n") +
		"\nTo call a tool, reply with exactly one block: <tool>{\"name\":\"<tool name>\",\"arguments\":{...}}</tool> and nothing else."
}

func suspectCGitlabPayload(secret string, req suspectCRequest) map[string]any {
	prompt := suspectCGitlabPrompt(req.Messages) + suspectCGitlabToolHint(req.Tools)
	instruction := prompt
	if suspectCGitlabHasToolExchange(req.Messages) {
		instruction = suspectCGitlabLatestInstruction(req.Messages)
	}
	fileName := secretField(secret, "fileName", "file_name")
	if fileName == "" {
		fileName = "snippet.txt"
	}
	payload := map[string]any{
		"current_file": map[string]any{
			"file_name":            fileName,
			"content_above_cursor": prompt,
			"content_below_cursor": "",
		},
		"intent":          "generation",
		"generation_type": "small_file",
		"stream":          false,
	}
	if projectPath := secretField(secret, "projectPath", "project_path"); projectPath != "" {
		payload["project_path"] = projectPath
	}
	if instruction != "" {
		payload["user_instruction"] = instruction
	}
	return payload
}

func suspectCGitlabResponseText(data []byte) string {
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	if choices, ok := doc["choices"].([]any); ok && len(choices) > 0 {
		choice := suspectCRecord(choices[0])
		if text := suspectCString(choice["text"]); text != "" {
			return text
		}
		if message := suspectCRecord(choice["message"]); message != nil {
			if text := suspectCString(message["content"]); text != "" {
				return text
			}
		}
	}
	return suspectCString(doc["content"])
}

func gitlabChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" || strings.HasPrefix(token, "{") {
		return http.StatusUnauthorized, "", fmt.Errorf(
			"gitlab-duo needs a GitLab sign-in (OAuth) or a personal access token with Duo/Code Suggestions access on a Premium/Ultimate instance; for self-hosted GitLab set the provider base URL, save baseUrl in the credential JSON, or set GITLAB_INSTANCE_URL")
	}
	req := suspectCParseRequest(body)
	if suspectCGitlabPrompt(req.Messages) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("gitlab duo requires at least one user message")
	}
	root := suspectCGitlabRoot(secret, providerBaseURL(ctx))
	payload := suspectCGitlabPayload(secret, req)
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	monolith := func() (int, []byte, error) {
		status, _, data, err := suspectCPostJSON(ctx,
			root+"/api/v4/code_suggestions/completions",
			map[string]string{"Authorization": "Bearer " + token, "Accept": "application/json"},
			payload)
		return status, data, err
	}

	// A PAT (glpat-…) goes straight to the public endpoint, as upstream's
	// non-OAuth provider does. Anything else first exchanges for direct
	// gateway access; every failure of that path falls back to the public
	// endpoint, which is also where a direct-gateway refusal lands.
	var status int
	var data []byte
	var err error
	usedDirect := false
	if !strings.HasPrefix(token, "glpat-") {
		if directStatus, directData, directErr := suspectCGitlabDirect(ctx, root, token, payload); directErr == nil && directStatus >= 200 && directStatus < 300 {
			status, data, usedDirect = directStatus, directData, true
		}
	}
	if !usedDirect {
		status, data, err = monolith()
		if err != nil {
			return http.StatusBadGateway, "", fmt.Errorf("gitlab duo connection failed: %w", err)
		}
	}
	if status < 200 || status >= 300 {
		switch status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return status, "", fmt.Errorf(
				"gitlab duo auth failed (%d): %s — check the token and that Duo is enabled for the account/instance",
				status, suspectCErrorText(data))
		case http.StatusTooManyRequests:
			return status, "", fmt.Errorf("gitlab duo rate limited the request (429): %s", suspectCErrorText(data))
		default:
			return status, "", fmt.Errorf("gitlab duo request failed (%d): %s", status, suspectCErrorText(data))
		}
	}
	text := suspectCGitlabResponseText(data)
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("gitlab duo returned an empty answer: %s", clip(data))
	}
	return http.StatusOK, text, nil
}

// suspectCGitlabDirect runs the direct_access exchange and the gateway call.
// Any failure is reported as an error so the caller falls back.
func suspectCGitlabDirect(ctx context.Context, root, token string, payload map[string]any) (int, []byte, error) {
	status, _, data, err := suspectCDo(ctx, http.MethodPost,
		root+"/api/v4/code_suggestions/direct_access",
		map[string]string{"Authorization": "Bearer " + token, "Accept": "application/json"}, nil)
	if err != nil {
		return 0, nil, err
	}
	if status < 200 || status >= 300 {
		return status, data, fmt.Errorf("direct_access rejected (%d)", status)
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return 0, nil, fmt.Errorf("direct_access returned an unreadable answer")
	}
	directToken := strings.TrimSpace(suspectCString(doc["token"]))
	baseURL := strings.TrimSpace(suspectCString(doc["base_url"]))
	if directToken == "" || baseURL == "" {
		return 0, nil, fmt.Errorf("direct_access returned no gateway token")
	}
	headers := map[string]string{
		"Authorization": "Bearer " + directToken,
		"Accept":        "application/json",
	}
	for key, value := range suspectCRecord(doc["headers"]) {
		if text := suspectCString(value); text != "" {
			headers[key] = text
		}
	}
	status, _, data, err = suspectCPostJSON(ctx, suspectCGitlabGatewayURL(baseURL), headers, payload)
	if err != nil {
		return 0, nil, err
	}
	if status < 200 || status >= 300 {
		return status, data, fmt.Errorf("direct gateway rejected (%d)", status)
	}
	return status, data, nil
}

// gitlabDuoChat is the catalog-slug spelling of gitlabChat.
func gitlabDuoChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	return gitlabChat(ctx, model, secret, body)
}
