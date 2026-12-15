# OmniRoute dashboard parity

This table lists every page under OmniRoute `src/app/(dashboard)/dashboard/**/page.tsx` on the cheaper-inference/OmniRoute tree, plus the sidebar groups in `src/shared/constants/sidebarVisibility/sections.ts`. WowRouter reimplements the behavior. It does not copy OmniRoute's files.

Count: **124** dashboard page routes, plus `/dashboard/providers/chatgpt/connect` mapped in this PR. All of them have a working WowRouter page or a section of one. The 13 formerly skipped safety-sensitive pages (MITM, relay, plugins, radar, leaderboard, embedded services) now exist behind off-by-default Settings toggles with warnings; see "Safety-gated features" below. The panel password is still off until Settings turns it on.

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
| `/dashboard/providers/chatgpt/connect` | `/providers/chatgpt` | ChatGPT connect flow on the provider page (session cookie, optional browser transport) |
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
| `/dashboard/context/headroom` | `/compression` mode `headroom` | Headroom sidecar POST /v1/compress (default port 8788, WOWROUTER_HEADROOM_URL); local tabular compaction fallback when none answers |
| `/dashboard/context/session-dedup` | `/compression` mode `dedup` | Drops repeated lines |
| `/dashboard/context/ccr` | `/compression` mode `terse` | Short local rewrite. No code-compression model is bundled |
| `/dashboard/context/lite` | `/compression` mode `light` | Squeezes whitespace |
| `/dashboard/context/aggressive` | `/compression` mode `terse` | Caveman plus a length cap |
| `/dashboard/context/ultra` | `/compression` mode `ultra` | Shorter cap |
| `/dashboard/context/llmlingua` | `/compression` mode `llmlingua` | Sidecar (WOWROUTER_LLMLINGUA_URL) or on-demand weight download with progress; labelled heuristic fallback until configured. Weights never bundled |
| `/dashboard/context/omniglyph` | `/compression` mode `omniglyph` | Sidecar only (WOWROUTER_OMNIGLYPH_URL); without one it reports a setup error instead of faking compression |
| `/dashboard/compression` | `/compression` | Preview any bundled mode |
| `/dashboard/compression/studio` | `/compression` | The preview is the studio |
| `/dashboard/compression/exclusions` | `/compression` | Tool calls and non-text parts are left unchanged |
| `/dashboard/compression/live` | `/activity` | A compressed call is still a normal activity row |
| `/dashboard/cli-code` | `/clients` | Copy-paste and confirmed config writes |
| `/dashboard/cli-code/[id]` | `/clients` | One client card |
| `/dashboard/cli-agents` | `/agents` | Notes, plus local CLI executors (Auggie, Codex app-server, Devin CLI, ZCode). Those executors stay off until Settings enables local CLI executors and allow-lists the binary. They are not the shell gate. |
| `/dashboard/cli-agents/[id]` | `/agents` | Same |
| `/dashboard/acp-agents` | `/agents` kind `acp` | Devin CLI agentic mode speaks ACP over stdio to the local `devin` binary. It uses the local CLI executor gate (off by default), not an open ACP socket. |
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
| `/dashboard/providers/services` | `/providers/services` | Embedded services through the allow-list service proxy (off by default in Settings); never an open proxy |
| `/dashboard/tools/traffic-inspector` | `/activity/:id` | Stored request JSON. No packet capture |
| `/dashboard/system/mitm-proxy` | `/settings` safety section | MITM proxy with local CA, off by default, localhost-bound, captures in Activity |
| `/dashboard/system/1proxy` | `/settings` safety section | Allow-list relay only, off by default |
| `/dashboard/plugins` | `/settings` safety section | Plugins from a user-chosen local folder only, manifest + permissions shown, per-plugin enable, off by default |
| `/dashboard/plugins/[name]/config` | `/settings` safety section | Same |
| `/dashboard/radar` | `/settings` safety section | Local radar from stored usage; sharing is a separate opt-in to a user-configured URL |
| `/dashboard/radar/combos` | `/settings` safety section | Same |
| `/dashboard/radar/intel` | `/settings` safety section | Same |
| `/dashboard/radar/offers` | `/settings` safety section | Same |
| `/dashboard/radar/setup` | `/settings` safety section | Same |
| `/dashboard/leaderboard` | `/settings` safety section | Local leaderboard; nothing uploads unless sharing is opted in |
| `/dashboard/gamification/admin` | `/settings` safety section | Local levels/badges from usage |
| `/dashboard/relay` | `/settings` safety section | Allow-list relay only, off by default |

Sidebar groups in OmniRoute (Home, OmniProxy, Compression, Tools, Integrations, Proxy, Analytics, Logs, System, Costs, Audit, Devtools, Agentic, Gamification, Media, Batch, Configuration, Help) are the sections Router, Work, Access, Observe, and System in the WowRouter sidebar.

## Public sign-in clients

