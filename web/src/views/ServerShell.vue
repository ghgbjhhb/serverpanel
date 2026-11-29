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
        <span v-if="s" class="server-ip mono">{{ serverAddress(s) || s.hostname || s.id }}</span>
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
    <StatusBanner v-else-if="applyFailure.failed" level="warn" title="最近下发失败"
      :detail="applyFailure.detail" />
    <div class="tabs" role="tablist">
      <button v-for="t in tabs" :key="t.to" class="tab" role="tab" :aria-selected="on(t.to)" :class="{ on: on(t.to) }" @click="$router.push(t.to)">{{ t.label }}</button>
    </div>
    <div v-if="!s" class="card"><el-empty description="正在读取服务器信息…" /></div>
    <div v-else-if="unsupportedPage" class="card"><el-alert title="该节点当前不支持此功能" type="info" :closable="false" /></div>
    <router-view v-else v-slot="{ Component }">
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
import {
  supportsContainers, supportsFirewall, supportsFrp, supportsLogs, supportsRealm, supportsTerminal
} from "../utils/nodePlatform";
import { serverAddress } from "../utils/serverAddress";
const route = useRoute();
const router = useRouter();
// 数据来自 composables/useServers 的共享缓存：useServer 按 serverID 复用同一份请求与 15s 定时器，
// useServers 复用全局列表缓存，所以这里（含各子页）不会各自重复拉 /servers。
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
    ...(s.value && supportsTerminal(s.value) ? [{ label: "终端", to: base + "/terminal" }] : []),
    ...(s.value && supportsFirewall(s.value) ? [{ label: "防火墙", to: base + "/firewall" }] : []),
    ...(s.value && supportsRealm(s.value) ? [{ label: "端口转发", to: base + "/realm" }] : []),
    ...(s.value && supportsFrp(s.value) ? [{ label: "内网穿透", to: base + "/frp" }] : []),
    ...(s.value && supportsContainers(s.value) ? [{ label: "容器", to: base + "/containers" }] : []),
    ...(s.value && supportsLogs(s.value) ? [{ label: "日志", to: base + "/logs" }] : []),
    { label: "文件", to: base + "/files" },
    { label: "管理", to: base + "/manage" }
  ];
});
const unsupportedPage = computed(() => {
  const server = s.value;
  if (!server) return false;
  const p = (part: string) => route.path === `/servers/${id.value}/${part}`;
  return (p("terminal") && !supportsTerminal(server))
    || (p("firewall") && !supportsFirewall(server))
    || (p("realm") && !supportsRealm(server))
    || (p("frp") && !supportsFrp(server))
    || (p("containers") && !supportsContainers(server))
    || (p("logs") && !supportsLogs(server));
});
// 优先读取按模块维度的下发记录，拼出失败模块与详情；无该字段时回退到旧的 last_apply 字符串。
const applyFailure = computed(() => {
  const server = s.value;
  if (!server) return { failed: false, detail: "" };
  const byKind = server.last_apply_by_kind;
  if (byKind && typeof byKind === "object") {
    const failed = Object.entries(byKind).filter(([, rec]) =>
      !!rec && (rec.status === "fail" || rec.status === "error" || /fail|error/i.test(rec.status || ""))
    );
    if (failed.length) {
      const detail = failed.map(([kind, rec]) => `[${kind}] ${rec.message || rec.status}`).join("；");
      return { failed: true, detail };
    }
  }
  const legacy = server.last_apply || "";
  return { failed: /fail|error/i.test(legacy), detail: legacy };
});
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
.shell-head {
  display: flex; justify-content: space-between; align-items: center; gap: 14px; flex-wrap: wrap;
  margin-bottom: 12px; padding: 15px 20px; background: var(--surface); border: 1px solid var(--card-border);
  border-radius: 14px; box-shadow: var(--card-shadow);
}
.head-left { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.back-link { display: inline-flex; align-items: center; gap: 6px; color: var(--ink-2); cursor: pointer; border: 1px solid transparent; background: var(--hover); font-size: 12px; font-weight: 650; padding: 7px 10px; border-radius: 8px; transition: background-color .16s ease, color .16s ease, border-color .16s ease; }
.back-link:hover { color: var(--brand); background: color-mix(in srgb, var(--brand) 10%, var(--hover)); border-color: color-mix(in srgb, var(--brand) 20%, transparent); }
.back-icon { width: 16px; height: 16px; }
.head-sep { color: var(--ink-3); opacity: 0.6; font-size: 14px; }
.server-title { font-size: 19px; font-weight: 770; letter-spacing: -.035em; color: var(--ink); }
.server-ip { font-size: 11px; color: var(--ink-2); background: var(--hover); padding: 5px 9px; border-radius: 99px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-variant-numeric: tabular-nums; border: 1px solid var(--card-border); }
.shell-head :deep(.st) { border-radius: 99px; padding: 2px 9px; font-weight: 650; }
.shell-head :deep(.st.ok) { background: var(--ok-bg); color: var(--ok); }
.shell-head :deep(.st.bad) { background: var(--bad-bg); color: var(--bad); }
.tabs { display: flex; gap: 3px; margin: 12px 0 19px; padding: 5px; background: var(--surface); border: 1px solid var(--card-border); border-radius: 12px; width: fit-content; max-width: 100%; box-shadow: var(--card-shadow); overflow-x: auto; scrollbar-width: thin; }
.tab { position: relative; padding: 8px 16px 10px; cursor: pointer; color: var(--ink-2); border: 0; background: transparent; font-size: 12px; font-weight: 600; border-radius: 8px; white-space: nowrap; transition: background-color .15s ease, color .15s ease; }
.tab:hover { color: var(--ink); background: color-mix(in srgb, var(--hover) 80%, transparent); }
.tab.on { color: var(--brand); background: var(--brand-bg); font-weight: 750; }
.tab.on::after { content: ""; position: absolute; left: 14px; right: 14px; bottom: 3px; height: 2px; border-radius: 2px; background: var(--brand); }
@media (max-width: 700px) {
  .shell-head { padding: 13px 14px; }
  .tabs { width: 100%; }
  .tab { padding: 8px 13px 10px; }
}
@media (prefers-reduced-motion: reduce) {
  .tab, .back-link { transition: none; }
}
</style>
