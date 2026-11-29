<template>
  <PageHead title="日志中心" desc="实时日志跟随、过滤筛选与关键字检索">
    <template #icon><ScrollText class="hicon" /></template>
    <template #actions>
      <el-select v-model="sid" placeholder="选择机器" style="width:230px" filterable :loading="!ready">
        <el-option v-for="s in servers" :key="s.id" :label="`${s.name}（${s.status === 'online' ? '在线' : '离线'}）`" :value="s.id" />
      </el-select>
    </template>
  </PageHead>
  <div v-if="!ready" class="card" v-loading="true" style="min-height: 120px" />
  <StatusBanner v-else-if="failed" level="error" title="服务器列表加载失败"
    detail="无法获取服务器列表，可能是面板后端不可达或登录态失效，无法选择机器拉取日志">
    <template #actions><el-button size="small" :loading="reloading" @click="retry">重新加载</el-button></template>
  </StatusBanner>
  <StatusBanner v-else-if="current && current.status !== 'online'" level="error" title="机器离线"
    :detail="`最后心跳 ${ago(current.last_heartbeat)}，上线后才能拉取日志`" />
  <LogViewer v-else-if="current" :server="current" />
  <el-empty v-else description="还没有可用的服务器" />
</template>
<script setup lang="ts">
// 全局日志中心：与单机「日志」tab 共用 LogViewer，只是先选机器。
import { computed, ref, watch } from "vue";
import { ScrollText } from "lucide-vue-next";
import { ago } from "../api";
import LogViewer from "../components/LogViewer.vue";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
const { servers, failed, ready, refresh } = useServers();
const sid = ref("");
const current = computed(() => servers.value.find((s) => s.id === sid.value));
// 手动重试的按钮 loading：请求完成即复位（refresh 可 await）。
const reloading = ref(false);
async function retry() {
  reloading.value = true;
  try { await refresh(true); } finally { reloading.value = false; }
}
// servers 是异步填充的，onMounted 时几乎确定为空——监听到后自动选第一台。
watch(servers, () => {
  if (!sid.value && servers.value.length) {
    sid.value = (servers.value.find((s) => s.status === "online") ?? servers.value[0]).id;
  }
});
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
