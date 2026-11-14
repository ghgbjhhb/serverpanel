<template>
  <section class="card bandwidth-panel" aria-label="每分钟网络带宽">
    <header class="bandwidth-head">
      <div><strong>每分钟带宽趋势</strong><p class="muted">↓ 接收 RX / ↑ 发送 TX · 平均速率 Mbps</p></div>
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
    <div class="bandwidth-metrics">
      <div><span class="muted">最近有效分钟 · 接收</span><strong class="rx">{{ formatSpeed(latest?.rx_mbps) }}</strong></div>
      <div><span class="muted">最近有效分钟 · 发送</span><strong class="tx">{{ formatSpeed(latest?.tx_mbps) }}</strong></div>
      <div><span class="muted">峰值总带宽</span><strong>{{ formatSpeed(peak) }}</strong></div>
      <div><span class="muted">有采样的分钟</span><strong>{{ available }} / {{ trend?.minutes ?? hours * 60 }}</strong></div>
    </div>
    <div ref="chartEl" class="bandwidth-chart" role="img" aria-label="每分钟带宽接收发送面积图"></div>
    <p class="muted bandwidth-note">
      {{ serverId ? "当前服务器" : "全网汇总" }} · 由 Agent 网卡累计字节数的差值计算。断线超过 2 分钟、计数器重置及缺测分钟不补零、不画虚假尖峰。页面可见时每分钟更新。
    </p>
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
      area("↓ 接收 RX", "rx_mbps", "#6366f1"),
      area("↑ 发送 TX", "tx_mbps", "#10b981")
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
.bandwidth-panel { margin-bottom: 18px; padding: 16px 20px; }
.bandwidth-head { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; }
.bandwidth-head strong { font-size:15px; color:var(--ink); }
.bandwidth-head p { font-size:12px; margin:5px 0 0; }
.bandwidth-controls { display:flex; gap:8px; }
.bandwidth-metrics { display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:12px; margin:16px 0 4px; }
.bandwidth-metrics > div { display:flex; flex-direction:column; gap:4px; }
.bandwidth-metrics span { font-size:11px; }
.bandwidth-metrics strong { color:var(--ink); font-size:17px; font-variant-numeric:tabular-nums; }
.bandwidth-metrics .rx { color:#6366f1; }
.bandwidth-metrics .tx { color:#10b981; }
.bandwidth-chart { height:310px; width:100%; }
.bandwidth-note { font-size:11px; line-height:1.7; margin:4px 0 0; }
.bandwidth-error { color:var(--bad); margin-top:8px; font-size:12px; }
@media(max-width:640px) {
 .bandwidth-metrics { grid-template-columns:repeat(2,minmax(0,1fr)); }
 .bandwidth-chart { height:250px; }
}
</style>
