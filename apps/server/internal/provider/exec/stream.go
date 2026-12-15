package exec

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
)

// ToolCall is one emulated function call parsed from assistant text.
// Web-login upstreams have no native tool protocol, so — like OmniRoute —
// the tool catalog is injected into the prompt and the model answers with
// <tool_call>{json}</tool_call> blocks that are parsed back into calls.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON object text
}

type deltaSinkKey struct{}

// withDeltaSink carries the streaming callback through executor calls.
// Executors that read a streaming upstream emit each text delta as it
// arrives instead of buffering the whole body.
func withDeltaSink(ctx context.Context, sink func(string)) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, deltaSinkKey{}, sink)
}

func emitDelta(ctx context.Context, text string) {
	if text == "" {
		return
	}
	if sink, ok := ctx.Value(deltaSinkKey{}).(func(string)); ok && sink != nil {
		sink(text)
	}
}

func hasDeltaSink(ctx context.Context) bool {
	sink, ok := ctx.Value(deltaSinkKey{}).(func(string))
	return ok && sink != nil
}

// streamLines reads r line by line (SSE/NDJSON), invoking fn per line as
// it arrives, and returns the full body for the existing parsers. Memory
// is capped at limit bytes; lines beyond the cap are dropped like the
// previous io.LimitReader behaviour.
func streamLines(ctx context.Context, r io.Reader, limit int64, fn func(line string)) []byte {
	reader := bufio.NewReaderSize(r, 64<<10)
	var full []byte
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			if int64(len(full)) < limit {
				room := limit - int64(len(full))
				if int64(len(line)) > room {
					full = append(full, line[:room]...)
				} else {
					full = append(full, line...)
				}
			}
			if fn != nil {
				fn(strings.TrimRight(line, "\r\n"))
			}
		}
		if err != nil {
			return full
		}
	}
}

// cumulativeEmitter turns cumulative-snapshot text (each event carries the
// whole answer so far) into incremental deltas.
type cumulativeEmitter struct {
	ctx  context.Context
	prev string
}

func (e *cumulativeEmitter) emit(full string) {
	if full == "" || full == e.prev {
		return
	}
	if strings.HasPrefix(full, e.prev) {
		emitDelta(e.ctx, full[len(e.prev):])
	} else if len(full) > len(e.prev) {
		// Snapshot rewrote earlier text; only the growth can stream.
		emitDelta(e.ctx, full[len(e.prev):])
	}
	e.prev = full
}

// ChatStream is Chat with incremental text deltas. Executors with a
// streaming upstream emit deltas as they arrive; the rest deliver the
// full text as one final delta. Tool emulation applies either way, and
// parsed tool calls are returned in Result.ToolCalls (never streamed as
// raw <tool_call> markup when they parse cleanly at the end — see
// holdbackSink).
func ChatStream(ctx context.Context, slug, model, secret string, body []byte, onDelta func(string)) (Result, error) {
	if onDelta == nil {
		return Chat(ctx, slug, model, secret, body)
	}
	hold := &holdbackSink{next: onDelta}
	result, err := Chat(withDeltaSink(ctx, hold.emit), slug, model, secret, body)
	if err == nil {
		hold.flush(result.Text)
	}
	return result, err
}

// holdbackSink withholds a trailing partial "<tool_call>..." block so raw
// tool markup does not leak to streaming clients before it can be parsed.
type holdbackSink struct {
	next    func(string)
	pending string
	sent    string // cleaned text already streamed
}

func (h *holdbackSink) emit(delta string) {
	h.pending += delta
	cut := len(h.pending)
	if i := strings.Index(h.pending, "<tool_call>"); i >= 0 {
		cut = i
	} else if i := partialToolMark(h.pending); i >= 0 {
		cut = i
	}
	if cut > 0 {
		h.next(h.pending[:cut])
		h.sent += h.pending[:cut]
		h.pending = h.pending[cut:]
	}
}

// flush sends whatever cleaned final text was not streamed yet. The tail
// is appended only when the streamed text is an exact prefix of the final
// text; otherwise (tool markup removed, trimming, snapshot rewrite) the
// authoritative final text travels in the completion and appending a
// guessed tail would duplicate or corrupt content.
func (h *holdbackSink) flush(finalText string) {
	h.pending = ""
	if strings.HasPrefix(finalText, h.sent) && len(finalText) > len(h.sent) {
		h.next(finalText[len(h.sent):])
		h.sent = finalText
	}
}

func partialToolMark(s string) int {
	const mark = "<tool_call>"
	for n := len(mark) - 1; n > 0; n-- {
		if strings.HasSuffix(s, mark[:n]) {
			return len(s) - n
		}
	}
	return -1
}

// --- tool emulation -------------------------------------------------------

func toolEmulationEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("WOWROUTER_PROMPT_EMULATE_TOOLS")))
	if raw == "" {
		return true
	}
	return raw == "1" || raw == "true" || raw == "on" || raw == "yes"
}

