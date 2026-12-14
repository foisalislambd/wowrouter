#!/usr/bin/env node

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const readline = require("node:readline");

const root = path.resolve(__dirname, "..");

// Coding tools the server can configure (internal/clientsetup). The server
// list from GET /api/clients/setup is authoritative at runtime.
const SETUP_TOOLS = ["claude", "opencode", "codex"];

const COMMANDS = [
  "start", "stop", "status", "health", "models", "providers", "keys",
  "combos", "strategies", "activity", "webhooks", "cache", "quota",
  "settings", "compression", "chat", "embeddings",
  "setup", ...SETUP_TOOLS.map((tool) => `setup-${tool}`),
  "backup", "restore", "sync", "tunnel", "doctor", "update", "serve",
  "repl", "eval", "simulate", "oauth", "resilience", "translator",
];

// Multi-model strategies (fusion/pipeline/jev) run more than one model per
// request; the rest order a combo's models for fallback.
const STRATEGIES = [
  "priority", "round-robin", "weighted", "cost", "cost-optimized",
  "least-used", "fill-first", "headroom", "reset-window", "reset-aware",
  "expiry-first", "quota-weighted", "quota-share", "p2c", "random",
  "strict-random", "context-optimized", "context-relay", "cache-optimized",
  "lkgp", "latency", "fusion", "pipeline", "jev", "judge",
];

const VALUE_FLAGS = {
  "--addr": "addr", "--data": "data", "--key": "key", "--model": "model",
  "--message": "message", "--mode": "mode", "--name": "name", "--url": "url",
  "--secret": "secret", "--query": "query", "--limit": "limit",
  "--models": "models", "--strategy": "strategy", "--budget": "budget",
  "--password": "password", "--compression": "compression",
  "--cache-ttl": "cacheTtl", "--weights": "weights", "--base-url": "baseUrl",
  "--api-key": "apiKey", "--status": "statusFilter", "--rate": "rate",
  "--file": "file", "--tool": "tool", "--timeout": "timeout",
  "--from": "from", "--to": "to", "--client-id": "clientId",
  "--provider": "provider", "--expect": "expect", "--rpm": "rpm",
  "--chaos-fail": "chaosFail", "--chaos-delay": "chaosDelay",
  "--upstream-proxy": "upstreamProxy",
  "--scopes": "scopes", "--providers": "providers",
  "--tpm": "tpm", "--expires": "expires", "--template": "template",
  "--passphrase": "passphrase", "--out": "out",
};

function parseArgs(argv) {
  const out = {
    command: "start",
    subcommand: "",
    positional: [],
    addr: "127.0.0.1:8787",
    data: "",
    open: true,
    detach: false,
    help: false,
    json: false,
    key: "",
    model: "auto",
    message: "",
    mode: "headroom",
    name: "",
    url: "",
    secret: "",
    query: "",
    limit: "",
    models: "",
    strategy: "",
    budget: "",
    password: "",
    compression: "",
    cacheTtl: "",
    weights: "",
    baseUrl: "",
    apiKey: "",
    statusFilter: "",
    rate: "",
    file: "",
    tool: "",
    timeout: "",
    from: "",
    to: "",
    clientId: "",
    provider: "",
    expect: "",
    rpm: "",
    chaosFail: "",
    chaosDelay: "",
    upstreamProxy: "",
    scopes: "", providers: "", tpm: "", expires: "", template: "",
    passphrase: "",
    out: "",
    allowRemote: false,
    yes: false,
    openExplicit: false,
    restore: false,
    local: false,
    cache: undefined,
    memory: undefined,
    enabled: undefined,
    chaos: undefined,
  };
  const args = argv.slice();
  if (args[0] && !args[0].startsWith("-")) out.command = args.shift();
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === "--help" || arg === "-h") out.help = true;
    else if (arg === "--json") out.json = true;
    else if (arg === "--no-open") out.open = false;
    else if (arg === "--detach") out.detach = true;
    else if (arg === "--allow-remote") out.allowRemote = true;
    else if (arg === "--cache") out.cache = true;
    else if (arg === "--no-cache") out.cache = false;
    else if (arg === "--memory") out.memory = true;
    else if (arg === "--no-memory") out.memory = false;
    else if (arg === "--enabled") out.enabled = true;
    else if (arg === "--disabled") out.enabled = false;
    else if (arg === "--yes" || arg === "-y") out.yes = true;
    else if (arg === "--restore") out.restore = true;
    else if (arg === "--local") out.local = true;
    else if (arg === "--open") { out.open = true; out.openExplicit = true; }
    else if (arg === "--chaos") out.chaos = true;
    else if (arg === "--no-chaos") out.chaos = false;
    else if (VALUE_FLAGS[arg]) {
      const value = args[(i += 1)];
      if (value === undefined) throw new Error(`${arg} needs a value`);
      out[VALUE_FLAGS[arg]] = value;
    } else if (arg.startsWith("-")) throw new Error(`Unknown argument: ${arg}`);
    else if (!out.subcommand) out.subcommand = arg;
    else out.positional.push(arg);
  }
  if (!COMMANDS.includes(out.command)) throw new Error(`Unknown command: ${out.command}`);
  if (!out.addr || out.addr.startsWith("-")) throw new Error("--addr needs a host:port value");
  if (out.data.startsWith("-")) throw new Error("--data needs a directory");
  return out;
}

function urls(addr) {
  const panel = `http://${addr}`;
  return { panel, api: `${panel}/v1` };
}

function binaryPath() {
  const name = process.platform === "win32" ? "wowrouter.exe" : "wowrouter";
  const candidate = path.join(root, "vendor", `${process.platform}-${process.arch}`, name);
  return fs.existsSync(candidate) ? candidate : "";
}

async function probe(addr) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 2500);
  try {
    const res = await fetch(`http://${addr}/health`, { signal: ctrl.signal });
    const body = await res.json();
    return res.ok && (body.service === "wowrouter" || body.service === "airoute");
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
}

function emit(opts, data, human) {
  if (opts.json) console.log(JSON.stringify(data, null, 2));
  else if (human !== undefined) console.log(human);
  else console.log(typeof data === "string" ? data : JSON.stringify(data, null, 2));
}

function printUrls(opts, already) {
  const link = urls(opts.addr);
  emit(opts, { running: true, alreadyRunning: !!already, panel: link.panel, baseUrl: link.api },
    `${already ? "WowRouter is already running.\n" : ""}Panel    ${link.panel}\nBase URL ${link.api}`);
}

function openPanel(panel) {
  if (process.platform === "win32") {
    spawn("cmd", ["/c", "start", "", panel], { detached: true, stdio: "ignore", windowsHide: true }).unref();
    return;
  }
  const command = process.platform === "darwin" ? "open" : "xdg-open";
  spawn(command, [panel], { detached: true, stdio: "ignore" }).unref();
}

const HELP_LINES = [
  "wowrouter starts the local router and opens its web panel. airoute is the same command.",
  "Every command accepts --json. Panel commands accept --password or WOWROUTER_PANEL_PASSWORD when the panel password is on.",
  "",
  "  wowrouter [--detach] [--no-open] [--addr HOST:PORT] [--data DIR] [--allow-remote]",
  "      --allow-remote with a non-loopback --addr (e.g. 0.0.0.0:8787) needs a panel password + router key.",
  "  wowrouter status | stop | health [--json]",
  "  wowrouter models --key ROUTER_KEY",
  "  wowrouter providers [list|get SLUG|enable SLUG|disable SLUG|test SLUG|update SLUG --base-url URL --api-key KEY] [--query Q] [--limit N]",
  "  wowrouter keys [list|create --name NAME [--budget USD] [--scopes chat,models] [--models a,b] [--providers a,b] [--rpm N] [--tpm N] [--expires RFC3339] [--template ID]|update ID [same flags]|delete ID]",
  "  wowrouter keys templates [list|create --name NAME [policy flags]|delete ID]",
  "  wowrouter combos [list|get NAME|create --name NAME --models a,b --strategy STRATEGY|delete ID]",
  "  wowrouter strategies",
  "  wowrouter activity [search --query Q [--status S] [--limit N]|export [--limit N]|clear]",
  "  wowrouter webhooks [list|create --url URL [--secret S]|delete ID]",
  "  wowrouter cache [stats|clear]",
  "  wowrouter quota",
  "  wowrouter settings [get|set --compression MODE [--cache|--no-cache] [--cache-ttl N] [--memory|--no-memory]]",
  "  wowrouter compression [preview --message TEXT --mode MODE|status|download --mode llmlingua]",
  "  wowrouter backup [list|create|restore ID --yes|delete ID|download ID [--out FILE]|upload --file FILE]",
  "  wowrouter chat --key ROUTER_KEY --model auto --message \"hello\"",
  "  wowrouter embeddings --key ROUTER_KEY --model MODEL --message \"text\"",
  "  wowrouter serve [--detach] [--addr HOST:PORT] [--data DIR] [--allow-remote]   (headless start, no panel tab)",
  "  wowrouter setup [claude|opencode|codex]   (list coding-tool configs the server can write)",
  "  wowrouter setup-claude|setup-opencode|setup-codex --key ROUTER_KEY [--yes] [--restore --yes]",
  "      Without --yes it only prints the plan (file + change summary); --yes applies via the server.",
  "  wowrouter restore --file PATH [--yes]   (re-create config from a config-backup file via API; new key secrets are printed)",
  "  wowrouter sync [export --passphrase PASS --file bundle.json|import --passphrase PASS --file bundle.json]",
  "  wowrouter tunnel [status|start cloudflared|tailscale|ngrok|stop PROVIDER]   (server-managed)",
  "  wowrouter doctor   (ok/warn/fail checks: server, providers, keys, panel, binary, data, tunnels)",
  "  wowrouter update [--yes]   (check npm for a newer wowrouter; --yes runs npm install -g)",
  "  wowrouter repl --key ROUTER_KEY [--model MODEL]   (/exit /model NAME /clear; --json = JSON lines)",
  "  wowrouter eval --key ROUTER_KEY [--model MODEL] [--file cases.jsonl]   (exit 1 on failures)",
  "  wowrouter simulate --model MODEL|COMBO   (client-side routing estimate; no server endpoint)",
  "  wowrouter oauth [list|start SLUG] [--client-id ID] [--timeout SECONDS]   (device sign-in + poll)",
  "  wowrouter resilience [status|set --rpm N --chaos|--no-chaos --chaos-fail PCT --chaos-delay MS --upstream-proxy URL]",
  "  wowrouter translator --from openai --to anthropic (--message TEXT | --file body.json) [--local]",
  "",
  "Cursor and other OpenAI clients use the printed base URL.",
  "Web-login providers are hidden: calling a site's signed-in page from this router can violate that site's terms.",
];

