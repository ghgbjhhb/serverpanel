<template>
  <div v-if="isEmbedded" class="embedded-head">
    <div class="embedded-title">
      <span class="sub-lead">Docker 容器</span>
      <span class="muted">当前节点容器状态监控与应用商店</span>
    </div>
    <div class="embedded-actions">
      <el-radio-group v-model="activeTab" size="small" style="margin-right: 8px" @change="onTabChange">
        <el-radio-button value="list">容器列表</el-radio-button>
        <el-radio-button value="store">应用商店</el-radio-button>
      </el-radio-group>
      <el-button v-if="activeTab === 'list'" type="primary" size="small" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </div>
  </div>
  <PageHead v-else title="Docker 容器" desc="容器状态监控、生命周期管理与应用商店">
    <template #actions>
      <el-radio-group v-model="activeTab" style="margin-right: 12px" @change="onTabChange">
        <el-radio-button value="list">容器列表</el-radio-button>
        <el-radio-button value="store">应用商店</el-radio-button>
      </el-radio-group>
      <el-select v-model="sid" placeholder="选择服务器" filterable aria-label="服务器" style="width:220px" @change="onServerChange">
        <el-option v-for="s in servers" :key="s.id" :label="`${s.name || s.hostname || s.id}（${s.status === 'online' ? '在线' : '离线'}）`" :value="s.id" :disabled="s.status !== 'online'" />
      </el-select>
      <el-button v-if="activeTab === 'list'" type="primary" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </template>
  </PageHead>

  <div v-show="activeTab === 'list'">
    <div v-if="dockerProblem !== 'other' && error" class="dockact">
      <el-button v-if="dockerProblem === 'missing'" type="primary" :loading="instBusy" @click="installDocker">一键安装 Docker</el-button>
      <el-button v-if="dockerProblem === 'daemon'" type="primary" :loading="instBusy" @click="startDocker">启动 Docker 服务</el-button>
      <el-button v-if="installing" @click="showProgress">安装进度</el-button>
    </div>
    <el-alert v-for="(w, i) in warnings" :key="i" :title="w" type="warning" :closable="false" show-icon style="margin-bottom:12px" />
    <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon style="margin-bottom:12px" />
    <div class="card table-wrap">
      <div v-if="rows.length" class="table-top-bar">
        <span class="muted font-13">共 {{ rows.length }} 个运行容器</span>
        <el-button link type="primary" size="small" @click="activeTab = 'store'; onTabChange('store')">＋ 前往应用商店安装应用</el-button>
      </div>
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
          <template #default="{ row }">
            <span v-if="portItems(row).length" class="ports-wrap">
              <template v-for="(p, pi) in portItems(row)" :key="pi">
                <a v-if="p.url" :href="p.url" target="_blank" class="port-link" :title="`打开 ${p.url}`">{{ p.text }}</a>
                <span v-else class="port-text">{{ p.text }}</span>
              </template>
            </span>
            <span v-else class="muted">无</span>
          </template>
        </el-table-column>
        <el-table-column label="启动时间（UTC）" min-width="170"><template #default="{ row }">{{ utc(row.started_at) }}</template></el-table-column>
        <el-table-column prop="restart_count" label="重启" width="60" align="right" />
        <el-table-column label="操作" width="170" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'restart')">重启</el-button>
            <el-button v-if="row.state !== 'running'" link type="success" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'start')">启动</el-button>
            <el-button v-if="row.state === 'running'" link type="danger" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'stop')">停止</el-button>
            <el-button link size="small" @click="viewLogs(row)">日志</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>
    <p v-if="snapshot" class="muted">采集时间（UTC）：{{ utc(snapshot.collected_at) }}<template v-if="snapshot.truncated"> · 容器数超过 {{ rows.length }}，列表已截断</template></p>
    <div v-else-if="!loading && !error" class="card empty-container-card">
      <el-empty description="选择在线服务器查看容器快照或前往应用商店一键部署">
        <el-button type="primary" @click="activeTab = 'store'; onTabChange('store')">前往应用商店一键部署</el-button>
      </el-empty>
    </div>
    <el-dialog v-model="logShow" title="Docker 安装进度" width="560px">
      <p class="muted">后台安装日志（/tmp/docker-install.log）：</p>
      <el-input v-model="logText" type="textarea" :rows="12" readonly />
      <template #footer>
        <el-button :loading="logBusy" @click="showProgress">刷新</el-button>
        <el-button type="primary" @click="logShow = false; refresh()">刷新快照</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="cLogShow" :title="`容器日志 · ${cLogName}`" width="68%" destroy-on-close>
      <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:8px">
        <span class="muted">最近 200 行日志（docker logs --tail 200）</span>
        <el-button size="small" :loading="cLogLoading" @click="fetchContainerLogs(cLogId)">刷新日志</el-button>
      </div>
      <el-input v-model="cLogText" type="textarea" :rows="18" readonly class="mono" />
      <template #footer>
        <el-button @click="cLogShow = false">关闭</el-button>
        <el-button type="primary" @click="copyStr(cLogText)">复制日志</el-button>
      </template>
    </el-dialog>
  </div>

  <div v-show="activeTab === 'store'">
    <DockerStore
      :server-id="sid"
      hide-head
      @update:server-id="onStoreServerChange"
      @go-to-containers="activeTab = 'list'; onTabChange('list')"
      @deployed="refresh"
    />
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
import DockerStore from "./DockerStore.vue";
import { DOCKER_INSTALL_SCRIPT, DOCKER_LOG, DOCKER_START_SCRIPT, dockerProblemKind, runExecAndWait, tailInstallLog } from "../utils/installScripts";

