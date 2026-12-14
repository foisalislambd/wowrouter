package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// notifyListener binds a temp unixgram socket and returns it with the
// path to put in $NOTIFY_SOCKET.
func notifyListener(t *testing.T) (*net.UnixConn, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notify.sock")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Skipf("unixgram sockets unavailable: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn, path
}

func readNotify(t *testing.T, conn *net.UnixConn) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _, err := conn.ReadFromUnix(buf)
	if err != nil {
		t.Fatalf("reading notify datagram: %v", err)
	}
	return string(buf[:n])
}

func TestNotifySendsStatesToSocket(t *testing.T) {
	conn, path := notifyListener(t)
	t.Setenv("NOTIFY_SOCKET", path)
	for _, state := range []string{"READY=1", "WATCHDOG=1", "STOPPING=1"} {
		if err := sdNotify(state); err != nil {
			t.Fatalf("sdNotify(%q): %v", state, err)
		}
		if got := readNotify(t, conn); got != state {
			t.Fatalf("datagram %q, want %q", got, state)
		}
	}
}

func TestNotifyAbstractSocket(t *testing.T) {
	name := fmt.Sprintf("wowrouter-notify-test-%d", os.Getpid())
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "\x00" + name, Net: "unixgram"})
	if err != nil {
		t.Skipf("abstract sockets unavailable: %v", err)
	}
	defer conn.Close()
	t.Setenv("NOTIFY_SOCKET", "@"+name)
	if err := sdNotify("READY=1"); err != nil {
		t.Fatalf("sdNotify abstract: %v", err)
	}
	if got := readNotify(t, conn); got != "READY=1" {
		t.Fatalf("datagram %q, want READY=1", got)
	}
}

func TestNotifyNoopWithoutSocket(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := sdNotify("READY=1"); err != nil {
		t.Fatalf("sdNotify without NOTIFY_SOCKET: %v", err)
	}
	if _, ok := watchdogInterval(); ok {
		t.Fatal("watchdogInterval without NOTIFY_SOCKET should be off")
	}
}

func TestNotifyWatchdogInterval(t *testing.T) {
	_, path := notifyListener(t)
	t.Setenv("NOTIFY_SOCKET", path)

	t.Setenv("WATCHDOG_USEC", "")
	if _, ok := watchdogInterval(); ok {
		t.Fatal("watchdog without WATCHDOG_USEC should be off")
	}
	t.Setenv("WATCHDOG_USEC", "10000000") // 10s -> ping every 5s
	interval, ok := watchdogInterval()
	if !ok || interval != 5*time.Second {
		t.Fatalf("watchdogInterval = %v, %v; want 5s, true", interval, ok)
	}
	// A WATCHDOG_PID naming another process means the variables
	// leaked from a parent service: stay quiet.
	t.Setenv("WATCHDOG_PID", strconv.Itoa(os.Getpid()+1))
	if _, ok := watchdogInterval(); ok {
		t.Fatal("watchdog for another pid should be off")
	}
	t.Setenv("WATCHDOG_PID", strconv.Itoa(os.Getpid()))
	if _, ok := watchdogInterval(); !ok {
		t.Fatal("watchdog for own pid should be on")
	}
	t.Setenv("WATCHDOG_USEC", "not-a-number")
	if _, ok := watchdogInterval(); ok {
		t.Fatal("watchdog with bad WATCHDOG_USEC should be off")
	}
}

func TestNotifyWatchdogPings(t *testing.T) {
	conn, path := notifyListener(t)
	t.Setenv("NOTIFY_SOCKET", path)
	t.Setenv("WATCHDOG_USEC", "20000") // 20ms -> ping every 10ms
	t.Setenv("WATCHDOG_PID", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startWatchdog(ctx)
	if got := readNotify(t, conn); got != "WATCHDOG=1" {
		t.Fatalf("watchdog datagram %q, want WATCHDOG=1", got)
	}
}
