// Package copilot exchanges a GitHub access token for a Copilot API token
// and builds the editor headers the Copilot API expects.
package copilot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"airoute/server/internal/oauthflow"
)

const (
	tokenURL   = "https://api.github.com/copilot_internal/v2/token"
	apiVersion = "2026-08-01"
	cliVersion = "1.0.91"
)

// Headers are the Copilot CLI editor headers for a chat call.
// The machine id stays stable for this process.
func Headers(session string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+strings.TrimSpace(session))
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json, text/event-stream")
	header.Set("copilot-integration-id", "copilot-developer-cli")
	header.Set("editor-version", "copilot/"+cliVersion)
	header.Set("user-agent", "copilot/"+cliVersion+" (linux) term/unknown")
	header.Set("openai-intent", "conversation-agent")
	header.Set("x-interaction-type", "conversation-user")
	header.Set("copilot-harness-id", "copilot-sdk")
	header.Set("x-github-api-version", apiVersion)
	header.Set("x-client-machine-id", machineID)
	header.Set("X-Initiator", "user")
	return header
}

// RefreshHeaders are the headers for the GitHub token exchange.
func RefreshHeaders(githubToken string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "token "+strings.TrimSpace(githubToken))
	header.Set("Accept", "application/json")
	header.Set("User-Agent", "GithubCopilot/1.0")
	header.Set("Editor-Version", "copilot/"+cliVersion)
	header.Set("Editor-Plugin-Version", "copilot/"+cliVersion)
	return header
}

type cacheEntry struct {
	token   string
	expires time.Time
}

var (
	cacheMu   sync.Mutex
	cache     = map[string]cacheEntry{}
	machineID = "wowrouter-local"
)

// Session returns the token Copilot chat should send.
// A saved Copilot session is used as-is. A GitHub access token is exchanged.
func Session(ctx context.Context, do func(req *http.Request) (*http.Response, error), saved string) (string, error) {
	token := oauthflow.Decode(saved)
	access := strings.TrimSpace(token.AccessToken)
	if access == "" {
		return "", nil
	}
	if !needsExchange(access) {
		return access, nil
	}
	cacheMu.Lock()
	if hit, ok := cache[access]; ok && time.Now().Before(hit.expires) {
		cacheMu.Unlock()
		return hit.token, nil
	}
	cacheMu.Unlock()
	if do == nil {
		return access, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}
	req.Header = RefreshHeaders(access)
	resp, err := do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", errStatus(resp.StatusCode, payload)
	}
	var parsed struct {
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil || parsed.Token == "" {
		return "", errStatus(resp.StatusCode, payload)
	}
	expires := time.Now().Add(20 * time.Minute)
	if parsed.ExpiresAt > 0 {
		expires = time.Unix(parsed.ExpiresAt, 0).Add(-time.Minute)
	}
	cacheMu.Lock()
	cache[access] = cacheEntry{token: parsed.Token, expires: expires}
	cacheMu.Unlock()
	return parsed.Token, nil
}

func needsExchange(token string) bool {
	return strings.HasPrefix(token, "gho_") || strings.HasPrefix(token, "ghu_") || strings.HasPrefix(token, "github_pat_")
}

type statusError struct {
	status int
	body   string
}

func (e statusError) Error() string {
	if e.body == "" {
		return "copilot token exchange failed"
	}
	return e.body
}

func errStatus(status int, payload []byte) error {
	text := strings.TrimSpace(string(payload))
	if len(text) > 180 {
		text = text[:180]
	}
	return statusError{status: status, body: text}
}
