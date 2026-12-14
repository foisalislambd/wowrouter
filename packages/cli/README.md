# wowrouter

Local OpenAI-compatible router. Providers, keys, and models are managed in the web panel.

```bash
npm install -g wowrouter
wowrouter
```

`npm install -g airoute` is the same program. The `airoute` command runs it too.

The same release is also on GitHub Packages as `@foisalislambd/wowrouter` and `@foisalislambd/airoute`.

The panel opens at `http://127.0.0.1:8787`. Point Cursor or any OpenAI client at:

```text
http://127.0.0.1:8787/v1
```

Use a router key from the panel's API keys page. Turn on the provider and the model you want to call.

```bash
wowrouter status
wowrouter stop
wowrouter --detach
wowrouter --addr 127.0.0.1:8787 --no-open
```

Closing the browser tab does not stop the router. `wowrouter stop` does.

Source and guides: https://github.com/foisalislambd/wowrouter

MIT licensed.

## Commands

Every command accepts `--json`. Panel commands accept `--password` or
`WOWROUTER_PANEL_PASSWORD` when the panel password is on. Run
`wowrouter --help` for the full list, including:

- `serve` — headless start (no panel tab).
- `setup`, `setup-claude`, `setup-opencode`, `setup-codex` — write coding-tool
  configs through the server (plan first; `--yes` applies, `--restore` undoes).
- `backup` / `restore` / `sync push|pull` — client-side config export/import
  via the panel APIs. Secrets are excluded; this is not a database backup.
- `tunnel status|start|stop [cloudflared|tailscale|ngrok]` — spawns your
  installed tunnel binary. Requires `--yes` and a panel password; wowrouter
  never downloads tunnel binaries.
- `doctor` — ok/warn/fail health checks. `update` — check npm for a newer
  version (`--yes` installs).
- `repl`, `eval`, `simulate` (client-side routing estimate), `oauth`
  (device sign-in), `resilience` (guard settings), `translator`
  (OpenAI <-> Anthropic shape conversion).
