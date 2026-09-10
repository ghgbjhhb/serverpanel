import { createApp } from "vue";
import ElementPlus from "element-plus";
import "element-plus/dist/index.css";
import "./style.css";
import { createRouter, createWebHistory } from "vue-router";
import App from "./App.vue";
import Login from "./views/Login.vue";
import Dashboard from "./views/Dashboard.vue";
import Servers from "./views/Servers.vue";
import ServerDetail from "./views/ServerDetail.vue";
import Terminal from "./views/Terminal.vue";
import Realm from "./views/Realm.vue";
import Firewall from "./views/Firewall.vue";
import Frp from "./views/Frp.vue";
import Audit from "./views/Audit.vue";
import Backups from "./views/Backups.vue";
import Logs from "./views/Logs.vue";

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/login", component: Login },
    { path: "/", component: Dashboard },
    { path: "/servers", component: Servers },
    { path: "/servers/:id", component: ServerDetail },
    { path: "/terminal/:id", component: Terminal },
    { path: "/realm/:id", component: Realm },
    { path: "/firewall/:id", component: Firewall },
    { path: "/frp", component: Frp },
    { path: "/audit", component: Audit },
    { path: "/backups", component: Backups },
    { path: "/logs/:id", component: Logs }
  ]
});

router.beforeEach((to) => {
  if (to.path !== "/login" && !localStorage.getItem("token")) return "/login";
});

createApp(App).use(ElementPlus).use(router).mount("#app");