package store

import (
	"path/filepath"
	"testing"

	"airoute/server/internal/secret"
)

func TestComboConfigRoundTripAndPlan(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	enabled := true
	apiKey := "test-key"
	if _, err := s.UpdateProvider("openai", ProviderUpdate{APIKey: &apiKey, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, upstreamID := range []string{"gpt-4o-mini", "gpt-4o", "gpt-6-luna"} {
		model, err := s.SetModelActive("openai", upstreamID, true)
		if err != nil {
			t.Fatal(err)
		}
		ids[upstreamID] = model.ID
	}
	config := ComboConfig{
		SynthesizerModel: ids["gpt-6-luna"],
		JudgeModel:       ids["gpt-6-luna"],
		StepTemplates:    []string{"draft", "rewrite {{previous}}"},
		TimeoutMS:        5000,
		MaxParallel:      2,
	}
	saved, err := s.SaveFallbackConfig("Team", []string{ids["gpt-4o-mini"], ids["gpt-4o"]}, "fusion", nil, &config)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Config.SynthesizerModel != ids["gpt-6-luna"] || saved.Config.TimeoutMS != 5000 ||
		len(saved.Config.StepTemplates) != 2 {
		t.Fatalf("saved config = %+v", saved.Config)
	}
	listed, err := s.ListFallbacks()
	if err != nil || len(listed) != 1 || listed[0].Config.MaxParallel != 2 ||
		listed[0].Config.JudgeModel != ids["gpt-6-luna"] {
		t.Fatalf("listed = %+v err=%v", listed, err)
	}
	plan, err := s.ResolvePlan("fallback/team")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Strategy != "fusion" || len(plan.Routes) != 2 || plan.Synthesizer == nil ||
		plan.Synthesizer.Model.ID != ids["gpt-6-luna"] || plan.Judge == nil {
		t.Fatalf("plan = %+v", plan)
	}
	if len(plan.Config.StepTemplates) != 2 || plan.Config.StepTemplates[1] != "rewrite {{previous}}" {
		t.Fatalf("plan templates = %v", plan.Config.StepTemplates)
	}

	// Saving without a config (older client) keeps the stored settings.
	if _, err := s.SaveFallbackPlan("Team", []string{ids["gpt-4o"], ids["gpt-4o-mini"]}, "fusion", nil); err != nil {
		t.Fatal(err)
	}
	listed, err = s.ListFallbacks()
	if err != nil || listed[0].Config.SynthesizerModel != ids["gpt-6-luna"] {
		t.Fatalf("config wiped by config-less save: %+v err=%v", listed, err)
	}

	// An explicit empty config clears the settings.
	empty := ComboConfig{}
	if _, err := s.SaveFallbackConfig("Team", []string{ids["gpt-4o-mini"], ids["gpt-4o"]}, "pipeline", nil, &empty); err != nil {
		t.Fatal(err)
	}
	plan, err = s.ResolvePlan("fallback/team")
	if err != nil || plan.Strategy != "pipeline" || plan.Synthesizer != nil || !plan.Config.IsZero() {
		t.Fatalf("cleared plan = %+v err=%v", plan, err)
	}
}

func TestComboConfigValidation(t *testing.T) {
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	enabled := true
	apiKey := "test-key"
	if _, err := s.UpdateProvider("openai", ProviderUpdate{APIKey: &apiKey, Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	var models []string
	for _, upstreamID := range []string{"gpt-4o-mini", "gpt-4o"} {
		model, err := s.SetModelActive("openai", upstreamID, true)
		if err != nil {
			t.Fatal(err)
		}
		models = append(models, model.ID)
	}
	for name, config := range map[string]ComboConfig{
		"maxParallel too large": {MaxParallel: 99},
		"negative timeout":      {TimeoutMS: -1},
		"judge is a combo":      {JudgeModel: "fallback/other"},
		"judge unknown":         {JudgeModel: "openai/nope"},
	} {
		cfg := config
		if _, err := s.SaveFallbackConfig("Bad", models, "jev", nil, &cfg); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