Codex, xAI, Kimi Code, Claude Code, Antigravity, and GitHub Copilot sign in with the same public PKCE or device client identifiers OmniRoute ships. Those identifiers are installed-app client ids, not per-user secrets. Leave the client id field empty. `CODEX_OAUTH_CLIENT_ID`, `XAI_OAUTH_CLIENT_ID`, `KIMI_CODING_OAUTH_CLIENT_ID`, `CLAUDE_OAUTH_CLIENT_ID`, `ANTIGRAVITY_OAUTH_CLIENT_ID`, `ANTIGRAVITY_OAUTH_CLIENT_SECRET`, `GITHUB_OAUTH_CLIENT_ID`, and `GHE_COPILOT_OAUTH_CLIENT_ID` replace the default when set. Kilo Code's device sign-in needs no OAuth client id at all (OmniRoute ships none either); `KILOCODE_OAUTH_CLIENT_ID` is not required, and pasting a Kilo API key from app.kilo.ai also works.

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
- Web-login executors send each site's own request with a Chrome TLS fingerprint and guided cookie/token paste. ChatGPT web and a few others can use the optional browser transport (off by default, `WOWROUTER_BROWSER_TRANSPORT=1`, see `Dockerfile.browser`); the base binary and default Docker image ship no browser. **Using a signed-in website from a third-party router can violate that site's terms.**
- Cursor and Cursor API call `api2.cursor.sh` AgentService/Run with the Connect protobuf body OmniRoute encodes.
- Kiro and Amazon Q call `generateAssistantResponse` and read the EventStream reply. Antigravity and agy call Cloud Code Assist `streamGenerateContent`.
- xAI, Kimi Code, Codex, Claude Code, Antigravity, Grok CLI, Openference, RenderHour, and Muse Code sign in with the public client id. Leave the client id empty. Kilo Code device sign-in needs no client id; token paste from app.kilo.ai also works.
- Moved bases, checked live: Arcee is `https://api.arcee.ai/api/v1` (`conductor.arcee.ai` does not resolve). FreeTheAi is `https://api.freetheai.org/v1` (`.xyz` returns 530). Gitlawb is `https://api.twigpine.com/v1` (the old path returns 404). SiliconFlow's default is the global host `https://api.siliconflow.com/v1`, and SiliconFlow China keeps `https://api.siliconflow.cn/v1`. Both SiliconFlow hosts answer an unauthenticated models call with the same invalid-token error.

The catalog also includes the OpenAI-compatible providers that were in OmniRoute and missing here. `auto` is not a provider. It remains the local router profile.

## Multi-model strategies, compression, MCP, and CLI

- **Fusion** runs every combo model in parallel and a configurable synthesizer merges the answers. **Pipeline** chains steps with per-step prompt templates (`{{input}}`, `{{previous}}`). A step may be another combo (`fallback/name`, a combo-ref). Intermediate steps retry HTTP 429/502/503/504 up to `maxRetries` (default 0, same as OmniRoute) with `retryDelayMs` (default 1000 when retries are on). **Jev** asks TypeSafe System One (the `typesafe` provider key) which preference-list models may run: probability floor 0.15, confidence floor 0.65, at most 4 admitted targets, winner first and the rest in the user's order, then sequential attempts. Low confidence or no Jev key falls open to the full preference list. **Judge** is the separate parallel mode: every candidate runs, a judge scores them, and the best answer is returned. Streaming clients see the final step stream. Circuit breaker, model lockout, quota, per-key budget, and cost tracking apply to every sub-call, and each sub-call is logged in Activity under the parent. Configure them in Routing, the CLI `strategies` command, or MCP combo tools.
- **Compression**: `llmlingua` (sidecar via `WOWROUTER_LLMLINGUA_URL`, or on-demand weight download with panel progress; labelled heuristic fallback until a sidecar runs the weights), `omniglyph` (sidecar via `WOWROUTER_OMNIGLYPH_URL`; setup error without one, never a text-only fake), and `headroom` (sidecar `POST /v1/compress`, default port 8788, `WOWROUTER_HEADROOM_URL`; local tabular compaction fallback). Weights are never bundled in the npm package or default Docker image.
- **MCP** covers provider CRUD, key management, combo/strategy management, activity search/export, webhooks, cache, quota, settings, compression, and health. Mutating tools require a panel password, a signed-in session, and a localhost Host (DNS-rebinding names and foreign Origins are rejected).
- **CLI** (`wowrouter` and the legacy `airoute` alias) covers providers, keys, combos, strategies, activity, webhooks, cache, quota, settings, and compression, with `--json` on every command.

## Guardrails

- **PII masking, credential masking, prompt-injection detection** run on chat requests (`/v1/chat/completions`, `/v1/messages`, `/v1/responses`) and responses, including SSE bodies. Injection detection defaults to warn-only (`X-WowRouter-Guardrails` header, rule names and severities only); masking is opt-in; blocking requires `injectionMode: "block"` and answers 400 `SECURITY_001`. Configure globally, per router key, or per combo in Settings or `/api/guardrails/*`; env defaults `PII_REDACTION_ENABLED`, `PII_RESPONSE_SANITIZATION`, `CREDENTIAL_REDACTION_ENABLED`, `INJECTION_GUARD_MODE`, `INPUT_SANITIZER_BLOCK_THRESHOLD`. Response masking buffers streamed replies until the upstream finishes. The reversible PII token vault and media/agent guardrail bridges are not ported.

## Safety-gated features

These exist but are **off by default**. Turning any of them on requires a panel password first. State-changing `/api` and `/mcp` requests are accepted only from a literal loopback Host (`localhost`, `127.0.0.1`, `::1`); a DNS-rebinding name, a decimal IP, or a foreign Origin/Referer is rejected. The public `/v1` gateway is unchanged and still uses the router key.

