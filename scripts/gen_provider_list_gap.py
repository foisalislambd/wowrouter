"""Add AI providers from foisalislambd/all-ai-provider-list that the catalog does not already have.

Reads the cloned list (default /tmp/all-ai-provider-list) and the Go catalog, then writes:

  apps/server/internal/catalog/list_gap_providers.go
  docs/provider-list-audit.md

Run from the repo root:

  python3 scripts/gen_provider_list_gap.py /tmp/all-ai-provider-list
"""

from __future__ import annotations

import json
import re
import ssl
import subprocess
import sys
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parents[1]
CATALOG = ROOT / "apps" / "server" / "internal" / "catalog"
GO_OUT = CATALOG / "list_gap_providers.go"
AUDIT_OUT = ROOT / "docs" / "provider-list-audit.md"

LOCAL_HOSTS = {"localhost", "127.0.0.1"}
VIDEO_PARTS = ("sora", "veo", "kling", "runway", "luma", "hailuo", "cogvideo", "mochi", "i2v", "t2v", "r2v", "video", "wan-", "wan/", "seedance")
IMAGE_PARTS = ("dall-e", "gpt-image", "flux", "stable-diffusion", "imagen", "sdxl", "ideogram", "recraft", "kandinsky", "kolors", "midjourney", "hidream", "qwen-image", "nano-banana", "t2i", "text2img")
AUDIO_PARTS = ("whisper", "tts", "transcri", "audio", "speech", "eleven")
EMBED_PARTS = ("embedding", "embed-", "rerank", "moderation")

# Listed as OpenAI-compatible, but the published route is not /chat/completions
# or the key uses a header this router does not send.
MANUAL_SKIP = {
    "cirrascale": "Chat is published at /apis/v2/chat, not /chat/completions, so the OpenAI chat executor would miss it.",
    "gcore": "The base URL is a per-deployment template (model-<deployment>-<project>-<account>), not one public endpoint.",
    "magnific": "Image calls use the x-magnific-api-key header on /v1/ai/mystic. That is not bearer chat or the OpenAI images route.",
    "shopaipro": "The published API is a Codex Responses gateway. WowRouter sends chat completions for every provider except Codex.",
}

SKIP_BY_CATEGORY = {
    "Image / Video": "Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers.",
    "Audio": "Speech API is not the OpenAI /audio/speech route this router calls.",
    "Search": "Search API is not one of the wired search providers.",
    "Embeddings": "Rerank or retrieval API is not the OpenAI /embeddings route.",
    "Specialized": "Component API (rerank, parse, or model-select). It does not serve chat on a wire protocol this router speaks.",
    "Gateway": "Does not serve model completions on OpenAI chat, Anthropic messages, or Gemini generateContent.",
    "Frontier": "Not OpenAI, Anthropic, or Gemini chat.",
    "Aggregator": "Not OpenAI, Anthropic, or Gemini chat.",
    "IaaS": "Not OpenAI, Anthropic, or Gemini chat.",
    "Sovereign / Cloud": "Not OpenAI, Anthropic, or Gemini chat.",
    "Local": "Local app without an OpenAI-compatible HTTP API.",
}


def norm(value: str) -> str:
    return re.sub(r"[^a-z0-9]+", "", (value or "").lower())


def host_of(raw: str) -> str:
    raw = (raw or "").strip()
    if not raw:
        return ""
    if "://" not in raw:
        raw = "https://" + raw
    host = (urlparse(raw).hostname or "").lower()
    if host.startswith("www."):
        host = host[4:]
    return host


def unesc(value: str) -> str:
    if "\\" not in value:
        return value
    return json.loads('"' + value + '"')


def load_catalog() -> dict[str, tuple[str, str]]:
    text = "\n".join(
        path.read_text(encoding="utf-8")
        for path in CATALOG.glob("*.go")
        if not path.name.endswith("_test.go") and path.name != "list_gap_providers.go"
    )
    found = re.findall(
        r'Slug:\s+"([^"]+)"[\s\S]{0,500}?DisplayName:\s+"((?:\\.|[^"\\])*)"[\s\S]{0,700}?DefaultBaseURL:\s+"((?:\\.|[^"\\])*)"',
        text,
    )
    catalog: dict[str, tuple[str, str]] = {}
    for slug, name, url in found:
        catalog[slug] = (unesc(name), unesc(url))
    return catalog


