package routeplan

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Admission lanes. A client picks a lane with the X-WowRouter-Lane header
// (interactive | batch | background); anything else is interactive.
// Interactive work is admitted ahead of queued batch/background work when
// a slot frees (priority preemption of the queue — running work is never
// interrupted).
const (
	LaneInteractive = "interactive"
	LaneBatch       = "batch"
	LaneBackground  = "background"
)

// NormalizeLane maps a header value to a lane; unknown means interactive.
func NormalizeLane(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case LaneBatch:
		return LaneBatch
	case LaneBackground:
		return LaneBackground
	default:
		return LaneInteractive
	}
}

func lanePriority(lane string) int {
	switch lane {
	case LaneInteractive:
		return 0
	case LaneBatch:
		return 1
	default:
		return 2
	}
}

// AdmissionConfig caps concurrency per lane. A cap of 0 means unlimited
// for that lane. Total caps all lanes together; 0 means the sum of the
// lane caps (unlimited if every lane is unlimited). QueueWaitMS is the
// default queue wait the caller applies as a context timeout.
type AdmissionConfig struct {
	Enabled     bool `json:"enabled"`
	Interactive int  `json:"interactive"`
	Batch       int  `json:"batch"`
	Background  int  `json:"background"`
	Total       int  `json:"total"`
	QueueWaitMS int  `json:"queueWaitMs"`
}

// DefaultAdmissionConfig is off, with caps ready for when it is turned on.
func DefaultAdmissionConfig() AdmissionConfig {
	return AdmissionConfig{Interactive: 8, Batch: 4, Background: 2, QueueWaitMS: 30000}
}

func (c AdmissionConfig) laneCap(lane string) int {
	switch lane {
	case LaneBatch:
		return c.Batch
	case LaneBackground:
		return c.Background
	default:
		return c.Interactive
	}
}

func (c AdmissionConfig) totalCap() int {
	if c.Total > 0 {
		return c.Total
	}
	if c.Interactive <= 0 || c.Batch <= 0 || c.Background <= 0 {
		return 0 // an unlimited lane makes the derived total meaningless
	}
	return c.Interactive + c.Batch + c.Background
}

// ErrAdmissionTimeout means the queue wait expired before a slot freed.
var ErrAdmissionTimeout = errors.New("admission queue wait timed out")

type admissionWaiter struct {
	lane    string
	granted chan struct{}
	done    bool
}

// Admission is a concurrency controller with per-lane caps and a
// priority queue. Safe for concurrent use.
type Admission struct {
	mu      sync.Mutex
	config  AdmissionConfig
	running map[string]int
	total   int
	queue   []*admissionWaiter
}

// NewAdmission returns a controller with the given config.
func NewAdmission(config AdmissionConfig) *Admission {
	return &Admission{config: config, running: map[string]int{}}
}

// Configure swaps caps live; running and queued work is kept, and queued
// waiters that now fit are admitted.
func (a *Admission) Configure(config AdmissionConfig) {
	a.mu.Lock()
	a.config = config
	a.admitLocked()
	a.mu.Unlock()
}

// Config returns the current config.
func (a *Admission) Config() AdmissionConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.config
}

// AdmissionStats is a snapshot for the panel/API.
type AdmissionStats struct {
	Running map[string]int `json:"running"`
	Queued  map[string]int `json:"queued"`
}

// Stats returns running/queued counts per lane.
func (a *Admission) Stats() AdmissionStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := AdmissionStats{Running: map[string]int{}, Queued: map[string]int{}}
	for _, lane := range []string{LaneInteractive, LaneBatch, LaneBackground} {
		stats.Running[lane] = a.running[lane]
		stats.Queued[lane] = 0
	}
	for _, waiter := range a.queue {
		stats.Queued[waiter.lane]++
	}
	return stats
}

func (a *Admission) fitsLocked(lane string) bool {
	if cap := a.config.laneCap(lane); cap > 0 && a.running[lane] >= cap {
		return false
	}
	if total := a.config.totalCap(); total > 0 && a.total >= total {
		return false
	}
	return true
}

// admitLocked grants queued waiters in priority order (interactive, then
// batch, then background; FIFO within a lane) while slots fit.
func (a *Admission) admitLocked() {
	for {
		best := -1
		for i, waiter := range a.queue {
			if !a.fitsLocked(waiter.lane) {
				continue
			}
			if best == -1 || lanePriority(waiter.lane) < lanePriority(a.queue[best].lane) {
				best = i
			}
		}
		if best == -1 {
			return
		}
		waiter := a.queue[best]
		a.queue = append(a.queue[:best], a.queue[best+1:]...)
		a.running[waiter.lane]++
		a.total++
		waiter.done = true
		close(waiter.granted)
	}
}

// Acquire waits for a slot in the lane or for ctx to expire. The returned
// release func must be called exactly once (extra calls are no-ops).
// When admission is disabled it returns immediately.
func (a *Admission) Acquire(ctx context.Context, lane string) (func(), error) {
	lane = NormalizeLane(lane)
	if ctx.Err() != nil {
		return nil, ErrAdmissionTimeout
	}
	a.mu.Lock()
	if !a.config.Enabled {
		a.mu.Unlock()
		return func() {}, nil
	}
	// Fast path only when nobody is queued ahead at higher/equal priority,
	// so a new interactive request cannot jump a queued interactive one,
	// but can pass queued background work.
	blocked := false
	for _, waiter := range a.queue {
		if lanePriority(waiter.lane) <= lanePriority(lane) {
			blocked = true
			break
		}
	}
	if !blocked && a.fitsLocked(lane) {
		a.running[lane]++
		a.total++
		a.mu.Unlock()
		return a.releaseFunc(lane), nil
	}
	waiter := &admissionWaiter{lane: lane, granted: make(chan struct{})}
	a.queue = append(a.queue, waiter)
	a.mu.Unlock()

	select {
	case <-waiter.granted:
		if ctx.Err() != nil {
			// Granted as the caller gave up; hand the slot back
			// instead of running work nobody is waiting for.
			a.release(lane)
			return nil, ErrAdmissionTimeout
		}
		return a.releaseFunc(lane), nil
	case <-ctx.Done():
		a.mu.Lock()
		if waiter.done {
			// Granted at the same moment ctx expired; hand the slot back.
			a.mu.Unlock()
			a.release(lane)
			return nil, ErrAdmissionTimeout
		}
		for i, queued := range a.queue {
			if queued == waiter {
				a.queue = append(a.queue[:i], a.queue[i+1:]...)
				break
			}
		}
		a.mu.Unlock()
		return nil, ErrAdmissionTimeout
	}
}

func (a *Admission) releaseFunc(lane string) func() {
	var once sync.Once
	return func() { once.Do(func() { a.release(lane) }) }
}

func (a *Admission) release(lane string) {
	a.mu.Lock()
	if a.running[lane] > 0 {
		a.running[lane]--
	}
	if a.total > 0 {
		a.total--
	}
	a.admitLocked()
	a.mu.Unlock()
}
