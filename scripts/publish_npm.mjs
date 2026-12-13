import { spawnSync } from "node:child_process";
import { cpSync, existsSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const cli = path.join(root, "packages", "cli");
const DEFAULT_VISIBLE_TIMEOUT_MS = 12 * 60 * 1000;
const DEFAULT_VISIBLE_INTERVAL_MS = 15 * 1000;

export function visibilityTiming(env = process.env) {
  return {
    timeoutMs: positiveInt(env.NPM_PUBLISH_VISIBLE_TIMEOUT_MS, DEFAULT_VISIBLE_TIMEOUT_MS),
    intervalMs: positiveInt(env.NPM_PUBLISH_VISIBLE_INTERVAL_MS, DEFAULT_VISIBLE_INTERVAL_MS),
  };
}

function positiveInt(value, fallback) {
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed <= 0) return fallback;
  return Math.floor(parsed);
}

export function readViewVersion(stdout) {
  const text = String(stdout ?? "").trim();
  if (!text) return "";
  try {
    const parsed = JSON.parse(text);
    if (typeof parsed === "string") return parsed;
    if (Array.isArray(parsed)) {
      const versions = parsed.filter((item) => typeof item === "string" && item.trim());
      return versions.length === 1 ? versions[0] : versions.at(-1) || "";
    }
    if (parsed && typeof parsed === "object" && typeof parsed.version === "string") return parsed.version;
  } catch {
    // npm also prints a bare version when --json is not applied.
  }
  const line = text.split("\n").map((item) => item.trim()).find(Boolean) || "";
  return line.replace(/^"|"$/g, "");
}

export function classifyRegistryView(result, expectedVersion) {
  const stdout = result?.stdout || "";
  const output = `${stdout}\n${result?.stderr || ""}`;
  if ((result?.status ?? 1) === 0) {
    const seen = readViewVersion(stdout);
    if (seen === expectedVersion) return { state: "visible", seen };
    // A pretty-printed JSON array starts with "[". That is npm still shaping
    // the body, not a different published version. Keep waiting.
    if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(seen)) return { state: "missing", seen, output };
    return { state: "mismatch", seen, output };
  }
  if (
    /\bE404\b/.test(output) ||
    /404 Not Found/.test(output) ||
    /not in this registry/.test(output) ||
    /No match found for version/.test(output)
  ) {
    return { state: "missing", output };
  }
  return { state: "error", output };
}

export function publishAccepted(status, output) {
  if (status === 0) return true;
  return /EPUBLISHCONFLICT|previously published versions|cannot publish over the previously published/i.test(output || "");
}

export function packageNameFromSpec(spec) {
  const at = spec.lastIndexOf("@");
  if (at <= 0) return spec;
  return spec.slice(0, at);
}

export function viewForRelease(namedResult, latestResult, expectedVersion, packageName) {
  const named = classifyRegistryView(namedResult, expectedVersion);
  if (named.state !== "visible") return named;
  const latest = classifyRegistryView(latestResult, expectedVersion);
  if (latest.state === "visible") return latest;
  if (latest.state === "mismatch") {
    return {
      state: "tag-lag",
      seen: latest.seen,
      output: `${packageName}@${expectedVersion} is published, but npm view ${packageName} version is ${latest.seen || "unset"}`,
    };
  }
  return latest;
}

export async function waitForVisible({
  expectedVersion,
  view,
  sleep,
  timeoutMs,
  intervalMs,
  now = () => Date.now(),
  log = () => {},
  label,
}) {
  const started = now();
  let last = "the registry did not return this version";
  for (;;) {
    const classified = classifyRegistryView(await view(), expectedVersion);
    if (classified.state === "visible") return classified;
    if (classified.state === "mismatch") {
      const error = new Error(
        `${label} is listed as ${classified.seen || "another version"}, expected ${expectedVersion}`,
      );
      error.code = "VERSION_MISMATCH";
      throw error;
    }
    const detail = String(classified.output || "")
      .trim()
      .split("\n")
      .map((line) => line.trim())
      .filter(Boolean)
      .slice(-3)
      .join(" ");
    if (detail) last = detail;
    const elapsed = now() - started;
    if (elapsed >= timeoutMs) {
      const error = new Error(
        `${label} is not visible on the registry after ${Math.round(timeoutMs / 1000)}s. Last check: ${last}`,
      );
      error.code = "NOT_VISIBLE";
      throw error;
    }
    log(`${label} is not visible yet. Waiting ${Math.round(intervalMs / 1000)}s (${Math.round(elapsed / 1000)}s elapsed).`);
    await sleep(intervalMs);
  }
}

function isDirectRun() {
  const entry = process.argv[1];
  if (!entry) return false;
  try {
    return realpathSync(entry) === realpathSync(fileURLToPath(import.meta.url));
  } catch {
    return false;
  }
}

function run(args, cwd, env) {
  return spawnSync("npm", args, { cwd, env, encoding: "utf8" });
}