function help(opts) {
  emit(opts, { commands: COMMANDS, strategies: STRATEGIES, usage: HELP_LINES }, HELP_LINES.join("\n"));
}

async function stop(opts) {
  if (!(await probe(opts.addr))) {
    emit(opts, { running: false, stopped: false }, "WowRouter is not running.");
    return;
  }
  const res = await fetch(`http://${opts.addr}/api/shutdown`, { method: "POST" });
  if (res.status === 204) {
    emit(opts, { running: false, stopped: true }, "WowRouter stopped.");
    return;
  }
  if (res.status === 404) {
    throw new Error("This WowRouter is already running, but it cannot be stopped from npm. Quit it from the tray icon.");
  }
  throw new Error(`Could not stop WowRouter (HTTP ${res.status}).`);
}

async function start(opts) {
  if (await probe(opts.addr)) {
    printUrls(opts, true);
    if (opts.open) openPanel(urls(opts.addr).panel);
    return;
  }
  const bin = binaryPath();
  if (!bin) {
    throw new Error(`No WowRouter program is packaged for ${process.platform}-${process.arch}.`);
  }
  const panel = path.join(root, "panel");
  if (!fs.existsSync(path.join(panel, "index.html"))) {
    throw new Error("The web panel is missing from this install.");
  }
  const args = ["-addr", opts.addr, "-web", panel];
  if (opts.allowRemote) args.push("-allow-remote");
  if (opts.data) args.push("-data", opts.data);
  const child = spawn(bin, args, {
    detached: opts.detach,
    stdio: opts.detach ? "ignore" : "inherit",
    windowsHide: true,
  });
  const started = await Promise.race([
    waitReady(opts.addr).then((ok) => (ok ? "ready" : "timeout")),
    new Promise((resolve) => child.once("exit", () => resolve("exit"))),
  ]);
  if (started !== "ready") {
    if (child.exitCode == null) child.kill();
    throw new Error("WowRouter did not start.");
  }
  printUrls(opts, false);
  if (opts.open) openPanel(urls(opts.addr).panel);
  if (opts.detach) {
    child.unref();
    return;
  }
  await new Promise((resolve, reject) => {
    child.on("exit", (code) => {
      if (code) reject(new Error(`WowRouter exited with code ${code}.`));
      else resolve();
    });
  });
}

function waitReady(addr) {
  const deadline = Date.now() + 8000;
  return new Promise((resolve) => {
    const tick = async () => {
      if (await probe(addr)) {
        resolve(true);
        return;
      }
      if (Date.now() > deadline) {
        resolve(false);
        return;
      }
      setTimeout(tick, 150);
    };
    tick();
  });
}

// panelHeaders signs in with the panel password (--password or
// WOWROUTER_PANEL_PASSWORD) when one is supplied and returns auth headers.
async function panelHeaders(opts, requestPath) {
  const headers = {};
  if (opts.key) headers.Authorization = `Bearer ${opts.key}`;
  const password = opts.password || process.env.WOWROUTER_PANEL_PASSWORD || "";
  if (password && requestPath.startsWith("/api/")) {
    const login = await fetch(`http://${opts.addr}/api/session`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ password }),
    });
    const cookie = login.headers.get("set-cookie");
    if (cookie) headers.Cookie = cookie.split(";")[0];
  }
  return headers;
}

// api calls the local panel/gateway API. Panel-password sessions are handled
// by signing in once when a password is supplied.
async function api(opts, method, requestPath, body) {
  const base = `http://${opts.addr}`;
  const headers = { "Content-Type": "application/json", ...(await panelHeaders(opts, requestPath)) };
  const timeoutSec = Number(opts.timeout);
  const res = await fetch(`${base}${requestPath}`, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
    signal: timeoutSec > 0 ? AbortSignal.timeout(timeoutSec * 1000) : undefined,
  });
  const text = await res.text();
  let data = text;
  try { data = JSON.parse(text); } catch { /* CSV/plain text stays a string */ }
  if (!res.ok) {
    const message = (data && data.error && (data.error.message || data.error)) || text || `HTTP ${res.status}`;
    throw new Error(`${method} ${requestPath} failed (${res.status}): ${message}`);
  }
  return data;
}

function needArg(opts, what) {
  const value = opts.positional[0] || "";
  if (!value) throw new Error(`${opts.command} ${opts.subcommand} needs ${what}`);
  return value;
}

// ---- CLI parity commands -------------------------------------------------
// Server endpoints used where they exist (client setup, guards, translate,
// OAuth device). Backup/sync/tunnel are server-backed (see their cases in
// clientCommand); simulate and config-file restore are client-side and say so.

function packageVersion() {
  try {
    return JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8")).version || "unknown";
  } catch {
    return "unknown";
  }
}

function compareVersions(a, b) {
  const parts = (v) => String(v).replace(/^v/, "").split("-")[0].split(".").map((n) => Number(n) || 0);
  const pa = parts(a);
  const pb = parts(b);
  for (let i = 0; i < Math.max(pa.length, pb.length); i += 1) {
    if ((pa[i] || 0) !== (pb[i] || 0)) return (pa[i] || 0) < (pb[i] || 0) ? -1 : 1;
  }
  return 0;
}

async function checkUpdate(fetchFn, current) {
  const url = process.env.WOWROUTER_REGISTRY_URL || "https://registry.npmjs.org/wowrouter/latest";
  let res;
  try {
    res = await fetchFn(url, { headers: { Accept: "application/json" } });
  } catch (err) {
    throw new Error(`Could not reach the npm registry (${url}): ${err.message}`);
  }
  if (!res.ok) throw new Error(`npm registry check failed (HTTP ${res.status}) for ${url}`);
  const data = await res.json();
  const latest = data.version || "";
  if (!latest) throw new Error("npm registry response had no version field.");
  return {
    current, latest,
    updateAvailable: compareVersions(current, latest) < 0,
    command: "npm install -g wowrouter@latest",
  };
}

async function updateCommand(opts) {
  const info = await checkUpdate(fetch, packageVersion());
  if (!info.updateAvailable) {
    emit(opts, info, `wowrouter ${info.current} is the latest published version.`);
    return;
  }
  if (!opts.yes) {
    emit(opts, info, `wowrouter ${info.latest} is available (installed ${info.current}).\nUpgrade with: ${info.command}\n(or re-run: wowrouter update --yes)`);
    return;
  }
  emit(opts, { ...info, installing: true }, `Installing wowrouter ${info.latest} via npm...`);
  const npm = process.platform === "win32" ? "npm.cmd" : "npm";
  const code = await new Promise((resolve, reject) => {
    const child = spawn(npm, ["install", "-g", "wowrouter@latest"], { stdio: "inherit" });
    child.on("error", reject);
    child.on("exit", resolve);
  });
  if (code) throw new Error(`npm install -g wowrouter@latest exited with code ${code}.`);
  emit(opts, { ...info, installed: true }, `wowrouter ${info.latest} installed. Restart it with: wowrouter stop && wowrouter`);
}

