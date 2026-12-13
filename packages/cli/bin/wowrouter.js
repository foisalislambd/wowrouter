#!/usr/bin/env node

const { spawn } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const root = path.resolve(__dirname, "..");

function parseArgs(argv) {
  const out = {
    command: "start",
    addr: "127.0.0.1:8787",
    data: "",
    open: true,
    detach: false,
    help: false,
    key: "",
    model: "auto",
    message: "",
    mode: "headroom",
  };
  const args = argv.slice();
  if (args[0] && !args[0].startsWith("-")) out.command = args.shift();
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === "--help" || arg === "-h") out.help = true;
    else if (arg === "--no-open") out.open = false;
    else if (arg === "--detach") out.detach = true;
    else if (arg === "--addr") out.addr = args[(i += 1)] || "";
    else if (arg === "--data") out.data = args[(i += 1)] || "";
    else if (arg === "--key") out.key = args[(i += 1)] || "";
    else if (arg === "--model") out.model = args[(i += 1)] || "";
    else if (arg === "--message") out.message = args[(i += 1)] || "";
    else if (arg === "--mode") out.mode = args[(i += 1)] || "";
    else throw new Error(`Unknown argument: ${arg}`);
  }
  const commands = ["start", "stop", "status", "health", "models", "providers", "chat", "strategies", "compression", "embeddings"];
  if (!commands.includes(out.command)) throw new Error(`Unknown command: ${out.command}`);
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

function printUrls(addr, already) {
  const link = urls(addr);
  if (already) console.log("WowRouter is already running.");
  console.log(`Panel    ${link.panel}`);
  console.log(`Base URL ${link.api}`);
}

function openPanel(panel) {
  if (process.platform === "win32") {
    spawn("cmd", ["/c", "start", "", panel], { detached: true, stdio: "ignore", windowsHide: true }).unref();
    return;
  }
  const command = process.platform === "darwin" ? "open" : "xdg-open";
  spawn(command, [panel], { detached: true, stdio: "ignore" }).unref();
}

function help() {
  console.log(`wowrouter starts the local router and opens its web panel.
  airoute is the same command.

  wowrouter                Start and open the panel
  wowrouter status         Show whether it is running
  wowrouter stop           Stop the router
  wowrouter --detach       Start in the background
  wowrouter --no-open      Start without opening the browser
  wowrouter --addr HOST:PORT
  wowrouter --data DIR
  wowrouter health
  wowrouter models --key ROUTER_KEY
  wowrouter providers
  wowrouter chat --key ROUTER_KEY --model auto --message "hello"
  wowrouter embeddings --key ROUTER_KEY --model MODEL --message "text"
  wowrouter strategies
  wowrouter compression --message "long text" --mode headroom

Cursor and other OpenAI clients use the printed base URL.
Web-login providers are hidden: calling a site's signed-in page from this router can violate that site's terms.`);
}

async function stop(addr) {
  if (!(await probe(addr))) {
    console.log("WowRouter is not running.");
    return;
  }
  const res = await fetch(`http://${addr}/api/shutdown`, { method: "POST" });
  if (res.status === 204) {
    console.log("WowRouter stopped.");
    return;
  }
  if (res.status === 404) {
    throw new Error("This WowRouter is already running, but it cannot be stopped from npm. Quit it from the tray icon.");
  }
  throw new Error(`Could not stop WowRouter (HTTP ${res.status}).`);
}

async function start(opts) {
  if (await probe(opts.addr)) {
    printUrls(opts.addr, true);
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
  printUrls(opts.addr, false);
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

async function main(argv) {
  const opts = parseArgs(argv);
  if (opts.help) {
    help();
    return;
  }
  if (opts.command === "status") {
    if (await probe(opts.addr)) printUrls(opts.addr, true);
    else console.log("WowRouter is not running.");
    return;
  }
  if (opts.command === "stop") {
    await stop(opts.addr);
    return;
  }
  if (opts.command !== "start") {
    await clientCommand(opts);
    return;
  }
  await start(opts);
}

async function clientCommand(opts) {
  const base = `http://${opts.addr}`;
  if (opts.command === "strategies") {
    console.log(["priority", "round-robin", "weighted", "cost", "cost-optimized", "least-used", "fill-first", "headroom", "reset-window", "reset-aware", "expiry-first", "quota-weighted", "quota-share", "p2c", "random", "strict-random", "context-optimized", "context-relay", "cache-optimized", "lkgp", "latency"].join("\n"));
    return;
  }
  if (opts.command === "compression") {
    const text = opts.message || "";
    const squeezed = text.replace(/[ \t]+/g, " ").replace(/\n{3,}/g, "\n\n").trim();
    console.log(opts.mode === "light" ? squeezed : squeezed.slice(0, 2400));
    return;
  }
  if (!(await probe(opts.addr))) throw new Error("WowRouter is not running.");
  const headers = { "Content-Type": "application/json" };
  if (opts.key) headers.Authorization = `Bearer ${opts.key}`;
  if (opts.command === "health") {
    const res = await fetch(`${base}/health`);
    console.log(await res.text());
    return;
  }
  if (opts.command === "providers") {
    const res = await fetch(`${base}/api/providers?limit=20`);
    if (!res.ok) throw new Error(`providers failed (${res.status})`);
    const body = await res.json();
    for (const item of body.providers || []) console.log(`${item.slug}\t${item.protocol}\t${item.enabled ? "on" : "off"}`);
    return;
  }
  if (opts.command === "models") {
    const res = await fetch(`${base}/v1/models`, { headers });
    if (!res.ok) throw new Error(`models failed (${res.status})`);
    const body = await res.json();
    for (const item of body.data || []) console.log(item.id);
    return;
  }
  if (opts.command === "chat" || opts.command === "embeddings") {
    if (!opts.key) throw new Error("--key needs a router key");
    if (!opts.message) throw new Error("--message needs text");
    const path = opts.command === "chat" ? "/v1/chat/completions" : "/v1/embeddings";
    const payload = opts.command === "chat"
      ? { model: opts.model, messages: [{ role: "user", content: opts.message }] }
      : { model: opts.model, input: opts.message };
    const res = await fetch(`${base}${path}`, { method: "POST", headers, body: JSON.stringify(payload) });
    const text = await res.text();
    if (!res.ok) throw new Error(text);
    console.log(text);
  }
}

if (require.main === module) {
  main(process.argv.slice(2)).catch((err) => {
    console.error(err instanceof Error ? err.message : err);
    process.exit(1);
  });
}

module.exports = { parseArgs, urls, binaryPath };
