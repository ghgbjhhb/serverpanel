import test from "node:test";
import assert from "node:assert/strict";
import { classifyExecResponse } from "../src/utils/execResult.ts";

test("command result must explicitly be ok, not just HTTP 200", () => {
  assert.deepEqual(classifyExecResponse(200, { status: "ok", output: "done" }), {
    ok: true, output: "done"
  });
  for (const [payload, expected] of [
    [{ status: "fail", output: "exit 1" }, "exit 1"],
    [{ status: "busy" }, "busy"],
    [{ status: "unknown" }, "未知命令状态：unknown"],
    [{ output: "stdout but no status" }, "stdout but no status"],
    [null, "未知命令状态：缺失"],
    [{ status: 0 }, "未知命令状态：缺失"]
  ]) {
    const result = classifyExecResponse(200, payload);
    assert.equal(result?.ok, false);
    assert.equal(result?.output, expected);
  }
});

test("202 pending is never counted as completed even if payload says ok", () => {
  assert.equal(classifyExecResponse(202, { status: "ok" }), null);
  assert.equal(classifyExecResponse(202, { status: "pending" }), null);
  assert.equal(classifyExecResponse(200, { status: "pending" }), null);
  assert.deepEqual(classifyExecResponse(503, { status: "ok" }), {
    ok: false, output: "异常 HTTP 状态：503"
  });
});
