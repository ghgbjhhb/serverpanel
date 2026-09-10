<template>
  <div class="page-head"><h1>系统日志 <span class="muted mono">{{ $route.params.id }}</span></h1><el-button @click="fetchLogs">刷新</el-button></div>
  <div class="card">
    <el-form :inline="true" :model="f">
      <el-form-item label="服务"><el-input v-model="f.service" placeholder="如 nginx / docker" style="width:170px" /></el-form-item>
      <el-form-item label="文件"><el-input v-model="f.path" placeholder="如 /var/log/syslog" style="width:200px" /></el-form-item>
      <el-form-item label="行数"><el-input-number v-model="f.lines" :min="10" :max="2000" /></el-form-item>
      <el-form-item><el-button type="primary" @click="fetchLogs" :loading="loading">查询</el-button></el-form-item>
      <el-form-item>
        <el-button @click="preset('systemctl list-units --type=service --state=running --no-pager')">运行中服务</el-button>
      </el-form-item>
    </el-form>
    <p class="muted">服务走 journalctl，文件走 tail；二选一（都填优先文件）。命令经 Agent 执行、结果回传。</p>
    <el-input v-model="out" type="textarea" :rows="22" readonly class="mono out" placeholder="日志输出…" />
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage } from "element-plus";
import { api } from "../api";
const route = useRoute();
const f = ref({ service: "", path: "/var/log/syslog", lines: 200 });
const out = ref("");
const loading = ref(false);
const sid = () => route.params.id as string;
async function run(script: string) {
  loading.value = true; out.value = "执行中…";
  try {
    const { data } = await api.post(`/servers/${sid()}/exec`, { script });
    for (let i = 0; i < 6; i++) {
      const r = await api.get(`/servers/${sid()}/exec/${data.trace_id}`);
      if (r.status === 200) { out.value = r.data.output || "(空)"; return; }
      await new Promise((x) => setTimeout(x, 3000));
    }
    out.value = "Agent 超时未回（>20s），稍后重试";
  } catch (e: any) {
    out.value = "";
    ElMessage.error(e.response?.data?.error || "执行失败");
  } finally {
    loading.value = false;
  }
}
async function fetchLogs() {
  const { data } = await api.post(`/servers/${sid()}/logs`, f.value);
  loading.value = true; out.value = "执行中…";
  try {
    for (let i = 0; i < 6; i++) {
      const r = await api.get(`/servers/${sid()}/exec/${data.trace_id}`);
      if (r.status === 200) { out.value = r.data.output || "(空)"; return; }
      await new Promise((x) => setTimeout(x, 3000));
    }
    out.value = "Agent 超时未回（>20s），稍后重试";
  } finally {
    loading.value = false;
  }
}
async function preset(script: string) { await run(script); }
onMounted(fetchLogs);
</script>
<style scoped>.out :deep(textarea) { font-family: monospace; font-size: 12px; background: #0b1220; color: #dbe4f3; }</style>