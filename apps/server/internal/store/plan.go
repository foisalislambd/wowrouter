package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"airoute/server/internal/catalog"
	"airoute/server/internal/routeplan"
)

const autoTryLimit = 4

// ErrNoAutoCandidates means auto was asked for before any chat model was ready.
var ErrNoAutoCandidates = errors.New("turn on a chat model before using auto")

// Plan is the ordered list of models a chat call should try. For the
// multi-model strategies (fusion, pipeline, jev) Routes keeps the saved
// order, Config carries the combo settings with StepTemplates re-aligned to
// the routes that still exist, and Synthesizer/Judge hold the resolved
// auxiliary routes when the combo names one.
type Plan struct {
	Asked       string
	Strategy    string
	Routes      []Route
	Config      ComboConfig
	Synthesizer *Route
	Judge       *Route
	// Pipeline is set for the pipeline strategy. A hop is either a model
	// route or a combo-ref (fallback/id) that runs as one black-box step.
	Pipeline []PipelineHop
	// SessionID is the effective sticky-session id, when one was given or
	// assigned from the default session pool.
	SessionID string
}

// PipelineHop is one pipeline step in saved order.
type PipelineHop struct {
	Route    Route
	ComboRef string
	Template string
	Model    bool
}

func normalizeCombo(value string) (string, error) {
	return routeplan.NormalizeStrategy(value)
}

// ResolvePlan turns a public model id into an ordered try-list.
// auto profiles (balanced/cheap/fast/coding/rules/eco/sla-aware/nadir/
// decision) are built from models that are already on.
func (s *Store) ResolvePlan(modelRef string) (Plan, error) {
	return s.ResolvePlanFor(modelRef, routeplan.RankOptions{})
}

// ResolvePlanFor is ResolvePlan with per-request facts: query/min-context/
// reasoning for the rules strategy, and SessionID (from the
// X-WowRouter-Session header or the body "user" field, see
// routeplan.SessionID) for session affinity. Capability overrides,
// STRICT_ZERO_COST, account pools, and affinity from RoutingSettings are
// applied here.
func (s *Store) ResolvePlanFor(modelRef string, opts routeplan.RankOptions) (Plan, error) {
	modelRef = strings.TrimSpace(modelRef)
	cfg, err := s.RoutingSettings()
	if err != nil {
		return Plan{}, err
	}
	session := opts.SessionID
	if session == "" && cfg.DefaultSessionPool != "" {
		if member, err := s.SelectPoolMember(cfg.DefaultSessionPool); err == nil {
			session = member
		}
	}
	opts.SessionID = session
	var plan Plan
	if profile, ok := routeplan.AutoProfile(modelRef); ok {
		plan, err = s.resolveAuto(modelRef, profile, cfg, opts)
	} else if strings.HasPrefix(modelRef, "fallback/") {
		plan, err = s.resolveCombo(modelRef, cfg, opts)
	} else {
		var route Route
		route, err = s.ResolveRoute(modelRef)
		if err == nil {
			route = applyCapabilityOverride(route, cfg)
			if cfg.EffectiveStrictZeroCost() && !zeroPriceRoute(route) {
				err = ErrStrictZeroCost
			} else {
				plan = Plan{Asked: modelRef, Strategy: routeplan.StrategyDirect, Routes: []Route{route}}
			}
		}
	}
	if err != nil {
		return Plan{}, err
	}
	plan.SessionID = session
	if cfg.SessionAffinity && session != "" && len(plan.Routes) > 0 && !routeplan.IsMultiModel(plan.Strategy) {
		affinity := s.routingState().affinity
		affinity.SetTTL(time.Duration(cfg.AffinityTTLSeconds) * time.Second)
		if sticky, ok := affinity.Get(session); ok {
			for i, route := range plan.Routes {
				if route.Model.ID == sticky && i > 0 {
					reordered := append([]Route{route}, plan.Routes[:i]...)
					plan.Routes = append(reordered, plan.Routes[i+1:]...)
					break
				}
			}
		}
		affinity.Put(session, plan.Routes[0].Model.ID)
	}
	return plan, nil
}

