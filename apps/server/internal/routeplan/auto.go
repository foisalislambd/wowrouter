package routeplan

import (
	"math"
	"sort"
	"strings"
)

// Auto sub-strategies: rules, eco, sla-aware, nadir, decision. Each works
// as a combo strategy and as an auto/<name> profile.
//
// decision note: the repo has no reusable decision scoring to port —
// internal/httpapi/decision.go only stamps route-decision headers/logs, and
// routeplan must not import httpapi. The decision score below is therefore
// implemented here as a weighted decision matrix; the HTTP layer only needs
// to pass the profile/strategy through (ResolvePlan already does).

// Rule is one configurable routing rule, stored in a combo's config.
// A rule matches a request when every set When field matches; the first
// matching rule's Prefer ordering wins. A rule with an empty When is a
// catch-all. When no rule matches, ordering falls back to balanced.
type Rule struct {
	When   RuleWhen `json:"when"`
	Prefer string   `json:"prefer"` // cheapest | fastest | largest-context | reasoning
}

// RuleWhen matches against the request, not against a candidate, except
// MaxInputPrice which also filters candidates above it (when at least one
// candidate remains under it).
type RuleWhen struct {
	// MinContext matches when the request needs at least this many tokens
	// (RankOptions.MinContext >= MinContext).
	MinContext int `json:"minContext,omitempty"`
	// Reasoning matches when the request's reasoning need equals it.
	// A request that does not state a need matches neither true nor false.
	Reasoning *bool `json:"reasoning,omitempty"`
	// QueryContains matches case-insensitively against RankOptions.Query.
	QueryContains string `json:"queryContains,omitempty"`
	// MaxInputPrice caps candidate input price (USD per million tokens).
	MaxInputPrice *float64 `json:"maxInputPrice,omitempty"`
}

// RankOptions carries per-request facts the auto sub-strategies can use.
// Zero values mean "not stated".
type RankOptions struct {
	Query      string
	MinContext int
	Reasoning  *bool
	Rules      []Rule
	// SLABudgetMS is the sla-aware latency budget. 0 means the default.
	SLABudgetMS int
	// Simple marks a request that does not need reasoning; eco penalizes
	// reasoning models for it. When unset, eco infers simplicity from the
	// query (short and without reasoning keywords).
	Simple *bool
	// SessionID is used by the store for session affinity, not by Rank.
	SessionID string
}

const DefaultSLABudgetMS = 2000

// ValidateRule reports whether a rule's Prefer value is known.
func ValidateRule(rule Rule) bool {
	switch strings.ToLower(strings.TrimSpace(rule.Prefer)) {
	case "cheapest", "fastest", "largest-context", "reasoning":
		return true
	}
	return false
}

func (r Rule) matches(opts RankOptions) bool {
	if r.When.MinContext > 0 && opts.MinContext < r.When.MinContext {
		return false
	}
	if r.When.Reasoning != nil && (opts.Reasoning == nil || *opts.Reasoning != *r.When.Reasoning) {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(r.When.QueryContains)); q != "" &&
		!strings.Contains(strings.ToLower(opts.Query), q) {
		return false
	}
	return true
}

// CarbonProxy estimates relative energy/carbon per request. There is no
// measured carbon data in the catalog, so this is an honest proxy only:
// blended price tracks model size/serving cost, reasoning models burn more
// output tokens, and a huge context window implies a larger deployment.
// It is used for relative ordering inside eco, never reported as grams.
func CarbonProxy(item Candidate) float64 {
	proxy := BlendedPrice(item.InputPrice, item.OutputPrice)
	if item.Reasoning {
		proxy += 0.5
	}
	if item.Context > 0 {
		proxy += math.Log2(float64(item.Context)) / 100
	}
	return proxy
}

func simpleRequest(opts RankOptions) bool {
	if opts.Simple != nil {
		return *opts.Simple
	}
	if opts.Reasoning != nil {
		return !*opts.Reasoning
	}
	q := strings.ToLower(opts.Query)
	for _, word := range []string{"prove", "reason", "think step", "debug", "architect", "derive", "theorem", "complex"} {
		if strings.Contains(q, word) {
			return false
		}
	}
	return len(q) < 500
}

// RankWith is Rank with per-request options (rules, SLA budget, query).
func RankWith(profile string, items []Candidate, opts RankOptions) []Candidate {
	if len(items) == 0 {
		return []Candidate{}
	}
	profile = strings.ToLower(strings.TrimSpace(profile))
	if profile == "" {
		profile = "balanced"
	}
	out := append([]Candidate(nil), items...)
	if profile == StrategyRules {
		if rule, ok := firstMatchingRule(opts); ok {
			out = applyRuleToCandidates(rule, out)
			return out
		}
		profile = "balanced"
	}
	scores := candidateScores(profile, out, opts)
	order := sortBy(len(out), func(i, j int) bool {
		if scores[i] == scores[j] {
			return out[i].ID < out[j].ID
		}
		return scores[i] < scores[j]
	})
	ranked := make([]Candidate, len(out))
	for pos, index := range order {
		ranked[pos] = out[index]
	}
	return ranked
}

