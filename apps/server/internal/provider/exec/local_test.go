package exec

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeBinary(t *testing.T, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake shell binaries are POSIX only")
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const chatBody = `{"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}]}`

func allowCLI(bin string) context.Context {
	return WithLocalCLI(context.Background(), LocalCLIPolicy{Enabled: true, Allow: []string{bin}})
}

func TestAuggieTextPipe(t *testing.T) {
	bin := writeFakeBinary(t, "auggie", `
if [ "$1" = "model" ]; then echo "[sonnet4.6] Sonnet"; exit 0; fi
case "$*" in *"--print --model sonnet4.6 --"*) ;; *) echo "bad args: $*" >&2; exit 3;; esac
cat >/dev/null
echo "auggie-ok"
`)
	t.Setenv("AUGGIE_BIN", bin)
	result, err := Chat(allowCLI(bin), "auggie", "claude-sonnet-4.6", "", []byte(chatBody))
	if err != nil || result.Text != "auggie-ok" || result.Status != 200 {
		t.Fatalf("result %+v err %v", result, err)
	}
	if _, err := Chat(allowCLI(bin), "auggie", "-evil", "", []byte(chatBody)); err == nil {
		t.Fatal("flag-smuggling model accepted")
	}
	if _, err := Chat(allowCLI(bin), "auggie", "no-such-model", "", []byte(chatBody)); err == nil ||
		!strings.Contains(err.Error(), "unknown Auggie model") {
		t.Fatalf("unknown model err %v", err)
	}
}

func TestAuggieQuotaAndMissing(t *testing.T) {
	bin := writeFakeBinary(t, "auggie", `cat >/dev/null; echo "You have run out of usage for this month"`)
	t.Setenv("AUGGIE_BIN", bin)
	result, err := Chat(allowCLI(bin), "auggie", "sonnet4.6", "", []byte(chatBody))
	if err == nil || result.Status != http.StatusTooManyRequests {
		t.Fatalf("quota result %+v err %v", result, err)
	}
	t.Setenv("AUGGIE_BIN", filepath.Join(t.TempDir(), "absent"))
	result, err = Chat(allowCLI(bin), "auggie", "sonnet4.6", "", []byte(chatBody))
	if err == nil || result.Status != http.StatusServiceUnavailable ||
		!strings.Contains(err.Error(), "auggie login") {
		t.Fatalf("missing result %+v err %v", result, err)
	}
}

const devinFake = `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id" ;;
    *'"method":"session/new"'*)
      case "$line" in *'"mcpServers":[]'*) ;; *) echo "missing mcpServers" >&2; exit 3;; esac
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s1"}}\n' "$id" ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"devin-"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id" ;;
  esac
done
`

func TestDevinACP(t *testing.T) {
	bin := writeFakeBinary(t, "devin", devinFake)
	t.Setenv("CLI_DEVIN_BIN", bin)
	result, err := Chat(allowCLI(bin), "devin-cli", "swe-1-7", "key-123", []byte(chatBody))
	if err != nil || result.Text != "devin-ok" {
		t.Fatalf("result %+v err %v", result, err)
	}
}

func TestDevinAgenticNeedsIsolatedHome(t *testing.T) {
	bin := writeFakeBinary(t, "devin", devinFake)
	t.Setenv("CLI_DEVIN_AGENTIC_BIN", bin)
	t.Setenv("DEVIN_AGENTIC_HOME", "")
	result, err := Chat(allowCLI(bin), "devin-cli-agentic", "swe-1-7", "", []byte(chatBody))
	if err == nil || result.Status != http.StatusServiceUnavailable ||
		!strings.Contains(err.Error(), "DEVIN_AGENTIC_HOME") {
		t.Fatalf("unconfigured result %+v err %v", result, err)
	}
	home := filepath.Join(t.TempDir(), ".sandbox", "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVIN_AGENTIC_HOME", home)
	result, err = Chat(allowCLI(bin), "devin-cli-agentic", "swe-1-7", "", []byte(chatBody))
	if err != nil || result.Text != "devin-ok" {
		t.Fatalf("agentic result %+v err %v", result, err)
	}
}

const codexFake = `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id" ;;
    *'"method":"thread/start"'*)
      case "$line" in *'"approvalPolicy":"never"'*'"sandbox":"workspace-write"'*) ;; *) echo "bad policy: $line" >&2; exit 3;; esac
      printf '{"jsonrpc":"2.0","id":%s,"result":{"thread":{"id":"t1"}}}\n' "$id" ;;
    *'"method":"turn/start"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"turn":{"status":"inProgress"}}}\n' "$id"
      printf '{"jsonrpc":"2.0","id":99,"method":"item/commandExecution/requestApproval","params":{}}\n'
      IFS= read -r reply
      case "$reply" in *'"decision":"denied"'*) text="codex-ok" ;; *) text="approved-bad" ;; esac
      printf '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"%s"}}\n' "$text"
      printf '{"jsonrpc":"2.0","method":"turn/completed","params":{}}\n' ;;
  esac
done
`

func TestCodexAppServerStdio(t *testing.T) {
	bin := writeFakeBinary(t, "codex", codexFake)
	t.Setenv("CODEX_BIN", bin)
	t.Setenv("WOWROUTER_CODEX_APPSERVER_WS", "")
	t.Setenv("OMNIROUTE_CODEX_APPSERVER_WS", "")
	result, err := Chat(allowCLI(bin), "codex-app-server", "gpt-5.5", "", []byte(chatBody))
	if err != nil || result.Text != "codex-ok" {
		t.Fatalf("result %+v err %v", result, err)
	}
}

func TestZcodeAppServer(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available for the binary-frame fake")
	}
	script := `
import sys, json
def vql(n):
    out = b""
    while True:
        b = n % 128; n //= 128
        if n: b |= 0x80
        out += bytes([b])
        if not n: return out
def enc(v):
    if isinstance(v, str):
        raw = v.encode(); return b"\x01" + vql(len(raw)) + raw
    if isinstance(v, int):
        return b"\x06" + vql(v)
    if isinstance(v, list):
        return b"\x04" + vql(len(v)) + b"".join(enc(x) for x in v)
    raw = json.dumps(v).encode(); return b"\x05" + vql(len(raw)) + raw
def dec(data, off):
    kind = data[off]; off += 1
    if kind == 0: return None, off
    if kind in (1, 2, 5):
        length, off = read_vql(data, off)
        raw = data[off:off+length]; off += length
        if kind == 1: return raw.decode(), off
        if kind == 5: return json.loads(raw), off
        return raw, off
    if kind == 4:
        count, off = read_vql(data, off); vals = []
        for _ in range(count):
            v, off = dec(data, off); vals.append(v)
        return vals, off
    if kind == 6:
        return read_vql(data, off)
    raise ValueError(kind)
def read_vql(data, off):
    value = 0; mult = 1
    while True:
        b = data[off]; off += 1
        value += (b & 0x7f) * mult
        if not b & 0x80: return value, off
        mult *= 128
def frame(header, payload):
    body = enc(header) + enc(payload)
    return b"\x01" + (0).to_bytes(4, "big") + (0).to_bytes(4, "big") + len(body).to_bytes(4, "big") + body
out = sys.stdout.buffer; inp = sys.stdin.buffer
out.write(b'{"type":"zcode-hello"}\n'); out.flush()
ack = inp.readline()
assert b"zcode-hello-ack" in ack, ack
out.write(frame([200], {})); out.flush()
while True:
    head = inp.read(13)
    if len(head) < 13: break
    length = int.from_bytes(head[9:13], "big")
    body = inp.read(length)
    header, off = dec(body, 0)
    args, off = dec(body, off)
    _, req_id, channel, method = header
    if method == "initialize":
        payload = {"available": True}
    elif method == "getView":
        payload = {"providers": [{"providerId": "builtin:zai-coding-plan", "models": [
            {"modelId": "glm-5.2", "config": {"enabled": True, "optionSpecs": {
                "reasoningLevel": {"values": ["low", "high"]},
                "maxOutputTokens": {"max": 8192}}}}]}]}
    elif method == "generateWorkspaceText":
        req = args[0]
        assert req["selection"]["providerId"] == "builtin:zai-coding-plan", req
        assert req["selection"]["options"]["reasoningLevel"] == "high", req
        assert req["maxOutputTokens"] == 8192, req
        payload = {"text": "zcode-ok", "finishReason": "stop"}
    else:
        payload = {}
    out.write(frame([201, req_id], payload)); out.flush()
`
	bin := writeFakeBinary(t, "zcode", "exec python3 -c '"+strings.ReplaceAll(script, "'", "'\\''")+"'\n")
	t.Setenv("ZCODE_BIN", bin)
	t.Setenv("ZCODE_SERVER_RUNTIME_ROOT", t.TempDir())
	t.Setenv("ZCODE_ARGS", `[]`)
	result, err := Chat(allowCLI(bin), "zcode", "glm-5.2", "", []byte(chatBody))
	if err != nil || result.Text != "zcode-ok" {
		t.Fatalf("result %+v err %v", result, err)
	}
	if _, err := Chat(allowCLI(bin), "zcode", "glm-9", "", []byte(chatBody)); err == nil {
		t.Fatal("unknown zcode model accepted")
	}
}

