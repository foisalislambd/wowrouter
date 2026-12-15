# Changelog

Versions follow the `version` field in the root `package.json`. Releases are published from `main`.

## 1.10.0

- Security/reliability audit of the unreleased gaps-v2 tree: fixed the audit findings (auth/session, SSRF and redirect handling, key scoping and ownership, rate-limit/budget accounting, cache/idempotency correctness, and race/leak hardening) with added unit, integration, end-to-end, and security tests, without weakening existing tests. Residual risks that remain by design or pending a follow-up are documented under "Audit residual risks" in [docs/omniroute-parity.md](docs/omniroute-parity.md) — including passkey sign-in bypassing TOTP (user verification now required); OIDC setups now require an email/subject allow-list, legacy unowned files/batches staying shared across keys, model listing not being allow-list filtered, the operator being trusted for provider/key updates, the Docker remote-bind exemption, safety-feature enablement needing an admin session with a password set but no password re-entry/one-time token (except shell exec), HTTPS webhooks to private IPs being allowed, global guard RPM covering chat only, the semantic cache being lexical, and live provider/tunnel/authenticator behaviour remaining unverified (fixture tests only).
- Custom providers: add your own OpenAI- or Anthropic-compatible endpoint (local server, LAN box, or gateway) under **Custom providers** in the panel, with Test connection and Discover models. Models are called as `slug/model` and work in `/v1/models`, combos, and `auto`. API: `/api/provider-nodes` CRUD plus `POST /api/provider-nodes/{id}/test` and `POST /api/provider-nodes/{id}/models/discover`. Keys are stored encrypted and never returned; `http` base URLs are accepted only for localhost/private/LAN hosts, and cloud metadata endpoints are refused. See [docs/custom-providers.md](docs/custom-providers.md).
- Guardrails: PII masking, credential masking, and prompt-injection detection (warn by default, optional block) on chat requests and responses, configurable globally, per router key, and per combo from Settings or `/api/guardrails/*`.
- Per-key access control: scopes (chat, embeddings, media, audio, models, files, mcp, batches), model allow-lists (exact, `*`, `provider/*`), provider allow-lists, per-key RPM/TPM rate limits, and expiry dates, alongside the monthly budget. Reusable key templates seed new keys. Managed from the panel Keys page, `POST/PUT /api/keys`, `/api/key-templates`, CLI `keys create/update/templates`, and MCP `create_key`. Empty scopes/allow-lists stay unrestricted, so existing keys keep working.
- New API routes: `/v1/completions`, `/v1/moderations`, `/v1/search`, `/v1/images/edits`, `/v1/images/upscale`, `/v1/audio/translations`, `/v1/ocr`, `/v1/music*`, `/v1/ws` (WebSocket), Ollama-style `/api/chat`, `/api/generate`, and `/api/tags`, Gemini-native `/v1beta/models/*` (`generateContent`/`streamGenerateContent`), `/v1/models/{id}`, `/v1/responses/*` sub-paths, `/v1/providers/{p}/…` passthrough, and batch list/cancel. Routes forward only to a configured provider that can serve them and otherwise return a clear error. Fixture-tested; no live provider verification yet.
- Web executors stream incrementally (SSE) where the upstream streams instead of buffering the whole response, and tool calling is emulated for text-only executors (tool catalog in the prompt, `<tool_call>` blocks parsed back; `WOWROUTER_PROMPT_EMULATE_TOOLS=0` disables). Whole-JSON/polling/browser-DOM upstreams still deliver one final chunk. Fixture-tested; no live-account verification yet.
- Suspect providers now have bespoke executors instead of plain OpenAI calls: replicate, nlpcloud, oneminai, trae, freebuff, kie, qoder, grok-cli, minimax-code, and gitlab (self-hosted via `GITLAB_INSTANCE_URL`), plus the new `dario` slug for a local Dario proxy (`DARIO_HOST`/`DARIO_PORT`, default `127.0.0.1:3456`). Fixture-tested only; no live-account verification yet — run Test connection with a real account first.
- Remote use (opt-in, off by default): a non-loopback bind with `--allow-remote` / `WOWROUTER_ALLOW_REMOTE=1`, refused unless a panel password (or OIDC) is set and a router API key exists; tunnels through already-installed `cloudflared`/`tailscale`/`ngrok` binaries (`WOWROUTER_CLOUDFLARED_BIN`/`WOWROUTER_TAILSCALE_BIN`/`WOWROUTER_NGROK_BIN` override the lookup; nothing is downloaded); and encrypted config sync export/import (PBKDF2-SHA256 + AES-256-GCM, `--passphrase` or `WOWROUTER_SYNC_PASSPHRASE`; provider/router keys are never included). No TLS in the binary — use a reverse proxy, tunnel, or Tailscale on untrusted networks. See [docs/remote.md](docs/remote.md).
- CLI parity, every command with `--json`: `setup-claude`/`setup-opencode`/`setup-codex` (plan-only without `--yes`), `backup`/`restore`, `sync`, `tunnel`, `doctor`, `update`, `serve`, `repl`, `eval`, `simulate` (client-side estimate), `oauth`, `resilience`, and `translator`, alongside the existing management commands.
- MCP parity tools: memory, `skills_execute`, CCR store, pool/session stats, `web_search`, `web_fetch`, `x_search`, `perplexity_research`, `simulate_route`, `explain_route`, `test_combo`, `best_combo_for_task`, `pick_fastest_model`, `tool_search`, `set_budget_guard`, `set_resilience_profile`, `sync_pricing` (`WOWROUTER_PRICING_URL` overrides the default prices file), and `radar_catalog`. Mutating tools still require a panel password, a signed-in session, and a localhost Host.
- Routing: auto sub-strategies `rules`, `eco`, `sla-aware`, `nadir`, and `decision`; admission lanes, session affinity, account pools, and session pools; STRICT_ZERO_COST (setting or `WOWROUTER_STRICT_ZERO_COST=1`); model-capability overrides.
- Compression: stacked pipelines with per-combo plans, fidelity/risk gates, cache-aware plans, a CCR store, an eval harness, and an adaptive context budget. Steps fail open — a failing sidecar leaves the text untouched with a warning.
- Caching: lexical semantic cache (off by default), prompt/`cache_control` prefix-cache annotation, and `Idempotency-Key` replay on chat POSTs (24h TTL).
- Panel security (off by default): TOTP 2FA, WebAuthn passkeys (ES256, attestation `none`; secure context required), and RBAC panel users. Enabling any of it requires the panel password and an admin session.
- Backups: database backup/snapshot list, create, download, upload, delete, and restore from the panel, `/api/backups/*`, and CLI `backup`. Restore is staged and applies on the next start.
- Panel i18n (framework plus Bangla and the main OmniRoute languages; untranslated strings fall back to English), observability (Prometheus `/metrics`, `/livez`, `/readyz`, systemd `sd_notify`), and packaging (PWA manifest with 192/512 PNG icons and an app-shell service worker, Nix `flake.nix`, Fly `fly.toml`).

