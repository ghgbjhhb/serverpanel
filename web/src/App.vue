<template>
  <div v-if="$route.path === '/login'"><router-view /></div>
  <div v-else class="shell">
    <aside class="side">
      <div class="logo">◈ Panel</div>
      <div class="nav" v-for="n in navs" :key="n.path"
        :class="{ on: $route.path === n.path || ($route.path.startsWith('/servers/') && n.path === '/servers') }"
        @click="$router.push(n.path)">{{ n.label }}</div>
      <div class="sp"></div>
      <div class="nav" @click="logout">退出</div>
    </aside>
    <div class="body">
      <header class="top">
        <span class="muted">多服务器统一管理面板</span>
        <span>👤 {{ uname }}</span>
      </header>
      <main><router-view /></main>
    </div>
  </div>
</template>
<script setup lang="ts">
import { ref } from "vue";
import { useRouter } from "vue-router";
const router = useRouter();
const uname = ref(localStorage.getItem("username") || "admin");
const navs = [
  { path: "/", label: "总览" },
  { path: "/servers", label: "服务器" },
  { path: "/frp", label: "内网穿透" },
  { path: "/audit", label: "日志审计" },
  { path: "/backups", label: "备份" }
];
function logout() {
  localStorage.removeItem("token");
  router.push("/login");
}
</script>
<style scoped>
.shell { display: flex; min-height: 100vh; }
.side { width: 208px; background: #fff; border-right: 1px solid var(--border); padding: 18px 12px; display: flex; flex-direction: column; position: sticky; top: 0; height: 100vh; }
.logo { font-weight: 700; font-size: 15px; padding: 4px 12px 16px; }
.nav { padding: 9px 12px; border-radius: 9px; color: var(--ink-2); cursor: pointer; }
.nav:hover { background: #f3f4f6; }
.nav.on { background: var(--brand-bg); color: var(--brand); font-weight: 600; }
.sp { flex: 1; }
.body { flex: 1; min-width: 0; }
.top { display: flex; justify-content: space-between; align-items: center; padding: 14px 30px; background: #fff; border-bottom: 1px solid var(--border); position: sticky; top: 0; z-index: 5; }
main { padding: 24px 30px; max-width: 1280px; }
</style>