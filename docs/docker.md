# Docker

The Docker image is this router and the web panel. It is published as [foisalislambd/wowrouter](https://hub.docker.com/r/foisalislambd/wowrouter) and as `ghcr.io/foisalislambd/wowrouter`. The same image is also [foisalislambd/airoute](https://hub.docker.com/r/foisalislambd/airoute) and `ghcr.io/foisalislambd/airoute`.

The older image on that Docker Hub page used port `20128` and a separate `latest-web` tag. This image listens on port `8787`. Use `latest` or a version tag such as `1.9.0`. A browser-enabled variant exists as `Dockerfile.browser` in the repo; it is not published as a tag — see "Browser image" below.

## Start

```bash
docker run -d --name wowrouter \
  -p 127.0.0.1:8787:8787 \
  -v wowrouter:/data \
  foisalislambd/wowrouter:latest
```

`foisalislambd/airoute:latest` is the same image. Open `http://127.0.0.1:8787`. Point Cursor at `http://127.0.0.1:8787/v1`.

`127.0.0.1:8787:8787` means only this computer can open the panel. Inside the container the server listens on all interfaces, which is what Docker needs in order to publish the port. Do not publish it as `8787:8787` unless you want other machines to reach the panel. If you do, turn on the panel password or OIDC in **Settings** first. Both are off by default.

From the repo, Compose builds the local source and names that image `wowrouter:local`. It does not pull the published `latest` tag. The Compose volume is `wowrouter`.

```bash
docker compose up -d --build
```

## Your keys

The volume `/data` holds `airoute.db` and `secret.key`. It is not the same folder as `%AppData%\airoute-router`. Keys you saved in the desktop app are not inside the container until you copy those two files into the volume.

```bash
docker stop wowrouter
docker rm wowrouter
```

Removing the container does not delete the volume. `docker volume rm wowrouter` does.

## Updates

```bash
docker pull foisalislambd/wowrouter:latest
docker rm -f wowrouter
docker run -d --name wowrouter \
  -p 127.0.0.1:8787:8787 \
  -v wowrouter:/data \
  foisalislambd/wowrouter:latest
```

Keep the volume name `wowrouter` so the keys stay.

## GitHub's copy

```bash
docker pull ghcr.io/foisalislambd/wowrouter:latest
```

`ghcr.io/foisalislambd/airoute` is the same image. Pulling from GitHub Container Registry can ask you to log in even when the image is public. Docker Hub does not.

## Browser image

Some providers need a real browser session (chatgpt-web and other signed-in sites). That transport is off by default and the default image ships no browser. `Dockerfile.browser` layers Chromium on top of the base image and turns the transport on:

```bash
# Layer on the published image (the default BASE_IMAGE):
docker build -f Dockerfile.browser -t wowrouter:browser .

# Or layer on an image you built from this repo:
docker build -t wowrouter .
docker build -f Dockerfile.browser --build-arg BASE_IMAGE=wowrouter -t wowrouter:browser .
```

Run it like the base image, with the same volume so your keys carry over:

```bash
docker run -d --name wowrouter \
  -p 127.0.0.1:8787:8787 \
  -v wowrouter:/data \
  wowrouter:browser
```

The browser image sets `WOWROUTER_BROWSER_TRANSPORT=1`, `WOWROUTER_CHROMIUM_PATH=/usr/bin/chromium-browser`, `WOWROUTER_BROWSER_NO_SANDBOX=1` (the container has no user-namespace sandbox; the browser only loads provider sites with your own pasted cookies), and `TMPDIR=/tmp/wowrouter-browser`. Outside this image the transport stays off unless you set `WOWROUTER_BROWSER_TRANSPORT=1` yourself and point `WOWROUTER_CHROMIUM_PATH` (or `WOWROUTER_BROWSER_PATH`) at a Chromium/Chrome binary, or `WOWROUTER_CDP_URL` at a running Chrome DevTools endpoint.

This variant is **not published**: the release workflow pushes only the base image tags, and CI builds the browser image to check it still builds but does not push it. There is no `browser` tag on Docker Hub or GHCR; build it locally as above.

## Fly.io

`fly.toml` in the repo root deploys the same Dockerfile to [Fly.io](https://fly.io): internal port `8787`, a volume mounted at `/data`, a `/health` check, and auto-stop when idle (the first request after idle pays a cold start).

```bash
fly apps create <your-app-name>   # then set `app` in fly.toml to that name
fly volumes create wowrouter_data --size 1
fly deploy
```

A Fly app is on the public internet, and the panel has no password until you set one. **Set the panel password (or OIDC) in Settings immediately after the first deploy, before adding provider keys or sharing the URL.** Until then anyone who finds the URL can open the panel; router keys still protect `/v1` calls. The `/data` volume attaches to one machine, so keep the app at one machine — scaling up would split the database and `secret.key` across machines.

## Nix

`flake.nix` builds the Go server and provides a dev shell with Go and Node 22:

```bash
nix develop          # go + node for working on the repo
nix build            # server binary only
npm ci && npm run build:panel
nix run . -- -web apps/panel/dist
```

The flake does not build the panel: it is an npm-workspaces Vite app, and a Nix panel build needs a pinned npm dependency hash that has not been generated yet. Build the panel with npm as above (the server also auto-detects `./apps/panel/dist`), or use the Docker image for server and panel together.

## Tags

| Tag | What it is |
| --- | --- |
| `latest` | Newest published image of this router |
| `1.9.0` | That exact version |
| `browser` | Not published. Local tag for the `Dockerfile.browser` build (base image plus Chromium); see "Browser image" above |

`latest-web` is left over from the previous project. Do not use it for this router.
