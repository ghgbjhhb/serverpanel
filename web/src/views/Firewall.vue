<template>
  <el-card>
    <template #header>Firewall rules<el-popconfirm title="Dangerous op, confirm?" @confirm="reload"><template #reference><el-button size="small" style="margin-left:8px">Reload</el-button></template></el-popconfirm></template>
    <el-table :data="rows">
      <el-table-column prop="protocol" label="Proto" />
      <el-table-column prop="port_start" label="Port" />
      <el-table-column prop="source" label="Source" />
      <el-table-column prop="action" label="Action" />
    </el-table>
    <el-button type="primary" @click="add" style="margin-top:8px">Allow 80/tcp</el-button>
  </el-card>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { api } from "../api";
const route = useRoute();
const rows = ref<any[]>([]);
async function load() {
  const { data } = await api.get(`/servers/${route.params.id}/firewall/rules`);
  rows.value = data.items ?? [];
}
async function add() {
  await api.post(`/servers/${route.params.id}/firewall/rules`, { protocol: "tcp", port_start: 80, port_end: 80, source: "0.0.0.0/0", action: "allow", enabled: true });
  load();
}
function reload() { load(); }
onMounted(load);
</script>
