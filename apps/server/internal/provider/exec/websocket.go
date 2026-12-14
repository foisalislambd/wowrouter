package exec

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"
)

// Minimal RFC 6455 client for the Codex app-server sidecar: one text
// message per JSON-RPC frame, capability token as a bearer header.

type wsTransport struct {
	conn   net.Conn
	reader *bufio.Reader
}

func dialWebSocket(ctx context.Context, rawURL, token string) (*wsTransport, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" {
		return nil, fmt.Errorf("app-server URL must be ws:// or wss:// (got %q)", rawURL)
	}
	host := parsed.Host
	if parsed.Port() == "" {
		if parsed.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme == "wss" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = tlsConn
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		conn.Close()
		return nil, err
	}
	path := parsed.RequestURI()
	if path == "" {
		path = "/"
	}
	handshake := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
			"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nAuthorization: Bearer %s\r\n\r\n",
		path, parsed.Host, base64.StdEncoding.EncodeToString(keyBytes), token)
	if _, err := io.WriteString(conn, handshake); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !strings.Contains(status, " 101") {
		conn.Close()
		return nil, fmt.Errorf("websocket upgrade refused: %s", strings.TrimSpace(status))
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	return &wsTransport{conn: conn, reader: reader}, nil
}

func (t *wsTransport) Send(raw []byte) error {
	return t.writeFrame(0x1, raw)
}

func (t *wsTransport) writeFrame(opcode byte, payload []byte) error {
	var header []byte
	header = append(header, 0x80|opcode)
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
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
	header = append(header, mask...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if _, err := t.conn.Write(header); err != nil {
		return err
	}
	_, err := t.conn.Write(masked)
	return err
}

// Recv returns one complete text/binary message, answering pings.
func (t *wsTransport) Recv() ([]byte, error) {
	var message []byte
	for {
		fin, opcode, payload, err := t.readFrame()
		if err != nil {
			return message, err
		}
		switch opcode {
		case 0x8: // close
			return message, io.EOF
		case 0x9: // ping
			_ = t.writeFrame(0xA, payload)
			continue
		case 0xA: // pong
			continue
		}
		message = append(message, payload...)
		if fin {
			return message, nil
		}
	}
}

func (t *wsTransport) readFrame() (bool, byte, []byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(t.reader, head[:]); err != nil {
		return false, 0, nil, err
	}
	fin := head[0]&0x80 != 0
	opcode := head[0] & 0x0f
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7f)
	switch length {
	case 126:
		var size [2]byte
		if _, err := io.ReadFull(t.reader, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(size[:]))
	case 127:
		var size [8]byte
		if _, err := io.ReadFull(t.reader, size[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(size[:])
	}
	if length > 64<<20 {
		return false, 0, nil, fmt.Errorf("websocket frame too large")
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(t.reader, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(t.reader, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, opcode, payload, nil
}

func (t *wsTransport) Close() error {
	_ = t.writeFrame(0x8, nil)
	return t.conn.Close()
}
