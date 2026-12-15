package routeplan

import (
	"context"
	"sync"
	"testing"
	"time"
)

// An already-cancelled context must not take a slot.
func TestAuditAdmissionCancelledContext(t *testing.T) {
	a := NewAdmission(AdmissionConfig{Enabled: true, Interactive: 1})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Acquire(ctx, LaneInteractive); err == nil {
		t.Fatal("cancelled context acquired a slot")
	}
	if stats := a.Stats(); stats.Running[LaneInteractive] != 0 {
		t.Fatalf("running = %v, want 0", stats.Running)
	}
}

// Concurrent acquire/release/cancel churn: no slot leaks, no
// negative counts, queue drains.
func TestAuditAdmissionConcurrentChurn(t *testing.T) {
	a := NewAdmission(AdmissionConfig{Enabled: true, Interactive: 2, Batch: 1, Background: 1, Total: 3})
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			lane := []string{LaneInteractive, LaneBatch, LaneBackground}[i%3]
			release, err := a.Acquire(ctx, lane)
			if err != nil {
				return
			}
			time.Sleep(time.Millisecond)
			release()
			release() // extra release must be a no-op
		}(i)
	}
	wg.Wait()
	stats := a.Stats()
	for lane, n := range stats.Running {
		if n != 0 {
			t.Fatalf("lane %s running = %d after churn", lane, n)
		}
	}
	for lane, n := range stats.Queued {
		if n != 0 {
			t.Fatalf("lane %s queued = %d after churn", lane, n)
		}
	}
}

// Refreshing an existing session at capacity must not evict another.
func TestAuditAffinityRefreshAtCapacity(t *testing.T) {
	a := NewAffinity(time.Minute)
	a.max = 2
	a.Put("s1", "m1")
	a.Put("s2", "m2")
	a.Put("s1", "m3")
	if a.Len() != 2 {
		t.Fatalf("len = %d, want 2", a.Len())
	}
	if got, ok := a.Get("s2"); !ok || got != "m2" {
		t.Fatalf("s2 evicted by refresh: %q %v", got, ok)
	}
	if got, _ := a.Get("s1"); got != "m3" {
		t.Fatalf("s1 = %q, want m3", got)
	}
}
