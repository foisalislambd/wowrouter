package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Per-key access control (OmniRoute parity): scopes, model/provider
// allow-lists, RPM/TPM rate limits, expiry, and reusable key templates,
// alongside the existing monthly budget. Empty scopes/allow-lists mean
// unrestricted, so keys created before this feature keep working.

var (
	ErrKeyExpired            = errors.New("this API key has expired")
	ErrKeyScope              = errors.New("this API key does not have the required scope")
	ErrKeyModelNotAllowed    = errors.New("this API key is not allowed to use that model")
	ErrKeyProviderNotAllowed = errors.New("this API key is not allowed to use that provider")
	ErrKeyRateLimit          = errors.New("this API key has reached its rate limit")
)

// KeyScopes are the scopes a router key can be limited to.
var KeyScopes = []string{"chat", "embeddings", "media", "audio", "models", "files", "mcp", "batches"}

// KeyPolicy is the access-control policy stored on a router key or template.
type KeyPolicy struct {
	Scopes           []string `json:"scopes"`
	AllowedModels    []string `json:"allowedModels"`
	AllowedProviders []string `json:"allowedProviders"`
	RPMLimit         *int     `json:"rpmLimit"`
	TPMLimit         *int     `json:"tpmLimit"`
	ExpiresAt        *string  `json:"expiresAt"`
	MonthlyBudgetUSD *float64 `json:"monthlyBudgetUsd"`
}

// KeyTemplate is a named, reusable KeyPolicy.
type KeyTemplate struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Policy    KeyPolicy `json:"policy"`
	CreatedAt string    `json:"createdAt"`
}

func normalizeList(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// NormalizeKeyPolicy validates and canonicalizes a policy.
func NormalizeKeyPolicy(p KeyPolicy) (KeyPolicy, error) {
	p.Scopes = normalizeList(p.Scopes)
	p.AllowedModels = normalizeList(p.AllowedModels)
	p.AllowedProviders = normalizeList(p.AllowedProviders)
	valid := map[string]bool{}
	for _, s := range KeyScopes {
		valid[s] = true
	}
	for _, s := range p.Scopes {
		if !valid[s] {
			return KeyPolicy{}, errString(fmt.Sprintf("unknown scope %q (valid: %s)", s, strings.Join(KeyScopes, ", ")))
		}
	}
	if p.RPMLimit != nil && *p.RPMLimit <= 0 {
		return KeyPolicy{}, errString("rpmLimit must be greater than zero")
	}
	if p.TPMLimit != nil && *p.TPMLimit <= 0 {
		return KeyPolicy{}, errString("tpmLimit must be greater than zero")
	}
	if p.MonthlyBudgetUSD != nil && *p.MonthlyBudgetUSD <= 0 {
		return KeyPolicy{}, errString("monthly budget must be greater than zero")
	}
	if p.ExpiresAt != nil {
		raw := strings.TrimSpace(*p.ExpiresAt)
		if raw == "" {
			p.ExpiresAt = nil
		} else {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return KeyPolicy{}, errString("expiresAt must be an RFC3339 timestamp")
			}
			v := t.UTC().Format(time.RFC3339)
			p.ExpiresAt = &v
		}
	}
	return p, nil
}

func joinList(in []string) string { return strings.Join(in, ",") }

func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	return normalizeList(strings.Split(raw, ","))
}

func policyArgs(p KeyPolicy) (scopes, models, providers string, rpm, tpm, expires, budget any) {
	scopes, models, providers = joinList(p.Scopes), joinList(p.AllowedModels), joinList(p.AllowedProviders)
	if p.RPMLimit != nil {
		rpm = *p.RPMLimit
	}
	if p.TPMLimit != nil {
		tpm = *p.TPMLimit
	}
	if p.ExpiresAt != nil {
		expires = *p.ExpiresAt
	}
	if p.MonthlyBudgetUSD != nil {
		budget = *p.MonthlyBudgetUSD
	}
	return
}

// KeyPolicyFor returns the stored policy for a key.
func (s *Store) KeyPolicyFor(keyID string) (KeyPolicy, error) {
	if keyID == "" {
		return KeyPolicy{Scopes: []string{}, AllowedModels: []string{}, AllowedProviders: []string{}}, nil
	}
	var scopes, models, providers string
	var rpm, tpm sql.NullInt64
	var expires sql.NullString
	var budget sql.NullFloat64
	err := s.db.QueryRow(`SELECT scopes, allowed_models, allowed_providers, rpm_limit, tpm_limit, expires_at, monthly_budget_usd FROM router_keys WHERE id = ?`, keyID).
		Scan(&scopes, &models, &providers, &rpm, &tpm, &expires, &budget)
	if errors.Is(err, sql.ErrNoRows) {
		return KeyPolicy{}, ErrNotFound
	}
	if err != nil {
		return KeyPolicy{}, err
	}
	p := KeyPolicy{Scopes: splitList(scopes), AllowedModels: splitList(models), AllowedProviders: splitList(providers)}
	if rpm.Valid {
		v := int(rpm.Int64)
		p.RPMLimit = &v
	}
	if tpm.Valid {
		v := int(tpm.Int64)
		p.TPMLimit = &v
	}
	if expires.Valid && expires.String != "" {
		v := expires.String
		p.ExpiresAt = &v
	}
	if budget.Valid {
		v := budget.Float64
		p.MonthlyBudgetUSD = &v
	}
	return p, nil
}