func (s *Store) resolveAuto(asked, profile string, cfg RoutingSettings, opts routeplan.RankOptions) (Plan, error) {
	items, err := s.chatCandidates()
	if err != nil {
		return Plan{}, err
	}
	if cfg.EffectiveStrictZeroCost() {
		zero := items[:0]
		for _, item := range items {
			if item.InputPrice == 0 && item.OutputPrice == 0 {
				zero = append(zero, item)
			}
		}
		items = zero
		if len(items) == 0 {
			return Plan{}, ErrStrictZeroCost
		}
	}
	if len(opts.Rules) == 0 {
		opts.Rules = cfg.Rules
	}
	ranked := routeplan.RankWith(profile, items, opts)
	if len(ranked) == 0 {
		return Plan{}, ErrNoAutoCandidates
	}
	if len(ranked) > autoTryLimit {
		ranked = ranked[:autoTryLimit]
	}
	routes := make([]Route, 0, len(ranked))
	for _, item := range ranked {
		route, err := s.ResolveRoute(item.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return Plan{}, err
		}
		routes = append(routes, applyCapabilityOverride(route, cfg))
	}
	if len(routes) == 0 {
		return Plan{}, ErrNoAutoCandidates
	}
	return Plan{Asked: asked, Strategy: routeplan.AutoStrategy(profile), Routes: routes}, nil
}

func (s *Store) resolveCombo(modelRef string, cfg RoutingSettings, opts routeplan.RankOptions) (Plan, error) {
	id := strings.TrimPrefix(modelRef, "fallback/")
	var strategy, configJSON string
	if err := s.db.QueryRow(`SELECT strategy, COALESCE(config_json, '') FROM fallbacks WHERE id = ?`, id).Scan(&strategy, &configJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Plan{}, ErrNotFound
		}
		return Plan{}, err
	}
	strategy, err := normalizeCombo(strategy)
	if err != nil {
		strategy = routeplan.StrategyPriority
	}
	models, weights, err := s.fallbackSteps(id)
	if err != nil {
		return Plan{}, err
	}
	config := decodeComboConfig(configJSON)
	routes := make([]Route, 0, len(models))
	hops := make([]PipelineHop, 0, len(models))
	usedWeights := make([]int, 0, len(models))
	usedTemplates := make([]string, 0, len(models))
	for i, modelID := range models {
		template := ""
		if i < len(config.StepTemplates) {
			template = config.StepTemplates[i]
		}
		if strategy == routeplan.StrategyPipeline && strings.HasPrefix(modelID, "fallback/") {
			var exists int
			err := s.db.QueryRow(`SELECT 1 FROM fallbacks WHERE id = ?`, strings.TrimPrefix(modelID, "fallback/")).Scan(&exists)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return Plan{}, err
			}
			weight := 1
			if i < len(weights) {
				weight = weights[i]
			}
			hops = append(hops, PipelineHop{ComboRef: modelID, Template: template})
			usedWeights = append(usedWeights, weight)
			usedTemplates = append(usedTemplates, template)
			continue
		}
		route, err := s.ResolveRoute(modelID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return Plan{}, err
		}
		weight := 1
		if i < len(weights) {
			weight = weights[i]
		}
		routes = append(routes, route)
		usedWeights = append(usedWeights, weight)
		usedTemplates = append(usedTemplates, template)
		if strategy == routeplan.StrategyPipeline {
			hops = append(hops, PipelineHop{Route: route, Template: template, Model: true})
		}
	}
	if len(routes) == 0 && len(hops) == 0 {
		return Plan{}, ErrFallbackEmpty
	}
	config.StepTemplates = usedTemplates
	for i := range routes {
		routes[i] = applyCapabilityOverride(routes[i], cfg)
	}
	if cfg.EffectiveStrictZeroCost() {
		if len(hops) > len(routes) {
			// Pipeline combo-ref hops cannot be price-checked here.
			return Plan{}, ErrStrictZeroCost
		}
		if routeplan.IsMultiModel(strategy) {
			// A panel/chain runs every member, so all must be zero-price.
			for _, route := range routes {
				if !zeroPriceRoute(route) {
					return Plan{}, ErrStrictZeroCost
				}
			}
		}
		zero := routes[:0]
		for _, route := range routes {
			if zeroPriceRoute(route) {
				zero = append(zero, route)
			}
		}
		routes = zero
		if len(routes) == 0 {
			return Plan{}, ErrStrictZeroCost
		}
	}
	if config.AccountPool != "" {
		pinned, err := s.pinAccountPool(routes, config.AccountPool)
		if err != nil {
			return Plan{}, err
		}
		routes = pinned
		for i := range hops {
			if !hops[i].Model {
				continue
			}
			for _, route := range routes {
				if route.Model.ID == hops[i].Route.Model.ID {
					hops[i].Route = route
					break
				}
			}
		}
	}
	plan := Plan{Asked: modelRef, Strategy: strategy, Config: config}
	if routeplan.IsMultiModel(strategy) {
		// Panel/candidate/step order is the saved order; nothing re-ranks it.
		plan.Routes = routes
		plan.Pipeline = hops
		if aux, err := s.resolveAuxRoute(config.SynthesizerModel); err != nil {
			return Plan{}, err
		} else {
			plan.Synthesizer = aux
		}
		if aux, err := s.resolveAuxRoute(config.JudgeModel); err != nil {
			return Plan{}, err
		} else {
			plan.Judge = aux
		}
		if cfg.EffectiveStrictZeroCost() {
			for _, aux := range []*Route{plan.Synthesizer, plan.Judge} {
				if aux != nil && !zeroPriceRoute(applyCapabilityOverride(*aux, cfg)) {
					return Plan{}, ErrStrictZeroCost
				}
			}
		}
		return plan, nil
	}
	order, err := s.comboOrder(id, strategy, routes, usedWeights, config, opts)
	if err != nil {
		return Plan{}, err
	}
	ordered := make([]Route, len(routes))
	for i, index := range order {
		ordered[i] = routes[index]
	}
	plan.Routes = ordered
	return plan, nil
}

