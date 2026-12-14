package store

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"airoute/server/internal/routeplan"
)

// Routing settings (admission lanes, session affinity, account/session
// pools, STRICT_ZERO_COST, model-capability overrides) live in one JSON
// row in app_settings. Everything is off / empty by default; a missing
// row means defaults. The panel contract is in httpapi/routing_api.go.
const settingRouting = "routing_settings"

// EnvStrictZeroCost forces STRICT_ZERO_COST on regardless of settings.
const EnvStrictZeroCost = "WOWROUTER_STRICT_ZERO_COST"

// ErrStrictZeroCost means strict zero-cost mode left no usable route.
var ErrStrictZeroCost = errors.New("strict zero-cost mode is on and no zero-price model is available")

// ErrPoolUnavailable means a pool is missing or has no healthy member.
var ErrPoolUnavailable = errors.New("pool is missing or has no healthy member")

// Pool is a named set of account ids (kind "account") or session ids
// (kind "session"). Unhealthy members are excluded from selection; for
// account pools, members that are not enabled provider accounts are also
// excluded at selection time.
type Pool struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // account | session
	Members   []string `json:"members"`
	Strategy  string   `json:"strategy"` // round-robin | least-used
	Unhealthy []string `json:"unhealthy,omitempty"`
}

// CapabilityOverride patches catalog facts for one model id. Nil fields
// leave the catalog value alone.
type CapabilityOverride struct {
	Context     *int     `json:"context,omitempty"`
	Reasoning   *bool    `json:"reasoning,omitempty"`
	InputPrice  *float64 `json:"inputPrice,omitempty"`
	OutputPrice *float64 `json:"outputPrice,omitempty"`
	Tools       *bool    `json:"tools,omitempty"`
	Vision      *bool    `json:"vision,omitempty"`
}

// RoutingSettings is the stored routing configuration.
type RoutingSettings struct {
	StrictZeroCost     bool                      `json:"strictZeroCost"`
	SessionAffinity    bool                      `json:"sessionAffinity"`
	AffinityTTLSeconds int                       `json:"affinityTtlSeconds"`
	DefaultSessionPool string                    `json:"defaultSessionPool,omitempty"`
	Admission          routeplan.AdmissionConfig `json:"admission"`
	Pools              []Pool                    `json:"pools"`
	// Rules configures the auto/rules profile (combos carry their own).
	Rules               []routeplan.Rule              `json:"rules,omitempty"`
	CapabilityOverrides map[string]CapabilityOverride `json:"capabilityOverrides"`
}

// DefaultRoutingSettings returns everything off with admission caps ready.
func DefaultRoutingSettings() RoutingSettings {
	return RoutingSettings{
		AffinityTTLSeconds:  1800,
		Admission:           routeplan.DefaultAdmissionConfig(),
		Pools:               []Pool{},
		CapabilityOverrides: map[string]CapabilityOverride{},
	}
}

// StrictZeroCostEnv reports whether the env var forces the mode on.
func StrictZeroCostEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvStrictZeroCost))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// EffectiveStrictZeroCost combines the setting and the env override.
func (c RoutingSettings) EffectiveStrictZeroCost() bool {
	return c.StrictZeroCost || StrictZeroCostEnv()
}

// RoutingSettings returns the saved routing settings (defaults if unset).
func (s *Store) RoutingSettings() (RoutingSettings, error) {
	out := DefaultRoutingSettings()
	raw, err := s.setting(settingRouting)
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return DefaultRoutingSettings(), nil
	}
	return normalizeRouting(out), nil
}

// SaveRoutingSettings validates and stores the full routing settings.
func (s *Store) SaveRoutingSettings(in RoutingSettings) (RoutingSettings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.saveRoutingSettingsLocked(in)
}

// UpdateRoutingSettings applies mut to the current settings and saves
// the result atomically with respect to other settings writers, so a
// panel save of one section (admission, pools, overrides) cannot
// clobber a concurrent save of another section.
func (s *Store) UpdateRoutingSettings(mut func(*RoutingSettings) error) (RoutingSettings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cfg, err := s.RoutingSettings()
	if err != nil {
		return cfg, err
	}
	if err := mut(&cfg); err != nil {
		return RoutingSettings{}, err
	}
	return s.saveRoutingSettingsLocked(cfg)
}

