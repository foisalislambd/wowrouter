// Package routeplan orders chat targets. The rules are local to WowRouter:
// a combo picks an order, and auto ranks models you have already turned on.
package routeplan

import (
	"sort"
	"strings"
)

const (
	StrategyPriority      = "priority"
	StrategyRoundRobin    = "round-robin"
	StrategyWeighted      = "weighted"
	StrategyCost          = "cost"
	StrategyLeastUsed     = "least-used"
	StrategyFillFirst     = "fill-first"
	StrategyHeadroom      = "headroom"
	StrategyResetWindow   = "reset-window"
	StrategyQuotaWeighted = "quota-weighted"
	StrategyQuotaShare    = "quota-share"
	StrategyDirect        = "direct"
	StrategyP2C           = "p2c"
	StrategyRandom        = "random"
	StrategyStrictRandom  = "strict-random"
	StrategyCostOptimized = "cost-optimized"
	StrategyResetAware    = "reset-aware"
	StrategyExpiryFirst   = "expiry-first"
	StrategyContext       = "context-optimized"
	StrategyContextRelay  = "context-relay"
	StrategyCache         = "cache-optimized"
	StrategyLKGP          = "lkgp"
	StrategyLatency       = "latency"
	StrategyFusion        = "fusion"
	StrategyPipeline      = "pipeline"
	StrategyJev           = "jev"
	// StrategyJudge is the parallel candidate-and-score mode. Jev itself
	// follows OmniRoute: a System One chooser, then attempts in preference order.
	StrategyJudge = "judge"
	// Auto sub-strategies, usable both as combo strategies and as
	// auto/<name> profiles. Scoring lives in auto.go.
	StrategyRules    = "rules"
	StrategyEco      = "eco"
	StrategySLAAware = "sla-aware"
	StrategyNadir    = "nadir"
	StrategyDecision = "decision"
)

// Window is what we know about one target's quota. Remaining -1 means the provider did not say.
type Window struct {
	Remaining     int
	Limit         int
	ResetUnix     int64
	CooldownUntil int64
	Used          int
	Share         int
}

// Candidate is one chat model the ranker can see. Prices are USD per million tokens.
type Candidate struct {
	ID           string
	Provider     string
	DisplayName  string
	Reasoning    bool
	Context      int
	InputPrice   float64
	OutputPrice  float64
	Requests     int
	Errors       int
	AvgLatencyMS int
	// Tools and Vision come from model-capability overrides; the catalog
	// does not carry them yet, so they are false unless overridden.
	Tools  bool
	Vision bool
}

// Filter narrows a model list. Zero values mean "no limit".
type Filter struct {
	Query      string
	Kind       string
	MinContext int
	Reasoning  *bool
}

// BlendedPrice weights output higher than input, which matches typical chat traffic.
func BlendedPrice(input, output float64) float64 {
	return input*0.25 + output*0.75
}

// NormalizeStrategy accepts the combo strategies the panel offers.
func NormalizeStrategy(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", StrategyPriority:
		return StrategyPriority, nil
	case StrategyRoundRobin, StrategyWeighted, StrategyCost, StrategyLeastUsed,
		StrategyFillFirst, StrategyHeadroom, StrategyResetWindow, StrategyQuotaWeighted, StrategyQuotaShare,
		StrategyP2C, StrategyRandom, StrategyStrictRandom, StrategyCostOptimized, StrategyResetAware,
		StrategyExpiryFirst, StrategyContext, StrategyContextRelay, StrategyCache, StrategyLKGP, StrategyLatency, StrategyFusion, StrategyPipeline, StrategyJev, StrategyJudge,
		StrategyRules, StrategyEco, StrategySLAAware, StrategyNadir, StrategyDecision:
		return strings.ToLower(strings.TrimSpace(value)), nil
	default:
		return "", errStrategy
	}
}

// AutoProfile reports which auto preset a public model id names.
func AutoProfile(model string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "auto", "auto/balanced":
		return "balanced", true
	case "auto/cheap":
		return "cheap", true
	case "auto/fast":
		return "fast", true
	case "auto/coding":
		return "coding", true
	case "auto/rules", "auto/eco", "auto/sla-aware", "auto/nadir", "auto/decision":
		return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "auto/"), true
	default:
		return "", false
	}
}

// AutoStrategy is the value returned on X-WowRouter-Strategy.
func AutoStrategy(profile string) string {
	if profile == "" || profile == "balanced" {
		return "auto"
	}
	return "auto/" + profile
}

// Rank orders candidates for one auto profile. Lower internal score is better.
// The slice is copied. An empty profile uses the balanced preset.
func Rank(profile string, items []Candidate) []Candidate {
	return RankWith(profile, items, RankOptions{})
}

