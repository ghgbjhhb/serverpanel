<template>
  <PageHead title="日志" :desc="isWindows(s) ? 'Windows 事件日志 XML 快照' : '实时日志流与关键词检索'">
    <template #icon><ScrollText class="hicon" /></template>
  </PageHead>
  <StatusBanner v-if="s && s.status !== 'online'" level="error" title="机器离线"
    :detail="`最后心跳 ${ago(s.last_heartbeat)}，上线后才能拉取日志`" />
  <LogViewer v-else-if="s" :server="s" />
</template>
<script setup lang="ts">
import { useRoute } from "vue-router";
import { ScrollText } from "lucide-vue-next";
import { ago } from "../api";
import { useServer } from "../composables/useServers";
import LogViewer from "../components/LogViewer.vue";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { isWindows } from "../utils/nodePlatform";
const route = useRoute();
const { server: s } = useServer(() => route.params.id as string);
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
