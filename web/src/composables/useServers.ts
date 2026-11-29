// 共享服务器数据：缓存 + 可见性暂停 + 错误收敛，代替各页各自轮询 /servers。
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from "vue";
import { api, type Server } from "../api";
import { createRequestEpoch } from "../utils/requestEpoch";

const cache = ref<Server[]>([]);
let inFlight: Promise<void> | null = null;
let subscriberCount = 0;
let timer = 0;
// failed 必须响应式，否则模板错误横幅永不更新。
const failedRef = ref(false);
// Distinguish "first fetch pending" from "server list is really empty".
const readyRef = ref(false);

/** 手动刷新可 await 当前请求；force=true 时即使页面隐藏也允许发起。 */
function refresh(force = false): Promise<void> {
  if (inFlight) return inFlight;
  if (!force && document.hidden) return Promise.resolve();
  inFlight = (async () => {
    try {
      const { data } = await api.get("/servers");
      cache.value = data.items ?? [];
      failedRef.value = false;
    } catch {
      failedRef.value = true;
    } finally {
      readyRef.value = true;
    }
  })().finally(() => { inFlight = null; });
  return inFlight;
}

function ensure() {
  if (!timer) {
    void refresh();
    timer = window.setInterval(() => { void refresh(); }, 15000);
    document.addEventListener("visibilitychange", onVis);
  }
}

function onVis() {
  if (!document.hidden) void refresh();
}

function release() {
  // 多组件共享：最后一个卸载才停轮询。
  if (subscriberCount === 0 && timer) {
    window.clearInterval(timer);
    timer = 0;
    document.removeEventListener("visibilitychange", onVis);
  }
}


/** useServers 全量列表共享：同页多组件只发一份请求。 */
export function useServers() {
  onMounted(() => {
    ensure();
    subscriberCount++;
  });
  onUnmounted(() => {
    subscriberCount--;
    release();
  });
  return { servers: cache, failed: failedRef, ready: readyRef, refresh };
}

interface ServerEntry {
  data: ReturnType<typeof ref<Server | null>>;
  error: ReturnType<typeof ref<boolean>>;
  requests: ReturnType<typeof createRequestEpoch>;
  timer: number;
  refs: number;
}

/** 按 serverID 共享：多个详情页组件只维护一份请求、一份快照、一个 15s 定时器。 */
const entries = new Map<string, ServerEntry>();

function entryFor(id: string): ServerEntry {
  let entry = entries.get(id);
  if (!entry) {
    entry = {
      data: ref<Server | null>(null),
      error: ref(false),
      requests: createRequestEpoch(),
      timer: 0,
      refs: 0
    };
    entries.set(id, entry);
  }
  return entry;
}

async function loadEntry(id: string, entry: ServerEntry) {
  if (!id || document.hidden) return;
  const request = entry.requests.issue();
  try {
    const { data } = await api.get(`/servers/${id}`);
    if (!entry.requests.isCurrent(request) || entries.get(id) !== entry) return;
    entry.data.value = data;
    entry.error.value = false;
  } catch {
    if (entry.requests.isCurrent(request) && entries.get(id) === entry) entry.error.value = true;
  }
}

function startEntry(id: string, entry: ServerEntry) {
  if (!entry.timer) {
    entry.timer = window.setInterval(() => { void loadEntry(id, entry); }, 15000);
  }
}

function stopEntry(id: string, entry: ServerEntry) {
  if (entries.get(id) !== entry) return;
  if (entry.timer) {
    window.clearInterval(entry.timer);
    entry.timer = 0;
  }
  entry.requests.invalidate();
  entry.data.value = null;
  entry.error.value = false;
  entries.delete(id);
}

/** useServer 单机详情：15s 刷新 + 切机重载，对外签名 { server, error, reload } 不变。 */
export function useServer(getId: () => string) {
  // 每个组件持有自己的 activeId：切换路由时各组件分别退订旧 ID、订阅新 ID。
  // entry 必须用 shallowRef：否则 setup 首轮 computed 求值为 null 时不会收集任何响应式依赖，
  // onMounted 后写入 entry / entry.data 也无法触发组件重新渲染。
  const activeId = ref("");
  const entry = shallowRef<ServerEntry | null>(null);
  const server = computed(() => entry.value?.data.value ?? null);
  const error = computed(() => entry.value?.error.value ?? false);

  function attach(id: string) {
    if (!id) return;
    const nextEntry = entryFor(id);
    if (nextEntry === entry.value) return;
    const old = entry.value;
    const oldID = activeId.value;
    activeId.value = id;
    entry.value = nextEntry;
    nextEntry.refs++;
    startEntry(id, nextEntry);
    if (nextEntry.refs === 1 || !nextEntry.data.value) {
      void loadEntry(id, nextEntry);
    }
    if (old) {
      old.refs--;
      if (old.refs === 0) stopEntry(oldID, old);
    }
  }

  function detach() {
    const current = entry.value;
    if (!current) return;
    current.refs--;
    if (current.refs === 0) stopEntry(activeId.value, current);
    entry.value = null;
  }

  // 切机立即重载：沿用旧数据会让详情头最长 15s 还停留在上一台。
  watch(getId, (id) => {
    if (!id) {
      detach();
      return;
    }
    attach(id);
  });
  onMounted(() => { attach(getId()); });
  onUnmounted(detach);
  return {
    server,
    error,
    reload: () => (entry.value ? loadEntry(activeId.value, entry.value) : Promise.resolve())
  };
}
