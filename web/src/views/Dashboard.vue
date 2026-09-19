<template>
  <PageHead title="总览" desc="只看需要处理的事：离线、告警、下发失败优先">
    <template #icon><LayoutDashboard class="hicon" /></template>
    <template #actions><el-button type="primary" @click="$router.push('/servers')">＋ 添加服务器</el-button></template>
  </PageHead>

  <StatusBanner v-if="offline.length" level="error" title="有机器离线"
    :detail="`${offline.length} 台：${offline.slice(0, 3).map((s) => s.name).join('、')}${offline.length > 3 ? '…' : ''}`">
    <template #actions><el-button size="small" @click="$router.push('/servers')">去查看</el-button></template>
  </StatusBanner>
  <StatusBanner v-else-if="firingCount" level="warn" title="有进行中告警" :detail="`${firingCount} 条未处理`">
    <template #actions><el-button size="small" @click="$router.push('/alerts')">去处理</el-button></template>
  </StatusBanner>

  <div class="stats">
    <button class="stat" @click="$router.push('/servers')">
      <Server class="sicon ok" /><div><b>{{ online }} / {{ total }}</b><small>在线 / 总数</small></div>
    </button>
    <button class="stat" @click="$router.push('/alerts')">
      <ShieldAlert class="sicon" :class="firingCount ? 'bad' : 'ok'" /><div><b>{{ firingCount }}</b><small>进行中告警</small></div>
    </button>
    <button class="stat" @click="$router.push('/servers')">
      <WifiOff class="sicon" :class="offline.length ? 'bad' : 'ok'" /><div><b>{{ offline.length }}</b><small>离线机器</small></div>
    </button>
    <button class="stat" @click="$router.push('/backups')">
      <DatabaseBackup class="sicon" :class="backupOk ? 'ok' : 'warn'" /><div><b>{{ backupText }}</b><small>距上次备份</small></div>
    </button>
  </div>

  <h3 class="sech">需要处理（{{ attention.length }}）</h3>
  <div class="card list">
    <div v-for="s in attention" :key="s.id" class="row" @click="$router.push(`/servers/${s.id}`)">
      <span class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span>
      <span class="name">{{ s.name }}<span class="muted"> · {{ s.ipv4 || s.hostname || '—' }}</span></span>
      <span class="muted why">{{ whyOf(s) }}</span>
      <span class="go">处理 ›</span>
    </div>
    <el-empty v-if="!attention.length" description="一切正常，没有需要处理的事 🎉" />
  </div>

  <h3 class="sech">集群 24 小时趋势（在线均值）</h3>
  <div class="card"><div ref="chart" style="height:220px"></div></div>

  <h3 class="sech">资源均值</h3>
  <div class="card nums mono">
    <div><small>CPU 平均</small><b>{{ avgCpu.toFixed(0) }}%</b></div>
    <div><small>内存平均</small><b>{{ avgMem.toFixed(0) }}%</b></div>
    <div><small>实时上行</small><b>{{ fmtBps(upBps) }}</b></div>
    <div><small>实时下行</small><b>{{ fmtBps(downBps) }}</b></div>
  </div>
