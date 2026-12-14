package httpapi

// Prometheus observability: GET /metrics (text exposition format 0.0.4,
// no new dependencies), GET /livez and GET /readyz. The routes are
// registered on the same mux as everything else, so the allowPanel
// wrapper in Handler() still applies to them exactly as it does to
// /health. Request counters are kept per Server (see metricsFor) so a
// scrape reflects every request that Server has served, whichever
// Handler() value served it.

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// metricsState is the request accounting for one Server.
type metricsState struct {
	mu        sync.Mutex
	requests  map[requestKey]uint64
	durations map[string]*durationAgg // by route class
	inFlight  atomic.Int64
}

type requestKey struct {
	route  string
	method string
	status int
}

type durationAgg struct {
	buckets []uint64 // cumulative counts are derived at scrape time
	sum     float64
	count   uint64
}

// durationBuckets are the histogram upper bounds in seconds.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

func (s *Server) metricsFor() *metricsState {
	s.metricsMu.Lock()
	defer s.metricsMu.Unlock()
	if s.reqMetrics == nil {
		s.reqMetrics = &metricsState{
			requests:  map[requestKey]uint64{},
			durations: map[string]*durationAgg{},
		}
	}
	return s.reqMetrics
}

// routeClass buckets a path into a low-cardinality label. It never
// includes ids, slugs or model names.
func routeClass(path string) string {
	switch {
	case path == "/metrics" || path == "/livez" || path == "/readyz" || path == "/health":
		return "observability"
	case strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1beta/"):
		return "gateway"
	case strings.HasPrefix(path, "/api/"):
		return "panel_api"
	case path == "/mcp" || strings.HasPrefix(path, "/mcp/"):
		return "mcp"
	case path == "/a2a" || strings.HasPrefix(path, "/.well-known/"):
		return "agent"
	case strings.HasPrefix(path, "/oauth/"):
		return "oauth"
	default:
		return "panel"
	}
}

// observeRequests counts every request the mux serves, by route class,
// method and status, with a duration histogram per route class.
func (s *Server) observeRequests(next http.Handler) http.Handler {
	state := s.metricsFor()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state.inFlight.Add(1)
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		// Deferred so a panicking handler still decrements in-flight
		// and is counted, instead of leaking the gauge forever.
		defer func() {
			state.inFlight.Add(-1)
			route := routeClass(r.URL.Path)
			elapsed := time.Since(started).Seconds()
			state.mu.Lock()
			defer state.mu.Unlock()
			state.requests[requestKey{route: route, method: metricMethod(r.Method), status: rec.status}]++
			agg := state.durations[route]
			if agg == nil {
				agg = &durationAgg{buckets: make([]uint64, len(durationBuckets))}
				state.durations[route] = agg
			}
			for i, bound := range durationBuckets {
				if elapsed <= bound {
					agg.buckets[i]++
				}
			}
			agg.sum += elapsed
			agg.count++
		}()
		next.ServeHTTP(rec, r)
	})
}

// metricMethod bounds the method label cardinality: r.Method is
// client-controlled, so arbitrary methods would grow the counter map
// (and the scrape) without bound.
func metricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

// statusRecorder captures the status code while passing through the
// optional interfaces handlers rely on (Flusher for SSE, Hijacker for
// WebSocket upgrades, Unwrap for http.ResponseController).
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		r.ResponseWriter.WriteHeader(status) // informational; final status still to come
		return
	}
	if r.wroteHeader {
		return // net/http ignores later calls; forwarding only logs noise
	}
	r.status = status
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	r.wroteHeader = true
	return r.ResponseWriter.Write(body)
}

func (r *statusRecorder) Flush() {
	// Flush sends the implicit 200; record it so a later
	// WriteHeader(500) is not counted as the served status.
	r.wroteHeader = true
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijacking is not supported by the underlying ResponseWriter")
	}
	r.wroteHeader = true
	r.status = http.StatusSwitchingProtocols
	return hijacker.Hijack()
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// livez is the liveness probe: the process is up and serving HTTP.
// It deliberately does not touch the store.
func (s *Server) livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

// readyz is the readiness probe: 200 only when the store answers a
// cheap query, 503 otherwise (no store, or the store is unreachable).
func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if s.Store == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready: no store\n"))
		return
	}
	if _, _, _, err := s.Store.Overview(); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready: store unreachable\n"))
		return
	}
	_, _ = w.Write([]byte("ok\n"))
}

