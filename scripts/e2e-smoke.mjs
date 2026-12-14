#!/usr/bin/env node
// End-to-end smoke test for the WowRouter server binary.
//
// Builds the server, starts it on a loopback random port with a temp data
// dir, points a custom provider node at a local fake OpenAI upstream started
// by this script, and exercises the real HTTP surface: health probes,
// metrics, panel password + login, router keys and scope denial, chat via
// slug/model, guardrails preview/masking, response-cache headers, MCP
// tools/list + a read tool, backup create/list, and the models list.
//
// No panel build is required: the script never fetches the SPA (the panel
// `public/` icons may be absent in a bare checkout), only API routes.
//
// Usage: node scripts/e2e-smoke.mjs
// Env:
//   WOWROUTER_E2E_GO    go binary to build with (default: "go" on PATH)
//   WOWROUTER_E2E_BIN   prebuilt server binary; skips the build step
//   WOWROUTER_E2E_KEEP  "1" keeps the temp dir (printed) for debugging
//   WOWROUTER_E2E_START_TIMEOUT_MS  health-wait budget (default 180000)
//
// Exit code is nonzero if any check fails. Every check prints PASS/FAIL.

import { spawn, spawnSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import http from "node:http";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const PANEL_PASSWORD = "e2e-panel-password-1";
const UPSTREAM_KEY = "sk-e2e-fake-upstream";

let passed = 0;
let failed = 0;
const failures = [];

function check(name, ok, detail = "") {
  if (ok) {
    passed += 1;
    console.log(`PASS ${name}`);
  } else {
    failed += 1;
    failures.push(name);
    console.log(`FAIL ${name}${detail ? ` -- ${detail}` : ""}`);
  }
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = http.createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

// Fake OpenAI upstream: records what the router sent so checks can prove the
// model id was rewritten and the node API key was used.
function startFakeUpstream() {
  const seen = { chatCount: 0, lastModel: "", lastAuth: "", lastBody: "" };
  const server = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (chunk) => (raw += chunk));
    req.on("end", () => {
      res.setHeader("Content-Type", "application/json");
      if (req.url === "/v1/models") {
        res.end(JSON.stringify({ data: [{ id: "fake-1" }, { id: "fake-2" }] }));
        return;
      }
      if (req.url === "/v1/chat/completions") {
        seen.chatCount += 1;
        seen.lastAuth = req.headers.authorization || "";
        seen.lastBody = raw;
        try {
          seen.lastModel = JSON.parse(raw).model || "";
        } catch {
          seen.lastModel = "";
        }
        res.end(
          JSON.stringify({
            id: "chatcmpl-e2e",
            object: "chat.completion",
            model: seen.lastModel,
            choices: [
              {
                index: 0,
                message: { role: "assistant", content: "ok from fake upstream" },
                finish_reason: "stop",
              },
            ],
            usage: { prompt_tokens: 3, completion_tokens: 4, total_tokens: 7 },
          }),
        );
        return;
      }
      res.statusCode = 404;
      res.end(JSON.stringify({ error: { message: "not found" } }));
    });
  });
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () =>
      resolve({ server, seen, url: `http://127.0.0.1:${server.address().port}` }),
    );
  });
}

// Fatal aborts the remaining checks (build/startup failure) but still
// goes through the summary + nonzero exit below.
function fatal(message) {
  const err = new Error(message);
  err.fatal = true;
  return err;
}

