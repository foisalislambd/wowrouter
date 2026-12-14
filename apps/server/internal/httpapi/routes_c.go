package httpapi

// Slice C gateway dialects: Ollama-style (/api/chat, /api/generate,
// /api/tags, /api/version) and Gemini-native
// (/v1beta/models/{model}:generateContent and :streamGenerateContent).
// Both translate into the existing OpenAI chat path (proxyChat) through a
// capturing ResponseWriter, so routing, fallback chains, combos, budgets,
// cache, activity logging and every provider protocol keep working exactly
// as they do for POST /v1/chat/completions. The WebSocket gateway lives in
// routes_c_ws.go and shares the same capture machinery.
//
// Auth matches the /v1 gateway: a router API key is always required (the
// gateway has no no-key local mode). Ollama paths sit under /api/ next to
// the panel API, so allowPanel exempts them (see panel_auth.go): they are
// gateway routes, not panel routes, and must stay reachable from remote
// clients and while the panel is password-locked, like /v1.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"airoute/server/internal/store"
)

func (s *Server) routesC(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/chat", s.ollamaChat)
	mux.HandleFunc("POST /api/generate", s.ollamaGenerate)
	mux.HandleFunc("GET /api/tags", s.ollamaTags)
	mux.HandleFunc("GET /api/version", s.ollamaVersion)
	mux.HandleFunc("GET /v1beta/models", s.geminiListModels)
	mux.HandleFunc("GET /v1beta/models/{model...}", s.geminiGetModel)
	mux.HandleFunc("POST /v1beta/models/{model...}", s.geminiGenerate)
	mux.HandleFunc("GET /v1/ws", s.gatewayWS)
}

// ollamaGatewayPath reports whether path is an Ollama-dialect gateway
// route. These live under /api/ but are not panel API routes.
func ollamaGatewayPath(path string) bool {
	switch path {
	case "/api/chat", "/api/generate", "/api/tags", "/api/version":
		return true
	}
	return false
}

// authenticateGateway checks a router API key exactly like authorize does
// for /v1, plus the key's scope policy, but returns the failure instead
// of writing it so each dialect can render its own error shape. The
// code is the OpenAI-style error code (key_expired for an expired key,
// insufficient_scope for a scope denial); dialects without a code field
// surface the message, which names the same condition.
func (s *Server) authenticateGateway(token, scope string) (keyID string, status int, code, message string, ok bool) {
	if token == "" {
		return "", http.StatusUnauthorized, "invalid_api_key", "Missing API key. Create one in the WowRouter panel and send it as a Bearer token.", false
	}
	id, err := s.Store.AuthenticateRouterKey(token)
	if errors.Is(err, store.ErrKeyExpired) {
		return "", http.StatusUnauthorized, "key_expired", err.Error(), false
	}
	if errors.Is(err, store.ErrNotFound) {
		return "", http.StatusUnauthorized, "invalid_api_key", "Incorrect API key.", false
	}
	if err != nil {
		return "", http.StatusInternalServerError, "internal_error", err.Error(), false
	}
	if err := s.Store.CheckKeyScope(id, scope); err != nil {
		switch {
		case errors.Is(err, store.ErrKeyExpired):
			return "", http.StatusUnauthorized, "key_expired", err.Error(), false
		case errors.Is(err, store.ErrKeyScope):
			return "", http.StatusForbidden, "insufficient_scope", err.Error(), false
		default:
			return "", http.StatusInternalServerError, "internal_error", err.Error(), false
		}
	}
	return id, http.StatusOK, "", "", true
}

// gatewayToken pulls the router key from the places gateway clients put
// it: Authorization: Bearer first, then the dialect header/query names the
// caller opts into (x-api-key, x-goog-api-key, ?key=, ?api_key=).
func gatewayToken(r *http.Request, headers []string, query []string) string {
	if token := bearerToken(r); token != "" {
		return token
	}
	for _, name := range headers {
		if token := strings.TrimSpace(r.Header.Get(name)); token != "" {
			return token
		}
	}
	for _, name := range query {
		if token := strings.TrimSpace(r.URL.Query().Get(name)); token != "" {
			return token
		}
	}
	return ""
}

// --- shared chat capture -------------------------------------------------

type chatToolCall struct {
	ID        string
	Name      string
	Arguments string // JSON text, OpenAI style
}

type chatResult struct {
	Text       string
	ToolCalls  []chatToolCall
	Prompt     int
	Completion int
	Finish     string
	Model      string // model id the upstream response named, if any
	Status     int
	ErrMsg     string
}

// streamCapture is a ResponseWriter that intercepts proxyChat's OpenAI
// output. SSE chunks are parsed incrementally and each text delta is
// handed to onDelta as it arrives; a plain JSON completion is buffered
// and parsed at the end. Errors keep their HTTP status and message.
type streamCapture struct {
	header   http.Header
	code     int
	buf      bytes.Buffer // non-SSE body (JSON completion or error)
	line     []byte       // partial SSE line
	sawSSE   bool
	onDelta  func(string)
	onHeader func(http.Header)
	result   chatResult
	tools    map[int]*chatToolCall
	overflow bool
}

