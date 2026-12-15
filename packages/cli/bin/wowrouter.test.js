const assert = require("node:assert/strict");
const test = require("node:test");
const { parseArgs, urls, COMMANDS, STRATEGIES } = require("./wowrouter.js");

test("default command starts and opens the panel", () => {
  const opts = parseArgs([]);
  assert.equal(opts.command, "start");
  assert.equal(opts.addr, "127.0.0.1:8787");
  assert.equal(opts.open, true);
  assert.equal(opts.detach, false);
});

test("flags select detach, address, and data", () => {
  const opts = parseArgs(["start", "--detach", "--no-open", "--addr", "127.0.0.1:8790", "--data", "C:\\router"]);
  assert.equal(opts.command, "start");
  assert.equal(opts.detach, true);
  assert.equal(opts.open, false);
  assert.equal(opts.addr, "127.0.0.1:8790");
  assert.equal(opts.data, "C:\\router");
});

test("stop and status are commands", () => {
  assert.equal(parseArgs(["stop"]).command, "stop");
  assert.equal(parseArgs(["status", "--addr", "127.0.0.1:8791"]).addr, "127.0.0.1:8791");
});

test("client commands are recognized", () => {
  const opts = parseArgs(["chat", "--key", "sk-test", "--model", "auto", "--message", "hi"]);
  assert.equal(opts.command, "chat");
  assert.equal(opts.key, "sk-test");
  assert.equal(opts.model, "auto");
  assert.equal(opts.message, "hi");
  assert.equal(parseArgs(["strategies"]).command, "strategies");
});

test("unknown arguments fail", () => {
  assert.throws(() => parseArgs(["--cloud"]), /Unknown argument/);
  assert.throws(() => parseArgs(["publish"]), /Unknown command/);
  assert.throws(() => parseArgs(["--addr"]), /--addr needs/);
});

test("base URL is the OpenAI prefix", () => {
  assert.deepEqual(urls("127.0.0.1:8787"), {
    panel: "http://127.0.0.1:8787",
    api: "http://127.0.0.1:8787/v1",
  });
});

test("subcommands and positional args parse", () => {
  const providers = parseArgs(["providers", "enable", "openai", "--json"]);
  assert.equal(providers.command, "providers");
  assert.equal(providers.subcommand, "enable");
  assert.deepEqual(providers.positional, ["openai"]);
  assert.equal(providers.json, true);
  const combo = parseArgs(["combos", "create", "--name", "trio", "--models", "a/m1,b/m2", "--strategy", "fusion", "--json"]);
  assert.equal(combo.name, "trio");
  assert.equal(combo.models, "a/m1,b/m2");
  assert.equal(combo.strategy, "fusion");
  const settings = parseArgs(["settings", "set", "--compression", "llmlingua", "--no-cache", "--memory"]);
  assert.equal(settings.compression, "llmlingua");
  assert.equal(settings.cache, false);
  assert.equal(settings.memory, true);
});

test("every command accepts --json", () => {
  for (const command of COMMANDS) {
    assert.equal(parseArgs([command, "--json"]).json, true, command);
  }
});

test("strategies include the multi-model ones", () => {
  for (const name of ["fusion", "pipeline", "jev", "judge"]) assert.ok(STRATEGIES.includes(name), name);
});

const {
  SETUP_TOOLS, TUNNELS, compareVersions, checkUpdate, findBinary, extractTunnelUrl,
  buildBackup, collectBackup, parseBackup, applyBackup,
  doctorChecks, translateLocal, simulateRoute,
  parseEvalCases, scoreEvalCase, extractChatText,
} = require("./wowrouter.js");

