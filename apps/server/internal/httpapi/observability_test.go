package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func observabilityServer(t *testing.T) (*Server, *store.Store) {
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
	return New(db, "", "127.0.0.1:8787", dir), db
}

func TestLivezAndReadyz(t *testing.T) {
	server, _ := observabilityServer(t)

	live := getJSON(t, server, "/livez")
	if live.Code != http.StatusOK || live.Body.String() != "ok\n" {
		t.Fatalf("livez %d %q", live.Code, live.Body.String())
	}
	ready := getJSON(t, server, "/readyz")
	if ready.Code != http.StatusOK || ready.Body.String() != "ok\n" {
		t.Fatalf("readyz %d %q", ready.Code, ready.Body.String())
	}

	// No store: liveness still passes, readiness fails.
	bare := &Server{}
	rec := httptest.NewRecorder()
	bare.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("livez without store %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	bare.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz without store %d %q", rec.Code, rec.Body.String())
	}
}

func TestReadyzFailsWhenStoreClosed(t *testing.T) {
	server, db := observabilityServer(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ready := getJSON(t, server, "/readyz")
	if ready.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with closed store %d %q", ready.Code, ready.Body.String())
	}
	live := getJSON(t, server, "/livez")
	if live.Code != http.StatusOK {
		t.Fatalf("livez with closed store %d", live.Code)
	}
	// A scrape still succeeds and reports the store as down.
	metrics := getJSON(t, server, "/metrics")
	if metrics.Code != http.StatusOK || !strings.Contains(metrics.Body.String(), "\nwowrouter_store_up 0\n") {
		t.Fatalf("metrics with closed store %d %s", metrics.Code, metrics.Body.String())
	}
}

var metricLine = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*(\{[^}]*\})? [0-9.eE+-]+$`)

func TestMetricsExpositionAndCounters(t *testing.T) {
	server, _ := observabilityServer(t)

	// Drive one request in two route classes before scraping. Each
	// getJSON call builds a fresh Handler(); counters are per Server,
	// so both must show up in the scrape.
	if rec := getJSON(t, server, "/health"); rec.Code != http.StatusOK {
		t.Fatalf("health %d", rec.Code)
	}
	if rec := getJSON(t, server, "/api/overview"); rec.Code != http.StatusOK {
		t.Fatalf("overview %d %s", rec.Code, rec.Body.String())
	}
	// A gateway request without a key is a counted 401.
	if rec := getJSON(t, server, "/v1/models"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("models %d", rec.Code)
	}

	rec := getJSON(t, server, "/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("metrics content type %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# TYPE wowrouter_up gauge\nwowrouter_up 1\n",
		"# TYPE wowrouter_uptime_seconds gauge\n",
		"# TYPE go_goroutines gauge\n",
		"# TYPE go_memstats_alloc_bytes gauge\n",
		"# TYPE go_memstats_sys_bytes gauge\n",
		`wowrouter_go_info{version="go`,
		`wowrouter_http_requests_total{route="observability",method="GET",status="200"} 1`,
		`wowrouter_http_requests_total{route="panel_api",method="GET",status="200"} 1`,
		`wowrouter_http_requests_total{route="gateway",method="GET",status="401"} 1`,
		"# TYPE wowrouter_http_request_duration_seconds histogram\n",
		`wowrouter_http_request_duration_seconds_bucket{route="panel_api",le="+Inf"} 1`,
		`wowrouter_http_request_duration_seconds_count{route="gateway"} 1`,
		// The scrape itself is the one request in flight.
		"wowrouter_http_requests_in_flight 1\n",
		"wowrouter_store_up 1\n",
		"# TYPE wowrouter_providers gauge\n",
		"# TYPE wowrouter_active_models gauge\n",
		"wowrouter_router_keys 0\n",
		"# TYPE wowrouter_providers_enabled gauge\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q\n%s", want, body)
		}
	}
	// Every non-comment line must be a well-formed sample, and every
	// HELP/TYPE pair must precede its samples (spot-checked by the
	// exact strings above).
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if strings.HasPrefix(line, "#") {
			if !strings.HasPrefix(line, "# HELP ") && !strings.HasPrefix(line, "# TYPE ") {
				t.Errorf("bad comment line %q", line)
			}
			continue
		}
		if !metricLine.MatchString(line) {
			t.Errorf("bad metric line %q", line)
		}
	}
	// Uptime is a non-negative number.
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "wowrouter_uptime_seconds ") {
			value, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "wowrouter_uptime_seconds")), 64)
			if err != nil || value < 0 {
				t.Fatalf("uptime line %q err %v", line, err)
			}
		}
	}
	// The scrape itself is counted for the next scrape.
	again := getJSON(t, server, "/metrics").Body.String()
	if !strings.Contains(again, `wowrouter_http_requests_total{route="observability",method="GET",status="200"} 2`) {
		t.Fatalf("second scrape does not count the first\n%s", again)
	}
}

func TestRouteClass(t *testing.T) {
	cases := map[string]string{
		"/metrics":                     "observability",
		"/livez":                       "observability",
		"/readyz":                      "observability",
		"/health":                      "observability",
		"/v1/chat/completions":         "gateway",
		"/v1beta/models/x:generate":    "gateway",
		"/api/providers/openai":        "panel_api",
		"/mcp":                         "mcp",
		"/a2a":                         "agent",
		"/.well-known/agent-card.json": "agent",
		"/oauth/callback":              "oauth",
		"/":                            "panel",
		"/assets/app.js":               "panel",
	}
	for path, want := range cases {
		if got := routeClass(path); got != want {
			t.Errorf("routeClass(%q) = %q, want %q", path, got, want)
		}
	}
	if got := escapeLabelValue("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Errorf("escapeLabelValue = %q", got)
	}
}
