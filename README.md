# WowRouter

WowRouter is a local AI router. It runs on your computer, keeps provider keys in a local database, and gives Cursor and other tools one OpenAI-compatible address.

The router listens only on this machine by default, at `http://127.0.0.1:8787`. Reaching it from another computer is opt-in and needs a panel password plus a router API key; see [docs/remote.md](docs/remote.md).

| What you open | Address |
| --- | --- |
| Web panel | `http://127.0.0.1:8787` |
| OpenAI-compatible API | `http://127.0.0.1:8787/v1` |

The panel is where you add provider keys, turn models on, and create the router key your tools will use. The API is what Cursor calls.

Chat calls follow each provider's path and headers. Codex uses the Responses API. GitHub Copilot exchanges a token and sends editor headers. Providers that only work through a signed-in website are hidden, because calling those sites from a router can violate their terms. Details are in [docs/omniroute-parity.md](docs/omniroute-parity.md).

Longer guides for install, the panel, Cursor, the desktop app, the API, and development are in [docs](docs/README.md).

## Install

Node.js 20 or newer is required for the npm package.

```bash
npm install -g wowrouter
wowrouter
```

`npm install -g airoute` and the `airoute` command are the same program. The same version is also published as `@foisalislambd/wowrouter` and `@foisalislambd/airoute` on GitHub Packages.

