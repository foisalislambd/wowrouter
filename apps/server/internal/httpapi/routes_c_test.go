package httpapi

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

// routesCFixture wires an OpenAI-shaped upstream (streaming and not)
// behind a real store with one active model and one router key.
func routesCFixture(t *testing.T) (handler http.Handler, routerKey string, db *store.Store) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Stream   bool            `json:"stream"`
			Tools    json.RawMessage `json:"tools"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		if len(req.Tools) > 0 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"model":"openai/gpt-6-luna","choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Dhaka\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":5,"completion_tokens":4}}`)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			for _, delta := range []string{"hello ", "from ", "router"} {
				chunk, _ := json.Marshal(map[string]any{
					"model":   "openai/gpt-6-luna",
					"choices": []any{map[string]any{"delta": map[string]any{"content": delta}}},
				})
				fmt.Fprintf(w, "data: %s\n\n", chunk)
				flusher.Flush()
			}
			_, _ = io.WriteString(w, "data: {\"model\":\"openai/gpt-6-luna\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"openai/gpt-6-luna","choices":[{"message":{"role":"assistant","content":"hello from router"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	}))
	t.Cleanup(upstream.Close)

	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatalf("LoadKey: %v", err)
	}
	db, err = store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	base := upstream.URL + "/v1"
	enabled := true
	apiKey := "sk-live"
	if _, err := db.UpdateProvider("openai", store.ProviderUpdate{BaseURL: &base, APIKey: &apiKey, Enabled: &enabled}); err != nil {
		t.Fatalf("UpdateProvider: %v", err)
	}
	if _, err := db.SetModelActive("openai", "gpt-6-luna", true); err != nil {
		t.Fatalf("SetModelActive: %v", err)
	}
	created, err := db.CreateRouterKey("test")
	if err != nil {
		t.Fatalf("CreateRouterKey: %v", err)
	}
	server := New(db, "", "127.0.0.1:8787", dir)
	return server.Handler(), created.Secret, db
}

