import { createApp } from "vue";
import ElementPlus from "element-plus";
import "element-plus/dist/index.css";
import { createRouter, createWebHistory } from "vue-router";
import App from "./App.vue";
import Dashboard from "./views/Dashboard.vue";
import Servers from "./views/Servers.vue";
import Terminal from "./views/Terminal.vue";
import Realm from "./views/Realm.vue";
import Firewall from "./views/Firewall.vue";
import Frp from "./views/Frp.vue";

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", component: Dashboard },
    { path: "/servers", component: Servers },
    { path: "/terminal/:id", component: Terminal },
    { path: "/realm/:id", component: Realm },
    { path: "/firewall/:id", component: Firewall },
    { path: "/frp", component: Frp }
  ]
});

createApp(App).use(ElementPlus).use(router).mount("#app");
