package oauthpub

import "testing"

func TestGitHubCopilotDefaultMatchesPublishedClient(t *testing.T) {
	if got := Resolve("github_copilot_id", ""); got != "Iv1.b507a08c87ecfe98" {
		t.Fatalf("github copilot client id = %q", got)
	}
}

func TestEnvOverridesEmbeddedDefault(t *testing.T) {
	t.Setenv("CODEX_OAUTH_CLIENT_ID", "app-from-env")
	if got := Resolve("codex_id", "CODEX_OAUTH_CLIENT_ID"); got != "app-from-env" {
		t.Fatalf("override = %q", got)
	}
}

func TestOtherPublicDefaultsArePresent(t *testing.T) {
	for _, key := range []string{"codex_id", "claude_id", "kimi_id", "grok_id", "antigravity_id", "antigravity_alt"} {
		if Resolve(key, "") == "" {
			t.Fatalf("empty public id %s", key)
		}
	}
}