async function main() {
  const tmp = mkdtempSync(path.join(tmpdir(), "wowrouter-e2e-"));
  const dataDir = path.join(tmp, "data");
  let serverProc = null;
  let upstream = null;
  let serverLog = "";

  const cleanup = () => {
    if (serverProc && !serverProc.killed) serverProc.kill("SIGTERM");
    if (upstream) upstream.server.close();
    if (process.env.WOWROUTER_E2E_KEEP === "1") {
      console.log(`kept temp dir: ${tmp}`);
    } else {
      rmSync(tmp, { recursive: true, force: true });
    }
  };
  process.on("SIGINT", () => {
    cleanup();
    process.exit(130);
  });

  try {
    // 1. Build (unless a prebuilt binary was handed in).
    let bin = process.env.WOWROUTER_E2E_BIN || "";
    if (!bin) {
      bin = path.join(tmp, process.platform === "win32" ? "wowrouter.exe" : "wowrouter");
      const go = process.env.WOWROUTER_E2E_GO || "go";
      const build = spawnSync(go, ["build", "-o", bin, "./apps/server/cmd/wowrouter"], {
        cwd: root,
        encoding: "utf8",
        env: process.env,
      });
      check("build server binary", build.status === 0, (build.stderr || "").trim().slice(-500));
      if (build.status !== 0) throw fatal("build failed");
    } else {
      check("build server binary (prebuilt via WOWROUTER_E2E_BIN)", true);
    }

    upstream = await startFakeUpstream();
    const port = await freePort();
    const base = `http://127.0.0.1:${port}`;

    serverProc = spawn(bin, ["-addr", `127.0.0.1:${port}`, "-data", dataDir], {
      cwd: tmp, // no panel dist nearby: API-only, like a bare checkout
      env: { ...process.env },
      stdio: ["ignore", "pipe", "pipe"],
    });
    serverProc.stdout.on("data", (d) => (serverLog += d));
    serverProc.stderr.on("data", (d) => (serverLog += d));
    let exited = null;
    serverProc.on("exit", (code) => (exited = code));

    // Small fetch helper with a cookie jar for the panel session.
    let cookie = "";
    async function req(method, urlPath, { body, headers = {}, useCookie = true } = {}) {
      const res = await fetch(base + urlPath, {
        method,
        headers: {
          ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
          ...(useCookie && cookie ? { Cookie: cookie } : {}),
          ...headers,
        },
        body: body === undefined ? undefined : JSON.stringify(body),
        redirect: "manual",
        signal: AbortSignal.timeout(60000),
      });
      const setCookie = res.headers.get("set-cookie");
      if (setCookie) {
        const pair = setCookie.split(";")[0];
        cookie = pair.endsWith("=") || pair.includes("=;") ? "" : pair;
      }
      const text = await res.text();
      let json = null;
      try {
        json = JSON.parse(text);
      } catch {
        /* plain-text probe */
      }
      return { status: res.status, headers: res.headers, text, json };
    }

    // Wait for health. A fresh data dir syncs the whole provider catalog
    // into SQLite before listening, which can take a while on a loaded
    // machine, so allow up to 3 minutes (override for slow runners).
    const startTimeoutMs = Number(process.env.WOWROUTER_E2E_START_TIMEOUT_MS) || 180000;
    const startDeadline = Date.now() + startTimeoutMs;
    let healthy = false;
    while (Date.now() < startDeadline && !healthy) {
      if (exited !== null) break;
      try {
        const r = await req("GET", "/health");
        healthy = r.status === 200;
      } catch {
        await new Promise((r) => setTimeout(r, 200));
      }
    }
    check("server starts and /health answers", healthy, serverLog.trim().slice(-500));
    if (!healthy) {
      if (serverLog) console.log(`--- server log ---\n${serverLog.trim().slice(-2000)}`);
      throw fatal("server did not become healthy");
    }

    // 2. Probes + metrics.
    let r = await req("GET", "/health");
    check("GET /health", r.status === 200 && r.json?.status === "ok", `${r.status} ${r.text}`);
    r = await req("GET", "/livez");
    check("GET /livez", r.status === 200 && r.text.trim() === "ok", `${r.status} ${r.text}`);
    r = await req("GET", "/readyz");
    check("GET /readyz", r.status === 200 && r.text.trim() === "ok", `${r.status} ${r.text}`);
    r = await req("GET", "/metrics");
    check(
      "GET /metrics (prometheus)",
      r.status === 200 && r.text.includes("wowrouter_up 1") && r.text.includes("wowrouter_store_up 1"),
      `${r.status} ${r.text.slice(0, 200)}`,
    );

    // 3. Panel password set, logout, locked API, login.
    r = await req("PUT", "/api/settings/auth", {
      body: { enabled: true, password: PANEL_PASSWORD },
    });
    check("panel password set", r.status === 200 && r.json?.authRequired === true, `${r.status} ${r.text}`);
    r = await req("DELETE", "/api/session");
    check("panel logout", r.status === 204, `${r.status} ${r.text}`);
    cookie = "";
    r = await req("GET", "/api/keys", { useCookie: false });
    check("panel API locked without session", r.status === 401, `${r.status} ${r.text}`);
    r = await req("POST", "/api/session", { body: { password: "wrong-password" }, useCookie: false });
    check("panel login rejects wrong password", r.status === 401, `${r.status} ${r.text}`);
    r = await req("POST", "/api/session", { body: { password: PANEL_PASSWORD }, useCookie: false });
    check(
      "panel login",
      r.status === 200 && r.json?.authenticated === true && cookie.includes("wowrouter_session="),
      `${r.status} ${r.text}`,
    );
    r = await req("GET", "/api/session");
    check(
      "panel session authenticated",
      r.status === 200 && r.json?.authenticated === true && r.json?.authRequired === true,
      `${r.status} ${r.text}`,
    );

    // 4. Router keys: one unrestricted, one chat-only (for scope denial).
    r = await req("POST", "/api/keys", { body: { name: "e2e-main" } });
    const mainKey = r.json?.secret || "";
    check("create router key", r.status === 201 && mainKey.length > 8, `${r.status} ${r.text}`);
    r = await req("POST", "/api/keys", { body: { name: "e2e-chat-only", scopes: ["chat"] } });
    const chatOnlyKey = r.json?.secret || "";
    check("create scoped router key", r.status === 201 && chatOnlyKey.length > 8, `${r.status} ${r.text}`);
    const auth = (key) => ({ Authorization: `Bearer ${key}` });

    // 5. Custom provider node -> fake upstream.
    r = await req("POST", "/api/provider-nodes", {
      body: {
        name: "E2E Fake",
        slug: "e2e-fake",
        protocol: "openai",
        baseUrl: `${upstream.url}/v1`,
        apiKey: UPSTREAM_KEY,
        models: ["fake-1"],
      },
    });
    check(
      "create custom provider node (key not echoed)",
      r.status === 201 && r.json?.slug === "e2e-fake" && !r.text.includes(UPSTREAM_KEY),
      `${r.status} ${r.text}`,
    );

    // 6. Models list includes the node model.
    r = await req("GET", "/v1/models", { headers: auth(mainKey), useCookie: false });
    const modelIDs = (r.json?.data || []).map((m) => m.id);
    check(
      "GET /v1/models lists node model",
      r.status === 200 && modelIDs.includes("e2e-fake/fake-1"),
      `${r.status} ${modelIDs.slice(0, 5).join(",")}`,
    );

    // 7. Scope denial: chat-only key cannot list models; no key at all 401s.
    r = await req("GET", "/v1/models", { headers: auth(chatOnlyKey), useCookie: false });
    check(
      "key scope denial (chat-only key on /v1/models)",
      r.status === 403 && r.text.includes("insufficient_scope"),
      `${r.status} ${r.text}`,
    );
    r = await req("GET", "/v1/models", { useCookie: false });
    check("gateway rejects missing key", r.status === 401, `${r.status} ${r.text}`);

    // 8. Chat via slug/model; upstream sees rewritten model + node key.
    //    Enable the exact response cache first so step 9 can hit it.
    r = await req("PUT", "/api/settings/features", {
      body: { compression: "off", cache: true, cacheTtl: 300, memory: false },
    });
    check("enable response cache feature", r.status === 200 && r.json?.cache === true, `${r.status} ${r.text}`);

    const chatBody = {
      model: "e2e-fake/fake-1",
      messages: [{ role: "user", content: "hello e2e" }],
    };
    const before = upstream.seen.chatCount;
    r = await req("POST", "/v1/chat/completions", {
      body: chatBody,
      headers: auth(mainKey),
      useCookie: false,
    });
    check(
      "chat via slug/model",
      r.status === 200 && r.text.includes("ok from fake upstream"),
      `${r.status} ${r.text.slice(0, 300)}`,
    );
    check(
      "upstream saw rewritten model and node key",
      upstream.seen.chatCount === before + 1 &&
        upstream.seen.lastModel === "fake-1" &&
        upstream.seen.lastAuth === `Bearer ${UPSTREAM_KEY}`,
      `count=${upstream.seen.chatCount} model=${upstream.seen.lastModel}`,
    );

    // 9. Cache headers: identical repeat is served from cache, upstream idle.
    const countAfterFirst = upstream.seen.chatCount;
    r = await req("POST", "/v1/chat/completions", {
      body: chatBody,
      headers: auth(mainKey),
      useCookie: false,
    });
    check(
      "cache header on repeat chat (X-WowRouter-Cache: hit)",
      r.status === 200 &&
        r.headers.get("x-wowrouter-cache") === "hit" &&
        upstream.seen.chatCount === countAfterFirst,
      `${r.status} header=${r.headers.get("x-wowrouter-cache")} upstream=${upstream.seen.chatCount}`,
    );

    // 10. Guardrails preview masks PII + credentials.
    r = await req("POST", "/api/guardrails/test", {
      body: { text: "mail me at jane.doe@example.com, key sk-1234567890abcdefghij" },
    });
    check(
      "guardrails preview masks email and credential",
      r.status === 200 &&
        typeof r.json?.masked === "string" &&
        !r.json.masked.includes("jane.doe@example.com") &&
        !r.json.masked.includes("sk-1234567890abcdefghij") &&
        r.json?.report?.modified === true,
      `${r.status} ${r.text.slice(0, 300)}`,
    );

    // 11. MCP tools/list + a read tool (health / list_models).
    const mcp = (method, params, id) =>
      req("POST", "/mcp", {
        body: { jsonrpc: "2.0", id, method, params },
        headers: auth(mainKey),
        useCookie: false,
      });
    r = await mcp("tools/list", {}, 1);
    const tools = r.json?.result?.tools || [];
    check(
      "MCP tools/list",
      r.status === 200 && tools.length > 10 && tools.some((t) => t.name === "list_models"),
      `${r.status} tools=${tools.length}`,
    );
    r = await mcp("tools/call", { name: "health", arguments: {} }, 2);
    check(
      "MCP read tool call (health)",
      r.status === 200 && r.text.includes("wowrouter ok") && !r.json?.error,
      `${r.status} ${r.text.slice(0, 300)}`,
    );
    r = await mcp("tools/call", { name: "list_models", arguments: {} }, 3);
    check(
      "MCP read tool call (list_models)",
      r.status === 200 && r.text.includes("e2e-fake/fake-1") && !r.json?.error,
      `${r.status} ${r.text.slice(0, 300)}`,
    );

    // 12. Backup create + list.
    r = await req("POST", "/api/backups", { body: {} });
    const backupID = r.json?.backup?.id || "";
    check("backup create", r.status === 201 && backupID !== "", `${r.status} ${r.text.slice(0, 300)}`);
    r = await req("GET", "/api/backups");
    const backups = r.json?.backups || [];
    check(
      "backup list contains created backup",
      r.status === 200 && backups.some((b) => b.id === backupID),
      `${r.status} ${r.text.slice(0, 300)}`,
    );

    // 13. Metrics still scrape after password set (loopback exemption) and
    //     count gateway traffic.
    r = await req("GET", "/metrics", { useCookie: false });
    check(
      "metrics after panel password (loopback scrape)",
      r.status === 200 && r.text.includes('route="gateway"'),
      `${r.status} ${r.text.slice(0, 200)}`,
    );
  } catch (err) {
    if (!err?.fatal) {
      check("e2e script completed without exception", false, String(err?.stack || err));
    }
    if (serverLog) console.log(`--- server log ---\n${serverLog.trim().slice(-2000)}`);
  } finally {
    cleanup();
  }

  console.log(`\ne2e-smoke: ${passed} passed, ${failed} failed`);
  if (failed > 0) {
    console.log(`failing checks: ${failures.join("; ")}`);
    process.exit(1);
  }
}

await main();
