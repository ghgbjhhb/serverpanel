import test from "node:test";
import assert from "node:assert/strict";
import { resolveSelectedServers, retainSelectedIds } from "../src/utils/serverSelection.ts";

test("selection survives snapshot replacement and reads the current online status", () => {
  const old = [{ id: "a", status: "online" }, { id: "b", status: "offline" }];
  const ids = ["a", "b"];
  assert.deepEqual(resolveSelectedServers(old, ids), old);
  const latest = [{ id: "b", status: "online" }, { id: "a", status: "offline" }];
  assert.deepEqual(resolveSelectedServers(latest, ids), [latest[1], latest[0]]);
  assert.deepEqual(retainSelectedIds(ids, latest), ids);
});

test("filtering away rows does not remove selections from the full server list", () => {
  const all = [{ id: "a" }, { id: "b" }, { id: "c" }];
  const visible = all.filter(row => row.id === "a");
  assert.deepEqual(visible.map(row => row.id), ["a"]);
  assert.deepEqual(resolveSelectedServers(all, ["a", "b"]), [all[0], all[1]]);
  assert.deepEqual(retainSelectedIds(["a", "b"], all), ["a", "b"]);
});

test("deleted servers are dropped but newly added servers are not selected", () => {
  const latest = [{ id: "b" }, { id: "c" }];
  const ids = retainSelectedIds(["a", "b"], latest);
  assert.deepEqual(ids, ["b"]);
  assert.deepEqual(resolveSelectedServers(latest, ids), [latest[0]]);
});
