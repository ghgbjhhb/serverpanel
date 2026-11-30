<template>
  <PageHead title="任务中心">
    <template #actions>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </template>
  </PageHead>
  <div v-if="lifecycle.length" class="card lifecycle-card">
    <h3>面板维护任务</h3>
    <div v-for="item in lifecycle" :key="item.name" class="lifecycle-row">
      <div class="lifecycle-line">
        <strong>{{ item.name }}</strong>
        <el-tag size="small" :type="tagType(item.phase)">{{ stateLabel(item.phase) }}</el-tag>
        <span v-if="item.version" class="mono">{{ item.version }}</span>
        <span class="muted mono">{{ item.updated_at ? fmtTime(item.updated_at) : "" }}</span>
      </div>
      <p class="muted lifecycle-msg">{{ item.message }}</p>
    </div>
  </div>
  <div class="card">
    <div class="task-toolbar">
      <el-select v-model="kind" clearable placeholder="全部类型" class="filter-select" @change="onFilterChange">
        <el-option v-for="(label, value) in kinds" :key="value" :value="value" :label="label" />
      </el-select>
      <el-select v-model="state" clearable placeholder="全部状态" class="filter-select" @change="onFilterChange">
        <el-option v-for="value in stateOptions" :key="value" :value="value" :label="stateLabel(value)" />
      </el-select>
      <el-select v-model="serverId" clearable filterable placeholder="全部节点" class="filter-server" @change="onFilterChange">
        <el-option v-for="node in serverList" :key="node.id" :value="node.id" :label="node.name" />
      </el-select>
      <span class="muted toolbar-meta">共 <span class="mono">{{ total }}</span> 条 · 保留 7 天</span>
    </div>
    <el-table :data="rows" v-loading="loading" row-key="id">
      <el-table-column label="类型" width="120">
        <template #default="{ row }">{{ kinds[row.kind] || row.kind }}</template>
      </el-table-column>
      <el-table-column label="目标" min-width="175" show-overflow-tooltip>
        <template #default="{ row }">{{ names[row.target] || row.target }}</template>
      </el-table-column>
      <el-table-column label="状态" width="105">
        <template #default="{ row }">
          <el-tag size="small" :type="tagType(row.state)">{{ stateLabel(row.state) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="进度" width="145" class-name="progress-cell">
        <template #default="{ row }">
          <el-progress v-if="row.progress >= 0" :percentage="row.progress" :show-text="true" />
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="最近更新" width="175">
        <template #default="{ row }"><span class="mono muted">{{ fmtTime(row.updated_at) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="130" align="right">
        <template #default="{ row }">
          <el-button link type="primary" @click="open(row)">详情</el-button>
          <el-button
            v-if="canCancel(row)"
            link
            type="danger"
            :loading="cancellingId === row.id"
            @click="cancelTask(row)"
          >终止</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无任务记录" />
    <div v-if="total > pageSize" class="pager-wrap">
      <el-pagination
        v-model:current-page="page"
        :page-size="pageSize"
        :total="total"
        layout="prev, pager, next"
        @current-change="load"
      />
    </div>
  </div>
  <el-dialog v-model="visible" title="任务详情" width="min(800px, 95vw)">
    <template v-if="detail">
      <p class="detail-head">
        <strong>{{ kinds[detail.task.kind] || detail.task.kind }}</strong> · {{ stateLabel(detail.task.state) }}
        <span v-if="detail.task.exit !== null" class="mono">（退出码 {{ detail.task.exit }}）</span>
      </p>
      <p class="muted mono detail-id">{{ detail.task.id }}</p>
      <p v-if="detail.task.message" class="detail-msg">{{ detail.task.message }}</p>
      <el-alert v-if="detail.notice" :title="detail.notice" type="warning" :closable="false" class="detail-notice" />
      <pre class="task-log">{{ detail.log || "暂无执行日志" }}</pre>
    </template>
    <template #footer>
      <el-button
        v-if="detail && canCancel(detail.task)"
        type="danger"
        plain
        :loading="cancellingId === detail.task.id"
        @click="cancelTask(detail.task)"
      >终止任务</el-button>
      <el-button :loading="detailBusy" @click="refreshDetail">刷新</el-button>
      <el-button @click="visible = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg, fmtTime, type Server } from "../api";
import PageHead from "../components/PageHead.vue";

interface Task {
  id: string;
  kind: string;
  target: string;
  state: string;
  progress: number;
  exit: number | null;
  message: string;
  updated_at: string;
}
interface Lifecycle {
  phase: string;
  message: string;
  version?: string;
  updated_at?: string;
}
interface Detail {
  task: Task;
  log: string;
  notice?: string;
}

const route = useRoute();
const kinds: Record<string, string> = {
  command: "远程命令",
  transfer: "文件传输",
  deploy: "构建部署",
  deploy_apply: "部署执行",
  automation: "定时命令",
  recovery: "服务自恢复",
};
const stateOptions = ["running", "completed", "failed", "cancelled", "interrupted", "scheduled"];
const labels: Record<string, string> = {
  running: "执行中",
  completed: "完成",
  failed: "失败",
  cancelled: "已终止",
  scheduled: "已调度",
  interrupted: "已中断",
  preparing: "准备中",
  waiting_dns: "等待 DNS",
  transferring: "传输中",
  activating: "接管中",
  restarting: "重启中",
  rolling_back: "回滚中",
  rolled_back: "已回滚",
  needs_attention: "需人工检查",
};
const terminalPhases = new Set(["completed", "failed", "rolled_back", "needs_attention", "idle", ""]);

const rows = ref<Task[]>([]);
const total = ref(0);
const page = ref(1);
const pageSize = 50;
const lifecycle = ref<(Lifecycle & { name: string })[]>([]);
const serverList = ref<Server[]>([]);
const names = computed(() => Object.fromEntries(serverList.value.map((n) => [n.id, n.name])));

const kind = ref(typeof route.query.kind === "string" ? route.query.kind : "");
const state = ref(typeof route.query.state === "string" ? route.query.state : "");
const serverId = ref(typeof route.query.server_id === "string" ? route.query.server_id : "");

const loading = ref(false);
const visible = ref(false);
const detail = ref<Detail>();
const selected = ref("");
const detailBusy = ref(false);
const cancellingId = ref("");

function stateLabel(s: string) {
  return labels[s] || s;
}
function tagType(s: string) {
  if (s === "completed") return "success";
  if (["failed", "interrupted", "cancelled", "needs_attention", "rolled_back"].includes(s)) return "danger";
  if (s === "running") return "primary";
  return "info";
}
function canCancel(row: Task) {
  return row.state === "running" && (row.kind === "command" || row.kind === "deploy_apply");
}

const hasActiveWork = computed(() => {
  if (rows.value.some((r) => r.state === "running")) return true;
  return lifecycle.value.some((l) => !terminalPhases.has(l.phase));
});

let pollTimer: ReturnType<typeof setTimeout> | null = null;
function clearPoll() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}
function schedulePoll() {
  clearPoll();
  if (document.hidden) return;
  if (visible.value) {
    if (detail.value?.task.state === "running") {
      pollTimer = setTimeout(async () => {
        await refreshDetail();
        schedulePoll();
      }, 3000);
    }
    return;
  }
  if (hasActiveWork.value) {
    pollTimer = setTimeout(async () => {
      await load();
      schedulePoll();
    }, 5000);
  }
}

async function load() {
  if (loading.value) return;
  loading.value = true;
  try {
    const params: Record<string, string | number> = { page: page.value, page_size: pageSize };
    if (kind.value) params.kind = kind.value;
    if (state.value) params.state = state.value;
    if (serverId.value) params.server_id = serverId.value;
    const { data } = await api.get<{
      items: Task[];
      total?: number;
      upgrade: Lifecycle;
      migration: Lifecycle;
    }>("/tasks", { params });
    rows.value = data.items || [];
    total.value = typeof data.total === "number" ? data.total : rows.value.length;
    lifecycle.value = [
      { name: "面板升级", ...data.upgrade },
      { name: "面板迁移", ...data.migration },
    ].filter((item) => item.phase);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载任务失败"));
  } finally {
    loading.value = false;
    schedulePoll();
  }
}

function onFilterChange() {
  page.value = 1;
  void load();
}

async function refreshDetail() {
  if (detailBusy.value || !selected.value) return;
  const id = selected.value;
  detailBusy.value = true;
  try {
    const { data } = await api.get<Detail>("/tasks/" + encodeURIComponent(id));
    if (selected.value === id) detail.value = data;
    const index = rows.value.findIndex((row) => row.id === id);
    if (index >= 0) rows.value[index] = data.task;
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "查询任务失败"));
  } finally {
    detailBusy.value = false;
  }
}

