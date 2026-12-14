package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"airoute/server/internal/store"
)

func TestJudgeJevMatchesOmniRouteFloors(t *testing.T) {
	candidates := []jevCandidate{
		{ID: "opus", UserRank: 0, Label: "Claude Opus"},
		{ID: "gpt", UserRank: 1, Label: "GPT mid"},
		{ID: "glm", UserRank: 2, Label: "GLM small"},
	}
	result := judgeJev(candidates, &jevChoiceAnswer{
		Choice: "glm", Confidence: 0.84,
		Probabilities: map[string]float64{"opus": 0.08, "gpt": 0.2, "glm": 0.72},
	})
	if result.FellOpen {
		t.Fatal("fell open")
	}
	if got := verdictIDs(result.Admitted); strings.Join(got, ",") != "glm,gpt" {
		t.Fatalf("admitted = %v", got)
	}
	if len(result.Held) != 1 || result.Held[0].ID != "opus" || result.Held[0].Reason != jevBelowFloor {
		t.Fatalf("held = %+v", result.Held)
	}

	onlyWinner := judgeJev(candidates, &jevChoiceAnswer{
		Choice: "opus", Confidence: 0.9,
		Probabilities: map[string]float64{"opus": 0.81, "gpt": 0.1, "glm": 0.09},
	})
	if strings.Join(verdictIDs(onlyWinner.Admitted), ",") != "opus" || len(onlyWinner.Held) != 2 {
		t.Fatalf("single winner = %+v held %d", onlyWinner.Admitted, len(onlyWinner.Held))
	}

	low := judgeJev(candidates, &jevChoiceAnswer{Choice: "glm", Confidence: 0.4, Probabilities: map[string]float64{"glm": 0.9}})
	if !low.FellOpen || low.FallbackReason != jevLowConfidence || len(low.Admitted) != 3 || low.Admitted[0].ID != "opus" {
		t.Fatalf("low confidence = %+v", low)
	}
	if judgeJev(candidates, nil).FallbackReason != jevUnavailable {
		t.Fatal("nil answer should fall open as unavailable")
	}

	// Cap is 4, winner first, then preference order. The fifth option is dominated.
	many := []jevCandidate{
		{ID: "a", UserRank: 0}, {ID: "b", UserRank: 1}, {ID: "c", UserRank: 2},
		{ID: "d", UserRank: 3}, {ID: "e", UserRank: 4},
	}
	capped := judgeJev(many, &jevChoiceAnswer{
		Choice: "e", Confidence: 0.9,
		Probabilities: map[string]float64{"a": 0.2, "b": 0.2, "c": 0.2, "d": 0.2, "e": 0.2},
	})
	if strings.Join(verdictIDs(capped.Admitted), ",") != "e,a,b,c" {
		t.Fatalf("capped admitted = %v", verdictIDs(capped.Admitted))
	}
	if len(capped.Held) != 1 || capped.Held[0].ID != "d" || capped.Held[0].Reason != jevDominated {
		t.Fatalf("dominated = %+v", capped.Held)
	}
}

func verdictIDs(rows []jevVerdictRow) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}

func TestJevAttemptsPreferenceOrderNotParallel(t *testing.T) {
	f := newStrategyFixture(t)
	f.server.jevAsk = func(context.Context, string, map[string]string) (*jevChoiceAnswer, bool) {
		return &jevChoiceAnswer{
			Choice: "jev-option-2", Confidence: 0.9,
			Probabilities: map[string]float64{"jev-option-1": 0.05, "jev-option-2": 0.9},
		}, false
	}
	model := f.save(t, "Chooser", "jev", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "answer from gpt-4o") {
		t.Fatalf("jev %d %s", rec.Code, rec.Body.String())
	}
	if f.fake.callCount() != 1 {
		t.Fatalf("jev calls = %d, want only the admitted winner", f.fake.callCount())
	}
	if got := rec.Header().Get("X-WowRouter-Jev-Admitted"); !strings.Contains(got, f.models["gpt-4o"]) || strings.Contains(got, f.models["gpt-4o-mini"]) {
		t.Fatalf("admitted header = %q", got)
	}
	if !strings.Contains(rec.Header().Get("X-WowRouter-Jev-Held"), "below_probability_floor") {
		t.Fatalf("held header = %q", rec.Header().Get("X-WowRouter-Jev-Held"))
	}

	f.server.jevAsk = func(context.Context, string, map[string]string) (*jevChoiceAnswer, bool) {
		return &jevChoiceAnswer{Choice: "jev-option-2", Confidence: 0.2, Probabilities: map[string]float64{"jev-option-2": 1}}, false
	}
	f.fake.mu.Lock()
	f.fake.calls = nil
	f.fake.mu.Unlock()
	rec = f.chat(model, false)
	if rec.Header().Get("X-WowRouter-Jev-Fallback") != "low_confidence" {
		t.Fatalf("fallback = %q body %s", rec.Header().Get("X-WowRouter-Jev-Fallback"), rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "answer from gpt-4o-mini") {
		t.Fatalf("fall-open should try the preference head first: %s", rec.Body.String())
	}
	if f.fake.callCount() != 1 {
		t.Fatalf("fall-open calls = %d, want the first preference only", f.fake.callCount())
	}
}

func TestParseSystemOneChoice(t *testing.T) {
	answer, ok := parseSystemOneChoice([]byte(`{"answers":{"route":{"type":"choice","choice":"jev-option-1","probabilities":{"jev-option-1":0.8},"confidence":0.7}}}`))
	if !ok || answer.Choice != "jev-option-1" || answer.Confidence != 0.7 {
		t.Fatalf("parsed %+v ok %v", answer, ok)
	}
	if _, ok := parseSystemOneChoice([]byte(`{"answers":{"route":{"type":"score"}}}`)); ok {
		t.Fatal("score answer accepted as a choice")
	}
}

func TestPipelineRetriesTransientAndComboRef(t *testing.T) {
	f := newStrategyFixture(t)
	f.fake.failLeft = map[string]int{"gpt-4o-mini": 1}
	f.fake.failStatus = map[string]int{"gpt-4o-mini": http.StatusTooManyRequests}
	model := f.save(t, "Retry", "pipeline", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{
		StepTemplates: []string{"You draft.", "Rewrite this draft: {{previous}}"},
		MaxRetries:    1,
		RetryDelayMS:  1,
	})
	rec := f.chat(model, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "final:") {
		t.Fatalf("retry pipeline %d %s", rec.Code, rec.Body.String())
	}

	child := f.save(t, "Child", "priority", []string{"gpt-4o-mini", "gpt-4o"}, store.ComboConfig{})
	saved, err := f.db.SaveFallbackConfig("Parent", []string{child, f.models["gpt-4o"]}, "pipeline", nil, &store.ComboConfig{
		StepTemplates: []string{"", "Rewrite this draft: {{previous}}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.chat(saved.ModelID, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "final:") {
		t.Fatalf("combo-ref pipeline %d %s", rec.Code, rec.Body.String())
	}
}
