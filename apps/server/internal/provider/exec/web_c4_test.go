package exec

// web_c4.go (gemini-web, chatgpt-web, chatgpt-web-codex,
// cloudflare-playground) coverage beyond web_c_test.go: expired
// cookies, credential unwrapping, the codex model ladder, and the
// cloudflare frame/error handling. The chatgpt slugs have no HTTP
// protocol (browser transport only), so their fixture coverage is
// the credential/model validation that runs before the browser.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebC4GeminiExpiredCookies(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	cookie := "__Secure-1PSID=psid; __Secure-1PSIDTS=ts"

	// Page loads but carries no session token: signed out.
	signedOut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "__Secure-1PSID=") {
			t.Errorf("gemini cookie %q", r.Header.Get("Cookie"))
		}
		w.Write([]byte(`<html>sign in</html>`))
	}))
	defer signedOut.Close()
	SetRoundTripper(rewriteHost(signedOut.URL))
	result, err := Chat(context.Background(), "gemini-web", "gemini-3.1-pro", cookie, body)
	SetRoundTripper(nil)
	if err == nil || result.Status != http.StatusUnauthorized ||
		!strings.Contains(err.Error(), "signed out") {
		t.Fatalf("gemini signed out: status %d err %v", result.Status, err)
	}

	// Page itself rejects the cookies.
	rejected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`forbidden`))
	}))
	defer rejected.Close()
	SetRoundTripper(rewriteHost(rejected.URL))
	result, err = Chat(context.Background(), "gemini-web", "gemini-3.1-pro", cookie, body)
	SetRoundTripper(nil)
	if err == nil || result.Status != http.StatusForbidden ||
		!strings.Contains(err.Error(), "cookies expired") {
		t.Fatalf("gemini page 403: status %d err %v", result.Status, err)
	}

	// Tokens present, StreamGenerate rate-limits / rejects.
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app":
			w.Write([]byte(`<script>window.WIZ_global_data={"SNlM0e":"at-token","cfb2h":"boq","FdrFJe":"sid"};</script>`))
		case strings.Contains(r.URL.Path, "StreamGenerate"):
			if r.Header.Get("X-Same-Domain") != "1" {
				t.Errorf("gemini X-Same-Domain %q", r.Header.Get("X-Same-Domain"))
			}
			if r.URL.Query().Get("bl") != "boq" || r.URL.Query().Get("f.sid") != "sid" {
				t.Errorf("gemini stream query %q", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`rate limited`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer limited.Close()
	SetRoundTripper(rewriteHost(limited.URL))
	defer SetRoundTripper(nil)
	result, err = Chat(context.Background(), "gemini-web", "gemini-3.1-pro", cookie, body)
	if err == nil || result.Status != http.StatusTooManyRequests ||
		!strings.Contains(err.Error(), "StreamGenerate") {
		t.Fatalf("gemini stream 429: status %d err %v", result.Status, err)
	}

	// Missing cookie / missing user message are local errors.
	if result, err := Chat(context.Background(), "gemini-web", "", "other=x", body); err == nil ||
		result.Status != http.StatusUnauthorized || !strings.Contains(err.Error(), "__Secure-1PSID") {
		t.Fatalf("gemini no cookie: status %d err %v", result.Status, err)
	}
	if result, err := Chat(context.Background(), "gemini-web", "", cookie,
		[]byte(`{"messages":[{"role":"system","content":"x"}]}`)); err == nil ||
		result.Status != http.StatusBadRequest {
		t.Fatalf("gemini no user message: status %d err %v", result.Status, err)
	}
}

func TestWebC4GeminiCookieAndPrompt(t *testing.T) {
	if got := geminiCookie("bare-psid"); got != "__Secure-1PSID=bare-psid" {
		t.Errorf("geminiCookie bare = %q", got)
	}
	// Cookie-editor export form.
	export := `[{"name":"__Secure-1PSID","value":"p1"},{"name":"__Secure-1PSIDTS","value":"t1"}]`
	if got := geminiCookie(export); got != "__Secure-1PSID=p1; __Secure-1PSIDTS=t1" {
		t.Errorf("geminiCookie export = %q", got)
	}
	// Separate-fields JSON form.
	fields := `{"__Secure-1PSID":"p1","__Secure-1PSIDTS":"t1"}`
	if got := geminiCookie(fields); got != "__Secure-1PSID=p1; __Secure-1PSIDTS=t1" {
		t.Errorf("geminiCookie fields = %q", got)
	}
	prompt := geminiPrompt([]byte(`{"messages":[
		{"role":"system","content":"be brief"},
		{"role":"user","content":"first"},
		{"role":"assistant","content":"answer"},
		{"role":"user","content":"second"}]}`))
	for _, want := range []string{"System:\nbe brief", "Previous conversation:", "User: first",
		"Assistant: answer", "Current user message:\nsecond"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("geminiPrompt missing %q:\n%s", want, prompt)
		}
	}
	if got := geminiPrompt([]byte(`{"messages":[{"role":"user","content":"only"}]}`)); got != "only" {
		t.Errorf("geminiPrompt single = %q", got)
	}
	// Cumulative snapshots: the last non-empty wrb.fr frame wins and
	// citation markers are stripped.
	frame := func(text string) string {
		inner, _ := json.Marshal([]any{nil, nil, nil, nil, []any{[]any{"rcid", []any{text}}}})
		raw, _ := json.Marshal([]any{[]any{"wrb.fr", nil, string(inner)}})
		return string(raw)
	}
	raw := ")]}'\n\n10\n" + frame("draft") + "\n20\n" + frame("final [cite: 2]") + "\n"
	if got := geminiStreamText([]byte(raw)); got != "final" {
		t.Errorf("geminiStreamText = %q", got)
	}
}

