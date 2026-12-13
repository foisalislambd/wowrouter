package exec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type b2RoundTripFunc func(*http.Request) (*http.Response, error)

func (f b2RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func b2Response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func b2Install(t *testing.T, handler func(*http.Request, []byte) *http.Response) {
	t.Helper()
	SetRoundTripper(b2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		var raw []byte
		if req.Body != nil {
			raw, _ = io.ReadAll(req.Body)
		}
		return handler(req, raw), nil
	}))
	t.Cleanup(func() { SetRoundTripper(nil) })
}

const b2ChatBody = `{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]}`

func TestB2NotionWebInference(t *testing.T) {
	var seen []string
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		seen = append(seen, req.URL.Path)
		switch req.URL.Path {
		case "/api/v3/getSpaces":
			if !strings.Contains(req.Header.Get("Cookie"), "token_v2=tok") {
				t.Errorf("getSpaces cookie %q", req.Header.Get("Cookie"))
			}
			return b2Response(200, `{"user-1":{"space":{"space-1":{"name":"ws"}}}}`)
		case "/api/v3/runInferenceTranscript":
			if req.Header.Get("X-Notion-Space-Id") != "space-1" ||
				req.Header.Get("X-Notion-Active-User-Header") != "user-1" ||
				req.Header.Get("Accept") != "application/x-ndjson" ||
				req.Header.Get("Notion-Client-Version") == "" {
				t.Errorf("headers %v", req.Header)
			}
			var doc map[string]any
			if json.Unmarshal(raw, &doc) != nil {
				t.Fatalf("body %s", raw)
			}
			if doc["createThread"] != true || doc["spaceId"] != "space-1" || doc["threadId"] == "" {
				t.Errorf("envelope %v", doc)
			}
			transcript, _ := doc["transcript"].([]any)
			if len(transcript) != 3 {
				t.Fatalf("transcript %v", transcript)
			}
			config, _ := transcript[0].(map[string]any)
			configValue, _ := config["value"].(map[string]any)
			if configValue["model"] != "acai-budino-high" {
				t.Errorf("codename %v", configValue["model"])
			}
			contextStep, _ := transcript[1].(map[string]any)
			contextValue, _ := contextStep["value"].(map[string]any)
			if contextValue["instructions"] != "be brief" {
				t.Errorf("instructions %v", contextValue)
			}
			return b2Response(200, "{\"type\":\"patch\",\"v\":[{\"o\":\"a\",\"p\":\"/s/-\",\"v\":{\"type\":\"markdown-chat\",\"value\":\"notion-ok\"}}]}\n"+
				"{\"type\":\"record-map\",\"recordMap\":{\"thread_message\":{\"m1\":{\"value\":{\"value\":{\"step\":{\"type\":\"agent-inference\",\"value\":[{\"type\":\"text\",\"content\":\"notion-final\"}]}}}}}}}\n")
		}
		return b2Response(404, "nope")
	})
	status, text, err := notionWeb(context.Background(), "fable-5", "tok", []byte(b2ChatBody))
	if err != nil || status != 200 || text != "notion-final" {
		t.Fatalf("status %d text %q err %v seen %v", status, text, err, seen)
	}
}

func TestB2NotionWebErrors(t *testing.T) {
	if _, _, err := notionWeb(context.Background(), "notion-ai", "", []byte(b2ChatBody)); err == nil ||
		!strings.Contains(err.Error(), "token_v2") {
		t.Fatalf("missing token err %v", err)
	}
	calls := 0
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		calls++
		return b2Response(200, `{"type":"patch-start","data":{"s":[{"type":"error","subType":"temporarily-unavailable","message":"try later"}]}}`)
	})
	secret := "token_v2=tok; space_id=space-1; notion_user_id=user-1"
	status, _, err := notionWeb(context.Background(), "notion-ai", secret, []byte(b2ChatBody))
	if err == nil || status != http.StatusServiceUnavailable || calls != 2 {
		t.Fatalf("status %d calls %d err %v", status, calls, err)
	}
}