func routesCRequest(handler http.Handler, method, path, body, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestOllamaTagsAndChat(t *testing.T) {
	handler, key, db := routesCFixture(t)

	// No key: gateway auth applies, Ollama error shape.
	rec := routesCRequest(handler, http.MethodGet, "/api/tags", "", "")
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("tags no key: %d %s", rec.Code, rec.Body.String())
	}
	rec = routesCRequest(handler, http.MethodGet, "/api/tags", "", key)
	if rec.Code != http.StatusOK {
		t.Fatalf("tags: %d %s", rec.Code, rec.Body.String())
	}
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Details struct {
				Family string `json:"family"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tags); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, model := range tags.Models {
		if model.Name == "openai/gpt-6-luna" && model.Details.Family == "openai" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tags missing active model: %s", rec.Body.String())
	}

	// Non-streaming chat, bare model id.
	rec = routesCRequest(handler, http.MethodPost, "/api/chat",
		`{"model":"gpt-6-luna","stream":false,"messages":[{"role":"user","content":"hi"}],"options":{"temperature":0.5,"num_predict":64}}`, key)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body.String())
	}
	var chat struct {
		Model     string `json:"model"`
		CreatedAt string `json:"created_at"`
		Message   struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chat); err != nil {
		t.Fatal(err)
	}
	if chat.Message.Content != "hello from router" || !chat.Done || chat.DoneReason != "stop" ||
		chat.PromptEvalCount != 3 || chat.EvalCount != 2 || chat.CreatedAt == "" {
		t.Fatalf("chat shape: %+v", chat)
	}

	// Streaming chat (explicit and Ollama default) is NDJSON.
	for _, body := range []string{
		`{"model":"openai/gpt-6-luna","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"openai/gpt-6-luna","messages":[{"role":"user","content":"hi"}]}`,
	} {
		rec = routesCRequest(handler, http.MethodPost, "/api/chat", body, key)
		if rec.Code != http.StatusOK {
			t.Fatalf("chat stream: %d %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "ndjson") {
			t.Fatalf("chat stream content-type %q", ct)
		}
		var text strings.Builder
		lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
		if len(lines) < 2 {
			t.Fatalf("chat stream lines: %s", rec.Body.String())
		}
		for i, line := range lines {
			var chunk struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				Done bool `json:"done"`
			}
			if err := json.Unmarshal([]byte(line), &chunk); err != nil {
				t.Fatalf("ndjson line %d: %v", i, err)
			}
			text.WriteString(chunk.Message.Content)
			if i < len(lines)-1 && chunk.Done {
				t.Fatalf("done before final line: %s", rec.Body.String())
			}
			if i == len(lines)-1 && !chunk.Done {
				t.Fatalf("final line not done: %s", rec.Body.String())
			}
		}
		if text.String() != "hello from router" {
			t.Fatalf("chat stream text %q", text.String())
		}
	}

	// Generate, both modes.
	rec = routesCRequest(handler, http.MethodPost, "/api/generate",
		`{"model":"gpt-6-luna","prompt":"hi","system":"be brief","stream":false}`, key)
	var gen struct {
		Response string `json:"response"`
		Done     bool   `json:"done"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &gen) != nil ||
		gen.Response != "hello from router" || !gen.Done {
		t.Fatalf("generate: %d %s", rec.Code, rec.Body.String())
	}
	rec = routesCRequest(handler, http.MethodPost, "/api/generate",
		`{"model":"gpt-6-luna","prompt":"hi","stream":true}`, key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"response":"hello "`) ||
		!strings.Contains(rec.Body.String(), `"done":true`) {
		t.Fatalf("generate stream: %d %s", rec.Code, rec.Body.String())
	}

	// Unknown model keeps its 404 in Ollama shape.
	rec = routesCRequest(handler, http.MethodPost, "/api/chat",
		`{"model":"nope/missing","stream":false,"messages":[{"role":"user","content":"hi"}]}`, key)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("chat missing model: %d %s", rec.Code, rec.Body.String())
	}

	// Tool calls round-trip into Ollama shape (arguments as object).
	rec = routesCRequest(handler, http.MethodPost, "/api/chat",
		`{"model":"gpt-6-luna","stream":false,"messages":[{"role":"user","content":"weather?"}],`+
			`"tools":[{"type":"function","function":{"name":"get_weather","parameters":{"type":"object"}}}]}`, key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tool_calls"`) ||
		!strings.Contains(rec.Body.String(), `"city":"Dhaka"`) {
		t.Fatalf("chat tools: %d %s", rec.Code, rec.Body.String())
	}

	// Panel lock + non-loopback Host must not block the gateway dialect:
	// /api/chat authenticates with the router key like /v1.
	if err := db.ConfigurePanelAuth(true, "panel-password-123", ""); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://router.example.com/api/chat",
		strings.NewReader(`{"model":"gpt-6-luna","stream":false,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat behind panel lock, remote host: %d %s", rec.Code, rec.Body.String())
	}
	// ...while a real panel route stays locked.
	rec = routesCRequest(handler, http.MethodGet, "/api/models", "", key)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("panel route should stay locked: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGeminiGenerate(t *testing.T) {
	handler, key, _ := routesCFixture(t)
	body := `{"systemInstruction":{"parts":[{"text":"be brief"}]},` +
		`"contents":[{"role":"user","parts":[{"text":"hi"}]}],` +
		`"generationConfig":{"temperature":0.5,"maxOutputTokens":64,"stopSequences":["END"]}}`

	// Provider/model id in the path, key via x-goog-api-key.
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/openai/gpt-6-luna:generateContent", strings.NewReader(body))
	req.Header.Set("x-goog-api-key", key)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("generateContent: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Role  string `json:"role"`
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
			TotalTokenCount      int `json:"totalTokenCount"`
		} `json:"usageMetadata"`
		ModelVersion string `json:"modelVersion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Candidates) != 1 || resp.Candidates[0].Content.Parts[0].Text != "hello from router" ||
		resp.Candidates[0].FinishReason != "STOP" || resp.UsageMetadata.TotalTokenCount != 5 ||
		resp.ModelVersion != "openai/gpt-6-luna" {
		t.Fatalf("gemini shape: %s", rec.Body.String())
	}

	// Bare model id, key via ?key= (Gemini-native style).
	rec = routesCRequest(handler, http.MethodPost,
		"/v1beta/models/gpt-6-luna:generateContent?key="+key, body, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("generateContent bare+query key: %d %s", rec.Code, rec.Body.String())
	}

	// Bad key: Gemini error shape.
	rec = routesCRequest(handler, http.MethodPost,
		"/v1beta/models/gpt-6-luna:generateContent", body, "sk-wrong")
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"UNAUTHENTICATED"`) {
		t.Fatalf("gemini bad key: %d %s", rec.Code, rec.Body.String())
	}

	// Streaming with alt=sse.
	rec = routesCRequest(handler, http.MethodPost,
		"/v1beta/models/openai/gpt-6-luna:streamGenerateContent?alt=sse", body, key)
	if rec.Code != http.StatusOK {
		t.Fatalf("streamGenerateContent sse: %d %s", rec.Code, rec.Body.String())
	}
	var text strings.Builder
	finished := false
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk); err != nil {
			t.Fatalf("sse chunk: %v (%s)", err, line)
		}
		for _, part := range chunk.Candidates[0].Content.Parts {
			text.WriteString(part.Text)
		}
		if chunk.Candidates[0].FinishReason == "STOP" {
			finished = true
		}
	}
	if text.String() != "hello from router" || !finished {
		t.Fatalf("gemini stream text %q finished %v body %s", text.String(), finished, rec.Body.String())
	}

	// Streaming without alt=sse is a JSON array.
	rec = routesCRequest(handler, http.MethodPost,
		"/v1beta/models/gpt-6-luna:streamGenerateContent", body, key)
	if rec.Code != http.StatusOK {
		t.Fatalf("streamGenerateContent array: %d %s", rec.Code, rec.Body.String())
	}
	var array []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &array); err != nil || len(array) < 2 {
		t.Fatalf("gemini array stream: err %v body %s", err, rec.Body.String())
	}

	// Model list + get.
	rec = routesCRequest(handler, http.MethodGet, "/v1beta/models", "", key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"models/openai/gpt-6-luna"`) ||
		!strings.Contains(rec.Body.String(), "generateContent") {
		t.Fatalf("gemini list: %d %s", rec.Code, rec.Body.String())
	}
	rec = routesCRequest(handler, http.MethodGet, "/v1beta/models/openai/gpt-6-luna", "", key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"displayName"`) {
		t.Fatalf("gemini get: %d %s", rec.Code, rec.Body.String())
	}
	rec = routesCRequest(handler, http.MethodGet, "/v1beta/models/nope/missing", "", key)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"NOT_FOUND"`) {
		t.Fatalf("gemini get missing: %d %s", rec.Code, rec.Body.String())
	}

	// Function declarations -> tool call parts.
	toolBody := `{"contents":[{"role":"user","parts":[{"text":"weather?"}]}],` +
		`"tools":[{"functionDeclarations":[{"name":"get_weather","description":"w","parameters":{"type":"object"}}]}]}`
	rec = routesCRequest(handler, http.MethodPost, "/v1beta/models/gpt-6-luna:generateContent", toolBody, key)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"functionCall"`) ||
		!strings.Contains(rec.Body.String(), `"city":"Dhaka"`) {
		t.Fatalf("gemini tools: %d %s", rec.Code, rec.Body.String())
	}
}

// --- raw WebSocket client -------------------------------------------------

type wsTestClient struct {
	conn   net.Conn
	reader *bufio.Reader
}

func wsDial(t *testing.T, addr, path string, headers map[string]string) (*wsTestClient, string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		t.Fatal(err)
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", path, addr, wsKey)
	for name, value := range headers {
		fmt.Fprintf(&req, "%s: %s\r\n", name, value)
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	head := status
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		head += line
		if line == "\r\n" {
			break
		}
	}
	if strings.Contains(status, " 101") {
		sum := sha1.Sum([]byte(wsKey + wsGUID))
		want := "Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:])
		if !strings.Contains(head, want) {
			t.Fatalf("handshake accept mismatch:\n%s\nwant %s", head, want)
		}
	}
	return &wsTestClient{conn: conn, reader: reader}, head
}

func (c *wsTestClient) writeFrame(t *testing.T, opcode byte, payload []byte) {
	c.writeFrameFin(t, true, opcode, payload)
}

func (c *wsTestClient) writeFrameFin(t *testing.T, fin bool, opcode byte, payload []byte) {
	t.Helper()
	mask := []byte{0x11, 0x22, 0x33, 0x44}
	first := opcode
	if fin {
		first |= 0x80
	}
	header := []byte{first}
	switch {
	case len(payload) < 126:
		header = append(header, 0x80|byte(len(payload)))
	case len(payload) <= 0xFFFF:
		header = append(header, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 0x80|127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(len(payload)))
		header = append(header, ext[:]...)
	}
	header = append(header, mask...)
	masked := make([]byte, len(payload))
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	if _, err := c.conn.Write(append(header, masked...)); err != nil {
		t.Fatal(err)
	}
}

func (c *wsTestClient) readFrame(t *testing.T) (byte, []byte) {
	t.Helper()
	var head [2]byte
	if _, err := io.ReadFull(c.reader, head[:]); err != nil {
		t.Fatal(err)
	}
	opcode := head[0] & 0x0F
	if head[1]&0x80 != 0 {
		t.Fatal("server frame must not be masked")
	}
	length := uint64(head[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
			t.Fatal(err)
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
			t.Fatal(err)
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.reader, payload); err != nil {
		t.Fatal(err)
	}
	return opcode, payload
}

// readJSON reads frames until a text frame arrives, answering server
// pings and reporting control frames it had to skip via the callback.
func (c *wsTestClient) readJSON(t *testing.T) map[string]any {
	t.Helper()
	for {
		opcode, payload := c.readFrame(t)
		switch opcode {
		case wsOpText:
			var frame map[string]any
			if err := json.Unmarshal(payload, &frame); err != nil {
				t.Fatalf("ws frame json: %v (%s)", err, payload)
			}
			return frame
		case wsOpPing:
			c.writeFrame(t, wsOpPong, payload)
		default:
			t.Fatalf("unexpected ws opcode %d payload %q", opcode, payload)
		}
	}
}

func TestGatewayWebSocket(t *testing.T) {
	handler, key, _ := routesCFixture(t)
	server := httptest.NewServer(handler)
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")

	// No key: handshake refused with 401, no upgrade.
	client, head := wsDial(t, addr, "/v1/ws", nil)
	if !strings.Contains(head, " 401") {
		t.Fatalf("ws no key handshake:\n%s", head)
	}
	client.conn.Close()

	// Auth via ?api_key= (browser style).
	client, head = wsDial(t, addr, "/v1/ws?api_key="+key, nil)
	if !strings.Contains(head, " 101") {
		t.Fatalf("ws handshake:\n%s", head)
	}
	defer client.conn.Close()

	// Streaming chat: chunk frames then done.
	client.writeFrame(t, wsOpText, []byte(
		`{"type":"chat","model":"openai/gpt-6-luna","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	var text strings.Builder
	chunks := 0
	for {
		frame := client.readJSON(t)
		switch frame["type"] {
		case "chunk":
			chunks++
			text.WriteString(frame["delta"].(string))
		case "done":
			if text.String() != "hello from router" || frame["content"] != "hello from router" ||
				frame["finish_reason"] != "stop" || chunks == 0 {
				t.Fatalf("ws done: %v text %q chunks %d", frame, text.String(), chunks)
			}
			usage := frame["usage"].(map[string]any)
			if usage["total_tokens"].(float64) != 5 {
				t.Fatalf("ws usage: %v", usage)
			}
			goto streamed
		default:
			t.Fatalf("ws frame: %v", frame)
		}
	}
streamed:

	// RFC 6455 ping gets a pong with the same payload.
	client.writeFrame(t, wsOpPing, []byte("abc"))
	opcode, payload := client.readFrame(t)
	if opcode != wsOpPong || string(payload) != "abc" {
		t.Fatalf("ws ping/pong: opcode %d payload %q", opcode, payload)
	}

	// App-level ping and a second, non-streaming bare OpenAI body on the
	// same connection.
	client.writeFrame(t, wsOpText, []byte(`{"type":"ping"}`))
	if frame := client.readJSON(t); frame["type"] != "pong" {
		t.Fatalf("ws app ping: %v", frame)
	}
	client.writeFrame(t, wsOpText, []byte(
		`{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}]}`))
	if frame := client.readJSON(t); frame["type"] != "done" || frame["content"] != "hello from router" {
		t.Fatalf("ws second chat: %v", frame)
	}

	// Unknown model is an error frame, connection stays usable.
	client.writeFrame(t, wsOpText, []byte(
		`{"type":"chat","model":"nope/missing","messages":[{"role":"user","content":"hi"}]}`))
	frame := client.readJSON(t)
	if frame["type"] != "error" {
		t.Fatalf("ws error frame: %v", frame)
	}
	if errObj := frame["error"].(map[string]any); errObj["status"].(float64) != 404 {
		t.Fatalf("ws error status: %v", frame)
	}

	// Fragmented message reassembly.
	full := []byte(`{"type":"ping"}`)
	client.writeFrameFin(t, false, wsOpText, full[:5])
	client.writeFrameFin(t, true, wsOpContinuation, full[5:])
	if frame := client.readJSON(t); frame["type"] != "pong" {
		t.Fatalf("ws fragmented ping: %v", frame)
	}

	// Bearer-header auth and the close handshake on a fresh connection.
	client2, head := wsDial(t, addr, "/v1/ws", map[string]string{"Authorization": "Bearer " + key})
	if !strings.Contains(head, " 101") {
		t.Fatalf("ws bearer handshake:\n%s", head)
	}
	defer client2.conn.Close()
	client2.writeFrame(t, wsOpClose, []byte{0x03, 0xE8}) // 1000
	opcode, payload = client2.readFrame(t)
	if opcode != wsOpClose {
		t.Fatalf("ws close echo: opcode %d payload %q", opcode, payload)
	}
}