def usable_base(raw: str) -> str:
    raw = (raw or "").strip().rstrip("/")
    for suffix in ("/chat/completions", "/chat-completions"):
        if raw.endswith(suffix):
            raw = raw[: -len(suffix)].rstrip("/")
    if not raw or any(token in raw for token in ("${", "{", "}", "<", ">")):
        return ""
    parsed = urlparse(raw)
    host = parsed.hostname or ""
    if parsed.scheme == "https" and host:
        return raw
    if parsed.scheme == "http" and host in LOCAL_HOSTS:
        return raw
    return ""


def model_kind(model_id: str, category: str, protocol: str) -> str:
    if protocol == "ProtocolEmbedding":
        return "KindEmbedding"
    if protocol == "ProtocolSystemOne":
        return "KindDecision"
    lowered = model_id.lower()
    if any(part in lowered for part in VIDEO_PARTS):
        return "KindVideo"
    if any(part in lowered for part in IMAGE_PARTS):
        return "KindImage"
    if any(part in lowered for part in AUDIO_PARTS):
        return "KindAudio"
    if any(part in lowered for part in EMBED_PARTS):
        return "KindEmbedding"
    if category == "Image / Video":
        return "KindImage"
    if category == "Audio":
        return "KindAudio"
    if category == "Embeddings":
        return "KindEmbedding"
    return "KindChat"


def clean_models(entry: dict, provider: dict) -> list[str]:
    raw = (entry or {}).get("models") or provider.get("popular_models") or []
    kept: list[str] = []
    seen: set[str] = set()
    for model_id in raw:
        model_id = str(model_id).strip()
        if not model_id or " " in model_id or model_id.startswith("$") or len(model_id) > 120:
            continue
        if model_id in seen:
            continue
        seen.add(model_id)
        kept.append(model_id)
        if len(kept) == 6:
            break
    return kept


def auth_style(notes: str) -> str:
    lowered = notes.lower()
    if re.search(r"x-magnific-api-key|x-moondream-auth|cloud-ide-jwt", lowered):
        return "unsupported-header"
    if "x-api-key" in lowered and "bearer" not in lowered:
        return "x-api-key"
    if re.search(r"(auth(?:entication)? uses|send the key in|header)\s+x-api-key", lowered):
        return "x-api-key"
    return "bearer"


def protocol_for(provider: dict, base: str) -> tuple[str, str]:
    """Return (protocol const, skip reason). Empty skip reason means add."""
    slug = provider["slug"]
    notes = provider.get("notes") or ""
    category = provider.get("category") or "Other"
    if slug in MANUAL_SKIP:
        return "", MANUAL_SKIP[slug]
    if not base:
        if any(token in (provider.get("api_base_url") or "") for token in ("<", ">", "{", "}")):
            return "", "Base URL is a template, not a single public endpoint."
        return "", "No public https API base URL (or http on localhost)."
    openai = bool(provider.get("openai_compatible"))
    if not openai and re.search(r"anthropic messages", notes, re.I):
        return "ProtocolAnthropic", ""
    if not openai and re.search(r"post /systemone", notes, re.I):
        return "ProtocolSystemOne", ""
    if not openai:
        return "", SKIP_BY_CATEGORY.get(category, "No public model API this router can call.")
    if auth_style(notes) == "unsupported-header":
        return "", "The API key uses a custom header this router does not send."
    if category == "Embeddings" or slug in {"tei", "infinity-emb"}:
        return "ProtocolEmbedding", ""
    return "ProtocolOpenAIChat", ""


def go_string(value: str) -> str:
    value = value.replace("\u2014", " ").replace("\u2013", " ")
    value = re.sub(r"\s+", " ", value).strip()
    return json.dumps(value, ensure_ascii=False)