// maxStreamCapture bounds buffered text/body in streamCapture.
const maxStreamCapture = 32 << 20

func newStreamCapture(onDelta func(string), onHeader func(http.Header)) *streamCapture {
	return &streamCapture{
		header:   http.Header{},
		onDelta:  onDelta,
		onHeader: onHeader,
		tools:    map[int]*chatToolCall{},
	}
}

func (c *streamCapture) Header() http.Header { return c.header }

func (c *streamCapture) WriteHeader(status int) {
	if c.code != 0 {
		return
	}
	c.code = status
	if strings.Contains(strings.ToLower(c.header.Get("Content-Type")), "event-stream") {
		c.sawSSE = true
	}
	if c.onHeader != nil {
		c.onHeader(c.header)
	}
}

func (c *streamCapture) Flush() {}

func (c *streamCapture) Write(p []byte) (int, error) {
	if c.code == 0 {
		c.WriteHeader(http.StatusOK)
	}
	if c.overflow {
		return len(p), nil
	}
	if c.buf.Len()+len(c.line)+len(c.result.Text)+len(p) > maxStreamCapture {
		c.overflow = true
		return len(p), nil
	}
	if c.code >= 400 || !c.sawSSE {
		// Error bodies and JSON completions are buffered whole. A 2xx
		// body that turns out to be SSE without the header is detected
		// from its first bytes below.
		if c.code < 400 && c.buf.Len() == 0 && bytes.HasPrefix(bytes.TrimSpace(p), []byte("data:")) {
			c.sawSSE = true
		} else {
			return c.buf.Write(p)
		}
	}
	c.line = append(c.line, p...)
	for {
		i := bytes.IndexByte(c.line, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(c.line[:i]), "\r")
		c.line = c.line[i+1:]
		c.sseLine(line)
	}
	return len(p), nil
}

