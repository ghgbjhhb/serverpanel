<template>
  <PageHead title="数据备份">
    <template #icon><DatabaseBackup class="hicon" /></template>
    <template #actions>
      <el-button :loading="uploading" :disabled="restarting || !!restoring" @click="pickFile">从文件恢复</el-button>
      <el-button type="primary" :loading="creating" :disabled="restarting" @click="create">＋ 新建快照</el-button>
      <input ref="fileInput" type="file" accept=".db,.sqlite,.sqlite3" class="hidden-file" @change="onFileChange" />
    </template>
  </PageHead>

  <el-alert v-if="restarting" :type="restartDone ? 'success' : 'warning'" :closable="false" show-icon
    style="margin-bottom:14px" :title="restartMsg" />

  <div class="backup-meta-strip">
    <span class="meta-item">
      <span class="meta-label">自动快照</span>
      <template v-if="maint?.config?.auto_backup_enabled">
        <span class="st ok">已开启</span>
        <span class="mono">{{ maint.config.backup_time || "—" }}</span>
        <span>保留 {{ maint.config.backup_keep ?? "—" }} 份</span>
      </template>
      <span v-else class="st">未开启</span>
    </span>
    <span class="meta-sep" aria-hidden="true">·</span>
    <span class="meta-item">
      <span class="meta-label">离站同步</span>
      <template v-if="maint?.config?.offsite_enabled">
        <span class="st" :class="maint.offsite_last_at ? (maint.offsite_last_ok ? 'ok' : 'bad') : ''">已启用</span>
        <span v-if="maint.offsite_last_at" class="muted">
          最近{{ maint.offsite_last_ok ? "成功" : "失败" }} <span class="mono">{{ fmtTime(maint.offsite_last_at) }}</span>
        </span>
        <span v-else class="muted">尚未推送</span>
      </template>
      <span v-else-if="maint && !maint.offsite_configured" class="muted">未配置</span>
      <span v-else class="muted">未启用</span>
    </span>
    <a class="go" @click.prevent="$router.push('/maintenance')">维护设置</a>
  </div>

  <el-alert v-if="missingCount" type="warning" show-icon :closable="false" style="margin-bottom:14px">
    <template #title>
      <span class="missing-title">
        发现 {{ missingCount }} 份失效备份记录（快照文件缺失，无法下载或恢复）
        <el-button size="small" type="danger" plain :loading="cleaning" :disabled="restarting" @click="cleanMissing">清理全部失效记录</el-button>
      </span>
    </template>
  </el-alert>

  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="filename" label="快照文件" min-width="220" show-overflow-tooltip>
        <template #default="{ row }"><span class="mono">{{ row.filename }}</span></template>
      </el-table-column>
      <el-table-column label="来源" width="130">
        <template #default="{ row }">
          <el-tag :type="row.version === 'maintenance-auto-v1' ? 'success' : 'info'" size="small">
            {{ row.version === 'maintenance-auto-v1' ? '自动快照' : '手动快照' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="状态" width="110">
        <template #default="{ row }">
          <span class="st" :class="row.available === false ? 'bad' : 'ok'">{{ row.available === false ? '文件缺失' : '正常' }}</span>
        </template>
      </el-table-column>
      <el-table-column label="大小" width="110">
        <template #default="{ row }"><span class="mono">{{ fmtBytes(row.size) }}</span></template>
      </el-table-column>
      <el-table-column label="时间" width="180">
        <template #default="{ row }"><span class="mono muted">{{ fmtTime(row.created_at) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="170" align="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :disabled="row.available === false || restarting" @click="dl(row)">下载</el-button>
          <el-button link type="warning" size="small" :disabled="row.available === false || restarting" :loading="restoring === row.id" @click="restore(row)">恢复</el-button>
          <el-button link type="danger" size="small" :disabled="!!restoring || restarting" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无备份快照" />
  </div>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { DatabaseBackup } from "lucide-vue-next";
import { api, downloadBackup, errMsg, fmtBytes, fmtTime, type BackupItem } from "../api";
import PageHead from "../components/PageHead.vue";

interface MaintenanceInfo {
  config?: { auto_backup_enabled?: boolean; backup_time?: string; backup_keep?: number; offsite_enabled?: boolean };
  offsite_configured?: boolean;
  offsite_last_at?: string | null;
  offsite_last_ok?: boolean;
}

const rows = ref<BackupItem[]>([]);
const missingCount = computed(() => rows.value.filter(row => row.available === false).length);
const loading = ref(false);
const creating = ref(false);
const cleaning = ref(false);
const restoring = ref(0);
const maint = ref<MaintenanceInfo | null>(null);
const fileInput = ref<HTMLInputElement | null>(null);
const uploading = ref(false);

// 恢复后主控回归轮询状态。
const restarting = ref(false);
const restartDone = ref(false);
const restartMsg = ref("");
let restartTimer: ReturnType<typeof setTimeout> | null = null;

function clearRestartTimer() {
  if (restartTimer !== null) { clearTimeout(restartTimer); restartTimer = null; }
}
onBeforeUnmount(clearRestartTimer);

async function load() {
  loading.value = true;
  try {
    const { data } = await api.get("/backups");
    rows.value = data.items ?? [];
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
// /maintenance 静默降级：拿不到就少展示一行状态，不阻断备份列表。
async function loadMeta() {
  try {
    const { data } = await api.get("/maintenance");
    maint.value = data ?? null;
  } catch { maint.value = null; }
}
async function create() {
  creating.value = true;
  try {
    await api.post("/backups");
    ElMessage.success("快照已生成");
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "创建失败"));
  } finally {
    creating.value = false;
  }
}
// 鉴权下载走 Authorization 头 + blob，不再把 token 拼进 URL。
async function dl(row: BackupItem) {
  if (row.available === false) return;
  try {
    await downloadBackup(row.id, row.filename);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "下载失败"));
  }
}
async function remove(row: BackupItem) {
  try {
    await ElMessageBox.confirm(`删除快照 ${row.filename}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  try {
    await api.delete(`/backups/${row.id}`);
    ElMessage.success("已删除"); load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  }
}
// 顺序清理全部 available === false 的记录，避免并发 DELETE 打爆 SQLite 写锁。
async function cleanMissing() {
  const targets = rows.value.filter(row => row.available === false);
  if (!targets.length) return;
  try {
    await ElMessageBox.confirm(`将删除 ${targets.length} 条失效记录（仅清理数据库记录，不影响现存快照文件）。`, "清理失效记录", { type: "warning", confirmButtonText: "清理", cancelButtonText: "取消" });
  } catch { return; }
  cleaning.value = true;
  let ok = 0, fail = 0;
  for (const row of targets) {
    try { await api.delete(`/backups/${row.id}`); ok++; } catch { fail++; }
  }
  cleaning.value = false;
  if (fail) ElMessage.warning(`已清理 ${ok} 条，${fail} 条删除失败`);
  else ElMessage.success(`已清理 ${ok} 条失效记录`);
  load();
}
async function restore(row: BackupItem) {
  if (row.available === false) return;
  try {
    await ElMessageBox.confirm(
      `用 ${row.filename} 恢复？将先生成当前数据库的安全快照，随后重启主控（需进程管理器自动拉起）。重启后账号与设置会回到备份时状态。`,
      "高风险操作", { type: "error", confirmButtonText: "确认恢复", cancelButtonText: "取消" });
  } catch { return; }
  restoring.value = row.id;
  try {
    const { data } = await api.post(`/backups/${row.id}/restore`, { confirm: true });
    ElMessage.success(`已暂存恢复，等待主控重启。安全快照：${data.safety_backup || "已生成"}`);
    waitMasterBack();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "恢复失败"));
  } finally {
    restoring.value = 0;
  }
}

function pickFile() { fileInput.value?.click(); }
function onFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement;
  const file = input.files?.[0];
  // 允许重复选择同一文件：用完即重置。
  input.value = "";
  if (!file) return;
  if (!/\.(db|sqlite|sqlite3)$/i.test(file.name)) {
    ElMessage.error("仅支持 .db / .sqlite / .sqlite3 备份文件");
    return;
  }
  uploadRestore(file);
}
async function uploadRestore(file: File) {
  try {
    await ElMessageBox.confirm(
      `将使用文件「${file.name}」（${fmtBytes(file.size)}）恢复数据库。恢复前会先生成当前数据库的安全快照，随后主控立即重启（需进程管理器自动拉起）。重启后账号与设置回到该文件备份时状态。`,
      "高风险操作", { type: "error", confirmButtonText: "上传并恢复", cancelButtonText: "取消" });
  } catch { return; }
  uploading.value = true;
  try {
    // 直接传 FormData：浏览器原生 multipart boundary，不要手动设 Content-Type。
    const fd = new FormData();
    fd.append("file", file);
    fd.append("confirm", "true");
    // 大文件上传不做短超时（timeout: 0 = 不限）。
    const { data } = await api.post("/backups/upload-restore", fd, { timeout: 0 });
    ElMessage.success(`已上传并暂存恢复，等待主控重启。安全快照：${data.safety_backup || "已生成"}`);
    waitMasterBack();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "上传恢复失败"));
  } finally {
    uploading.value = false;
  }
}

// 恢复成功后 Master 1s 内退出：等 2.5s 再每 2s 探测免鉴权 /api/v1/version，
// 连续 2 次 200 视为回归即自动刷新；45s 超时提示手动刷新。卸载时清定时器。
function waitMasterBack() {
  clearRestartTimer();
  restarting.value = true;
  restartDone.value = false;
  restartMsg.value = "主控重启恢复中，正在探测服务回归…";
  const deadline = Date.now() + 45000;
  let streak = 0;
  const probe = () => {
    if (!restarting.value) return;
    fetch("/api/v1/version", { cache: "no-store" })
      .then(r => (r.ok ? r.json().then(() => true) : Promise.reject(new Error("bad status"))))
      .then(() => {
        streak++;
        if (streak >= 2) {
          restartDone.value = true;
          restartMsg.value = "主控已恢复上线，正在刷新页面";
          restartTimer = setTimeout(() => location.reload(), 800);
          return;
        }
        restartTimer = setTimeout(probe, 2000);
      })
      .catch(() => {
        streak = 0;
        if (Date.now() >= deadline) {
          restartMsg.value = "等待主控回归超时（45 秒），请手动刷新页面确认服务状态";
          return;
        }
        restartTimer = setTimeout(probe, 2000);
      });
  };
  restartTimer = setTimeout(probe, 2500);
}

onMounted(() => {
  load();
  loadMeta();
});
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-variant-numeric: tabular-nums; }
.hidden-file { display: none; }
.missing-title { display: inline-flex; align-items: center; gap: 10px; flex-wrap: wrap; }

/* 紧凑单行自动快照/离站状态条：不做大 KPI 卡。 */
.backup-meta-strip {
  display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px;
  margin-bottom: 14px; padding: 8px 12px;
  background: var(--surface); border: 1px solid var(--card-border); border-radius: 8px;
  color: var(--ink-2); font-size: 12px; line-height: 1.8;
}
.meta-item { display: inline-flex; align-items: center; gap: 6px; min-width: 0; flex-wrap: wrap; }
.meta-label { color: var(--ink-3); }
.meta-sep { color: var(--ink-3); }
.backup-meta-strip .go { font-size: 12px; margin-left: auto; white-space: nowrap; }
@media (max-width: 640px) { .backup-meta-strip .go { margin-left: 0; } }
</style>
