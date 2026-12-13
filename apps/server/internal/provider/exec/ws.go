package exec

// Minimal RFC 6455 WebSocket client (stdlib only). OmniRoute drives some
// web providers over a WebSocket (Cloudflare Playground's cf_agent, UC)
// and drives a browser over CDP, which is also a WebSocket. The server
// has no WebSocket dependency, so this is the small client side of the
// protocol: handshake, masked frames out, fragmented frames in,
// ping/pong and close.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	utls "github.com/refraction-networking/utls"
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
)

type wsConn struct {
	conn    net.Conn
	reader  *bufio.Reader
	writeMu sync.Mutex
	closed  bool
}

// dialWS opens a ws:// or wss:// connection. headers are extra handshake
// headers (Cookie, Origin, User-Agent). The returned connection is safe
// for one reader goroutine plus concurrent writers.
func dialWS(ctx context.Context, rawURL string, headers http.Header) (*wsConn, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := target.Host
	if target.Port() == "" {
		if target.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	var raw net.Conn
	if target.Scheme == "wss" {
		// Chrome TLS fingerprint, like webClient: some sites (the
		// Cloudflare playground) refuse a stock Go ClientHello on the
		// WebSocket upgrade.
		serverName, _, _ := net.SplitHostPort(host)
		var tcp net.Conn
		tcp, err = dialer.DialContext(ctx, "tcp", host)
		if err == nil {
			conn := utls.UClient(tcp, &utls.Config{
				ServerName: serverName,
				NextProtos: []string{"http/1.1"},
				MinVersion: tls.VersionTLS12,
			}, utls.HelloChrome_Auto)
			if err = conn.HandshakeContext(ctx); err != nil {
				tcp.Close()
			} else {
				raw = conn
			}
		}
	} else if target.Scheme == "ws" {
		raw, err = dialer.DialContext(ctx, "tcp", host)
	} else {
		return nil, fmt.Errorf("unsupported websocket scheme %q", target.Scheme)
	}
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		raw.SetDeadline(deadline)
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		raw.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := target.RequestURI()
	if path == "" {
		path = "/"
	}
	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", path, target.Host, key)
	for name, values := range headers {
		for _, value := range values {
			fmt.Fprintf(&req, "%s: %s\r\n", name, value)
		}
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(raw, req.String()); err != nil {
		raw.Close()
		return nil, err
	}
	reader := bufio.NewReader(raw)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		raw.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		raw.Close()
		return nil, fmt.Errorf("websocket handshake returned HTTP %d: %s", resp.StatusCode, clip(body))
	}
	if accept := resp.Header.Get("Sec-WebSocket-Accept"); accept != wsAcceptKey(key) {
		raw.Close()
		return nil, fmt.Errorf("websocket handshake accept key mismatch")
	}
	return &wsConn{conn: raw, reader: reader}, nil
}

func wsAcceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// encodeWSFrame builds one client frame. mask must be 4 bytes; client
// frames are always masked (RFC 6455 section 5.3).
func encodeWSFrame(opcode byte, payload, mask []byte) []byte {
	out := []byte{0x80 | opcode}
	switch {
	case len(payload) < 126:
		out = append(out, 0x80|byte(len(payload)))
	case len(payload) <= 0xFFFF:
		out = append(out, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
		out = append(out, 0x80|127)
		out = append(out, size[:]...)
	}
	out = append(out, mask...)
	for i, b := range payload {
		out = append(out, b^mask[i%4])
	}
	return out
}

func (c *wsConn) writeFrame(opcode byte, payload []byte) error {
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed {
		return fmt.Errorf("websocket is closed")
	}
	_, err := c.conn.Write(encodeWSFrame(opcode, payload, mask))
	return err
}

func (c *wsConn) WriteText(text string) error { return c.writeFrame(wsOpText, []byte(text)) }
func (c *wsConn) WriteMessage(payload []byte) error {
	return c.writeFrame(wsOpText, payload)
}

func (c *wsConn) SetReadDeadline(deadline time.Time) { c.conn.SetReadDeadline(deadline) }

func (c *wsConn) Close() {
	c.writeMu.Lock()
	if !c.closed {
		c.closed = true
		mask := make([]byte, 4)
		rand.Read(mask)
		c.conn.Write(encodeWSFrame(wsOpClose, nil, mask))
	}
	c.writeMu.Unlock()
	c.conn.Close()
}

// readWSFrame reads one frame. Server frames are unmasked, but a masked
// frame is unmasked anyway so tests can round-trip client frames.
func readWSFrame(reader *bufio.Reader) (fin bool, opcode byte, payload []byte, err error) {
	head := make([]byte, 2)
	if _, err = io.ReadFull(reader, head); err != nil {
		return false, 0, nil, err
	}
	fin = head[0]&0x80 != 0
	opcode = head[0] & 0x0F
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7F)
	switch length {
	case 126:
		var size [2]byte
		if _, err = io.ReadFull(reader, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(size[:]))
	case 127:
		var size [8]byte
		if _, err = io.ReadFull(reader, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(size[:])
	}
	if length > 64<<20 {
		return false, 0, nil, fmt.Errorf("websocket frame too large (%d bytes)", length)
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(reader, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload = make([]byte, length)
	if _, err = io.ReadFull(reader, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, opcode, payload, nil
}

// ReadMessage returns the next complete text/binary message, answering
// pings and joining fragmented frames.
func (c *wsConn) ReadMessage() ([]byte, error) {
	var message []byte
	for {
		fin, opcode, payload, err := readWSFrame(c.reader)
		if err != nil {
			return nil, err
		}
		switch opcode {
		case wsOpPing:
			if err := c.writeFrame(wsOpPong, payload); err != nil {
				return nil, err
			}
		case wsOpPong:
			continue
		case wsOpClose:
			return nil, io.EOF
		case wsOpText, wsOpBinary, wsOpContinuation:
			message = append(message, payload...)
			if fin {
				return message, nil
			}
		}
	}
}
