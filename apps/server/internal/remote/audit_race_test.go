package remote

import (
	"context"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Concurrent Starts of one provider: exactly one process launches,
// the rest are refused, and Stop kills the one that launched.
func TestAuditTunnelConcurrentStartOnlyOneProcess(t *testing.T) {
	var launches atomic.Int32
	m := &Manager{
		LookPath: func(name string) (string, error) { return "/bin/true", nil },
		Command: func(name string, args ...string) *exec.Cmd {
			launches.Add(1)
			// Print a URL, then stay alive until killed.
			return exec.Command("sh", "-c", "echo https://abc-def.trycloudflare.com; sleep 30")
		},
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.Start(context.Background(), "cloudflared", 8787)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	started := 0
	for err := range errs {
		if err == nil {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("started = %d, want exactly 1", started)
	}
	if launches.Load() != 1 {
		t.Fatalf("processes launched = %d, want 1 (orphaned tunnel)", launches.Load())
	}
	if err := m.Stop("cloudflared"); err != nil {
		t.Fatal(err)
	}
}

// Stop racing Start must not leave an untracked process behind.
func TestAuditTunnelStopRacingStart(t *testing.T) {
	for i := 0; i < 10; i++ {
		m := &Manager{
			LookPath: func(name string) (string, error) { return "/bin/true", nil },
			Command: func(name string, args ...string) *exec.Cmd {
				return exec.Command("sh", "-c", "echo https://abc-def.trycloudflare.com; sleep 30")
			},
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = m.Start(context.Background(), "cloudflared", 8787)
		}()
		// Give Start a chance to reserve, then stop concurrently.
		time.Sleep(time.Millisecond)
		_ = m.StopAll()
		<-done
		_ = m.StopAll()
		for _, st := range m.Status() {
			if st.Running {
				t.Fatalf("iteration %d: tunnel still running after StopAll: %+v", i, st)
			}
		}
	}
}

// runCommandOutput must honour ctx instead of hanging on a stuck CLI.
func TestAuditRunCommandOutputTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := runCommandOutput(ctx, exec.Command("sleep", "30")); err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("took %v, ctx not enforced", elapsed)
	}
}
