package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MCP parity backing store: CCR blocks, budget guard, resilience profile,
// and pricing sync. CCR (compressed-context reference) blocks are
// caller-owned text stored durably in SQLite with a TTL, mirroring
// OmniRoute's CCR lifecycle tools. Limits match OmniRoute: 2 MiB per
// block. Budget guard and resilience profile live as JSON in app_settings.

const (
	CCRMaxBlockBytes = 2 << 20
	CCRMaxBlocks     = 1000
)

type CCRBlock struct {
	ID        string `json:"id"`
	Ref       string `json:"ref"`
	Owner     string `json:"-"`
	Content   string `json:"content,omitempty"`
	Bytes     int    `json:"bytes"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

func (s *Store) ensureCCR() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS ccr_blocks (
  id TEXT PRIMARY KEY,
  owner TEXT NOT NULL,
  content TEXT NOT NULL,
  bytes INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_ccr_owner ON ccr_blocks(owner, created_at);`)
	return err
}

func (s *Store) CCRPut(owner, content string, ttl time.Duration) (CCRBlock, error) {
	if len(content) == 0 {
		return CCRBlock{}, errString("ccr content is empty")
	}
	if len(content) > CCRMaxBlockBytes {
		return CCRBlock{}, errString("ccr block exceeds the 2 MiB limit")
	}
	if err := s.ensureCCR(); err != nil {
		return CCRBlock{}, err
	}
	if err := s.ccrPurgeExpired(); err != nil {
		return CCRBlock{}, err
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ccr_blocks WHERE owner = ?`, owner).Scan(&count); err != nil {
		return CCRBlock{}, err
	}
	if count >= CCRMaxBlocks {
		return CCRBlock{}, errString("ccr store is full for this caller; delete blocks first")
	}
	id, err := newID()
	if err != nil {
		return CCRBlock{}, err
	}
	now := time.Now().UTC()
	expires := ""
	if ttl > 0 {
		expires = now.Add(ttl).Format(time.RFC3339)
	}
	block := CCRBlock{ID: id, Ref: "ccr://" + id, Owner: owner, Bytes: len(content),
		CreatedAt: now.Format(time.RFC3339), ExpiresAt: expires}
	_, err = s.db.Exec(`INSERT INTO ccr_blocks (id, owner, content, bytes, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, owner, content, len(content), block.CreatedAt, expires)
	return block, err
}

func (s *Store) ccrPurgeExpired() error {
	_, err := s.db.Exec(`DELETE FROM ccr_blocks WHERE expires_at != '' AND expires_at <= ?`,
		time.Now().UTC().Format(time.RFC3339))
	return err
}

func ccrID(ref string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "ccr://"))
}

// CCRGet returns one caller-owned block with content. Another caller's
// block is reported as not found.
func (s *Store) CCRGet(owner, ref string) (CCRBlock, error) {
	if err := s.ensureCCR(); err != nil {
		return CCRBlock{}, err
	}
	_ = s.ccrPurgeExpired()
	var block CCRBlock
	err := s.db.QueryRow(`SELECT id, owner, content, bytes, created_at, expires_at FROM ccr_blocks WHERE id = ? AND owner = ?`,
		ccrID(ref), owner).Scan(&block.ID, &block.Owner, &block.Content, &block.Bytes, &block.CreatedAt, &block.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CCRBlock{}, errString("ccr block not found")
	}
	block.Ref = "ccr://" + block.ID
	return block, err
}

func (s *Store) CCRList(owner string, limit, offset int) ([]CCRBlock, int, error) {
	if err := s.ensureCCR(); err != nil {
		return nil, 0, err
	}
	_ = s.ccrPurgeExpired()
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ccr_blocks WHERE owner = ?`, owner).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT id, bytes, created_at, expires_at FROM ccr_blocks WHERE owner = ? ORDER BY created_at DESC LIMIT ? OFFSET ?`,
		owner, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []CCRBlock{}
	for rows.Next() {
		var block CCRBlock
		if err := rows.Scan(&block.ID, &block.Bytes, &block.CreatedAt, &block.ExpiresAt); err != nil {
			return nil, 0, err
		}
		block.Ref = "ccr://" + block.ID
		out = append(out, block)
	}
	return out, total, rows.Err()
}

