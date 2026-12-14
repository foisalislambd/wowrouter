package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

// routingTestServer builds a server with only the routing routes mounted
// (lead mounts them in Handler; allowPanel wrapping is covered there).
func routingTestServer(t *testing.T) (*Server, http.Handler) {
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
	server := New(db, "", "127.0.0.1:8787", dir)
	mux := http.NewServeMux()
	server.routingRoutes(mux)
	return server, mux
}

func TestRoutingAPISettingsPoolsOverrides(t *testing.T) {
	_, handler := routingTestServer(t)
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
		handler.ServeHTTP(rec, req)
		return rec
	}
	rec := do(http.MethodGet, "/api/routing/settings", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"strictZeroCost":false`) ||
		!strings.Contains(rec.Body.String(), `"effectiveStrictZeroCost":false`) {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/routing/settings",
		`{"strictZeroCost":true,"sessionAffinity":true,"affinityTtlSeconds":600,"defaultSessionPool":"","rules":[{"when":{"queryContains":"code"},"prefer":"fastest"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"effectiveStrictZeroCost":true`) {
		t.Fatalf("save settings = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/routing/admission",
		`{"enabled":true,"interactive":2,"batch":1,"background":1,"total":2,"queueWaitMs":5000}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) ||
		!strings.Contains(rec.Body.String(), `"running"`) {
		t.Fatalf("admission = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/routing/pools/sessions",
		`{"kind":"session","members":["s1","s2"],"strategy":"least-used"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"sessions"`) {
		t.Fatalf("pool save = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/routing/pools/sessions/select", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"member":"s1"`) {
		t.Fatalf("pool select = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/api/routing/pools/missing/select", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("missing pool select = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/routing/capability-overrides/openai/gpt-4o",
		`{"context":123000,"inputPrice":0,"tools":true}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"openai/gpt-4o"`) {
		t.Fatalf("override save = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodDelete, "/api/routing/capability-overrides/openai/gpt-4o", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "gpt-4o") {
		t.Fatalf("override delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodDelete, "/api/routing/pools/sessions", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "sessions") {
		t.Fatalf("pool delete = %d %s", rec.Code, rec.Body.String())
	}
	// Unknown fields are rejected by readJSON.
	rec = do(http.MethodPut, "/api/routing/settings", `{"bogus":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAcquireAdmissionAndHeaders(t *testing.T) {
	server, _ := routingTestServer(t)
	// Off by default: immediate.
	release, err := server.AcquireAdmission(context.Background(), "batch")
	if err != nil {
		t.Fatal(err)
	}
	release()
	cfg, err := server.Store.RoutingSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Admission.Enabled = true
	cfg.Admission.Interactive = 1
	cfg.Admission.Batch = 1
	cfg.Admission.Background = 1
	cfg.Admission.Total = 1
	cfg.Admission.QueueWaitMS = 50
	if _, err := server.Store.SaveRoutingSettings(cfg); err != nil {
		t.Fatal(err)
	}
	release, err = server.AcquireAdmission(context.Background(), "interactive")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := server.AcquireAdmission(context.Background(), "background"); err == nil {
		t.Fatal("second acquire should time out in the queue")
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("queue wait was not applied")
	}
	release()

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Header.Set("X-WowRouter-Lane", "batch")
	req.Header.Set("X-WowRouter-Session", "sess-9")
	if AdmissionLane(req) != "batch" || RoutingSessionID(req, "user-1") != "sess-9" {
		t.Fatal("header helpers wrong")
	}
	req.Header.Del("X-WowRouter-Session")
	if RoutingSessionID(req, "user-1") != "user-1" {
		t.Fatal("session fallback to body user wrong")
	}
}