func (c *streamCapture) sseLine(line string) {
	if !strings.HasPrefix(line, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == "[DONE]" {
		return
	}
	var chunk struct {
		Model   string `json:"model"`
		Choices []struct {
			Delta struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(payload), &chunk) != nil {
		return
	}
	if chunk.Model != "" {
		c.result.Model = chunk.Model
	}
	if chunk.Usage != nil {
		c.result.Prompt = chunk.Usage.PromptTokens
		c.result.Completion = chunk.Usage.CompletionTokens
	}
	if len(chunk.Choices) == 0 {
		return
	}
	choice := chunk.Choices[0]
	if choice.FinishReason != "" {
		c.result.Finish = choice.FinishReason
	}
	for _, tc := range choice.Delta.ToolCalls {
		slot := c.tools[tc.Index]
		if slot == nil {
			slot = &chatToolCall{}
			c.tools[tc.Index] = slot
		}
		if tc.ID != "" {
			slot.ID = tc.ID
		}
		if tc.Function.Name != "" {
			slot.Name = tc.Function.Name
		}
		slot.Arguments += tc.Function.Arguments
	}
	if text := contentText(choice.Delta.Content); text != "" {
		c.result.Text += text
		if c.onDelta != nil {
			c.onDelta(text)
		}
	}
}

// finish parses whatever was buffered and returns the final result.
func (c *streamCapture) finish() chatResult {
	if c.code == 0 {
		c.code = http.StatusOK
	}
	// Flush a trailing SSE line that never got its newline.
	if c.sawSSE && len(bytes.TrimSpace(c.line)) > 0 {
		c.sseLine(strings.TrimRight(string(c.line), "\r"))
		c.line = nil
	}
	c.result.Status = c.code
	if c.overflow && c.code < 400 {
		c.result.Status = http.StatusBadGateway
		c.result.ErrMsg = "upstream response too large to buffer"
		return c.result
	}
	if c.code >= 400 {
		c.result.ErrMsg = upstreamErrorMessage(c.buf.Bytes())
		if c.result.ErrMsg == "" {
			c.result.ErrMsg = http.StatusText(c.code)
		}
		return c.result
	}
	if !c.sawSSE && c.buf.Len() > 0 {
		var completion struct {
			Model   string `json:"model"`
			Choices []struct {
				Message struct {
					Content   json.RawMessage `json:"content"`
					ToolCalls []struct {
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(c.buf.Bytes(), &completion) == nil {
			if completion.Model != "" {
				c.result.Model = completion.Model
			}
			c.result.Prompt = completion.Usage.PromptTokens
			c.result.Completion = completion.Usage.CompletionTokens
			if len(completion.Choices) > 0 {
				choice := completion.Choices[0]
				c.result.Text = contentText(choice.Message.Content)
				c.result.Finish = choice.FinishReason
				for _, tc := range choice.Message.ToolCalls {
					c.result.ToolCalls = append(c.result.ToolCalls, chatToolCall{
						ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
					})
				}
			}
		}
	}
	if len(c.tools) > 0 && len(c.result.ToolCalls) == 0 {
		indexes := make([]int, 0, len(c.tools))
		for i := range c.tools {
			indexes = append(indexes, i)
		}
		sort.Ints(indexes)
		for _, i := range indexes {
			c.result.ToolCalls = append(c.result.ToolCalls, *c.tools[i])
		}
	}
	if c.result.Finish == "" {
		if len(c.result.ToolCalls) > 0 {
			c.result.Finish = "tool_calls"
		} else {
			c.result.Finish = "stop"
		}
	}
	return c.result
}

// runChat sends a translated OpenAI chat body through proxyChat and
// captures the result. onDelta (may be nil) receives streamed text deltas
// as they arrive; when the upstream answers with buffered JSON instead,
// no deltas fire and the caller emits result.Text as one chunk. w, when
// non-nil, receives the X-WowRouter-* decision headers.
func (s *Server) runChat(ctx context.Context, r *http.Request, w http.ResponseWriter, keyID string, chatBody []byte, onDelta func(string)) chatResult {
	req := r.Clone(ctx)
	req.Method = http.MethodPost
	if req.URL != nil {
		urlCopy := *req.URL
		urlCopy.Path = "/v1/chat/completions"
		urlCopy.RawQuery = ""
		req.URL = &urlCopy
	}
	req.Body = io.NopCloser(bytes.NewReader(chatBody))
	req.ContentLength = int64(len(chatBody))
	var onHeader func(http.Header)
	if w != nil {
		onHeader = func(header http.Header) {
			for name, values := range header {
				if strings.HasPrefix(name, "X-Wowrouter-") {
					w.Header()[name] = append([]string(nil), values...)
				}
			}
		}
	}
	capture := newStreamCapture(onDelta, onHeader)
	s.proxyChat(capture, req, "gateway", keyID)
	return capture.finish()
}

// lazyStream delays the response headers until the first chunk, so an
// upstream failure before any output can still become a proper HTTP
// error in the caller's dialect.
type lazyStream struct {
	w           http.ResponseWriter
	contentType string
	started     bool
	emitted     int // bytes of assistant text already sent as deltas
}

func (l *lazyStream) ensure() {
	if l.started {
		return
	}
	l.started = true
	l.w.Header().Set("Content-Type", l.contentType)
	l.w.Header().Set("Cache-Control", "no-cache")
	l.w.Header().Set("X-Accel-Buffering", "no")
	l.w.WriteHeader(http.StatusOK)
}

func (l *lazyStream) write(p []byte) {
	l.ensure()
	_, _ = l.w.Write(p)
	if flusher, ok := l.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// remainder returns the part of the final text that was not already sent
// as deltas (the buffered-JSON upstream case).
func (l *lazyStream) remainder(full string) string {
	if l.emitted >= len(full) {
		return ""
	}
	return full[l.emitted:]
}

func marshalLine(value any) []byte {
	raw, _ := json.Marshal(value)
	return append(raw, '\n')
}

// --- Ollama dialect ------------------------------------------------------

func writeOllamaError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *Server) ollamaAuth(w http.ResponseWriter, r *http.Request, scope string) (string, bool) {
	keyID, status, _, message, ok := s.authenticateGateway(gatewayToken(r, []string{"x-api-key"}, nil), scope)
	if !ok {
		writeOllamaError(w, status, message)
		return "", false
	}
	return keyID, true
}

func (s *Server) ollamaVersion(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ollamaAuth(w, r, "models"); !ok {
		return
	}
	// Honest non-Ollama version string: this is a router speaking the
	// Ollama dialect, not a local Ollama install.
	writeJSON(w, http.StatusOK, map[string]string{"version": "0.0.0-wowrouter"})
}

func (s *Server) ollamaTags(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ollamaAuth(w, r, "models"); !ok {
		return
	}
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeOllamaError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type details struct {
		ParentModel       string   `json:"parent_model"`
		Format            string   `json:"format"`
		Family            string   `json:"family"`
		Families          []string `json:"families"`
		ParameterSize     string   `json:"parameter_size"`
		QuantizationLevel string   `json:"quantization_level"`
	}
	type tag struct {
		Name       string  `json:"name"`
		Model      string  `json:"model"`
		ModifiedAt string  `json:"modified_at"`
		Size       int64   `json:"size"`
		Digest     string  `json:"digest"`
		Details    details `json:"details"`
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	models := []tag{}
	add := func(name, family string) {
		models = append(models, tag{
			Name: name, Model: name, ModifiedAt: now,
			// size/digest describe a local model file; routed models
			// have none, so they stay zero/empty rather than invented.
			Details: details{Family: family, Families: []string{family}},
		})
	}
	for _, id := range []string{"auto", "auto/cheap", "auto/fast", "auto/coding"} {
		add(id, "wowrouter")
	}
	if chains, err := s.Store.ListFallbacks(); err == nil {
		for _, chain := range chains {
			if len(chain.Models) >= 2 {
				add(chain.ModelID, "fallback")
			}
		}
	}
	for _, item := range items {
		add(item.ID, item.ProviderSlug)
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

// ollamaOptions maps the Ollama options object onto OpenAI fields.
// Options with no OpenAI equivalent (num_ctx, repeat_penalty, mirostat,
// ...) are dropped rather than forwarded as unknown fields.
func ollamaOptions(chat map[string]any, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var options map[string]json.RawMessage
	if json.Unmarshal(raw, &options) != nil {
		return
	}
	copyNum := func(from, to string) {
		if value, ok := options[from]; ok {
			chat[to] = value
		}
	}
	copyNum("temperature", "temperature")
	copyNum("top_p", "top_p")
	copyNum("top_k", "top_k")
	copyNum("seed", "seed")
	copyNum("presence_penalty", "presence_penalty")
	copyNum("frequency_penalty", "frequency_penalty")
	if value, ok := options["num_predict"]; ok {
		var n int
		if json.Unmarshal(value, &n) == nil && n > 0 {
			chat["max_tokens"] = n
		}
	}
	if value, ok := options["stop"]; ok {
		chat["stop"] = value
	}
}

// ollamaFormat maps Ollama's format field ("json" or a JSON schema
// object) onto OpenAI response_format.
func ollamaFormat(chat map[string]any, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var name string
	if json.Unmarshal(raw, &name) == nil {
		if name == "json" {
			chat["response_format"] = map[string]any{"type": "json_object"}
		}
		return
	}
	chat["response_format"] = map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name":   "response",
			"schema": raw,
		},
	}
}

// ollamaMessageToOpenAI converts one Ollama chat message. Images are
// base64 blobs with no mime type in the Ollama API; they are forwarded
// as PNG data URLs, which vision upstreams accept by sniffing in
// practice. Tool results keep their tool_name as the OpenAI name field.
func ollamaMessageToOpenAI(raw json.RawMessage) (map[string]any, error) {
	var msg struct {
		Role      string          `json:"role"`
		Content   string          `json:"content"`
		Images    []string        `json:"images"`
		ToolName  string          `json:"tool_name"`
		ToolCalls json.RawMessage `json:"tool_calls"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	role := strings.TrimSpace(msg.Role)
	if role == "" {
		role = "user"
	}
	out := map[string]any{"role": role}
	if len(msg.Images) > 0 {
		parts := []any{}
		if msg.Content != "" {
			parts = append(parts, map[string]any{"type": "text", "text": msg.Content})
		}
		for _, image := range msg.Images {
			url := image
			if !strings.HasPrefix(url, "data:") && !strings.HasPrefix(url, "http") {
				url = "data:image/png;base64," + image
			}
			parts = append(parts, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": url},
			})
		}
		out["content"] = parts
	} else {
		out["content"] = msg.Content
	}
	if msg.ToolName != "" {
		out["name"] = msg.ToolName
	}
	if len(msg.ToolCalls) > 0 {
		// Ollama tool calls carry arguments as an object; OpenAI wants
		// a JSON string. Convert each, pass anything else through.
		var calls []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"function"`
		}
		if json.Unmarshal(msg.ToolCalls, &calls) == nil && len(calls) > 0 {
			converted := []any{}
			for _, call := range calls {
				args := string(call.Function.Arguments)
				if args == "" {
					args = "{}"
				} else if len(args) > 0 && args[0] == '"' {
					var unquoted string
					if json.Unmarshal(call.Function.Arguments, &unquoted) == nil {
						args = unquoted
					}
				}
				entry := map[string]any{
					"type": "function",
					"function": map[string]any{
						"name":      call.Function.Name,
						"arguments": args,
					},
				}
				if call.ID != "" {
					entry["id"] = call.ID
				}
				converted = append(converted, entry)
			}
			out["tool_calls"] = converted
		} else {
			out["tool_calls"] = msg.ToolCalls
		}
	}
	return out, nil
}

func ollamaToolCalls(calls []chatToolCall) []any {
	out := []any{}
	for _, call := range calls {
		var args any = map[string]any{}
		if call.Arguments != "" {
			var parsed any
			if json.Unmarshal([]byte(call.Arguments), &parsed) == nil {
				args = parsed
			} else {
				args = call.Arguments
			}
		}
		entry := map[string]any{
			"function": map[string]any{"name": call.Name, "arguments": args},
		}
		if call.ID != "" {
			entry["id"] = call.ID
		}
		out = append(out, entry)
	}
	return out
}

// ollamaRespond runs the translated chat and renders Ollama shapes.
// generate selects the /api/generate "response" field over the
// /api/chat "message" field.
func (s *Server) ollamaRespond(w http.ResponseWriter, r *http.Request, keyID, model string, chat map[string]any, stream, generate bool) {
	chat["model"] = model
	chat["stream"] = stream
	body, err := json.Marshal(chat)
	if err != nil {
		writeOllamaError(w, http.StatusBadRequest, err.Error())
		return
	}
	started := time.Now()
	chunk := func(text string, done bool, result *chatResult) map[string]any {
		out := map[string]any{
			"model":      model,
			"created_at": time.Now().UTC().Format(time.RFC3339Nano),
			"done":       done,
		}
		if generate {
			out["response"] = text
		} else {
			message := map[string]any{"role": "assistant", "content": text}
			if done && result != nil && len(result.ToolCalls) > 0 {
				message["tool_calls"] = ollamaToolCalls(result.ToolCalls)
			}
			out["message"] = message
		}
		if done && result != nil {
			out["done_reason"] = ollamaDoneReason(result.Finish)
			out["total_duration"] = time.Since(started).Nanoseconds()
			out["prompt_eval_count"] = result.Prompt
			out["eval_count"] = result.Completion
		}
		return out
	}
	if !stream {
		result := s.runChat(r.Context(), r, w, keyID, body, nil)
		if result.Status >= 400 {
			writeOllamaError(w, result.Status, result.ErrMsg)
			return
		}
		writeJSON(w, http.StatusOK, chunk(result.Text, true, &result))
		return
	}
	lazy := &lazyStream{w: w, contentType: "application/x-ndjson"}
	result := s.runChat(r.Context(), r, w, keyID, body, func(delta string) {
		lazy.emitted += len(delta)
		lazy.write(marshalLine(chunk(delta, false, nil)))
	})
	if result.Status >= 400 {
		if !lazy.started {
			writeOllamaError(w, result.Status, result.ErrMsg)
			return
		}
		lazy.write(marshalLine(map[string]string{"error": result.ErrMsg}))
		return
	}
	if rest := lazy.remainder(result.Text); rest != "" {
		lazy.write(marshalLine(chunk(rest, false, nil)))
	}
	lazy.write(marshalLine(chunk("", true, &result)))
}

func ollamaDoneReason(finish string) string {
	switch finish {
	case "length":
		return "length"
	case "", "stop", "tool_calls":
		return "stop"
	default:
		return finish
	}
}

func (s *Server) ollamaChat(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.ollamaAuth(w, r, "chat")
	if !ok {
		return
	}
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeOllamaError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Model    string            `json:"model"`
		Messages []json.RawMessage `json:"messages"`
		Stream   *bool             `json:"stream"`
		Tools    json.RawMessage   `json:"tools"`
		Format   json.RawMessage   `json:"format"`
		Options  json.RawMessage   `json:"options"`
	}
	if json.Unmarshal(raw, &req) != nil || strings.TrimSpace(req.Model) == "" {
		writeOllamaError(w, http.StatusBadRequest, "model is required")
		return
	}
	if len(req.Messages) == 0 {
		writeOllamaError(w, http.StatusBadRequest, "messages is required")
		return
	}
	messages := []any{}
	for _, rawMsg := range req.Messages {
		msg, err := ollamaMessageToOpenAI(rawMsg)
		if err != nil {
			writeOllamaError(w, http.StatusBadRequest, "invalid message: "+err.Error())
			return
		}
		messages = append(messages, msg)
	}
	chat := map[string]any{"messages": messages}
	if len(req.Tools) > 0 {
		chat["tools"] = req.Tools
	}
	ollamaOptions(chat, req.Options)
	ollamaFormat(chat, req.Format)
	stream := true // Ollama streams unless stream:false is sent.
	if req.Stream != nil {
		stream = *req.Stream
	}
	s.ollamaRespond(w, r, keyID, strings.TrimSpace(req.Model), chat, stream, false)
}

func (s *Server) ollamaGenerate(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.ollamaAuth(w, r, "chat")
	if !ok {
		return
	}
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeOllamaError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Model   string          `json:"model"`
		Prompt  string          `json:"prompt"`
		System  string          `json:"system"`
		Suffix  string          `json:"suffix"`
		Images  []string        `json:"images"`
		Stream  *bool           `json:"stream"`
		Format  json.RawMessage `json:"format"`
		Options json.RawMessage `json:"options"`
		Raw     bool            `json:"raw"`
	}
	if json.Unmarshal(raw, &req) != nil || strings.TrimSpace(req.Model) == "" {
		writeOllamaError(w, http.StatusBadRequest, "model is required")
		return
	}
	// raw:true asks for no chat template; a chat router cannot honour
	// that, so it is served as a normal prompt instead of pretending.
	prompt := req.Prompt + req.Suffix
	messages := []any{}
	if strings.TrimSpace(req.System) != "" {
		messages = append(messages, map[string]any{"role": "system", "content": req.System})
	}
	user := map[string]any{"role": "user", "content": prompt}
	if len(req.Images) > 0 {
		parts := []any{map[string]any{"type": "text", "text": prompt}}
		for _, image := range req.Images {
			url := image
			if !strings.HasPrefix(url, "data:") && !strings.HasPrefix(url, "http") {
				url = "data:image/png;base64," + image
			}
			parts = append(parts, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": url},
			})
		}
		user["content"] = parts
	}
	messages = append(messages, user)
	chat := map[string]any{"messages": messages}
	ollamaOptions(chat, req.Options)
	ollamaFormat(chat, req.Format)
	stream := true
	if req.Stream != nil {
		stream = *req.Stream
	}
	s.ollamaRespond(w, r, keyID, strings.TrimSpace(req.Model), chat, stream, true)
}

// --- Gemini dialect ------------------------------------------------------

func writeGeminiError(w http.ResponseWriter, status int, message string) {
	code := "INTERNAL"
	switch status {
	case http.StatusBadRequest:
		code = "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		code = "UNAUTHENTICATED"
	case http.StatusForbidden:
		code = "PERMISSION_DENIED"
	case http.StatusNotFound:
		code = "NOT_FOUND"
	case http.StatusTooManyRequests:
		code = "RESOURCE_EXHAUSTED"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		code = "UNAVAILABLE"
	}
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": status, "message": message, "status": code},
	})
}

func (s *Server) geminiAuth(w http.ResponseWriter, r *http.Request, scope string) (string, bool) {
	keyID, status, _, message, ok := s.authenticateGateway(
		gatewayToken(r, []string{"x-goog-api-key", "x-api-key"}, []string{"key", "api_key"}), scope)
	if !ok {
		writeGeminiError(w, status, message)
		return "", false
	}
	return keyID, true
}

func geminiModelInfo(item store.Model) map[string]any {
	info := map[string]any{
		"name":                       "models/" + item.ID,
		"displayName":                item.DisplayName,
		"description":                item.Description,
		"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent"},
	}
	if info["displayName"] == "" {
		info["displayName"] = item.ID
	}
	if item.ContextWindow > 0 {
		info["inputTokenLimit"] = item.ContextWindow
	}
	if item.MaxOutputTokens > 0 {
		info["outputTokenLimit"] = item.MaxOutputTokens
	}
	return info
}

