package exec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testWebAJWT(claims string) string {
	encode := func(s string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(s))
	}
	return encode(`{"alg":"none"}`) + "." + encode(claims) + ".sig"
}

func TestWebAAdaptaClerkExchangeAndStream(t *testing.T) {
	sessionJWT := testWebAJWT(`{"exp":9999999999}`)
	var streamBody, streamAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/v1/client":
			if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Cookie"), "__client=client-jwt-a") {
				t.Errorf("clerk client req %s cookie %q", r.Method, r.Header.Get("Cookie"))
			}
			w.Write([]byte(`{"response":{"sessions":[{"id":"sess-a","status":"active"}]}}`))
		case "/v1/client/sessions/sess-a/tokens":
			if r.Method != http.MethodPost {
				t.Errorf("token refresh method %s", r.Method)
			}
			w.Write([]byte(`{"jwt":"` + sessionJWT + `"}`))
		case "/api/chat/stream/v1":
			streamBody = string(body)
			streamAuth = r.Header.Get("Authorization")
			if r.Header.Get("Referer") != "https://agent.adapta.one/agentic-chat" {
				t.Errorf("referer %q", r.Header.Get("Referer"))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"type\":\"text-delta\",\"id\":\"quick-response\",\"delta\":\"thinking\"}\n\n" +
				"data: {\"type\":\"text-delta\",\"id\":\"m1\",\"delta\":\"Hello \"}\n\n" +
				"data: {\"type\":\"text-delta\",\"id\":\"m1\",\"delta\":\"adapta\"}\n\n" +
				"data: {\"type\":\"done\"}\n\n"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"first"},{"role":"assistant","content":"earlier reply"},{"role":"user","content":"second question"}]}`)
	status, text, err := adaptaWeb(context.Background(), "adapta-claude", "__client=client-jwt-a; other=1", body)
	if err != nil || status != 200 || text != "Hello adapta" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if streamAuth != "Bearer "+sessionJWT {
		t.Fatalf("auth %q", streamAuth)
	}
	for _, want := range []string{`"aiModelId":14`, "be brief", "first", "earlier reply", "second question", `"type":"text"`} {
		if !strings.Contains(streamBody, want) {
			t.Fatalf("stream payload missing %q: %s", want, streamBody)
		}
	}
}

func TestWebAAdaptaMissingAndExpiredSecret(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := adaptaWeb(context.Background(), "adapta-one", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"errors":[{"message":"expired"}]}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := adaptaWeb(context.Background(), "adapta-one", "expired-client-jwt-b", body)
	if status != 401 || err == nil || !strings.Contains(err.Error(), "__client") {
		t.Fatalf("expired status %d err %v", status, err)
	}
}

func TestWebABlackboxSessionSubscriptionAndChat(t *testing.T) {
	var chatBody, chatCookie, chatReferer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/api/auth/session":
			if !strings.Contains(r.Header.Get("Cookie"), "next-auth.session-token=bb-token-a") {
				t.Errorf("session cookie %q", r.Header.Get("Cookie"))
			}
			w.Write([]byte(`{"user":{"email":"user@example.com","name":"U"},"expires":"2999-01-01"}`))
		case "/api/check-subscription":
			if !strings.Contains(string(body), "user@example.com") {
				t.Errorf("subscription body %s", body)
			}
			w.Write([]byte(`{"hasActiveSubscription":true,"customerId":"cus-1","isTeam":false,"numSeats":1}`))
		case "/api/chat":
			chatBody = string(body)
			chatCookie = r.Header.Get("Cookie")
			chatReferer = r.Header.Get("Referer")
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("blackbox reply"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hello blackbox"}],"max_tokens":77}`)
	status, text, err := blackboxWeb(context.Background(), "claude-3-opus", "bb-token-a", body)
	if err != nil || status != 200 || text != "blackbox reply" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if chatCookie != "next-auth.session-token=bb-token-a" {
		t.Fatalf("cookie %q", chatCookie)
	}
	if !strings.HasPrefix(chatReferer, "https://app.blackbox.ai/chat/") {
		t.Fatalf("referer %q", chatReferer)
	}
	var payload map[string]any
	if json.Unmarshal([]byte(chatBody), &payload) != nil {
		t.Fatalf("payload not json: %s", chatBody)
	}
	if payload["userSelectedModel"] != "claude-3-opus" || payload["teamAccount"] != "user@example.com" ||
		payload["isPremium"] != true || payload["validated"] == "" || payload["validated"] == nil {
		t.Fatalf("payload fields %v", payload)
	}
	if sub, ok := payload["subscriptionCache"].(map[string]any); !ok || sub["status"] != "PREMIUM" {
		t.Fatalf("subscriptionCache %v", payload["subscriptionCache"])
	}
	for _, want := range []string{"System instructions:", "be terse", "hello blackbox", `"maxTokens":77`, `"codeModelMode":true`} {
		if !strings.Contains(chatBody, want) {
			t.Fatalf("chat payload missing %q: %s", want, chatBody)
		}
	}
}

