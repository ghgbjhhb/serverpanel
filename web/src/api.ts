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
  net_rx_bps: number; net_tx_bps: number; load1: number; load5: number; load15: number;
  procs: { pid: number; user: string; name: string; cpu: number; mem: number }[];
}

export interface Server {
  id: string; name: string; hostname: string; ipv4: string; ipv6: string;
  os: string; arch: string; agent_version: string; status: string;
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

export function fmtTime(s: string): string {
  if (!s) return "—";
  return new Date(s).toLocaleString("zh-CN", { hour12: false });
}