</template>
<script setup lang="ts">
// 总览重做：异常驱动。砍掉全量机器列表与首台趋势，换成状态卡 + 异常队列 + 集群均值曲线。
import { computed, onMounted, onUnmounted, ref } from "vue";
import { DatabaseBackup, LayoutDashboard, Server, ShieldAlert, WifiOff } from "lucide-vue-next";
import * as echarts from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, TitleComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, fmtBps, memPct, type AlertItem, type MetricRow, type Server as Srv } from "../api";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
echarts.use([LineChart, GridComponent, TooltipComponent, TitleComponent, CanvasRenderer]);
const { servers } = useServers();
const alerts = ref<AlertItem[]>([]);
const firingCount = ref(0);
const backupText = ref("—");
const backupOk = ref(true);
const chart = ref<HTMLDivElement>();
let ch: echarts.ECharts | null = null;
let t1 = 0;
let t2 = 0;
const total = computed(() => servers.value.length);
const online = computed(() => servers.value.filter((s) => s.status === "online").length);
const offline = computed(() => servers.value.filter((s) => s.status !== "online"));
const live = computed(() => servers.value.filter((s) => s.status === "online" && s.last_metrics));
const firingIds = computed(() => new Set(alerts.value.filter((a) => a.status === "firing").map((a) => a.server_id)));
const failedIds = computed(() => {
  const m = new Set<string>();
  for (const s of servers.value) {
    if (s.last_apply && /fail|error/i.test(s.last_apply)) m.add(s.id);
  }
  return m;
});
// attention 严重度排序：离线 > 有 firing 告警 > 下发失败。
const attention = computed(() => {
  const rank = (s: Srv) => (s.status !== "online" ? 0 : firingIds.value.has(s.id) ? 1 : 2);
  return servers.value.filter((s) => s.status !== "online" || firingIds.value.has(s.id) || failedIds.value.has(s.id))
    .sort((a, b) => rank(a) - rank(b));
});
function whyOf(s: Srv): string {
  const w: string[] = [];
  if (s.status !== "online") w.push("离线");
  if (firingIds.value.has(s.id)) w.push("有告警");
  if (failedIds.value.has(s.id)) w.push("下发失败");
  return w.join(" · ");
}
function cpuOf(s: Srv) { return s.last_metrics?.cpu_usage ?? 0; }
const avgCpu = computed(() => live.value.length ? live.value.reduce((a, s) => a + cpuOf(s), 0) / live.value.length : 0);
const avgMem = computed(() => live.value.length ? live.value.reduce((a, s) => a + memPct(s), 0) / live.value.length : 0);
const upBps = computed(() => live.value.reduce((a, s) => a + (s.last_metrics?.net_tx_bps ?? 0), 0));
const downBps = computed(() => live.value.reduce((a, s) => a + (s.last_metrics?.net_rx_bps ?? 0), 0));
async function loadSide() {
  try {
    const a = await api.get("/alerts");
    alerts.value = a.data.items ?? [];
    firingCount.value = a.data.firing ?? alerts.value.length;
  } catch { alerts.value = []; firingCount.value = 0; }
  try {
    const b = await api.get("/backups");
    const items = b.data.items ?? [];
    if (items.length) {
      const d = Date.now() - new Date(items[0].created_at).getTime();
      const h = Math.floor(d / 3600000);
      backupText.value = h < 1 ? "刚备份" : h < 24 ? `${h}小时前` : `${Math.floor(h / 24)}天前`;
      backupOk.value = h < 24 * 3;
    } else {
      backupText.value = "从未备份";
      backupOk.value = false;
    }
  } catch { backupText.value = "—"; }
}
// 集群趋势：在线机器 24h 均值，不再只取第一台。
// 并发 4 拉取 + generation 防竞态：机器多时串行 8 台太慢，切页残留回包不再画旧图。
let chartSeq = 0;
async function loadChart() {
  if (!ch) return;
  const seq = ++chartSeq;
  const ids = live.value.map((s) => s.id);
  if (!ids.length) {
    ch.setOption({ title: { text: "暂无在线节点", left: "center", top: "40%", textStyle: { color: "#9ca3af", fontSize: 14 } } });
    return;
  }
  const all: MetricRow[][] = [];
  const queue = ids.slice(0, 8);
  for (let i = 0; i < queue.length; i += 4) {
    const batch = await Promise.all(queue.slice(i, i + 4).map(async (id) => {
      try {
        const m = await api.get(`/servers/${id}/metrics`, { params: { range: "24h" } });
        return (m.data.items ?? []) as MetricRow[];
      } catch { return []; }
    }));
    for (const rows of batch) if (rows.length) all.push(rows);
  }
  if (seq !== chartSeq) return;
  if (!all.length || !all[0].length) return;
  const n = all[0].length;
  const labels = all[0].map((r) => new Date(r.created_at).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit" }));
  const avg = (pick: (r: MetricRow) => number) => {
    const out: number[] = [];
    for (let i = 0; i < n; i++) {
      let sum = 0, cnt = 0;
      for (const rows of all) {
        if (rows[i]) { sum += pick(rows[i]); cnt++; }
      }
      out.push(cnt ? +(sum / cnt).toFixed(1) : 0);
    }
    return out;
  };
  ch.setOption({
    tooltip: { trigger: "axis" }, grid: { left: 40, right: 12, top: 12, bottom: 24 },
    xAxis: { type: "category", data: labels },
    yAxis: { type: "value", max: 100, axisLabel: { formatter: "{value}%" } },
    series: [
      { name: "CPU均值", type: "line", smooth: true, showSymbol: false, data: avg((r) => r.cpu_usage), lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
      { name: "内存均值", type: "line", smooth: true, showSymbol: false, data: avg((r) => r.memory_usage), lineStyle: { color: "#10b981", width: 2 } }
    ]
  });
}
function onResize() { ch?.resize(); }
onMounted(async () => {
  ch = echarts.init(chart.value!);
  await loadSide();
  await loadChart();
  t1 = window.setInterval(loadSide, 15000);
  t2 = window.setInterval(loadChart, 60000);
  window.addEventListener("resize", onResize);
});
onUnmounted(() => { window.clearInterval(t1); window.clearInterval(t2); window.removeEventListener("resize", onResize); ch?.dispose(); });
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.stats { display: grid; grid-template-columns: repeat(4, 1fr); gap: 14px; margin-bottom: 6px; }
.stat { display: flex; align-items: center; gap: 12px; background: var(--surface); border: 1px solid var(--border); border-radius: 14px; padding: 16px 18px; cursor: pointer; text-align: left; color: var(--ink); }
.stat:hover { border-color: var(--brand); }
.stat b { font-size: 22px; display: block; }
.stat small { color: var(--ink-3); font-size: 12px; }
.sicon { width: 28px; height: 28px; }
.sicon.ok { color: var(--ok); }
.sicon.bad { color: var(--bad); }
.sicon.warn { color: var(--warn); }
.sech { font-size: 13px; color: var(--ink-3); font-weight: 500; margin: 18px 0 8px; }
.list { padding: 4px 24px; }
.row { display: flex; align-items: center; gap: 14px; padding: 13px 0; border-bottom: 1px solid var(--border); cursor: pointer; }
.row:last-child { border: 0; }
.row:hover .name { color: var(--brand); }
.name { font-weight: 600; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name .muted { font-weight: 400; margin-left: 6px; }
.why { font-size: 12px; }
.go { color: var(--brand); font-size: 13px; white-space: nowrap; }
.nums { display: flex; gap: 30px; flex-wrap: wrap; }
.nums small { color: var(--ink-3); font-size: 12px; }
.nums b { font-size: 26px; display: block; }
@media (max-width: 860px) {
  .stats { grid-template-columns: 1fr 1fr; }
  .row { flex-wrap: wrap; }
  .name { flex-basis: 100%; }
}
</style>
