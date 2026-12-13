# OmniRoute dashboard parity

This table lists every page under OmniRoute `src/app/(dashboard)/dashboard/**/page.tsx` on the cheaper-inference/OmniRoute tree, plus the sidebar groups in `src/shared/constants/sidebarVisibility/sections.ts`. WowRouter reimplements the behavior. It does not copy OmniRoute's files.

Count: **124** dashboard page routes. **111** have a working WowRouter page or a section of one. **13** stay skipped. The reasons are in the last section. The panel password is still off until Settings turns it on.

WowRouter groups the pages so the sidebar stays short. A row that says "section of" is the same feature, reached from that page.

| OmniRoute route | WowRouter | What it does here |
| --- | --- | --- |
| `/dashboard` | `/` | Overview counts |
| `/dashboard/endpoint` | `/endpoints` | Live route list for chat, messages, responses, files, batches, MCP, and A2A |
| `/dashboard/api-endpoints` | `/endpoints` | Same list |
| `/dashboard/api-manager` | `/keys` | Router keys, prefixes, monthly caps |
| `/dashboard/api-manager/[id]/access` | `/keys` | One key's budget is edited on the key row |
| `/dashboard/api-manager/routing` | `/routing` | Combos and auto profiles |
| `/dashboard/providers` | `/providers` | Keys, base URLs, accounts |
| `/dashboard/providers/new` | `/providers` | Providers come from the catalog. There is no blank custom row |
| `/dashboard/providers/[id]` | `/providers/:slug` | Enable, test, models, device sign-in, token paste |
| `/dashboard/models` | `/models` | Cross-provider search |
| `/dashboard/combos` | `/routing` | Named combos and strategies, including quota strategies |
| `/dashboard/combos/[id]` | `/routing` | Edit the same combo |
| `/dashboard/combos/live` | `/routing` and `/activity` | The route note on a call shows which step ran |
| `/dashboard/combos/playground` | `/playground` | Chat against a combo id |
| `/dashboard/auto-combo` | `/routing` | `auto`, `auto/cheap`, `auto/fast`, `auto/coding` |
| `/dashboard/quota` | `/quota` | Saved rate-limit headers |
| `/dashboard/costs/quota-share` | `/quota` and `/routing` | Quota-share is a combo strategy that reads those slots |
| `/dashboard/context` | `/compression` | Index of the local compression modes |
| `/dashboard/context/settings` | `/settings` and `/compression` | Compression mode, off by default |
| `/dashboard/context/combos` | `/compression` | One global mode. Per-combo compressors are not separate pipelines |
| `/dashboard/context/caveman` | `/compression` mode `caveman` | Drops filler words |
| `/dashboard/context/rtk` | `/compression` mode `rtk` | Drops shell prompt lines |
| `/dashboard/context/headroom` | `/compression` mode `headroom` | Keeps code fences, the opening and closing sentences, and the most specific remaining sentences. Repeated log lines collapse |
| `/dashboard/context/session-dedup` | `/compression` mode `dedup` | Drops repeated lines |
| `/dashboard/context/ccr` | `/compression` mode `terse` | Short local rewrite. No code-compression model is bundled |
| `/dashboard/context/lite` | `/compression` mode `light` | Squeezes whitespace |
| `/dashboard/context/aggressive` | `/compression` mode `terse` | Caveman plus a length cap |
| `/dashboard/context/ultra` | `/compression` mode `ultra` | Shorter cap |
| `/dashboard/context/llmlingua` | `/compression` | Not bundled. LLMLingua needs a downloaded model |
| `/dashboard/context/omniglyph` | `/compression` | Not bundled. No glyph encoder ships with WowRouter |
| `/dashboard/compression` | `/compression` | Preview any bundled mode |
| `/dashboard/compression/studio` | `/compression` | The preview is the studio |
| `/dashboard/compression/exclusions` | `/compression` | Tool calls and non-text parts are left unchanged |
| `/dashboard/compression/live` | `/activity` | A compressed call is still a normal activity row |
| `/dashboard/cli-code` | `/clients` | Copy-paste and confirmed config writes |
| `/dashboard/cli-code/[id]` | `/clients` | One client card |
| `/dashboard/cli-agents` | `/agents` | A note only. The shell is not launched |
| `/dashboard/cli-agents/[id]` | `/agents` | Same note |
| `/dashboard/acp-agents` | `/agents` kind `acp` | Record only. Private ACP sockets are not implemented |
| `/dashboard/cloud-agents` | `/agents` and providers Jules, Devin, Codex Cloud | A chat call opens a session when that provider is on |
| `/dashboard/conductor` | `/routing` | Combo order is the conductor. It does not spawn processes |
| `/dashboard/orchestration` | `/routing` | Same |
| `/dashboard/tools/agent-bridge` | `/agents` | Notes, not a process bridge |
| `/dashboard/discovery` | `/models` and `POST /v1/models/query` | Catalog search |
| `/dashboard/webhooks` | `/webhooks` | HTTPS POST after each stored call, HMAC secret encrypted at rest |
| `/dashboard/log-export` | Activity **Export CSV** | `GET /api/activity/export` |
| `/dashboard/analytics` | `/usage` and `/status` | Spend, errors, and calls by provider |
| `/dashboard/analytics/combo-health` | `/status` | Error counts by provider |
| `/dashboard/analytics/utilization` | `/status` | Same counts |
| `/dashboard/analytics/compression` | `/compression` | Before and after sizes on the preview |
| `/dashboard/analytics/search` | `/search` | Search-kind models |
| `/dashboard/analytics/evals` | `/evals` | Prompt plus expected substring, run through the router |
| `/dashboard/provider-stats` | `/status` | Calls and errors by provider slug |
| `/dashboard/activity` | `/activity` | Request log |
| `/dashboard/logs` | `/activity` | Same log |
| `/dashboard/logs/proxy` | `/activity` | Upstream status and route note |
| `/dashboard/logs/timeline` | `/activity` | Newest first |
| `/dashboard/logs/activity` | `/activity` | Same |
| `/dashboard/conversations` | `/playground` | Chats stay in this browser |
| `/dashboard/logs/console` | `/console` | Webhook, cache, and guard events |
| `/dashboard/health` | `/status` | Uptime, memory, data directory. `GET /health` remains the process check |
| `/dashboard/runtime` | `/status` | Go version, listen address, data directory |
| `/dashboard/resilience/connections` | `/providers` | Per-provider accounts and enable switch |
| `/dashboard/resilience/cooldowns` | `/quota` | Cooldown timestamp from rate-limit headers |
| `/dashboard/costs` | `/costs` | Token price times recorded tokens |
| `/dashboard/costs/pricing` | `/costs/pricing` | Catalog USD per million |
| `/dashboard/costs/teams` | `/costs/teams` | Shared monthly cap across router keys |
| `/dashboard/costs/budget` | `/keys` and `/limits` | Per-key monthly cap and optional RPM |
| `/dashboard/free-tiers` | `/costs/free` | Catalog rows marked free |
| `/dashboard/free-provider-rankings` | `/costs/free` | The list is the catalog order, not a remote ranking |
| `/dashboard/audit` | `/audit` | Filter MCP, A2A, eval, and batch |
| `/dashboard/audit/mcp` | `/audit` source MCP | |
| `/dashboard/audit/a2a` | `/audit` source A2A | |
| `/dashboard/translator` | `/translator` | OpenAI and Anthropic text bodies, local only |
| `/dashboard/playground` | `/playground` | Chat, with media from `/media` |
| `/dashboard/search-tools` | `/search` | Search-kind models |
| `/dashboard/mcp` | `/endpoints` | `POST /mcp` is on the route list |
| `/dashboard/memory` | `/memory` | Notes, off until Settings enables them |
| `/dashboard/agent-skills` | `/skills` | Saved instructions, not executable code |
| `/dashboard/omni-skills` | `/skills` | Same store |
| `/dashboard/a2a` | `/endpoints` | `POST /a2a` and the agent card |
| `/dashboard/chaos` | `/status/chaos` | Off by default. Delay or reject before the upstream call |
| `/dashboard/cache` | `/cache` | Count, TTL, clear |
| `/dashboard/cache/media` | `/media` | Image prompt against an image model |
| `/dashboard/batch` | `/batches` | Jobs from `POST /v1/batches` |
| `/dashboard/batch/files` | `/batches` | Files from `POST /v1/files` |
| `/dashboard/settings` | `/settings` | |
| `/dashboard/settings/general` | `/settings` | Data directory and listen address |
| `/dashboard/settings/appearance` | Header theme toggle and `/settings` | Light or dark, in this browser |
| `/dashboard/settings/ai` | `/settings` | Compression, cache, memory |
| `/dashboard/settings/routing` | `/routing` | |
| `/dashboard/settings/resilience` | `/quota` | Cooldown from upstream headers |
| `/dashboard/settings/advanced` | `/status/proxy` | Optional outbound proxy |
| `/dashboard/settings/security` | `/settings` | Optional password and OIDC, both off by default |
| `/dashboard/settings/access-tokens` | `/keys` | Router keys. Panel sessions are the login cookie |
| `/dashboard/settings/feature-flags` | `/settings` | The helper toggles |
| `/dashboard/settings/cache` | `/cache` and `/settings` | |
| `/dashboard/settings/sidebar` | `/settings` Sidebar | Hide nav items in this browser. Settings stays |
| `/dashboard/settings/modality-bridge` | `/media` and chat errors | Image models stay on the media path. Chat refuses the wrong kind |
| `/dashboard/settings/pricing` | `/costs/pricing` | Catalog prices |
| `/dashboard/changelog` | `/changelog` | Renders `CHANGELOG.md` |
| `/dashboard/onboarding` | `/onboarding` | Live checks against this database |
| `/dashboard/usage` | `/usage` | Calls by model |
| `/dashboard/limits` | `/limits` | Requests per minute, plus key budgets |
| `/dashboard/system/proxy` | `/status/proxy` | Outbound proxy for provider calls |
| `/dashboard/media-providers` | `/providers` category filter | Media providers are catalog rows |
| `/dashboard/media-providers/[kind]` | `/media` | Image models you can call |
| `/dashboard/media-providers/[kind]/[id]` | `/providers/:slug` | |
| `/dashboard/profile` | `/usage` | Local counts only |
| `/dashboard/tokens` | `/keys` | |
| `/dashboard/providers/services` | skipped | Embedding another app would be an open proxy. `/services` stores a bookmark and opens it directly |
| `/dashboard/tools/traffic-inspector` | `/activity/:id` | Stored request JSON. No packet capture |
| `/dashboard/system/mitm-proxy` | skipped | TLS interception. See below |
| `/dashboard/system/1proxy` | skipped | A second proxy in front of arbitrary traffic |
| `/dashboard/plugins` | skipped | Loading plugin code |
| `/dashboard/plugins/[name]/config` | skipped | Same |
| `/dashboard/radar` | skipped | Remote offer and intel feeds |
| `/dashboard/radar/combos` | skipped | Same |
| `/dashboard/radar/intel` | skipped | Same |
| `/dashboard/radar/offers` | skipped | Same |
| `/dashboard/radar/setup` | skipped | Same |
| `/dashboard/leaderboard` | skipped | Would upload usage |
| `/dashboard/gamification/admin` | skipped | Same |
| `/dashboard/relay` | skipped | Relaying arbitrary third-party traffic |