func TestWebABlackboxMissingSecretAndInBandAuthError(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := blackboxWeb(context.Background(), "gpt-4", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/session":
			w.Write([]byte(`{}`))
		case "/api/chat":
			w.Write([]byte("Please login to continue"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := blackboxWeb(context.Background(), "gpt-4", "bb-token-expired", body)
	if status != 401 || err == nil || !strings.Contains(err.Error(), "next-auth.session-token") {
		t.Fatalf("in-band auth status %d err %v", status, err)
	}
}

func TestWebAChatPlaygroundMintAndAzureChat(t *testing.T) {
	minted := testWebAJWT(`{"exp":9999999999,"sid":"sess-cp-a"}`)
	sessionCookie := testWebAJWT(`{"exp":9999999999,"sid":"sess-cp-a"}`)
	var mintBody, mintCookie, chatBody, chatAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/api/models":
			w.Write([]byte(`[{"botId":"gpt-6-luna","modelName":"gpt-6-luna","displayName":"GPT-6 Luna","provider":"OpenAI","endpoint":"azure","group":"chat","active":true},{"botId":"perplexity-sonar-pro","modelName":"sonar-pro","provider":"perplexity","endpoint":"perplexity","group":"chat"}]`))
		case strings.HasPrefix(r.URL.Path, "/v1/client/sessions/"):
			mintBody = string(body)
			mintCookie = r.Header.Get("Cookie")
			if r.URL.Path != "/v1/client/sessions/sess-cp-a/tokens" {
				t.Errorf("mint path %s", r.URL.Path)
			}
			w.Write([]byte(`{"jwt":"` + minted + `"}`))
		case r.URL.Path == "/api/chat/azure":
			chatBody = string(body)
			chatAuth = r.Header.Get("Authorization")
			w.Write([]byte("CHAT_ID:abc123\nHello playground"))
		case r.URL.Path == "/api/chat/perplexity":
			chatBody = string(body)
			w.Write([]byte("Canberra is the capital.[1]CITATIONS:[{\"url\":\"x\"}]\n"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := "__client=cp-client-a; __session=" + sessionCookie
	body := []byte(`{"messages":[{"role":"user","content":"hello playground"}]}`)
	status, text, err := chatplaygroundWeb(context.Background(), "cpl/gpt-6-luna", secret, body)
	if err != nil || status != 200 || text != "Hello playground" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if mintCookie != "__client=cp-client-a" || mintBody != "organization_id=&token=" {
		t.Fatalf("mint cookie %q body %q", mintCookie, mintBody)
	}
	if chatAuth != "Bearer "+minted {
		t.Fatalf("chat auth %q", chatAuth)
	}
	for _, want := range []string{`"model":"openai/gpt-6-luna"`, `"botId":"gpt-6-luna"`, "hello playground", `"noSave":true`, `"submissionId"`} {
		if !strings.Contains(chatBody, want) {
			t.Fatalf("chat payload missing %q: %s", want, chatBody)
		}
	}

	status, text, err = chatplaygroundWeb(context.Background(), "perplexity-sonar-pro", secret, body)
	if err != nil || status != 200 || text != "Canberra is the capital.[1]" {
		t.Fatalf("perplexity status %d text %q err %v", status, text, err)
	}
	if !strings.Contains(chatBody, `"modelName":"sonar-pro"`) || !strings.Contains(chatBody, `"botId":"perplexity-sonar-pro"`) {
		t.Fatalf("perplexity payload %s", chatBody)
	}
}

func TestWebAChatPlaygroundMissingSecretAndUnknownModel(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := chatplaygroundWeb(context.Background(), "gpt-6-luna", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/models" {
			w.Write([]byte(`[]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	jwt := testWebAJWT(`{"exp":9999999999}`)
	status, _, err := chatplaygroundWeb(context.Background(), "no-such-model", jwt, body)
	if status != 400 || err == nil || !strings.Contains(err.Error(), "no-such-model") {
		t.Fatalf("unknown model status %d err %v", status, err)
	}
}

func TestWebACommandCodeChatClaudeAndCLIFallback(t *testing.T) {
	var chatBody, chatAuth, claudeBody, claudeVersion, cliBody, cliSession string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/provider/v1/chat/completions":
			chatBody = string(body)
			chatAuth = r.Header.Get("Authorization")
			if strings.Contains(chatBody, "gpt-5.5") {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"error":"provider api not on plan"}`))
				return
			}
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"command reply"}}]}`))
		case "/provider/v1/messages":
			claudeBody = string(body)
			claudeVersion = r.Header.Get("anthropic-version")
			w.Write([]byte(`{"content":[{"type":"text","text":"claude via cc"}]}`))
		case "/alpha/generate":
			cliBody = string(body)
			cliSession = r.Header.Get("x-session-id")
			if r.Header.Get("x-command-code-version") == "" || r.Header.Get("x-cli-surface") != "cli" {
				t.Errorf("cli headers %v", r.Header)
			}
			w.Write([]byte("{\"type\":\"start\"}\n{\"type\":\"text-delta\",\"text\":\"cli \"}\n{\"type\":\"text-delta\",\"text\":\"reply\"}\n{\"type\":\"finish\",\"finishReason\":\"stop\"}\n"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"user","content":"hello command"}],"max_tokens":999999}`)
	status, text, err := commandCodeWeb(context.Background(), "deepseek/deepseek-v4-pro", "cc-key-a", body)
	if err != nil || status != 200 || text != "command reply" {
		t.Fatalf("chat status %d text %q err %v", status, text, err)
	}
	if chatAuth != "Bearer cc-key-a" {
		t.Fatalf("auth %q", chatAuth)
	}
	for _, want := range []string{`"model":"deepseek/deepseek-v4-pro"`, "hello command", `"max_tokens":200000`, `"stream":false`} {
		if !strings.Contains(chatBody, want) {
			t.Fatalf("chat payload missing %q: %s", want, chatBody)
		}
	}

	claudeReq := []byte(`{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi claude"}]}`)
	status, text, err = commandCodeWeb(context.Background(), "claude-sonnet-4-6", `{"api_key":"cc-key-a"}`, claudeReq)
	if err != nil || status != 200 || text != "claude via cc" {
		t.Fatalf("claude status %d text %q err %v", status, text, err)
	}
	if claudeVersion != "2023-06-01" {
		t.Fatalf("anthropic-version %q", claudeVersion)
	}
	for _, want := range []string{`"model":"claude-sonnet-4-6"`, `"system":"be brief"`, "hi claude", `"max_tokens":4096`} {
		if !strings.Contains(claudeBody, want) {
			t.Fatalf("claude payload missing %q: %s", want, claudeBody)
		}
	}

	status, text, err = commandCodeWeb(context.Background(), "gpt-5.5", "cc-key-a", body)
	if err != nil || status != 200 || text != "cli reply" {
		t.Fatalf("cli fallback status %d text %q err %v", status, text, err)
	}
	if cliSession == "" || !strings.Contains(cliBody, `"threadId":"`+cliSession+`"`) {
		t.Fatalf("cli session %q body %s", cliSession, cliBody)
	}
	for _, want := range []string{`"model":"gpt-5.5"`, "hello command", `"permissionMode":"standard"`, `"stream":true`} {
		if !strings.Contains(cliBody, want) {
			t.Fatalf("cli payload missing %q: %s", want, cliBody)
		}
	}
}

func TestWebACommandCodeMissingSecretAnd401(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	if status, _, err := commandCodeWeb(context.Background(), "gpt-5.5", "", body); status != 401 || err == nil {
		t.Fatalf("missing secret status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := commandCodeWeb(context.Background(), "deepseek/deepseek-v4-flash", "bad-key", body)
	if status != 401 || err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("401 status %d err %v", status, err)
	}
}
