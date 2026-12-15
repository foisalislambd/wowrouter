package routeplan

import (
	"context"
	"testing"
	"time"
)

func TestAutoSubStrategiesNormalizeAndProfile(t *testing.T) {
	for _, name := range []string{"rules", "eco", "sla-aware", "nadir", "decision"} {
		got, err := NormalizeStrategy(name)
		if err != nil || got != name {
			t.Fatalf("NormalizeStrategy(%q) = %q, %v", name, got, err)
		}
		profile, ok := AutoProfile("auto/" + name)
		if !ok || profile != name {
			t.Fatalf("AutoProfile(auto/%s) = %q, %v", name, profile, ok)
		}
		if AutoStrategy(profile) != "auto/"+name {
			t.Fatalf("AutoStrategy(%q) wrong", profile)
		}
	}
}

func TestEcoRankPrefersCheapNonReasoningForSimple(t *testing.T) {
	items := []Candidate{
		{ID: "big-reasoner", Reasoning: true, Context: 200000, InputPrice: 5, OutputPrice: 15, AvgLatencyMS: 900},
		{ID: "small", Context: 32000, InputPrice: 0.1, OutputPrice: 0.2, AvgLatencyMS: 900},
		{ID: "mid", Context: 128000, InputPrice: 1, OutputPrice: 2, AvgLatencyMS: 900},
	}
	ranked := Rank("eco", items)
	if ranked[0].ID != "small" || ranked[2].ID != "big-reasoner" {
		t.Fatalf("eco order = %v", ranked)
	}
	if CarbonProxy(items[0]) <= CarbonProxy(items[1]) {
		t.Fatal("carbon proxy should rank big reasoner above small")
	}
}

func TestSlaAwareRankPushesOverBudgetLast(t *testing.T) {
	items := []Candidate{
		{ID: "slow-cheap", InputPrice: 0, OutputPrice: 0, AvgLatencyMS: 9000, Requests: 100, Errors: 0},
		{ID: "fast", InputPrice: 10, OutputPrice: 10, AvgLatencyMS: 300, Requests: 100, Errors: 0},
		{ID: "mid", InputPrice: 1, OutputPrice: 1, AvgLatencyMS: 1500, Requests: 100, Errors: 0},
	}
	ranked := RankWith("sla-aware", items, RankOptions{SLABudgetMS: 2000})
	if ranked[0].ID != "fast" || ranked[2].ID != "slow-cheap" {
		t.Fatalf("sla order = %v", ranked)
	}
}

func TestNadirAndDecisionRankBalancedFirst(t *testing.T) {
	items := []Candidate{
		{ID: "cheap-slow-flaky", Context: 8000, InputPrice: 0, OutputPrice: 0, AvgLatencyMS: 8000, Requests: 100, Errors: 50},
		{ID: "balanced", Reasoning: true, Context: 128000, InputPrice: 1, OutputPrice: 1, AvgLatencyMS: 1000, Requests: 100, Errors: 1},
		{ID: "pricey-fast", Context: 128000, InputPrice: 20, OutputPrice: 20, AvgLatencyMS: 200, Requests: 100, Errors: 0},
	}
	for _, profile := range []string{"nadir", "decision"} {
		if ranked := Rank(profile, items); ranked[0].ID != "balanced" {
			t.Fatalf("%s first = %s, want balanced (%v)", profile, ranked[0].ID, ranked)
		}
	}
}

func TestRulesRankMatchingAndFallback(t *testing.T) {
	yes := true
	maxPrice := 2.0
	rules := []Rule{
		{When: RuleWhen{QueryContains: "code", MaxInputPrice: &maxPrice}, Prefer: "largest-context"},
		{When: RuleWhen{Reasoning: &yes}, Prefer: "reasoning"},
		{When: RuleWhen{}, Prefer: "cheapest"},
	}
	items := []Candidate{
		{ID: "small-cheap", Context: 8000, InputPrice: 0.1, OutputPrice: 0.1},
		{ID: "big", Context: 200000, InputPrice: 1, OutputPrice: 1},
		{ID: "huge-pricey", Context: 400000, InputPrice: 9, OutputPrice: 9},
		{ID: "thinker", Reasoning: true, Context: 64000, InputPrice: 3, OutputPrice: 3},
	}
	ranked := RankWith("rules", items, RankOptions{Query: "write code", Rules: rules})
	if ranked[0].ID != "big" {
		t.Fatalf("rules code first = %s (%v)", ranked[0].ID, ranked)
	}
	for _, item := range ranked {
		if item.ID == "huge-pricey" {
			t.Fatal("maxInputPrice should filter huge-pricey when others remain")
		}
	}
	ranked = RankWith("rules", items, RankOptions{Reasoning: &yes, Rules: rules})
	if ranked[0].ID != "thinker" {
		t.Fatalf("rules reasoning first = %s", ranked[0].ID)
	}
	ranked = RankWith("rules", items, RankOptions{Query: "hello", Rules: rules})
	if ranked[0].ID != "small-cheap" {
		t.Fatalf("rules catch-all first = %s", ranked[0].ID)
	}
}

