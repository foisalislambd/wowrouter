package exec

// Minimal RFC 6455 client (stdlib only) for the copilot-m365-web SignalR
// socket. Client frames are masked, server ping is answered with pong, and
// fragmented messages are reassembled. Plain ws:// is accepted so tests can
// dial a local httptest server; production URLs are wss://.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const wsBMaxMessage = 16 << 20

var wsBErrClosed = errors.New("websocket closed by peer")

type wsBHandshakeError struct {
	Status int
}

func (e *wsBHandshakeError) Error() string {
	return fmt.Sprintf("websocket upgrade refused with HTTP %d", e.Status)
}

type wsBConn struct {
	conn   net.Conn
	reader *bufio.Reader
}

func wsBDial(ctx context.Context, rawURL string, headers http.Header) (*wsBConn, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if target.Scheme != "ws" && target.Scheme != "wss" {
		return nil, fmt.Errorf("unsupported websocket scheme %q", target.Scheme)
	}
	host := target.Hostname()
	port := target.Port()
	if port == "" {
		if target.Scheme == "wss" {
			port = "443"
		} else {
			port = "80"
		}
	}
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	conn := raw
	if target.Scheme == "wss" {
		tlsConn := tls.Client(raw, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
			NextProtos: []string{"http/1.1"},
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		conn = tlsConn
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	// Closing the socket is how a cancelled context unblocks a pending read.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes[:])
	path := target.EscapedPath()
	if path == "" {
		path = "/"
	}
	if target.RawQuery != "" {
		path += "?" + target.RawQuery
	}
	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\n", path)
	fmt.Fprintf(&req, "Host: %s\r\n", target.Host)
	req.WriteString("Upgrade: websocket\r\n")
	req.WriteString("Connection: Upgrade\r\n")
	fmt.Fprintf(&req, "Sec-WebSocket-Key: %s\r\n", key)
	req.WriteString("Sec-WebSocket-Version: 13\r\n")
	for name, values := range headers {
		for _, value := range values {
			fmt.Fprintf(&req, "%s: %s\r\n", name, value)
		}
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		conn.Close()
		return nil, &wsBHandshakeError{Status: resp.StatusCode}
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	want := base64.StdEncoding.EncodeToString(sum[:])
	if resp.Header.Get("Sec-Websocket-Accept") != want {
		conn.Close()
		return nil, errors.New("websocket handshake accept key mismatch")
	}
	// The handshake deadline must not kill a long-lived turn; reads set
	// their own idle deadline and ctx cancellation closes the socket.
	_ = conn.SetDeadline(time.Time{})
	return &wsBConn{conn: conn, reader: reader}, nil
}

func (c *wsBConn) wsBClose() {
	_ = c.wsBWriteFrame(0x8, nil)
	c.conn.Close()
}

// wsBWriteText sends one masked text frame.
func (c *wsBConn) wsBWriteText(payload []byte) error {
	return c.wsBWriteFrame(0x1, payload)
}

func (c *wsBConn) wsBWriteFrame(opcode byte, payload []byte) error {
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header := []byte{0x80 | opcode}
	switch {
	case len(payload) < 126:
		header = append(header, 0x80|byte(len(payload)))
	case len(payload) <= 0xffff:
		header = append(header, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 0x80|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
		header = append(header, size[:]...)
	}
	header = append(header, mask[:]...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	if len(masked) > 0 {
		_, err := c.conn.Write(masked)
		return err
	}
	return nil
}

// wsBReadMessage returns the next complete text/binary message, answering
// pings along the way. idle bounds the wait for each frame.
func (c *wsBConn) wsBReadMessage(idle time.Duration) ([]byte, error) {
	var message []byte
	for {
		if idle > 0 {
			_ = c.conn.SetReadDeadline(time.Now().Add(idle))
		}
		fin, opcode, payload, err := c.wsBReadFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case 0x9: // ping
			if err := c.wsBWriteFrame(0xA, payload); err != nil {
				return nil, err
			}
		case 0xA: // pong
			continue
		case 0x8: // close
			_ = c.wsBWriteFrame(0x8, nil)
			return nil, wsBErrClosed
		case 0x0, 0x1, 0x2: // continuation, text, binary
			message = append(message, payload...)
			if len(message) > wsBMaxMessage {
				return nil, errors.New("websocket message exceeds the safety limit")
			}
			if fin {
				return message, nil
			}
		default:
			return nil, fmt.Errorf("unsupported websocket opcode %d", opcode)
		}
	}
}

func (c *wsBConn) wsBReadFrame() (bool, byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(c.reader, head[:]); err != nil {
		return false, 0, nil, err
	}
	fin := head[0]&0x80 != 0
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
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
	if length > wsBMaxMessage {
		return false, 0, nil, errors.New("websocket frame exceeds the safety limit")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.reader, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.reader, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, opcode, payload, nil
}
