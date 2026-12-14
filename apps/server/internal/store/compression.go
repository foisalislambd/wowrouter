package store

// Per-combo compression plans and the CCR (compressed-context retrieval)
// chunk store.
//
// Plans live in one JSON row in app_settings: a global default plan plus a
// map from combo name to plan. A missing row means no plans, so the global
// Features.Compression mode keeps governing until a plan is saved.
//
// CCR chunks live in their own table, created lazily on first use (the
// migration list in store.go is not touched): original text keyed by its
// content hash, with a TTL after which retrieval reports a miss and
// CleanupExpiredCCR removes the row.

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"airoute/server/internal/assist"
)

const settingCompressionPlans = "compression_plans"

// MaxCCRChunkBytes bounds one stored CCR chunk.
const MaxCCRChunkBytes = 4 << 20

// CompressionPlans is the stored plan set: an optional global default and
// per-combo overrides, keyed by combo name.
type CompressionPlans struct {
	Default *assist.Plan           `json:"default,omitempty"`
	Combos  map[string]assist.Plan `json:"combos"`
}

// CompressionPlans returns the saved plans. A missing or unreadable row
// means no plans (the global compression mode still applies).
func (s *Store) CompressionPlans() (CompressionPlans, error) {
	out := CompressionPlans{Combos: map[string]assist.Plan{}}
	raw, err := s.setting(settingCompressionPlans)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return CompressionPlans{Combos: map[string]assist.Plan{}}, nil
	}
	if out.Combos == nil {
		out.Combos = map[string]assist.Plan{}
	}
	return out, nil
}

func (s *Store) saveCompressionPlans(plans CompressionPlans) error {
	if plans.Combos == nil {
		plans.Combos = map[string]assist.Plan{}
	}
	raw, err := json.Marshal(plans)
	if err != nil {
		return err
	}
	return s.setSetting(settingCompressionPlans, string(raw))
}

func cleanComboName(combo string) (string, error) {
	combo = strings.TrimSpace(combo)
	if len(combo) > 128 {
		return "", errString("combo name must be at most 128 characters")
	}
	for _, r := range combo {
		if r < 0x20 || r == 0x7f {
			return "", errString("combo name must not contain control characters")
		}
	}
	return combo, nil
}

// SaveCompressionPlan stores plan for one combo. An empty combo name (or
// "default") sets the global default plan.
func (s *Store) SaveCompressionPlan(combo string, plan assist.Plan) (CompressionPlans, error) {
	combo, err := cleanComboName(combo)
	if err != nil {
		return CompressionPlans{}, err
	}
	plan = plan.Normalized()
	if err := plan.Validate(); err != nil {
		return CompressionPlans{}, err
	}
	plans, err := s.CompressionPlans()
	if err != nil {
		return CompressionPlans{}, err
	}
	if combo == "" || combo == "default" {
		stored := plan
		plans.Default = &stored
	} else {
		plans.Combos[combo] = plan
	}
	if err := s.saveCompressionPlans(plans); err != nil {
		return CompressionPlans{}, err
	}
	return plans, nil
}

// DeleteCompressionPlan removes one combo's plan (or the default when
// combo is empty/"default"). Deleting a plan that does not exist is
// ErrNotFound.
func (s *Store) DeleteCompressionPlan(combo string) (CompressionPlans, error) {
	combo, err := cleanComboName(combo)
	if err != nil {
		return CompressionPlans{}, err
	}
	plans, err := s.CompressionPlans()
	if err != nil {
		return CompressionPlans{}, err
	}
	if combo == "" || combo == "default" {
		if plans.Default == nil {
			return CompressionPlans{}, ErrNotFound
		}
		plans.Default = nil
	} else {
		if _, ok := plans.Combos[combo]; !ok {
			return CompressionPlans{}, ErrNotFound
		}
		delete(plans.Combos, combo)
	}
	if err := s.saveCompressionPlans(plans); err != nil {
		return CompressionPlans{}, err
	}
	return plans, nil
}

