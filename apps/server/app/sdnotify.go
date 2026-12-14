package app

// systemd sd_notify support (https://www.freedesktop.org/software/systemd/man/sd_notify.html).
// When the service runs under systemd with Type=notify, the manager
// passes a datagram socket in $NOTIFY_SOCKET; the service reports
// READY=1 once it is listening, WATCHDOG=1 pings when WatchdogSec= is
// configured ($WATCHDOG_USEC), and STOPPING=1 on shutdown. Outside
// systemd none of the variables are set and every call is a no-op.

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// sdNotify sends one state string ("READY=1", "WATCHDOG=1",
// "STOPPING=1", ...) to $NOTIFY_SOCKET. It is a no-op when the
// variable is unset. Errors are returned for tests and logging; the
// caller in Run ignores them, matching sd_notify(3) guidance that a
// failed notification must not take the service down.
func sdNotify(state string) error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	return sdNotifyTo(socket, state)
}

// sdNotifyTo sends state to the unixgram socket at addr. An addr
// starting with "@" names a Linux abstract socket.
func sdNotifyTo(addr, state string) error {
	name := addr
	if strings.HasPrefix(name, "@") {
		name = "\x00" + name[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: name, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err = conn.Write([]byte(state))
	return err
}

// watchdogInterval returns the ping interval systemd expects: half of
// $WATCHDOG_USEC. ok is false when no watchdog is configured, the
// notify socket is absent, or $WATCHDOG_PID names another process
// (the variable leaked from a parent service).
func watchdogInterval() (interval time.Duration, ok bool) {
	if os.Getenv("NOTIFY_SOCKET") == "" {
		return 0, false
	}
	if pid := os.Getenv("WATCHDOG_PID"); pid != "" {
		if parsed, err := strconv.Atoi(pid); err != nil || parsed != os.Getpid() {
			return 0, false
		}
	}
	usec, err := strconv.ParseInt(os.Getenv("WATCHDOG_USEC"), 10, 64)
	if err != nil || usec <= 0 {
		return 0, false
	}
	// Cap before multiplying: a huge WATCHDOG_USEC would overflow
	// time.Duration and could yield a tiny/negative ping interval.
	if usec > int64(24*time.Hour/time.Microsecond) {
		usec = int64(24 * time.Hour / time.Microsecond)
	}
	interval = time.Duration(usec) * time.Microsecond / 2
	if interval <= 0 {
		return 0, false
	}
	return interval, true
}

// startWatchdog pings WATCHDOG=1 every watchdog interval until ctx is
// done. It does nothing when no watchdog is configured.
func startWatchdog(ctx context.Context) {
	interval, ok := watchdogInterval()
	if !ok {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = sdNotify("WATCHDOG=1")
			}
		}
	}()
}