function findBinary(name, env = process.env, platform = process.platform) {
  const exts = platform === "win32" ? [".exe", ".cmd", ".bat", ""] : [""];
  for (const dir of String(env.PATH || "").split(path.delimiter).filter(Boolean)) {
    for (const ext of exts) {
      const candidate = path.join(dir, name + ext);
      try {
        fs.accessSync(candidate, fs.constants.X_OK);
        return candidate;
      } catch { /* keep looking */ }
    }
  }
  return "";
}

const TUNNELS = {
  cloudflared: {
    install: "https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/",
    args: (addr) => ["tunnel", "--url", `http://${addr}`],
    urlPattern: /https:\/\/[a-z0-9-]+\.trycloudflare\.com/i,
  },
  ngrok: {
    install: "https://ngrok.com/download",
    args: (addr) => ["http", addr.split(":").pop()],
    urlPattern: /https:\/\/[a-z0-9-]+\.ngrok(?:-free)?\.(?:app|io)/i,
  },
  tailscale: {
    install: "https://tailscale.com/download",
    args: (addr) => ["funnel", addr.split(":").pop()],
    urlPattern: /https:\/\/[a-z0-9-]+\.[a-z0-9-]+\.ts\.net/i,
  },
};

function extractTunnelUrl(tool, text) {
  const match = String(text).match(TUNNELS[tool].urlPattern);
  return match ? match[0] : "";
}

// buildBackup shapes raw panel-API responses into the export file. Secrets
// (provider API keys, router-key secrets, webhook secrets, custom headers,
// which can carry credentials) are never included; restore therefore
// re-creates structure and the user re-enters secrets.
function buildBackup(raw, addr) {
  const providers = (raw.providers || [])
    .filter((p) => p.enabled || p.hasApiKey || p.accountCount > 0)
    .map((p) => ({
      slug: p.slug, enabled: !!p.enabled, baseUrl: p.baseUrl || "",
      accountStrategy: p.accountStrategy || "", hasApiKey: !!p.hasApiKey,
    }));
  return {
    kind: "wowrouter-config-backup",
    version: 1,
    exportedAt: new Date().toISOString(),
    addr,
    secretsExcluded: true,
    notes: [
      "Client-side config export via the panel APIs; this is not a database snapshot (see: wowrouter backup).",
      "Provider API keys, router-key secrets, webhook secrets and custom headers are excluded. Restore re-creates keys with NEW secrets (printed) and providers without keys.",
      "Only configured providers (enabled, key saved, or accounts) are exported, not the whole catalog.",
    ],
    providers,
    keys: (raw.keys || []).map((k) => ({ name: k.name, prefix: k.prefix || "", monthlyBudgetUsd: k.monthlyBudgetUsd ?? null })),
    combos: (raw.combos || []).map((c) => ({
      name: c.name, models: c.models || [], strategy: c.strategy || "priority",
      weights: c.weights || [], config: c.config || undefined,
    })),
    settings: { features: (raw.settings && raw.settings.features) || {}, guards: raw.guards || {} },
    webhooks: (raw.webhooks || []).map((h) => ({ url: h.url, enabled: h.enabled !== false })),
  };
}

async function collectBackup(opts, apiFn = api) {
  const providers = [];
  for (let offset = 0; ; offset += 500) {
    const page = await apiFn(opts, "GET", `/api/providers?limit=500&offset=${offset}`);
    providers.push(...(page.providers || []));
    if (!page.total || providers.length >= page.total || !(page.providers || []).length) break;
  }
  const [keys, combos, settings, guards, webhooks] = await Promise.all([
    apiFn(opts, "GET", "/api/keys"),
    apiFn(opts, "GET", "/api/fallbacks"),
    apiFn(opts, "GET", "/api/settings"),
    apiFn(opts, "GET", "/api/guards"),
    apiFn(opts, "GET", "/api/webhooks"),
  ]);
  return buildBackup({
    providers, keys: keys.keys, combos: combos.fallbacks, settings, guards, webhooks: webhooks.webhooks,
  }, opts.addr);
}

function backupCounts(backup) {
  return {
    providers: backup.providers.length, keys: backup.keys.length,
    combos: backup.combos.length, webhooks: backup.webhooks.length,
  };
}

function parseBackup(text, source) {
  let data;
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error(`${source} is not valid JSON.`);
  }
  if (!data || data.kind !== "wowrouter-config-backup") {
    throw new Error(`${source} is not a wowrouter config backup (missing kind: "wowrouter-config-backup"). Database snapshots use: wowrouter backup restore ID --yes`);
  }
  for (const field of ["providers", "keys", "combos", "webhooks"]) {
    if (!Array.isArray(data[field])) data[field] = [];
  }
  if (!data.settings || typeof data.settings !== "object") data.settings = {};
  return data;
}

async function applyBackup(opts, backup, apiFn = api) {
  const results = { providers: [], combos: [], webhooks: [], keys: [], settings: [], errors: [] };
  const attempt = async (bucket, label, fn) => {
    try {
      results[bucket].push(await fn());
    } catch (err) {
      results.errors.push(`${label}: ${err.message}`);
    }
  };
  for (const p of backup.providers) {
    await attempt("providers", `provider ${p.slug}`, async () => {
      const body = { enabled: !!p.enabled };
      if (p.baseUrl) body.baseUrl = p.baseUrl;
      if (p.accountStrategy) body.accountStrategy = p.accountStrategy;
      await apiFn(opts, "PUT", `/api/providers/${encodeURIComponent(p.slug)}`, body);
      return { slug: p.slug, enabled: !!p.enabled, needsApiKey: !!p.hasApiKey };
    });
  }
  for (const combo of backup.combos) {
    await attempt("combos", `combo ${combo.name}`, async () => {
      const body = { name: combo.name, models: combo.models, strategy: combo.strategy };
      if (combo.weights && combo.weights.length) body.weights = combo.weights;
      if (combo.config) body.config = combo.config;
      await apiFn(opts, "POST", "/api/fallbacks", body);
      return { name: combo.name };
    });
  }
  const existingHooks = await apiFn(opts, "GET", "/api/webhooks").catch(() => ({ webhooks: [] }));
  const hookUrls = new Set((existingHooks.webhooks || []).map((h) => h.url));
  for (const hook of backup.webhooks) {
    if (hookUrls.has(hook.url)) {
      results.webhooks.push({ url: hook.url, skipped: "already exists" });
      continue;
    }
    await attempt("webhooks", `webhook ${hook.url}`, async () => {
      await apiFn(opts, "POST", "/api/webhooks", { url: hook.url, secret: "" });
      return { url: hook.url, note: "created without a secret; set one in the panel if needed" };
    });
  }
  if (backup.settings.features && Object.keys(backup.settings.features).length) {
    await attempt("settings", "settings features", async () => {
      await apiFn(opts, "PUT", "/api/settings/features", backup.settings.features);
      return "features";
    });
  }
  if (backup.settings.guards && Object.keys(backup.settings.guards).length) {
    await attempt("settings", "guards", async () => {
      await apiFn(opts, "PUT", "/api/guards", backup.settings.guards);
      return "guards";
    });
  }
  results.settings = results.settings.filter(Boolean);
  for (const key of backup.keys) {
    await attempt("keys", `key ${key.name}`, async () => {
      const body = { name: key.name || "restored" };
      if (key.monthlyBudgetUsd != null) body.monthlyBudgetUsd = key.monthlyBudgetUsd;
      const created = await apiFn(opts, "POST", "/api/keys", body);
      return { name: body.name, id: created.id, secret: created.secret, note: "new secret; the old one was not in the backup" };
    });
  }
  return results;
}

function restorePlan(opts, backup, source) {
  const counts = backupCounts(backup);
  emit(opts, { applied: false, source, counts, secretsExcluded: true, hint: "Re-run with --yes to apply." },
    `Restore plan from ${source}: ${counts.providers} providers, ${counts.combos} combos, ${counts.webhooks} webhooks, ${counts.keys} keys (new secrets will be created and printed).\nNothing applied yet. Re-run with --yes to apply.`);
}

async function restoreFrom(opts, backup, source) {
  if (!opts.yes) {
    restorePlan(opts, backup, source);
    return;
  }
  const results = await applyBackup(opts, backup);
  const lines = [
    `Restored from ${source}: ${results.providers.length} providers, ${results.combos.length} combos, ${results.webhooks.length} webhooks, ${results.keys.length} keys.`,
    ...results.keys.map((k) => `new key ${k.name}: ${k.secret}`),
    ...results.providers.filter((p) => p.needsApiKey).map((p) => `provider ${p.slug}: re-enter its API key in the panel (secrets are not in backups)`),
    ...results.errors.map((e) => `ERROR ${e}`),
  ];
  emit(opts, { applied: true, source, ...results }, lines.join("\n"));
  if (results.errors.length) process.exitCode = 1;
}

