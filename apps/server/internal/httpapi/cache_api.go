package httpapi

// Cache settings and stats API. All routes live under /api/, so the
// panel password / OIDC middleware (allowPanel) protects them
// whenever panel auth is on, exactly like /api/safety/*. The lead
// registers these in server.go Handler next to s.safetyRoutes(mux):
//
//	s.cacheRoutes(mux)
//
// JSON contract for the panel (readJSON rejects unknown fields):
//
//	GET    /api/cache/settings
//	       -> {"settings": CacheSettings, "warnings": {"semanticCache": text}}
//	PUT    /api/cache/settings   body: CacheSettings (partial objects
//	       merge over the current settings; absent fields keep their
//	       current values) -> same as GET. Enabling semanticCache
//	       requires a panel password.
//	GET    /api/cache/semantic/stats
//	       -> {"enabled": bool, "threshold": number,
//	           "semantic": {"entries", "hits", "misses", "oldest"},
//	           "promptCache": {"prefixes", "hits", "misses",
//	                           "savedPrefixTokens"}}
//	DELETE /api/cache/semantic -> {"cleared": int}
//	GET    /api/cache/idempotency/stats
//	       -> {"enabled": bool, "ttlSec": int,
//	           "stats": {"entries", "replays", "conflicts"}}
//
// CacheSettings shape:
//
//	{"semanticCache": {"enabled": bool, "threshold": 0.92,
//	                   "ttlSec": 1800, "maxEntries": 1000},
//	 "promptCache":   {"enabled": true},
//	 "idempotency":   {"enabled": true, "ttlSec": 86400}}

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"airoute/server/internal/cachex"
)

var cacheWarnings = map[string]string{
	"semanticCache": "Semantic cache serves a previous response to a similar (not identical) prompt, matched locally by word similarity with no embedding model. Paraphrases may miss and near-identical prompts with a different meaning can occasionally hit. It only applies to non-streaming requests without tools whose temperature is absent or at most 0.2, is isolated per model, system prompt, generation parameters, and API key, and can be bypassed per request with X-WowRouter-Semantic-Cache: off. Prompts and responses are stored in plaintext in the local database until they expire or you clear the cache. It requires a panel password and turns itself off if the password is removed.",
	"promptCache":   "Prompt-cache annotation only records cache_control prefix hashes locally and labels responses X-WowRouter-Prompt-Cache: hit or miss, where a hit means the same prefix was seen within its cache ttl window. Requests carrying cache_control are passed through undecorated (no compression or memory injection) so the cached prefix is never rewritten or stripped. savedPrefixTokens is a local estimate, not provider-reported usage.",
	"idempotency":   "Idempotency replay only activates when a client sends an Idempotency-Key header. The stored response is replayed for the same key, endpoint, and body; the same key with a different body is a 409 conflict. Streamed and error responses are not stored. Stored responses are kept in plaintext in the local database until they expire.",
}

func (s *Server) cacheRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cache/settings", s.getCacheSettings)
	mux.HandleFunc("PUT /api/cache/settings", s.putCacheSettings)
	mux.HandleFunc("GET /api/cache/semantic/stats", s.semanticCacheStats)
	mux.HandleFunc("DELETE /api/cache/semantic", s.clearSemanticCache)
	mux.HandleFunc("GET /api/cache/idempotency/stats", s.idempotencyStats)
}

func (s *Server) writeCacheSettings(w http.ResponseWriter, settings cachex.Settings) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": settings,
		"warnings": cacheWarnings,
	})
}

func (s *Server) getCacheSettings(w http.ResponseWriter, _ *http.Request) {
	settings, err := s.Store.CacheSettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeCacheSettings(w, settings)
}

func (s *Server) putCacheSettings(w http.ResponseWriter, r *http.Request) {
	// Decode over the current settings so a partial body (for example
	// only semanticCache) does not reset the other toggles. The merge
	// runs inside UpdateCacheSettings so a concurrent save cannot be
	// clobbered by a stale read.
	raw, err := readBody(r, 1<<20)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	saved, err := s.Store.UpdateCacheSettings(func(settings *cachex.Settings) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		return decoder.Decode(settings)
	})
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeCacheSettings(w, saved)
}

func (s *Server) semanticCacheStats(w http.ResponseWriter, _ *http.Request) {
	settings, err := s.Store.CacheSettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	semantic, err := s.Store.SemanticCacheStats(time.Now())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	prompt, err := s.Store.PromptCacheStats()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":     settings.SemanticCache.Enabled,
		"threshold":   settings.SemanticCache.Threshold,
		"semantic":    semantic,
		"promptCache": prompt,
		"warning":     cacheWarnings["semanticCache"],
	})
}

func (s *Server) clearSemanticCache(w http.ResponseWriter, _ *http.Request) {
	cleared, err := s.Store.ClearSemanticCache()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": cleared})
}

func (s *Server) idempotencyStats(w http.ResponseWriter, _ *http.Request) {
	settings, err := s.Store.CacheSettings()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, err := s.Store.IdempotencyStats(time.Now())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": settings.Idempotency.Enabled,
		"ttlSec":  settings.Idempotency.TTLSec,
		"stats":   stats,
		"warning": cacheWarnings["idempotency"],
	})
}
