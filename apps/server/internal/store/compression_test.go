package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"airoute/server/internal/assist"
	"airoute/server/internal/secret"
)

func openCompressionTestStore(t *testing.T) *Store {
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
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCompressionPlansPerComboAndDefault(t *testing.T) {
	s := openCompressionTestStore(t)
	if _, ok, err := s.CompressionPlanFor("fast"); err != nil || ok {
		t.Fatalf("empty plans: ok=%v err=%v", ok, err)
	}
	defaultPlan, _ := assist.ParsePlan("light")
	if _, err := s.SaveCompressionPlan("", defaultPlan); err != nil {
		t.Fatal(err)
	}
	comboPlan, _ := assist.ParsePlan("dedup>llmlingua:0.4")
	comboPlan.MinFidelity = 0.8
	comboPlan.CacheAware = true
	if _, err := s.SaveCompressionPlan("fast", comboPlan); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.CompressionPlanFor("fast")
	if err != nil || !ok || got.String() != "dedup>llmlingua:0.4" || got.MinFidelity != 0.8 || !got.CacheAware {
		t.Fatalf("combo plan = %+v ok=%v err=%v", got, ok, err)
	}
	got, ok, err = s.CompressionPlanFor("other")
	if err != nil || !ok || got.String() != "light" {
		t.Fatalf("default fallback = %+v ok=%v err=%v", got, ok, err)
	}
	plans, err := s.CompressionPlans()
	if err != nil || plans.Default == nil || len(plans.Combos) != 1 {
		t.Fatalf("plans = %+v err=%v", plans, err)
	}
	// Invalid plans are rejected, not stored.
	if _, err := s.SaveCompressionPlan("bad", assist.Plan{Steps: []assist.Step{{Mode: "nope"}}}); err == nil {
		t.Fatal("invalid plan stored")
	}
	if _, err := s.DeleteCompressionPlan("fast"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteCompressionPlan("fast"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
	if _, err := s.DeleteCompressionPlan("default"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.CompressionPlanFor("fast"); ok {
		t.Fatal("plan survived delete")
	}
}

func TestCCRStoreRoundTripExpiryAndCleanup(t *testing.T) {
	s := openCompressionTestStore(t)
	text := strings.Repeat("original context ", 100)
	hash := assist.CCRHash(text)
	if err := s.PutCCR(hash, text, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetCCR(hash)
	if err != nil || !ok || got != text {
		t.Fatalf("get ok=%v err=%v len=%d", ok, err, len(got))
	}
	count, bytes, err := s.CCRStats()
	if err != nil || count != 1 || bytes != int64(len(text)) {
		t.Fatalf("stats count=%d bytes=%d err=%v", count, bytes, err)
	}
	if err := s.PutCCR("not-a-hash", text, time.Hour); err == nil {
		t.Fatal("bad hash accepted")
	}
	// Expired chunk: miss on read, and cleanup removes what is left.
	short := assist.CCRHash("short lived")
	if err := s.PutCCR(short, "short lived", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, ok, err := s.GetCCR(short); err != nil || ok {
		t.Fatalf("expired get ok=%v err=%v", ok, err)
	}
	stale := assist.CCRHash("stale")
	if err := s.PutCCR(stale, "stale", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.CleanupExpiredCCR(time.Now().Add(time.Hour))
	if err != nil || deleted < 1 {
		t.Fatalf("cleanup deleted=%d err=%v", deleted, err)
	}
	if err := s.DeleteCCR(hash); err != nil {
		// The cleanup above used a future clock, so the hour-long chunk
		// may already be gone; either outcome is consistent.
		if !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	}
	if _, ok, _ := s.GetCCR(hash); ok {
		t.Fatal("chunk survived delete/cleanup")
	}
}
