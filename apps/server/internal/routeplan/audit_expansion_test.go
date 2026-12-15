package routeplan

import (
	"math"
	"strings"
	"testing"
)

// Audit expansion: auto-profile naming, rule matching edges, carbon proxy,
// sticky ordering, and strategy validation.

func TestAuditAutoProfileAndStrategyNames(t *testing.T) {
	cases := map[string]string{
		"auto":           "balanced",
		"auto/balanced":  "balanced",
		" AUTO/Cheap ":   "cheap",
		"auto/fast":      "fast",
		"auto/coding":    "coding",
		"auto/rules":     "rules",
		"auto/eco":       "eco",
		"auto/sla-aware": "sla-aware",
		"auto/nadir":     "nadir",
		"auto/decision":  "decision",
	}
	for model, want := range cases {
		got, ok := AutoProfile(model)
		if !ok || got != want {
			t.Errorf("AutoProfile(%q) = %q, %v; want %q", model, got, ok, want)
		}
	}
	for _, model := range []string{"", "openai/gpt-5", "auto/bogus", "automatic"} {
		if _, ok := AutoProfile(model); ok {
			t.Errorf("AutoProfile(%q) unexpectedly ok", model)
		}
	}
	if AutoStrategy("") != "auto" || AutoStrategy("balanced") != "auto" ||
		AutoStrategy("eco") != "auto/eco" {
		t.Error("AutoStrategy naming wrong")
	}
}

func TestAuditNormalizeStrategyAndMultiModel(t *testing.T) {
	if got, err := NormalizeStrategy(""); err != nil || got != StrategyPriority {
		t.Errorf("empty strategy = %q, %v", got, err)
	}
	if got, err := NormalizeStrategy(" Fusion "); err != nil || got != StrategyFusion {
		t.Errorf("fusion strategy = %q, %v", got, err)
	}
	if _, err := NormalizeStrategy("teleport"); err == nil {
		t.Error("unknown strategy accepted")
	}
	if _, err := Order("teleport", 3, nil, nil, nil, 0, 0); err == nil {
		t.Error("Order accepted unknown strategy")
	}
	if order, err := Order(StrategyPriority, 0, nil, nil, nil, 0, 0); err != nil || order != nil {
		t.Errorf("Order n=0 = %v, %v", order, err)
	}
	for _, multi := range []string{StrategyFusion, StrategyPipeline, StrategyJev, StrategyJudge} {
		if !IsMultiModel(multi) {
			t.Errorf("%s should be multi-model", multi)
		}
	}
	for _, single := range []string{StrategyPriority, StrategyEco, "", "bogus"} {
		if IsMultiModel(single) {
			t.Errorf("%q should not be multi-model", single)
		}
	}
	if math.Abs(BlendedPrice(4, 8)-7) > 1e-9 {
		t.Errorf("BlendedPrice(4,8) = %v, want 7", BlendedPrice(4, 8))
	}
}

func TestAuditValidateRuleAndCarbonProxy(t *testing.T) {
	for _, prefer := range []string{"cheapest", " Fastest ", "largest-context", "reasoning"} {
		if !ValidateRule(Rule{Prefer: prefer}) {
			t.Errorf("prefer %q rejected", prefer)
		}
	}
	for _, prefer := range []string{"", "random", "cheapest-please"} {
		if ValidateRule(Rule{Prefer: prefer}) {
			t.Errorf("prefer %q accepted", prefer)
		}
	}

	plain := Candidate{ID: "a", InputPrice: 1, OutputPrice: 1}
	reasoning := plain
	reasoning.Reasoning = true
	bigContext := plain
	bigContext.Context = 1 << 20
	if CarbonProxy(reasoning) <= CarbonProxy(plain) {
		t.Error("reasoning should raise the carbon proxy")
	}
	if CarbonProxy(bigContext) <= CarbonProxy(plain) {
		t.Error("huge context should raise the carbon proxy")
	}
	pricey := Candidate{ID: "b", InputPrice: 10, OutputPrice: 10}
	if CarbonProxy(pricey) <= CarbonProxy(reasoning) {
		t.Error("price should dominate the carbon proxy")
	}
}

