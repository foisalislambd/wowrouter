package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"airoute/server/internal/assist"
	"airoute/server/internal/cachex"
	"airoute/server/internal/oauthflow"
	"airoute/server/internal/quota"
	"airoute/server/internal/store"
)

// Caching layers, in lookup order:
//  1. exact response cache (features.Cache, pre-existing),
//  2. semantic cache (cache_settings.semanticCache, off by default):
//     lexical TF-IDF similarity over the prompt, scoped by model +
//     system-prompt hash + caller, only for eligible requests
//     (non-streaming, temperature <= 0.2 or absent, no tools, no
//     cache_control, text only). Header X-WowRouter-Semantic-Cache: off
//     bypasses it; X-WowRouter-No-Cache bypasses both layers.
//  3. prompt/cache_control annotation: promptCacheAnnotate records the
//     stable prefix hash and returns "hit"/"miss" for the
//     X-WowRouter-Prompt-Cache response header. It never modifies the
//     upstream body; decorateChat/decorateAnthropic preserve
//     cache_control blocks (covered by tests).
//  4. idempotency keys: idempotencyLookup/idempotencyStore replay a
//     stored response for the same Idempotency-Key + same body and
//     report a conflict for the same key + different body.
//
// Wiring the lead must do in server.go (this file cannot):
//   - register s.cacheRoutes(mux) next to s.safetyRoutes(mux);
//   - in proxyChat, use cacheLookupEx and set
//     X-WowRouter-Cache: hit|semantic from the returned kind;
//   - in proxyChat, before dispatch, on the raw client body:
//     idempotencyLookup (replay / 409 conflict / 400 invalid), then
//     idempotencyAcquire for in-flight dedupe (409 + Retry-After when
//     ok=false, defer release), then idempotencyLookup again in case
//     the in-flight twin just stored its response, and
//     idempotencyStore after a successful non-streaming response;
//   - set X-WowRouter-Prompt-Cache from promptCacheAnnotate(provider,
//     model, upstreamBody) before WriteHeader on chat responses. It
//     records the sighting at annotate time, so call it once per
//     dispatched request, not per retry route.
//   - keep the cache_control passthrough guard in decorateChat /
//     decorateAnthropic when wiring compression plans: rewriting a
//     cached prefix (or prepending memory into Anthropic system
//     blocks) would strip or invalidate cache_control.

// decorateChat is decorateChatFor with no combo (global plan/mode only).
func (s *Server) decorateChat(r *http.Request, body []byte) []byte {
	return s.decorateChatFor(r, body, "")
}

// decorateChatFor applies the compression plan for combo (plan.Asked:
// a fallback/<id> combo name, an auto profile, or a plain model id).
// compressionPlanFor already falls back to the saved default plan and
// then to the global Features.Compression mode as a single-step plan,
// so the global mode is never applied a second time here.
func (s *Server) decorateChatFor(r *http.Request, body []byte, combo string) []byte {
	if s.Store == nil || cachex.HasCacheControl(body) {
		// Prompt-cache passthrough: never rewrite a body that carries
		// cache_control. Compression would change the cached prefix
		// and memory injection can destroy system blocks. The body is
		// returned byte-identical.
		return body
	}
	features, err := s.Store.Features()
	if err != nil {
		return body
	}
	if plan, ok := s.compressionPlanFor(combo); ok {
		body, _ = assist.ApplyPlanCheckedWith(r.Context(), body, plan, s.Store)
	}
	if features.Memory && !headerOn(r, "X-WowRouter-No-Memory") {
		note, err := s.Store.MemoryText()
		if err == nil && note != "" {
			body = assist.PrependSystem(body, "Remembered notes:\n"+note)
		}
	}
	return body
}

// decorateAnthropic is decorateAnthropicFor with no combo.
func (s *Server) decorateAnthropic(r *http.Request, body []byte) []byte {
	return s.decorateAnthropicFor(r, body, "")
}