def summary_for(provider: dict, protocol: str, base: str, auth: str) -> str:
    website = (provider.get("website") or "").strip()
    notes = re.sub(r"\s+", " ", (provider.get("notes") or "").replace("\u2014", " ")).strip()
    if len(notes) > 180:
        notes = notes[:177].rstrip() + "..."
    if protocol == "ProtocolAnthropic":
        how = f"Paste an API key. Chat uses the Anthropic Messages API at {base}/messages."
    elif protocol == "ProtocolSystemOne":
        how = f"Paste an API key. Decisions use POST {base}/systemone with state and questions."
    elif protocol == "ProtocolEmbedding":
        how = f"Paste an API key. Embeddings use POST {base}/embeddings."
    elif host_of(base) in LOCAL_HOSTS:
        how = f"Local server. No API key. Start it, then use {base}."
    elif auth == "x-api-key":
        how = f"Paste an API key. It is sent as the x-api-key header. Chat uses {base}/chat/completions. Models: {base}/models."
    else:
        how = f"Paste an API key as a bearer token. Chat uses {base}/chat/completions. Models: {base}/models."
    if website:
        how += f" Sign up and docs: {website}."
    if notes:
        return f"{how} {notes}"
    return how


def plain(value: str) -> str:
    return re.sub(r"\s+", " ", (value or "").replace("|", "/")).strip()


def match_existing(provider: dict, catalog: dict[str, tuple[str, str]], slug_n: dict[str, str], name_n: dict[str, str], host_n: dict[str, str]) -> tuple[str, str] | None:
    slug = provider["slug"]
    if slug in catalog:
        return "slug", slug
    folded = norm(slug)
    if folded in slug_n:
        return "slug", slug_n[folded]
    name = norm(provider.get("name") or "")
    if len(name) >= 8 and name in name_n:
        other = name_n[name]
        return "name", other
    base_host = host_of(provider.get("api_base_url") or "")
    for alias in provider.get("aliases") or []:
        folded_alias = norm(alias)
        if folded_alias in slug_n and base_host and base_host == host_of(catalog[slug_n[folded_alias]][1]):
            return "alias", slug_n[folded_alias]
        if len(folded_alias) >= 8 and folded_alias in name_n:
            other = name_n[folded_alias]
            if base_host and base_host == host_of(catalog[other][1]):
                return "alias", other
    # The China coding plan shares a host with the token plan and uses /coding/v3.
    if provider["slug"] == "tencent-coding-plan":
        return None
    if base_host and base_host not in LOCAL_HOSTS and base_host in host_n:
        return "host", host_n[base_host]
    return None


def docs_url(provider: dict) -> str:
    notes = provider.get("notes") or ""
    found = re.findall(r"https://[^\s)>\"]+", notes)
    for url in found:
        if "docs" in url or "document" in url or "/api" in url:
            return url.rstrip(".,;")
    website = (provider.get("website") or "").strip()
    return website


def fetch(url: str, method: str = "GET", payload: bytes | None = None) -> tuple[int, str, str]:
    headers = {"User-Agent": "WowRouterCatalogAudit/1.0", "Accept": "application/json,text/html"}
    if payload is not None:
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(url, data=payload, headers=headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=12, context=ssl.create_default_context()) as response:
            body = response.read(12000)
            ctype = response.headers.get("Content-Type", "")
            return response.status, ctype, body.decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        body = exc.read(4000).decode("utf-8", "replace")
        return exc.code, exc.headers.get("Content-Type", "") if exc.headers else "", body
    except Exception as exc:
        return 0, "", str(exc)


def looks_like_api(status: int, ctype: str, body: str) -> bool:
    if status == 0:
        return False
    sample = body.lstrip()[:300].lower()
    if "text/html" in (ctype or "").lower() or sample.startswith(("<!doctype", "<html", "<")):
        return False
    if status in {200, 201, 400, 401, 402, 403, 405, 422, 429}:
        return True
    return status == 404 and (sample.startswith("{") or "application/json" in (ctype or "").lower())


