<template>
  <div v-if="isEmbedded" class="embedded-head">
    <div class="embedded-title">
      <span class="sub-lead">Docker 容器</span>
      <span class="muted">当前节点容器状态监控与应用商店</span>
    </div>
    <div class="embedded-actions">
      <el-radio-group v-model="activeTab" size="small" @change="onTabChange">
        <el-radio-button value="list">容器列表</el-radio-button>
        <el-radio-button value="store">应用商店</el-radio-button>
      </el-radio-group>
      <el-button v-if="activeTab === 'list'" type="primary" size="small" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
    </div>
  </div>
  <PageHead v-else title="Docker 容器" desc="容器状态监控、生命周期管理与应用商店">
    <template #actions>
      <div class="head-controls">
        <el-radio-group v-model="activeTab" @change="onTabChange">
          <el-radio-button value="list">容器列表</el-radio-button>
          <el-radio-button value="store">应用商店</el-radio-button>
        </el-radio-group>
        <ServerPicker v-model="sid" placeholder="选择服务器" width="220px" :filter="s => s.status === 'online'" @change="onServerChange" />
        <el-button v-if="activeTab === 'list'" type="primary" :loading="loading" :disabled="!sid" @click="refresh">刷新快照</el-button>
      </div>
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

    <el-tabs v-model="managerTab" class="manager-tabs" @tab-change="onManagerTabChange">
      <el-tab-pane label="容器" name="containers">
        <div class="card table-wrap">
          <div class="table-top-bar">
            <span class="muted font-13">共 {{ filteredRows.length }} / {{ rows.length }} 个容器</span>
            <div class="table-tools">
              <el-select v-model="stateFilter" size="small" style="width: 120px">
                <el-option value="all" label="全部状态" />
                <el-option value="running" label="运行中" />
                <el-option value="exited" label="已退出" />
              </el-select>
              <el-input v-model="keyword" size="small" clearable placeholder="搜索名称 / 镜像 / ID" style="width: 210px" />
              <el-checkbox v-model="autoRefresh" size="small" @change="onAutoRefreshChange">15s 自动刷新</el-checkbox>
              <el-button link type="primary" size="small" @click="activeTab = 'store'; onTabChange('store')">＋ 前往应用商店安装应用</el-button>
            </div>
          </div>
          <div v-if="selectedRows.length" class="batch-bar">
            <span class="muted">已选 {{ selectedRows.length }} 项：</span>
            <el-button size="small" type="success" plain :loading="batchBusy" @click="batchControl('start')">批量启动</el-button>
            <el-button size="small" type="warning" plain :loading="batchBusy" @click="batchControl('stop')">批量停止</el-button>
            <el-button size="small" type="danger" plain :loading="batchBusy" @click="batchControl('delete')">批量删除</el-button>
            <el-button link size="small" @click="selectionRef?.clearSelection()">清空选择</el-button>
          </div>
          <el-table ref="selectionRef" v-loading="loading" :data="filteredRows" empty-text="该机器没有容器或尚未采集" stripe @selection-change="onSelectionChange">
            <el-table-column type="selection" width="42" />
            <el-table-column label="容器" min-width="210">
              <template #default="{ row }"><strong>{{ row.name }}</strong><div class="mono muted">{{ shortId(row.id) }}</div></template>
            </el-table-column>
            <el-table-column prop="image" label="镜像" min-width="140" show-overflow-tooltip />
            <el-table-column label="状态" width="140">
              <template #default="{ row }">
                <el-tag :type="stateType(row.state)" size="small">{{ row.state }}</el-tag>
                <el-tag v-if="row.health && row.health !== 'none'" :type="row.health === 'healthy' ? 'success' : 'warning'" size="small" class="taggap">{{ row.health }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="CPU / 内存" min-width="150">
              <template #default="{ row }">
                <template v-if="row.stats">{{ row.stats.CPUPerc }} · {{ row.stats.MemUsage }}（{{ row.stats.MemPerc }}）</template>
                <span v-else class="muted">— {{ row.state === "running" ? "（Agent 未返回）" : "未运行" }}</span>
              </template>
            </el-table-column>
            <el-table-column label="端口映射" min-width="180">
              <template #default="{ row }">
                <span v-if="portItems(row).length" class="ports-wrap">
                  <template v-for="(p, pi) in portItems(row)" :key="pi">
                    <a v-if="p.url" :href="p.url" target="_blank" rel="noopener noreferrer" class="port-link" :title="`打开 ${p.url}`">{{ p.text }}</a>
                    <span v-else class="port-text">{{ p.text }}</span>
                  </template>
                </span>
                <span v-else class="muted">无</span>
              </template>
            </el-table-column>
            <el-table-column label="启动时间（UTC）" min-width="160"><template #default="{ row }">{{ utc(row.started_at) }}</template></el-table-column>
            <el-table-column prop="restart_count" label="重启" width="60" align="right" />
            <el-table-column label="操作" width="280" fixed="right">
              <template #default="{ row }">
                <el-button v-if="row.state !== 'running'" link type="success" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'start')">启动</el-button>
                <el-button v-if="row.state === 'running'" link type="warning" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'stop')">停止</el-button>
                <el-button link type="primary" size="small" :loading="cBusy === row.id" @click="controlContainer(row, 'restart')">重启</el-button>
                <el-dropdown trigger="click" @command="(cmd: string) => onRowCommand(cmd, row)">
                  <el-button link size="small">更多 ▾</el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item v-if="row.state === 'running'" command="pause">暂停</el-dropdown-item>
                      <el-dropdown-item v-if="row.state === 'paused'" command="unpause">恢复</el-dropdown-item>
                      <el-dropdown-item command="logs">实时日志</el-dropdown-item>
                      <el-dropdown-item command="inspect">详情 Inspect</el-dropdown-item>
                      <el-dropdown-item command="shell">进入容器 Shell</el-dropdown-item>
                      <el-dropdown-item command="delete" divided>删除（强制清除）</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </template>
            </el-table-column>
          </el-table>
        </div>
        <p v-if="snapshot" class="muted">
          采集时间（UTC）：{{ utc(snapshot.collected_at) }}
          <template v-if="snapshot.truncated"> · 快照被截断，仅显示采集到的 {{ rows.length }} 个容器；请缩小范围或稍后重试</template>
        </p>
        <div v-else-if="!loading && !error" class="card empty-container-card">
          <el-empty description="选择在线服务器查看容器快照或前往应用商店一键部署">
            <el-button type="primary" @click="activeTab = 'store'; onTabChange('store')">前往应用商店一键部署</el-button>
          </el-empty>
        </div>
      </el-tab-pane>

      <!-- 镜像管理 -->
      <el-tab-pane label="镜像" name="images">
        <div class="card table-wrap">
          <div class="table-top-bar">
            <span class="muted font-13">共 {{ images.length }} 个镜像</span>
            <div class="table-tools">
              <el-input v-model="newImage" size="small" clearable placeholder="镜像名:Tag，如 nginx:alpine" style="width: 260px" />
              <el-button size="small" type="primary" :loading="imageBusy" :disabled="!sid || !newImage.trim()" @click="pullImage">拉取镜像</el-button>
              <el-button size="small" type="danger" plain :loading="imageBusy" :disabled="!sid" @click="pruneImages">清理悬空镜像</el-button>
              <el-button size="small" :loading="imageBusy" :disabled="!sid" @click="fetchImages">刷新</el-button>
            </div>
          </div>
          <el-table v-loading="imageBusy" :data="images" empty-text="暂无镜像" stripe>
            <el-table-column prop="Repository" label="仓库" min-width="200" show-overflow-tooltip />
            <el-table-column prop="Tag" label="标签" width="160" />
            <el-table-column prop="ID" label="ID" min-width="130" />
            <el-table-column prop="CreatedSince" label="创建时间" min-width="150" />
            <el-table-column prop="Size" label="大小" width="120" />
            <el-table-column label="操作" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" :loading="imageBusy" @click="removeImage(row)">删除</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <!-- 网络与存储卷 -->
      <el-tab-pane label="网络与存储卷" name="networks">
        <div class="split-grid">
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">网络（{{ networks.length }}）</span>
              <div class="table-tools">
                <el-input v-model="newNetwork" size="small" clearable placeholder="新网络名称" style="width: 150px" />
                <el-button size="small" type="primary" :disabled="!sid || !newNetwork.trim()" @click="createNetwork">新建</el-button>
              </div>
            </div>
            <el-table :data="networks" empty-text="暂无网络" stripe size="small">
              <el-table-column prop="Name" label="名称" min-width="140" />
              <el-table-column prop="Driver" label="驱动" width="100" />
              <el-table-column prop="Scope" label="作用域" width="90" />
              <el-table-column prop="Subnet" label="子网" min-width="130" />
              <el-table-column label="操作" width="70" fixed="right">
                <template #default="{ row }"><el-button link type="danger" size="small" @click="removeNetwork(row)">删除</el-button></template>
              </el-table-column>
            </el-table>
          </div>
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">存储卷（{{ volumes.length }}）</span>
              <div class="table-tools">
                <el-input v-model="newVolume" size="small" clearable placeholder="新卷名称" style="width: 150px" />
                <el-button size="small" type="primary" :disabled="!sid || !newVolume.trim()" @click="createVolume">新建</el-button>
              </div>
            </div>
            <el-table :data="volumes" empty-text="暂无存储卷" stripe size="small">
              <el-table-column prop="Name" label="名称" min-width="170" />
              <el-table-column prop="Driver" label="驱动" width="100" />
              <el-table-column prop="Mountpoint" label="挂载点" min-width="180" show-overflow-tooltip />
              <el-table-column label="操作" width="70" fixed="right">
                <template #default="{ row }"><el-button link type="danger" size="small" @click="removeVolume(row)">删除</el-button></template>
              </el-table-column>
            </el-table>
          </div>
        </div>
      </el-tab-pane>

      <!-- Compose 部署 -->
      <el-tab-pane label="Compose 部署" name="compose">
        <div class="split-grid">
          <div class="card compose-card">
            <h3>新建 Compose 项目</h3>
            <el-form label-position="top" size="small">
              <el-form-item label="项目名称"><el-input v-model="composeProject" placeholder="例如 my-stack" /></el-form-item>
              <el-form-item label="docker-compose.yml">
                <el-input v-model="composeYaml" type="textarea" :rows="16" class="mono" placeholder="services:&#10;  web:&#10;    image: nginx:alpine&#10;    ports: ['8080:80']" />
              </el-form-item>
              <el-button type="primary" :loading="composeBusy" :disabled="!sid" @click="deployCompose">写入目录并 up -d</el-button>
            </el-form>
          </div>
          <div class="card table-wrap">
            <div class="table-top-bar">
              <span class="muted font-13">运行中的 Compose 项目（{{ composeProjects.length }}）</span>
              <el-button size="small" :loading="composeBusy" :disabled="!sid" @click="fetchComposeProjects">刷新</el-button>
            </div>
            <el-table :data="composeProjects" empty-text="暂无 Compose 项目" stripe size="small">
              <el-table-column prop="Name" label="项目名" min-width="150" />
              <el-table-column prop="Status" label="状态" min-width="180" show-overflow-tooltip />
              <el-table-column prop="ConfigFiles" label="配置文件" min-width="200" show-overflow-tooltip />
            </el-table>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="logShow" title="Docker 安装进度" width="560px" class="log-dialog">
      <p class="muted dialog-note">后台安装日志（/tmp/docker-install.log）：</p>
      <el-input v-model="logText" type="textarea" :rows="12" readonly class="log-textarea mono" />
      <template #footer>
        <el-button :loading="logBusy" @click="showProgress">刷新</el-button>
        <el-button type="primary" @click="logShow = false; refresh()">刷新快照</el-button>
      </template>
    </el-dialog>

    <!-- 容器实时日志 -->
    <el-dialog v-model="cLogShow" :title="`容器日志 · ${cLogName}`" width="68%" destroy-on-close class="log-dialog">
      <div class="log-dialog-toolbar">
        <span class="muted">最近 {{ logLines }} 行日志</span>
        <el-select v-model="logLines" size="small" style="width: 100px">
          <el-option :value="100" label="100 行" /><el-option :value="500" label="500 行" />
        </el-select>
        <el-button size="small" :loading="cLogLoading" @click="fetchContainerLogs(cLogId)">刷新日志</el-button>
      </div>
      <el-input v-model="cLogText" type="textarea" :rows="18" readonly class="log-textarea mono" />
      <template #footer>
        <el-button @click="cLogShow = false">关闭</el-button>
        <el-button type="primary" @click="copyStr(cLogText)">复制日志</el-button>
      </template>
    </el-dialog>

    <!-- Inspect 详情 -->
    <el-dialog v-model="inspectShow" :title="`容器详情 · ${inspectName}`" width="70%" destroy-on-close class="log-dialog">
      <div v-if="inspectLoading" class="muted">正在读取 docker inspect…</div>
      <div v-else class="inspect-grid">
        <div class="inspect-section">
          <h4>基本信息</h4>
          <p><span class="muted">ID：</span><span class="mono">{{ inspectData.Id || '—' }}</span></p>
          <p><span class="muted">镜像：</span><span class="mono">{{ inspectData.Image || '—' }}</span></p>
          <p><span class="muted">状态：</span>{{ inspectData.Status || '—' }}</p>
        </div>
        <div class="inspect-section">
          <h4>环境变量</h4>
          <div v-if="inspectData.Env.length" class="mono inspect-list">
            <div v-for="(e, i) in inspectData.Env" :key="i">{{ e }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>端口映射</h4>
          <div v-if="Object.keys(inspectData.Ports).length" class="mono inspect-list">
            <div v-for="(items, p) in inspectData.Ports" :key="p">{{ p }} → {{ items.join(', ') }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>卷挂载</h4>
          <div v-if="inspectData.Mounts.length" class="mono inspect-list">
            <div v-for="(m, i) in inspectData.Mounts" :key="i">{{ m.Source }} → {{ m.Destination }} ({{ m.Mode }})</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>网络</h4>
          <div v-if="Object.keys(inspectData.Networks).length" class="mono inspect-list">
            <div v-for="(n, name) in inspectData.Networks" :key="name">{{ name }}：{{ n.IPAddress || '—' }}</div>
          </div>
          <p v-else class="muted">无</p>
        </div>
        <div class="inspect-section">
          <h4>启动命令</h4>
          <p class="mono">{{ inspectData.Cmd || '—' }}</p>
          <p class="mono">{{ inspectData.Entrypoint || '' }}</p>
        </div>
      </div>
      <template #footer>
        <el-button @click="inspectShow = false">关闭</el-button>
        <el-button type="primary" @click="copyStr(JSON.stringify(inspectData, null, 2))">复制 JSON</el-button>
      </template>
    </el-dialog>

    <!-- 容器内命令执行（Shell） -->
    <el-dialog v-model="shellShow" :title="`容器 Shell · ${shellName}`" width="68%" destroy-on-close class="log-dialog">
      <p class="muted dialog-note">在容器内执行命令（docker exec，非交互会话；默认 sh）。</p>
      <div class="shell-input-row">
        <el-input v-model="shellCommand" class="mono" placeholder="例如：ls -la /app" @keyup.enter="runShellCommand" />
        <el-button type="primary" :loading="shellBusy" @click="runShellCommand">执行</el-button>
      </div>
      <el-input v-model="shellOutput" type="textarea" :rows="16" readonly class="log-textarea mono" />
      <template #footer><el-button @click="shellShow = false">关闭</el-button></template>
    </el-dialog>
  </div>

  <div v-show="activeTab === 'store'">
    <DockerStore
      :server-id="sid"
      :containers="rows"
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
import { api, errMsg } from "../api";
import PageHead from "../components/PageHead.vue";
import ServerPicker from "../components/ServerPicker.vue";
import DockerStore from "./DockerStore.vue";
import { useServers } from "../composables/useServers";
import { createRequestEpoch } from "../utils/requestEpoch";
import { DOCKER_INSTALL_SCRIPT, DOCKER_LOG, DOCKER_START_SCRIPT, dockerProblemKind, runExecAndWait, tailInstallLog } from "../utils/installScripts";
import {
  buildDockerBackgroundJob, composeCommand, containerControlCommand, escapedCommand,
  isValidDockerPath, shellArg, writeComposeFileScript
} from "../utils/dockerDeploy";

const route = useRoute();
const router = useRouter();
const activeTab = ref<"list" | "store">((route.query.tab as string) === "store" ? "store" : "list");

function onTabChange(tab: string | number | boolean | undefined) {
  const query = { ...route.query };
  if (tab === "store") query.tab = "store"; else delete query.tab;
  router.replace({ query });
}
function onServerChange() { refresh(); }
function onStoreServerChange(newSid: string) { sid.value = newSid; refresh(); }
watch(() => route.query.tab, tab => {
  if (tab === "store" && activeTab.value !== "store") activeTab.value = "store";
  else if (tab !== "store" && activeTab.value !== "list") activeTab.value = "list";
});

const isEmbedded = computed(() => !!route.params.id);
interface DockerPort { HostIp: string; HostPort: string }
interface Stats { ID: string; CPUPerc: string; MemUsage: string; MemPerc: string; NetIO: string; BlockIO: string; PIDs: string }
interface Container { id: string; name: string; image: string; state: string; health: string; started_at: string; restart_count: number; ports?: Record<string, DockerPort[] | null>; stats?: Stats | null }
interface Snapshot { collected_at: string; containers: Container[]; truncated: boolean; warnings: string[] }
const { servers, ready: serversReady } = useServers();
const sid = ref("");
const snapshot = ref<Snapshot | null>(null);
const loading = ref(false);
const error = ref("");
const requestEpoch = createRequestEpoch();
let controller: AbortController | undefined;
let snapshotServerId = "";
const rows = computed(() => snapshot.value?.containers ?? []);
const warnings = computed(() => snapshot.value?.warnings ?? []);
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
  if (sid.value !== serverId) { ElMessage.warning("服务器已切换，取消安装 Docker"); return; }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(serverId, DOCKER_INSTALL_SCRIPT);
    if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("Docker 已安装，正在刷新快照"); refresh(); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!/INSTALL_STARTED/.test(r.output)) { ElMessage.error("未确认 Docker 安装任务启动"); return; }
    installing.value = true;
    ElMessage.success("安装已在后台开始，2-3 分钟后点“安装进度”查看");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "安装失败")); }
  finally { instBusy.value = false; }
}
async function startDocker() {
  if (!sid.value) return;
  instBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, DOCKER_START_SCRIPT);
    if (!r.ok || /DOCKER_START_FAILED|DOCKER_MISSING/.test(r.output)) { ElMessage.error(errMsg(new Error(r.output), "启动失败")); return; }
    ElMessage.success("Docker 服务已启动"); refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "启动失败")); }
  finally { instBusy.value = false; }
}
async function showProgress() {
  logShow.value = true; logBusy.value = true;
  try {
    logText.value = await tailInstallLog(sid.value, DOCKER_LOG);
    if (/Hello from Docker|Server Version/i.test(logText.value)) { installing.value = false; ElMessage.success("Docker 安装完成"); refresh(); }
  } catch (e: unknown) { logText.value = errMsg(e, "读取进度失败"); }
  finally { logBusy.value = false; }
}

