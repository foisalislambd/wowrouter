package exec

// Bespoke executors ported from OmniRoute (MIT): Replicate predictions,
// NLP Cloud chatbot, 1min.ai chat-with-ai, and Trae's SOLO remote agent.
// Each returns finished assistant text only; tool calls are flattened into
// the prompt where the upstream has no tool protocol, and none of these
// upstreams return structured tool calls through these endpoints.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type suspectAMessage struct {
	Role    string
	Text    string
	Image   string
	HasText bool
}

type suspectARequest struct {
	Messages    []suspectAMessage
	Stream      bool
	Temperature *float64
	TopP        *float64
	MaxTokens   *float64
}

func suspectAParseRequest(body []byte) suspectARequest {
	var doc struct {
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
		Stream              bool     `json:"stream"`
		Temperature         *float64 `json:"temperature"`
		TopP                *float64 `json:"top_p"`
		MaxTokens           *float64 `json:"max_tokens"`
		MaxCompletionTokens *float64 `json:"max_completion_tokens"`
	}
	out := suspectARequest{}
	if json.Unmarshal(body, &doc) != nil {
		return out
	}
	out.Stream = doc.Stream
	out.Temperature = doc.Temperature
	out.TopP = doc.TopP
	out.MaxTokens = doc.MaxTokens
	if doc.MaxCompletionTokens != nil {
		out.MaxTokens = doc.MaxCompletionTokens
	}
	for _, m := range doc.Messages {
		msg := suspectAMessage{Role: strings.ToLower(strings.TrimSpace(m.Role))}
		if msg.Role == "" {
			msg.Role = "user"
		}
		msg.Text, msg.Image = suspectAContentParts(m.Content)
		var calls []string
		for _, call := range m.ToolCalls {
			if call.Function.Name != "" {
				calls = append(calls, fmt.Sprintf("[tool call %s(%s)]", call.Function.Name, call.Function.Arguments))
			}
		}
		if len(calls) > 0 {
			if msg.Text != "" {
				msg.Text += "\n"
			}
			msg.Text += strings.Join(calls, "\n")
		}
		msg.HasText = strings.TrimSpace(msg.Text) != ""
		out.Messages = append(out.Messages, msg)
	}
	return out
}

func suspectAContentParts(raw json.RawMessage) (text, image string) {
	if len(raw) == 0 {
		return "", ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, ""
	}
	var parts []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		ImageURL json.RawMessage `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return "", ""
	}
	var texts []string
	for _, part := range parts {
		switch part.Type {
		case "text", "input_text", "":
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		case "image_url", "input_image":
			if image != "" {
				continue
			}
			var asString string
			if json.Unmarshal(part.ImageURL, &asString) == nil {
				image = asString
			} else {
				var ref struct {
					URL string `json:"url"`
				}
				if json.Unmarshal(part.ImageURL, &ref) == nil {
					image = ref.URL
				}
			}
		}
	}
	return strings.Join(texts, "\n"), image
}

func suspectAFirstImage(messages []suspectAMessage) string {
	for _, m := range messages {
		if m.Image != "" {
			return m.Image
		}
	}
	return ""
}

// suspectASystemAndTurns splits system/developer text from the rest.
func suspectASystemAndTurns(messages []suspectAMessage) (string, []suspectAMessage) {
	var system []string
	var turns []suspectAMessage
	for _, m := range messages {
		if !m.HasText {
			continue
		}
		if m.Role == "system" || m.Role == "developer" {
			system = append(system, strings.TrimSpace(m.Text))
		} else {
			turns = append(turns, m)
		}
	}
	return strings.Join(system, "\n\n"), turns
}

func suspectADo(ctx context.Context, method, target string, headers map[string]string, payload any) (*http.Response, []byte, error) {
	var reader io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp, data, err
}

// suspectAErrorDetail pulls a human message out of common error envelopes.
func suspectAErrorDetail(data []byte) string {
	var doc map[string]any
	if json.Unmarshal(data, &doc) == nil {
		for _, key := range []string{"detail", "message", "error"} {
			switch value := doc[key].(type) {
			case string:
				if strings.TrimSpace(value) != "" {
					return clip([]byte(value))
				}
			case map[string]any:
				if msg, ok := value["message"].(string); ok && strings.TrimSpace(msg) != "" {
					return clip([]byte(msg))
				}
			}
		}
	}
	return clip(data)
}

func suspectAUpstreamError(provider string, resp *http.Response, data []byte) (int, string, error) {
	detail := suspectAErrorDetail(data)
	if detail != "" {
		return resp.StatusCode, "", fmt.Errorf("%s API failed with status %d: %s", provider, resp.StatusCode, detail)
	}
	return resp.StatusCode, "", fmt.Errorf("%s API failed with status %d", provider, resp.StatusCode)
}

// suspectASSEEvents parses an SSE body into (event, data) pairs. Only one
// leading space is stripped from data lines, preserving token whitespace.
func suspectASSEEvents(data []byte) [][2]string {
	var events [][2]string
	event := "message"
	var lines []string
	flush := func() {
		if len(lines) > 0 || event != "message" {
			events = append(events, [2]string{event, strings.Join(lines, "\n")})
		}
		event = "message"
		lines = nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			value := line[len("data:"):]
			lines = append(lines, strings.TrimPrefix(value, " "))
		default:
			// Bare lines (NLP Cloud sometimes streams unframed text).
			lines = append(lines, line)
		}
	}
	flush()
	return events
}

// --- Replicate -----------------------------------------------------------

var suspectAReplicateModelPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(?::[A-Za-z0-9]+)?$`)

