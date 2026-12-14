package httpapi

// GET /v1/ws — a stdlib-only RFC 6455 WebSocket server for chat.
// (The exec package has WebSocket clients; this is the server side.)
//
// Auth is the gateway router key, sent as Authorization: Bearer or
// ?api_key= (browsers cannot set handshake headers). No cookie is
// involved, so there is no ambient authority to protect with an Origin
// check; the key itself is the credential.
//
// Protocol (JSON text frames):
//
//	client -> {"type":"chat","model":"...","messages":[...],"stream":true,
//	           ...any other OpenAI chat fields (temperature, tools, ...)}
//	          or a bare OpenAI chat body {"model":...,"messages":[...]}
//	          or {"type":"ping"}
//	server -> {"type":"chunk","model":"...","delta":"text"}        (stream only)
//	          {"type":"done","model":"...","content":"full text",
//	           "finish_reason":"stop","usage":{...},"tool_calls":[...]}
//	          {"type":"error","message":"...","error":{"message":"...",
//	           "status":404,"code":"..."}}
//	          {"type":"pong"}
//
// Chats on one connection run one at a time, in order; ping/pong and
// close are handled concurrently, and a close cancels the in-flight
// chat. RFC 6455 ping frames are answered with pong frames, and the
// server sends its own ping every 30s.

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	wsOpContinuation = 0x0
	wsOpText         = 0x1
	wsOpBinary       = 0x2
	wsOpClose        = 0x8
	wsOpPing         = 0x9
	wsOpPong         = 0xA

	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsMaxMessage    = 20 << 20 // matches the chat body limit
	wsPingInterval  = 30 * time.Second
	wsWriteDeadline = 30 * time.Second
)

type wsServerConn struct {
	conn    net.Conn
	reader  *bufio.Reader
	writeMu sync.Mutex
	once    sync.Once
}

func (c *wsServerConn) close() {
	c.once.Do(func() { _ = c.conn.Close() })
}

// writeFrame sends one unmasked server frame.
func (c *wsServerConn) writeFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
	var header []byte
	switch {
	case len(payload) < 126:
		header = []byte{0x80 | opcode, byte(len(payload))}
	case len(payload) <= 0xFFFF:
		header = []byte{0x80 | opcode, 126, byte(len(payload) >> 8), byte(len(payload))}
	default:
		header = make([]byte, 10)
		header[0] = 0x80 | opcode
		header[1] = 127
		binary.BigEndian.PutUint64(header[2:], uint64(len(payload)))
	}
	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := c.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (c *wsServerConn) writeJSON(value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.writeFrame(wsOpText, raw)
}

func (c *wsServerConn) writeClose(code int, reason string) {
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload, uint16(code))
	copy(payload[2:], reason)
	_ = c.writeFrame(wsOpClose, payload)
}

var errWSClosed = errors.New("websocket closed by peer")

// readMessage reads one complete (possibly fragmented) data message,
// answering ping frames and surfacing close as errWSClosed. Client
// frames must be masked per RFC 6455; protocol violations return an
// error after a 1002 close frame.
func (c *wsServerConn) readMessage() ([]byte, error) {
	var message []byte
	fragmented := false
	for {
		fin, opcode, payload, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case wsOpPing:
			if err := c.writeFrame(wsOpPong, payload); err != nil {
				return nil, err
			}
		case wsOpPong:
			// Keepalive reply; nothing to do.
		case wsOpClose:
			// Echo the close and end the connection.
			_ = c.writeFrame(wsOpClose, payload)
			return nil, errWSClosed
		case wsOpText, wsOpBinary:
			if fragmented {
				c.writeClose(1002, "new message during fragmented message")
				return nil, errors.New("websocket protocol error: interleaved data frame")
			}
			message = append(message[:0], payload...)
			if fin {
				return message, nil
			}
			fragmented = true
		case wsOpContinuation:
			if !fragmented {
				c.writeClose(1002, "unexpected continuation frame")
				return nil, errors.New("websocket protocol error: unexpected continuation")
			}
			message = append(message, payload...)
			if len(message) > wsMaxMessage {
				c.writeClose(1009, "message too large")
				return nil, errors.New("websocket message too large")
			}
			if fin {
				return message, nil
			}
		default:
			c.writeClose(1002, "unknown opcode")
			return nil, fmt.Errorf("websocket protocol error: opcode %d", opcode)
		}
		if len(message) > wsMaxMessage {
			c.writeClose(1009, "message too large")
			return nil, errors.New("websocket message too large")
		}
	}
}