// Order returns a permutation of 0..n-1 for a saved combo.
// cursor is the round-robin start. roll is an index into the weight sum, used by weighted.
func Order(strategy string, n int, weights []int, costs []float64, counts []int, cursor, roll int) ([]int, error) {
	if n <= 0 {
		return nil, nil
	}
	name, err := NormalizeStrategy(strategy)
	if err != nil {
		return nil, err
	}
	switch name {
	case StrategyRoundRobin:
		return rotate(n, cursor), nil
	case StrategyWeighted:
		return rotate(n, WeightedIndex(weights, roll)), nil
	case StrategyCost:
		return sortBy(n, func(i, j int) bool {
			ci, cj := costAt(costs, i), costAt(costs, j)
			if ci == cj {
				return i < j
			}
			return ci < cj
		}), nil
	case StrategyLeastUsed:
		return sortBy(n, func(i, j int) bool {
			ci, cj := countAt(counts, i), countAt(counts, j)
			if ci == cj {
				return i < j
			}
			return ci < cj
		}), nil
	case StrategyEco, StrategySLAAware, StrategyNadir, StrategyDecision, StrategyRules:
		// Order only sees costs and counts, so this is the documented
		// approximation; OrderChoicesWith has latency/error/context.
		return orderByCostCount(name, n, costs, counts), nil
	default:
		return rotate(n, 0), nil
	}
}

// WeightedIndex picks a start position. Weights below 1 are treated as 1.
func WeightedIndex(weights []int, roll int) int {
	if len(weights) == 0 {
		return 0
	}
	sum := 0
	clean := make([]int, len(weights))
	for i, weight := range weights {
		if weight < 1 {
			weight = 1
		}
		clean[i] = weight
		sum += weight
	}
	if sum <= 0 {
		return 0
	}
	roll %= sum
	if roll < 0 {
		roll += sum
	}
	acc := 0
	for i, weight := range clean {
		acc += weight
		if roll < acc {
			return i
		}
	}
	return len(clean) - 1
}

func rotate(n, start int) []int {
	if n <= 0 {
		return nil
	}
	start %= n
	if start < 0 {
		start += n
	}
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = (start + i) % n
	}
	return out
}

func sortBy(n int, less func(i, j int) bool) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	sort.SliceStable(out, func(a, b int) bool { return less(out[a], out[b]) })
	return out
}

func costAt(costs []float64, i int) float64 {
	if i < 0 || i >= len(costs) {
		return 0
	}
	return costs[i]
}

// Choice is one combo target with the stats a strategy can see.
type Choice struct {
	Used    int
	Errors  int
	Latency int
	Context int
	// Extended fields for the auto sub-strategies. Zero values keep the
	// older strategies behaving exactly as before.
	ID         string
	Cost       float64 // blended USD per million tokens
	InputPrice float64
	Reasoning  bool
}

// OrderChoices orders targets for the strategies that read latency, errors, or context.
func OrderChoices(strategy string, items []Choice, roll int) ([]int, error) {
	return OrderChoicesWith(strategy, items, roll, RankOptions{})
}

func latencyAt(items []Choice, i int) int {
	if items[i].Latency <= 0 {
		return 1 << 30
	}
	return items[i].Latency
}

func powerOfTwo(n, roll int, score func(int) int) []int {
	if n == 1 {
		return []int{0}
	}
	if roll < 0 {
		roll = -roll
	}
	first := roll % n
	second := (roll/n + 1) % n
	if second == first {
		second = (first + 1) % n
	}
	start := first
	if score(second) < score(first) {
		start = second
	}
	return rotate(n, start)
}

func shuffle(n, seed int) []int {
	out := rotate(n, 0)
	if seed < 0 {
		seed = -seed
	}
	for i := n - 1; i > 0; i-- {
		seed = seed*1103515245 + 12345
		j := seed % (i + 1)
		if j < 0 {
			j += i + 1
		}
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func countAt(counts []int, i int) int {
	if i < 0 || i >= len(counts) {
		return 0
	}
	return counts[i]
}

func normalize(values []float64) []float64 {
	if len(values) == 0 {
		return nil
	}
	min, max := values[0], values[0]
	for _, value := range values[1:] {
		if value < min {
			min = value
		}
		if value > max {
			max = value
		}
	}
	out := make([]float64, len(values))
	span := max - min
	for i, value := range values {
		if span == 0 {
			out[i] = 0
			continue
		}
		out[i] = (value - min) / span
	}
	return out
}

type strategyError string

func (e strategyError) Error() string { return string(e) }

const errStrategy strategyError = "strategy must be a known combo strategy such as priority, round-robin, weighted, fusion, pipeline, jev, or judge"

// IsMultiModel reports whether a strategy runs more than one model per request
// (fusion panel + synthesizer, pipeline chain, jev chooser, judge panel) instead
// of picking one target with fallback. Order/OrderChoices keep the saved order
// for these; execution lives in the HTTP layer.
func IsMultiModel(strategy string) bool {
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case StrategyFusion, StrategyPipeline, StrategyJev, StrategyJudge:
		return true
	}
	return false
}
