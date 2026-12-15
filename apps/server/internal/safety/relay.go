package safety

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// AllowedHost reports whether host (optionally host:port) matches the
// relay allow-list. Entries are exact hosts, host:port pairs, or
// "*.suffix" wildcards. An empty allow-list allows nothing: the relay is
// never an open proxy.
func AllowedHost(allow []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	name := host
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		name, port = h, p
	}
	for _, entry := range allow {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == host {
			return true
		}
		if strings.HasPrefix(entry, "*.") {
			suffix := entry[1:] // ".example.com"
			if strings.HasSuffix(name, suffix) && name != suffix[1:] {
				return true
			}
			continue
		}
		// Bare host entry matches any port; host:port entry matched above.
		if entry == name && !strings.Contains(entry, ":") {
			_ = port
			return true
		}
	}
	return false
}

// RelayHandler proxies one request to the allow-listed target in the
// "url" query parameter (the embedded-service / 1Proxy relay surface).
// Non-allow-listed hosts are rejected, hop-by-hop headers and the panel
// session cookie are stripped, and the caller must already be
// authenticated by the panel middleware.
func RelayHandler(allow []string, transport http.RoundTripper) http.HandlerFunc {
	if transport == nil {
		transport = &http.Transport{Proxy: nil, ResponseHeaderTimeout: 60 * time.Second}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		raw := r.URL.Query().Get("url")
		target, err := url.Parse(raw)
		if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
			http.Error(w, `{"error":"url query parameter must be an http(s) URL"}`, http.StatusBadRequest)
			return
		}
		if target.User != nil {
			http.Error(w, `{"error":"URLs with embedded credentials are not relayed"}`, http.StatusBadRequest)
			return
		}
		if !AllowedHost(allow, target.Host) {
			http.Error(w, `{"error":"host is not on the relay allow-list; add it in Settings first"}`, http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxCaptureBody+1))
		_ = r.Body.Close()
		if err != nil || len(body) > maxCaptureBody {
			http.Error(w, `{"error":"request body too large or unreadable"}`, http.StatusRequestEntityTooLarge)
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		out.URL = target
		out.Host = target.Host
		out.Body = io.NopCloser(strings.NewReader(string(body)))
		out.ContentLength = int64(len(body))
		stripHopByHop(out.Header)
		out.Header.Del("Cookie") // never leak the panel session upstream
		out.Header.Del("Authorization")

		resp, err := transport.RoundTrip(out)
		if err != nil {
			http.Error(w, `{"error":"upstream request failed"}`, http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCaptureBody+1))
		if err != nil || len(respBody) > maxCaptureBody {
			http.Error(w, `{"error":"response body too large or unreadable"}`, http.StatusBadGateway)
			return
		}
		header := w.Header()
		for k, values := range resp.Header {
			for _, v := range values {
				header.Add(k, v)
			}
		}
		stripHopByHop(header)
		// An allow-listed upstream must not set cookies on the panel
		// origin (session fixation / overwrite).
		header.Del("Set-Cookie")
		header.Set("Content-Length", strconv.Itoa(len(respBody)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBody)
	}
}
