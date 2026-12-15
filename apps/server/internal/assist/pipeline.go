package assist

// Stacked compression pipelines, fidelity/risk gates, and cache-aware
// application. A Plan runs several existing modes in sequence over the text
// parts of a chat body (OpenAI messages or Anthropic system/messages).
//
// Behaviour ported from OmniRoute's compression stack: steps fail open (a
// failing sidecar step leaves the text untouched and records a warning
// instead of breaking the chat call), and a plan may carry quality gates
// that reject a destructive result and keep the original body.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// MaxPlanSteps bounds a stacked pipeline so a stored plan cannot turn one
// chat call into an unbounded chain of sidecar requests.
const MaxPlanSteps = 8

// DefaultCCRMinBytes is the chunk size at which a CCR-enabled plan replaces
// a text part with a retrieval reference instead of compressing it inline.
const DefaultCCRMinBytes = 2000

// Step is one compression mode in a Plan. Rate is the keep-ratio and is
// only meaningful for llmlingua (0 means the engine default, 0.5).
type Step struct {
	Mode string  `json:"mode"`
	Rate float64 `json:"rate,omitempty"`
}

// Plan is a stacked compression pipeline plus its safety options.
//
// MinFidelity and MaxRisk are quality gates in [0,1]; 0 means "gate off".
// CacheAware protects prompt-cache prefixes (see ApplyPlanReport). CCR
// stores large original chunks in the CCR store and leaves a
// <<ccr:hash>> reference in their place (see ccr.go). Budget, when set,
// lets AdaptPlan escalate the plan to fit a context limit.
type Plan struct {
	Steps         []Step  `json:"steps"`
	MinFidelity   float64 `json:"minFidelity,omitempty"`
	MaxRisk       float64 `json:"maxRisk,omitempty"`
	CacheAware    bool    `json:"cacheAware,omitempty"`
	CCR           bool    `json:"ccr,omitempty"`
	CCRMinBytes   int     `json:"ccrMinBytes,omitempty"`
	CCRTTLSeconds int     `json:"ccrTtlSeconds,omitempty"`
	Budget        *Budget `json:"budget,omitempty"`
}

// StepReport records what one pipeline step really did.
type StepReport struct {
	Mode    string  `json:"mode"`
	Rate    float64 `json:"rate,omitempty"`
	Before  int     `json:"before"` // eligible text bytes before the step
	After   int     `json:"after"`
	Skipped bool    `json:"skipped,omitempty"`
	Warning string  `json:"warning,omitempty"`
}

// PlanReport describes one pipeline application: per-step sizes, the
// fidelity/risk scores of the attempted result, and the gate verdict.
// Before/After are total extracted text bytes; Ratio is After/Before.
type PlanReport struct {
	Steps        []StepReport `json:"steps"`
	Warnings     []string     `json:"warnings,omitempty"`
	Before       int          `json:"before"`
	After        int          `json:"after"`
	Ratio        float64      `json:"ratio"`
	Fidelity     float64      `json:"fidelity"`
	Risk         float64      `json:"risk"`
	GatePassed   bool         `json:"gatePassed"`
	GateReason   string       `json:"gateReason,omitempty"`
	CacheSkipped bool         `json:"cacheSkipped,omitempty"`
	CCRRefs      []string     `json:"ccrRefs,omitempty"`
}

