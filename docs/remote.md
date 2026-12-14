# Remote use

WowRouter listens on `127.0.0.1:8787` by default and refuses any other
address. Remote use is opt-in, in three forms. All of them require a panel
password; client calls still need a router API key.

## LAN bind

```sh
wowrouter --allow-remote --addr 0.0.0.0:8787
# or: WOWROUTER_ALLOW_REMOTE=1 wowrouter --addr 192.168.1.5:8787
```

Startup is refused unless **all** of these hold:

1. `-allow-remote` / `WOWROUTER_ALLOW_REMOTE=1` is set,
2. a panel password (or OIDC) is configured,
3. at least one router API key exists.

A warning is logged on every non-loopback start. State-changing panel
requests from a remote browser are accepted only with a valid sign-in
session and a same-origin `Origin`/`Referer`; without a password the panel
stays loopback-only. There is no TLS in the binary: on an untrusted network
put a reverse proxy or a tunnel in front, or use Tailscale.

Docker keeps its existing rule (`0.0.0.0` inside the container); publishing
the port is your explicit choice and still needs a panel password.

## Tunnels

Settings → Remote use, or the CLI:

```sh
wowrouter tunnel status
wowrouter tunnel start cloudflared   # or tailscale, ngrok
wowrouter tunnel stop cloudflared
```

- The provider binary must already be installed and signed in
  (`WOWROUTER_CLOUDFLARED_BIN` / `WOWROUTER_TAILSCALE_BIN` /
  `WOWROUTER_NGROK_BIN` override the lookup path). WowRouter never
  downloads tunnel binaries.
- Starting or stopping requires a panel password to be set, on top of the
  normal panel sign-in.
- `cloudflared tunnel --url …` and `ngrok http …` quick tunnels are
  **public**: anyone with the URL reaches the panel sign-in and the API.
- `tailscale serve` stays inside your tailnet (not Funnel). Stopping runs
  `tailscale serve reset`.
- The public URL is parsed from the tunnel's own output. If none appears,
  the status says so instead of inventing one; check the provider's
  dashboard/logs.
- Tunnels do not survive a WowRouter restart (tailscale serve is owned by
  tailscaled and does).

## Config sync

Settings → Remote use → Config sync, or:

```sh
wowrouter sync export --passphrase '…' --file bundle.json
wowrouter sync import --passphrase '…' --file bundle.json
# passphrase can also come from WOWROUTER_SYNC_PASSPHRASE
```

The bundle is JSON encrypted with PBKDF2-SHA256 (600k iterations) +
AES-256-GCM under your passphrase (8+ characters). Move the file however
you like (it is ciphertext); there is no hosted sync service and no
account.

Included: feature toggles, guard settings, combos (strategy, models,
weights, config), provider enabled/base URL/account strategy for providers
you touched, skills, bookmarks, webhook URLs.

Never included, by design: provider API keys, OAuth tokens, router keys,
webhook secrets, custom provider headers, the upstream proxy URL, the
panel password. Re-enter those on the importing machine. Import updates
combos by name, skips identical skills/bookmarks/webhooks, and reports
anything skipped (for example an unknown provider slug).
