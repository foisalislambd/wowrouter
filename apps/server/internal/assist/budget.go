package assist

// Adaptive context budget: estimate a body's token size, and when it does
// not fit the target (a context limit, an explicit cap, or a target
// keep-ratio) escalate the compression plan step by step until the
// estimated result fits or the ladder runs out.

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

// Budget caps a plan's output. MaxTokens is an absolute estimated-token
// ceiling; TargetRatio is the desired after/before keep-ratio in (0,1).
// Either may be set alone; when both are set the tighter one wins.
type Budget struct {
	MaxTokens   int     `json:"maxTokens,omitempty"`
	TargetRatio float64 `json:"targetRatio,omitempty"`
}

// Validate checks budget ranges.
func (b Budget) Validate() error {
	if b.MaxTokens < 0 {
		return fmt.Errorf("budget maxTokens must not be negative")
	}
	if b.TargetRatio < 0 || b.TargetRatio >= 1 {
		return fmt.Errorf("budget targetRatio must be between 0 and 1 (exclusive), got %v", b.TargetRatio)
	}
	return nil
}

// EstimateTokens is a rough token count: about 4 characters per token for
// Latin text, about 1 token per CJK rune. It is an estimator for budget
// decisions, not a tokenizer; providers will count differently.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	estimate := 0.0
	for _, r := range text {
		if isCJKRune(r) {
			estimate++
		} else {
			estimate += 0.25
		}
	}
	tokens := int(math.Ceil(estimate))
	if tokens < 1 {
		tokens = 1
	}
	return tokens
}

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

// EstimateBodyTokens estimates the token size of a chat body's text parts.
func EstimateBodyTokens(body []byte) int {
	return EstimateTokens(BodyText(body))
}

// BudgetReport explains an AdaptPlan decision.
type BudgetReport struct {
	BodyTokens     int      `json:"bodyTokens"`
	ContextLimit   int      `json:"contextLimit,omitempty"`
	TargetTokens   int      `json:"targetTokens,omitempty"`
	EstimatedAfter int      `json:"estimatedAfter"`
	StepsAdded     []string `json:"stepsAdded,omitempty"`
	Fits           bool     `json:"fits"`
	Reason         string   `json:"reason,omitempty"`
}

// stepRetention estimates the fraction of tokens a step keeps. terse and
// ultra also have hard character caps in Rewrite (2000/800 runes), modelled
// as token caps of roughly 500/200.
func stepRetention(step Step, currentTokens int) int {
	switch step.Mode {
	case "light":
		return int(float64(currentTokens) * 0.95)
	case "dedup":
		return int(float64(currentTokens) * 0.85)
	case "caveman":
		return int(float64(currentTokens) * 0.85)
	case "rtk":
		return int(float64(currentTokens) * 0.90)
	case "headroom":
		return int(float64(currentTokens) * 0.60)
	case "llmlingua":
		rate := step.Rate
		if rate <= 0 || rate >= 1 {
			rate = 0.5
		}
		return int(float64(currentTokens) * rate)
	case "terse":
		if currentTokens > 500 {
			return 500
		}
		return int(float64(currentTokens) * 0.85)
	case "ultra":
		if currentTokens > 200 {
			return 200
		}
		return int(float64(currentTokens) * 0.70)
	default: // off, omniglyph (skipped in pipelines)
		return currentTokens
	}
}

// EstimatePlanTokens estimates a plan's output size for a body of
// bodyTokens estimated tokens, using per-mode retention heuristics.
func EstimatePlanTokens(plan Plan, bodyTokens int) int {
	current := bodyTokens
	for _, step := range plan.Normalized().Steps {
		current = stepRetention(step, current)
	}
	if current < 0 {
		return 0
	}
	return current
}

