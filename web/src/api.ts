import axios from "axios";
import type { LiveMetrics, Server } from "./types";

export const api = axios.create({ baseURL: "/api/v1" });

export function getToken(): string {
  return localStorage.getItem("token") || "";
}

// wsBase 终端 WS 基址：与页面同源，避免手拼 host 漂移。
export function wsTerminalURL(serverID: string, session: string): string {
  const proto = location.protocol === "https:" ? "wss" : "ws";
  return `${proto}://${location.host}/api/v1/ws/terminal/${serverID}?session=${encodeURIComponent(session)}&token=${encodeURIComponent(getToken())}`;
}

// wsLogsURL 实时日志 WS 基址（流式日志，0.3.0+ Agent 才支持，旧版由调用方回退）。
export function wsLogsURL(serverID: string, session: string): string {
  const proto = location.protocol === "https:" ? "wss" : "ws";
  return `${proto}://${location.host}/api/v1/ws/logs/${serverID}?session=${encodeURIComponent(session)}&token=${encodeURIComponent(getToken())}`;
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
  (r) => r,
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