Desktop builds are attached to each [GitHub release](https://github.com/foisalislambd/wowrouter/releases). Unzip the archive for your system and run `WowRouter` (`WowRouter.exe` on Windows). The panel folder in that archive is the page the app serves.

Docker uses the same panel and API. The host port stays on this computer:

```bash
docker run -d --name wowrouter \
  -p 127.0.0.1:8787:8787 \
  -v wowrouter:/data \
  foisalislambd/wowrouter:latest
```

The same image is also `foisalislambd/airoute`, `ghcr.io/foisalislambd/wowrouter`, and `ghcr.io/foisalislambd/airoute`. Details are in [docs/docker.md](docs/docker.md).

Packaging for other setups is in the repo root: `flake.nix` builds the Go server with Nix (the panel is still built with npm) and `fly.toml` deploys the Docker image to Fly.io. Both are covered in [docs/docker.md](docs/docker.md), including the browser-enabled image variant (`Dockerfile.browser`, built locally, not published as a tag).

## First setup

1. Open the panel.
2. Go to **Providers**, open a provider, and save its API key. GitHub Enterprise Copilot uses **Sign in with GitHub**. Copilot Web asks for a bearer token. Rows marked Unsupported have no stable API. What each panel page does is in [docs/panel-pages.md](docs/panel-pages.md). The OmniRoute route map is in [docs/omniroute-parity.md](docs/omniroute-parity.md).
3. Turn on the models you want to call. A model that is off is not offered to clients.
4. Open **API keys** and create a router key. The secret is shown once and starts with `sk-airoute-`.
5. In Cursor, or any OpenAI client, set the base URL to `http://127.0.0.1:8787/v1` and the API key to that router key.

A public model id looks like `openai/gpt-4o-mini`: the provider slug, a slash, then the upstream model id. WowRouter rewrites that to the id the provider expects.

```bash
curl http://127.0.0.1:8787/v1/chat/completions \
  -H "Authorization: Bearer sk-airoute-..." \
  -H "Content-Type: application/json" \
  -d "{\"model\":\"openai/gpt-4o-mini\",\"messages\":[{\"role\":\"user\",\"content\":\"Hello\"}]}"
```

You can also set the model to `auto` (or `auto/cheap`, `auto/fast`, `auto/coding`) and let the router choose among the chat models you turned on. A named combo uses an id like `fallback/daily`.

Chat calls need three things at once: a saved provider key, the model switched on, and a router key on the request. The panel does not ask you to log in unless you turn on a password or OIDC in **Settings**. Leave both off on your own computer. Turn one on before you publish the port, for example from Docker on a VPS. Either lock protects the panel and its management API. Cursor still uses the separate router key.

Some providers ship with an empty model list. **Load models** on that provider's page fills the list from the provider. Loading replaces that provider's current model list.

## Panel

| Page | What it is for |
| --- | --- |
| Overview | Whether the router is up, and counts for providers, keys, and recent calls |
| Providers | Keys, base URLs, and which models are on |
| Routing | `auto` presets, and named combos that fall through when a model fails |
| API keys | Router keys for Cursor and other clients. The full secret is shown only when you create it |
| Playground | Try a chat, media, or decision call without leaving the panel |
| Activity | Each gateway call. Open one row to see the request and response |
| Clients | Copy-paste setup, plus a confirmed one-click writer for Claude Code, OpenCode, and Codex |
| Usage | Calls grouped by model, with a 14-day chart and estimated cost |
| Memory | Optional notes prepended to chat calls when the memory toggle is on |
| Settings | Data folder, listen address, optional password or OIDC, cache, compression, memory, and, on Windows, start with Windows |

Closing the browser tab does not stop the router.

## npm commands

```bash
wowrouter                  # start in this terminal and open the panel
wowrouter --detach         # start in the background and open the panel
wowrouter --no-open        # start without opening a browser
wowrouter status
wowrouter stop
wowrouter --addr 127.0.0.1:8787
wowrouter --data /path/to/data
```

`airoute` accepts the same flags. If a router is already answering on that address, `wowrouter` prints the panel and base URL instead of starting a second copy. `wowrouter stop` asks the local server to shut down. A desktop build from before shutdown support has to be quit from its tray icon.

`--data` chooses the folder for the database. When you omit it, WowRouter uses its default folder, described below.

Management commands mirror the panel and MCP tools, and every command accepts `--json`: `providers`, `keys`, `combos`, `strategies`, `activity`, `webhooks`, `cache`, `quota`, `settings`, `compression`, `health`, `models`, `chat`, and `embeddings`. Run `wowrouter --help` for subcommands. When the panel password is on, pass `--password` or set `WOWROUTER_PANEL_PASSWORD`.

Compression modes are off by default (Settings). `light`, `caveman`, `dedup`, `rtk`, `terse`, and `ultra` run locally. `headroom` calls a Headroom sidecar (`POST /v1/compress`, default `http://127.0.0.1:8788`, override with `WOWROUTER_HEADROOM_URL`) and falls back to local tabular compaction when no sidecar answers. `llmlingua` calls an optional sidecar (`WOWROUTER_LLMLINGUA_URL`); without one it uses a local token-pruning heuristic, and its TinyBERT weights can be downloaded on demand into the data folder (`wowrouter compression download`) for a sidecar to load — weights are never bundled. `omniglyph` renders context as an image for vision models and needs its sidecar (`WOWROUTER_OMNIGLYPH_URL`); without one it reports a setup error instead of silently doing nothing. `wowrouter compression status` shows which backend each mode will really use.

## Web-login, local, and media providers

The catalog includes OmniRoute's web-login providers (cookie/token paste with guided steps and Test connection on each provider page), local CLI providers (Auggie, Codex app-server, Devin CLI, ZCode, Zed keychain import), and media providers (RenderHour image/video, Adobe Firefly image). Driving a signed-in website from a third-party router may violate that site's terms. These executors are fixture-tested against OmniRoute's request shapes; verify each with Test connection on a real account before relying on it.

Some sites need a real browser session. That transport is **off by default** and never downloads a browser: set `WOWROUTER_BROWSER_TRANSPORT=1` and point `WOWROUTER_CHROMIUM_PATH` (or `WOWROUTER_BROWSER_PATH`) at a Chromium/Chrome binary, or set `WOWROUTER_CDP_URL` to a running Chrome DevTools endpoint. `WOWROUTER_BROWSER_NO_SANDBOX=1` and `WOWROUTER_BROWSER_HEADLESS=0` adjust launch flags. The default Docker image stays small; `Dockerfile.browser` layers Chromium on top:

```bash
docker build -t wowrouter .
docker build -f Dockerfile.browser --build-arg BASE_IMAGE=wowrouter -t wowrouter:browser .
```

Other provider environment variables: `BLACKBOX_WEB_VALIDATED_TOKEN`, `COMMAND_CODE_VERSION`, `TWINMIND_FIREBASE_API_KEY`, `AUGGIE_BIN`, `CODEX_BIN`, `CLI_DEVIN_BIN`, `CLI_DEVIN_AGENTIC_BIN`, `DEVIN_AGENTIC_HOME`, `ZCODE_BIN`, and `QWENWORK_ENTERPRISE_HOST`. Kilo Code device sign-in needs no OAuth client id; pasting a Kilo API key from app.kilo.ai also works.

## Environment variables

All of these are optional. Panel/Settings values override the guardrail defaults; the rest are read at startup or when the feature runs.

| Variable | Effect |
| --- | --- |
| `WOWROUTER_ALLOW_REMOTE=1` | Allow a non-loopback `--addr` (same as `--allow-remote`). Startup still refuses unless a panel password (or OIDC) is set and at least one router API key exists. See [docs/remote.md](docs/remote.md). |
| `WOWROUTER_CLOUDFLARED_BIN`, `WOWROUTER_TAILSCALE_BIN`, `WOWROUTER_NGROK_BIN` | Path to the tunnel binary, instead of looking up `cloudflared` / `tailscale` / `ngrok` on `PATH`. WowRouter never downloads tunnel binaries. |
| `WOWROUTER_SYNC_PASSPHRASE` | Passphrase for `wowrouter sync export` / `sync import`, instead of `--passphrase`. The bundle is encrypted (PBKDF2-SHA256 + AES-256-GCM) and never contains provider or router keys. |
| `WOWROUTER_STRICT_ZERO_COST=1` | Force STRICT_ZERO_COST routing on regardless of the saved routing setting: only zero-cost models are eligible. |
| `WOWROUTER_PROMPT_EMULATE_TOOLS=0` | Turn off prompt-based tool-call emulation for text-only (web-login/local) executors. It is on by default; any value other than `1`/`true`/`on`/`yes` disables it. |
| `PII_REDACTION_ENABLED`, `PII_RESPONSE_SANITIZATION` | Guardrail defaults: mask PII in chat requests / responses. Both off by default. |
| `CREDENTIAL_REDACTION_ENABLED` | Guardrail default: mask credentials in chat requests and responses. Off by default. |
| `INJECTION_GUARD_MODE` (or `INPUT_SANITIZER_MODE`) | Prompt-injection guardrail default mode: `warn` (default), `block`, `log`, or `off`. `INPUT_SANITIZER_ENABLED=0` forces `off`. |
| `INPUT_SANITIZER_BLOCK_THRESHOLD` (or `INJECTION_GUARD_BLOCK_THRESHOLD`) | Lowest injection severity that blocks in `block` mode: `low`, `medium`, or `high` (default). |
| `DARIO_HOST`, `DARIO_PORT` | Where the local Dario proxy (`dario` provider) listens; defaults `127.0.0.1` and `3456`. A base URL pasted on the provider page wins. |
| `GITLAB_INSTANCE_URL` | Self-hosted GitLab instance for the `gitlab` / `gitlab-duo` providers, instead of `gitlab.com`. A `baseUrl` in the saved credential JSON wins. |
| `WOWROUTER_OIDC_ALLOWED_EMAILS`, `WOWROUTER_OIDC_ALLOWED_SUBJECTS` | Comma-separated OIDC sign-in allow-list (emails, `*@domain` allowed, and/or `sub` values), unioned with the list saved in Settings. Enabling OIDC requires a non-empty allow-list from Settings or these variables; anyone else the issuer authenticates is rejected at the callback. |
| `WOWROUTER_PRICING_URL` | Pricing JSON fetched by the MCP `sync_pricing` tool when no `url` argument is given; defaults to LiteLLM's public model-prices file. |

Multi-model combos: **fusion** (parallel models + synthesizer), **pipeline** (chained steps with prompt templates), and **jev** (parallel candidates + judge) are configured in Routing, the CLI, or MCP.

Safety-gated features (MITM capture, allow-list relay/embedded services, local-folder plugins, allow-listed shell launch, local radar/leaderboard) are **off by default** in Settings, localhost-bound unless you change the bind address, and protected by the panel password when that is on.

## Desktop app

On Windows the default launch starts a background agent and a window.

- Closing the window leaves the router running.
- The tray icon can open the window again, turn **Start with Windows** on or off, or quit the router.
- Opening the app a second time focuses the window that is already open.
- `WowRouter.exe --agent` starts the router and tray with no window. Windows login uses this when start-with-Windows is on.
- `WowRouter.exe --ui` opens only the window. If the agent is not running, it reports that WowRouter is not running.

The Windows setting is also a checkbox on the panel's Settings page. It is stored in the data folder and applied by the running agent.

Linux and macOS builds start the same local server. The tray there waits until you stop the process. Closing a browser tab does not stop it.

## API

Clients that speak the OpenAI HTTP API use the base URL above and a router key.

| Method and path | Use |
| --- | --- |
| `GET /health` | `{"service":"wowrouter","status":"ok"}` when this router is up |
| `GET /v1/models` | Models that are turned on |
| `POST /v1/chat/completions` | Chat, including streaming |
| `POST /v1/images/generations` | Image models |
| `POST /v1/videos/generations` | Video models |
| `POST /v1/systemone` | Decision models |

A decision model does not answer `POST /v1/chat/completions`. Call `POST /v1/systemone` with a router key, a `model`, a `state`, and a `questions` object. Question types are yes/no (`noul`), a choice among options, or a score. The playground accepts the same JSON, or plain text that becomes one yes/no question.

Providers whose decision API speaks System One are called directly. The Together Tev model is translated from one System One question into a short chat completion, and the chosen letter is mapped back. That path does not return a calibrated probability. Respan and Jared Palmer have no public base URL in the catalog; paste a System One base URL on the provider page before calling them.

## Data

Keys and logs stay in one folder:

| System | Folder |
| --- | --- |
| Windows | `%AppData%\airoute-router` |
| macOS | `~/Library/Application Support/airoute-router` |
| Linux | `$XDG_CONFIG_HOME/airoute-router`, or `~/.config/airoute-router` |

That folder holds `airoute.db`, `secret.key`, and, for the desktop app, `desktop.json`. Provider keys are encrypted with the local secret. Router keys are stored as hashes; the panel cannot show a router key again after you leave the create screen. The desktop app also writes `agent.log` there.

Deleting the folder removes keys, logs, and settings. Keep a copy of `secret.key` with the database if you move the folder. One without the other cannot decrypt provider keys.

The server rejects a non-loopback listen address unless remote use is explicitly enabled (`--allow-remote` or `WOWROUTER_ALLOW_REMOTE=1`) with a panel password and at least one router API key; see [docs/remote.md](docs/remote.md).

## Develop

Go 1.26 or newer and Node.js 20 or newer.

```bash
npm install
npm run dev:server
npm run dev:panel
```

The Vite panel runs at `http://127.0.0.1:5173` and talks to the Go server on port 8787. For a production panel served by Go itself:

```bash
npm run build:panel
npm run dev:desktop
```

`npm run build:npm` builds the panel and the server binaries that the npm package ships, into `packages/cli`. Those build outputs are not committed.

| Path | Role |
| --- | --- |
| `apps/server` | Go router, SQLite, and the HTTP API |
| `apps/panel` | React panel |
| `apps/desktop` | Native window and background agent |
| `packages/cli` | npm package that launches the server and opens the panel |
| `packages/sse` | Parser for OpenAI server-sent chat streams |

The version in the root `package.json` is the release version. Pushing `main` with a higher version builds the desktop archives, publishes `wowrouter` and `airoute` to npm, publishes `@foisalislambd/wowrouter` and `@foisalislambd/airoute` to GitHub Packages, pushes the Docker image under both names, and creates the GitHub release. A commit message that contains `skip release` skips that.

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) before you start. Report vulnerabilities in private, as described in [SECURITY.md](SECURITY.md).

## License

WowRouter is [MIT](LICENSE) licensed. Copyright 2026 foisalislambd.