test("parity commands parse with their flags", () => {
  assert.equal(parseArgs(["setup"]).command, "setup");
  const setup = parseArgs(["setup-claude", "--key", "sk-x", "--yes", "--json"]);
  assert.equal(setup.command, "setup-claude");
  assert.equal(setup.yes, true);
  assert.equal(parseArgs(["setup-codex", "--restore", "--yes"]).restore, true);
  assert.equal(parseArgs(["setup", "opencode"]).subcommand, "opencode");
  assert.deepEqual(SETUP_TOOLS, ["claude", "opencode", "codex"]);
  assert.equal(parseArgs(["backup", "upload", "--file", "snap.db"]).file, "snap.db");
  assert.equal(parseArgs(["restore", "--file", "b.json", "--yes"]).yes, true);
  const sync = parseArgs(["sync", "import", "--passphrase", "pw", "--file", "bundle.json"]);
  assert.equal(sync.subcommand, "import");
  assert.equal(sync.file, "bundle.json");
  const tunnel = parseArgs(["tunnel", "start", "cloudflared"]);
  assert.equal(tunnel.subcommand, "start");
  assert.deepEqual(tunnel.positional, ["cloudflared"]);
  assert.equal(parseArgs(["doctor", "--json"]).command, "doctor");
  assert.equal(parseArgs(["update"]).yes, false);
  assert.equal(parseArgs(["serve", "--detach"]).detach, true);
  assert.equal(parseArgs(["repl", "--key", "k", "--model", "m"]).model, "m");
  assert.equal(parseArgs(["eval", "--key", "k", "--file", "cases.jsonl"]).file, "cases.jsonl");
  assert.equal(parseArgs(["simulate", "--model", "trio"]).model, "trio");
  const oauth = parseArgs(["oauth", "start", "github-copilot", "--client-id", "Iv1.x", "--timeout", "60"]);
  assert.deepEqual(oauth.positional, ["github-copilot"]);
  assert.equal(oauth.clientId, "Iv1.x");
  assert.equal(oauth.timeout, "60");
  const resilience = parseArgs(["resilience", "set", "--rpm", "30", "--no-chaos", "--upstream-proxy", "http://127.0.0.1:3128"]);
  assert.equal(resilience.rpm, "30");
  assert.equal(resilience.chaos, false);
  assert.equal(resilience.upstreamProxy, "http://127.0.0.1:3128");
  const translator = parseArgs(["translator", "--from", "anthropic", "--to", "openai", "--message", "hi", "--local"]);
  assert.equal(translator.from, "anthropic");
  assert.equal(translator.to, "openai");
  assert.equal(translator.local, true);
  assert.throws(() => parseArgs(["setup-cursor"]), /Unknown command/);
});

test("help listing covers every command as json", () => {
  for (const command of ["setup", "backup", "restore", "sync", "tunnel", "doctor", "update",
    "serve", "repl", "eval", "simulate", "oauth", "resilience", "translator"]) {
    assert.ok(COMMANDS.includes(command), command);
    assert.equal(parseArgs([command, "--json"]).json, true, command);
  }
});

test("doctor checks report ok warn fail", () => {
  const checks = doctorChecks({
    version: "1.1.2", nodeVersion: "v20", binary: "/x/wowrouter", panel: true,
    platform: "linux", arch: "x64", addr: "127.0.0.1:8787", running: true,
    health: { uptimeSec: 5, providers: 10, activeModels: 3, keys: 0, dataDir: "/data" },
    enabledProviders: 0, session: { authRequired: false },
    compression: { modes: [{ mode: "light", ready: true }] },
    tunnelBinaries: { cloudflared: null, ngrok: "/usr/bin/ngrok", tailscale: null },
  });
  const byName = Object.fromEntries(checks.map((c) => [c.name, c.status]));
  assert.equal(byName["server-running"], "ok");
  assert.equal(byName["providers-enabled"], "warn");
  assert.equal(byName["router-keys"], "warn");
  assert.equal(byName["panel-password"], "warn");
  assert.equal(byName["tunnel-binaries"], "ok");
  const down = doctorChecks({
    version: "1.1.2", nodeVersion: "v20", binary: "", panel: false,
    platform: "linux", arch: "x64", addr: "127.0.0.1:8787", running: false, tunnelBinaries: {},
  });
  assert.equal(down.find((c) => c.name === "server-running").status, "fail");
  assert.equal(down.find((c) => c.name === "packaged-binary").status, "fail");
});

test("translator converts both directions locally", () => {
  const anthropic = translateLocal("openai-to-anthropic", {
    model: "m", messages: [{ role: "system", content: "be brief" }, { role: "user", content: "hi" }],
  });
  assert.equal(anthropic.system, "be brief");
  assert.deepEqual(anthropic.messages, [{ role: "user", content: "hi" }]);
  assert.equal(anthropic.max_tokens, 1024);
  const openai = translateLocal("anthropic-to-openai", {
    model: "m", system: "be brief", max_tokens: 50, messages: [{ role: "user", content: [{ type: "text", text: "hi" }] }],
  });
  assert.deepEqual(openai.messages, [
    { role: "system", content: "be brief" }, { role: "user", content: "hi" },
  ]);
  const response = translateLocal("anthropic-to-openai", {
    type: "message", model: "m", content: [{ type: "text", text: "yo" }], stop_reason: "end_turn",
  });
  assert.equal(extractChatText(response), "yo");
  assert.throws(() => translateLocal("openai-to-gemini", {}), /Unknown translation/);
});

