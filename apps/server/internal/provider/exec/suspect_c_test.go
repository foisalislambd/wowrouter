package exec

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrokCLIResponsesStreamFromAuthJSON(t *testing.T) {
	var gotPath, gotAuth, gotVersion, gotTokenAuth, gotModelOverride, gotUserID, gotEmail, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotPath, gotBody = r.URL.Path, string(body)
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.Header.Get("x-grok-client-version")
		gotTokenAuth = r.Header.Get("X-XAI-Token-Auth")
		gotModelOverride = r.Header.Get("x-grok-model-override")
		gotUserID = r.Header.Get("x-userid")
		gotEmail = r.Header.Get("x-email")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello \"}\n\n" +
			"data: {\"type\":\"response.output_text.delta\",\"delta\":\"grok\"}\n\n" +
			"data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"https://auth.x.ai::clientId":{"key":"jwt-token-c","refresh_token":"r","user_id":"u-1","email":"u@example.com"}}`
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi grok"}],` +
		`"presence_penalty":0.5,"reasoning_effort":"none"}`)
	status, text, err := grokCLIChat(context.Background(), "grok-4.6", secret, body)
	if err != nil || status != 200 || text != "Hello grok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if gotPath != "/v1/responses" || gotAuth != "Bearer jwt-token-c" || gotVersion == "" ||
		gotTokenAuth != "xai-grok-cli" || gotModelOverride != "grok-4.6" ||
		gotUserID != "u-1" || gotEmail != "u@example.com" {
		t.Fatalf("path %q auth %q version %q tokenAuth %q model %q user %q email %q",
			gotPath, gotAuth, gotVersion, gotTokenAuth, gotModelOverride, gotUserID, gotEmail)
	}
	for _, want := range []string{`"model":"grok-4.6"`, `"instructions":"be brief"`, `"hi grok"`,
		`"store":false`, `"reasoning.encrypted_content"`, `"stream":true`} {
		if !strings.Contains(gotBody, want) {
			t.Fatalf("payload missing %q: %s", want, gotBody)
		}
	}
	// Explicit reasoning off-switch and unsupported params stay out.
	for _, banned := range []string{"presence_penalty", `"reasoning"`} {
		if strings.Contains(gotBody, banned) {
			t.Fatalf("payload must not carry %q: %s", banned, gotBody)
		}
	}
}

func TestGrokCLIMissingSecretAndUpstreamError(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := grokCLIChat(context.Background(), "", "", body); status != 401 || err == nil ||
		!strings.Contains(err.Error(), "auth.json") {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"token expired"}}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := grokCLIChat(context.Background(), "grok-4.7", "stale-jwt", body)
	if status != 401 || err == nil || !strings.Contains(err.Error(), "sign in again") {
		t.Fatalf("upstream 401: status %d err %v", status, err)
	}
}