const curServer = computed(() => servers.value.find(s => s.id === sid.value));
const cBusy = ref("");
const cLogShow = ref(false);
const cLogName = ref("");
const cLogId = ref("");
const cLogText = ref("");
const cLogLoading = ref(false);
const logLines = ref(100);
interface PortItem { text: string; url?: string }
function portItems(row: Container): PortItem[] {
  const entries = Object.entries(row.ports || {});
  if (!entries.length) return [];
  const res: PortItem[] = [];
  const hostIp = curServer.value?.ipv4 || "127.0.0.1";
  for (const [containerPort, list] of entries) {
    if (!list || !list.length) { res.push({ text: containerPort }); continue; }
    for (const p of list) {
      const hp = p.HostPort;
      const text = `${p.HostIp || "0.0.0.0"}:${hp}->${containerPort}`;
      const proto = containerPort.startsWith("443") ? "https" : "http";
      const targetHost = p.HostIp && p.HostIp !== "0.0.0.0" && p.HostIp !== "::" ? p.HostIp : hostIp;
      res.push({ text, url: hp ? `${proto}://${targetHost}:${hp}` : undefined });
    }
  }
  return res;
}

async function controlContainer(row: Container, action: "start" | "stop" | "restart" | "pause" | "unpause") {
  if (!sid.value) return;
  const actText = { start: "启动", stop: "停止", restart: "重启", pause: "暂停", unpause: "恢复" }[action];
  try {
    await ElMessageBox.confirm(`确认对容器 “${row.name}” 执行 [${actText}] 操作？`, `${actText}容器`, {
      type: action === "stop" ? "warning" : "info", confirmButtonText: `确认${actText}`, cancelButtonText: "取消"
    });
  } catch { return; }
  if (!sid.value) return;
  cBusy.value = row.id;
  try {
    const r = await runExecAndWait(sid.value, containerControlCommand(action, row.name));
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), `${actText}失败`));
    else { ElMessage.success(`容器 “${row.name}” 已${actText}`); void refresh(); }
  } catch (e: unknown) { ElMessage.error(errMsg(e, `${actText}失败`)); }
  finally { cBusy.value = ""; }
}

