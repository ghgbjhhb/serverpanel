import axios from "axios";
import type { LiveMetrics, Server } from "./types";

export const api = axios.create({ baseURL: "/api/v1" });

export function getToken(): string {
  return localStorage.getItem("token") || "";
}

// wsBase 终端 WS 基址：与页面同源，避免手拼 host 漂移。
// 鉴权用一次性 ticket（POST /ws/ticket 凭 JWT 换取，60 秒单次）：
// 浏览器 WebSocket 塞不了 Authorization 头，历史方案把长效 JWT 放 query
// 会进浏览器历史/反代日志；ticket 一次即焚，泄漏窗口极小。
async function wsTicket(serverID: string, purpose: "terminal" | "logs"): Promise<string> {
  const { data } = await api.post("/ws/ticket", { server_id: serverID, purpose });
  if (!data?.ticket) throw new Error("ticket missing");
  return data.ticket as string;
}
function wsURL(kind: string, serverID: string, session: string, ticket: string): string {
  const proto = location.protocol === "https:" ? "wss" : "ws";
  return `${proto}://${location.host}/api/v1/ws/${kind}/${serverID}?session=${encodeURIComponent(session)}&ticket=${encodeURIComponent(ticket)}`;
}
export async function wsTerminalURL(serverID: string, session: string): Promise<string> {
  return wsURL("terminal", serverID, session, await wsTicket(serverID, "terminal"));
}

// wsLogsURL 实时日志 WS 基址（流式日志，0.3.0+ Agent 才支持，旧版由调用方回退）。
export async function wsLogsURL(serverID: string, session: string): Promise<string> {
  return wsURL("logs", serverID, session, await wsTicket(serverID, "logs"));
}

// downloadBackup 鉴权下载：Authorization 头 + blob，避免 token 进 URL 落日志。
export async function downloadBackup(id: number, filename: string): Promise<void> {
  const r = await api.get(`/backups/${id}/download`, { responseType: "blob" });
  const url = URL.createObjectURL(r.data);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 5000);
}

api.interceptors.request.use((cfg) => {
  const tk = getToken();
  if (tk) cfg.headers.Authorization = "Bearer " + tk;
  return cfg;
});

api.interceptors.response.use(
  (r) => {
    // 滑动续期：后端在 token 过半衰期时顺手换新，前端写回 localStorage。
    // 无操作则无新 token，4 小时后自然过期（前端 15s 轮询算活跃）。
    const fresh = r.headers?.["x-refresh-token"];
    if (typeof fresh === "string" && fresh) {
      try { localStorage.setItem("token", fresh); } catch { /* ignore */ }
    }
    return r;
  },
  (e) => {
    if (e.response?.status === 401 && location.pathname !== "/login") {
      localStorage.removeItem("token");
      sessionStorage.setItem("auth_expired", "1");
      location.href = "/login";
    } else if (!e.response) {
      // 离线/超时不断网：交由各页 try/catch 展示空状态，不全局跳转。
      // 只打状态码，不打 URL/message，避免 token/内网信息进控制台。
      console.warn("[api] network fail", e.code ?? "offline");
    }
    throw e;
  }
);

export type { LiveMetrics, Server };
export type {
  AlertItem, AuditItem, BackupItem, FirewallRule,
  FrpProxy, FrpProxyDraft, MetricRow, RealmRule, SettingsState
} from "./types";
// 兼容旧 import：格式化函数仍可从 api 引入，逐步迁往 utils/format。
export { ago, copyText, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct } from "./utils/format";
export { DEFAULT_TIMEZONE, getTimezone, setTimezone } from "./utils/format";
