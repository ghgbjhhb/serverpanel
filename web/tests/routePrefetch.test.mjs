import test from "node:test";
import assert from "node:assert/strict";
import { createIntentPrefetch } from "../src/utils/routePrefetch.ts";

test("prefetch only requested route and deduplicate in-flight/completed imports", async () => {
  const calls = [];
  const d = createIntentPrefetch({
    "/servers": async () => { calls.push("servers"); return { component: 1 }; },
    "/traffic": async () => { calls.push("traffic"); return { component: 2 }; },
  });
  await Promise.all([d.prefetch("/servers"), d.prefetch("/servers")]);
  await d.prefetch("/servers");
  assert.deepEqual(calls, ["servers"]);
  await d.prefetch("/traffic");
  assert.deepEqual(calls, ["servers", "traffic"]);
  await d.prefetch("/missing");
  assert.equal(calls.length, 2);
});

test("failed preload can be attempted again without poisoning navigation", async () => {
  let count = 0;
  const d = createIntentPrefetch({
    "/servers": async () => { if (++count === 1) throw new Error("network offline"); return "ok"; }
  });
  await assert.rejects(d.prefetch("/servers"), /network offline/);
  assert.equal(await d.prefetch("/servers"), "ok");
  assert.equal(count, 2);
});
