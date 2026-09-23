<template>
  <PageHead title="操作审计" desc="谁在面板上做了什么：登录、配置下发、备份恢复都在这里">
    <template #icon><ClipboardList class="hicon" /></template>
    <template #actions>
      <el-select v-model="action" placeholder="全部动作" clearable filterable style="width:220px" @change="reload">
        <el-option-group v-for="g in groups" :key="g.label" :label="g.label">
          <el-option v-for="a in g.actions" :key="a" :label="actionLabel(a)" :value="a" />
        </el-option-group>
      </el-select>
      <el-input v-model="sid" placeholder="服务器 ID（可选）" clearable style="width:200px" @keyup.enter="reload" />
      <el-button @click="reload">刷新</el-button>
    </template>
  </PageHead>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column type="expand">
        <template #default="{ row }">
          <pre class="raw">{{ JSON.stringify(row, null, 2) }}</pre>
          <p class="muted">原始记录（调试用）：动作原文为 {{ row.action || "（空）" }}</p>
        </template>
      </el-table-column>
      <el-table-column prop="id" label="ID" width="70" />
      <el-table-column label="操作" min-width="170">
        <template #default="{ row }">
          <span :title="row.action">{{ actionLabel(row.action) }}</span>
          <el-tag v-if="!known(row.action)" size="small" type="info" class="taggap" title="未收录中文映射，原样展示">原始</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="目标" min-width="200" show-overflow-tooltip>
        <template #default="{ row }"><span class="mono">{{ row.target || "—" }}</span></template>
      </el-table-column>
      <el-table-column prop="ip" label="来源 IP" width="130" />
      <el-table-column label="结果" width="80">
        <template #default="{ row }">
          <el-tag size="small" :type="row.status === 'ok' ? 'success' : row.status === 'fail' ? 'danger' : 'info'">{{ statusLabel(row.status) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="明细" min-width="220" show-overflow-tooltip>
        <template #default="{ row }"><span :title="row.detail || ''">{{ detailLabel(row.action, row.detail) }}</span></template>
      </el-table-column>
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无审计记录" />
    <el-pagination v-if="total > size" :current-page="page" :page-size="size" :total="total"
      layout="prev, pager, next" style="margin-top:12px;justify-content:flex-end" @current-change="goto" />
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { ClipboardList } from "lucide-vue-next";
import { api, errMsg, fmtTime, type AuditItem } from "../api";
import PageHead from "../components/PageHead.vue";
import { AUDIT_GROUPS, auditActionLabel, auditDetailLabel, auditStatusLabel, isKnownAuditAction } from "../utils/audit";
const groups = AUDIT_GROUPS;
const rows = ref<AuditItem[]>([]);
const action = ref("");
const sid = ref("");
const loading = ref(false);
const page = ref(1);
const size = ref(100);
const total = ref(0);
// 中文映射：收录的翻中文，未收录的原样返回方便调试。
function actionLabel(a: string) { return auditActionLabel(a || ""); }
function detailLabel(a: string, d: string) { return auditDetailLabel(a || "", d || ""); }
function statusLabel(s: string) { return auditStatusLabel(s || ""); }
function known(a: string) { return !a || isKnownAuditAction(a); }
async function load() {
  loading.value = true;
  try {
    const { data } = await api.get("/audit-logs", {
      params: { action: action.value || undefined, server_id: sid.value || undefined, page: page.value, size: size.value }
    });
    rows.value = data.items ?? [];
    total.value = data.total ?? (rows.value.length === size.value ? page.value * size.value + 1 : (page.value - 1) * size.value + rows.value.length);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
function reload() { page.value = 1; load(); }
function goto(p: number) { page.value = p; load(); }
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.raw { background: var(--hover); border-radius: 8px; padding: 12px; font-size: 12px; overflow-x: auto; margin: 0 0 8px; }
.mono { font-family: monospace; font-size: 12px; }
.taggap { margin-left: 6px; }
</style>