// resolveAuxRoute resolves a synthesizer/judge model id. An empty id or a
// model that was removed since the combo was saved yields nil, and the
// caller falls back to a panel/candidate model instead of failing the call.
func (s *Store) resolveAuxRoute(modelID string) (*Route, error) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return nil, nil
	}
	route, err := s.ResolveRoute(modelID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &route, nil
}

// pinAccountPool selects one member of an account pool and pins each
// route to that account where the route's provider has it. Routes whose
// provider does not have the account keep their default account.
func (s *Store) pinAccountPool(routes []Route, poolName string) ([]Route, error) {
	member, err := s.SelectPoolMember(poolName)
	if err != nil {
		return nil, err
	}
	out := make([]Route, len(routes))
	for i, route := range routes {
		out[i] = route
		expanded, err := s.ExpandAccounts(route)
		if err != nil {
			return nil, err
		}
		for _, candidate := range expanded {
			if candidate.AccountID == member {
				out[i] = candidate
				break
			}
		}
	}
	return out, nil
}

func (s *Store) comboOrder(id, strategy string, routes []Route, weights []int, config ComboConfig, opts routeplan.RankOptions) ([]int, error) {
	n := len(routes)
	cursor := 0
	roll := 0
	var costs []float64
	var counts []int
	switch strategy {
	case routeplan.StrategyRoundRobin:
		start, err := s.bumpCursor("combo:"+id, n)
		if err != nil {
			return nil, err
		}
		cursor = start
	case routeplan.StrategyWeighted:
		sum := 0
		for _, weight := range weights {
			if weight < 1 {
				weight = 1
			}
			sum += weight
		}
		if sum < 1 {
			sum = 1
		}
		picked, err := rand.Int(rand.Reader, big.NewInt(int64(sum)))
		if err != nil {
			return nil, err
		}
		roll = int(picked.Int64())
	case routeplan.StrategyCost, routeplan.StrategyCostOptimized:
		costs = make([]float64, n)
		for i, route := range routes {
			costs[i] = routeplan.BlendedPrice(route.Model.InputUSDPerMillion, route.Model.OutputUSDPerMillion)
		}
	case routeplan.StrategyLeastUsed:
		ids := make([]string, n)
		for i, route := range routes {
			ids[i] = route.Model.ID
		}
		usage, err := s.requestCounts(ids)
		if err != nil {
			return nil, err
		}
		counts = make([]int, n)
		for i, modelID := range ids {
			counts[i] = usage[modelID]
		}
	case routeplan.StrategyFillFirst, routeplan.StrategyHeadroom, routeplan.StrategyResetWindow,
		routeplan.StrategyResetAware, routeplan.StrategyExpiryFirst,
		routeplan.StrategyQuotaWeighted, routeplan.StrategyQuotaShare:
		ids := make([]string, n)
		for i, route := range routes {
			ids[i] = route.Model.ID
		}
		windows, err := s.QuotaWindows(ids, time.Now())
		if err != nil {
			return nil, err
		}
		return routeplan.OrderWindows(strategy, n, windows, time.Now())
	case routeplan.StrategyP2C, routeplan.StrategyRandom, routeplan.StrategyStrictRandom,
		routeplan.StrategyContext, routeplan.StrategyContextRelay, routeplan.StrategyCache,
		routeplan.StrategyLKGP, routeplan.StrategyLatency,
		routeplan.StrategyRules, routeplan.StrategyEco, routeplan.StrategySLAAware,
		routeplan.StrategyNadir, routeplan.StrategyDecision:
		return s.choiceOrder(strategy, routes, roll, config, opts)
	}
	return routeplan.Order(strategy, n, weights, costs, counts, cursor, roll)
}