func TestQwenworkSignedChat(t *testing.T) {
	var sawCatalog, sawChat bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer COSY.") ||
			r.Header.Get("Cosy-Key") == "" || r.Header.Get("Cosy-User") != "user-1" {
			t.Errorf("missing COSY headers: %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "/model/list"):
			sawCatalog = true
			w.Write([]byte(`{"qwork":[{"key":"pro","display_name":"Pro","max_output_tokens":4096,"source":"system"}]}`))
		case strings.Contains(r.URL.Path, "agent_chat_generation"):
			sawChat = true
			if r.Header.Get("X-Model-Key") != "pro" || !strings.Contains(string(body), `"chat_task":"FREE_INPUT"`) {
				t.Errorf("chat request %s headers %v", body, r.Header)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"qwen-\"}}]}\n\n" +
				"data: {\"statusCodeValue\":200,\"body\":\"{\\\"choices\\\":[{\\\"delta\\\":{\\\"content\\\":\\\"ok\\\"}}]}\"}\n\n" +
				"data: [DONE]\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	secret := `{"access_token":"tok-1","userId":"user-1","machineId":"machine-1","enterpriseHost":"qwenwork.example.com"}`
	result, err := Chat(context.Background(), "qwenwork-enterprise", "pro", secret, []byte(chatBody))
	if err != nil || result.Text != "qwen-ok" || !sawCatalog || !sawChat {
		t.Fatalf("result %+v err %v catalog %v chat %v", result, err, sawCatalog, sawChat)
	}
	// Enterprise without a host is a clear configuration error.
	result, err = Chat(context.Background(), "qwenwork-enterprise", "pro", "tok-1", []byte(chatBody))
	if err == nil || result.Status != http.StatusBadRequest ||
		!strings.Contains(err.Error(), "enterprise host") {
		t.Fatalf("no-host result %+v err %v", result, err)
	}
}

func TestRenderhourMediaJob(t *testing.T) {
	t.Setenv("RENDERHOUR_POLL_MS", "1")
	var uploaded bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rh_test" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/v1/uploads":
			uploaded = true
			w.Write([]byte(`{"id":"asset-1"}`))
		case r.URL.Path == "/v1/generations" && r.Method == http.MethodPost:
			if r.Header.Get("Idempotency-Key") == "" ||
				!strings.Contains(string(body), `"aspect_ratio":"16:9"`) ||
				!strings.Contains(string(body), `"references":["asset-1"]`) {
				t.Errorf("job request %s", body)
			}
			w.Write([]byte(`{"id":"job-1","status":"running"}`))
		case r.URL.Path == "/v1/generations/job-1":
			w.Write([]byte(`{"id":"job-1","status":"succeeded","outputs":[{"asset_id":"a","content_type":"image/png","url":"https://cdn.example/img.png"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	// 1x1 transparent PNG as a data URI reference.
	png := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8Xw8AAwMCAO+ip1sAAAAASUVORK5CYII="
	result, err := GenerateMedia(context.Background(), "renderhour", "nano-banana-pro",
		"rh_test", "a cat", "1792x1024", png, 2, "image")
	if err != nil || result.Status != 200 || !uploaded ||
		!strings.Contains(string(result.Payload), "https://cdn.example/img.png") {
		t.Fatalf("result %+v err %v uploaded %v", result, err, uploaded)
	}
	// Chat on a media provider points at the images endpoint.
	chatResult, err := Chat(context.Background(), "renderhour", "nano-banana-pro", "rh_test", []byte(chatBody))
	if err == nil || chatResult.Status != http.StatusBadRequest ||
		!strings.Contains(err.Error(), "/v1/images/generations") {
		t.Fatalf("chat guard %+v err %v", chatResult, err)
	}
}

func TestFireflyImageJob(t *testing.T) {
	t.Setenv("ADOBE_FIREFLY_POLL_MS", "1")
	jwt := "eyJhbGciOiJSUzI1NiJ9.eyJ1c2VyX2lkIjoiYUBBZG9iZUlEIn0.signaturepart"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "generate-async"):
			if r.Header.Get("Authorization") != "Bearer "+jwt || r.Header.Get("x-api-key") == "" {
				t.Errorf("firefly headers %v", r.Header)
			}
			if !strings.Contains(string(body), `"modelId":"gemini-flash"`) ||
				!strings.Contains(string(body), `"modelVersion":"nano-banana-2"`) {
				t.Errorf("firefly payload %s", body)
			}
			w.Write([]byte(`{"links":{"result":"https://firefly-epo855232.adobe.io/v2/jobs/result/job-9"}}`))
		case strings.Contains(r.URL.Path, "/v2/jobs/result/job-9"):
			if r.URL.Query().Get("host") != "firefly-epo855232.adobe.io" {
				t.Errorf("poll host param %q", r.URL.Query().Get("host"))
			}
			w.Write([]byte(`{"status":"SUCCEEDED","outputs":[{"image":{"presignedUrl":"https://cdn.example/firefly.png"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	SetRoundTripper(rewriteHost(server.URL))
	defer SetRoundTripper(nil)

	result, err := GenerateMedia(context.Background(), "adobe-firefly", "nano-banana-pro",
		jwt, "a lighthouse", "1792x1024", "", 1, "image")
	if err != nil || result.Status != 200 ||
		!strings.Contains(string(result.Payload), "https://cdn.example/firefly.png") {
		t.Fatalf("result %+v err %v", result, err)
	}
	if got := normalizeFireflyPollURL("https://firefly-epo855232.adobe.io/v2/jobs/result/job-9"); got !=
		"https://bks-epo8552.adobe.io/v2/jobs/result/job-9?host=firefly-epo855232.adobe.io" {
		t.Fatal(got)
	}
}

func TestZedKeychainParsing(t *testing.T) {
	output := "label = zed-openai\nsecret = sk-test-123\ncreated = 2026-01-01\n" +
		"attribute.account = api-key\nattribute.service = zed-openai\n\n" +
		"label = zed-anthropic\nsecret = sk-ant-test\n" +
		"attribute.account = token\nattribute.service = zed-anthropic\n"
	creds := parseSecretToolSearch(output, "")
	if len(creds) != 2 || creds[0].Provider != "openai" || creds[1].Provider != "anthropic" {
		t.Fatalf("creds %+v", creds)
	}
	if creds[0].Fingerprint() == "" || len(creds[0].Fingerprint()) != 16 {
		t.Fatal(creds[0].Fingerprint())
	}
	if slug := zedProviderSlug("zed-google", "api-key"); slug != "gemini" {
		t.Fatal(slug)
	}
	// Chat on zed points at the import endpoints.
	result, err := Chat(context.Background(), "zed", "gpt-5", "", []byte(chatBody))
	if err == nil || result.Status != http.StatusBadRequest ||
		!strings.Contains(err.Error(), "/api/providers/zed/discover") {
		t.Fatalf("zed chat guard %+v err %v", result, err)
	}
}

func TestLocalProvidersCatalog(t *testing.T) {
	seen := map[string]LocalInfo{}
	for _, info := range LocalProviders() {
		seen[info.Slug] = info
		if info.Install == "" || info.Login == "" {
			t.Fatalf("provider %s missing install/login steps", info.Slug)
		}
	}
	for _, slug := range []string{"auggie", "codex-app-server", "devin-cli",
		"devin-cli-agentic", "zcode", "zed", "qwenwork-enterprise",
		"renderhour", "adobe-firefly", "kilocode"} {
		if _, ok := seen[slug]; !ok {
			t.Fatalf("missing local provider %s", slug)
		}
	}
	if !strings.Contains(seen["kilocode"].Login, "app.kilo.ai") {
		t.Fatal("kilocode token-paste path not documented")
	}
}

func TestCodexAppServerWebSocket(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cap-token" {
			t.Errorf("capability token header %q", r.Header.Get("Authorization"))
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("no hijacker")
		}
		conn, buf, err := hijacker.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: x\r\n\r\n")
		buf.Flush()
		transport := &wsTransport{conn: conn, reader: buf.Reader}
		for {
			raw, err := transport.Recv()
			if err != nil {
				return
			}
			line := string(raw)
			id := ""
			if start := strings.Index(line, `"id":`); start >= 0 {
				rest := line[start+5:]
				end := strings.IndexAny(rest, ",}")
				id = rest[:end]
			}
			switch {
			case strings.Contains(line, `"method":"initialize"`):
				transport.writeFrame(0x1, []byte(`{"jsonrpc":"2.0","id":`+id+`,"result":{}}`))
			case strings.Contains(line, `"method":"thread/start"`):
				transport.writeFrame(0x1, []byte(`{"jsonrpc":"2.0","id":`+id+`,"result":{"thread":{"id":"t1"}}}`))
			case strings.Contains(line, `"method":"turn/start"`):
				transport.writeFrame(0x1, []byte(`{"jsonrpc":"2.0","id":`+id+`,"result":{}}`))
				transport.writeFrame(0x1, []byte(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"ws-ok"}}`))
				transport.writeFrame(0x1, []byte(`{"jsonrpc":"2.0","method":"turn/completed","params":{}}`))
				return
			}
		}
	}))
	defer server.Close()
	t.Setenv("WOWROUTER_CODEX_APPSERVER_WS", "ws"+strings.TrimPrefix(server.URL, "http"))
	t.Setenv("WOWROUTER_CODEX_APPSERVER_WS_TOKEN", "cap-token")
	result, err := Chat(context.Background(), "codex-app-server", "gpt-5.5", "", []byte(chatBody))
	if err != nil || result.Text != "ws-ok" {
		t.Fatalf("ws result %+v err %v", result, err)
	}
}
