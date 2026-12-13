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
	if xAPIKey[slug] {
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
	case "cursor", "cursor-api":
		return Wire{
			Unsupported: true,
			Reason: "Cursor's agent API is a private protobuf RPC at api2.cursor.sh, not OpenAI chat. " +
				"WowRouter does not ship that client. An OpenAI-shaped call to this host fails, so the provider is hidden from chat. " +
				"Paste the key only if a future executor is added. Sign-in client ids are not bundled.",
		}, true
	case "kiro", "amazon-q", "antigravity", "agy":
		return Wire{
			Unsupported: true,
			Reason: "This subscription speaks a private IDE protocol. WowRouter does not reimplement it, and proxying it can violate the service terms. " +
				"The entry stays in the catalog so it is not offered as a working OpenAI route.",
		}, true
	default:
		return Wire{}, false
	}
}

// applyWire hides providers whose advertised OpenAI path cannot succeed.
func applyWire(providers []Provider) []Provider {
	for i := range providers {
		wire := For(providers[i].Slug)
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

// unofficialWeb lists browser-session providers. Shipping them as
// base+/chat/completions returns 404 or an HTML login page.
const webTerms = "Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. " +
	"Driving a signed-in website from a third-party router may violate that site's terms."

var unofficialWeb = map[string]string{
	"adapta-web":           webTerms,
	"blackbox-web":         webTerms,
	"chatgpt-web":          webTerms,
	"chatgpt-web-codex":    webTerms,
	"claude-web":           webTerms,
	"conol-web":            webTerms,
	"copilot-m365-web":     webTerms,
	"deepseek-web":         webTerms,
	"doubao-web":           webTerms,
	"gemini-web":           webTerms,
	"grok-web":             webTerms,
	"huggingchat":          webTerms,
	"hyperagent":           webTerms,
	"inner-ai":             webTerms,
	"kimi-web":             webTerms,
	"lmarena":              webTerms,
	"maxai":                webTerms,
	"muse-spark-web":       webTerms,
	"notion-web":           webTerms,
	"perplexity-web":       webTerms,
	"t3-web":               webTerms,
	"tencent-aistudio-web": webTerms,
	"tinycms-web":          webTerms,
	"uc":                   webTerms,
	"veoaifree-web":        webTerms,
	"yuanbao-web":          webTerms,
	"zai-web":              webTerms,
	"command-code":         webTerms,
	"zed-hosted":           webTerms,
	"devin-desktop":        webTerms,
	"promptql":             webTerms,
}

// xAPIKey providers reject a lone Authorization bearer header.
var xAPIKey = map[string]bool{
	"agentrouter": true, "bailian-coding-plan": true, "pioneer": true,
	"tabitoken": true, "uc-direct": true, "kimi-coding-apikey": true,
	"scaledown": true,
}