def dead_network(status: int, body: str) -> bool:
    if status != 0:
        return False
    lowered = body.lower()
    return any(
        token in lowered
        for token in (
            "name or service not known",
            "nodename nor servname",
            "no address associated",
            "temporary failure in name resolution",
            "certificate verify failed",
            "hostname mismatch",
            "connection refused",
        )
    )


def probe_provider(provider: dict, base: str) -> dict:
    root = base.rstrip("/")
    status, ctype, body = fetch(root + "/models")
    checked = "models"
    if not looks_like_api(status, ctype, body) and not dead_network(status, body):
        chat_status, chat_type, chat_body = fetch(root + "/chat/completions", "POST", b"{}")
        if looks_like_api(chat_status, chat_type, chat_body) or dead_network(chat_status, chat_body):
            status, ctype, body = chat_status, chat_type, chat_body
            checked = "chat"
    site = docs_url(provider)
    docs_status, _, docs_body = (0, "", "")
    if site.startswith("http"):
        docs_status, _, docs_body = fetch(site)
    api_host = host_of(base)
    docs_hit = bool(api_host) and api_host in docs_body
    return {
        "models_status": status,
        "models_type": ctype.split(";")[0],
        "checked": checked,
        "models_api": looks_like_api(status, ctype, body),
        "models_error": body.replace("\n", " ")[:140] if status == 0 else "",
        "dead": dead_network(status, body),
        "docs_url": site,
        "docs_status": docs_status,
        "docs_hit": docs_hit,
    }


def evidence(probe: dict | None) -> str:
    if not probe:
        return "local server, not probed"
    label = "POST chat" if probe.get("checked") == "chat" else "GET models"
    parts = [f"{label} {probe['models_status'] or 'error'}"]
    if probe["models_api"]:
        parts.append("api-shaped")
    elif probe["dead"]:
        parts.append("dns or tls failed")
    if probe["docs_hit"]:
        parts.append("docs name the host")
    elif probe["docs_status"]:
        parts.append(f"docs http {probe['docs_status']}")
    return ", ".join(parts)


def confirmed(probe: dict | None, base: str) -> bool:
    if host_of(base) in LOCAL_HOSTS:
        return True
    if not probe:
        return False
    if probe["dead"]:
        return False
    return bool(probe["models_api"] or probe["docs_hit"])


def emit_go(added: list[dict]) -> None:
    lines = [
        "package catalog",
        "",
        "// Generated by scripts/gen_provider_list_gap.py from",
        "// https://github.com/foisalislambd/all-ai-provider-list.",
        "// Do not hand-edit. Regenerate after the source list changes.",
        "func listGapProviders() []Provider {",
        "\treturn []Provider{",
    ]
    xapi: list[str] = []
    for item in added:
        provider = item["provider"]
        lines.append("\t\t{")
        lines.append(f"\t\t\tSlug: {go_string(provider['slug'])},")
        lines.append(f"\t\t\tDisplayName: {go_string(provider['name'])},")
        lines.append(f"\t\t\tProtocol: {item['protocol']},")
        lines.append(f"\t\t\tDefaultBaseURL: {go_string(item['base'])},")
        lines.append(f"\t\t\tDocsURL: {go_string((provider.get('website') or '').strip())},")
        lines.append(f"\t\t\tSummary: {go_string(item['summary'])},")
        lines.append(f"\t\t\tCategory: {go_string(provider.get('category') or 'Other')},")
        if item["free"]:
            lines.append("\t\t\tFree: true,")
        if item["key_optional"]:
            lines.append("\t\t\tKeyOptional: true,")
        if item["auth"] == "x-api-key":
            xapi.append(provider["slug"])
        lines.append("\t\t\tModels: []Model{")
        for model_id in item["models"]:
            kind = model_kind(model_id, provider.get("category") or "", item["protocol"])
            lines.append("\t\t\t\t{")
            lines.append(f"\t\t\t\t\tUpstreamID: {go_string(model_id)},")
            lines.append(f"\t\t\t\t\tDisplayName: {go_string(model_id)},")
            lines.append(f"\t\t\t\t\tDescription: {go_string(provider['name'] + ' model')},")
            lines.append(f"\t\t\t\t\tKind: {kind},")
            lines.append("\t\t\t\t},")
        lines.append("\t\t\t},")
        lines.append("\t\t},")
    lines.append("\t}")
    lines.append("}")
    lines.append("")
    lines.append("// listGapXAPIKey providers reject a lone Authorization bearer header.")
    lines.append("var listGapXAPIKey = map[string]bool{")
    for slug in xapi:
        lines.append(f"\t{go_string(slug)}: true,")
    lines.append("}")
    lines.append("")
    GO_OUT.write_text("\n".join(lines), encoding="utf-8")


