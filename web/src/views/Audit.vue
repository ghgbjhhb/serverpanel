<template>
  <PageHead title="操作审计" desc="谁在面板上做了什么：登录、配置下发、备份恢复都在这里">
    <template #icon><ClipboardList class="hicon" /></template>
    <template #actions>
      <el-input v-model="action" placeholder="动作包含" clearable style="width:180px" @keyup.enter="load" />
      <el-button @click="load">刷新</el-button>
    </template>
  </PageHead>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="id" label="ID" width="70" /><el-table-column prop="action" label="动作" width="280" />
      <el-table-column prop="target" label="目标" /><el-table-column prop="ip" label="来源 IP" width="130" />
      <el-table-column prop="status" label="结果" width="80" />
      <el-table-column prop="detail" label="明细" />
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
const rows = ref<AuditItem[]>([]);
const action = ref("");
const loading = ref(false);
const page = ref(1);
const size = ref(100);
const total = ref(0);
async function load() {
  loading.value = true;
  try {
    const { data } = await api.get("/audit-logs", {
      params: { action: action.value || undefined, page: page.value, size: size.value }
    });
    rows.value = data.items ?? [];
    total.value = data.total ?? (rows.value.length === size.value ? page.value * size.value + 1 : (page.value - 1) * size.value + rows.value.length);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
function goto(p: number) { page.value = p; load(); }
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