async function deleteContainer(row: Container, force: boolean): Promise<boolean> {
  if (!sid.value) return false;
  const tip = force
    ? `强制删除容器 “${row.name}”（docker rm -f）。运行中的容器会被立即停止且无法恢复，请确认！`
    : `确认删除容器 “${row.name}”？仅能删除已停止的容器。`;
  try { await ElMessageBox.confirm(tip, force ? "强制删除容器" : "删除容器", { type: "error", confirmButtonText: force ? "确认强制删除" : "确认删除", cancelButtonText: "取消" }); }
  catch { return false; }
  const r = await runExecAndWait(sid.value, containerControlCommand(force ? "rm -f" : "rm", row.name));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "删除失败")); return false; }
  ElMessage.success(`容器 “${row.name}” 已删除`);
  return true;
}

async function viewLogs(row: Container) {
  cLogName.value = row.name; cLogId.value = row.name; cLogText.value = ""; cLogShow.value = true;
  await fetchContainerLogs(row.name);
}
async function fetchContainerLogs(name: string) {
  if (!sid.value || !name) return;
  cLogLoading.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "logs", `--tail=${logLines.value}`, name]));
    if (!r.ok) throw new Error(r.output || "Agent 未确认日志读取成功");
    cLogText.value = r.output || "（无日志输出）";
  } catch (e: unknown) { cLogText.value = errMsg(e, "获取日志失败"); }
  finally { cLogLoading.value = false; }
}

