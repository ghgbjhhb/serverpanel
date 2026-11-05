<template>
  <PageHead title="数据备份" desc="管理面板数据快照备份与一键灾备恢复">
    <template #icon><DatabaseBackup class="hicon" /></template>
    <template #actions><el-button type="primary" :loading="creating" @click="create">＋ 新建快照</el-button></template>
  </PageHead>
  <el-alert v-if="missingCount" type="warning" show-icon :closable="false" style="margin-bottom:14px"
    :title="`发现 ${missingCount} 份不可用的历史备份`"
    description="备份数据库记录存在，但快照文件已丢失或大小不符；无法下载或恢复。请生成新的快照，并检查迁移时是否遗漏备份文件。" />
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="filename" label="快照文件" min-width="180" />
      <el-table-column label="来源" width="150">
        <template #default="{ row }">
          <el-tag :type="row.version === 'maintenance-auto-v1' ? 'success' : 'info'" size="small">
            {{ row.version === 'maintenance-auto-v1' ? '自动快照' : '手动快照' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="文件状态" width="120">
        <template #default="{ row }">
          <el-tag :type="row.available === false ? 'danger' : row.available === true ? 'success' : 'info'" size="small">
            {{ row.available === false ? '文件缺失' : row.available === true ? '文件存在' : '未检查' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="大小" width="110"><template #default="{ row }">{{ fmtBytes(row.size) }}</template></el-table-column>
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="操作" width="180" align="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :disabled="row.available === false" @click="dl(row)">下载</el-button>
          <el-button link type="warning" size="small" :disabled="row.available === false" :loading="restoring === row.id" @click="restore(row)">恢复</el-button>
          <el-button link type="danger" size="small" :disabled="!!restoring" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无备份快照" />
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { DatabaseBackup } from "lucide-vue-next";
import { api, downloadBackup, errMsg, fmtBytes, fmtTime, type BackupItem } from "../api";
import PageHead from "../components/PageHead.vue";
const rows = ref<BackupItem[]>([]);
const missingCount = computed(() => rows.value.filter(row => row.available === false).length);
const loading = ref(false);
const creating = ref(false);
const restoring = ref(0);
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
async function restore(row: BackupItem) {
  if (row.available === false) return;
  try {
    await ElMessageBox.confirm(`用 ${row.filename} 恢复？将生成当前数据库的安全快照并重启 Master；需要进程管理器自动重启。重启后账号与设置也会回到备份时状态。`, "高风险操作", { type: "error", confirmButtonText: "确认恢复", cancelButtonText: "取消" });
  } catch { return; }
  restoring.value = row.id;
  try {
    const { data } = await api.post(`/backups/${row.id}/restore`, { confirm: true });
    ElMessage.success(`已暂存恢复，重启后刷新页面。安全快照：${data.safety_backup || '已生成'}`);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "恢复失败"));
  } finally {
    restoring.value = 0;
  }
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
