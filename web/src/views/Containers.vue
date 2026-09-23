<template>
  <PageHead title="Docker 容器" desc="只读容器列表 / 状态 / 资源占用（无任何容器写操作或命令执行）">
    <template #actions>
      <el-select v-model="sid" placeholder="选择服务器" filterable aria-label="服务器" style="width:220px">
        <el-option v-for="s in servers" :key="s.id" :label="`${s.name || s.hostname || s.id}（${s.status === 'online' ? '在线' : '离线'}）`" :value="s.id" :disabled="s.status !== 'online'" />
      </el-select>
      <el-button type="primary" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </template>
  </PageHead>
  <el-collapse class="caliber">
    <el-collapse-item title="视图范围说明" name="scope">
      <p>只读快照：ID、名称、镜像、状态、健康、启动时间、重启次数、端口映射与资源行。不含环境变量、启动命令、挂载与标签等敏感字段。</p>
    </el-collapse-item>
  </el-collapse>
  <div v-if="dockerProblem !== 'other' && error" class="dockact">
    <el-button v-if="dockerProblem === 'missing'" type="primary" :loading="instBusy" @click="installDocker">一键安装 Docker</el-button>
    <el-button v-if="dockerProblem === 'daemon'" type="primary" :loading="instBusy" @click="startDocker">启动 Docker 服务</el-button>
    <el-button v-if="installing" @click="showProgress">安装进度</el-button>
    <span class="muted">目标需 root；安装走系统软件源，约 1-3 分钟，后台执行。</span>
  </div>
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
  <el-dialog v-model="logShow" title="Docker 安装进度" width="560px">
    <p class="muted">后台安装日志（/tmp/docker-install.log）：</p>
    <el-input v-model="logText" type="textarea" :rows="12" readonly />
    <template #footer>
      <el-button :loading="logBusy" @click="showProgress">刷新</el-button>
      <el-button type="primary" @click="logShow = false; refresh()">刷新快照</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
import { DOCKER_INSTALL_SCRIPT, DOCKER_LOG, DOCKER_START_SCRIPT, dockerProblemKind, runExecAndWait, tailInstallLog } from "../utils/installScripts";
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
// 按快照错误判断 docker 缺失还是 daemon 没跑，决定展示安装/启动按钮。
const dockerProblem = computed(() => dockerProblemKind(error.value));
const instBusy = ref(false);
const installing = ref(false);
const logShow = ref(false);
const logText = ref("");
const logBusy = ref(false);
async function installDocker() {
  if (!sid.value) return;
  try {
    await ElMessageBox.confirm("在该机器后台安装 Docker（系统软件源 docker.io，含服务自启）？需要 root 和外网，约 1-3 分钟。", "安装 Docker", { type: "info", confirmButtonText: "开始安装", cancelButtonText: "取消" });
  } catch { return; }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, DOCKER_INSTALL_SCRIPT);
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("Docker 已安装，正在刷新快照"); refresh(); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!r.ok || !/INSTALL_STARTED/.test(r.output)) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    installing.value = true;
    ElMessage.success("安装已在后台开始，2-3 分钟后点“安装进度”查看");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "安装失败"));
  } finally {
    instBusy.value = false;
  }
}
async function startDocker() {
  if (!sid.value) return;
  instBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, DOCKER_START_SCRIPT);
    if (!r.ok || /DOCKER_START_FAILED|DOCKER_MISSING/.test(r.output)) { ElMessage.error(errMsg(new Error(r.output), "启动失败")); return; }
    ElMessage.success("Docker 服务已启动"); refresh();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "启动失败"));
  } finally {
    instBusy.value = false;
  }
}
async function showProgress() {
  logShow.value = true; logBusy.value = true;
  try {
    logText.value = await tailInstallLog(sid.value, DOCKER_LOG);
    if (/Hello from Docker|Server Version/i.test(logText.value)) { installing.value = false; ElMessage.success("Docker 安装完成"); refresh(); }
  } catch (e: unknown) {
    logText.value = errMsg(e, "读取进度失败");
  } finally {
    logBusy.value = false;
  }
}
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
.caliber { margin-top: 12px; }
.caliber p { margin: 0 0 8px; font-size: 13px; color: var(--ink-2); line-height: 1.7; }
.dockact { display: flex; gap: 10px; align-items: center; margin-top: 12px; flex-wrap: wrap; }
.table-wrap { margin-top: 16px; overflow-x: auto; }
.mono { font-family: monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
.taggap { margin-left: 6px; }
</style>
