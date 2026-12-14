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
)

func mcpParityCall(t *testing.T, server *Server, secret, name string, args map[string]any, cookies ...*http.Cookie) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	out := mcpCall(t, server, secret, string(raw), cookies...)
	if errObj, ok := out["error"].(map[string]any); ok {
		t.Fatalf("%s error: %v", name, errObj)
	}
	return mcpTextOf(t, out)
}

func TestMCPParityToolsListed(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range mcpTools() {
		names[tool["name"].(string)] = true
	}
	for _, want := range []string{
		"memory_search", "memory_add", "memory_clear", "skills_execute",
		"ccr_store", "ccr_retrieve", "ccr_inspect", "ccr_list", "ccr_delete", "ccr_stats",
		"pool_stats", "session_snapshot", "web_search", "web_fetch", "x_search",
		"perplexity_research", "simulate_route", "explain_route", "test_combo",
		"best_combo_for_task", "pick_fastest_model", "tool_search",
		"set_budget_guard", "set_resilience_profile", "sync_pricing", "radar_catalog",
	} {
		if !names[want] {
			t.Errorf("tool %s not listed", want)
		}
	}
}

func TestMCPParityMemoryCCRAndGuards(t *testing.T) {
	server, secret := mcpTestServer(t)
	// Mutating parity tools require the panel-password session, like the rest.
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "memory_add", "arguments": map[string]any{"body": "x"}},
	})
	out := mcpCall(t, server, secret, string(raw))
	if _, ok := out["error"]; !ok {
		t.Fatalf("memory_add without panel password should be refused: %v", out)
	}
	if err := server.Store.ConfigurePanelAuth(true, "test-password-1", ""); err != nil {
		t.Fatal(err)
	}
	token, _, err := server.Store.CreateSession(3600_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: token}

	mcpParityCall(t, server, secret, "memory_add", map[string]any{"body": "user likes tea"}, cookie)
	found := mcpParityCall(t, server, secret, "memory_search", map[string]any{"query": "tea"})
	if !strings.Contains(found, "user likes tea") {
		t.Fatalf("memory_search: %s", found)
	}

	stored := mcpParityCall(t, server, secret, "ccr_store",
		map[string]any{"content": "alpha line\nbeta line\ngamma line"}, cookie)
	var ref struct {
		Ref string `json:"ref"`
	}
	if err := json.Unmarshal([]byte(stored), &ref); err != nil || !strings.HasPrefix(ref.Ref, "ccr://") {
		t.Fatalf("ccr_store: %s %v", stored, err)
	}
	grep := mcpParityCall(t, server, secret, "ccr_retrieve", map[string]any{"ref": ref.Ref, "mode": "grep", "query": "beta"})
	if grep != "beta line" {
		t.Fatalf("ccr grep: %q", grep)
	}
	stats := mcpParityCall(t, server, secret, "ccr_stats", nil)
	if !strings.Contains(stats, `"blocks": 1`) {
		t.Fatalf("ccr_stats: %s", stats)
	}
	mcpParityCall(t, server, secret, "ccr_delete", map[string]any{"ref": ref.Ref}, cookie)
	if stats := mcpParityCall(t, server, secret, "ccr_stats", nil); !strings.Contains(stats, `"blocks": 0`) {
		t.Fatalf("ccr_stats after delete: %s", stats)
	}

	guard := mcpParityCall(t, server, secret, "set_budget_guard",
		map[string]any{"limitUsd": 5.0, "action": "block"}, cookie)
	if !strings.Contains(guard, `"action": "block"`) {
		t.Fatalf("budget guard: %s", guard)
	}
	profile := mcpParityCall(t, server, secret, "set_resilience_profile",
		map[string]any{"profile": "conservative"}, cookie)
	if !strings.Contains(profile, `"rpm": 60`) {
		t.Fatalf("resilience profile: %s", profile)
	}
	if guards, err := server.Store.Guards(); err != nil || guards.RPM != 60 {
		t.Fatalf("guards rpm not applied: %+v %v", guards, err)
	}
}

func TestMCPParityReadTools(t *testing.T) {
	server, secret := mcpTestServer(t)
	for _, name := range []string{"pool_stats", "session_snapshot", "radar_catalog", "get_budget_guard", "get_resilience_profile"} {
		if text := mcpParityCall(t, server, secret, name, nil); text == "" {
			t.Errorf("%s returned empty", name)
		}
	}
	search := mcpParityCall(t, server, secret, "tool_search", map[string]any{"query": "ccr"})
	if !strings.Contains(search, "ccr_store") {
		t.Fatalf("tool_search: %s", search)
	}
	// web_fetch refuses loopback targets.
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "web_fetch", "arguments": map[string]any{"url": "http://127.0.0.1:8787/"}},
	})
	out := mcpCall(t, server, secret, string(raw))
	if _, ok := out["error"]; !ok {
		t.Fatalf("web_fetch loopback should fail: %v", out)
	}
	// web_search with no search provider enabled is a clear error.
	raw, _ = json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "web_search", "arguments": map[string]any{"query": "wowrouter"}},
	})
	out = mcpCall(t, server, secret, string(raw))
	errObj, ok := out["error"].(map[string]any)
	if !ok || !strings.Contains(fmt.Sprint(errObj["message"]), "search provider") {
		t.Fatalf("web_search should explain missing provider: %v", out)
	}
}

func TestMCPParitySyncPricingDryRun(t *testing.T) {
	server, secret := mcpTestServer(t)
	if err := server.Store.ConfigurePanelAuth(true, "test-password-1", ""); err != nil {
		t.Fatal(err)
	}
	token, _, err := server.Store.CreateSession(3600_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: sessionCookie, Value: token}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"gpt-4o":{"input_cost_per_token":0.0000025,"output_cost_per_token":0.00001}}`)
	}))
	defer upstream.Close()
	// sync_pricing refuses private/loopback URLs (SSRF guard, covered by
	// TestAuditSyncPricingSSRFRefused), so present the fixture as a
	// public host whose dial lands on the test server.
	origLookup, origDial := ssrfLookupIPAddr, ssrfDialTCP
	defer func() { ssrfLookupIPAddr, ssrfDialTCP = origLookup, origDial }()
	ssrfLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	upstreamAddr := strings.TrimPrefix(upstream.URL, "http://")
	ssrfDialTCP = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, upstreamAddr)
	}
	port := upstreamAddr[strings.LastIndex(upstreamAddr, ":")+1:]
	text := mcpParityCall(t, server, secret, "sync_pricing",
		map[string]any{"dryRun": true, "url": "http://public.test:" + port + "/prices.json"}, cookie)
	if !strings.Contains(text, `"dryRun": true`) || !strings.Contains(text, `"entries": 1`) {
		t.Fatalf("sync_pricing: %s", text)
	}
}