1. **MITM/TLS interception + traffic capture** (`/api/safety/mitm/*`): local CA with per-OS install/uninstall instructions; captured traffic lands in Activity. No TPROXY/hosts-spoof mode and no WebSocket upgrade through the MITM proxy.
2. **Embedded service reverse proxy + 1Proxy relay** (`/providers/services`, `/api/safety/relay?url=`): allow-listed hosts only, never an open proxy; buffered responses.
3. **Plugins**: only a user-chosen local folder, manifest and permissions shown, explicit enable per plugin, external process with timeout and output caps.
4. **Shell launch** for CLI/ACP/conductor agents: only allow-listed absolute binary paths, no shell interpretation. Preview returns a server-issued one-time token bound to that exact command. A client-supplied `confirmed` flag does not run anything.
5. **Local CLI executors** (Auggie, Codex app-server, Devin CLI including ACP, ZCode): off by default (`localCliEnabled`). A chat request may spawn the binary only when the setting is on and the absolute path is on `localCliAllowBinaries`, or on the shell allow-list while shell launch is on. This is separate from the shell-run API.
6. **Radar/leaderboard/gamification**: computed locally from stored usage; sharing is a separate opt-in to a user-configured URL, with no default destination.

## Honest limits

- The 44 previously-off providers are fixture-tested against OmniRoute's request shapes (request building and stream parsing). **No live-account verification has been done**; each needs a Test connection with a real account before it can be called proven. Some sites may answer a datacenter IP or a non-browser TLS fingerprint with a captcha/challenge; the executors surface that as a clear error instead of fake success.
- ChatGPT web / chatgpt-web-codex need the optional browser transport for the DOM flow, answer with the account-default model, and the Codex tool tunnel is not implemented (chat text only). Gemini web answers with the account-default model. Muse Spark fresh token minting is browser-only; paste the `ecto1:` token. Z.ai needs a fresh captcha parameter or the browser transport. MaxAI signing is device-bound and may 403 from a datacenter IP. Twinmind refresh needs `firebaseApiKey` in the credential or `TWINMIND_FIREBASE_API_KEY`.
- Web/local executors stream incrementally when the upstream streams (SSE/NDJSON line deltas, Connect/EventStream frames, WebSocket/ACP/app-server deltas); providers whose upstream is whole-JSON, polling, browser-DOM, or plain text with in-band error markers (poe-web, promptql, blackbox-web, chatplayground, t3-web, command-code primary, chatgpt-web, muse-spark-web, tinycms-web, auggie, zcode) deliver one final chunk. Tool calling is emulated OmniRoute-style for text-only executors: the tool catalog is injected into the prompt, `<tool_call>{json}</tool_call>` blocks are parsed back into `tool_calls` (unknown names dropped), prior tool calls/results are rendered into the transcript, and `WOWROUTER_PROMPT_EMULATE_TOOLS=0` disables it. Reasoning/citations are still dropped where the site returns them separately.
- LLMLingua/OmniGlyph real execution needs the owner to run sidecars; downloaded LLMLingua weights alone do not execute without an ONNX runtime sidecar.

### Audit residual risks (accepted, not fixed in this pass)

A security/reliability audit of this unreleased tree fixed the findings it could fix safely and left the following residual risks, recorded here so they are not mistaken for guarantees:

- **OIDC allow-list.** OIDC sign-in is restricted to an allow-list of emails (`*@domain` allowed) and/or subjects (`sub`), saved in Settings or set with `WOWROUTER_OIDC_ALLOWED_EMAILS` / `WOWROUTER_OIDC_ALLOWED_SUBJECTS` (unioned); the callback rejects anyone else before creating a session, and an explicitly unverified email never matches. Enabling OIDC now requires a non-empty allow-list. Setups enabled before the allow-list existed keep working with an empty list — any account the issuer authenticates can still sign in — and the panel shows a warning until a list is saved. There is no group claim support.
- **A passkey sign-in bypasses TOTP.** WebAuthn login does not additionally require a TOTP code; user verification (PIN/biometric) is now `required` and the UV flag is checked on registration and login, so presence-only authenticators are refused. A stolen authenticator plus its PIN/biometric is therefore a full panel login; TOTP only hardens the password path.
- **Legacy unowned files and batches are shared.** Files/batches created before per-key ownership was recorded have no owning router key and remain visible/usable across router keys. New uploads/jobs are owned by their key; treat pre-existing unowned rows as shared data, and delete/re-upload anything that must be key-private.
- **The model list is not allow-list filtered.** `GET /v1/models` (and related listing/query surfaces) can show models outside a router key's model/provider allow-list. The allow-list is enforced when a call is made, not by hiding model names from listing; do not treat the catalog as secret from key holders.
- **The operator is trusted for provider/key updates.** Anyone with panel/admin access can change provider base URLs, credentials, and router keys (including pointing a provider at another host). There is no second approver, signed config, or per-change confirmation for these updates beyond the session and loopback/remote-bind gates; a compromised admin session is a full router compromise.
- **Docker has a remote-bind exemption.** The container image may bind a non-loopback address inside the container without the `--allow-remote` / `WOWROUTER_ALLOW_REMOTE=1` opt-in that a bare binary requires, because port publishing is the operator's explicit act. Publishing the port therefore exposes the panel/API exactly as configured — set the panel password and a router key before publishing, and do not publish to an untrusted network without TLS/a proxy in front.
- **Enabling a safety-gated feature needs an admin session with a panel password set, but no password re-entry or one-time token — except shell exec.** Turning on MITM, relay, plugins, local CLI executors, and similar toggles does not re-prompt for the password and does not issue a one-time confirmation token; only shell launch keeps its server-issued one-time token bound to the exact command. An unattended signed-in admin session can enable these features.
- **Webhook URLs may be `https` to private IPs.** Webhook delivery allows HTTPS destinations on private/loopback addresses (plain `http` and cloud metadata endpoints stay refused), so an admin-configured webhook can reach internal HTTPS services. Only admins can configure webhooks; do not grant panel access to anyone you would not trust to call internal services.
- **Global guard RPM limits apply to chat only.** The global guardrail/rate-limit requests-per-minute ceiling covers the chat surfaces (`/v1/chat/completions`, `/v1/messages`, `/v1/responses`); other routes (media, audio, embeddings, files, batches, search, etc.) are bounded by their own per-key limits/budgets, not by the global guard RPM.
- **The semantic cache is lexical, not semantic in the embedding sense.** It matches by TF-IDF/cosine over tokens, so paraphrases with different wording miss and lexically similar but meaningfully different prompts can hit. It stays off by default with non-streaming/low-temperature/no-tools eligibility gates; do not rely on it where a wrong-but-similar cached answer is unacceptable.
- **Live-account behaviour is unverified.** As noted above, the new/changed providers, web executors, tunnel services, and authenticator flows are fixture-tested only; no live provider account, tunnel service, or real authenticator has been exercised for this unreleased tree. Run Test connection with a real account (and a real passkey/TOTP enrolment) before relying on any of them.