// Test hooks: poll cadence/deadline (OmniRoute uses 1s / 120s).
var (
	suspectAReplicatePollInterval = time.Second
	suspectAReplicatePollDeadline = 120 * time.Second
)

type suspectAReplicatePrediction struct {
	Status string          `json:"status"`
	Output json.RawMessage `json:"output"`
	Error  string          `json:"error"`
	URLs   struct {
		Get    string `json:"get"`
		Cancel string `json:"cancel"`
		Stream string `json:"stream"`
	} `json:"urls"`
}

func suspectAReplicateOutputText(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	var parts []string
	if json.Unmarshal(raw, &parts) == nil {
		return strings.Join(parts, "")
	}
	return ""
}

func suspectASameOrigin(candidate, requestURL string) bool {
	c, err1 := url.Parse(candidate)
	r, err2 := url.Parse(requestURL)
	return err1 == nil && err2 == nil && c.Scheme == r.Scheme && c.Host == r.Host && candidate != ""
}

func suspectATrustedReplicateStream(candidate, requestURL string) bool {
	if suspectASameOrigin(candidate, requestURL) {
		return true
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "replicate.com" || strings.HasSuffix(host, ".replicate.com")
}

func replicateChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	key := accessToken(secret)
	if key == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("replicate needs an API token: create one at https://replicate.com/account/api-tokens and paste it as the API key")
	}
	model = strings.TrimSpace(model)
	if !suspectAReplicateModelPattern.MatchString(model) {
		return http.StatusBadRequest, "", fmt.Errorf("replicate model IDs must look like owner/name or owner/name:version, got %q", model)
	}
	path, version, _ := strings.Cut(model, ":")
	parsed := suspectAParseRequest(body)
	system, turns := suspectASystemAndTurns(parsed.Messages)
	var prompt string
	if len(turns) == 1 && turns[0].Role == "user" {
		prompt = strings.TrimSpace(turns[0].Text)
	} else {
		var lines []string
		for _, turn := range turns {
			label := "User"
			switch turn.Role {
			case "assistant":
				label = "Assistant"
			case "tool", "function":
				label = "Tool result"
			}
			lines = append(lines, label+": "+strings.TrimSpace(turn.Text))
		}
		if len(turns) > 0 && turns[len(turns)-1].Role != "assistant" {
			lines = append(lines, "Assistant:")
		}
		prompt = strings.Join(lines, "\n")
	}
	if strings.TrimSpace(prompt) == "" {
		// Fall back to the shared helper so a plain user turn still works
		// if the richer parse above saw an unexpected shape.
		if user, sys := chatText(body); strings.TrimSpace(user) != "" {
			prompt, system = user, sys
		} else {
			return http.StatusBadRequest, "", fmt.Errorf("replicate requests require at least one user message")
		}
	}

	input := map[string]any{"prompt": prompt}
	if system != "" {
		input["system_prompt"] = system
	}
	if image := suspectAFirstImage(parsed.Messages); image != "" {
		input["image"] = image
	}
	if parsed.MaxTokens != nil {
		input["max_tokens"] = *parsed.MaxTokens
	}
	if parsed.Temperature != nil {
		input["temperature"] = *parsed.Temperature
	}
	if parsed.TopP != nil {
		input["top_p"] = *parsed.TopP
	}
	payload := map[string]any{"input": input}
	endpoint := "https://api.replicate.com/v1/models/" + path + "/predictions"
	if version != "" {
		payload["version"] = version
		endpoint = "https://api.replicate.com/v1/predictions"
	}
	if parsed.Stream {
		payload["stream"] = true
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + key,
	}
	if !parsed.Stream {
		// Replicate holds the connection up to 60s with Prefer: wait.
		headers["Prefer"] = "wait=60"
	}
	resp, data, err := suspectADo(ctx, http.MethodPost, endpoint, headers, payload)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("replicate request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return suspectAUpstreamError("Replicate", resp, data)
	}
	var prediction suspectAReplicatePrediction
	if json.Unmarshal(data, &prediction) != nil {
		return http.StatusBadGateway, "", fmt.Errorf("replicate returned an unparseable prediction: %s", clip(data))
	}

	terminal := func(status string) bool {
		return status == "succeeded" || status == "failed" || status == "canceled"
	}
	// Streaming: relay the native SSE output events (fetched without
	// credentials; the stream URL is pre-signed on a replicate.com host).
	if parsed.Stream && !terminal(prediction.Status) && suspectATrustedReplicateStream(prediction.URLs.Stream, endpoint) {
		streamResp, streamData, err := suspectADo(ctx, http.MethodGet, prediction.URLs.Stream, map[string]string{
			"Accept": "text/event-stream", "Cache-Control": "no-store",
		}, nil)
		if err != nil {
			return http.StatusBadGateway, "", fmt.Errorf("replicate stream failed: %w", err)
		}
		if streamResp.StatusCode < 200 || streamResp.StatusCode >= 300 {
			return suspectAUpstreamError("Replicate", streamResp, streamData)
		}
		var out strings.Builder
		for _, event := range suspectASSEEvents(streamData) {
			switch event[0] {
			case "output":
				out.WriteString(event[1])
			case "error":
				return http.StatusBadGateway, "", fmt.Errorf("replicate prediction failed: %s", suspectAErrorDetail([]byte(event[1])))
			case "done":
			}
		}
		if strings.TrimSpace(out.String()) == "" {
			return http.StatusBadGateway, "", fmt.Errorf("replicate stream returned no output")
		}
		return http.StatusOK, out.String(), nil
	}

	// Poll until terminal.
	pollHeaders := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + key,
	}
	deadline := time.Now().Add(suspectAReplicatePollDeadline)
	for !terminal(prediction.Status) {
		if !suspectASameOrigin(prediction.URLs.Get, endpoint) {
			return http.StatusBadGateway, "", fmt.Errorf("replicate returned an unexpected polling URL")
		}
		if time.Now().After(deadline) {
			if suspectASameOrigin(prediction.URLs.Cancel, endpoint) {
				_, _, _ = suspectADo(ctx, http.MethodPost, prediction.URLs.Cancel, pollHeaders, nil)
			}
			return http.StatusGatewayTimeout, "", fmt.Errorf("replicate prediction did not finish in time")
		}
		select {
		case <-ctx.Done():
			return http.StatusBadGateway, "", ctx.Err()
		case <-time.After(suspectAReplicatePollInterval):
		}
		pollResp, pollData, err := suspectADo(ctx, http.MethodGet, prediction.URLs.Get, pollHeaders, nil)
		if err != nil {
			return http.StatusBadGateway, "", fmt.Errorf("replicate polling failed: %w", err)
		}
		if pollResp.StatusCode < 200 || pollResp.StatusCode >= 300 {
			return suspectAUpstreamError("Replicate", pollResp, pollData)
		}
		if json.Unmarshal(pollData, &prediction) != nil {
			return http.StatusBadGateway, "", fmt.Errorf("replicate returned an unparseable prediction while polling: %s", clip(pollData))
		}
	}
	if prediction.Status != "succeeded" {
		reason := ""
		if prediction.Error != "" {
			reason = ": " + clip([]byte(prediction.Error))
		}
		return http.StatusBadGateway, "", fmt.Errorf("replicate prediction %s%s", prediction.Status, reason)
	}
	text := suspectAReplicateOutputText(prediction.Output)
	if strings.TrimSpace(text) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("replicate prediction succeeded but returned no text output")
	}
	return http.StatusOK, text, nil
}