type toolSpec struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// prepareToolEmulation rewrites body for a text-only upstream: injects the
// tool catalog as a system message, renders prior assistant tool_calls as
// <tool_call> blocks and tool results as <tool_result> user turns (so every
// executor's message flattening sees them). Returns the rewritten body and
// the allowed tool names; nil names means no emulation.
func prepareToolEmulation(body []byte) ([]byte, map[string]bool) {
	if !toolEmulationEnabled() {
		return body, nil
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil {
		return body, nil
	}
	var tools []struct {
		Type     string `json:"type"`
		Function *struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	}
	if json.Unmarshal(doc["tools"], &tools) != nil || len(tools) == 0 {
		return body, nil
	}
	// tool_choice: "none" disables; {"function":{"name":X}} / "required" force.
	force := ""
	var choiceStr string
	if json.Unmarshal(doc["tool_choice"], &choiceStr) == nil {
		if choiceStr == "none" {
			return body, nil
		}
		if choiceStr == "required" {
			force = "any"
		}
	} else {
		var choice struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
			Name string `json:"name"`
		}
		if json.Unmarshal(doc["tool_choice"], &choice) == nil {
			force = choice.Function.Name
			if force == "" {
				force = choice.Name
			}
		}
	}
	var specs []toolSpec
	allowed := map[string]bool{}
	for _, t := range tools {
		spec := toolSpec{Name: t.Name, Description: t.Description, Parameters: t.Parameters}
		if t.Function != nil {
			spec = toolSpec{Name: t.Function.Name, Description: t.Function.Description, Parameters: t.Function.Parameters}
		}
		if spec.Name == "" {
			continue
		}
		specs = append(specs, spec)
		allowed[spec.Name] = true
	}
	if len(specs) == 0 {
		return body, nil
	}

	var messages []map[string]json.RawMessage
	_ = json.Unmarshal(doc["messages"], &messages)
	out := make([]map[string]json.RawMessage, 0, len(messages)+1)
	system := toolCatalogPrompt(specs, force)
	out = append(out, map[string]json.RawMessage{
		"role":    json.RawMessage(`"system"`),
		"content": mustJSON(system),
	})
	for _, m := range messages {
		var role string
		_ = json.Unmarshal(m["role"], &role)
		switch role {
		case "tool", "function":
			text := messageText(m["content"])
			out = append(out, map[string]json.RawMessage{
				"role":    json.RawMessage(`"user"`),
				"content": mustJSON("<tool_result>\n" + text + "\n</tool_result>\nThe tool result above already ran. Continue: more <tool_call> blocks if needed, or the final answer."),
			})
		case "assistant":
			text := messageText(m["content"])
			var calls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			}
			if json.Unmarshal(m["tool_calls"], &calls) == nil {
				for _, c := range calls {
					args := c.Function.Arguments
					if args == "" {
						args = "{}"
					}
					text += "\n<tool_call>\n{\"name\": " + string(mustJSON(c.Function.Name)) + ", \"arguments\": " + args + "}\n</tool_call>"
				}
			}
			cp := map[string]json.RawMessage{"role": json.RawMessage(`"assistant"`), "content": mustJSON(text)}
			out = append(out, cp)
		default:
			out = append(out, m)
		}
	}
	doc["messages"] = mustJSON(out)
	delete(doc, "tools")
	delete(doc, "tool_choice")
	rewritten, err := json.Marshal(doc)
	if err != nil {
		return body, nil
	}
	return rewritten, allowed
}

func toolCatalogPrompt(specs []toolSpec, force string) string {
	var b strings.Builder
	b.WriteString("# Tool Calling\n")
	b.WriteString("Local tools are connected through this proxy. To call one, output EXACTLY this block (no markdown fences):\n")
	b.WriteString("<tool_call>\n{\"name\": \"tool_name\", \"arguments\": {\"param\": \"value\"}}\n</tool_call>\n")
	b.WriteString("Multiple blocks allowed in one response. Arguments must be a JSON object matching the tool's parameters. ")
	b.WriteString("Never say tools are unavailable. If no tool is needed, answer in plain text.\n\nAvailable tools:\n")
	for _, s := range specs {
		b.WriteString("- " + s.Name)
		if s.Description != "" {
			b.WriteString(": " + s.Description)
		}
		if len(s.Parameters) > 0 {
			b.WriteString("\n  parameters: " + string(s.Parameters))
		}
		b.WriteString("\n")
	}
	if force == "any" {
		b.WriteString("\nYou MUST call at least one tool in this response.\n")
	} else if force != "" {
		b.WriteString("\nYou MUST call the tool \"" + force + "\" in this response.\n")
	}
	return b.String()
}

var toolCallRe = regexp.MustCompile(`(?s)<tool_call>\s*(.*?)\s*</tool_call>`)