// decorateAnthropicFor is decorateChatFor for Anthropic-shaped bodies;
// see it for the plan resolution and cache_control passthrough rules.
func (s *Server) decorateAnthropicFor(r *http.Request, body []byte, combo string) []byte {
	if s.Store == nil || cachex.HasCacheControl(body) {
		return body // cache_control passthrough, byte-identical, see decorateChatFor
	}
	features, err := s.Store.Features()
	if err != nil {
		return body
	}
	if plan, ok := s.compressionPlanFor(combo); ok {
		body, _ = assist.ApplyPlanCheckedWith(r.Context(), body, plan, s.Store)
	}
	if features.Memory && !headerOn(r, "X-WowRouter-No-Memory") {
		note, err := s.Store.MemoryText()
		if err == nil && note != "" {
			body = assist.PrependAnthropicSystem(body, "Remembered notes:\n"+note)
		}
	}
	return body
}

func claudeOAuth(secret string) bool {
	token := oauthflow.Decode(secret)
	if token.RefreshToken != "" {
		return true
	}
	return strings.Contains(token.AccessToken, "sk-ant-oat")
}

// Cache kinds returned by cacheLookupEx, for the X-WowRouter-Cache
// response header.
const (
	CacheKindExact    = "hit"
	CacheKindSemantic = "semantic"
)

func (s *Server) cacheLookup(r *http.Request, asked string, body []byte) []byte {
	payload, _ := s.cacheLookupEx(r, asked, body)
	return payload
}

func (s *Server) cacheLookupForKey(r *http.Request, keyID, asked string, body []byte) ([]byte, string) {
	return s.cacheLookupScoped(r, keyID, asked, body)
}

func (s *Server) rememberCacheForKey(r *http.Request, keyID, asked string, requestBody, payload []byte, status int, stream bool) {
	s.rememberCacheScoped(r, keyID, asked, requestBody, payload, status, stream)
}

// cacheLookupEx is cacheLookup plus the hit kind: CacheKindExact,
// CacheKindSemantic, or "" on a miss. The lead wires the kind into the
// X-WowRouter-Cache header in server.go; existing callers keep using
// cacheLookup and simply do not label semantic hits yet.
func (s *Server) cacheLookupEx(r *http.Request, asked string, body []byte) ([]byte, string) {
	return s.cacheLookupScoped(r, "", asked, body)
}

// cacheLookupScoped isolates both cache layers per caller. The exact
// cache previously keyed only on model+body, so one router key could be
// served another key's cached response (and internal MCP/batch calls,
// which carry no Authorization header, all shared one bucket).
func (s *Server) cacheLookupScoped(r *http.Request, keyID, asked string, body []byte) ([]byte, string) {
	if s.Store == nil || assist.StreamAsked(body) || headerOn(r, "X-WowRouter-No-Cache") {
		return nil, ""
	}
	if features, err := s.Store.Features(); err == nil && features.Cache {
		if payload, ok, err := s.Store.Cached(cacheKeyFor(r, keyID, asked, body), time.Now()); err == nil && ok {
			return payload, CacheKindExact
		}
	}
	if payload := s.semanticLookup(r, keyID, asked, body); payload != nil {
		return payload, CacheKindSemantic
	}
	return nil, ""
}

// callerHashFor isolates cache entries per caller: the router key id
// when known (internal MCP/batch calls have no Authorization header),
// else the Authorization credential, else the panel bucket.
func callerHashFor(r *http.Request, keyID string) string {
	if strings.TrimSpace(keyID) != "" {
		sum := sha256.Sum256([]byte("key:" + keyID))
		return hex.EncodeToString(sum[:])
	}
	return semanticCallerHash(r)
}

// semanticCallerHash isolates semantic entries (and idempotency
// records) per caller credential. Requests without an Authorization
// header (panel playground) share one bucket.
func semanticCallerHash(r *http.Request) string {
	auth := ""
	if r != nil {
		auth = strings.TrimSpace(r.Header.Get("Authorization"))
	}
	if auth == "" {
		return "panel"
	}
	sum := sha256.Sum256([]byte(auth))
	return hex.EncodeToString(sum[:])
}

