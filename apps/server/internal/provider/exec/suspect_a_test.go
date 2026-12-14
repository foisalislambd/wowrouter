package exec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func suspectAServe(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	SetRoundTripper(rewriteHost(server.URL))
	t.Cleanup(func() { SetRoundTripper(nil) })
}

func suspectABody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(r.Body)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Errorf("request body not JSON: %s", raw)
	}
	return doc
}

func TestReplicatePredictionPollAndAuth(t *testing.T) {
	oldInterval := suspectAReplicatePollInterval
	suspectAReplicatePollInterval = time.Millisecond
	defer func() { suspectAReplicatePollInterval = oldInterval }()
	polls := 0
	var createBody map[string]any
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rep-key" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/v1/models/meta/meta-llama-3-70b-instruct/predictions":
			if r.Header.Get("Prefer") != "wait=60" {
				t.Errorf("prefer %q", r.Header.Get("Prefer"))
			}
			createBody = suspectABody(t, r)
			w.Write([]byte(`{"status":"processing","urls":{"get":"https://api.replicate.com/v1/predictions/p1","cancel":"https://api.replicate.com/v1/predictions/p1/cancel"}}`))
		case "/v1/predictions/p1":
			if r.Header.Get("Prefer") != "" {
				t.Errorf("poll prefer %q", r.Header.Get("Prefer"))
			}
			polls++
			if polls < 2 {
				w.Write([]byte(`{"status":"processing","urls":{"get":"https://api.replicate.com/v1/predictions/p1"}}`))
			} else {
				w.Write([]byte(`{"status":"succeeded","output":["Hello",", ","world"]}`))
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}],"max_tokens":64,"temperature":0.5}`)
	status, text, err := replicateChat(context.Background(), "meta/meta-llama-3-70b-instruct", "rep-key", body)
	if err != nil || status != 200 || text != "Hello, world" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	input, _ := createBody["input"].(map[string]any)
	if input["prompt"] != "hi" || input["system_prompt"] != "be brief" || input["max_tokens"] != float64(64) || input["temperature"] != 0.5 {
		t.Fatalf("input %+v", input)
	}
}

func TestReplicateStreamAndVersionedModel(t *testing.T) {
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/predictions":
			doc := suspectABody(t, r)
			if doc["version"] != "abc123" || doc["stream"] != true {
				t.Errorf("payload %+v", doc)
			}
			if r.Header.Get("Prefer") != "" {
				t.Errorf("stream prefer %q", r.Header.Get("Prefer"))
			}
			w.Write([]byte(`{"status":"starting","urls":{"stream":"https://stream.replicate.com/v1/predictions/p2","get":"https://api.replicate.com/v1/predictions/p2"}}`))
		case r.URL.Path == "/v1/predictions/p2": // stream URL (host rewritten by fixture)
			if r.Header.Get("Authorization") != "" {
				t.Errorf("stream must not carry credentials, got %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("event: output\ndata: Hel\n\nevent: output\ndata:  lo\n\nevent: done\ndata: {}\n\n"))
		default:
			t.Errorf("unexpected %s %s", r.Host, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	body := []byte(`{"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	status, text, err := replicateChat(context.Background(), "owner/model:abc123", "rep-key", body)
	if err != nil || status != 200 || text != "Hel lo" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
}

