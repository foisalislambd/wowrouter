package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/provider/openai"
	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestPrepareCodexResponsesAndCustomHeaders(t *testing.T) {
	server := &Server{OpenAI: openai.NewClient()}
	route := store.Route{
		BaseURL: "https://chatgpt.com/backend-api/codex",
		APIKey:  `{"access_token":"tok","account_id":"acct-1"}`,
		Model: store.Model{
			ProviderSlug: "codex",
			UpstreamID:   "gpt-6-astra",
		},
		CustomHeaders: map[string]string{"X-Debug": "1"},
	}
	endpoint, body, header, _, responses, err := server.prepareOpenAI(context.Background(), route, []byte(`{"model":"codex/gpt-6-astra","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !responses || endpoint != "https://chatgpt.com/backend-api/codex/responses" {
		t.Fatalf("endpoint %s responses %v", endpoint, responses)
	}
	if header.Get("chatgpt-account-id") != "acct-1" {
		t.Fatal(header.Get("chatgpt-account-id"))
	}
	if header.Get("Authorization") != "Bearer tok" {
		t.Fatal(header.Get("Authorization"))
	}
	if header.Get("X-Debug") != "1" || header.Get("Openai-Beta") == "" {
		t.Fatalf("%v", header)
	}
	if !strings.Contains(string(body), `"input"`) {
		t.Fatal(string(body))
	}
}

func TestEmbeddingsForwardsToProvider(t *testing.T) {
	var path, auth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[0.1]}]}`)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	base := upstream.URL + "/v1"
	enabled := true
	apiKey := "sk-embed"
	headers := map[string]string{"X-Title": "WowRouter"}
	if _, err := db.UpdateProvider("openai", store.ProviderUpdate{BaseURL: &base, APIKey: &apiKey, Enabled: &enabled, CustomHeaders: &headers}); err != nil {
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
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"model":"gpt-6-luna","input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+created.Secret)
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if path != "/v1/embeddings" || auth != "Bearer sk-embed" {
		t.Fatalf("path %s auth %s", path, auth)
	}
}