Sidebar groups in OmniRoute (Home, OmniProxy, Compression, Tools, Integrations, Proxy, Analytics, Logs, System, Costs, Audit, Devtools, Agentic, Gamification, Media, Batch, Configuration, Help) are the sections Router, Work, Access, Observe, and System in the WowRouter sidebar.

## Public sign-in clients

Codex, xAI, Kimi Code, Claude Code, Antigravity, and GitHub Copilot sign in with the same public PKCE or device client identifiers OmniRoute ships. Those identifiers are installed-app client ids, not per-user secrets. Leave the client id field empty. `CODEX_OAUTH_CLIENT_ID`, `XAI_OAUTH_CLIENT_ID`, `KIMI_CODING_OAUTH_CLIENT_ID`, `CLAUDE_OAUTH_CLIENT_ID`, `ANTIGRAVITY_OAUTH_CLIENT_ID`, `ANTIGRAVITY_OAUTH_CLIENT_SECRET`, `GITHUB_OAUTH_CLIENT_ID`, and `GHE_COPILOT_OAUTH_CLIENT_ID` replace the default when set. Kilo Code does not publish a client id, so that button still needs `KILOCODE_OAUTH_CLIENT_ID`.

Claude Code's redirect is `https://platform.claude.com/oauth/code/callback`. After the browser lands there, paste the callback URL back into the provider page. A saved refresh token is exchanged on the next 401 for every provider, not only device-code providers.

## Private clients that now complete a chat

These providers no longer go to `/chat/completions`. Each one uses the same endpoint and body shape OmniRoute uses. Web-login calls use a Chrome TLS fingerprint (uTLS). Driving a signed-in website from this router may violate that site's terms. The owner accepted that risk.

| Provider | Call |
| --- | --- |
| cursor, cursor-api | Connect protobuf `POST https://api2.cursor.sh/agent.v1.AgentService/Run` |
| kiro, amazon-q | `generateAssistantResponse`, AWS EventStream `assistantResponseEvent.content` |
| antigravity, agy | `cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse` |
| grok-web | `POST https://grok.com/rest/app-chat/conversations/new` with the site cookie |
| deepseek-web | Session, DeepSeekHashV1 proof, then `POST /api/v0/chat/completion` |
| claude-web | `claude.ai` organization completion with the `sessionKey` cookie |
| t3-web | `POST https://t3.chat/api/chat` with the site cookie |

Sign-in also fills public client ids for Grok CLI, Openference, RenderHour, and Muse Code, in addition to Codex, xAI, Kimi, Claude Code, Antigravity, and GitHub Copilot. A refresh token is exchanged on the next 401.

## Request path, headers, and sign-in

WowRouter no longer sends every OpenAI-shaped provider to `base + /chat/completions` with only a bearer token.