// ParsePlan parses a plan from the compact string form
// ("dedup>light>llmlingua:0.5"), a JSON object
// ({"steps":[{"mode":"dedup"}],"minFidelity":0.8}), or a JSON array of
// steps. "off" and "" steps produce an empty (no-op) plan only via "off";
// an empty string is an error so a typo cannot silently disable a plan.
func ParsePlan(raw string) (Plan, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Plan{}, fmt.Errorf("compression plan is empty; use \"off\" for no compression")
	}
	if strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "\"") {
		var plan Plan
		if err := json.Unmarshal([]byte(raw), &plan); err != nil {
			return Plan{}, fmt.Errorf("invalid compression plan JSON: %w", err)
		}
		return plan, plan.Validate()
	}
	plan := Plan{Steps: []Step{}}
	for _, token := range strings.Split(raw, ">") {
		token = strings.TrimSpace(token)
		if token == "" {
			return Plan{}, fmt.Errorf("compression plan %q has an empty step", raw)
		}
		step := Step{Mode: strings.ToLower(token)}
		if mode, rate, ok := strings.Cut(token, ":"); ok {
			step.Mode = strings.ToLower(strings.TrimSpace(mode))
			value, err := strconv.ParseFloat(strings.TrimSpace(rate), 64)
			if err != nil {
				return Plan{}, fmt.Errorf("compression step %q has a bad rate: %w", token, err)
			}
			step.Rate = value
		}
		if step.Mode == "off" {
			continue
		}
		plan.Steps = append(plan.Steps, step)
	}
	return plan, plan.Validate()
}

// UnmarshalJSON accepts a plan as a JSON object, an array of steps, or the
// compact string form, so stored plans and API bodies can use any of them.
func (p *Plan) UnmarshalJSON(raw []byte) error {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "\"") {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}
		plan, err := ParsePlan(text)
		if err != nil {
			return err
		}
		*p = plan
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var steps []Step
		if err := json.Unmarshal(raw, &steps); err != nil {
			return err
		}
		*p = Plan{Steps: steps}
		return p.Validate()
	}
	type planAlias Plan
	var alias planAlias
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&alias); err != nil {
		return err
	}
	*p = Plan(alias)
	return p.Validate()
}