// --- NLP Cloud -----------------------------------------------------------

func nlpcloudChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	key := accessToken(secret)
	if key == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("nlpcloud needs an API key: create one at https://nlpcloud.com and paste it as the API key (sent as 'Authorization: Token <key>')")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = "chatdolphin"
	}
	parsed := suspectAParseRequest(body)
	system, turns := suspectASystemAndTurns(parsed.Messages)
	lastUser := -1
	for i, turn := range turns {
		if turn.Role == "user" {
			lastUser = i
		}
	}
	if lastUser < 0 {
		return http.StatusBadRequest, "", fmt.Errorf("nlpcloud requests require at least one user message")
	}
	type historyEntry struct {
		Input    string `json:"input"`
		Response string `json:"response"`
	}
	var history []historyEntry
	pending := ""
	for _, turn := range turns[:lastUser] {
		switch turn.Role {
		case "user":
			pending = strings.TrimSpace(turn.Text)
		case "assistant":
			if pending != "" {
				history = append(history, historyEntry{Input: pending, Response: strings.TrimSpace(turn.Text)})
				pending = ""
			}
		}
	}
	payload := map[string]any{
		"input": strings.TrimSpace(turns[lastUser].Text),
		"model": model,
	}
	if system != "" {
		payload["context"] = system
	}
	if len(history) > 0 {
		payload["history"] = history
	}
	if parsed.Stream {
		payload["stream"] = true
	}
	if parsed.Temperature != nil {
		payload["temperature"] = *parsed.Temperature
	}
	if parsed.TopP != nil {
		payload["top_p"] = *parsed.TopP
	}
	accept := "application/json"
	if parsed.Stream {
		accept = "text/event-stream"
	}
	endpoint := "https://api.nlpcloud.io/v1/gpu/" + url.PathEscape(model) + "/chatbot"
	resp, data, err := suspectADo(ctx, http.MethodPost, endpoint, map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Token " + key,
		"Accept":        accept,
	}, payload)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("nlpcloud request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return suspectAUpstreamError("NLP Cloud", resp, data)
	}
	// JSON reply: {"response": "..."} (also what a stream request may get).
	var doc struct {
		Response string `json:"response"`
	}
	if json.Unmarshal(data, &doc) == nil && doc.Response != "" {
		return http.StatusOK, doc.Response, nil
	}
	// SSE reply: data frames carrying JSON {response|content|token} or raw text.
	var out strings.Builder
	for _, event := range suspectASSEEvents(data) {
		chunk := strings.TrimSpace(event[1])
		if chunk == "" || chunk == "[DONE]" {
			continue
		}
		if strings.HasPrefix(chunk, "{") {
			var frame struct {
				Response string `json:"response"`
				Content  string `json:"content"`
				Token    string `json:"token"`
			}
			if json.Unmarshal([]byte(chunk), &frame) == nil {
				out.WriteString(firstNonEmptySuspectA(frame.Response, frame.Content, frame.Token))
				continue
			}
		}
		out.WriteString(chunk)
	}
	if strings.TrimSpace(out.String()) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("nlpcloud returned no response text: %s", clip(data))
	}
	return http.StatusOK, out.String(), nil
}

