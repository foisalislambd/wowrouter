package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func mcpTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	created, err := db.CreateRouterKey("mcp-test")
	if err != nil {
		t.Fatal(err)
	}
	return New(db, "", "127.0.0.1:8787", dir), created.Secret
}

func mcpCall(t *testing.T, server *Server, secret, body string, cookies ...*http.Cookie) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("mcp response %d %s", rec.Code, rec.Body.String())
	}
	return out
}

func mcpTextOf(t *testing.T, out map[string]any) string {
	t.Helper()
	result, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", out)
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no content: %v", out)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text
}

func TestMCPToolListBreadth(t *testing.T) {
	server, secret := mcpTestServer(t)
	out := mcpCall(t, server, secret, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools, _ := out["result"].(map[string]any)["tools"].([]any)
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{
		"list_providers", "get_provider", "update_provider", "enable_provider", "disable_provider", "test_provider",
		"list_keys", "create_key", "delete_key",
		"list_combos", "create_combo", "update_combo", "delete_combo", "set_combo_strategy", "routing_strategies",
		"search_activity", "export_activity", "clear_activity",
		"list_webhooks", "create_webhook", "delete_webhook", "test_webhook",
		"cache_stats", "clear_cache", "check_quota", "quota",
		"get_settings", "update_settings", "health", "health_detail", "db_health",
		"compression_preview", "compression_status", "compression_configure", "download_compression_model",
	} {
		if !names[want] {
			t.Errorf("missing MCP tool %s", want)
		}
	}
	if len(tools) < 45 {
		t.Errorf("only %d tools", len(tools))
	}
}

func TestMCPToolCalls(t *testing.T) {
	server, secret := mcpTestServer(t)
	if err := server.Store.ConfigurePanelAuth(true, "correct horse battery", ""); err != nil {
		t.Fatal(err)
	}
	login := jsonRequest(http.MethodPost, "/api/session", `{"password":"correct horse battery"}`)
	logged := httptest.NewRecorder()
	server.Handler().ServeHTTP(logged, login)
	if logged.Code != http.StatusOK {
		t.Fatalf("login %d %s", logged.Code, logged.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range logged.Result().Cookies() {
		if cookie.Name == sessionCookie {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("no session cookie")
	}

	strategies := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"routing_strategies","arguments":{}}}`))
	for _, want := range []string{"fusion", "pipeline", "jev", "judge"} {
		if !strings.Contains(strategies, want) {
			t.Errorf("strategies missing %s: %s", want, strategies)
		}
	}

	created := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_key","arguments":{"name":"from-mcp"}}}`, session))
	if !strings.Contains(created, "secret") {
		t.Errorf("create_key: %s", created)
	}
	keys := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_keys","arguments":{}}}`))
	if !strings.Contains(keys, "from-mcp") || strings.Contains(keys, `"secret"`) {
		t.Errorf("list_keys leaks or misses: %s", keys)
	}

	enabled := true
	providerKey := "test-provider-key"
	if _, err := server.Store.UpdateProvider("openai", store.ProviderUpdate{Enabled: &enabled, APIKey: &providerKey}); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gpt-4o-mini", "gpt-6-luna"} {
		if _, err := server.Store.SetModelActive("openai", model, true); err != nil {
			t.Fatal(err)
		}
	}
	combo := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"create_combo","arguments":{"name":"trio","models":["openai/gpt-4o-mini","openai/gpt-6-luna"],"strategy":"priority"}}}`, session))
	if !strings.Contains(combo, "trio") {
		t.Errorf("create_combo: %s", combo)
	}
	updated := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"set_combo_strategy","arguments":{"name":"trio","strategy":"round-robin"}}}`, session))
	if !strings.Contains(updated, "round-robin") {
		t.Errorf("set_combo_strategy: %s", updated)
	}

	status := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"compression_status","arguments":{}}}`))
	for _, want := range []string{"llmlingua", "omniglyph", "headroom", "heuristic-fallback", "not-configured"} {
		if !strings.Contains(status, want) {
			t.Errorf("compression_status missing %s: %s", want, status)
		}
	}

	activity := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"export_activity","arguments":{"limit":5}}}`))
	if !strings.HasPrefix(activity, "id,createdAt") {
		t.Errorf("export_activity: %s", activity)
	}
}

func TestMCPMutatingToolNeedsPanelSession(t *testing.T) {
	server, secret := mcpTestServer(t)
	if err := server.Store.ConfigurePanelAuth(true, "correct horse battery", ""); err != nil {
		t.Fatal(err)
	}
	out := mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"create_key","arguments":{"name":"blocked"}}}`)
	if _, ok := out["error"]; !ok {
		t.Fatalf("mutating tool ran without panel session: %v", out)
	}
	// Read tools still work with just the router key.
	read := mcpTextOf(t, mcpCall(t, server, secret,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"list_keys","arguments":{}}}`))
	if !strings.Contains(read, "keys") {
		t.Errorf("list_keys under panel lock: %s", read)
	}
}

func TestCompressionPreviewAPI(t *testing.T) {
	server, _ := mcpTestServer(t)
	preview := postJSON(t, server, "/api/compression/preview", `{"mode":"llmlingua","text":"please just basically explain distributed consensus raft leader election in detail"}`)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), "heuristic-fallback") || !strings.Contains(preview.Body.String(), "modes") {
		t.Fatalf("llmlingua preview %d %s", preview.Code, preview.Body.String())
	}
	glyph := postJSON(t, server, "/api/compression/preview", `{"mode":"omniglyph","text":"hello"}`)
	if glyph.Code != http.StatusUnprocessableEntity || !strings.Contains(glyph.Body.String(), "WOWROUTER_OMNIGLYPH_URL") {
		t.Fatalf("omniglyph preview %d %s", glyph.Code, glyph.Body.String())
	}
	status := getJSON(t, server, "/api/compression/status")
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "llmlingua") {
		t.Fatalf("status %d %s", status.Code, status.Body.String())
	}
}