func TestReplicateErrors(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := replicateChat(context.Background(), "meta/x", "", body); status != 401 || err == nil || !strings.Contains(err.Error(), "api-tokens") {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	if status, _, err := replicateChat(context.Background(), "no-slash", "k", body); status != 400 || err == nil {
		t.Fatalf("bad model status %d err %v", status, err)
	}
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"detail":"rate limited"}`))
	})
	status, _, err := replicateChat(context.Background(), "meta/x", "k", body)
	if status != 429 || err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("upstream status %d err %v", status, err)
	}
}

func TestNlpCloudChatbotHistoryAndJSON(t *testing.T) {
	var got map[string]any
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/gpu/chatdolphin/chatbot" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Token nlpc-key" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		got = suspectABody(t, r)
		w.Write([]byte(`{"response":"Hi back from NLP Cloud."}`))
	})
	body := []byte(`{"messages":[{"role":"system","content":"be kind"},{"role":"user","content":"Hello"},{"role":"assistant","content":"Hi there!"},{"role":"user","content":"How are you?"}],"temperature":0.7}`)
	status, text, err := nlpcloudChat(context.Background(), "chatdolphin", "nlpc-key", body)
	if err != nil || status != 200 || text != "Hi back from NLP Cloud." {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if got["input"] != "How are you?" || got["context"] != "be kind" || got["model"] != "chatdolphin" {
		t.Fatalf("payload %+v", got)
	}
	history, _ := got["history"].([]any)
	if len(history) != 1 {
		t.Fatalf("history %+v", got["history"])
	}
	entry, _ := history[0].(map[string]any)
	if entry["input"] != "Hello" || entry["response"] != "Hi there!" {
		t.Fatalf("history entry %+v", entry)
	}
}

func TestNlpCloudStreamAndError(t *testing.T) {
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("accept %q", r.Header.Get("Accept"))
		}
		doc := suspectABody(t, r)
		if doc["stream"] != true {
			t.Errorf("payload %+v", doc)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"response\":\"Hello \"}\n\ndata: {\"token\":\"there\"}\n\ndata: [DONE]\n\n"))
	})
	body := []byte(`{"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	status, text, err := nlpcloudChat(context.Background(), "", "k", body)
	if err != nil || status != 200 || text != "Hello there" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}

	if status, _, err := nlpcloudChat(context.Background(), "chatdolphin", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"detail":"bad token"}`))
	})
	status, _, err = nlpcloudChat(context.Background(), "chatdolphin", "k", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 401 || err == nil || !strings.Contains(err.Error(), "bad token") {
		t.Fatalf("upstream status %d err %v", status, err)
	}
}

func TestOneminChatJSONAndAuth(t *testing.T) {
	var got map[string]any
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat-with-ai" || r.URL.RawQuery != "" {
			t.Errorf("url %s", r.URL)
		}
		if r.Header.Get("API-KEY") != "1min-key" {
			t.Errorf("api-key %q", r.Header.Get("API-KEY"))
		}
		got = suspectABody(t, r)
		w.Write([]byte(`{"aiRecord":{"aiRecordDetail":{"resultObject":["I'm doing well, ","thanks!"]}}}`))
	})
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"how are you?"}]}`)
	status, text, err := oneminaiChat(context.Background(), "gpt-4o-mini", "1min-key", body)
	if err != nil || status != 200 || text != "I'm doing well, thanks!" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if got["type"] != "UNIFY_CHAT_WITH_AI" || got["model"] != "gpt-4o-mini" {
		t.Fatalf("payload %+v", got)
	}
	promptObject, _ := got["promptObject"].(map[string]any)
	if promptObject["prompt"] != "System: be brief\n\nUser: how are you?" {
		t.Fatalf("prompt %q", promptObject["prompt"])
	}
}

func TestOneminStreamAndError(t *testing.T) {
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "isStreaming=true" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("event: content\ndata: {\"content\":\"Artificial intelligence is\"}\n\n" +
			"event: content\ndata: {\"content\":\" a branch of computer science.\"}\n\n" +
			"event: result\ndata: {\"aiRecord\":{}}\n\n" +
			"event: done\ndata: {\"message\":\"Stream completed\"}\n\n"))
	})
	body := []byte(`{"stream":true,"messages":[{"role":"user","content":"what is AI?"}]}`)
	status, text, err := oneminaiChat(context.Background(), "gpt-4o-mini", "k", body)
	if err != nil || status != 200 || text != "Artificial intelligence is a branch of computer science." {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}

	if status, _, err := oneminaiChat(context.Background(), "gpt-4o-mini", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":{"message":"insufficient credits"}}`))
	})
	status, _, err = oneminaiChat(context.Background(), "gpt-4o-mini", "k", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 403 || err == nil || !strings.Contains(err.Error(), "insufficient credits") {
		t.Fatalf("upstream status %d err %v", status, err)
	}
}