async function setupCommand(opts) {
  const data = await api(opts, "GET", "/api/clients/setup");
  const clients = data.clients || [];
  let tool = opts.tool || "";
  if (opts.command.startsWith("setup-")) tool = opts.command.slice("setup-".length);
  else if (opts.subcommand && opts.subcommand !== "list") tool = opts.subcommand;
  if (!tool) {
    emit(opts, data, clients.map((c) => `${c.id}\t${c.name}\t${c.exists ? "exists" : "new"}\t${c.path}\n  ${c.summary}`).join("\n")
      + "\nApply one with: wowrouter setup-<tool> --key ROUTER_KEY --yes");
    return;
  }
  const target = clients.find((c) => c.id === tool);
  if (!target) {
    throw new Error(`Unknown setup tool: ${tool}. The server supports: ${clients.map((c) => c.id).join(", ") || SETUP_TOOLS.join(", ")}`);
  }
  const action = opts.restore ? "restore" : "setup";
  const plan = {
    tool, action, path: target.path, exists: !!target.exists, summary: target.summary,
    willWrite: opts.restore
      ? `Replace ${target.path} with the newest server-side backup for ${tool}.`
      : `${target.summary} File: ${target.path}${target.exists ? " (existing file is backed up by the server first)" : ""}.`,
  };
  if (!opts.yes) {
    emit(opts, { applied: false, ...plan, hint: `Re-run with --yes to apply: wowrouter setup-${tool}${opts.restore ? " --restore" : " --key ROUTER_KEY"} --yes` },
      `Plan (${action} ${tool}): ${plan.willWrite}\nNothing written yet. Re-run with --yes to apply.`);
    return;
  }
  if (opts.restore) {
    const result = await api(opts, "POST", "/api/clients/setup/restore", { client: tool, confirm: true });
    emit(opts, { applied: true, ...plan, result }, `Restored ${result.path} from backup ${result.backup}.`);
    return;
  }
  if (!opts.key) throw new Error(`setup-${tool} needs --key ROUTER_KEY (the router key written into the ${tool} config).`);
  const result = await api(opts, "POST", "/api/clients/setup", { client: tool, routerKey: opts.key, confirm: true });
  emit(opts, { applied: true, ...plan, result },
    `Configured ${tool}: wrote ${result.path}${result.backup ? ` (previous file backed up to ${result.backup})` : ""}.\n${target.summary}`);
}

function doctorChecks(input) {
  const checks = [];
  const add = (name, status, detail) => checks.push({ name, status, detail });
  add("cli-version", "ok", `wowrouter CLI ${input.version} (node ${input.nodeVersion})`);
  add("packaged-binary", input.binary ? "ok" : "fail",
    input.binary || `no server binary packaged for ${input.platform}-${input.arch}; start/serve cannot launch the server from this install`);
  add("panel-files", input.panel ? "ok" : "fail", input.panel ? "panel index.html present" : "panel/index.html missing from this install");
  add("server-running", input.running ? "ok" : "fail",
    input.running ? `answering at http://${input.addr}` : `not answering at http://${input.addr}; run: wowrouter`);
  if (input.running && input.health) {
    add("health", "ok", `uptime ${input.health.uptimeSec}s, ${input.health.providers} providers, ${input.health.activeModels} active models, ${input.health.keys} keys`);
    add("providers-enabled", input.enabledProviders > 0 ? "ok" : "warn",
      input.enabledProviders > 0 ? `${input.enabledProviders} enabled` : "none enabled; enable one in the panel or: wowrouter providers enable SLUG");
    add("router-keys", input.health.keys > 0 ? "ok" : "warn",
      input.health.keys > 0 ? `${input.health.keys} key(s)` : "no router keys; create one: wowrouter keys create --name cli");
    add("data-dir", input.health.dataDir ? "ok" : "warn", input.health.dataDir || "server did not report a data dir");
  } else if (input.running) {
    add("health", "warn", `health detail unavailable: ${input.healthError || "unknown error"} (panel password? pass --password)`);
  }
  if (input.running) {
    add("panel-password", input.session && input.session.authRequired ? "ok" : "warn",
      input.session && input.session.authRequired
        ? "set (required before tunnels/remote use)"
        : "not set; set one in Settings before tunnels or remote use");
    add("compression", input.compression ? "ok" : "warn",
      input.compression
        ? (input.compression.modes || []).map((m) => `${m.mode}:${m.ready ? "ready" : "not-ready"}`).join(" ") || "status reported"
        : `status unavailable: ${input.compressionError || "unknown error"}`);
  }
  const tunnels = Object.entries(input.tunnelBinaries || {}).filter(([, v]) => v).map(([k]) => k);
  add("tunnel-binaries", tunnels.length ? "ok" : "warn",
    tunnels.length ? `installed: ${tunnels.join(", ")}` : "none of cloudflared/tailscale/ngrok on PATH (only needed for: wowrouter tunnel)");
  return checks;
}

async function doctorCommand(opts) {
  const running = await probe(opts.addr);
  const input = {
    version: packageVersion(), nodeVersion: process.version,
    binary: binaryPath(), panel: fs.existsSync(path.join(root, "panel", "index.html")),
    platform: process.platform, arch: process.arch, addr: opts.addr, running,
    tunnelBinaries: Object.fromEntries(Object.keys(TUNNELS).map((name) => [name, findBinary(name) || null])),
  };
  if (running) {
    try {
      input.health = await api(opts, "GET", "/api/health/detail");
      const providers = await api(opts, "GET", "/api/providers?limit=1000");
      input.enabledProviders = (providers.providers || []).filter((p) => p.enabled).length;
    } catch (err) {
      input.healthError = err.message;
    }
    try { input.session = await api(opts, "GET", "/api/session"); } catch { input.session = null; }
    try {
      input.compression = await api(opts, "GET", "/api/compression/status");
    } catch (err) {
      input.compressionError = err.message;
    }
  }
  const checks = doctorChecks(input);
  const summary = {
    ok: checks.filter((c) => c.status === "ok").length,
    warn: checks.filter((c) => c.status === "warn").length,
    fail: checks.filter((c) => c.status === "fail").length,
  };
  emit(opts, { checks, summary }, checks.map((c) => `${c.status.padEnd(4)} ${c.name}: ${c.detail}`).join("\n"));
  if (summary.fail) process.exitCode = 1;
}

function textOfContent(content) {
  if (typeof content === "string") return content;
  if (Array.isArray(content)) {
    return content.map((part) => (typeof part === "string" ? part : part.text || "")).join("");
  }
  return "";
}

// Local OpenAI <-> Anthropic shape conversion. The server endpoint
// (POST /api/translate) is preferred when the server is running; this is the
// offline fallback and is labelled as such.
function translateLocal(direction, body) {
  if (!body || typeof body !== "object") throw new Error("translator input must be a JSON object.");
  if (direction === "openai-to-anthropic") {
    if (Array.isArray(body.choices)) {
      const choice = body.choices[0] || {};
      return {
        id: body.id || "", type: "message", role: "assistant", model: body.model || "",
        content: [{ type: "text", text: textOfContent(choice.message && choice.message.content) }],
        stop_reason: choice.finish_reason === "length" ? "max_tokens" : "end_turn",
        usage: body.usage ? { input_tokens: body.usage.prompt_tokens || 0, output_tokens: body.usage.completion_tokens || 0 } : undefined,
      };
    }
    let system = "";
    const messages = [];
    for (const message of body.messages || []) {
      if (message.role === "system") { system = textOfContent(message.content); continue; }
      messages.push({ role: message.role, content: textOfContent(message.content) });
    }
    const out = { model: body.model || "", messages, max_tokens: body.max_tokens || 1024 };
    if (system) out.system = system;
    if (body.temperature !== undefined) out.temperature = body.temperature;
    return out;
  }
  if (direction === "anthropic-to-openai") {
    if (body.type === "message" && Array.isArray(body.content)) {
      return {
        id: body.id || "", object: "chat.completion", model: body.model || "",
        choices: [{
          index: 0,
          message: { role: "assistant", content: textOfContent(body.content) },
          finish_reason: body.stop_reason === "max_tokens" ? "length" : "stop",
        }],
        usage: body.usage ? { prompt_tokens: body.usage.input_tokens || 0, completion_tokens: body.usage.output_tokens || 0 } : undefined,
      };
    }
    const messages = [];
    if (body.system) messages.push({ role: "system", content: textOfContent(body.system) });
    for (const message of body.messages || []) {
      messages.push({ role: message.role, content: textOfContent(message.content) });
    }
    const out = { model: body.model || "", messages };
    if (body.max_tokens) out.max_tokens = body.max_tokens;
    if (body.temperature !== undefined) out.temperature = body.temperature;
    return out;
  }
  throw new Error(`Unknown translation direction: ${direction} (use --from openai --to anthropic, or the reverse)`);
}

