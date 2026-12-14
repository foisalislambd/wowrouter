package safety

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Capture is one intercepted exchange, shown in Activity and the capture
// list. Bodies are truncated previews, never full payloads.
type Capture struct {
	ID         int64  `json:"id"`
	At         string `json:"at"`
	Method     string `json:"method"`
	Host       string `json:"host"`
	URL        string `json:"url"`
	StatusCode int    `json:"statusCode"`
	LatencyMS  int    `json:"latencyMs"`
	ReqBytes   int    `json:"reqBytes"`
	RespBytes  int    `json:"respBytes"`
	Error      string `json:"error,omitempty"`
	ReqPreview string `json:"reqPreview,omitempty"`
}

const (
	maxCaptureBody = 10 << 20 // forwarding cap per request/response body
	previewBytes   = 2048
	maxCaptures    = 500
)

// Proxy is the MITM/TLS interception proxy. It speaks HTTP proxy protocol:
// CONNECT tunnels are terminated with a per-host leaf certificate from the
// local CA, plain absolute-URI requests are forwarded as-is. It binds only
// where Settings says (127.0.0.1 by default) and runs only while enabled.
type Proxy struct {
	ca        *CA
	transport http.RoundTripper
	onCapture func(Capture)

	mu       sync.Mutex
	listener net.Listener
	server   *http.Server
	addr     string
	captures []Capture
	nextID   int64
	// conns tracks hijacked CONNECT tunnels: http.Server.Close does
	// not close hijacked connections, so without this Stop left
	// tunnels (and their handler goroutines) running indefinitely.
	conns map[net.Conn]struct{}
}

// NewProxy builds a proxy. onCapture may be nil; the HTTP layer wires it to
// Activity logging. transport may be nil for http.DefaultTransport.
func NewProxy(ca *CA, transport http.RoundTripper, onCapture func(Capture)) *Proxy {
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Proxy{ca: ca, transport: transport, onCapture: onCapture}
}

// Start listens on bind:port. Starting an already-running proxy on the same
// address is a no-op; a different address restarts it.
func (p *Proxy) Start(bind string, port int) error {
	addr := net.JoinHostPort(bind, strconv.Itoa(port))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != nil && p.addr == addr {
		return nil
	}
	p.stopLocked()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("MITM proxy cannot listen on %s: %w", addr, err)
	}
	p.listener = ln
	p.addr = ln.Addr().String()
	server := &http.Server{Handler: http.HandlerFunc(p.handleProxy), ReadHeaderTimeout: 30 * time.Second}
	p.server = server
	go func() {
		// A Serve failure must not leave Running() reporting a dead
		// listener as up.
		if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
			p.mu.Lock()
			if p.server == server {
				p.server = nil
				p.listener = nil
				p.addr = ""
			}
			p.mu.Unlock()
		}
	}()
	return nil
}

// Stop shuts the proxy down. Safe to call when not running.
func (p *Proxy) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
}

func (p *Proxy) stopLocked() {
	if p.server != nil {
		_ = p.server.Close()
		p.server = nil
	}
	if p.listener != nil {
		_ = p.listener.Close()
		p.listener = nil
	}
	for conn := range p.conns {
		_ = conn.Close()
		delete(p.conns, conn)
	}
	p.addr = ""
}

// Running reports whether the proxy is listening, and where.
func (p *Proxy) Running() (bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listener != nil, p.addr
}

// Captures returns the most recent captured exchanges, newest first.
func (p *Proxy) Captures(limit int) []Capture {
	p.mu.Lock()
	defer p.mu.Unlock()
	if limit <= 0 || limit > len(p.captures) {
		limit = len(p.captures)
	}
	out := make([]Capture, 0, limit)
	for i := len(p.captures) - 1; i >= len(p.captures)-limit; i-- {
		out = append(out, p.captures[i])
	}
	return out
}

func (p *Proxy) record(c Capture) {
	p.mu.Lock()
	p.nextID++
	c.ID = p.nextID
	p.captures = append(p.captures, c)
	if len(p.captures) > maxCaptures {
		p.captures = p.captures[len(p.captures)-maxCaptures:]
	}
	p.mu.Unlock()
	if p.onCapture != nil {
		p.onCapture(c)
	}
}