func (s *Store) choiceOrder(strategy string, routes []Route, roll int, config ComboConfig, opts routeplan.RankOptions) ([]int, error) {
	stats, err := s.modelStats()
	if err != nil {
		return nil, err
	}
	items := make([]routeplan.Choice, len(routes))
	for i, route := range routes {
		stat := stats[route.Model.ID]
		items[i] = routeplan.Choice{
			Used:       stat.requests,
			Errors:     stat.errors,
			Latency:    stat.latency,
			Context:    route.Model.ContextWindow,
			ID:         route.Model.ID,
			Cost:       routeplan.BlendedPrice(route.Model.InputUSDPerMillion, route.Model.OutputUSDPerMillion),
			InputPrice: route.Model.InputUSDPerMillion,
			Reasoning:  route.Model.Reasoning,
		}
	}
	if strategy == routeplan.StrategyRandom || strategy == routeplan.StrategyStrictRandom || strategy == routeplan.StrategyP2C {
		if roll == 0 {
			picked, err := rand.Int(rand.Reader, big.NewInt(1<<30))
			if err != nil {
				return nil, err
			}
			roll = int(picked.Int64())
		}
	}
	if len(opts.Rules) == 0 {
		opts.Rules = config.Rules
	}
	if opts.SLABudgetMS == 0 {
		opts.SLABudgetMS = config.SLABudgetMS
	}
	return routeplan.OrderChoicesWith(strategy, items, roll, opts)
}

// RankedChatModels returns ready chat models ordered for a profile.
func (s *Store) RankedChatModels(profile, query string, minContext int, reasoning *bool, limit int) ([]routeplan.Candidate, error) {
	items, err := s.chatCandidates()
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	filtered := items[:0]
	for _, item := range items {
		if minContext > 0 && item.Context < minContext {
			continue
		}
		if reasoning != nil && item.Reasoning != *reasoning {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(item.ID+" "+item.DisplayName+" "+item.Provider), query) {
			continue
		}
		filtered = append(filtered, item)
	}
	cfg, err := s.RoutingSettings()
	if err != nil {
		return nil, err
	}
	if cfg.EffectiveStrictZeroCost() {
		zero := filtered[:0]
		for _, item := range filtered {
			if item.InputPrice == 0 && item.OutputPrice == 0 {
				zero = append(zero, item)
			}
		}
		filtered = zero
	}
	ranked := routeplan.RankWith(profile, filtered, routeplan.RankOptions{Rules: cfg.Rules})
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked, nil
}