func firstMatchingRule(opts RankOptions) (Rule, bool) {
	for _, rule := range opts.Rules {
		if ValidateRule(rule) && rule.matches(opts) {
			return rule, true
		}
	}
	return Rule{}, false
}

func applyRuleToCandidates(rule Rule, items []Candidate) []Candidate {
	out := items
	if rule.When.MaxInputPrice != nil {
		var under []Candidate
		for _, item := range out {
			if item.InputPrice <= *rule.When.MaxInputPrice {
				under = append(under, item)
			}
		}
		if len(under) > 0 {
			out = under
		}
	}
	prefer := strings.ToLower(strings.TrimSpace(rule.Prefer))
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch prefer {
		case "fastest":
			if latencyOr(a.AvgLatencyMS) != latencyOr(b.AvgLatencyMS) {
				return latencyOr(a.AvgLatencyMS) < latencyOr(b.AvgLatencyMS)
			}
		case "largest-context":
			if a.Context != b.Context {
				return a.Context > b.Context
			}
		case "reasoning":
			if a.Reasoning != b.Reasoning {
				return a.Reasoning
			}
			if a.Context != b.Context {
				return a.Context > b.Context
			}
		default: // cheapest
			if BlendedPrice(a.InputPrice, a.OutputPrice) != BlendedPrice(b.InputPrice, b.OutputPrice) {
				return BlendedPrice(a.InputPrice, a.OutputPrice) < BlendedPrice(b.InputPrice, b.OutputPrice)
			}
		}
		return a.ID < b.ID
	})
	return out
}

func latencyOr(ms int) int {
	if ms <= 0 {
		return 1500
	}
	return ms
}

func candidateScores(profile string, items []Candidate, opts RankOptions) []float64 {
	n := len(items)
	cost := make([]float64, n)
	latency := make([]float64, n)
	errs := make([]float64, n)
	ctx := make([]float64, n)
	carbon := make([]float64, n)
	for i, item := range items {
		cost[i] = BlendedPrice(item.InputPrice, item.OutputPrice)
		latency[i] = float64(latencyOr(item.AvgLatencyMS))
		if item.Requests <= 0 {
			errs[i] = 0.05
		} else {
			errs[i] = float64(item.Errors) / float64(item.Requests)
		}
		ctx[i] = float64(item.Context)
		carbon[i] = CarbonProxy(item)
	}
	costN, latN, errN, ctxN, carbonN := normalize(cost), normalize(latency), normalize(errs), normalize(ctx), normalize(carbon)
	budget := opts.SLABudgetMS
	if budget <= 0 {
		budget = DefaultSLABudgetMS
	}
	simple := simpleRequest(opts)
	scores := make([]float64, n)
	for i, item := range items {
		reason := 0.0
		if item.Reasoning {
			reason = 1
		}
		switch profile {
		case "cheap":
			scores[i] = 0.85*costN[i] + 0.10*errN[i] + 0.05*latN[i]
		case "fast":
			scores[i] = 0.75*latN[i] + 0.15*errN[i] + 0.10*costN[i]
		case "coding":
			scores[i] = 0.40*(1-reason) + 0.30*(1-ctxN[i]) + 0.15*errN[i] + 0.15*costN[i]
		case StrategyEco:
			// Cost + carbon proxy + errors; reasoning is penalized only
			// for simple requests, where its extra tokens are waste.
			scores[i] = 0.45*costN[i] + 0.30*carbonN[i] + 0.15*errN[i] + 0.10*latN[i]
			if simple {
				scores[i] += 0.20 * reason
			}
		case StrategySLAAware:
			// Latency + errors dominate. Candidates over the latency
			// budget are not dropped (fallback still needs them) but
			// pushed behind every in-budget candidate by a penalty
			// proportional to the overrun, capped at 2.
			scores[i] = 0.60*math.Min(latency[i]/float64(budget), 1) + 0.30*errN[i] + 0.10*costN[i]
			if over := latency[i] - float64(budget); over > 0 {
				scores[i] += 1 + math.Min(1, over/float64(budget))
			}
		case StrategyNadir:
			// Balanced multi-objective: distance from the ideal point
			// (cheapest, fastest, no errors, largest context), plus the
			// worst single objective so a candidate that is terrible at
			// one thing cannot win on averages. The nadir point is the
			// component-wise worst (all 1s after normalization).
			parts := []float64{costN[i], latN[i], errN[i], 1 - ctxN[i]}
			sum, worst := 0.0, 0.0
			for _, part := range parts {
				sum += part * part
				if part > worst {
					worst = part
				}
			}
			scores[i] = 0.7*math.Sqrt(sum/float64(len(parts))) + 0.3*worst
		case StrategyDecision:
			// Weighted decision matrix over cost, latency, reliability,
			// context, and reasoning capability.
			scores[i] = 0.30*costN[i] + 0.25*latN[i] + 0.25*errN[i] +
				0.10*(1-ctxN[i]) + 0.10*(1-reason)
		default: // balanced
			scores[i] = 0.40*costN[i] + 0.25*latN[i] + 0.25*errN[i] + 0.10*(1-ctxN[i])
		}
	}
	return scores
}