func (p KeyPolicy) Expired(now time.Time) bool {
	if p.ExpiresAt == nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, *p.ExpiresAt)
	return err == nil && !now.Before(t)
}

// HasScope reports whether the policy permits a scope (empty = all).
func (p KeyPolicy) HasScope(scope string) bool {
	if len(p.Scopes) == 0 {
		return true
	}
	for _, s := range p.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// ModelAllowed matches exact ids, "*" and prefix wildcards like "openai/*".
func (p KeyPolicy) ModelAllowed(model string) bool {
	if len(p.AllowedModels) == 0 {
		return true
	}
	for _, pattern := range p.AllowedModels {
		if pattern == "*" || pattern == model {
			return true
		}
		if strings.HasSuffix(pattern, "/*") && strings.HasPrefix(model, strings.TrimSuffix(pattern, "*")) {
			return true
		}
	}
	return false
}

// ProviderAllowed matches exact provider slugs or "*".
func (p KeyPolicy) ProviderAllowed(slug string) bool {
	if len(p.AllowedProviders) == 0 {
		return true
	}
	for _, pattern := range p.AllowedProviders {
		if pattern == "*" || pattern == slug {
			return true
		}
	}
	return false
}

// CheckKeyScope enforces expiry + scope for an authenticated key.
func (s *Store) CheckKeyScope(keyID, scope string) error {
	if keyID == "" {
		return nil
	}
	p, err := s.KeyPolicyFor(keyID)
	if err != nil {
		return err
	}
	if p.Expired(time.Now()) {
		return ErrKeyExpired
	}
	if scope != "" && !p.HasScope(scope) {
		return fmt.Errorf("%w: %s", ErrKeyScope, scope)
	}
	return nil
}

// rateReservations counts admitted requests in the trailing minute per
// key, in memory. Counting only completed request_logs let a parallel
// burst all pass before any of them finished and logged.
var rateReservations = struct {
	sync.Mutex
	hits map[string][]time.Time
}{hits: map[string][]time.Time{}}

func reserveRateSlot(storeKey, keyID string, limit, logged int, now time.Time) bool {
	rateReservations.Lock()
	defer rateReservations.Unlock()
	id := storeKey + "|" + keyID
	cut := now.Add(-time.Minute)
	kept := rateReservations.hits[id][:0]
	for _, at := range rateReservations.hits[id] {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	// Completed logs cover restarts; reservations cover in-flight
	// bursts. The same request appears in both once it logs, so take
	// the max rather than the sum.
	effective := len(kept)
	if logged > effective {
		effective = logged
	}
	if effective >= limit {
		rateReservations.hits[id] = kept
		return false
	}
	rateReservations.hits[id] = append(kept, now)
	return true
}

// RejectIfKeyRateLimited enforces per-key RPM/TPM over the trailing
// minute. RPM counts reservations made at admission time (so parallel
// bursts cannot all slip through before logging) reconciled with
// completed request_logs; TPM counts logged tokens.
func (s *Store) RejectIfKeyRateLimited(keyID string) error {
	if keyID == "" {
		return nil
	}
	p, err := s.KeyPolicyFor(keyID)
	if err != nil {
		return err
	}
	if p.RPMLimit == nil && p.TPMLimit == nil {
		return nil
	}
	since := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	var requests, tokens int
	err = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(prompt_tokens + completion_tokens), 0)
FROM request_logs WHERE router_key_id = ? AND created_at >= ?`, keyID, since).Scan(&requests, &tokens)
	if err != nil {
		return err
	}
	if p.TPMLimit != nil && tokens >= *p.TPMLimit {
		return fmt.Errorf("%w: %d tokens per minute", ErrKeyRateLimit, *p.TPMLimit)
	}
	if p.RPMLimit != nil {
		if !reserveRateSlot(fmt.Sprintf("%p", s.db), keyID, *p.RPMLimit, requests, time.Now()) {
			return fmt.Errorf("%w: %d requests per minute", ErrKeyRateLimit, *p.RPMLimit)
		}
	}
	return nil
}

// CreateRouterKeyWithPolicy creates a key, optionally seeded from a template.
// Explicit policy fields win over template fields.
func (s *Store) CreateRouterKeyWithPolicy(name string, policy KeyPolicy, templateID string) (CreatedKey, error) {
	if templateID != "" {
		tpl, err := s.GetKeyTemplate(templateID)
		if err != nil {
			return CreatedKey{}, err
		}
		policy = mergePolicy(tpl.Policy, policy)
	}
	policy, err := NormalizeKeyPolicy(policy)
	if err != nil {
		return CreatedKey{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Default"
	}
	raw := make([]byte, 32)
	idRaw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return CreatedKey{}, err
	}
	if _, err := rand.Read(idRaw); err != nil {
		return CreatedKey{}, err
	}
	secretValue := "sk-airoute-" + hex.EncodeToString(raw)
	id := hex.EncodeToString(idRaw)
	now := time.Now().UTC().Format(time.RFC3339)
	prefix := secretValue[:16] + "…"
	scopes, models, providers, rpm, tpm, expires, budget := policyArgs(policy)
	_, err = s.db.Exec(`INSERT INTO router_keys (id, name, key_hash, key_prefix, created_at, monthly_budget_usd, scopes, allowed_models, allowed_providers, rpm_limit, tpm_limit, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, hashKey(secretValue), prefix, now, budget, scopes, models, providers, rpm, tpm, expires)
	if err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{
		RouterKey: RouterKey{ID: id, Name: name, Prefix: prefix, CreatedAt: now, KeyPolicy: policy},
		Secret:    secretValue,
	}, nil
}

func mergePolicy(base, override KeyPolicy) KeyPolicy {
	out := base
	if len(override.Scopes) > 0 {
		out.Scopes = override.Scopes
	}
	if len(override.AllowedModels) > 0 {
		out.AllowedModels = override.AllowedModels
	}
	if len(override.AllowedProviders) > 0 {
		out.AllowedProviders = override.AllowedProviders
	}
	if override.RPMLimit != nil {
		out.RPMLimit = override.RPMLimit
	}
	if override.TPMLimit != nil {
		out.TPMLimit = override.TPMLimit
	}
	if override.ExpiresAt != nil {
		out.ExpiresAt = override.ExpiresAt
	}
	if override.MonthlyBudgetUSD != nil {
		out.MonthlyBudgetUSD = override.MonthlyBudgetUSD
	}
	return out
}

// UpdateRouterKey replaces a key's name (when non-empty) and full policy.
func (s *Store) UpdateRouterKey(id, name string, policy KeyPolicy) (RouterKey, error) {
	policy, err := NormalizeKeyPolicy(policy)
	if err != nil {
		return RouterKey{}, err
	}
	scopes, models, providers, rpm, tpm, expires, budget := policyArgs(policy)
	res, err := s.db.Exec(`UPDATE router_keys SET
  name = CASE WHEN ? <> '' THEN ? ELSE name END,
  monthly_budget_usd = ?, scopes = ?, allowed_models = ?, allowed_providers = ?,
  rpm_limit = ?, tpm_limit = ?, expires_at = ?
WHERE id = ?`, strings.TrimSpace(name), strings.TrimSpace(name), budget, scopes, models, providers, rpm, tpm, expires, id)
	if err != nil {
		return RouterKey{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return RouterKey{}, ErrNotFound
	}
	keys, err := s.ListRouterKeys()
	if err != nil {
		return RouterKey{}, err
	}
	for _, k := range keys {
		if k.ID == id {
			return k, nil
		}
	}
	return RouterKey{}, ErrNotFound
}

// --- Key templates ---

func (s *Store) CreateKeyTemplate(name string, policy KeyPolicy) (KeyTemplate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return KeyTemplate{}, errString("template name is required")
	}
	policy, err := NormalizeKeyPolicy(policy)
	if err != nil {
		return KeyTemplate{}, err
	}
	idRaw := make([]byte, 8)
	if _, err := rand.Read(idRaw); err != nil {
		return KeyTemplate{}, err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return KeyTemplate{}, err
	}
	tpl := KeyTemplate{ID: hex.EncodeToString(idRaw), Name: name, Policy: policy, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	_, err = s.db.Exec(`INSERT INTO key_templates (id, name, policy_json, created_at) VALUES (?, ?, ?, ?)`,
		tpl.ID, tpl.Name, string(raw), tpl.CreatedAt)
	return tpl, err
}

func (s *Store) ListKeyTemplates() ([]KeyTemplate, error) {
	rows, err := s.db.Query(`SELECT id, name, policy_json, created_at FROM key_templates ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KeyTemplate{}
	for rows.Next() {
		var tpl KeyTemplate
		var raw string
		if err := rows.Scan(&tpl.ID, &tpl.Name, &raw, &tpl.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &tpl.Policy)
		tpl.Policy.Scopes = normalizeList(tpl.Policy.Scopes)
		tpl.Policy.AllowedModels = normalizeList(tpl.Policy.AllowedModels)
		tpl.Policy.AllowedProviders = normalizeList(tpl.Policy.AllowedProviders)
		out = append(out, tpl)
	}
	return out, rows.Err()
}

func (s *Store) GetKeyTemplate(id string) (KeyTemplate, error) {
	var tpl KeyTemplate
	var raw string
	err := s.db.QueryRow(`SELECT id, name, policy_json, created_at FROM key_templates WHERE id = ?`, id).
		Scan(&tpl.ID, &tpl.Name, &raw, &tpl.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return KeyTemplate{}, ErrNotFound
	}
	if err != nil {
		return KeyTemplate{}, err
	}
	_ = json.Unmarshal([]byte(raw), &tpl.Policy)
	return tpl, nil
}

func (s *Store) DeleteKeyTemplate(id string) error {
	res, err := s.db.Exec(`DELETE FROM key_templates WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