// ---- Inspect ----
interface InspectData {
  Id: string; Image: string; Status: string; Env: string[]; Ports: Record<string, string[]>;
  Mounts: { Source: string; Destination: string; Mode: string }[];
  Networks: Record<string, { IPAddress?: string }>; Cmd: string; Entrypoint: string;
}
const inspectShow = ref(false);
const inspectLoading = ref(false);
const inspectName = ref("");
const inspectData = ref<InspectData>({ Id: "", Image: "", Status: "", Env: [], Ports: {}, Mounts: [], Networks: {}, Cmd: "", Entrypoint: "" });
async function viewInspect(row: Container) {
  if (!sid.value) return;
  inspectName.value = row.name;
  inspectShow.value = true;
  inspectLoading.value = true;
  const script = [
    "set -eu",
    `docker inspect ${shellArg(row.name)} > /tmp/panel-inspect.json`,
    "cat /tmp/panel-inspect.json",
    "rm -f /tmp/panel-inspect.json"
  ].join("\n");
  try {
    const r = await runExecAndWait(sid.value, script, 8);
    if (!r.ok) throw new Error(r.output || "docker inspect 失败");
    const arr = JSON.parse(r.output.slice(r.output.indexOf("["), r.output.lastIndexOf("]") + 1)) as Record<string, unknown>[];
    const raw = arr[0] || {};
    const cfg = (raw.Config || {}) as Record<string, unknown>;
    const state = (raw.State || {}) as Record<string, unknown>;
    const net = (raw.NetworkSettings || {}) as Record<string, unknown>;
    const ports: Record<string, string[]> = {};
    for (const [k, v] of Object.entries((net.Ports || {}) as Record<string, unknown>)) {
      ports[k] = Array.isArray(v) ? (v as { HostIp?: string; HostPort?: string }[]).map(p => `${p.HostIp || "0.0.0.0"}:${p.HostPort || ""}`) : [];
    }
    const cmd = cfg.Cmd as string[] | undefined;
    const entry = cfg.Entrypoint as string[] | undefined;
    inspectData.value = {
      Id: String(raw.Id || ""), Image: String(cfg.Image || ""), Status: String(state.Status || ""),
      Env: Array.isArray(cfg.Env) ? cfg.Env as string[] : [], Ports: ports,
      Mounts: Array.isArray(raw.Mounts) ? (raw.Mounts as InspectData["Mounts"]) : [],
      Networks: (net.Networks || {}) as InspectData["Networks"],
      Cmd: cmd?.join(" ") || "", Entrypoint: entry?.join(" ") || ""
    };
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "读取容器详情失败"));
    inspectData.value = { Id: "", Image: "", Status: "", Env: [], Ports: {}, Mounts: [], Networks: {}, Cmd: "", Entrypoint: "" };
  } finally { inspectLoading.value = false; }
}

