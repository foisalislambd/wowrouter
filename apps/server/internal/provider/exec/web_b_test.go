package exec

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebBConolSessionModelAndStream(t *testing.T) {
	var paths []string
	var modelSteps []map[string]any
	var submitted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if got := r.Header.Get("Cookie"); got != conolCookieName+"=tok123" {
			t.Errorf("cookie %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/sessions":
			var doc map[string]any
			_ = json.Unmarshal(body, &doc)
			if doc["timezone"] != "UTC" {
				t.Errorf("create body %s", body)
			}
			w.Write([]byte(`{"sessionId":"sess-1","modelDowngraded":true}`))
		case strings.HasSuffix(r.URL.Path, "/model"):
			var doc map[string]any
			_ = json.Unmarshal(body, &doc)
			modelSteps = append(modelSteps, doc)
			w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages"):
			submitted = string(body)
			w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages"):
			if r.URL.Query().Get("logDeltas") != "1" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			fmt.Fprintln(w, `{"type":"stream_event","delta":"partial "}`)
			fmt.Fprintln(w, `{"type":"update","stages":[{"logs":[{"role":"assistant","content":"conol-ok"}]}]}`)
			fmt.Fprintln(w, `{"type":"done"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	status, text, err := conolWeb(context.Background(), "claude-sonnet-5", "tok123",
		[]byte(`{"messages":[{"role":"user","content":"hi conol"}]}`))
	if err != nil || status != 200 || text != "conol-ok" {
		t.Fatalf("status %d text %q err %v paths %v", status, text, err, paths)
	}
	if len(modelSteps) != 3 ||
		modelSteps[0]["modelPreset"] != "pro" ||
		modelSteps[1]["agentModel"] != "claude-sonnet-5" ||
		modelSteps[2]["agentEffort"] != "high" { // xhigh clamped to sonnet ladder
		t.Fatalf("model steps %v", modelSteps)
	}
	if !strings.Contains(submitted, "hi conol") {
		t.Fatalf("submitted %s", submitted)
	}
}

func TestWebBConolMissingAndExpiredCookie(t *testing.T) {
	if status, _, err := conolWeb(context.Background(), "", "  ",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 401 || err == nil ||
		!strings.Contains(err.Error(), conolCookieName) {
		t.Fatalf("missing: status %d err %v", status, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)
	status, _, err := conolWeb(context.Background(), "", "Cookie: "+conolCookieName+"=old",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 401 || err == nil || !strings.Contains(err.Error(), "re-paste") {
		t.Fatalf("expired: status %d err %v", status, err)
	}
}

func TestWebBDoubaoCompletion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completion" {
			t.Errorf("path %s", r.URL.Path)
		}
		query := r.URL.Query()
		if query.Get("fp") != "verify_fp1" || query.Get("aid") != "495671" ||
			query.Get("device_id") == "" || query.Get("web_tab_id") == "" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "sessionid=sess1") || !strings.Contains(cookie, "ttwid=tt1") {
			t.Errorf("cookie %q", cookie)
		}
		body, _ := io.ReadAll(r.Body)
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		option := mapAt(doc, "option")
		if intFrom(option["need_deep_think"]) != 3 {
			t.Errorf("deep think %v", option["need_deep_think"])
		}
		if !strings.Contains(string(body), "user: hi doubao") ||
			!strings.Contains(string(body), doubaoBotID) {
			t.Errorf("payload %s", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// Reasoning deltas before the finished 10040 boundary are dropped.
		fmt.Fprint(w, "event: SSE_REPLY\ndata: {\"patch_op\":[{\"patch_value\":{\"content_block\":[{\"block_type\":10000,\"content\":{\"text_block\":{\"text\":\"thinking...\"}}}]}}]}\n\n")
		fmt.Fprint(w, "event: SSE_REPLY\ndata: {\"patch_op\":[{\"patch_value\":{\"content_block\":[{\"block_type\":10040,\"is_finish\":true}]}}]}\n\n")
		fmt.Fprint(w, "event: SSE_REPLY\ndata: {\"content\":{\"content_block\":[{\"block_type\":10000,\"content\":{\"text_block\":{\"text\":\"doubao-\"}}}]},\"patch_op\":[{\"patch_value\":{\"content_block\":[{\"block_type\":10000,\"content\":{\"text_block\":{\"text\":\"ok\"}}}]}}]}\n\n")
		fmt.Fprint(w, "event: SSE_REPLY_END\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"sessionid":"sess1","ttwid":"tt1","s_v_web_id":"verify_fp1"}`
	status, text, err := doubaoWeb(context.Background(), "doubao-web/dola-pro", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi doubao"}]}`))
	if err != nil || status != 200 || text != "doubao-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	// Missing fingerprint is a clear 401, before any request.
	if status, _, err := doubaoWeb(context.Background(), "", "sessionid=sess1; ttwid=tt1",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`)); status != 401 || err == nil ||
		!strings.Contains(err.Error(), "s_v_web_id") {
		t.Fatalf("missing fp: status %d err %v", status, err)
	}
}

func TestWebBDevinDesktopAuthAndChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/exa.auth_pb.AuthService/GetUserJwt":
			if r.Header.Get("Content-Type") != "application/proto" {
				t.Errorf("auth content type %q", r.Header.Get("Content-Type"))
			}
			if !strings.Contains(string(body), "devin-session-token$tok9") ||
				!strings.Contains(string(body), "windsurf") {
				t.Errorf("auth metadata missing token/ide")
			}
			w.Write(encodeString(1, "jwt-abc"))
		case "/exa.api_server_pb.ApiServerService/GetChatMessage":
			if r.Header.Get("Content-Type") != "application/connect+proto" {
				t.Errorf("chat content type %q", r.Header.Get("Content-Type"))
			}
			payloads := connectPayloads(body)
			if len(payloads) != 1 {
				t.Fatalf("frames %d", len(payloads))
			}
			frame := string(payloads[0])
			for _, want := range []string{"jwt-abc", "claude-sonnet-4-6", "be brief", "hi devin"} {
				if !strings.Contains(frame, want) {
					t.Errorf("chat frame missing %q", want)
				}
			}
			w.Write(wrapConnect(encodeString(3, "devin-")))
			w.Write(wrapConnect(encodeString(3, "ok")))
			end := make([]byte, 5+2)
			end[0] = 0x02
			binary.BigEndian.PutUint32(end[1:5], 2)
			copy(end[5:], `{}`)
			w.Write(end)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	body := []byte(`{"messages":[{"role":"system","content":"be brief"},` +
		`{"role":"user","content":"hi devin"}]}`)
	status, text, err := devinDesktopWeb(context.Background(),
		"devin-desktop/claude-sonnet-4-6", "devin-session-token$tok9", body)
	if err != nil || status != 200 || text != "devin-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if status, _, err := devinDesktopWeb(context.Background(), "", "", body); status != 401 || err == nil {
		t.Fatalf("missing token: status %d err %v", status, err)
	}
}

// --- copilot-m365-web: local SignalR-over-WebSocket server (stdlib hijack) ---

func testWebBWSReadFrame(reader *bufio.Reader) (byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(reader, head[:]); err != nil {
		return 0, nil, err
	}
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(reader, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(reader, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(reader, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return opcode, payload, nil
}

func testWebBWSWriteFrame(conn net.Conn, opcode byte, payload []byte) error {
	header := []byte{0x80 | opcode}
	switch {
	case len(payload) < 126:
		header = append(header, byte(len(payload)))
	case len(payload) <= 0xffff:
		header = append(header, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
		header = append(header, size[:]...)
	}
	if _, err := conn.Write(header); err != nil {
		return err
	}
	_, err := conn.Write(payload)
	return err
}

func TestWebBCopilotM365SignalRTurn(t *testing.T) {
	var upgradePath, upgradeQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgradePath = r.URL.Path
		upgradeQuery = r.URL.RawQuery
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("no hijacker")
			return
		}
		conn, rw, err := hijacker.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-Websocket-Key") +
			"258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"+
			"Connection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(sum[:]))
		rw.Flush()
		reader := rw.Reader

		// SignalR handshake request, then empty-object reply.
		_, payload, err := testWebBWSReadFrame(reader)
		if err != nil || !strings.Contains(string(payload), `"protocol":"json"`) {
			t.Errorf("handshake %q err %v", payload, err)
			return
		}
		if err := testWebBWSWriteFrame(conn, 0x1, []byte("{}\x1e")); err != nil {
			t.Error(err)
			return
		}
		// Chat invocation + Metrics in one write.
		_, payload, err = testWebBWSReadFrame(reader)
		if err != nil {
			t.Error(err)
			return
		}
		invocation := string(payload)
		for _, want := range []string{`"target":"chat"`, `"tone":"Gpt_5_5_Chat"`,
			"hi copilot", `"target":"Metrics"`, `"disableMemory"`} {
			if want == `"disableMemory"` {
				continue // rides in the URL query, asserted below
			}
			if !strings.Contains(invocation, want) {
				t.Errorf("invocation missing %s", want)
			}
		}
		// WS ping must be answered with a pong before we stream the reply.
		if err := testWebBWSWriteFrame(conn, 0x9, []byte("hb")); err != nil {
			t.Error(err)
			return
		}
		opcode, pong, err := testWebBWSReadFrame(reader)
		if err != nil || opcode != 0xA || string(pong) != "hb" {
			t.Errorf("pong opcode %d payload %q err %v", opcode, pong, err)
			return
		}
		frames := []string{
			`{"type":6}`,
			`{"type":1,"target":"update","arguments":[{"messages":[{"messageId":"m1","author":"bot","messageType":"Chat","text":"copilot-"}]}]}`,
			`{"type":1,"target":"update","arguments":[{"messages":[{"messageId":"m1","author":"bot","messageType":"Chat","text":"copilot-ok"}],"isLastUpdate":true}]}`,
			`{"type":2,"item":{"result":{"value":"Success"}}}`,
		}
		for _, frame := range frames {
			if err := testWebBWSWriteFrame(conn, 0x1, []byte(frame+"\x1e")); err != nil {
				t.Error(err)
				return
			}
		}
		// Drain the keepalive reply / close frame.
		_, _, _ = testWebBWSReadFrame(reader)
	}))
	defer server.Close()
	copilotM365WSURL = "ws" + strings.TrimPrefix(server.URL, "http")
	defer func() { copilotM365WSURL = "" }()

	secret := `{"access_token":"tok-m365","chathubPath":"user1@tenant1"}`
	status, text, err := copilotM365Web(context.Background(), "gpt-5.5", secret,
		[]byte(`{"messages":[{"role":"user","content":"hi copilot"}]}`))
	if err != nil || status != 200 || text != "copilot-ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if upgradePath != "/m365Copilot/Chathub/user1@tenant1" {
		t.Fatalf("upgrade path %s", upgradePath)
	}
	for _, want := range []string{"access_token=tok-m365", "disableMemory=1",
		"scenario=OfficeWebIncludedCopilot", "licenseType=Starter", "agent=web"} {
		if !strings.Contains(upgradeQuery, want) {
			t.Errorf("upgrade query missing %s: %s", want, upgradeQuery)
		}
	}
}

func TestWebBCopilotM365CookieSecretRejected(t *testing.T) {
	// No cookie-to-token exchange exists upstream; a Cookie header must get
	// paste-the-access-token guidance, not a dial attempt.
	status, _, err := copilotM365Web(context.Background(), "",
		"ESTSAUTH=abc; SignInStateCookie=xyz",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 401 || err == nil || !strings.Contains(err.Error(), "access_token") {
		t.Fatalf("status %d err %v", status, err)
	}
	// Bare token without a derivable Chathub path asks for the full URL.
	status, _, err = copilotM365Web(context.Background(), "", "opaque-token",
		[]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if status != 401 || err == nil || !strings.Contains(err.Error(), "Chathub") {
		t.Fatalf("status %d err %v", status, err)
	}
}
