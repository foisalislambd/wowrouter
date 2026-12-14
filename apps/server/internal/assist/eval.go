package assist

// Compression eval harness: run plans over sample cases and report ratio,
// fidelity, and risk per case, so a plan can be checked before it is
// trusted on live traffic. A case passes when every MustKeep string
// survives in the final output and the plan's quality gates are either
// satisfied by the attempt or reject it (keeping the original, which is
// the production behaviour being evaluated).

import (
	"fmt"
	"strings"
)

// EvalCase is one eval input. Plan accepts the compact string form in JSON
// as well as the object form (see Plan.UnmarshalJSON).
type EvalCase struct {
	Name     string   `json:"name"`
	Text     string   `json:"text"`
	Plan     Plan     `json:"plan"`
	MustKeep []string `json:"mustKeep,omitempty"`
}

// EvalResult is the outcome for one case. Fidelity and Risk describe the
// attempted compression; Output is what production would send (the
// original when the gate rejected the attempt).
type EvalResult struct {
	Name         string     `json:"name"`
	Before       int        `json:"before"`
	After        int        `json:"after"`
	Ratio        float64    `json:"ratio"`
	Fidelity     float64    `json:"fidelity"`
	Risk         float64    `json:"risk"`
	Pass         bool       `json:"pass"`
	GateRejected bool       `json:"gateRejected,omitempty"`
	Reasons      []string   `json:"reasons,omitempty"`
	Output       string     `json:"output"`
	Report       PlanReport `json:"report"`
}

// EvalReport aggregates an eval run.
type EvalReport struct {
	Cases       []EvalResult `json:"cases"`
	Total       int          `json:"total"`
	Passed      int          `json:"passed"`
	Failed      int          `json:"failed"`
	AvgRatio    float64      `json:"avgRatio"`
	AvgFidelity float64      `json:"avgFidelity"`
	MaxRisk     float64      `json:"maxRisk"`
}

// Evaluate runs every case through its plan.
func Evaluate(cases []EvalCase) EvalReport {
	report := EvalReport{Cases: []EvalResult{}, Total: len(cases)}
	ratioSum, fidelitySum := 0.0, 0.0
	for i, evalCase := range cases {
		name := strings.TrimSpace(evalCase.Name)
		if name == "" {
			name = fmt.Sprintf("case-%d", i+1)
		}
		attempt, planReport := ApplyPlanText(evalCase.Text, evalCase.Plan)
		output := attempt
		gateRejected := !planReport.GatePassed
		if gateRejected {
			output = evalCase.Text
		}
		result := EvalResult{
			Name:         name,
			Before:       len(evalCase.Text),
			After:        len(output),
			Fidelity:     planReport.Fidelity,
			Risk:         planReport.Risk,
			Pass:         true,
			GateRejected: gateRejected,
			Output:       output,
			Report:       planReport,
		}
		if result.Before > 0 {
			result.Ratio = float64(result.After) / float64(result.Before)
		} else {
			result.Ratio = 1
		}
		if gateRejected {
			result.Reasons = append(result.Reasons, "gate rejected the attempt ("+planReport.GateReason+"); original kept")
		}
		for _, keep := range evalCase.MustKeep {
			if keep != "" && !strings.Contains(output, keep) {
				result.Pass = false
				result.Reasons = append(result.Reasons, fmt.Sprintf("mustKeep %q did not survive", keep))
			}
		}
		if strings.TrimSpace(evalCase.Text) != "" && strings.TrimSpace(output) == "" {
			result.Pass = false
			result.Reasons = append(result.Reasons, "output is empty")
		}
		if result.Pass && len(result.Reasons) == 0 {
			result.Reasons = append(result.Reasons, "ok")
		}
		if result.Pass {
			report.Passed++
		} else {
			report.Failed++
		}
		ratioSum += result.Ratio
		fidelitySum += result.Fidelity
		if result.Risk > report.MaxRisk {
			report.MaxRisk = result.Risk
		}
		report.Cases = append(report.Cases, result)
	}
	if report.Total > 0 {
		report.AvgRatio = ratioSum / float64(report.Total)
		report.AvgFidelity = fidelitySum / float64(report.Total)
	}
	return report
}

// BuiltInEvalCases is the sample corpus the eval API runs when no cases
// are supplied: code with figures, repeated logs, prose, a URL with a
// negation, and a destructive plan that its own gate must reject.
func BuiltInEvalCases() []EvalCase {
	code := "Please fix this handler. It must not drop the 429 response and the timeout stays 30000 ms.\n" +
		"```go\nfunc handle(w http.ResponseWriter, r *http.Request) {\n\tif r.Method != http.MethodPost {\n\t\tw.WriteHeader(405)\n\t\treturn\n\t}\n\tdeadline := time.Now().Add(30 * time.Second)\n\t_ = deadline\n}\n```\n" +
		"The docs are at https://example.com/docs/rate-limits and the limit is 1000 requests per minute."
	logs := strings.Repeat("2026-12-14T10:00:00Z INFO worker heartbeat ok\n", 12) +
		"2026-12-14T10:01:00Z ERROR upstream 502 from provider alpha\n" +
		strings.Repeat("2026-12-14T10:02:00Z INFO worker heartbeat ok\n", 6)
	prose := "Please could you really just basically explain the thing that this document is actually " +
		"describing in a very simple way, because the reader is basically a beginner and the explanation " +
		"should really just stay short and clear and that is basically the whole point of the request."
	destructive := strings.Repeat("The quarterly report covers revenue, churn, latency, and regional growth in detail. ", 14) +
		"Final figures: revenue 1234567 dollars, churn 4.25 percent, p99 latency 842 ms, " +
		"see https://example.com/reports/q4 for the audited table. Do not publish before 2027-01-15."
	return []EvalCase{
		{
			Name:     "code-and-figures-light",
			Text:     code,
			Plan:     Plan{Steps: []Step{{Mode: "light"}}, MinFidelity: 0.9, MaxRisk: 0.3},
			MustKeep: []string{"429", "30000", "https://example.com/docs/rate-limits", "1000"},
		},
		{
			Name:     "repeated-logs-dedup",
			Text:     logs,
			Plan:     Plan{Steps: []Step{{Mode: "dedup"}, {Mode: "light"}}, MinFidelity: 0.7},
			MustKeep: []string{"ERROR upstream 502"},
		},
		{
			Name:     "prose-caveman",
			Text:     prose,
			Plan:     Plan{Steps: []Step{{Mode: "light"}, {Mode: "caveman"}}},
			MustKeep: []string{"beginner"},
		},
		{
			Name:     "negation-and-url-light",
			Text:     "Do not delete the backup at https://example.com/backups/2026-12-14.tar and never share the 6 digit recovery code 481516 with anyone.",
			Plan:     Plan{Steps: []Step{{Mode: "light"}}, MinFidelity: 0.95, MaxRisk: 0.2},
			MustKeep: []string{"not", "never", "481516", "https://example.com/backups/2026-12-14.tar"},
		},
		{
			Name:     "destructive-ultra-gated",
			Text:     destructive,
			Plan:     Plan{Steps: []Step{{Mode: "ultra"}}, MinFidelity: 0.85, MaxRisk: 0.3},
			MustKeep: []string{"1234567", "842", "https://example.com/reports/q4"},
		},
	}
}
