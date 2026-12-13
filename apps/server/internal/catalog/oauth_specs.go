package catalog

import "os"

// OAuthSpec is a public authorization-code or device-code login.
// Client secrets from other products are not embedded. A default client id is
// set only for GitHub's published Copilot device client, which is already a
// public identifier. Every other provider reads its client id from the environment.
type OAuthSpec struct {
	Flow         string
	DeviceURL    string
	AuthorizeURL string
	TokenURL     string
	Scopes       string
	ClientIDEnv  string
	ClientID     string
	// FromBase builds the device and token URLs from the saved enterprise base URL.
	FromBase bool
}

// OAuth reports a sign-in flow when this provider has one.
func OAuth(slug string) (OAuthSpec, bool) {
	spec, ok := oauthSpecs[slug]
	if !ok {
		return OAuthSpec{}, false
	}
	if env := os.Getenv(spec.ClientIDEnv); env != "" {
		spec.ClientID = env
	}
	return spec, true
}

// GitHub's published VS Code Copilot OAuth client id. It is a public device-flow
// identifier, not a client secret, and GITHUB_OAUTH_CLIENT_ID replaces it.
const githubCopilotClientID = "Iv1.b507a08c87ecfe98"

var oauthSpecs = map[string]OAuthSpec{
	"ghe-copilot": {
		Flow: "device", Scopes: "read:user", ClientIDEnv: "GHE_COPILOT_OAUTH_CLIENT_ID", FromBase: true,
	},
	"github-copilot": {
		Flow: "device", Scopes: "read:user", ClientIDEnv: "GITHUB_OAUTH_CLIENT_ID", ClientID: githubCopilotClientID,
		DeviceURL: "https://github.com/login/device/code",
		TokenURL:  "https://github.com/login/oauth/access_token",
	},
	"codex": {
		Flow: "pkce", Scopes: "openid profile email offline_access", ClientIDEnv: "CODEX_OAUTH_CLIENT_ID",
		AuthorizeURL: "https://auth.openai.com/oauth/authorize",
		TokenURL:     "https://auth.openai.com/oauth/token",
	},
	"xai-oauth": {
		Flow: "pkce", Scopes: "openid profile email offline_access grok-cli:access api:access", ClientIDEnv: "XAI_OAUTH_CLIENT_ID",
		AuthorizeURL: "https://auth.x.ai/oauth2/authorize",
		TokenURL:     "https://auth.x.ai/oauth2/token",
	},
	"kimi-coding": {
		Flow: "device", ClientIDEnv: "KIMI_CODING_OAUTH_CLIENT_ID",
		DeviceURL: "https://auth.kimi.com/api/oauth/device_authorization",
		TokenURL:  "https://auth.kimi.com/api/oauth/token",
	},
	"kilocode": {
		Flow: "device", ClientIDEnv: "KILOCODE_OAUTH_CLIENT_ID",
		DeviceURL: "https://api.kilo.ai/api/device-auth/codes",
		TokenURL:  "https://api.kilo.ai/api/device-auth/codes",
	},
}
