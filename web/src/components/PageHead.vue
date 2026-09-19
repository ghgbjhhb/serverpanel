<template>
  <div class="page-head">
    <div class="titles">
      <h1><slot name="icon" /><slot>{{ title }}</slot></h1>
      <p v-if="desc || $slots.desc" class="desc"><slot name="desc">{{ desc }}</slot></p>
    </div>
    <div class="actions"><slot name="actions" /></div>
  </div>
</template>
<script setup lang="ts">
// 全站统一页头：标题 + 一句话说明 + 右侧主操作。
defineProps<{ title?: string; desc?: string }>();
</script>
<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 18px; gap: 12px; flex-wrap: wrap; }
.titles h1 { margin: 0; font-size: 20px; font-weight: 700; display: flex; align-items: center; gap: 8px; }
.titles h1 :slotted(svg) { width: 22px; height: 22px; color: var(--brand); }
.desc { margin: 4px 0 0; color: var(--ink-3); font-size: 12px; }
.actions { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
</style>