func (s *Store) saveRoutingSettingsLocked(in RoutingSettings) (RoutingSettings, error) {
	out := normalizeRouting(in)
	if err := validateRouting(out); err != nil {
		return RoutingSettings{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return RoutingSettings{}, err
	}
	if err := s.setSetting(settingRouting, string(raw)); err != nil {
		return RoutingSettings{}, err
	}
	s.routingState().affinity.SetTTL(time.Duration(out.AffinityTTLSeconds) * time.Second)
	return out, nil
}

func normalizeRouting(in RoutingSettings) RoutingSettings {
	out := in
	if out.AffinityTTLSeconds <= 0 {
		out.AffinityTTLSeconds = 1800
	}
	if out.Pools == nil {
		out.Pools = []Pool{}
	}
	if out.CapabilityOverrides == nil {
		out.CapabilityOverrides = map[string]CapabilityOverride{}
	}
	out.DefaultSessionPool = strings.TrimSpace(out.DefaultSessionPool)
	for i := range out.Pools {
		out.Pools[i].Name = strings.TrimSpace(out.Pools[i].Name)
		out.Pools[i].Kind = strings.ToLower(strings.TrimSpace(out.Pools[i].Kind))
		if strategy, ok := routeplan.NormalizePoolStrategy(out.Pools[i].Strategy); ok {
			out.Pools[i].Strategy = strategy
		}
		out.Pools[i].Members = cleanIDs(out.Pools[i].Members)
		out.Pools[i].Unhealthy = cleanIDs(out.Pools[i].Unhealthy)
	}
	return out
}

func cleanIDs(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

var poolNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func validateRouting(cfg RoutingSettings) error {
	if cfg.AffinityTTLSeconds < 10 || cfg.AffinityTTLSeconds > 7*24*3600 {
		return errString("affinityTtlSeconds must be from 10 to 604800")
	}
	adm := cfg.Admission
	for name, cap := range map[string]int{
		"interactive": adm.Interactive, "batch": adm.Batch,
		"background": adm.Background, "total": adm.Total,
	} {
		if cap < 0 || cap > 10000 {
			return errString("admission " + name + " cap must be from 0 to 10000")
		}
	}
	if adm.QueueWaitMS < 0 || adm.QueueWaitMS > 600000 {
		return errString("admission queueWaitMs must be from 0 to 600000")
	}
	seen := map[string]bool{}
	for _, pool := range cfg.Pools {
		if !poolNamePattern.MatchString(pool.Name) {
			return errString("pool name must be lowercase letters, digits, - or _: " + pool.Name)
		}
		if seen[pool.Name] {
			return errString("duplicate pool name: " + pool.Name)
		}
		seen[pool.Name] = true
		if pool.Kind != "account" && pool.Kind != "session" {
			return errString("pool kind must be account or session: " + pool.Name)
		}
		if len(pool.Members) == 0 {
			return errString("pool must have at least one member: " + pool.Name)
		}
		if _, ok := routeplan.NormalizePoolStrategy(pool.Strategy); !ok {
			return errString("pool strategy must be round-robin or least-used: " + pool.Name)
		}
	}
	if cfg.DefaultSessionPool != "" && !seen[cfg.DefaultSessionPool] {
		return errString("defaultSessionPool does not name a pool: " + cfg.DefaultSessionPool)
	}
	if len(cfg.Rules) > 50 {
		return errString("rules must have at most 50 entries")
	}
	for _, rule := range cfg.Rules {
		if !routeplan.ValidateRule(rule) {
			return errString("rules prefer must be cheapest, fastest, largest-context, or reasoning")
		}
	}
	for modelID, override := range cfg.CapabilityOverrides {
		if err := validateCapabilityOverride(modelID, override); err != nil {
			return err
		}
	}
	return nil
}

func validateCapabilityOverride(modelID string, override CapabilityOverride) error {
	if strings.TrimSpace(modelID) == "" {
		return errString("capability override model id must not be empty")
	}
	if override.Context != nil && (*override.Context < 0 || *override.Context > 100_000_000) {
		return errString("capability override context is out of range for " + modelID)
	}
	for _, price := range []*float64{override.InputPrice, override.OutputPrice} {
		if price != nil && (*price < 0 || *price > 1_000_000) {
			return errString("capability override price is out of range for " + modelID)
		}
	}
	return nil
}

// UpsertPool creates or replaces one pool by name.
func (s *Store) UpsertPool(pool Pool) (RoutingSettings, error) {
	pool.Name = strings.TrimSpace(pool.Name)
	return s.UpdateRoutingSettings(func(cfg *RoutingSettings) error {
		for i := range cfg.Pools {
			if cfg.Pools[i].Name == pool.Name {
				cfg.Pools[i] = pool
				return nil
			}
		}
		cfg.Pools = append(cfg.Pools, pool)
		return nil
	})
}

// DeletePool removes one pool. Missing pools are not an error.
func (s *Store) DeletePool(name string) (RoutingSettings, error) {
	return s.UpdateRoutingSettings(func(cfg *RoutingSettings) error {
		kept := cfg.Pools[:0]
		for _, pool := range cfg.Pools {
			if pool.Name != name {
				kept = append(kept, pool)
			}
		}
		cfg.Pools = kept
		if cfg.DefaultSessionPool == name {
			cfg.DefaultSessionPool = ""
		}
		return nil
	})
}

// SetCapabilityOverride creates or replaces the override for one model id.
func (s *Store) SetCapabilityOverride(modelID string, override CapabilityOverride) (RoutingSettings, error) {
	if err := validateCapabilityOverride(modelID, override); err != nil {
		return RoutingSettings{}, err
	}
	return s.UpdateRoutingSettings(func(cfg *RoutingSettings) error {
		cfg.CapabilityOverrides[strings.TrimSpace(modelID)] = override
		return nil
	})
}

// DeleteCapabilityOverride removes one override. Missing ids are fine.
func (s *Store) DeleteCapabilityOverride(modelID string) (RoutingSettings, error) {
	return s.UpdateRoutingSettings(func(cfg *RoutingSettings) error {
		delete(cfg.CapabilityOverrides, strings.TrimSpace(modelID))
		return nil
	})
}

// Per-store runtime state (affinity map, pool cursors/use counts),
// held on the Store so it is freed with it.
type routingRuntime struct {
	affinity *routeplan.Affinity
	mu       sync.Mutex
	cursors  map[string]int
	used     map[string]map[string]int
}

func (s *Store) routingState() *routingRuntime {
	s.routingMu.Lock()
	defer s.routingMu.Unlock()
	if s.routing == nil {
		s.routing = &routingRuntime{
			affinity: routeplan.NewAffinity(30 * time.Minute),
			cursors:  map[string]int{},
			used:     map[string]map[string]int{},
		}
	}
	return s.routing
}

// Affinity exposes the sticky-session store for this store.
func (s *Store) Affinity() *routeplan.Affinity { return s.routingState().affinity }

// NoteAffinitySuccess records the model that actually served a session.
// The HTTP layer should call this after a successful response; plan
// resolution also records its first choice so affinity works even before
// that wiring lands.
func (s *Store) NoteAffinitySuccess(session, modelID string) {
	s.routingState().affinity.Put(session, modelID)
}

func (cfg RoutingSettings) poolByName(name string) (Pool, bool) {
	for _, pool := range cfg.Pools {
		if pool.Name == name {
			return pool, true
		}
	}
	return Pool{}, false
}

// SelectPoolMember picks the next healthy member of a named pool,
// advancing round-robin / least-used state. Account-pool members that
// are not enabled provider accounts are treated as unhealthy.
func (s *Store) SelectPoolMember(name string) (string, error) {
	cfg, err := s.RoutingSettings()
	if err != nil {
		return "", err
	}
	pool, ok := cfg.poolByName(name)
	if !ok {
		return "", ErrPoolUnavailable
	}
	unhealthy := map[string]bool{}
	for _, id := range pool.Unhealthy {
		unhealthy[id] = true
	}
	state := s.routingState()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.used[name] == nil {
		state.used[name] = map[string]int{}
	}
	members := make([]routeplan.PoolMember, len(pool.Members))
	for i, id := range pool.Members {
		healthy := !unhealthy[id]
		if healthy && pool.Kind == "account" {
			healthy = s.accountEnabled(id)
		}
		members[i] = routeplan.PoolMember{ID: id, Healthy: healthy, Used: state.used[name][id]}
	}
	index, next, ok := routeplan.SelectPoolMember(members, pool.Strategy, state.cursors[name])
	if !ok {
		return "", ErrPoolUnavailable
	}
	state.cursors[name] = next
	state.used[name][members[index].ID]++
	return members[index].ID, nil
}

func (s *Store) accountEnabled(id string) bool {
	var enabled int
	err := s.db.QueryRow(`SELECT enabled FROM provider_accounts WHERE id = ?`, id).Scan(&enabled)
	return err == nil && enabled == 1
}

// applyCapabilityOverride patches a route's model facts from settings.
func applyCapabilityOverride(route Route, cfg RoutingSettings) Route {
	override, ok := cfg.CapabilityOverrides[route.Model.ID]
	if !ok {
		return route
	}
	if override.Context != nil {
		route.Model.ContextWindow = *override.Context
	}
	if override.Reasoning != nil {
		route.Model.Reasoning = *override.Reasoning
	}
	if override.InputPrice != nil {
		route.Model.InputUSDPerMillion = *override.InputPrice
	}
	if override.OutputPrice != nil {
		route.Model.OutputUSDPerMillion = *override.OutputPrice
	}
	return route
}

func applyCandidateOverride(item routeplan.Candidate, cfg RoutingSettings) routeplan.Candidate {
	override, ok := cfg.CapabilityOverrides[item.ID]
	if !ok {
		return item
	}
	if override.Context != nil {
		item.Context = *override.Context
	}
	if override.Reasoning != nil {
		item.Reasoning = *override.Reasoning
	}
	if override.InputPrice != nil {
		item.InputPrice = *override.InputPrice
	}
	if override.OutputPrice != nil {
		item.OutputPrice = *override.OutputPrice
	}
	if override.Tools != nil {
		item.Tools = *override.Tools
	}
	if override.Vision != nil {
		item.Vision = *override.Vision
	}
	return item
}

func zeroPriceRoute(route Route) bool {
	return route.Model.InputUSDPerMillion == 0 && route.Model.OutputUSDPerMillion == 0
}