## Panel i18n, observability, and packaging

Implemented in this PR, with these caveats:

- **Panel i18n**: the translation framework plus Bangla and the main languages from OmniRoute's bundles. Not every panel string is translated yet; untranslated strings fall back to English.
- **Observability**: Prometheus `/metrics`, `/livez`, and `/readyz`, plus systemd `sd_notify` (active only when systemd sets `NOTIFY_SOCKET`, as usual). `GET /health` is unchanged. Scrape `/metrics` for the exact series names rather than assuming a fixed set.
- **Packaging**: a PWA manifest for the panel (install prompt; no offline mode is claimed), `flake.nix` (builds the Go server and a Go + Node dev shell; the panel is still built with npm — see `docs/docker.md`), and `fly.toml` (Fly.io deploy of the Docker image; set the panel password immediately after the first deploy, before adding keys).
- **ChatGPT connect route**: `/dashboard/providers/chatgpt/connect` maps to the ChatGPT provider connect flow in the panel (see the route table above).

## OmniRoute gaps v2 status

Status of the post-1.9.0 gap list (the `feat/omniroute-gaps-v2` work, unreleased). "Implemented" means the code path exists and is covered by unit/fixture tests in this repo; it does **not** mean live-verified against a real provider account, tunnel service, or authenticator — no such live verification has been done for these slices. Risky features stay off by default and keep the 1.9.0 safety model (loopback Host/Origin checks, panel password required before enabling, server-issued one-time tokens).

### High

- **Guardrails** — implemented. PII masking, credential masking, and prompt-injection detection (warn by default, optional block) on chat requests and responses, configurable globally, per router key, and per combo from Settings or `/api/guardrails/*`; env defaults are listed in the README. Limits: response masking buffers streamed replies; the reversible PII token vault and media/agent guardrail bridges are not ported (see "Guardrails" above).
- **Missing API routes** — implemented, fixture-tested against fake upstreams. `/v1/completions`, `/v1/moderations`, `/v1/search`, `/v1/images/edits`, `/v1/images/upscale`, `/v1/audio/translations`, `/v1/ocr`, `/v1/music*`, `/v1/ws` (WebSocket), Ollama-style `/api/chat` + `/api/generate` + `/api/tags`, Gemini-native `/v1beta/models/*` (`generateContent`/`streamGenerateContent`), `/v1/models/{id}`, `/v1/responses/*` sub-paths, `/v1/providers/{p}/…` passthrough, and batch list/cancel. A route forwards only to a configured provider that can actually serve it and otherwise returns a clear error; nothing fabricates scores or results. Media routes refuse providers whose private session-cookie or generation-only protocol cannot serve the request. No live provider verification yet.
- **Per-key access control** — implemented. Scopes, model/provider allow-lists, key templates, per-key RPM/TPM limits, and expiry dates alongside the existing budget, in the panel Keys page, `/api/keys` + `/api/key-templates`, CLI `keys`, and MCP `create_key`. Empty scopes/allow-lists stay unrestricted, so existing keys keep working.
- **Web executors** — implemented, fixture-tested. Web-login/local executors stream incrementally (SSE) where the upstream streams instead of buffering the whole body, and tool calling is emulated OmniRoute-style for text-only executors (tool catalog injected into the prompt, `<tool_call>` blocks parsed back; `WOWROUTER_PROMPT_EMULATE_TOOLS=0` disables). Providers whose upstream is whole-JSON, polling, browser-DOM, or plain text still deliver one final chunk (listed under "Honest limits"). No live-account verification yet.
- **Suspect-row executors** — implemented, fixture-tested only; see "Suspect providers" below, which is unchanged. No live-account verification yet.
- **Remote use** — implemented. Optional non-loopback bind (`--allow-remote` / `WOWROUTER_ALLOW_REMOTE=1`) refused unless a panel password (or OIDC) is set and a router API key exists; tunnels via already-installed `cloudflared` / `tailscale` / `ngrok` binaries (never downloaded; `WOWROUTER_*_BIN` overrides the lookup); encrypted config sync export/import (PBKDF2-SHA256 + AES-256-GCM, secrets never included). See [remote.md](remote.md). Limits: no TLS in the binary (use a reverse proxy, tunnel, or Tailscale on untrusted networks); cloudflared/ngrok quick tunnels are public; tunnels do not survive a restart (tailscale serve does); there is no hosted sync service — the encrypted bundle is a file you move yourself. Not live-verified against the real tunnel services.

### Medium

