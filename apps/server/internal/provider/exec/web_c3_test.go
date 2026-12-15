package exec

// web_c3.go (venice-web, uc) coverage beyond the happy paths in
// web_c_test.go: expired Clerk credentials, inference error + token
// cache eviction, request shape, and the uc frame/turn error mapping.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebC3VeniceExpiredClientCookie(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)

	// Missing / unusable cookie paste: clear local 401, no request.
	for _, secret := range []string{"", "foo=bar; baz=qux"} {
		result, err := Chat(context.Background(), "venice-web", "venice-model", secret, body)
		if err == nil || result.Status != http.StatusUnauthorized ||
			!strings.Contains(err.Error(), "__client") {
			t.Errorf("venice secret %q: status %d err %v", secret, result.Status, err)
		}
	}

	// Clerk rejects the __client cookie.
	rejected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "__client=") {
			t.Errorf("venice clerk cookie %q", r.Header.Get("Cookie"))
		}
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"errors":[{"message":"expired"}]}`))
	}))
	defer rejected.Close()
	SetRoundTripper(rewriteHost(rejected.URL))
	cookie := "__client=" + fixtureJWT(map[string]any{"sub": "user-venice-expired"})
	result, err := Chat(context.Background(), "venice-web", "venice-model", cookie, body)
	SetRoundTripper(nil)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "venice auth failed") {
		t.Fatalf("venice expired cookie: status %d err %v", result.Status, err)
	}

	// Clerk answers but no session is active any more.
	inactive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"response":{"sessions":[{"id":"sess_old","status":"ended","user":{"id":"user_1"}}]}}`))
	}))
	defer inactive.Close()
	SetRoundTripper(rewriteHost(inactive.URL))
	defer SetRoundTripper(nil)
	cookie = "__client=" + fixtureJWT(map[string]any{"sub": "user-venice-inactive"})
	result, err = Chat(context.Background(), "venice-web", "venice-model", cookie, body)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "expired") {
		t.Fatalf("venice inactive session: status %d err %v", result.Status, err)
	}
}

func TestWebC3VeniceInferenceErrorEvictsToken(t *testing.T) {
	var mints, inferences int
	var inferenceBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/v1/client":
			w.Write([]byte(`{"response":{"sessions":[{"id":"sess_c3","status":"active","user":{"id":"user_c3"}}]}}`))
		case strings.Contains(r.URL.Path, "/sessions/sess_c3/tokens"):
			mints++
			w.Write([]byte(`{"jwt":"` + fixtureJWT(map[string]any{
				"sub": "user_c3", "exp": float64(time.Now().Add(time.Hour).Unix())}) + `"}`))
		case strings.Contains(r.URL.Path, "/api/inference/chat"):
			inferences++
			inferenceBody = raw
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer eyJ") ||
				r.Header.Get("x-venice-version") == "" {
				t.Errorf("venice inference headers %v", r.Header)
			}
			if inferences == 1 {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"error":"session rejected"}`))
				return
			}
			w.Write([]byte("{\"kind\":\"reasoning\",\"content\":\"hmm\"}\n{\"kind\":\"content\",\"content\":\"venice-c3-ok\"}\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	cookie := "__client=" + fixtureJWT(map[string]any{"sub": "user-venice-c3"})
	body := []byte(`{"temperature":0.2,"top_p":0.5,"messages":[
		{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`)
	result, err := Chat(context.Background(), "venice-web", "venice-model", cookie, body)
	if err == nil || result.Status != http.StatusForbidden ||
		!strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("venice inference 403: status %d err %v", result.Status, err)
	}
	// The 403 evicted the cached session JWT, so the retry re-mints
	// instead of replaying the rejected token.
	result, err = Chat(context.Background(), "venice-web", "venice-model", cookie, body)
	if err != nil || result.Text != "venice-c3-ok" {
		t.Fatalf("venice retry text %q err %v", result.Text, err)
	}
	if mints != 2 || inferences != 2 {
		t.Fatalf("mints %d inferences %d, want 2/2", mints, inferences)
	}
	var payload struct {
		ModelID     string              `json:"modelId"`
		Prompt      []map[string]string `json:"prompt"`
		Temperature float64             `json:"temperature"`
		TopP        float64             `json:"topP"`
		UserID      string              `json:"userId"`
		RequestID   string              `json:"requestId"`
	}
	if err := json.Unmarshal(inferenceBody, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ModelID != "venice-model" || payload.Temperature != 0.2 || payload.TopP != 0.5 ||
		payload.UserID != "user_c3" || payload.RequestID == "" ||
		len(payload.Prompt) != 2 || payload.Prompt[0]["role"] != "system" {
		t.Fatalf("venice payload %+v", payload)
	}

	// Auth succeeds but there is no message to send.
	result, err = Chat(context.Background(), "venice-web", "venice-model", cookie,
		[]byte(`{"messages":[]}`))
	if err == nil || result.Status != http.StatusBadRequest ||
		!strings.Contains(err.Error(), "user message") {
		t.Fatalf("venice empty prompt: status %d err %v", result.Status, err)
	}
	if got := veniceText([]byte("not json\n{\"kind\":\"meta\"}\n{\"kind\":\"content\",\"content\":\"a\"}\n")); got != "a" {
		t.Fatalf("veniceText = %q", got)
	}
}

func TestWebC3UCExpiredClerkSession(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)

	if result, err := Chat(context.Background(), "uc", "gpt-5.5", "", body); err == nil ||
		result.Status != http.StatusUnauthorized || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("uc no secret: status %d err %v", result.Status, err)
	}

	// Bare __client cookie, Clerk session lapsed: discovery 401s.
	rejected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"errors":[{"message":"expired"}]}`))
	}))
	defer rejected.Close()
	SetRoundTripper(rewriteHost(rejected.URL))
	cookie := "__client=" + fixtureJWT(map[string]any{"uid": "uid-expired"})
	result, err := Chat(context.Background(), "uc", "gpt-5.5", cookie, body)
	SetRoundTripper(nil)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "uc auth failed") ||
		!strings.Contains(err.Error(), "re-run the email login") {
		t.Fatalf("uc expired session: status %d err %v", result.Status, err)
	}

	// Stored sid/uid but the mint is rejected: same clear 401.
	secret := `{"clientCookie":"` + fixtureJWT(map[string]any{"uid": "uid-2"}) +
		`","sid":"sess_dead","uid":"uid-2"}`
	SetRoundTripper(rewriteHost(rejected.URL))
	defer SetRoundTripper(nil)
	result, err = Chat(context.Background(), "uc", "gpt-5.5", secret, body)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "uc auth failed") {
		t.Fatalf("uc dead mint: status %d err %v", result.Status, err)
	}
}

