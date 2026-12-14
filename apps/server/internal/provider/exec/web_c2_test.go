package exec

// web_c2.go (zai-web, zed-hosted) coverage beyond the happy paths in
// web_c_test.go: expired-credential errors, request shape/auth, the
// zed LLM-token refresh retry, org discovery, and the per-wire
// request/response translation.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zaiFixtureSecret(proof string) string {
	secret, _ := json.Marshal(map[string]string{
		"token":                fixtureJWT(map[string]any{"id": "user-zai-c2"}),
		"captcha_verify_param": proof,
	})
	return string(secret)
}

func TestWebC2ZaiExpiredTokenAndCaptchaErrors(t *testing.T) {
	zaiFEVersionCache = ""
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)

	// Chat create rejects the token: expired localStorage token.
	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer eyJ") {
			t.Errorf("zai auth %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"detail":"unauthorized"}`))
	}))
	defer expired.Close()
	SetRoundTripper(rewriteHost(expired.URL))
	result, err := Chat(context.Background(), "zai-web", "glm-5.3", zaiFixtureSecret("proof-1"), body)
	SetRoundTripper(nil)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "token expired") {
		t.Fatalf("zai expired token: status %d err %v", result.Status, err)
	}

	// Create succeeds, completion rejects the captcha proof. Also
	// pins the request shape: flash model mapping, signature prompt,
	// messages, signed headers.
	zaiFEVersionCache = ""
	var completionBody []byte
	rejected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/" && r.Method == http.MethodGet:
			w.Write([]byte(`<script src="/frontend/prod-fe-9.9.9/assets/app.js"></script>`))
		case strings.Contains(r.URL.Path, "/api/v1/chats/new"):
			if !strings.Contains(string(raw), `"models":["x-preview-l"]`) {
				t.Errorf("zai create payload %s", raw)
			}
			w.Write([]byte(`{"id":"chat-9"}`))
		case strings.Contains(r.URL.Path, "/api/v2/chat/completions"):
			completionBody = raw
			if r.Header.Get("X-Signature") == "" || r.Header.Get("X-FE-Version") != "prod-fe-9.9.9" {
				t.Errorf("zai signature headers %q %q", r.Header.Get("X-Signature"), r.Header.Get("X-FE-Version"))
			}
			if r.URL.Query().Get("user_id") != "user-zai-c2" || r.URL.Query().Get("token") == "" {
				t.Errorf("zai completion query %q", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"detail":"captcha failed"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer rejected.Close()
	SetRoundTripper(rewriteHost(rejected.URL))
	defer SetRoundTripper(nil)
	result, err = Chat(context.Background(), "zai-web", "glm-5.3-flash", zaiFixtureSecret("stale-proof"), body)
	if err == nil || result.Status != http.StatusForbidden ||
		!strings.Contains(err.Error(), "captcha proof or token expired") {
		t.Fatalf("zai stale captcha: status %d err %v", result.Status, err)
	}
	for _, want := range []string{
		`"model":"x-preview-l"`, `"signature_prompt":"hi"`, `"chat_id":"chat-9"`,
		`"captcha_verify_param":"stale-proof"`, `"stream":true`,
	} {
		if !strings.Contains(string(completionBody), want) {
			t.Errorf("zai completion payload missing %s: %s", want, completionBody)
		}
	}

	// An in-band SSE error frame is an expired-proof error too.
	text, streamErr := zaiText([]byte("data: {\"error\":{\"detail\":\"signature invalid\"}}\n\n"))
	if streamErr == nil || text != "" || !strings.Contains(streamErr.Error(), "expired") {
		t.Fatalf("zaiText error frame: text %q err %v", text, streamErr)
	}
}

func TestWebC2ZaiCredentialParsing(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	for _, secret := range []string{
		"",                     // nothing saved
		"session=abc; other=x", // cookie paste without a token entry
		fixtureJWT(map[string]any{"sub": "no-id-claim"}), // JWT without the id claim
		"not-a-jwt",
	} {
		result, err := Chat(context.Background(), "zai-web", "glm-5.3", secret, body)
		if err == nil || result.Status != http.StatusBadRequest ||
			!strings.Contains(err.Error(), "login token") {
			t.Errorf("zai secret %q: status %d err %v", secret, result.Status, err)
		}
	}
	token := fixtureJWT(map[string]any{"id": "user-1"})
	if got := zaiToken("Bearer " + token); got != token {
		t.Errorf("zaiToken bearer = %q", got)
	}
	if got := zaiToken("token=" + token + "; other=x"); got != token {
		t.Errorf("zaiToken cookie = %q", got)
	}
	if got := zaiCaptchaProof(`{"token":"x"}`, []byte(`{"captcha_verify_param":"from-body"}`)); got != "from-body" {
		t.Errorf("zaiCaptchaProof body = %q", got)
	}
	// Signature is a stable 64-hex HMAC that depends on the prompt.
	sig := zaiSignature(1700000000000, "req-1", "user-1", "hi")
	if len(sig) != 64 || sig != zaiSignature(1700000000000, "req-1", "user-1", "hi") ||
		sig == zaiSignature(1700000000000, "req-1", "user-1", "bye") {
		t.Errorf("zaiSignature %q", sig)
	}
	// OpenAI-shaped deltas parse; thinking-phase text does not leak.
	text, err := zaiText([]byte(
		"data: {\"choices\":[{\"delta\":{\"content\":\"openai-\"}}]}\n\n" +
			"data: {\"data\":{\"phase\":\"thinking\",\"delta_content\":\"hmm\"}}\n\n" +
			"data: {\"data\":{\"phase\":\"answer\",\"delta_content\":\"ok\"}}\n\n" +
			"data: [DONE]\n\n"))
	if err != nil || text != "openai-ok" {
		t.Fatalf("zaiText = %q err %v", text, err)
	}
	if zaiUpstreamModel("zai/glm-5.3-flash") != "x-preview-l" || zaiUpstreamModel("") != "glm-5.3" {
		t.Fatal("zaiUpstreamModel mapping")
	}
}

func TestWebC2ZedExpiredLLMTokenRefresh(t *testing.T) {
	var exchanges int
	var completionAuth []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "/client/llm_tokens"):
			exchanges++
			if r.Header.Get("Authorization") != "user-c2 token-c2" {
				t.Errorf("zed user auth %q", r.Header.Get("Authorization"))
			}
			if !strings.Contains(string(raw), `"organization_id":"org-c2"`) {
				t.Errorf("zed token payload %s", raw)
			}
			w.Write([]byte(`{"token":"llm-` + string(rune('0'+exchanges)) + `"}`))
		case r.URL.Path == "/completions":
			completionAuth = append(completionAuth, r.Header.Get("Authorization"))
			if len(completionAuth) == 1 {
				w.Header().Set("x-zed-expired-token", "1")
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"message":"expired"}`))
				return
			}
			w.Write([]byte("{\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"zed-refresh-ok\"}}}\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"accessToken":"token-c2","userId":"user-c2","organizationId":"org-c2"}`
	result, err := Chat(context.Background(), "zed-hosted", "claude-sonnet-4-5", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || result.Text != "zed-refresh-ok" {
		t.Fatalf("zed refresh text %q err %v", result.Text, err)
	}
	if exchanges != 2 || len(completionAuth) != 2 ||
		completionAuth[0] != "Bearer llm-1" || completionAuth[1] != "Bearer llm-2" {
		t.Fatalf("exchanges %d auth %v", exchanges, completionAuth)
	}
}

func TestWebC2ZedOrgDiscoveryAndExpiredCredential(t *testing.T) {
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`)

	// No organizationId in the secret: discover the personal org,
	// then run an open_ai-wire (Responses) turn.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "/client/users/me"):
			if r.Header.Get("Authorization") != "user-org token-org" {
				t.Errorf("zed user auth %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"organizations":[{"id":"org-other","is_personal":false},{"id":"org-personal","is_personal":true}]}`))
		case strings.Contains(r.URL.Path, "/client/llm_tokens"):
			if !strings.Contains(string(raw), `"organization_id":"org-personal"`) {
				t.Errorf("zed token payload %s", raw)
			}
			w.Write([]byte(`{"token":"llm-org"}`))
		case r.URL.Path == "/completions":
			if !strings.Contains(string(raw), `"provider":"open_ai"`) ||
				!strings.Contains(string(raw), `"input"`) {
				t.Errorf("zed completions payload %s", raw)
			}
			w.Write([]byte("{\"type\":\"response.output_text.delta\",\"delta\":\"zed-org-ok\"}\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	result, err := Chat(context.Background(), "zed-hosted", "gpt-5.5",
		`{"accessToken":"token-org","userId":"user-org"}`, body)
	SetRoundTripper(nil)
	if err != nil || result.Text != "zed-org-ok" {
		t.Fatalf("zed org discovery text %q err %v", result.Text, err)
	}

	// Expired long-lived credential: the token exchange itself 401s.
	expired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"message":"bad token"}`))
	}))
	defer expired.Close()
	SetRoundTripper(rewriteHost(expired.URL))
	defer SetRoundTripper(nil)
	result, err = Chat(context.Background(), "zed-hosted", "gpt-5.5",
		`{"accessToken":"stale","userId":"user-stale","organizationId":"org-stale"}`, body)
	if err == nil || result.Status != http.StatusBadGateway ||
		!strings.Contains(err.Error(), "sign in again") {
		t.Fatalf("zed expired credential: status %d err %v", result.Status, err)
	}

	// Missing credential / model are clear local errors.
	if result, err := Chat(context.Background(), "zed-hosted", "gpt-5.5", "", body); err == nil ||
		result.Status != http.StatusUnauthorized {
		t.Fatalf("zed no credential: status %d err %v", result.Status, err)
	}
	if result, err := Chat(context.Background(), "zed-hosted", "",
		`{"accessToken":"t","userId":"u"}`, body); err == nil ||
		result.Status != http.StatusBadRequest {
		t.Fatalf("zed no model: status %d err %v", result.Status, err)
	}
}

func TestWebC2ZedWireTranslation(t *testing.T) {
	wires := map[string]string{
		"claude-sonnet-4-5": "anthropic",
		"gemini-3.1-pro":    "google",
		"grok-4":            "x_ai",
		"gpt-5.5":           "open_ai",
	}
	for model, want := range wires {
		if got := zedProviderWire(model); got != want {
			t.Errorf("zedProviderWire(%q) = %q, want %q", model, got, want)
		}
	}
	body := []byte(`{"messages":[
		{"role":"system","content":"be brief"},
		{"role":"user","content":"hi"},
		{"role":"assistant","content":"hello"},
		{"role":"developer","content":"dev note"}]}`)

	anthropic := zedProviderRequest("anthropic", "claude-sonnet-4-5", body)
	if anthropic["system"] != "be brief" || anthropic["max_tokens"] != 8192 {
		t.Errorf("anthropic request %+v", anthropic)
	}
	google := zedProviderRequest("google", "gemini-3.1-pro", body)
	contents, _ := google["contents"].([]map[string]any)
	if len(contents) != 3 || contents[1]["role"] != "model" || google["systemInstruction"] == nil {
		t.Errorf("google request %+v", google)
	}
	openAI := zedProviderRequest("open_ai", "gpt-5.5", body)
	input, _ := openAI["input"].([]map[string]any)
	if len(input) != 4 || input[3]["role"] != "system" {
		t.Errorf("open_ai request %+v", openAI)
	}

	// Stream parsing per wire; google thought parts are skipped.
	if text, err := zedText("google", []byte(
		"{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hmm\",\"thought\":true},{\"text\":\"g-ok\"}]}}]}\n")); err != nil || text != "g-ok" {
		t.Errorf("zedText google %q err %v", text, err)
	}
	if text, err := zedText("x_ai", []byte(
		"data: {\"choices\":[{\"delta\":{\"content\":\"x-ok\"}}]}\n")); err != nil || text != "x-ok" {
		t.Errorf("zedText x_ai %q err %v", text, err)
	}
	if _, err := zedText("anthropic", []byte(
		"{\"status\":{\"type\":\"failed\",\"message\":\"quota gone\"}}\n")); err == nil ||
		!strings.Contains(err.Error(), "quota gone") {
		t.Errorf("zedText failed status err %v", err)
	}
	if err := zedHTTPError(403, []byte(`{"code":"trial_blocked"}`)); !strings.Contains(err.Error(), "trial") {
		t.Errorf("zedHTTPError trial %v", err)
	}
}