func TestWebC4ChatGPTCredentialAndModelValidation(t *testing.T) {
	t.Setenv("WOWROUTER_BROWSER_TRANSPORT", "")
	t.Setenv("WOWROUTER_CHROMIUM_PATH", "")
	t.Setenv("WOWROUTER_BROWSER_PATH", "")
	t.Setenv("WOWROUTER_CDP_URL", "")
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	session := "__Secure-next-auth.session-token=abc"

	// Cookie unwrapping: bare token, cookie-field JSON, storage state.
	if got := chatGPTCookie("abc"); got != session {
		t.Errorf("chatGPTCookie bare = %q", got)
	}
	if got := chatGPTCookie(`{"version":2,"cookie":"` + session + `; other=x"}`); !strings.Contains(got, session) {
		t.Errorf("chatGPTCookie cookie field = %q", got)
	}
	storage := `{"version":2,"storageState":{"cookies":[` +
		`{"name":"__Secure-next-auth.session-token","value":"abc"},` +
		`{"name":"other","value":"x"}]}}`
	if got := chatGPTCookie(storage); got != session+"; other=x" {
		t.Errorf("chatGPTCookie storageState = %q", got)
	}

	// No session cookie: clear 401 for both slugs, before any browser.
	for _, slug := range []string{"chatgpt-web", "chatgpt-web-codex"} {
		result, err := Chat(context.Background(), slug, "", "other=x", body)
		if err == nil || result.Status != http.StatusUnauthorized ||
			!strings.Contains(err.Error(), "__Secure-next-auth.session-token") {
			t.Errorf("%s no cookie: status %d err %v", slug, result.Status, err)
		}
		// Cookie present but no message at all: 400. (A system-only
		// body still flattens to a non-empty webPrompt.)
		result, err = Chat(context.Background(), slug, "", session,
			[]byte(`{"messages":[]}`))
		if err == nil || result.Status != http.StatusBadRequest {
			t.Errorf("%s no user message: status %d err %v", slug, result.Status, err)
		}
	}

	// Codex model ladder: unknown models are rejected locally, known
	// ones reach the (disabled) browser transport check.
	result, err := Chat(context.Background(), "chatgpt-web-codex", "gpt-5.5", session, body)
	if err == nil || result.Status != http.StatusBadRequest ||
		!strings.Contains(err.Error(), "luna, think, instant") {
		t.Fatalf("codex bad model: status %d err %v", result.Status, err)
	}
	for _, model := range []string{"", "luna", "think", "instant", "medium", "high", "extra-high", "pro"} {
		result, err = Chat(context.Background(), "chatgpt-web-codex", model, storage, body)
		if err == nil || result.Status != http.StatusServiceUnavailable ||
			!strings.Contains(err.Error(), "WOWROUTER_BROWSER_TRANSPORT=1") {
			t.Errorf("codex model %q: status %d err %v", model, result.Status, err)
		}
	}
}

