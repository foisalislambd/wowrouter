package catalog

import "testing"

func TestChatURLDoesNotDoubleAFullPath(t *testing.T) {
	got := ChatURL("https://api.example/v1/chat/completions", "/chat/completions")
	if got != "https://api.example/v1/chat/completions" {
		t.Fatal(got)
	}
	got = ChatURL("https://chatgpt.com/backend-api/codex", "/responses")
	if got != "https://chatgpt.com/backend-api/codex/responses" {
		t.Fatal(got)
	}
}

func TestCodexUsesResponsesAndWebProvidersUseExecutors(t *testing.T) {
	codex := For("codex")
	if codex.Format != FormatResponses || codex.Path != "/responses" || codex.AccountHeader != "chatgpt-account-id" {
		t.Fatalf("%+v", codex)
	}
	if codex.Headers["Openai-Beta"] == "" {
		t.Fatal("missing codex beta header")
	}
	web := For("chatgpt-web")
	if web.Unsupported || web.Format != FormatExecutor {
		t.Fatal("chatgpt-web should use the web executor")
	}
	cursor := For("cursor-api")
	if cursor.Format != FormatExecutor {
		t.Fatal("cursor-api should use the agent executor")
	}
	by := map[string]Provider{}
	for _, provider := range All() {
		by[provider.Slug] = provider
	}
	if by["chatgpt-web"].Protocol != ProtocolExecutor {
		t.Fatal(by["chatgpt-web"].Protocol)
	}
	if by["cursor-api"].Protocol != ProtocolExecutor || by["kiro"].Protocol != ProtocolExecutor || by["grok-web"].Protocol != ProtocolExecutor {
		t.Fatalf("cursor %s kiro %s grok %s", by["cursor-api"].Protocol, by["kiro"].Protocol, by["grok-web"].Protocol)
	}
	if by["arcee"].DefaultBaseURL != "https://api.arcee.ai/api/v1" {
		t.Fatal(by["arcee"].DefaultBaseURL)
	}
	if by["freetheai"].DefaultBaseURL != "https://api.freetheai.org/v1" {
		t.Fatal(by["freetheai"].DefaultBaseURL)
	}
	if by["gitlawb"].DefaultBaseURL != "https://api.twigpine.com/v1" {
		t.Fatal(by["gitlawb"].DefaultBaseURL)
	}
	if by["siliconflow"].DefaultBaseURL != "https://api.siliconflow.com/v1" {
		t.Fatal(by["siliconflow"].DefaultBaseURL)
	}
	if by["siliconflow-cn"].DefaultBaseURL != "https://api.siliconflow.cn/v1" {
		t.Fatal("missing china host")
	}
	if by["xai-oauth"].Protocol != ProtocolOpenAIChat || by["kimi-coding"].Protocol != ProtocolAnthropic {
		t.Fatalf("oauth enable xai=%s kimi=%s", by["xai-oauth"].Protocol, by["kimi-coding"].Protocol)
	}
	if _, ok := by["88api"]; !ok {
		t.Fatal("missing provider 88api was not added")
	}
	headers := For("openrouter").Headers
	if headers["HTTP-Referer"] == "" || headers["X-Title"] == "" {
		t.Fatalf("%v", headers)
	}
	if For("cline").Headers["X-Title"] != "Cline" {
		t.Fatal(For("cline").Headers)
	}
	if _, ok := OAuth("github-copilot"); !ok {
		t.Fatal("github copilot oauth missing")
	}
	codexAuth, ok := OAuth("codex")
	if !ok || codexAuth.ClientID == "" || codexAuth.Extra["prompt"] != "login" {
		t.Fatal("codex public client missing")
	}
	if kimi, ok := OAuth("kimi-coding"); !ok || kimi.ClientID == "" {
		t.Fatal("kimi public client missing")
	}
	if xai, ok := OAuth("xai-oauth"); !ok || xai.ClientID == "" {
		t.Fatal("xai public client missing")
	}
	if claude, ok := OAuth("anthropic"); !ok || claude.ClientID == "" || claude.RedirectURI == "" {
		t.Fatal("claude code public client missing")
	}
}

func TestMigrateMovedBases(t *testing.T) {
	next, ok := MigrateBase("arcee", "https://conductor.arcee.ai/v1")
	if !ok || next != "https://api.arcee.ai/api/v1" {
		t.Fatalf("%s %v", next, ok)
	}
	next, ok = MigrateBase("gitlawb", "https://opengateway.gitlawb.com/v1/xiaomi-mimo")
	if !ok || next != "https://api.twigpine.com/v1" {
		t.Fatalf("%s %v", next, ok)
	}
	next, ok = MigrateBase("gcore", "https://model-<deployment>-<project>-<account>.ai.gcore.dev/v1")
	if !ok || next != "" {
		t.Fatalf("gcore template should clear, got %q %v", next, ok)
	}
}
