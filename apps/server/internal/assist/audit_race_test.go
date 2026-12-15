package assist

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type auditMemCCRStore struct {
	mu   sync.Mutex
	data map[string]string
}

func (s *auditMemCCRStore) PutCCR(hash, text string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[hash] = text
	return nil
}

func (s *auditMemCCRStore) GetCCR(hash string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, ok := s.data[hash]
	return text, ok, nil
}

// The explicit store passed to ApplyPlanCheckedWith receives the
// chunks, even when the process-global registry is empty (or points
// at another server's store).
func TestAuditCCRScopedStore(t *testing.T) {
	store := &auditMemCCRStore{data: map[string]string{}}
	SetCCRStore(nil)
	defer SetCCRStore(nil)
	long := strings.Repeat("the quick brown fox jumps over the lazy dog. ", 120)
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"` + long + `"}]}`)
	_, report := ApplyPlanCheckedWith(context.Background(), body, Plan{CCR: true}, store)
	if len(report.CCRRefs) != 1 {
		t.Fatalf("ccr refs = %v warnings=%v", report.CCRRefs, report.Warnings)
	}
	store.mu.Lock()
	_, ok := store.data[report.CCRRefs[0]]
	store.mu.Unlock()
	if !ok {
		t.Fatal("chunk not stored in the explicit store")
	}
}

// SetDataDir racing Status/modelDir reads (run with -race).
func TestAuditSetDataDirConcurrentWithStatus(t *testing.T) {
	defer SetDataDir("")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				SetDataDir(t.TempDir())
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = Shared().Status("llmlingua")
				_ = Shared().Download("llmlingua")
			}
		}()
	}
	wg.Wait()
}
