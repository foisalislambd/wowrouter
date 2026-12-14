package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"airoute/server/internal/store"
)

// Jev matches OmniRoute's System One chooser (jevStrategy.ts, jevOrdering.ts):
// probability floor 0.15, confidence floor 0.65, at most 4 admitted targets,
// winner first and the rest in the user's preference order. Low confidence
// or an unavailable chooser falls open to the full preference list.
// Attempts are sequential. The parallel score-and-pick mode is strategy "judge".

const (
	jevProbabilityFloor = 0.15
	jevConfidenceFloor  = 0.65
	jevMaxAdmitted      = 4
	jevMaxOptions       = 255
	jevMaxStateChars    = 8000
	jevAskTimeout       = 8 * time.Second
)

type jevCandidate struct {
	ID       string
	UserRank int
	Label    string
}

type jevChoiceAnswer struct {
	Choice        string
	Probabilities map[string]float64
	Confidence    float64
}

type jevHoldReason string

const (
	jevBelowFloor    jevHoldReason = "below_probability_floor"
	jevDominated     jevHoldReason = "dominated"
	jevLowConfidence jevHoldReason = "low_confidence"
	jevUnavailable   jevHoldReason = "jev_unavailable"
)

type jevVerdictRow struct {
	ID          string
	UserRank    int
	Verdict     string
	Reason      jevHoldReason
	Probability *float64
}

type jevJudgeResult struct {
	Admitted       []jevVerdictRow
	Held           []jevVerdictRow
	FellOpen       bool
	FallbackReason jevHoldReason
}

func judgeJev(candidates []jevCandidate, answer *jevChoiceAnswer) jevJudgeResult {
	if len(candidates) == 0 {
		return jevJudgeResult{}
	}
	if len(candidates) == 1 {
		only := candidates[0]
		var probability *float64
		if answer != nil {
			value := probabilityFor(answer, only.ID)
			probability = &value
		}
		return jevJudgeResult{Admitted: []jevVerdictRow{{
			ID: only.ID, UserRank: only.UserRank, Verdict: "admitted", Probability: probability,
		}}}
	}
	if answer == nil {
		return fallOpenJev(candidates, jevUnavailable)
	}
	if !(answer.Confidence >= jevConfidenceFloor) {
		return fallOpenJev(candidates, jevLowConfidence)
	}
	winner, ok := candidateByID(candidates, answer.Choice)
	if !ok {
		return fallOpenJev(candidates, jevUnavailable)
	}
	admitted, held := admitJev(candidates, winner, answer)
	return jevJudgeResult{Admitted: admitted, Held: held}
}

func fallOpenJev(candidates []jevCandidate, reason jevHoldReason) jevJudgeResult {
	ordered := append([]jevCandidate{}, candidates...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].UserRank < ordered[j].UserRank })
	admitted := make([]jevVerdictRow, 0, len(ordered))
	for _, candidate := range ordered {
		admitted = append(admitted, jevVerdictRow{
			ID: candidate.ID, UserRank: candidate.UserRank, Verdict: "admitted", Reason: reason,
		})
	}
	return jevJudgeResult{Admitted: admitted, FellOpen: true, FallbackReason: reason}
}

func admitJev(candidates []jevCandidate, winner jevCandidate, answer *jevChoiceAnswer) (admitted, held []jevVerdictRow) {
	winnerP := probabilityFor(answer, winner.ID)
	admitted = []jevVerdictRow{{
		ID: winner.ID, UserRank: winner.UserRank, Verdict: "admitted", Probability: &winnerP,
	}}
	ordered := append([]jevCandidate{}, candidates...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].UserRank < ordered[j].UserRank })
	for _, candidate := range ordered {
		if candidate.ID == winner.ID {
			continue
		}
		probability := probabilityFor(answer, candidate.ID)
		if probability < jevProbabilityFloor {
			held = append(held, jevVerdictRow{
				ID: candidate.ID, UserRank: candidate.UserRank, Verdict: "held",
				Reason: jevBelowFloor, Probability: &probability,
			})
			continue
		}
		if len(admitted) >= jevMaxAdmitted {
			held = append(held, jevVerdictRow{
				ID: candidate.ID, UserRank: candidate.UserRank, Verdict: "held",
				Reason: jevDominated, Probability: &probability,
			})
			continue
		}
		p := probability
		admitted = append(admitted, jevVerdictRow{
			ID: candidate.ID, UserRank: candidate.UserRank, Verdict: "admitted", Probability: &p,
		})
	}
	return admitted, held
}

func probabilityFor(answer *jevChoiceAnswer, id string) float64 {
	if answer == nil || answer.Probabilities == nil {
		return 0
	}
	value, ok := answer.Probabilities[id]
	if !ok {
		return 0
	}
	return value
}

func candidateByID(candidates []jevCandidate, id string) (jevCandidate, bool) {
	for _, candidate := range candidates {
		if candidate.ID == id {
			return candidate, true
		}
	}
	return jevCandidate{}, false
}