// ---- 容器 Shell ----
const shellShow = ref(false);
const shellName = ref("");
const shellCommand = ref("");
const shellOutput = ref("");
const shellBusy = ref(false);
function openShell(row: Container) { shellName.value = row.name; shellCommand.value = ""; shellOutput.value = ""; shellShow.value = true; }
async function runShellCommand() {
  const cmd = shellCommand.value.trim();
  if (!cmd || !sid.value) return;
  shellBusy.value = true;
  try {
    // 命令作为单个 shell 参数传入 sh -c，避免命令串进入外层脚本。
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "exec", shellName.value, "sh", "-c", cmd]));
    shellOutput.value = r.ok ? (r.output || "（无输出）") : errMsg(new Error(r.output), "执行失败");
  } catch (e: unknown) { shellOutput.value = errMsg(e, "执行失败"); }
  finally { shellBusy.value = false; }
}

async function onRowCommand(cmd: string, row: Container) {
  if (cmd === "pause" || cmd === "unpause") await controlContainer(row, cmd);
  else if (cmd === "logs") await viewLogs(row);
  else if (cmd === "inspect") await viewInspect(row);
  else if (cmd === "shell") openShell(row);
  else if (cmd === "delete") {
    const force = row.state === "running";
    if (await deleteContainer(row, force)) void refresh();
  }
}

