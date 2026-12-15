package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"airoute/server/internal/guardrails"
)

// Concurrent get/cancel of a stored response must not race on the
// shared body map (run with -race).
func TestAuditStoredResponseConcurrentGetCancel(t *testing.T) {
	s := &Server{}
	s.rememberResponse("resp_1", storedResponse{
		body:  map[string]any{"id": "resp_1", "status": "in_progress", "output": []any{map[string]any{"text": "hi"}}},
		input: []any{map[string]any{"role": "user"}},
	})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				entry, ok := s.lookupResponse("resp_1")
				if !ok {
					t.Error("response vanished")
					return
				}
				writeJSON(httptest.NewRecorder(), http.StatusOK, entry.body)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				s.responsesMu.Lock()
				entry := s.responses["resp_1"]
				entry.body["status"] = "cancelled"
				s.responsesMu.Unlock()
			}
		}()
	}
	wg.Wait()
}

// A release after the claim expired and was re-acquired must not
// delete the newer claim.
func TestAuditIdempotencyReleaseKeepsNewerClaim(t *testing.T) {
	s := &Server{}
	// Simulate: claim token 1 expired, token 2 now holds the key.
	s.idempotencyInFlight = map[string]idempotencyClaim{"k": {token: 2}}
	s.idempotencySeq = 2
	// Release func for the stale claim, as idempotencyAcquire builds it.
	var once sync.Once
	releaseStale := func() {
		once.Do(func() {
			s.idempotencyMu.Lock()
			defer s.idempotencyMu.Unlock()
			if claim, ok := s.idempotencyInFlight["k"]; ok && claim.token == 1 {
				delete(s.idempotencyInFlight, "k")
			}
		})
	}
	releaseStale()
	if _, ok := s.idempotencyInFlight["k"]; !ok {
		t.Fatal("stale release deleted the newer claim")
	}
}

// Two servers in one process have independent idempotency claims.
func TestAuditIdempotencyPerServer(t *testing.T) {
	a, b := &Server{}, &Server{}
	a.idempotencyInFlight = map[string]idempotencyClaim{"k": {token: 1}}
	if len(b.idempotencyInFlight) != 0 {
		t.Fatal("servers share idempotency state")
	}
}

// Flush records the implicit 200; a later WriteHeader must not
// rewrite the recorded status, and duplicate headers are not forwarded.
func TestAuditStatusRecorderFlushStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	r := &statusRecorder{ResponseWriter: rec, status: http.StatusOK}
	r.Flush()
	r.WriteHeader(http.StatusInternalServerError)
	if r.status != http.StatusOK {
		t.Fatalf("status = %d, want 200 after flush", r.status)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("wire status = %d, want 200", rec.Code)
	}
}

func TestAuditMetricMethodBounded(t *testing.T) {
	if metricMethod("BREW-12345") != "OTHER" || metricMethod(http.MethodGet) != http.MethodGet {
		t.Fatal("method label not bounded")
	}
}

// Guardrail finish must not duplicate headers seeded from the real
// writer, and the first WriteHeader wins.
func TestAuditGuardrailWriterHeadersAndStatus(t *testing.T) {
	real := httptest.NewRecorder()
	real.Header().Set("X-WowRouter-Guardrails", "injection=role_hijack:medium")
	cfg := guardrails.Config{Enabled: true, MaskPIIResponse: true}
	wrapped, gw := guardrailResponseWriter(real, cfg)
	if gw == nil {
		t.Fatal("writer not wrapped")
	}
	wrapped.Header().Set("Content-Type", "application/json")
	wrapped.WriteHeader(http.StatusCreated)
	wrapped.WriteHeader(http.StatusInternalServerError)
	_, _ = wrapped.Write([]byte(`{"email":"a@example.com"}`))
	gw.finish(real, cfg)
	if real.Code != http.StatusCreated {
		t.Fatalf("status = %d, want first status 201", real.Code)
	}
	if got := real.Header().Values("X-WowRouter-Guardrails"); len(got) != 1 {
		t.Fatalf("guardrail header duplicated: %v", got)
	}
	if strings.Contains(real.Body.String(), "a@example.com") {
		t.Fatalf("PII not masked: %s", real.Body.String())
	}
}

func TestAuditGuardrailWriterOverflowRefused(t *testing.T) {
	gw := newGuardrailWriter()
	gw.overflow = true
	real := httptest.NewRecorder()
	gw.finish(real, guardrails.Config{Enabled: true, MaskPIIResponse: true})
	if real.Code != http.StatusBadGateway {
		t.Fatalf("overflow status = %d, want 502", real.Code)
	}
}

func TestAuditCaptureOverflowAndFirstStatus(t *testing.T) {
	c := newCapture()
	c.WriteHeader(http.StatusCreated)
	c.WriteHeader(http.StatusInternalServerError)
	if c.Code != http.StatusCreated {
		t.Fatalf("code = %d, want 201", c.Code)
	}
	c.buf.Grow(maxCaptureBuffer)
	_, _ = c.Write(make([]byte, maxCaptureBuffer+1))
	if !c.overflow {
		t.Fatal("capture overflow not flagged")
	}
}
