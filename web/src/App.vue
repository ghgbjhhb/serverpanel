<template>
  <div v-if="$route.path === '/login'"><router-view /></div>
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
            :title="n.label" @click="go(n.path)">
            <component :is="n.icon" class="nico" />
            <span v-if="!collapsed || isMobile" class="nlabel">{{ n.label }}</span>
            <i v-if="(!collapsed || isMobile) && n.badge" class="badge">{{ n.badge }}</i>
          </button>
        </template>
      </nav>
      <div class="sp"></div>
      <button class="nav" :title="theme === 'dark' ? '浅色' : '深色'" @click="toggleTheme">
        <component :is="theme === 'dark' ? Sun : Moon" class="nico" />
        <span v-if="!collapsed || isMobile" class="nlabel">{{ theme === "dark" ? "浅色" : "深色" }}</span>
      </button>
      <button class="nav" title="退出" @click="logout">
        <LogOut class="nico" /><span v-if="!collapsed || isMobile" class="nlabel">退出</span>
      </button>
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
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import {
  Activity, Bell, CircleUserRound, Container, DatabaseBackup, FileTerminal, Globe, LayoutDashboard,
  LogOut, Moon, Network, ScrollText, Server, Settings as SettingsIcon,
  ShieldAlert, Sun
} from "lucide-vue-next";
import { api } from "./api";
import { useTheme } from "./composables/useTheme";
import { syncTimezone } from "./composables/useTimezone";
const router = useRouter();
const route = useRoute();
const uname = ref(localStorage.getItem("username") || "admin");
const firing = ref(0);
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
    { path: "/alerts", label: "告警", icon: ShieldAlert, match: (p) => p.startsWith("/alerts") },
    { path: "/containers", label: "容器", icon: Container },
    { path: "/traffic", label: "流量报表", icon: Activity },
    { path: "/ops-logs", label: "日志中心", icon: ScrollText }
  ] },
  { label: "运维", items: [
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
  "/": "总览", "/servers": "服务器", "/network": "网络 / 转发总览", "/frp": "网络 / 内网穿透", "/sites": "网络 / 我的服务",
  "/alerts": "监控 / 告警", "/containers": "监控 / 容器", "/traffic": "监控 / 流量报表",
  "/ops-logs": "监控 / 日志中心",
  "/audit": "运维 / 操作审计", "/backups": "运维 / 数据备份", "/maintenance": "运维 / 维护与通知", "/settings": "设置"
};
const crumb = computed(() => {
  if (route.path.startsWith("/servers/")) return "服务器 / 详情";
  return crumbs[route.path] || "多服务器统一管理面板";
});
function go(p: string) {
  mobileOpen.value = false;
  router.push(p);
}
let t = 0;
async function pingAlerts() {
  if (document.hidden) return;
  try { const { data } = await api.get("/alerts"); firing.value = data.firing ?? (data.items ?? []).length; } catch { /* ignore */ }
}
function logout() {
  localStorage.removeItem("token");
  localStorage.removeItem("must_change");
  router.push("/login");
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
  void syncTimezone();
});
onUnmounted(() => {
  window.clearInterval(t);
  window.removeEventListener("resize", onResize);
});
</script>
<style scoped>
.shell { display: flex; min-height: 100vh; }
.side { width: 216px; background: var(--side-bg); border-right: 1px solid var(--border); padding: 18px 12px; display: flex; flex-direction: column; position: sticky; top: 0; height: 100vh; transition: width .15s, margin .15s; }
.side.mini { width: 68px; }
.logo { font-weight: 700; font-size: 15px; padding: 4px 12px 16px; display: flex; align-items: center; gap: 8px; }
.logoicon { width: 20px; height: 20px; color: var(--brand); }
.fold { margin-left: auto; border: 0; background: none; cursor: pointer; color: var(--ink-3); font-size: 16px; }
.groups { display: flex; flex-direction: column; gap: 2px; }
.glabel { font-size: 11px; color: var(--ink-3); padding: 12px 12px 4px; letter-spacing: .1em; }
.nav { display: flex; width: 100%; align-items: center; gap: 10px; text-align: left; border: 0; background: none; padding: 9px 12px; border-radius: 9px; color: var(--ink-2); cursor: pointer; font-size: 14px; }
.nav:hover { background: var(--hover); }
.nav.on { background: var(--brand-bg); color: var(--brand); font-weight: 600; }
.side.mini .nav { justify-content: center; padding: 9px 0; }
.nico { width: 18px; height: 18px; flex-shrink: 0; }
.nlabel { flex: 1; }
.badge { font-style: normal; font-size: 11px; background: var(--bad); color: #fff; border-radius: 99px; padding: 0 7px; line-height: 18px; }
.sp { flex: 1; }
.body { flex: 1; min-width: 0; }
.top { display: flex; align-items: center; gap: 12px; padding: 14px 30px; background: var(--top-bg); border-bottom: 1px solid var(--border); position: sticky; top: 0; z-index: 5; }
.crumbs { font-size: 13px; }
.grow { flex: 1; }
.alertpill { display: flex; align-items: center; gap: 6px; border: 1px solid var(--bad); background: var(--bad-bg); color: var(--bad); border-radius: 99px; padding: 4px 12px; cursor: pointer; font-size: 13px; }
.pico { width: 15px; height: 15px; }
main { padding: 24px 30px; max-width: 1280px; }
.user { cursor: pointer; display: flex; align-items: center; gap: 6px; }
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