// CompressionPlanFor resolves the plan for a combo: the combo's own plan
// when saved, otherwise the global default. The bool is false when neither
// exists, meaning the caller should fall back to Features.Compression.
func (s *Store) CompressionPlanFor(combo string) (assist.Plan, bool, error) {
	plans, err := s.CompressionPlans()
	if err != nil {
		return assist.Plan{}, false, err
	}
	combo = strings.TrimSpace(combo)
	if combo != "" && combo != "default" {
		if plan, ok := plans.Combos[combo]; ok {
			return plan, true, nil
		}
	}
	if plans.Default != nil {
		return *plans.Default, true, nil
	}
	return assist.Plan{}, false, nil
}

// --- CCR chunk store ---

// The table is created lazily, once per Store instance. A transient
// failure (e.g. a locked database) is not cached: the next call
// retries instead of CCR being broken for the process lifetime.
func (s *Store) ensureCCRTable() error {
	s.ccrMu.Lock()
	defer s.ccrMu.Unlock()
	if s.ccrReady {
		return nil
	}
	if _, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS ccr_chunks (
  hash TEXT PRIMARY KEY,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ccr_chunks_expires ON ccr_chunks(expires_at);`); err != nil {
		return err
	}
	s.ccrReady = true
	return nil
}

func validCCRHash(hash string) bool {
	if len(hash) != 32 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil && hash == strings.ToLower(hash)
}

// PutCCR stores one original chunk under its content hash with a TTL.
// Re-storing the same hash refreshes the expiry. It implements
// assist.CCRStore.
func (s *Store) PutCCR(hash, text string, ttl time.Duration) error {
	if !validCCRHash(hash) {
		return errString("ccr hash must be 32 lowercase hex characters")
	}
	if len(text) > MaxCCRChunkBytes {
		return errString("ccr chunk is too large to store")
	}
	if ttl <= 0 {
		ttl = assist.DefaultCCRTTL
	}
	if err := s.ensureCCRTable(); err != nil {
		return err
	}
	now := time.Now().UTC()
	_, err := s.db.Exec(`
INSERT INTO ccr_chunks (hash, body, created_at, expires_at) VALUES (?, ?, ?, ?)
ON CONFLICT(hash) DO UPDATE SET body = excluded.body, created_at = excluded.created_at, expires_at = excluded.expires_at`,
		hash, text, now.Format(time.RFC3339), now.Add(ttl).Format(time.RFC3339))
	return err
}

// GetCCR returns a stored chunk. A missing or expired chunk is a miss
// (expired rows are deleted on sight). It implements assist.CCRStore.
func (s *Store) GetCCR(hash string) (string, bool, error) {
	if !validCCRHash(hash) {
		return "", false, nil
	}
	if err := s.ensureCCRTable(); err != nil {
		return "", false, err
	}
	var body, expires string
	err := s.db.QueryRow(`SELECT body, expires_at FROM ccr_chunks WHERE hash = ?`, hash).Scan(&body, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	at, parseErr := time.Parse(time.RFC3339, expires)
	if parseErr != nil || !at.After(time.Now().UTC()) {
		_, _ = s.db.Exec(`DELETE FROM ccr_chunks WHERE hash = ?`, hash)
		return "", false, nil
	}
	return body, true, nil
}

// DeleteCCR removes one chunk. Removing a missing chunk is ErrNotFound.
func (s *Store) DeleteCCR(hash string) error {
	if err := s.ensureCCRTable(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM ccr_chunks WHERE hash = ?`, hash)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CleanupExpiredCCR deletes every expired chunk and reports how many.
func (s *Store) CleanupExpiredCCR(now time.Time) (int64, error) {
	if err := s.ensureCCRTable(); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`DELETE FROM ccr_chunks WHERE expires_at <= ?`, now.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CCRStats reports the live chunk count and total stored bytes.
func (s *Store) CCRStats() (count int, bytes int64, err error) {
	if err := s.ensureCCRTable(); err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(body)), 0) FROM ccr_chunks WHERE expires_at > ?`,
		time.Now().UTC().Format(time.RFC3339)).Scan(&count, &bytes)
	return count, bytes, err
}

var _ assist.CCRStore = (*Store)(nil)
