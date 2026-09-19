<template>
  <PageHead title="Docker 容器" desc="只读容器列表 / 状态 / 资源占用（无任何容器写操作或命令执行）">
    <template #actions>
      <el-select v-model="sid" placeholder="选择服务器" filterable aria-label="服务器" style="width:220px">
        <el-option v-for="s in servers" :key="s.id" :label="`${s.name || s.hostname || s.id}（${s.status === 'online' ? '在线' : '离线'}）`" :value="s.id" :disabled="s.status !== 'online'" />
      </el-select>
      <el-button type="primary" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </template>
  </PageHead>
  <p class="notice">视图只包含：ID、名称、镜像、状态、健康、启动时间、重启次数、端口映射与 docker stats 资源行。不包含容器环境变量、命令、挂载与标签等敏感字段。</p>
  <el-alert v-for="(w, i) in warnings" :key="i" :title="w" type="warning" :closable="false" show-icon />
  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
  <div class="card table-wrap">
    <el-table v-loading="loading" :data="rows" empty-text="该机器没有容器或尚未采集" stripe>
      <el-table-column label="容器" min-width="230">
        <template #default="{ row }"><strong>{{ row.name }}</strong><div class="mono muted">{{ shortId(row.id) }}</div></template>
      </el-table-column>
      <el-table-column prop="image" label="镜像" min-width="150" show-overflow-tooltip />
      <el-table-column label="状态" width="150">
        <template #default="{ row }">
          <el-tag :type="stateType(row.state)" size="small">{{ row.state }}</el-tag>
          <el-tag v-if="row.health && row.health !== 'none'" :type="row.health === 'healthy' ? 'success' : 'warning'" size="small" class="taggap">{{ row.health }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="CPU / 内存" min-width="170">
        <template #default="{ row }">
          <template v-if="row.stats">{{ row.stats.CPUPerc }} · {{ row.stats.MemUsage }}（{{ row.stats.MemPerc }}）</template>
          <span v-else class="muted">— {{ row.state === "running" ? "（Agent 未返回）" : "未运行" }}</span>
        </template>
      </el-table-column>
      <el-table-column label="网络 / 块 IO" min-width="170">
        <template #default="{ row }">{{ row.stats ? `${row.stats.NetIO} · ${row.stats.BlockIO}` : "—" }}</template>
      </el-table-column>
      <el-table-column label="端口映射" min-width="190">
        <template #default="{ row }"><span v-if="portText(row)">{{ portText(row) }}</span><span v-else class="muted">无</span></template>
      </el-table-column>
      <el-table-column label="启动时间（UTC）" min-width="170"><template #default="{ row }">{{ utc(row.started_at) }}</template></el-table-column>
      <el-table-column prop="restart_count" label="重启" width="70" align="right" />
    </el-table>
  </div>
  <p v-if="snapshot" class="muted">采集时间（UTC）：{{ utc(snapshot.collected_at) }}<template v-if="snapshot.truncated"> · 容器数超过 {{ rows.length }}，列表已截断</template></p>
  <el-empty v-else-if="!loading && !error" description="选择在线服务器查看容器快照" />
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { api, errMsg, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
interface DockerPort { HostIp: string; HostPort: string }
interface Stats { ID: string; CPUPerc: string; MemUsage: string; MemPerc: string; NetIO: string; BlockIO: string; PIDs: string }
interface Container { id: string; name: string; image: string; state: string; health: string; started_at: string; restart_count: number; ports?: Record<string, DockerPort[] | null>; stats?: Stats | null }
interface Snapshot { collected_at: string; containers: Container[]; truncated: boolean; warnings: string[] }
const servers = ref<Server[]>([]);
const sid = ref("");
const snapshot = ref<Snapshot | null>(null);
const loading = ref(false);
const error = ref("");
let generation = 0;
const listController = new AbortController();
let controller: AbortController | undefined;
const rows = computed(() => snapshot.value?.containers ?? []);
const warnings = computed(() => snapshot.value?.warnings ?? []);
// "docker ps" (without --no-trunc) shows 12 chars; the full 64-char ID is
// still available in the title tooltip.
function shortId(id: string): string { return id.length === 64 ? id.slice(0, 12) : id; }
function stateType(state: string): "success" | "danger" | "warning" | "info" {
  return state === "running" ? "success" : state === "restarting" ? "warning" : state === "dead" ? "danger" : "info";
}
function portText(row: Container): string {
  const entries = Object.entries(row.ports || {});
  if (!entries.length) return "";
  return entries.map(([key, list]) => (list || []).map(p => `${p.HostIp || "0.0.0.0"}:${p.HostPort}->${key}`).join(", ")).filter(Boolean).join(" ");
}
function utc(value?: string): string { return value && !value.startsWith("0001-") ? new Date(value).toISOString().replace("T", " ").slice(0, 19) : "—"; }
async function refresh() {
  const seq = ++generation;
  controller?.abort(); controller = new AbortController();
  error.value = ""; snapshot.value = null;
  if (!sid.value) return;
  loading.value = true;
  try {
    // Dedicated read-only endpoint; a 202 means the agent is still collecting.
    const res = await api.get<Snapshot>(`/servers/${encodeURIComponent(sid.value)}/docker`, { signal: controller.signal, timeout: 20000, validateStatus: s => (s >= 200 && s < 300) || s === 202 });
    if (res.status === 202) { error.value = "Agent 正在采集，请稍后刷新"; return; }
    if (seq === generation) snapshot.value = res.data;
  } catch (e) { if (seq === generation && !controller.signal.aborted) error.value = errMsg(e, "容器快照获取失败"); }
  finally { if (seq === generation) loading.value = false; }
}
onMounted(async () => {
  try {
    const { data } = await api.get<{ items: Server[] }>("/servers", { signal: listController.signal, timeout: 15000 });
    servers.value = data.items || [];
    const first = servers.value.find(s => s.status === "online");
    if (first) { sid.value = first.id; void refresh(); }
  } catch (e) { if (!listController.signal.aborted) error.value = errMsg(e, "服务器列表加载失败"); }
});
onUnmounted(() => { generation++; controller?.abort(); listController.abort(); });
</script>
<style scoped>
.notice { padding: 14px; background: var(--brand-bg); border-radius: 8px; line-height: 1.7; }
.table-wrap { margin-top: 16px; overflow-x: auto; }
.mono { font-family: monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
.taggap { margin-left: 6px; }
</style>
