package safety

import (
	"net"
	"sync"
	"testing"
	"time"
)

// Concurrent Close of a singleConnListener must not double-close.
func TestAuditSingleConnListenerConcurrentClose(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	l := &singleConnListener{conn: server, done: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.Close()
		}()
	}
	wg.Wait()
}

// Stop must close hijacked CONNECT tunnels, not just the listener.
func TestAuditProxyStopClosesTunnels(t *testing.T) {
	p := NewProxy(nil, nil, nil)
	client, server := net.Pipe()
	defer client.Close()
	p.mu.Lock()
	p.conns = map[net.Conn]struct{}{server: {}}
	p.mu.Unlock()
	p.Stop()
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	if _, err := client.Read(buf); err == nil {
		t.Fatal("tunnel connection still open after Stop")
	}
}
