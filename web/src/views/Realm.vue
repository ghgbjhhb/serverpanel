<template>
  <div class="page-head"><h1>端口转发 <span class="muted mono">{{ $route.params.id }}</span></h1><el-button type="primary" @click="openAdd">＋ 新增转发</el-button></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="name" label="名称" /><el-table-column prop="protocol" label="协议" width="90" />
      <el-table-column prop="listen_addr" label="监听" /><el-table-column prop="remote_addr" label="目标" />
      <el-table-column label="启用" width="80"><template #default="{ row }"><el-switch v-model="row.enabled" @change="toggle(row)" /></template></el-table-column>
      <el-table-column label="操作" width="150"><template #default="{ row }">
        <el-button size="small" @click="openEdit(row)">编辑</el-button>
        <el-button size="small" type="danger" @click="remove(row)">删除</el-button>
      </template></el-table-column>
    </el-table>
    <p class="muted">Master 生成 realm.toml → Agent 校验 → 生效；失败自动回滚上一份有效配置。</p>
  </div>
  <el-dialog v-model="show" :title="ed.id ? '编辑转发' : '新增转发'" width="440px">
    <el-form :model="ed" label-width="70px">
      <el-form-item label="名称"><el-input v-model="ed.name" /></el-form-item>
      <el-form-item label="监听"><el-input v-model="ed.listen_addr" placeholder="0.0.0.0:10000" /></el-form-item>
      <el-form-item label="目标"><el-input v-model="ed.remote_addr" placeholder="1.1.1.1:20000" /></el-form-item>
      <el-form-item label="协议"><el-select v-model="ed.protocol"><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="启用"><el-switch v-model="ed.enabled" /></el-form-item>
    </el-form>
    <template #footer><el-button type="primary" @click="save">保存下发</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api } from "../api";
const route = useRoute();
const rows = ref<any[]>([]);
const show = ref(false);
const ed = ref<any>({});
const sid = () => route.params.id as string;
async function load() { const { data } = await api.get(`/servers/${sid()}/realm/rules`); rows.value = data.items ?? []; }
function openAdd() { ed.value = { name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true }; show.value = true; }
function openEdit(r: any) { ed.value = { ...r }; show.value = true; }
async function save() {
  if (ed.value.id) await api.put(`/servers/${sid()}/realm/rules/${ed.value.id}`, ed.value);
  else await api.post(`/servers/${sid()}/realm/rules`, ed.value);
  ElMessage.success("已下发"); show.value = false; load();
}
async function toggle(r: any) { await api.put(`/servers/${sid()}/realm/rules/${r.id}`, r); ElMessage.success("已下发"); }
async function remove(r: any) {
  await ElMessageBox.confirm(`删除转发 ${r.name}？`, "确认", { type: "warning" });
  await api.delete(`/servers/${sid()}/realm/rules/${r.id}`); ElMessage.success("已删除"); load();
}
onMounted(load);
</script>