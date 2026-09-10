<template>
  <div class="page-head"><h1>备份</h1><el-button type="primary" @click="create">＋ 新建备份</el-button></div>
  <div class="card">
    <el-table :data="rows">
      <el-table-column prop="filename" label="文件" /><el-table-column prop="version" label="版本" width="100" />
      <el-table-column prop="size" label="大小" width="120" />
      <el-table-column label="时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
    </el-table>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { api, fmtTime } from "../api";
const rows = ref<any[]>([]);
async function load() { const { data } = await api.get("/backups"); rows.value = data.items ?? []; }
async function create() { await api.post("/backups"); ElMessage.success("备份已记录"); load(); }
onMounted(load);
</script>