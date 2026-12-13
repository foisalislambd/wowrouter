package exec

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type b1RoundTripFunc func(*http.Request) (*http.Response, error)

func (fn b1RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func b1Response(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func b1ChatBody(text string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"messages": []map[string]string{{"role": "user", "content": text}},
	})
	return raw
}

func TestB1SM3KnownVectors(t *testing.T) {
	if got := hex.EncodeToString(b1SM3([]byte("abc"))); got != "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0" {
		t.Fatalf("sm3(abc) = %s", got)
	}
	if got := hex.EncodeToString(b1SM3(nil)); got != "1ab21d8355cfa17f8e61194831e81a8f22bec8c728fefb747ed035eb5082aa2b" {
		t.Fatalf("sm3() = %s", got)
	}
}

func TestB1LMArenaChatAndCookieChunks(t *testing.T) {
	var seenCookie string
	var seenBody map[string]any
	SetRoundTripper(b1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "arena.ai" || req.URL.Path != "/nextjs-api/stream/create-evaluation" {
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
		}
		seenCookie = req.Header.Get("Cookie")
		if req.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("accept = %q", req.Header.Get("Accept"))
		}
		raw, _ := io.ReadAll(req.Body)
		if err := json.Unmarshal(raw, &seenBody); err != nil {
			t.Errorf("body: %v", err)
		}
		return b1Response(req, 200, "a2:{\"heartbeat\":true}\na0:\"Hel\"\nag:\"thinking aloud\"\na0:\"lo\"\nad:{\"finishReason\":\"stop\"}\n"), nil
	}))
	defer SetRoundTripper(nil)

	secret := "arena-auth-prod-v1.0=chunkA; arena-auth-prod-v1.1=chunkB; cf_clearance=cfvalue"
	status, text, err := lmarenaWeb(context.Background(), "claude-sonnet-5", secret, b1ChatBody("hi arena"))
	if err != nil || status != 200 || text != "Hello" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if seenCookie != "arena-auth-prod-v1=chunkAchunkB; cf_clearance=cfvalue" {
		t.Fatalf("cookie = %q", seenCookie)
	}
	if seenBody["mode"] != "direct-battle" || seenBody["modality"] != "chat" {
		t.Fatalf("body = %v", seenBody)
	}
	if seenBody["modelAId"] != "019f19f2-41f1-7c6d-9891-48d02fd9952c" {
		t.Fatalf("modelAId = %v", seenBody["modelAId"])
	}
	userMessage, _ := seenBody["userMessage"].(map[string]any)
	if userMessage["content"] != "hi arena" {
		t.Fatalf("userMessage = %v", userMessage)
	}
	if seenBody["recaptchaV3Token"] != nil {
		t.Fatalf("recaptcha = %v", seenBody["recaptchaV3Token"])
	}
	for _, key := range []string{"id", "userMessageId", "modelAMessageId"} {
		id, _ := seenBody[key].(string)
		if !b1UUIDRe.MatchString(id) || id[14] != '7' {
			t.Fatalf("%s = %q, want uuidv7", key, id)
		}
	}
}

func TestB1LMArenaErrors(t *testing.T) {
	if _, _, err := lmarenaWeb(context.Background(), "gpt-5.5-instant", "", b1ChatBody("hi")); err == nil ||
		!strings.Contains(err.Error(), "session cookie") {
		t.Fatalf("missing cookie err = %v", err)
	}
	SetRoundTripper(b1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return b1Response(req, 403, "<!DOCTYPE html><title>Just a moment...</title>"), nil
	}))
	defer SetRoundTripper(nil)
	status, _, err := lmarenaWeb(context.Background(), "gpt-5.5-instant", "arena-auth-prod-v1=stale", b1ChatBody("hi"))
	if status != 403 || err == nil || !strings.Contains(err.Error(), "Cloudflare") {
		t.Fatalf("status %d err %v", status, err)
	}
}

// b1MaxaiFixture serves the public bundle (app + signer chunks with
// synthetic constants) and captures the signed chat request.
type b1MaxaiFixture struct {
	t           *testing.T
	chatHeaders http.Header
	chatBody    map[string]any
	chatRaw     string
	refreshSeen bool
}

