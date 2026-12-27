import assert from "node:assert/strict";
import test from "node:test";
import { appendTraffic, sampleLifetime, SessionFeed } from "./src/traffic.ts";

const start = Date.parse("2026-12-15T12:00:00Z");
const proxy = (ms, bytesUp = 100, bytesDown = 200, trafficEpoch = "one") => ({
  bytesUp,
  bytesDown,
  trafficEpoch,
  trafficState: "available",
  sampledAt: new Date(start + ms).toISOString(),
});
const empty = { samples: [] };

test("the first proxy reading supplies totals, the next reading uses elapsed time", () => {
  const first = appendTraffic(empty, proxy(0));
  assert.deepEqual(first.last, proxy(0));
  assert.deepEqual(first.samples, []);
  const second = appendTraffic(first, proxy(1500, 250, 500));
  assert.deepEqual(second.samples, [{ up: 100, down: 200 }]);
  assert.strictEqual(appendTraffic(second, proxy(1500, 250, 500)), second);
  assert.strictEqual(appendTraffic(second, proxy(500)), second);
});

test("zero bytes and idle counters are valid measurements", () => {
  const first = appendTraffic(empty, proxy(0, 0, 0));
  const idle = appendTraffic(first, proxy(1000, 0, 0));
  assert.deepEqual(idle.samples, [{ up: 0, down: 0 }]);
  assert.equal(sampleLifetime(idle.last, start + 1000), 3000);
});

test("a new epoch, data loss, or a gap of at least three seconds clears the rate", () => {
  const first = appendTraffic(empty, proxy(0));
  const second = appendTraffic(first, proxy(1000, 110, 220));
  for (const next of [proxy(2000, 900, 1000, "two"), proxy(4000, 200, 300), proxy(4001, 200, 300)]) {
    const fresh = appendTraffic(second, next);
    assert.deepEqual(fresh.samples, []);
    assert.deepEqual(fresh.last, next);
  }
  for (const trafficState of ["waiting", "unavailable"]) {
    const missing = appendTraffic(second, { trafficState, trafficEpoch: "one", bytesUp: 0, bytesDown: 0 });
    assert.deepEqual(missing, empty);
    assert.deepEqual(appendTraffic(missing, proxy(2000, 200, 300)).samples, []);
  }
});

test("stale or absent proxy samples never supply placeholder zeroes", () => {
  assert.equal(sampleLifetime(proxy(0), start + 2999), 1);
  assert.equal(sampleLifetime(proxy(0), start + 3000), 0);
  assert.equal(sampleLifetime({ bytesUp: 0, bytesDown: 0 }, start), 0);
  assert.equal(sampleLifetime({ ...proxy(0), trafficState: "unavailable" }, start), 0);
  assert.equal(sampleLifetime({ ...proxy(0), sampledAt: undefined }, start), 0);
  assert.equal(sampleLifetime({ ...proxy(0), sampledAt: "bad" }, start), 0);
  assert.equal(sampleLifetime({ ...proxy(0), trafficState: "waiting", sampledAt: undefined }, start), 3000);
});

test("AmneziaWG and OpenVPN keep their existing per-event deltas and counter reset", () => {
  const first = appendTraffic(empty, { bytesUp: 100, bytesDown: 500 });
  const next = appendTraffic(first, { bytesUp: 150, bytesDown: 501 });
  assert.deepEqual(next.samples, [{ up: 50, down: 1 }]);
  assert.deepEqual(appendTraffic(next, { bytesUp: 0, bytesDown: 55 }).samples, []);
});

const connected = (trafficEpoch) => ({ state: "Connected", attempt: 0, profileId: "proxy", trafficEpoch, trafficState: "waiting" });
const snapshot = (epoch, ms, up, down) => ({ ...connected(epoch), ...proxy(ms, up, down, epoch), startedAt: new Date(start).toISOString() });
const deferred = () => {
  let resolve;
  const promise = new Promise((done) => { resolve = done; });
  return { promise, resolve };
};

