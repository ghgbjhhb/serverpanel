/**
 * Preload a route's code on actual user intent, not on every initial load.
 * Vite coalesces these static imports with the same lazy pages in main.ts.
 * Never prefetch API data or run an operation on a remote server.
 */
export function createIntentPrefetch(loaders: Record<string, () => Promise<unknown>>) {
  const pending = new Map<string, Promise<unknown>>();
  const prefetch = (path: string): Promise<unknown> => {
    const loader = loaders[path];
    if (!loader) return Promise.resolve();
    const prior = pending.get(path);
    if (prior) return prior;
    const started = Promise.resolve().then(loader);
    pending.set(path, started);
    // Remove failed imports so a transient network failure may be retried.
    void started.catch(() => {
      if (pending.get(path) === started) pending.delete(path);
    });
    return started;
  };
  return { prefetch };
}

const { prefetch } = createIntentPrefetch({
  "/": () => import("../views/Dashboard.vue"),
  "/servers": () => import("../views/Servers.vue"),
  "/alerts": () => import("../views/Alerts.vue"),
  "/containers": () => import("../views/Containers.vue"),
  "/traffic": () => import("../views/Traffic.vue"),
  "/status-monitor": () => import("../views/StatusMonitor.vue"),
  "/network": () => import("../views/Network.vue"),
  "/frp": () => import("../views/Frp.vue"),
  "/sites": () => import("../views/Sites.vue"),
  "/ops-logs": () => import("../views/OpsLogs.vue"),
  "/audit": () => import("../views/Audit.vue"),
  "/backups": () => import("../views/Backups.vue"),
  "/maintenance": () => import("../views/Maintenance.vue"),
  "/settings": () => import("../views/Settings.vue"),
});

export function prefetchOnIntent(path: string, pointerType?: string) {
  // Keyboard focus is an equally valid intent; touch movement is not.
  if (pointerType && pointerType !== "mouse" && pointerType !== "pen") return;
  if (document.hidden) return;
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  if (connection?.saveData) return;
  void prefetch(path).catch(() => {
    // A navigation retry will still try again; avoid unhandled promises.
  });
}