const (
	b1MaxaiTestHmacKey  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	b1MaxaiTestAESKey   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	b1MaxaiTestDocIDKey = "11111111-2222-4333-8444-555555555555"
	b1MaxaiTestCtxKey   = "cccccccccccccccccccccccccccccccccccccccc"
)

func b1Hex(s string) string { return hex.EncodeToString([]byte(s)) }

func (f *b1MaxaiFixture) roundTrip(req *http.Request) (*http.Response, error) {
	switch {
	case req.URL.Host == "www.maxai.co" && req.URL.Path == "/app/":
		return b1Response(req, 200, `<script src="/_next/static/chunks/pages/_app-abc123.js"></script>`+
			`<script src="/_next/static/chunks/86042-def456.js"></script>`), nil
	case strings.Contains(req.URL.Path, "pages/_app-"):
		js := fmt.Sprintf(`var a=%q,b=%q,c=%q,d="webpage_9.8.7";`+
			`x={Mn:function(){return a},Rl:function(){return b},U0:function(){return c}}`,
			b1MaxaiTestHmacKey, b1MaxaiTestAESKey, b1MaxaiTestDocIDKey)
		return b1Response(req, 200, js), nil
	case strings.Contains(req.URL.Path, "86042-"):
		js := fmt.Sprintf(`payload={"%s":{a:""}};names=[(0,r.nj)("%s"),(0,r.nj)("%s")]`,
			b1MaxaiTestCtxKey, b1Hex("X-Authorization"), b1Hex("X-Client-Domain"))
		return b1Response(req, 200, js), nil
	case req.URL.Path == "/oauth/refresh_access_token":
		f.refreshSeen = true
		if req.Header.Get("Authorization") != "Bearer refresh-fixture" {
			f.t.Errorf("refresh auth = %q", req.Header.Get("Authorization"))
		}
		return b1Response(req, 200, `{"data":{"access_token":"fresh-access-fixture"}}`), nil
	case req.URL.Path == "/app/upload_document":
		return b1Response(req, 200, `data: {"event":"upload_done"}`+"\n"), nil
	case req.URL.Path == "/gpt/cwc/chat":
		f.chatHeaders = req.Header.Clone()
		raw, _ := io.ReadAll(req.Body)
		f.chatRaw = string(raw)
		if err := json.Unmarshal(raw, &f.chatBody); err != nil {
			f.t.Errorf("chat body: %v", err)
		}
		return b1Response(req, 200,
			"data: {\"data_key\":\"text\",\"need_merge\":true,\"text\":\"<think>secret plan</think>Max\"}\n\n"+
				"data: {\"data_key\":\"text\",\"need_merge\":true,\"text\":\"AI ok\"}\n\n"+
				"data: {\"data_key\":\"done\",\"need_merge\":false,\"text\":\"ignored\"}\n\n"), nil
	default:
		return b1Response(req, 404, "not found: "+req.URL.String()), nil
	}
}

// b1MaxaiDecrypt reverses the CryptoJS Salted__ envelope so the test can
// verify the signed payload contents.
func b1MaxaiDecrypt(t *testing.T, blob, passphrase string) map[string]any {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || string(raw[:8]) != "Salted__" {
		t.Fatalf("blob envelope: %v", err)
	}
	salt, encrypted := raw[8:16], raw[16:]
	var derived, block []byte
	for len(derived) < 48 {
		hash := md5.New()
		hash.Write(block)
		hash.Write([]byte(passphrase))
		hash.Write(salt)
		block = hash.Sum(nil)
		derived = append(derived, block...)
	}
	cipherBlock, err := aes.NewCipher(derived[:32])
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, len(encrypted))
	cipher.NewCBCDecrypter(cipherBlock, derived[32:48]).CryptBlocks(plain, encrypted)
	plain = plain[:len(plain)-int(plain[len(plain)-1])]
	var payload map[string]any
	if err := json.Unmarshal(plain, &payload); err != nil {
		t.Fatalf("payload %s: %v", plain, err)
	}
	return payload
}

func b1JWT(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}