// ---- 批量操作 ----
const selectionRef = ref<{ clearSelection(): void } | null>(null);
const selectedRows = ref<Container[]>([]);
const batchBusy = ref(false);
function onSelectionChange(rows: Container[]) { selectedRows.value = rows; }
async function batchControl(action: "start" | "stop" | "delete") {
  if (!selectedRows.value.length || !sid.value) return;
  const list = [...selectedRows.value];
  const label = { start: "启动", stop: "停止", delete: "删除" }[action];
  try {
    await ElMessageBox.confirm(`确认批量${label} ${list.length} 个容器？`, `批量${label}`, { type: action === "delete" ? "error" : "warning", confirmButtonText: `确认${label}`, cancelButtonText: "取消" });
  } catch { return; }
  batchBusy.value = true;
  let ok = 0;
  try {
    for (const row of list) {
      if (action === "delete") {
        const r = await runExecAndWait(sid.value!, containerControlCommand("rm -f", row.name));
        if (r.ok) ok++;
      } else {
        const r = await runExecAndWait(sid.value!, containerControlCommand(action, row.name));
        if (r.ok) ok++;
      }
    }
    ElMessage[ok === list.length ? "success" : "warning"](`批量${label}完成：${ok}/${list.length} 个成功`);
    selectionRef.value?.clearSelection();
    void refresh();
  } finally { batchBusy.value = false; }
}

// ---- 过滤与自动刷新 ----
const stateFilter = ref("all");
const keyword = ref("");
const autoRefresh = ref(false);
let refreshTimer: number | undefined;
const filteredRows = computed(() => {
  const q = keyword.value.trim().toLowerCase();
  return rows.value.filter(c => {
    if (stateFilter.value === "running" && c.state !== "running") return false;
    if (stateFilter.value === "exited" && c.state !== "exited" && c.state !== "dead") return false;
    return !q || c.name.toLowerCase().includes(q) || c.image.toLowerCase().includes(q) || c.id.toLowerCase().includes(q);
  });
});
function onAutoRefreshChange(on: boolean) {
  if (refreshTimer) { window.clearInterval(refreshTimer); refreshTimer = undefined; }
  if (on) refreshTimer = window.setInterval(() => { if (activeTab.value === "list" && sid.value) void refresh(false); }, 15000);
}

// ---- 镜像管理 ----
interface ImageRow { Repository: string; Tag: string; ID: string; CreatedSince: string; Size: string }
const images = ref<ImageRow[]>([]);
const newImage = ref("");
const imageBusy = ref(false);
async function fetchImages() {
  if (!sid.value) return;
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker images --format '{{json .}}'", 8);
    if (!r.ok) throw new Error(r.output);
    images.value = r.output.split(/\r?\n/).filter(Boolean).map(line => {
      try { return JSON.parse(line) as ImageRow; } catch { return null; }
    }).filter((x): x is ImageRow => !!x);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "获取镜像列表失败")); }
  finally { imageBusy.value = false; }
}
async function pullImage() {
  const name = newImage.value.trim();
  if (!sid.value || !name || !/^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$/.test(name)) { ElMessage.error("镜像名:Tag 不合法"); return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "pull", name]), 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "拉取失败"));
    else { ElMessage.success("镜像已拉取"); newImage.value = ""; await fetchImages(); }
  } finally { imageBusy.value = false; }
}
async function removeImage(row: ImageRow) {
  if (!sid.value) return;
  const refName = `${row.Repository}:${row.Tag}`;
  try { await ElMessageBox.confirm(`确认删除镜像 “${refName}”？如有容器正在使用将失败。`, "删除镜像", { type: "warning" }); }
  catch { return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, escapedCommand(["docker", "rmi", row.ID]));
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
    else { ElMessage.success("镜像已删除"); await fetchImages(); }
  } finally { imageBusy.value = false; }
}
async function pruneImages() {
  if (!sid.value) return;
  try { await ElMessageBox.confirm("确认清理所有无用悬空镜像（docker image prune -f）？", "清理镜像", { type: "warning" }); }
  catch { return; }
  imageBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker image prune -f", 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "清理失败"));
    else { ElMessage.success(r.output.trim() || "清理完成"); await fetchImages(); }
  } finally { imageBusy.value = false; }
}

