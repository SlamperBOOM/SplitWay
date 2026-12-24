import assert from "node:assert/strict";
import test from "node:test";
import { hasRule, RuleEdits } from "./src/ruleEdits.ts";

const domain = (value) => ({ kind: "domain", value });
const list = {
  id: "list",
  name: "Example",
  version: "v1",
  rules: [domain("api.example.org"), { ...domain("other.example"), comment: "example.org" }],
};

test("a substring or comment does not hide the add action", () => {
  assert.equal(hasRule(list.rules, domain("example.org")), false);
  assert.equal(hasRule(list.rules, domain("API.EXAMPLE.ORG")), true);
  assert.equal(hasRule([{ kind: "ip", value: "192.0.2.1" }], { kind: "cidr", value: "192.0.2.1" }), false);
});

test("Linux executable paths preserve case while Windows paths remain case-insensitive", () => {
  const app = (value) => ({ kind: "app", value });
  assert.equal(hasRule([app("/opt/Client/bin/App")], app("/opt/Client/bin/app")), false);
  assert.equal(hasRule([app("/usr/bin/curl")], app("/usr/bin/curl")), true);
  assert.equal(hasRule([app("C:\\Apps\\Tool.exe")], app("c:\\apps\\tool.exe")), true);
});

test("two rapid deletions use successive snapshots", async () => {
  const edits = new RuleEdits();
  const writes = [];
  const save = async (value) => {
    writes.push(value);
    return { ...value, version: "v" + (writes.length + 1) };
  };
  const removals = list.rules.map((rule) => edits.enqueue(list, (rows) => rows.filter((item) => item.value !== rule.value), save));
  const [, last] = await Promise.all(removals);
  assert.deepEqual(writes.map((w) => [w.version, w.rules.length]), [["v1", 1], ["v2", 0]]);
  assert.deepEqual(last.rules, []);
});

test("a conflict cancels queued edits and allows the reloaded version", async () => {
  const edits = new RuleEdits();
  let calls = 0;
  const stale = async () => {
    calls++;
    throw new Error("RULE_LIST_CHANGED");
  };
  const first = edits.enqueue(list, () => [], stale);
  const second = edits.enqueue(list, () => [], stale);
  await assert.rejects(first, /RULE_LIST_CHANGED/);
  assert.equal(await second, undefined);
  assert.equal(calls, 1);
  const result = await edits.enqueue({ ...list, version: "fresh" }, () => [], async (l) => l);
  assert.equal(result.version, "fresh");
});