func TestB1MaxaiSignedChatWithRefresh(t *testing.T) {
	b1MaxaiResetConstants()
	defer b1MaxaiResetConstants()
	fixture := &b1MaxaiFixture{t: t}
	SetRoundTripper(b1RoundTripFunc(fixture.roundTrip))
	defer SetRoundTripper(nil)

	expired := b1JWT(map[string]any{"exp": time.Now().Add(-time.Hour).Unix(), "subject": map[string]any{"user_id": "user-42"}})
	secret, _ := json.Marshal(map[string]string{
		"accessToken":  expired,
		"refreshToken": "refresh-fixture",
		"deviceId":     "device-42",
	})
	body := []byte(`{"messages":[{"role":"system","content":"be brief"},` +
		`{"role":"user","content":[{"type":"text","text":"hi maxai"},` +
		`{"type":"file","file":{"filename":"notes.txt","file_data":"data:text/plain;base64,aGVsbG8="}}]}]}`)
	status, text, err := maxaiWeb(context.Background(), "deepseek-r1", string(secret), body)
	if err != nil || status != 200 || text != "MaxAI ok" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	if !fixture.refreshSeen {
		t.Fatal("expired access token was not refreshed")
	}
	if got := fixture.chatHeaders.Get("Authorization"); got != "Bearer fresh-access-fixture" {
		t.Fatalf("authorization = %q", got)
	}
	if !strings.Contains(fixture.chatHeaders.Get("User-Agent"), "Firefox/150.0") {
		t.Fatalf("user agent = %q", fixture.chatHeaders.Get("User-Agent"))
	}
	if fixture.chatHeaders.Get("X-App-Version") != "webpage_9.8.7" {
		t.Fatalf("app version = %q", fixture.chatHeaders.Get("X-App-Version"))
	}
	payload := b1MaxaiDecrypt(t, fixture.chatHeaders.Get("X-Authorization"), b1MaxaiTestAESKey)
	if payload["X-Client-Domain"] != "maxai.co" || payload["d"] != "device-42" {
		t.Fatalf("signed payload = %v", payload)
	}
	if _, ok := payload[b1MaxaiTestCtxKey]; !ok {
		t.Fatalf("signed payload missing ctx slot: %v", payload)
	}
	reqTime := int64(payload["t"].(float64))
	constants := &b1MaxaiConstants{hmacKey: b1MaxaiTestHmacKey, aesKey: b1MaxaiTestAESKey,
		docIDKey: b1MaxaiTestDocIDKey, ctxKey: b1MaxaiTestCtxKey, appVersion: "webpage_9.8.7"}
	if payload["p"] != b1MaxaiProof("/gpt/cwc/chat", reqTime, "user-42", constants) {
		t.Fatalf("proof mismatch: %v", payload["p"])
	}
	if fixture.chatBody["model_name"] != "deepseek-r1" || fixture.chatBody["chat_mode"] != "pro_chat" ||
		fixture.chatBody["chrome_extension_version"] != "webpage_9.8.7" {
		t.Fatalf("chat body = %v", fixture.chatBody)
	}
	content, _ := fixture.chatBody["message_content"].([]any)
	first, _ := content[0].(map[string]any)
	if !strings.Contains(first["text"].(string), "be brief") || !strings.Contains(first["text"].(string), "hi maxai") {
		t.Fatalf("message_content = %v", content)
	}
	docList, _ := fixture.chatBody["doc_list"].([]any)
	if len(docList) != 1 {
		t.Fatalf("doc_list = %v", fixture.chatBody["doc_list"])
	}
	doc, _ := docList[0].(map[string]any)
	if doc["file_name"] != "notes.txt" || doc["doc_type"] != "chat_file" || doc["doc_id"] == "" {
		t.Fatalf("doc entry = %v", doc)
	}
	// Field order is pinned: chat_mode leads, platform_feature ends.
	if !strings.HasPrefix(fixture.chatRaw, `{"chat_mode":`) || !strings.HasSuffix(fixture.chatRaw, `"platform_feature":"web_app"}`) {
		t.Fatalf("chat body order: %s", fixture.chatRaw)
	}
}

func TestB1MaxaiMissingDevice(t *testing.T) {
	if _, _, err := maxaiWeb(context.Background(), "gpt-5.6", "bare-token", b1ChatBody("hi")); err == nil ||
		!strings.Contains(err.Error(), "deviceId") {
		t.Fatalf("err = %v", err)
	}
}

// b1MetaWSFixture is a minimal RFC 6455 server capturing the clippy
// frames and replying with patch deltas.
type b1MetaWSFixture struct {
	t          *testing.T
	query      string
	cookie     string
	introFrame []byte
	promptJSON map[string]any
}

