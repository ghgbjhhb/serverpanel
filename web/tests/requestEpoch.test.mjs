import test from "node:test";
import assert from "node:assert/strict";
import { createRequestEpoch } from "../src/utils/requestEpoch.ts";

test("only latest request can update a server view", async () => {
  const epoch = createRequestEpoch();
  const first = epoch.issue();
  const second = epoch.issue();
  assert.equal(epoch.isCurrent(first), false);
  assert.equal(epoch.isCurrent(second), true);
  epoch.invalidate();
  assert.equal(epoch.isCurrent(second), false);
});

test("old response cannot overwrite a newer server after an asynchronous route change", async () => {
  const epoch = createRequestEpoch();
  const results = [];
  let resolveOld;
  const oldRequest = new Promise(resolve => { resolveOld = resolve; });
  const oldId = epoch.issue();
  const job = oldRequest.then(value => {
    if (epoch.isCurrent(oldId)) results.push(value);
  });
  epoch.invalidate(); // route changed
  const newId = epoch.issue();
  if (epoch.isCurrent(newId)) results.push("server-B");
  resolveOld("server-A");
  await job;
  assert.deepEqual(results, ["server-B"]);
});