func firstNonEmptySuspectA(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// --- 1min.ai -------------------------------------------------------------

func oneminaiChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	key := accessToken(secret)
	if key == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("oneminai (1min.ai) needs an API key: create one per https://docs.1min.ai/docs/api/create-api-key and paste it as the API key (sent as the API-KEY header)")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	parsed := suspectAParseRequest(body)
	var prompt string
	if len(parsed.Messages) == 1 && parsed.Messages[0].Role == "user" {
		prompt = parsed.Messages[0].Text
	} else {
		labels := map[string]string{"system": "System", "developer": "System", "user": "User", "assistant": "Assistant"}
		var lines []string
		for _, m := range parsed.Messages {
			if !m.HasText {
				continue
			}
			label := labels[m.Role]
			if label == "" {
				label = m.Role
			}
			lines = append(lines, label+": "+m.Text)
		}
		prompt = strings.Join(lines, "\n\n")
	}
	if strings.TrimSpace(prompt) == "" {
		return http.StatusBadRequest, "", fmt.Errorf("oneminai requests require at least one user message")
	}
	endpoint := "https://api.1min.ai/api/chat-with-ai"
	if parsed.Stream {
		endpoint += "?isStreaming=true"
	}
	resp, data, err := suspectADo(ctx, http.MethodPost, endpoint, map[string]string{
		"Content-Type": "application/json",
		"API-KEY":      key,
	}, map[string]any{
		"type":         "UNIFY_CHAT_WITH_AI",
		"model":        model,
		"promptObject": map[string]any{"prompt": prompt},
	})
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("oneminai request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return suspectAUpstreamError("1min.ai", resp, data)
	}
	if parsed.Stream && strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		var out strings.Builder
		for _, event := range suspectASSEEvents(data) {
			switch event[0] {
			case "content":
				var frame struct {
					Content string `json:"content"`
				}
				if json.Unmarshal([]byte(event[1]), &frame) == nil {
					out.WriteString(frame.Content)
				}
			case "error":
				detail := suspectAErrorDetail([]byte(event[1]))
				if detail == "" {
					detail = "1min.ai upstream stream failed"
				}
				return http.StatusBadGateway, "", fmt.Errorf("1min.ai stream error: %s", detail)
			}
			// "result" repeats the final record; "done" just ends the turn.
		}
		if strings.TrimSpace(out.String()) == "" {
			return http.StatusBadGateway, "", fmt.Errorf("oneminai stream returned no content")
		}
		return http.StatusOK, out.String(), nil
	}
	var doc struct {
		AIRecord struct {
			AIRecordDetail struct {
				ResultObject []json.RawMessage `json:"resultObject"`
			} `json:"aiRecordDetail"`
		} `json:"aiRecord"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return http.StatusBadGateway, "", fmt.Errorf("oneminai returned an unparseable response: %s", clip(data))
	}
	var out strings.Builder
	for _, part := range doc.AIRecord.AIRecordDetail.ResultObject {
		var text string
		if json.Unmarshal(part, &text) == nil {
			out.WriteString(text)
		}
	}
	if strings.TrimSpace(out.String()) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("oneminai returned no result text: %s", clip(data))
	}
	return http.StatusOK, out.String(), nil
}

// --- Trae ----------------------------------------------------------------

// suspectATraeIdentity reads optional identity fields from a JSON secret
// (camelCase as OmniRoute's providerSpecificData, or snake_case).
func suspectATraeIdentity(secret string) map[string]string {
	out := map[string]string{}
	var doc map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(secret)), &doc) != nil {
		return out
	}
	collect := func(source map[string]any) {
		for key, value := range source {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				out[key] = strings.TrimSpace(text)
			}
		}
	}
	collect(doc)
	if nested, ok := doc["providerSpecificData"].(map[string]any); ok {
		collect(nested)
	}
	return out
}

func suspectATraeField(identity map[string]string, fallback string, keys ...string) string {
	for _, key := range keys {
		if value := identity[key]; value != "" {
			return value
		}
	}
	return fallback
}

func traeChat(ctx context.Context, model, secret string, body []byte) (int, string, error) {
	token := accessToken(secret)
	if token == "" {
		return http.StatusUnauthorized, "", fmt.Errorf("trae needs a Cloud-IDE-JWT: authorize via trae.ai, or sign in at work.trae.ai and paste the Cloud-IDE-JWT (~14-day lifetime) as the access token; re-paste on expiry (no headless refresh for pasted tokens)")
	}
	identity := suspectATraeIdentity(secret)
	webOrigin := strings.TrimSuffix(suspectATraeField(identity, "https://work.trae.ai", "refererOrigin", "referer_origin"), "/")
	headers := map[string]string{
		"Authorization":          "Cloud-IDE-JWT " + token,
		"Content-Type":           "application/json",
		"X-Trae-Client-Type":     "web",
		"X-Preferenced-Language": suspectATraeField(identity, "en", "appLanguage", "app_language"),
		"x-user-region":          suspectATraeField(identity, "US", "userRegion", "user_region"),
		"Referer":                webOrigin + "/",
		"Origin":                 webOrigin,
		"User-Agent":             "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36",
	}
	if tz := suspectATraeField(identity, "", "userTimezone", "user_timezone"); tz != "" {
		headers["x-trae-user-timezone"] = tz
	}

	parsed := suspectAParseRequest(body)
	var parts []string
	for _, m := range parsed.Messages {
		if !m.HasText {
			continue
		}
		switch m.Role {
		case "system", "developer":
			parts = append(parts, "[System]\n"+m.Text)
		case "assistant":
			parts = append(parts, "[Assistant]\n"+m.Text)
		default:
			parts = append(parts, m.Text)
		}
	}
	if len(parts) == 0 {
		return http.StatusBadRequest, "", fmt.Errorf("trae requests require at least one user message")
	}
	queryBytes, _ := json.Marshal([]map[string]any{
		{"type": "text", "data": map[string]any{"content": strings.Join(parts, "\n\n")}},
	})

	mode, strategy, modelName := "code", "manual", strings.TrimSpace(model)
	switch strings.ToLower(modelName) {
	case "work", "auto-work", "solo-work":
		mode, strategy, modelName = "work", "auto", ""
	case "", "auto":
		strategy, modelName = "auto", ""
	}
	region := suspectATraeField(identity, "US-East", "region")
	commonParams, _ := json.Marshal(map[string]any{
		"language":        "en-us",
		"app_language":    suspectATraeField(identity, "en", "appLanguage", "app_language"),
		"quality":         "stable",
		"app_version":     suspectATraeField(identity, "1.0.0.1229", "appVersion", "app_version"),
		"web_id":          suspectATraeField(identity, "", "webId", "web_id"),
		"user_identity":   suspectATraeField(identity, "Free", "userIdentity", "user_identity"),
		"is_freshman":     "0",
		"biz_user_id":     suspectATraeField(identity, "", "bizUserId", "biz_user_id"),
		"user_unique_id":  suspectATraeField(identity, "", "userUniqueId", "user_unique_id"),
		"scope":           suspectATraeField(identity, "marscode-us", "scope"),
		"tenant":          suspectATraeField(identity, "marscode", "tenant"),
		"region":          region,
		"aiRegion":        suspectATraeField(identity, region, "aiRegion", "ai_region"),
		"is_privacy_mode": 0,
		"privacy_mode":    "off",
		"solo_chat_mode":  mode,
	})
	base := "https://core-normal.trae.ai/api/remote/v1"
	resp, data, err := suspectADo(ctx, http.MethodPost, base+"/chat_sessions", headers, map[string]any{
		"mode":           mode,
		"environment_id": "default",
		"initial_message": map[string]any{
			"chat_session_id":          "",
			"content":                  []any{},
			"query":                    string(queryBytes),
			"model_name":               modelName,
			"agent_type":               "solo_agent_remote",
			"model_selection_strategy": strategy,
			"common_params":            string(commonParams),
		},
		"env":                 "remote",
		"auto_create_project": false,
		"origin":              "web",
	})
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("trae create session failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return suspectAUpstreamError("Trae", resp, data)
	}
	var created struct {
		Code int `json:"code"`
		Data struct {
			ChatSessionID string `json:"chat_session_id"`
			MessageID     string `json:"message_id"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &created) != nil || created.Code != 0 || created.Data.ChatSessionID == "" {
		return http.StatusBadGateway, "", fmt.Errorf("trae create session failed: %s", clip(data))
	}

	streamCtx, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	eventsURL := base + "/chat_sessions/" + url.PathEscape(created.Data.ChatSessionID) +
		"/events?reply_to_message_id=" + url.QueryEscape(created.Data.MessageID)
	eventsResp, eventsData, err := suspectADo(streamCtx, http.MethodGet, eventsURL, headers, nil)
	if err != nil {
		return http.StatusBadGateway, "", fmt.Errorf("trae events stream failed: %w", err)
	}
	if eventsResp.StatusCode < 200 || eventsResp.StatusCode >= 300 {
		return suspectAUpstreamError("Trae", eventsResp, eventsData)
	}
	// plan_item thoughts are cumulative per plan-item id; longest wins, and
	// a trailing empty thought must not wipe accumulated text.
	var order []string
	thoughts := map[string]string{}
	for _, event := range suspectASSEEvents(eventsData) {
		switch event[0] {
		case "plan_item":
			var frame struct {
				ID      string `json:"id"`
				Thought string `json:"thought"`
			}
			if json.Unmarshal([]byte(event[1]), &frame) != nil || frame.ID == "" {
				continue
			}
			if _, seen := thoughts[frame.ID]; !seen {
				order = append(order, frame.ID)
				thoughts[frame.ID] = ""
			}
			if len(frame.Thought) >= len(thoughts[frame.ID]) {
				thoughts[frame.ID] = frame.Thought
			}
		case "error":
			var frame struct {
				Code    any    `json:"code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal([]byte(event[1]), &frame)
			return http.StatusBadGateway, "", fmt.Errorf("trae %v: %s", frame.Code, clip([]byte(frame.Message)))
		case "done":
		}
	}
	var out strings.Builder
	for _, id := range order {
		out.WriteString(thoughts[id])
	}
	if strings.TrimSpace(out.String()) == "" {
		return http.StatusBadGateway, "", fmt.Errorf("trae returned no assistant text")
	}
	return http.StatusOK, out.String(), nil
}
