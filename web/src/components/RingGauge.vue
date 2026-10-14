<template>
  <div class="ring-gauge" :style="{ width: size + 'px', height: size + 'px' }">
    <svg :width="size" :height="size" class="gauge-svg">
      <circle
        class="gauge-bg"
        :cx="center"
        :cy="center"
        :r="radius"
        :stroke-width="strokeWidth"
      />
      <circle
        class="gauge-bar"
        :class="statusClass"
        :cx="center"
        :cy="center"
        :r="radius"
        :stroke-width="strokeWidth"
        :stroke-dasharray="circumference"
        :stroke-dashoffset="dashOffset"
        stroke-linecap="round"
      />
    </svg>
    <div class="gauge-content">
      <div class="gauge-val" :class="statusClass">{{ Math.round(clampedVal) }}%</div>
      <div v-if="label" class="gauge-label">{{ label }}</div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";

const props = withDefaults(
  defineProps<{
    val: number;
    label?: string;
    size?: number;
    strokeWidth?: number;
    thresholds?: [number, number]; // [warn, hot], default [75, 90]
  }>(),
  {
    size: 72,
    strokeWidth: 6,
    thresholds: () => [75, 90]
  }
);

const center = computed(() => props.size / 2);
const radius = computed(() => (props.size - props.strokeWidth) / 2);
const circumference = computed(() => 2 * Math.PI * radius.value);

const clampedVal = computed(() => {
  const v = Number(props.val);
  if (isNaN(v) || v < 0) return 0;
  if (v > 100) return 100;
  return v;
});

const dashOffset = computed(() => {
  return circumference.value - (clampedVal.value / 100) * circumference.value;
});

const statusClass = computed(() => {
  const [warn, hot] = props.thresholds;
  if (clampedVal.value >= hot) return "hot";
  if (clampedVal.value >= warn) return "warm";
  return "ok";
});
</script>

<style scoped>
.ring-gauge {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.gauge-svg {
  transform: rotate(-90deg);
  overflow: visible;
}
.gauge-bg {
  fill: none;
  stroke: var(--hover);
}
[data-theme="dark"] .gauge-bg {
  stroke: rgba(255, 255, 255, 0.08);
}
.gauge-bar {
  fill: none;
  transition: stroke-dashoffset 0.4s ease, stroke 0.3s ease;
}
.gauge-bar.ok {
  stroke: var(--brand);
}
.gauge-bar.warm {
  stroke: var(--warn);
}
.gauge-bar.hot {
  stroke: var(--bad);
}
.gauge-content {
  position: absolute;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  pointer-events: none;
}
.gauge-val {
  font-size: 14px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
  color: var(--ink);
}
.gauge-val.warm {
  color: var(--warn);
}
.gauge-val.hot {
  color: var(--bad);
}
.gauge-label {
  font-size: 11px;
  color: var(--ink-3);
  margin-top: 1px;
}
</style>