func (s *Server) geminiListModels(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.geminiAuth(w, r, "models"); !ok {
		return
	}
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeGeminiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	models := []any{}
	for _, item := range items {
		models = append(models, geminiModelInfo(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) geminiGetModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.geminiAuth(w, r, "models"); !ok {
		return
	}
	model := strings.TrimPrefix(strings.TrimSpace(r.PathValue("model")), "models/")
	items, err := s.Store.ListActiveModels()
	if err != nil {
		writeGeminiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, item := range items {
		if item.ID == model || item.UpstreamID == model {
			writeJSON(w, http.StatusOK, geminiModelInfo(item))
			return
		}
	}
	writeGeminiError(w, http.StatusNotFound, "model `"+model+"` is not active on this router")
}

// geminiPartsToContent converts Gemini parts into OpenAI content plus
// any function calls found. functionResponse parts are handled by the
// caller because they become their own tool messages.
func geminiPartsToContent(parts []json.RawMessage) (content any, calls []any) {
	texts := []string{}
	rich := []any{}
	hasRich := false
	for _, rawPart := range parts {
		var part struct {
			Text       *string `json:"text"`
			InlineData *struct {
				MimeType string `json:"mimeType"`
				Data     string `json:"data"`
			} `json:"inlineData"`
			FileData *struct {
				MimeType string `json:"mimeType"`
				FileURI  string `json:"fileUri"`
			} `json:"fileData"`
			FunctionCall *struct {
				ID   string          `json:"id"`
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			} `json:"functionCall"`
		}
		if json.Unmarshal(rawPart, &part) != nil {
			continue
		}
		switch {
		case part.Text != nil:
			texts = append(texts, *part.Text)
			rich = append(rich, map[string]any{"type": "text", "text": *part.Text})
		case part.InlineData != nil:
			hasRich = true
			mime := part.InlineData.MimeType
			if mime == "" {
				mime = "image/png"
			}
			rich = append(rich, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": "data:" + mime + ";base64," + part.InlineData.Data},
			})
		case part.FileData != nil:
			hasRich = true
			rich = append(rich, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": part.FileData.FileURI},
			})
		case part.FunctionCall != nil:
			args := string(part.FunctionCall.Args)
			if args == "" {
				args = "{}"
			}
			call := map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":      part.FunctionCall.Name,
					"arguments": args,
				},
			}
			if part.FunctionCall.ID != "" {
				call["id"] = part.FunctionCall.ID
			}
			calls = append(calls, call)
		}
	}
	if hasRich {
		return rich, calls
	}
	return strings.Join(texts, ""), calls
}