func (s *Server) runJev(w http.ResponseWriter, r *http.Request, source, keyID string, plan store.Plan, body []byte, started time.Time) {
	routes := plan.Routes
	if len(routes) > store.MaxPanelModels {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "panel_too_large",
			fmt.Sprintf("Jev list too large (%d models, max %d).", len(routes), store.MaxPanelModels), started)
		return
	}
	if len(routes) == 0 {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadRequest, "invalid_request_error", "invalid_body", "Jev combo has no models.", started)
		return
	}
	if toolBearing(body) || len(routes) == 1 {
		s.dispatchFinal(w, r, source, keyID, routes[0], body, started,
			fmt.Sprintf("jev preference → %s (parent %s)", routes[0].Model.ID, plan.Asked))
		return
	}
	state := lastUserText(body)
	if len(state) > jevMaxStateChars {
		state = state[:jevMaxStateChars]
	}
	candidates := make([]jevCandidate, len(routes))
	criteria := map[string]string{}
	byID := map[string]store.Route{}
	for i, route := range routes {
		id := fmt.Sprintf("jev-option-%d", i+1)
		candidates[i] = jevCandidate{ID: id, UserRank: i, Label: route.Model.ID}
		criteria[id] = route.Model.ID
		byID[id] = route
	}
	var answer *jevChoiceAnswer
	missing := false
	if len(candidates) > jevMaxOptions {
		answer = nil
	} else {
		answer, missing = s.askJev(r.Context(), state, criteria)
	}
	judged := judgeJev(candidates, answer)
	ordered := make([]store.Route, 0, len(judged.Admitted))
	admittedIDs := make([]string, 0, len(judged.Admitted))
	for _, row := range judged.Admitted {
		route, ok := byID[row.ID]
		if !ok {
			continue
		}
		ordered = append(ordered, route)
		admittedIDs = append(admittedIDs, route.Model.ID)
	}
	heldIDs := make([]string, 0, len(judged.Held))
	for _, row := range judged.Held {
		if route, ok := byID[row.ID]; ok {
			heldIDs = append(heldIDs, route.Model.ID+":"+string(row.Reason))
		}
	}
	if len(admittedIDs) > 0 {
		w.Header().Set("X-WowRouter-Jev-Admitted", strings.Join(admittedIDs, ","))
	}
	if len(heldIDs) > 0 {
		w.Header().Set("X-WowRouter-Jev-Held", strings.Join(heldIDs, ","))
	}
	if judged.FellOpen {
		reason := string(judged.FallbackReason)
		if missing {
			reason = "missing_api_key"
		}
		w.Header().Set("X-WowRouter-Jev-Fallback", reason)
	}
	if len(ordered) == 0 {
		s.failChat(w, source, keyID, plan.Asked, http.StatusBadGateway, "server_error", "upstream_error", "Jev admitted no targets.", started)
		return
	}
	if len(ordered) == 1 {
		s.dispatchFinal(w, r, source, keyID, ordered[0], body, started,
			fmt.Sprintf("jev attempt 1/1 → %s (parent %s)", ordered[0].Model.ID, plan.Asked))
		return
	}
	s.tryChatRoutes(w, r, source, keyID, ordered, body, started)
}

func (s *Server) askJev(ctx context.Context, state string, criteria map[string]string) (*jevChoiceAnswer, bool) {
	if s.jevAsk != nil {
		return s.jevAsk(ctx, state, criteria)
	}
	return s.askSystemOne(ctx, state, criteria)
}

func (s *Server) askSystemOne(ctx context.Context, state string, criteria map[string]string) (*jevChoiceAnswer, bool) {
	if s.Store == nil {
		return nil, true
	}
	base, key, _, enabled, err := s.Store.ProviderSecret("typesafe")
	if err != nil || !enabled || strings.TrimSpace(key) == "" {
		return nil, true
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return nil, false
	}
	if !strings.HasSuffix(base, "/systemone") {
		base += "/systemone"
	}
	questions := map[string]any{
		"route": map[string]any{
			"type":         "choice",
			"instructions": "Which of these configured models is the most appropriate for this request?",
			"criteria":     criteria,
		},
	}
	payload, err := json.Marshal(map[string]any{
		"model": "jev-latest", "state": state, "questions": questions,
	})
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, jevAskTimeout)
	defer cancel()
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json")
	header.Set("Authorization", "Bearer "+key)
	resp, err := s.OpenAI.Send(ctx, http.MethodPost, base, payload, header)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil || resp.StatusCode >= 400 {
		return nil, false
	}
	answer, ok := parseSystemOneChoice(raw)
	if !ok {
		return nil, false
	}
	return answer, false
}

func parseSystemOneChoice(raw []byte) (*jevChoiceAnswer, bool) {
	var body struct {
		Answers struct {
			Route struct {
				Type          string             `json:"type"`
				Choice        string             `json:"choice"`
				Probabilities map[string]float64 `json:"probabilities"`
				Confidence    *float64           `json:"confidence"`
			} `json:"route"`
		} `json:"answers"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil, false
	}
	route := body.Answers.Route
	if route.Type != "choice" || strings.TrimSpace(route.Choice) == "" || route.Probabilities == nil || route.Confidence == nil {
		return nil, false
	}
	if *route.Confidence < 0 || *route.Confidence > 1 {
		return nil, false
	}
	return &jevChoiceAnswer{
		Choice: strings.TrimSpace(route.Choice), Probabilities: route.Probabilities, Confidence: *route.Confidence,
	}, true
}
