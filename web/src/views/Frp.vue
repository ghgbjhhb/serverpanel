<template>
  <div class="page-head"><h1>内网穿透</h1><el-button type="primary" @click="openAdd">＋ 新建映射</el-button></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="name" label="名称" /><el-table-column prop="type" label="类型" width="90" />
      <el-table-column label="本地" width="170"><template #default="{ row }">{{ row.local_host }}:{{ row.local_port }}</template></el-table-column>
      <el-table-column prop="remote_port" label="远端端口" width="100" />
      <el-table-column prop="public_url" label="公网地址" />
      <el-table-column prop="status" label="状态" width="90" />
      <el-table-column label="操作" width="150"><template #default="{ row }"><el-button size="small" @click="check(row)">拨测</el-button><el-button size="small" type="danger" @click="remove(row)">删除</el-button></template></el-table-column>
      
    </el-table>
    <p class="muted">复用 frp 本体：面板管配置与一键命令，穿透协议本身不重复造轮子。</p>
  </div>
  <el-dialog v-model="show" title="新建映射" width="440px">
    <el-form :model="ed" label-width="80px">
      <el-form-item label="名称"><el-input v-model="ed.name" /></el-form-item>
      <el-form-item label="类型"><el-select v-model="ed.type"><el-option value="http" /><el-option value="https" /><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="本地地址"><el-input v-model="ed.local_host" placeholder="127.0.0.1" /></el-form-item>
      <el-form-item label="本地端口"><el-input v-model.number="ed.local_port" /></el-form-item>
      <el-form-item label="远端端口"><el-input v-model.number="ed.remote_port" /></el-form-item>
      <el-form-item label="公网 URL"><el-input v-model="ed.public_url" placeholder="https://xxx.example.com" /></el-form-item>
    </el-form>
    <template #footer><el-button type="primary" @click="save">创建</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api } from "../api";
const rows = ref<any[]>([]);
const show = ref(false);
const ed = ref<any>({ type: "http", local_host: "127.0.0.1" });
async function load() { const { data } = await api.get("/frp/proxies"); rows.value = data.items ?? []; }
function openAdd() { ed.value = { type: "http", local_host: "127.0.0.1" }; show.value = true; }
async function save() { await api.post("/frp/proxies", ed.value); ElMessage.success("已创建"); show.value = false; load(); }
async function check(r: any) {
  const { data } = await api.post(`/frp/proxies/${r.id}/check`);
  ElMessage.success("状态: " + data.status); load();
}
async function remove(r: any) {
  await ElMessageBox.confirm(`删除映射 ${r.name}？`, "确认", { type: "warning" });
  await api.delete(`/frp/proxies/${r.id}`); load();
}
onMounted(load);
</script>