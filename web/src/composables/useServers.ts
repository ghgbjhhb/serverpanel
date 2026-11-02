// 共享服务器数据：缓存 + 可见性暂停 + 错误收敛，代替各页各自轮询 /servers。
import { onMounted, onUnmounted, ref, watch } from "vue";
import { api, type Server } from "../api";
import { createRequestEpoch } from "../utils/requestEpoch";

const cache = ref<Server[]>([]);
const waiters = new Set<() => void>();
let timer = 0;
let loading = false;
// failed 必须响应式，否则模板错误横幅永不更新。
const failedRef = ref(false);
// Distinguish "first fetch pending" from "server list is really empty".
const readyRef = ref(false);

async function refresh() {
  if (document.hidden || loading) return;
  loading = true;
  try {
    const { data } = await api.get("/servers");
    cache.value = data.items ?? [];
    failedRef.value = false;
  } catch {
    failedRef.value = true;
  } finally {
    readyRef.value = true;
    loading = false;
  }
}

function ensure() {
  if (!timer) {
    void refresh();
    timer = window.setInterval(refresh, 15000);
    document.addEventListener("visibilitychange", onVis);
  }
}

function onVis() {
  if (!document.hidden) void refresh();
}

function release() {
  // 多组件共享：最后一个卸载才停轮询。
  if (waiters.size === 0 && timer) {
    window.clearInterval(timer);
    timer = 0;
    document.removeEventListener("visibilitychange", onVis);
  }
}

/** useServers 全量列表共享：同页多组件只发一份请求。 */
export function useServers() {
  const tick = ref(0);
  const rerender = () => { tick.value++; };
  onMounted(() => {
    ensure();
    waiters.add(rerender);
  });
  onUnmounted(() => {
    waiters.delete(rerender);
    release();
  });
  return { servers: cache, failed: failedRef, ready: readyRef, refresh, tick };
}

/** useServer 单机详情：15s 刷新 + 切机重载，由各详情页复用。 */
export function useServer(getId: () => string) {
  const s = ref<Server | null>(null);
  const error = ref(false);
  const requests = createRequestEpoch();
  let t = 0;
  async function load() {
    const id = getId();
    if (!id || document.hidden) return;
    const request = requests.issue();
    try {
      const { data } = await api.get(`/servers/${id}`);
      if (!requests.isCurrent(request) || getId() !== id) return;
      s.value = data;
      error.value = false;
    } catch {
      if (requests.isCurrent(request) && getId() === id) error.value = true;
    }
  }
  // 切机立即重载：沿用旧数据会让详情头最长 15s 还停留在上一台。
  watch(getId, () => { requests.invalidate(); s.value = null; error.value = false; void load(); });
  onMounted(() => {
    void load();
    t = window.setInterval(load, 15000);
  });
  onUnmounted(() => { requests.invalidate(); window.clearInterval(t); });
  return { server: s, error, reload: load };
}