- A base URL that already ends in the chat path is not given that path twice.
- Codex (`chatgpt.com/backend-api/codex`) is called on `/responses`, with `chatgpt-account-id` when the saved token JSON includes `account_id`, plus the Codex CLI `Version` and `Openai-Beta` headers.
- GitHub Copilot exchanges a `gho_` token at `https://api.github.com/copilot_internal/v2/token` and sends the Copilot CLI editor headers. Device sign-in uses GitHub's published Copilot client id unless `GITHUB_OAUTH_CLIENT_ID` is set.
- Claude Code OAuth tokens (`sk-ant-oat…` or a refresh token) send `anthropic-beta: claude-code-20250219,oauth-2025-04-20`. That header is also applied when native Anthropic passthrough skips the OpenAI decorator. Compression and memory still run on the Anthropic body.
- Shared providers send their required headers (OpenRouter referer and title, Cline, Kilo, Qoder, CodeBuddy, Perplexity, RouteWay, and the others in `catalog/headers.go`). A provider page can add a JSON object of extra headers. A name you set replaces the built-in value.
- Grok web, DeepSeek web, Claude web, and T3 web send the site's own request, with a Chrome TLS fingerprint. ChatGPT web stays off because OmniRoute drives it with Playwright and this image does not include a browser. Gemini web stays off because the page protocol is batchexecute. Perplexity web stays off because its session still needs that site's private payload. The other web-login entries in the table below stay off for the same reason: there is no stable HTTP chat call. **Using a signed-in website from a third-party router can violate that site's terms.**
- Cursor and Cursor API call `api2.cursor.sh` AgentService/Run with the Connect protobuf body OmniRoute encodes.
- Kiro and Amazon Q call `generateAssistantResponse` and read the EventStream reply. Antigravity and agy call Cloud Code Assist `streamGenerateContent`.
- xAI, Kimi Code, Codex, Claude Code, Antigravity, Grok CLI, Openference, RenderHour, and Muse Code sign in with the public client id. Leave the client id empty. Kilo Code still needs `KILOCODE_OAUTH_CLIENT_ID`.
- Moved bases, checked live: Arcee is `https://api.arcee.ai/api/v1` (`conductor.arcee.ai` does not resolve). FreeTheAi is `https://api.freetheai.org/v1` (`.xyz` returns 530). Gitlawb is `https://api.twigpine.com/v1` (the old path returns 404). SiliconFlow's default is the global host `https://api.siliconflow.com/v1`, and SiliconFlow China keeps `https://api.siliconflow.cn/v1`. Both SiliconFlow hosts answer an unauthenticated models call with the same invalid-token error.

The catalog also includes the OpenAI-compatible providers that were in OmniRoute and missing here. `auto` is not a provider. It remains the local router profile.

## What stays deferred

These are the gaps that are still intentional:

1. **ChatGPT web, Gemini web, and Perplexity web.** ChatGPT web is a Playwright page. Gemini web is batchexecute. Perplexity web still needs that site's private payload on top of a browser fingerprint. They stay off. Grok, DeepSeek, Claude, and T3 web are callable.
2. **Other web-login and local-binary providers** in the audit table. Each row says why chat is off: a private page protocol, a local CLI binary, or an OAuth token whose chat API is not OpenAI-compatible. They are not sent to `/chat/completions`.
3. **Fusion, pipeline, and jev routing.** Those strategies run several models and merge or judge the replies. WowRouter now has the single-call strategies OmniRoute lists aside from those three: power-of-two, random, strict random, cost-optimized, reset-aware, expiry-first, context, context relay, cache, last known good, and latency, on top of the quota strategies it already had.
4. **Kilo Code's client id.** Kilo Code does not publish one. Set `KILOCODE_OAUTH_CLIENT_ID`, or paste a token. The other OAuth providers use the public client id.
5. **MCP and CLI breadth.** The local MCP server and agent card cover chat, models, providers, usage, combos, quota, health, compression, skills, cost, endpoints, and routing. OmniRoute's larger tool list is mostly its own dashboard admin. The npm CLI adds health, models, providers, chat, embeddings, strategies, and a local compression preview. It does not grow into a second control plane.
6. **LLMLingua and Omniglyph** still need model weights this repo does not ship. Headroom is a local ranker, not a neural compressor.

New local routes: `POST /v1/embeddings`, `POST /v1/audio/transcriptions`, `POST /v1/audio/speech`, and `POST /v1/rerank`. Each forwards to the same path on the model's provider, with that provider's auth and headers.

A circuit opens for a provider after repeated 5xx or connection failures. Three 404, 408, 429, or 5xx responses lock that model without blocking the provider's other models. Rate-limit header cooldowns still apply.

## Skipped, and why

These are the only gaps. Each one is unsafe or would send data off this computer. A page that merely is not a separate URL is not a gap. It is linked from the page in the table.

1. **TLS interception** (`/dashboard/system/mitm-proxy`). Installing a local certificate authority to read other programs' HTTPS is not an endpoint the user points at a client. It stays out.
2. **Traffic capture beyond stored requests.** Activity already keeps the request body for a call the router handled. Sniffing other programs is the same risk as MITM.
3. **Embedded service reverse proxy** (`/dashboard/providers/services`). Proxying another app's UI through WowRouter is an open proxy. Bookmarks open the URL in the browser instead.
4. **1Proxy / relay.** A general relay in front of arbitrary hosts is the same open-proxy risk.
5. **Plugin code.** WowRouter does not load or run third-party code. MCP, A2A, webhooks, and skills are the extension points, and skills are text.
6. **Radar, leaderboard, and gamification admin.** Those flows collect or publish usage outside this machine. Usage, costs, and keys stay local.
7. **LLMLingua and Omniglyph.** They need model weights this repo does not ship. The compression page says so and previews the local modes.
8. **Shell launch for CLI, ACP, and conductor.** Starting an arbitrary binary, or speaking a private socket that binary owns, is not a stable API. The Agents page can record the name. Cloud agents with an HTTP API are real providers.

## Every OmniRoute provider

This table is the 491-row OmniRoute audit. `working` means a chat call uses a real protocol for that provider. `off` means chat is not sent to `/chat/completions`, and the detail is the reason.