func TestMinimaxCodeProfileRefreshAndGateway(t *testing.T) {
	dir := t.TempDir()
	authFile := filepath.Join(dir, "auth.json")
	profile := `{"records":{"rec-1":{"accessToken":"old-token","refreshToken":"refresh-1",` +
		`"clientId":"client-1","scopes":["agent.default"],"audience":"agent-backend",` +
		`"expiresAtMs":1,"generation":3}}}`
	if err := os.WriteFile(authFile, []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINIMAX_CODE_AUTH_FILE", authFile)
	t.Setenv("MINIMAX_CODE_REGION", "en")

	var refreshForm, gatewayAuth, gatewayVersion, gatewayBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/oauth2/token":
			refreshForm = string(body)
			if r.Header.Get("User-Agent") != "minimax-code-cli" {
				t.Errorf("refresh user-agent %q", r.Header.Get("User-Agent"))
			}
			w.Write([]byte(`{"access_token":"fresh-token","refresh_token":"refresh-2","expires_in":3600}`))
		case "/mavis/api/v1/llm/v1/messages":
			gatewayAuth = r.Header.Get("Authorization")
			gatewayVersion = r.Header.Get("anthropic-version")
			gatewayBody = string(body)
			w.Write([]byte(`{"content":[{"type":"text","text":"hello minimax"}],` +
				`"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be terse"},` +
		`{"role":"user","content":"hi minimax"}],"max_tokens":123}`)
	status, text, err := minimaxCodeChat(context.Background(), "mmcode/MiniMax-M3", "", body)
	if err != nil || status != 200 || text != "hello minimax" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	for _, want := range []string{"grant_type=refresh_token", "refresh_token=refresh-1",
		"client_id=client-1", "audience=agent-backend"} {
		if !strings.Contains(refreshForm, want) {
			t.Fatalf("refresh form missing %q: %s", want, refreshForm)
		}
	}
	if gatewayAuth != "Bearer fresh-token" || gatewayVersion != "2023-06-01" {
		t.Fatalf("gateway auth %q version %q", gatewayAuth, gatewayVersion)
	}
	for _, want := range []string{`"model":"MiniMax-M3"`, `"max_tokens":123`, "be terse", "hi minimax"} {
		if !strings.Contains(gatewayBody, want) {
			t.Fatalf("gateway payload missing %q: %s", want, gatewayBody)
		}
	}
	// The rotated credential is written back with a raised generation.
	raw, err := os.ReadFile(authFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		t.Fatalf("profile no longer JSON: %s", raw)
	}
	record := doc["records"].(map[string]any)["rec-1"].(map[string]any)
	if record["accessToken"] != "fresh-token" || record["refreshToken"] != "refresh-2" ||
		record["generation"].(float64) != 4 {
		t.Fatalf("profile write-back wrong: %v", record)
	}
}

func TestMinimaxCodeStreamMissingProfileAndErrors(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	t.Setenv("MINIMAX_CODE_AUTH_FILE", filepath.Join(t.TempDir(), "absent.json"))
	if status, _, err := minimaxCodeChat(context.Background(), "", "", body); status != 401 ||
		err == nil || !strings.Contains(err.Error(), "mcode login") {
		t.Fatalf("missing profile status %d err %v", status, err)
	}
	if status, _, err := minimaxCodeChat(context.Background(), "MiniMax-Nope", "tok", body); status != 400 || err == nil {
		t.Fatalf("unknown model status %d err %v", status, err)
	}

	mode := "stream"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "stream":
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"streamed \"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"answer\"}}\n\n"))
		case "context":
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"context window exceeds limit (2013)"}}`))
		case "body-error":
			w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"quota exhausted"}}`))
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	status, text, err := minimaxCodeChat(context.Background(), "", "pasted-token", body)
	if err != nil || status != 200 || text != "streamed answer" {
		t.Fatalf("stream status %d text %q err %v", status, text, err)
	}
	mode = "context"
	if status, _, err := minimaxCodeChat(context.Background(), "", "pasted-token", body); status != 413 || err == nil {
		t.Fatalf("context refusal status %d err %v", status, err)
	}
	mode = "body-error"
	if status, _, err := minimaxCodeChat(context.Background(), "", "pasted-token", body); status != 429 || err == nil {
		t.Fatalf("200-body error status %d err %v", status, err)
	}
}

func TestGitlabDirectAccessGateway(t *testing.T) {
	var directAuth, gatewayAuth, gatewayHeader, gatewayBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/v4/code_suggestions/direct_access":
			directAuth = r.Header.Get("Authorization")
			w.Write([]byte(`{"token":"direct-token","base_url":"https://gateway.example",` +
				`"headers":{"X-Gitlab-Extra":"yes"},"expires_at":9999999999}`))
		case "/ai/v2/completions":
			gatewayAuth = r.Header.Get("Authorization")
			gatewayHeader = r.Header.Get("X-Gitlab-Extra")
			gatewayBody = string(body)
			w.Write([]byte(`{"choices":[{"text":"duo answer"}],"model":{"name":"claude-sonnet-4-6"}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"access_token":"oauth-token","baseUrl":"https://gitlab.example.com"}`
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},` +
		`{"role":"user","content":"old question"},{"role":"assistant","content":"old answer"},` +
		`{"role":"user","content":"add a test"}]}`)
	status, text, err := gitlabChat(context.Background(), "claude-sonnet-4-6", secret, body)
	if err != nil || status != 200 || text != "duo answer" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if directAuth != "Bearer oauth-token" || gatewayAuth != "Bearer direct-token" || gatewayHeader != "yes" {
		t.Fatalf("direct auth %q gateway auth %q header %q", directAuth, gatewayAuth, gatewayHeader)
	}
	for _, want := range []string{`"file_name":"snippet.txt"`, `"intent":"generation"`,
		`"generation_type":"small_file"`, "System instructions:", "add a test"} {
		if !strings.Contains(gatewayBody, want) {
			t.Fatalf("payload missing %q: %s", want, gatewayBody)
		}
	}
	if strings.Contains(gatewayBody, "old question") {
		t.Fatalf("simple prompt must keep only the latest user turn: %s", gatewayBody)
	}
}

func TestGitlabPATPublicEndpointAndError(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi duo"}]}`)
	if status, _, err := gitlabChat(context.Background(), "", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	calls := []string{}
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer glpat-test" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		if fail {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"message":"403 Forbidden"}`))
			return
		}
		w.Write([]byte(`{"content":"public answer"}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	status, text, err := gitlabDuoChat(context.Background(), "claude-haiku-4-5", "glpat-test", body)
	if err != nil || status != 200 || text != "public answer" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if len(calls) != 1 || calls[0] != "/api/v4/code_suggestions/completions" {
		t.Fatalf("PAT must skip direct_access, calls %v", calls)
	}
	fail = true
	if status, _, err := gitlabChat(context.Background(), "", "glpat-test", body); status != 403 ||
		err == nil || !strings.Contains(err.Error(), "auth failed") {
		t.Fatalf("upstream 403 status %d err %v", status, err)
	}
}