test("eval cases parse and score", () => {
  const cases = parseEvalCases('{"prompt":"2+2?","expect":"4"}\n{"message":"hi"}\n');
  assert.deepEqual(cases, [{ prompt: "2+2?", expect: "4" }, { prompt: "hi", expect: "" }]);
  assert.equal(parseEvalCases('[{"prompt":"x","contains":"y"}]')[0].expect, "y");
  assert.throws(() => parseEvalCases('{"nope":1}'), /no prompt/);
  assert.equal(scoreEvalCase({ expect: "Paris" }, "paris."), true);
  assert.equal(scoreEvalCase({ expect: "Paris" }, "London"), false);
  assert.equal(scoreEvalCase({ expect: "" }, "anything"), true);
  assert.equal(scoreEvalCase({ expect: "" }, "  "), false);
});

test("simulate picks first enabled combo candidate and labels estimate", () => {
  const result = simulateRoute({
    model: "trio",
    combos: [{ name: "trio", strategy: "priority", models: ["off/m1", "on/m2"] }],
    providers: [{ slug: "off", enabled: false }, { slug: "on", enabled: true, hasApiKey: true }],
  });
  assert.equal(result.kind, "combo");
  assert.equal(result.picked, "on/m2");
  const direct = simulateRoute({ model: "off/m1", combos: [], providers: [{ slug: "off", enabled: false }] });
  assert.equal(direct.picked, null);
  assert.match(direct.note, /disabled/);
  const auto = simulateRoute({ model: "auto", combos: [], providers: [] });
  assert.equal(auto.picked, null);
});

test("tunnel helpers find binaries and urls, missing binary is empty", () => {
  assert.equal(findBinary("wowrouter-no-such-binary-xyz", { PATH: "/usr/bin:/bin" }), "");
  assert.ok(findBinary("node", process.env));
  assert.equal(
    extractTunnelUrl("cloudflared", "INF | https://calm-river-1234.trycloudflare.com |"),
    "https://calm-river-1234.trycloudflare.com",
  );
  assert.equal(extractTunnelUrl("ngrok", "url=https://ab12.ngrok-free.app"), "https://ab12.ngrok-free.app");
  assert.equal(extractTunnelUrl("tailscale", "https://host.tail1234.ts.net"), "https://host.tail1234.ts.net");
  assert.deepEqual(TUNNELS.cloudflared.args("127.0.0.1:8787"), ["tunnel", "--url", "http://127.0.0.1:8787"]);
});

test("backup export shape excludes secrets and unconfigured providers", async () => {
  const calls = [];
  const fakeApi = async (opts, method, requestPath) => {
    calls.push(`${method} ${requestPath}`);
    if (requestPath.startsWith("/api/providers")) {
      return {
        total: 3,
        providers: [
          { slug: "openai", enabled: true, hasApiKey: true, baseUrl: "https://api.openai.com/v1", customHeaders: { Authorization: "Bearer secret" } },
          { slug: "unused", enabled: false, hasApiKey: false, accountCount: 0 },
          { slug: "groq", enabled: false, hasApiKey: true, baseUrl: "" },
        ],
      };
    }
    if (requestPath === "/api/keys") return { keys: [{ name: "cli", prefix: "sk-wr-abc", monthlyBudgetUsd: 5, secret: "never" }] };
    if (requestPath === "/api/fallbacks") return { fallbacks: [{ name: "trio", models: ["openai/gpt"], strategy: "priority", weights: [] }] };
    if (requestPath === "/api/settings") return { features: { compression: "light", cache: true } };
    if (requestPath === "/api/guards") return { chaos: false, rpm: 0 };
    if (requestPath === "/api/webhooks") return { webhooks: [{ url: "https://example.com/hook", enabled: true, hint: "x" }] };
    throw new Error(`unexpected ${requestPath}`);
  };
  const backup = await collectBackup({ addr: "127.0.0.1:8787" }, fakeApi);
  assert.equal(backup.kind, "wowrouter-config-backup");
  assert.equal(backup.secretsExcluded, true);
  assert.deepEqual(backup.providers.map((p) => p.slug), ["openai", "groq"]);
  assert.equal(JSON.stringify(backup).includes("Bearer secret"), false);
  assert.equal(JSON.stringify(backup).includes("never"), false);
  assert.equal(backup.keys[0].monthlyBudgetUsd, 5);
  assert.equal(backup.combos[0].name, "trio");
  assert.equal(backup.settings.features.compression, "light");
  assert.ok(calls.includes("GET /api/guards"));

  const parsed = parseBackup(JSON.stringify(backup), "b.json");
  assert.equal(parsed.providers.length, 2);
  assert.throws(() => parseBackup("{}", "x.json"), /not a wowrouter config backup/);

  const applied = [];
  const applyApi = async (opts, method, requestPath, body) => {
    applied.push(`${method} ${requestPath}`);
    if (requestPath === "/api/keys") return { id: "k1", secret: "sk-new" };
    if (requestPath === "/api/webhooks" && method === "GET") return { webhooks: [] };
    return {};
  };
  const results = await applyBackup({ addr: "127.0.0.1:8787" }, parsed, applyApi);
  assert.equal(results.errors.length, 0);
  assert.equal(results.keys[0].secret, "sk-new");
  assert.ok(applied.includes("PUT /api/providers/openai"));
  assert.ok(applied.includes("POST /api/fallbacks"));
  assert.ok(applied.includes("PUT /api/settings/features"));
});