func (c *wsServerConn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var head [2]byte
	if _, err := io.ReadFull(c.reader, head[:]); err != nil {
		return false, 0, nil, err
	}
	fin = head[0]&0x80 != 0
	if head[0]&0x70 != 0 {
		c.writeClose(1002, "reserved bits set")
		return false, 0, nil, errors.New("websocket protocol error: RSV bits set")
	}
	opcode = head[0] & 0x0F
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if opcode >= 0x8 {
		// Control frames must not be fragmented and carry <=125 bytes.
		if !fin || length > 125 {
			c.writeClose(1002, "invalid control frame")
			return false, 0, nil, errors.New("websocket protocol error: invalid control frame")
		}
	} else if length > wsMaxMessage {
		c.writeClose(1009, "message too large")
		return false, 0, nil, errors.New("websocket message too large")
	}
	if !masked {
		c.writeClose(1002, "client frames must be masked")
		return false, 0, nil, errors.New("websocket protocol error: unmasked client frame")
	}
	var mask [4]byte
	if _, err := io.ReadFull(c.reader, mask[:]); err != nil {
		return false, 0, nil, err
	}
	payload = make([]byte, length)
	if _, err := io.ReadFull(c.reader, payload); err != nil {
		return false, 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return fin, opcode, payload, nil
}

func headerHasToken(value, token string) bool {
	for _, part := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

func (s *Server) gatewayWS(w http.ResponseWriter, r *http.Request) {
	keyID, status, code, message, ok := s.authenticateGateway(
		gatewayToken(r, []string{"x-api-key"}, []string{"api_key", "key"}), "chat")
	if !ok {
		typ := "authentication_error"
		if status == http.StatusForbidden {
			typ = "permission_error"
		}
		writeOpenAIError(w, status, message, typ, code)
		return
	}
	if !headerHasToken(r.Header.Get("Connection"), "upgrade") ||
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		writeOpenAIError(w, http.StatusBadRequest, "This endpoint requires a WebSocket upgrade.", "invalid_request_error", "websocket_required")
		return
	}
	if version := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")); version != "" && version != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		writeOpenAIError(w, http.StatusUpgradeRequired, "Only WebSocket version 13 is supported.", "invalid_request_error", "websocket_version")
		return
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		writeOpenAIError(w, http.StatusBadRequest, "Missing Sec-WebSocket-Key.", "invalid_request_error", "websocket_key")
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		writeOpenAIError(w, http.StatusInternalServerError, "WebSocket is not available on this server.", "server_error", "websocket_unavailable")
		return
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	// Bound the handshake write: a client that never reads must not
	// pin this goroutine. Cleared once the handshake is out; frame
	// writes carry their own deadline.
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	handshake := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := io.WriteString(buffered, handshake); err != nil {
		_ = conn.Close()
		return
	}
	if err := buffered.Flush(); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})
	ws := &wsServerConn{conn: conn, reader: buffered.Reader}
	defer ws.close()
	s.serveWS(ws, r, keyID)
}

// serveWS runs the read loop in its own goroutine so ping/close stay
// responsive while a chat is in flight; chats themselves are processed
// sequentially from the inbox channel.
func (s *Server) serveWS(ws *wsServerConn, r *http.Request, keyID string) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	inbox := make(chan []byte, 4)
	go func() {
		defer close(inbox)
		defer cancel()
		for {
			message, err := ws.readMessage()
			if err != nil {
				return
			}
			select {
			case inbox <- append([]byte(nil), message...):
			case <-ctx.Done():
				return
			}
		}
	}()
	// Server keepalive pings; a dead peer surfaces as a write error.
	go func() {
		ticker := time.NewTicker(wsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := ws.writeFrame(wsOpPing, nil); err != nil {
					cancel()
					ws.close()
					return
				}
			}
		}
	}()
	for message := range inbox {
		if !s.wsHandleMessage(ctx, ws, r, keyID, message) {
			return
		}
	}
}

