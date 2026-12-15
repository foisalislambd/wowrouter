package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SSRF-safe fetching for caller-supplied URLs (MCP web_fetch and
// sync_pricing). The previous implementation resolved the host, checked
// the answer, then let the default client resolve again and follow
// redirects anywhere: a public URL could redirect to loopback/metadata,
// and DNS could rebind between check and dial.
//
// Here the dial itself is pinned: the hostname is resolved once per
// connection, every answer must be a public address, and the TCP dial
// goes to a validated IP (TLS still verifies against the URL hostname).
// Redirects are revalidated the same way, proxies are disabled (a proxy
// would resolve on our behalf), and URL credentials are refused.

var (
	ssrfLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(ctx, host)
	}
	ssrfDialTCP = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		return dialer.DialContext(ctx, network, addr)
	}
)

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this host"
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT shared space
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF special registry
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved (incl. broadcast)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
}

func isPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// parseIPLiteralLoose recognizes inet_aton forms (single decimal/hex/
// octal number, octal parts) that net.ParseIP rejects but resolvers
// accept, so "http://2852039166/" cannot pose as a hostname.
func parseIPLiteralLoose(host string) (net.IP, bool) {
	host = strings.TrimSuffix(host, ".")
	if ip := net.ParseIP(host); ip != nil {
		return ip, true
	}
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return nil, false
	}
	values := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, false
		}
		v, err := strconv.ParseUint(part, 0, 64)
		if err != nil {
			return nil, false
		}
		values[i] = v
	}
	for _, v := range values[:len(values)-1] {
		if v > 255 {
			return nil, false
		}
	}
	if values[len(values)-1] >= uint64(1)<<uint(8*(5-len(values))) {
		return nil, false
	}
	var ip uint32
	for i, v := range values[:len(values)-1] {
		ip |= uint32(v) << uint(24-8*i)
	}
	ip |= uint32(values[len(values)-1])
	return net.IPv4(byte(ip>>24), byte(ip>>16), byte(ip>>8), byte(ip)), true
}

func validatePublicURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("url must be an http(s) URL")
	}
	if parsed.User != nil {
		return nil, errors.New("URLs with embedded credentials are not fetched")
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "metadata.google.internal" || host == "metadata.goog" {
		return nil, errors.New("refusing to fetch a private or loopback address")
	}
	if ip, ok := parseIPLiteralLoose(host); ok && !isPublicIP(ip) {
		return nil, errors.New("refusing to fetch a private or loopback address")
	}
	return parsed, nil
}

// ssrfDialContext resolves host, requires every answer to be public,
// and dials a validated IP directly.
func ssrfDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip, ok := parseIPLiteralLoose(host); ok {
		if !isPublicIP(ip) {
			return nil, fmt.Errorf("refusing to dial a private or loopback address")
		}
		return ssrfDialTCP(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	ips, err := ssrfLookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("cannot resolve %s", host)
	}
	for _, ip := range ips {
		if !isPublicIP(ip.IP) {
			return nil, fmt.Errorf("refusing to dial a private or loopback address")
		}
	}
	var lastErr error
	for _, ip := range ips {
		conn, err := ssrfDialTCP(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func publicFetchClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           ssrfDialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if _, err := validatePublicURL(req.URL.String()); err != nil {
				return err
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refusing redirect from https to an insecure URL")
			}
			// Never carry credentials across a redirect.
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			return nil
		},
	}
}
