<template>
  <p v-if="text" class="hint" :class="fail ? 'bad' : 'ok'">最近下发：{{ text }}</p>
</template>
<script setup lang="ts">
// 下发提示：被动刷新，由父页写操作后显式 load()；不再自带 15s 轮询，
// 避免与 ServerShell/useServer 三重拉取同一接口。
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { api } from "../api";
defineProps<{ kind?: string }>();
const route = useRoute();
const text = ref("");
const fail = computed(() => /fail|error/i.test(text.value));
async function load() {
  if (document.hidden) return;
  try {
    const { data } = await api.get(`/servers/${route.params.id}`);
    text.value = data.last_apply || "";
  } catch { text.value = ""; }
}
defineExpose({ load });
watch(() => route.params.id, load, { immediate: true });
</script>
<style scoped>
.hint { margin: 0 0 12px; font-size: 12px; }
.hint.ok { color: var(--ok); }
.hint.bad { color: var(--bad); }
</style>
