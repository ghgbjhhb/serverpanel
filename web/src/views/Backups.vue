<template>
  <PageHead title="数据备份" desc="面板数据库快照（不是服务器磁盘备份），恢复会替换 panel.db 并重启 Master">
    <template #icon><DatabaseBackup class="hicon" /></template>
    <template #actions><el-button type="primary" :loading="creating" @click="create">＋ 新建快照</el-button></template>
  </PageHead>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="filename" label="文件" /><el-table-column label="来源" width="150"><template #default="{ row }"><el-tag :type="row.version === 'maintenance-auto-v1' ? 'success' : 'info'">{{ row.version === 'maintenance-auto-v1' ? '维护自动快照' : '手动 / 已有快照' }}</el-tag></template></el-table-column>
      <el-table-column label="大小" width="110"><template #default="{ row }">{{ fmtBytes(row.size) }}</template></el-table-column>
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="操作" width="230"><template #default="{ row }">
        <el-button size="small" @click="dl(row)">下载</el-button>
        <el-button size="small" type="warning" @click="restore(row)">恢复</el-button>
        <el-button size="small" type="danger" @click="remove(row)">删除</el-button>
      </template></el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无快照" />
    <el-collapse class="caliber">
      <el-collapse-item title="备份机制说明" name="how">
        <p>恢复先校验完整性并生成安全快照，重启时原子替换 panel.db。自动备份默认关闭；保留上限只清理本模块的自动快照，不动手动快照。</p>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { DatabaseBackup } from "lucide-vue-next";
import { api, downloadBackup, errMsg, fmtBytes, fmtTime, type BackupItem } from "../api";
import PageHead from "../components/PageHead.vue";
const rows = ref<BackupItem[]>([]);
const loading = ref(false);
const creating = ref(false);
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
  try {
    await downloadBackup(row.id, row.filename);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "下载失败"));
  }
}
async function remove(row: BackupItem) {
  try {
    await ElMessageBox.confirm(`删除快照 ${row.filename}？`, "确认", { type: "warning" });
    await api.delete(`/backups/${row.id}`); load();
  } catch (e: unknown) {
    if (e !== "cancel") ElMessage.error(errMsg(e, "删除失败"));
  }
}
async function restore(row: BackupItem) {
  try {
    await ElMessageBox.confirm(`用 ${row.filename} 恢复？将生成当前数据库的安全快照并重启 Master；需要进程管理器自动重启。重启后账号与设置也会回到备份时状态。`, "高风险操作", { type: "error" });
    const { data } = await api.post(`/backups/${row.id}/restore`, { confirm: true });
    ElMessage.success(`已暂存恢复，重启后刷新页面。安全快照：${data.safety_backup || '已生成'}`);
  } catch (e: unknown) {
    if (e !== "cancel") ElMessage.error(errMsg(e, "恢复失败"));
  }
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.caliber { margin-top: 12px; }
.caliber p { margin: 0 0 8px; font-size: 13px; color: var(--ink-2); line-height: 1.7; }
</style>
