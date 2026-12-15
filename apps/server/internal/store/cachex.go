package store

// Persistence for the caching slice: semantic-cache entries,
// cache_control prompt-prefix bookkeeping, and idempotency records.
// Tables are created lazily with IF NOT EXISTS so this file does not
// need a migration in store.go; every method ensures them first.
// Settings live as one JSON row in app_settings ("cache_settings"),
// following the safety_settings pattern.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"airoute/server/internal/cachex"
)

const settingCachex = "cache_settings"

// CacheSettings returns the saved cache settings. A missing row means
// defaults: semantic cache off, prompt-cache annotation on,
// idempotency on (24h).
func (s *Store) CacheSettings() (cachex.Settings, error) {
	out := cachex.DefaultSettings()
	raw, err := s.setting(settingCachex)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return cachex.DefaultSettings(), nil
	}
	normalized, err := out.Normalize()
	if err != nil {
		return cachex.DefaultSettings(), nil
	}
	return normalized, nil
}

// SaveCacheSettings validates and stores the cache settings. Enabling
// the semantic cache requires a panel password (or OIDC lock), like
// the other risky features: a semantic hit serves a previous response
// to a similar prompt, so turning it on must be an authenticated act.
func (s *Store) SaveCacheSettings(in cachex.Settings) (cachex.Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.saveCacheSettingsLocked(in)
}