async function translatorCommand(opts) {
  const from = (opts.from || "openai").toLowerCase();
  const to = (opts.to || (from === "openai" ? "anthropic" : "openai")).toLowerCase();
  const direction = `${from}-to-${to}`;
  if (!["openai-to-anthropic", "anthropic-to-openai"].includes(direction)) {
    throw new Error(`translator supports openai<->anthropic only (got --from ${from} --to ${to}).`);
  }
  let body;
  if (opts.file) {
    const text = opts.file === "-" ? fs.readFileSync(0, "utf8") : fs.readFileSync(opts.file, "utf8");
    try {
      body = JSON.parse(text);
    } catch {
      throw new Error(`${opts.file} is not valid JSON.`);
    }
    if (body && body.body && body.direction) body = body.body;
  } else if (opts.message) {
    body = from === "openai"
      ? { model: opts.model, messages: [{ role: "user", content: opts.message }] }
      : { model: opts.model, max_tokens: 1024, messages: [{ role: "user", content: opts.message }] };
  } else {
    throw new Error("translator needs --message TEXT or --file body.json (use --file - for stdin).");
  }
  if (!opts.local && (await probe(opts.addr))) {
    const data = await api(opts, "POST", "/api/translate", { direction, body });
    emit(opts, { direction, backend: "server:/api/translate", body: data.body });
    return;
  }
  emit(opts, { direction, backend: "cli-local", body: translateLocal(direction, body) });
}

function simulateRoute({ model, combos = [], providers = [] }) {
  const bySlug = new Map(providers.map((p) => [p.slug, p]));
  const describe = (candidate) => {
    const slug = String(candidate).split("/")[0];
    const provider = bySlug.get(slug);
    return {
      model: candidate, provider: slug,
      providerKnown: !!provider,
      enabled: provider ? !!provider.enabled : null,
      hasApiKey: provider ? !!provider.hasApiKey : null,
    };
  };
  const combo = combos.find((c) => c.name === model || c.id === model || c.modelId === model);
  if (combo) {
    const candidates = (combo.models || []).map(describe);
    const picked = candidates.find((c) => c.enabled) || candidates[0] || null;
    return {
      kind: "combo", combo: combo.name, strategy: combo.strategy || "priority",
      candidates, picked: picked ? picked.model : null,
      note: combo.strategy && combo.strategy !== "priority"
        ? `Strategy ${combo.strategy} may reorder candidates per request; the pick is the first enabled candidate, an estimate.`
        : "Priority order: first enabled candidate is the estimate.",
    };
  }
  // auto and the auto/<profile> presets are resolved by the server
  // (routeplan.AutoProfile), not direct models on a provider "auto".
  const autoProfiles = ["balanced", "cheap", "fast", "coding", "rules", "eco", "sla-aware", "nadir", "decision"];
  const asked = String(model || "").trim().toLowerCase();
  const profile = asked === "auto" ? "balanced"
    : asked.startsWith("auto/") && autoProfiles.includes(asked.slice(5)) ? asked.slice(5) : null;
  if (profile) {
    const firstCombo = combos[0];
    return {
      kind: "auto", profile,
      candidates: firstCombo ? (firstCombo.models || []).map(describe) : [],
      picked: null,
      note: `The server resolves the "${model}" auto profile itself (quota/circuit/latency); no client-side pick.${firstCombo ? ` First combo is "${firstCombo.name}" (${firstCombo.strategy}).` : ""}`,
    };
  }
  if (model && model.includes("/")) {
    const candidate = describe(model);
    return {
      kind: "direct", candidates: [candidate],
      picked: candidate.providerKnown && !candidate.enabled ? null : model,
      note: candidate.providerKnown
        ? (candidate.enabled ? "Direct model on an enabled provider." : `Provider ${candidate.provider} is disabled, so this would fail until enabled.`)
        : `Provider ${candidate.provider} is not in the catalog list returned; the server may still resolve it.`,
    };
  }
  const firstCombo = combos[0];
  return {
    kind: "auto", candidates: firstCombo ? (firstCombo.models || []).map(describe) : [],
    picked: null,
    note: firstCombo
      ? `No combo named "${model}"; the server resolves auto itself (quota/circuit/latency). First combo is "${firstCombo.name}" (${firstCombo.strategy}).`
      : `No combos exist and no direct model was given; the server resolves "${model}" itself. Create a combo or pass --model provider/model.`,
  };
}

async function simulateCommand(opts) {
  const [combosData, providersData] = await Promise.all([
    api(opts, "GET", "/api/fallbacks"),
    api(opts, "GET", "/api/providers?limit=1000"),
  ]);
  const result = simulateRoute({
    model: opts.model, combos: combosData.fallbacks || [], providers: providersData.providers || [],
  });
  const out = {
    model: opts.model, clientSideEstimate: true, ...result,
    note: "The server has no simulate/explain endpoint; this is a client-side estimate from combos + providers. Real routing also weighs quota, circuit breakers and latency.",
  };
  emit(opts, out, [
    `model ${opts.model}: ${result.kind}${result.combo ? ` combo=${result.combo} strategy=${result.strategy}` : ""}`,
    ...result.candidates.map((c) => `  candidate ${c.model} provider=${c.provider} enabled=${c.enabled} hasApiKey=${c.hasApiKey}`),
    `picked (estimate): ${result.picked || "none"}`,
    result.note,
    out.note,
  ].join("\n"));
}

const BUILTIN_EVAL_CASES = [
  { prompt: "Reply with exactly this word: ok", expect: "ok" },
  { prompt: "What is 2+2? Reply with just the number.", expect: "4" },
  { prompt: "Name the capital of France. Reply with just the city name.", expect: "Paris" },
];

function parseEvalCases(text) {
  const trimmed = String(text).trim();
  if (!trimmed) throw new Error("eval file is empty.");
  let rows;
  if (trimmed.startsWith("[")) {
    rows = JSON.parse(trimmed);
  } else {
    rows = trimmed.split("\n").filter((line) => line.trim()).map((line, i) => {
      try {
        return JSON.parse(line);
      } catch {
        throw new Error(`eval file line ${i + 1} is not valid JSON (want JSONL {prompt, expect?} or a JSON array).`);
      }
    });
  }
  return rows.map((row, i) => {
    const prompt = row.prompt || row.message || row.input || "";
    if (!prompt) throw new Error(`eval case ${i + 1} has no prompt/message field.`);
    return { prompt, expect: row.expect || row.contains || "" };
  });
}

function extractChatText(data) {
  const choice = data && data.choices && data.choices[0];
  if (choice && choice.message) return textOfContent(choice.message.content);
  if (data && Array.isArray(data.content)) return textOfContent(data.content);
  return "";
}

function scoreEvalCase(testCase, reply) {
  if (!reply || !reply.trim()) return false;
  if (!testCase.expect) return true;
  return reply.toLowerCase().includes(String(testCase.expect).toLowerCase());
}

async function chatOnce(opts, messages) {
  return api(opts, "POST", "/v1/chat/completions", { model: opts.model, messages });
}

async function evalCommand(opts) {
  if (!opts.key) throw new Error("eval needs --key ROUTER_KEY.");
  const cases = opts.file ? parseEvalCases(fs.readFileSync(opts.file, "utf8")) : BUILTIN_EVAL_CASES;
  const results = [];
  for (const [index, testCase] of cases.entries()) {
    const started = Date.now();
    try {
      const data = await chatOnce(opts, [{ role: "user", content: testCase.prompt }]);
      const reply = extractChatText(data);
      results.push({
        index, prompt: testCase.prompt, expect: testCase.expect || null,
        reply, pass: scoreEvalCase(testCase, reply), latencyMs: Date.now() - started,
      });
    } catch (err) {
      results.push({
        index, prompt: testCase.prompt, expect: testCase.expect || null,
        reply: "", pass: false, latencyMs: Date.now() - started, error: err.message,
      });
    }
  }
  const passed = results.filter((r) => r.pass).length;
  emit(opts, { model: opts.model, total: results.length, passed, failed: results.length - passed, results },
    [...results.map((r) => `${r.pass ? "pass" : "FAIL"} #${r.index} ${r.latencyMs}ms ${JSON.stringify(r.reply.slice(0, 80))}${r.error ? ` error=${r.error}` : ""}`),
      `${passed}/${results.length} passed (model ${opts.model})`].join("\n"));
  if (passed < results.length) process.exitCode = 1;
}

