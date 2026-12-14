package safety

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

// Audit expansion: relay allow-list shapes, radar levels/badges, share
// payload, and shell preview/exit-code behaviour.

func TestAuditAllowedHostShapes(t *testing.T) {
	cases := []struct {
		allow []string
		host  string
		want  bool
	}{
		{nil, "example.com", false}, // empty list allows nothing
		{[]string{"example.com"}, "example.com", true},
		{[]string{"example.com"}, "example.com:8443", true}, // bare host, any port
		{[]string{"example.com:8443"}, "example.com:8443", true},
		{[]string{"example.com:8443"}, "example.com:443", false},
		{[]string{"EXAMPLE.com"}, "Example.COM", true},
		{[]string{"*.example.com"}, "api.example.com", true},
		{[]string{"*.example.com"}, "deep.api.example.com", true},
		{[]string{"*.example.com"}, "example.com", false}, // wildcard needs a label
		{[]string{"*.example.com"}, "badexample.com", false},
		{[]string{"", "  "}, "example.com", false},
		{[]string{"example.com"}, "example.com.evil.test", false},
	}
	for _, tc := range cases {
		if got := AllowedHost(tc.allow, tc.host); got != tc.want {
			t.Errorf("AllowedHost(%v, %q) = %v, want %v", tc.allow, tc.host, got, tc.want)
		}
	}
}

type auditRoundTripper struct {
	seenCookie string
	seenHost   string
}

func (rt *auditRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.seenCookie = r.Header.Get("Cookie")
	rt.seenHost = r.Host
	return &http.Response{
		StatusCode: http.StatusTeapot,
		Header:     http.Header{"X-Upstream": []string{"yes"}},
		Body:       io.NopCloser(strings.NewReader("relayed")),
	}, nil
}

func TestAuditRelayHandler(t *testing.T) {
	rt := &auditRoundTripper{}
	handler := RelayHandler([]string{"upstream.test"}, rt)

	// Happy path: status/body pass through, panel cookie never leaks.
	req := httptest.NewRequest(http.MethodGet, "/relay?url=https://upstream.test/path", nil)
	req.Header.Set("Cookie", "wowrouter_session=secret")
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusTeapot || rec.Body.String() != "relayed" {
		t.Errorf("relay = %d %q", rec.Code, rec.Body.String())
	}
	if rt.seenCookie != "" {
		t.Error("panel session cookie leaked upstream")
	}

	for name, rawURL := range map[string]string{
		"missing url":      "/relay",
		"non-http scheme":  "/relay?url=ftp://upstream.test/x",
		"embedded creds":   "/relay?url=https://user:pass@upstream.test/x",
		"not allow-listed": "/relay?url=https://evil.test/x",
		"relative url":     "/relay?url=/just/a/path",
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, rawURL, nil))
		want := http.StatusBadRequest
		if name == "not allow-listed" {
			want = http.StatusForbidden
		}
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d (%s)", name, rec.Code, want, rec.Body.String())
		}
	}
}

func TestAuditComputeRadarLevelsAndBadges(t *testing.T) {
	empty := ComputeRadar(nil)
	if empty.Level != 1 || empty.LevelName != "Starter" || empty.NextLevelAt != 100 ||
		len(empty.Models) != 0 || len(empty.Badges) != 0 {
		t.Errorf("empty radar = %+v", empty)
	}

	rows := []UsageStat{
		{ModelID: "b/model", Requests: 600, Errors: 2, PromptTokens: 400_000, CompletionTokens: 100_000, CostUSD: 1.5},
		{ModelID: "a/model", Requests: 600, Errors: 2, PromptTokens: 400_000, CompletionTokens: 100_000, CostUSD: 2.5},
		{ModelID: "c/model", Requests: 10},
		{ModelID: "d/model", Requests: 10},
		{ModelID: "e/model", Requests: 10},
	}
	radar := ComputeRadar(rows)
	// Tie on requests breaks by model id.
	if radar.Models[0].ModelID != "a/model" || radar.Models[1].ModelID != "b/model" {
		t.Errorf("leaderboard order = %+v", radar.Models[:2])
	}
	if radar.TotalRequests != 1230 || radar.TotalTokens != 1_000_000 || radar.TotalCostUSD != 4 {
		t.Errorf("totals = %+v", radar)
	}
	if radar.LevelName != "Power user" || radar.NextLevelAt != 10000 {
		t.Errorf("level = %d %q next %d", radar.Level, radar.LevelName, radar.NextLevelAt)
	}
	joined := strings.Join(radar.Badges, "|")
	for _, badge := range []string{"Model explorer", "Million tokens", "Reliable"} {
		if !strings.Contains(joined, badge) {
			t.Errorf("badge %q missing from %q", badge, joined)
		}
	}

	// Error-heavy usage earns no reliability badge; max level has no next.
	noisy := ComputeRadar([]UsageStat{{ModelID: "x", Requests: 200_000, Errors: 50_000}})
	if noisy.LevelName != "Gateway legend" || noisy.NextLevelAt != 0 {
		t.Errorf("max level = %+v", noisy)
	}
	if strings.Contains(strings.Join(noisy.Badges, "|"), "Reliable") {
		t.Errorf("noisy usage got reliability badge: %v", noisy.Badges)
	}
}

func TestAuditShareRadar(t *testing.T) {
	if err := ShareRadar(context.Background(), "", Radar{}); err == nil {
		t.Error("empty share URL accepted")
	}

	var payload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	radar := ComputeRadar([]UsageStat{{ModelID: "secret/model", Requests: 5}})
	if err := ShareRadar(context.Background(), server.URL, radar); err != nil {
		t.Fatal(err)
	}
	if payload["source"] != "wowrouter" || payload["totalRequests"] != float64(5) {
		t.Errorf("share payload = %v", payload)
	}
	if _, leaked := payload["models"]; leaked {
		t.Error("share payload includes per-model detail")
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()
	if err := ShareRadar(context.Background(), failing.URL, radar); err == nil {
		t.Error("non-2xx share endpoint accepted")
	}
}

func TestAuditShellPreviewAndExitCodes(t *testing.T) {
	preview := ShellPreview("/bin/echo", []string{"plain", "two words", "it's", "$HOME", ""})
	for _, want := range []string{"/bin/echo", "plain", "'two words'", `'\''`, "'$HOME'", "''"} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview %q missing %q", preview, want)
		}
	}

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on this machine")
	}
	// Nonzero exit is a result, not an error.
	result, err := RunShell(context.Background(), []string{sh}, sh,
		[]string{"-c", "echo out; echo err >&2; exit 3"}, 10)
	if err != nil || result.ExitCode != 3 ||
		!strings.Contains(result.Stdout, "out") || !strings.Contains(result.Stderr, "err") {
		t.Errorf("run = %+v, %v", result, err)
	}
	// Relative paths and unlisted binaries are refused before exec.
	if _, err := RunShell(context.Background(), []string{sh}, "sh", nil, 10); err == nil {
		t.Error("relative binary accepted")
	}
	if _, err := RunShell(context.Background(), nil, sh, nil, 10); err == nil {
		t.Error("unlisted binary accepted")
	}
	// A directory on the allow-list still cannot run.
	if _, err := RunShell(context.Background(), []string{"/tmp"}, "/tmp", nil, 10); err == nil {
		t.Error("directory accepted as binary")
	}
}