const route = useRoute();
const router = useRouter();
const activeTab = ref<"list" | "store">((route.query.tab as string) === "store" ? "store" : "list");

function onTabChange(tab: string | number | boolean | undefined) {
  const query = { ...route.query };
  if (tab === "store") query.tab = "store";
  else delete query.tab;
  router.replace({ query });
}

function onServerChange() {
  refresh();
}

function onStoreServerChange(newSid: string) {
  sid.value = newSid;
  refresh();
}

watch(() => route.query.tab, (tab) => {
  if (tab === "store" && activeTab.value !== "store") activeTab.value = "store";
  else if (tab !== "store" && activeTab.value !== "list") activeTab.value = "list";
});

const isEmbedded = computed(() => !!route.params.id);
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
  const serverId = sid.value;
  if (!serverId) return;
  try {
    await ElMessageBox.confirm("在该机器后台安装 Docker（系统软件源 docker.io，含服务自启）？需要 root 和外网，约 1-3 分钟。", "安装 Docker", { type: "info", confirmButtonText: "开始安装", cancelButtonText: "取消" });
  } catch { return; }
  if (sid.value !== serverId) {
    ElMessage.warning("服务器已切换，取消安装 Docker");
    return;
  }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(serverId, DOCKER_INSTALL_SCRIPT);
    if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("Docker 已安装，正在刷新快照"); refresh(); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!/INSTALL_STARTED/.test(r.output)) { ElMessage.error("未确认 Docker 安装任务启动"); return; }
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
const curServer = computed(() => servers.value.find(s => s.id === sid.value));
const cBusy = ref<string>("");
const cLogShow = ref(false);
const cLogName = ref("");
const cLogId = ref("");
const cLogText = ref("");
const cLogLoading = ref(false);

interface PortItem {
  text: string;
  url?: string;
}

function portItems(row: Container): PortItem[] {
  const entries = Object.entries(row.ports || {});
  if (!entries.length) return [];
  const res: PortItem[] = [];
  const hostIp = curServer.value?.ipv4 || "127.0.0.1";
  for (const [containerPort, list] of entries) {
    if (!list || !list.length) {
      res.push({ text: containerPort });
      continue;
    }
    for (const p of list) {
      const hp = p.HostPort;
      const text = `${p.HostIp || "0.0.0.0"}:${hp}->${containerPort}`;
      const proto = containerPort.startsWith("443") ? "https" : "http";
      const targetHost = p.HostIp && p.HostIp !== "0.0.0.0" && p.HostIp !== "::" ? p.HostIp : hostIp;
      res.push({
        text,
        url: hp ? `${proto}://${targetHost}:${hp}` : undefined,
      });
    }
  }
  return res;
}