- **Custom providers** — implemented. OpenAI- and Anthropic-compatible provider nodes (`/api/provider-nodes` CRUD, Test connection, Discover models) with a panel page; models are called as `slug/model`. Keys are stored encrypted and never returned; `http` base URLs are accepted only for localhost/private/LAN hosts and cloud metadata endpoints are refused. See [custom-providers.md](custom-providers.md).
- **CLI parity** — implemented for the listed commands, all with `--json`: `setup-claude`/`setup-opencode`/`setup-codex` (plan-only without `--yes`), `backup`/`restore`, `sync`, `tunnel`, `doctor`, `update`, `serve`, `repl`, `eval`, `simulate`, `oauth`, `resilience`, `translator`, on top of the earlier management commands. Limits: `simulate` is a client-side routing estimate (no server endpoint); `update --yes` shells out to `npm install -g`. This is parity for the named commands, not a claim that every OmniRoute CLI command exists.
- **MCP parity** — implemented for the listed tools: memory (`memory_*`), `skills_execute`, CCR store (`ccr_*`), pool/session stats, `web_search`, `web_fetch`, `x_search`, `perplexity_research`, `simulate_route`, `explain_route`, `test_combo`, `best_combo_for_task`, `pick_fastest_model`, `tool_search`, `set_budget_guard`, `set_resilience_profile`, `sync_pricing` (`WOWROUTER_PRICING_URL` overrides the default LiteLLM prices file), and `radar_catalog`. Mutating tools keep the panel-password + signed-in session + localhost Host gate. `web_search`/`x_search`/`perplexity_research` need a configured provider that can serve them; they are fixture-tested, not live-verified.
- **Routing** — implemented. Auto sub-strategies `rules`, `eco`, `sla-aware`, `nadir`, and `decision`; admission lanes, session affinity, account pools, and session pools; STRICT_ZERO_COST (setting or `WOWROUTER_STRICT_ZERO_COST=1`); model-capability overrides. Everything is off by default except admission caps being ready.
- **Compression** — implemented. Stacked pipelines with per-combo plans (`/api/compression/plans`), fidelity/risk gates that keep the original body when a plan is too destructive, cache-aware plans, a CCR store (`/api/compression/ccr`), an eval harness (`/api/compression/eval`), and an adaptive context budget. Steps fail open: a failing sidecar step leaves the text untouched and records a warning. Sidecar-backed modes still need their sidecars (see "Honest limits").
- **Caching** — implemented. Semantic cache (lexical TF-IDF/cosine matching, off by default, non-streaming/low-temperature/no-tools eligibility gates), prompt/`cache_control` prefix-cache annotation, and `Idempotency-Key` replay on chat POSTs (on by default, 24h TTL). The semantic cache is lexical, not embedding-based.
- **Security** — implemented, off by default. TOTP 2FA, WebAuthn passkeys, and RBAC panel users (`/api/security/*`); enabling any of it requires the panel password plus an admin session, and challenges are server-issued one-time tokens. Limits: passkeys are ES256 (P-256) with attestation `none` only — no RS256/EdDSA, no attestation-statement verification, no MDS; WebAuthn needs a secure context (`http://localhost` counts, other plain-http hosts do not); no real authenticator has been exercised — tests use generated P-256 fixtures.
- **Backups** — implemented. Database backup/snapshot list, create, download, upload, delete, and restore from the panel, `/api/backups/*`, and CLI `backup`. Restore is staged and applies on the next server start, never under the running database; restore/upload require the panel password to be on.

### Low

- **Panel i18n** — implemented: framework plus Bangla and the main OmniRoute bundle languages (ar, bn, de, es, fr, hi, id, ja, ko, pt, ru, tr, zh). Not every panel string is translated yet; untranslated strings fall back to English.
- **Observability** — implemented. Prometheus `/metrics`, `/livez`, `/readyz`, and systemd `sd_notify` (no-op without `NOTIFY_SOCKET`). `GET /health` is unchanged.
- **Packaging** — implemented. PWA manifest for the panel (`manifest.webmanifest` with 192/512 PNG icons plus the SVG favicon, and a service worker that caches only the app shell — API/router responses are never cached), `flake.nix`, and `fly.toml`. No offline mode is claimed beyond the cached shell.
- **Panel** — `/dashboard/providers/chatgpt/connect` maps to the ChatGPT provider connect flow; new features have panel pages/sections (custom providers, guardrails, key access control, remote use, backups, security).
- **Docs** — `docs/docker.md` no longer claims there is no browser image and shows the current tag; this file carries the v2 status; the 11 suspect providers keep their honest statuses below.
- **Tests** — tests added for `agy` and the `web_c2`/`web_c3`/`web_c4` executors, plus a live-test harness (`WOWROUTER_LIVE_<SLUG>_SECRET` / `WOWROUTER_LIVE_MODEL`) that skips cleanly when credential env vars are absent, including in CI. The harness existing is not live verification; it has to be run with real credentials to prove anything.

## Suspect providers

These 11 rows were plain `openai_chat` catalog entries where OmniRoute uses a bespoke executor (or, for `dario`, had no slug at all). The bespoke executors have now been ported, so each row below is flipped to `working` with its executor in place (`gitlab-duo` now uses the same executor as `gitlab`). They are fixture-tested only: **no live-account verification yet** — run Test connection with a real account before relying on one.

## Every OmniRoute provider

