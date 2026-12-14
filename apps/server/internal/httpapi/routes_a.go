package httpapi

// Routes slice A: legacy completions, moderations, web search, single-model
// retrieve, stored-response sub-paths, batch list/cancel, and provider
// passthrough. Everything here forwards to a real configured provider or
// returns a clear error; nothing fabricates scores or results.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/provider/adapt"
	"airoute/server/internal/provider/openai"
	"airoute/server/internal/store"
)

// ---------------------------------------------------------------------------
// POST /v1/completions (legacy text completion, translated to chat)
// ---------------------------------------------------------------------------

func (s *Server) gatewayCompletions(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_body")
		return
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(raw, &req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	var model string
	_ = json.Unmarshal(req["model"], &model)
	if strings.TrimSpace(model) == "" {
		writeOpenAIError(w, http.StatusBadRequest, "The model field is required.", "invalid_request_error", "model_required")
		return
	}
	prompts, err := parseLegacyPrompts(req["prompt"])
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_prompt")
		return
	}
	if bestOf := rawInt(req["best_of"]); bestOf > 1 {
		writeOpenAIError(w, http.StatusBadRequest, "best_of is not supported by the chat translation; use n instead.", "invalid_request_error", "unsupported_parameter")
		return
	}
	stream := rawBool(req["stream"])
	echo := rawBool(req["echo"])
	var suffix string
	_ = json.Unmarshal(req["suffix"], &suffix)
	n := rawInt(req["n"])
	if n < 1 {
		n = 1
	}

	chatBody := func(prompt string) []byte {
		body := map[string]any{
			"model":    model,
			"messages": []any{map[string]any{"role": "user", "content": prompt}},
			"stream":   stream,
			"n":        n,
		}
		for _, field := range []string{"temperature", "top_p", "max_tokens", "max_completion_tokens", "stop", "presence_penalty", "frequency_penalty", "seed", "user", "logit_bias", "stream_options"} {
			if value, present := req[field]; present {
				body[field] = value
			}
		}
		encoded, _ := json.Marshal(body)
		return encoded
	}
	chatRequest := func(prompt string) *http.Request {
		clone := r.Clone(r.Context())
		encoded := chatBody(prompt)
		clone.Body = io.NopCloser(bytes.NewReader(encoded))
		clone.ContentLength = int64(len(encoded))
		clone.Header = r.Header.Clone()
		clone.Header.Set("Content-Type", "application/json")
		return clone
	}

	if stream {
		writer := &completionStreamWriter{w: w, header: http.Header{}, model: model, echo: echo, prompts: prompts, suffix: suffix}
		for i, prompt := range prompts {
			writer.indexOffset = i * n
			writer.promptIndex = i
			writer.suppressDone = i < len(prompts)-1
			writer.resetForPrompt()
			s.proxyChat(writer, chatRequest(prompt), "gateway", keyID)
			writer.finish()
			if writer.failed {
				return
			}
		}
		return
	}

	var choices []any
	usage := map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
	id, created := "", int64(0)
	for i, prompt := range prompts {
		rec := newCapture()
		s.proxyChat(rec, chatRequest(prompt), "gateway", keyID)
		if rec.Code >= 400 {
			for key, values := range rec.Header() {
				w.Header()[key] = values
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.buf.Bytes())
			return
		}
		converted, err := chatToTextCompletion(rec.buf.Bytes(), model, prompt, echo, suffix, i*n)
		if err != nil {
			writeOpenAIError(w, http.StatusBadGateway, "upstream returned a response that is not a chat completion", "server_error", "upstream_error")
			return
		}
		if id == "" {
			id, created = converted.id, converted.created
		}
		choices = append(choices, converted.choices...)
		for key := range usage {
			usage[key] += converted.usage[key]
		}
	}
	if id == "" {
		id = "cmpl-" + randomHex(12)
		created = time.Now().Unix()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": id, "object": "text_completion", "created": created, "model": model,
		"choices": choices, "usage": usage,
	})
}

func parseLegacyPrompts(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("The prompt field is required.")
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return []string{single}, nil
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		if len(many) == 0 {
			return nil, errors.New("The prompt field must not be empty.")
		}
		if len(many) > 16 {
			return nil, errors.New("At most 16 prompts per request are supported.")
		}
		return many, nil
	}
	return nil, errors.New("prompt must be a string or an array of strings; token-id prompts are not supported.")
}

type textCompletion struct {
	id      string
	created int64
	choices []any
	usage   map[string]int
}