| Provider | Status | Detail |
| --- | --- | --- |
| `360ai` | working | Protocol `openai_chat`. 360 AI. |
| `88api` | working | Protocol `openai_chat`. 88API. |
| `9router` | working | Protocol `openai_chat`. 9router. |
| `adapta-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `adobe-firefly` | off | RECOMMENDED: firefly.adobe.com signed-in → F12 → Network → click firefly-3p.ff.adobe.io (generate-async or models/discovery) → Request Headers → Authorization → copy the token AFTER 'Bearer ' (starts with eyJ…). Cookie-only from firefly.adobe.com mints a GUEST token → 401/403; only multi-domain IMS cookies (adobelogin.com) or that Bearer JWT work. Unofficial/experimental media + Limits. |
| `agentrouter` | working | Protocol `openai_chat`. AgentRouter. |
| `agnes` | working | Protocol `openai_chat`. Agnes AI. |
| `agnes-cn` | working | Protocol `openai_chat`. Agnes AI (China). |
| `agy` | working | Protocol `executor`. Antigravity CLI. |
| `ai21` | working | Protocol `openai_chat`. AI21 Labs. |
| `aiand` | working | Protocol `openai_chat`. ai&. |
| `aicodewith` | working | Protocol `openai_chat`. AI Code With. |
| `aicoming-top` | working | Protocol `openai_chat`. AIComing. |
| `aigc2d` | working | Protocol `openai_chat`. AIGC2D. |
| `aigocode` | working | Protocol `openai_chat`. AIGoCode. |
| `aihorde` | working | Protocol `openai_chat`. AI Horde. |
| `aihubmix` | working | Protocol `openai_chat`. AIHubMix. |
| `aimlapi` | working | Protocol `openai_chat`. AI/ML API. |
| `ainative` | working | Protocol `openai_chat`. AINative Studio. |
| `ainetcafe` | working | Protocol `openai_chat`. ainetcafe. |
| `aion` | working | Protocol `openai_chat`. Aion Labs. |
| `dashscope` | working | Protocol `openai_chat`. Alibaba Cloud Model Studio. |
| `alibaba-cn` | working | Protocol `openai_chat`. Alibaba (China). |
| `alltokens` | working | Protocol `openai_chat`. AllTokens. |
| `amazon-nova` | working | Protocol `openai_chat`. Amazon Nova. |
| `amazon-q` | working | Protocol `executor`. Amazon Q. |
| `amux` | working | Protocol `openai_chat`. Amux. |
| `ant-ling` | working | Protocol `openai_chat`. Ant Ling / Ring (inclusionAI). |
| `anthropic` | working | Protocol `anthropic_messages`. Anthropic. |
| `antigravity` | working | Protocol `executor`. Antigravity. |
| `anyapi` | working | Protocol `openai_chat`. AnyAPI AI. |
| `anysearch-search` | working | Protocol `search`. AnySearch. |
| `apertis` | working | Protocol `openai_chat`. Apertis. |
| `api-airforce` | working | Protocol `openai_chat`. Api.airforce. |
| `apimart` | working | Protocol `openai_chat`. APIMart. |
| `apmix` | working | Protocol `openai_chat`. Apmix. |
| `arcee` | working | Protocol `openai_chat`. Arcee AI. |
| `assemblyai` | working | Protocol `audio_speech`. AssemblyAI. |
| `atlascloud` | working | Protocol `openai_chat`. Atlas Cloud. |
| `atria-asi` | working | Protocol `openai_chat`. Atria Dawn. |
| `auggie` | off | Local passthrough runs the Augment CLI (`auggie`) on this machine.; Augment (Auggie CLI) requires the `auggie` binary installed and authenticated locally (`auggie login`). |
| `auriko` | working | Protocol `openai_chat`. Auriko. |
| `auto` | not a provider | OmniRoute's Auto row is the local zero-config model id. WowRouter keeps `auto` as a routing profile, not a catalog provider. |
| `aws-polly` | working | Protocol `audio_speech`. AWS Polly. |
| `azure-cognitive-services` | working | Protocol `openai_chat`. Azure AI Foundry. |
| `azure-openai` | working | Protocol `openai_chat`. Azure OpenAI. |
| `bai` | working | Protocol `openai_chat`. b.ai. |
| `baichuan` | working | Protocol `openai_chat`. Baichuan. |
| `baidu-qianfan` | working | Protocol `openai_chat`. Baidu (ERNIE). |
| `bailian-coding-plan` | working | Protocol `anthropic_messages`. Alibaba Token Plan. |
| `baseten` | working | Protocol `openai_chat`. Baseten. |
| `bazaarlink` | working | Protocol `openai_chat`. BazaarLink. |
| `beatapi` | working | Protocol `openai_chat`. BeatAPI. |
| `bedrock` | working | Protocol `bedrock_chat`. Amazon Bedrock. |
| `bee-heossi` | working | Protocol `openai_chat`. Bee by HEOSSI. |
| `zhipu` | working | Protocol `openai_chat`. BigModel.cn (Zhipu). |
| `bilibili-index-translate` | working | Protocol `openai_chat`. Bilibili Index-Translate. |
| `black-forest-labs` | working | Protocol `native_media`. Black Forest Labs. |
| `blackbox` | working | Protocol `openai_chat`. Blackbox AI. |
| `blackbox-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `bluesminds` | working | Protocol `openai_chat`. BluesMinds. |
| `brave-search` | working | Protocol `search`. Brave Search. |
| `byteplus` | working | Protocol `openai_chat`. BytePlus ModelArk. |
| `bytez` | working | Protocol `openai_chat`. Bytez. |
| `cartesia` | working | Protocol `audio_speech`. Cartesia. |
| `cerebras` | working | Protocol `openai_chat`. Cerebras. |
| `cerebrium` | working | Protocol `openai_chat`. Cerebrium. |
| `charm-hyper` | working | Protocol `openai_chat`. Charm Hyper. |
| `chat-oripe` | working | Protocol `openai_chat`. Chat Oripe. |
| `chatanywhere` | working | Protocol `openai_chat`. ChatAnywhere. |
| `chatgpt` | working | Protocol `openai_chat`. ChatGPT. |
| `chatgpt-web` | off | ChatGPT web chat is a Playwright browser session on chatgpt.com, not an HTTP API. WowRouter does not ship a browser, so this provider stays off. Driving the signed-in site can violate OpenAI's terms. |
| `chatgpt-web-codex` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `chatplayground` | off | Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms. |
| `cheaperinference` | working | Protocol `openai_chat`. Cheaper Inference. |
| `cheapllm-shop` | working | Protocol `openai_chat`. CheapLLM.shop. |
| `chenzk` | working | Protocol `openai_chat`. Chenzk API. |
| `cherryin` | working | Protocol `openai_chat`. CherryIN. |
| `chutes` | working | Protocol `openai_chat`. Chutes.ai. |
| `clarifai` | working | Protocol `openai_chat`. Clarifai. |
| `claude-code` | working | Protocol `anthropic_messages`. Claude Code. |
| `claude-web` | working | Protocol `executor`. Claude Web. |
| `cline` | working | Protocol `openai_chat`. Cline. |
| `clinepass` | working | Protocol `openai_chat`. ClinePass. |
| `cliproxyapi` | working | Protocol `openai_chat`. CLIProxyAPI. |
| `closeai-proxy` | working | Protocol `openai_chat`. CloseAI Proxy. |
| `cloudcode-one` | working | Protocol `openai_chat`. CloudCode.ONE. |
| `cloudflare-workers-ai` | working | Protocol `openai_chat`. Cloudflare Workers AI. |
| `cloudflare-playground` | off | Free Cloudflare's AI Playground: GLM 5.2, Kimi K2.7 Code, DeepSeek V4 Pro, gpt-oss-120B and 16 more. No account, no API key.; No credentials required anonymous browser sessions over a reverse-engineered cf_agent WebSocket protocol (Playwright transport).; Cloudflare AI Playground uses a reverse-engineered anonymous WebSocket protocol (no official API). Requires Playwright with a Chromium browser on first reque… |
| `cloudgpu` | working | Protocol `openai_chat`. CloudGPU. |
| `clova-studio` | working | Protocol `clova_chat`. Naver CLOVA Studio. |
| `codebuddy-cn` | working | Protocol `openai_chat`. CodeBuddy CN. |
| `codebuddy-intl` | working | Protocol `openai_chat`. CodeBuddy Intl. |
| `codestral` | working | Protocol `openai_chat`. Codestral. |
| `codex` | working | Protocol `openai_chat`. OpenAI Codex. |
| `codex-app-server` | off | The Codex CLI app-server manages its own ChatGPT sign-in (~/.codex/auth.json, auto-refreshed). Use u201cSign in with ChatGPTu201d if the CLI is not yet authenticated.; OpenAI Codex (App-Server) drives the Codex CLI's local app-server (JSON-RPC over WebSocket). Requires the codex CLI reachable at the… |
| `codex-cloud` | working | Protocol `openai_chat`. Codex Cloud. |
| `codex-search` | working | Protocol `search`. Codex Web Search (ChatGPT). |
| `cohere` | working | Protocol `cohere_chat`. Cohere. |
| `cometapi` | working | Protocol `openai_chat`. CometAPI. |
| `comfyui` | working | Protocol `comfy_prompt`. ComfyUI. |
| `command-code` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `compactif` | working | Protocol `openai_chat`. CompactifAI. |
| `conol-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `context7` | working | Protocol `search`. Context7 (library docs). |
| `copilot-m365-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `copilot-web` | working | Protocol `session_token`. Microsoft Copilot Web. |
| `coralbricks` | working | Protocol `openai_chat`. CoralBricks. |
| `cortecs` | working | Protocol `openai_chat`. Cortecs. |
| `coze` | working | Protocol `openai_chat`. Coze. |
| `crazyrouter` | working | Protocol `openai_chat`. Crazyrouter. |
| `crof` | working | Protocol `openai_chat`. CrofAI. |
| `crusoe` | working | Protocol `openai_chat`. Crusoe Cloud. |
| `cubence` | working | Protocol `openai_chat`. Cubence. |
| `cursor` | working | Protocol `executor`. Cursor IDE. |
| `cursor-api` | working | Protocol `executor`. Cursor API. |
| `dahl` | working | Protocol `openai_chat`. Dahl. |
| `daoxe` | working | Protocol `openai_chat`. DaoXE. |
| `databricks` | working | Protocol `openai_chat`. Databricks. |
| `datarobot` | working | Protocol `openai_chat`. DataRobot. |
| `deapi` | working | Protocol `openai_chat`. deAPI. |
| `deepai` | working | Protocol `native_media`. DeepAI. |
| `deepgram` | working | Protocol `audio_speech`. Deepgram. |
| `deepinfra` | working | Protocol `openai_chat`. DeepInfra. |
| `deepseek` | working | Protocol `openai_chat`. DeepSeek. |
| `deepseek-web` | working | Protocol `executor`. DeepSeek Web. |
| `demonroute` | working | Protocol `openai_chat`. Demon Route. |
| `devin` | working | Protocol `cloud_agent`. Devin. |
| `devin-cli` | off | Requires the Devin CLI binary. Run `devin auth login` to authenticate, or provide your WINDSURF_API_KEY. Install: https://cli.devin.ai |
| `devin-cli-agentic` | off | Authentication is owned by the official Devin CLI in its isolated bridge volume.; This provider accepts only the official Devin CLI over local ACP stdio and never falls back to another provider. |
| `devin-desktop` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `dgrid` | working | Protocol `openai_chat`. DGrid. |
| `dify` | working | Protocol `openai_chat`. Dify. |
| `digitalocean` | working | Protocol `openai_chat`. DigitalOcean. |
| `dit` | working | Protocol `openai_chat`. DIT.ai. |
| `dmxapi` | working | Protocol `openai_chat`. DMXAPI. |
| `docker-model-runner` | working | Protocol `openai_chat`. Docker Model Runner. |
| `dothoosh` | working | Protocol `openai_chat`. DotHoosh. |
| `doubao` | working | Protocol `openai_chat`. Doubao. |
| `doubao-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `dreamprompting` | working | Protocol `openai_chat`. DreamPrompting. |
| `duckduckgo-web` | working | Protocol `duck_chat`. DuckDuckGo AI Chat. |
| `dxnt` | working | Protocol `openai_chat`. DXNT / DX Token. |
| `eden-ai` | working | Protocol `openai_chat`. Eden AI. |
| `electronhub` | working | Protocol `openai_chat`. Electron Hub. |
| `elevenlabs` | working | Protocol `audio_speech`. ElevenLabs. |
| `empiriolabs` | working | Protocol `openai_chat`. EmpirioLabs AI. |
| `empower` | working | Protocol `openai_chat`. Empower. |
| `eurouter` | working | Protocol `openai_chat`. EURouter. |
| `exa-search` | working | Protocol `search`. Exa Search. |
| `factory` | working | Protocol `openai_chat`. Factory. |
| `fal-ai` | working | Protocol `native_media`. Fal.ai. |
| `fastrouter` | working | Protocol `openai_chat`. FastRouter. |
| `featherless-ai` | working | Protocol `openai_chat`. Featherless AI. |
| `fenayai` | working | Protocol `openai_chat`. FenayAI. |
| `fenno` | working | Protocol `openai_chat`. Fenno. |
| `firecrawl` | working | Protocol `search`. Firecrawl. |
| `fireworks` | working | Protocol `openai_chat`. Fireworks AI. |
| `fishaudio` | working | Protocol `audio_speech`. Fish Audio. |
| `free-ai` | working | Protocol `openai_chat`. Free.ai. |
| `freeaiapikey` | working | Protocol `openai_chat`. FreeAIAPIKey. |
| `freebuff` | working | Protocol `openai_chat`. Freebuff. |
| `freeinference` | working | Protocol `openai_chat`. FreeInference. |
| `freemodel-dev` | working | Protocol `openai_chat`. FreeModel.dev. |
| `freetheai` | working | Protocol `openai_chat`. FreeTheAi. |
| `friendli` | working | Protocol `openai_chat`. FriendliAI. |
| `g4f-gemini` | working | Protocol `openai_chat`. g4f.space — Gemini. |
| `g4f-groq` | working | Protocol `openai_chat`. g4f.space — Groq. |
| `g4f-nvidia` | working | Protocol `openai_chat`. g4f.space — NVIDIA. |
| `g4f-ollama` | working | Protocol `openai_chat`. g4f.space — Ollama. |
| `g4f-pollinations` | working | Protocol `openai_chat`. g4f.space — Pollinations. |
| `galadriel` | working | Protocol `openai_chat`. Galadriel. |
| `gemini` | working | Protocol `openai_chat`. Gemini (Google AI Studio). |
| `gemini-web` | off | Gemini web chat uses Google's private batchexecute page protocol. There is no stable JSON chat call, so this provider stays off. |
| `getgoapi` | working | Protocol `openai_chat`. GoAPI. |
| `ghe-copilot` | working | Protocol `oauth_device`. GitHub Enterprise Copilot. |
| `gigachat` | working | Protocol `openai_chat`. GigaChat (Sber). |
| `gisoo` | working | Protocol `openai_chat`. Gisoo. |
| `github-copilot` | working | Protocol `openai_chat`. GitHub Copilot. |
| `gitlab` | working | Protocol `openai_chat`. GitLab Duo PAT. |
| `gitlab-duo` | working | Protocol `gitlab_duo`. GitLab Duo. |
| `gitlawb` | working | Protocol `openai_chat`. Gitlawb Opengateway (MiMo). |
| `gitlawb-gmi` | working | Protocol `openai_chat`. Gitlawb Opengateway (GMI Cloud). |
| `gizmo` | working | Protocol `openai_chat`. Gizmo. |
| `gladia` | working | Protocol `audio_speech`. Gladia. |
| `glm-coding` | working | Protocol `openai_chat`. GLM Coding. |
| `glm-cn` | working | Protocol `openai_chat`. GLM Coding (China). |
| `glmt` | working | Protocol `openai_chat`. GLM Thinking. |
| `gmicloud` | working | Protocol `openai_chat`. GMI Cloud Inference Engine. |
| `gonkarouter` | working | Protocol `openai_chat`. GonkaRouter. |
| `google-pse-search` | working | Protocol `search`. Google Programmable Search. |
| `gpt4all` | working | Protocol `openai_chat`. GPT4All. |
| `greenpt` | working | Protocol `openai_chat`. GreenPT. |
| `grok-cli` | working | Protocol `openai_chat`. Grok Build. |
| `grok-web` | working | Protocol `executor`. Grok Web (Subscription). |
| `grokified` | working | Protocol `openai_chat`. Grokified. |
| `groq` | working | Protocol `openai_chat`. Groq. |
| `haiper` | working | Protocol `openai_chat`. Haiper. |
| `hanzo` | working | Protocol `openai_chat`. Hanzo. |
| `hcnsec` | working | Protocol `openai_chat`. Huancheng Public API. |
| `helicone` | working | Protocol `openai_chat`. Helicone. |
| `helixmind` | working | Protocol `openai_chat`. HelixMind. |
| `helyxai` | working | Protocol `openai_chat`. Helyx AI. |
| `heroku` | working | Protocol `openai_chat`. Heroku AI. |
| `hetzner` | working | Protocol `openai_chat`. Hetzner Inference API. |
| `hostinger` | working | Protocol `openai_chat`. Hostinger AI Router. |
| `hpc-ai` | working | Protocol `openai_chat`. HPC-AI. |
| `huggingchat` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `huggingface` | working | Protocol `openai_chat`. HuggingFace. |
| `hyperagent` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `hyperbolic` | working | Protocol `openai_chat`. Hyperbolic. |
| `ideogram` | working | Protocol `openai_chat`. Ideogram. |
| `iflytek` | working | Protocol `openai_chat`. iFlytek Spark. |
| `ifm` | working | Protocol `openai_chat`. IFM (MBZUAI). |
| `impossibl` | working | Protocol `openai_chat`. Impossibl. |
| `inception` | working | Protocol `openai_chat`. Inception. |
| `inferbase` | working | Protocol `openai_chat`. Inferbase. |
| `inference-net` | working | Protocol `openai_chat`. Inference.net. |
| `inferenceapis` | working | Protocol `openai_chat`. Inference APIs. |
| `infini-ai` | working | Protocol `openai_chat`. Infini AI. |
| `infinity` | working | Protocol `openai_chat`. Infinity. |
| `infron` | working | Protocol `openai_chat`. Infron. |
| `inner-ai` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `internlm` | working | Protocol `openai_chat`. InternLM (Intern-S1). |
| `inworld` | working | Protocol `audio_speech`. Inworld. |
| `jamaibase` | working | Protocol `openai_chat`. JamAI Base. |
| `jan` | working | Protocol `openai_chat`. Jan. |
| `jembatanai` | working | Protocol `openai_chat`. JembatanAI. |
| `jina-ai` | working | Protocol `embedding`. Jina AI (Foundation API). |
| `jina-reader` | working | Protocol `search`. Jina Reader (r.jina.ai). |
| `jules` | working | Protocol `cloud_agent`. Google Jules. |
| `keenable-search` | working | Protocol `search`. Keenable Search. |
| `kenari` | working | Protocol `openai_chat`. Kenari. |
| `kie` | working | Protocol `openai_chat`. KIE.AI. |
| `kilo-gateway` | working | Protocol `openai_chat`. Kilo Gateway. |
| `kilocode` | working | Protocol `openai_chat`. Kilo Code. |
| `kimi` | working | Protocol `openai_chat`. Kimi (Legacy Moonshot API). |
| `kimi-coding` | working | Protocol `anthropic_messages`. Kimi Code CLI. |
| `kimi-coding-apikey` | working | Protocol `openai_chat`. Kimi Code API Key. |
| `kimi-search` | working | Protocol `search`. Kimi Search. |
| `kimi-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `kiosapi` | working | Protocol `openai_chat`. Kiosapi. |
| `kiro` | working | Protocol `executor`. Kiro AI. |
| `koboldcpp` | working | Protocol `openai_chat`. KoboldCpp. |
| `kymaapi` | working | Protocol `openai_chat`. Kyma API. |
| `lambda-ai` | working | Protocol `openai_chat`. Lambda AI. |
| `laozhang` | working | Protocol `openai_chat`. LaoZhang AI. |
| `lemonade` | working | Protocol `openai_chat`. Lemonade Server. |
| `leonardo` | working | Protocol `openai_chat`. Leonardo AI. |
| `libertai` | working | Protocol `openai_chat`. LibertAI. |
| `linkup-search` | working | Protocol `search`. Linkup Search. |
| `liquid` | working | Protocol `openai_chat`. Liquid AI. |
| `literouter` | working | Protocol `openai_chat`. LiteRouter. |
| `llama-cpp` | working | Protocol `openai_chat`. llama.cpp. |
| `llamafile` | working | Protocol `openai_chat`. Llamafile. |
| `llamagate` | working | Protocol `openai_chat`. LlamaGate. |
| `llm-kiwi` | working | Protocol `openai_chat`. LLM.Kiwi. |
| `llm7` | working | Protocol `openai_chat`. LLM7.io. |
| `llm-gateway` | working | Protocol `openai_chat`. LLM Gateway. |
| `llmtr` | working | Protocol `openai_chat`. LLMTR. |
| `lm-studio` | working | Protocol `openai_chat`. LM Studio. |
| `lmarena` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `logfare` | working | Protocol `openai_chat`. Logfare. |
| `longcat` | working | Protocol `openai_chat`. LongCat AI. |
| `lucidity` | working | Protocol `openai_chat`. Lucidity Composite. |
| `lyceum` | working | Protocol `openai_chat`. Lyceum. |
| `magnific` | working | Protocol `openai_chat`. Magnific. |
| `maritalk` | working | Protocol `openai_chat`. Maritalk. |
| `martllm` | working | Protocol `openai_chat`. MartLLM. |
| `maxai` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `megabrain` | working | Protocol `openai_chat`. MegaBrain. |
| `meganova-ai` | working | Protocol `openai_chat`. MegaNova AI. |
| `meldport` | working | Protocol `openai_chat`. Meldport. |
| `meta-llama` | working | Protocol `openai_chat`. Meta Llama API. |
| `miapi` | working | Protocol `openai_chat`. MIAPI. |
| `minimax` | working | Protocol `openai_chat`. Minimax Coding. |
| `minimax-cn` | working | Protocol `openai_chat`. Minimax (China). |
| `minimax-code` | working | Protocol `openai_chat`. MiniMax Code. |
| `mistral` | working | Protocol `openai_chat`. Mistral. |
| `mixedbread` | working | Protocol `embedding`. Mixedbread AI. |
| `mixlayer` | working | Protocol `openai_chat`. Mixlayer. |
| `mlx-gemma` | working | Protocol `openai_chat`. MLX Gemma 26B. |
| `mlx-qwen` | working | Protocol `openai_chat`. MLX Qwen 3.8 27B. |
| `mnn-ai` | working | Protocol `openai_chat`. MNN AI. |
| `modal` | working | Protocol `openai_chat`. Modal. |
| `modelscope` | working | Protocol `openai_chat`. ModelScope. |
| `modelverse` | working | Protocol `openai_chat`. ModelVerse. |
| `monsterapi` | working | Protocol `openai_chat`. MonsterAPI. |
| `moonshot` | working | Protocol `openai_chat`. Kimi. |
| `morph` | working | Protocol `openai_chat`. Morph. |
| `muse-code` | working | Protocol `openai_chat`. Muse Code (Meta). |
| `muse-spark-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `nabh-cloud` | working | Protocol `openai_chat`. Nabh Cloud. |
| `nace` | working | Protocol `systemone`. Nace (Drex Decisions API). |
| `naga-ac` | working | Protocol `openai_chat`. Naga.ac. |
| `naga` | working | Protocol `openai_chat`. Naga AI. |
| `nan` | working | Protocol `openai_chat`. NaN.Builders. |
| `nanogpt` | working | Protocol `openai_chat`. NanoGPT. |
| `nara` | working | Protocol `openai_chat`. NaraRouter. |
| `navy` | working | Protocol `openai_chat`. NavyAI. |
| `nebius` | working | Protocol `openai_chat`. Nebius AI. |
| `neosantara` | working | Protocol `openai_chat`. Neosantara. |
| `netwrck` | working | Protocol `openai_chat`. Netwrck. |
| `nimble-search` | working | Protocol `search`. Nimble Search. |
| `nlpcloud` | working | Protocol `openai_chat`. NLP Cloud. |
| `nomic` | working | Protocol `embedding`. Nomic. |
| `notion-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `notrack-web` | off | Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms. |
| `nous-research` | working | Protocol `openai_chat`. Nous Research. |
| `novita` | working | Protocol `openai_chat`. Novita AI. |
| `nscale` | working | Protocol `openai_chat`. nScale. |
| `nube` | working | Protocol `openai_chat`. Nube.sh. |
| `nvidia` | working | Protocol `openai_chat`. NVIDIA NIM. |
| `oci` | working | Protocol `openai_chat`. OCI Generative AI. |
| `ofoxai` | working | Protocol `openai_chat`. OfoxAI. |
| `ollama-cloud` | working | Protocol `ollama_chat`. Ollama Cloud. |
| `ollama` | working | Protocol `ollama_chat`. Ollama. |
| `ollama-search` | working | Protocol `ollama_chat`. Ollama Search. |
| `oneminai` | working | Protocol `openai_chat`. 1min.AI. |
| `onomeo` | working | Protocol `openai_chat`. onomeo. |
| `oobabooga` | working | Protocol `openai_chat`. oobabooga. |
| `openadapter` | working | Protocol `openai_chat`. OpenAdapter. |
| `openai` | working | Protocol `openai_chat`. OpenAI. |
| `opencode-go` | working | Protocol `openai_chat`. OpenCode Go. |
| `opencode-server` | working | Protocol `openai_chat`. OpenCode CLI Server. |
| `opencode-zen` | working | Protocol `openai_chat`. OpenCode Zen. |
| `openference` | working | Protocol `openai_chat`. Openference. |
| `openference-api` | working | Protocol `openai_chat`. Openference API. |
| `openinfer` | working | Protocol `openai_chat`. OpenInfer. |
| `openrouter` | working | Protocol `openai_chat`. OpenRouter. |
| `openvecta` | working | Protocol `openai_chat`. OpenVecta. |
| `opper` | working | Protocol `openai_chat`. Opper. |
| `orcarouter` | working | Protocol `openai_chat`. OrcaRouter. |
| `ospreyai` | working | Protocol `openai_chat`. OspreyAI. |
| `ovhcloud` | working | Protocol `openai_chat`. OVHcloud AI. |
| `packycode` | working | Protocol `openai_chat`. PackyCode. |
| `parallel-search` | working | Protocol `search`. Parallel Search. |
| `paraloncloud` | working | Protocol `openai_chat`. ParalonCloud. |
| `parasail` | working | Protocol `openai_chat`. Parasail. |
| `perplexity` | working | Protocol `openai_chat`. Perplexity. |
| `perplexity-agent` | working | Protocol `openai_chat`. Perplexity Agent. |
| `perplexity-search` | working | Protocol `search`. Perplexity Search. |
| `perplexity-web` | off | Perplexity's web session answers a normal HTTP client with a challenge. OmniRoute drives that page with a browser TLS session and a private payload. This provider stays off. |
| `piapi` | working | Protocol `openai_chat`. PiAPI. |
| `pioneer` | working | Protocol `openai_chat`. Pioneer AI. |
| `plamo` | working | Protocol `openai_chat`. PLaMo. |
| `playht` | working | Protocol `audio_speech`. PlayHT. |
| `plugsky` | working | Protocol `openai_chat`. Plugsky. |
| `poe` | working | Protocol `openai_chat`. Poe. |
| `poe-web` | off | Paste your p-b cookie value from poe.com (DevTools → Application → Cookies → p-b) |
| `poixe-ai` | working | Protocol `openai_chat`. Poixe AI. |
| `pollinations` | working | Protocol `openai_chat`. Pollinations AI. |
| `poolside` | working | Protocol `openai_chat`. Poolside. |
| `predibase` | working | Protocol `openai_chat`. Predibase. |
| `prisminference` | working | Protocol `openai_chat`. Prism Inference. |
| `promptql` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `publicai` | working | Protocol `openai_chat`. PublicAI. |
| `baidu-qianfan` | working | Protocol `openai_chat`. Baidu Qianfan. |
| `qiniu` | working | Protocol `openai_chat`. Qiniu. |
| `qoder` | working | Protocol `openai_chat`. Qoder. |
| `qwen-cloud` | working | Protocol `openai_chat`. Qwen Cloud. |
| `qwen-cloud-token-plan` | working | Protocol `openai_chat`. Qwen Cloud Token Plan. |
| `qwenwork` | working | Protocol `openai_chat`. QwenWork. |
| `qwenwork-enterprise` | off | QwenWork Enterprise. OAuth provider whose chat protocol is not an OpenAI-compatible URL. Sign-in can store a token, but chat stays off until a supported executor exists. |
| `recraft` | working | Protocol `native_media`. Recraft. |
| `reflection-ai` | working | Protocol `openai_chat`. Reflection AI. |
| `refuseless` | working | Protocol `openai_chat`. Refuseless. |
| `regolo` | working | Protocol `openai_chat`. Regolo AI. |
| `reka` | working | Protocol `openai_chat`. Reka. |
| `renderhour` | off | RenderHour. OAuth provider whose chat protocol is not an OpenAI-compatible URL. Sign-in can store a token, but chat stays off until a supported executor exists. |
| `replicate` | working | Protocol `openai_chat`. Replicate. |
| `requesty` | working | Protocol `openai_chat`. Requesty. |
| `rev-ai` | working | Protocol `audio_speech`. Rev AI. |
| `rewind` | working | Protocol `openai_chat`. Rewind.ai. |
| `router9` | working | Protocol `openai_chat`. Router9. |
| `routerplex` | working | Protocol `openai_chat`. RouterPlex. |
| `routeway` | working | Protocol `openai_chat`. Routeway. |
| `runanywhere` | working | Protocol `openai_chat`. RunAnywhere. |
| `runcrate` | working | Protocol `openai_chat`. Runcrate. |
| `runwayml` | working | Protocol `native_media`. Runway. |
| `sambanova` | working | Protocol `openai_chat`. SambaNova. |
| `sap-ai-core` | working | Protocol `sap_ai_core`. SAP Generative AI Hub. |
| `sarvam` | working | Protocol `openai_chat`. Sarvam AI. |
| `scaledown` | working | Protocol `openai_chat`. ScaleDown. |
| `scaleway` | working | Protocol `openai_chat`. Scaleway AI. |
| `scx` | working | Protocol `openai_chat`. SCX.ai. |
| `sdwebui` | working | Protocol `sdwebui`. SD WebUI. |
| `sealion` | working | Protocol `openai_chat`. SEA-LION. |
| `searchapi-search` | working | Protocol `search`. SearchAPI. |
| `searxng-search` | working | Protocol `search`. SearXNG Search. |
| `seekai` | working | Protocol `openai_chat`. SeekAi. |
| `segmind` | working | Protocol `native_media`. Segmind. |
| `sensenova` | working | Protocol `openai_chat`. SenseNova. |
| `septor` | working | Protocol `openai_chat`. Septor Labs. |
| `serper-search` | working | Protocol `search`. Serper Search. |
| `sglang` | working | Protocol `openai_chat`. SGLang. |
| `shengsuanyun` | working | Protocol `openai_chat`. Shengsuanyun. |
| `siliconflow` | working | Protocol `openai_chat`. SiliconFlow. |
| `siliconflow-cn` | working | Protocol `openai_chat`. SiliconFlow (China). |
| `simplellm` | working | Protocol `openai_chat`. SimpleLLM. |
| `snowflake-cortex` | working | Protocol `openai_chat`. Snowflake Cortex. |
| `soniox` | working | Protocol `audio_speech`. Soniox. |
| `sparkdesk` | working | Protocol `openai_chat`. SparkDesk. |
| `speechmatics` | working | Protocol `audio_speech`. Speechmatics. |
| `speka` | working | Protocol `openai_chat`. Speka AI. |
| `stability-ai` | working | Protocol `native_media`. Stability AI. |
| `standardcompute` | working | Protocol `openai_chat`. Standard Compute. |
| `stepfun` | working | Protocol `openai_chat`. StepFun. |
| `subq` | working | Protocol `systemone`. SubQ (Decisions API). |
| `sumopod` | working | Protocol `openai_chat`. SumoPod. |
| `synap` | working | Protocol `openai_chat`. Synap402. |
| `synthetic` | working | Protocol `openai_chat`. Synthetic. |
| `syntx` | off | Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms. |
| `t3-web` | working | Protocol `executor`. t3.chat (Pro/Free). |
| `tabbyapi` | working | Protocol `openai_chat`. TabbyAPI. |
| `tabitoken` | working | Protocol `openai_chat`. TabiToken. |
| `tavily-search` | working | Protocol `search`. Tavily Search. |
| `tencent` | working | Protocol `openai_chat`. Tencent Hunyuan. |
| `tencent-aistudio-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `tensormesh` | working | Protocol `openai_chat`. Tensormesh. |
| `the-grid` | working | Protocol `openai_chat`. The Grid. |
| `thebai` | working | Protocol `openai_chat`. TheB.AI. |
| `therouter` | working | Protocol `openai_chat`. TheRouter. |
| `tinycms-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `tinyfish` | working | Protocol `search`. TinyFish Fetch. |
| `together` | working | Protocol `openai_chat`. Together AI. |
| `token-kiosk` | working | Protocol `openai_chat`. Token Kiosk. |
| `tokenharbor` | working | Protocol `openai_chat`. Token Harbor. |
| `tokenmarket` | working | Protocol `openai_chat`. Token Market. |
| `tokenreply` | working | Protocol `openai_chat`. TokenReply. |
| `tokenrouter` | working | Protocol `openai_chat`. TokenRouter. |
| `topaz` | working | Protocol `native_media`. Topaz. |
| `trae` | working | Protocol `openai_chat`. Trae. |
| `triton` | working | Protocol `openai_chat`. NVIDIA Triton. |
| `ttoken` | working | Protocol `openai_chat`. TTOken. |
| `twinmind` | off | Unofficial web-login session. WowRouter does not speak this site's private browser protocol, so the entry is hidden from chat. Connecting a web session to a third-party router may violate the site's terms. |
| `typesafe` | working | Protocol `systemone`. TypeSafe AI. |
| `typhoon` | working | Protocol `openai_chat`. Typhoon. |
| `uc` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `uc-direct` | working | Protocol `openai_chat`. UC Direct (uncensored.com). |
| `udio` | working | Protocol `openai_chat`. Udio. |
| `uncloseai` | working | Protocol `openai_chat`. UncloseAI. |
| `unifically` | working | Protocol `openai_chat`. Unifically. |
| `unisound` | working | Protocol `openai_chat`. Unisound. |
| `unorouter` | working | Protocol `openai_chat`. UnoRouter. |
| `upstage` | working | Protocol `openai_chat`. Upstage. |
| `v0-vercel` | working | Protocol `openai_chat`. v0 (Vercel). |
| `v0-vercel-web` | off | Paste your session cookie from v0.dev (DevTools → Application → Cookies) |
| `vectoree` | working | Protocol `openai_chat`. Vectoree. |
| `venice` | working | Protocol `openai_chat`. Venice.ai. |
| `venice-web` | off | Paste your session cookie from venice.ai (DevTools → Application → Cookies) |
| `veoaifree-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `vercel-ai-gateway` | working | Protocol `openai_chat`. Vercel AI Gateway. |
| `vertex-ai` | working | Protocol `gemini_generate`. Vertex AI. |
| `vertex-partner` | working | Protocol `gemini_generate`. Vertex AI Partners. |
| `vllm` | working | Protocol `openai_chat`. vLLM. |
| `void-ai` | working | Protocol `openai_chat`. Void AI. |
| `volcengine-ark` | working | Protocol `openai_chat`. Volcengine. |
| `volcengine-agent-plan` | working | Protocol `openai_chat`. Volcengine Ark Agent Plan. |
| `volcengine-coding-plan` | working | Protocol `openai_chat`. Volcengine Ark Coding Plan. |
| `voyage` | working | Protocol `embedding`. Voyage AI. |
| `wafer` | working | Protocol `anthropic_messages`. Wafer AI. |
| `wallaby` | working | Protocol `openai_chat`. Wallaby. |
| `wandb` | working | Protocol `openai_chat`. Weights & Biases Inference. |
| `watsonx` | working | Protocol `openai_chat`. IBM watsonx.ai Gateway. |
| `workbuddy` | working | Protocol `openai_chat`. WorkBuddy. |
| `writer` | working | Protocol `openai_chat`. Writer. |
| `x-search` | working | Protocol `search`. X Search (Grok). |
| `x5lab` | working | Protocol `openai_chat`. X5Lab. |
| `xai` | working | Protocol `openai_chat`. xAI (Grok). |
| `xai-oauth` | working | Protocol `openai_chat`. xAI OAuth (Grok). |
| `xiaomi` | working | Protocol `openai_chat`. Xiaomi MiMo. |
| `xiaomi-mimo-token-plan` | working | Protocol `openai_chat`. Xiaomi MiMo Token Plan. |
| `xinference` | working | Protocol `openai_chat`. XInference. |
| `xkiro` | working | Protocol `openai_chat`. xKiro. |
| `xquik-search` | working | Protocol `search`. Xquik X Search. |
| `y-api` | working | Protocol `openai_chat`. Y-API. |
| `yi` | working | Protocol `openai_chat`. Yi (01.AI). |
| `yolo-auto` | working | Protocol `openai_chat`. Yolo-Auto. |
| `youcom-search` | working | Protocol `search`. You.com Search. |
| `yuanbao-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `zai` | working | Protocol `openai_chat`. Z.AI. |
| `zai-web` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `zcode` | off | The local ZCode app-server uses the existing builtin:zai-coding-plan login.; ZCode runs locally through its native app-server. |
| `zed` | off | Zed stores LLM provider credentials (OpenAI, Anthropic, Google, Mistral, xAI) in the OS keychain. Use the Import button below to discover and import them automatically. |
| `zed-hosted` | off | Unofficial web-login provider. WowRouter does not speak this site's private browser protocol, so chat is turned off instead of calling /chat/completions. Driving a signed-in website from a third-party router may violate that site's terms. |
| `zenmux` | working | Protocol `openai_chat`. ZenMux. |
| `zenmux-free` | working | Protocol `anthropic_messages`. ZenMux Free (Web). |
| `zerolimitai` | working | Protocol `openai_chat`. ZeroLimitAI. |
| `zro` | working | Protocol `openai_chat`. Zro by MoonMath. |
| `zylo-api` | working | Protocol `openai_chat`. Zylo API. |
