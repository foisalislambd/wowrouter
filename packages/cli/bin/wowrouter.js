#!/usr/bin/env node

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const root = path.resolve(__dirname, "..");

const COMMANDS = [
  "start", "stop", "status", "health", "models", "providers", "keys",
  "combos", "strategies", "activity", "webhooks", "cache", "quota",
  "settings", "compression", "chat", "embeddings",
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
    cache: undefined,
    memory: undefined,
    enabled: undefined,
  };
  const args = argv.slice();
  if (args[0] && !args[0].startsWith("-")) out.command = args.shift();
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === "--help" || arg === "-h") out.help = true;
    else if (arg === "--json") out.json = true;
    else if (arg === "--no-open") out.open = false;
    else if (arg === "--detach") out.detach = true;
    else if (arg === "--cache") out.cache = true;
    else if (arg === "--no-cache") out.cache = false;
    else if (arg === "--memory") out.memory = true;
    else if (arg === "--no-memory") out.memory = false;
    else if (arg === "--enabled") out.enabled = true;
    else if (arg === "--disabled") out.enabled = false;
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
  const timer = setTimeout(() => ctrl.abort(), 800);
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
  "  wowrouter [--detach] [--no-open] [--addr HOST:PORT] [--data DIR]",
  "  wowrouter status | stop | health [--json]",
  "  wowrouter models --key ROUTER_KEY",
  "  wowrouter providers [list|get SLUG|enable SLUG|disable SLUG|test SLUG|update SLUG --base-url URL --api-key KEY] [--query Q] [--limit N]",
  "  wowrouter keys [list|create --name NAME [--budget USD]|delete ID]",
  "  wowrouter combos [list|get NAME|create --name NAME --models a,b --strategy STRATEGY|delete ID]",
  "  wowrouter strategies",
  "  wowrouter activity [search --query Q [--status S] [--limit N]|export [--limit N]|clear]",
  "  wowrouter webhooks [list|create --url URL [--secret S]|delete ID]",
  "  wowrouter cache [stats|clear]",
  "  wowrouter quota",
  "  wowrouter settings [get|set --compression MODE [--cache|--no-cache] [--cache-ttl N] [--memory|--no-memory]]",
  "  wowrouter compression [preview --message TEXT --mode MODE|status|download --mode llmlingua]",
  "  wowrouter chat --key ROUTER_KEY --model auto --message \"hello\"",
  "  wowrouter embeddings --key ROUTER_KEY --model MODEL --message \"text\"",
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

// api calls the local panel/gateway API. Panel-password sessions are handled
// by signing in once when a password is supplied.
async function api(opts, method, requestPath, body) {
  const base = `http://${opts.addr}`;
  const headers = { "Content-Type": "application/json" };
  if (opts.key) headers.Authorization = `Bearer ${opts.key}`;
  const password = opts.password || process.env.WOWROUTER_PANEL_PASSWORD || "";
  if (password && requestPath.startsWith("/api/")) {
    const login = await fetch(`${base}/api/session`, {
      method: "POST", headers, body: JSON.stringify({ password }),
    });
    const cookie = login.headers.get("set-cookie");
    if (cookie) headers.Cookie = cookie.split(";")[0];
  }
  const res = await fetch(`${base}${requestPath}`, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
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
      if (sub === "list") {
        const data = await api(opts, "GET", "/api/keys");
        emit(opts, data, (data.keys || []).map((k) => `${k.id}\t${k.name}\t${k.prefix}`).join("\n"));
      } else if (sub === "create") {
        const body = { name: opts.name || "cli" };
        if (opts.budget) body.monthlyBudgetUsd = Number(opts.budget);
        const data = await api(opts, "POST", "/api/keys", body);
        emit(opts, data, data.secret || JSON.stringify(data));
      } else if (sub === "delete") {
        const id = needArg(opts, "a key id");
        await api(opts, "DELETE", `/api/keys/${encodeURIComponent(id)}`);
        emit(opts, { deleted: id }, `deleted ${id}`);
      } else throw new Error(`Unknown keys subcommand: ${sub} (list, create, delete)`);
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

module.exports = { parseArgs, urls, binaryPath, COMMANDS, STRATEGIES };
