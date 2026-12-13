package exec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type b3Trip func(*http.Request) (*http.Response, error)

func (fn b3Trip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func b3Response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func b3Body(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(req.Body)
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		t.Fatalf("request body not JSON: %s", raw)
	}
	return doc
}

func b3JWT(payload map[string]any) string {
	raw, _ := json.Marshal(payload)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

var b3ChatBody = []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"hello b3"}]}`)

func TestB3PoeWebSendsPbCookieAndBot(t *testing.T) {
	var seen *http.Request
	var sent map[string]any
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		seen = req
		sent = b3Body(t, req)
		return b3Response(200, `{"data":{"chatWithBot":{"messageId":"m1","text":"poe-ok","state":"complete"}}}`), nil
	}))
	defer SetRoundTripper(nil)

	status, text, err := poeWeb(context.Background(), "claude-3.5-sonnet",
		"other=1; p-b=secret-value; x=2", b3ChatBody)
	if err != nil || status != 200 || text != "poe-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if seen.URL.String() != "https://www.poe.com/api/gql_POST" {
		t.Fatalf("url %s", seen.URL)
	}
	if got := seen.Header.Get("Cookie"); got != "p-b=secret-value" {
		t.Fatalf("cookie %q", got)
	}
	if seen.Header.Get("Origin") != "https://www.poe.com" || seen.Header.Get("User-Agent") == "" {
		t.Fatalf("headers %v", seen.Header)
	}
	if sent["operationName"] != "ChatViewQuery" {
		t.Fatalf("operation %v", sent)
	}
	vars, _ := sent["variables"].(map[string]any)
	if vars["bot"] != "Claude-3.5-Sonnet" || vars["query"] != "be brief\n\nhello b3" {
		t.Fatalf("variables %v", vars)
	}
}

func TestB3PoeWebErrors(t *testing.T) {
	calls := 0
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		calls++
		return b3Response(200, `{"errors":[{"message":"bot not found"}]}`), nil
	}))
	defer SetRoundTripper(nil)

	if status, _, err := poeWeb(context.Background(), "gpt-4o", "", b3ChatBody); err == nil || status != 401 || calls != 0 {
		t.Fatalf("missing cookie: status %d calls %d err %v", status, calls, err)
	}
	status, text, err := poeWeb(context.Background(), "nope-bot", "bare-value", b3ChatBody)
	if err == nil || status != 502 || text != "" || !strings.Contains(err.Error(), "bot not found") {
		t.Fatalf("graphql error: status %d text %q err %v", status, text, err)
	}

	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		return b3Response(403, `forbidden`), nil
	}))
	if status, _, err := poeWeb(context.Background(), "gpt-4o", "bare-value", b3ChatBody); err == nil || status != 403 {
		t.Fatalf("http error: status %d err %v", status, err)
	}
}

func b3PromptqlToken() string {
	return b3JWT(map[string]any{
		"iss": "enrich-token",
		"aud": "promptql.hasura.io",
		"https://promptql.hasura.io": map[string]any{
			"x-hasura-project-id": "11111111-2222-4333-8444-555555555555",
		},
	})
}

func TestB3PromptqlStartPollAndModel(t *testing.T) {
	old := b3PromptqlPollEvery
	b3PromptqlPollEvery = time.Millisecond
	defer func() { b3PromptqlPollEvery = old }()

	var ops []string
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != b3PromptqlGQLURL {
			t.Errorf("url %s", req.URL)
		}
		if !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer eyJ") {
			t.Errorf("auth header missing")
		}
		sent := b3Body(t, req)
		op, _ := sent["operationName"].(string)
		ops = append(ops, op)
		vars, _ := sent["variables"].(map[string]any)
		switch op {
		case "StartThreadWithModel":
			if vars["llmConfigId"] != b3PromptqlModels["gpt-5.6-sol"] {
				t.Errorf("llmConfigId %v", vars["llmConfigId"])
			}
			if vars["projectId"] != "11111111-2222-4333-8444-555555555555" {
				t.Errorf("projectId %v", vars["projectId"])
			}
			msg, _ := vars["message"].(string)
			if !strings.HasPrefix(msg, "<agent_mention /> ") || !strings.Contains(msg, "hello b3") || !strings.Contains(msg, "Assistant: ok") {
				t.Errorf("message %q", msg)
			}
			return b3Response(200, `{"data":{"start_thread":{"thread_id":"thread-1","thread_events":[{"thread_event_id":10,"event_data":{"UserMessage":{}}}]}}}`), nil
		case "QueryThreadEvents":
			if vars["thread_id"] != "thread-1" || vars["after_event_id"] != "10" {
				t.Errorf("poll vars %v", vars)
			}
			return b3Response(200, `{"data":{"thread_events":[{"thread_event_id":11,"event_data":{"AgentMessage":{"final_response":{"message":"pql-ok"},"state":"final_response_sent"}}}]}}`), nil
		default:
			t.Errorf("unexpected op %s", op)
			return b3Response(500, `{}`), nil
		}
	}))
	defer SetRoundTripper(nil)

	status, text, err := promptqlWeb(context.Background(), "promptql/gpt-5.6-sol", "Bearer "+b3PromptqlToken(), b3ChatBody)
	if err != nil || status != 200 || text != "pql-ok" {
		t.Fatalf("status %d text %q err %v ops %v", status, text, err, ops)
	}
	if strings.Join(ops, ",") != "StartThreadWithModel,QueryThreadEvents" {
		t.Fatalf("ops %v", ops)
	}
}

func TestB3PromptqlRoomlessFallbackAndTokenKinds(t *testing.T) {
	old := b3PromptqlPollEvery
	b3PromptqlPollEvery = time.Millisecond
	defer func() { b3PromptqlPollEvery = old }()

	calls := 0
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		calls++
		sent := b3Body(t, req)
		switch sent["operationName"] {
		case "StartThreadWithModel":
			return b3Response(200, `{"errors":[{"message":"llm config gone"}]}`), nil
		case "StartThreadRoomless":
			return b3Response(200, `{"data":{"start_thread":{"thread_id":"t2","thread_events":[]}}}`), nil
		default: // QueryThreadEvents, response_text XML shape
			return b3Response(200, `{"data":{"thread_events":[{"thread_event_id":"7","event_data":{"AgentMessage":{"response_text":"<final_response>xml-ok</final_response>"}}}]}}`), nil
		}
	}))
	defer SetRoundTripper(nil)

	secret := `{"token":"` + b3PromptqlToken() + `","timezone":"Asia/Dhaka"}`
	status, text, err := promptqlWeb(context.Background(), "glm-5.2", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || status != 200 || text != "xml-ok" {
		t.Fatalf("fallback: status %d text %q err %v", status, text, err)
	}

	// DDN/project token: rejected before any HTTP call.
	ddn := b3JWT(map[string]any{
		"iss": "https://auth.pro.hasura.io/ddn/token",
		"aud": "11111111-2222-4333-8444-555555555555",
	})
	before := calls
	if status, _, err := promptqlWeb(context.Background(), "glm-5.2", ddn, b3ChatBody); err == nil || status != 401 || calls != before {
		t.Fatalf("ddn: status %d calls %d err %v", status, calls, err)
	}
	if status, _, err := promptqlWeb(context.Background(), "glm-5.2", "", b3ChatBody); err == nil || status != 401 {
		t.Fatalf("missing token: status %d err %v", status, err)
	}
	noProject := b3JWT(map[string]any{"iss": "enrich-token"})
	if status, _, err := promptqlWeb(context.Background(), "glm-5.2", noProject, b3ChatBody); err == nil || status != 400 {
		t.Fatalf("missing project: status %d err %v", status, err)
	}
}

func TestB3SyntxChatGenerateStream(t *testing.T) {
	token := b3JWT(map[string]any{"sub": "u1"})
	var paths []string
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path+"?"+req.URL.RawQuery)
		switch req.URL.Path {
		case "/api/v1/chats":
			if req.Header.Get("Authorization") != "Bearer "+token {
				t.Errorf("chat auth missing")
			}
			sent := b3Body(t, req)
			if sent["scope"] != "text" || sent["title"] != "first" {
				t.Errorf("chat body %v", sent)
			}
			return b3Response(200, `{"uuid":"chat-uuid-1"}`), nil
		case "/api/v1/llm/generate":
			if req.URL.Query().Get("ai_name") != "claude" {
				t.Errorf("ai_name %s", req.URL.RawQuery)
			}
			sent := b3Body(t, req)
			if sent["chat_uuid"] != "chat-uuid-1" || sent["model"] != "claude-sonnet-5" ||
				sent["thinking"] != true || sent["plan"] != false || sent["deep_research"] != false {
				t.Errorf("generate body %v", sent)
			}
			text, _ := sent["text"].(string)
			if !strings.Contains(text, "<system>\nbe brief\n</system>") ||
				!strings.Contains(text, "<assistant>\nok\n</assistant>") ||
				!strings.Contains(text, "<user>\nhello b3\n</user>") {
				t.Errorf("flattened text %q", text)
			}
			tools, _ := sent["tools"].([]any)
			if len(tools) != 3 || tools[0] != "search" {
				t.Errorf("tools %v", sent["tools"])
			}
			return b3Response(200, `{"stream_url":"https://sse.syntx.ai/stream/abc"}`), nil
		case "/stream/abc":
			if req.Header.Get("Authorization") != "" {
				t.Errorf("stream must not carry the bearer token")
			}
			return b3Response(200, "data: {\"type\":\"content\",\"content\":\"syn\"}\n\ndata: {\"type\":\"content\",\"content\":\"tx-ok\"}\n\ndata: {\"type\":\"usage_final\",\"tokens_input\":3,\"tokens_output\":2}\n\ndata: [DONE]\n\n"), nil
		default:
			t.Errorf("unexpected path %s", req.URL)
			return b3Response(404, `{}`), nil
		}
	}))
	defer SetRoundTripper(nil)

	body := []byte(`{"reasoning_effort":"high","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"hello b3"}]}`)
	status, text, err := syntxWeb(context.Background(), "syntx/claude-sonnet-5", "Bearer "+token, body)
	if err != nil || status != 200 || text != "syntx-ok" {
		t.Fatalf("status %d text %q err %v paths %v", status, text, err, paths)
	}
	if len(paths) != 3 {
		t.Fatalf("paths %v", paths)
	}
}

