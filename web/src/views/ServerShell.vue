<template>
  <div>
    <div class="page-head">
      <h1>
        <button class="crumb" @click="$router.push('/servers')">服务器</button>
        <span class="sep">/</span>
        <el-select :model-value="id" size="small" style="width:220px" filterable @change="switchTo">
          <el-option v-for="x in all" :key="x.id" :label="x.name" :value="x.id">
            <span class="st" :class="x.status === 'online' ? 'ok' : 'bad'">{{ x.status === 'online' ? '在' : '离' }}</span>
            <span style="margin-left:8px">{{ x.name }}</span>
          </el-option>
        </el-select>
        <span v-if="s" class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span>
        <span v-if="s && s.status !== 'online'" class="muted"> {{ ago(s.last_heartbeat) }}</span>
      </h1>
      <span class="muted mono" v-if="s">{{ s.ipv4 || s.hostname || s.id }}</span>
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
.crumb { color: var(--ink-3); cursor: pointer; font-weight: 500; border: 0; background: none; font-size: 20px; font-weight: 700; padding: 0; }
.crumb:hover { color: var(--brand); }
.sep { margin: 0 8px; color: var(--ink-3); font-weight: 400; }
.tabs { display: flex; gap: 4px; margin: -6px 0 18px; border-bottom: 1px solid var(--border); overflow-x: auto; }
.tab { padding: 8px 14px; cursor: pointer; color: var(--ink-2); border: 0; background: none; font-size: 14px; border-bottom: 2px solid transparent; margin-bottom: -1px; white-space: nowrap; }
.tab:hover { color: var(--ink); }
.tab.on { color: var(--brand); font-weight: 600; border-bottom-color: var(--brand); }
.page-head h1 { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
</style>