async function replCommand(opts) {
  if (!opts.key) throw new Error("repl needs --key ROUTER_KEY.");
  const messages = [];
  const rl = readline.createInterface({ input: process.stdin, terminal: !!process.stdin.isTTY });
  if (!opts.json && process.stdin.isTTY) {
    console.log(`wowrouter repl, model ${opts.model}. Commands: /exit /model NAME /clear`);
    rl.setPrompt("> ");
    rl.prompt();
  }
  for await (const line of rl) {
    const text = line.trim();
    if (!text) { if (!opts.json && process.stdin.isTTY) rl.prompt(); continue; }
    if (text === "/exit" || text === "/quit") break;
    if (text === "/clear") {
      messages.length = 0;
      if (!opts.json) console.log("history cleared");
      if (!opts.json && process.stdin.isTTY) rl.prompt();
      continue;
    }
    if (text.startsWith("/model ")) {
      opts.model = text.slice("/model ".length).trim() || opts.model;
      if (!opts.json) console.log(`model ${opts.model}`);
      if (!opts.json && process.stdin.isTTY) rl.prompt();
      continue;
    }
    messages.push({ role: "user", content: text });
    try {
      const data = await chatOnce(opts, messages);
      const reply = extractChatText(data);
      messages.push({ role: "assistant", content: reply });
      if (opts.json) console.log(JSON.stringify({ model: opts.model, reply, usage: data.usage || null }));
      else console.log(reply);
    } catch (err) {
      messages.pop();
      if (opts.json) console.log(JSON.stringify({ model: opts.model, error: err.message }));
      else console.error(`error: ${err.message}`);
      process.exitCode = 1;
    }
    if (!opts.json && process.stdin.isTTY) rl.prompt();
  }
  rl.close();
}

async function oauthCommand(opts) {
  const sub = opts.subcommand || "list";
  if (sub === "list") {
    const data = await api(opts, "GET", "/api/providers?limit=1000");
    const providers = (data.providers || [])
      .filter((p) => p.oauthFlow || p.protocol === "oauth_device")
      .map((p) => ({
        slug: p.slug, oauthFlow: p.oauthFlow || "device", protocol: p.protocol,
        enabled: !!p.enabled, hasApiKey: !!p.hasApiKey,
        cliDeviceFlow: (p.oauthFlow || "device") === "device" || p.protocol === "oauth_device",
      }));
    emit(opts, { providers }, providers.map((p) =>
      `${p.slug}\t${p.oauthFlow}\t${p.enabled ? "on" : "off"}\t${p.cliDeviceFlow ? "wowrouter oauth start " + p.slug : "browser sign-in in the panel (no CLI device flow)"}`).join("\n")
      || "No OAuth-capable providers reported by the server.");
    return;
  }
  const slug = sub === "start" ? (opts.positional[0] || opts.provider) : sub;
  if (!slug) throw new Error("oauth start needs a provider slug (see: wowrouter oauth list).");
  let started;
  try {
    started = await api(opts, "POST", `/api/providers/${encodeURIComponent(slug)}/oauth/device`,
      opts.clientId ? { clientId: opts.clientId } : {});
  } catch (err) {
    throw new Error(`${err.message} If ${slug} uses browser (PKCE) sign-in, connect it in the panel instead; the CLI only drives device flow.`);
  }
  const startEvent = {
    slug, userCode: started.userCode, verificationUri: started.verificationUri,
    interval: started.interval || 5,
  };
  if (opts.json) console.log(JSON.stringify({ event: "device-started", ...startEvent }));
  else console.log(`Open ${started.verificationUri} and enter code: ${started.userCode}\nWaiting for sign-in...`);
  const timeoutSec = Number(opts.timeout) > 0 ? Number(opts.timeout) : 300;
  const deadline = Date.now() + timeoutSec * 1000;
  const intervalMs = Math.max(1000, (started.interval || 5) * 1000);
  for (;;) {
    if (Date.now() > deadline) {
      throw new Error(`OAuth sign-in for ${slug} timed out after ${timeoutSec}s. Run it again: wowrouter oauth start ${slug}`);
    }
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
    const poll = await api(opts, "POST", `/api/providers/${encodeURIComponent(slug)}/oauth/poll`, {});
    if (!poll.pending) {
      const done = { slug, saved: !!poll.saved, pending: false };
      if (opts.json) console.log(JSON.stringify({ event: "done", ...done }));
      else console.log(`${slug} signed in; credential saved by the server.`);
      return;
    }
  }
}

async function resilienceCommand(opts) {
  const sub = opts.subcommand || "status";
  const guards = await api(opts, "GET", "/api/guards");
  if (sub === "status" || sub === "get" || sub === "list") {
    let health = null;
    try { health = await api(opts, "GET", "/api/health/detail"); } catch { /* guards still reported */ }
    const out = {
      guards,
      circuitBreaker: {
        exposed: false,
        note: "Circuit-breaker/model-lockout state is in server memory with no API endpoint yet; only guard settings (chaos, rpm, upstream proxy) are readable/settable.",
      },
      providers: health ? health.providers : null,
      activeModels: health ? health.activeModels : null,
    };
    emit(opts, out, [
      `chaos=${guards.chaos} chaosFailPercent=${guards.chaosFailPercent} chaosDelayMs=${guards.chaosDelayMs}`,
      `rpm=${guards.rpm} upstreamProxy=${guards.upstreamProxy || "(none)"}`,
      out.circuitBreaker.note,
    ].join("\n"));
    return;
  }
  if (sub !== "set") throw new Error(`Unknown resilience subcommand: ${sub} (status, set)`);
  const next = { ...guards };
  const numberFlag = (value, field, label) => {
    if (value === "") return;
    const n = Number(value);
    if (!Number.isInteger(n) || n < 0) throw new Error(`${label} needs a non-negative integer.`);
    next[field] = n;
  };
  numberFlag(opts.rpm, "rpm", "--rpm");
  numberFlag(opts.chaosFail, "chaosFailPercent", "--chaos-fail");
  numberFlag(opts.chaosDelay, "chaosDelayMs", "--chaos-delay");
  if (opts.chaos !== undefined) next.chaos = opts.chaos;
  if (opts.upstreamProxy) next.upstreamProxy = opts.upstreamProxy;
  const saved = await api(opts, "PUT", "/api/guards", next);
  emit(opts, { guards: saved },
    `chaos=${saved.chaos} chaosFailPercent=${saved.chaosFailPercent} chaosDelayMs=${saved.chaosDelayMs} rpm=${saved.rpm} upstreamProxy=${saved.upstreamProxy || "(none)"}`);
}

