package sse

import (
	"strings"
	"testing"
)

// An upstream that never sends a newline must not grow the parser
// buffer without bound; forwarding is Relay's job and is unaffected.
func TestAuditParserBufferBounded(t *testing.T) {
	p := &Parser{}
	chunk := []byte(strings.Repeat("x", 1<<20))
	for i := 0; i < 20; i++ {
		_ = p.Push(chunk)
		if len(p.buf) > maxParserBuffer {
			t.Fatalf("parser buffer = %d, cap %d", len(p.buf), maxParserBuffer)
		}
	}
	// A well-formed event after the garbage still parses.
	events := p.Push([]byte("\n\ndata: hello\n\n"))
	found := false
	for _, ev := range events {
		if ev.Data == "hello" {
			found = true
		}
	}
	if !found {
		t.Fatalf("event after overflow not parsed: %+v", events)
	}
}