## 1.9.0

OmniRoute parity: fusion, pipeline, jev, and judge routing, the previously-off providers, compression, and the broader CLI and MCP surface. Panel mutations stay on localhost, dangerous features need a panel password, shell runs use a one-time token, and local CLI executors stay off until they are allow-listed.

- OmniRoute parity: the 44 previously-off providers now have executors — web-login (cookie/token paste, guided steps, Test connection), local CLI/app (Auggie, Codex app-server, Devin CLI/agentic, ZCode, Zed keychain import), QwenWork Enterprise, and media generation (RenderHour image/video, Adobe Firefly image). Fixture-tested against OmniRoute's request shapes; no live-account verification yet. Web-login providers may violate those sites' terms.
- Missing catalog providers added: baidu and qianfan (split from the duplicated baidu-qianfan audit row), apito, teamorouter, lightning-ai, uncensored-chat.
- Routing: fusion, pipeline, jev, and judge. Jev asks TypeSafe System One (probability floor 0.15, confidence floor 0.65, at most 4 targets, attempts in preference order). Judge is the separate parallel scoring mode. Pipeline retries transient 429/502/503/504 on intermediate steps and accepts combo-ref steps (`fallback/name`). Sub-calls respect breaker, lockout, quota, budget, and cost tracking and are logged in Activity.
- Optional browser transport for sites that need a real browser session: off by default, no browser bundled or downloaded (`WOWROUTER_BROWSER_TRANSPORT`, `WOWROUTER_CHROMIUM_PATH`, `WOWROUTER_CDP_URL`); `Dockerfile.browser` builds the browser variant.
- Safety-gated features, all off by default in Settings: MITM/TLS interception with local CA and capture to Activity, allow-list embedded-service proxy/relay, local-folder plugins with per-plugin enable (symlink escape is rejected), allow-listed shell launch with a server-issued one-time confirmation token, local CLI executors (off unless explicitly enabled and allow-listed), and local radar/leaderboard with opt-in sharing. Enabling any of these requires a panel password. State-changing `/api` and `/mcp` requests are accepted only from a literal loopback Host. LLMLingua weight downloads are checked against the Hugging Face SHA-256.
- Kilo Code device sign-in no longer needs `KILOCODE_OAUTH_CLIENT_ID`; token paste from app.kilo.ai is documented on the provider page.