test("buildBackup tolerates empty api shapes", () => {
  const backup = buildBackup({}, "127.0.0.1:8787");
  assert.deepEqual(backup.providers, []);
  assert.equal(backup.settings.features && typeof backup.settings.features, "object");
});

test("update check compares versions with mocked registry", async () => {
  assert.equal(compareVersions("1.1.2", "1.2.0"), -1);
  assert.equal(compareVersions("1.2.0", "1.2.0"), 0);
  assert.equal(compareVersions("2.0.0", "1.9.9"), 1);
  const info = await checkUpdate(async () => ({ ok: true, json: async () => ({ version: "9.9.9" }) }), "1.1.2");
  assert.equal(info.updateAvailable, true);
  assert.match(info.command, /npm install -g wowrouter/);
  await assert.rejects(
    checkUpdate(async () => { throw new Error("offline"); }, "1.1.2"),
    /Could not reach the npm registry/,
  );
});

test("tunnel, sync and remote bind parse", () => {
  const tunnel = parseArgs(["tunnel", "start", "cloudflared", "--json"]);
  assert.equal(tunnel.subcommand, "start");
  assert.deepEqual(tunnel.positional, ["cloudflared"]);
  const sync = parseArgs(["sync", "export", "--passphrase", "x", "--file", "bundle.json"]);
  assert.equal(sync.passphrase, "x");
  assert.equal(sync.file, "bundle.json");
  const remote = parseArgs(["--allow-remote", "--addr", "0.0.0.0:8787"]);
  assert.equal(remote.allowRemote, true);
  assert.equal(remote.addr, "0.0.0.0:8787");
});

test("backup subcommands and flags parse", () => {
  assert.ok(COMMANDS.includes("backup"));
  const list = parseArgs(["backup", "--json"]);
  assert.equal(list.command, "backup");
  assert.equal(list.subcommand, "");
  const create = parseArgs(["backup", "create", "--json"]);
  assert.equal(create.subcommand, "create");
  const restore = parseArgs(["backup", "restore", "wowrouter-20261214T131631Z-a1b2c3", "--yes", "--password", "secret123", "--json"]);
  assert.equal(restore.subcommand, "restore");
  assert.deepEqual(restore.positional, ["wowrouter-20261214T131631Z-a1b2c3"]);
  assert.equal(restore.yes, true);
  assert.equal(restore.password, "secret123");
  const download = parseArgs(["backup", "download", "wowrouter-20261214T131631Z-a1b2c3", "--out", "snap.db"]);
  assert.equal(download.out, "snap.db");
  assert.equal(download.yes, false);
  const upload = parseArgs(["backup", "upload", "--file", "snap.db", "--json"]);
  assert.equal(upload.file, "snap.db");
  const del = parseArgs(["backup", "delete", "wowrouter-20261214T131631Z-a1b2c3"]);
  assert.equal(del.subcommand, "delete");
  assert.throws(() => parseArgs(["backup", "download", "x", "--out"]), /--out needs/);
});

test("keys policy flags and templates parse", () => {
  const create = parseArgs(["keys", "create", "--name", "ci", "--budget", "10",
    "--scopes", "chat,models", "--models", "a/m1,b/m2", "--providers", "openai,groq",
    "--rpm", "60", "--tpm", "100000", "--expires", "2027-01-01T00:00:00Z",
    "--template", "tpl-1", "--json"]);
  assert.equal(create.scopes, "chat,models");
  assert.equal(create.models, "a/m1,b/m2");
  assert.equal(create.providers, "openai,groq");
  assert.equal(create.rpm, "60");
  assert.equal(create.tpm, "100000");
  assert.equal(create.expires, "2027-01-01T00:00:00Z");
  assert.equal(create.template, "tpl-1");
  assert.equal(create.json, true);
  const update = parseArgs(["keys", "update", "key-1", "--rpm", "30"]);
  assert.equal(update.subcommand, "update");
  assert.deepEqual(update.positional, ["key-1"]);
  const templates = parseArgs(["keys", "templates", "create", "--name", "small", "--scopes", "chat"]);
  assert.equal(templates.subcommand, "templates");
  assert.deepEqual(templates.positional, ["create"]);
  assert.equal(parseArgs(["keys", "templates"]).subcommand, "templates");
});

