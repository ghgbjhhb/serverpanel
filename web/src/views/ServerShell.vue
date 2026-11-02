<template>
  <div>
    <div class="shell-head">
      <div class="head-left">
        <button class="back-link" title="返回服务器列表" @click="$router.push('/servers')">
          <ArrowLeft class="back-icon" />
          <span>服务器</span>
        </button>
        <span class="head-sep">/</span>
        <strong class="server-title">{{ s?.name || s?.hostname || id }}</strong>
        <span v-if="s" class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span>
        <span v-if="s && s.status !== 'online'" class="muted">{{ ago(s.last_heartbeat) }}</span>
        <span v-if="s" class="server-ip mono">{{ s.ipv4 || s.hostname || s.id }}</span>
      </div>
      <div class="head-right">
        <el-select :model-value="id" size="small" style="width:200px" filterable placeholder="切换机器" @change="switchTo">
          <el-option v-for="x in all" :key="x.id" :label="x.name" :value="x.id">
            <span class="st" :class="x.status === 'online' ? 'ok' : 'bad'">{{ x.status === 'online' ? '在' : '离' }}</span>
            <span style="margin-left:8px">{{ x.name }}</span>
          </el-option>
        </el-select>
      </div>
    </div>
    <StatusBanner v-if="s && s.status !== 'online'" level="error" title="机器离线"
      :detail="`最后心跳 ${ago(s.last_heartbeat)}，终端/下发不可用`" />
    <StatusBanner v-else-if="applyFailed" level="warn" title="最近下发失败"
      :detail="s?.last_apply || ''" />
    <div class="tabs" role="tablist">
      <button v-for="t in tabs" :key="t.to" class="tab" role="tab" :aria-selected="on(t.to)" :class="{ on: on(t.to) }" @click="$router.push(t.to)">{{ t.label }}</button>
    </div>
    <router-view v-slot="{ Component }">
      <keep-alive include="ServerTerminal" :max="6">
        <component :is="Component" :key="paneKey" />
      </keep-alive>
    </router-view>
  </div>
</template>
<script setup lang="ts">
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ArrowLeft } from "lucide-vue-next";
import { ago } from "../api";
import { useServer, useServers } from "../composables/useServers";
import StatusBanner from "../components/StatusBanner.vue";
const route = useRoute();
const router = useRouter();
const { server: s } = useServer(() => route.params.id as string);
const { servers: all } = useServers();
const id = computed(() => route.params.id as string);
const paneKey = computed(() => {
  const p = route.path.replace(/\/$/, "");
  if (p.endsWith("/terminal")) return "term-" + id.value;
  return p;
});
const tabs = computed(() => {
  const base = `/servers/${id.value}`;
  return [
    { label: "概览", to: base },
    { label: "终端", to: base + "/terminal" },
    { label: "防火墙", to: base + "/firewall" },
    { label: "端口转发", to: base + "/realm" },
    { label: "容器", to: base + "/containers" },
    { label: "日志", to: base + "/logs" },
    { label: "文件", to: base + "/files" },
    { label: "管理", to: base + "/manage" }
  ];
});
const applyFailed = computed(() => !!s.value?.last_apply && /fail|error/i.test(s.value.last_apply));
function on(to: string) {
  const p = route.path.replace(/\/$/, "");
  if (to === `/servers/${id.value}`) return p === to;
  return p === to || p.startsWith(to + "/");
}
function switchTo(nid: string) {
  if (!nid || nid === id.value) return;
  const suffix = route.path.replace(`/servers/${id.value}`, "") || "";
  router.push(`/servers/${nid}${suffix}`);
}
</script>
<style scoped>
.shell-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; gap: 12px; flex-wrap: wrap; }
.head-left { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.back-link { display: inline-flex; align-items: center; gap: 4px; color: var(--ink-3); cursor: pointer; border: 0; background: none; font-size: 15px; font-weight: 600; padding: 4px 8px; border-radius: 6px; transition: all .15s ease; }
.back-link:hover { color: var(--brand); background: var(--hover); }
.back-icon { width: 16px; height: 16px; }
.head-sep { color: var(--ink-3); opacity: 0.6; font-size: 14px; }
.server-title { font-size: 19px; font-weight: 700; letter-spacing: -0.02em; color: var(--ink); }
.server-ip { font-size: 13px; color: var(--ink-3); background: var(--hover); padding: 2px 8px; border-radius: 6px; }
.tabs { display: flex; gap: 4px; margin: 12px 0 20px; padding: 4px; background: var(--surface); border: 1px solid var(--card-border); border-radius: 10px; width: fit-content; box-shadow: var(--card-shadow); overflow-x: auto; }
.tab { padding: 6px 16px; cursor: pointer; color: var(--ink-2); border: 0; background: transparent; font-size: 13px; font-weight: 500; border-radius: 7px; white-space: nowrap; transition: all .15s ease; }
.tab:hover { color: var(--ink); background: var(--hover); }
.tab.on { color: var(--brand); background: var(--brand-bg); font-weight: 600; }
</style>