// parseToolCalls extracts <tool_call> blocks from assistant text, returning
// the calls (only names in allowed, when allowed is non-nil) and the text
// with the blocks removed.
func parseToolCalls(text string, allowed map[string]bool) ([]ToolCall, string) {
	var calls []ToolCall
	for _, m := range toolCallRe.FindAllStringSubmatch(text, -1) {
		raw := strings.TrimSpace(m[1])
		raw = strings.TrimPrefix(raw, "```json")
		raw = strings.TrimPrefix(raw, "```")
		raw = strings.TrimSuffix(raw, "```")
		raw = strings.TrimSpace(raw)
		var obj struct {
			Name      string          `json:"name"`
			Tool      string          `json:"tool"`
			Arguments json.RawMessage `json:"arguments"`
			Args      json.RawMessage `json:"args"`
			Params    json.RawMessage `json:"parameters"`
		}
		if json.Unmarshal([]byte(raw), &obj) != nil {
			continue
		}
		name := obj.Name
		if name == "" {
			name = obj.Tool
		}
		if name == "" || (allowed != nil && !allowed[name]) {
			continue
		}
		args := obj.Arguments
		if len(args) == 0 {
			args = obj.Args
		}
		if len(args) == 0 {
			args = obj.Params
		}
		argText := "{}"
		if len(args) > 0 {
			var s string
			if json.Unmarshal(args, &s) == nil {
				argText = s
			} else {
				argText = string(args)
			}
		}
		calls = append(calls, ToolCall{ID: newCallID(), Name: name, Arguments: argText})
	}
	if len(calls) == 0 {
		return nil, text
	}
	cleaned := strings.TrimSpace(toolCallRe.ReplaceAllString(text, ""))
	return calls, cleaned
}

func newCallID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "call_000000000000"
	}
	return "call_" + hex.EncodeToString(b[:])
}

func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// streamBody reads a chat response incrementally when it succeeded,
// invoking lineFn per line so executors can emit deltas; error bodies are
// buffered whole for diagnostics and never emitted.
func streamBody(ctx context.Context, resp interface {
	io.Reader
}, status int, limit int64, lineFn func(line string)) []byte {
	if status >= 400 || !hasDeltaSink(ctx) {
		raw, _ := io.ReadAll(io.LimitReader(resp, limit))
		return raw
	}
	return streamLines(ctx, resp, limit, lineFn)
}

type lineDeltaKey struct{}

// withLineDelta marks a request context whose chat response should be read
// incrementally, emitting parse(line) per line. Generic Do helpers honour
// it via streamDoBody; auth/metadata calls without it stay buffered.
func withLineDelta(ctx context.Context, parse func(line string) string) context.Context {
	return context.WithValue(ctx, lineDeltaKey{}, parse)
}

func streamDoBody(ctx context.Context, body io.Reader, status int, limit int64) []byte {
	parse, ok := ctx.Value(lineDeltaKey{}).(func(string) string)
	if !ok || parse == nil {
		raw, _ := io.ReadAll(io.LimitReader(body, limit))
		return raw
	}
	return streamBody(ctx, body, status, limit, func(line string) {
		emitDelta(ctx, parse(line))
	})
}

// cumulativeLineDelta adapts a whole-stream parser whose result grows
// cumulatively (notion, perplexity) into per-line deltas by re-parsing
// the accumulated body. Parsing is skipped once the body is large; the
// final text still arrives via holdbackSink.flush.
func cumulativeLineDelta(parse func([]byte) string) func(string) string {
	var acc []byte
	prev := ""
	return func(line string) string {
		acc = append(acc, line...)
		acc = append(acc, '\n')
		if len(acc) > 256<<10 {
			return ""
		}
		cur := parse(acc)
		if len(cur) <= len(prev) || !strings.HasPrefix(cur, prev) {
			if len(cur) > len(prev) {
				prev = cur
			}
			return ""
		}
		delta := cur[len(prev):]
		prev = cur
		return delta
	}
}

// streamChunks reads binary-framed bodies in chunks, re-parsing the
// accumulated body and emitting cumulative growth (kiro EventStream).
func streamChunks(ctx context.Context, body io.Reader, status int, limit int64, parse func([]byte) string) []byte {
	if status >= 400 || !hasDeltaSink(ctx) {
		raw, _ := io.ReadAll(io.LimitReader(body, limit))
		return raw
	}
	var acc []byte
	prev := ""
	buf := make([]byte, 32<<10)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if int64(len(acc)) < limit {
				room := limit - int64(len(acc))
				if int64(n) > room {
					acc = append(acc, buf[:room]...)
				} else {
					acc = append(acc, buf[:n]...)
				}
			}
			if len(acc) <= 256<<10 {
				cur := parse(acc)
				if len(cur) > len(prev) && strings.HasPrefix(cur, prev) {
					emitDelta(ctx, cur[len(prev):])
					prev = cur
				}
			}
		}
		if err != nil {
			return acc
		}
	}
}