def emit_audit(source: Path, commit: str, rows: list[dict], totals: dict[str, int]) -> None:
    lines = [
        "# Provider list audit",
        "",
        f"Source: https://github.com/foisalislambd/all-ai-provider-list (`{commit}`).",
        "Each row is one entry in `data/providers.json`. Matching uses the slug, the display name, aliases, and the API host. Loopback addresses are not treated as the same provider.",
        "",
        "A missing entry is added only when its published base URL is a model API this router can call: OpenAI chat completions, Anthropic Messages, Gemini is not in this gap, OpenAI embeddings, or System One. The base URL, auth header, and models path come from that entry's `api_base_url`, `notes`, and `models.json`, then a no-key `GET /models` and the provider's own site are checked. A public host that does not resolve, or whose site and models URL both fail to show an API, is skipped.",
        "",
        "## Totals",
        "",
        f"- List total: {totals['total']}",
        f"- Already present: {totals['present']}",
        f"- Added: {totals['added']}",
        f"- Skipped: {totals['skipped']}",
        "",
        "## Already present",
        "",
        "| Slug | Name | Matched catalog slug | How |",
        "| --- | --- | --- | --- |",
    ]
    for row in rows:
        if row["status"] != "already present":
            continue
        lines.append(f"| `{row['slug']}` | {plain(row['name'])} | `{row['matched']}` | {row['how']} |")
    lines += [
        "",
        "## Added",
        "",
        "| Slug | Name | Protocol | Base URL | Check |",
        "| --- | --- | --- | --- | --- |",
    ]
    for row in rows:
        if row["status"] != "added":
            continue
        lines.append(
            f"| `{row['slug']}` | {plain(row['name'])} | {row['protocol']} | `{row['base']}` | {plain(row['evidence'])} |"
        )
    lines += [
        "",
        "## Skipped",
        "",
        "| Slug | Name | Reason |",
        "| --- | --- | --- |",
    ]
    for row in rows:
        if row["status"] != "skipped":
            continue
        lines.append(f"| `{row['slug']}` | {plain(row['name'])} | {plain(row['reason'])} |")
    lines += [
        "## Existing rows updated",
        "",
        "- `infinity` was an empty local stub with the same name as the Infinity embeddings server. Its base URL is now `http://localhost:7997/v1`, and embedding calls go to `/embeddings`. The list entry `infinity-emb` is that same server, so it was not added again.",
        "- `wayscloud` and `gcore` send the saved key as `x-api-key`, which is what their docs require. Gcore's base URL remains a per-deployment template; paste the host from the Gcore console.",
        "",
    ]
    AUDIT_OUT.write_text("\n".join(lines), encoding="utf-8")
    print(f"wrote {AUDIT_OUT} from {source}")