func (s *Store) CCRDelete(owner, ref string) error {
	if err := s.ensureCCR(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM ccr_blocks WHERE id = ? AND owner = ?`, ccrID(ref), owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errString("ccr block not found")
	}
	return nil
}

type CCRStats struct {
	Blocks        int `json:"blocks"`
	Bytes         int `json:"bytes"`
	MaxBlockBytes int `json:"maxBlockBytes"`
	MaxBlocks     int `json:"maxBlocks"`
}

// CCRBlockStats reports MCP CCR block usage for one owner. (The
// compression chunk store's CCRStats in compression.go is separate.)
func (s *Store) CCRBlockStats(owner string) (CCRStats, error) {
	if err := s.ensureCCR(); err != nil {
		return CCRStats{}, err
	}
	_ = s.ccrPurgeExpired()
	stats := CCRStats{MaxBlockBytes: CCRMaxBlockBytes, MaxBlocks: CCRMaxBlocks}
	err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(bytes), 0) FROM ccr_blocks WHERE owner = ?`, owner).
		Scan(&stats.Blocks, &stats.Bytes)
	return stats, err
}

// BudgetGuard is the MCP session budget: a spend limit with an action
// (alert, degrade, block) once today's cost crosses it.
type BudgetGuard struct {
	LimitUSD float64 `json:"limitUsd"`
	Action   string  `json:"action"` // alert | degrade | block
	Window   string  `json:"window"` // day
}

func (s *Store) BudgetGuard() (BudgetGuard, error) {
	raw, err := s.setting("mcp_budget_guard")
	if err != nil || raw == "" {
		return BudgetGuard{Action: "alert", Window: "day"}, err
	}
	var out BudgetGuard
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return BudgetGuard{}, err
	}
	return out, nil
}

func (s *Store) SaveBudgetGuard(in BudgetGuard) (BudgetGuard, error) {
	if in.LimitUSD < 0 {
		return BudgetGuard{}, errString("budget guard limitUsd must not be negative")
	}
	switch in.Action {
	case "", "alert":
		in.Action = "alert"
	case "degrade", "block":
	default:
		return BudgetGuard{}, errString("budget guard action must be alert, degrade, or block")
	}
	if in.Window == "" {
		in.Window = "day"
	}
	if in.Window != "day" {
		return BudgetGuard{}, errString("budget guard window must be day")
	}
	raw, _ := json.Marshal(in)
	if err := s.setSetting("mcp_budget_guard", string(raw)); err != nil {
		return BudgetGuard{}, err
	}
	return in, nil
}

// ResilienceProfile is a named preset. Applying one also sets the guard
// RPM limit so the preset has a real effect on routing today.
type ResilienceProfile struct {
	Profile string `json:"profile"` // conservative | balanced | aggressive
	RPM     int    `json:"rpm"`
}

func (s *Store) ResilienceProfile() (ResilienceProfile, error) {
	raw, err := s.setting("mcp_resilience_profile")
	if err != nil || raw == "" {
		return ResilienceProfile{Profile: "balanced"}, err
	}
	var out ResilienceProfile
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return ResilienceProfile{}, err
	}
	return out, nil
}

func (s *Store) SaveResilienceProfile(profile string) (ResilienceProfile, error) {
	rpm := map[string]int{"conservative": 60, "balanced": 300, "aggressive": 600}
	limit, ok := rpm[strings.ToLower(strings.TrimSpace(profile))]
	if !ok {
		return ResilienceProfile{}, errString("resilience profile must be conservative, balanced, or aggressive")
	}
	out := ResilienceProfile{Profile: strings.ToLower(strings.TrimSpace(profile)), RPM: limit}
	guards, err := s.Guards()
	if err != nil {
		return ResilienceProfile{}, err
	}
	guards.RPM = limit
	if _, err := s.SaveGuards(guards); err != nil {
		return ResilienceProfile{}, err
	}
	raw, _ := json.Marshal(out)
	if err := s.setSetting("mcp_resilience_profile", string(raw)); err != nil {
		return ResilienceProfile{}, err
	}
	return out, nil
}

// ApplyPricing updates model prices (USD per million tokens) for rows whose
// upstream id matches a key. It returns how many rows changed. With
// dryRun it only counts matches.
func (s *Store) ApplyPricing(prices map[string][2]float64, dryRun bool) (int, error) {
	changed := 0
	for upstream, price := range prices {
		if price[0] < 0 || price[1] < 0 {
			continue
		}
		if dryRun {
			var n int
			if err := s.db.QueryRow(`SELECT COUNT(*) FROM models WHERE upstream_id = ?`, upstream).Scan(&n); err != nil {
				return changed, err
			}
			changed += n
			continue
		}
		res, err := s.db.Exec(`UPDATE models SET input_usd_per_million = ?, output_usd_per_million = ? WHERE upstream_id = ?`,
			price[0], price[1], upstream)
		if err != nil {
			return changed, err
		}
		n, _ := res.RowsAffected()
		changed += int(n)
	}
	return changed, nil
}

// PanelSessionCount reports live panel sessions for pool/session views.
func (s *Store) PanelSessionCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM panel_sessions`).Scan(&n)
	return n, err
}
