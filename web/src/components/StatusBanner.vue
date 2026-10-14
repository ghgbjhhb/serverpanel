<template>
  <div class="banner" :class="level">
    <component :is="icon" class="bicon" />
    <div class="bbody">
      <b>{{ title }}</b>
      <span class="muted">{{ detail }}</span>
    </div>
    <slot name="actions" />
  </div>
</template>
<script setup lang="ts">
// 状态横幅：error(红)/warn(黄)/info(蓝)，一眼定级，用于详情页顶与总览异常。
// 组件本身不再根据 items 控制可见性——显示/隐藏由调用方的 v-if 决定。
import { computed } from "vue";
import { AlertTriangle, Info, OctagonX } from "lucide-vue-next";
const props = defineProps<{
  level: "error" | "warn" | "info";
  title: string;
  detail?: string;
}>();
const icon = computed(() => (props.level === "error" ? OctagonX : props.level === "warn" ? AlertTriangle : Info));
</script>
<style scoped>
.banner { display: flex; align-items: center; gap: 10px; border-radius: 12px; padding: 12px 16px; margin-bottom: 14px; border: 1px solid; }
.banner.error { background: var(--bad-bg); border-color: var(--bad); color: var(--bad); }
.banner.warn { background: var(--warn-bg); border-color: var(--warn); color: var(--warn); }
.banner.info { background: var(--brand-bg); border-color: var(--brand); color: var(--brand); }
.banner .muted { color: inherit; opacity: .8; margin-left: 8px; }
.bicon { width: 20px; height: 20px; flex-shrink: 0; }
.bbody { flex: 1; }
</style>
