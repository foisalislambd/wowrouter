// Package resilience tracks provider and model failures in memory.
// A circuit opens after repeated upstream failures. A model lockout is shorter
// and does not block the provider's other models.
package resilience

import (
	"sync"
	"time"
)

const (
	providerFailures = 5
	providerOpenFor  = 30 * time.Second
	modelFailures    = 3
	modelLockFor     = 2 * time.Minute
)

// Breaker is safe for concurrent use.
type Breaker struct {
	mu        sync.Mutex
	providers map[string]*gate
	models    map[string]*gate
	now       func() time.Time
}

type gate struct {
	failures int
	openTill time.Time
}

func New() *Breaker {
	return &Breaker{
		providers: map[string]*gate{},
		models:    map[string]*gate{},
		now:       time.Now,
	}
}

// Open reports whether this provider or this model should be skipped.
func (b *Breaker) Open(provider, model string, now time.Time) (bool, string) {
	if b == nil {
		return false, ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if g := b.providers[provider]; g != nil && now.Before(g.openTill) {
		return true, "provider circuit is open"
	}
	if g := b.models[model]; g != nil && now.Before(g.openTill) {
		return true, "model is locked out after repeated failures"
	}
	return false, ""
}

// Success closes both gates for this call.
func (b *Breaker) Success(provider, model string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.providers, provider)
	delete(b.models, model)
}

// Failure records one upstream failure.
// Provider circuits count transport errors and HTTP 5xx.
// Model lockouts count HTTP 404, 408, 429, and 5xx for that model only.
func (b *Breaker) Failure(provider, model string, status int, transport bool, now time.Time) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if transport || status >= 500 {
		b.hit(b.providers, provider, providerFailures, providerOpenFor, now)
	}
	if transport || status == httpStatusNotFound || status == 408 || status == 429 || status >= 500 {
		b.hit(b.models, model, modelFailures, modelLockFor, now)
	}
}

const httpStatusNotFound = 404

func (b *Breaker) hit(table map[string]*gate, key string, limit int, openFor time.Duration, now time.Time) {
	if key == "" {
		return
	}
	g := table[key]
	if g == nil || (!g.openTill.IsZero() && !now.Before(g.openTill)) {
		g = &gate{}
		table[key] = g
	}
	if now.Before(g.openTill) {
		return
	}
	g.failures++
	if g.failures >= limit {
		g.openTill = now.Add(openFor)
		g.failures = 0
	}
}
