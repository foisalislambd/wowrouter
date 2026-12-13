package exec

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
)

// chromeHTTPClient is the browser-shaped TLS client used for web-login
// providers. OmniRoute uses wreq-js for the same reason: the site answers
// a stock Go or Node fingerprint with a challenge. The ClientHello here is
// uTLS Chrome. HTTP/1.1 is negotiated so the standard transport can use the
// connection.

var (
	chromeOnce sync.Once
	chrome     *http.Client
)

func chromeHTTPClient() *http.Client {
	chromeOnce.Do(func() {
		transport := &http.Transport{
			DialTLSContext:      dialChrome,
			ForceAttemptHTTP2:   false,
			TLSHandshakeTimeout: 20 * time.Second,
			IdleConnTimeout:     30 * time.Second,
		}
		chrome = &http.Client{Transport: transport, Timeout: 120 * time.Second}
	})
	return chrome
}

func dialChrome(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	raw, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	conn := utls.UClient(raw, &utls.Config{
		ServerName: host,
		NextProtos: []string{"http/1.1"},
		MinVersion: tls.VersionTLS12,
	}, utls.HelloChrome_Auto)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}