// chatToTextCompletion converts a chat.completion JSON body (or an SSE chat
// stream some providers return even when stream=false) into legacy choices.
func chatToTextCompletion(payload []byte, model, prompt string, echo bool, suffix string, indexOffset int) (textCompletion, error) {
	out := textCompletion{created: time.Now().Unix(), usage: map[string]int{}}
	trimmed := strings.TrimSpace(string(payload))
	if strings.HasPrefix(trimmed, "data:") || strings.HasPrefix(trimmed, "event:") {
		text, finish := aggregateChatStream(payload)
		out.choices = []any{legacyChoice(decorateLegacyText(text, prompt, echo, suffix), indexOffset, finish)}
		return out, nil
	}
	var chat struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Text         string `json:"text"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]int `json:"usage"`
	}
	if err := json.Unmarshal(payload, &chat); err != nil || len(chat.Choices) == 0 {
		return out, errors.New("not a chat completion")
	}
	out.id = legacyID(chat.ID)
	if chat.Created != 0 {
		out.created = chat.Created
	}
	for _, choice := range chat.Choices {
		text := choice.Message.Content
		if text == "" {
			text = choice.Text
		}
		out.choices = append(out.choices, legacyChoice(decorateLegacyText(text, prompt, echo, suffix), indexOffset+choice.Index, choice.FinishReason))
	}
	for key, value := range chat.Usage {
		out.usage[key] = value
	}
	return out, nil
}

func legacyChoice(text string, index int, finish string) map[string]any {
	if finish == "" {
		finish = "stop"
	}
	return map[string]any{"text": text, "index": index, "logprobs": nil, "finish_reason": finish}
}

func decorateLegacyText(text, prompt string, echo bool, suffix string) string {
	if echo {
		text = prompt + text
	}
	return text + suffix
}

func legacyID(chatID string) string {
	if chatID == "" {
		return "cmpl-" + randomHex(12)
	}
	return "cmpl-" + strings.TrimPrefix(strings.TrimPrefix(chatID, "chatcmpl-"), "chatcmpl_")
}

func aggregateChatStream(payload []byte) (string, string) {
	var text strings.Builder
	finish := "stop"
	for _, line := range strings.Split(string(payload), "\n") {
		data, ok := sseData(line)
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		for _, choice := range chunk.Choices {
			text.WriteString(choice.Delta.Content)
			if choice.FinishReason != "" {
				finish = choice.FinishReason
			}
		}
	}
	return text.String(), finish
}

func sseData(line string) (string, bool) {
	line = strings.TrimRight(line, "\r")
	if !strings.HasPrefix(line, "data:") {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "data:")), true
}

// completionStreamWriter translates chat SSE chunks into text_completion SSE
// chunks as they arrive. A buffered JSON reply (cache hit, native provider)
// is converted to chunks at finish; an error reply passes through untouched
// when nothing has been streamed yet.
type completionStreamWriter struct {
	w            http.ResponseWriter
	header       http.Header
	model        string
	prompts      []string
	promptIndex  int
	echo         bool
	suffix       string
	indexOffset  int
	suppressDone bool

	status      int
	mode        string // "", "sse", "json", "passthrough"
	partial     []byte
	jsonBuf     bytes.Buffer
	wroteHeader bool
	failed      bool
	echoSent    bool
	id          string
	created     int64
}

func (c *completionStreamWriter) Header() http.Header { return c.header }

func (c *completionStreamWriter) resetForPrompt() {
	c.status, c.mode, c.partial, c.echoSent = 0, "", nil, false
	c.jsonBuf.Reset()
}

func (c *completionStreamWriter) WriteHeader(status int) {
	if c.status != 0 {
		return
	}
	c.status = status
	switch {
	case status >= 400 && !c.wroteHeader:
		c.mode = "passthrough"
		for key, values := range c.header {
			c.w.Header()[key] = values
		}
		if c.w.Header().Get("Content-Type") == "" {
			c.w.Header().Set("Content-Type", "application/json")
		}
		c.w.WriteHeader(status)
		c.wroteHeader = true
		c.failed = true
	case status >= 400:
		// Error after streaming started: surface it as an SSE error event.
		c.mode = "error-after-stream"
		c.failed = true
	case strings.Contains(strings.ToLower(c.header.Get("Content-Type")), "event-stream"):
		c.mode = "sse"
		c.startSSE()
	default:
		c.mode = "json"
	}
}

func (c *completionStreamWriter) startSSE() {
	if c.wroteHeader {
		return
	}
	for key, values := range c.header {
		if strings.EqualFold(key, "Content-Type") || strings.EqualFold(key, "Content-Length") {
			continue
		}
		c.w.Header()[key] = values
	}
	c.w.Header().Set("Content-Type", "text/event-stream")
	c.w.Header().Set("Cache-Control", "no-cache")
	c.w.Header().Set("X-Accel-Buffering", "no")
	c.w.WriteHeader(http.StatusOK)
	c.wroteHeader = true
}

func (c *completionStreamWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.WriteHeader(http.StatusOK)
	}
	switch c.mode {
	case "passthrough":
		return c.w.Write(p)
	case "json", "error-after-stream":
		c.jsonBuf.Write(p)
		return len(p), nil
	default: // sse
		c.partial = append(c.partial, p...)
		for {
			idx := bytes.IndexByte(c.partial, '\n')
			if idx < 0 {
				break
			}
			line := string(c.partial[:idx])
			c.partial = c.partial[idx+1:]
			c.handleSSELine(line)
		}
		return len(p), nil
	}
}

func (c *completionStreamWriter) Flush() {
	if flusher, ok := c.w.(http.Flusher); ok && c.wroteHeader {
		flusher.Flush()
	}
}

func (c *completionStreamWriter) handleSSELine(line string) {
	data, ok := sseData(line)
	if !ok || data == "" {
		return
	}
	if data == "[DONE]" {
		if !c.suppressDone {
			c.emitDone()
		}
		return
	}
	var chunk struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
		Choices []struct {
			Index int `json:"index"`
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			FinishReason *string `json:"finish_reason"`
		} `json:"choices"`
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal([]byte(data), &chunk) != nil {
		return
	}
	if c.id == "" && chunk.ID != "" {
		c.id = legacyID(chunk.ID)
	}
	if chunk.Created != 0 {
		c.created = chunk.Created
	}
	choices := make([]any, 0, len(chunk.Choices))
	for _, choice := range chunk.Choices {
		text := choice.Delta.Content
		if c.echo && !c.echoSent && choice.Index == 0 {
			text = c.prompts[c.promptIndex] + text
			c.echoSent = true
		}
		var finish any
		if choice.FinishReason != nil {
			finish = *choice.FinishReason
			if c.suffix != "" {
				text += c.suffix
			}
		}
		choices = append(choices, map[string]any{
			"text": text, "index": c.indexOffset + choice.Index, "logprobs": nil, "finish_reason": finish,
		})
	}
	if len(choices) == 0 && len(chunk.Usage) == 0 {
		return
	}
	c.emitChunk(choices, chunk.Usage)
}

func (c *completionStreamWriter) emitChunk(choices []any, usage json.RawMessage) {
	if c.id == "" {
		c.id = "cmpl-" + randomHex(12)
	}
	if c.created == 0 {
		c.created = time.Now().Unix()
	}
	payload := map[string]any{
		"id": c.id, "object": "text_completion", "created": c.created, "model": c.model, "choices": choices,
	}
	if len(usage) > 0 && string(usage) != "null" {
		payload["usage"] = usage
	}
	encoded, _ := json.Marshal(payload)
	_, _ = c.w.Write([]byte("data: " + string(encoded) + "\n\n"))
	c.Flush()
}

func (c *completionStreamWriter) emitDone() {
	_, _ = c.w.Write([]byte("data: [DONE]\n\n"))
	c.Flush()
}

func (c *completionStreamWriter) finish() {
	if len(c.partial) > 0 && c.mode == "sse" {
		c.handleSSELine(string(c.partial))
		c.partial = nil
	}
	if c.mode == "error-after-stream" {
		message := upstreamErrorMessage(c.jsonBuf.Bytes())
		encoded, _ := json.Marshal(map[string]any{"error": map[string]string{"message": message, "type": "server_error", "code": "upstream_error"}})
		_, _ = c.w.Write([]byte("data: " + string(encoded) + "\n\n"))
		c.emitDone()
		return
	}
	if c.mode == "json" {
		converted, err := chatToTextCompletion(c.jsonBuf.Bytes(), c.model, c.prompts[c.promptIndex], c.echo, c.suffix, c.indexOffset)
		if err != nil {
			if !c.wroteHeader {
				c.w.Header().Set("Content-Type", "application/json")
				c.w.WriteHeader(http.StatusBadGateway)
				_, _ = c.w.Write(c.jsonBuf.Bytes())
			}
			return
		}
		c.startSSE()
		if c.id == "" {
			c.id, c.created = converted.id, converted.created
		}
		usage, _ := json.Marshal(converted.usage)
		c.emitChunk(converted.choices, usage)
		if !c.suppressDone {
			c.emitDone()
		}
	}
}

func rawInt(raw json.RawMessage) int {
	var value int
	_ = json.Unmarshal(raw, &value)
	return value
}

func rawBool(raw json.RawMessage) bool {
	var value bool
	_ = json.Unmarshal(raw, &value)
	return value
}

func randomHex(bytesN int) string {
	raw := make([]byte, bytesN)
	if _, err := rand.Read(raw); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(raw)
}

// ---------------------------------------------------------------------------
// POST /v1/moderations
// ---------------------------------------------------------------------------

// gatewayModerations forwards to a provider that really implements a
// moderation endpoint: OpenAI (omni-moderation-*) or Mistral
// (mistral-moderation-*), or any explicitly named OpenAI-compatible provider
// via model "slug/model". With none configured it returns 501 with setup
// instructions instead of inventing scores.
func (s *Server) gatewayModerations(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	started := time.Now()
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_body")
		return
	}
	var req map[string]json.RawMessage
	if err := json.Unmarshal(raw, &req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	if len(req["input"]) == 0 || string(req["input"]) == "null" || string(req["input"]) == `""` {
		writeOpenAIError(w, http.StatusBadRequest, "The input field is required.", "invalid_request_error", "input_required")
		return
	}
	var model string
	_ = json.Unmarshal(req["model"], &model)
	model = strings.TrimSpace(model)

	slug, upstream, explicit := s.moderationTarget(model)
	if slug == "" {
		writeOpenAIError(w, http.StatusNotImplemented,
			"No moderation provider is configured. Enable the OpenAI provider and save an API key (model omni-moderation-latest), or enable Mistral (model mistral-moderation-latest), then retry. You can also name one explicitly, e.g. model \"openai/omni-moderation-latest\".",
			"invalid_request_error", "moderation_not_configured")
		return
	}
	if err := s.checkKeyModelProvider(keyID, slug+"/"+upstream, slug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	baseURL, apiKey, protocol, enabled, err := s.Store.ProviderSecret(slug)
	if errors.Is(err, store.ErrNotFound) {
		writeOpenAIError(w, http.StatusNotFound, "provider `"+slug+"` does not exist", "invalid_request_error", "provider_not_found")
		return
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	apiKey = providerCredential(slug, apiKey)
	if !enabled || apiKey == "" {
		status := http.StatusNotImplemented
		if explicit {
			status = http.StatusBadRequest
		}
		writeOpenAIError(w, status,
			"Moderation provider `"+slug+"` is not ready: enable it in the panel and save an API key, then retry POST /v1/moderations.",
			"invalid_request_error", "moderation_not_configured")
		return
	}
	if protocol != catalog.ProtocolOpenAIChat {
		writeOpenAIError(w, http.StatusBadRequest, "provider `"+slug+"` does not speak an OpenAI-compatible API, so it cannot serve /moderations", "invalid_request_error", "unsupported_protocol")
		return
	}
	// Allow-list re-check only: the full check above already reserved
	// the RPM slot and enforced budgets.
	if err := s.checkKeyAllowList(keyID, slug+"/"+upstream, slug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	req["model"], _ = json.Marshal(upstream)
	body, _ := json.Marshal(req)
	header := providerAuthHeader(slug, apiKey)
	endpoint := catalog.ChatURL(baseURL, "/moderations")
	resp, err := s.OpenAI.Send(r.Context(), http.MethodPost, endpoint, body, header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug + "/" + upstream, StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "upstream_error")
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug + "/" + upstream, StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: errorMessageFor(resp.StatusCode, payload)})
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(payload)
}

// moderationTarget resolves the requested model to (provider slug, upstream
// model, explicitly named). Empty slug means nothing usable is configured.
func (s *Server) moderationTarget(model string) (string, string, bool) {
	if slug, rest, found := strings.Cut(model, "/"); found && rest != "" {
		if _, known := catalog.BySlug(slug); known {
			return slug, rest, true
		}
	}
	if model != "" {
		// An active catalog model whose id names moderation (e.g. Mistral's).
		if items, err := s.Store.ListActiveModels(); err == nil {
			for _, item := range items {
				if (item.ID == model || item.UpstreamID == model) && strings.Contains(strings.ToLower(item.UpstreamID), "moderation") {
					return item.ProviderSlug, item.UpstreamID, true
				}
			}
		}
		switch {
		case strings.HasPrefix(model, "omni-moderation"), strings.HasPrefix(model, "text-moderation"):
			return "openai", model, true
		case strings.HasPrefix(model, "mistral-moderation"):
			return "mistral", model, true
		default:
			// Unknown moderation model name: only forward it if a known
			// moderation provider is actually configured, below.
			for _, candidate := range []string{"openai", "mistral"} {
				if s.providerReady(candidate) {
					return candidate, model, false
				}
			}
			return "", "", false
		}
	}
	for _, candidate := range []struct{ slug, model string }{
		{"openai", "omni-moderation-latest"},
		{"mistral", "mistral-moderation-latest"},
	} {
		if s.providerReady(candidate.slug) {
			return candidate.slug, candidate.model, false
		}
	}
	return "", "", false
}

func (s *Server) providerReady(slug string) bool {
	_, apiKey, _, enabled, err := s.Store.ProviderSecret(slug)
	return err == nil && enabled && providerCredential(slug, apiKey) != ""
}

// providerAuthHeader builds the credential headers a provider expects,
// mirroring proxyUpstreamPath.
func providerAuthHeader(slug, apiKey string) http.Header {
	header := http.Header{}
	wire := catalog.For(slug)
	switch wire.Auth {
	case "x-api-key":
		header.Set("x-api-key", apiKey)
	case "cookie":
		openai.ApplyCredential(header, apiKey, true)
	default:
		openai.ApplyCredential(header, apiKey, false)
	}
	for key, value := range wire.Headers {
		header.Set(key, value)
	}
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	return header
}

func errorMessageFor(status int, payload []byte) string {
	if status >= 400 {
		return upstreamErrorMessage(payload)
	}
	return ""
}

// ---------------------------------------------------------------------------
// POST /v1/search (web search via a configured search provider)
// ---------------------------------------------------------------------------

var searchPreference = []string{
	"tavily-search", "exa-search", "brave-search", "perplexity-search",
	"serper-search", "firecrawl", "linkup-search", "youcom-search",
	"searchapi-search", "anysearch-search", "searxng-search",
}

func (s *Server) gatewaySearch(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	started := time.Now()
	raw, err := readBody(r, 1<<20)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_body")
		return
	}
	var req struct {
		Query      string `json:"query"`
		Q          string `json:"q"`
		Input      string `json:"input"`
		Model      string `json:"model"`
		Provider   string `json:"provider"`
		MaxResults int    `json:"max_results"`
		Limit      int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body", "invalid_request_error", "invalid_body")
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		query = strings.TrimSpace(req.Q)
	}
	if query == "" {
		query = strings.TrimSpace(req.Input)
	}
	if query == "" {
		writeOpenAIError(w, http.StatusBadRequest, "The query field is required.", "invalid_request_error", "query_required")
		return
	}
	if err := s.Store.RejectIfKeyRateLimited(keyID); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	maxResults := req.MaxResults
	if maxResults == 0 {
		maxResults = req.Limit
	}
	if maxResults < 1 {
		maxResults = 5
	}
	if maxResults > 20 {
		maxResults = 20
	}

	slug, explicit := searchSlug(req.Provider, req.Model)
	if explicit {
		def, known := catalog.BySlug(slug)
		if !known || def.Protocol != catalog.ProtocolSearch {
			writeOpenAIError(w, http.StatusBadRequest, "`"+slug+"` is not a search provider. Use one of: "+strings.Join(searchPreference, ", ")+".", "invalid_request_error", "provider_not_search")
			return
		}
		if !s.providerReady(slug) && !def.KeyOptional {
			writeOpenAIError(w, http.StatusNotImplemented, "Search provider `"+slug+"` is not ready: enable it in the panel and save an API key, then retry POST /v1/search.", "invalid_request_error", "search_not_configured")
			return
		}
	} else {
		slug = s.firstReadySearchProvider()
		if slug == "" {
			writeOpenAIError(w, http.StatusNotImplemented,
				"No web-search provider is configured. Enable one in the panel and save its API key — e.g. tavily-search, exa-search, brave-search, or perplexity-search — then retry POST /v1/search, optionally naming it as {\"provider\":\"tavily-search\"}.",
				"invalid_request_error", "search_not_configured")
			return
		}
	}
	baseURL, apiKey, _, enabled, err := s.Store.ProviderSecret(slug)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	if !enabled {
		writeOpenAIError(w, http.StatusNotImplemented, "Search provider `"+slug+"` is disabled; enable it in the panel, then retry.", "invalid_request_error", "search_not_configured")
		return
	}
	// Rate limit was already enforced (and its RPM slot reserved)
	// above; here the model/provider allow-lists and budgets apply.
	if err := s.checkKeyAllowList(keyID, slug+"/search", slug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	if err := s.checkKeyBudgets(keyID); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	apiKey = providerCredential(slug, apiKey)
	call, note, supported := adapt.SearchCall(slug, baseURL, query, apiKey)
	if !supported {
		writeOpenAIError(w, http.StatusBadRequest, note, "invalid_request_error", "provider_setup")
		return
	}
	method := http.MethodPost
	if call.Body == nil {
		method = http.MethodGet
	}
	resp, err := s.OpenAI.Send(r.Context(), method, call.URL, call.Body, call.Header)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug + "/search", StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "upstream_error")
		return
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug + "/search", StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: errorMessageFor(resp.StatusCode, payload)})
	if resp.StatusCode >= 400 {
		if contentType := resp.Header.Get("Content-Type"); contentType != "" {
			w.Header().Set("Content-Type", contentType)
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(payload)
		return
	}
	results := parseSearchResults(payload, maxResults)
	out := map[string]any{
		"object": "search", "provider": slug, "query": query, "results": results,
	}
	if len(results) == 0 && json.Valid(payload) {
		// Honest fallback: upstream answered but in a shape we cannot
		// normalize; hand back its JSON rather than pretending no hits.
		out["raw"] = json.RawMessage(payload)
	}
	writeJSON(w, http.StatusOK, out)
}

// searchSlug resolves an explicit provider/model naming to a catalog slug.
func searchSlug(provider, model string) (string, bool) {
	name := strings.TrimSpace(provider)
	if name == "" {
		name = strings.TrimSpace(model)
		if slug, _, found := strings.Cut(name, "/"); found {
			name = slug
		}
		if name == "search" {
			name = ""
		}
	}
	if name == "" {
		return "", false
	}
	if _, known := catalog.BySlug(name); known {
		return name, true
	}
	if _, known := catalog.BySlug(name + "-search"); known {
		return name + "-search", true
	}
	return name, true
}

func (s *Server) firstReadySearchProvider() string {
	seen := map[string]bool{}
	for _, slug := range searchPreference {
		seen[slug] = true
		if def, known := catalog.BySlug(slug); known && (s.providerReady(slug) || (def.KeyOptional && s.providerEnabled(slug))) {
			return slug
		}
	}
	for _, def := range catalog.All() {
		if seen[def.Slug] || def.Protocol != catalog.ProtocolSearch {
			continue
		}
		if s.providerReady(def.Slug) || (def.KeyOptional && s.providerEnabled(def.Slug)) {
			return def.Slug
		}
	}
	return ""
}

func (s *Server) providerEnabled(slug string) bool {
	_, _, _, enabled, err := s.Store.ProviderSecret(slug)
	return err == nil && enabled
}

func parseSearchResults(payload []byte, maxResults int) []map[string]any {
	results := []map[string]any{}
	var doc any
	if json.Unmarshal(payload, &doc) != nil {
		return results
	}
	seen := map[string]bool{}
	var walk func(value any)
	walk = func(value any) {
		if len(results) >= maxResults {
			return
		}
		switch item := value.(type) {
		case map[string]any:
			title := firstStringField(item, "title", "name")
			link := firstStringField(item, "url", "link", "href")
			if title != "" && link != "" && !seen[link] {
				seen[link] = true
				snippet := firstStringField(item, "snippet", "description", "content", "text", "excerpt", "summary")
				if len(snippet) > 1000 {
					snippet = snippet[:1000]
				}
				results = append(results, map[string]any{"title": title, "url": link, "snippet": snippet})
			}
			for _, child := range item {
				walk(child)
			}
		case []any:
			for _, child := range item {
				walk(child)
			}
		}
	}
	walk(doc)
	return results
}

func firstStringField(item map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := item[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// GET /v1/models/{id...}
// ---------------------------------------------------------------------------

func (s *Server) gatewayModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeScope(w, r, "models"); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	for _, auto := range []string{"auto", "auto/cheap", "auto/fast", "auto/coding"} {
		if id == auto {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "wowrouter"})
			return
		}
	}
	if chains, err := s.Store.ListFallbacks(); err == nil {
		for _, chain := range chains {
			if chain.ModelID == id {
				writeJSON(w, http.StatusOK, map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "fallback"})
				return
			}
		}
	}
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	for _, item := range items {
		if item.ID == id {
			writeJSON(w, http.StatusOK, map[string]any{
				"id": item.ID, "object": "model", "created": 0, "owned_by": item.ProviderSlug,
				"kind": item.Kind, "context_window": item.ContextWindow,
				"max_output_tokens": item.MaxOutputTokens, "reasoning": item.Reasoning,
			})
			return
		}
	}
	writeOpenAIError(w, http.StatusNotFound, "The model `"+id+"` does not exist or is not active.", "invalid_request_error", "model_not_found")
}

// ---------------------------------------------------------------------------
// GET /v1/batches, POST /v1/batches/{id}/cancel
// ---------------------------------------------------------------------------

func (s *Server) listBatches(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "batches")
	if !ok {
		return
	}
	items, err := s.Store.ListBatches()
	if err == nil {
		owned := items[:0]
		for _, item := range items {
			if ownsResource(item.OwnerKeyID, keyID) {
				owned = append(owned, item)
			}
		}
		items = owned
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	if after := r.URL.Query().Get("after"); after != "" {
		idx := -1
		for i, item := range items {
			if item.ID == after {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeOpenAIError(w, http.StatusBadRequest, "after does not name a known batch", "invalid_request_error", "invalid_cursor")
			return
		}
		items = items[idx+1:]
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	data := make([]map[string]any, 0, len(items))
	for _, item := range items {
		data = append(data, batchObject(item))
	}
	out := map[string]any{"object": "list", "data": data, "has_more": hasMore}
	if len(data) > 0 {
		out["first_id"] = data[0]["id"]
		out["last_id"] = data[len(data)-1]["id"]
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) cancelBatch(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "batches")
	if !ok {
		return
	}
	item, err := s.Store.GetBatch(r.PathValue("id"))
	if err == nil && !ownsResource(item.OwnerKeyID, keyID) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeOpenAIError(w, http.StatusNotFound, "batch not found", "invalid_request_error", "not_found")
		return
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	switch item.Status {
	case "cancelled":
		writeJSON(w, http.StatusOK, batchObject(item))
	case "in_progress", "validating", "finalizing", "cancelling":
		if err := s.Store.FinishBatch(item.ID, "cancelled", item.OutputFileID, item.ErrorFileID, item.RequestCounts); err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
			return
		}
		updated, err := s.Store.GetBatch(item.ID)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
			return
		}
		writeJSON(w, http.StatusOK, batchObject(updated))
	default:
		// Batches run synchronously inside POST /v1/batches, so a finished
		// batch genuinely cannot be cancelled after the fact.
		writeOpenAIError(w, http.StatusConflict, "batch is already "+item.Status+" and cannot be cancelled; WowRouter batches run synchronously during creation", "invalid_request_error", "batch_not_cancellable")
	}
}

// ---------------------------------------------------------------------------
// Stored responses: GET/DELETE /v1/responses/{id},
// POST /v1/responses/{id}/cancel, GET /v1/responses/{id}/input_items
//
// Responses are kept in a bounded in-process map when POST /v1/responses
// succeeds (unless the request sets "store": false). They do not survive a
// restart; unknown ids get an honest 404 saying so.
// ---------------------------------------------------------------------------

const maxStoredResponses = 512

type storedResponse struct {
	body  map[string]any
	input []any
	// ownerKeyID is the creating router key; other keys get 404.
	ownerKeyID string
}

func (s *Server) rememberResponse(id string, entry storedResponse) {
	s.responsesMu.Lock()
	defer s.responsesMu.Unlock()
	if s.responses == nil {
		s.responses = map[string]storedResponse{}
	}
	if _, exists := s.responses[id]; !exists {
		s.responseOrder = append(s.responseOrder, id)
	}
	s.responses[id] = entry
	for len(s.responseOrder) > maxStoredResponses {
		delete(s.responses, s.responseOrder[0])
		s.responseOrder = s.responseOrder[1:]
	}
}

func (s *Server) lookupResponse(id string) (storedResponse, bool) {
	s.responsesMu.Lock()
	defer s.responsesMu.Unlock()
	entry, ok := s.responses[id]
	if !ok {
		return storedResponse{}, false
	}
	// Deep-copy: callers marshal the body outside the lock while
	// cancelResponse mutates the stored map under it — sharing the
	// map was a concurrent map read/write race. ownerKeyID must ride
	// along or the ownership check would see a legacy shared row.
	return storedResponse{body: cloneJSONMap(entry.body), input: cloneJSONValue(entry.input).([]any), ownerKeyID: entry.ownerKeyID}, true
}

func cloneJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	return cloneJSONValue(in).(map[string]any)
}

func cloneJSONValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = cloneJSONValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneJSONValue(item)
		}
		return out
	default:
		return value
	}
}

func responseNotFound(w http.ResponseWriter, id string) {
	writeOpenAIError(w, http.StatusNotFound,
		"Response `"+id+"` was not found. WowRouter keeps responses in memory only for this process (and only when the create request did not set \"store\": false), so it may never have existed here or was lost on restart/eviction.",
		"invalid_request_error", "response_not_found")
}

func (s *Server) getResponse(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	entry, ok := s.lookupResponse(r.PathValue("id"))
	if !ok || !ownsResource(entry.ownerKeyID, keyID) {
		responseNotFound(w, r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, entry.body)
}

func (s *Server) deleteResponse(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	id := r.PathValue("id")
	s.responsesMu.Lock()
	entry, ok := s.responses[id]
	if ok && !ownsResource(entry.ownerKeyID, keyID) {
		ok = false
	}
	if ok {
		delete(s.responses, id)
		for i, existing := range s.responseOrder {
			if existing == id {
				s.responseOrder = append(s.responseOrder[:i], s.responseOrder[i+1:]...)
				break
			}
		}
	}
	s.responsesMu.Unlock()
	if !ok {
		responseNotFound(w, id)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "object": "response", "deleted": true})
}

func (s *Server) cancelResponse(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	id := r.PathValue("id")
	s.responsesMu.Lock()
	entry, ok := s.responses[id]
	if ok && !ownsResource(entry.ownerKeyID, keyID) {
		ok = false
	}
	status := ""
	if ok {
		status, _ = entry.body["status"].(string)
		if status != "completed" && status != "cancelled" && status != "failed" {
			entry.body["status"] = "cancelled"
			status = "cancelled"
			s.responses[id] = entry
		}
		// Copy under the lock; the stored map may be mutated by a
		// concurrent cancel while we marshal outside it.
		entry = storedResponse{body: cloneJSONMap(entry.body), input: entry.input, ownerKeyID: entry.ownerKeyID}
	}
	s.responsesMu.Unlock()
	if !ok {
		responseNotFound(w, id)
		return
	}
	if status == "completed" || status == "failed" {
		writeOpenAIError(w, http.StatusConflict, "Response `"+id+"` is already "+status+" and cannot be cancelled; WowRouter responses run synchronously, there is no background execution to stop.", "invalid_request_error", "response_not_cancellable")
		return
	}
	writeJSON(w, http.StatusOK, entry.body)
}

func (s *Server) responseInputItems(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	entry, ok := s.lookupResponse(r.PathValue("id"))
	if !ok || !ownsResource(entry.ownerKeyID, keyID) {
		responseNotFound(w, r.PathValue("id"))
		return
	}
	items := entry.input
	if items == nil {
		items = []any{}
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	out := map[string]any{"object": "list", "data": items, "has_more": hasMore}
	if len(items) > 0 {
		if first, ok := items[0].(map[string]any); ok {
			out["first_id"] = first["id"]
		}
		if last, ok := items[len(items)-1].(map[string]any); ok {
			out["last_id"] = last["id"]
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// gatewayResponsesStored wraps gatewayTranslated for the Responses API: it
// assigns a unique response id (the translator emits a constant placeholder),
// rewrites it into the reply as it streams, and remembers successful
// responses in memory so the sub-paths above can serve them.
func (s *Server) gatewayResponsesStored(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_body")
		return
	}
	var meta struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
		Store *bool           `json:"store"`
	}
	_ = json.Unmarshal(raw, &meta)
	clone := r.Clone(r.Context())
	clone.Body = io.NopCloser(bytes.NewReader(raw))
	clone.ContentLength = int64(len(raw))

	id := "resp_" + randomHex(16)
	writer := &idRewriteWriter{w: w, from: "resp_wowrouter", to: id}
	s.gatewayTranslated(writer, clone, "responses")
	writer.finish()
	if writer.status < 200 || writer.status >= 300 {
		return
	}
	if meta.Store != nil && !*meta.Store {
		return
	}
	body := storedResponseBody(writer.captured.Bytes(), writer.contentType, id, meta.Model)
	if body == nil {
		return
	}
	ownerKeyID, _ := s.Store.AuthenticateRouterKey(bearerToken(r))
	s.rememberResponse(id, storedResponse{body: body, input: responseInputList(meta.Input), ownerKeyID: ownerKeyID})
}

func storedResponseBody(captured []byte, contentType, id, model string) map[string]any {
	if strings.Contains(strings.ToLower(contentType), "event-stream") {
		text := ""
		for _, line := range strings.Split(string(captured), "\n") {
			data, ok := sseData(line)
			if !ok {
				continue
			}
			var event struct {
				Type     string `json:"type"`
				Delta    string `json:"delta"`
				Response struct {
					Model  string `json:"model"`
					Output []struct {
						Content []struct {
							Text string `json:"text"`
						} `json:"content"`
					} `json:"output"`
				} `json:"response"`
			}
			if json.Unmarshal([]byte(data), &event) != nil {
				continue
			}
			if event.Type == "response.output_text.delta" {
				text += event.Delta
			}
			if event.Type == "response.completed" {
				if event.Response.Model != "" {
					model = event.Response.Model
				}
				for _, item := range event.Response.Output {
					for _, part := range item.Content {
						if part.Text != "" {
							text = part.Text
						}
					}
				}
			}
		}
		return responseObject(id, model, text)
	}
	var body map[string]any
	if json.Unmarshal(captured, &body) != nil {
		return nil
	}
	body["id"] = id
	if body["object"] == nil {
		body["object"] = "response"
	}
	if body["status"] == nil {
		body["status"] = "completed"
	}
	if body["model"] == nil && model != "" {
		body["model"] = model
	}
	if _, ok := body["created_at"]; !ok {
		body["created_at"] = time.Now().Unix()
	}
	return body
}

func responseObject(id, model, text string) map[string]any {
	return map[string]any{
		"id": id, "object": "response", "created_at": time.Now().Unix(),
		"status": "completed", "model": model, "output_text": text,
		"output": []any{map[string]any{
			"type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": text}},
		}},
	}
}

func responseInputList(raw json.RawMessage) []any {
	if len(raw) == 0 {
		return []any{}
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []any{map[string]any{
			"type": "message", "role": "user",
			"content": []any{map[string]any{"type": "input_text", "text": text}},
		}}
	}
	var items []any
	if json.Unmarshal(raw, &items) == nil {
		return items
	}
	return []any{}
}

// idRewriteWriter forwards a reply line by line, replacing the translator's
// placeholder response id with the unique one, and captures the result.
type idRewriteWriter struct {
	w           http.ResponseWriter
	from, to    string
	status      int
	contentType string
	partial     []byte
	captured    bytes.Buffer
}

func (w *idRewriteWriter) Header() http.Header { return w.w.Header() }

func (w *idRewriteWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.contentType = w.w.Header().Get("Content-Type")
	w.w.WriteHeader(status)
}

func (w *idRewriteWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.partial = append(w.partial, p...)
	for {
		idx := bytes.IndexByte(w.partial, '\n')
		if idx < 0 {
			break
		}
		line := w.partial[:idx+1]
		w.partial = w.partial[idx+1:]
		if err := w.emit(line); err != nil {
			return len(p), err // surface client disconnect to the relay
		}
	}
	if len(w.partial) > 20<<20 {
		// A line that never ends must not buffer without bound;
		// emit it as-is (the id rewrite simply may not apply).
		partial := w.partial
		w.partial = nil
		if err := w.emit(partial); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (w *idRewriteWriter) emit(line []byte) error {
	rewritten := bytes.ReplaceAll(line, []byte(w.from), []byte(w.to))
	if w.captured.Len() < 20<<20 {
		w.captured.Write(rewritten)
	}
	_, err := w.w.Write(rewritten)
	return err
}

func (w *idRewriteWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *idRewriteWriter) Unwrap() http.ResponseWriter { return w.w }

func (w *idRewriteWriter) finish() {
	if len(w.partial) > 0 {
		_ = w.emit(w.partial)
		w.partial = nil
	}
}

// ---------------------------------------------------------------------------
// ANY /v1/providers/{p}/{path...} (provider passthrough)
// ---------------------------------------------------------------------------

var hopByHopHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true,
	"Proxy-Authorization": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Host": true,
	"Content-Length": true,
}

// providerPassthrough forwards any method to the provider's stored base URL
// with the path suffix appended and the stored credential injected. The
// target host always comes from the stored base URL (catalog default unless
// the owner reconfigured it in the panel); the suffix can never change the
// host, escape the base path, or leak the gateway key.
func (s *Server) providerPassthrough(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.authorizeScope(w, r, "chat")
	if !ok {
		return
	}
	started := time.Now()
	slug := r.PathValue("p")
	def, known := catalog.BySlug(slug)
	if !known {
		writeOpenAIError(w, http.StatusNotFound, "provider `"+slug+"` does not exist", "invalid_request_error", "provider_not_found")
		return
	}
	baseURL, apiKey, _, enabled, err := s.Store.ProviderSecret(slug)
	if errors.Is(err, store.ErrNotFound) {
		writeOpenAIError(w, http.StatusNotFound, "provider `"+slug+"` does not exist", "invalid_request_error", "provider_not_found")
		return
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, err.Error(), "server_error", "internal_error")
		return
	}
	if !enabled {
		writeOpenAIError(w, http.StatusBadRequest, "provider `"+slug+"` is disabled; enable it in the panel before using passthrough", "invalid_request_error", "provider_disabled")
		return
	}
	apiKey = providerCredential(slug, apiKey)
	if err := s.checkKeyProviderOnly(keyID, slug, true); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	if apiKey == "" && !def.KeyOptional {
		writeOpenAIError(w, http.StatusBadRequest, "Save an API key for "+slug+" in the panel before using passthrough.", "invalid_request_error", "provider_not_configured")
		return
	}
	// Passthrough can reach any upstream path with the stored credential,
	// so the key's provider allow-list and limits apply in full; a key
	// with a model allow-list cannot use it (model is unknowable here).
	// checkKeyProviderOnly above already enforced the allow-lists and
	// reserved the RPM slot; budgets are the remaining half of
	// checkKeyProvider.
	if err := s.checkKeyProviderAllowList(keyID, slug); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	if err := s.checkKeyBudgets(keyID); err != nil {
		writeKeyPolicyError(w, err)
		return
	}
	target, err := passthroughTarget(baseURL, r.PathValue("path"), r.URL.RawQuery)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_path")
		return
	}
	upstream, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_path")
		return
	}
	upstream.ContentLength = r.ContentLength
	upstream.Header = passthroughRequestHeader(r, slug, apiKey)
	if provider, err := s.Store.GetProvider(slug); err == nil {
		for key, value := range provider.CustomHeaders {
			upstream.Header.Set(key, value)
		}
	}
	client := s.OpenAI.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(upstream)
	if err != nil {
		_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug, StatusCode: http.StatusBadGateway, LatencyMS: int(time.Since(started).Milliseconds()), ErrorMessage: err.Error()})
		writeOpenAIError(w, http.StatusBadGateway, err.Error(), "server_error", "upstream_error")
		return
	}
	defer resp.Body.Close()
	_ = s.addRouteLog(r, store.LogInput{Source: "gateway", RouterKeyID: keyID, ModelID: slug, StatusCode: resp.StatusCode, LatencyMS: int(time.Since(started).Milliseconds())})
	for key, values := range resp.Header {
		// Set-Cookie from an upstream must not land on the router
		// origin (panel session fixation/overwrite).
		if hopByHopHeaders[http.CanonicalHeaderKey(key)] || http.CanonicalHeaderKey(key) == "Set-Cookie" {
			continue
		}
		w.Header()[key] = append([]string(nil), values...)
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}

func passthroughTarget(baseURL, suffix, rawQuery string) (string, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return "", errors.New("provider base URL is not an http(s) URL, so passthrough cannot reach it")
	}
	suffix = strings.TrimSpace(suffix)
	if strings.Contains(suffix, "\\") || strings.Contains(suffix, "://") {
		return "", errors.New("passthrough path must be a plain path suffix")
	}
	for _, segment := range strings.Split(suffix, "/") {
		if segment == ".." {
			return "", errors.New("passthrough path must not contain .. segments")
		}
	}
	target := *base
	target.Fragment = ""
	target.RawPath = ""
	if suffix != "" {
		target.Path = path.Join("/", strings.Trim(base.Path, "/"), path.Clean("/"+suffix))
	} else if target.Path == "" {
		target.Path = "/"
	}
	if rawQuery != "" {
		if target.RawQuery != "" {
			target.RawQuery += "&" + rawQuery
		} else {
			target.RawQuery = rawQuery
		}
	}
	return target.String(), nil
}

func passthroughRequestHeader(r *http.Request, slug, apiKey string) http.Header {
	header := http.Header{}
	connectionTokens := map[string]bool{}
	for _, value := range r.Header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			connectionTokens[http.CanonicalHeaderKey(strings.TrimSpace(token))] = true
		}
	}
	for key, values := range r.Header {
		canonical := http.CanonicalHeaderKey(key)
		// Never forward the gateway credential or client cookies upstream.
		if hopByHopHeaders[canonical] || connectionTokens[canonical] ||
			canonical == "Authorization" || canonical == "Cookie" || canonical == "X-Api-Key" {
			continue
		}
		header[canonical] = append([]string(nil), values...)
	}
	wire := catalog.For(slug)
	switch wire.Auth {
	case "x-api-key":
		header.Set("x-api-key", apiKey)
	case "cookie":
		openai.ApplyCredential(header, apiKey, true)
	default:
		openai.ApplyCredential(header, apiKey, false)
	}
	for key, value := range wire.Headers {
		header.Set(key, value)
	}
	return header
}
