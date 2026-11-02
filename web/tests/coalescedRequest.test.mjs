import test from "node:test";
import assert from "node:assert/strict";
import { createCoalescedRequest } from "../src/utils/coalescedRequest.ts";

test("simultaneous refreshes coalesce and brief repeats reuse the response", async () => {
  let now = 1000;
  let count = 0;
  const fetch = createCoalescedRequest(async key => ({ key, n: ++count }), 1500, () => now);
  const [first, second] = await Promise.all([fetch("authA"), fetch("authA")]);
  assert.strictEqual(first, second);
  assert.equal(count, 1);
  now += 1200;
  assert.strictEqual(await fetch("authA"), first);
  assert.equal(count, 1);
  now += 400;
  assert.equal((await fetch("authA")).n, 2);
});

test("cache cannot bleed across auth sessions, failures may retry", async () => {
  let count = 0;
  const fetch = createCoalescedRequest(async key => {
    if (key === "broken" && ++count === 1) throw Error("offline");
    return key;
  });
  assert.equal(await fetch("alice"), "alice");
  assert.equal(await fetch("bob"), "bob");
  await assert.rejects(fetch("broken"), /offline/);
  assert.equal(await fetch("broken"), "broken");
});
