package catalog

import "strings"

// Wire is how a chat call is signed and where it is sent.
// Format "responses" posts a Responses API body. Format "openai" posts chat completions.
// Auth is bearer, cookie, or x-api-key.
type Wire struct {
	Path    string
	Format  string
	Auth    string
	Headers map[string]string
	// AccountHeader is set from the saved token JSON when that object has account_id.
	AccountHeader string
	Unsupported   bool
	Reason        string
}

const (
	FormatOpenAI    = "openai"
	FormatResponses = "responses"
	FormatExecutor  = "executor"
)

// ChatURL joins a base URL with a chat path once. A base that already ends
// with that path is left alone, so a full upstream URL is not doubled.
func ChatURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if path == "" {
		path = "/chat/completions"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if strings.HasSuffix(strings.ToLower(base), strings.ToLower(path)) {
		return base
	}
	return base + path
}

// For returns the request profile for a provider slug.
func For(slug string) Wire {
	slug = strings.TrimSpace(slug)
	if wire, ok := specialWire(slug); ok {
		return wire
	}
	wire := Wire{Path: "/chat/completions", Format: FormatOpenAI, Auth: "bearer", Headers: cloneHeaders(staticHeaders[slug])}
	if UsesSessionCookie(slug) {
		wire.Auth = "cookie"
	}
	if xAPIKey[slug] || listGapXAPIKey[slug] {
		wire.Auth = "x-api-key"
	}
	if reason, hide := unofficialWeb[slug]; hide {
		wire.Unsupported = true
		wire.Reason = reason
	}
	return wire
}

func cloneHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func specialWire(slug string) (Wire, bool) {
	switch slug {
	case "codex":
		return Wire{
			Path:          "/responses",
			Format:        FormatResponses,
			Auth:          "bearer",
			AccountHeader: "chatgpt-account-id",
			Headers: map[string]string{
				"Version":     "0.165.0",
				"Openai-Beta": "responses_websockets=2026-02-06",
				"User-Agent":  "codex-cli/0.165.0",
				"originator":  "codex-cli",
			},
		}, true
	case "cursor", "cursor-api", "kiro", "amazon-q", "antigravity", "agy",
		"grok-web", "deepseek-web", "claude-web", "t3-web",
		"adapta-web", "blackbox-web", "chatgpt-web", "chatgpt-web-codex",
		"chatplayground", "command-code", "conol-web", "copilot-m365-web",
		"devin-desktop", "doubao-web", "gemini-web", "huggingchat",
		"hyperagent", "inner-ai", "kimi-web", "lmarena", "maxai",
		"muse-spark-web", "notion-web", "notrack-web", "perplexity-web",
		"poe-web", "promptql", "syntx", "tencent-aistudio-web", "tinycms-web",
		"twinmind", "uc", "v0-vercel-web", "venice-web", "veoaifree-web",
		"yuanbao-web", "zai-web", "zed-hosted", "cloudflare-playground",
		"auggie", "codex-app-server", "devin-cli", "devin-cli-agentic",
		"zcode", "qwenwork", "qwenwork-enterprise",
		"replicate", "nlpcloud", "oneminai", "trae", "freebuff", "kie",
		"qoder", "dario", "grok-cli", "minimax-code", "gitlab", "gitlab-duo":
		return Wire{Format: FormatExecutor}, true
	default:
		return Wire{}, false
	}
}

// applyWire hides providers whose advertised OpenAI path cannot succeed.
func applyWire(providers []Provider) []Provider {
	for i := range providers {
		wire := For(providers[i].Slug)
		if wire.Format == FormatExecutor {
			providers[i].Protocol = ProtocolExecutor
			continue
		}
		if !wire.Unsupported {
			continue
		}
		// A hand-written protocol such as DuckDuckGo or a session paste stays.
		switch providers[i].Protocol {
		case ProtocolDuck, ProtocolSession, ProtocolOAuthDevice, ProtocolComfy, ProtocolCloudAgent,
			ProtocolGitLab, ProtocolBedrock, ProtocolSAP, ProtocolClova:
			continue
		}
		providers[i].Protocol = ProtocolUnsupported
		if wire.Reason != "" {
			providers[i].Summary = wire.Reason
		}
	}
	return providers
}

// unofficialWeb lists browser-session providers with no executor yet.
// The OmniRoute-parity executors emptied this list; it stays as the
// mechanism for turning a future web-login row off honestly.
// Web-login executors drive a signed-in website session; doing so from a
// third-party router may violate that site's terms. Summaries say so.

var unofficialWeb = map[string]string{}

// xAPIKey providers reject a lone Authorization bearer header.
var xAPIKey = map[string]bool{
	"agentrouter": true, "bailian-coding-plan": true, "pioneer": true,
	"tabitoken": true, "uc-direct": true, "kimi-coding-apikey": true,
	"scaledown": true, "wayscloud": true, "gcore": true,
}
