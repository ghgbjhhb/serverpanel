// 纯格式化工具（无 axios 依赖），供各 view 按需引入。
import type { Server } from "../types";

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

// errMsg 统一错误文案：后端 error 优先，网络异常兜底。
export function errMsg(e: unknown, fallback = "请求失败"): string {
  const r = (e as { response?: { data?: { error?: string } } })?.response?.data?.error;
  if (r) return r;
  if (e instanceof Error && e.message) return e.message;
  return fallback;
}

// copyText 剪贴板兼容：安全上下文用 clipboard API，否则降级 textarea。
export async function copyText(t: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(t);
    return true;
  } catch {
    try {
      const ta = document.createElement("textarea");
      ta.value = t;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      ta.remove();
      return ok;
    } catch {
      return false;
    }
  }
}