func (p *Proxy) handleProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	if r.URL == nil || !r.URL.IsAbs() {
		http.Error(w, "this is a forward proxy; send absolute URIs or CONNECT", http.StatusBadRequest)
		return
	}
	p.forward(w, r, r.URL.Scheme, r.URL.Host)
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Host
	if host == "" {
		host = r.Host
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection hijacking is not supported", http.StatusInternalServerError)
		return
	}
	conn, buf, err := hijacker.Hijack()
	if err != nil {
		return
	}
	p.mu.Lock()
	if p.conns == nil {
		p.conns = map[net.Conn]struct{}{}
	}
	p.conns[conn] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, conn)
		p.mu.Unlock()
		_ = conn.Close()
	}()
	if _, err := io.WriteString(buf, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := buf.Flush(); err != nil {
		return
	}
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := hello.ServerName
			if name == "" {
				name = host
			}
			return p.ca.Leaf(name)
		},
	}
	tlsConn := tls.Server(conn, tlsConfig)
	_ = tlsConn.SetDeadline(time.Now().Add(30 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		p.record(Capture{At: time.Now().UTC().Format(time.RFC3339), Method: "CONNECT", Host: host,
			URL: "https://" + host, Error: "TLS handshake failed (client may not trust the WowRouter CA): " + err.Error()})
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	inner := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			target := req.Host
			if target == "" {
				target = host
			}
			p.forward(w, req, "https", target)
		}),
		ReadHeaderTimeout: 30 * time.Second,
	}
	_ = inner.Serve(&singleConnListener{conn: tlsConn, done: make(chan struct{})})
}

// forward sends one decrypted/plain request upstream and captures it.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, scheme, host string) {
	start := time.Now()
	cap := Capture{At: start.UTC().Format(time.RFC3339), Method: r.Method, Host: host}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxCaptureBody+1))
	_ = r.Body.Close()
	if err != nil || len(body) > maxCaptureBody {
		cap.Error = "request body too large or unreadable"
		p.record(cap)
		http.Error(w, cap.Error, http.StatusRequestEntityTooLarge)
		return
	}
	cap.ReqBytes = len(body)
	cap.ReqPreview = preview(body)

	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.URL.Scheme = scheme
	out.URL.Host = host
	out.Host = hostOnly(host)
	out.Body = io.NopCloser(bytes.NewReader(body))
	out.ContentLength = int64(len(body))
	stripHopByHop(out.Header)
	cap.URL = out.URL.String()

	resp, err := p.transport.RoundTrip(out)
	cap.LatencyMS = int(time.Since(start).Milliseconds())
	if err != nil {
		cap.Error = err.Error()
		cap.StatusCode = http.StatusBadGateway
		p.record(cap)
		http.Error(w, "upstream request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCaptureBody+1))
	if err != nil || len(respBody) > maxCaptureBody {
		cap.Error = "response body too large or unreadable"
		cap.StatusCode = resp.StatusCode
		p.record(cap)
		http.Error(w, cap.Error, http.StatusBadGateway)
		return
	}
	cap.StatusCode = resp.StatusCode
	cap.RespBytes = len(respBody)
	cap.LatencyMS = int(time.Since(start).Milliseconds())
	p.record(cap)

	header := w.Header()
	for k, values := range resp.Header {
		for _, v := range values {
			header.Add(k, v)
		}
	}
	stripHopByHop(header)
	header.Set("Content-Length", strconv.Itoa(len(respBody)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func preview(body []byte) string {
	if len(body) > previewBytes {
		body = body[:previewBytes]
	}
	return strings.ToValidUTF8(string(body), "")
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// stripHopByHop removes connection-scoped headers that must not be relayed.
func stripHopByHop(h http.Header) {
	for _, name := range []string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	} {
		h.Del(name)
	}
}

type singleConnListener struct {
	conn      net.Conn
	once      sync.Once
	closeOnce sync.Once
	done      chan struct{}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	var conn net.Conn
	l.once.Do(func() { conn = l.conn })
	if conn != nil {
		return &bufferedConn{Conn: conn, reader: bufio.NewReader(conn)}, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *singleConnListener) Close() error {
	// Separate Once: sharing Accept's Once and closing done via a
	// select/default check raced two concurrent Close calls into a
	// double-close panic.
	l.closeOnce.Do(func() { close(l.done) })
	return l.conn.Close()
}
func (l *singleConnListener) Addr() net.Addr { return l.conn.LocalAddr() }

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.reader.Read(b) }
