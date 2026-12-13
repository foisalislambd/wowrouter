package catalog

// missingProviders are OpenAI-compatible and related catalog rows present in
// OmniRoute (MIT, commit 6712946e) and absent from the generated WowRouter catalog.
// Copyright (c) 2026 Cheaper Inference - Created by Diego Souza https://github.com/diegosouzapw
// Only names, base URLs, auth style, and public model ids are included.
// Unofficial web-login executors are listed as unsupported. Their browser-session
// protocols are not reimplemented. Using a site's web UI through a third-party
// client can violate that site's terms.
func missingProviders() []Provider {
	chat := func(id, name string) Model {
		return Model{UpstreamID: id, DisplayName: name, Kind: KindChat, ContextWindow: 128000, MaxOutputTokens: 8192}
	}
	return []Provider{
		{
			Slug: "88api", DisplayName: "88API", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.88api.ai/v1", DocsURL: "https://api.88api.ai/v1",
			Summary: "88API. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "agnes-cn", DisplayName: "Agnes AI (China)", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.agnes-ai.cn/v1", DocsURL: "https://api.agnes-ai.cn/v1",
			Summary: "Agnes AI (China). OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("agnes-2.0-flash", "Agnes 2.0 Flash"),
				chat("agnes-2.5-flash", "Agnes 2.5 Flash"),
				chat("agnes-3.0-flash", "Agnes 3.0 Flash"),
			},
		},
		{
			Slug: "aicodewith", DisplayName: "AI Code With", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.aicodewith.ai/v1", DocsURL: "https://api.aicodewith.ai/v1",
			Summary: "AI Code With. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "aicoming-top", DisplayName: "AIComing", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.gptcoming.cn/v1", DocsURL: "https://api.gptcoming.cn/v1",
			Summary: "AIComing. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "aigc2d", DisplayName: "AIGC2D", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.aigc2d.com/v1", DocsURL: "https://api.aigc2d.com/v1",
			Summary: "AIGC2D. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "aigocode", DisplayName: "AIGoCode", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.aigocode.dev/v1", DocsURL: "https://api.aigocode.dev/v1",
			Summary: "AIGoCode. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "ainetcafe", DisplayName: "ainetcafe", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://microquickjs.com/v1", DocsURL: "https://microquickjs.com/v1",
			Summary: "ainetcafe. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "aion", DisplayName: "Aion Labs", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.aionlabs.ai/v1", DocsURL: "https://api.aionlabs.ai/v1",
			Summary: "Aion Labs. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("aion-labs/aion-3.0", "Aion 3.0"),
				chat("aion-labs/aion-3.0-mini", "Aion 3.0 Mini"),
				chat("aion-labs/aion-2.5", "Aion 2.5"),
				chat("aion-labs/aion-2.0", "Aion 2.0"),
				chat("aion-labs/aion-rp-llama-3.1-8b", "Aion RP Llama 3.1 8B"),
			},
		},
		{
			Slug: "alltokens", DisplayName: "AllTokens", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.alltokens.cc/v1", DocsURL: "https://api.alltokens.cc/v1",
			Summary: "AllTokens. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "amux", DisplayName: "Amux", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://gateway.amux.ai/v1", DocsURL: "https://gateway.amux.ai/v1",
			Summary: "Amux. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "apertis", DisplayName: "Apertis", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.apertis.ai/v1", DocsURL: "https://api.apertis.ai/v1",
			Summary: "Apertis. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "apimart", DisplayName: "APIMart", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.apimart.ai/v1", DocsURL: "https://api.apimart.ai/v1",
			Summary: "APIMart. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "apmix", DisplayName: "Apmix", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.apmix.ai/v1", DocsURL: "https://api.apmix.ai/v1",
			Summary: "Apmix. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "atria-asi", DisplayName: "Atria Dawn", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://discovery-api.intern-ai.org.cn/v1", DocsURL: "https://discovery-api.intern-ai.org.cn/v1",
			Summary: "Atria Dawn. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("Atria-Dawn", "Atria Dawn"),
			},
		},
		{
			Slug: "beatapi", DisplayName: "BeatAPI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.beatapi.io/v1", DocsURL: "https://api.beatapi.io/v1",
			Summary: "BeatAPI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "bee-heossi", DisplayName: "Bee by HEOSSI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.bee.heossi.com/bee/v1", DocsURL: "https://api.bee.heossi.com/bee/v1",
			Summary: "Bee by HEOSSI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "bilibili-index-translate", DisplayName: "Bilibili Index-Translate", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://index-translate.bilibili.com/v1", DocsURL: "https://index-translate.bilibili.com/v1",
			Summary: "Bilibili Index-Translate. OpenAI-compatible endpoint that does not require a key.", Category: "noauth", KeyOptional: true,
			Models: []Model{
				chat("Index-Translate-35B-A3B", "Index-Translate-35B-A3B"),
				chat("Index-Translate-9B", "Index-Translate-9B"),
				chat("Index-Translate-2B", "Index-Translate-2B"),
			},
		},
		{
			Slug: "cerebrium", DisplayName: "Cerebrium", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.cerebrium.ai/v4", DocsURL: "https://api.cerebrium.ai/v4",
			Summary: "Cerebrium. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "chatgpt", DisplayName: "ChatGPT", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.openai.com/v1", DocsURL: "https://api.openai.com/v1",
			Summary: "ChatGPT. Responses API. Paste an API key or sign in.", Category: "oauth", KeyOptional: true,
		},
		{
			Slug: "chatplayground", DisplayName: "ChatPlayground", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms.", Category: "web-cookie", KeyOptional: false,
		},
		{
			Slug: "cheapllm-shop", DisplayName: "CheapLLM.shop", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://cheapllm.shop/v1", DocsURL: "https://cheapllm.shop/v1",
			Summary: "CheapLLM.shop. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "cherryin", DisplayName: "CherryIN", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://open.cherryin.net/v1", DocsURL: "https://open.cherryin.net/v1",
			Summary: "CherryIN. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "closeai-proxy", DisplayName: "CloseAI Proxy", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.openai-proxy.org/v1", DocsURL: "https://api.openai-proxy.org/v1",
			Summary: "CloseAI Proxy. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "cloudgpu", DisplayName: "CloudGPU", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://cloudgpu.app/v1", DocsURL: "https://cloudgpu.app/v1",
			Summary: "CloudGPU. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("deepseek-v4.1-flash", "DeepSeek V4.1 Flash"),
				chat("deepseek-v4-pro", "DeepSeek V4 Pro"),
				chat("kimi-k3", "Kimi K3"),
				chat("kimi-k2.7-code", "Kimi K2.7 Code"),
				chat("glm-5.2", "GLM 5.2"),
				chat("minimax-m3", "MiniMax M3"),
			},
		},
		{
			Slug: "codebuddy-intl", DisplayName: "CodeBuddy Intl", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://www.codebuddy.ai/v2", DocsURL: "https://www.codebuddy.ai/v2",
			Summary: "CodeBuddy Intl. OAuth sign-in. Set the client id in the environment variable named on the provider page, or paste an access token. WowRouter does not ship third-party OAuth client secrets.", Category: "oauth", KeyOptional: true,
			Models: []Model{
				chat("hy4-preview", "Hy4-Preview"),
				chat("hy3", "Hy3"),
				chat("gpt-6-astra", "GPT 6.0 Astra"),
				chat("gpt-6-luna", "GPT-6-Luna"),
				chat("gpt-6-sol", "GPT-6-Sol"),
				chat("gpt-6.1-sol", "GPT-6.1-Sol"),
			},
		},
		{
			Slug: "codex-search", DisplayName: "Codex Web Search (ChatGPT)", Protocol: ProtocolSearch,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Codex Web Search (ChatGPT). Search provider. Paste an API key.", Category: "search", KeyOptional: false,
		},
		{
			Slug: "compactif", DisplayName: "CompactifAI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.compactif.ai/v1", DocsURL: "https://api.compactif.ai/v1",
			Summary: "CompactifAI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "crazyrouter", DisplayName: "Crazyrouter", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.crazyrouter.com/v1", DocsURL: "https://api.crazyrouter.com/v1",
			Summary: "Crazyrouter. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "cubence", DisplayName: "Cubence", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api-lb.cubence.ai/v1", DocsURL: "https://api-lb.cubence.ai/v1",
			Summary: "Cubence. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "daoxe", DisplayName: "DaoXE", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.daoxe.com/v1", DocsURL: "https://api.daoxe.com/v1",
			Summary: "DaoXE. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("claude-sonnet-4-6", "Claude Sonnet 4.6"),
				chat("claude-opus-4-8", "Claude Opus 4.8"),
				chat("claude-haiku-4-5-20251001", "Claude Haiku 4.5"),
				chat("gpt-5.5", "GPT-5.5"),
				chat("gpt-5.4", "GPT-5.4"),
				chat("gemini-3.1-pro-preview", "Gemini 3.1 Pro Preview"),
			},
		},
		{
			Slug: "deapi", DisplayName: "deAPI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "deAPI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "demonroute", DisplayName: "Demon Route", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.demonroute.com/v1", DocsURL: "https://api.demonroute.com/v1",
			Summary: "Demon Route. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("dphn/Dolphin3.0-Llama3.1-8B", "Dolphin 3.0 Llama 3.1 8B"),
				chat("dphn/Dolphin-Mistral-24B-Venice-Edition", "Dolphin Mistral 24B Venice"),
				chat("TheDrummer/Artemis-31B-v1.2", "Artemis 31B v1.2"),
				chat("TheDrummer/Cydonia-24B-v4.3", "Cydonia 24B v4.3"),
				chat("huihui-ai/Huihui-Qwen3.6-35B-A3B-abliterated", "Huihui Qwen 3.6 35B A3B Abliterated"),
				chat("huihui-ai/Huihui-gemma-4-31B-it-abliterated-v2", "Huihui Gemma 4 31B Abliterated v2"),
			},
		},
		{
			Slug: "dmxapi", DisplayName: "DMXAPI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://www.dmxapi.cn/v1", DocsURL: "https://www.dmxapi.cn/v1",
			Summary: "DMXAPI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "dothoosh", DisplayName: "DotHoosh", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://gateway.dothoosh.com/v1", DocsURL: "https://gateway.dothoosh.com/v1",
			Summary: "DotHoosh. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "dreamprompting", DisplayName: "DreamPrompting", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://dreamprompting.com/api/v1", DocsURL: "https://dreamprompting.com/api/v1",
			Summary: "DreamPrompting. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "fenno", DisplayName: "Fenno", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.fenno.ai/v1", DocsURL: "https://api.fenno.ai/v1",
			Summary: "Fenno. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "gisoo", DisplayName: "Gisoo", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://gisoo.pro/api/v1", DocsURL: "https://gisoo.pro/api/v1",
			Summary: "Gisoo. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("claude-opus-5-5", "Claude Opus 5.5"),
				chat("claude-sonnet-5-5", "Claude Sonnet 5.5"),
				chat("claude-haiku-5-5", "Claude Haiku 5.5"),
				chat("gpt-5.6-sol", "GPT-5.6 Sol"),
				chat("gpt-5.5", "GPT-5.5"),
				chat("gemini-3.8-flash", "Gemini 3.8 Flash"),
			},
		},
		{
			Slug: "gitlab", DisplayName: "GitLab Duo PAT", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "GitLab Duo PAT. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "gizmo", DisplayName: "Gizmo", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.gizmoplatforms.com/api/v1", DocsURL: "https://api.gizmoplatforms.com/api/v1",
			Summary: "Gizmo. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "glmt", DisplayName: "GLM Thinking", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.z.ai/api/coding/paas/v4", DocsURL: "https://api.z.ai/api/coding/paas/v4",
			Summary: "GLM Thinking. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "gonkarouter", DisplayName: "GonkaRouter", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.gonkarouter.io/v1", DocsURL: "https://api.gonkarouter.io/v1",
			Summary: "GonkaRouter. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "grokified", DisplayName: "Grokified", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.grokified.com/v1", DocsURL: "https://api.grokified.com/v1",
			Summary: "Grokified. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "hanzo", DisplayName: "Hanzo", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.hanzo.ai/v1", DocsURL: "https://api.hanzo.ai/v1",
			Summary: "Hanzo. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("enso-auto", "Enso Auto"),
			},
		},
		{
			Slug: "hostinger", DisplayName: "Hostinger AI Router", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://router.hostinger.com/v1", DocsURL: "https://router.hostinger.com/v1",
			Summary: "Hostinger AI Router. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "hpc-ai", DisplayName: "HPC-AI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.hpc-ai.com/inference/v1", DocsURL: "https://api.hpc-ai.com/inference/v1",
			Summary: "HPC-AI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "ifm", DisplayName: "IFM (MBZUAI)", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.ifm.ai/v1", DocsURL: "https://api.ifm.ai/v1",
			Summary: "IFM (MBZUAI). OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "impossibl", DisplayName: "Impossibl", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.impossibl.com/v1", DocsURL: "https://api.impossibl.com/v1",
			Summary: "Impossibl. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "inferbase", DisplayName: "Inferbase", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.inferbase.ai/v1", DocsURL: "https://api.inferbase.ai/v1",
			Summary: "Inferbase. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "inferenceapis", DisplayName: "Inference APIs", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.inferenceapis.com/v1", DocsURL: "https://api.inferenceapis.com/v1",
			Summary: "Inference APIs. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "infini-ai", DisplayName: "Infini AI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://cloud.infini-ai.com/maas/v1", DocsURL: "https://cloud.infini-ai.com/maas/v1",
			Summary: "Infini AI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "infinity", DisplayName: "Infinity", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Infinity. OpenAI-compatible API. Paste an API key.", Category: "local", KeyOptional: false,
		},
		{
			Slug: "infron", DisplayName: "Infron", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://llm.onerouter.pro/v1", DocsURL: "https://llm.onerouter.pro/v1",
			Summary: "Infron. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "jamaibase", DisplayName: "JamAI Base", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.jamaibase.com/api/v1", DocsURL: "https://api.jamaibase.com/api/v1",
			Summary: "JamAI Base. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "jembatanai", DisplayName: "JembatanAI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://freeai.jembatanai.com/v1", DocsURL: "https://freeai.jembatanai.com/v1",
			Summary: "JembatanAI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("anthropic/claude-sonnet-5", "Claude Sonnet 5"),
				chat("anthropic/claude-haiku-5.5", "Claude Haiku 5.5"),
				chat("openai/gpt-6-luna", "GPT-6 Luna"),
				chat("z-ai/glm-5.2", "GLM-5.2"),
				chat("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash"),
			},
		},
		{
			Slug: "keenable-search", DisplayName: "Keenable Search", Protocol: ProtocolSearch,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Keenable Search. Search provider. Paste an API key.", Category: "search", KeyOptional: false,
		},
		{
			Slug: "kimi-search", DisplayName: "Kimi Search", Protocol: ProtocolSearch,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Kimi Search. Search provider. Paste an API key.", Category: "search", KeyOptional: false,
		},
		{
			Slug: "kiosapi", DisplayName: "Kiosapi", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.kiosapi.id/v1", DocsURL: "https://api.kiosapi.id/v1",
			Summary: "Kiosapi. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "kymaapi", DisplayName: "Kyma API", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://kymaapi.com/v1", DocsURL: "https://kymaapi.com/v1",
			Summary: "Kyma API. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "libertai", DisplayName: "LibertAI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.libertai.io/v1", DocsURL: "https://api.libertai.io/v1",
			Summary: "LibertAI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "lucidity", DisplayName: "Lucidity Composite", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://composite.lucidity.sh/v1", DocsURL: "https://composite.lucidity.sh/v1",
			Summary: "Lucidity Composite. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "martllm", DisplayName: "MartLLM", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.martllm.com/v1", DocsURL: "https://api.martllm.com/v1",
			Summary: "MartLLM. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("anthropic/claude-sonnet-5", "Claude Sonnet 5"),
				chat("google/gemini-3.8-flash", "Gemini 3.8 Flash"),
				chat("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash"),
				chat("z-ai/glm-5.3", "GLM 5.3"),
				chat("moonshotai/kimi-k3", "Kimi K3"),
				chat("qwen/qwen3.8-flash", "Qwen3.8 Flash"),
			},
		},
		{
			Slug: "megabrain", DisplayName: "MegaBrain", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.getmegabrain.com/api/openrouter", DocsURL: "https://api.getmegabrain.com/api/openrouter",
			Summary: "MegaBrain. OAuth sign-in. Set the client id in the environment variable named on the provider page, or paste an access token. WowRouter does not ship third-party OAuth client secrets.", Category: "oauth", KeyOptional: true,
			Models: []Model{
				chat("mb-auto/free", "MegaBrain Auto Free"),
				chat("z-ai/glm-5.3", "GLM 5.3"),
				chat("z-ai/glm-5.3-prime", "GLM 5.3 Prime"),
				chat("moonshotai/kimi-k3", "Kimi K3"),
				chat("moonshotai/kimi-k3.1-pro", "Kimi K3.1 Pro"),
				chat("moonshotai/kimi-k2.7-code", "Kimi K2.7 Code"),
			},
		},
		{
			Slug: "meldport", DisplayName: "Meldport", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.meldport.com/v1", DocsURL: "https://api.meldport.com/v1",
			Summary: "Meldport. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "miapi", DisplayName: "MIAPI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.miapi.uk/v1", DocsURL: "https://api.miapi.uk/v1",
			Summary: "MIAPI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("miapi-grounded", "MIAPI Grounded"),
			},
		},
		{
			Slug: "minimax-code", DisplayName: "MiniMax Code", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "minimax-code://gateway", DocsURL: "minimax-code://gateway",
			Summary: "MiniMax Code. OpenAI-compatible endpoint that does not require a key.", Category: "noauth", KeyOptional: true,
		},
		{
			Slug: "modelverse", DisplayName: "ModelVerse", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.umodelverse.ai/v1", DocsURL: "https://api.umodelverse.ai/v1",
			Summary: "ModelVerse. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "nabh-cloud", DisplayName: "Nabh Cloud", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.nabh.cloud/v1", DocsURL: "https://api.nabh.cloud/v1",
			Summary: "Nabh Cloud. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("gpt-oss-20b", "GPT OSS 20B"),
			},
		},
		{
			Slug: "nace", DisplayName: "Nace (Drex Decisions API)", Protocol: ProtocolSystemOne,
			DefaultBaseURL: "https://console.nace.ai/v1/systemone", DocsURL: "https://console.nace.ai/v1/systemone",
			Summary: "Nace (Drex Decisions API). Decision endpoint. Paste an API key and set the base URL from the provider console.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "nan", DisplayName: "NaN.Builders", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.nan.builders/v1", DocsURL: "https://api.nan.builders/v1",
			Summary: "NaN.Builders. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("deepseek-v4-flash", "DeepSeek V4 Flash"),
				chat("mimo-v2.5", "MiMo V2.5"),
				chat("mimo-v2.6-flash", "MiMo V2.6 Flash"),
				chat("qwen3.8-flash", "Qwen3.8 Flash"),
				chat("qwen3.6", "Qwen3.6"),
				chat("glm5.3", "GLM 5.3"),
			},
		},
		{
			Slug: "neosantara", DisplayName: "Neosantara", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.neosantara.xyz/v1", DocsURL: "https://api.neosantara.xyz/v1",
			Summary: "Neosantara. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "netwrck", DisplayName: "Netwrck", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://netwrck.com/v1", DocsURL: "https://netwrck.com/v1",
			Summary: "Netwrck. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "notrack-web", DisplayName: "NoTrack Web (Free)", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms.", Category: "web-cookie", KeyOptional: false,
		},
		{
			Slug: "onomeo", DisplayName: "onomeo", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://onomeo.com/v1", DocsURL: "https://onomeo.com/v1",
			Summary: "onomeo. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "opencode-server", DisplayName: "OpenCode CLI Server", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "http://127.0.0.1:4096", DocsURL: "http://127.0.0.1:4096",
			Summary: "OpenCode CLI Server. OpenAI-compatible API. Paste an API key.", Category: "local", KeyOptional: false,
			Models: []Model{
				chat("big-pickle", "Big Pickle"),
				chat("space-bunny-free", "Space Bunny Free"),
				chat("muse-spark-1.3-contributor-free", "Muse Spark 1.3 Contributor Free"),
				chat("nemotron-3-ultra-free", "Nemotron 3 Ultra Free"),
				chat("mimo-v2.6-flash-free", "MiMo V2.6 Flash Free"),
				chat("deepseek-v4.1-flash-free", "DeepSeek V4.1 Flash Free"),
			},
		},
		{
			Slug: "openinfer", DisplayName: "OpenInfer", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://platform.openinfer.io/v1", DocsURL: "https://platform.openinfer.io/v1",
			Summary: "OpenInfer. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "ospreyai", DisplayName: "OspreyAI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://open.ospreyai.cn/v1", DocsURL: "https://open.ospreyai.cn/v1",
			Summary: "OspreyAI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "packycode", DisplayName: "PackyCode", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://cf.api.fan/v1", DocsURL: "https://cf.api.fan/v1",
			Summary: "PackyCode. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "parallel-search", DisplayName: "Parallel Search", Protocol: ProtocolSearch,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Parallel Search. Search provider. Paste an API key.", Category: "search", KeyOptional: false,
		},
		{
			Slug: "paraloncloud", DisplayName: "ParalonCloud", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://paraloncloud.com/v1", DocsURL: "https://paraloncloud.com/v1",
			Summary: "ParalonCloud. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("qwen3.8-27b", "Qwen3.8 27B"),
				chat("qwen3-3b", "Qwen3 4B"),
			},
		},
		{
			Slug: "plugsky", DisplayName: "Plugsky", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.plugsky.com/v1", DocsURL: "https://api.plugsky.com/v1",
			Summary: "Plugsky. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "prisminference", DisplayName: "Prism Inference", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.prisminference.com/v1", DocsURL: "https://api.prisminference.com/v1",
			Summary: "Prism Inference. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "qwenwork", DisplayName: "QwenWork", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://gateway.qwenwork.cn/algo/api/v2/service/pro/sse/agent_chat_generation", DocsURL: "https://gateway.qwenwork.cn/algo/api/v2/service/pro/sse/agent_chat_generation",
			Summary: "QwenWork. OAuth sign-in. Set the client id in the environment variable named on the provider page, or paste an access token. WowRouter does not ship third-party OAuth client secrets.", Category: "oauth", KeyOptional: true,
		},
		{
			Slug: "qwenwork-enterprise", DisplayName: "QwenWork Enterprise", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "QwenWork Enterprise. OAuth provider whose chat protocol is not an OpenAI-compatible URL. Sign-in can store a token, but chat stays off until a supported executor exists.", Category: "oauth", KeyOptional: true,
		},
		{
			Slug: "reflection-ai", DisplayName: "Reflection AI", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.reflection.ai/openai/v1", DocsURL: "https://api.reflection.ai/openai/v1",
			Summary: "Reflection AI. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "refuseless", DisplayName: "Refuseless", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.refuseless.com/v1", DocsURL: "https://api.refuseless.com/v1",
			Summary: "Refuseless. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "renderhour", DisplayName: "RenderHour", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "RenderHour. OAuth provider whose chat protocol is not an OpenAI-compatible URL. Sign-in can store a token, but chat stays off until a supported executor exists.", Category: "oauth", KeyOptional: true,
		},
		{
			Slug: "rewind", DisplayName: "Rewind.ai", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.rewind.ai/v1", DocsURL: "https://api.rewind.ai/v1",
			Summary: "Rewind.ai. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "router9", DisplayName: "Router9", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.router9.com/v1", DocsURL: "https://api.router9.com/v1",
			Summary: "Router9. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "routerplex", DisplayName: "RouterPlex", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.routerplex.com/v1", DocsURL: "https://api.routerplex.com/v1",
			Summary: "RouterPlex. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "runanywhere", DisplayName: "RunAnywhere", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://inference.runanywhere.ai/v1", DocsURL: "https://inference.runanywhere.ai/v1",
			Summary: "RunAnywhere. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "runcrate", DisplayName: "Runcrate", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.runcrate.ai/v1", DocsURL: "https://api.runcrate.ai/v1",
			Summary: "Runcrate. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "scaledown", DisplayName: "ScaleDown", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.scaledown.ai/v1", DocsURL: "https://api.scaledown.ai/v1",
			Summary: "ScaleDown. OpenAI-compatible API. The key is sent as x-api-key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("summarize", "Summarize"),
				chat("extract", "Extract"),
			},
		},
		{
			Slug: "septor", DisplayName: "Septor Labs", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.septorlabs.com/v1", DocsURL: "https://api.septorlabs.com/v1",
			Summary: "Septor Labs. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "shengsuanyun", DisplayName: "Shengsuanyun", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://router.shengsuanyun.com/api/v1", DocsURL: "https://router.shengsuanyun.com/api/v1",
			Summary: "Shengsuanyun. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "siliconflow-cn", DisplayName: "SiliconFlow (China)", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.siliconflow.cn/v1", DocsURL: "https://api.siliconflow.cn/v1",
			Summary: "SiliconFlow (China). OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "simplellm", DisplayName: "SimpleLLM", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.simplellm.eu/v1", DocsURL: "https://api.simplellm.eu/v1",
			Summary: "SimpleLLM. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "sparkdesk", DisplayName: "SparkDesk", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://spark-api-open.xf-yun.com/v1", DocsURL: "https://spark-api-open.xf-yun.com/v1",
			Summary: "SparkDesk. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("4.0Ultra", "Spark 4.0 Ultra"),
				chat("generalv3", "Spark Pro"),
				chat("pro-128k", "Spark Pro 128K"),
				chat("lite", "Spark Lite"),
			},
		},
		{
			Slug: "standardcompute", DisplayName: "Standard Compute", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.stdcmpt.com/v1", DocsURL: "https://api.stdcmpt.com/v1",
			Summary: "Standard Compute. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "subq", DisplayName: "SubQ (Decisions API)", Protocol: ProtocolSystemOne,
			DefaultBaseURL: "https://api.subq.ai/v1/systemone", DocsURL: "https://api.subq.ai/v1/systemone",
			Summary: "SubQ (Decisions API). Decision endpoint. Paste an API key and set the base URL from the provider console.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "synap", DisplayName: "Synap402", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://synap402.com/v1", DocsURL: "https://synap402.com/v1",
			Summary: "Synap402. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "syntx", DisplayName: "SYNTX.ai (Unofficial/Experimental)", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms.", Category: "web-cookie", KeyOptional: false,
		},
		{
			Slug: "tensormesh", DisplayName: "Tensormesh", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://serverless.tensormesh.ai/v1", DocsURL: "https://serverless.tensormesh.ai/v1",
			Summary: "Tensormesh. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "the-grid", DisplayName: "The Grid", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.thegrid.ai/v1", DocsURL: "https://api.thegrid.ai/v1",
			Summary: "The Grid. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "therouter", DisplayName: "TheRouter", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.therouter.ai/v1", DocsURL: "https://api.therouter.ai/v1",
			Summary: "TheRouter. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "tokenharbor", DisplayName: "Token Harbor", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://tokenharbor.ai/v1", DocsURL: "https://tokenharbor.ai/v1",
			Summary: "Token Harbor. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "tokenmarket", DisplayName: "Token Market", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.tokensmarket.ai/v1", DocsURL: "https://api.tokensmarket.ai/v1",
			Summary: "Token Market. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "ttoken", DisplayName: "TTOken", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.ttoken.dev/v1", DocsURL: "https://api.ttoken.dev/v1",
			Summary: "TTOken. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash"),
				chat("ttoken/auto", "TTOken Auto"),
				chat("z-ai/glm-5.3-flash", "GLM 5.3 Flash"),
				chat("qwen/qwen3.8-27b", "Qwen 3.8 27B"),
				chat("netra/deepseek-v4.1-flash-netra", "DeepSeek V4.1 Flash (Netra)"),
			},
		},
		{
			Slug: "twinmind", DisplayName: "Twinmind (Unofficial/Experimental)", Protocol: ProtocolUnsupported,
			DefaultBaseURL: "", DocsURL: "",
			Summary: "Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms.", Category: "web-cookie", KeyOptional: false,
		},
		{
			Slug: "unifically", DisplayName: "Unifically", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.unifically.com/v1", DocsURL: "https://api.unifically.com/v1",
			Summary: "Unifically. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "unisound", DisplayName: "Unisound", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://maas-api.unisound.com/v1", DocsURL: "https://maas-api.unisound.com/v1",
			Summary: "Unisound. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("u2-flash", "U2-Flash"),
				chat("u2-med", "U2-Med"),
			},
		},
		{
			Slug: "vectoree", DisplayName: "Vectoree", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://vectoree.ai/api/v1", DocsURL: "https://vectoree.ai/api/v1",
			Summary: "Vectoree. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "wallaby", DisplayName: "Wallaby", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.wallabytoken.com/v1", DocsURL: "https://api.wallabytoken.com/v1",
			Summary: "Wallaby. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "workbuddy", DisplayName: "WorkBuddy", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://www.workbuddy.ai/v2", DocsURL: "https://www.workbuddy.ai/v2",
			Summary: "WorkBuddy. OAuth sign-in. Set the client id in the environment variable named on the provider page, or paste an access token. WowRouter does not ship third-party OAuth client secrets.", Category: "oauth", KeyOptional: true,
		},
		{
			Slug: "xkiro", DisplayName: "xKiro", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.xkiro.com/v1", DocsURL: "https://api.xkiro.com/v1",
			Summary: "xKiro. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
			Models: []Model{
				chat("qwen/qwen3-vl-plus:free", "Qwen3 VL Plus"),
				chat("sensenova/sensenova-6.8-flash-lite", "SenseNova 6.8 Flash-Lite"),
				chat("minimax/minimax-m2.7:free", "MiniMax M2.7"),
				chat("minimax/minimax-m2.7-highspeed:free", "MiniMax M2.7 Highspeed"),
				chat("minimax/minimax-m2.5:free", "MiniMax M2.5"),
				chat("minimax/minimax-m3:free", "MiniMax M3"),
			},
		},
		{
			Slug: "y-api", DisplayName: "Y-API", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://api.y-api.bestvirtualgoods.com/v1", DocsURL: "https://api.y-api.bestvirtualgoods.com/v1",
			Summary: "Y-API. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
		{
			Slug: "zro", DisplayName: "Zro by MoonMath", Protocol: ProtocolOpenAIChat,
			DefaultBaseURL: "https://zro.moonmath.ai/v1", DocsURL: "https://zro.moonmath.ai/v1",
			Summary: "Zro by MoonMath. OpenAI-compatible API. Paste an API key.", Category: "apikey", KeyOptional: false,
		},
	}
}
