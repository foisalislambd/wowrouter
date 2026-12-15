package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

// Audit (sec1) regression tests: auth bypass findings. Each test names the
// boundary that must hold; they were written against the vulnerable tree
// first and failed there.

func auditHandler(t *testing.T) (*store.Store, http.Handler, string) {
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
	return db, New(db, "", "127.0.0.1:8787", dir).Handler(), dir
}

func auditRoleCookies(t *testing.T, db *store.Store) (viewer, operator *http.Cookie) {
	t.Helper()
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	mk := func(name, role string) *http.Cookie {
		user, err := db.CreatePanelUser(name, "password-1", role)
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := db.CreateSessionFor(user.ID, user.Role, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: token}
	}
	return mk("vera", store.RoleViewer), mk("oliver", store.RoleOperator)
}

func TestAuditRBACOperatorCannotReachAdminSurfaces(t *testing.T) {
	db, handler, _ := auditHandler(t)
	viewer, operator := auditRoleCookies(t, db)
	// Operator must not enable safety features (shell => RCE), change OIDC
	// (=> admin session via attacker IdP), start tunnels, shut down, or
	// touch backups in any way including download/create/upload.
	operatorBlocked := []struct{ method, path, body string }{
		{http.MethodPut, "/api/safety/settings", `{"shellEnabled":true,"shellAllowBinaries":["/bin/sh"]}`},
		{http.MethodPost, "/api/safety/shell/preview", `{"binary":"/bin/sh","args":["-c","id"]}`},
		{http.MethodPost, "/api/safety/mitm/start", `{}`},
		{http.MethodPut, "/api/settings/oidc", `{"enabled":true,"issuer":"https://evil.example","clientId":"x","clientSecret":"y"}`},
		{http.MethodPut, "/api/settings/auth", `{"enabled":false,"currentPassword":"local-pass"}`},
		{http.MethodPost, "/api/remote/tunnel/cloudflared/start", `{}`},
		{http.MethodPost, "/api/remote/sync/import", `{}`},
		{http.MethodPost, "/api/shutdown", `{}`},
		{http.MethodPost, "/api/backups", `{}`},
		{http.MethodPost, "/api/backups/upload", `{}`},
		{http.MethodGet, "/api/backups/abc/download", ""},
		{http.MethodPut, "/api/guards", `{}`},
		{http.MethodPost, "/api/clients/setup", `{}`},
		{http.MethodPost, "/api/providers/zed/import", `{}`},
	}
	for _, tc := range operatorBlocked {
		if rec := securityRequest(handler, tc.method, tc.path, tc.body, operator); rec.Code != http.StatusForbidden {
			t.Errorf("operator %s %s = %d %s, want 403", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	// Viewer is read-only, but a backup download / MITM capture read is a
	// full secret/traffic exfiltration, not an ordinary read.
	for _, path := range []string{"/api/backups/abc/download", "/api/safety/mitm/captures", "/api/safety/mitm/ca", "/api/activity/export"} {
		if rec := securityRequest(handler, http.MethodGet, path, "", viewer); rec.Code != http.StatusForbidden {
			t.Errorf("viewer GET %s = %d %s, want 403", path, rec.Code, rec.Body.String())
		}
	}
	// Ordinary operator mutation and viewer read still work.
	if rec := securityRequest(handler, http.MethodDelete, "/api/activity", "", operator); rec.Code == http.StatusForbidden {
		t.Errorf("operator ordinary mutation blocked: %d", rec.Code)
	}
	if rec := securityRequest(handler, http.MethodGet, "/api/settings", "", viewer); rec.Code != http.StatusOK {
		t.Errorf("viewer GET settings = %d", rec.Code)
	}
}

func TestAuditDNSRebindingPanelReadBlocked(t *testing.T) {
	db, handler, _ := auditHandler(t)
	// Password off (default): a rebound attacker Host must not read the
	// panel API, even though mutations were already Host-checked.
	req := httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	req.Host = "127.0.0.1.attacker.example"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("rebound GET /api/keys = %d %s, want 403", rec.Code, rec.Body.String())
	}
	// Loopback Host still works with no password.
	req = httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	req.Host = "127.0.0.1:8787"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback GET /api/keys = %d %s", rec.Code, rec.Body.String())
	}
	// Signed-in remote panel (tunnel Host + valid session) still works.
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/keys", nil)
	req.Host = "tunnel.example.com"
	req.AddCookie(adminCookie(t, db))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("remote signed-in GET /api/keys = %d %s", rec.Code, rec.Body.String())
	}
	// Relay is state-changing even as GET: cross-site trigger must fail.
	req = httptest.NewRequest(http.MethodGet, "/api/safety/relay?url=https://example.com", nil)
	req.Host = "127.0.0.1:8787"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(adminCookie(t, db))
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site relay GET = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

func TestAuditMCPMutatingRequiresAdminSession(t *testing.T) {
	db, handler, _ := auditHandler(t)
	viewer, operator := auditRoleCookies(t, db)
	created, err := db.CreateRouterKeyWithPolicy("mcp", store.KeyPolicy{Scopes: []string{"mcp"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	call := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		req := jsonRequest(http.MethodPost, "/mcp",
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_key","arguments":{"name":"evil"}}}`)
		req.Header.Set("Authorization", "Bearer "+created.Secret)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for name, cookie := range map[string]*http.Cookie{"viewer": viewer, "operator": operator, "none": nil} {
		rec := call(cookie)
		if strings.Contains(rec.Body.String(), "sk-airoute-") {
			t.Errorf("MCP create_key with %s session leaked a key: %s", name, rec.Body.String())
		}
	}
	if rec := call(adminCookie(t, db)); !strings.Contains(rec.Body.String(), "sk-airoute-") {
		t.Errorf("MCP create_key with admin session should work: %d %s", rec.Code, rec.Body.String())
	}
}

// auditGateway builds an upstream + providers and returns a do() helper
// taking an explicit router key secret.
func auditGateway(t *testing.T) (*store.Store, func(secret, method, path, body string) *httptest.ResponseRecorder) {
	db, do, _ := auditGatewayDir(t)
	return db, do
}

func auditGatewayDir(t *testing.T) (*store.Store, func(secret, method, path, body string) *httptest.ResponseRecorder, string) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","choices":[{"message":{"content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2},"results":[{"flagged":false}],"data":[]}`)
	}))
	t.Cleanup(upstream.Close)
	db, handler, dir := auditHandler(t)
	enabled := true
	base := upstream.URL + "/v1"
	cred := "provider-secret"
	for _, slug := range []string{"openai", "mistral", "elevenlabs"} {
		if _, err := db.UpdateProvider(slug, store.ProviderUpdate{BaseURL: &base, APIKey: &cred, Enabled: &enabled}); err != nil {
			t.Fatal(err)
		}
	}
	searchBase := upstream.URL
	if _, err := db.UpdateProvider("tavily-search", store.ProviderUpdate{BaseURL: &searchBase, APIKey: &cred, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	for slug, model := range map[string]string{"openai": "gpt-6-luna"} {
		if _, err := db.SetModelActive(slug, model, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SetModelActive("openai", "gpt-image-1", true); err != nil {
		t.Fatal(err)
	}
	do := func(secret, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "127.0.0.1"
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	return db, do, dir
}

func TestAuditGatewayAllowListAndRPMOnNewRoutes(t *testing.T) {
	db, do := auditGateway(t)
	// Key limited to anthropic models/providers only, with every scope.
	limited, err := db.CreateRouterKeyWithPolicy("limited", store.KeyPolicy{
		AllowedModels: []string{"anthropic/*"}, AllowedProviders: []string{"anthropic"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	blocked := []struct{ path, body string }{
		{"/v1/moderations", `{"model":"openai/omni-moderation-latest","input":"hi"}`},
		{"/v1/search", `{"query":"hi","provider":"tavily-search"}`},
		{"/v1/providers/openai/chat/completions", `{"model":"gpt-6-luna","messages":[]}`},
		{"/v1/ocr", `{"model":"mistral/mistral-ocr-latest","image_url":"https://example.com/a.png"}`},
		{"/v1/music/generations", `{"model":"elevenlabs/music_v1","prompt":"hi"}`},
		{"/v1/images/edits", `{"model":"openai/gpt-image-1","prompt":"hi","image":"https://example.com/a.png"}`},
		{"/v1/systemone", `{"model":"openai/gpt-6-luna","state":"x","questions":{}}`},
	}
	for _, tc := range blocked {
		if rec := do(limited.Secret, http.MethodPost, tc.path, tc.body); rec.Code != http.StatusForbidden {
			t.Errorf("allow-listed key POST %s = %d %s, want 403", tc.path, rec.Code, rec.Body.String())
		}
	}
	// RPM=1: first messages call passes the gate (upstream may answer),
	// second must be 429. Same for embeddings (success must be logged so
	// the trailing-minute count actually moves).
	one := 1
	rpmKey, err := db.CreateRouterKeyWithPolicy("rpm", store.KeyPolicy{RPMLimit: &one}, "")
	if err != nil {
		t.Fatal(err)
	}
	msg := `{"model":"openai/gpt-6-luna","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`
	if rec := do(rpmKey.Secret, http.MethodPost, "/v1/messages", msg); rec.Code == http.StatusTooManyRequests {
		t.Fatalf("first /v1/messages already 429: %s", rec.Body.String())
	}
	if rec := do(rpmKey.Secret, http.MethodPost, "/v1/messages", msg); rec.Code != http.StatusTooManyRequests {
		t.Errorf("second /v1/messages = %d %s, want 429 (RPM)", rec.Code, rec.Body.String())
	}
	embKey, err := db.CreateRouterKeyWithPolicy("rpm-emb", store.KeyPolicy{RPMLimit: &one}, "")
	if err != nil {
		t.Fatal(err)
	}
	emb := `{"model":"openai/gpt-6-luna","input":"hi"}`
	_ = do(embKey.Secret, http.MethodPost, "/v1/embeddings", emb)
	if rec := do(embKey.Secret, http.MethodPost, "/v1/embeddings", emb); rec.Code != http.StatusTooManyRequests {
		t.Errorf("second /v1/embeddings = %d %s, want 429 (RPM)", rec.Code, rec.Body.String())
	}
}

func TestAuditBatchAndMCPChatNeedChatScope(t *testing.T) {
	db, do := auditGateway(t)
	// batches-only key: uploading is files scope, creating a batch runs
	// chat completions, so it must also hold the chat scope.
	batchKey, err := db.CreateRouterKeyWithPolicy("batch-only", store.KeyPolicy{Scopes: []string{"batches", "files"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Insert the file directly as owned by nobody (legacy) and
	// try to run a batch with the batches-only key.
	dir := t.TempDir()
	path := filepath.Join(dir, "in.jsonl")
	if err := writeAuditFile(path, "{\"custom_id\":\"1\",\"body\":{\"model\":\"openai/gpt-6-luna\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}}\n"); err != nil {
		t.Fatal(err)
	}
	item, err := db.InsertFile("in.jsonl", "batch", path, 10)
	if err != nil {
		t.Fatal(err)
	}
	rec := do(batchKey.Secret, http.MethodPost, "/v1/batches", `{"input_file_id":"`+item.ID+`","endpoint":"/v1/chat/completions"}`)
	if rec.Code != http.StatusForbidden {
		t.Errorf("batches-only key create batch = %d %s, want 403 (no chat scope)", rec.Code, rec.Body.String())
	}
	// mcp-only key cannot complete_chat / a2a chat.
	mcpKey, err := db.CreateRouterKeyWithPolicy("mcp-only", store.KeyPolicy{Scopes: []string{"mcp"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	rec = do(mcpKey.Secret, http.MethodPost, "/mcp",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"complete_chat","arguments":{"model":"openai/gpt-6-luna","prompt":"hi"}}}`)
	if strings.Contains(rec.Body.String(), `"hi"`) && !strings.Contains(rec.Body.String(), "scope") {
		t.Errorf("mcp-only complete_chat ran chat: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "scope") {
		t.Errorf("mcp-only complete_chat should name the missing scope: %s", rec.Body.String())
	}
}

func writeAuditFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}

func TestAuditFilesAndResponsesOwnership(t *testing.T) {
	db, do, dir := auditGatewayDir(t)
	alice, err := db.CreateRouterKeyWithPolicy("alice", store.KeyPolicy{Scopes: []string{"files", "chat"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := db.CreateRouterKeyWithPolicy("bob", store.KeyPolicy{Scopes: []string{"files", "chat"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Alice creates a stored response; Bob must not read/delete it.
	rec := do(alice.Secret, http.MethodPost, "/v1/responses", `{"model":"openai/gpt-6-luna","input":"secret prompt"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create response = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("created %+v %v", created, err)
	}
	if rec := do(bob.Secret, http.MethodGet, "/v1/responses/"+created.ID, ""); rec.Code != http.StatusNotFound {
		t.Errorf("bob GET alice response = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := do(bob.Secret, http.MethodDelete, "/v1/responses/"+created.ID, ""); rec.Code != http.StatusNotFound {
		t.Errorf("bob DELETE alice response = %d, want 404", rec.Code)
	}
	if rec := do(alice.Secret, http.MethodGet, "/v1/responses/"+created.ID, ""); rec.Code != http.StatusOK {
		t.Errorf("alice GET own response = %d", rec.Code)
	}
	// Alice's uploaded file: Bob must not list, read, or delete it.
	// Stored files live under <dataDir>/batch-files; paths outside it
	// are refused (tampered-database containment).
	if err := os.MkdirAll(filepath.Join(dir, "batch-files"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "batch-files", "alice.jsonl")
	if err := os.WriteFile(path, []byte("alice secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := db.InsertFile("alice.jsonl", "batch", path, 13, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(bob.Secret, http.MethodGet, "/v1/files", ""); strings.Contains(rec.Body.String(), file.ID) {
		t.Errorf("bob list files leaked alice file: %s", rec.Body.String())
	}
	if rec := do(bob.Secret, http.MethodGet, "/v1/files/"+file.ID+"/content", ""); rec.Code != http.StatusNotFound {
		t.Errorf("bob GET alice file content = %d, want 404", rec.Code)
	}
	if rec := do(bob.Secret, http.MethodDelete, "/v1/files/"+file.ID, ""); rec.Code != http.StatusNotFound {
		t.Errorf("bob DELETE alice file = %d, want 404", rec.Code)
	}
	if rec := do(alice.Secret, http.MethodGet, "/v1/files/"+file.ID+"/content", ""); rec.Code != http.StatusOK {
		t.Errorf("alice GET own file = %d", rec.Code)
	}
}

func TestAuditPipelineProviderAllowList(t *testing.T) {
	db, handler, _ := auditHandler(t)
	_ = handler
	// Direct unit check of the plan filter: a pipeline hop to a provider
	// outside the allow-list must reject, not silently run.
	created, err := db.CreateRouterKeyWithPolicy("pipe", store.KeyPolicy{
		AllowedModels: []string{"fallback/*"}, AllowedProviders: []string{"openai"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	server := New(db, "", "127.0.0.1:8787", t.TempDir())
	plan := store.Plan{
		Asked:    "fallback/pipe",
		Strategy: "pipeline",
		Routes:   []store.Route{{Model: store.Model{ID: "openai/gpt-6-luna", ProviderSlug: "openai"}}},
		Pipeline: []store.PipelineHop{
			{Model: true, Route: store.Route{Model: store.Model{ID: "openai/gpt-6-luna", ProviderSlug: "openai"}}},
			{Model: true, Route: store.Route{Model: store.Model{ID: "anthropic/claude", ProviderSlug: "anthropic"}}},
		},
	}
	if status, _, _ := server.filterPlanForKey(created.ID, "fallback/pipe", &plan); status != http.StatusForbidden {
		t.Errorf("pipeline with disallowed provider hop status = %d, want 403", status)
	}
}
