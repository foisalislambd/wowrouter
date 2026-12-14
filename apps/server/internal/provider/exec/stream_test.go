package exec

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPrepareToolEmulationInjectsCatalogAndHistory(t *testing.T) {
	body := []byte(`{"model":"x","messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Dhaka\"}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"sunny 30C"}
	],"tools":[{"type":"function","function":{"name":"get_weather","description":"Get weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}],"tool_choice":"required"}`)
	out, allowed := prepareToolEmulation(body)
	if allowed == nil || !allowed["get_weather"] {
		t.Fatalf("allowed = %v", allowed)
	}
	s := string(out)
	for _, want := range []string{"# Tool Calling", "get_weather", "MUST call at least one tool", "tool_call", "tool_result", "sunny 30C"} {
		if !strings.Contains(s, want) {
			t.Errorf("rewritten body missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, `"tools"`) {
		t.Errorf("tools not stripped: %s", s)
	}
}

func TestPrepareToolEmulationNoneAndNoTools(t *testing.T) {
	if _, allowed := prepareToolEmulation([]byte(`{"messages":[],"tools":[{"type":"function","function":{"name":"f"}}],"tool_choice":"none"}`)); allowed != nil {
		t.Fatal("tool_choice none must disable emulation")
	}
	if _, allowed := prepareToolEmulation([]byte(`{"messages":[]}`)); allowed != nil {
		t.Fatal("no tools must disable emulation")
	}
	t.Setenv("WOWROUTER_PROMPT_EMULATE_TOOLS", "0")
	if _, allowed := prepareToolEmulation([]byte(`{"messages":[],"tools":[{"type":"function","function":{"name":"f"}}]}`)); allowed != nil {
		t.Fatal("env opt-out must disable emulation")
	}
}

func TestParseToolCalls(t *testing.T) {
	text := "Checking.\n<tool_call>\n{\"name\": \"get_weather\", \"arguments\": {\"city\": \"Dhaka\"}}\n</tool_call>\n<tool_call>{\"name\":\"unknown_tool\",\"arguments\":{}}</tool_call>\n<tool_call>not json</tool_call>"
	calls, cleaned := parseToolCalls(text, map[string]bool{"get_weather": true})
	if len(calls) != 1 || calls[0].Name != "get_weather" || calls[0].Arguments != `{"city": "Dhaka"}` || !strings.HasPrefix(calls[0].ID, "call_") {
		t.Fatalf("calls = %+v", calls)
	}
	if cleaned != "Checking." {
		t.Fatalf("cleaned = %q", cleaned)
	}
}

func TestHoldbackSinkWithholdsToolMarkup(t *testing.T) {
	var got []string
	h := &holdbackSink{next: func(s string) { got = append(got, s) }}
	h.emit("Hello <tool")
	h.emit("_call>{\"name\":\"f\"}</tool_call>")
	h.flush("Hello")
	if strings.Join(got, "") != "Hello " {
		t.Fatalf("streamed %q", strings.Join(got, ""))
	}
}

// Streaming executor fixture: grok-web NDJSON deltas arrive incrementally
// and tool calls in the reply are parsed, not streamed as markup.
func TestChatStreamGrokToolEmulation(t *testing.T) {
	var upstreamBody string
	SetRoundTripper(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		upstreamBody = string(raw)
		payload := "{\"result\":{\"response\":{\"token\":\"<tool_call>\"}}}\n" +
			"{\"result\":{\"response\":{\"token\":\"{\\\"name\\\":\\\"get_weather\\\",\\\"arguments\\\":{\\\"city\\\":\\\"Dhaka\\\"}}\"}}}\n" +
			"{\"result\":{\"response\":{\"token\":\"</tool_call>\"}}}\n"
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}))
	defer SetRoundTripper(nil)
	body := []byte(`{"messages":[{"role":"user","content":"weather in Dhaka?"}],"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object"}}}]}`)
	var deltas []string
	result, err := ChatStream(context.Background(), "grok-web", "grok", "cookie=1", body, func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "get_weather" {
		t.Fatalf("tool calls = %+v text=%q", result.ToolCalls, result.Text)
	}
	if strings.Contains(strings.Join(deltas, ""), "tool_call") {
		t.Fatalf("tool markup leaked to stream: %q", deltas)
	}
	if !strings.Contains(upstreamBody, "Tool Calling") {
		t.Fatalf("tool catalog not injected upstream: %s", upstreamBody)
	}
}

func TestChatStreamDeepSeekDeltas(t *testing.T) {
	// deepseek needs PoW/session calls; use adapta-style line parse instead
	// via streamBody directly to prove incremental line delivery.
	ctx := withDeltaSink(context.Background(), func(string) {})
	var lines []string
	raw := streamBody(ctx, strings.NewReader("data: {\"type\":\"text-delta\",\"delta\":\"Hel\"}\ndata: {\"type\":\"text-delta\",\"delta\":\"lo\"}\n"), 200, 1<<20, func(line string) {
		lines = append(lines, line)
	})
	if len(lines) != 2 || !strings.Contains(string(raw), "Hel") {
		t.Fatalf("lines=%v raw=%s", lines, raw)
	}
	// Error bodies never emit.
	emitted := 0
	ctx = withDeltaSink(context.Background(), func(string) { emitted++ })
	_ = streamBody(ctx, strings.NewReader("oops\n"), 500, 1<<20, func(string) { emitted++ })
	if emitted != 0 {
		t.Fatal("error body emitted deltas")
	}
}