// OrderChoicesWith is OrderChoices with per-request options. It handles the
// older latency/error/context strategies plus the auto sub-strategies,
// converting choices to candidates so combo and auto share one scoring path.
func OrderChoicesWith(strategy string, items []Choice, roll int, opts RankOptions) ([]int, error) {
	n := len(items)
	name, err := NormalizeStrategy(strategy)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, nil
	}
	switch name {
	case StrategyRandom:
		return rotate(n, roll), nil
	case StrategyStrictRandom:
		return shuffle(n, roll), nil
	case StrategyP2C:
		return powerOfTwo(n, roll, func(i int) int {
			if items[i].Latency > 0 {
				return items[i].Latency
			}
			return items[i].Used + 1
		}), nil
	case StrategyContext:
		return sortBy(n, func(i, j int) bool {
			if items[i].Context == items[j].Context {
				return i < j
			}
			return items[i].Context > items[j].Context
		}), nil
	case StrategyContextRelay:
		return rotate(n, 0), nil
	case StrategyCache, StrategyLatency:
		return sortBy(n, func(i, j int) bool {
			li, lj := latencyAt(items, i), latencyAt(items, j)
			if li == lj {
				return i < j
			}
			return li < lj
		}), nil
	case StrategyLKGP:
		return sortBy(n, func(i, j int) bool {
			if items[i].Errors == items[j].Errors {
				if items[i].Used == items[j].Used {
					return i < j
				}
				return items[i].Used < items[j].Used
			}
			return items[i].Errors < items[j].Errors
		}), nil
	case StrategyRules, StrategyEco, StrategySLAAware, StrategyNadir, StrategyDecision:
		candidates := make([]Candidate, n)
		for i, item := range items {
			// Cost is blended; split it back so BlendedPrice returns it.
			candidates[i] = Candidate{
				ID: item.ID, Reasoning: item.Reasoning, Context: item.Context,
				InputPrice: item.Cost, OutputPrice: item.Cost,
				Requests: item.Used, Errors: item.Errors, AvgLatencyMS: item.Latency,
			}
			if item.InputPrice != 0 {
				// Keep the real input price for rules maxInputPrice;
				// adjust output so the blended price stays item.Cost.
				candidates[i].InputPrice = item.InputPrice
				candidates[i].OutputPrice = (item.Cost - 0.25*item.InputPrice) / 0.75
				if candidates[i].OutputPrice < 0 {
					candidates[i].OutputPrice = 0
				}
			}
			if candidates[i].ID == "" {
				candidates[i].ID = string(rune('a' + i%26)) // stable tie-break only
			}
		}
		ranked := RankWith(name, candidates, opts)
		// Map back by identity of position: RankWith copies and may drop
		// rule-filtered candidates; dropped ones go last in saved order.
		used := make([]bool, n)
		order := make([]int, 0, n)
		for _, cand := range ranked {
			for i := range candidates {
				if !used[i] && candidates[i].ID == cand.ID {
					used[i] = true
					order = append(order, i)
					break
				}
			}
		}
		for i := 0; i < n; i++ {
			if !used[i] {
				order = append(order, i)
			}
		}
		return order, nil
	default:
		return rotate(n, 0), nil
	}
}

// orderByCostCount approximates the auto sub-strategies from the only data
// Order receives: costs and use counts (count stands in for load/latency).
func orderByCostCount(strategy string, n int, costs []float64, counts []int) []int {
	costVals := make([]float64, n)
	countVals := make([]float64, n)
	for i := 0; i < n; i++ {
		costVals[i] = costAt(costs, i)
		countVals[i] = float64(countAt(counts, i))
	}
	costN, countN := normalize(costVals), normalize(countVals)
	scores := make([]float64, n)
	for i := 0; i < n; i++ {
		switch strategy {
		case StrategyEco, StrategyRules:
			scores[i] = costN[i]
		case StrategySLAAware:
			scores[i] = 0.8*countN[i] + 0.2*costN[i]
		case StrategyNadir:
			scores[i] = math.Sqrt((costN[i]*costN[i] + countN[i]*countN[i]) / 2)
		default: // decision
			scores[i] = 0.6*costN[i] + 0.4*countN[i]
		}
	}
	return sortBy(n, func(i, j int) bool {
		if scores[i] == scores[j] {
			return i < j
		}
		return scores[i] < scores[j]
	})
}