function registryView(spec, registry, env) {
  const cache = mkdtempSync(path.join(tmpdir(), "npm-view-"));
  try {
    const args = ["view", spec, "version", "--json", "--prefer-online", "--cache", cache];
    if (registry) args.push("--registry", registry);
    const result = run(args, root, env);
    return {
      status: result.status ?? 1,
      stdout: result.stdout || "",
      stderr: result.stderr || "",
    };
  } finally {
    rmSync(cache, { recursive: true, force: true });
  }
}

async function npmToken(packageName) {
  const requestUrl = process.env.ACTIONS_ID_TOKEN_REQUEST_URL || "";
  const requestToken = process.env.ACTIONS_ID_TOKEN_REQUEST_TOKEN || "";
  if (!requestUrl || !requestToken) {
    console.error("GitHub did not provide an OIDC token. The release job needs id-token: write.");
    process.exit(1);
  }
  const url = new URL(requestUrl);
  url.searchParams.set("audience", "npm:registry.npmjs.org");
  const idResponse = await fetch(url, {
    headers: { Accept: "application/json", Authorization: `Bearer ${requestToken}` },
  });
  const idBody = await idResponse.json().catch(() => ({}));
  if (!idResponse.ok || !idBody.value) {
    console.error(`GitHub refused the OIDC token (${idResponse.status}).`);
    process.exit(1);
  }
  const exchange = await fetch(`https://registry.npmjs.org/-/npm/v1/oidc/token/exchange/package/${packageName}`, {
    method: "POST",
    headers: { Accept: "application/json", Authorization: `Bearer ${idBody.value}` },
  });
  const text = await exchange.text();
  if (!exchange.ok) {
    console.error(`npm trusted publisher rejected the release (${exchange.status}).`);
    console.error(text.slice(0, 500));
    console.error(`On https://www.npmjs.com/package/${packageName}/access add Trusted Publisher: user foisalislambd, repository wowrouter, workflow filename release.yml, environment blank, allowed action npm publish.`);
    process.exit(1);
  }
  const payload = JSON.parse(text);
  if (!payload.token) {
    console.error("npm trusted publisher did not return a publish token.");
    process.exit(1);
  }
  return payload.token;
}

function exitWithViewFailure(spec, label, classified) {
  if (classified.state === "mismatch") {
    console.error(`${spec} on ${label} is ${classified.seen || "a different version"}. Expected the release version.`);
    process.exit(1);
  }
  console.error(`Could not read ${spec} from ${label} before publishing.`);
  process.stderr.write(`${String(classified.output || "").slice(0, 500)}\n`);
  process.exit(1);
}

function inspectRelease(spec, registry, env, expectedVersion) {
  const named = classifyRegistryView(registryView(spec, registry, env), expectedVersion);
  if (named.state !== "visible") return named;
  const packageName = packageNameFromSpec(spec);
  return viewForRelease(
    { status: 0, stdout: JSON.stringify(expectedVersion) },
    registryView(packageName, registry, env),
    expectedVersion,
    packageName,
  );
}

function asRegistryView(classified) {
  if (classified.state === "visible") return { status: 0, stdout: JSON.stringify(classified.seen || "") };
  if (classified.state === "mismatch") return { status: 0, stdout: JSON.stringify(classified.seen || "") };
  if (classified.state === "missing") return { status: 1, stderr: classified.output || "npm error code E404" };
  return { status: 1, stderr: classified.output || "npm view failed" };
}

function acceptPublish(args, cwd, env, spec, label) {
  const result = spawnSync("npm", args, { cwd, env, encoding: "utf8" });
  if (result.stdout) process.stdout.write(result.stdout);
  if (result.stderr) process.stderr.write(result.stderr);
  const output = `${result.stdout || ""}\n${result.stderr || ""}`;
  if (!publishAccepted(result.status ?? 1, output)) process.exit(result.status ?? 1);
  if (/may take a few minutes to become available/i.test(output)) {
    console.log(`${spec} was accepted by ${label} and is still being processed.`);
  } else if ((result.status ?? 1) !== 0) {
    console.log(`${spec} is already recorded by ${label}. Confirming it is visible.`);
  } else {
    console.log(`${spec} was accepted by ${label}. Confirming it is visible.`);
  }
}

async function confirmVisible(spec, registry, env, label, expectedVersion) {
  const timing = visibilityTiming();
  try {
    await waitForVisible({
      expectedVersion,
      view: () => asRegistryView(inspectRelease(spec, registry, env, expectedVersion)),
      sleep: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
      timeoutMs: timing.timeoutMs,
      intervalMs: timing.intervalMs,
      log: console.log,
      label: `${spec} on ${label}`,
    });
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exit(1);
  }
  console.log(`${spec} is visible on ${label}`);
}

