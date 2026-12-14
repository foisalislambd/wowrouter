package exec

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuditQoderCLIRequiresLocalCLIPolicy(t *testing.T) {
	t.Setenv("CLI_QODER_BIN", "/bin/true")
	_, _, err := suspectBQoderCLI(context.Background(), "qwen3.7-max", "pt-testtoken", []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err == nil || !strings.Contains(err.Error(), "local CLI") {
		t.Fatalf("qoder CLI ran without local CLI policy: %v", err)
	}
}

func TestAuditExecRedirectStripsCredentialHeaders(t *testing.T) {
	var gotKey, gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("ok"))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landed", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	req, _ := http.NewRequest(http.MethodPost, origin.URL+"/start", strings.NewReader("{}"))
	req.Header.Set("x-api-key", "secret-key-value")
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := httpClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if gotKey != "" || gotAuth != "" {
		t.Fatalf("redirect leaked credentials: x-api-key=%q auth=%q", gotKey, gotAuth)
	}
}