// loopbackRequest reports a genuinely local request: loopback peer
// address and a loopback Host header.
func loopbackRequest(r *http.Request) bool {
	if r == nil || !loopbackHost(requestHost(r)) {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// metrics serves the Prometheus text exposition.
//
// Auth decision: when a panel password (or OIDC) is set, /metrics
// requires a signed-in panel session, except for loopback scrapes
// (loopback RemoteAddr and a loopback Host, so a local Prometheus
// scraping 127.0.0.1 keeps working and DNS-rebinding hosts do not get
// the exemption). With no panel password it stays open, like the rest
// of the panel. A store error while checking fails open so the scrape
// can still report wowrouter_store_up 0. /livez and /readyz are always
// open: probes must not need credentials.
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if s.Store != nil && !loopbackRequest(r) {
		if locked, err := s.Store.PanelLocked(); err == nil && locked {
			if _, _, ok, err := s.currentIdentity(r); err != nil || !ok {
				writeAPIError(w, http.StatusUnauthorized, signInMessage)
				return
			}
		}
	}
	var out strings.Builder
	gauge := func(name, help string, value float64) {
		fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n",
			name, help, name, name, formatMetricValue(value))
	}

	gauge("wowrouter_up", "Whether the WowRouter server is up (always 1 when scraped).", 1)
	started := s.started
	if started.IsZero() {
		started = time.Now()
	}
	gauge("wowrouter_uptime_seconds", "Seconds since the server started.", time.Since(started).Seconds())
	gauge("process_start_time_seconds", "Start time of the process since unix epoch in seconds.", float64(started.Unix()))

	fmt.Fprintf(&out, "# HELP wowrouter_go_info Go runtime version.\n# TYPE wowrouter_go_info gauge\nwowrouter_go_info{version=\"%s\"} 1\n",
		escapeLabelValue(runtime.Version()))
	gauge("go_goroutines", "Number of goroutines that currently exist.", float64(runtime.NumGoroutine()))
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	gauge("go_memstats_alloc_bytes", "Bytes of allocated heap objects.", float64(mem.Alloc))
	gauge("go_memstats_sys_bytes", "Bytes of memory obtained from the system.", float64(mem.Sys))
	gauge("go_memstats_heap_inuse_bytes", "Bytes in in-use heap spans.", float64(mem.HeapInuse))
	fmt.Fprintf(&out, "# HELP go_gc_cycles_total Completed GC cycles.\n# TYPE go_gc_cycles_total counter\ngo_gc_cycles_total %d\n", mem.NumGC)

	state := s.metricsFor()
	gauge("wowrouter_http_requests_in_flight", "HTTP requests currently being served.", float64(state.inFlight.Load()))

	state.mu.Lock()
	keys := make([]requestKey, 0, len(state.requests))
	for key := range state.requests {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].route != keys[j].route {
			return keys[i].route < keys[j].route
		}
		if keys[i].method != keys[j].method {
			return keys[i].method < keys[j].method
		}
		return keys[i].status < keys[j].status
	})
	out.WriteString("# HELP wowrouter_http_requests_total HTTP requests served, by route class, method and status.\n")
	out.WriteString("# TYPE wowrouter_http_requests_total counter\n")
	for _, key := range keys {
		fmt.Fprintf(&out, "wowrouter_http_requests_total{route=\"%s\",method=\"%s\",status=\"%s\"} %d\n",
			escapeLabelValue(key.route), escapeLabelValue(key.method),
			strconv.Itoa(key.status), state.requests[key])
	}
	routes := make([]string, 0, len(state.durations))
	for route := range state.durations {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	out.WriteString("# HELP wowrouter_http_request_duration_seconds HTTP request duration by route class.\n")
	out.WriteString("# TYPE wowrouter_http_request_duration_seconds histogram\n")
	for _, route := range routes {
		agg := state.durations[route]
		for i, bound := range durationBuckets {
			fmt.Fprintf(&out, "wowrouter_http_request_duration_seconds_bucket{route=\"%s\",le=\"%s\"} %d\n",
				escapeLabelValue(route), formatMetricValue(bound), agg.buckets[i])
		}
		fmt.Fprintf(&out, "wowrouter_http_request_duration_seconds_bucket{route=\"%s\",le=\"+Inf\"} %d\n",
			escapeLabelValue(route), agg.count)
		fmt.Fprintf(&out, "wowrouter_http_request_duration_seconds_sum{route=\"%s\"} %s\n",
			escapeLabelValue(route), formatMetricValue(agg.sum))
		fmt.Fprintf(&out, "wowrouter_http_request_duration_seconds_count{route=\"%s\"} %d\n",
			escapeLabelValue(route), agg.count)
	}
	state.mu.Unlock()

	// Store gauges. A store error is reported as wowrouter_store_up 0
	// rather than failing the whole scrape. There is no cheap total
	// account count in the store surface, so accounts are not exported.
	if s.Store == nil {
		gauge("wowrouter_store_up", "Whether the store answered the last metrics query.", 0)
	} else if providers, activeModels, keys, err := s.Store.Overview(); err != nil {
		gauge("wowrouter_store_up", "Whether the store answered the last metrics query.", 0)
	} else {
		gauge("wowrouter_store_up", "Whether the store answered the last metrics query.", 1)
		gauge("wowrouter_providers", "Providers in the catalog store.", float64(providers))
		gauge("wowrouter_active_models", "Active models on enabled, credentialed providers.", float64(activeModels))
		gauge("wowrouter_router_keys", "Router API keys.", float64(keys))
		if enabled, err := s.Store.EnabledProviderCount(); err == nil {
			gauge("wowrouter_providers_enabled", "Enabled providers with a credential (or key-optional).", float64(enabled))
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(out.String()))
}

func formatMetricValue(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

// escapeLabelValue escapes a label value per the exposition format
// (backslash, double-quote and newline). Callers wrap it in quotes.
func escapeLabelValue(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\n", "\\n")
	value = strings.ReplaceAll(value, "\"", "\\\"")
	return value
}
