package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/cachex"
	"airoute/server/internal/secret"
)

func openCachexStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestCacheSettingsDefaultsAndPasswordGate(t *testing.T) {
	s := openCachexStore(t)
	settings, err := s.CacheSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.SemanticCache.Enabled || !settings.PromptCache.Enabled || !settings.Idempotency.Enabled {
		t.Fatalf("defaults = %+v", settings)
	}
	// Enabling semantic cache without a panel password is refused.
	settings.SemanticCache.Enabled = true
	if _, err := s.SaveCacheSettings(settings); err == nil ||
		!strings.Contains(err.Error(), "panel password") {
		t.Fatalf("enable without password err = %v", err)
	}
	if err := s.ConfigurePanelAuth(true, "correct horse battery", ""); err != nil {
		t.Fatalf("set panel password: %v", err)
	}
	saved, err := s.SaveCacheSettings(settings)
	if err != nil || !saved.SemanticCache.Enabled {
		t.Fatalf("save after password = %+v err=%v", saved, err)
	}
	again, err := s.CacheSettings()
	if err != nil || !again.SemanticCache.Enabled || again.SemanticCache.Threshold != 0.92 {
		t.Fatalf("reread = %+v err=%v", again, err)
	}
}

func TestSemanticEntryEvictionAndTTL(t *testing.T) {
	s := openCachexStore(t)
	now := time.Now()
	scope := cachex.ScopeKey("m", "sys", "caller")
	put := func(text string, created time.Time, ttl time.Duration) {
		t.Helper()
		err := s.PutSemanticEntry(cachex.Entry{
			ID: cachex.EntryID(scope, text), Scope: scope, Model: "m",
			SystemHash: "sys", PromptText: text, Response: `{"ok":true}`,
			CreatedAt: created, ExpiresAt: created.Add(ttl),
		}, 2, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	put("first prompt text here", now.Add(-3*time.Minute), time.Hour)
	put("second prompt text here", now.Add(-2*time.Minute), time.Hour)
	put("third prompt text here", now.Add(-time.Minute), time.Hour)
	entries, err := s.SemanticEntries(scope, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("eviction kept %d entries, want 2", len(entries))
	}
	for _, entry := range entries {
		if strings.Contains(entry.PromptText, "first") {
			t.Fatal("oldest entry was not evicted")
		}
	}
	// Expired entries are pruned on read.
	put("already expired prompt text", now.Add(-time.Hour), time.Minute)
	entries, err = s.SemanticEntries(scope, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.PromptText, "expired") {
			t.Fatal("expired entry returned")
		}
	}
	// Stats and clear.
	s.NoteSemanticHit(entries[0].ID)
	s.NoteSemanticMiss()
	stats, err := s.SemanticCacheStats(now)
	if err != nil || stats.Hits != 1 || stats.Misses != 1 || stats.Entries == 0 {
		t.Fatalf("stats = %+v err=%v", stats, err)
	}
	cleared, err := s.ClearSemanticCache()
	if err != nil || cleared == 0 {
		t.Fatalf("clear = %d err=%v", cleared, err)
	}
	stats, _ = s.SemanticCacheStats(now)
	if stats.Entries != 0 || stats.Hits != 0 || stats.Misses != 0 {
		t.Fatalf("stats after clear = %+v", stats)
	}
}

func TestPromptPrefixAndIdempotencyStore(t *testing.T) {
	s := openCachexStore(t)
	now := time.Now()
	hit, first, err := s.PromptPrefixSeen("hash1", "anthropic", "claude", 500, 5*time.Minute, now)
	if err != nil || hit || first == "" {
		t.Fatalf("first sighting hit=%v first=%q err=%v", hit, first, err)
	}
	hit, firstAgain, err := s.PromptPrefixSeen("hash1", "anthropic", "claude", 500, 5*time.Minute, now.Add(time.Minute))
	if err != nil || !hit || firstAgain != first {
		t.Fatalf("second sighting hit=%v first=%q err=%v", hit, firstAgain, err)
	}
	// Same prefix on another model is a separate miss.
	if hit, _, _ := s.PromptPrefixSeen("hash1", "anthropic", "other", 500, 5*time.Minute, now); hit {
		t.Fatal("prefix hit leaked across models")
	}
	stats, err := s.PromptCacheStats()
	if err != nil || stats.Prefixes != 2 || stats.Hits != 1 || stats.Misses != 2 ||
		stats.SavedPrefixTokens != 500 {
		t.Fatalf("prompt stats = %+v err=%v", stats, err)
	}
	// After the freshness window the same prefix is a miss again,
	// then a hit once re-warmed; counters keep the full history.
	hit, _, err = s.PromptPrefixSeen("hash1", "anthropic", "claude", 500,
		5*time.Minute, now.Add(10*time.Minute))
	if err != nil || hit {
		t.Fatalf("stale prefix hit=%v err=%v, want miss", hit, err)
	}
	hit, _, err = s.PromptPrefixSeen("hash1", "anthropic", "claude", 500,
		5*time.Minute, now.Add(11*time.Minute))
	if err != nil || !hit {
		t.Fatalf("re-warmed prefix hit=%v err=%v, want hit", hit, err)
	}
	stats, err = s.PromptCacheStats()
	if err != nil || stats.Hits != 2 || stats.Misses != 3 ||
		stats.SavedPrefixTokens != 1000 {
		t.Fatalf("prompt stats after stale = %+v err=%v", stats, err)
	}

	scopeKey := cachex.IdempotencyScopeKey("caller", "key-1")
	if _, found, err := s.IdempotencyGet(scopeKey, now); err != nil || found {
		t.Fatalf("empty get found=%v err=%v", found, err)
	}
	record, stored, err := s.IdempotencyPut(scopeKey, "reqhash", 200, `{"ok":true}`,
		now, now.Add(time.Hour))
	if err != nil || !stored || record.Status != 200 {
		t.Fatalf("put = %+v stored=%v err=%v", record, stored, err)
	}
	// First write wins.
	record, stored, err = s.IdempotencyPut(scopeKey, "otherhash", 201, `{"ok":false}`,
		now, now.Add(time.Hour))
	if err != nil || stored || record.RequestHash != "reqhash" || record.Status != 200 {
		t.Fatalf("second put = %+v stored=%v err=%v", record, stored, err)
	}
	got, found, err := s.IdempotencyGet(scopeKey, now)
	if err != nil || !found || got.Response != `{"ok":true}` {
		t.Fatalf("get = %+v found=%v err=%v", got, found, err)
	}
	// An expired record must not block storing a fresh response
	// under the same key (no intervening Get to prune it).
	record, stored, err = s.IdempotencyPut(scopeKey, "freshhash", 200, `{"ok":"fresh"}`,
		now.Add(2*time.Hour), now.Add(3*time.Hour))
	if err != nil || !stored || record.RequestHash != "freshhash" {
		t.Fatalf("put after expiry = %+v stored=%v err=%v", record, stored, err)
	}
	// Expired record is gone.
	if _, found, _ := s.IdempotencyGet(scopeKey, now.Add(4*time.Hour)); found {
		t.Fatal("expired idempotency record returned")
	}
	s.NoteIdempotencyReplay()
	s.NoteIdempotencyConflict()
	istats, err := s.IdempotencyStats(now)
	if err != nil || istats.Replays != 1 || istats.Conflicts != 1 {
		t.Fatalf("idempotency stats = %+v err=%v", istats, err)
	}
}
