<template>
  <div class="page-head"><h1>备份</h1><el-button type="primary" @click="create">＋ 新建快照</el-button></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="filename" label="文件" /><el-table-column prop="version" label="版本" width="90" />
      <el-table-column label="大小" width="110"><template #default="{ row }">{{ fmtBytes(row.size) }}</template></el-table-column>
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="操作" width="230"><template #default="{ row }">
        <el-button size="small" @click="dl(row)">下载</el-button>
        <el-button size="small" type="warning" @click="restore(row)">恢复</el-button>
        <el-button size="small" type="danger" @click="remove(row)">删除</el-button>
      </template></el-table-column>
    </el-table>
    <p class="muted">快照 = 面板数据库在线 VACUUM 拷贝。恢复会替换数据库并重启 Master（systemd 拉起），请二次确认。</p>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, fmtBytes, fmtTime } from "../api";
const rows = ref<any[]>([]);
async function load() { const { data } = await api.get("/backups"); rows.value = data.items ?? []; }
async function create() { await api.post("/backups"); ElMessage.success("快照已生成"); load(); }
function dl(row: any) {
  const a = document.createElement("a");
  a.href = "/api/v1/backups/" + row.id + "/download?token=" + localStorage.getItem("token");
  a.download = row.filename;
  a.click();
}
async function remove(row: any) {
  await ElMessageBox.confirm(`删除快照 ${row.filename}？`, "确认", { type: "warning" });
  await api.delete(`/backups/${row.id}`); load();
}
async function restore(row: any) {
  await ElMessageBox.confirm(`用 ${row.filename} 恢复？Master 将重启约 5 秒。`, "高风险操作", { type: "error" });
  await api.post(`/backups/${row.id}/restore`);
  ElMessage.success("恢复中，Master 重启后刷新页面");
}
onMounted(load);
</script>