// wsHandleMessage processes one client frame. It returns false when the
// connection is broken and serving should stop.
func (s *Server) wsHandleMessage(ctx context.Context, ws *wsServerConn, r *http.Request, keyID string, message []byte) bool {
	var envelope map[string]json.RawMessage
	if json.Unmarshal(message, &envelope) != nil {
		return ws.writeJSON(wsErrorFrame(http.StatusBadRequest, "invalid JSON frame", "invalid_body")) == nil
	}
	var frameType string
	if raw, ok := envelope["type"]; ok {
		_ = json.Unmarshal(raw, &frameType)
	}
	switch frameType {
	case "ping":
		return ws.writeJSON(map[string]string{"type": "pong"}) == nil
	case "chat", "":
		// Fall through to chat handling. "" is a bare OpenAI body.
	default:
		return ws.writeJSON(wsErrorFrame(http.StatusBadRequest, "unknown frame type `"+frameType+"`; send {\"type\":\"chat\",...}", "unknown_type")) == nil
	}
	// Build the OpenAI chat body from the frame minus the envelope type.
	chat := map[string]json.RawMessage{}
	for name, value := range envelope {
		if name == "type" {
			continue
		}
		chat[name] = value
	}
	var model string
	if raw, ok := chat["model"]; ok {
		_ = json.Unmarshal(raw, &model)
	}
	if strings.TrimSpace(model) == "" {
		return ws.writeJSON(wsErrorFrame(http.StatusBadRequest, "The model field is required.", "model_required")) == nil
	}
	if _, ok := chat["messages"]; !ok {
		return ws.writeJSON(wsErrorFrame(http.StatusBadRequest, "The messages field is required.", "messages_required")) == nil
	}
	stream := false
	if raw, ok := chat["stream"]; ok {
		_ = json.Unmarshal(raw, &stream)
	}
	body, err := json.Marshal(chat)
	if err != nil {
		return ws.writeJSON(wsErrorFrame(http.StatusBadRequest, err.Error(), "invalid_body")) == nil
	}
	emitted := 0
	var onDelta func(string)
	writeFailed := false
	if stream {
		onDelta = func(delta string) {
			emitted += len(delta)
			if err := ws.writeJSON(map[string]any{
				"type": "chunk", "model": model, "delta": delta,
			}); err != nil {
				writeFailed = true
			}
		}
	}
	result := s.runChat(ctx, r, nil, keyID, body, onDelta)
	if writeFailed {
		return false
	}
	if result.Status >= 400 {
		return ws.writeJSON(wsErrorFrame(result.Status, result.ErrMsg, "")) == nil
	}
	if stream && emitted < len(result.Text) {
		// Buffered-JSON upstream: deliver the text as one chunk.
		if err := ws.writeJSON(map[string]any{
			"type": "chunk", "model": model, "delta": result.Text[emitted:],
		}); err != nil {
			return false
		}
	}
	done := map[string]any{
		"type":          "done",
		"model":         model,
		"content":       result.Text,
		"finish_reason": result.Finish,
		"usage": map[string]any{
			"prompt_tokens":     result.Prompt,
			"completion_tokens": result.Completion,
			"total_tokens":      result.Prompt + result.Completion,
		},
	}
	if len(result.ToolCalls) > 0 {
		calls := []any{}
		for _, call := range result.ToolCalls {
			entry := map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":      call.Name,
					"arguments": call.Arguments,
				},
			}
			if call.ID != "" {
				entry["id"] = call.ID
			}
			calls = append(calls, entry)
		}
		done["tool_calls"] = calls
	}
	return ws.writeJSON(done) == nil
}

func wsErrorFrame(status int, message, code string) map[string]any {
	if code == "" {
		switch status {
		case http.StatusUnauthorized:
			code = "invalid_api_key"
		case http.StatusNotFound:
			code = "model_not_found"
		case http.StatusTooManyRequests:
			code = "budget_exceeded"
		default:
			code = "upstream_error"
		}
	}
	return map[string]any{
		"type":    "error",
		"message": message,
		"error": map[string]any{
			"message": message,
			"status":  status,
			"code":    code,
		},
	}
}
