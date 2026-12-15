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

func TestRemoteTunnelAndSyncRequirePanelPassword(t *testing.T) {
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

	do := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var req *http.Request
		if body != "" {
			req = jsonRequest(method, path, body)
		} else {
			req = httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1"
			req.RemoteAddr = "127.0.0.1:1234"
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodGet, "/api/remote/status", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"bind":"loopback"`) ||
		!strings.Contains(rec.Body.String(), "cloudflared") {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	// No panel password yet: tunnel and sync refuse.
	for _, tc := range []struct{ path, body string }{
		{"/api/remote/tunnel/cloudflared/start", ""},
		{"/api/remote/sync/export", `{"passphrase":"long enough passphrase"}`},
		{"/api/remote/sync/import", `{"passphrase":"long enough passphrase","bundle":{}}`},
	} {
		rec := do(http.MethodPost, tc.path, tc.body, nil)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "panel password") {
			t.Fatalf("%s without password = %d %s", tc.path, rec.Code, rec.Body.String())
		}
	}

	if err := db.ConfigurePanelAuth(true, "panel-password-1", ""); err != nil {
		t.Fatal(err)
	}
	enabled := true
	providerKey := "sk-test"
	if _, err := db.UpdateProvider("openai", store.ProviderUpdate{APIKey: &providerKey, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gpt-4o-mini", "gpt-4o"} {
		if _, err := db.SetModelActive("openai", model, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SaveFallback("Team", []string{"openai/gpt-4o-mini", "openai/gpt-4o"}); err != nil {
		t.Fatal(err)
	}
	rec = do(http.MethodPost, "/api/session", `{"password":"panel-password-1"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sessionCookie {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("no session cookie")
	}

	// Export, then import into the same store: combo count round-trips and
	// no secret material appears in the bundle envelope.
	rec = do(http.MethodPost, "/api/remote/sync/export", `{"passphrase":"sync passphrase 1"}`, session)
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	var exported struct {
		Bundle json.RawMessage `json:"bundle"`
		Note   string          `json:"note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exported.Bundle), "Team") {
		t.Fatal("bundle envelope leaks plaintext")
	}
	importBody := `{"passphrase":"sync passphrase 1","bundle":` + string(exported.Bundle) + `}`
	rec = do(http.MethodPost, "/api/remote/sync/import", importBody, session)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"combos":1`) {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	wrongBody := `{"passphrase":"wrong passphrase 1","bundle":` + string(exported.Bundle) + `}`
	rec = do(http.MethodPost, "/api/remote/sync/import", wrongBody, session)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong passphrase import = %d %s", rec.Code, rec.Body.String())
	}
	// Unknown tunnel provider is a clear error, not a fake start.
	rec = do(http.MethodPost, "/api/remote/tunnel/bogus/start", "", session)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bogus tunnel = %d %s", rec.Code, rec.Body.String())
	}
}