This table is the OmniRoute audit (490 rows, one duplicated baidu-qianfan row) plus the providers found missing from the catalog (baidu, qianfan, apito, teamorouter, lightning-ai, uncensored-chat), and `dario`, added in this PR. `working` means a chat or media call uses a real protocol for that provider. The suspect-provider rows (see "Suspect providers" above) are fixture-tested with **no live-account verification yet**. The 44 previously-off providers now have executors; they are fixture-tested against OmniRoute's request shapes but have **no live-account verification yet** — run Test connection with a real account before relying on one. Web-login providers drive a signed-in website session, which may violate those sites' terms; the owner accepted that risk.

| Provider | Status | Detail |
| --- | --- | --- |
| `360ai` | working | Protocol `openai_chat`. 360 AI. |
| `88api` | working | Protocol `openai_chat`. 88API. |
| `9router` | working | Protocol `openai_chat`. 9router. |
| `adapta-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `adobe-firefly` | working | Protocol `native_media`. Image generation via POST /v1/images/generations with the firefly.adobe.com Bearer token. Fixture-tested; no live-account verification yet. |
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
| `auggie` | working | Protocol `executor`. Local Augment CLI (`auggie login`; AUGGIE_BIN overrides the path). Fixture-tested; no live-account verification yet. |
| `auriko` | working | Protocol `openai_chat`. Auriko. |
| `auto` | not a provider | OmniRoute's Auto row is the local zero-config model id. WowRouter keeps `auto` as a routing profile, not a catalog provider. |
| `aws-polly` | working | Protocol `audio_speech`. AWS Polly. |
| `azure-cognitive-services` | working | Protocol `openai_chat`. Azure AI Foundry. |
| `azure-openai` | working | Protocol `openai_chat`. Azure OpenAI. |
| `bai` | working | Protocol `openai_chat`. b.ai. |
| `baichuan` | working | Protocol `openai_chat`. Baichuan. |
| `baidu-qianfan` | working | Protocol `openai_chat`. Baidu (ERNIE). |
| `baidu` | working | Protocol `openai_chat`. Baidu ERNIE at https://qianfan.baidubce.com/v2/chat/completions. Split out of the duplicated baidu-qianfan audit row; the old slug stays for compatibility. |
| `qianfan` | working | Protocol `openai_chat`. Baidu Qianfan at https://qianfan.baidubce.com/v2/chat/completions, model list at /v2/models. Split out of the duplicated baidu-qianfan audit row. |
| `apito` | working | Protocol `anthropic_messages`. Anthropic-format https://gw.apito.ai/v1/messages, x-api-key, model ids pass through. Was missing from the catalog. |
| `teamorouter` | working | Protocol `openai_chat`. https://api.teamorouter.com/v1, model ids pass through. Was missing from the catalog. |
| `lightning-ai` | working | Protocol `openai_chat`. https://lightning.ai/api/v1, model deepseek-v4.1-flash. Was missing from the catalog. |
| `uncensored-chat` | working | Protocol `openai_chat`. https://uncensored.chat/api/v1, model ids pass through. Was missing from the catalog. |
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
| `blackbox-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `chatgpt-web` | working | Protocol `executor`. Session cookie plus the optional browser transport (off by default; see Dockerfile.browser). Fixture-tested; no live-account verification yet. |
| `chatgpt-web-codex` | working | Protocol `executor`. Session cookie plus the optional browser transport; chat text only, account-default model. Fixture-tested; no live-account verification yet. |
| `chatplayground` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `cloudflare-playground` | working | Protocol `executor`. Anonymous WebSocket, with in-page socket fallback when the browser transport is on. Fixture-tested; no live-account verification yet. |
| `cloudgpu` | working | Protocol `openai_chat`. CloudGPU. |
| `clova-studio` | working | Protocol `clova_chat`. Naver CLOVA Studio. |
| `codebuddy-cn` | working | Protocol `openai_chat`. CodeBuddy CN. |
| `codebuddy-intl` | working | Protocol `openai_chat`. CodeBuddy Intl. |
| `codestral` | working | Protocol `openai_chat`. Codestral. |
| `codex` | working | Protocol `openai_chat`. OpenAI Codex. |
| `codex-app-server` | working | Protocol `executor`. Local Codex app-server (`codex login`; CODEX_BIN overrides). Fixture-tested; no live-account verification yet. |
| `codex-cloud` | working | Protocol `openai_chat`. Codex Cloud. |
| `codex-search` | working | Protocol `search`. Codex Web Search (ChatGPT). |
| `cohere` | working | Protocol `cohere_chat`. Cohere. |
| `cometapi` | working | Protocol `openai_chat`. CometAPI. |
| `comfyui` | working | Protocol `comfy_prompt`. ComfyUI. |
| `command-code` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `compactif` | working | Protocol `openai_chat`. CompactifAI. |
| `conol-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `context7` | working | Protocol `search`. Context7 (library docs). |
| `copilot-m365-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `devin-cli` | working | Protocol `executor`. Local Devin CLI (`devin auth login`; CLI_DEVIN_BIN overrides). Fixture-tested; no live-account verification yet. |
| `devin-cli-agentic` | working | Protocol `executor`. Local Devin CLI in an isolated DEVIN_AGENTIC_HOME. Fixture-tested; no live-account verification yet. |
| `dario` | working | Protocol `executor`. Local @askalf/dario proxy (Claude Pro/Max subscription), default http://127.0.0.1:3456, DARIO_HOST/DARIO_PORT or pasted base URL; clear error when not running. Fixture-tested; no live verification yet. |
| `devin-desktop` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `dgrid` | working | Protocol `openai_chat`. DGrid. |
| `dify` | working | Protocol `openai_chat`. Dify. |
| `digitalocean` | working | Protocol `openai_chat`. DigitalOcean. |
| `dit` | working | Protocol `openai_chat`. DIT.ai. |
| `dmxapi` | working | Protocol `openai_chat`. DMXAPI. |
| `docker-model-runner` | working | Protocol `openai_chat`. Docker Model Runner. |
| `dothoosh` | working | Protocol `openai_chat`. DotHoosh. |
| `doubao` | working | Protocol `openai_chat`. Doubao. |
| `doubao-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `freebuff` | working | Protocol `executor`. Codebuff free-tier session + agent-run handshake, Buffy system prompt, model→agent mapping. Fixture-tested; no live-account verification yet. |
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
| `gemini-web` | working | Protocol `executor`. Google cookie, batchexecute StreamGenerate; the account-default model answers. Fixture-tested; no live-account verification yet. |
| `getgoapi` | working | Protocol `openai_chat`. GoAPI. |
| `ghe-copilot` | working | Protocol `oauth_device`. GitHub Enterprise Copilot. |
| `gigachat` | working | Protocol `openai_chat`. GigaChat (Sber). |
| `gisoo` | working | Protocol `openai_chat`. Gisoo. |
| `github-copilot` | working | Protocol `openai_chat`. GitHub Copilot. |
| `gitlab` | working | Protocol `executor`. GitLab Duo: OAuth direct-access gateway with public code_suggestions fallback; PATs go straight to the public endpoint. Self-hosted via credential baseUrl / GITLAB_INSTANCE_URL. Fixture-tested; no live-account verification yet. |
| `gitlab-duo` | working | Protocol `executor`. Same GitLab Duo executor as `gitlab`. Fixture-tested; no live-account verification yet. |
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
| `grok-cli` | working | Protocol `executor`. Grok Build Responses API at cli-chat-proxy.grok.com with CLI session headers; OAuth token or pasted ~/.grok/auth.json. Fixture-tested; no live-account verification yet. |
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
| `huggingchat` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `huggingface` | working | Protocol `openai_chat`. HuggingFace. |
| `hyperagent` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `inner-ai` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `kie` | working | Protocol `executor`. KIE.AI OpenAI-compatible chat endpoint pinned (OmniRoute also uses its default executor for kie chat; its jobs API is media-only). Fixture-tested; no live-account verification yet. |
| `kilo-gateway` | working | Protocol `openai_chat`. Kilo Gateway. |
| `kilocode` | working | Protocol `openai_chat`. Kilo Code. |
| `kimi` | working | Protocol `openai_chat`. Kimi (Legacy Moonshot API). |
| `kimi-coding` | working | Protocol `anthropic_messages`. Kimi Code CLI. |
| `kimi-coding-apikey` | working | Protocol `openai_chat`. Kimi Code API Key. |
| `kimi-search` | working | Protocol `search`. Kimi Search. |
| `kimi-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `lmarena` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `logfare` | working | Protocol `openai_chat`. Logfare. |
| `longcat` | working | Protocol `openai_chat`. LongCat AI. |
| `lucidity` | working | Protocol `openai_chat`. Lucidity Composite. |
| `lyceum` | working | Protocol `openai_chat`. Lyceum. |
| `magnific` | working | Protocol `openai_chat`. Magnific. |
| `maritalk` | working | Protocol `openai_chat`. Maritalk. |
| `martllm` | working | Protocol `openai_chat`. MartLLM. |
| `maxai` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `megabrain` | working | Protocol `openai_chat`. MegaBrain. |
| `meganova-ai` | working | Protocol `openai_chat`. MegaNova AI. |
| `meldport` | working | Protocol `openai_chat`. Meldport. |
| `meta-llama` | working | Protocol `openai_chat`. Meta Llama API. |
| `miapi` | working | Protocol `openai_chat`. MIAPI. |
| `minimax` | working | Protocol `openai_chat`. Minimax Coding. |
| `minimax-cn` | working | Protocol `openai_chat`. Minimax (China). |
| `minimax-code` | working | Protocol `executor`. Local MiniMax Code profile (~/.minimax) read + refreshed, Anthropic-shape gateway call; pasted token overrides. The old `minimax-code://gateway` base is never called. Fixture-tested; no live-account verification yet. |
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
| `muse-spark-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `nlpcloud` | working | Protocol `executor`. NLP Cloud chatbot endpoint with `Authorization: Token` auth (not Bearer). Fixture-tested; no live-account verification yet. |
| `nomic` | working | Protocol `embedding`. Nomic. |
| `notion-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `notrack-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `oneminai` | working | Protocol `executor`. 1min.AI chat-with-ai with API-KEY header. Fixture-tested; no live-account verification yet. |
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
| `perplexity-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `piapi` | working | Protocol `openai_chat`. PiAPI. |
| `pioneer` | working | Protocol `openai_chat`. Pioneer AI. |
| `plamo` | working | Protocol `openai_chat`. PLaMo. |
| `playht` | working | Protocol `audio_speech`. PlayHT. |
| `plugsky` | working | Protocol `openai_chat`. Plugsky. |
| `poe` | working | Protocol `openai_chat`. Poe. |
| `poe-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `poixe-ai` | working | Protocol `openai_chat`. Poixe AI. |
| `pollinations` | working | Protocol `openai_chat`. Pollinations AI. |
| `poolside` | working | Protocol `openai_chat`. Poolside. |
| `predibase` | working | Protocol `openai_chat`. Predibase. |
| `prisminference` | working | Protocol `openai_chat`. Prism Inference. |
| `promptql` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `publicai` | working | Protocol `openai_chat`. PublicAI. |
| `baidu-qianfan` | working | Protocol `openai_chat`. Baidu Qianfan. |
| `qiniu` | working | Protocol `openai_chat`. Qiniu. |
| `qoder` | working | Protocol `executor`. PAT (pt-*) via local qodercli binary (WASM-signed Cosy auth; no caller tools/images); DashScope API key via OpenAI-compatible HTTP with {statusCodeValue} envelope unwrapping (billing→429, queue→503). Fixture-tested; no live-account verification yet. |
| `qwen-cloud` | working | Protocol `openai_chat`. Qwen Cloud. |
| `qwen-cloud-token-plan` | working | Protocol `openai_chat`. Qwen Cloud Token Plan. |
| `qwenwork` | working | Protocol `openai_chat`. QwenWork. |
| `qwenwork-enterprise` | working | Protocol `executor`. Enterprise host from the credential or QWENWORK_ENTERPRISE_HOST. Fixture-tested; no live-account verification yet. |
| `recraft` | working | Protocol `native_media`. Recraft. |
| `reflection-ai` | working | Protocol `openai_chat`. Reflection AI. |
| `refuseless` | working | Protocol `openai_chat`. Refuseless. |
| `regolo` | working | Protocol `openai_chat`. Regolo AI. |
| `reka` | working | Protocol `openai_chat`. Reka. |
| `renderhour` | working | Protocol `native_media`. Image and video generation via POST /v1/images/generations and /v1/videos/generations; OAuth or rh_ key. Fixture-tested; no live-account verification yet. |
| `replicate` | working | Protocol `executor`. Replicate predictions API (Prefer: wait + polling, native SSE relay for streams). Fixture-tested; no live-account verification yet. |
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
| `syntx` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `t3-web` | working | Protocol `executor`. t3.chat (Pro/Free). |
| `tabbyapi` | working | Protocol `openai_chat`. TabbyAPI. |
| `tabitoken` | working | Protocol `openai_chat`. TabiToken. |
| `tavily-search` | working | Protocol `search`. Tavily Search. |
| `tencent` | working | Protocol `openai_chat`. Tencent Hunyuan. |
| `tencent-aistudio-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `tensormesh` | working | Protocol `openai_chat`. Tensormesh. |
| `the-grid` | working | Protocol `openai_chat`. The Grid. |
| `thebai` | working | Protocol `openai_chat`. TheB.AI. |
| `therouter` | working | Protocol `openai_chat`. TheRouter. |
| `tinycms-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `tinyfish` | working | Protocol `search`. TinyFish Fetch. |
| `together` | working | Protocol `openai_chat`. Together AI. |
| `token-kiosk` | working | Protocol `openai_chat`. Token Kiosk. |
| `tokenharbor` | working | Protocol `openai_chat`. Token Harbor. |
| `tokenmarket` | working | Protocol `openai_chat`. Token Market. |
| `tokenreply` | working | Protocol `openai_chat`. TokenReply. |
| `tokenrouter` | working | Protocol `openai_chat`. TokenRouter. |
| `topaz` | working | Protocol `native_media`. Topaz. |
| `trae` | working | Protocol `executor`. Trae chat_sessions + SSE events with Cloud-IDE-JWT auth; no headless refresh, re-paste on expiry. Fixture-tested; no live-account verification yet. |
| `triton` | working | Protocol `openai_chat`. NVIDIA Triton. |
| `ttoken` | working | Protocol `openai_chat`. TTOken. |
| `twinmind` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `typesafe` | working | Protocol `systemone`. TypeSafe AI. |
| `typhoon` | working | Protocol `openai_chat`. Typhoon. |
| `uc` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `uc-direct` | working | Protocol `openai_chat`. UC Direct (uncensored.com). |
| `udio` | working | Protocol `openai_chat`. Udio. |
| `uncloseai` | working | Protocol `openai_chat`. UncloseAI. |
| `unifically` | working | Protocol `openai_chat`. Unifically. |
| `unisound` | working | Protocol `openai_chat`. Unisound. |
| `unorouter` | working | Protocol `openai_chat`. UnoRouter. |
| `upstage` | working | Protocol `openai_chat`. Upstage. |
| `v0-vercel` | working | Protocol `openai_chat`. v0 (Vercel). |
| `v0-vercel-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `vectoree` | working | Protocol `openai_chat`. Vectoree. |
| `venice` | working | Protocol `openai_chat`. Venice.ai. |
| `venice-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `veoaifree-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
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
| `yuanbao-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `zai` | working | Protocol `openai_chat`. Z.AI. |
| `zai-web` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `zcode` | working | Protocol `executor`. Local ZCode app-server (ZCODE_BIN overrides). Fixture-tested; no live-account verification yet. |
| `zed` | import-only | Credential import only (no chat models). POST /api/providers/zed/discover then /import saves keychain keys on their own providers. In Docker the host keychain is unreachable. |
| `zed-hosted` | working | Protocol `executor`. Unofficial web-login session with guided cookie/token paste and Test connection. Fixture-tested against OmniRoute's request shapes; no live-account verification yet — use Test connection with a real account before relying on it. |
| `zenmux` | working | Protocol `openai_chat`. ZenMux. |
| `zenmux-free` | working | Protocol `anthropic_messages`. ZenMux Free (Web). |
| `zerolimitai` | working | Protocol `openai_chat`. ZeroLimitAI. |
| `zro` | working | Protocol `openai_chat`. Zro by MoonMath. |
| `zylo-api` | working | Protocol `openai_chat`. Zylo API. |