- Compression: `llmlingua` and `omniglyph` modes plus a Headroom sidecar backend (`POST /v1/compress`, port 8788). Sidecars are optional (`WOWROUTER_HEADROOM_URL`, `WOWROUTER_LLMLINGUA_URL`, `WOWROUTER_OMNIGLYPH_URL`); LLMLingua weights download on demand with progress (`GET /api/compression/status`) and are never bundled. Without a sidecar, headroom falls back to local SmartCrusher tabular compaction, llmlingua to a labelled token-pruning heuristic, and omniglyph reports a setup error.
- MCP: provider CRUD, key management, combo/strategy management (including fusion, pipeline, jev, and judge), activity search/export, webhooks, cache, quota, settings, compression, and health tools. Mutating tools require a panel password, a signed-in session, and a localhost Host.
- CLI: `providers`, `keys`, `combos`, `activity`, `webhooks`, `cache`, `quota`, `settings`, and `compression` subcommands with `--json` on every command, for both `wowrouter` and `airoute`.

## 1.8.0

The provider catalog now includes the model APIs from the public provider list that were not already in WowRouter. `docs/provider-list-audit.md` records every entry as already present, added, or skipped.

- 181 OpenAI-compatible, Anthropic, embedding, and System One providers were added, with signup text and docs links in the provider picker. Native image, video, speech, and search APIs that this router cannot call stay out of the catalog.
- Tencent Coding Plan (China) is its own provider at `https://api.lkeap.cloud.tencent.com/coding/v3`. The Token Plan stays on `/plan/v3`.
- Gcore no longer ships a placeholder host. The provider page requires the deployment host from the Gcore console, and Test connection explains when that host is missing. The key is sent as `x-api-key`.
- The Infinity embeddings stub now uses `http://localhost:7997/v1`. WAYSCloud also sends its key as `x-api-key`.

## 1.7.0

Cursor, Kiro, Amazon Q, and Antigravity complete a chat with the same private calls OmniRoute uses. Grok web, DeepSeek web, Claude web, and T3 web do too, with a Chrome TLS fingerprint. The other web-login providers stay off, and `docs/omniroute-parity.md` says why for every OmniRoute provider.

