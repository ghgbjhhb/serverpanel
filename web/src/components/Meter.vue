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
.n { width: 36px; font-variant-numeric: tabular-nums; font-size: 13px; }
.n.ok { color: var(--ink-2); }
.n.warm { color: var(--warn); }
.n.hot { color: var(--bad); font-weight: 600; }
.track { flex: 1; height: 6px; background: #eef0f4; border-radius: 99px; overflow: hidden; display: block; min-width: 48px; }
.track b { display: block; height: 100%; border-radius: 99px; }
.track b.ok { background: #4f46e5; }
.track b.warm { background: var(--warn); }
.track b.hot { background: var(--bad); }
</style>
