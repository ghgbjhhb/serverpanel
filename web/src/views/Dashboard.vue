<template>
  <div class="page-head"><h1>总览</h1><el-button type="primary" @click="$router.push('/servers')">＋ 添加服务器</el-button></div>
  <div class="card hero">
    <svg class="donut" viewBox="0 0 100 100">
      <circle cx="50" cy="50" r="40" fill="none" stroke="#eef0f4" stroke-width="12" />
      <circle cx="50" cy="50" r="40" fill="none" stroke="#4f46e5" stroke-width="12"
        :stroke-dasharray="`${(ratio * 251).toFixed(0)} 251`" stroke-linecap="round" transform="rotate(-90 50 50)" />
      <text x="50" y="57" text-anchor="middle" font-size="20" font-weight="700" fill="#111827">{{ (ratio * 100).toFixed(0) }}%</text>
    </svg>
    <div class="nums mono">
      <div><small>在线 / 总数</small><b>{{ online }} / {{ total }}</b></div>
      <div><small>CPU 平均</small><b>{{ avgCpu.toFixed(0) }}%</b></div>
      <div><small>内存平均</small><b>{{ avgMem.toFixed(0) }}%</b></div>
      <div><small>实时上行</small><b>{{ fmtBps(upBps) }}</b></div>
      <div><small>实时下行</small><b>{{ fmtBps(downBps) }}</b></div>
    </div>
  </div>
  <h3 class="sech">24 小时 CPU 趋势（{{ trendName }}）</h3>
  <div class="card"><div ref="chart" style="height:220px"></div></div>
  <h3 class="sech">服务器</h3>
  <div class="card list">
    <div class="row" v-for="s in servers" :key="s.id" @click="$router.push(`/servers/${s.id}`)">
      <span class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span>
      <span class="name">{{ s.name }}<span class="muted"> · {{ s.ipv4 || s.hostname || '—' }} · {{ s.os || '—' }}</span></span>
      <span class="meta mono">CPU {{ cpuOf(s).toFixed(0) }}%</span><div class="bar"><i :style="{ width: cpuOf(s) + '%' }"></i></div>
      <span class="meta mono">内存 {{ memPct(s).toFixed(0) }}%</span><div class="bar"><i class="g" :style="{ width: memPct(s) + '%' }"></i></div>
      <span class="go">详情 ›</span>
    </div>
    <el-empty v-if="!servers.length" description="还没有服务器，去添加第一台吧" />
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import * as echarts from "echarts";
import { api, fmtBps, memPct, type Server } from "../api";
const servers = ref<Server[]>([]);
const chart = ref<HTMLDivElement>();
let ch: echarts.ECharts | null = null;
let timer = 0;
const total = computed(() => servers.value.length);
const online = computed(() => servers.value.filter((s) => s.status === "online").length);
const ratio = computed(() => (total.value ? online.value / total.value : 0));
const live = computed(() => servers.value.filter((s) => s.status === "online" && s.last_metrics));
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }
const avgCpu = computed(() => live.value.length ? live.value.reduce((a, s) => a + cpuOf(s), 0) / live.value.length : 0);
const avgMem = computed(() => live.value.length ? live.value.reduce((a, s) => a + memPct(s), 0) / live.value.length : 0);
const upBps = computed(() => live.value.reduce((a, s) => a + (s.last_metrics?.net_tx_bps ?? 0), 0));
const downBps = computed(() => live.value.reduce((a, s) => a + (s.last_metrics?.net_rx_bps ?? 0), 0));
const trendName = ref("—");
async function load() {
  const { data } = await api.get("/servers");
  servers.value = data.items ?? [];
  const first = live.value[0];
  if (!first && ch) { ch.setOption({ title: { text: "暂无在线节点", left: "center", top: "40%", textStyle: { color: "#9ca3af", fontSize: 14 } } }); return; }
  if (first && ch) {
    trendName.value = first.name;
    const m = await api.get(`/servers/${first.id}/metrics`, { params: { range: "24h" } });
    const rows = m.data.items ?? [];
    ch.setOption({
      tooltip: { trigger: "axis" }, grid: { left: 40, right: 12, top: 12, bottom: 24 },
      xAxis: { type: "category", data: rows.map((r: any) => new Date(r.created_at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" })) },
      yAxis: { type: "value", max: 100, axisLabel: { formatter: "{value}%" } },
      series: [
        { name: "CPU", type: "line", smooth: true, showSymbol: false, data: rows.map((r: any) => +r.cpu_usage.toFixed(1)), lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
        { name: "内存", type: "line", smooth: true, showSymbol: false, data: rows.map((r: any) => +r.memory_usage.toFixed(1)), lineStyle: { color: "#10b981", width: 2 } }
      ]
    });
  }
}
onMounted(async () => { ch = echarts.init(chart.value!); await load(); timer = window.setInterval(load, 15000); });
onUnmounted(() => { window.clearInterval(timer); ch?.dispose(); });
</script>
<style scoped>
.hero { display: flex; gap: 36px; align-items: center; }
.donut { width: 110px; height: 110px; flex-shrink: 0; }
.nums { display: flex; gap: 30px; flex-wrap: wrap; }
.nums small { color: var(--ink-3); font-size: 12px; }
.nums b { font-size: 26px; display: block; }
.sech { font-size: 13px; color: var(--ink-3); font-weight: 500; margin: 18px 0 8px; }
.list { padding: 4px 24px; }
.row { display: flex; align-items: center; gap: 14px; padding: 13px 0; border-bottom: 1px solid #f0f1f4; cursor: pointer; }
.row:last-child { border: 0; }
.row:hover .name { color: var(--brand); }
.name { font-weight: 600; min-width: 240px; }
.name .muted { font-weight: 400; margin-left: 6px; }
.meta { font-size: 12px; color: var(--ink-3); min-width: 76px; }
.bar { flex: 1; height: 6px; background: #eef0f4; border-radius: 4px; overflow: hidden; max-width: 130px; min-width: 60px; }
.bar i { display: block; height: 100%; background: var(--brand); border-radius: 4px; }
.bar i.g { background: #10b981; }
.go { color: var(--brand); font-size: 13px; white-space: nowrap; }
</style>