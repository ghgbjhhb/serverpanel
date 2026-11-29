import { createApp } from "vue";
import { createRouter, createWebHistory } from "vue-router";
import App from "./App.vue";
// 官方暗色变量必须先于业务样式加载；html.dark 由 useTheme 同步维护。
import "element-plus/theme-chalk/dark/css-vars.css";
import "./style.css";
import { applyTheme } from "./composables/useTheme";

// 挂载前同步套用持久化主题：刷新、直达 /login 都不会先闪一下白底。
applyTheme();

// Element Plus 按需引入（vite.config.ts 的 Components/AutoImport 插件提供）：
// 不再全量 import ElementPlus + 全量 CSS，模板 el-* 自动注册样式按需加载。

// 路由懒加载：首屏只付 Dashboard 成本，其余按需分包。
const Login = () => import("./views/Login.vue");
const Dashboard = () => import("./views/Dashboard.vue");
const Servers = () => import("./views/Servers.vue");
const ServerDetail = () => import("./views/ServerDetail.vue");
const Terminal = () => import("./views/Terminal.vue");
const Realm = () => import("./views/Realm.vue");
const Firewall = () => import("./views/Firewall.vue");
const Frp = () => import("./views/Frp.vue");
const Audit = () => import("./views/Audit.vue");
const Backups = () => import("./views/Backups.vue");
const Logs = () => import("./views/Logs.vue");
const Files = () => import("./views/Files.vue");
const Alerts = () => import("./views/Alerts.vue");
const Settings = () => import("./views/Settings.vue");
const ServerShell = () => import("./views/ServerShell.vue");
const ServerManage = () => import("./views/ServerManage.vue");
const Network = () => import("./views/Network.vue");
const Sites = () => import("./views/Sites.vue");
const OpsLogs = () => import("./views/OpsLogs.vue");
const Containers = () => import("./views/Containers.vue");
const Traffic = () => import("./views/Traffic.vue");
const StatusMonitor = () => import("./views/StatusMonitor.vue");
const PublicStatus = () => import("./views/PublicStatus.vue");

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/login", component: Login },
    { path: "/status", component: PublicStatus },
    { path: "/", component: Dashboard },
    { path: "/servers", component: Servers },
    { path: "/terminal", component: Terminal },
    { path: "/store", redirect: "/containers?tab=store" },
    {
      path: "/servers/:id",
      component: ServerShell,
      children: [
        { path: "", component: ServerDetail },
        { path: "terminal", component: Terminal },
        { path: "firewall", component: Firewall },
        { path: "realm", component: Realm },
        { path: "frp", component: Frp },
        { path: "containers", component: Containers },
        { path: "logs", component: Logs },
        { path: "files", component: Files },
        { path: "manage", component: ServerManage }
      ]
    },
    { path: "/frp", component: Frp },
    { path: "/sites", component: Sites },
    { path: "/network", component: Network },
    { path: "/ops-logs", component: OpsLogs },
    { path: "/containers", component: Containers },
    { path: "/traffic", component: Traffic },
    { path: "/status-monitor", component: StatusMonitor },
    { path: "/alerts", component: Alerts },
    { path: "/audit", component: Audit },
    { path: "/tasks", component: () => import("./views/Tasks.vue") },
    { path: "/automation", component: () => import("./views/Automation.vue") },
    { path: "/assets", component: () => import("./views/Assets.vue") },
    { path: "/backups", component: Backups },
    { path: "/maintenance", component: () => import("./views/Maintenance.vue") },
    { path: "/settings", component: Settings },
    // 兜底：未知路径回总览（后端 NoRoute 会回 index.html，无此路由则白屏）。
    { path: "/:pathMatch(.*)*", redirect: "/" }
  ]
});

// 隐私模式/禁用存储时 localStorage 访问可能抛异常，安全读取避免白屏。
function safeGetItem(key: string): string {
  try { return localStorage.getItem(key) || ""; } catch { return ""; }
}

router.beforeEach((to) => {
  if (to.path === "/status" || to.path.startsWith("/status/")) return true;
  if (to.path !== "/login" && !safeGetItem("token")) return "/login";
  if (safeGetItem("must_change") === "1" && to.path !== "/settings" && to.path !== "/login") return "/settings";
});

createApp(App).use(router).mount("#app");