def main() -> None:
    source = Path(sys.argv[1] if len(sys.argv) > 1 else "/tmp/all-ai-provider-list")
    providers = json.loads((source / "data" / "providers.json").read_text(encoding="utf-8"))
    models_db = json.loads((source / "data" / "models.json").read_text(encoding="utf-8"))["providers"]
    commit = subprocess.check_output(["git", "-C", str(source), "rev-parse", "--short", "HEAD"], text=True).strip()
    catalog = load_catalog()
    slug_n = {norm(slug): slug for slug in catalog}
    name_n: dict[str, str] = {}
    host_n: dict[str, str] = {}
    for slug, (name, url) in catalog.items():
        folded = norm(name)
        if len(folded) >= 8:
            name_n.setdefault(folded, slug)
        host = host_of(url)
        if host and host not in LOCAL_HOSTS:
            host_n.setdefault(host, slug)

    pending: list[dict] = []
    rows: list[dict] = []
    for provider in providers:
        found = match_existing(provider, catalog, slug_n, name_n, host_n)
        if found:
            how, matched = found
            rows.append({
                "status": "already present",
                "slug": provider["slug"],
                "name": provider["name"],
                "matched": matched,
                "how": how,
            })
            continue
        base = usable_base(provider.get("api_base_url") or "")
        protocol, reason = protocol_for(provider, base)
        if reason:
            rows.append({"status": "skipped", "slug": provider["slug"], "name": provider["name"], "reason": reason})
            continue
        pending.append({"provider": provider, "base": base, "protocol": protocol})

    probes: dict[str, dict] = {}
    remote = [item for item in pending if host_of(item["base"]) not in LOCAL_HOSTS]
    print(f"probing {len(remote)} remote candidates", flush=True)
    with ThreadPoolExecutor(max_workers=16) as pool:
        futures = {pool.submit(probe_provider, item["provider"], item["base"]): item["provider"]["slug"] for item in remote}
        done = 0
        for future in as_completed(futures):
            slug = futures[future]
            probes[slug] = future.result()
            done += 1
            if done % 25 == 0:
                print(f"probed {done}/{len(remote)}", flush=True)

    added: list[dict] = []
    for item in pending:
        provider = item["provider"]
        probe = probes.get(provider["slug"])
        if not confirmed(probe, item["base"]):
            why = "Could not confirm a model API. "
            if probe and probe["dead"]:
                why += "The models host did not resolve or the TLS check failed."
            elif probe and not probe["models_api"] and not probe["docs_hit"]:
                why += f"GET /models was not an API response ({probe['models_status'] or 'error'}) and the provider site did not name that host."
            else:
                why += "No check was recorded."
            rows.append({"status": "skipped", "slug": provider["slug"], "name": provider["name"], "reason": why.strip()})
            continue
        notes = provider.get("notes") or ""
        auth = auth_style(notes)
        if auth == "unsupported-header":
            auth = "bearer"
        local = host_of(item["base"]) in LOCAL_HOSTS
        models = clean_models(models_db.get(provider["slug"], {}), provider)
        if not models and item["protocol"] == "ProtocolEmbedding":
            models = ["embed"]
        if not models and item["protocol"] == "ProtocolSystemOne":
            models = ["jev-latest"]
        record = {
            "provider": provider,
            "base": item["base"],
            "protocol": item["protocol"],
            "auth": auth if not local else "bearer",
            "models": models,
            "summary": summary_for(provider, item["protocol"], item["base"], auth),
            "free": local or bool(re.search(r"\bno[- ]auth\b|\bno key\b", notes, re.I)),
            "key_optional": local,
        }
        added.append(record)
        rows.append({
            "status": "added",
            "slug": provider["slug"],
            "name": provider["name"],
            "protocol": item["protocol"].removeprefix("Protocol"),
            "base": item["base"],
            "evidence": evidence(probe),
        })

    order = {"already present": 0, "added": 1, "skipped": 2}
    rows.sort(key=lambda row: (order[row["status"]], row["slug"]))
    added.sort(key=lambda item: item["provider"]["slug"])
    emit_go(added)
    totals = {
        "total": len(providers),
        "present": sum(1 for row in rows if row["status"] == "already present"),
        "added": sum(1 for row in rows if row["status"] == "added"),
        "skipped": sum(1 for row in rows if row["status"] == "skipped"),
    }
    emit_audit(source, commit, rows, totals)
    print(totals)
    print("x-api-key", [item["provider"]["slug"] for item in added if item["auth"] == "x-api-key"])


if __name__ == "__main__":
    main()