func (f *b1MetaWSFixture) handler(w http.ResponseWriter, r *http.Request) {
	f.query = r.URL.RawQuery
	f.cookie = r.Header.Get("Cookie")
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		f.t.Error("no hijacker")
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		f.t.Error(err)
		return
	}
	defer conn.Close()
	acceptHash := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		base64.StdEncoding.EncodeToString(acceptHash[:]))
	rw.Flush()
	reader := rw.Reader
	for i := 0; i < 2; i++ {
		payload := b1ReadWSFrame(f.t, reader)
		if i == 0 {
			f.introFrame = payload
		} else {
			if len(payload) < 8 || payload[0] != 0x0d || payload[7] != 0x80 {
				f.t.Errorf("prompt frame header = % x", payload[:min(8, len(payload))])
			}
			if err := json.Unmarshal(payload[8:], &f.promptJSON); err != nil {
				f.t.Errorf("prompt json: %v", err)
			}
		}
	}
	for _, delta := range []string{"Hel", "lo"} {
		event, _ := json.Marshal(map[string]any{
			"type": "patch",
			"operations": []map[string]any{
				{"op": "delta", "path": "/sections/0/view_model/primitive/text", "value": delta},
			},
		})
		b1WriteWSFrame(conn, event)
	}
	b1WriteWSFrame(conn, []byte(`{"type":"full","response":{"sections":[{"view_model":{"primitive":{"text":"Hello"}}}]}}`))
	// Close frame ends the turn.
	conn.Write([]byte{0x88, 0x00})
	time.Sleep(50 * time.Millisecond)
}

func b1ReadWSFrame(t *testing.T, reader *bufio.Reader) []byte {
	t.Helper()
	head := make([]byte, 2)
	if _, err := io.ReadFull(reader, head); err != nil {
		t.Fatal(err)
	}
	length := uint64(head[1] & 0x7f)
	if length == 126 {
		ext := make([]byte, 2)
		io.ReadFull(reader, ext)
		length = uint64(binary.BigEndian.Uint16(ext))
	} else if length == 127 {
		ext := make([]byte, 8)
		io.ReadFull(reader, ext)
		length = binary.BigEndian.Uint64(ext)
	}
	mask := make([]byte, 4)
	if head[1]&0x80 != 0 {
		io.ReadFull(reader, mask)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(reader, payload); err != nil {
		t.Fatal(err)
	}
	if head[1]&0x80 != 0 {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return payload
}

func b1WriteWSFrame(conn net.Conn, payload []byte) {
	header := []byte{0x82}
	switch {
	case len(payload) < 126:
		header = append(header, byte(len(payload)))
	case len(payload) <= 0xffff:
		header = append(header, 126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 127)
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(payload)))
		header = append(header, lenBuf[:]...)
	}
	conn.Write(append(header, payload...))
}

