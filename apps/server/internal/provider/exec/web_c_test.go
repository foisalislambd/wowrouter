package exec

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func fixtureJWT(claims map[string]any) string {
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	raw, _ := json.Marshal(claims)
	return head + "." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

// TestWebCExecutorsCallThePrivateEndpoints drives every HTTP executor in
// this batch against recorded fixture shapes via SetRoundTripper.
func TestWebCExecutorsCallThePrivateEndpoints(t *testing.T) {
	veoPollInterval = 0
	defer func() { veoPollInterval = 20 * time.Second }()
	zaiFEVersionCache = ""

	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		switch {
		// v0
		case r.URL.Path == "/api/chat":
			if r.Header.Get("Cookie") == "" {
				t.Error("v0 missing cookie")
			}
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"v0-ok"}}]}`))
		// yuanbao
		case strings.Contains(r.URL.Path, "conversation/create"):
			if !strings.Contains(r.Header.Get("Cookie"), "hy_token=") {
				t.Error("yuanbao missing hy_token cookie")
			}
			w.Write([]byte(`{"id":"conv-1"}`))
		case strings.Contains(r.URL.Path, "/api/chat/conv-1"):
			if !strings.Contains(string(body), `"chatModelId":"deep_seek_v3"`) {
				t.Errorf("yuanbao payload %s", body)
			}
			w.Write([]byte("data: {\"type\":\"think\",\"content\":\"hmm\"}\n\ndata: {\"type\":\"text\",\"msg\":\"yuanbao-\"}\n\ndata: {\"type\":\"text\",\"msg\":\"ok\"}\n\n"))
		// zai front-end version probe (Accept: text/html)
		case r.URL.Path == "/" && r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html"):
			w.Write([]byte(`<script src="/frontend/prod-fe-9.9.9/assets/app.js"></script>`))
		// veoaifree
		case r.URL.Path == "/" && r.Method == http.MethodGet:
			w.Header().Set("Set-Cookie", "wordpress_test_cookie=WP+Cookie+check; path=/")
			w.Write([]byte(`<script>var cfg={"nonce":"abc123def456"};</script>`))
		case strings.Contains(r.URL.Path, "admin-ajax.php"):
			form, _ := url.ParseQuery(string(body))
			if form.Get("nonce") != "abc123def456" {
				t.Errorf("veo nonce %q", form.Get("nonce"))
			}
			switch form.Get("actionType") {
			case "main-prompt-generation":
				w.Write([]byte("a better prompt"))
			case "full-video-generate":
				w.Write([]byte("scene-xyz"))
			case "final-video-results":
				if form.Get("sceneData") != "scene-xyz" {
					t.Errorf("veo sceneData %q", form.Get("sceneData"))
				}
				w.Write([]byte("done,https://cdn.example.test/out.mp4"))
			default:
				t.Errorf("veo actionType %q", form.Get("actionType"))
			}
		// venice clerk + inference
		case r.URL.Path == "/v1/client" && strings.Contains(r.Header.Get("Cookie"), "__client="):
			w.Write([]byte(`{"response":{"sessions":[{"id":"sess_venice","status":"active","user":{"id":"user_1"}}]}}`))
		case strings.Contains(r.URL.Path, "/sessions/sess_venice/tokens"):
			w.Write([]byte(`{"jwt":"` + fixtureJWT(map[string]any{"sub": "user_1", "exp": float64(time.Now().Add(time.Hour).Unix())}) + `"}`))
		case strings.Contains(r.URL.Path, "/api/inference/chat"):
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer eyJ") {
				t.Error("venice missing session JWT")
			}
			if !strings.Contains(string(body), `"modelId":"venice-model"`) {
				t.Errorf("venice payload %s", body)
			}
			w.Write([]byte("{\"kind\":\"meta\",\"id\":\"x\"}\n{\"kind\":\"content\",\"content\":\"venice-\"}\n{\"kind\":\"content\",\"content\":\"ok\"}\n"))
		// uc clerk mint (discovery + token)
		case strings.Contains(r.URL.Path, "/sessions/sess_uc/tokens"):
			w.Write([]byte(`{"object":"token","jwt":"` + fixtureJWT(map[string]any{"exp": float64(time.Now().Add(time.Minute).Unix())}) + `"}`))
		// zai
		case strings.Contains(r.URL.Path, "/api/v1/chats/new"):
			w.Write([]byte(`{"id":"chat-1"}`))
		case strings.Contains(r.URL.Path, "/api/v2/chat/completions"):
			if r.Header.Get("X-Signature") == "" || r.Header.Get("X-FE-Version") != "prod-fe-9.9.9" {
				t.Errorf("zai signature headers %q %q", r.Header.Get("X-Signature"), r.Header.Get("X-FE-Version"))
			}
			if !strings.Contains(string(body), `"captcha_verify_param":"proof-1"`) {
				t.Errorf("zai payload %s", body)
			}
			w.Write([]byte("data: {\"data\":{\"phase\":\"thinking\",\"delta_content\":\"hmm\"}}\n\ndata: {\"data\":{\"phase\":\"answer\",\"delta_content\":\"zai-ok\",\"done\":true}}\n\n"))
		// zed
		case strings.Contains(r.URL.Path, "/client/llm_tokens"):
			if r.Header.Get("Authorization") != "user-zed token-zed" {
				t.Errorf("zed user auth %q", r.Header.Get("Authorization"))
			}
			w.Write([]byte(`{"token":"llm-token"}`))
		case r.URL.Path == "/completions":
			if r.Header.Get("Authorization") != "Bearer llm-token" {
				t.Error("zed missing LLM token")
			}
			if !strings.Contains(string(body), `"provider":"anthropic"`) {
				t.Errorf("zed payload %s", body)
			}
			w.Write([]byte("{\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"zed-\"}}}\n{\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}}\n{\"status\":{\"type\":\"stream_ended\"}}\n"))
		// gemini
		case r.URL.Path == "/app":
			if !strings.Contains(r.Header.Get("Cookie"), "__Secure-1PSID=") {
				t.Error("gemini missing PSID cookie")
			}
			w.Write([]byte(`<script>window.WIZ_global_data={"SNlM0e":"at-token","cfb2h":"boq_build","FdrFJe":"sid-1"};</script>`))
		case strings.Contains(r.URL.Path, "StreamGenerate"):
			form, _ := url.ParseQuery(string(body))
			if form.Get("at") != "at-token" || !strings.Contains(form.Get("f.req"), "hi") {
				t.Errorf("gemini form at=%q f.req=%q", form.Get("at"), form.Get("f.req"))
			}
			inner1, _ := json.Marshal([]any{nil, []any{"cid", "rid"}, nil, nil, []any{[]any{"rcid", []any{"gemini-"}}}})
			inner2, _ := json.Marshal([]any{nil, []any{"cid", "rid"}, nil, nil, []any{[]any{"rcid", []any{"gemini-ok [cite: 1]"}}}})
			frame := func(inner []byte) string {
				raw, _ := json.Marshal([]any{[]any{"wrb.fr", nil, string(inner)}})
				return string(raw)
			}
			w.Write([]byte(")]}'\n\n42\n" + frame(inner1) + "\n87\n" + frame(inner2) + "\n"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	ctx := context.Background()
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	zaiSecret, _ := json.Marshal(map[string]string{
		"token":                fixtureJWT(map[string]any{"id": "user-zai"}),
		"captcha_verify_param": "proof-1",
	})
	zedSecret := `{"accessToken":"token-zed","userId":"user-zed","organizationId":"org-1"}`
	checks := []struct {
		slug, model, secret, want string
	}{
		{"v0-vercel-web", "v0-model", "session=abc", "v0-ok"},
		{"yuanbao-web", "deepseek-v3", "hy_user=u1; hy_token=t1; other=x", "yuanbao-ok"},
		{"veoaifree-web", "enhance", "", "a better prompt"},
		{"veoaifree-web", "veo", "", "https://cdn.example.test/out.mp4"},
		{"venice-web", "venice-model", "__client=" + fixtureJWT(map[string]any{"sub": "user_1"}), "venice-ok"},
		{"zai-web", "glm-5.3", string(zaiSecret), "zai-ok"},
		{"zed-hosted", "claude-sonnet-4-5", zedSecret, "zed-ok"},
		{"gemini-web", "gemini-3.1-pro", "__Secure-1PSID=psid; __Secure-1PSIDTS=ts", "gemini-ok"},
	}
	for _, check := range checks {
		result, err := Chat(ctx, check.slug, check.model, check.secret, body)
		if err != nil || result.Text != check.want {
			t.Fatalf("%s text %q err %v seen %v", check.slug, result.Text, err, seen)
		}
	}
}

// wsFixtureServer accepts one WebSocket, hands each client frame to
// onFrame and writes back the frames it returns.
func wsFixtureServer(t *testing.T, onFrame func(payload []byte) [][]byte) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		req, err := http.ReadRequest(reader)
		if err != nil {
			return
		}
		fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			wsAcceptKey(req.Header.Get("Sec-WebSocket-Key")))
		for {
			_, opcode, payload, err := readWSFrame(reader)
			if err != nil || opcode == wsOpClose {
				return
			}
			for _, reply := range onFrame(payload) {
				conn.Write(serverWSFrame(reply))
			}
		}
	}()
	return "ws://" + listener.Addr().String() + "/ws"
}

func serverWSFrame(payload []byte) []byte {
	out := []byte{0x81}
	switch {
	case len(payload) < 126:
		out = append(out, byte(len(payload)))
	case len(payload) <= 0xFFFF:
		out = append(out, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		out = append(out, 127, 0, 0, 0, 0,
			byte(len(payload)>>24), byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload)))
	}
	return append(out, payload...)
}

func TestUCWebSocketTurn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sessions/sess_uc/tokens") {
			w.Write([]byte(`{"jwt":"` + fixtureJWT(map[string]any{"exp": float64(time.Now().Add(time.Minute).Unix())}) + `"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	wsURL := wsFixtureServer(t, func(payload []byte) [][]byte {
		var frame map[string]any
		json.Unmarshal(payload, &frame)
		if frame["model"] != "gpt-5.5" || frame["user_identifier"] != "uid-1" {
			t.Errorf("uc frame %s", payload)
		}
		if _, banned := frame["max_tokens"]; banned {
			t.Error("uc frame must not carry max_tokens")
		}
		return [][]byte{
			[]byte(`{"message_type":"text","text":"uc-"}`),
			[]byte(`{"message_type":"text","end_of_stream":true,"raw_text":"uc-ok"}`),
		}
	})
	old := ucWSURL
	ucWSURL = func(uid, jwt string) string { return wsURL }
	defer func() { ucWSURL = old }()

	secret := `{"clientCookie":"` + fixtureJWT(map[string]any{"uid": "uid-1"}) + `","sid":"sess_uc","uid":"uid-1"}`
	result, err := Chat(context.Background(), "uc", "gpt-5.5", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil || result.Text != "uc-ok" {
		t.Fatalf("uc text %q err %v", result.Text, err)
	}
}

func TestCloudflarePlaygroundTurn(t *testing.T) {
	var frames []map[string]any
	wsURL := wsFixtureServer(t, func(payload []byte) [][]byte {
		var frame map[string]any
		json.Unmarshal(payload, &frame)
		frames = append(frames, frame)
		if frame["type"] != "cf_agent_use_chat_request" {
			return nil
		}
		id, _ := frame["id"].(string)
		reply := func(body string, done bool) []byte {
			raw, _ := json.Marshal(map[string]any{
				"type": "cf_agent_use_chat_response", "id": id, "body": body, "done": done,
			})
			return raw
		}
		return [][]byte{
			reply(`{"type":"text-delta","delta":"cf-"}`, false),
			reply(`{"type":"text-delta","delta":"ok"}`, false),
			reply(`{"type":"finish"}`, true),
		}
	})
	old := cfWSURL
	cfWSURL = func() string { return wsURL }
	defer func() { cfWSURL = old }()

	result, err := Chat(context.Background(), "cloudflare-playground", "", "",
		[]byte(`{"messages":[{"role":"system","content":"ignored"},{"role":"user","content":"hi"}]}`))
	if err != nil || result.Text != "cf-ok" {
		t.Fatalf("cf text %q err %v", result.Text, err)
	}
	if len(frames) != 3 || frames[1]["method"] != "setConfig" {
		t.Fatalf("cf frames %v", frames)
	}
	args, _ := frames[1]["args"].([]any)
	config, _ := args[0].(map[string]any)
	if config["model"] != "@cf/zai-org/glm-4.7-flash" {
		t.Fatalf("cf model %v", config["model"])
	}
}

func TestBrowserProvidersExplainWhenTransportIsOff(t *testing.T) {
	t.Setenv("WOWROUTER_BROWSER_TRANSPORT", "")
	t.Setenv("WOWROUTER_CHROMIUM_PATH", "")
	t.Setenv("WOWROUTER_BROWSER_PATH", "")
	t.Setenv("WOWROUTER_CDP_URL", "")
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	for _, check := range []struct{ slug, secret string }{
		{"chatgpt-web", "__Secure-next-auth.session-token=abc"},
		{"chatgpt-web-codex", "__Secure-next-auth.session-token=abc"},
		{"zai-web", fixtureJWT(map[string]any{"id": "user-zai"})},
	} {
		_, err := Chat(context.Background(), check.slug, "", check.secret, body)
		if err == nil || !strings.Contains(err.Error(), "WOWROUTER_BROWSER_TRANSPORT=1") {
			t.Fatalf("%s err %v", check.slug, err)
		}
	}
}

func TestWSFrameAndCDPEncoding(t *testing.T) {
	for _, size := range []int{0, 5, 200, 70000} {
		payload := []byte(strings.Repeat("x", size))
		frame := encodeWSFrame(wsOpText, payload, []byte{1, 2, 3, 4})
		fin, opcode, decoded, err := readWSFrame(bufio.NewReader(strings.NewReader(string(frame))))
		if err != nil || !fin || opcode != wsOpText || string(decoded) != string(payload) {
			t.Fatalf("size %d fin %v opcode %d err %v", size, fin, opcode, err)
		}
	}
	raw, err := encodeCDPCall(7, "session-1", "Runtime.evaluate", map[string]any{"expression": "1+1"})
	if err != nil {
		t.Fatal(err)
	}
	message, err := decodeCDPMessage(raw)
	if err != nil || message.ID != 7 || message.SessionID != "session-1" || message.Method != "Runtime.evaluate" {
		t.Fatalf("cdp message %+v err %v", message, err)
	}
	if got := parseCookieHeader("a=1; b=two=2; broken"); len(got) != 2 || got[1][1] != "two=2" {
		t.Fatalf("cookies %v", got)
	}
}

func TestGeminiRequestBodyShape(t *testing.T) {
	form := geminiRequestBody("hello gemini", "at-1")
	var outer []any
	if json.Unmarshal([]byte(form.Get("f.req")), &outer) != nil || len(outer) != 2 {
		t.Fatalf("f.req %s", form.Get("f.req"))
	}
	innerText, _ := outer[1].(string)
	if !strings.Contains(innerText, "hello gemini") || form.Get("at") != "at-1" {
		t.Fatalf("inner %s at %s", innerText, form.Get("at"))
	}
}
