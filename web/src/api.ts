import axios from "axios";
import type { LiveMetrics, Server } from "./types";
// —— 以下类型定义集中在 types.ts，统一从这里 re-export，页面无需关心拆分 ——

export const api = axios.create({ baseURL: "/api/v1" });

// 隐私模式/禁用存储时 localStorage 访问可能抛异常，统一安全包装。
function safeGetItem(key: string): string {
  try { return localStorage.getItem(key) || ""; } catch { return ""; }
}
function safeSetItem(key: string, value: string): void {
  try { localStorage.setItem(key, value); } catch { /* ignore */ }
}
function safeRemoveItem(key: string): void {
  try { localStorage.removeItem(key); } catch { /* ignore */ }
}

export function getToken(): string {
  return safeGetItem("token");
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

// 远程链接（share 临时访问）：终端页创建，给 AI 一条带有效期的命令执行 URL。
export interface ShareLink {
  id: number; server_id: string; label: string;
  expires_at: string; max_uses: number; used_count: number;
  last_used_at: string | null; revoked_at: string | null; created_at: string;
}
export interface ShareLinkCreated {
  id: number; label: string; exec_url: string; info_url: string;
  expires_at: string; max_uses: number;
}
export async function createShareLink(serverID: string, opts: { label: string; ttl_seconds: number; max_uses: number }): Promise<ShareLinkCreated> {
  const { data } = await api.post(`/servers/${serverID}/share-links`, opts);
  return data as ShareLinkCreated;
}
export async function listShareLinks(serverID: string): Promise<ShareLink[]> {
  const { data } = await api.get(`/servers/${serverID}/share-links`);
  return (data?.links ?? []) as ShareLink[];
}
export async function revokeShareLink(serverID: string, linkID: number): Promise<void> {
  await api.delete(`/servers/${serverID}/share-links/${linkID}`);
}

// 面板级 MCP：一个远程 MCP 链接可访问当前面板管理的全部服务器。
export interface MCPLink {
  id: number; label: string; scope: string; expires_at: string;
  project_server_id?: string; project_root?: string;
  last_used_at: string | null; revoked_at: string | null; created_at: string;
}
export interface MCPLinkCreated {
  id: number; label: string; mcp_url: string; expires_at: string;
}
export async function createMCPLink(opts: { label: string; ttl_seconds: number; scope?: string; project_server_id?: string; project_root?: string }): Promise<MCPLinkCreated> {
  const { data } = await api.post("/mcp-links", opts);
  return data as MCPLinkCreated;
}
export async function listMCPLinks(): Promise<MCPLink[]> {
  const { data } = await api.get("/mcp-links");
  return (data?.links ?? []) as MCPLink[];
}
export async function revokeMCPLink(linkID: number): Promise<void> {
  await api.delete(`/mcp-links/${linkID}`);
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
    if (typeof fresh === "string" && fresh) safeSetItem("token", fresh);
    return r;
  },
  (e) => {
    if (e.response?.status === 401 && location.pathname !== "/login") {
      safeRemoveItem("token");
      try { sessionStorage.setItem("auth_expired", "1"); } catch { /* ignore */ }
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
  AlertItem, ApplyRecord, AuditItem, BackupItem, FirewallRule,
  FrpProxy, FrpProxyDraft, MetricRow, RealmRule, SettingsState,
  StatusMonitorBucket, StatusMonitorItem, StatusMonitorReport,
  StatusMonitorNetworkBucket, StatusMonitorNetwork
} from "./types";
// 兼容旧 import：格式化函数仍可从 api 引入，逐步迁往 utils/format。
export { ago, copyText, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct } from "./utils/format";
export { DEFAULT_TIMEZONE, getTimezone, setTimezone } from "./utils/format";
