package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func newCacheTestServer(t *testing.T) (*Server, http.Handler) {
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
	t.Cleanup(func() { _ = db.Close() })
	server := New(db, "", "127.0.0.1:8787", dir)
	// cacheRoutes is registered by the lead in server.go Handler;
	// mount it directly here so this slice tests its own surface.
	mux := http.NewServeMux()
	server.cacheRoutes(mux)
	return server, mux
}

func enableSemantic(t *testing.T, s *Server) {
	t.Helper()
	if err := s.Store.ConfigurePanelAuth(true, "correct horse battery", ""); err != nil {
		t.Fatal(err)
	}
	settings, err := s.Store.CacheSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.SemanticCache.Enabled = true
	if _, err := s.Store.SaveCacheSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func chatRequest(headers map[string]string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	return req
}

const semanticBodyA = `{"model":"m","temperature":0,"messages":[{"role":"system","content":"be terse"},{"role":"user","content":"please explain how photosynthesis works in green plants step by step"}]}`
const semanticBodyB = `{"model":"m","temperature":0,"messages":[{"role":"system","content":"be terse"},{"role":"user","content":"please explain how photosynthesis works in green plants step by step please"}]}`

func TestSemanticCacheLookupRememberAndBypass(t *testing.T) {
	server, _ := newCacheTestServer(t)
	req := chatRequest(map[string]string{"Authorization": "Bearer <redacted>"})
	payload := []byte(`{"choices":[{"message":{"content":"plants eat light"}}]}`)

	// Off by default: nothing remembered, nothing served.
	server.rememberCache(req, "m", []byte(semanticBodyA), payload, 200, false)
	if hit, kind := server.cacheLookupEx(req, "m", []byte(semanticBodyB)); hit != nil || kind != "" {
		t.Fatalf("semantic hit while off: %s %q", hit, kind)
	}

	enableSemantic(t, server)
	server.rememberCache(req, "m", []byte(semanticBodyA), payload, 200, false)
	hit, kind := server.cacheLookupEx(req, "m", []byte(semanticBodyB))
	if string(hit) != string(payload) || kind != CacheKindSemantic {
		t.Fatalf("semantic lookup = %s kind=%q", hit, kind)
	}
	// Exact wrapper still works and labels nothing.
	if got := server.cacheLookup(req, "m", []byte(semanticBodyB)); string(got) != string(payload) {
		t.Fatalf("cacheLookup wrapper = %s", got)
	}
	// Different model or system prompt: no hit.
	if hit, _ := server.cacheLookupEx(req, "other-model", []byte(semanticBodyB)); hit != nil {
		t.Fatal("semantic hit across models")
	}
	otherSystem := strings.Replace(semanticBodyB, "be terse", "be verbose and poetic", 1)
	if hit, _ := server.cacheLookupEx(req, "m", []byte(otherSystem)); hit != nil {
		t.Fatal("semantic hit across system prompts")
	}
	// Different caller credential: no hit.
	otherCaller := chatRequest(map[string]string{"Authorization": "Bearer other-caller-key"})
	if hit, _ := server.cacheLookupEx(otherCaller, "m", []byte(semanticBodyB)); hit != nil {
		t.Fatal("semantic hit across callers")
	}
	// Bypass headers.
	off := chatRequest(map[string]string{
		"Authorization": "Bearer <redacted>", "X-WowRouter-Semantic-Cache": "off",
	})
	if hit, _ := server.cacheLookupEx(off, "m", []byte(semanticBodyB)); hit != nil {
		t.Fatal("X-WowRouter-Semantic-Cache: off did not bypass")
	}
	noCache := chatRequest(map[string]string{
		"Authorization": "Bearer <redacted>", "X-WowRouter-No-Cache": "1",
	})
	if hit, _ := server.cacheLookupEx(noCache, "m", []byte(semanticBodyB)); hit != nil {
		t.Fatal("X-WowRouter-No-Cache did not bypass")
	}
	// Ineligible requests are neither stored nor served.
	hot := strings.Replace(semanticBodyA, `"temperature":0`, `"temperature":0.9`, 1)
	server.rememberCache(req, "hot-model", []byte(hot), payload, 200, false)
	hotB := strings.Replace(semanticBodyB, `"temperature":0`, `"temperature":0.9`, 1)
	if hit, _ := server.cacheLookupEx(req, "hot-model", []byte(hotB)); hit != nil {
		t.Fatal("high-temperature request used semantic cache")
	}
	// Different generation parameters: no hit.
	limited := strings.Replace(semanticBodyB, `"temperature":0`, `"temperature":0,"max_tokens":5`, 1)
	if hit, _ := server.cacheLookupEx(req, "m", []byte(limited)); hit != nil {
		t.Fatal("semantic hit across different max_tokens")
	}
	// Removing the panel password turns the semantic cache off even
	// though the setting still says enabled.
	if err := server.Store.ConfigurePanelAuth(false, "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if hit, _ := server.cacheLookupEx(req, "m", []byte(semanticBodyB)); hit != nil {
		t.Fatal("semantic hit after panel password removal")
	}
}

func TestPromptCacheAnnotateAndDecoratePreservesCacheControl(t *testing.T) {
	server, _ := newCacheTestServer(t)
	body := []byte(`{"model":"m","system":[{"type":"text","text":"long shared instructions for the assistant","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hello there friend"}]}`)
	if got := server.promptCacheAnnotate("anthropic", "m", body); got != "miss" {
		t.Fatalf("first annotate = %q, want miss", got)
	}
	if got := server.promptCacheAnnotate("anthropic", "m", body); got != "hit" {
		t.Fatalf("second annotate = %q, want hit", got)
	}
	if got := server.promptCacheAnnotate("anthropic", "m",
		[]byte(`{"messages":[{"role":"user","content":"no cache control here"}]}`)); got != "" {
		t.Fatalf("annotate without cache_control = %q", got)
	}

	// The decorate path must not strip cache_control, even with
	// compression rewriting message text.
	features, err := server.Store.Features()
	if err != nil {
		t.Fatal(err)
	}
	features.Compression = "light"
	features.Memory = true
	if _, err := server.Store.SaveFeatures(features); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Store.AddMemory("the user likes tea"); err != nil {
		t.Fatal(err)
	}
	chatBody := []byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"hello   there   friend","cache_control":{"type":"ephemeral"}}]}]}`)
	// Passthrough is byte-identical: compression must not rewrite the
	// cached prefix and memory must not be injected into it.
	if decorated := server.decorateChat(chatRequest(nil), chatBody); string(decorated) != string(chatBody) {
		t.Fatalf("decorateChat rewrote cache_control body: %s", decorated)
	}
	if decorated := server.decorateAnthropic(chatRequest(nil), body); string(decorated) != string(body) {
		t.Fatalf("decorateAnthropic rewrote cache_control body: %s", decorated)
	}
}

func TestIdempotencyLookupStoreConflictAndInFlight(t *testing.T) {
	server, _ := newCacheTestServer(t)
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hello there friend"}]}`)
	otherBody := []byte(`{"model":"m","messages":[{"role":"user","content":"a different request entirely"}]}`)
	req := chatRequest(map[string]string{"Idempotency-Key": "req-123"})
	payload := []byte(`{"choices":[{"message":{"content":"hi"}}]}`)

	if result, handled := server.idempotencyLookup(req, "key1", body); !handled || result.Replay || result.Conflict {
		t.Fatalf("first lookup = %+v handled=%v", result, handled)
	}
	// In-flight dedupe: second acquire for the same key fails until release.
	release, ok := server.idempotencyAcquire(req, "key1")
	if !ok {
		t.Fatal("first acquire failed")
	}
	if _, ok := server.idempotencyAcquire(req, "key1"); ok {
		t.Fatal("concurrent duplicate acquired the same key")
	}
	release()
	if release2, ok := server.idempotencyAcquire(req, "key1"); !ok {
		t.Fatal("acquire after release failed")
	} else {
		release2()
	}

	server.idempotencyStore(req, "key1", body, payload, 200)
	result, handled := server.idempotencyLookup(req, "key1", body)
	if !handled || !result.Replay || result.Status != 200 || string(result.Payload) != string(payload) {
		t.Fatalf("replay = %+v handled=%v", result, handled)
	}
	// Same key, different body: conflict.
	result, handled = server.idempotencyLookup(req, "key1", otherBody)
	if !handled || !result.Conflict || result.Replay {
		t.Fatalf("conflict = %+v handled=%v", result, handled)
	}
	// Same key under another caller: independent.
	if result, _ := server.idempotencyLookup(req, "key2", otherBody); result.Replay || result.Conflict {
		t.Fatalf("cross-caller idempotency leak: %+v", result)
	}
	// No header: not handled. Streaming: not handled. Bad key: invalid.
	if _, handled := server.idempotencyLookup(chatRequest(nil), "key1", body); handled {
		t.Fatal("lookup without header handled")
	}
	streamBody := []byte(`{"model":"m","stream":true,"messages":[{"role":"user","content":"hello there friend"}]}`)
	if _, handled := server.idempotencyLookup(req, "key1", streamBody); handled {
		t.Fatal("streaming lookup handled")
	}
	bad := chatRequest(map[string]string{"Idempotency-Key": strings.Repeat("x", 300)})
	if result, handled := server.idempotencyLookup(bad, "key1", body); !handled || !result.Invalid {
		t.Fatalf("oversized key = %+v handled=%v", result, handled)
	}
	// Error responses are not stored.
	errReq := chatRequest(map[string]string{"Idempotency-Key": "req-err"})
	server.idempotencyStore(errReq, "key1", body, []byte(`{"error":"boom"}`), 500)
	if result, _ := server.idempotencyLookup(errReq, "key1", body); result.Replay {
		t.Fatal("error response was stored for replay")
	}
	// Same key and body on another endpoint: independent, no replay
	// in the wrong wire format.
	messagesReq := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	messagesReq.Header.Set("Idempotency-Key", "req-123")
	if result, _ := server.idempotencyLookup(messagesReq, "key1", body); result.Replay || result.Conflict {
		t.Fatalf("cross-endpoint idempotency leak: %+v", result)
	}
	// With idempotency disabled, in-flight dedupe is off too.
	settings, err := server.Store.CacheSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Idempotency.Enabled = false
	if _, err := server.Store.SaveCacheSettings(settings); err != nil {
		t.Fatal(err)
	}
	releaseA, okA := server.idempotencyAcquire(req, "key1")
	releaseB, okB := server.idempotencyAcquire(req, "key1")
	if !okA || !okB {
		t.Fatal("acquire deduped while idempotency disabled")
	}
	releaseA()
	releaseB()
	if _, handled := server.idempotencyLookup(req, "key1", body); handled {
		t.Fatal("lookup handled while idempotency disabled")
	}
}

