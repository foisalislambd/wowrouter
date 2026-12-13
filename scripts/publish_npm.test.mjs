import assert from "node:assert/strict";
import test from "node:test";
import {
  classifyRegistryView,
  packageNameFromSpec,
  publishAccepted,
  readViewVersion,
  viewForRelease,
  visibilityTiming,
  waitForVisible,
} from "./publish_npm.mjs";

test("readViewVersion reads npm --json output", () => {
  assert.equal(readViewVersion('"1.6.0"\n'), "1.6.0");
  assert.equal(readViewVersion('{"version":"1.6.0"}\n'), "1.6.0");
  assert.equal(readViewVersion("1.6.0\n"), "1.6.0");
  assert.equal(readViewVersion('[\n  "1.7.0"\n]\n'), "1.7.0");
  assert.equal(classifyRegistryView({ status: 0, stdout: '[\n  "1.7.0"\n]\n' }, "1.7.0").state, "visible");
  assert.equal(classifyRegistryView({ status: 0, stdout: "[\n" }, "1.7.0").state, "missing");
  assert.equal(readViewVersion(""), "");
});

test("classifyRegistryView separates visible, missing, mismatch, and errors", () => {
  assert.equal(classifyRegistryView({ status: 0, stdout: '"1.6.0"' }, "1.6.0").state, "visible");
  assert.equal(classifyRegistryView({ status: 0, stdout: '"1.5.5"' }, "1.6.0").state, "mismatch");
  assert.equal(
    classifyRegistryView({ status: 1, stderr: "npm error code E404\nNo match found for version 1.6.0" }, "1.6.0").state,
    "missing",
  );
  assert.equal(
    classifyRegistryView({ status: 1, stderr: "npm error 404 'airoute@1.6.0' is not in this registry." }, "1.6.0").state,
    "missing",
  );
  assert.equal(classifyRegistryView({ status: 1, stderr: "npm error code ECONNRESET" }, "1.6.0").state, "error");
});

test("publishAccepted treats npm's processing success and an existing version as accepted", () => {
  assert.equal(publishAccepted(0, "npm notice Your package is being processed and may take a few minutes to become available.\n+ airoute@1.6.0"), true);
  assert.equal(publishAccepted(1, "npm error code EPUBLISHCONFLICT\nYou cannot publish over the previously published versions: 1.6.0"), true);
  assert.equal(publishAccepted(1, "npm error code E404\nnpm trusted publisher rejected the release"), false);
  assert.equal(publishAccepted(1, ""), false);
});

test("the release is visible only when the latest tag matches", () => {
  assert.equal(packageNameFromSpec("airoute@1.6.0"), "airoute");
  assert.equal(packageNameFromSpec("@foisalislambd/airoute@1.6.0"), "@foisalislambd/airoute");
  const published = { status: 0, stdout: '"1.6.0"\n' };
  assert.equal(viewForRelease(published, published, "1.6.0", "airoute").state, "visible");
  const lag = viewForRelease(published, { status: 0, stdout: '"1.5.5"\n' }, "1.6.0", "airoute");
  assert.equal(lag.state, "tag-lag");
  assert.match(lag.output, /npm view airoute version is 1\.5\.5/);
  assert.equal(
    viewForRelease({ status: 1, stderr: "npm error code E404" }, published, "1.6.0", "airoute").state,
    "missing",
  );
});

test("visibilityTiming uses a multi-minute default and accepts overrides", () => {
  assert.deepEqual(visibilityTiming({}), { timeoutMs: 12 * 60 * 1000, intervalMs: 15 * 1000 });
  assert.deepEqual(visibilityTiming({ NPM_PUBLISH_VISIBLE_TIMEOUT_MS: "1000", NPM_PUBLISH_VISIBLE_INTERVAL_MS: "250" }), {
    timeoutMs: 1000,
    intervalMs: 250,
  });
  assert.equal(visibilityTiming({ NPM_PUBLISH_VISIBLE_TIMEOUT_MS: "0" }).timeoutMs, 12 * 60 * 1000);
});

test("waitForVisible returns once the registry lists the version", async () => {
  const views = [
    { status: 1, stderr: "npm error code E404" },
    { status: 1, stderr: "npm error code ECONNRESET" },
    { status: 0, stdout: '"1.6.0"\n' },
  ];
  let time = 0;
  const notes = [];
  const seen = await waitForVisible({
    expectedVersion: "1.6.0",
    view: async () => views.shift(),
    sleep: async (ms) => {
      time += ms;
    },
    timeoutMs: 60,
    intervalMs: 15,
    now: () => time,
    log: (line) => notes.push(line),
    label: "airoute@1.6.0 on npm",
  });
  assert.equal(seen.seen, "1.6.0");
  assert.equal(notes.length, 2);
  assert.equal(time, 30);
});

test("waitForVisible fails when the version stays missing", async () => {
  let time = 0;
  await assert.rejects(
    () =>
      waitForVisible({
        expectedVersion: "1.6.0",
        view: async () => ({ status: 1, stderr: "npm error code E404\nNo match found for version 1.6.0" }),
        sleep: async (ms) => {
          time += ms;
        },
        timeoutMs: 20,
        intervalMs: 10,
        now: () => time,
        label: "airoute@1.6.0 on npm",
      }),
    (error) => error.code === "NOT_VISIBLE" && /airoute@1.6.0 on npm/.test(error.message) && /E404/.test(error.message),
  );
});

test("waitForVisible fails immediately when the registry has a different version", async () => {
  let slept = false;
  await assert.rejects(
    () =>
      waitForVisible({
        expectedVersion: "1.6.0",
        view: async () => ({ status: 0, stdout: '"1.5.5"\n' }),
        sleep: async () => {
          slept = true;
        },
        timeoutMs: 1000,
        intervalMs: 10,
        label: "airoute@1.6.0 on npm",
      }),
    (error) => error.code === "VERSION_MISMATCH" && /1\.5\.5/.test(error.message),
  );
  assert.equal(slept, false);
});
