import { api, getToken, type AlertItem } from "../api";
import { createCoalescedRequest } from "../utils/coalescedRequest";

export interface AlertSnapshot { items: AlertItem[]; firing: number }

// 10 秒复用窗口：App.vue 与 Dashboard.vue 各自 30 秒轮询存在相位差，
// 若仅复用 1.5 秒会每隔一段时间重复发出请求。
// force 通过临时更换 cache key 实现：强制请求使用独立 key，不会命中旧缓存。
const retrieve = createCoalescedRequest(async (_authKey: string): Promise<AlertSnapshot> => {
  const { data } = await api.get("/alerts");
  const items: AlertItem[] = data.items ?? [];
  return { items, firing: data.firing ?? items.length };
}, 10000);

let forceSeq = 0;

/** Coalesce the shell and dashboard's simultaneous 30-second alert polling. */
export async function loadSharedAlerts(force = false): Promise<AlertSnapshot> {
  const key = getToken();
  if (!key) throw new Error("not signed in");
  // 强制刷新用带序号的 key 绕过旧缓存；同时并发的强制调用仍会合并。
  return retrieve(force ? `${key}#force${++forceSeq}` : key);
}

/** 手动刷新：显式跳过 10 秒复用窗口，强制重新拉取告警。 */
export function refreshSharedAlerts(): Promise<AlertSnapshot> {
  return loadSharedAlerts(true);
}