func TestB2NotrackWebDispatch(t *testing.T) {
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		if req.URL.String() != "https://notrack.ai/api/dispatch" {
			t.Errorf("url %s", req.URL)
		}
		cookie := req.Header.Get("Cookie")
		if cookie != "uid=u1; si_usr_id=u2; si_ses_id=s1; nt_session=ntk_x" {
			t.Errorf("cookie %q", cookie)
		}
		var doc map[string]any
		if json.Unmarshal(raw, &doc) != nil {
			t.Fatalf("body %s", raw)
		}
		if doc["model"] != "C" || doc["mode"] != "usual" || doc["persona"] != "normal" ||
			doc["max_turns"] != float64(6) || doc["chat_id"] != nil {
			t.Errorf("payload %v", doc)
		}
		input, _ := doc["user_input"].(string)
		if !strings.Contains(input, "be brief") || !strings.Contains(input, "hello") ||
			!strings.Contains(input, "temperature=0.2") {
			t.Errorf("user_input %q", input)
		}
		return b2Response(200, "data: {\"type\":\"chat_meta\",\"chat_id\":\"c1\"}\n\n"+
			"data: {\"type\":\"thinking\"}\n\n"+
			"data: {\"type\":\"delta\",\"chunk\":\"notrack-\"}\n\n"+
			"data: {\"type\":\"delta\",\"chunk\":\"ok\"}\n\n"+
			"data: {\"type\":\"message\",\"content\":\"snapshot\",\"turn\":1}\n\n")
	})
	body := `{"temperature":0.2,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]}`
	secret := "Cookie: other=x; si_ses_id=s1; uid=u1; nt_session=ntk_x; si_usr_id=u2"
	status, text, err := notrackWeb(context.Background(), "notrack-c", secret, []byte(body))
	if err != nil || status != 200 || text != "notrack-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
}

func TestB2NotrackWebErrors(t *testing.T) {
	if _, _, err := notrackWeb(context.Background(), "", "", []byte(b2ChatBody)); err == nil ||
		!strings.Contains(err.Error(), "si_ses_id") {
		t.Fatalf("missing cookie err %v", err)
	}
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		return b2Response(401, "unauthorized")
	})
	status, _, err := notrackWeb(context.Background(), "", "uid=u; si_usr_id=u; si_ses_id=s", []byte(b2ChatBody))
	if err == nil || status != 401 || !strings.Contains(err.Error(), "re-paste") {
		t.Fatalf("status %d err %v", status, err)
	}
	// Message-snapshot fallback when no delta arrives.
	if text, streamErr := b2NotrackParseStream([]byte("data: {\"type\":\"message\",\"content\":\"snap\"}\n")); text != "snap" || streamErr != "" {
		t.Fatalf("fallback %q %q", text, streamErr)
	}
}

