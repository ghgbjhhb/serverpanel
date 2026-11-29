<template>
  <div v-if="$route.path === '/login' || $route.path === '/status' || $route.path.startsWith('/status/')"><router-view /></div>
  <div v-else class="shell">
    <div v-if="mobileOpen" class="mask" @click="mobileOpen = false"></div>
    <aside class="side" :class="{ open: mobileOpen, mini: collapsed && !isMobile }">
      <div class="logo"><Server class="logoicon" /><span v-if="!collapsed || isMobile">Panel</span>
        <button class="fold" @click="collapsed = !collapsed" :aria-label="collapsed ? '展开' : '折叠'">{{ collapsed ? "›" : "‹" }}</button>
      </div>
      <nav class="groups">
        <template v-for="g in navs" :key="g.label">
          <div v-if="g.label && (!collapsed || isMobile)" class="glabel">{{ g.label }}</div>
          <button v-for="n in g.items" :key="n.path" class="nav" :class="{ on: active(n) }"
            :title="n.label" @pointerenter="prefetchNav(n.path, $event)" @focus="prefetchNav(n.path)" @click="go(n.path)">
            <component :is="n.icon" class="nico" />
            <span v-if="!collapsed || isMobile" class="nlabel">{{ n.label }}</span>
            <i v-if="(!collapsed || isMobile) && n.badge" class="badge">{{ n.badge }}</i>
          </button>
        </template>
      </nav>
      <div class="sp"></div>
      <el-popover placement="right-end" trigger="click" :width="260">
        <template #reference>
          <button class="nav interface-trigger" :title="`${interfaceLabel}：${interfaceSummary}`" :aria-label="`查看${interfaceLabel}`">
            <Network class="nico" />
            <span v-if="!collapsed || isMobile" class="interface-preview">
              <span class="interface-label">{{ interfaceLabel }}</span>
              <span class="interface-value">{{ interfaceSummary }}</span>
            </span>
          </button>
        </template>
        <div class="interface-popover">
          <strong>{{ interfaceLabel }}</strong>
          <p class="interface-hint">Master 的公网地址；如经过 NAT，出口地址可能与访问地址不同。</p>
          <ul v-if="interfaceState === 'ready' && interfaceIPs.length" class="interface-list">
            <li v-for="ip in interfaceIPs" :key="ip"><code>{{ ip }}</code></li>
          </ul>
          <p v-else class="interface-hint">{{ interfaceSummary }}</p>
          <button v-if="interfaceState === 'error' || (interfaceState === 'ready' && !interfaceIPs.length)" class="interface-retry" @click="loadInterfaceIPs">重试</button>
        </div>
      </el-popover>
      <button class="nav" :title="theme === 'dark' ? '浅色' : '深色'" @click="toggleTheme">
        <component :is="theme === 'dark' ? Sun : Moon" class="nico" />
        <span v-if="!collapsed || isMobile" class="nlabel">{{ theme === "dark" ? "浅色" : "深色" }}</span>
      </button>
      <button class="nav" title="退出" @click="logout">
        <LogOut class="nico" /><span v-if="!collapsed || isMobile" class="nlabel">退出</span>
      </button>
      <div class="side-version" :class="{ compact: collapsed && !isMobile }" :title="`构建版本 ${buildVersion}`">
        <span v-if="!collapsed || isMobile">版本</span>
        <code>{{ buildVersion }}</code>
      </div>
    </aside>
    <div class="body">
      <header class="top">
        <button class="burger" @click="mobileOpen = !mobileOpen" aria-label="菜单">☰</button>
        <span class="crumbs muted">{{ crumb }}</span>
        <span class="grow"></span>
        <button v-if="firing" class="alertpill" @click="$router.push('/alerts')">
          <Bell class="pico" />告警 {{ firing }}
        </button>
        <el-dropdown trigger="click" @command="onUser">
          <span class="user"><CircleUserRound class="pico" /> {{ uname }}</span>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="settings">设置</el-dropdown-item>
              <el-dropdown-item command="logout" divided>退出</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </header>
      <main><router-view /></main>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  Activity, BarChart2, Bell, CircleUserRound, Container, DatabaseBackup, FileTerminal, Globe, LayoutDashboard,
  LogOut, Moon, Network, ScrollText, Server, Settings as SettingsIcon,
  ShieldAlert, Sun
} from "lucide-vue-next";
import { api } from "./api";
import { prefetchOnIntent } from "./utils/routePrefetch";
import { loadSharedAlerts } from "./composables/sharedAlerts";
import { useTheme } from "./composables/useTheme";
import { syncTimezone } from "./composables/useTimezone";
const router = useRouter();
const route = useRoute();
const uname = ref(localStorage.getItem("username") || "admin");
const firing = ref(0);
const buildVersion = ref("v0.9.0");
const interfaceLabel = "面板公网 IP";
const interfaceIPs = ref<string[]>([]);
const interfaceState = ref<"idle" | "loading" | "ready" | "error">("idle");
const interfaceSummary = computed(() => {
  if (interfaceState.value === "error") return "加载失败";
  if (interfaceState.value !== "ready") return "加载中…";
  if (!interfaceIPs.value.length) return "暂无可用地址";
  return interfaceIPs.value.length > 1 ? `${interfaceIPs.value[0]} 等 ${interfaceIPs.value.length} 个` : interfaceIPs.value[0];
});
let interfaceRequest = 0;
async function loadInterfaceIPs() {
  const request = ++interfaceRequest;
  interfaceState.value = "loading";
  try {
    const { data } = await api.get("/interface-ips");
    if (!Array.isArray(data?.public_ips) || !data.public_ips.every((ip: unknown) => typeof ip === "string")) throw new Error("public IP unavailable");
    if (request !== interfaceRequest) return;
    interfaceIPs.value = data.public_ips;
    interfaceState.value = "ready";
  } catch {
    if (request === interfaceRequest) interfaceState.value = "error";
  }
}
watch(() => route.path, (path) => {
  if (path === "/login" || path === "/status" || path.startsWith("/status/") || !localStorage.getItem("token")) {
    interfaceRequest++;
    interfaceIPs.value = [];
    interfaceState.value = "idle";
  } else if (interfaceState.value === "idle") {
    void loadInterfaceIPs();
  }
}, { immediate: true });
const collapsed = ref(false);
const mobileOpen = ref(false);
const isMobile = ref(false);
const { theme, applyTheme, toggleTheme } = useTheme();
interface NavItem { path: string; label: string; icon: unknown; match?: (p: string) => boolean; badge?: number }
const navs: { label: string; items: NavItem[] }[] = [
  { label: "", items: [
    { path: "/", label: "总览", icon: LayoutDashboard },
    { path: "/servers", label: "服务器", icon: Server, match: (p) => p === "/servers" || p.startsWith("/servers/") }
  ] },
  { label: "网络", items: [
    { path: "/network", label: "转发总览", icon: Network },
    { path: "/frp", label: "内网穿透", icon: FileTerminal },
    { path: "/sites", label: "我的服务", icon: Globe }
  ] },
  { label: "监控", items: [
    { path: "/status-monitor", label: "服务可用性", icon: Activity },
    { path: "/alerts", label: "告警", icon: ShieldAlert, match: (p) => p.startsWith("/alerts") },
    { path: "/containers", label: "容器", icon: Container },
    { path: "/traffic", label: "流量报表", icon: BarChart2 },
    { path: "/ops-logs", label: "日志中心", icon: ScrollText }
  ] },
  { label: "运维", items: [
    { path: "/tasks", label: "任务中心", icon: ScrollText },
    { path: "/automation", label: "自动化任务", icon: FileTerminal },
    { path: "/assets", label: "VPS 资产", icon: Server },
    { path: "/audit", label: "操作审计", icon: ScrollText },
    { path: "/backups", label: "数据备份", icon: DatabaseBackup },
    { path: "/maintenance", label: "维护与通知", icon: SettingsIcon }
  ] },
  { label: "", items: [
    { path: "/settings", label: "设置", icon: SettingsIcon }
  ] }
];
function active(n: NavItem) {
  if (n.match) return n.match(route.path);
  return route.path === n.path;
}
const crumbs: Record<string, string> = {
  "/": "总览", "/servers": "服务器", "/terminal": "Web 终端", "/store": "应用商店",
  "/network": "网络 / 转发总览", "/frp": "网络 / 内网穿透", "/sites": "网络 / 我的服务",
  "/status-monitor": "监控 / 服务可用性", "/alerts": "监控 / 告警", "/containers": "监控 / 容器", "/traffic": "监控 / 流量报表",
  "/ops-logs": "监控 / 日志中心",
  "/tasks": "运维 / 任务中心", "/automation": "运维 / 自动化任务", "/assets": "运维 / VPS 资产", "/audit": "运维 / 操作审计", "/backups": "运维 / 数据备份", "/maintenance": "运维 / 维护与通知", "/settings": "设置"
};
const crumb = computed(() => {
  if (route.path.startsWith("/servers/")) return "服务器 / 详情";
  return crumbs[route.path] || "多服务器统一管理面板";
});
function prefetchNav(path: string, e?: PointerEvent) {
  prefetchOnIntent(path, e?.pointerType);
}
function go(p: string) {
  mobileOpen.value = false;
  router.push(p);
}
let t = 0;
async function pingAlerts() {
  if (document.hidden) return;
  try { firing.value = (await loadSharedAlerts()).firing; } catch { /* ignore */ }
}
async function loadBuildVersion() {
  try {
    const { data } = await api.get("/version");
    const m = data?.master || data?.agent || "";
    const b = typeof data?.build === "string" ? data.build.trim() : "";
    if (m) {
      buildVersion.value = m.startsWith("v") ? m : `v${m}`;
    } else if (b && b !== "dev") {
      buildVersion.value = b.startsWith("v") ? b : `v${b}`;
    } else {
      buildVersion.value = "v0.9.0";
    }
  } catch {
    buildVersion.value = "v0.8.0";
  }
}
function logout() {
  localStorage.removeItem("token");
  localStorage.removeItem("must_change");
  localStorage.removeItem("username");
  router.push("/login");
}
// 跨标签同步登出：某个标签页退出后，其它标签页也立即回到登录页。
function onStorage(e: StorageEvent) {
  if (e.key === "token" && !e.newValue) {
    sessionStorage.setItem("auth_expired", "1");
    router.push("/login");
  }
}
function onUser(cmd: string) {
  if (cmd === "settings") router.push("/settings");
  if (cmd === "logout") logout();
}
function onResize() {
  isMobile.value = window.innerWidth < 860;
  if (!isMobile.value) mobileOpen.value = false;
}
onMounted(() => {
  applyTheme();
  onResize();
  window.addEventListener("resize", onResize);
  pingAlerts(); t = window.setInterval(pingAlerts, 30000);
  void loadBuildVersion();
  void syncTimezone();
  window.addEventListener("storage", onStorage);
});
onUnmounted(() => {
  window.clearInterval(t);
  window.removeEventListener("resize", onResize);
  window.removeEventListener("storage", onStorage);
});
</script>
<style scoped>
.shell { display: flex; min-height: 100vh; }
.side { width: 220px; background: var(--side-bg); border-right: 1px solid var(--card-border); padding: 20px 14px; display: flex; flex-direction: column; position: sticky; top: 0; height: 100vh; overflow-y: auto; transition: width .18s cubic-bezier(0.4, 0, 0.2, 1), margin .18s cubic-bezier(0.4, 0, 0.2, 1); scrollbar-width: thin; scrollbar-color: color-mix(in srgb, var(--ink-3) 35%, transparent) transparent; }
.side::-webkit-scrollbar { width: 5px; }
.side::-webkit-scrollbar-track { background: transparent; }
.side::-webkit-scrollbar-thumb { background: color-mix(in srgb, var(--ink-3) 30%, transparent); border-radius: 99px; }
.side::-webkit-scrollbar-thumb:hover { background: color-mix(in srgb, var(--ink-3) 55%, transparent); }
.side.mini { width: 68px; }
.logo { font-weight: 700; font-size: 16px; padding: 4px 10px 18px; display: flex; align-items: center; gap: 9px; letter-spacing: -0.01em; }
.logoicon { width: 22px; height: 22px; color: var(--brand); }
.fold { margin-left: auto; border: 0; background: none; cursor: pointer; color: var(--ink-3); font-size: 16px; border-radius: 6px; padding: 2px 6px; }
.fold:hover { background: var(--hover); color: var(--ink); }
.groups { display: flex; flex-direction: column; gap: 2px; }
.glabel { font-size: 11px; font-weight: 600; color: var(--ink-3); padding: 14px 10px 4px; letter-spacing: .08em; text-transform: uppercase; }
.nav { display: flex; width: 100%; align-items: center; gap: 10px; text-align: left; border: 0; background: none; padding: 9px 12px; border-radius: 9px; color: var(--ink-2); cursor: pointer; font-size: 13.5px; font-weight: 500; transition: background 0.15s, color 0.15s; }
.nav:hover { background: var(--hover); color: var(--ink); }
.nav.on {
  background: var(--brand-bg);
  color: var(--brand);
  font-weight: 600;
  box-shadow: inset 2px 0 0 var(--brand), inset 0 0 0 1px color-mix(in srgb, var(--brand) 12%, transparent);
}
.side.mini .nav { justify-content: center; padding: 9px 0; }
.nico { width: 18px; height: 18px; flex-shrink: 0; }
.nlabel { flex: 1; }
.badge { font-style: normal; font-size: 11px; background: var(--bad); color: #fff; border-radius: 99px; padding: 0 7px; line-height: 18px; }
.sp { flex: 1; }
.interface-trigger { min-width: 0; padding: 9px 10px; gap: 9px; }
.interface-preview { display: flex; flex-direction: column; gap: 2px; min-width: 0; line-height: 1.35; }
.interface-label { font-size: 11px; color: var(--ink-3); letter-spacing: .01em; }
.interface-value { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 11.5px; color: var(--ink-2); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-variant-numeric: tabular-nums; }
.interface-popover { min-width: 0; }
.interface-hint { color: var(--ink-3); font-size: 12px; line-height: 1.5; margin: 8px 0; }
.interface-list { max-height: 180px; overflow: auto; list-style: none; margin: 8px 0 0; padding: 0; }
.interface-list li { padding: 3px 0; overflow-wrap: anywhere; }
.interface-retry { border: 0; background: none; color: var(--brand); cursor: pointer; padding: 2px 0; }
.side-version {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-width: 0;
  gap: 8px;
  margin-top: 10px;
  padding: 12px 10px 4px;
  border-top: 1px solid var(--card-border);
  color: var(--ink-3);
  font-size: 11px;
}
.side-version code {
  color: var(--ink-2);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  font-weight: 600;
  background: var(--hover);
  padding: 1px 6px;
  border-radius: 5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.side.mini .side-version {
  justify-content: center;
  padding: 10px 0 0;
}
.side.mini .side-version code {
  font-size: 9px;
  letter-spacing: -.03em;
}
.body { flex: 1; min-width: 0; }
.top {
  display: flex; align-items: center; gap: 12px; padding: 12px 32px;
  background: color-mix(in srgb, var(--top-bg) 88%, transparent);
  border-bottom: 1px solid var(--card-border); position: sticky; top: 0; z-index: 5;
  backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px);
}
.crumbs { font-size: 13px; font-weight: 500; color: var(--ink-2); }
.grow { flex: 1; }
.alertpill {
  display: flex; align-items: center; gap: 6px; border: 1px solid color-mix(in srgb, var(--bad) 25%, transparent);
  background: var(--bad-bg); color: var(--bad); border-radius: 99px; padding: 4px 12px;
  cursor: pointer; font-size: 12.5px; font-weight: 600; transition: background 0.15s, border-color 0.15s;
}
.alertpill:hover { background: color-mix(in srgb, var(--bad) 16%, var(--bad-bg)); border-color: color-mix(in srgb, var(--bad) 40%, transparent); }
.pico { width: 15px; height: 15px; }
main { padding: 24px 32px 48px; width: 100%; box-sizing: border-box; }
.user {
  cursor: pointer; display: flex; align-items: center; gap: 8px; font-size: 13.5px; font-weight: 500;
  padding: 6px 12px; border-radius: 99px; transition: background 0.15s, color 0.15s;
}
.user:hover { background: color-mix(in srgb, var(--hover) 85%, var(--surface)); color: var(--ink); }
.burger { display: none; border: 1px solid var(--border); background: var(--surface); border-radius: 8px; padding: 4px 10px; cursor: pointer; color: var(--ink); }
.mask { position: fixed; inset: 0; background: #0006; z-index: 9; }
@media (max-width: 860px) {
  .side { position: fixed; left: 0; z-index: 10; height: 100vh; margin-left: -228px; }
  .side.open { margin-left: 0; }
  .burger { display: block; }
  main { padding: 14px; }
  .top { padding: 10px 14px; }
}
</style>
