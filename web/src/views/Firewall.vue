<template>
  <div class="page-head"><h1>防火墙 <span class="muted mono">{{ $route.params.id }}</span></h1>
    <el-popconfirm title="重载将全量下发规则，继续？" @confirm="load"><template #reference><el-button>重载</el-button></template></el-popconfirm></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="protocol" label="协议" width="100" />
      <el-table-column label="端口" width="130"><template #default="{ row }">{{ row.port_start === row.port_end ? row.port_start : row.port_start + "-" + row.port_end }}</template></el-table-column>
      <el-table-column prop="source" label="来源" /><el-table-column prop="action" label="动作" width="90" />
      <el-table-column prop="comment" label="备注" />
      <el-table-column label="启用" width="80"><template #default="{ row }">{{ row.enabled ? "是" : "否" }}</template></el-table-column>
      <el-table-column label="操作" width="90"><template #default="{ row }"><el-button size="small" type="danger" @click="remove(row)">删除</el-button></template></el-table-column>
    </el-table>
    <el-divider />
    <el-form :inline="true" :model="f">
      <el-form-item><el-select v-model="f.protocol" style="width:110px"><el-option value="tcp" /><el-option value="udp" /><el-option value="tcp/udp" /></el-select></el-form-item>
      <el-form-item><el-input v-model.number="f.port_start" placeholder="端口" style="width:100px" /></el-form-item>
      <el-form-item><el-input v-model.number="f.port_end" placeholder="结束" style="width:100px" /></el-form-item>
      <el-form-item><el-input v-model="f.source" placeholder="来源 0.0.0.0/0" style="width:150px" /></el-form-item>
      <el-form-item><el-select v-model="f.action" style="width:100px"><el-option value="allow" /><el-option value="deny" /></el-select></el-form-item>
      <el-form-item><el-input v-model="f.comment" placeholder="备注" style="width:140px" /></el-form-item>
      <el-form-item><el-button type="primary" @click="add">添加</el-button></el-form-item>
    </el-form>
    <p class="muted">规则以数据库为准，变更自动下发 Agent（ufw / firewalld / nft 自适应）。危险操作请二次确认。</p>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api } from "../api";
const route = useRoute();
const rows = ref<any[]>([]);
const f = ref({ protocol: "tcp", port_start: 80, port_end: 80, source: "0.0.0.0/0", action: "allow", comment: "", enabled: true });
async function load() { const { data } = await api.get(`/servers/${route.params.id}/firewall/rules`); rows.value = data.items ?? []; }
async function add() {
  try { await api.post(`/servers/${route.params.id}/firewall/rules`, f.value); ElMessage.success("已下发"); load(); }
  catch (e: any) { ElMessage.error(e.response?.data?.error || "失败"); }
}
async function remove(row: any) {
  await ElMessageBox.confirm(`删除 ${row.protocol} ${row.port_start} (${row.action})？`, "确认", { type: "warning" });
  await api.delete(`/servers/${route.params.id}/firewall/rules/${row.id}`);
  ElMessage.success("已删除并下发"); load();
}
onMounted(load);
</script>