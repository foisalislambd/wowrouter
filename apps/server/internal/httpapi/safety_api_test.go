package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func TestSafetyFeaturesOffByDefaultAndPanelProtected(t *testing.T) {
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

	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var req *http.Request
		if body != "" {
			req = jsonRequest(method, path, body)
		} else {
			req = httptest.NewRequest(method, path, nil)
		}
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Settings show everything off with warnings.
	rec := do(http.MethodGet, "/api/safety/settings", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mitmEnabled":false`) ||
		!strings.Contains(rec.Body.String(), "warnings") {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body.String())
	}
	// Every feature endpoint refuses while off.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/safety/mitm/start", ""},
		{http.MethodGet, "/api/safety/mitm/ca", ""},
		{http.MethodGet, "/api/safety/relay?url=https://example.com", ""},
		{http.MethodPost, "/api/safety/plugins/x/run", `{"input":null}`},
		{http.MethodPost, "/api/safety/shell/run", `{"binary":"/bin/echo","args":["hi"],"confirmed":true}`},
		{http.MethodGet, "/api/safety/radar", ""},
		{http.MethodPost, "/api/safety/radar/share", ""},
	} {
		if rec := do(tc.method, tc.path, tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s while off = %d, want 403 (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Shell preview works while off but reports not allowed.
	rec = do(http.MethodPost, "/api/safety/shell/preview", `{"binary":"/bin/echo","args":["hi there"]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"allowed":false`) {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body.String())
	}

	// Enabling shell + allow-listing echo lets a confirmed run through;
	// unconfirmed is refused with the exact command.
	rec = do(http.MethodPut, "/api/safety/settings",
		`{"shellEnabled":true,"shellAllowBinaries":["/bin/echo"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save settings = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/safety/shell/run", `{"binary":"/bin/echo","args":["hi"]}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "/bin/echo hi") {
		t.Fatalf("unconfirmed run = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/safety/shell/run",
		`{"binary":"/bin/echo","args":["hi"],"confirmed":true}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stdout":"hi\n"`) {
		t.Fatalf("confirmed run = %d %s", rec.Code, rec.Body.String())
	}

	// With the panel password on, safety routes require the session.
	rec = do(http.MethodPut, "/api/settings/auth", `{"enabled":true,"password":"local-pass"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable panel auth = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/safety/settings", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("safety settings without session = %d, want 401", rec.Code)
	}
}
