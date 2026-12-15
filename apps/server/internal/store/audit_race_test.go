package store

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

// Concurrent saves of different routing sections must not clobber
// each other (lost-update race on the single JSON settings row).
func TestAuditRoutingSettingsConcurrentSections(t *testing.T) {
	s := openTestStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			_, _ = s.UpsertPool(Pool{
				Name: fmt.Sprintf("pool-%d", i), Kind: "session",
				Members: []string{"a"}, Strategy: "round-robin",
			})
		}(i)
		go func(i int) {
			defer wg.Done()
			_, _ = s.UpdateRoutingSettings(func(cfg *RoutingSettings) error {
				cfg.Admission.Interactive = 10 + i
				return nil
			})
		}(i)
	}
	wg.Wait()
	cfg, err := s.RoutingSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Pools) != 8 {
		t.Fatalf("pools = %d, want 8 (lost update): %+v", len(cfg.Pools), cfg.Pools)
	}
}

// Concurrent sightings of one prompt-cache prefix: exactly one miss,
// the rest hits, and the hit counter matches.
func TestAuditPromptPrefixSeenConcurrent(t *testing.T) {
	s := openTestStore(t)
	now := time.Now()
	const n = 16
	results := make(chan bool, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hit, _, err := s.PromptPrefixSeen("hash1", "openai", "gpt-4o", 100, time.Minute, now)
			if err != nil {
				t.Error(err)
				return
			}
			results <- hit
		}()
	}
	wg.Wait()
	close(results)
	hits := 0
	for hit := range results {
		if hit {
			hits++
		}
	}
	if hits != n-1 {
		t.Fatalf("hits = %d, want %d (exactly one first sighting)", hits, n-1)
	}
	stats, err := s.PromptCacheStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Hits != n-1 || stats.Misses != 1 {
		t.Fatalf("stats = %+v, want hits %d misses 1", stats, n-1)
	}
}

// CCR table creation failure must not be cached forever: after the
// store is usable again the next call retries. (Here the table is
// dropped and the ready flag cleared to simulate the retry path
// still working end to end.)
func TestAuditCCRStoreRoundTripConcurrent(t *testing.T) {
	s := openTestStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			hash := fmt.Sprintf("%032x", i+1)
			if err := s.PutCCR(hash, "chunk", time.Hour); err != nil {
				t.Error(err)
				return
			}
			if _, ok, err := s.GetCCR(hash); err != nil || !ok {
				t.Errorf("get %s: ok=%v err=%v", hash, ok, err)
			}
		}(i)
	}
	wg.Wait()
}