// semanticScope isolates entries by asked model, system prompt,
// generation parameters, and caller credential.
func semanticScope(r *http.Request, keyID, asked string, prompt cachex.Prompt) string {
	return cachex.ScopeKey(asked, prompt.SystemHash+"|"+prompt.ParamsHash,
		callerHashFor(r, keyID))
}

func semanticBypassed(r *http.Request) bool {
	if r == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-WowRouter-Semantic-Cache"))) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}

// semanticPrompt extracts and gates a body for the semantic cache.
// It returns the settings and prompt only when the request is
// eligible and the feature is on.
func (s *Server) semanticPrompt(r *http.Request, body []byte) (cachex.Settings, cachex.Prompt, bool) {
	if s.Store == nil || semanticBypassed(r) || headerOn(r, "X-WowRouter-No-Cache") {
		return cachex.Settings{}, cachex.Prompt{}, false
	}
	settings, err := s.Store.CacheSettings()
	if err != nil || !settings.SemanticCache.Enabled {
		return cachex.Settings{}, cachex.Prompt{}, false
	}
	// Enabling required a panel password; if it was removed since,
	// the semantic cache stays off until the panel is locked again.
	if locked, err := s.Store.PanelLocked(); err != nil || !locked {
		return cachex.Settings{}, cachex.Prompt{}, false
	}
	prompt, ok := cachex.ExtractPrompt(body)
	if !ok {
		return cachex.Settings{}, cachex.Prompt{}, false
	}
	if eligible, _ := prompt.Eligible(false); !eligible {
		return cachex.Settings{}, cachex.Prompt{}, false
	}
	return settings, prompt, true
}

func (s *Server) semanticLookup(r *http.Request, keyID, asked string, body []byte) []byte {
	settings, prompt, ok := s.semanticPrompt(r, body)
	if !ok {
		return nil
	}
	scope := semanticScope(r, keyID, asked, prompt)
	now := time.Now()
	entries, err := s.Store.SemanticEntries(scope, now, settings.SemanticCache.MaxEntries)
	if err != nil {
		return nil
	}
	entry, _, hit := cachex.Match(entries, scope, prompt.Text, settings.SemanticCache.Threshold, now)
	if !hit {
		s.Store.NoteSemanticMiss()
		return nil
	}
	s.Store.NoteSemanticHit(entry.ID)
	return []byte(entry.Response)
}

func (s *Server) rememberCache(r *http.Request, asked string, requestBody, payload []byte, status int, stream bool) {
	s.rememberCacheScoped(r, "", asked, requestBody, payload, status, stream)
}

func (s *Server) rememberCacheScoped(r *http.Request, keyID, asked string, requestBody, payload []byte, status int, stream bool) {
	if s.Store == nil || stream || status >= 400 || headerOn(r, "X-WowRouter-No-Cache") || len(payload) == 0 {
		return
	}
	if features, err := s.Store.Features(); err == nil && features.Cache {
		ttl := features.CacheTTL
		if ttl <= 0 {
			ttl = 300
		}
		_ = s.Store.PutCache(cacheKeyFor(r, keyID, asked, requestBody), string(payload), time.Now().Add(time.Duration(ttl)*time.Second))
	}
	s.rememberSemantic(r, keyID, asked, requestBody, payload, status)
}

func (s *Server) rememberSemantic(r *http.Request, keyID, asked string, requestBody, payload []byte, status int) {
	if status < 200 || status >= 300 {
		return // only successful responses are replayed semantically
	}
	settings, prompt, ok := s.semanticPrompt(r, requestBody)
	if !ok {
		return
	}
	scope := semanticScope(r, keyID, asked, prompt)
	now := time.Now()
	_ = s.Store.PutSemanticEntry(cachex.Entry{
		ID:         cachex.EntryID(scope, prompt.Text),
		Scope:      scope,
		Model:      asked,
		SystemHash: prompt.SystemHash,
		PromptText: prompt.Text,
		Response:   string(payload),
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Duration(settings.SemanticCache.TTLSec) * time.Second),
	}, settings.SemanticCache.MaxEntries, now)
}