// Normalized returns the plan with modes lower-cased and trimmed and a
// non-nil step list, ready to store or apply.
func (p Plan) Normalized() Plan {
	out := p
	out.Steps = make([]Step, 0, len(p.Steps))
	for _, step := range p.Steps {
		step.Mode = strings.ToLower(strings.TrimSpace(step.Mode))
		if step.Mode == "" || step.Mode == "off" {
			continue
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

// Validate checks modes, rates, and gate ranges. An empty step list is a
// valid no-op plan.
func (p Plan) Validate() error {
	plan := p.Normalized()
	if len(plan.Steps) > MaxPlanSteps {
		return fmt.Errorf("compression plan has %d steps; at most %d are allowed", len(plan.Steps), MaxPlanSteps)
	}
	for _, step := range plan.Steps {
		if !KnownMode(step.Mode) {
			return fmt.Errorf("unknown compression mode %q; use %s", step.Mode, strings.Join(Modes, ", "))
		}
		if step.Rate != 0 {
			if step.Mode != "llmlingua" {
				return fmt.Errorf("compression step %q does not take a rate; only llmlingua does", step.Mode)
			}
			if step.Rate <= 0 || step.Rate >= 1 {
				return fmt.Errorf("llmlingua rate must be between 0 and 1 (keep-ratio), got %v", step.Rate)
			}
		}
	}
	if plan.MinFidelity < 0 || plan.MinFidelity > 1 {
		return fmt.Errorf("minFidelity must be between 0 and 1, got %v", plan.MinFidelity)
	}
	if plan.MaxRisk < 0 || plan.MaxRisk > 1 {
		return fmt.Errorf("maxRisk must be between 0 and 1, got %v", plan.MaxRisk)
	}
	if plan.CCRMinBytes < 0 {
		return fmt.Errorf("ccrMinBytes must not be negative")
	}
	if plan.CCRTTLSeconds < 0 {
		return fmt.Errorf("ccrTtlSeconds must not be negative")
	}
	if plan.Budget != nil {
		if err := plan.Budget.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// String renders the compact form, e.g. "dedup>light>llmlingua:0.5".
// Gate/cache/CCR options are not part of the compact form.
func (p Plan) String() string {
	plan := p.Normalized()
	if len(plan.Steps) == 0 {
		return "off"
	}
	parts := make([]string, len(plan.Steps))
	for i, step := range plan.Steps {
		parts[i] = step.Mode
		if step.Rate != 0 {
			parts[i] += ":" + strconv.FormatFloat(step.Rate, 'g', -1, 64)
		}
	}
	return strings.Join(parts, ">")
}

// Empty reports whether the plan compresses nothing.
func (p Plan) Empty() bool { return len(p.Normalized().Steps) == 0 && !p.CCR }

// ApplyPlan applies the plan to a chat body and returns the result. Quality
// gates are honoured: a result that fails MinFidelity/MaxRisk is rejected
// and the original body is returned unchanged.
func ApplyPlan(body []byte, plan Plan) []byte {
	out, _ := ApplyPlanChecked(body, plan)
	return out
}

// ApplyPlanChecked is ApplyPlan with the full report.
func ApplyPlanChecked(body []byte, plan Plan) ([]byte, PlanReport) {
	return ApplyPlanCheckedWith(context.Background(), body, plan, currentCCRStore())
}

// ApplyPlanCheckedWith is ApplyPlanChecked with the caller's context
// (sidecar steps abort when it is cancelled instead of running to
// their own timeout after the client went away) and an explicit CCR
// store (chunks land in the owning server's store, not a process-wide
// registry another server may have overwritten). A nil store disables
// CCR storage for this call.
func ApplyPlanCheckedWith(ctx context.Context, body []byte, plan Plan, store CCRStore) ([]byte, PlanReport) {
	out, report := applyPlanReport(ctx, body, plan, store)
	if !report.GatePassed {
		return body, report
	}
	return out, report
}

// ApplyPlanReport applies the plan and returns the attempted result plus
// its report, without enforcing the gates (the report carries the verdict).
// Preview and eval use this so a rejected attempt stays visible.
//
// Cache-aware plans: Anthropic-style content blocks carrying cache_control
// mark a cached prefix. Only text after the last breakpoint is compressed;
// the cached prefix is left byte-identical so the provider prompt cache
// still hits. OpenAI prompt caching is automatic and prefix-based with no
// breakpoint in the body: a body carrying prompt_cache_key (and no
// cache_control blocks) is therefore not compressed at all, because any
// rewrite would change the cached prefix. A cache_control marker outside
// the message text (for example on tool definitions, which precede the
// messages in the cached prefix) leaves all message text eligible.
func ApplyPlanReport(body []byte, plan Plan) ([]byte, PlanReport) {
	return applyPlanReport(context.Background(), body, plan, currentCCRStore())
}

func applyPlanReport(ctx context.Context, body []byte, plan Plan, store CCRStore) ([]byte, PlanReport) {
	plan = plan.Normalized()
	report := PlanReport{Steps: []StepReport{}, GatePassed: true, Ratio: 1, Fidelity: 1}
	if err := plan.Validate(); err != nil {
		report.Warnings = append(report.Warnings, "invalid plan, body unchanged: "+err.Error())
		return body, report
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		report.Warnings = append(report.Warnings, "body is not JSON, left unchanged")
		return body, report
	}
	slots := collectSlots(parsed)
	beforeText := slotsText(slots)
	report.Before = len(beforeText)
	report.After = report.Before
	if len(slots) == 0 || (len(plan.Steps) == 0 && !plan.CCR) {
		return body, report
	}

	eligible := eligibleSlots(slots, body, plan, &report)
	ccrOriginals := map[string]string{}
	if plan.CCR {
		eligible = applyCCRToSlots(eligible, plan, &report, ccrOriginals, store)
	}
	for _, step := range plan.Steps {
		stepReport := StepReport{Mode: step.Mode, Rate: step.Rate, Before: slotsBytes(eligible)}
		if step.Mode == "omniglyph" {
			// Context-as-image cannot run as a text pipeline step; the
			// single-mode path exists for vision models. Skip honestly.
			stepReport.Skipped = true
			stepReport.Warning = "omniglyph step skipped: it renders context as an image for vision models and has no text-pipeline form"
			stepReport.After = stepReport.Before
			report.Warnings = append(report.Warnings, stepReport.Warning)
			report.Steps = append(report.Steps, stepReport)
			continue
		}
		warned := false
		for _, slot := range eligible {
			if !slot.isText {
				continue
			}
			text := slot.get()
			next, warning := rewriteStepText(ctx, text, step)
			if warning != "" && !warned {
				stepReport.Warning = warning
				report.Warnings = append(report.Warnings, warning)
				warned = true
			}
			if next != text {
				slot.set(next)
			}
		}
		stepReport.After = slotsBytes(eligible)
		report.Steps = append(report.Steps, stepReport)
	}

	afterText := slotsText(slots)
	report.After = len(afterText)
	if report.Before > 0 {
		report.Ratio = float64(report.After) / float64(report.Before)
	}
	// CCR references are lossless (the original is retrievable), so score
	// fidelity with the references expanded back to their originals.
	scored := afterText
	for hash, original := range ccrOriginals {
		scored = strings.ReplaceAll(scored, CCRToken(hash), original)
	}
	evaluateGate(plan, beforeText, scored, &report)

	if afterText == beforeText {
		// Nothing changed (for example a cache-aware skip): return the
		// original bytes so key order and formatting stay untouched.
		return body, report
	}
	out, err := marshalBody(parsed)
	if err != nil {
		report.Warnings = append(report.Warnings, "could not re-encode body, left unchanged: "+err.Error())
		return body, report
	}
	return out, report
}

// marshalBody encodes a chat body without HTML escaping, so CCR tokens
// (<<ccr:hash>>) and other angle-bracket text stay readable in the JSON.
func marshalBody(parsed map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(parsed); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// ApplyPlanText applies the plan to plain text (preview/eval). It returns
// the attempted result and its report; gates are reported, not enforced.
// CCR and cache-aware options only exist on chat bodies, so they are
// reported as warnings here instead of silently pretending to run.
func ApplyPlanText(text string, plan Plan) (string, PlanReport) {
	plan = plan.Normalized()
	report := PlanReport{Steps: []StepReport{}, GatePassed: true, Ratio: 1, Fidelity: 1, Before: len(text), After: len(text)}
	if err := plan.Validate(); err != nil {
		report.Warnings = append(report.Warnings, "invalid plan, text unchanged: "+err.Error())
		return text, report
	}
	if plan.CCR {
		report.Warnings = append(report.Warnings, "ccr is not applied to plain-text preview; it runs on chat bodies with a CCR store")
	}
	if plan.CacheAware {
		report.Warnings = append(report.Warnings, "cacheAware only applies to chat bodies carrying cache markers")
	}
	out := text
	for _, step := range plan.Steps {
		stepReport := StepReport{Mode: step.Mode, Rate: step.Rate, Before: len(out)}
		if step.Mode == "omniglyph" {
			stepReport.Skipped = true
			stepReport.Warning = "omniglyph step skipped: it renders context as an image for vision models and has no text-pipeline form"
			stepReport.After = stepReport.Before
			report.Warnings = append(report.Warnings, stepReport.Warning)
			report.Steps = append(report.Steps, stepReport)
			continue
		}
		next, warning := rewriteStepText(context.Background(), out, step)
		if warning != "" {
			stepReport.Warning = warning
			report.Warnings = append(report.Warnings, warning)
		}
		out = next
		stepReport.After = len(out)
		report.Steps = append(report.Steps, stepReport)
	}
	report.After = len(out)
	if report.Before > 0 {
		report.Ratio = float64(report.After) / float64(report.Before)
	}
	evaluateGate(plan, text, out, &report)
	return out, report
}

// ApplyPlanTextChecked is ApplyPlanText with gate enforcement: a rejected
// attempt returns the original text.
func ApplyPlanTextChecked(text string, plan Plan) (string, PlanReport) {
	out, report := ApplyPlanText(text, plan)
	if !report.GatePassed {
		return text, report
	}
	return out, report
}

// rewriteStepText runs one mode over one text part, failing open: a sidecar
// error (or a step that would erase non-empty text) keeps the original and
// returns a warning.
func rewriteStepText(ctx context.Context, text string, step Step) (string, string) {
	var out string
	switch step.Mode {
	case "headroom", "llmlingua":
		result, _, err := shared.RewriteE(ctx, text, step.Mode, step.Rate)
		if err != nil {
			return text, step.Mode + " step failed open (original kept): " + err.Error()
		}
		out = result
	default:
		out = Rewrite(text, step.Mode)
	}
	if strings.TrimSpace(out) == "" && strings.TrimSpace(text) != "" {
		return text, step.Mode + " step failed open: it would have erased the text"
	}
	return out, ""
}

func evaluateGate(plan Plan, before, after string, report *PlanReport) {
	report.Fidelity = Fidelity(before, after)
	report.Risk = Risk(before, after)
	report.GatePassed = true
	report.GateReason = ""
	if plan.MinFidelity > 0 && report.Fidelity < plan.MinFidelity {
		report.GatePassed = false
		report.GateReason = fmt.Sprintf("fidelity %.3f is below minFidelity %.3f; original kept", report.Fidelity, plan.MinFidelity)
		return
	}
	if plan.MaxRisk > 0 && report.Risk > plan.MaxRisk {
		report.GatePassed = false
		report.GateReason = fmt.Sprintf("risk %.3f is above maxRisk %.3f; original kept", report.Risk, plan.MaxRisk)
	}
}

// --- text slots over a parsed chat body ---

type textSlot struct {
	get      func() string
	set      func(string)
	isText   bool
	hasCache bool
}

func mapTextSlot(m map[string]any, key string, hasCache bool) (textSlot, bool) {
	text, ok := m[key].(string)
	if !ok {
		return textSlot{}, false
	}
	_ = text
	return textSlot{
		get:      func() string { value, _ := m[key].(string); return value },
		set:      func(value string) { m[key] = value },
		isText:   true,
		hasCache: hasCache,
	}, true
}

func hasCacheControl(m map[string]any) bool {
	_, ok := m["cache_control"]
	return ok
}

// collectSlots lists every text part in document order (system first, then
// messages), including non-text content blocks as breakpoint markers so
// cache-aware suffix selection sees them.
func collectSlots(parsed map[string]any) []textSlot {
	var slots []textSlot
	switch system := parsed["system"].(type) {
	case string:
		if slot, ok := mapTextSlot(parsed, "system", false); ok {
			slots = append(slots, slot)
		}
	case []any:
		slots = append(slots, collectBlockSlots(system)...)
	}
	messages, _ := parsed["messages"].([]any)
	for _, item := range messages {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		messageCache := hasCacheControl(message)
		switch content := message["content"].(type) {
		case string:
			if slot, ok := mapTextSlot(message, "content", messageCache); ok {
				slots = append(slots, slot)
			}
		case []any:
			slots = append(slots, collectBlockSlots(content)...)
		}
	}
	return slots
}

func collectBlockSlots(blocks []any) []textSlot {
	var slots []textSlot
	for _, item := range blocks {
		block, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cache := hasCacheControl(block)
		added := false
		if slot, ok := mapTextSlot(block, "text", cache); ok {
			slots = append(slots, slot)
			added = true
		}
		// tool_result and similar blocks nest their text under content.
		switch content := block["content"].(type) {
		case string:
			if slot, ok := mapTextSlot(block, "content", cache); ok {
				slots = append(slots, slot)
				added = true
			}
		case []any:
			inner := collectBlockSlots(content)
			if len(inner) > 0 {
				slots = append(slots, inner...)
				added = true
			}
		}
		if !added {
			// Image/tool blocks still carry cache breakpoints.
			slots = append(slots, textSlot{isText: false, hasCache: cache,
				get: func() string { return "" }, set: func(string) {}})
		}
	}
	return slots
}

func slotsText(slots []textSlot) string {
	var b strings.Builder
	for _, slot := range slots {
		if !slot.isText {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(slot.get())
	}
	return b.String()
}

func slotsBytes(slots []textSlot) int {
	total := 0
	for _, slot := range slots {
		if slot.isText {
			total += len(slot.get())
		}
	}
	return total
}

// eligibleSlots picks which slots a plan may rewrite. Without CacheAware
// that is every text slot; with it, only the suffix after the last
// cache_control breakpoint (see ApplyPlanReport for the OpenAI case).
func eligibleSlots(slots []textSlot, body []byte, plan Plan, report *PlanReport) []textSlot {
	if !plan.CacheAware {
		return slots
	}
	lastCache := -1
	for i, slot := range slots {
		if slot.hasCache {
			lastCache = i
		}
	}
	if lastCache >= 0 {
		eligible := slots[lastCache+1:]
		if slotsBytes(eligible) == 0 {
			report.CacheSkipped = true
			report.Warnings = append(report.Warnings, "cacheAware: the last cache_control breakpoint covers all text, so nothing was compressed")
		} else {
			report.Warnings = append(report.Warnings, "cacheAware: only text after the last cache_control breakpoint was compressed; the cached prefix is unchanged")
		}
		return eligible
	}
	if strings.Contains(string(body), `"prompt_cache_key"`) {
		report.CacheSkipped = true
		report.Warnings = append(report.Warnings, "cacheAware: body carries prompt_cache_key and no cache_control blocks; OpenAI prompt caching is automatic and prefix-based, so compression was skipped to keep the cached prefix intact")
		return nil
	}
	if strings.Contains(string(body), `"cache_control"`) {
		report.Warnings = append(report.Warnings, "cacheAware: cache_control appears outside the message text (for example on tool definitions); message text is after that prefix and was compressed")
	}
	return slots
}

// --- fidelity and risk ---

var (
	numberPattern = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?%?`)
	urlPattern    = regexp.MustCompile(`https?://[^\s<>\]\)"']+`)
	wordPattern   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]*`)
)

var negationWords = map[string]bool{
	"not": true, "no": true, "never": true, "cannot": true, "can't": true,
	"don't": true, "won't": true, "doesn't": true, "didn't": true,
	"isn't": true, "aren't": true, "without": true, "none": true,
	"neither": true, "nor": true, "n't": true, "nope": true,
}

func multiset(items []string) map[string]int {
	out := map[string]int{}
	for _, item := range items {
		out[item]++
	}
	return out
}

// preservation is the fraction of before-items (counted with multiplicity)
// still present in after. An empty before set is perfectly preserved.
func preservation(before, after []string) float64 {
	if len(before) == 0 {
		return 1
	}
	remaining := multiset(after)
	kept := 0
	for _, item := range before {
		if remaining[item] > 0 {
			remaining[item]--
			kept++
		}
	}
	return float64(kept) / float64(len(before))
}

func extractNumbers(text string) []string { return numberPattern.FindAllString(text, -1) }

func extractURLs(text string) []string {
	urls := urlPattern.FindAllString(text, -1)
	for i, url := range urls {
		urls[i] = strings.TrimRight(url, ".,;:!?")
	}
	return urls
}

func extractCodeTokens(text string) []string {
	var tokens []string
	fences, rest := liftFences(text)
	for _, fence := range fences {
		tokens = append(tokens, wordPattern.FindAllString(fence, -1)...)
		tokens = append(tokens, extractNumbers(fence)...)
	}
	// Odd segments are inline code when backticks pair up; treating a
	// lone backtick's tail as code only over-counts slightly.
	parts := strings.Split(rest, "`")
	for i := 1; i < len(parts); i += 2 {
		tokens = append(tokens, wordPattern.FindAllString(parts[i], -1)...)
	}
	return tokens
}

func extractKeywords(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, word := range wordPattern.FindAllString(strings.ToLower(text), -1) {
		if len(word) < 4 || pruneStopwords[word] || seen[word] {
			continue
		}
		seen[word] = true
		out = append(out, word)
	}
	return out
}

func extractNegations(text string) []string {
	var out []string
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && r != '\''
	}) {
		if negationWords[word] {
			out = append(out, word)
		}
	}
	return out
}

// Fidelity estimates how much of the original's load-bearing content
// survives compression: numbers (30%), URLs (20%), code tokens (20%), and
// keyword overlap (30%), renormalized over the components present in the
// original. 1 means everything measured survived; it is a heuristic
// estimator, not a semantic guarantee.
func Fidelity(before, after string) float64 {
	if strings.TrimSpace(before) == "" {
		return 1
	}
	type component struct {
		weight float64
		score  float64
	}
	var components []component
	if numbers := extractNumbers(before); len(numbers) > 0 {
		components = append(components, component{0.30, preservation(numbers, extractNumbers(after))})
	}
	if urls := extractURLs(before); len(urls) > 0 {
		components = append(components, component{0.20, preservation(urls, extractURLs(after))})
	}
	if code := extractCodeTokens(before); len(code) > 0 {
		components = append(components, component{0.20, preservation(code, extractCodeTokens(after))})
	}
	if keywords := extractKeywords(before); len(keywords) > 0 {
		components = append(components, component{0.30, preservation(keywords, extractKeywords(after))})
	}
	if len(components) == 0 {
		return 1
	}
	weighted, total := 0.0, 0.0
	for _, c := range components {
		weighted += c.weight * c.score
		total += c.weight
	}
	return weighted / total
}

// Risk scores how dangerous a compression result looks, in [0,1]: dropped
// numbers, code, URLs, and negations, plus aggressive length collapse.
// A lossless squeeze scores near 0; clipping away code and figures scores
// high. Like Fidelity it is a heuristic gate, not a proof.
func Risk(before, after string) float64 {
	if strings.TrimSpace(before) == "" {
		return 0
	}
	dropped := func(extract func(string) []string) float64 {
		items := extract(before)
		if len(items) == 0 {
			return 0
		}
		return 1 - preservation(items, extract(after))
	}
	ratio := 1.0
	if len(before) > 0 {
		ratio = float64(len(after)) / float64(len(before))
	}
	collapse := (0.7 - ratio) / 0.7
	if collapse < 0 {
		collapse = 0
	}
	if collapse > 1 {
		collapse = 1
	}
	risk := 0.30*dropped(extractNumbers) +
		0.20*dropped(extractCodeTokens) +
		0.15*dropped(extractURLs) +
		0.15*dropped(extractNegations) +
		0.20*collapse
	if risk > 1 {
		risk = 1
	}
	return risk
}

// BodyText extracts the compressible text of a chat body (system plus
// message text parts), for token estimation and reporting.
func BodyText(body []byte) string {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	return slotsText(collectSlots(parsed))
}

// ccrTTL resolves a plan's CCR time-to-live.
func (p Plan) ccrTTL() time.Duration {
	if p.CCRTTLSeconds > 0 {
		return time.Duration(p.CCRTTLSeconds) * time.Second
	}
	return DefaultCCRTTL
}

func (p Plan) ccrMinBytes() int {
	if p.CCRMinBytes > 0 {
		return p.CCRMinBytes
	}
	return DefaultCCRMinBytes
}