func TestB2PerplexityWebAsk(t *testing.T) {
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		if req.URL.String() != "https://www.perplexity.ai/rest/sse/perplexity_ask" {
			t.Errorf("url %s", req.URL)
		}
		cookie := req.Header.Get("Cookie")
		if !strings.Contains(cookie, "__Secure-pplx.session.123e4567-e89b-12d3-a456-426614174000=abc") ||
			!strings.Contains(cookie, "pplx.session-id=sid") {
			t.Errorf("cookie %q", cookie)
		}
		if req.Header.Get("X-Perplexity-Request-Reason") != "ask-query-state-provider" ||
			req.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("headers %v", req.Header)
		}
		var doc map[string]any
		if json.Unmarshal(raw, &doc) != nil {
			t.Fatalf("body %s", raw)
		}
		params, _ := doc["params"].(map[string]any)
		if params["mode"] != "copilot" || params["model_preference"] != "claude50sonnetthinking" ||
			params["version"] != "2.18" || params["use_schematized_api"] != true ||
			params["dsl_query"] != "hello" {
			t.Errorf("params %v", params)
		}
		if query, _ := doc["query_str"].(string); !strings.Contains(query, "be brief") ||
			!strings.Contains(query, `"query":"hello"`) {
			t.Errorf("query_str %q", query)
		}
		return b2Response(200,
			"data: {\"status\":\"PENDING\",\"blocks\":[{\"intended_usage\":\"ask_text\",\"diff_block\":{\"field\":\"markdown_block\",\"patches\":[{\"op\":\"replace\",\"path\":\"\",\"value\":{\"chunks\":[\"pplx \"]}},{\"op\":\"add\",\"path\":\"/chunks/1\",\"value\":\"ok [1]\"}]}}]}\n\n"+
				"data: {\"status\":\"COMPLETED\",\"blocks\":[{\"intended_usage\":\"ask_text\",\"markdown_block\":{\"chunks\":[\"pplx \",\"ok [1]\"]}}]}\n\n"+
				"event: end_of_stream\n")
	})
	body := `{"reasoning_effort":"high","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]}`
	secret := "__Secure-pplx.session.123e4567-e89b-12d3-a456-426614174000=abc; pplx.session-id=sid"
	status, text, err := perplexityWeb(context.Background(), "pplx-sonnet", secret, []byte(body))
	if err != nil || status != 200 || text != "pplx ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
}

func TestB2PerplexityWebWorkflowAndErrors(t *testing.T) {
	// Workflow-block diff answer + bare legacy token cookie naming.
	b2Install(t, func(req *http.Request, raw []byte) *http.Response {
		if req.Header.Get("Cookie") != "__Secure-next-auth.session-token=bare-token" {
			t.Errorf("cookie %q", req.Header.Get("Cookie"))
		}
		return b2Response(200,
			"data: {\"status\":\"PENDING\",\"blocks\":[{\"intended_usage\":\"workflow_root\",\"diff_block\":{\"field\":\"workflow_block\",\"patches\":[{\"op\":\"add\",\"path\":\"/steps/0/items/0\",\"value\":{\"payload\":{\"text_payload\":{\"variant\":\"answer\",\"chunks\":[\"wf-\"]}}}}]}}]}\n\n"+
				"data: {\"status\":\"PENDING\",\"blocks\":[{\"intended_usage\":\"workflow_root\",\"diff_block\":{\"field\":\"workflow_block\",\"patches\":[{\"op\":\"add\",\"path\":\"/steps/0/items/0/payload/text_payload/chunks/1\",\"value\":\"ok\"}]}}]}\n\n"+
				"data: {\"status\":\"COMPLETED\",\"blocks\":[]}\n\n")
	})
	status, text, err := perplexityWeb(context.Background(), "", "bare-token", []byte(b2ChatBody))
	if err != nil || status != 200 || text != "wf-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}

	if _, _, err := perplexityWeb(context.Background(), "nope", "bare-token", []byte(b2ChatBody)); err == nil ||
		!strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("unknown model err %v", err)
	}
	if _, _, err := perplexityWeb(context.Background(), "pplx-auto", "", []byte(b2ChatBody)); err == nil ||
		!strings.Contains(err.Error(), "session cookie") {
		t.Fatalf("missing cookie err %v", err)
	}
	// Quota upsell with no answer maps to 429, not empty success.
	if _, code, streamErr := b2PplxParseStream([]byte(
		"data: {\"status\":\"COMPLETED\",\"upsell_information\":{\"name\":\"advanced_models_quota_low\"},\"blocks\":[]}\n\n")); code != http.StatusTooManyRequests || streamErr == "" {
		t.Fatalf("quota code %d err %q", code, streamErr)
	}
	// FINAL step blob safety net.
	final := `data: {"status":"COMPLETED","text":"[{\"step_type\":\"FINAL\",\"content\":{\"answer\":\"{\\\"answer\\\":\\\"final-ok\\\"}\"}}]","blocks":[]}` + "\n\n"
	if text, _, streamErr := b2PplxParseStream([]byte(final)); text != "final-ok" || streamErr != "" {
		t.Fatalf("final %q %q", text, streamErr)
	}
}