// AdaptPlan escalates plan until its estimated output fits the target
// derived from contextLimit and plan.Budget, or the escalation ladder is
// exhausted. The ladder appends dedup, light, terse, then llmlingua (or
// tightens an existing llmlingua keep-ratio 0.5 -> 0.35 -> 0.25), then
// ultra. Steps already in the plan are not duplicated, the plan never
// exceeds MaxPlanSteps, and ultra is not added when the plan's quality
// gates are strict (minFidelity > 0.85 or a tight maxRisk), because the
// gate would reject its output anyway; the report then says so honestly
// instead of promising a fit.
func AdaptPlan(plan Plan, bodyTokens, contextLimit int) (Plan, BudgetReport) {
	plan = plan.Normalized()
	report := BudgetReport{BodyTokens: bodyTokens, ContextLimit: contextLimit, Fits: true}
	target := 0
	if contextLimit > 0 {
		target = contextLimit
	}
	if plan.Budget != nil {
		if plan.Budget.MaxTokens > 0 && (target == 0 || plan.Budget.MaxTokens < target) {
			target = plan.Budget.MaxTokens
		}
		if plan.Budget.TargetRatio > 0 && bodyTokens > 0 {
			ratioTarget := int(float64(bodyTokens) * plan.Budget.TargetRatio)
			if target == 0 || ratioTarget < target {
				target = ratioTarget
			}
		}
	}
	report.TargetTokens = target
	report.EstimatedAfter = EstimatePlanTokens(plan, bodyTokens)
	if target == 0 {
		report.Reason = "no context limit or budget target set; plan unchanged"
		return plan, report
	}
	if report.EstimatedAfter <= target {
		report.Reason = "estimated output already fits the target"
		return plan, report
	}

	has := func(mode string) bool {
		for _, step := range plan.Steps {
			if step.Mode == mode {
				return true
			}
		}
		return false
	}
	strictGates := plan.MinFidelity > 0.85 || (plan.MaxRisk > 0 && plan.MaxRisk <= 0.2)

	// Escalation actions in order. Each returns a label when it changed
	// the plan.
	actions := []func() string{}
	for _, mode := range []string{"dedup", "light", "terse"} {
		mode := mode
		actions = append(actions, func() string {
			if has(mode) || len(plan.Steps) >= MaxPlanSteps {
				return ""
			}
			plan.Steps = append(plan.Steps, Step{Mode: mode})
			return mode
		})
	}
	actions = append(actions, func() string {
		for i, step := range plan.Steps {
			if step.Mode != "llmlingua" {
				continue
			}
			rate := step.Rate
			if rate == 0 {
				rate = 0.5
			}
			switch {
			case rate > 0.35:
				plan.Steps[i].Rate = 0.35
			case rate > 0.25:
				plan.Steps[i].Rate = 0.25
			default:
				return ""
			}
			return fmt.Sprintf("llmlingua:%g", plan.Steps[i].Rate)
		}
		if len(plan.Steps) >= MaxPlanSteps {
			return ""
		}
		plan.Steps = append(plan.Steps, Step{Mode: "llmlingua", Rate: 0.5})
		return "llmlingua:0.5"
	})
	// A second llmlingua tightening pass before reaching for ultra.
	actions = append(actions, func() string {
		for i, step := range plan.Steps {
			if step.Mode == "llmlingua" && step.Rate > 0.25 {
				plan.Steps[i].Rate = 0.25
				return "llmlingua:0.25"
			}
		}
		return ""
	})
	actions = append(actions, func() string {
		if strictGates || has("ultra") || len(plan.Steps) >= MaxPlanSteps {
			return ""
		}
		plan.Steps = append(plan.Steps, Step{Mode: "ultra"})
		return "ultra"
	})

	for _, action := range actions {
		if report.EstimatedAfter <= target {
			break
		}
		if label := action(); label != "" {
			report.StepsAdded = append(report.StepsAdded, label)
			report.EstimatedAfter = EstimatePlanTokens(plan, bodyTokens)
		}
	}
	report.Fits = report.EstimatedAfter <= target
	switch {
	case report.Fits:
		report.Reason = "escalated plan is estimated to fit the target"
	case strictGates && !has("ultra"):
		report.Reason = "estimated output still exceeds the target; ultra was not added because the plan's fidelity/risk gates are strict, so the body may need trimming or a larger context"
	default:
		report.Reason = "estimated output still exceeds the target after full escalation; the body may need trimming or a larger context"
	}
	return plan, report
}

// AdaptPlanForBody is AdaptPlan with the body token estimate taken from a
// chat body.
func AdaptPlanForBody(plan Plan, body []byte, contextLimit int) (Plan, BudgetReport) {
	return AdaptPlan(plan, EstimateBodyTokens(body), contextLimit)
}

// PlanSummary is a one-line human description for logs and the panel.
func PlanSummary(plan Plan) string {
	plan = plan.Normalized()
	summary := plan.String()
	var extras []string
	if plan.MinFidelity > 0 {
		extras = append(extras, fmt.Sprintf("minFidelity=%g", plan.MinFidelity))
	}
	if plan.MaxRisk > 0 {
		extras = append(extras, fmt.Sprintf("maxRisk=%g", plan.MaxRisk))
	}
	if plan.CacheAware {
		extras = append(extras, "cacheAware")
	}
	if plan.CCR {
		extras = append(extras, "ccr")
	}
	if len(extras) > 0 {
		summary += " (" + strings.Join(extras, ", ") + ")"
	}
	return summary
}
