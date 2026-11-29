<template>
  <section class="card bandwidth-panel" aria-label="每分钟网络带宽">
    <header class="bandwidth-head">
      <div class="bandwidth-title">
        <strong>每分钟带宽趋势</strong>
        <div class="bandwidth-metrics">
          <span class="bm"><span class="muted">接收 RX</span><b class="rx">{{ formatSpeed(latest?.rx_mbps) }}</b></span>
          <span class="bm"><span class="muted">发送 TX</span><b class="tx">{{ formatSpeed(latest?.tx_mbps) }}</b></span>
          <span class="bm"><span class="muted">峰值</span><b>{{ formatSpeed(peak) }}</b></span>
          <span class="bm"><span class="muted">采样分钟</span><b>{{ available }} / {{ trend?.minutes ?? hours * 60 }}</b></span>
        </div>
      </div>
      <div class="bandwidth-controls">
        <el-select v-model="hours" size="small" style="width:128px" aria-label="带宽统计范围" @change="reload">
          <el-option :value="1" label="最近 1 小时" />
          <el-option :value="3" label="最近 3 小时" />
          <el-option :value="6" label="最近 6 小时" />
        </el-select>
        <el-button size="small" :loading="loading" @click="reload">刷新</el-button>
      </div>
    </header>
    <div v-if="error" class="bandwidth-error">{{ error }}</div>
    <div ref="chartEl" class="bandwidth-chart" role="img" :aria-label="chartAriaLabel"></div>
  </section>
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import "echarts/theme/v5";
import * as echarts from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent, DataZoomComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, errMsg } from "../api";

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, DataZoomComponent, CanvasRenderer]);
type Point = { minute: string; rx_mbps: number | null; tx_mbps: number | null; sources: number };
type Trend = { minutes: number; unit: string; points: Point[] };
const props = defineProps<{ serverId: string }>();
const hours = ref(1), loading = ref(false), error = ref("");
const trend = ref<Trend | null>(null);
const chartEl = ref<HTMLDivElement>();
let chart: echarts.ECharts | null = null;
let resize: ResizeObserver | null = null;
let tick = 0, requestSeq = 0;
let abort: AbortController | undefined;
const valid = computed(() => (trend.value?.points ?? []).filter(p => p.rx_mbps != null && p.tx_mbps != null));
const latest = computed(() => valid.value[valid.value.length - 1]);
const peak = computed(() => valid.value.reduce((n, p) => Math.max(n, (p.rx_mbps ?? 0) + (p.tx_mbps ?? 0)), 0));
const available = computed(() => valid.value.length);
const chartAriaLabel = computed(() => props.serverId ? "当前服务器每分钟带宽接收发送面积图" : "全网汇总每分钟带宽接收发送面积图");
const formatSpeed = (n?: number | null) => n == null ? "—" : n.toFixed(n >= 10 ? 1 : 2) + " Mbps";
const displayTime = (s: string) => new Date(s).toLocaleString("zh-CN", {
  month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false
});
async function reload() {
  if (document.hidden) return;
  const seq = ++requestSeq;
  abort?.abort();
  abort = new AbortController();
  loading.value = true;
  error.value = "";
  try {
    const { data } = await api.get<Trend>("/traffic/bandwidth", {
      params: { hours: hours.value, ...(props.serverId ? { server_id: props.serverId } : {}) },
      signal: abort.signal, timeout: 15000
    });
    if (seq !== requestSeq) return;
    trend.value = data;
    await nextTick();
    renderChart();
  } catch (e) {
    if (seq === requestSeq && !abort?.signal.aborted) error.value = errMsg(e, "带宽趋势加载失败");
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}
function renderChart() {
  if (!chartEl.value) return;
  if (!chart) {
    chart = echarts.init(chartEl.value, "v5");
    if (typeof ResizeObserver !== "undefined") {
      resize = new ResizeObserver(() => chart?.resize());
      resize.observe(chartEl.value);
    }
  }
  const points = trend.value?.points ?? [];
  // 图表配色跟随全局主题变量，明暗两套由样式表统一切换。
  const cssVar = (name: string) => chartEl.value ? getComputedStyle(chartEl.value).getPropertyValue(name).trim() : "";
  const rx = cssVar("--chart-rx"), tx = cssVar("--chart-tx");
  const area = (name: string, key: "rx_mbps" | "tx_mbps", color: string) => ({
    type: "line", name, showSymbol: false, smooth: 0.15,
    connectNulls: false,
    lineStyle: { color, width: 2 },
    itemStyle: { color },
    areaStyle: { opacity: 0.18 },
    data: points.map(p => p[key])
  });
  chart.setOption({
    animationDuration: 150,
    tooltip: { trigger: "axis" },
    legend: { top: 0, right: 0 },
    grid: { left: 65, right: 20, top: 36, bottom: 38 },
    xAxis: { type: "category", boundaryGap: false, data: points.map(p => displayTime(p.minute)) },
    yAxis: { type: "value", min: 0, name: "Mbps" },
    dataZoom: points.length > 90 ? [{ type: "inside" }] : [],
    series: [
      area("↓ 接收 RX", "rx_mbps", rx),
      area("↑ 发送 TX", "tx_mbps", tx)
    ]
  }, true);
}
function onVisible() { if (!document.hidden) void reload(); }
watch(() => props.serverId, () => { trend.value = null; void reload(); });
onMounted(() => {
  void reload();
  tick = window.setInterval(reload, 60000);
  document.addEventListener("visibilitychange", onVisible);
});
onUnmounted(() => {
  requestSeq++;
  abort?.abort();
  clearInterval(tick);
  document.removeEventListener("visibilitychange", onVisible);
  resize?.disconnect();
  chart?.dispose();
});
</script>
<style scoped>
/* 图表主色：与 Traffic 页共用同一组变量名，明暗主题只在此处映射一次。 */
.bandwidth-panel { --chart-rx: #6366f1; --chart-tx: #10b981; margin-bottom: 18px; padding: 16px 20px; }
[data-theme="dark"] .bandwidth-panel { --chart-rx: #818cf8; --chart-tx: #34d399; }
.bandwidth-head { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; }
.bandwidth-title { display:flex; align-items:baseline; gap:18px; flex-wrap:wrap; min-width:0; }
.bandwidth-head strong { font-size:15px; color:var(--ink); }
.bandwidth-controls { display:flex; gap:8px; }
.bandwidth-metrics { display:flex; align-items:baseline; gap:16px; flex-wrap:wrap; }
.bandwidth-metrics .bm { display:inline-flex; align-items:baseline; gap:6px; }
.bandwidth-metrics .bm > span { font-size:11px; }
.bandwidth-metrics .bm > b { color:var(--ink); font-size:13px; font-weight:600; font-variant-numeric:tabular-nums; font-family:ui-monospace, SFMono-Regular, Menlo, monospace; }
.bandwidth-metrics .rx { color:var(--chart-rx); }
.bandwidth-metrics .tx { color:var(--chart-tx); }
.bandwidth-chart { height:310px; width:100%; margin-top:12px; }
.bandwidth-error { color:var(--bad); margin-top:8px; font-size:12px; }
@media(max-width:640px) {
 .bandwidth-chart { height:250px; }
}
</style>