func TestWebC4CloudflareFramesAndErrors(t *testing.T) {
	// Frame shape: system dropped, model prefixed, temperature kept.
	frames, chatID, err := cfFrames("meta/llama", []byte(
		`{"temperature":0.1,"messages":[
			{"role":"system","content":"ignored"},
			{"role":"user","content":"hi"},
			{"role":"assistant","content":"hello"}]}`))
	if err != nil || len(frames) != 3 || chatID == "" {
		t.Fatalf("cfFrames err %v frames %d", err, len(frames))
	}
	var config struct {
		Method string `json:"method"`
		Args   []struct {
			Model       string  `json:"model"`
			Temperature float64 `json:"temperature"`
		} `json:"args"`
	}
	if json.Unmarshal(frames[1], &config) != nil || config.Method != "setConfig" ||
		config.Args[0].Model != "@cf/meta/llama" || config.Args[0].Temperature != 0.1 {
		t.Fatalf("cf config frame %s", frames[1])
	}
	var request struct {
		ID   string `json:"id"`
		Init struct {
			Body string `json:"body"`
		} `json:"init"`
	}
	if json.Unmarshal(frames[2], &request) != nil || request.ID != chatID ||
		!strings.Contains(request.Init.Body, `"hi"`) ||
		strings.Contains(request.Init.Body, "ignored") {
		t.Fatalf("cf request frame %s", frames[2])
	}
	if _, _, err := cfFrames("", []byte(`{"messages":[{"role":"system","content":"x"}]}`)); err == nil {
		t.Fatal("cfFrames without a user message should fail")
	}

	// Turn folding: replay + duplicate seq ignored, error frame ends.
	turn := &cfTurn{chatID: "chat-1"}
	feed := func(raw string) (bool, error) { return turn.feed([]byte(raw)) }
	if done, err := feed(`{"id":"chat-1","type":"cf_agent_use_chat_response","replay":true,"body":"{\"type\":\"text-delta\",\"delta\":\"old\"}"}`); done || err != nil {
		t.Fatalf("cf replay done %v err %v", done, err)
	}
	if _, err := feed(`{"id":"chat-1","type":"cf_agent_use_chat_response","seq":1,"body":"{\"type\":\"text-delta\",\"delta\":\"cf-\"}"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := feed(`{"id":"chat-1","type":"cf_agent_use_chat_response","seq":1,"body":"{\"type\":\"text-delta\",\"delta\":\"cf-\"}"}`); err != nil {
		t.Fatal(err)
	}
	if done, err := feed(`{"id":"chat-1","type":"cf_agent_use_chat_response","seq":2,"done":true,"body":"{\"type\":\"text-delta\",\"delta\":\"ok\"}"}`); !done || err != nil {
		t.Fatalf("cf final done %v err %v", done, err)
	}
	if turn.text.String() != "cf-ok" {
		t.Fatalf("cf turn text %q", turn.text.String())
	}
	limited := &cfTurn{chatID: "chat-2"}
	done, err := limited.feed([]byte(
		`{"id":"chat-2","type":"cf_agent_use_chat_response","error":true,"body":"{\"message\":\"rate limit exceeded\"}"}`))
	if !done || err == nil || cfErrorStatus(err) != http.StatusTooManyRequests {
		t.Fatalf("cf rate limit done %v err %v", done, err)
	}

	// End to end over the fixture socket: an error frame is a 429,
	// not an empty success.
	wsURL := wsFixtureServer(t, func(payload []byte) [][]byte {
		var frame map[string]any
		json.Unmarshal(payload, &frame)
		if frame["type"] != "cf_agent_use_chat_request" {
			return nil
		}
		id, _ := frame["id"].(string)
		raw, _ := json.Marshal(map[string]any{
			"type": "cf_agent_use_chat_response", "id": id, "error": true,
			"body": `{"message":"quota exceeded"}`,
		})
		return [][]byte{raw}
	})
	old := cfWSURL
	cfWSURL = func() string { return wsURL }
	defer func() { cfWSURL = old }()
	result, err := Chat(context.Background(), "cloudflare-playground", "", "",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err == nil || result.Status != http.StatusTooManyRequests ||
		!strings.Contains(err.Error(), "quota") {
		t.Fatalf("cf playground quota: status %d err %v", result.Status, err)
	}
	if result, err := Chat(context.Background(), "cloudflare-playground", "", "",
		[]byte(`{"messages":[]}`)); err == nil || result.Status != http.StatusBadRequest {
		t.Fatalf("cf no user message: status %d err %v", result.Status, err)
	}
}
