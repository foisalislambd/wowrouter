package catalog

import (
	"os"

	"airoute/server/internal/oauthpub"
)

// OAuthSpec is a public authorization-code or device-code login.
// Public PKCE client ids that OmniRoute ships are filled from oauthpub.
// An environment variable replaces that default. Kilo Code's device flow needs no client id.
type OAuthSpec struct {
	Flow            string
	DeviceURL       string
	AuthorizeURL    string
	TokenURL        string
	Scopes          string
	ClientIDEnv     string
	ClientID        string
	PublicID        string
	ClientSecretEnv string
	ClientSecret    string
	PublicSecret    string
	RedirectURI     string
	Extra           map[string]string
	// FromBase builds the device and token URLs from the saved enterprise base URL.
	FromBase bool
}

// OAuth reports a sign-in flow when this provider has one.
func OAuth(slug string) (OAuthSpec, bool) {
	spec, ok := oauthSpecs[slug]
	if !ok {
		return OAuthSpec{}, false
	}
	if spec.ClientIDEnv != "" && os.Getenv(spec.ClientIDEnv) != "" {
		spec.ClientID = oauthpub.Resolve(spec.PublicID, spec.ClientIDEnv)
	} else if spec.ClientID == "" && spec.PublicID != "" {
		spec.ClientID = oauthpub.Resolve(spec.PublicID, "")
	}
	if spec.ClientSecretEnv != "" && os.Getenv(spec.ClientSecretEnv) != "" {
		spec.ClientSecret = oauthpub.Resolve(spec.PublicSecret, spec.ClientSecretEnv)
	} else if spec.ClientSecret == "" && spec.PublicSecret != "" {
		spec.ClientSecret = oauthpub.Resolve(spec.PublicSecret, "")
	}
	return spec, true
}

// GitHub's published VS Code Copilot OAuth client id. It is a public device-flow
// identifier, not a client secret, and GITHUB_OAUTH_CLIENT_ID replaces it.
const githubCopilotClientID = "Iv1.b507a08c87ecfe98"

var oauthSpecs = map[string]OAuthSpec{
	"ghe-copilot": {
		Flow: "device", Scopes: "read:user", ClientIDEnv: "GHE_COPILOT_OAUTH_CLIENT_ID", PublicID: "github_copilot_id", FromBase: true,
	},
	"github-copilot": {
		Flow: "device", Scopes: "read:user", ClientIDEnv: "GITHUB_OAUTH_CLIENT_ID", ClientID: githubCopilotClientID, PublicID: "github_copilot_id",
		DeviceURL: "https://github.com/login/device/code",
		TokenURL:  "https://github.com/login/oauth/access_token",
	},
	"codex": {
		Flow: "pkce", Scopes: "openid profile email offline_access", ClientIDEnv: "CODEX_OAUTH_CLIENT_ID", PublicID: "codex_id",
		AuthorizeURL: "https://auth.openai.com/oauth/authorize",
		TokenURL:     "https://auth.openai.com/oauth/token",
		Extra: map[string]string{
			"id_token_add_organizations": "true",
			"codex_cli_simplified_flow":  "true",
			"originator":                 "codex_cli_rs",
			"prompt":                     "login",
		},
	},
	"xai-oauth": {
		Flow: "pkce", Scopes: "openid profile email offline_access grok-cli:access api:access", ClientIDEnv: "XAI_OAUTH_CLIENT_ID", PublicID: "grok_id",
		AuthorizeURL: "https://auth.x.ai/oauth2/authorize",
		TokenURL:     "https://auth.x.ai/oauth2/token",
	},
	"anthropic": {
		Flow: "pkce", Scopes: "org:create_api_key user:profile user:inference user:sessions:claude_code user:mcp_servers",
		ClientIDEnv: "CLAUDE_OAUTH_CLIENT_ID", PublicID: "claude_id",
		AuthorizeURL: "https://claude.ai/oauth/authorize",
		TokenURL:     "https://api.anthropic.com/v1/oauth/token",
		RedirectURI:  "https://platform.claude.com/oauth/code/callback",
	},
	"antigravity": {
		Flow: "pkce", Scopes: "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile https://www.googleapis.com/auth/cclog https://www.googleapis.com/auth/experimentsandconfigs",
		ClientIDEnv: "ANTIGRAVITY_OAUTH_CLIENT_ID", PublicID: "antigravity_id",
		ClientSecretEnv: "ANTIGRAVITY_OAUTH_CLIENT_SECRET", PublicSecret: "antigravity_alt",
		AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
	},
	"agy": {
		Flow: "pkce", Scopes: "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile https://www.googleapis.com/auth/cclog https://www.googleapis.com/auth/experimentsandconfigs",
		ClientIDEnv: "ANTIGRAVITY_OAUTH_CLIENT_ID", PublicID: "antigravity_id",
		ClientSecretEnv: "ANTIGRAVITY_OAUTH_CLIENT_SECRET", PublicSecret: "antigravity_alt",
		AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
	},
	"kimi-coding": {
		Flow: "device", ClientIDEnv: "KIMI_CODING_OAUTH_CLIENT_ID", PublicID: "kimi_id",
		DeviceURL: "https://auth.kimi.com/api/oauth/device_authorization",
		TokenURL:  "https://auth.kimi.com/api/oauth/token",
	},
	"kilocode": {
		// Kilo's device sign-in needs no OAuth client id (OmniRoute ships
		// none either). KILOCODE_OAUTH_CLIENT_ID is not required; pasting
		// a Kilo API key from app.kilo.ai also works.
		Flow:      "device",
		DeviceURL: "https://api.kilo.ai/api/device-auth/codes",
		TokenURL:  "https://api.kilo.ai/api/device-auth/codes",
	},
	"grok-cli": {
		Flow: "pkce", Scopes: "openid profile email offline_access grok-cli:access", ClientIDEnv: "XAI_OAUTH_CLIENT_ID", PublicID: "grok_id",
		AuthorizeURL: "https://auth.x.ai/oauth2/authorize",
		TokenURL:     "https://auth.x.ai/oauth2/token",
	},
	"openference": {
		Flow: "pkce", Scopes: "openid profile email model:invoke offline_access", PublicID: "openference_id",
		AuthorizeURL: "https://openference.com/app/oauth/authorize",
		TokenURL:     "https://openference.com/oauth/token",
	},
	"renderhour": {
		Flow: "pkce", PublicID: "renderhour_id",
		AuthorizeURL: "https://renderhour.com/oauth/authorize",
		TokenURL:     "https://renderhour.com/api/oauth/token",
	},
	"muse-code": {
		Flow: "device", ClientIDEnv: "MUSE_CODE_OAUTH_CLIENT_ID", PublicID: "muse_id",
		DeviceURL: "https://auth.meta.com/oidc/device/authorization/",
		TokenURL:  "https://auth.meta.com/oidc/device/token/",
	},
}
