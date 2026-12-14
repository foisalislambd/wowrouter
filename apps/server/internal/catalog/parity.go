package catalog

// parityOverrides wire the OmniRoute-parity executors into the catalog
// without editing catalog_generated.go. Models are seeded only when the
// generated row has none; live discovery still wins where implemented.

func chatModels(ids ...string) []Model {
	out := make([]Model, 0, len(ids))
	for _, id := range ids {
		out = append(out, Model{UpstreamID: id, DisplayName: id, Kind: KindChat, ContextWindow: 128000, MaxOutputTokens: 8192})
	}
	return out
}

func mediaModels(kind string, ids ...string) []Model {
	out := make([]Model, 0, len(ids))
	for _, id := range ids {
		out = append(out, Model{UpstreamID: id, DisplayName: id, Kind: kind})
	}
	return out
}

func parityOverrides() map[string]supportNote {
	return map[string]supportNote{
		"chatplayground":      {Protocol: ProtocolExecutor, BaseURL: "https://app.chatplayground.ai", Summary: "Unofficial web-login. Paste the Clerk __client and __session cookies (or a Clerk JWT) from app.chatplayground.ai. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("gpt-6.1-sol", "gpt-6-luna", "gemini-3.8-flash-l", "gemini-3.8-flash", "gemini-3.1-pro", "claude-opus-5-5", "claude-haiku-5-5", "claude-sonnet-5-5", "claude-fable-5-1", "kimi-k2.6", "deepseek-v4-pro", "deepseek-v4-flash", "grok-4.6", "mistral-large-3", "kimi-k3", "deepseek-r1", "llama-4-maverick", "llama-4-scout", "command-a", "command-r-plus", "minimax-m3", "qwen3.8-max", "qwen3.7-plus", "qwen3.6-flash", "nova-2-lite-v1", "mimo-v2.6-pro", "hy3", "grok-4.7", "glm-5.3", "glm-5.3-flash", "perplexity-sonar-reasoning-pro", "perplexity-sonar-pro", "perplexity-sonar")},
		"lmarena":             {Protocol: ProtocolExecutor, BaseURL: "https://arena.ai", Summary: "Unofficial web-login. Paste the full Cookie header from arena.ai (arena-auth-prod-v1 chunks are rejoined). Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("amazon.nova-pro-v1:0", "claude-haiku-4-5-20251001", "claude-sonnet-5", "claude-sonnet-5-high", "claude-sonnet-5-search", "deepseek-v4-pro-thinking", "dola-seed-2.0-preview-vision", "ernie-5.0-preview-1220", "gemini-2.5-pro-grounding", "gemini-3-flash-grounding", "gemini-3.1-flash-lite", "gemini-3.1-pro-preview", "gemini-3.6-flash", "gemma-4-26b-a4b", "gemma-4-31b", "glm-5.1", "glm-5.2 (max)", "glm-5v-turbo", "gpt-5.2-high", "gpt-5.2-search", "gpt-5.4-mini-high", "gpt-5.4-nano-high", "gpt-5.5-instant", "gpt-oss-120b", "grok-4.3", "grok-4.3/search", "grok-4.3/text", "grok-4.5", "hunyuan-vision-1.5-thinking", "hy3", "kimi-k2.6", "ling-2.5-1t", "longcat-2.0", "march26-chatbot1-public", "may26-chatbot4-public", "mercury-2", "mimo-v2.5", "mimo-v2.5-pro", "minimax-m3", "mistral-large-3", "mistral-medium-3.5", "mistral-small-2603", "nova-2-lite", "nvidia-nemotron-3-nano-30b-a3b-bf16", "nvidia-nemotron-3-super-120b-a12b", "nvidia-nemotron-3-ultra-550b-a55b-nvfp4", "o3-2025-04-16", "o3-search", "pteronura", "qwen3.5-397b-a17b", "qwen3.7-max", "qwen3.7-plus", "ring-2.5-1t", "significant-otter", "step-3.5-flash", "trinity-large-thinking")},
		"maxai":               {Protocol: ProtocolExecutor, BaseURL: "https://api.maxai.me", Summary: "Unofficial web-login. Paste the MaxAI credential JSON {accessToken, refreshToken, deviceId, userId}; signing is device-bound, a bare token cannot work. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("gpt-5.6-luna", "claude-haiku-4-5", "gemini-3-1-flash-lite", "grok-4-1-fast-non-reasoning", "llama-3.3-70b", "deepseek-v3.2", "gpt-5.6", "claude-5-sonnet", "grok-4-1-fast-reasoning", "gpt-5.6-thinking", "gemini-3.1-pro-preview", "grok-4.5", "deepseek-r1")},
		"poe-web":             {Protocol: ProtocolExecutor, BaseURL: "https://www.poe.com", Summary: "Unofficial web-login. Paste the p-b cookie from poe.com. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("gpt-4o", "gpt-4-turbo", "claude-3.5-sonnet", "claude-3-opus", "gemini-2.0-flash", "llama-3-70b", "mixtral-8x22b", "poe-default")},
		"promptql":            {Protocol: ProtocolExecutor, BaseURL: "https://data.prompt.ql.app", Summary: "Unofficial web-login. Paste the Bearer JWT from prompt.ql.app network requests. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("bedrock-claude-fable-5", "bedrock-claude-opus-5", "bedrock-claude-sonnet-4-5", "deepseek-v4-pro-0813", "deepseek-v4-flash-0731", "gemini-3.1-pro-preview", "gemini-3.7-flash", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "xai-grok-4-6", "kimi-k3", "glm-5.2", "minimax-m3")},
		"notion-web":          {Protocol: ProtocolExecutor, BaseURL: "https://app.notion.com", Summary: "Unofficial web-login. Paste the token_v2 cookie from app.notion.com. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("notion-ai", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.2", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-3-flash", "gemini-3.1-pro", "fable-5", "opus-5.5", "opus-5", "opus-4.8", "opus-4.7", "opus-4.6", "sonnet-5.5", "sonnet-5", "sonnet-4.6", "haiku-5.5", "haiku-4.5")},
		"hyperagent":          {Protocol: ProtocolExecutor, BaseURL: "https://hyperagent.com", Summary: "Unofficial web-login. Paste the full Cookie header from hyperagent.com. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("opus-latest", "claude-fable", "claude-opus-4.8", "claude-sonnet-5", "fable", "haiku", "opus", "opus-4.8", "sonnet")},
		"conol-web":           {Protocol: ProtocolExecutor, BaseURL: "https://conol.ai", Summary: "Unofficial web-login. Paste the __Secure-better-auth.session_token cookie from conol.ai. Model ids pass through. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("conol-default")},
		"uc":                  {Protocol: ProtocolExecutor, BaseURL: "https://internal-6.pubyar.com", Summary: "Unofficial web-login. Paste the uncensored.com credential JSON or the __client cookie. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("claude-opus-46")},
		"v0-vercel-web":       {Protocol: ProtocolExecutor, BaseURL: "https://v0.dev", Summary: "Unofficial web-login. Paste the session Cookie header from v0.dev. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("v0-default")},
		"venice-web":          {Protocol: ProtocolExecutor, BaseURL: "https://venice.ai", Summary: "Unofficial web-login. Paste the Clerk __client cookie from venice.ai. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("venice-default")},
		"notrack-web":         {Protocol: ProtocolExecutor, BaseURL: "https://notrack.ai", Summary: "Unofficial web-login. Paste the full Cookie header from notrack.ai (uid, si_usr_id, si_ses_id). Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("notrack-c")},
		"syntx":               {Protocol: ProtocolExecutor, BaseURL: "https://api.syntx.ai", Summary: "Unofficial web-login. Paste the Bearer JWT from syntx.ai. Model ids pass through; live list at /api/v1/llm/models. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("gpt-5-nano-2025-08-07")},
		"twinmind":            {Protocol: ProtocolExecutor, BaseURL: "https://api2.twinmind.com", Summary: "Unofficial web-login. Paste a Bearer JWT or stsTokenManager JSON from app.twinmind.com. Refresh needs firebaseApiKey in the credential or TWINMIND_FIREBASE_API_KEY. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms.", Models: chatModels("auto", "gpt-5.6-sol-thinking", "gemini-3.1-pro-thinking", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5-thinking", "claude-opus-5", "claude-opus-4-7", "claude-sonnet-5", "claude-sonnet-4-6")},
		"zed-hosted":          {Protocol: ProtocolExecutor, BaseURL: "https://cloud.zed.dev", Summary: "Zed hosted models. Paste the OAuth credential JSON {accessToken, userId} from Zed sign-in; use a live catalog model id.", Models: chatModels("zed-hosted-default")},
		"devin-desktop":       {Protocol: ProtocolExecutor, BaseURL: "https://server.codeium.com", Summary: "Devin Desktop session. Paste the Devin session token (devin-session-token$... is accepted).", Models: chatModels("adaptive")},
		"copilot-m365-web":    {Protocol: ProtocolExecutor, BaseURL: "https://substrate.office.com", Summary: "Unofficial web-login. Paste the substrate.office.com wss URL, a bare JWT, or JSON with refresh_token from Microsoft 365 Copilot. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms."},
		"command-code":        {Protocol: ProtocolExecutor, BaseURL: "https://api.commandcode.ai", Summary: "Command Code. Paste an API key (Bearer)."},
		"kimi-web":            {Protocol: ProtocolExecutor, BaseURL: "https://www.kimi.ai", Summary: "Unofficial web-login. Paste the access_token from kimi.ai localStorage. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms."},
		"inner-ai":            {Protocol: ProtocolExecutor, BaseURL: "https://chatapi.innerai.com", Summary: "Unofficial web-login. Paste the token cookie (JWT) from innerai.com. Unofficial web-login provider: driving a signed-in website from a third-party router may violate that site's terms."},
		"auggie":              {Protocol: ProtocolExecutor, BaseURL: "auggie://cli/stdio", Summary: "Local Augment CLI. Install auggie (or set AUGGIE_BIN) and run `auggie login` once; WowRouter stores no Augment credential.", KeyOptional: true},
		"codex-app-server":    {Protocol: ProtocolExecutor, BaseURL: "codex-app-server://cli/websocket", Summary: "Local Codex app-server. Install codex (or set CODEX_BIN) and run `codex login` once.", KeyOptional: true, Models: chatModels("gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5", "gpt-5.4", "gpt-5.4-mini")},
		"devin-cli":           {Protocol: ProtocolExecutor, BaseURL: "devin://cli/stdio", Summary: "Local Devin CLI. Install devin (or set CLI_DEVIN_BIN) and run `devin auth login`, or paste a WINDSURF_API_KEY.", KeyOptional: true, Models: chatModels("claude-sonnet-4-6", "claude-sonnet-4-6-thinking", "claude-sonnet-5-high", "claude-opus-4-8-high", "claude-fable-5-1-high", "gpt-5-6-sol-high", "gpt-5-6-terra-high", "gpt-5-6-luna-high", "kimi-k3-high", "kimi-k2-7", "glm-5-3-high", "glm-5-3-flash-high", "swe-1-7", "swe-1-7-medium", "adaptive", "grok-4-6-high", "deepseek-v4-flash-high", "gemini-3-7-flash-high")},
		"devin-cli-agentic":   {Protocol: ProtocolExecutor, BaseURL: "devin://acp/stdio", Summary: "Local Devin CLI, agentic ACP mode in an isolated DEVIN_AGENTIC_HOME. Host credentials are never imported.", KeyOptional: true, Models: chatModels("claude-sonnet-4-6", "claude-sonnet-4-6-thinking", "claude-sonnet-5-high", "claude-opus-4-8-high", "claude-fable-5-1-high", "gpt-5-6-sol-high", "gpt-5-6-terra-high", "gpt-5-6-luna-high", "kimi-k3-high", "kimi-k2-7", "glm-5-3-high", "glm-5-3-flash-high", "swe-1-7", "swe-1-7-medium", "adaptive", "grok-4-6-high", "deepseek-v4-flash-high", "gemini-3-7-flash-high")},
		"zcode":               {Protocol: ProtocolExecutor, BaseURL: "zcode://app-server/stdio", Summary: "Local ZCode app-server. Install ZCode (or set ZCODE_BIN) and sign in inside ZCode with the GLM Coding Plan.", KeyOptional: true, Models: chatModels("glm-5.3-flash", "glm-5.3", "glm-5.3-max", "glm-5.2", "glm-5.1", "glm-5", "glm-5-turbo", "glm-4.7", "glm-4.7-flash", "glm-4.6", "glm-4.6v", "glm-4.5", "glm-4.5-air", "glm-4.5v")},
		"qwenwork":            {Protocol: ProtocolExecutor, BaseURL: "https://gateway.qwenwork.cn", Summary: "QwenWork. Paste an access token or sign in; credential JSON may carry userId, machineId and email.", KeyOptional: true, Models: chatModels("flash", "pro", "qwen3.8-max-preview")},
		"qwenwork-enterprise": {Protocol: ProtocolExecutor, Summary: "QwenWork Enterprise. Set enterpriseHost in the credential JSON or QWENWORK_ENTERPRISE_HOST, then paste an access token or sign in.", KeyOptional: true, Models: chatModels("flash", "pro", "qwen3.8-max-preview")},
		"renderhour":          {Protocol: ProtocolMedia, BaseURL: "https://renderhour.com", Summary: "RenderHour media generation (image and video, no chat). Sign in with OAuth or paste an rh_ API key. Call POST /v1/images/generations or /v1/videos/generations.", KeyOptional: true, Models: append(mediaModels("image", "nano-banana-pro", "nano-banana-2.1", "nano-banana-2", "gpt-image-2", "seedream-5.0-pro", "seedream-5.0-flash", "flux-3-image", "flux-2-pro", "grok-imagine-image-2.0", "z-image", "recraft-v4.1"), mediaModels("video", "seedance-2.5", "seedance-2.0", "seedance-2.0-fast", "seedance-2.0-mini", "kling-3.0", "kling-3.0-turbo", "veo-3.1", "grok-imagine-video-1.5", "grok-imagine-video-1.5-lite", "happyhorse-1.1", "gemini-omni-flash", "flux-3-video", "flux-3-max", "wan-3.0", "minimax-h3", "hailuo-2.3")...)},
		"adobe-firefly":       {Protocol: ProtocolMedia, BaseURL: "https://firefly-3p.ff.adobe.io", Summary: "Adobe Firefly image generation (no chat). Paste the Authorization Bearer token from a signed-in firefly.adobe.com request. Call POST /v1/images/generations.", Models: mediaModels("image", "nano-banana-pro", "nano-banana", "nano-banana-2", "gpt-image-2", "gpt-image-1.5", "flux-2", "flux-pro", "flux-ultra", "seedream-4", "seedream-5-lite", "runway-gen4-image")},
		"zed":                 {Protocol: ProtocolUnsupported, Summary: "Credential import only, not a chat provider. Use Import on this page to save Zed keychain keys on their own providers. In Docker the host keychain is unreachable; paste keys manually instead.", KeyOptional: true},
		"kilocode":            {Protocol: ProtocolOpenAIChat, BaseURL: "https://api.kilo.ai/api/openrouter", Summary: "Kilo Code. Sign in with the device code (no OAuth client id needed), or paste a Kilo API key from app.kilo.ai.", KeyOptional: true},
		"replicate":           {Protocol: ProtocolExecutor, BaseURL: "https://api.replicate.com/v1", Summary: "Replicate predictions API. Paste an API token from replicate.com/account/api-tokens. Model ids are owner/name[:version].", Models: chatModels("meta/meta-llama-3-70b-instruct", "mistralai/mistral-7b-instruct-v0.2")},
		"nlpcloud":            {Protocol: ProtocolExecutor, BaseURL: "https://api.nlpcloud.io/v1/gpu", Summary: "NLP Cloud chatbot API. Paste an API key (sent as Authorization: Token).", Models: chatModels("chatdolphin", "dolphin", "finetuned-llama-3-70b", "llama-3-1-405b", "llama-3-8b-instruct")},
		"oneminai":            {Protocol: ProtocolExecutor, BaseURL: "https://api.1min.ai/api/chat-with-ai", Summary: "1min.AI. Paste an API key (sent as API-KEY). Model ids pass through per account plan.", Models: chatModels("gpt-4o-mini")},
		"trae":                {Protocol: ProtocolExecutor, BaseURL: "https://core-normal.trae.ai/api/remote/v1", Summary: "Trae. Paste the Cloud-IDE-JWT from a signed-in Trae session (about 14-day lifetime; re-paste on expiry), or credential JSON with identity fields. No headless refresh.", Models: chatModels("auto", "work", "gemini-3.1-pro", "gemini-3-flash-solo", "minimax-m3", "minimax-m2.7", "kimi-k2.5", "gpt-5.4", "gpt-5.2")},
		"freebuff":            {Protocol: ProtocolExecutor, BaseURL: "https://www.codebuff.com/api/v1", Summary: "Freebuff (Codebuff free tier). Paste your Freebuff/Codebuff auth token. Session + agent-run handshake is done per request.", Models: chatModels("deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro", "openai/gpt-5.6-luna", "minimax/minimax-m3", "mimo/mimo-v2.5", "z-ai/glm-5.2", "crof/kimi-k3-eco", "anthropic/claude-fable-5", "meta/muse-spark-1.2-contributor")},
		"kie":                 {Protocol: ProtocolExecutor, BaseURL: "https://api.kie.ai/v1", Summary: "KIE.AI. Paste an API key. Chat uses the OpenAI-compatible /v1/chat/completions endpoint, as in OmniRoute.", Models: chatModels("claude-fable-5", "claude-opus-5", "claude-sonnet-5", "claude-haiku-4-5", "gpt-5-6-sol", "gpt-5-6-terra", "gpt-5-6-luna", "gemini-3-1-pro", "gemini-3-7-flash", "grok-4-6")},
		"qoder":               {Protocol: ProtocolExecutor, BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", Summary: "Qoder. A PAT (pt-...) runs through the local qodercli binary (install from qoder.com or set CLI_QODER_BIN; no caller tools/images on that path). A DashScope API key uses the OpenAI-compatible HTTP endpoint.", Models: chatModels("qwen3.8-max-preview", "qwen3.7-max", "qwen3.7-plus", "kimi-k3", "kimi-k2.7-code", "glm-5.2", "deepseek-v4-pro", "deepseek-v4-flash", "minimax-m3", "smodel", "cmodel")},
		"grok-cli":            {Protocol: ProtocolExecutor, BaseURL: "https://cli-chat-proxy.grok.com/v1", Summary: "Grok Build. Sign in with OAuth, or paste a Grok CLI access token / ~/.grok/auth.json. Requests go to the Responses API with Grok CLI session headers.", Models: chatModels("grok-4.7", "grok-4.7-build-fast", "grok-4.6", "grok-4.5", "grok-code-fast-1")},
		"minimax-code":        {Protocol: ProtocolExecutor, BaseURL: "https://agent.minimax.io", Summary: "MiniMax Code. Run `mcode login` on this machine (profile ~/.minimax is read and refreshed), or paste an access token. In Docker mount the profile or paste a token.", KeyOptional: true, Models: chatModels("MiniMax-M3.1-Flash", "MiniMax-M3")},
		"gitlab":              {Protocol: ProtocolExecutor, BaseURL: "https://gitlab.com", Summary: "GitLab Duo. Paste an OAuth access token or PAT (Premium/Ultimate). Self-hosted: set the provider base URL, baseUrl in the credential JSON, or GITLAB_INSTANCE_URL.", Models: chatModels("claude-sonnet-4-6", "claude-haiku-4-5")},
		"gitlab-duo":          {Protocol: ProtocolExecutor, BaseURL: "https://gitlab.com", Summary: "GitLab Duo. Paste an OAuth access token or PAT (Premium/Ultimate). Self-hosted: set the provider base URL, baseUrl in the credential JSON, or GITLAB_INSTANCE_URL.", Models: chatModels("claude-sonnet-4-6", "claude-haiku-4-5")},
	}
}

// parityProviders are catalog rows OmniRoute lists that the generated
// catalog missed. baidu and qianfan are separate OmniRoute providers that
// the parity audit had merged into one duplicated baidu-qianfan row; the
// old slug stays for compatibility.
func parityProviders() []Provider {
	return []Provider{
		{
			Slug: "baidu", DisplayName: "Baidu (ERNIE)", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://qianfan.baidubce.com/v2", DocsURL: "https://qianfan.baidubce.com",
			Summary: "Baidu ERNIE via Qianfan. Paste an API key. Chat completions at /v2/chat/completions.", Category: "apikey",
			Models: chatModels("ernie-4.0-turbo-8k", "ernie-4.0-8k", "ernie-speed-128k", "ernie-4.5-turbo-128k", "ernie-x1-turbo-32k"),
		},
		{
			Slug: "qianfan", DisplayName: "Baidu Qianfan", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://qianfan.baidubce.com/v2", DocsURL: "https://qianfan.baidubce.com",
			Summary: "Baidu Qianfan. Paste an API key. Chat completions at /v2/chat/completions, model list at /v2/models.", Category: "apikey",
			Models: chatModels("ernie-4.0-turbo-8k", "ernie-4.0-8k", "ernie-speed-128k", "ernie-4.5-turbo-128k", "ernie-x1-turbo-32k"),
		},
		{
			Slug: "apito", DisplayName: "apito", Protocol: ProtocolAnthropic,
			DefaultBaseURL: "https://gw.apito.ai/v1", DocsURL: "https://gw.apito.ai",
			Summary: "apito Anthropic-format gateway. Paste an API key (sent as x-api-key). Model ids pass through to /v1/messages.", Category: "apikey",
		},
		{
			Slug: "teamorouter", DisplayName: "TeamoRouter", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.teamorouter.com/v1", DocsURL: "https://api.teamorouter.com",
			Summary: "TeamoRouter. OpenAI-compatible API. Paste an API key. Model ids pass through.", Category: "apikey",
		},
		{
			Slug: "lightning-ai", DisplayName: "Lightning AI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://lightning.ai/api/v1", DocsURL: "https://lightning.ai",
			Summary: "Lightning AI. OpenAI-compatible API. Paste an API key.", Category: "apikey",
			Models: chatModels("deepseek-v4.1-flash"),
		},
		{
			Slug: "dario", DisplayName: "Dario (local)", Protocol: ProtocolExecutor,
			DefaultBaseURL: "http://127.0.0.1:3456", DocsURL: "https://www.npmjs.com/package/@askalf/dario",
			Summary: "Local Dario proxy (@askalf/dario) using your own Claude Pro/Max subscription. Install and start it on this machine (default port 3456), or set DARIO_HOST/DARIO_PORT, or paste its base URL. No key stored by WowRouter.", Category: "local", KeyOptional: true,
			Models: chatModels("claude-sonnet-5", "claude-opus-5", "claude-haiku-4-5"),
		},
		{
			Slug: "uncensored-chat", DisplayName: "Uncensored Chat", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://uncensored.chat/api/v1", DocsURL: "https://uncensored.chat",
			Summary: "Uncensored Chat. OpenAI-compatible API. Paste an API key. Model ids pass through.", Category: "apikey",
		},
	}
}