func TestB1MuseSparkGraphQLAndWebSocket(t *testing.T) {
	b1MetaResetCaches()
	defer b1MetaResetCaches()
	fixture := &b1MetaWSFixture{t: t}
	server := httptest.NewServer(http.HandlerFunc(fixture.handler))
	defer server.Close()
	previousBase := b1MetaWSBase
	b1MetaWSBase = "ws://" + strings.TrimPrefix(server.URL, "http://") + "/ws/clippy"
	defer func() { b1MetaWSBase = previousBase }()

	var graphqlDocs []string
	var modeVariables map[string]any
	SetRoundTripper(b1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/api/graphql":
			raw, _ := io.ReadAll(req.Body)
			var doc struct {
				DocID     string         `json:"doc_id"`
				Variables map[string]any `json:"variables"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Errorf("graphql body: %v", err)
			}
			graphqlDocs = append(graphqlDocs, doc.DocID)
			if doc.DocID == b1MetaModeDoc {
				modeVariables = doc.Variables
			}
			if !strings.Contains(req.Header.Get("Cookie"), "ecto_1_sess=sess-fixture") {
				t.Errorf("graphql cookie = %q", req.Header.Get("Cookie"))
			}
			return b1Response(req, 200, `{}`), nil
		case req.URL.Host == "www.meta.ai" && req.URL.Path == "/":
			// Fresh token embedded in the page, as the web client gets it.
			return b1Response(req, 200, `<script>{"accessToken":"ecto1:fresh-fixture"}</script>`), nil
		default:
			return b1Response(req, 404, "unexpected "+req.URL.String()), nil
		}
	}))
	defer SetRoundTripper(nil)

	secret := "ecto_1_sess=sess-fixture; ecto1:stale-fixture"
	status, text, err := museSparkWeb(context.Background(), "muse-spark-thinking", secret, b1ChatBody("hi meta"))
	if err != nil || status != 200 || text != "Hello" {
		t.Fatalf("status %d text %q err %v", status, text, err)
	}
	wantDocs := []string{b1MetaHeisenberg, b1MetaWarmupDoc, b1MetaModeDoc}
	if fmt.Sprint(graphqlDocs) != fmt.Sprint(wantDocs) {
		t.Fatalf("graphql docs = %v", graphqlDocs)
	}
	input, _ := modeVariables["input"].(map[string]any)
	if input["mode"] != "think_hard" {
		t.Fatalf("mode variables = %v", modeVariables)
	}
	conversationID, _ := input["conversationId"].(string)
	if !strings.HasPrefix(conversationID, "c.") {
		t.Fatalf("conversationId = %q", conversationID)
	}
	if !strings.Contains(fixture.query, "Authorization=ecto1%3Afresh-fixture") {
		t.Fatalf("ws query = %s", fixture.query)
	}
	if !strings.Contains(fixture.query, "x-dgw-app-clippy-request-id=") {
		t.Fatalf("ws query missing request id: %s", fixture.query)
	}
	if len(fixture.introFrame) < 6 || fixture.introFrame[0] != 0x0f ||
		!strings.Contains(string(fixture.introFrame), conversationID) {
		t.Fatalf("intro frame = %q", fixture.introFrame)
	}
	payloadB64, _ := fixture.promptJSON["payload"].(string)
	protoRaw, err := base64.StdEncoding.DecodeString(payloadB64)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(protoRaw), "hi meta") || !strings.Contains(string(protoRaw), conversationID) {
		t.Fatalf("prompt proto missing prompt/conversation: %q", protoRaw)
	}
	if fixture.promptJSON["req-id"] == "" || fixture.promptJSON["req-id"] == nil {
		t.Fatalf("prompt json = %v", fixture.promptJSON)
	}
}

func TestB1MuseSparkMissingToken(t *testing.T) {
	b1MetaResetCaches()
	defer b1MetaResetCaches()
	SetRoundTripper(b1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/graphql" {
			return b1Response(req, 200, `{}`), nil
		}
		// JS challenge page: no embedded accessToken.
		return b1Response(req, 403, "<html>challenge</html>"), nil
	}))
	defer SetRoundTripper(nil)
	_, _, err := museSparkWeb(context.Background(), "muse-spark", "ecto_1_sess=sess-fixture", b1ChatBody("hi"))
	if err == nil || !strings.Contains(err.Error(), "ecto1:") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := museSparkWeb(context.Background(), "muse-spark", "", b1ChatBody("hi")); err == nil ||
		!strings.Contains(err.Error(), "ecto_1_sess") {
		t.Fatalf("empty secret err = %v", err)
	}
}

func TestB1MetaPromptFramePatchesTemplate(t *testing.T) {
	frame, err := b1MetaPromptFrame("prompt text", "c.testconversation", "req-123", b1MetaHomeTemplateB64)
	if err != nil {
		t.Fatal(err)
	}
	if frame[0] != 0x0d || frame[6] != 0 || frame[7] != 0x80 {
		t.Fatalf("frame header = % x", frame[:8])
	}
	bodyLen := int(frame[3]) | int(frame[4])<<8 | int(frame[5])<<16
	if bodyLen != len(frame)-6 {
		t.Fatalf("body length %d vs %d", bodyLen, len(frame)-6)
	}
	var outer map[string]string
	if err := json.Unmarshal(frame[8:], &outer); err != nil {
		t.Fatal(err)
	}
	if outer["req-id"] != "req-123" {
		t.Fatalf("outer = %v", outer)
	}
	raw, err := base64.StdEncoding.DecodeString(outer["payload"])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"prompt text", "c.testconversation", "req-123", "KADABRA__HOME__UNIFIED_INPUT_BAR"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("patched proto missing %q", want)
		}
	}
	if _, err := b1ParseProto(raw); err != nil {
		t.Fatalf("patched proto does not parse: %v", err)
	}
}
