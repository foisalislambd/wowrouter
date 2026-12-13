package catalog

// staticHeaders are provider requirements copied as data from the MIT-licensed
// OmniRoute registry (commit 6712946e).
// Copyright (c) 2026 Cheaper Inference - Created by Diego Souza https://github.com/diegosouzapw
// Product titles and user agents identify WowRouter. Protocol flags (X-Product,
// x-codebuddy-request, and similar) keep the upstream values those APIs check.
// Integration ids that a vendor registered for a different client are not reused.
var staticHeaders = map[string]map[string]string{
	"openrouter": {
		"HTTP-Referer": "https://github.com/foisalislambd/wowrouter",
		"X-Title":      "WowRouter",
	},
	"orcarouter": {
		"HTTP-Referer": "https://github.com/foisalislambd/wowrouter",
		"X-Title":      "WowRouter",
	},
	"api-airforce": {
		"HTTP-Referer": "https://github.com/foisalislambd/wowrouter",
		"X-Title":      "WowRouter",
	},
	"perplexity":       {"X-Pplx-Integration": "wowrouter"},
	"perplexity-agent": {"X-Pplx-Integration": "wowrouter"},
	"cline": {
		"HTTP-Referer": "https://cline.bot",
		"X-Title":      "Cline",
	},
	"clinepass": {
		"HTTP-Referer": "https://cline.bot",
		"X-Title":      "Cline",
	},
	"kilocode": {"X-KILOCODE-EDITORNAME": "WowRouter"},
	"megabrain": {
		"X-KILOCODE-EDITORNAME": "WowRouter",
		"X-KILOCODE-FEATURE":    "wowrouter",
	},
	"qoder":    {"User-Agent": "Qoder-Cli"},
	"routeway": {"User-Agent": "WowRouter/1.6.0"},
	"navy":     {"User-Agent": "WowRouter/1.6.0"},
	"meldport": {"X-Meldport-Funding": "promo"},
	"codebuddy-cn": {
		"X-Product":           "SaaS",
		"X-IDE-Type":          "CLI",
		"X-IDE-Name":          "CLI",
		"x-requested-with":    "XMLHttpRequest",
		"x-codebuddy-request": "1",
	},
	"codebuddy-intl": {
		"X-Product":           "SaaS",
		"X-IDE-Type":          "CLI",
		"X-IDE-Name":          "CLI",
		"X-IDE-Version":       "2.175.0",
		"x-requested-with":    "XMLHttpRequest",
		"x-codebuddy-request": "1",
	},
	"gitlawb-gmi": {
		"User-Agent":   "WowRouter/1.6.0",
		"X-Title":      "WowRouter",
		"HTTP-Referer": "https://github.com/foisalislambd/wowrouter",
	},
}

// HeaderNames reports the built-in header names for a provider, for the panel.
func HeaderNames(slug string) []string {
	wire := For(slug)
	names := make([]string, 0, len(wire.Headers))
	for name := range wire.Headers {
		names = append(names, name)
	}
	return names
}
