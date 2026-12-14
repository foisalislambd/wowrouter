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
