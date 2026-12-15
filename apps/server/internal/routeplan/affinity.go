package routeplan

import (
	"strings"
	"sync"
	"time"
)

// Session affinity: a sticky session -> route (model id) mapping with TTL,
// so a multi-turn conversation keeps hitting the same model (prompt-cache
// friendly) while that model is still in the plan.
//
// The session id comes from the X-WowRouter-Session header, or the OpenAI
// body's "user" field when no header is sent. SessionID picks between them.

const maxSessionIDLen = 256

// SessionID returns the effective session id: header wins over body user.
func SessionID(headerValue, bodyUser string) string {
	for _, value := range []string{headerValue, bodyUser} {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > maxSessionIDLen {
			value = value[:maxSessionIDLen]
		}
		return value
	}
	return ""
}

type affinityEntry struct {
	routeID string
	expires time.Time
}

// Affinity is an in-memory sticky-session store. It is deliberately not
// persisted: affinity is a cache hint, and losing it on restart only costs
// one re-rank. Safe for concurrent use.
type Affinity struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	entries map[string]affinityEntry
	now     func() time.Time
}

// NewAffinity returns a store; ttl <= 0 means 30 minutes.
func NewAffinity(ttl time.Duration) *Affinity {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return &Affinity{ttl: ttl, max: 10000, entries: map[string]affinityEntry{}, now: time.Now}
}

// SetTTL changes the TTL for future writes.
func (a *Affinity) SetTTL(ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	a.mu.Lock()
	a.ttl = ttl
	a.mu.Unlock()
}

// Get returns the sticky route id for a session, if still fresh.
func (a *Affinity) Get(session string) (string, bool) {
	if session == "" {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.entries[session]
	if !ok {
		return "", false
	}
	if a.now().After(entry.expires) {
		delete(a.entries, session)
		return "", false
	}
	return entry.routeID, true
}

// Put records (or refreshes) the sticky route for a session.
func (a *Affinity) Put(session, routeID string) {
	if session == "" || routeID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.entries[session]; !exists && len(a.entries) >= a.max {
		a.pruneLocked()
	}
	if _, exists := a.entries[session]; !exists && len(a.entries) >= a.max {
		// Still full of live entries: drop an arbitrary one rather than
		// growing without bound.
		for key := range a.entries {
			delete(a.entries, key)
			break
		}
	}
	a.entries[session] = affinityEntry{routeID: routeID, expires: a.now().Add(a.ttl)}
}

// Forget drops a session's sticky route.
func (a *Affinity) Forget(session string) {
	a.mu.Lock()
	delete(a.entries, session)
	a.mu.Unlock()
}

// Len returns the number of live entries.
func (a *Affinity) Len() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked()
	return len(a.entries)
}

func (a *Affinity) pruneLocked() {
	now := a.now()
	for key, entry := range a.entries {
		if now.After(entry.expires) {
			delete(a.entries, key)
		}
	}
}

// StickyFirst returns ids reordered with sticky first when present,
// otherwise ids unchanged. The input slice is not modified.
func StickyFirst(ids []string, sticky string) []string {
	out := append([]string(nil), ids...)
	if sticky == "" {
		return out
	}
	for i, id := range out {
		if id == sticky && i > 0 {
			copy(out[1:i+1], out[0:i])
			out[0] = sticky
			break
		}
	}
	return out
}
