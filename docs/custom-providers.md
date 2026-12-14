# Custom providers

The catalog covers known providers. A **custom provider** (provider node)
is an endpoint you add yourself: a local server such as Ollama or LM
Studio, a box on your LAN, or any other OpenAI- or Anthropic-compatible
gateway that is not in the catalog.

Open **Custom providers** in the panel (`/providers/custom`) and add:

| Field | Meaning |
| --- | --- |
| Name | Shown in the panel, e.g. `My LAN box` |
| Slug | The model prefix. Leave it empty to derive it from the name. It cannot match a built-in provider slug or a reserved word such as `auto` |
| Protocol | `openai` (chat completions) or `anthropic` (Messages API) |
| Base URL | The API root, e.g. `https://api.example.com/v1`, `http://127.0.0.1:11434/v1` (Ollama), or `https://gateway.example.com` for Anthropic-style. A pasted `.../chat/completions` or `.../messages` suffix is trimmed |
| API key | Optional. Local servers often need none. The key is stored encrypted like catalog provider keys and is never shown again — only a masked hint |
| Models | One model id per line, or save first and press **Discover models** |
| Enabled | Off providers keep their settings but answer no calls |

**Test connection** sends a short chat ping to the first model and shows
the reply and latency. A provider with no models yet is tested by listing
the upstream models instead. **Discover models** reads the upstream list
(`GET {base}/models` for OpenAI-style, `GET {base}/v1/models` for
Anthropic-style) and merges the ids into the saved list; models you typed
by hand are kept.

## Calling a custom model

Models are addressed as `slug/model`, exactly like catalog models:

```text
my-lan-box/llama-3.1-8b
```

An enabled custom provider with models also appears under **Providers**
(category **Custom**), in `GET /v1/models`, in `auto` ranking, and as a
step in combos (`fallback/...`). Editing the slug renames the model ids,
so update any combo or client that used the old prefix. Deleting the
provider removes its models everywhere; the upstream server is not
touched.

## Base URL rules

The URL is one you typed into your own panel, and pointing it at a
loopback or LAN server is the main use case, so private and loopback
hosts are allowed exactly as entered. Refused:

- schemes other than `https`/`http`, embedded usernames/passwords, query
  strings, and fragments;
- plain `http` to a public host (the API key would travel in clear
  text) — `http` is for localhost, private/LAN addresses, bare LAN
  names, and `.local`-style names;
- cloud metadata endpoints (`169.254.169.254` and friends), which are
  never a model provider.

Hostnames are not resolved before saving, so a public name that resolves
to a private address is your explicit choice — the same posture as
editing a catalog provider's base URL. Only add endpoints you trust: chat
calls send your prompts, and the saved key, to that server.

## API

The panel routes are also the API. They follow the panel safety model:
state-changing requests only from a loopback Host/Origin, and a panel
session when a panel password is set. Unknown JSON fields are rejected.

| Route | What it does |
| --- | --- |
| `GET /api/provider-nodes` | `{ "nodes": [ ... ] }` |
| `POST /api/provider-nodes` | Create. Body: `name`, `slug?`, `protocol?` (`openai` default), `baseUrl`, `apiKey?`, `models?`, `enabled?` (default on). Returns `201` with the node |
| `GET /api/provider-nodes/{id}` | One node |
| `PUT /api/provider-nodes/{id}` | Partial update; omitted fields keep their values. `apiKey` omitted keeps the saved key, `""` clears it |
| `DELETE /api/provider-nodes/{id}` | `204`; removes the provider and its models |
| `POST /api/provider-nodes/{id}/test` | Body `{ "model"?, "prompt"? }`. Returns `{ ok, latencyMs, model, reply }`, or `{ ok, latencyMs, upstreamModels, models }` when the node has no model yet. Upstream failures are `502` with the provider's message |
| `POST /api/provider-nodes/{id}/models/discover` | Returns `{ node, discovered, models, latencyMs }` after merging the upstream list |

A node object is
`{ id, name, slug, protocol, baseUrl, hasApiKey, apiKeyHint, models, enabled, createdAt, updatedAt }`.
The key itself is never in a response.