function open(row: Task) {
  selected.value = row.id;
  detail.value = { task: row, log: "" };
  visible.value = true;
  void refreshDetail().then(schedulePoll);
}

async function cancelTask(row: Task) {
  try {
    await ElMessageBox.confirm("确认终止该运行中任务？", "终止任务", {
      type: "warning",
      confirmButtonText: "终止",
      cancelButtonText: "取消",
    });
  } catch {
    return;
  }
  cancellingId.value = row.id;
  try {
    await api.post("/tasks/" + encodeURIComponent(row.id) + "/cancel");
    ElMessage.success("已发送终止指令");
    await load();
    if (visible.value && selected.value === row.id) {
      await refreshDetail();
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "终止失败"));
  } finally {
    cancellingId.value = "";
  }
}

function onVisibilityChange() {
  if (!document.hidden) {
    if (visible.value) void refreshDetail().then(schedulePoll);
    else void load();
  } else {
    clearPoll();
  }
}

watch(visible, () => schedulePoll());

onMounted(async () => {
  document.addEventListener("visibilitychange", onVisibilityChange);
  void load();
  try {
    const { data } = await api.get<{ items: Server[] }>("/servers");
    serverList.value = data.items || [];
  } catch {
    /* task IDs remain visible */
  }
});
onBeforeUnmount(() => {
  clearPoll();
  document.removeEventListener("visibilitychange", onVisibilityChange);
});
</script>

<style scoped>
.lifecycle-card { margin-bottom: 16px; }
.lifecycle-row { padding: 12px 0; border-bottom: 1px solid var(--border); }
.lifecycle-row:last-child { border-bottom: 0; padding-bottom: 2px; }
.lifecycle-line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.lifecycle-msg { margin: 6px 0 0; overflow-wrap: anywhere; line-height: 1.6; }
.task-toolbar { display: flex; align-items: center; gap: 10px; margin-bottom: 12px; flex-wrap: wrap; }
.filter-select { width: 145px; }
.filter-server { width: 190px; }
.toolbar-meta { font-size: 12px; margin-left: auto; }
.pager-wrap { display: flex; justify-content: flex-end; margin-top: 12px; }
.detail-head { margin: 0 0 6px; }
.detail-id { margin: 0 0 8px; font-size: 12px; overflow-wrap: anywhere; }
.detail-msg { margin: 0 0 10px; }
.detail-notice { margin-bottom: 10px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-variant-numeric: tabular-nums; }
:deep(.el-table .progress-cell .cell) { padding-right: 18px; }
.task-log { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 50vh; overflow: auto; background: var(--term-bg); color: var(--term-fg); border: 1px solid var(--border); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; padding: 12px; border-radius: 6px; font-size: 12px; line-height: 1.6; }
</style>