// ---- 网络与存储卷 ----
interface NetworkRow { Name: string; Driver: string; Scope: string; Subnet?: string }
interface VolumeRow { Name: string; Driver: string; Mountpoint: string }
const networks = ref<NetworkRow[]>([]);
const volumes = ref<VolumeRow[]>([]);
const newNetwork = ref("");
const newVolume = ref("");
function validResourceName(name: string): boolean { return /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(name); }
async function fetchNetworksVolumes() {
  if (!sid.value) return;
  const serverId = sid.value;
  const r1 = await runExecAndWait(serverId, 'ids=$(docker network ls -q) || exit; if [ -n "$ids" ]; then docker network inspect $ids; else printf "[]\\n"; fi', 8);
  const r2 = await runExecAndWait(serverId, "docker volume ls --format '{{json .}}'", 8);
  if (sid.value !== serverId) return;
  if (r1.ok) {
    try {
      const rows = JSON.parse(r1.output) as (NetworkRow & { IPAM?: { Config?: { Subnet?: string }[] } })[];
      networks.value = rows.map(row => ({ Name: row.Name, Driver: row.Driver, Scope: row.Scope, Subnet: row.IPAM?.Config?.map(c => c.Subnet).filter(Boolean).join(", ") || "" }));
    } catch (e) { ElMessage.error(errMsg(e, "读取 Docker 网络失败")); }
  }
  if (r2.ok) volumes.value = r2.output.split(/\r?\n/).filter(Boolean).map(line => {
    try { return JSON.parse(line) as VolumeRow; } catch { return null; }
  }).filter((x): x is VolumeRow => !!x);
}
async function createNetwork() {
  const name = newNetwork.value.trim();
  if (!validResourceName(name)) { ElMessage.error("网络名称不合法"); return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "network", "create", name]));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "创建网络失败")); return; }
  newNetwork.value = ""; ElMessage.success("网络已创建"); await fetchNetworksVolumes();
}
async function removeNetwork(row: NetworkRow) {
  try { await ElMessageBox.confirm(`确认删除网络 “${row.Name}”？`, "删除网络", { type: "warning" }); } catch { return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "network", "rm", row.Name]));
  if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
  else { ElMessage.success("网络已删除"); await fetchNetworksVolumes(); }
}
async function createVolume() {
  const name = newVolume.value.trim();
  if (!validResourceName(name)) { ElMessage.error("卷名称不合法"); return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "volume", "create", name]));
  if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "创建卷失败")); return; }
  newVolume.value = ""; ElMessage.success("存储卷已创建"); await fetchNetworksVolumes();
}
async function removeVolume(row: VolumeRow) {
  try { await ElMessageBox.confirm(`确认删除存储卷 “${row.Name}”？卷内数据将无法恢复。`, "删除存储卷", { type: "error" }); } catch { return; }
  const r = await runExecAndWait(sid.value, escapedCommand(["docker", "volume", "rm", row.Name]));
  if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "删除失败"));
  else { ElMessage.success("存储卷已删除"); await fetchNetworksVolumes(); }
}

// ---- Compose ----
interface ComposeRow { Name: string; Status: string; ConfigFiles: string }
const composeProjects = ref<ComposeRow[]>([]);
const composeProject = ref("");
const composeYaml = ref("");
const composeBusy = ref(false);
async function fetchComposeProjects() {
  if (!sid.value) return;
  composeBusy.value = true;
  try {
    const r = await runExecAndWait(sid.value, "docker compose ls --format json", 8);
    if (!r.ok) throw new Error(r.output);
    composeProjects.value = r.output.split(/\r?\n/).filter(Boolean).map(line => {
      try {
        const o = JSON.parse(line) as ComposeRow;
        return { Name: o.Name || "", Status: o.Status || "", ConfigFiles: o.ConfigFiles || "" };
      } catch { return null; }
    }).filter((x): x is ComposeRow => !!x);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "获取 Compose 项目失败")); }
  finally { composeBusy.value = false; }
}
async function deployCompose() {
  const project = composeProject.value.trim();
  const yaml = composeYaml.value.trim();
  if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(project)) { ElMessage.error("项目名称只允许小写字母、数字和连字符"); return; }
  if (!yaml) { ElMessage.error("请填写 docker-compose.yml 内容"); return; }
  if (!isValidDockerPath(`/opt/server-panel/compose/${project}/docker-compose.yml`)) { ElMessage.error("项目路径不合法"); return; }
  const file = `/opt/server-panel/compose/${project}/docker-compose.yml`;
  composeBusy.value = true;
  try {
    const script = [writeComposeFileScript(file, yaml), composeCommand("up -d", file), "echo 'COMPOSE_DEPLOYED'"].join("\n");
    const r = await runExecAndWait(sid.value, script, 20);
    if (!r.ok) ElMessage.error(errMsg(new Error(r.output), "Compose 部署失败"));
    else { ElMessage.success("Compose 项目已启动"); await fetchComposeProjects(); void refresh(); }
  } catch (e: unknown) { ElMessage.error(errMsg(e, "Compose 部署失败")); }
  finally { composeBusy.value = false; }
}