async function controlContainer(row: Container, action: "restart" | "start" | "stop") {
  const serverId = sid.value;
  if (!serverId) return;
  const actText = action === "restart" ? "重启" : action === "start" ? "启动" : "停止";
  try {
    await ElMessageBox.confirm(`确认对容器 “${row.name}” 执行 [${actText}] 操作？`, `${actText}容器`, {
      type: action === "stop" ? "warning" : "info",
      confirmButtonText: `确认${actText}`,
      cancelButtonText: "取消",
    });
  } catch { return; }
  if (sid.value !== serverId) {
    ElMessage.warning("服务器已切换，取消容器操作");
    return;
  }
  cBusy.value = row.id;
  try {
    const cmd = `docker ${action} ${row.id}`;
    const r = await runExecAndWait(serverId, cmd);
    if (!r.ok) {
      ElMessage.error(errMsg(new Error(r.output), `${actText}失败`));
    } else {
      ElMessage.success(`容器 “${row.name}” 已${actText}`);
      void refresh();
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, `${actText}失败`));
  } finally {
    cBusy.value = "";
  }
}

async function viewLogs(row: Container) {
  cLogName.value = row.name;
  cLogId.value = row.id;
  cLogText.value = "";
  cLogShow.value = true;
  await fetchContainerLogs(row.id);
}

async function fetchContainerLogs(id: string) {
  const serverId = sid.value;
  if (!serverId || !id) return;
  cLogLoading.value = true;
  try {
    const cmd = `docker logs --tail 200 ${id}`;
    const r = await runExecAndWait(serverId, cmd);
    if (sid.value !== serverId || cLogId.value !== id) return;
    if (!r.ok) throw new Error(r.output || "Agent 未确认日志读取成功");
    cLogText.value = r.output || "（无日志输出）";
  } catch (e: unknown) {
    if (sid.value === serverId && cLogId.value === id) cLogText.value = errMsg(e, "获取日志失败");
  } finally {
    if (sid.value === serverId && cLogId.value === id) cLogLoading.value = false;
  }
}

async function copyStr(text: string) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    ElMessage.success("已复制到剪贴板");
  } catch {
    ElMessage.warning("复制失败，请手动选择复制");
  }
}

// "docker ps" (without --no-trunc) shows 12 chars; the full 64-char ID is
// still available in the title tooltip.
function shortId(id: string): string { return id.length === 64 ? id.slice(0, 12) : id; }
function stateType(state: string): "success" | "danger" | "warning" | "info" {
  return state === "running" ? "success" : state === "restarting" ? "warning" : state === "dead" ? "danger" : "info";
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
  if (route.params.id && typeof route.params.id === "string") {
    sid.value = route.params.id;
    void refresh();
  }
  try {
    const { data } = await api.get<{ items: Server[] }>("/servers", { signal: listController.signal, timeout: 15000 });
    servers.value = data.items || [];
    if (!sid.value) {
      const first = servers.value.find(s => s.status === "online");
      if (first) { sid.value = first.id; void refresh(); }
    }
  } catch (e) { if (!listController.signal.aborted) error.value = errMsg(e, "服务器列表加载失败"); }
});

watch(() => route.params.id, (newId) => {
  if (newId && typeof newId === "string" && newId !== sid.value) {
    sid.value = newId;
    void refresh();
  }
});

onUnmounted(() => { generation++; controller?.abort(); listController.abort(); });
</script>
<style scoped>
.embedded-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; gap: 12px; flex-wrap: wrap; }
.embedded-title { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.sub-lead { font-size: 16px; font-weight: 700; color: var(--ink); }
.dockact { display: flex; gap: 10px; align-items: center; margin-bottom: 14px; flex-wrap: wrap; }
.table-wrap { overflow-x: auto; }
.mono { font-family: monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
.taggap { margin-left: 6px; }
.ports-wrap { display: flex; flex-direction: column; gap: 3px; }
.port-link { color: var(--brand, #409eff); text-decoration: none; font-size: 12px; font-family: monospace; }
.port-link:hover { text-decoration: underline; }
.port-text { font-size: 12px; font-family: monospace; color: var(--ink-2); }
.table-top-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 14px;
  border-bottom: 1px solid var(--border);
}
.font-13 {
  font-size: 13px;
}
.empty-container-card {
  padding: 24px 0;
  margin-top: 12px;
}
</style>
