package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func nodeTestServer(t *testing.T) (*Server, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	created, err := db.CreateRouterKey("test")
	if err != nil {
		t.Fatal(err)
	}
	return New(db, "", "127.0.0.1:8787", dir), db, created.Secret
}

func panelCall(server *Server, method, path, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "127.0.0.1"
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	return rec
}

func TestProviderNodeOpenAIEndToEnd(t *testing.T) {
	var chatAuth, chatModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer "+"sk-"+"fake-1234" {
				t.Errorf("models auth = %q", r.Header.Get("Authorization"))
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"fake-1"},{"id":"fake-2"}]}`))
		case "/v1/chat/completions":
			chatAuth = r.Header.Get("Authorization")
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			chatModel = body.Model
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok from fake"}}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	server, _, routerSecret := nodeTestServer(t)

	created := panelCall(server, http.MethodPost, "/api/provider-nodes",
		`{"name":"Fake Box","slug":"fake-box","protocol":"openai","baseUrl":"`+upstream.URL+`/v1","apiKey":"sk-fake-1234","models":["fake-1"]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	if strings.Contains(created.Body.String(), "sk-fake-1234") {
		t.Fatalf("key leaked: %s", created.Body.String())
	}
	var node store.ProviderNode
	if err := json.Unmarshal(created.Body.Bytes(), &node); err != nil || node.ID == "" || !node.HasAPIKey {
		t.Fatalf("node = %+v err=%v", node, err)
	}

	// Unknown fields are rejected, house style.
	bad := panelCall(server, http.MethodPost, "/api/provider-nodes",
		`{"name":"X","baseUrl":"https://api.example.com/v1","surprise":true}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown field %d %s", bad.Code, bad.Body.String())
	}
	// Catalog slug collision is a clear 400.
	collide := panelCall(server, http.MethodPost, "/api/provider-nodes",
		`{"name":"X","slug":"openai","baseUrl":"https://api.example.com/v1"}`)
	if collide.Code != http.StatusBadRequest || !strings.Contains(collide.Body.String(), "already used") {
		t.Fatalf("collision %d %s", collide.Code, collide.Body.String())
	}

	list := panelCall(server, http.MethodGet, "/api/provider-nodes", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"slug":"fake-box"`) {
		t.Fatalf("list %d %s", list.Code, list.Body.String())
	}
	providers := panelCall(server, http.MethodGet, "/api/providers?q=fake-box", "")
	if providers.Code != http.StatusOK || !strings.Contains(providers.Body.String(), `"custom":true`) {
		t.Fatalf("providers %d %s", providers.Code, providers.Body.String())
	}

	// Test connection sends a chat ping and shows the reply.
	test := panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/test", `{}`)
	if test.Code != http.StatusOK || !strings.Contains(test.Body.String(), "ok from fake") ||
		!strings.Contains(test.Body.String(), `"latencyMs"`) {
		t.Fatalf("test %d %s", test.Code, test.Body.String())
	}
	if chatAuth != "Bearer "+"sk-"+"fake-1234" || chatModel != "fake-1" {
		t.Fatalf("upstream saw auth=%q model=%q", chatAuth, chatModel)
	}

	// Discover merges upstream models into the node.
	discover := panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/models/discover", "")
	if discover.Code != http.StatusOK || !strings.Contains(discover.Body.String(), "fake-2") {
		t.Fatalf("discover %d %s", discover.Code, discover.Body.String())
	}
	got := panelCall(server, http.MethodGet, "/api/provider-nodes/"+node.ID, "")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "fake-2") {
		t.Fatalf("get after discover %d %s", got.Code, got.Body.String())
	}

	// /v1/models lists the node models; chat routes slug/model upstream
	// with the model id rewritten.
	modelsReq := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	modelsReq.Header.Set("Authorization", "Bearer "+routerSecret)
	modelsRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(modelsRec, modelsReq)
	if modelsRec.Code != http.StatusOK || !strings.Contains(modelsRec.Body.String(), "fake-box/fake-2") {
		t.Fatalf("v1 models %d %s", modelsRec.Code, modelsRec.Body.String())
	}
	chat := postChat(server, routerSecret, `{"model":"fake-box/fake-2","messages":[{"role":"user","content":"hi"}]}`)
	if chat.Code != http.StatusOK || !strings.Contains(chat.Body.String(), "ok from fake") {
		t.Fatalf("chat %d %s", chat.Code, chat.Body.String())
	}
	if chatModel != "fake-2" {
		t.Fatalf("upstream model = %q, want fake-2", chatModel)
	}

	// Update (disable) then delete.
	updated := panelCall(server, http.MethodPut, "/api/provider-nodes/"+node.ID, `{"enabled":false}`)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"enabled":false`) {
		t.Fatalf("update %d %s", updated.Code, updated.Body.String())
	}
	chat = postChat(server, routerSecret, `{"model":"fake-box/fake-2","messages":[{"role":"user","content":"hi"}]}`)
	if chat.Code == http.StatusOK {
		t.Fatalf("disabled node still chatted: %s", chat.Body.String())
	}
	deleted := panelCall(server, http.MethodDelete, "/api/provider-nodes/"+node.ID, "")
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete %d %s", deleted.Code, deleted.Body.String())
	}
	missing := panelCall(server, http.MethodGet, "/api/provider-nodes/"+node.ID, "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("get deleted %d %s", missing.Code, missing.Body.String())
	}
}

func TestProviderNodeAnthropicEndToEnd(t *testing.T) {
	var messagesKey, messagesVersion, messagesModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Header.Get("x-api-key") != "sk-ant-fake" {
				t.Errorf("models x-api-key = %q", r.Header.Get("x-api-key"))
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-fake-1"}],"has_more":false}`))
		case "/v1/messages":
			messagesKey = r.Header.Get("x-api-key")
			messagesVersion = r.Header.Get("anthropic-version")
			var body struct {
				Model     string `json:"model"`
				MaxTokens int    `json:"max_tokens"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			messagesModel = body.Model
			if body.MaxTokens == 0 {
				t.Errorf("anthropic ping missing max_tokens")
			}
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok from claude-fake"}],"usage":{"input_tokens":2,"output_tokens":3}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	server, _, routerSecret := nodeTestServer(t)

	// No models yet: Test connection falls back to listing upstream
	// models, Discover then saves them.
	created := panelCall(server, http.MethodPost, "/api/provider-nodes",
		`{"name":"Claude-ish","slug":"claude-ish","protocol":"anthropic","baseUrl":"`+upstream.URL+`","apiKey":"sk-ant-fake"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var node store.ProviderNode
	if err := json.Unmarshal(created.Body.Bytes(), &node); err != nil {
		t.Fatal(err)
	}
	test := panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/test", `{}`)
	if test.Code != http.StatusOK || !strings.Contains(test.Body.String(), "claude-fake-1") {
		t.Fatalf("test list %d %s", test.Code, test.Body.String())
	}
	discover := panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/models/discover", "")
	if discover.Code != http.StatusOK || !strings.Contains(discover.Body.String(), "claude-fake-1") {
		t.Fatalf("discover %d %s", discover.Code, discover.Body.String())
	}
	test = panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/test", `{}`)
	if test.Code != http.StatusOK || !strings.Contains(test.Body.String(), "ok from claude-fake") {
		t.Fatalf("test ping %d %s", test.Code, test.Body.String())
	}
	if messagesKey != "sk-ant-fake" || messagesVersion != "2023-06-01" || messagesModel != "claude-fake-1" {
		t.Fatalf("upstream saw key=%q version=%q model=%q", messagesKey, messagesVersion, messagesModel)
	}
	chat := postChat(server, routerSecret, `{"model":"claude-ish/claude-fake-1","messages":[{"role":"user","content":"hi"}]}`)
	if chat.Code != http.StatusOK || !strings.Contains(chat.Body.String(), "ok from claude-fake") {
		t.Fatalf("chat %d %s", chat.Code, chat.Body.String())
	}
}

func TestProviderNodeTestUpstreamError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
	}))
	defer upstream.Close()
	server, _, _ := nodeTestServer(t)
	created := panelCall(server, http.MethodPost, "/api/provider-nodes",
		`{"name":"Broken","slug":"broken","protocol":"openai","baseUrl":"`+upstream.URL+`/v1","apiKey":"sk-nope","models":["m1"]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body.String())
	}
	var node store.ProviderNode
	if err := json.Unmarshal(created.Body.Bytes(), &node); err != nil {
		t.Fatal(err)
	}
	test := panelCall(server, http.MethodPost, "/api/provider-nodes/"+node.ID+"/test", `{}`)
	if test.Code != http.StatusBadGateway || !strings.Contains(test.Body.String(), "bad key") {
		t.Fatalf("test error %d %s", test.Code, test.Body.String())
	}
	missing := panelCall(server, http.MethodPost, "/api/provider-nodes/node-nope/test", `{}`)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("test missing %d %s", missing.Code, missing.Body.String())
	}
}
