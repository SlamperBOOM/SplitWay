import test from "node:test";
import assert from "node:assert/strict";

let run = 0;
async function scene(value, options = "") {
  globalThis.location = { search: "?state=Disconnected&updates=1" + (value ? "&package=" + value : "") + options };
  const { Call, Events } = await import("./src/dev/wails-mock.ts?update=" + ++run);
  const offer = await Call.ByName("CheckReleaseNow");
  const phases = [];
  Events.On("release.progress", ({ data }) => phases.push(data.phase));
  const act = action => Call.ByName("UpdateAction", offer.version, action);
  return { offer, act, phases, call: Call.ByName, events: Events };
}

test("a link-only release cannot start a download", async () => {
  const { offer, act, phases } = await scene("");
  assert.equal(offer.downloadable, false);
  await assert.rejects(act("download"));
  assert.deepEqual(phases, []);
});

test("retry stops at ready or failed until explicit installation", async () => {
  let tick;
  globalThis.window = { setInterval(fn) { tick = fn; } };
  try {
    for (const mode of ["1", "fail"]) {
      const { act, phases } = await scene(mode);
      await act("download");
      tick();
      await act("cancel");
      assert.deepEqual(phases, ["checking", "downloading", "cancelled"]);
      await act("download");
      for (let i = 0; i < 11; i++) tick();
      assert.equal(phases.at(-1), mode === "fail" ? "failed" : "ready");
      assert.ok(!phases.includes("installing"));
      if (mode === "1") {
        await act("install");
        assert.equal(phases.at(-1), "installing");
      }
    }
  } finally {
    delete globalThis.window;
  }
});

test("automatic downloads require consent and a release check, and stop at ready", async () => {
  let tick;
  globalThis.window = { setInterval(fn) { tick = fn; } };
  try {
    const { call, offer, phases } = await scene("1");
    assert.equal((await call("GetSettings")).autoDownload, false);
    await call("SetSettings", { updateCheck: "off" });
    await call("SetSettings", { autoDownload: true });
    assert.equal(await call("Release"), null);
    assert.deepEqual(phases, []);

    await call("SetSettings", { updateCheck: "on" });
    assert.equal((await call("CheckReleaseNow")).version, offer.version);
    assert.deepEqual(phases, ["checking"]);
    for (let i = 0; i < 11; i++) tick();
    assert.equal(phases.at(-1), "ready");
    assert.ok(!phases.includes("installing"));

    await call("DismissRelease", offer.version, false);
    assert.equal(await call("Release"), null);
    assert.equal((await call("CheckReleaseNow")).version, offer.version);
    assert.equal((await call("UpdateProgress")).phase, "ready");
    assert.equal((await call("GetSettings")).skippedVersion, "");
  } finally {
    delete globalThis.window;
  }
});

test("cancel and skip suppress automatic downloads, manual checks remain available", async () => {
  globalThis.window = { setInterval() {} };
  try {
    const { call, offer, act, phases } = await scene("1");
    await call("SetSettings", { autoDownload: true });
    await assert.rejects(act("download"));
    await act("cancel");
    await call("DismissRelease", offer.version, true);
    await call("SetSettings", { updateCheck: "off" });
    await call("SetSettings", { updateCheck: "on" });
    assert.equal((await call("GetSettings")).skippedVersion, offer.version);
    assert.equal(await call("Release"), null);
    assert.equal((await call("CheckReleaseNow")).version, offer.version);
    assert.deepEqual(phases, ["checking", "cancelled"]);
  } finally {
    delete globalThis.window;
  }
});

test("a recovered package matches the offer and waits for confirmation", async () => {
  const { call, phases } = await scene("ready", "&autoDownload=1");
  const release = await call("Release");
  const progress = await call("UpdateProgress");
  assert.equal(release.downloadable, true);
  assert.equal(progress.version, release.version);
  assert.equal(progress.phase, "ready");
  assert.deepEqual(phases, []);
});

test("disabling background downloads cancels only the automatic transfer", async () => {
  globalThis.window = { setInterval() {} };
  try {
    const { call, act, phases } = await scene("1");
    await call("SetSettings", { autoDownload: true });
    await call("SetSettings", { autoDownload: false });
    assert.deepEqual(phases, ["checking", "cancelled"]);
    await act("download");
    await call("SetSettings", { updateCheck: "off" });
    assert.equal(phases.at(-1), "checking");
    await act("cancel");
  } finally {
    delete globalThis.window;
  }
});

test("manual checks preserve the automatic schedule", async () => {
  const { call } = await scene("1");
  const initial = await call("GetSettings");
  assert.equal(initial.lastUpdateSuccess, "");
  assert.equal(initial.updateFailureCount, 0);
  assert.equal(initial.updateRetryAfter, "");
  const settings = await call("SetSettings", {
    lastUpdateCheck: "2026-12-19T10:15:00Z",
    lastUpdateSuccess: "2026-12-19T04:00:00Z",
    updateFailureCount: 2,
    updateRetryAfter: "2026-12-19T11:30:00Z",
  });
  await call("CheckReleaseNow");
  assert.deepEqual(await call("GetSettings"), settings);
});

test("the interactive demo recovers from one failed download, including slow progress", async () => {
  let tick;
  globalThis.window = { setInterval(fn) { tick = fn; } };
  try {
    const { act, phases } = await scene("retry", "&slow=1");
    for (const result of ["failed", "ready"]) {
      await act("download");
      for (let i = 0; i < 21; i++) tick();
      assert.equal(phases.at(-1), result);
    }
    assert.ok(!phases.includes("installing"));
  } finally {
    delete globalThis.window;
  }
});

test("only successful installs change the mock version and suppress subsequent offers", { timeout: 8000 }, async () => {
  const cases = { cancel: "installCancelled", fail: "installFailed", reboot: "reboot", ok: "installed" };
  // Loading a scene sets globalThis.location. Start the timers after all imports.
  const simulations = [];
  for (const [mode, phase] of Object.entries(cases)) {
    simulations.push({ phase, ...await scene("ready", "&install=" + mode) });
  }
  await Promise.all(simulations.map(async ({ phase, call, act, events, offer }) => {
    const original = await call("AppVersion");
    const done = new Promise(resolve => {
      const off = events.On("release.progress", ({ data }) => {
        if (data.phase === "installing") return;
        off();
        resolve(data.phase);
      });
    });
    await act("install");
    assert.equal(await done, phase);
    const installed = phase === "installed";
    assert.equal(await call("AppVersion"), installed ? offer.version : original);
    assert.deepEqual(await call("CheckReleaseNow"), installed ? null : offer);
    assert.deepEqual(await call("Release"), installed ? null : offer);
    if (installed) await assert.rejects(act("download"));
  }));
});
