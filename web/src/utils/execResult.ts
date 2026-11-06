/**
 * A command is successful only after the Agent explicitly reports "ok".
 * 202 means still running, not success; an unknown 200 payload is malformed,
 * not a valid completion signal.
 */
export interface ExecResult {
  ok: boolean;
  output: string;
}

export function classifyExecResponse(httpStatus: number, payload: unknown): ExecResult | null {
  if (httpStatus === 202) return null;
  if (httpStatus !== 200) {
    return { ok: false, output: `异常 HTTP 状态：${httpStatus}` };
  }
  const data = payload && typeof payload === "object"
    ? payload as Record<string, unknown> : {};
  const st = typeof data.status === "string" ? data.status : "";
  const out = typeof data.output === "string" ? data.output : "";
  if (st === "ok") return { ok: true, output: out };
  if (st === "fail" || st === "busy") {
    return { ok: false, output: out || st };
  }
  if (st === "pending") return null;
  return { ok: false, output: out || `未知命令状态：${st || "缺失"}` };
}