async function ensureOnRegistry({ spec, registry, env, cwd, label, expectedVersion, authorize }) {
  const state = inspectRelease(spec, registry, env, expectedVersion);
  if (state.state === "visible") {
    console.log(`${spec} is already on ${label}`);
    return;
  }
  if (state.state === "error" || state.state === "mismatch") exitWithViewFailure(spec, label, state);
  let publishEnv = env;
  let cleanup = () => {};
  if (state.state === "missing" && authorize) {
    const auth = await authorize();
    publishEnv = auth.env;
    cleanup = auth.cleanup;
  }
  try {
    if (state.state === "missing") {
      acceptPublish(["publish", "--access", "public"], cwd, publishEnv, spec, label);
    } else {
      console.log(state.output);
    }
    await confirmVisible(spec, registry, env, label, expectedVersion);
  } finally {
    cleanup();
  }
}

function stagePackage(packageName, source) {
  const stage = mkdtempSync(path.join(tmpdir(), `${packageName}-npm-`));
  cpSync(source, stage, {
    recursive: true,
    filter: (src) => path.basename(src) !== "node_modules",
  });
  const stagedPath = path.join(stage, "package.json");
  const staged = JSON.parse(readFileSync(stagedPath, "utf8"));
  staged.name = packageName;
  writeFileSync(stagedPath, `${JSON.stringify(staged, null, 2)}\n`);
  return stage;
}

async function main() {
  const owner = process.env.GITHUB_REPOSITORY_OWNER || "";
  const repo = process.env.GITHUB_REPOSITORY || "";
  const token = process.env.GITHUB_TOKEN || "";
  if (!owner || !repo || !token) {
    console.error("Publish runs in GitHub Actions, where the repository and GITHUB_TOKEN are set.");
    process.exit(1);
  }

  const pkg = JSON.parse(readFileSync(path.join(cli, "package.json"), "utf8"));
  const version = pkg.version;
  if (pkg.name !== "wowrouter") {
    console.error(`packages/cli must publish as wowrouter, got ${pkg.name}`);
    process.exit(1);
  }
  if (!existsSync(path.join(cli, "panel", "index.html"))) {
    console.error("The web panel was not built into packages/cli/panel.");
    process.exit(1);
  }
  for (const folder of ["win32-x64", "linux-x64", "darwin-x64", "darwin-arm64"]) {
    const dir = path.join(cli, "vendor", folder);
    if (!existsSync(dir)) {
      console.error(`Missing packaged program for ${folder}.`);
      process.exit(1);
    }
  }

  const publicEnv = { ...process.env };
  delete publicEnv.NODE_AUTH_TOKEN;
  delete publicEnv.NPM_TOKEN;

  const npmRegistry = "https://registry.npmjs.org";
  const npmAuth = (packageName) => async () => {
    const tokenFile = path.join(tmpdir(), `${packageName}-npm-${process.pid}.npmrc`);
    writeFileSync(tokenFile, `//registry.npmjs.org/:_authToken=${await npmToken(packageName)}\n`);
    return {
      env: { ...publicEnv, NPM_CONFIG_USERCONFIG: tokenFile },
      cleanup() {
        rmSync(tokenFile, { force: true });
      },
    };
  };

  await ensureOnRegistry({
    spec: `wowrouter@${version}`,
    registry: npmRegistry,
    env: publicEnv,
    cwd: cli,
    label: "npm",
    expectedVersion: version,
    authorize: npmAuth("wowrouter"),
  });

  const airouteStage = stagePackage("airoute", cli);
  try {
    await ensureOnRegistry({
      spec: `airoute@${version}`,
      registry: npmRegistry,
      env: publicEnv,
      cwd: airouteStage,
      label: "npm",
      expectedVersion: version,
      authorize: npmAuth("airoute"),
    });
  } finally {
    rmSync(airouteStage, { recursive: true, force: true });
  }

  for (const packageName of ["wowrouter", "airoute"]) {
    const stage = mkdtempSync(path.join(tmpdir(), `${packageName}-gh-`));
    try {
      cpSync(cli, stage, {
        recursive: true,
        filter: (src) => path.basename(src) !== "node_modules",
      });
      const stagedPath = path.join(stage, "package.json");
      const staged = JSON.parse(readFileSync(stagedPath, "utf8"));
      staged.name = `@${owner}/${packageName}`;
      staged.repository = {
        type: "git",
        url: `https://github.com/${repo}.git`,
      };
      staged.publishConfig = {
        registry: "https://npm.pkg.github.com",
        access: "public",
      };
      writeFileSync(stagedPath, `${JSON.stringify(staged, null, 2)}\n`);
      writeFileSync(
        path.join(stage, ".npmrc"),
        `@${owner}:registry=https://npm.pkg.github.com\n//npm.pkg.github.com/:_authToken=\${NODE_AUTH_TOKEN}\n`,
      );
      const ghEnv = {
        ...process.env,
        NODE_AUTH_TOKEN: token,
        NPM_CONFIG_USERCONFIG: path.join(stage, ".npmrc"),
      };
      await ensureOnRegistry({
        spec: `@${owner}/${packageName}@${version}`,
        registry: "https://npm.pkg.github.com",
        env: ghEnv,
        cwd: stage,
        label: "GitHub Packages",
        expectedVersion: version,
      });
    } finally {
      rmSync(stage, { recursive: true, force: true });
    }
  }
}

if (isDirectRun()) {
  await main();
}
