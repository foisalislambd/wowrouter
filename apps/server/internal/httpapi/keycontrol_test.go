package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestKeyControlEnforcementAndAPI(t *testing.T) {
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
	handler := New(db, "", "127.0.0.1:8787", dir).Handler()

	// Template + key creation through the panel API.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/key-templates", `{"name":"chat-only","scopes":["chat"],"rpmLimit":10}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("template status %d body %s", rec.Code, rec.Body.String())
	}
	var tpl store.KeyTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &tpl); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, jsonRequest(http.MethodPost, "/api/keys",
		`{"name":"limited","templateId":"`+tpl.ID+`","allowedModels":["openai/*"],"allowedProviders":["openai"]}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("key status %d body %s", rec.Code, rec.Body.String())
	}
	var created store.CreatedKey
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Scopes) != 1 || created.Scopes[0] != "chat" || len(created.AllowedModels) != 1 {
		t.Fatalf("created policy = %+v", created.KeyPolicy)
	}

	auth := func(method, path, body string) *httptest.ResponseRecorder {
		req := jsonRequest(method, path, body)
		req.Header.Set("Authorization", "Bearer "+created.Secret)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	// models scope missing -> 403 insufficient_scope
	if out := auth(http.MethodGet, "/v1/models", ""); out.Code != http.StatusForbidden || !strings.Contains(out.Body.String(), "insufficient_scope") {
		t.Fatalf("models scope status %d body %s", out.Code, out.Body.String())
	}
	// media scope missing -> 403
	if out := auth(http.MethodPost, "/v1/images/generations", `{"model":"openai/gpt-image-1","prompt":"x"}`); out.Code != http.StatusForbidden {
		t.Fatalf("media scope status %d body %s", out.Code, out.Body.String())
	}
	// model outside allow-list -> 403 model_not_allowed (before upstream)
	if out := auth(http.MethodPost, "/v1/chat/completions", `{"model":"anthropic/claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`); out.Code != http.StatusForbidden || !strings.Contains(out.Body.String(), "model_not_allowed") {
		t.Fatalf("model allowlist status %d body %s", out.Code, out.Body.String())
	}
	// Update policy via API, then expiry blocks auth.
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, jsonRequest(http.MethodPut, "/api/keys/"+created.ID, `{"name":"limited","scopes":["chat","models"],"expiresAt":"2000-01-01T00:00:00Z"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status %d body %s", rec.Code, rec.Body.String())
	}
	if out := auth(http.MethodGet, "/v1/models", ""); out.Code != http.StatusUnauthorized || !strings.Contains(out.Body.String(), "key_expired") {
		t.Fatalf("expired status %d body %s", out.Code, out.Body.String())
	}
}