func TestCacheAPISettingsStatsAndClear(t *testing.T) {
	server, handler := newCacheTestServer(t)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var req *http.Request
		if body != "" {
			req = jsonRequest(method, path, body)
		} else {
			req = httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1"
			req.RemoteAddr = "127.0.0.1:1234"
		}
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodGet, "/api/cache/settings", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) ||
		!strings.Contains(rec.Body.String(), `"threshold":0.92`) ||
		!strings.Contains(rec.Body.String(), "warnings") {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body.String())
	}
	// Enabling semantic cache without a panel password is refused.
	rec = do(http.MethodPut, "/api/cache/settings", `{"semanticCache":{"enabled":true}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "panel password") {
		t.Fatalf("enable without password = %d %s", rec.Code, rec.Body.String())
	}
	// Invalid threshold is refused; unknown fields are refused.
	rec = do(http.MethodPut, "/api/cache/settings", `{"semanticCache":{"threshold":0.2}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad threshold = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPut, "/api/cache/settings", `{"nope":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}

	enableSemantic(t, server)
	// Partial PUT merges over current settings and keeps semantic on.
	rec = do(http.MethodPut, "/api/cache/settings", `{"idempotency":{"ttlSec":3600}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ttlSec":3600`) {
		t.Fatalf("partial put = %d %s", rec.Code, rec.Body.String())
	}
	settings, err := server.Store.CacheSettings()
	if err != nil || !settings.SemanticCache.Enabled || !settings.PromptCache.Enabled ||
		settings.Idempotency.TTLSec != 3600 {
		t.Fatalf("merged settings = %+v err=%v", settings, err)
	}

	// Seed one semantic entry + one prompt prefix + one idempotency
	// record through the helpers, then read stats.
	req := chatRequest(map[string]string{"Authorization": "Bearer <redacted>"})
	server.rememberCache(req, "m", []byte(semanticBodyA), []byte(`{"ok":true}`), 200, false)
	_, _ = server.cacheLookupEx(req, "m", []byte(semanticBodyB))
	_ = server.promptCacheAnnotate("anthropic", "m",
		[]byte(`{"system":[{"type":"text","text":"shared instructions","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi there"}]}`))
	idemReq := chatRequest(map[string]string{"Idempotency-Key": "stats-key"})
	server.idempotencyStore(idemReq, "key1", []byte(semanticBodyA), []byte(`{"ok":true}`), 200)

	rec = do(http.MethodGet, "/api/cache/semantic/stats", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":1`) ||
		!strings.Contains(rec.Body.String(), `"hits":1`) ||
		!strings.Contains(rec.Body.String(), `"promptCache"`) {
		t.Fatalf("semantic stats = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/cache/idempotency/stats", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":1`) ||
		!strings.Contains(rec.Body.String(), `"ttlSec":3600`) {
		t.Fatalf("idempotency stats = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodDelete, "/api/cache/semantic", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cleared":1`) {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/cache/semantic/stats", "")
	if !strings.Contains(rec.Body.String(), `"entries":0`) {
		t.Fatalf("stats after clear = %s", rec.Body.String())
	}
}
