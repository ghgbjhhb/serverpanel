<template>
  <div class="meter">
    <span class="n" :class="heat">{{ val.toFixed(0) }}%</span>
    <i class="track"><b :class="heat" :style="{ width: Math.min(Math.max(val, 0), 100) + '%' }"></b></i>
  </div>
</template>
<script setup lang="ts">
import { computed } from "vue";
const props = defineProps<{ val: number }>();
const heat = computed(() => props.val >= 90 ? "hot" : props.val >= 80 ? "warm" : "ok");
</script>
<style scoped>
.meter { display: flex; align-items: center; gap: 8px; }
.n {
  min-width: 40px;
  font-variant-numeric: tabular-nums;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  font-weight: 700;
  color: var(--ink);
}
.n.warm { color: var(--warn); font-weight: 800; }
.n.hot { color: var(--bad); font-weight: 800; }
.track {
  flex: 1;
  height: 8px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
  display: block;
  min-width: 48px;
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.05);
}
[data-theme="dark"] .track { background: rgba(255, 255, 255, 0.08); }
.track b { display: block; height: 100%; border-radius: 99px; transition: width .3s ease; }
.track b.ok { background: var(--brand); }
.track b.warm { background: var(--warn); }
.track b.hot { background: var(--bad); }
</style>