// promptCacheAnnotate records the cache_control prefix of a request
// for provider/model and returns "hit" when that exact prefix was
// seen before, "miss" on first sight, or "" when the request has no
// cache_control blocks or annotation is disabled. The lead sets it as
// the X-WowRouter-Prompt-Cache response header before WriteHeader.
// Annotation only: the upstream body is never changed here, and
// cache_control is never stripped by the decorate path.
func (s *Server) promptCacheAnnotate(provider, model string, body []byte) string {
	if s.Store == nil {
		return ""
	}
	settings, err := s.Store.CacheSettings()
	if err != nil || !settings.PromptCache.Enabled {
		return ""
	}
	hash, tokens, freshFor, ok := cachex.PrefixHash(body)
	if !ok {
		return ""
	}
	hit, _, err := s.Store.PromptPrefixSeen(hash, provider, model, tokens, freshFor, time.Now())
	if err != nil {
		return ""
	}
	if hit {
		return "hit"
	}
	return "miss"
}

// idempotencyResult is the outcome of idempotencyLookup.
type idempotencyResult struct {
	// Replay is true when Payload/Status hold the stored response for
	// the same key and same request body.
	Replay  bool
	Payload []byte
	Status  int
	// Conflict is true when the key was already used with a different
	// request body. The lead should answer 409 with a clear error
	// (code "idempotency_conflict").
	Conflict bool
	// Invalid is true when the Idempotency-Key header is malformed
	// (over 255 chars or non-printable). The lead should answer 400.
	Invalid bool
}

func idempotencyKey(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		return "", false
	}
	if len(key) > 255 {
		return key, true
	}
	for _, c := range key {
		if c < 0x21 || c > 0x7e {
			return key, true
		}
	}
	return key, false
}

func idempotencyCallerHash(r *http.Request, keyID string) string {
	if strings.TrimSpace(keyID) != "" {
		sum := sha256.Sum256([]byte("key:" + keyID))
		return hex.EncodeToString(sum[:])
	}
	return semanticCallerHash(r)
}

// idempotencyScopeKey scopes a client key by caller and endpoint, so
// the same key on /v1/chat/completions and /v1/messages can never
// replay a response in the wrong wire format.
func idempotencyScopeKey(r *http.Request, keyID, key string) string {
	path := ""
	if r != nil && r.URL != nil {
		path = r.URL.Path
	}
	return cachex.IdempotencyScopeKey(idempotencyCallerHash(r, keyID), path+"\n"+key)
}

// idempotencyLookup checks the Idempotency-Key header against stored
// records. handled is false when there is no key, idempotency is
// disabled in settings, or the request is streaming (streamed
// responses are not captured, so they cannot be replayed honestly).
// Hash the raw client body, before decorateChat, so a byte-identical
// retry matches even if memory/compression settings changed since.
func (s *Server) idempotencyLookup(r *http.Request, keyID string, body []byte) (idempotencyResult, bool) {
	if s.Store == nil || assist.StreamAsked(body) {
		return idempotencyResult{}, false
	}
	key, invalid := idempotencyKey(r)
	if key == "" {
		return idempotencyResult{}, false
	}
	settings, err := s.Store.CacheSettings()
	if err != nil || !settings.Idempotency.Enabled {
		return idempotencyResult{}, false
	}
	if invalid {
		return idempotencyResult{Invalid: true}, true
	}
	scopeKey := idempotencyScopeKey(r, keyID, key)
	record, found, err := s.Store.IdempotencyGet(scopeKey, time.Now())
	if err != nil || !found {
		return idempotencyResult{}, true
	}
	if record.RequestHash != cachex.RequestHash(body) {
		s.Store.NoteIdempotencyConflict()
		return idempotencyResult{Conflict: true}, true
	}
	s.Store.NoteIdempotencyReplay()
	return idempotencyResult{
		Replay:  true,
		Payload: []byte(record.Response),
		Status:  record.Status,
	}, true
}

