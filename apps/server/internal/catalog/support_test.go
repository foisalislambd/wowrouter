package catalog

import "testing"

func TestSupportedProvidersLeaveTheRestUnsupported(t *testing.T) {
	by := map[string]Provider{}
	for _, provider := range All() {
		by[provider.Slug] = provider
	}
	working := []string{
		"inflection", "clarifai", "eden-ai", "piapi", "kong-ai-gateway", "inceptron",
		"clova-studio", "codex-cloud", "gitlab-duo", "bedrock", "sap-ai-core",
		"jules", "devin", "comfyui", "duckduckgo-web", "ghe-copilot", "copilot-web",
		"kiro", "cursor", "amazon-q", "antigravity", "grok-web", "claude-web", "deepseek-web", "t3-web",
	}
	for _, slug := range working {
		provider, ok := by[slug]
		if !ok {
			t.Fatalf("missing %s", slug)
		}
		if provider.Protocol == ProtocolUnsupported || provider.Protocol == "" {
			t.Fatalf("%s still unsupported", slug)
		}
	}
	still := []string{
		"puter", "chipotle", "sharedchat", "openinference", "zed",
	}
	for _, slug := range still {
		provider, ok := by[slug]
		if !ok {
			t.Fatalf("missing %s", slug)
		}
		if provider.Protocol != ProtocolUnsupported {
			t.Fatalf("%s protocol = %s", slug, provider.Protocol)
		}
	}
	// OmniRoute-parity executors: the 44 previously-off providers.
	for _, slug := range []string{
		"adapta-web", "blackbox-web", "chatgpt-web", "chatgpt-web-codex", "chatplayground",
		"cloudflare-playground", "command-code", "conol-web", "copilot-m365-web", "devin-desktop",
		"doubao-web", "gemini-web", "huggingchat", "hyperagent", "inner-ai", "kimi-web",
		"lmarena", "maxai", "muse-spark-web", "notion-web", "notrack-web", "perplexity-web",
		"poe-web", "promptql", "syntx", "tencent-aistudio-web", "tinycms-web", "twinmind",
		"uc", "v0-vercel-web", "venice-web", "veoaifree-web", "yuanbao-web", "zai-web",
		"zed-hosted", "auggie", "codex-app-server", "devin-cli", "devin-cli-agentic",
		"zcode", "qwenwork", "qwenwork-enterprise",
	} {
		provider, ok := by[slug]
		if !ok {
			t.Fatalf("missing parity provider %s", slug)
		}
		if provider.Protocol != ProtocolExecutor {
			t.Fatalf("%s protocol = %s, want executor", slug, provider.Protocol)
		}
		if len(provider.Models) == 0 {
			t.Fatalf("%s has no models", slug)
		}
	}
	for _, slug := range []string{"renderhour", "adobe-firefly"} {
		if by[slug].Protocol != ProtocolMedia || len(by[slug].Models) == 0 {
			t.Fatalf("%s protocol = %s models = %d, want native_media with models", slug, by[slug].Protocol, len(by[slug].Models))
		}
	}
	for _, slug := range []string{"baidu", "qianfan", "apito", "teamorouter", "lightning-ai", "uncensored-chat"} {
		provider, ok := by[slug]
		if !ok || provider.Protocol == ProtocolUnsupported || provider.DefaultBaseURL == "" {
			t.Fatalf("missing provider %s not added correctly: %+v", slug, provider)
		}
	}
	if by["poe-web"].DefaultBaseURL != "https://www.poe.com" {
		t.Fatal("poe-web base url")
	}
	if by["inflection"].DefaultBaseURL == "" || by["jules"].DefaultBaseURL != "https://jules.googleapis.com" {
		t.Fatal("base urls were not upgraded")
	}
	if len(by["comfyui"].Models) == 0 || len(by["jules"].Models) == 0 {
		t.Fatal("expected a default model")
	}
}
