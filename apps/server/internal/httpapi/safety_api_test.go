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

	var session *http.Cookie
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var req *http.Request
		if body != "" {
			req = jsonRequest(method, path, body)
		} else {
			req = httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1"
			req.RemoteAddr = "127.0.0.1:1234"
		}
		if session != nil {
			req.AddCookie(session)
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

	// Dangerous features stay off until a panel password exists.
	rec = do(http.MethodPut, "/api/safety/settings",
		`{"shellEnabled":true,"shellAllowBinaries":["/bin/echo"]}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "panel password") {
		t.Fatalf("shell without password = %d %s", rec.Code, rec.Body.String())
	}

	// A DNS-rebinding host cannot change settings even before the password is on.
	rebinding := jsonRequest(http.MethodPut, "/api/safety/settings", `{"shellEnabled":true}`)
	rebinding.Host = "127.0.0.1.attacker.example"
	rebinding.RemoteAddr = "127.0.0.1:9"
	refused := httptest.NewRecorder()
	handler.ServeHTTP(refused, rebinding)
	if refused.Code != http.StatusForbidden {
		t.Fatalf("dns rebinding = %d %s", refused.Code, refused.Body.String())
	}
	cross := jsonRequest(http.MethodPut, "/api/safety/settings", `{"mitmEnabled":true}`)
	cross.Header.Set("Origin", "http://evil.example")
	crossSite := httptest.NewRecorder()
	handler.ServeHTTP(crossSite, cross)
	if crossSite.Code != http.StatusForbidden {
		t.Fatalf("cross origin = %d %s", crossSite.Code, crossSite.Body.String())
	}

	auth := do(http.MethodPut, "/api/settings/auth", `{"enabled":true,"password":"local-pass"}`)
	if auth.Code != http.StatusOK {
		t.Fatalf("enable panel auth = %d %s", auth.Code, auth.Body.String())
	}
	for _, cookie := range auth.Result().Cookies() {
		if cookie.Name == sessionCookie {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("enabling the panel password did not set a session")
	}

	// Enabling shell + allow-listing echo issues a one-time token.
	// A client-supplied confirmed flag is not a confirmation.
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
	if rec.Code == http.StatusOK {
		t.Fatalf("client confirmed flag ran the shell: %s", rec.Body.String())
	}
	preview := do(http.MethodPost, "/api/safety/shell/preview", `{"binary":"/bin/echo","args":["hi"]}`)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "confirmationToken") {
		t.Fatalf("preview = %d %s", preview.Code, preview.Body.String())
	}
	var issued struct {
		ConfirmationToken string `json:"confirmationToken"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &issued); err != nil || issued.ConfirmationToken == "" {
		t.Fatalf("token parse %v %s", err, preview.Body.String())
	}
	rec = do(http.MethodPost, "/api/safety/shell/run",
		`{"binary":"/bin/echo","args":["hi"],"confirmationToken":"`+issued.ConfirmationToken+`"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stdout":"hi\n"`) {
		t.Fatalf("token run = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/safety/shell/run",
		`{"binary":"/bin/echo","args":["hi"],"confirmationToken":"`+issued.ConfirmationToken+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reused token = %d %s", rec.Code, rec.Body.String())
	}

	// A new request without the session is refused.
	session = nil
	rec = do(http.MethodGet, "/api/safety/settings", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("safety settings without session = %d, want 401", rec.Code)
	}
}
