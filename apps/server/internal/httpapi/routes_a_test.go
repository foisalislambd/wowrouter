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

type routesAFixture struct {
	server  *Server
	db      *store.Store
	key     string
	handler http.Handler
}

func newRoutesAFixture(t *testing.T) *routesAFixture {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			if strings.Contains(string(body), `"stream":true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-abc\",\"created\":7,\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"},\"finish_reason\":null}]}\n\n")
				_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-abc\",\"created\":7,\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"},\"finish_reason\":\"stop\"}]}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"chatcmpl-abc","created":7,"choices":[{"index":0,"message":{"role":"assistant","content":"hello legacy"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
		case strings.HasSuffix(r.URL.Path, "/moderations"):
			if r.Header.Get("Authorization") != "Bearer provider-secret" {
				t.Errorf("moderations auth %q", r.Header.Get("Authorization"))
			}
			if !strings.Contains(string(body), `"omni-moderation-latest"`) {
				t.Errorf("moderations body %s", body)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"modr-1","model":"omni-moderation-latest","results":[{"flagged":false,"categories":{"hate":false},"category_scores":{"hate":0.001}}]}`)
		case r.URL.Path == "/search":
			if r.Header.Get("Authorization") != "Bearer tavily-secret" {
				t.Errorf("search auth %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"results":[{"title":"Example","url":"https://example.com","content":"An example result"}]}`)
		case strings.HasPrefix(r.URL.Path, "/v1/echo"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"method": r.Method, "path": r.URL.Path, "query": r.URL.RawQuery,
				"auth": r.Header.Get("Authorization"), "body": string(body),
				"cookie": r.Header.Get("Cookie"),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	secretKey, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), secretKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	enabled := true
	base := upstream.URL + "/v1"
	cred := "provider-" + "secret"
	if _, err := db.UpdateProvider("openai", store.ProviderUpdate{BaseURL: &base, APIKey: &cred, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetModelActive("openai", "gpt-6-luna", true); err != nil {
		t.Fatal(err)
	}
	created, err := db.CreateRouterKey("test")
	if err != nil {
		t.Fatal(err)
	}
	server := New(db, "", "127.0.0.1:8787", dir)
	return &routesAFixture{server: server, db: db, key: created.Secret, handler: server.Handler()}
}

func (f *routesAFixture) upstreamURL() string {
	// Recovered from the openai provider base URL (upstream + "/v1").
	base, _, _, _, err := f.db.ProviderSecret("openai")
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(base, "/v1")
}

func (f *routesAFixture) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestRoutesACompletions(t *testing.T) {
	f := newRoutesAFixture(t)
	rec := f.do(t, http.MethodPost, "/v1/completions", `{"model":"openai/gpt-6-luna","prompt":"Say hello"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Choices []struct {
			Text         string `json:"text"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]int `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Object != "text_completion" || out.ID != "cmpl-abc" || len(out.Choices) != 1 ||
		out.Choices[0].Text != "hello legacy" || out.Usage["total_tokens"] != 5 {
		t.Fatalf("unexpected completion %+v", out)
	}

	stream := f.do(t, http.MethodPost, "/v1/completions", `{"model":"openai/gpt-6-luna","prompt":"Say hello","stream":true}`)
	if stream.Code != http.StatusOK || !strings.Contains(stream.Header().Get("Content-Type"), "event-stream") {
		t.Fatalf("stream status %d headers %v body %s", stream.Code, stream.Header(), stream.Body.String())
	}
	body := stream.Body.String()
	if !strings.Contains(body, `"object":"text_completion"`) || !strings.Contains(body, `"text":"Hel"`) ||
		!strings.Contains(body, `"text":"lo"`) || !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("stream body %s", body)
	}

	bad := f.do(t, http.MethodPost, "/v1/completions", `{"model":"openai/gpt-6-luna","prompt":[1,2,3]}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("token prompt status %d body %s", bad.Code, bad.Body.String())
	}
}

func TestRoutesAModerationsAndSearch(t *testing.T) {
	f := newRoutesAFixture(t)

	// No search provider configured yet: clear 501, no fabricated results.
	rec := f.do(t, http.MethodPost, "/v1/search", `{"query":"wowrouter"}`)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "tavily-search") {
		t.Fatalf("search unconfigured status %d body %s", rec.Code, rec.Body.String())
	}
	// Explicitly named but unconfigured moderation provider: clear error.
	rec = f.do(t, http.MethodPost, "/v1/moderations", `{"model":"mistral/mistral-moderation-latest","input":"hello"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "mistral") {
		t.Fatalf("moderations unconfigured status %d body %s", rec.Code, rec.Body.String())
	}

	rec = f.do(t, http.MethodPost, "/v1/moderations", `{"input":"hello there"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"flagged":false`) {
		t.Fatalf("moderations status %d body %s", rec.Code, rec.Body.String())
	}

	enabled := true
	base := f.upstreamURL()
	cred := "tavily-" + "secret"
	if _, err := f.db.UpdateProvider("tavily-search", store.ProviderUpdate{BaseURL: &base, APIKey: &cred, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	rec = f.do(t, http.MethodPost, "/v1/search", `{"query":"wowrouter"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status %d body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Provider string `json:"provider"`
		Results  []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Provider != "tavily-search" || len(out.Results) != 1 || out.Results[0].URL != "https://example.com" {
		t.Fatalf("unexpected search %+v", out)
	}
}

func TestRoutesAModelRetrieve(t *testing.T) {
	f := newRoutesAFixture(t)
	rec := f.do(t, http.MethodGet, "/v1/models/openai/gpt-6-luna", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"owned_by":"openai"`) {
		t.Fatalf("model status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodGet, "/v1/models/nope/nothing", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown model status %d body %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/models/openai/gpt-6-luna", nil)
	unauth := httptest.NewRecorder()
	f.handler.ServeHTTP(unauth, req)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", unauth.Code)
	}
}

func TestRoutesAResponsesStore(t *testing.T) {
	f := newRoutesAFixture(t)
	rec := f.do(t, http.MethodPost, "/v1/responses", `{"model":"openai/gpt-6-luna","input":"hi there"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create status %d body %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" || created.ID == "resp_wowrouter" {
		t.Fatalf("created %+v err %v body %s", created, err, rec.Body.String())
	}

	rec = f.do(t, http.MethodGet, "/v1/responses/"+created.ID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello legacy") {
		t.Fatalf("get status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodGet, "/v1/responses/"+created.ID+"/input_items", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hi there") {
		t.Fatalf("input_items status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodPost, "/v1/responses/"+created.ID+"/cancel", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("cancel completed status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodDelete, "/v1/responses/"+created.ID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("delete status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodGet, "/v1/responses/"+created.ID, "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "in memory") {
		t.Fatalf("get deleted status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodGet, "/v1/responses/resp_unknown", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get unknown status %d", rec.Code)
	}
}

func TestRoutesABatchesListCancel(t *testing.T) {
	f := newRoutesAFixture(t)
	job, err := f.db.CreateBatch("file_input", "/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.db.CreateBatch("file_input", "/v1/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.FinishBatch(done.ID, "completed", "", "", `{"total":1,"completed":1,"failed":0}`); err != nil {
		t.Fatal(err)
	}

	rec := f.do(t, http.MethodGet, "/v1/batches", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), job.ID) || !strings.Contains(rec.Body.String(), done.ID) {
		t.Fatalf("list status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodPost, "/v1/batches/"+job.ID+"/cancel", `{}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodPost, "/v1/batches/"+done.ID+"/cancel", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("cancel completed status %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.do(t, http.MethodPost, "/v1/batches/batch_unknown/cancel", `{}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cancel unknown status %d", rec.Code)
	}
}

func TestRoutesAProviderPassthrough(t *testing.T) {
	f := newRoutesAFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/providers/openai/echo?x=1", strings.NewReader(`{"ping":true}`))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Cookie", "session=gateway-cookie")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("passthrough status %d body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Query  string `json:"query"`
		Auth   string `json:"auth"`
		Body   string `json:"body"`
		Cookie string `json:"cookie"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Method != http.MethodPost || out.Path != "/v1/echo" || out.Query != "x=1" ||
		out.Auth != "Bearer provider-secret" || out.Cookie != "" || !strings.Contains(out.Body, "ping") {
		t.Fatalf("unexpected passthrough %+v", out)
	}
	if strings.Contains(rec.Body.String(), f.key) {
		t.Fatal("gateway key leaked upstream")
	}

	rec = f.do(t, http.MethodGet, "/v1/providers/not-a-provider/echo", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider status %d body %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/providers/openai/echo", nil)
	unauth := httptest.NewRecorder()
	f.handler.ServeHTTP(unauth, req)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth passthrough status %d", unauth.Code)
	}
	// A suffix must not be able to escape to another host or above the base.
	if _, err := passthroughTarget("https://api.openai.com/v1", "../secret", ""); err == nil {
		t.Fatal("expected .. suffix to be rejected")
	}
	target, err := passthroughTarget("https://api.openai.com/v1", "models/gpt-6-luna", "")
	if err != nil || target != "https://api.openai.com/v1/models/gpt-6-luna" {
		t.Fatalf("target %q err %v", target, err)
	}
}