- Cursor and Cursor API post Connect protobuf to `https://api2.cursor.sh/agent.v1.AgentService/Run`.
- Kiro and Amazon Q post `generateAssistantResponse` and read `assistantResponseEvent` from the EventStream body.
- Antigravity and agy post Cloud Code Assist `streamGenerateContent`. Sign-in still uses the public Google client. A Cloud Code project id can be saved as `project_id`.
- DeepSeek web creates a session and solves DeepSeekHashV1 before `POST /api/v0/chat/completion`.
- Grok CLI, Openference, RenderHour, and Muse Code sign in with the public client id, alongside Codex, xAI, Kimi, Claude Code, Antigravity, and GitHub Copilot. A refresh token is exchanged on the next 401.
- The provider page has a searchable list, sign-in, guided cookie and token steps, and Test connection. For these executors, Test connection sends a short prompt and shows the reply plus the catalog model count.
- ChatGPT web stays off because it needs a Playwright browser. Gemini web stays off because the page protocol is batchexecute. Perplexity web stays off because the session payload is private. Fusion, pipeline, and jev routing stay deferred. Kilo Code still needs `KILOCODE_OAUTH_CLIENT_ID`.
- Web-login calls may violate those sites' terms.

## 1.6.0

Chat calls follow each provider's path, headers, and auth. A base URL that already ends in the chat path is not given `/chat/completions` a second time.

- Codex uses the Responses API at `https://chatgpt.com/backend-api/codex/responses`, with `chatgpt-account-id` when the saved token includes an account id.
- GitHub Copilot exchanges a `gho_`, `ghu_`, or `github_pat_` token and sends the Copilot CLI editor headers. Device sign-in uses GitHub's published client id unless `GITHUB_OAUTH_CLIENT_ID` is set.
- Claude Code OAuth tokens send `anthropic-beta: claude-code-20250219,oauth-2025-04-20`, including on native Anthropic passthrough.
- Shared providers send their required headers. A provider page can save a JSON header map, and a name there replaces the built-in value.
- Moved bases: Arcee `https://api.arcee.ai/api/v1`, FreeTheAi `https://api.freetheai.org/v1`, Gitlawb `https://api.twigpine.com/v1`. SiliconFlow defaults to `https://api.siliconflow.com/v1`. SiliconFlow China stays at `https://api.siliconflow.cn/v1`.
- 116 OpenAI-compatible providers were added. Device and browser sign-in exists for GitHub Copilot, GitHub Enterprise Copilot, Codex, xAI, Kimi Code, and Kilo Code. xAI OAuth and Kimi Code are callable APIs. Other sign-in buttons need `CODEX_OAUTH_CLIENT_ID`, `XAI_OAUTH_CLIENT_ID`, `KIMI_CODING_OAUTH_CLIENT_ID`, `KILOCODE_OAUTH_CLIENT_ID`, or `GHE_COPILOT_OAUTH_CLIENT_ID`. A pasted access token works without those variables.
- A provider circuit opens for 30 seconds after five transport or 5xx failures. Three 404, 408, 429, or 5xx responses lock that model for two minutes. New combo strategies: power of two, random, strict random, cost-optimized, reset-aware, expiry-first, context, context relay, cache, last known good, and latency.
- New routes: `POST /v1/embeddings`, `POST /v1/audio/transcriptions`, `POST /v1/audio/speech`, and `POST /v1/rerank`.
- Headroom keeps code fences, the opening and closing sentences, and the most specific remaining sentences. The CLI can call health, models, providers, chat, embeddings, strategies, and a local compression preview.
- Web-login providers stay unsupported. Driving a signed-in website from this router may violate that site's terms. Cursor, Kiro, Antigravity, and Amazon Q stay unsupported because they use private IDE protocols.
- Still deferred: fusion, pipeline, and jev routing; OmniRoute's dashboard-sized MCP tool list and 91-command CLI; LLMLingua, Omniglyph, and the GCF codec; a live-confirmed Kilo Code device poll. Copilot and Codex client versions are pinned (`copilot/1.0.91`, Codex `0.165.0`).