func geminiToChat(raw []byte) (map[string]any, error) {
	var req struct {
		Contents []struct {
			Role  string            `json:"role"`
			Parts []json.RawMessage `json:"parts"`
		} `json:"contents"`
		SystemInstruction *struct {
			Parts []json.RawMessage `json:"parts"`
		} `json:"systemInstruction"`
		GenerationConfig json.RawMessage   `json:"generationConfig"`
		Tools            []json.RawMessage `json:"tools"`
		ToolConfig       json.RawMessage   `json:"toolConfig"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid JSON body")
	}
	if len(req.Contents) == 0 {
		return nil, errors.New("contents is required")
	}
	messages := []any{}
	if req.SystemInstruction != nil {
		content, _ := geminiPartsToContent(req.SystemInstruction.Parts)
		messages = append(messages, map[string]any{"role": "system", "content": content})
	}
	for _, content := range req.Contents {
		// functionResponse parts become OpenAI tool messages.
		rest := []json.RawMessage{}
		for _, rawPart := range content.Parts {
			var part struct {
				FunctionResponse *struct {
					ID       string          `json:"id"`
					Name     string          `json:"name"`
					Response json.RawMessage `json:"response"`
				} `json:"functionResponse"`
			}
			if json.Unmarshal(rawPart, &part) == nil && part.FunctionResponse != nil {
				body := string(part.FunctionResponse.Response)
				if body == "" {
					body = "{}"
				}
				msg := map[string]any{"role": "tool", "content": body, "name": part.FunctionResponse.Name}
				if part.FunctionResponse.ID != "" {
					msg["tool_call_id"] = part.FunctionResponse.ID
				}
				messages = append(messages, msg)
				continue
			}
			rest = append(rest, rawPart)
		}
		if len(rest) == 0 {
			continue
		}
		role := "user"
		if content.Role == "model" {
			role = "assistant"
		}
		body, calls := geminiPartsToContent(rest)
		msg := map[string]any{"role": role, "content": body}
		if len(calls) > 0 {
			msg["tool_calls"] = calls
		}
		messages = append(messages, msg)
	}
	chat := map[string]any{"messages": messages}

	if len(req.GenerationConfig) > 0 {
		var config map[string]json.RawMessage
		if json.Unmarshal(req.GenerationConfig, &config) == nil {
			if value, ok := config["candidateCount"]; ok {
				var n int
				if json.Unmarshal(value, &n) == nil && n > 1 {
					return nil, errors.New("candidateCount above 1 is not supported by this router")
				}
			}
			copyField := func(from, to string) {
				if value, ok := config[from]; ok {
					chat[to] = value
				}
			}
			copyField("temperature", "temperature")
			copyField("topP", "top_p")
			copyField("topK", "top_k")
			copyField("maxOutputTokens", "max_tokens")
			copyField("stopSequences", "stop")
			copyField("seed", "seed")
			copyField("presencePenalty", "presence_penalty")
			copyField("frequencyPenalty", "frequency_penalty")
			if value, ok := config["responseMimeType"]; ok {
				var mime string
				if json.Unmarshal(value, &mime) == nil && mime == "application/json" {
					if schema, ok := config["responseSchema"]; ok {
						chat["response_format"] = map[string]any{
							"type": "json_schema",
							"json_schema": map[string]any{
								"name":   "response",
								"schema": schema,
							},
						}
					} else {
						chat["response_format"] = map[string]any{"type": "json_object"}
					}
				}
			}
		}
	}

	// tools: [{functionDeclarations: [...]}] -> OpenAI tools. Other
	// Gemini tool kinds (googleSearch, codeExecution, ...) have no chat
	// equivalent and are dropped.
	tools := []any{}
	for _, rawTool := range req.Tools {
		var tool struct {
			FunctionDeclarations []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			} `json:"functionDeclarations"`
		}
		if json.Unmarshal(rawTool, &tool) != nil {
			continue
		}
		for _, decl := range tool.FunctionDeclarations {
			fn := map[string]any{"name": decl.Name}
			if decl.Description != "" {
				fn["description"] = decl.Description
			}
			if len(decl.Parameters) > 0 {
				fn["parameters"] = decl.Parameters
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
	}
	if len(tools) > 0 {
		chat["tools"] = tools
	}
	if len(req.ToolConfig) > 0 {
		var config struct {
			FunctionCallingConfig struct {
				Mode                 string   `json:"mode"`
				AllowedFunctionNames []string `json:"allowedFunctionNames"`
			} `json:"functionCallingConfig"`
		}
		if json.Unmarshal(req.ToolConfig, &config) == nil {
			switch strings.ToUpper(config.FunctionCallingConfig.Mode) {
			case "NONE":
				chat["tool_choice"] = "none"
			case "ANY":
				if len(config.FunctionCallingConfig.AllowedFunctionNames) == 1 {
					chat["tool_choice"] = map[string]any{
						"type":     "function",
						"function": map[string]any{"name": config.FunctionCallingConfig.AllowedFunctionNames[0]},
					}
				} else {
					chat["tool_choice"] = "required"
				}
			case "AUTO":
				chat["tool_choice"] = "auto"
			}
		}
	}
	return chat, nil
}

func geminiResponse(model, text string, result *chatResult, final bool) map[string]any {
	parts := []any{}
	if text != "" || result == nil || len(result.ToolCalls) == 0 {
		parts = append(parts, map[string]any{"text": text})
	}
	if final && result != nil {
		for _, call := range result.ToolCalls {
			var args any = map[string]any{}
			if call.Arguments != "" {
				var parsed any
				if json.Unmarshal([]byte(call.Arguments), &parsed) == nil {
					args = parsed
				} else {
					args = call.Arguments
				}
			}
			fn := map[string]any{"name": call.Name, "args": args}
			if call.ID != "" {
				fn["id"] = call.ID
			}
			parts = append(parts, map[string]any{"functionCall": fn})
		}
	}
	candidate := map[string]any{
		"content": map[string]any{"role": "model", "parts": parts},
		"index":   0,
	}
	out := map[string]any{
		"candidates":   []any{candidate},
		"modelVersion": model,
	}
	if final && result != nil {
		candidate["finishReason"] = geminiFinishReason(result.Finish)
		out["usageMetadata"] = map[string]any{
			"promptTokenCount":     result.Prompt,
			"candidatesTokenCount": result.Completion,
			"totalTokenCount":      result.Prompt + result.Completion,
		}
	}
	return out
}

func geminiFinishReason(finish string) string {
	switch finish {
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	default:
		return "STOP"
	}
}

func (s *Server) geminiGenerate(w http.ResponseWriter, r *http.Request) {
	keyID, ok := s.geminiAuth(w, r, "chat")
	if !ok {
		return
	}
	// The wildcard tail is "{model}:generateContent" where the model
	// itself may contain slashes (provider/model) or be bare.
	tail := strings.TrimSpace(r.PathValue("model"))
	var model string
	stream := false
	switch {
	case strings.HasSuffix(tail, ":streamGenerateContent"):
		model = strings.TrimSuffix(tail, ":streamGenerateContent")
		stream = true
	case strings.HasSuffix(tail, ":generateContent"):
		model = strings.TrimSuffix(tail, ":generateContent")
	default:
		writeGeminiError(w, http.StatusNotFound, "unknown method; use :generateContent or :streamGenerateContent")
		return
	}
	model = strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if model == "" {
		writeGeminiError(w, http.StatusBadRequest, "model is required")
		return
	}
	raw, err := readBody(r, 20<<20)
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, err.Error())
		return
	}
	chat, err := geminiToChat(raw)
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, err.Error())
		return
	}
	chat["model"] = model
	chat["stream"] = stream
	body, err := json.Marshal(chat)
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !stream {
		result := s.runChat(r.Context(), r, w, keyID, body, nil)
		if result.Status >= 400 {
			writeGeminiError(w, result.Status, result.ErrMsg)
			return
		}
		writeJSON(w, http.StatusOK, geminiResponse(model, result.Text, &result, true))
		return
	}
	// Gemini streaming is SSE only with ?alt=sse; otherwise it streams
	// a JSON array whose elements arrive one by one.
	sse := strings.EqualFold(r.URL.Query().Get("alt"), "sse")
	contentType := "application/json"
	if sse {
		contentType = "text/event-stream"
	}
	lazy := &lazyStream{w: w, contentType: contentType}
	first := true
	writeChunk := func(value map[string]any) {
		rawChunk, _ := json.Marshal(value)
		if sse {
			lazy.write(append(append([]byte("data: "), rawChunk...), '\n', '\n'))
			return
		}
		if first {
			lazy.write(append([]byte("[\n"), rawChunk...))
		} else {
			lazy.write(append([]byte(",\n"), rawChunk...))
		}
		first = false
	}
	result := s.runChat(r.Context(), r, w, keyID, body, func(delta string) {
		lazy.emitted += len(delta)
		writeChunk(geminiResponse(model, delta, nil, false))
	})
	if result.Status >= 400 {
		if !lazy.started {
			writeGeminiError(w, result.Status, result.ErrMsg)
			return
		}
		if sse {
			rawErr, _ := json.Marshal(map[string]any{"error": map[string]any{
				"code": result.Status, "message": result.ErrMsg, "status": "UNAVAILABLE",
			}})
			lazy.write(append(append([]byte("data: "), rawErr...), '\n', '\n'))
		} else {
			writeChunk(map[string]any{"error": map[string]any{
				"code": result.Status, "message": result.ErrMsg, "status": "UNAVAILABLE",
			}})
			lazy.write([]byte("\n]\n"))
		}
		return
	}
	rest := lazy.remainder(result.Text)
	writeChunk(geminiResponse(model, rest, &result, true))
	if !sse {
		lazy.write([]byte("\n]\n"))
	}
}