const managerTab = ref("containers");
async function onManagerTabChange(tab: string | number) {
  if (tab === "images") await fetchImages();
  if (tab === "networks") await fetchNetworksVolumes();
  if (tab === "compose") await fetchComposeProjects();
}

async function copyStr(text: string) {
  if (!text) return;
  try { await navigator.clipboard.writeText(text); ElMessage.success("已复制到剪贴板"); }
  catch { ElMessage.warning("复制失败，请手动选择复制"); }
}
function shortId(id: string): string { return id.length === 64 ? id.slice(0, 12) : id; }
function stateType(state: string): "success" | "danger" | "warning" | "info" {
  return state === "running" ? "success" : state === "restarting" || state === "paused" ? "warning" : state === "dead" ? "danger" : "info";
}
function utc(value?: string): string { return value && !value.startsWith("0001-") ? new Date(value).toISOString().replace("T", " ").slice(0, 19) : "—"; }

async function refresh(clear = true) {
  const serverId = sid.value;
  if (!serverId || (loading.value && snapshotServerId === serverId)) return;
  const request = requestEpoch.issue();
  controller?.abort();
  const active = new AbortController();
  controller = active;
  if (clear && snapshotServerId !== serverId) snapshot.value = null;
  snapshotServerId = serverId;
  error.value = "";
  loading.value = true;
  const deadline = Date.now() + 120000;
  let trace: string | undefined;
  try {
    while (requestEpoch.isCurrent(request) && !active.signal.aborted && Date.now() < deadline) {
      const res = await api.get<Snapshot | { trace: string; status: string }>(`/servers/${encodeURIComponent(serverId)}/docker`, {
        signal: active.signal, timeout: 25000, params: trace ? { trace } : undefined
      });
      if (!requestEpoch.isCurrent(request)) return;
      if (res.status === 202 && "trace" in res.data) {
        trace = res.data.trace;
        continue;
      }
      if ("containers" in res.data) snapshot.value = res.data;
      return;
    }
    if (requestEpoch.isCurrent(request) && !active.signal.aborted) error.value = "容器快照采集超时，请刷新重试";
  } catch (e) { if (requestEpoch.isCurrent(request) && !active.signal.aborted) error.value = errMsg(e, "容器快照获取失败"); }
  finally { if (requestEpoch.isCurrent(request)) loading.value = false; }
}
onMounted(() => {
  if (route.params.id && typeof route.params.id === "string") { sid.value = route.params.id; void refresh(); }
});
watch([servers, serversReady], ([list, ready]) => {
  if (!ready || sid.value || !list.length) return;
  const first = list.find(s => s.status === "online");
  if (first) { sid.value = first.id; void refresh(); }
}, { immediate: true });
watch(() => route.params.id, newId => {
  if (newId && typeof newId === "string" && newId !== sid.value) { sid.value = newId; void refresh(); }
});
watch(() => managerTab.value, () => {});
onUnmounted(() => {
  requestEpoch.invalidate(); controller?.abort();
  if (refreshTimer) window.clearInterval(refreshTimer);
});
</script>
<style scoped>
.embedded-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; gap: 12px; flex-wrap: wrap; }
.embedded-title { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; }
.embedded-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.head-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.sub-lead { font-size: 16px; font-weight: 700; color: var(--ink); }
.dockact { display: flex; gap: 10px; align-items: center; margin-bottom: 14px; flex-wrap: wrap; }
.table-wrap { overflow-x: auto; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
.taggap { margin-left: 6px; }
:deep(.el-table .el-tag) { border: 1px solid var(--card-border); font-weight: 600; }
.ports-wrap { display: flex; flex-direction: column; gap: 4px; }
.port-link { color: var(--brand); text-decoration: none; font-weight: 600; font-size: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.port-link:hover { color: var(--info); text-decoration: underline; }
.port-text { font-size: 12px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--ink-2); }
.table-top-bar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; padding: 8px 14px; border-bottom: 1px solid var(--border); }
.font-13 { font-size: 13px; }
.table-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.empty-container-card { padding: 24px 0; margin-top: 12px; }
.batch-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 8px 14px; background: var(--hover); border-bottom: 1px solid var(--border); }
.manager-tabs :deep(.el-tabs__content) { padding-top: 4px; }
.split-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
@media (max-width: 1100px) { .split-grid { grid-template-columns: 1fr; } }
.compose-card { padding: 14px 18px; }
.compose-card h3 { margin: 0 0 12px; font-size: 13px; color: var(--ink-3); font-weight: 600; }
.log-dialog :deep(.el-dialog__body) { padding: 12px 20px 16px; }
.log-dialog-toolbar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; }
.dialog-note { margin: 0 0 10px; }
.log-textarea :deep(.el-textarea__inner) { background: var(--term-bg); color: var(--term-fg); border-color: var(--border); line-height: 1.6; }
.inspect-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px 20px; max-height: 60vh; overflow: auto; }
.inspect-section { background: var(--hover); border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; }
.inspect-section h4 { margin: 0 0 8px; font-size: 13px; color: var(--ink); }
.inspect-section p { margin: 4px 0; font-size: 12px; }
.inspect-list { max-height: 160px; overflow: auto; line-height: 1.6; word-break: break-all; }
.shell-input-row { display: flex; gap: 8px; margin-bottom: 10px; }
</style>
