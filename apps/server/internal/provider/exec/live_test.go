package exec

// Live executor harness. These tests call the real provider
// endpoints, so they only run when credentials are provided through
// the environment and skip cleanly everywhere else (including CI):
//
//	WOWROUTER_LIVE_<SLUG>_SECRET   credential for one provider, in
//	                               exactly the form the panel stores
//	                               (token, cookie header, or JSON).
//	                               <SLUG> is the catalog slug uppercased
//	                               with "-" replaced by "_", e.g.
//	                               WOWROUTER_LIVE_AGY_SECRET,
//	                               WOWROUTER_LIVE_ZAI_WEB_SECRET,
//	                               WOWROUTER_LIVE_CHATGPT_WEB_CODEX_SECRET.
//	WOWROUTER_LIVE_MODEL           model id for every provider run.
//	WOWROUTER_LIVE_<SLUG>_MODEL    model id for one provider; wins
//	                               over WOWROUTER_LIVE_MODEL.
//
// With neither model variable set, each provider uses the default in
// liveProviders below ("" lets the executor pick its own default).
// cloudflare-playground needs no credential; set
// WOWROUTER_LIVE_CLOUDFLARE_PLAYGROUND_SECRET=anonymous to opt in.
// chatgpt-web / chatgpt-web-codex / zai-web without a captcha proof
// additionally need the browser transport (WOWROUTER_BROWSER_TRANSPORT=1
// and a Chromium), exactly as in production.
//
// Example:
//
//	WOWROUTER_LIVE_AGY_SECRET='{"access_token":"...","project_id":"..."}' \
//	  go test ./internal/provider/exec/ -run TestLiveExecutors -v
//
// Secrets are read from the environment only and are never logged.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

type liveProvider struct {
	slug         string
	defaultModel string
}

var liveProviders = []liveProvider{
	{slug: "agy", defaultModel: ""}, // executor defaults to gemini-2.5-pro
	{slug: "zai-web", defaultModel: "glm-5.3"},
	{slug: "zed-hosted", defaultModel: "claude-sonnet-4-5"},
	{slug: "venice-web", defaultModel: "venice-default"},
	{slug: "uc", defaultModel: ""}, // executor defaults to claude-opus-46
	{slug: "gemini-web", defaultModel: ""},
	{slug: "chatgpt-web", defaultModel: ""},
	{slug: "chatgpt-web-codex", defaultModel: ""},
	{slug: "cloudflare-playground", defaultModel: ""},
}

func liveEnvName(slug, suffix string) string {
	return "WOWROUTER_LIVE_" + strings.ToUpper(strings.ReplaceAll(slug, "-", "_")) + suffix
}

func TestLiveExecutors(t *testing.T) {
	for _, provider := range liveProviders {
		t.Run(provider.slug, func(t *testing.T) {
			secret := os.Getenv(liveEnvName(provider.slug, "_SECRET"))
			if strings.TrimSpace(secret) == "" {
				t.Skipf("set %s to run the live %s test",
					liveEnvName(provider.slug, "_SECRET"), provider.slug)
			}
			model := os.Getenv(liveEnvName(provider.slug, "_MODEL"))
			if model == "" {
				model = os.Getenv("WOWROUTER_LIVE_MODEL")
			}
			if model == "" {
				model = provider.defaultModel
			}
			// Browser turns can take minutes; HTTP turns are fast.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			result, err := Chat(ctx, provider.slug, model, secret,
				[]byte(`{"messages":[{"role":"user","content":"Reply with the single word: ok"}]}`))
			if err != nil {
				t.Fatalf("live %s (model %q): status %d err %v",
					provider.slug, model, result.Status, err)
			}
			if strings.TrimSpace(result.Text) == "" {
				t.Fatalf("live %s (model %q): empty reply, status %d",
					provider.slug, model, result.Status)
			}
			t.Logf("live %s (model %q) status %d reply %q",
				provider.slug, model, result.Status, clip([]byte(result.Text)))
		})
	}
}
