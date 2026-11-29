<template>
  <PageHead title="操作审计" desc="记录登录认证、配置下发与系统变更操作">
    <template #icon><ClipboardList class="hicon" /></template>
    <template #actions>
      <el-input v-model="kw" placeholder="搜索：动作 / 目标 / 操作人 / IP" clearable style="width:230px" :prefix-icon="Search" />
      <el-select v-model="status" placeholder="全部状态" clearable style="width:120px">
        <el-option label="成功" value="ok" />
        <el-option label="失败" value="fail" />
      </el-select>
      <el-select v-model="action" placeholder="全部动作" clearable filterable style="width:200px" @change="reload">
        <el-option-group v-for="g in groups" :key="g.label" :label="g.label">
          <el-option v-for="a in g.actions" :key="a" :label="actionLabel(a)" :value="a" />
        </el-option-group>
      </el-select>
      <el-input v-model="sid" placeholder="服务器 ID（可选）" clearable style="width:160px" @keyup.enter="reload" />
      <el-button @click="reload">刷新</el-button>
      <el-button type="primary" :disabled="!filtered.length" @click="exportCsv">导出 CSV</el-button>
    </template>
  </PageHead>
  <el-alert v-if="loadError" type="error" show-icon :closable="false" style="margin-bottom:14px">
    <template #title>
      审计记录加载失败：{{ loadError }}
      <el-button link type="primary" style="margin-left:10px" @click="reload">重试</el-button>
    </template>
  </el-alert>
  <div class="card">
    <el-table :data="filtered" v-loading="loading">
      <el-table-column type="expand">
        <template #default="{ row }">
          <pre class="raw">{{ JSON.stringify(row, null, 2) }}</pre>
        </template>
      </el-table-column>
      <el-table-column prop="id" label="ID" width="70" />
      <el-table-column label="操作" min-width="160">
        <template #default="{ row }">
          <span :title="row.action">{{ actionLabel(row.action) }}</span>
          <el-tag v-if="!known(row.action)" size="small" type="info" class="taggap" title="未收录中文映射，原样展示">原始</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="目标" min-width="180" show-overflow-tooltip>
        <template #default="{ row }"><span class="mono">{{ row.target || "—" }}</span></template>
      </el-table-column>
      <el-table-column label="操作人" width="110">
        <template #default="{ row }"><span :title="row.username || (row.user_id ? '#' + row.user_id : '系统')">{{ userLabel(row) }}</span></template>
      </el-table-column>
      <el-table-column prop="ip" label="来源 IP" width="125" />
      <el-table-column label="结果" width="75">
        <template #default="{ row }">
          <el-tag size="small" :type="row.status === 'ok' ? 'success' : row.status === 'fail' ? 'danger' : 'info'">{{ statusLabel(row.status) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="明细" min-width="200" show-overflow-tooltip>
        <template #default="{ row }"><span :title="row.detail || ''">{{ detailLabel(row.action, row.detail) }}</span></template>
      </el-table-column>
      <el-table-column label="时间" width="175"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
    </el-table>
    <el-empty v-if="!loading && !loadError && !filtered.length" :description="rows.length ? '当前筛选条件下没有匹配记录' : '暂无审计记录'" />
    <el-pagination v-if="total > size" :current-page="page" :page-size="size" :total="total"
      layout="prev, pager, next" style="margin-top:12px;justify-content:flex-end" @current-change="goto" />
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { Search, ClipboardList } from "lucide-vue-next";
import { api, errMsg, fmtTime, type AuditItem } from "../api";
import PageHead from "../components/PageHead.vue";
import { AUDIT_GROUPS, auditActionLabel, auditDetailLabel, auditStatusLabel, isKnownAuditAction } from "../utils/audit";
// 后端新字段（username/user_id）暂未进公共类型，这里本地扩展避免 any。
interface AuditRow extends AuditItem { username?: string; user_id?: number }
const groups = AUDIT_GROUPS;
const rows = ref<AuditRow[]>([]);
const action = ref("");
const sid = ref("");
const kw = ref("");
const status = ref("");
const loadError = ref("");
const loading = ref(false);
const page = ref(1);
const size = ref(100);
const total = ref(0);
// 中文映射：收录的翻中文，未收录的原样返回方便调试。
function actionLabel(a: string) { return auditActionLabel(a || ""); }
function detailLabel(a: string, d: string) { return auditDetailLabel(a || "", d || ""); }
function statusLabel(s: string) { return auditStatusLabel(s || ""); }
function known(a: string) { return !a || isKnownAuditAction(a); }
function userLabel(r: AuditRow) { return r.username || (r.user_id ? "#" + r.user_id : "系统"); }
// 前端即时筛选：关键词匹配 动作/目标/操作人/IP，状态按 成功/失败 过滤，不打后端。
const filtered = computed<AuditRow[]>(() => {
  const k = kw.value.trim().toLowerCase();
  return rows.value.filter((r) => {
    if (status.value && r.status !== status.value) return false;
    if (!k) return true;
    return [r.action, actionLabel(r.action), r.target, userLabel(r), r.ip].some((v) => (v || "").toLowerCase().includes(k));
  });
});
async function load() {
  loading.value = true;
  loadError.value = "";
  try {
    const { data } = await api.get("/audit-logs", {
      params: { action: action.value || undefined, server_id: sid.value || undefined, page: page.value, size: size.value }
    });
    rows.value = (data.items ?? []) as AuditRow[];
    total.value = data.total ?? (rows.value.length === size.value ? page.value * size.value + 1 : (page.value - 1) * size.value + rows.value.length);
  } catch (e: unknown) {
    loadError.value = errMsg(e, "网络或服务异常");
    rows.value = [];
    total.value = 0;
  } finally {
    loading.value = false;
  }
}
function reload() { page.value = 1; load(); }
function goto(p: number) { page.value = p; load(); }
// 导出当前筛选结果为 CSV：带 UTF-8 BOM，Excel 打开中文不乱码。
function csvCell(v: unknown): string {
  const s = v == null ? "" : String(v);
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}
function exportCsv() {
  const head = ["ID", "时间", "动作", "目标", "操作人", "来源 IP", "结果", "明细"];
  const lines = [head.join(",")];
  for (const r of filtered.value) {
    lines.push([r.id, fmtTime(r.created_at), actionLabel(r.action), r.target || "", userLabel(r), r.ip || "", statusLabel(r.status), detailLabel(r.action, r.detail || "")].map(csvCell).join(","));
  }
  const blob = new Blob(["﻿" + lines.join("\r\n")], { type: "text/csv;charset=utf-8" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `audit-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-")}.csv`;
  a.click();
  URL.revokeObjectURL(a.href);
  ElMessage.success(`已导出 ${filtered.value.length} 条审计记录`);
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.raw { background: var(--hover); border-radius: 8px; padding: 12px; font-size: 12px; overflow-x: auto; margin: 0 0 8px; }
.mono { font-family: monospace; font-size: 12px; }
.taggap { margin-left: 6px; }
</style>
