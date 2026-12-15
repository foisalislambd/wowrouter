package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/store"
)

// --- SSRF: web_fetch / sync_pricing ---

func TestAuditWebFetchRedirectToPrivateRefused(t *testing.T) {
	privateHit := false
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		privateHit = true
		_, _ = w.Write([]byte("metadata-secret"))
	}))
	defer private.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, private.URL+"/latest/meta-data/", http.StatusFound)
	}))
	defer public.Close()

	// Pretend public.test is a public host that dials the test server;
	// the redirect target is a literal loopback address.
	origLookup, origDial := ssrfLookupIPAddr, ssrfDialTCP
	defer func() { ssrfLookupIPAddr, ssrfDialTCP = origLookup, origDial }()
	ssrfLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	publicAddr := strings.TrimPrefix(public.URL, "http://")
	ssrfDialTCP = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, publicAddr)
	}
	port := publicAddr[strings.LastIndex(publicAddr, ":")+1:]
	_, err := mcpWebFetch(context.Background(), "http://public.test:"+port+"/start")
	if err == nil {
		t.Fatal("web_fetch followed redirect to loopback")
	}
	if privateHit {
		t.Fatal("private redirect target was contacted")
	}
}

func TestAuditWebFetchPrivateAndRebindingRefused(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/admin",
		"http://[::1]/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/internal", // CGNAT shared address space
		"http://2852039166/latest",   // metadata as decimal
		"https://user:pass@example.com/",
	} {
		if _, err := mcpWebFetch(context.Background(), raw); err == nil {
			t.Fatalf("web_fetch accepted %s", raw)
		}
	}
	// DNS rebinding: name resolves to a private address at dial time.
	origLookup := ssrfLookupIPAddr
	defer func() { ssrfLookupIPAddr = origLookup }()
	ssrfLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
	}
	if _, err := mcpWebFetch(context.Background(), "http://rebind.example.com/"); err == nil {
		t.Fatal("web_fetch accepted rebinding host")
	}
}

func TestAuditSyncPricingSSRFRefused(t *testing.T) {
	server, _ := newCacheTestServer(t)
	hit := false
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		_, _ = w.Write([]byte(`{"m":{"input_cost_per_token":1,"output_cost_per_token":2}}`))
	}))
	defer internal.Close()
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	_, err := server.mcpSyncPricing(req, map[string]any{"url": internal.URL + "/prices.json", "dryRun": true})
	if err == nil {
		t.Fatal("sync_pricing fetched loopback URL")
	}
	if hit {
		t.Fatal("sync_pricing contacted internal server")
	}
}

// --- Cache isolation across router keys ---

func TestAuditExactCacheIsolatedPerKey(t *testing.T) {
	server, _ := newCacheTestServer(t)
	features, err := server.Store.Features()
	if err != nil {
		t.Fatal(err)
	}
	features.Cache = true
	if _, err := server.Store.SaveFeatures(features); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hello there"}]}`)
	payload := []byte(`{"choices":[{"message":{"content":"for key A only"}}]}`)
	// Internal calls (MCP/batch) carry no Authorization header; the key
	// id is the caller identity and must scope the exact cache.
	reqA := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqB := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	server.rememberCacheForKey(reqA, "key-a", "m", body, payload, 200, false)
	if hit, _ := server.cacheLookupForKey(reqB, "key-b", "m", body); hit != nil {
		t.Fatalf("exact cache served key A's response to key B: %s", hit)
	}
	if hit, kind := server.cacheLookupForKey(reqA, "key-a", "m", body); string(hit) != string(payload) || kind != CacheKindExact {
		t.Fatalf("exact cache miss for owner: %s %q", hit, kind)
	}
	// Semantic cache likewise: same prompt, different key id, no hit.
	enableSemantic(t, server)
	server.rememberCacheForKey(reqA, "key-a", "m", []byte(semanticBodyA), payload, 200, false)
	if hit, _ := server.cacheLookupForKey(reqB, "key-b", "m", []byte(semanticBodyB)); hit != nil {
		t.Fatalf("semantic cache served key A's response to key B: %s", hit)
	}
}

// --- Passthrough: Set-Cookie + rate limit ---

func auditKeyWithRPM(t *testing.T, s *Server, rpm int) (string, string) {
	t.Helper()
	created, err := s.Store.CreateRouterKeyWithPolicy("audit", store.KeyPolicy{RPMLimit: &rpm}, "")
	if err != nil {
		t.Fatal(err)
	}
	return created.ID, created.Secret
}

func TestAuditPassthroughStripsSetCookieAndRateLimits(t *testing.T) {
	server, _ := newCacheTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "panel_session=attacker-fixed; Path=/")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()
	// Enable a catalog provider pointing at the test upstream.
	providers, err := server.Store.ListProviders()
	if err != nil || len(providers) == 0 {
		t.Fatal(err)
	}
	slug := ""
	for _, p := range providers {
		if p.Protocol == "openai-chat" || p.Protocol == "openai" {
			slug = p.Slug
			break
		}
	}
	if slug == "" {
		slug = providers[0].Slug
	}
	base, key, enabled := upstream.URL, "sk-test", true
	if _, err := server.Store.UpdateProvider(slug, store.ProviderUpdate{BaseURL: &base, APIKey: &key, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	keyID, secret := auditKeyWithRPM(t, server, 1)
	_ = keyID
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v1/providers/"+slug+"/models", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		req.SetPathValue("p", slug)
		req.SetPathValue("path", "models")
		rec := httptest.NewRecorder()
		server.providerPassthrough(rec, req)
		return rec
	}
	first := call()
	if first.Code != http.StatusOK {
		t.Fatalf("passthrough status %d: %s", first.Code, first.Body.String())
	}
	if got := first.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("passthrough forwarded Set-Cookie: %q", got)
	}
	second := call()
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("passthrough ignored per-key RPM: status %d", second.Code)
	}
}

