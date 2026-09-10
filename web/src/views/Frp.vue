<template>
  <el-card>
    <template #header>FRP proxies</template>
    <el-table :data="rows">
      <el-table-column prop="name" label="Name" />
      <el-table-column prop="type" label="Type" />
      <el-table-column prop="local_port" label="Local" />
      <el-table-column prop="remote_port" label="Remote" />
      <el-table-column prop="public_url" label="URL" />
    </el-table>
  </el-card>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api } from "../api";
const rows = ref<any[]>([]);
onMounted(async () => {
  const { data } = await api.get("/frp/proxies");
  rows.value = data.items ?? [];
});
</script>
