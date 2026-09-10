import axios from "axios";

export const api = axios.create({ baseURL: "/api/v1" });

api.interceptors.request.use((cfg) => {
  const tk = localStorage.getItem("token");
  if (tk) cfg.headers.Authorization = "Bearer " + tk;
  return cfg;
});

api.interceptors.response.use(
  (r) => r,
  (e) => {
    if (e.response?.status === 401 && location.pathname !== "/login") {
      localStorage.removeItem("token");
      location.href = "/login";
    }
    throw e;
  }
);

export interface LiveMetrics {
  cpu_usage: number; mem_used: number; mem_total: number;
  disks: { path: string; total: number; used: number; usage: number }[];
  net_rx_bps: number; net_tx_bps: number; net_total_rx: number; net_total_tx: number; load1: number; load5: number; load15: number;
  procs: { pid: number; user: string; name: string; cpu: number; mem: number }[]; services?: Record<string, string>;
}

export interface Server {
  id: string; name: string; hostname: string; ipv4: string; ipv6: string;
  os: string; arch: string; agent_version: string; cpu_model: string; cpu_cores: number; mem_total: number; boot_time: number; status: string;
  last_heartbeat: string; last_metrics?: LiveMetrics;
}

export function memPct(s: Server): number {
  const m = s.last_metrics;
  if (!m || !m.mem_total) return 0;
  return (m.mem_used / m.mem_total) * 100;
}

export function fmtBytes(b: number): string {
  if (!b) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return b.toFixed(b >= 100 ? 0 : 1) + " " + u[i];
}

export function fmtBps(b: number): string { return fmtBytes(b) + "/s"; }

export function fmtUptime(bootSec: number): string {
  if (!bootSec) return "—";
  let s = Math.floor(Date.now() / 1000) - bootSec;
  const d = Math.floor(s / 86400); s %= 86400;
  const h = Math.floor(s / 3600); s %= 3600;
  const m = Math.floor(s / 60);
  return (d ? d + "天" : "") + (h ? h + "时" : "") + m + "分";
}

export function ago(s: string): string {
  if (!s) return "—";
  const d = Date.now() - new Date(s).getTime();
  if (d < 0) return "—";
  if (d < 60 * 1000) return Math.floor(d / 1000) + "秒前";
  if (d < 3600 * 1000) return Math.floor(d / 60000) + "分钟前";
  if (d < 86400 * 1000) return Math.floor(d / 3600000) + "小时前";
  return Math.floor(d / 86400000) + "天前";
}

export function fmtAxis(s: string): string {
  const d = new Date(s);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function fmtTime(s: string): string {
  if (!s) return "—";
  return new Date(s).toLocaleString("zh-CN", { hour12: false });
}