## 1.5.5

- Page titles no longer have a subtitle under them. Header actions stay.
- The panel uses one header, empty states, confirms, and toasts. Overview shows today's requests, cost, and provider health. Related pages are tabs: quota on routing, translator on endpoints, limits on keys, audit on activity, chaos and the console on health, and memory with cache and compression. The page list is in `docs/panel-pages.md`.
- The panel now covers the OmniRoute dashboard areas that can run locally: models, quota, endpoints, costs, health, audit, webhooks, batches, cache, compression, evals, skills, agents, and a changelog. The mapping and the skipped items are in `docs/omniroute-parity.md`. TLS interception, an embedded reverse proxy, plugin code, and off-box leaderboards stay out.
- Seventeen catalog providers that were marked unsupported now complete a chat call. That covers official OpenAI-compatible hosts, GitLab Duo, Bedrock SigV4, SAP AI Core, CLOVA Studio, Jules, Devin, ComfyUI, an unofficial DuckDuckGo chat, GitHub Enterprise device sign-in, and an unofficial Copilot Web token. The rest stay unsupported when there is no stable public contract.
- `POST /v1/messages` and `POST /v1/responses` serve Claude Code and Responses clients. Combos can order by quota when a provider has sent rate-limit headers. Prompt compression, a response cache, and memory notes are off until Settings turns them on.
- The catalog includes extra OpenAI-compatible providers such as Gemini, Qwen, NVIDIA NIM, and local llama.cpp. Files and small batch jobs, an MCP tool endpoint, and an agent card are available on the same router key.
- Clients can write Claude Code, OpenCode, and Codex config on this computer after an explicit confirm. Each write keeps a backup and can be restored. OIDC is an optional panel sign-in next to the optional password. Both stay off until you enable them.
- TLS interception is not included. The router is an endpoint you configure on purpose, and installing a local certificate authority to capture other programs' HTTPS traffic is a poor fit for that.
- Routing presets `auto`, `auto/cheap`, `auto/fast`, and `auto/coding` pick among chat models that are already turned on. Named combos can use priority, round robin, weighted, cheapest, or least-used order.
- The panel has a Clients page with copy-paste setup for Cursor, OpenCode, Cline, and scripts. Usage shows the last 14 days. A router key can have an optional monthly USD cap.
- Successful calls record the route and, on non-streaming responses, send `X-WowRouter-*` cost and model headers.
- `GET /v1/models` accepts `q`, `kind`, `reasoning`, and `min_context`. `POST /v1/models/query` returns a short ranked list.
- The panel password is off by default. Settings can turn it on. The hash is bcrypt, the browser gets an HttpOnly session cookie, and `/v1` still uses router keys.
- The product name is WowRouter. npm, Docker Hub, and GitHub Packages still publish `airoute`, and they also publish `wowrouter`.
- Existing data stays in the `airoute-router` folder, in `airoute.db`. Router keys still start with `sk-airoute-`.

## 1.1.2

- Run WowRouter with Docker. The image is `foisalislambd/airoute` on Docker Hub and `ghcr.io/foisalislambd/airoute` on GitHub.
- The container listens on port 8787. Data is stored in `/data`.

## 1.1.0

This is the first release of the local Go router and the web panel.

- Install with `npm install -g airoute`, or download a desktop build from GitHub releases.
- The panel and the OpenAI-compatible API stay on `127.0.0.1:8787`.
- Chat, image, video, and decision calls use a router key that starts with `sk-airoute-`.
- On Windows, the desktop app can keep running after the window closes, with a tray icon and start-with-Windows.
- The same version is published to npm and to GitHub Packages as `@foisalislambd/airoute`.

Earlier npm versions were a previous codebase. They are not this router.