test("a startup event can overtake its snapshot without losing the session start", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  const read = deferred();
  const refresh = feed.refresh(() => read.promise);
  feed.traffic(proxy(2000, 900, 1100));
  read.resolve(snapshot("one", 0, 0, 0));
  await refresh;
  assert.deepEqual(status, snapshot("one", 2000, 900, 1100));
  feed.traffic(proxy(1000));
  feed.traffic(proxy(3000, 300, 400, "other"));
  assert.equal(status.bytesUp, 900);
  assert.equal(status.bytesDown, 1100);
});

test("reconnecting the same profile invalidates pending reads and stale proxy events", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  feed.state(connected("one"));
  const read = deferred();
  const refresh = feed.refresh(() => read.promise);
  feed.traffic(proxy(500));
  feed.state({ state: "Reconnecting", profileId: "proxy", attempt: 1 });
  assert.equal(status.bytesUp, 0);
  assert.equal(status.trafficEpoch, undefined);
  feed.state(connected("two"));
  feed.traffic(proxy(1800, 9000, 7000));
  read.resolve(snapshot("one", 1000, 700, 800));
  await refresh;
  assert.equal(status.trafficEpoch, "two");
  assert.equal(status.trafficState, "waiting");
  assert.equal(status.bytesDown, 0);
});

test("losing IPC invalidates the pending status reply and discards all counters", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  feed.state(connected("one"));
  feed.traffic(proxy(2000));
  const read = deferred();
  const refresh = feed.refresh(() => read.promise);
  feed.reset();
  read.resolve(snapshot("one", 3500, 700, 800));
  await refresh;
  assert.equal(status.state, "Disconnected");
  assert.equal(status.bytesDown, 0);
  assert.equal(status.sampledAt, undefined);
});

test("an unavailable event hides a pending snapshot and allows later recovery", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  feed.state(connected("one"));
  const read = deferred();
  const refresh = feed.refresh(() => read.promise);
  feed.traffic({ trafficEpoch: "one", trafficState: "unavailable", bytesUp: 0, bytesDown: 0 });
  read.resolve(snapshot("one", 0, 600, 700));
  await refresh;
  assert.equal(status.trafficState, "unavailable");
  assert.equal(status.sampledAt, undefined);
  feed.traffic(proxy(2000, 750, 900));
  assert.equal(status.trafficState, "available");
  assert.equal(status.bytesUp, 750);
});

test("the connected event owns the epoch even when a stale snapshot returns afterward", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  feed.state(connected("two"));
  feed.traffic(proxy(1500, 130, 230, "two"));
  await feed.refresh(async () => snapshot("one", 0, 900, 1000));
  assert.equal(status.trafficEpoch, "two");
  await feed.refresh(async () => snapshot("two", 1000, 120, 220));
  assert.equal(status.bytesDown, 230);
});

test("failover drops the previous profile's error and ignores its pending snapshot", async () => {
  let status;
  const feed = new SessionFeed((next) => { status = next; });
  const primary = { state: "Reconnecting", profileId: "primary", attempt: 2 };
  const error = { code: "VERIFY_FAILED", message: "Primary failed" };
  feed.state({ ...primary, error });
  feed.state({ ...primary, attempt: 3 });
  assert.deepEqual(status.lastError, error);

  const read = deferred();
  const refresh = feed.refresh(() => read.promise);
  const backup = { state: "Reconnecting", profileId: "backup", attempt: 1 };
  feed.state(backup);
  read.resolve({ ...primary, lastError: error });
  await refresh;
  assert.equal(status.profileId, "backup");
  assert.equal(status.lastError, undefined);

  const unavailable = { code: "ENGINE_START_FAILED", message: "Backup failed" };
  feed.state({ ...backup, attempt: 2, error: unavailable });
  assert.deepEqual(status.lastError, unavailable);
});
