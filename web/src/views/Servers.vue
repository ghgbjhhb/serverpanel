<template>
  <div class="page-head"><h1>服务器</h1><el-button type="primary" @click="add">＋ 添加服务器</el-button></div>
  <div class="card">
    <el-table :data="servers" style="width:100%" @row-click="(r: any) => $router.push(`/servers/${r.id}`)">
      <el-table-column label="状态" width="90">
        <template #default="{ row }"><span class="st" :class="row.status === 'online' ? 'ok' : 'bad'">{{ row.status === 'online' ? '在线' : '离线' }}</span></template>
      </el-table-column>
      <el-table-column prop="name" label="名称" />
      <el-table-column prop="ipv4" label="IP" />
      <el-table-column prop="os" label="系统" />
      <el-table-column label="CPU"><template #default="{ row }">{{ cpuOf(row).toFixed(0) }}%</template></el-table-column>
      <el-table-column label="内存"><template #default="{ row }">{{ memPct(row).toFixed(0) }}%</template></el-table-column>
      <el-table-column label="心跳" width="110"><template #default="{ row }"><span class="muted" :title="fmtTime(row.last_heartbeat)">{{ ago(row.last_heartbeat) }}</span></template></el-table-column>
      <el-table-column label="操作" width="260">
        <template #default="{ row }">
          <el-button size="small" @click.stop="$router.push(`/terminal/${row.id}`)">终端</el-button>
          <el-button size="small" @click.stop="$router.push(`/realm/${row.id}`)">转发</el-button>
          <el-button size="small" @click.stop="$router.push(`/firewall/${row.id}`)">防火墙</el-button>
          <el-button size="small" @click.stop="resetToken(row)">换 Token</el-button>
          <el-button size="small" type="danger" @click.stop="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
  </div>
  <el-dialog v-model="show" title="一键接入命令" width="560px">
    <p class="muted">去目标服务器以 root 执行，有效期至 Agent 上线（Token 可随时重置）：</p>
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <template #footer>
      <el-button @click="copy">复制命令</el-button>
      <el-button type="primary" @click="show = false">完成</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="showTk" title="新 Token（旧 Token 已失效）" width="420px">
    <el-input v-model="newToken" readonly /><template #footer><el-button @click="copyTk">复制</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, ago, fmtTime, memPct, type Server } from "../api";
const servers = ref<Server[]>([]);
const show = ref(false); const cmd = ref("");
const showTk = ref(false); const newToken = ref("");
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }
async function load() { const { data } = await api.get("/servers"); servers.value = data.items ?? []; }
async function add() {
  const { data } = await api.post("/servers", { name: "" });
  cmd.value = data.install_cmd; show.value = true; load();
}
function copy() { navigator.clipboard.writeText(cmd.value); ElMessage.success("已复制"); }
async function resetToken(row: Server) {
  await ElMessageBox.confirm("重置后旧 Token 立即失效，在线 Agent 会掉线，继续？", "高风险操作", { type: "warning" });
  const { data } = await api.post(`/servers/${row.id}/token-reset`);
  newToken.value = data.token; showTk.value = true;
}
async function remove(row: Server) {
  await ElMessageBox.confirm(`删除服务器 ${row.name}？其 Token 与规则一并清除。`, "确认", { type: "warning" });
  await api.delete(`/servers/${row.id}`);
  ElMessage.success("已删除"); load();
}
function copyTk() { navigator.clipboard.writeText(newToken.value); ElMessage.success("已复制"); }
onMounted(load);
</script>