func TestTraeSessionAndPlanItemStream(t *testing.T) {
	var createBody map[string]any
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Cloud-IDE-JWT jwt-token" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Origin") != "https://work.trae.ai" || r.Header.Get("Referer") != "https://work.trae.ai/" {
			t.Errorf("origin %q referer %q", r.Header.Get("Origin"), r.Header.Get("Referer"))
		}
		if r.Header.Get("X-Trae-Client-Type") != "web" {
			t.Errorf("client type %q", r.Header.Get("X-Trae-Client-Type"))
		}
		switch {
		case r.URL.Path == "/api/remote/v1/chat_sessions" && r.Method == http.MethodPost:
			createBody = suspectABody(t, r)
			w.Write([]byte(`{"code":0,"data":{"chat_session_id":"sess1","message_id":"msg1"}}`))
		case r.URL.Path == "/api/remote/v1/chat_sessions/sess1/events":
			if r.URL.Query().Get("reply_to_message_id") != "msg1" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("event: metadata\ndata: {\"message_id\":\"m\"}\n\n" +
				"event: plan_item\ndata: {\"id\":\"p1\",\"thought\":\"Par\"}\n\n" +
				"event: plan_item\ndata: {\"id\":\"p1\",\"thought\":\"Paris\"}\n\n" +
				"event: plan_item\ndata: {\"id\":\"p2\",\"thought\":\"\"}\n\n" +
				"event: token_usage\ndata: {\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}\n\n" +
				"event: done\ndata: {\"status\":\"completed\"}\n\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	secret := `{"access_token":"jwt-token","web_id":"web-1","biz_user_id":"biz-1","region":"US-East"}`
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"capital of France?"}]}`)
	status, text, err := traeChat(context.Background(), "gpt-5.2", secret, body)
	if err != nil || status != 200 || text != "Paris" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if createBody["mode"] != "code" || createBody["env"] != "remote" {
		t.Fatalf("create %+v", createBody)
	}
	initial, _ := createBody["initial_message"].(map[string]any)
	if initial["model_name"] != "gpt-5.2" || initial["model_selection_strategy"] != "manual" || initial["agent_type"] != "solo_agent_remote" {
		t.Fatalf("initial %+v", initial)
	}
	query, _ := initial["query"].(string)
	if !strings.Contains(query, "[System]\\nbe brief") || !strings.Contains(query, "capital of France?") {
		t.Fatalf("query %s", query)
	}
	common, _ := initial["common_params"].(string)
	if !strings.Contains(common, `"web_id":"web-1"`) || !strings.Contains(common, `"biz_user_id":"biz-1"`) || !strings.Contains(common, `"solo_chat_mode":"code"`) {
		t.Fatalf("common_params %s", common)
	}
}

func TestTraeWorkModeAndErrors(t *testing.T) {
	var createBody map[string]any
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("event: error\ndata: {\"code\":4001,\"message\":\"config item is empty\"}\n\n"))
			return
		}
		createBody = suspectABody(t, r)
		w.Write([]byte(`{"code":0,"data":{"chat_session_id":"s","message_id":"m"}}`))
	})
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	status, _, err := traeChat(context.Background(), "work", "jwt-token", body)
	if status != 502 || err == nil || !strings.Contains(err.Error(), "4001") || !strings.Contains(err.Error(), "config item is empty") {
		t.Fatalf("error event status %d err %v", status, err)
	}
	if createBody["mode"] != "work" {
		t.Fatalf("create %+v", createBody)
	}
	initial, _ := createBody["initial_message"].(map[string]any)
	if initial["model_name"] != "" || initial["model_selection_strategy"] != "auto" {
		t.Fatalf("initial %+v", initial)
	}

	if status, _, err := traeChat(context.Background(), "auto", "", body); status != 401 || err == nil || !strings.Contains(err.Error(), "Cloud-IDE-JWT") {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	suspectAServe(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"token expired"}`))
	})
	status, _, err = traeChat(context.Background(), "auto", "stale-jwt", body)
	if status != 401 || err == nil || !strings.Contains(err.Error(), "token expired") {
		t.Fatalf("upstream status %d err %v", status, err)
	}
}