func (s *Store) chatCandidates() ([]routeplan.Candidate, error) {
	rows, err := s.db.Query(`
SELECT m.id, m.provider_slug, m.display_name, m.reasoning, m.context_window,
       m.input_usd_per_million, m.output_usd_per_million
FROM models m
JOIN providers p ON p.slug = m.provider_slug
WHERE m.active = 1 AND p.enabled = 1
  AND TRIM(p.base_url) != ''
  AND (p.api_key_cipher != '' OR p.key_optional = 1)
  AND (m.kind = '' OR m.kind = ?)
  AND p.protocol IN (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		catalog.KindChat,
		catalog.ProtocolOpenAIChat, catalog.ProtocolAnthropic, catalog.ProtocolGemini, catalog.ProtocolOllama, catalog.ProtocolCohere,
		catalog.ProtocolGitLab, catalog.ProtocolBedrock, catalog.ProtocolSAP, catalog.ProtocolClova, catalog.ProtocolCloudAgent,
		catalog.ProtocolDuck, catalog.ProtocolOAuthDevice, catalog.ProtocolSession)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []routeplan.Candidate
	for rows.Next() {
		var item routeplan.Candidate
		var reasoning int
		if err := rows.Scan(&item.ID, &item.Provider, &item.DisplayName, &reasoning, &item.Context, &item.InputPrice, &item.OutputPrice); err != nil {
			return nil, err
		}
		item.Reasoning = reasoning == 1
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return []routeplan.Candidate{}, nil
	}
	stats, err := s.modelStats()
	if err != nil {
		return nil, err
	}
	cfg, err := s.RoutingSettings()
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i] = applyCandidateOverride(items[i], cfg)
		if stat, ok := stats[items[i].ID]; ok {
			items[i].Requests = stat.requests
			items[i].Errors = stat.errors
			items[i].AvgLatencyMS = stat.latency
		}
	}
	return items, nil
}

type modelStat struct {
	requests int
	errors   int
	latency  int
}

func (s *Store) modelStats() (map[string]modelStat, error) {
	rows, err := s.db.Query(`
SELECT model_id, COUNT(*),
       COALESCE(SUM(CASE WHEN status_code >= 400 THEN 1 ELSE 0 END), 0),
       COALESCE(AVG(CASE WHEN latency_ms > 0 AND status_code < 400 THEN latency_ms END), 0)
FROM request_logs
WHERE model_id != ''
GROUP BY model_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]modelStat{}
	for rows.Next() {
		var id string
		var stat modelStat
		var requests, errors, latency float64
		if err := rows.Scan(&id, &requests, &errors, &latency); err != nil {
			return nil, err
		}
		stat.requests = int(requests)
		stat.errors = int(errors)
		stat.latency = int(latency)
		out[id] = stat
	}
	return out, rows.Err()
}

func (s *Store) requestCounts(ids []string) (map[string]int, error) {
	out := map[string]int{}
	if len(ids) == 0 {
		return out, nil
	}
	stats, err := s.modelStats()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = stats[id].requests
	}
	return out, nil
}

func (s *Store) bumpCursor(key string, n int) (int, error) {
	if n <= 1 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var raw sql.NullString
	err = tx.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	start := 0
	if raw.Valid {
		if parsed, err := strconv.Atoi(raw.String); err == nil && parsed > 0 {
			start = parsed
		}
	}
	start %= n
	next := (start + 1) % n
	if _, err := tx.Exec(`INSERT INTO app_settings (key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, strconv.Itoa(next)); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return start, nil
}
