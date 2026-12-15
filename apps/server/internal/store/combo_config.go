package store

import (
	"encoding/json"
	"strings"

	"airoute/server/internal/routeplan"
)

// ComboConfig carries the extra settings a multi-model combo needs. It is
// stored as JSON in fallbacks.config_json so older combos (empty string) and
// older binaries keep working. Zero values mean "use the default".
type ComboConfig struct {
	// SynthesizerModel merges the fusion panel answers. Empty means the
	// first panel model that answered.
	SynthesizerModel string `json:"synthesizerModel,omitempty"`
	// JudgeModel scores the judge-strategy candidates. Empty means the first candidate.
	// The jev strategy does not use it; Jev asks TypeSafe System One.
	JudgeModel string `json:"judgeModel,omitempty"`
	// StepTemplates holds one optional prompt template per combo model, in
	// the same order as Fallback.Models. Pipeline templates may use
	// {{input}} (the original user request) and {{previous}} (the prior
	// step's output).
	StepTemplates []string `json:"stepTemplates,omitempty"`
	// TimeoutMS caps each buffered sub-call (fusion/jev panel member,
	// pipeline intermediate step, jev judge). 0 means the default (90s for
	// parallel panel/candidate calls, no extra cap for pipeline steps).
	// The streamed final step is never cut by this timeout.
	TimeoutMS int `json:"timeoutMs,omitempty"`
	// MaxParallel caps how many panel/candidate calls run at once.
	// 0 means all of them (fusion/judge panels are capped at 40 models).
	MaxParallel int `json:"maxParallel,omitempty"`
	// MaxRetries retries an intermediate pipeline step on 429/502/503/504.
	// 0 means no retry, matching OmniRoute's pipeline default.
	MaxRetries int `json:"maxRetries,omitempty"`
	// RetryDelayMS is the pause between those retries. 0 means 1000ms.
	RetryDelayMS int `json:"retryDelayMs,omitempty"`
	// Rules configures the "rules" strategy: first matching rule's prefer
	// ordering wins. See routeplan.Rule for the JSON shape.
	Rules []routeplan.Rule `json:"rules,omitempty"`
	// SLABudgetMS is the latency budget for the "sla-aware" strategy.
	// 0 means routeplan.DefaultSLABudgetMS.
	SLABudgetMS int `json:"slaBudgetMs,omitempty"`
	// AccountPool names an account pool (see RoutingSettings.Pools); plan
	// resolution pins each route to the selected pool account when that
	// account exists for the route's provider.
	AccountPool string `json:"accountPool,omitempty"`
}

const (
	// MaxPanelModels caps fusion/jev fan-out so one request cannot buffer
	// an unbounded number of full answers in memory.
	MaxPanelModels  = 40
	maxTemplateLen  = 20000
	maxComboTimeout = 600000
)

// IsZero reports whether no multi-model settings were supplied.
func (c ComboConfig) IsZero() bool {
	if strings.TrimSpace(c.SynthesizerModel) != "" ||
		strings.TrimSpace(c.JudgeModel) != "" ||
		c.TimeoutMS != 0 || c.MaxParallel != 0 || c.MaxRetries != 0 || c.RetryDelayMS != 0 ||
		len(c.Rules) != 0 || c.SLABudgetMS != 0 || strings.TrimSpace(c.AccountPool) != "" {
		return false
	}
	for _, template := range c.StepTemplates {
		if strings.TrimSpace(template) != "" {
			return false
		}
	}
	return true
}

func (c ComboConfig) validate() error {
	if c.TimeoutMS < 0 || c.TimeoutMS > maxComboTimeout {
		return errString("timeoutMs must be from 0 to 600000")
	}
	if c.MaxParallel < 0 || c.MaxParallel > MaxPanelModels {
		return errString("maxParallel must be from 0 to 40")
	}
	if c.MaxRetries < 0 || c.MaxRetries > 5 {
		return errString("maxRetries must be from 0 to 5")
	}
	if c.RetryDelayMS < 0 || c.RetryDelayMS > 60000 {
		return errString("retryDelayMs must be from 0 to 60000")
	}
	for _, template := range c.StepTemplates {
		if len(template) > maxTemplateLen {
			return errString("step templates must be at most 20000 characters")
		}
	}
	if c.SLABudgetMS < 0 || c.SLABudgetMS > 600000 {
		return errString("slaBudgetMs must be from 0 to 600000")
	}
	if len(c.Rules) > 50 {
		return errString("rules must have at most 50 entries")
	}
	for _, rule := range c.Rules {
		if !routeplan.ValidateRule(rule) {
			return errString("rules prefer must be cheapest, fastest, largest-context, or reasoning")
		}
		if rule.When.MinContext < 0 {
			return errString("rules when.minContext must not be negative")
		}
		if rule.When.MaxInputPrice != nil && *rule.When.MaxInputPrice < 0 {
			return errString("rules when.maxInputPrice must not be negative")
		}
		if len(rule.When.QueryContains) > 500 {
			return errString("rules when.queryContains must be at most 500 characters")
		}
	}
	for _, modelID := range []string{c.SynthesizerModel, c.JudgeModel} {
		if strings.HasPrefix(strings.TrimSpace(modelID), "fallback/") {
			return errString("synthesizer and judge must be single models, not combos")
		}
	}
	return nil
}

func encodeComboConfig(c ComboConfig) string {
	c.SynthesizerModel = strings.TrimSpace(c.SynthesizerModel)
	c.JudgeModel = strings.TrimSpace(c.JudgeModel)
	if c.IsZero() {
		return ""
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeComboConfig(raw string) ComboConfig {
	var config ComboConfig
	if strings.TrimSpace(raw) == "" {
		return config
	}
	_ = json.Unmarshal([]byte(raw), &config)
	return config
}