// idempotencyStore records a successful non-streaming response under
// the request's Idempotency-Key. Error responses are not stored, so a
// client can retry after a failure with the same key. The first write
// wins if a duplicate raced past the lookup.
func (s *Server) idempotencyStore(r *http.Request, keyID string, body, payload []byte, status int) {
	if s.Store == nil || status < 200 || status >= 300 || len(payload) == 0 || assist.StreamAsked(body) {
		return
	}
	key, invalid := idempotencyKey(r)
	if key == "" || invalid {
		return
	}
	settings, err := s.Store.CacheSettings()
	if err != nil || !settings.Idempotency.Enabled {
		return
	}
	scopeKey := idempotencyScopeKey(r, keyID, key)
	now := time.Now()
	_, _, _ = s.Store.IdempotencyPut(scopeKey, cachex.RequestHash(body), status,
		string(payload), now, now.Add(time.Duration(settings.Idempotency.TTLSec)*time.Second))
}

// In-flight dedupe: while one request with an Idempotency-Key is
// being served, a concurrent duplicate with the same key should not
// also call upstream. idempotencyAcquire marks the key in flight and
// returns a release func the lead must defer; ok=false means another
// request with the same key+caller is already in flight (answer 409
// with Retry-After, or wait and re-run idempotencyLookup). Entries
// expire after two minutes so a forgotten release cannot wedge a key.
// This is process-local: it does not dedupe across server instances.
type idempotencyClaim struct {
	token   uint64
	expires time.Time
}

func (s *Server) idempotencyAcquire(r *http.Request, keyID string) (release func(), ok bool) {
	key, invalid := idempotencyKey(r)
	if key == "" || invalid || s.Store == nil {
		return func() {}, true
	}
	if settings, err := s.Store.CacheSettings(); err != nil || !settings.Idempotency.Enabled {
		return func() {}, true // feature off: no dedupe either
	}
	scopeKey := idempotencyScopeKey(r, keyID, key)
	now := time.Now()
	s.idempotencyMu.Lock()
	defer s.idempotencyMu.Unlock()
	if s.idempotencyInFlight == nil {
		s.idempotencyInFlight = map[string]idempotencyClaim{}
	}
	for k, claim := range s.idempotencyInFlight {
		if now.After(claim.expires) {
			delete(s.idempotencyInFlight, k)
		}
	}
	if _, busy := s.idempotencyInFlight[scopeKey]; busy {
		return nil, false
	}
	s.idempotencySeq++
	token := s.idempotencySeq
	s.idempotencyInFlight[scopeKey] = idempotencyClaim{token: token, expires: now.Add(2 * time.Minute)}
	var once sync.Once
	return func() {
		once.Do(func() {
			s.idempotencyMu.Lock()
			defer s.idempotencyMu.Unlock()
			// Only remove our own claim: if it expired and a newer
			// request re-acquired the key, deleting unconditionally
			// would let a third duplicate run concurrently with it.
			if claim, ok := s.idempotencyInFlight[scopeKey]; ok && claim.token == token {
				delete(s.idempotencyInFlight, scopeKey)
			}
		})
	}, true
}

func cacheKey(asked string, body []byte) string {
	sum := sha256.Sum256(append([]byte(strings.TrimSpace(asked)+"\n"), body...))
	return hex.EncodeToString(sum[:])
}

// cacheKeyFor scopes the exact cache by caller and endpoint path.
func cacheKeyFor(r *http.Request, keyID, asked string, body []byte) string {
	path := ""
	if r != nil && r.URL != nil {
		path = r.URL.Path
	}
	sum := sha256.Sum256(append([]byte(callerHashFor(r, keyID)+"\n"+path+"\n"+strings.TrimSpace(asked)+"\n"), body...))
	return hex.EncodeToString(sum[:])
}

func headerOn(r *http.Request, name string) bool {
	if r == nil {
		return false
	}
	value := strings.TrimSpace(r.Header.Get(name))
	return value == "1" || strings.EqualFold(value, "true")
}

func (s *Server) noteQuota(route store.Route, status int, header http.Header) {
	s.observe(route, status, false)
	if s.Store == nil || route.Model.ID == "" {
		return
	}
	snap := quota.Parse(status, header, time.Now())
	if snap.Known {
		_ = s.Store.SaveQuota(route.Model.ID, snap)
	}
	if status < 400 {
		_ = s.Store.AddQuotaHit(route.Model.ID, time.Now())
	}
}
