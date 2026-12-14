package app

import (
	"testing"
	"time"
)

// A huge WATCHDOG_USEC must not overflow into a tiny/negative
// interval (busy ping loop).
func TestAuditWatchdogIntervalOverflow(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "/run/notify.sock")
	t.Setenv("WATCHDOG_PID", "")
	t.Setenv("WATCHDOG_USEC", "9223372036854775807")
	interval, ok := watchdogInterval()
	if !ok {
		t.Fatal("watchdog not configured")
	}
	if interval <= 0 || interval > 12*time.Hour {
		t.Fatalf("interval = %v, want capped positive", interval)
	}
}