async function clientCommand(opts) {
  const sub = opts.subcommand || "list";
  if (opts.command === "strategies") {
    emit(opts, { strategies: STRATEGIES }, STRATEGIES.join("\n"));
    return;
  }
  if (opts.command === "compression" && sub === "preview" && !(await probe(opts.addr))) {
    // Offline preview for the local modes only; sidecar modes need the server.
    if (!["light", "headroom", "caveman", "dedup", "rtk", "terse", "ultra", "off"].includes(opts.mode)) {
      throw new Error(`WowRouter is not running, and ${opts.mode} needs the server (sidecar/download state). Start wowrouter first.`);
    }
    const text = opts.message || "";
    const squeezed = text.replace(/[ \t]+/g, " ").replace(/\n{3,}/g, "\n\n").trim();
    const out = opts.mode === "light" || opts.mode === "off" ? squeezed : squeezed.slice(0, 2400);
    emit(opts, { text: out, before: text.length, after: out.length, backend: "cli-local", detail: "Server not running; local squeeze only. Start wowrouter for the real engine." }, out);
    return;
  }
  // Commands that work (or report honestly) without a running server.
  if (opts.command === "doctor") { await doctorCommand(opts); return; }
  if (opts.command === "update") { await updateCommand(opts); return; }
  if (opts.command === "translator") { await translatorCommand(opts); return; }
  if (!(await probe(opts.addr))) throw new Error("WowRouter is not running.");

  switch (opts.command) {
    case "health": {
      const data = await api(opts, "GET", "/api/health/detail");
      emit(opts, data, `wowrouter ok — ${data.providers} providers, ${data.activeModels} active models, ${data.keys} keys, uptime ${data.uptimeSec}s`);
      return;
    }
    case "providers": {
      if (sub === "list") {
        const params = new URLSearchParams({ limit: opts.limit || "20" });
        if (opts.query) params.set("q", opts.query);
        const data = await api(opts, "GET", `/api/providers?${params}`);
        emit(opts, data, (data.providers || []).map((p) => `${p.slug}\t${p.protocol}\t${p.enabled ? "on" : "off"}`).join("\n"));
      } else if (sub === "get") {
        const data = await api(opts, "GET", `/api/providers/${encodeURIComponent(needArg(opts, "a provider slug"))}`);
        emit(opts, data, `${data.slug}\t${data.protocol}\t${data.enabled ? "on" : "off"}\t${data.baseUrl || ""}`);
      } else if (sub === "enable" || sub === "disable") {
        const slug = needArg(opts, "a provider slug");
        const data = await api(opts, "PUT", `/api/providers/${encodeURIComponent(slug)}`, { enabled: sub === "enable" });
        emit(opts, data, `${slug} ${sub === "enable" ? "enabled" : "disabled"}`);
      } else if (sub === "update") {
        const slug = needArg(opts, "a provider slug");
        const body = {};
        if (opts.baseUrl) body.baseUrl = opts.baseUrl;
        if (opts.apiKey) body.apiKey = opts.apiKey;
        if (opts.enabled !== undefined) body.enabled = opts.enabled;
        const data = await api(opts, "PUT", `/api/providers/${encodeURIComponent(slug)}`, body);
        emit(opts, data, `${slug} updated`);
      } else if (sub === "test") {
        const slug = needArg(opts, "a provider slug");
        const data = await api(opts, "POST", `/api/providers/${encodeURIComponent(slug)}/test`, {});
        emit(opts, data);
      } else throw new Error(`Unknown providers subcommand: ${sub} (list, get, enable, disable, update, test)`);
      return;
    }
    case "keys": {
      const policy = () => {
        const body = {};
        const list = (v) => v.split(",").map((x) => x.trim()).filter(Boolean);
        if (opts.budget) body.monthlyBudgetUsd = Number(opts.budget);
        if (opts.scopes) body.scopes = list(opts.scopes);
        if (opts.models) body.allowedModels = list(opts.models);
        if (opts.providers) body.allowedProviders = list(opts.providers);
        if (opts.rpm) body.rpmLimit = Number(opts.rpm);
        if (opts.tpm) body.tpmLimit = Number(opts.tpm);
        if (opts.expires) body.expiresAt = opts.expires;
        return body;
      };
      if (sub === "list") {
        const data = await api(opts, "GET", "/api/keys");
        emit(opts, data, (data.keys || []).map((k) => `${k.id}\t${k.name}\t${k.prefix}`).join("\n"));
      } else if (sub === "create") {
        const body = { name: opts.name || "cli", ...policy() };
        if (opts.template) body.templateId = opts.template;
        const data = await api(opts, "POST", "/api/keys", body);
        emit(opts, data, data.secret || JSON.stringify(data));
      } else if (sub === "update") {
        const id = needArg(opts, "a key id");
        const data = await api(opts, "PUT", `/api/keys/${encodeURIComponent(id)}`, { name: opts.name || "", ...policy() });
        emit(opts, data, `updated ${id}`);
      } else if (sub === "templates") {
        const action = opts.positional[0] || "list";
        if (action === "list") {
          const data = await api(opts, "GET", "/api/key-templates");
          emit(opts, data, (data.templates || []).map((t) => `${t.id}\t${t.name}`).join("\n"));
        } else if (action === "create") {
          const data = await api(opts, "POST", "/api/key-templates", { name: opts.name || "template", ...policy() });
          emit(opts, data, `template ${data.id}\t${data.name}`);
        } else if (action === "delete") {
          const id = opts.positional[1];
          if (!id) throw new Error("keys templates delete needs a template id");
          await api(opts, "DELETE", `/api/key-templates/${encodeURIComponent(id)}`);
          emit(opts, { deleted: id }, `deleted ${id}`);
        } else throw new Error(`Unknown keys templates subcommand: ${action} (list, create, delete)`);
      } else if (sub === "delete") {
        const id = needArg(opts, "a key id");
        await api(opts, "DELETE", `/api/keys/${encodeURIComponent(id)}`);
        emit(opts, { deleted: id }, `deleted ${id}`);
      } else throw new Error(`Unknown keys subcommand: ${sub} (list, create, update, templates, delete)`);
      return;
    }
    case "combos": {
      if (sub === "list") {
        const data = await api(opts, "GET", "/api/fallbacks");
        emit(opts, data, (data.fallbacks || []).map((c) => `${c.name}\t${c.strategy}\t${(c.models || []).join(",")}`).join("\n"));
      } else if (sub === "get") {
        const name = needArg(opts, "a combo name");
        const data = await api(opts, "GET", "/api/fallbacks");
        const combo = (data.fallbacks || []).find((c) => c.name === name || c.id === name);
        if (!combo) throw new Error(`combo not found: ${name}`);
        emit(opts, combo, `${combo.name}\t${combo.strategy}\t${(combo.models || []).join(",")}`);
      } else if (sub === "create" || sub === "update") {
        if (!opts.name) throw new Error("combos create needs --name");
        const body = {
          name: opts.name,
          models: (opts.models || "").split(",").map((m) => m.trim()).filter(Boolean),
          strategy: opts.strategy || "priority",
        };
        if (opts.weights) body.weights = opts.weights.split(",").map((w) => Number(w.trim()));
        const data = await api(opts, "POST", "/api/fallbacks", body);
        emit(opts, data, `${data.name}\t${data.strategy}`);
      } else if (sub === "delete") {
        const id = needArg(opts, "a combo id");
        await api(opts, "DELETE", `/api/fallbacks/${encodeURIComponent(id)}`);
        emit(opts, { deleted: id }, `deleted ${id}`);
      } else throw new Error(`Unknown combos subcommand: ${sub} (list, get, create, update, delete)`);
      return;
    }
    case "activity": {
      if (sub === "search" || sub === "list") {
        const params = new URLSearchParams();
        if (opts.query) params.set("q", opts.query);
        if (opts.statusFilter) params.set("status", opts.statusFilter);
        if (opts.limit) params.set("limit", opts.limit);
        const data = await api(opts, "GET", `/api/activity?${params}`);
        const logs = data.logs || data.activity || [];
        emit(opts, data, logs.map((l) => `${l.id}\t${l.createdAt}\t${l.modelId}\t${l.statusCode}`).join("\n"));
      } else if (sub === "export") {
        const data = await api(opts, "GET", "/api/activity/export");
        emit(opts, { csv: data }, data);
      } else if (sub === "clear") {
        await api(opts, "DELETE", "/api/activity");
        emit(opts, { cleared: true }, "activity cleared");
      } else throw new Error(`Unknown activity subcommand: ${sub} (search, export, clear)`);
      return;
    }
    case "webhooks": {
      if (sub === "list") {
        const data = await api(opts, "GET", "/api/webhooks");
        emit(opts, data, (data.webhooks || []).map((h) => `${h.id}\t${h.url}\t${h.enabled ? "on" : "off"}`).join("\n"));
      } else if (sub === "create") {
        if (!opts.url) throw new Error("webhooks create needs --url");
        const data = await api(opts, "POST", "/api/webhooks", { url: opts.url, secret: opts.secret || "" });
        emit(opts, data, `${data.id}\t${data.url}`);
      } else if (sub === "delete") {
        const id = needArg(opts, "a webhook id");
        await api(opts, "DELETE", `/api/webhooks/${encodeURIComponent(id)}`);
        emit(opts, { deleted: id }, `deleted ${id}`);
      } else throw new Error(`Unknown webhooks subcommand: ${sub} (list, create, delete)`);
      return;
    }
    case "cache": {
      if (sub === "stats" || sub === "list") {
        const data = await api(opts, "GET", "/api/cache");
        emit(opts, data, `entries=${data.entries} enabled=${data.enabled} ttl=${data.ttl}`);
      } else if (sub === "clear") {
        await api(opts, "DELETE", "/api/cache");
        emit(opts, { cleared: true }, "cache cleared");
      } else throw new Error(`Unknown cache subcommand: ${sub} (stats, clear)`);
      return;
    }
    case "quota": {
      const data = await api(opts, "GET", "/api/quota");
      emit(opts, data, (data.slots || []).map((s) => `${s.slot}\t${s.remaining}/${s.limit}`).join("\n") || "no quota slots");
      return;
    }
    case "settings": {
      if (sub === "get" || sub === "list") {
        const data = await api(opts, "GET", "/api/settings");
        emit(opts, data);
      } else if (sub === "set") {
        const current = await api(opts, "GET", "/api/settings");
        const features = { ...(current.features || {}) };
        if (opts.compression) features.compression = opts.compression;
        if (opts.cache !== undefined) features.cache = opts.cache;
        if (opts.cacheTtl) features.cacheTtl = Number(opts.cacheTtl);
        if (opts.memory !== undefined) features.memory = opts.memory;
        const data = await api(opts, "PUT", "/api/settings/features", features);
        emit(opts, data, `compression=${data.compression} cache=${data.cache} memory=${data.memory}`);
      } else throw new Error(`Unknown settings subcommand: ${sub} (get, set)`);
      return;
    }
    case "compression": {
      if (sub === "status" || sub === "list") {
        const data = await api(opts, "GET", "/api/compression/status");
        emit(opts, data, (data.modes || []).map((m) => `${m.mode}\t${m.ready ? "ready" : "not ready"}\t${m.backend}\t${m.detail}`).join("\n"));
      } else if (sub === "download") {
        const mode = opts.mode === "headroom" ? "llmlingua" : opts.mode;
        const data = await api(opts, "POST", `/api/compression/models/${encodeURIComponent(mode)}/download`, {});
        emit(opts, data, `${mode} download ${data.state} (${data.percent || 0}%) — poll: wowrouter compression status`);
      } else if (sub === "preview") {
        const body = { mode: opts.mode, text: opts.message || "" };
        if (opts.rate) body.rate = Number(opts.rate);
        const data = await api(opts, "POST", "/api/compression/preview", body);
        emit(opts, data, data.text);
      } else throw new Error(`Unknown compression subcommand: ${sub} (preview, status, download)`);
      return;
    }
    case "backup": {
      // Snapshots of the router database. Restore only stages the swap: it
      // applies on the next restart, and the server requires the panel
      // password to be on for restore/upload.
      if (sub === "list") {
        const data = await api(opts, "GET", "/api/backups");
        const lines = (data.backups || []).map(
          (b) => `${b.id}\t${b.createdAt}\t${b.sizeBytes} bytes\t${b.kind}\t${(b.sha256 || "").slice(0, 12)}…`,
        );
        if (data.restorePending) lines.push("A restore is staged and will apply on the next restart.");
        emit(opts, data, lines.join("\n") || "No backups yet. Create one: wowrouter backup create");
      } else if (sub === "create") {
        const data = await api(opts, "POST", "/api/backups", {});
        emit(opts, data, `created ${data.backup.id} (${data.backup.sizeBytes} bytes)`);
      } else if (sub === "restore") {
        const id = needArg(opts, "a backup id");
        if (!opts.yes) {
          throw new Error(`backup restore replaces the database on the next restart. Re-run with --yes to confirm: wowrouter backup restore ${id} --yes`);
        }
        const data = await api(opts, "POST", `/api/backups/${encodeURIComponent(id)}/restore`, { confirm: true });
        emit(opts, data, data.message || "Restore staged. Restart WowRouter to apply it.");
      } else if (sub === "delete") {
        const id = needArg(opts, "a backup id");
        const data = await api(opts, "DELETE", `/api/backups/${encodeURIComponent(id)}`);
        emit(opts, data, `deleted ${id}`);
      } else if (sub === "download") {
        const id = needArg(opts, "a backup id");
        const requestPath = `/api/backups/${encodeURIComponent(id)}/download`;
        const res = await fetch(`http://${opts.addr}${requestPath}`, {
          headers: await panelHeaders(opts, requestPath),
        });
        if (!res.ok) throw new Error(`GET ${requestPath} failed (${res.status}): ${await res.text()}`);
        const bytes = Buffer.from(await res.arrayBuffer());
        const out = opts.out || `${id}.db`;
        fs.writeFileSync(out, bytes, { mode: 0o600 });
        emit(opts, { id, path: out, bytes: bytes.length }, `wrote ${out} (${bytes.length} bytes)`);
      } else if (sub === "upload") {
        if (!opts.file) throw new Error("backup upload needs --file FILE.db");
        const requestPath = "/api/backups/upload";
        const res = await fetch(`http://${opts.addr}${requestPath}`, {
          method: "POST",
          headers: {
            "Content-Type": "application/vnd.sqlite3",
            ...(await panelHeaders(opts, requestPath)),
          },
          body: fs.readFileSync(opts.file),
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(`POST ${requestPath} failed (${res.status}): ${data.error || res.statusText}`);
        emit(opts, data, `uploaded as ${data.backup.id} (${data.backup.sizeBytes} bytes); restore it with: wowrouter backup restore ${data.backup.id} --yes`);
      } else throw new Error(`Unknown backup subcommand: ${sub} (list, create, restore, delete, download, upload)`);
      return;
    }
    case "models": {
      const data = await api(opts, "GET", "/v1/models");
      emit(opts, data, (data.data || []).map((m) => m.id).join("\n"));
      return;
    }
    case "chat":
    case "embeddings": {
      if (!opts.key) throw new Error("--key needs a router key");
      if (!opts.message) throw new Error("--message needs text");
      const requestPath = opts.command === "chat" ? "/v1/chat/completions" : "/v1/embeddings";
      const payload = opts.command === "chat"
        ? { model: opts.model, messages: [{ role: "user", content: opts.message }] }
        : { model: opts.model, input: opts.message };
      const data = await api(opts, "POST", requestPath, payload);
      emit(opts, data);
      return;
    }
    case "setup":
    case "setup-claude":
    case "setup-opencode":
    case "setup-codex":
      await setupCommand(opts);
      return;
    case "restore": {
      if (!opts.file) throw new Error("restore needs --file PATH (a wowrouter config-backup file). For database snapshots use: wowrouter backup restore ID --yes");
      await restoreFrom(opts, parseBackup(fs.readFileSync(opts.file, "utf8"), opts.file), opts.file);
      return;
    }
    case "repl":
      await replCommand(opts);
      return;
    case "eval":
      await evalCommand(opts);
      return;
    case "simulate":
      await simulateCommand(opts);
      return;
    case "oauth":
      await oauthCommand(opts);
      return;
    case "resilience":
      await resilienceCommand(opts);
      return;
    case "tunnel": {
      if (sub === "status" || sub === "list") {
        const data = await api(opts, "GET", "/api/remote/status");
        emit(opts, data, (data.tunnels || []).map((t) =>
          `${t.provider}\t${t.installed ? "installed" : "not installed"}\t${t.running ? "running" : "stopped"}\t${t.url || ""}`).join("\n"));
      } else if (sub === "start" || sub === "stop") {
        const provider = needArg(opts, "a tunnel provider (cloudflared, tailscale, ngrok)");
        const data = await api(opts, "POST", `/api/remote/tunnel/${encodeURIComponent(provider)}/${sub}`, {});
        emit(opts, data, sub === "start"
          ? `${provider} tunnel running${data.url ? `: ${data.url}` : " (no public URL seen yet)"}`
          : `${provider} tunnel stopped`);
      } else throw new Error(`Unknown tunnel subcommand: ${sub} (status, start, stop)`);
      return;
    }
    case "sync": {
      const passphrase = opts.passphrase || process.env.WOWROUTER_SYNC_PASSPHRASE || "";
      if (!passphrase) throw new Error("sync needs --passphrase or WOWROUTER_SYNC_PASSPHRASE");
      if (sub === "export") {
        const data = await api(opts, "POST", "/api/remote/sync/export", { passphrase });
        if (opts.file) {
          fs.writeFileSync(opts.file, `${JSON.stringify(data.bundle, null, 2)}\n`, { mode: 0o600 });
          emit(opts, { exported: opts.file, note: data.note }, `sync bundle written to ${opts.file}`);
        } else emit(opts, data);
      } else if (sub === "import") {
        if (!opts.file) throw new Error("sync import needs --file bundle.json");
        const bundle = JSON.parse(fs.readFileSync(opts.file, "utf8"));
        const data = await api(opts, "POST", "/api/remote/sync/import", { passphrase, bundle });
        emit(opts, data, `imported combos=${data.combos} providers=${data.providers} skills=${data.skills} bookmarks=${data.bookmarks} webhooks=${data.webhooks}`);
      } else throw new Error(`Unknown sync subcommand: ${sub} (export, import)`);
      return;
    }
    default:
      throw new Error(`Unknown command: ${opts.command}`);
  }
}

async function main(argv) {
  const opts = parseArgs(argv);
  if (opts.help) {
    help(opts);
    return;
  }
  if (opts.command === "status") {
    if (await probe(opts.addr)) printUrls(opts, true);
    else emit(opts, { running: false }, "WowRouter is not running.");
    return;
  }
  if (opts.command === "stop") {
    await stop(opts);
    return;
  }
  if (opts.command === "serve") {
    // Headless variant of start: no panel tab unless --open was explicit.
    if (!opts.openExplicit) opts.open = false;
    await start(opts);
    return;
  }
  if (opts.command !== "start") {
    await clientCommand(opts);
    return;
  }
  await start(opts);
}

if (require.main === module) {
  main(process.argv.slice(2)).catch((err) => {
    console.error(err instanceof Error ? err.message : err);
    process.exit(1);
  });
}

module.exports = {
  parseArgs, urls, binaryPath, COMMANDS, STRATEGIES, SETUP_TOOLS, TUNNELS,
  compareVersions, checkUpdate, findBinary, extractTunnelUrl,
  buildBackup, collectBackup, parseBackup, applyBackup,
  doctorChecks, translateLocal, simulateRoute,
  parseEvalCases, scoreEvalCase, extractChatText, BUILTIN_EVAL_CASES,
};
