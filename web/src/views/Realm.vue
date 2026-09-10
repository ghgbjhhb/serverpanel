<template>
  <el-card>
    <template #header>Realm rules</template>
    <el-table :data="rows">
      <el-table-column prop="name" label="Name" />
      <el-table-column prop="listen_addr" label="Listen" />
      <el-table-column prop="remote_addr" label="Remote" />
      <el-table-column prop="protocol" label="Proto" />
    </el-table>
    <el-button type="primary" @click="add" style="margin-top:8px">Add</el-button>
  </el-card>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { api } from "../api";
const route = useRoute();
const rows = ref<any[]>([]);
async function load() {
  const { data } = await api.get(`/servers/${route.params.id}/realm/rules`);
  rows.value = data.items ?? [];
}
async function add() {
  await api.post(`/servers/${route.params.id}/realm/rules`, { name: "r1", listen_addr: "0.0.0.0:10000", remote_addr: "1.1.1.1:20000", protocol: "tcp", enabled: true });
  load();
}
onMounted(load);
</script>
