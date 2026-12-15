package assist

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPlanParseStringAndJSON(t *testing.T) {
	plan, err := ParsePlan("dedup>light>llmlingua:0.5")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 3 || plan.Steps[2].Mode != "llmlingua" || plan.Steps[2].Rate != 0.5 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.String() != "dedup>light>llmlingua:0.5" {
		t.Fatalf("String() = %q", plan.String())
	}
	fromJSON, err := ParsePlan(`{"steps":[{"mode":"dedup"}],"minFidelity":0.8,"maxRisk":0.3,"cacheAware":true,"ccr":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if fromJSON.MinFidelity != 0.8 || !fromJSON.CacheAware || !fromJSON.CCR {
		t.Fatalf("json plan = %+v", fromJSON)
	}
	// A plan field inside a larger JSON document may be the string form.
	var holder struct {
		Plan Plan `json:"plan"`
	}
	if err := json.Unmarshal([]byte(`{"plan":"light>caveman"}`), &holder); err != nil {
		t.Fatal(err)
	}
	if holder.Plan.String() != "light>caveman" {
		t.Fatalf("holder plan = %+v", holder.Plan)
	}
	off, err := ParsePlan("off")
	if err != nil || !off.Empty() {
		t.Fatalf("off plan = %+v, %v", off, err)
	}
	for _, bad := range []string{
		"", "dedup>>light", "nope", "light:0.5", "llmlingua:1.5",
		"llmlingua:abc", `{"steps":[{"mode":"dedup"}],"minFidelity":2}`,
		`{"steps":[{"mode":"dedup"}],"bogus":1}`,
	} {
		if _, err := ParsePlan(bad); err == nil {
			t.Fatalf("ParsePlan(%q) should fail", bad)
		}
	}
}

func chatBody(content string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"model":    "test",
		"messages": []any{map[string]any{"role": "user", "content": content}},
	})
	return raw
}

func bodyContent(t *testing.T, body []byte) string {
	t.Helper()
	var parsed struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Messages) == 0 {
		t.Fatalf("bad body %s (%v)", body, err)
	}
	return parsed.Messages[0].Content
}

func TestPipelineStackedApplyPlan(t *testing.T) {
	text := "hello   world\nhello   world\nthe quick brown fox"
	plan, err := ParsePlan("dedup>light>caveman")
	if err != nil {
		t.Fatal(err)
	}
	out, report := ApplyPlanChecked(chatBody(text), plan)
	got := bodyContent(t, out)
	if strings.Count(got, "hello") != 1 || strings.Contains(got, "   ") || strings.Contains(got, "the quick") {
		t.Fatalf("stacked result = %q", got)
	}
	if len(report.Steps) != 3 || report.After >= report.Before || !report.GatePassed {
		t.Fatalf("report = %+v", report)
	}
	// Order matters: ultra last clips what earlier steps kept.
	plan2, _ := ParsePlan("light>ultra")
	out2, _ := ApplyPlanChecked(chatBody(strings.Repeat("word ", 400)), plan2)
	if len(bodyContent(t, out2)) > 900 {
		t.Fatalf("ultra step did not clip: %d bytes", len(bodyContent(t, out2)))
	}
}

func TestPipelineOmniglyphSkippedWithWarning(t *testing.T) {
	plan, _ := ParsePlan("omniglyph>light")
	out, report := ApplyPlanChecked(chatBody("a   b"), plan)
	if bodyContent(t, out) != "a b" {
		t.Fatalf("body = %s", out)
	}
	if !report.Steps[0].Skipped || !strings.Contains(strings.Join(report.Warnings, " "), "omniglyph") {
		t.Fatalf("report = %+v", report)
	}
}

func TestPipelineSidecarStepFailsOpen(t *testing.T) {
	old := shared
	shared = &Compressor{Env: func(name string) string {
		if name == "WOWROUTER_LLMLINGUA_URL" {
			return "http://127.0.0.1:1"
		}
		return ""
	}}
	defer func() { shared = old }()
	plan, _ := ParsePlan("llmlingua:0.5>light")
	out, report := ApplyPlanChecked(chatBody("keep   this text"), plan)
	if bodyContent(t, out) != "keep this text" {
		t.Fatalf("fail-open body = %s", out)
	}
	if !strings.Contains(strings.Join(report.Warnings, " "), "failed open") {
		t.Fatalf("warnings = %v", report.Warnings)
	}
}

func destructiveText() string {
	return strings.Repeat("The quarterly report covers revenue, churn, latency, and regional growth in detail. ", 14) +
		"Final figures: revenue 1234567 dollars, churn 4.25 percent, p99 latency 842 ms, " +
		"see https://example.com/reports/q4 for the audited table. Do not publish before 2027-01-15.\n" +
		"```go\nfunc publish() error { return check(1234567, 842) }\n```"
}

func TestFidelityRiskGateBlocksDestructiveUltra(t *testing.T) {
	text := destructiveText()
	plan := Plan{Steps: []Step{{Mode: "ultra"}}, MinFidelity: 0.85, MaxRisk: 0.3}
	attempt, report := ApplyPlanText(text, plan)
	if report.GatePassed {
		t.Fatalf("gate should reject ultra attempt (fidelity %.3f risk %.3f, attempt %q)", report.Fidelity, report.Risk, attempt)
	}
	if report.Fidelity >= 0.85 && report.Risk <= 0.3 {
		t.Fatalf("scores should show the damage: fidelity %.3f risk %.3f", report.Fidelity, report.Risk)
	}
	out, checked := ApplyPlanChecked(chatBody(text), plan)
	if bodyContent(t, out) != text {
		t.Fatalf("gate must return the original body, got %q", bodyContent(t, out))
	}
	if checked.GateReason == "" {
		t.Fatal("gate reason missing")
	}
	// A gentle plan passes the same gates.
	gentle := Plan{Steps: []Step{{Mode: "light"}}, MinFidelity: 0.85, MaxRisk: 0.3}
	out2, report2 := ApplyPlanChecked(chatBody(text), gentle)
	if !report2.GatePassed || !strings.Contains(bodyContent(t, out2), "1234567") {
		t.Fatalf("gentle plan report = %+v", report2)
	}
	if Fidelity(text, text) != 1 || Risk(text, text) != 0 {
		t.Fatalf("identity scores fidelity=%v risk=%v", Fidelity(text, text), Risk(text, text))
	}
}

func TestCacheAwareAnthropicSuffixOnly(t *testing.T) {
	body := []byte(`{"model":"claude","system":[{"type":"text","text":"cached   system   prompt","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"cached   question","cache_control":{"type":"ephemeral"}},` +
		`{"type":"text","text":"fresh   follow   up"}]}]}`)
	plan := Plan{Steps: []Step{{Mode: "light"}}, CacheAware: true}
	out, report := ApplyPlanChecked(body, plan)
	text := string(out)
	if !strings.Contains(text, "cached   system   prompt") || !strings.Contains(text, "cached   question") {
		t.Fatalf("cached prefix was rewritten: %s", text)
	}
	if !strings.Contains(text, "fresh follow up") {
		t.Fatalf("suffix was not compressed: %s", text)
	}
	if report.CacheSkipped {
		t.Fatalf("report = %+v", report)
	}
	// Without CacheAware the prefix is compressed too.
	plain := Plan{Steps: []Step{{Mode: "light"}}}
	out2, _ := ApplyPlanChecked(body, plain)
	if strings.Contains(string(out2), "cached   system") {
		t.Fatalf("non-cache-aware plan should compress the prefix: %s", out2)
	}
	// Breakpoint on the last block: nothing is eligible.
	covered := []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"all   cached","cache_control":{"type":"ephemeral"}}]}]}`)
	out3, report3 := ApplyPlanChecked(covered, plan)
	if !strings.Contains(string(out3), "all   cached") || !report3.CacheSkipped {
		t.Fatalf("fully cached body changed: %s report=%+v", out3, report3)
	}
}

func TestCacheAwareOpenAIPromptCacheKeySkips(t *testing.T) {
	body := []byte(`{"model":"gpt","prompt_cache_key":"session-1","messages":[{"role":"user","content":"hello   world"}]}`)
	plan := Plan{Steps: []Step{{Mode: "light"}}, CacheAware: true}
	out, report := ApplyPlanChecked(body, plan)
	if string(out) != string(body) || !report.CacheSkipped {
		t.Fatalf("prompt_cache_key body changed: %s report=%+v", out, report)
	}
	// No cache markers at all: compression proceeds.
	out2, report2 := ApplyPlanChecked(chatBody("hello   world"), plan)
	if bodyContent(t, out2) != "hello world" || report2.CacheSkipped {
		t.Fatalf("unmarked body = %s report=%+v", out2, report2)
	}
}

type memoryCCR struct {
	chunks map[string]string
}

func (m *memoryCCR) PutCCR(hash, text string, _ time.Duration) error {
	if m.chunks == nil {
		m.chunks = map[string]string{}
	}
	m.chunks[hash] = text
	return nil
}

func (m *memoryCCR) GetCCR(hash string) (string, bool, error) {
	text, ok := m.chunks[hash]
	return text, ok, nil
}

func TestCCRRoundTripThroughPlanAndExpand(t *testing.T) {
	store := &memoryCCR{}
	SetCCRStore(store)
	defer SetCCRStore(nil)
	big := strings.Repeat("context line with \"quotes\" and numbers 12345\n", 80) // > 2000 bytes
	plan := Plan{Steps: []Step{{Mode: "light"}}, CCR: true, MinFidelity: 0.9}
	out, report := ApplyPlanChecked(chatBody(big), plan)
	content := bodyContent(t, out)
	if len(report.CCRRefs) != 1 || content != CCRToken(report.CCRRefs[0]) {
		t.Fatalf("ccr body = %q report=%+v", content, report)
	}
	if !report.GatePassed {
		t.Fatalf("CCR reference is lossless and must pass the gate: %+v", report)
	}
	expanded, missing, err := Expand(out, store)
	if err != nil || len(missing) != 0 {
		t.Fatalf("expand missing=%v err=%v", missing, err)
	}
	if bodyContent(t, expanded) != big {
		t.Fatalf("round trip mismatch:\n%q\nwant\n%q", bodyContent(t, expanded), big)
	}
	// Small chunks are compressed inline, not stored.
	small, report2 := ApplyPlanChecked(chatBody("tiny   text"), plan)
	if len(report2.CCRRefs) != 0 || bodyContent(t, small) != "tiny text" {
		t.Fatalf("small chunk = %s report=%+v", small, report2)
	}
	// Missing chunk: token stays, hash reported.
	_, missing, err = Expand(chatBody("see "+CCRToken(strings.Repeat("a", 32))), store)
	if err != nil || len(missing) != 1 {
		t.Fatalf("missing = %v err=%v", missing, err)
	}
	// No store registered: warn and compress normally.
	SetCCRStore(nil)
	out3, report3 := ApplyPlanChecked(chatBody(big), plan)
	if len(report3.CCRRefs) != 0 || !strings.Contains(strings.Join(report3.Warnings, " "), "no CCR store") {
		t.Fatalf("no-store report = %+v", report3)
	}
	if bodyContent(t, out3) == CCRToken(CCRHash(big)) {
		t.Fatal("token emitted without a store")
	}
}

func TestEvalHarnessBuiltInAndMustKeep(t *testing.T) {
	report := Evaluate(BuiltInEvalCases())
	if report.Total != 5 || report.Failed != 0 {
		for _, c := range report.Cases {
			t.Logf("%s pass=%v fidelity=%.3f risk=%.3f reasons=%v", c.Name, c.Pass, c.Fidelity, c.Risk, c.Reasons)
		}
		t.Fatalf("built-in eval = %+v", report)
	}
	gated := report.Cases[4]
	if !gated.GateRejected {
		t.Fatalf("destructive case should be gate-rejected: %+v", gated)
	}
	bad := Evaluate([]EvalCase{{
		Name: "must-keep-lost", Text: destructiveText(),
		Plan: Plan{Steps: []Step{{Mode: "ultra"}}}, MustKeep: []string{"1234567"},
	}})
	if bad.Failed != 1 || bad.Cases[0].Pass {
		t.Fatalf("mustKeep failure not reported: %+v", bad)
	}
}

func TestBudgetAdaptPlanEscalates(t *testing.T) {
	if EstimateTokens("") != 0 || EstimateTokens(strings.Repeat("a", 400)) != 100 {
		t.Fatalf("estimates: %d %d", EstimateTokens(""), EstimateTokens(strings.Repeat("a", 400)))
	}
	plan := Plan{Steps: []Step{{Mode: "light"}}}
	adapted, report := AdaptPlan(plan, 10000, 4000)
	if !report.Fits || report.EstimatedAfter > 4000 || len(report.StepsAdded) == 0 {
		t.Fatalf("adapted = %+v report=%+v", adapted, report)
	}
	if adapted.Steps[0].Mode != "light" {
		t.Fatalf("original step lost: %+v", adapted)
	}
	// Already fits: unchanged.
	same, report2 := AdaptPlan(plan, 1000, 4000)
	if len(same.Steps) != 1 || len(report2.StepsAdded) != 0 || !report2.Fits {
		t.Fatalf("same = %+v report=%+v", same, report2)
	}
	// Budget target ratio drives escalation without a context limit.
	ratioPlan := Plan{Budget: &Budget{TargetRatio: 0.5}}
	adapted3, report3 := AdaptPlan(ratioPlan, 8000, 0)
	if report3.TargetTokens != 4000 || !report3.Fits {
		t.Fatalf("ratio adapted=%+v report=%+v", adapted3, report3)
	}
	// Existing llmlingua is tightened before ultra is considered.
	llm := Plan{Steps: []Step{{Mode: "dedup"}, {Mode: "light"}, {Mode: "terse"}, {Mode: "llmlingua", Rate: 0.5}}}
	adapted4, report4 := AdaptPlan(llm, 10000, 100)
	if !report4.Fits || adapted4.Steps[3].Rate >= 0.5 {
		t.Fatalf("llmlingua tightening: %+v report=%+v", adapted4, report4)
	}
	// Strict gates: ultra is withheld and the report is honest about it.
	strict := Plan{Steps: []Step{{Mode: "light"}}, MinFidelity: 0.95}
	adapted5, report5 := AdaptPlan(strict, 100000, 100)
	if report5.Fits {
		t.Fatalf("strict plan cannot fit 100 tokens: %+v", report5)
	}
	for _, step := range adapted5.Steps {
		if step.Mode == "ultra" {
			t.Fatalf("ultra added despite strict gates: %+v", adapted5)
		}
	}
	if !strings.Contains(report5.Reason, "ultra was not added") {
		t.Fatalf("reason = %q", report5.Reason)
	}
}