// --- audit expansion: gaps in version/update, eval, chat-text, parse errors ---

const { binaryPath, BUILTIN_EVAL_CASES } = require("./wowrouter.js");

test("audit: compareVersions handles v-prefix, prerelease, and short forms", () => {
  assert.equal(compareVersions("v1.2.3", "1.2.3"), 0);
  assert.equal(compareVersions("1.2", "1.2.0"), 0);
  assert.equal(compareVersions("1.2.3-beta.1", "1.2.3"), 0);
  assert.equal(compareVersions("1.10.0", "1.9.0"), 1);
  assert.equal(compareVersions("garbage", "0.0.1"), -1);
});

test("audit: checkUpdate rejects http errors and missing version", async () => {
  await assert.rejects(
    checkUpdate(async () => ({ ok: false, status: 503 }), "1.0.0"),
    /HTTP 503/,
  );
  await assert.rejects(
    checkUpdate(async () => ({ ok: true, json: async () => ({}) }), "1.0.0"),
    /no version field/,
  );
  const current = await checkUpdate(
    async () => ({ ok: true, json: async () => ({ version: "1.0.0" }) }), "1.0.0",
  );
  assert.equal(current.updateAvailable, false);
  assert.equal(current.latest, "1.0.0");
});

test("audit: extractChatText covers openai, anthropic, and empty shapes", () => {
  assert.equal(extractChatText({ choices: [{ message: { content: "hi" } }] }), "hi");
  assert.equal(
    extractChatText({ choices: [{ message: { content: [{ type: "text", text: "a" }, { type: "text", text: "b" }] } }] }),
    "ab",
  );
  assert.equal(extractChatText({ content: [{ type: "text", text: "yo" }] }), "yo");
  assert.equal(extractChatText({}), "");
  assert.equal(extractChatText(null), "");
  assert.equal(extractChatText({ choices: [] }), "");
});

test("audit: builtin eval cases are well-formed and parse errors are clear", () => {
  assert.ok(BUILTIN_EVAL_CASES.length >= 3);
  for (const c of BUILTIN_EVAL_CASES) {
    assert.ok(c.prompt && c.expect, JSON.stringify(c));
    assert.equal(scoreEvalCase(c, `the answer is ${c.expect}`), true);
  }
  assert.throws(() => parseEvalCases("   "), /empty/);
  assert.throws(() => parseEvalCases('{"prompt":"x"}\nnot json'), /line 2/);
  assert.deepEqual(
    parseEvalCases('{"input":"q1"}\n\n{"message":"q2","contains":"a2"}\n'),
    [{ prompt: "q1", expect: "" }, { prompt: "q2", expect: "a2" }],
  );
});

test("audit: parseArgs missing flag values and help aliases", () => {
  for (const flag of ["--key", "--model", "--message", "--data", "--file", "--name"]) {
    assert.throws(() => parseArgs(["chat", flag]), new RegExp(`${flag} needs`), flag);
  }
  assert.throws(() => parseArgs(["chat", "--bogus"]), /Unknown argument/);
});

test("audit: binaryPath is empty or an existing vendor binary", () => {
  const found = binaryPath();
  assert.equal(typeof found, "string");
  if (found) assert.match(found, /wowrouter(\.exe)?$/);
});

test("audit: simulate auto and unknown combo do not invent a pick", () => {
  const providers = [
    { slug: "on", enabled: true, hasApiKey: true },
    { slug: "off", enabled: false },
  ];
  const unknown = simulateRoute({ model: "nope", combos: [], providers });
  assert.equal(unknown.picked, null);
  const auto = simulateRoute({ model: "auto", combos: [], providers });
  assert.equal(auto.kind, "auto");
  assert.equal(auto.picked, null);
  for (const [model, profile] of [["auto/cheap", "cheap"], ["AUTO/Fast", "fast"], ["auto/eco", "eco"], ["auto/balanced", "balanced"]]) {
    const result = simulateRoute({ model, combos: [], providers });
    assert.equal(result.kind, "auto", model);
    assert.equal(result.profile, profile, model);
    assert.equal(result.picked, null, model);
  }
  // An unknown auto/* name is not a profile; it stays a direct model.
  const bogus = simulateRoute({ model: "auto/bogus", combos: [], providers });
  assert.equal(bogus.kind, "direct");
});