func TestAuditRankWithRuleMatchingEdges(t *testing.T) {
	items := []Candidate{
		{ID: "cheap", InputPrice: 0.1, OutputPrice: 0.1, Context: 8000, AvgLatencyMS: 900},
		{ID: "fast", InputPrice: 5, OutputPrice: 5, Context: 8000, AvgLatencyMS: 100},
		{ID: "roomy", InputPrice: 2, OutputPrice: 2, Context: 500000, AvgLatencyMS: 500},
	}
	yes, no := true, false

	// QueryContains is case-insensitive; first matching rule wins.
	ranked := RankWith(StrategyRules, items, RankOptions{
		Query: "Please DEBUG this",
		Rules: []Rule{
			{When: RuleWhen{QueryContains: "debug"}, Prefer: "fastest"},
			{Prefer: "cheapest"},
		},
	})
	if ranked[0].ID != "fast" {
		t.Errorf("query rule ranked %v", ranked)
	}

	// A reasoning rule does not match an unstated or opposite need; the
	// catch-all behind it applies instead.
	for _, reasoning := range []*bool{nil, &no} {
		ranked = RankWith(StrategyRules, items, RankOptions{
			Reasoning: reasoning,
			Rules: []Rule{
				{When: RuleWhen{Reasoning: &yes}, Prefer: "largest-context"},
				{Prefer: "cheapest"},
			},
		})
		if ranked[0].ID != "cheap" {
			t.Errorf("reasoning=%v ranked %v, want catch-all cheapest", reasoning, ranked)
		}
	}
	ranked = RankWith(StrategyRules, items, RankOptions{
		Reasoning: &yes,
		Rules:     []Rule{{When: RuleWhen{Reasoning: &yes}, Prefer: "largest-context"}},
	})
	if ranked[0].ID != "roomy" {
		t.Errorf("reasoning rule ranked %v", ranked)
	}

	// MaxInputPrice filters candidates, but never to an empty list.
	capPrice := 1.0
	ranked = RankWith(StrategyRules, items, RankOptions{
		Rules: []Rule{{When: RuleWhen{MaxInputPrice: &capPrice}, Prefer: "fastest"}},
	})
	if len(ranked) != 1 || ranked[0].ID != "cheap" {
		t.Errorf("price cap ranked %v", ranked)
	}
	tinyCap := 0.01
	ranked = RankWith(StrategyRules, items, RankOptions{
		Rules: []Rule{{When: RuleWhen{MaxInputPrice: &tinyCap}, Prefer: "cheapest"}},
	})
	if len(ranked) != len(items) || ranked[0].ID != "cheap" {
		t.Errorf("impossible price cap ranked %v", ranked)
	}

	// An invalid rule is skipped, not fatal; no matching rule falls back
	// to a full balanced ranking. Input slice is never mutated.
	original := append([]Candidate(nil), items...)
	ranked = RankWith(StrategyRules, items, RankOptions{
		Rules: []Rule{{Prefer: "bogus"}},
	})
	if len(ranked) != len(items) {
		t.Errorf("fallback ranked %v", ranked)
	}
	for i := range items {
		if items[i] != original[i] {
			t.Fatal("RankWith mutated its input")
		}
	}
	if got := RankWith(StrategyEco, nil, RankOptions{}); len(got) != 0 {
		t.Errorf("empty rank = %v", got)
	}
}

func TestAuditStickyFirstAndSessionID(t *testing.T) {
	ids := []string{"a", "b", "c"}
	if got := StickyFirst(ids, "c"); got[0] != "c" || got[1] != "a" || got[2] != "b" {
		t.Errorf("StickyFirst = %v", got)
	}
	if got := StickyFirst(ids, "missing"); got[0] != "a" {
		t.Errorf("StickyFirst missing = %v", got)
	}
	if got := StickyFirst(ids, ""); got[0] != "a" {
		t.Errorf("StickyFirst empty = %v", got)
	}
	if ids[0] != "a" {
		t.Error("StickyFirst mutated its input")
	}

	if SessionID("  header-id ", "body-id") != "header-id" {
		t.Error("header session id should win")
	}
	if SessionID("", " body-id ") != "body-id" {
		t.Error("body session id fallback failed")
	}
	if SessionID("", "") != "" {
		t.Error("empty session id should stay empty")
	}
	long := SessionID(strings.Repeat("x", 500), "")
	if len(long) != 256 || long == "" {
		t.Errorf("long session id not capped: %d", len(long))
	}
}
