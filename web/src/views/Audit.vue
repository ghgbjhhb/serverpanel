<template>
  <div class="page-head"><h1>日志审计</h1><el-button @click="load">刷新</el-button></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="id" label="ID" width="70" /><el-table-column prop="action" label="动作" width="280" />
      <el-table-column prop="target" label="目标" /><el-table-column prop="ip" label="来源 IP" width="130" />
      <el-table-column prop="status" label="结果" width="80" />
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
    </el-table>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api, fmtTime } from "../api";
const rows = ref<any[]>([]);
async function load() { const { data } = await api.get("/audit-logs"); rows.value = data.items ?? []; }
onMounted(load);
</script>