func TestOrderChoicesAutoStrategies(t *testing.T) {
	items := []Choice{
		{ID: "slow", Used: 100, Errors: 0, Latency: 9000, Context: 8000, Cost: 0, InputPrice: 0},
		{ID: "fast", Used: 100, Errors: 0, Latency: 300, Context: 128000, Cost: 5, InputPrice: 5},
	}
	order, err := OrderChoices("sla-aware", items, 0)
	if err != nil || order[0] != 1 {
		t.Fatalf("sla OrderChoices = %v, %v", order, err)
	}
	order, err = OrderChoices("eco", items, 0)
	if err != nil || order[0] != 0 {
		t.Fatalf("eco OrderChoices = %v, %v", order, err)
	}
	// Order (costs/counts only) approximation still accepts the strategies.
	for _, strategy := range []string{"rules", "eco", "sla-aware", "nadir", "decision"} {
		if _, err := Order(strategy, 2, nil, []float64{1, 2}, []int{0, 0}, 0, 0); err != nil {
			t.Fatalf("Order(%s): %v", strategy, err)
		}
	}
}

func TestAdmissionLanesPriorityAndTimeout(t *testing.T) {
	adm := NewAdmission(AdmissionConfig{Enabled: true, Interactive: 1, Batch: 1, Background: 1, Total: 1, QueueWaitMS: 1000})
	release, err := adm.Acquire(context.Background(), LaneBackground)
	if err != nil {
		t.Fatal(err)
	}
	// Queue background first, then interactive; interactive must win the slot.
	bgDone := make(chan func(), 1)
	go func() {
		rel, err := adm.Acquire(context.Background(), LaneBackground)
		if err == nil {
			bgDone <- rel
		}
	}()
	time.Sleep(20 * time.Millisecond)
	intDone := make(chan func(), 1)
	go func() {
		rel, err := adm.Acquire(context.Background(), LaneInteractive)
		if err == nil {
			intDone <- rel
		}
	}()
	time.Sleep(20 * time.Millisecond)
	if stats := adm.Stats(); stats.Queued[LaneBackground] != 1 || stats.Queued[LaneInteractive] != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	release()
	select {
	case rel := <-intDone:
		rel()
	case <-time.After(2 * time.Second):
		t.Fatal("interactive waiter was not admitted first")
	}
	select {
	case rel := <-bgDone:
		rel()
	case <-time.After(2 * time.Second):
		t.Fatal("background waiter was not admitted after")
	}
	// Timeout: fill the only slot, then a short-deadline acquire fails.
	release, err = adm.Acquire(context.Background(), LaneInteractive)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := adm.Acquire(ctx, LaneBatch); err != ErrAdmissionTimeout {
		t.Fatalf("timeout err = %v", err)
	}
	// Disabled admission never blocks.
	off := NewAdmission(AdmissionConfig{Enabled: false, Interactive: 0})
	rel, err := off.Acquire(context.Background(), "nonsense")
	if err != nil {
		t.Fatal(err)
	}
	rel()
	if NormalizeLane("BATCH") != LaneBatch || NormalizeLane("") != LaneInteractive {
		t.Fatal("NormalizeLane wrong")
	}
}

func TestAffinityTTLAndSessionID(t *testing.T) {
	aff := NewAffinity(time.Minute)
	now := time.Now()
	aff.now = func() time.Time { return now }
	aff.Put("s1", "openai/gpt")
	if got, ok := aff.Get("s1"); !ok || got != "openai/gpt" {
		t.Fatalf("Get = %q %v", got, ok)
	}
	now = now.Add(2 * time.Minute)
	if _, ok := aff.Get("s1"); ok {
		t.Fatal("expired affinity still returned")
	}
	if SessionID(" hdr ", "user") != "hdr" || SessionID("", " user ") != "user" || SessionID("", "") != "" {
		t.Fatal("SessionID precedence wrong")
	}
	if got := StickyFirst([]string{"a", "b", "c"}, "c"); got[0] != "c" || got[1] != "a" {
		t.Fatalf("StickyFirst = %v", got)
	}
}

func TestPoolSelectionHealthAndLeastUsed(t *testing.T) {
	members := []PoolMember{
		{ID: "a", Healthy: false},
		{ID: "b", Healthy: true, Used: 5},
		{ID: "c", Healthy: true, Used: 1},
	}
	index, next, ok := SelectPoolMember(members, PoolRoundRobin, 0)
	if !ok || members[index].ID != "b" || next != 2 {
		t.Fatalf("rr = %d %d %v", index, next, ok)
	}
	index, _, ok = SelectPoolMember(members, PoolLeastUsed, 0)
	if !ok || members[index].ID != "c" {
		t.Fatalf("least-used = %d %v", index, ok)
	}
	if _, _, ok := SelectPoolMember([]PoolMember{{ID: "x"}}, PoolRoundRobin, 0); ok {
		t.Fatal("unhealthy-only pool selected a member")
	}
}