func (s *Store) saveCacheSettingsLocked(in cachex.Settings) (cachex.Settings, error) {
	out, err := in.Normalize()
	if err != nil {
		return cachex.Settings{}, errString(err.Error())
	}
	if out.SemanticCache.Enabled {
		locked, err := s.PanelLocked()
		if err != nil {
			return cachex.Settings{}, err
		}
		if !locked {
			return cachex.Settings{}, errString("set a panel password before enabling the semantic cache")
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return cachex.Settings{}, err
	}
	if err := s.setSetting(settingCachex, string(raw)); err != nil {
		return cachex.Settings{}, err
	}
	return out, nil
}

func (s *Store) ensureCachexTables() error {
	// DDL used to run on every cache call. Create once per Store; a
	// failure is not cached, so the next call retries.
	s.cachexMu.Lock()
	defer s.cachexMu.Unlock()
	if s.cachexOK {
		return nil
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS semantic_cache_entries (
	id TEXT PRIMARY KEY,
	scope TEXT NOT NULL,
	model TEXT NOT NULL,
	system_hash TEXT NOT NULL,
	prompt_text TEXT NOT NULL,
	response TEXT NOT NULL,
	hits INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS semantic_cache_scope ON semantic_cache_entries (scope, expires_at);
CREATE TABLE IF NOT EXISTS prompt_cache_prefixes (
	prefix_hash TEXT NOT NULL,
	provider TEXT NOT NULL,
	model TEXT NOT NULL,
	prefix_tokens INTEGER NOT NULL DEFAULT 0,
	hits INTEGER NOT NULL DEFAULT 0,
	first_seen TEXT NOT NULL,
	last_seen TEXT NOT NULL,
	fresh_until TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (prefix_hash, provider, model)
);
CREATE TABLE IF NOT EXISTS idempotency_keys (
	scope_key TEXT PRIMARY KEY,
	request_hash TEXT NOT NULL,
	status INTEGER NOT NULL,
	response TEXT NOT NULL,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS cachex_counters (
	name TEXT PRIMARY KEY,
	value INTEGER NOT NULL DEFAULT 0
)`)
	if err != nil {
		return err
	}
	// Databases where an earlier build of this slice already created
	// the table without fresh_until; duplicate-column errors are fine.
	_, _ = s.db.Exec(`ALTER TABLE prompt_cache_prefixes ADD COLUMN fresh_until TEXT NOT NULL DEFAULT ''`)
	s.cachexOK = true
	return nil
}

// UpdateCacheSettings applies mut to the current cache settings and
// saves atomically with respect to other settings writers (the panel
// PUT merges a partial body over the current settings).
func (s *Store) UpdateCacheSettings(mut func(*cachex.Settings) error) (cachex.Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	settings, err := s.CacheSettings()
	if err != nil {
		return settings, err
	}
	if err := mut(&settings); err != nil {
		return cachex.Settings{}, err
	}
	return s.saveCacheSettingsLocked(settings)
}

func (s *Store) bumpCachexCounter(name string) {
	s.bumpCachexCounterBy(name, 1)
}

func (s *Store) bumpCachexCounterBy(name string, delta int) {
	if delta == 0 {
		return
	}
	_, _ = s.db.Exec(`INSERT INTO cachex_counters (name, value) VALUES (?, ?)
ON CONFLICT(name) DO UPDATE SET value = value + excluded.value`, name, delta)
}

func (s *Store) cachexCounter(name string) int {
	var value int
	_ = s.db.QueryRow(`SELECT value FROM cachex_counters WHERE name = ?`, name).Scan(&value)
	return value
}

// SemanticEntries returns unexpired entries in one scope, newest
// first, capped at limit. Expired rows in the scope are pruned.
func (s *Store) SemanticEntries(scope string, now time.Time, limit int) ([]cachex.Entry, error) {
	if err := s.ensureCachexTables(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 1000
	}
	nowText := now.UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM semantic_cache_entries WHERE scope = ? AND expires_at <= ?`, scope, nowText); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, scope, model, system_hash, prompt_text, response, hits, created_at, expires_at
FROM semantic_cache_entries WHERE scope = ? AND expires_at > ? ORDER BY created_at DESC LIMIT ?`, scope, nowText, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cachex.Entry{}
	for rows.Next() {
		var entry cachex.Entry
		var created, expires string
		if err := rows.Scan(&entry.ID, &entry.Scope, &entry.Model, &entry.SystemHash,
			&entry.PromptText, &entry.Response, &entry.Hits, &created, &expires); err != nil {
			return nil, err
		}
		entry.CreatedAt, _ = time.Parse(time.RFC3339, created)
		entry.ExpiresAt, _ = time.Parse(time.RFC3339, expires)
		out = append(out, entry)
	}
	return out, rows.Err()
}

// PutSemanticEntry stores one entry (refreshing an identical prompt
// in the same scope), prunes expired rows, and evicts the oldest
// entries beyond maxEntries across all scopes.
func (s *Store) PutSemanticEntry(entry cachex.Entry, maxEntries int, now time.Time) error {
	if err := s.ensureCachexTables(); err != nil {
		return err
	}
	if maxEntries <= 0 {
		maxEntries = 1000
	}
	_, err := s.db.Exec(`INSERT INTO semantic_cache_entries
(id, scope, model, system_hash, prompt_text, response, hits, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)
ON CONFLICT(id) DO UPDATE SET response = excluded.response,
	created_at = excluded.created_at, expires_at = excluded.expires_at`,
		entry.ID, entry.Scope, entry.Model, entry.SystemHash, entry.PromptText,
		entry.Response, entry.CreatedAt.UTC().Format(time.RFC3339),
		entry.ExpiresAt.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM semantic_cache_entries WHERE expires_at <= ?`,
		now.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM semantic_cache_entries`).Scan(&count); err != nil {
		return err
	}
	if excess := count - maxEntries; excess > 0 {
		_, err = s.db.Exec(`DELETE FROM semantic_cache_entries WHERE id IN
(SELECT id FROM semantic_cache_entries ORDER BY created_at ASC, id ASC LIMIT ?)`, excess)
	}
	return err
}

// NoteSemanticHit records a served semantic hit. The entry TTL is not
// extended: a frequently-hit answer still expires on schedule.
func (s *Store) NoteSemanticHit(id string) {
	if err := s.ensureCachexTables(); err != nil {
		return
	}
	_, _ = s.db.Exec(`UPDATE semantic_cache_entries SET hits = hits + 1 WHERE id = ?`, id)
	s.bumpCachexCounter("semantic_hits")
}

// NoteSemanticMiss records an eligible lookup that found no match.
func (s *Store) NoteSemanticMiss() {
	if err := s.ensureCachexTables(); err != nil {
		return
	}
	s.bumpCachexCounter("semantic_misses")
}

// SemanticCacheStats is the panel view of the semantic cache.
type SemanticCacheStats struct {
	Entries int    `json:"entries"`
	Hits    int    `json:"hits"`
	Misses  int    `json:"misses"`
	Oldest  string `json:"oldest"`
}

func (s *Store) SemanticCacheStats(now time.Time) (SemanticCacheStats, error) {
	if err := s.ensureCachexTables(); err != nil {
		return SemanticCacheStats{}, err
	}
	var stats SemanticCacheStats
	err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(MIN(created_at), '')
FROM semantic_cache_entries WHERE expires_at > ?`, now.UTC().Format(time.RFC3339)).
		Scan(&stats.Entries, &stats.Oldest)
	if err != nil {
		return stats, err
	}
	stats.Hits = s.cachexCounter("semantic_hits")
	stats.Misses = s.cachexCounter("semantic_misses")
	return stats, nil
}

// ClearSemanticCache deletes every semantic entry and resets the
// hit/miss counters. It returns how many entries were removed.
func (s *Store) ClearSemanticCache() (int, error) {
	if err := s.ensureCachexTables(); err != nil {
		return 0, err
	}
	result, err := s.db.Exec(`DELETE FROM semantic_cache_entries`)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.Exec(`DELETE FROM cachex_counters WHERE name IN ('semantic_hits', 'semantic_misses')`)
	n, _ := result.RowsAffected()
	return int(n), nil
}

// PromptPrefixSeen records one cache_control prefix sighting for a
// provider/model. It reports hit=true only when the same prefix was
// seen before and its assumed upstream freshness window (freshFor,
// from the breakpoint ttl) has not expired; a stale prefix is a miss
// again, not a hit forever. It also returns the first-seen time of
// the current warm period. This is local bookkeeping only; it never
// changes the request, and a sighting is recorded even if the
// upstream call later fails, so hits are an upper-bound estimate.
func (s *Store) PromptPrefixSeen(prefixHash, provider, model string, prefixTokens int, freshFor time.Duration, now time.Time) (bool, string, error) {
	if err := s.ensureCachexTables(); err != nil {
		return false, "", err
	}
	if freshFor <= 0 {
		freshFor = cachex.DefaultPromptCacheFreshFor
	}
	nowText := now.UTC().Format(time.RFC3339)
	freshUntil := now.Add(freshFor).UTC().Format(time.RFC3339)
	// One transaction for the whole sighting: the insert/select/update
	// sequence used to interleave with concurrent sightings of the
	// same prefix (two stale sightings both counted as misses and
	// reset hits; a fresh sighting could be overwritten by a stale
	// one's reset). The pool has a single connection, so holding it
	// in a transaction serialises sightings.
	tx, err := s.db.Begin()
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()
	bump := func(name string, delta int) {
		_, _ = tx.Exec(`INSERT INTO cachex_counters (name, value) VALUES (?, ?)
ON CONFLICT(name) DO UPDATE SET value = value + excluded.value`, name, delta)
	}
	// Bound the table: prefixes cold for over a day are dropped.
	_, _ = tx.Exec(`DELETE FROM prompt_cache_prefixes WHERE fresh_until != '' AND fresh_until < ?`,
		now.Add(-24*time.Hour).UTC().Format(time.RFC3339))
	result, err := tx.Exec(`INSERT INTO prompt_cache_prefixes
(prefix_hash, provider, model, prefix_tokens, hits, first_seen, last_seen, fresh_until)
VALUES (?, ?, ?, ?, 0, ?, ?, ?) ON CONFLICT(prefix_hash, provider, model) DO NOTHING`,
		prefixHash, provider, model, prefixTokens, nowText, nowText, freshUntil)
	if err != nil {
		return false, "", err
	}
	if n, _ := result.RowsAffected(); n == 1 {
		bump("prompt_misses", 1)
		if err := tx.Commit(); err != nil {
			return false, "", err
		}
		return false, nowText, nil
	}
	var firstSeen, storedFreshUntil string
	err = tx.QueryRow(`SELECT first_seen, fresh_until FROM prompt_cache_prefixes
WHERE prefix_hash = ? AND provider = ? AND model = ?`,
		prefixHash, provider, model).Scan(&firstSeen, &storedFreshUntil)
	if err != nil {
		return false, "", err
	}
	fresh, _ := time.Parse(time.RFC3339, storedFreshUntil)
	if storedFreshUntil == "" || !fresh.After(now) {
		// Stale (or a pre-freshness row): this sighting re-warms the
		// prefix upstream, so it counts as a miss.
		if _, err = tx.Exec(`UPDATE prompt_cache_prefixes SET hits = 0, first_seen = ?,
last_seen = ?, fresh_until = ?, prefix_tokens = ?
WHERE prefix_hash = ? AND provider = ? AND model = ?`,
			nowText, nowText, freshUntil, prefixTokens, prefixHash, provider, model); err != nil {
			return false, nowText, err
		}
		bump("prompt_misses", 1)
		if err := tx.Commit(); err != nil {
			return false, "", err
		}
		return false, nowText, nil
	}
	if _, err = tx.Exec(`UPDATE prompt_cache_prefixes SET hits = hits + 1, last_seen = ?,
fresh_until = ?, prefix_tokens = ? WHERE prefix_hash = ? AND provider = ? AND model = ?`,
		nowText, freshUntil, prefixTokens, prefixHash, provider, model); err != nil {
		return true, firstSeen, err
	}
	bump("prompt_hits", 1)
	if prefixTokens != 0 {
		bump("prompt_saved_tokens", prefixTokens)
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	return true, firstSeen, nil
}

// PromptCacheStats is the panel view of cache_control prefix reuse.
// Misses counts first sightings and stale re-warmings; Hits counts
// repeats inside the freshness window. SavedPrefixTokens estimates
// prefix tokens not re-processed at full price on repeats. Both are
// local estimates, not provider-reported usage.
type PromptCacheStats struct {
	Prefixes          int `json:"prefixes"`
	Hits              int `json:"hits"`
	Misses            int `json:"misses"`
	SavedPrefixTokens int `json:"savedPrefixTokens"`
}

func (s *Store) PromptCacheStats() (PromptCacheStats, error) {
	if err := s.ensureCachexTables(); err != nil {
		return PromptCacheStats{}, err
	}
	var stats PromptCacheStats
	var legacySaved int
	err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(hits), 0),
COALESCE(SUM(hits * prefix_tokens), 0) FROM prompt_cache_prefixes`).
		Scan(&stats.Prefixes, &stats.Hits, &legacySaved)
	if err != nil {
		return stats, err
	}
	if hits := s.cachexCounter("prompt_hits"); hits > stats.Hits {
		stats.Hits = hits // per-row hits reset when a prefix goes stale
	}
	stats.Misses = s.cachexCounter("prompt_misses")
	if stats.Misses < stats.Prefixes {
		stats.Misses = stats.Prefixes // rows from before the counter
	}
	stats.SavedPrefixTokens = s.cachexCounter("prompt_saved_tokens")
	if stats.SavedPrefixTokens == 0 {
		stats.SavedPrefixTokens = legacySaved
	}
	return stats, nil
}

// IdempotencyRecord is one stored idempotent response.
type IdempotencyRecord struct {
	RequestHash string
	Status      int
	Response    string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// IdempotencyGet returns the unexpired record for a scope key.
// Expired rows are pruned on read.
func (s *Store) IdempotencyGet(scopeKey string, now time.Time) (IdempotencyRecord, bool, error) {
	if err := s.ensureCachexTables(); err != nil {
		return IdempotencyRecord{}, false, err
	}
	var record IdempotencyRecord
	var created, expires string
	err := s.db.QueryRow(`SELECT request_hash, status, response, created_at, expires_at
FROM idempotency_keys WHERE scope_key = ?`, scopeKey).
		Scan(&record.RequestHash, &record.Status, &record.Response, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, err
	}
	record.CreatedAt, _ = time.Parse(time.RFC3339, created)
	record.ExpiresAt, _ = time.Parse(time.RFC3339, expires)
	if !record.ExpiresAt.After(now) {
		_, _ = s.db.Exec(`DELETE FROM idempotency_keys WHERE scope_key = ?`, scopeKey)
		return IdempotencyRecord{}, false, nil
	}
	return record, true, nil
}

// IdempotencyPut stores a response under a scope key. The first write
// wins: if a record already exists it is left untouched and returned
// with stored=false, so a concurrent duplicate cannot overwrite the
// original response.
func (s *Store) IdempotencyPut(scopeKey, requestHash string, status int, response string, now, expires time.Time) (IdempotencyRecord, bool, error) {
	if err := s.ensureCachexTables(); err != nil {
		return IdempotencyRecord{}, false, err
	}
	// An expired record must not block storing the new response.
	if _, err := s.db.Exec(`DELETE FROM idempotency_keys
WHERE scope_key = ? AND expires_at <= ?`,
		scopeKey, now.UTC().Format(time.RFC3339)); err != nil {
		return IdempotencyRecord{}, false, err
	}
	result, err := s.db.Exec(`INSERT INTO idempotency_keys
(scope_key, request_hash, status, response, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(scope_key) DO NOTHING`,
		scopeKey, requestHash, status, response,
		now.UTC().Format(time.RFC3339), expires.UTC().Format(time.RFC3339))
	if err != nil {
		return IdempotencyRecord{}, false, err
	}
	if n, _ := result.RowsAffected(); n == 1 {
		return IdempotencyRecord{
			RequestHash: requestHash, Status: status, Response: response,
			CreatedAt: now, ExpiresAt: expires,
		}, true, nil
	}
	existing, found, err := s.IdempotencyGet(scopeKey, now)
	if err != nil || !found {
		return existing, false, err
	}
	return existing, false, nil
}

// NoteIdempotencyReplay / NoteIdempotencyConflict feed the stats API.
func (s *Store) NoteIdempotencyReplay() {
	if err := s.ensureCachexTables(); err == nil {
		s.bumpCachexCounter("idempotency_replays")
	}
}

func (s *Store) NoteIdempotencyConflict() {
	if err := s.ensureCachexTables(); err == nil {
		s.bumpCachexCounter("idempotency_conflicts")
	}
}

// IdempotencyStats is the panel view of idempotency records.
type IdempotencyStats struct {
	Entries   int `json:"entries"`
	Replays   int `json:"replays"`
	Conflicts int `json:"conflicts"`
}

func (s *Store) IdempotencyStats(now time.Time) (IdempotencyStats, error) {
	if err := s.ensureCachexTables(); err != nil {
		return IdempotencyStats{}, err
	}
	var stats IdempotencyStats
	err := s.db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE expires_at > ?`,
		now.UTC().Format(time.RFC3339)).Scan(&stats.Entries)
	if err != nil {
		return stats, err
	}
	stats.Replays = s.cachexCounter("idempotency_replays")
	stats.Conflicts = s.cachexCounter("idempotency_conflicts")
	return stats, nil
}