func TestB3SyntxErrors(t *testing.T) {
	calls := 0
	SetRoundTripper(b3Trip(func(req *http.Request) (*http.Response, error) {
		calls++
		if strings.HasSuffix(req.URL.Path, "/chats") {
			return b3Response(200, `{"uuid":"c1"}`), nil
		}
		// Hostile / wrong stream host must be rejected, never fetched.
		return b3Response(200, `{"stream_url":"https://evil.example/stream/abc"}`), nil
	}))
	defer SetRoundTripper(nil)

	if status, _, err := syntxWeb(context.Background(), "gpt-5.5", "not-a-jwt", b3ChatBody); err == nil || status != 401 || calls != 0 {
		t.Fatalf("bad token: status %d calls %d err %v", status, calls, err)
	}
	token := b3JWT(map[string]any{"sub": "u1"})
	status, _, err := syntxWeb(context.Background(), "gpt-5.5", token, b3ChatBody)
	if err == nil || status != 502 || !strings.Contains(err.Error(), "invalid stream URL") || calls != 2 {
		t.Fatalf("bad stream url: status %d calls %d err %v", status, calls, err)
	}
	if got := b3SyntxAIName("glm-5.2"); got != "zai" {
		t.Fatalf("ai_name glm %q", got)
	}
	if got := b3SyntxModel("auto"); got != b3SyntxDefault {
		t.Fatalf("default model %q", got)
	}
	if _, err := b3SyntxSSEText([]byte("data: {\"type\":\"error\",\"message\":\"quota\"}\n\n")); err == nil {
		t.Fatal("sse error event must surface")
	}
}
