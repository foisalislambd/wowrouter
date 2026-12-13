package safety

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"
)

// UsageStat is one model's local usage, fed from the store by the HTTP
// layer so this package stays storage-free.
type UsageStat struct {
	ModelID          string  `json:"modelId"`
	Requests         int     `json:"requests"`
	Errors           int     `json:"errors"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	CostUSD          float64 `json:"costUsd"`
}

// Radar is the local-only leaderboard/gamification view. Nothing here
// leaves the machine unless the user separately opts in to sharing.
type Radar struct {
	TotalRequests int         `json:"totalRequests"`
	TotalErrors   int         `json:"totalErrors"`
	TotalTokens   int         `json:"totalTokens"`
	TotalCostUSD  float64     `json:"totalCostUsd"`
	Models        []UsageStat `json:"models"` // leaderboard, most requests first
	Level         int         `json:"level"`
	LevelName     string      `json:"levelName"`
	NextLevelAt   int         `json:"nextLevelAt"` // requests needed for the next level, 0 at max
	Badges        []string    `json:"badges"`
	Sharing       bool        `json:"sharing"` // filled in by the HTTP layer
}

var radarLevels = []struct {
	at   int
	name string
}{
	{0, "Starter"},
	{100, "Explorer"},
	{1000, "Power user"},
	{10000, "Router pro"},
	{100000, "Gateway legend"},
}

// ComputeRadar derives the leaderboard and gamification state from local
// usage rows.
func ComputeRadar(rows []UsageStat) Radar {
	out := Radar{Models: []UsageStat{}, Badges: []string{}}
	out.Models = append(out.Models, rows...)
	sort.Slice(out.Models, func(i, j int) bool {
		if out.Models[i].Requests != out.Models[j].Requests {
			return out.Models[i].Requests > out.Models[j].Requests
		}
		return out.Models[i].ModelID < out.Models[j].ModelID
	})
	for _, row := range rows {
		out.TotalRequests += row.Requests
		out.TotalErrors += row.Errors
		out.TotalTokens += row.PromptTokens + row.CompletionTokens
		out.TotalCostUSD += row.CostUSD
	}
	for i, level := range radarLevels {
		if out.TotalRequests >= level.at {
			out.Level = i + 1
			out.LevelName = level.name
			out.NextLevelAt = 0
			if i+1 < len(radarLevels) {
				out.NextLevelAt = radarLevels[i+1].at
			}
		}
	}
	if len(rows) >= 5 {
		out.Badges = append(out.Badges, "Model explorer: 5+ models used")
	}
	if len(rows) >= 20 {
		out.Badges = append(out.Badges, "Model collector: 20+ models used")
	}
	if out.TotalTokens >= 1_000_000 {
		out.Badges = append(out.Badges, "Million tokens routed")
	}
	if out.TotalRequests >= 1000 && out.TotalErrors*100 < out.TotalRequests {
		out.Badges = append(out.Badges, "Reliable: under 1% errors over 1000+ requests")
	}
	return out
}

// ShareRadar posts the radar summary to the user-configured URL. The HTTP
// layer calls this only when sharing was explicitly opted in; there is no
// default destination.
func ShareRadar(ctx context.Context, shareURL string, radar Radar) error {
	if shareURL == "" {
		return fmt.Errorf("no radar share URL is configured")
	}
	payload, err := json.Marshal(map[string]any{
		"source":        "wowrouter",
		"at":            time.Now().UTC().Format(time.RFC3339),
		"totalRequests": radar.TotalRequests,
		"totalTokens":   radar.TotalTokens,
		"level":         radar.Level,
		"levelName":     radar.LevelName,
		"badges":        radar.Badges,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, shareURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("radar share failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("radar share endpoint returned %s", resp.Status)
	}
	return nil
}