func TestWebC3UCWebSocketErrorFrame(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sessions/sess_c3/tokens") {
			if !strings.Contains(r.Header.Get("Cookie"), "__client=") {
				t.Errorf("uc mint cookie %q", r.Header.Get("Cookie"))
			}
			w.Write([]byte(`{"jwt":"` + fixtureJWT(map[string]any{
				"exp": float64(time.Now().Add(time.Minute).Unix())}) + `"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	wsURL := wsFixtureServer(t, func(payload []byte) [][]byte {
		return [][]byte{[]byte(`{"type":"error","code":"unauthorized","message":"session expired"}`)}
	})
	old := ucWSURL
	ucWSURL = func(uid, jwt string) string { return wsURL }
	defer func() { ucWSURL = old }()

	secret := `{"clientCookie":"` + fixtureJWT(map[string]any{"uid": "uid-c3"}) +
		`","sid":"sess_c3","uid":"uid-c3"}`
	result, err := Chat(context.Background(), "uc", "gpt-5.5", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("uc ws unauthorized: status %d err %v", result.Status, err)
	}
}

func TestWebC3UCFrameAndTurnErrors(t *testing.T) {
	frame, err := ucFrame("", "uid-9", []byte(`{"messages":[
		{"role":"system","content":"be brief"},
		{"role":"user","content":"first"},
		{"role":"assistant","content":"answer"},
		{"role":"tool","content":"tool output"},
		{"role":"user","content":"second"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if frame["model"] != ucDefaultMod || frame["user_identifier"] != "uid-9" {
		t.Errorf("uc frame identity %+v", frame)
	}
	if _, banned := frame["max_tokens"]; banned {
		t.Error("uc frame must not carry max_tokens")
	}
	history, _ := frame["chat_history"].([]map[string]any)
	// Everything up to the last assistant turn is history; the tool
	// result after it joins the tail text instead.
	if len(history) != 2 || history[0]["role"] != "human" || history[1]["role"] != "assistant" {
		t.Errorf("uc history %+v", history)
	}
	text, _ := frame["text"].(string)
	for _, want := range []string{"be brief", ucSteer, "second"} {
		if !strings.Contains(text, want) {
			t.Errorf("uc frame text missing %q: %q", want, text)
		}
	}
	if _, err := ucFrame("m", "uid", []byte(`{"messages":[{"role":"system","content":"x"}]}`)); err == nil {
		t.Fatal("ucFrame without a user message should fail")
	}

	// Turn error mapping.
	var deltas strings.Builder
	_, done, err := ucTurnResult([]map[string]any{
		{"type": "error", "code": "rate_limit_exceeded", "message": "slow down"},
	}, &deltas)
	if !done || err == nil || ucErrorStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("uc rate limit: done %v err %v", done, err)
	}
	_, done, err = ucTurnResult([]map[string]any{
		{"message_type": "generation_failed", "error": "model down"},
	}, &deltas)
	if !done || err == nil || !strings.Contains(err.Error(), "model down") ||
		ucErrorStatus(err) != http.StatusBadGateway {
		t.Fatalf("uc generation failed: done %v err %v", done, err)
	}
	// Soft in-band errors and empty answers are 502s, not successes.
	if status, _, err := ucFinish("Server overloaded temporarily, try later"); err == nil ||
		status != http.StatusBadGateway {
		t.Fatalf("ucFinish soft error: status %d err %v", status, err)
	}
	if status, _, err := ucFinish(""); err == nil || status != http.StatusBadGateway {
		t.Fatalf("ucFinish empty: status %d err %v", status, err)
	}
	// Clerk helpers: cookie extraction and JWT claims/expiry.
	jwt := fixtureJWT(map[string]any{"sub": "u1", "exp": float64(1893456000)})
	if got := clerkClientJWT("other=x; __client=" + jwt + "; more=y"); got != jwt {
		t.Errorf("clerkClientJWT = %q", got)
	}
	if got := jwtExpiry(jwt); got.Unix() != 1893456000 {
		t.Errorf("jwtExpiry = %v", got)
	}
}
