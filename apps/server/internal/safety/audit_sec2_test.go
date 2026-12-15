package safety

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAuditRelayStripsSetCookie(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "panel_session=attacker-fixed; Path=/")
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	handler := RelayHandler([]string{host}, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/safety/relay?url="+upstream.URL+"/x", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("relay status %d", rec.Code)
	}
	if got := rec.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("relay forwarded Set-Cookie: %q", got)
	}
}

func TestAuditShellEnvStripsSecrets(t *testing.T) {
	t.Setenv("WOWROUTER_API_KEY", "sk-secret-value")
	t.Setenv("MY_TOKEN", "token-value")
	t.Setenv("PLAIN_SETTING", "visible")
	env := shellEnv()
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "sk-secret-value") || strings.Contains(joined, "token-value") {
		t.Fatalf("shell env leaks secrets: %s", joined)
	}
	if !strings.Contains(joined, "PLAIN_SETTING=visible") {
		t.Fatalf("shell env dropped plain vars: %s", joined)
	}
	_ = os.Getenv
	_ = context.Background
}