// --- Rate-limit bypass on search / OCR / music-forward / messages ---

func TestAuditSearchAndOCRAndForwardRateLimited(t *testing.T) {
	server, _ := newCacheTestServer(t)
	_, secret := auditKeyWithRPM(t, server, 1)
	// Exhaust the single slot through the shared limiter.
	keyID, err := server.Store.AuthenticateRouterKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Store.RejectIfKeyRateLimited(keyID); err != nil {
		t.Fatal(err)
	}
	searchReq := httptest.NewRequest(http.MethodPost, "/v1/search", strings.NewReader(`{"query":"x"}`))
	searchReq.Header.Set("Authorization", "Bearer "+secret)
	rec := httptest.NewRecorder()
	server.gatewaySearch(rec, searchReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("search bypassed rate limit: %d %s", rec.Code, rec.Body.String())
	}
	ocrReq := httptest.NewRequest(http.MethodPost, "/v1/ocr", strings.NewReader(`{"model":"mistral/mistral-ocr-latest","image_url":"https://example.com/a.png"}`))
	ocrReq.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	server.gatewayOCR(rec, ocrReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("OCR bypassed rate limit: %d %s", rec.Code, rec.Body.String())
	}
	musicReq := httptest.NewRequest(http.MethodPost, "/v1/music/generations", strings.NewReader(`{"model":"elevenlabs/music_v1","prompt":"song"}`))
	musicReq.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	server.gatewayMusicGenerations(rec, musicReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("music forward bypassed rate limit: %d %s", rec.Code, rec.Body.String())
	}
	modReq := httptest.NewRequest(http.MethodPost, "/v1/moderations", strings.NewReader(`{"model":"omni-moderation-latest","input":"x"}`))
	modReq.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	server.gatewayModerations(rec, modReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("moderations bypassed rate limit: %d %s", rec.Code, rec.Body.String())
	}
}

// --- Secret leakage ---

func TestAuditProviderRequestRedactsURLAndCustomHeaders(t *testing.T) {
	header := http.Header{}
	header.Set("Authorization", "Bearer supersecretvalue")
	header.Set("X-Custom-Auth-Token", "customsecretvalue")
	header.Set("Content-Type", "application/json")
	raw := providerRequest(http.MethodGet,
		"https://search.example.com/?engine=google&q=x&api_key=searchsecretvalue&access_token=tokensecretvalue",
		header, []byte(`{"q":"x"}`))
	for _, secret := range []string{"supersecretvalue", "customsecretvalue", "searchsecretvalue", "tokensecretvalue"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("providerRequest leaks %q: %s", secret, raw)
		}
	}
}

func TestAuditErrorResponsesScrubCredentials(t *testing.T) {
	rec := httptest.NewRecorder()
	writeOpenAIError(rec, http.StatusBadGateway,
		`Get "https://api.example.com/v1?api_key=leakedsecret123": dial failed, key sk-proj-abcdefghijklmnopqrstuvwxyz0123456789`,
		"server_error", "upstream_error")
	body := rec.Body.String()
	if strings.Contains(body, "leakedsecret123") || strings.Contains(body, "sk-proj-") {
		t.Fatalf("error response leaks credentials: %s", body)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("error body not JSON: %v", err)
	}
}

func TestAuditMCPActivityAndSettingsDoNotLeak(t *testing.T) {
	server, _ := newCacheTestServer(t)
	// Seed an activity row carrying a request body and a proxy credential.
	if err := server.Store.AddLog(store.LogInput{
		Source: "gateway", ModelID: "m", StatusCode: 200,
		Request: `{"body":{"messages":[{"content":"private prompt text"}]}}`,
	}); err != nil {
		t.Fatal(err)
	}
	guards, err := server.Store.Guards()
	if err != nil {
		t.Fatal(err)
	}
	guards.UpstreamProxy = "http://proxyuser:proxypass123@proxy.example.com:8080"
	if _, err := server.Store.SaveGuards(guards); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	for _, tool := range []string{"search_activity", "get_settings", "get_guards", "get_provider"} {
		args := map[string]any{}
		if tool == "get_provider" {
			providers, _ := server.Store.ListProviders()
			if len(providers) == 0 {
				continue
			}
			args["slug"] = providers[0].Slug
			// Give it a credential-bearing custom header.
			headers := map[string]string{"X-Api-Key": "customheadersecret"}
			if _, err := server.Store.UpdateProvider(providers[0].Slug, store.ProviderUpdate{CustomHeaders: &headers}); err != nil {
				t.Fatal(err)
			}
		}
		text, err := server.runMCPTool(req, tool, args)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		for _, secret := range []string{"private prompt text", "proxypass123", "customheadersecret"} {
			if strings.Contains(text, secret) {
				t.Fatalf("MCP %s leaks %q: %s", tool, secret, text)
			}
		}
	}
	// get_activity by id likewise.
	items, _, err := server.Store.SearchLogs("", "", 1, 0)
	if err != nil || len(items) == 0 {
		t.Fatalf("logs: %v", err)
	}
	text, err := server.runMCPTool(req, "get_activity", map[string]any{"id": float64(items[0].ID)})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "private prompt text") {
		t.Fatalf("MCP get_activity leaks request body: %s", text)
	}
	_ = fmt.Sprint()
	_ = time.Now
}
