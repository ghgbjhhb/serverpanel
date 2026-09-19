<template>
  <PageHead title="日志" desc="实时跟随 / 级别过滤 / 关键词检索，经 Agent 流式采集">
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
const route = useRoute();
const { server: s } = useServer(() => route.params.id as string);
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
