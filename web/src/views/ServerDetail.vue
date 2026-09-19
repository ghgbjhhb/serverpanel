<template>
  <div v-if="s">
    <div class="kpis">
      <div class="kpi"><small>CPU</small><b :class="heat(cpu)">{{ cpu.toFixed(0) }}%</b></div>
      <div class="kpi"><small>内存</small><b :class="heat(mem)">{{ mem.toFixed(0) }}%</b></div>
      <div class="kpi"><small>磁盘</small><b :class="heat(disk)">{{ disk.toFixed(0) }}%</b></div>
      <div class="kpi"><small>网络</small><b class="net">↓ {{ lm ? fmtBps(lm.net_rx_bps) : "—" }}<br>↑ {{ lm ? fmtBps(lm.net_tx_bps) : "—" }}</b></div>
    </div>
    <div class="card" style="margin-top:14px"><h3>历史曲线
      <el-radio-group v-model="range" size="small" style="margin-left:12px" @change="draw">
        <el-radio-button label="1h" /><el-radio-button label="6h" /><el-radio-button label="24h" /><el-radio-button label="7d" />
      </el-radio-group></h3>
      <div ref="chart" style="height:240px"></div>
    </div>
    <div class="two">
      <div class="card"><h3>磁盘</h3>
        <el-table :data="lm?.disks ?? []" size="small" v-loading="loading"><el-table-column prop="path" label="挂载" /><el-table-column label="已用/总量"><template #default="{ row }">{{ fmtBytes(row.used) }} / {{ fmtBytes(row.total) }}</template></el-table-column><el-table-column label="使用率"><template #default="{ row }">{{ row.usage.toFixed(0) }}%</template></el-table-column></el-table>
        <el-empty v-if="!loading && !(lm?.disks ?? []).length" description="暂无磁盘数据" />
      </div>
      <el-collapse class="mores" v-model="openSecs">
        <el-collapse-item title="服务状态" name="svc">
          <el-table :data="svcRows" size="small" v-loading="loading"><el-table-column prop="name" label="服务" /><el-table-column label="状态"><template #default="{ row }"><span class="st" :class="row.ok ? 'ok' : 'bad'">{{ row.status }}</span></template></el-table-column></el-table>
          <el-empty v-if="!loading && !svcRows.length" description="暂无服务数据" />
        </el-collapse-item>
        <el-collapse-item title="进程 Top" name="proc">
          <el-table :data="lm?.procs ?? []" size="small" v-loading="loading"><el-table-column prop="pid" label="PID" width="80" /><el-table-column prop="name" label="进程" /><el-table-column label="CPU%"><template #default="{ row }">{{ row.cpu.toFixed(1) }}</template></el-table-column><el-table-column label="MEM%"><template #default="{ row }">{{ row.mem.toFixed(1) }}</template></el-table-column></el-table>
          <el-empty v-if="!loading && !(lm?.procs ?? []).length" description="暂无进程数据" />
        </el-collapse-item>
      </el-collapse>
    </div>
    <el-collapse style="margin-top:14px">
      <el-collapse-item title="主机详情" name="host">
        <el-descriptions :column="3" border size="small">
          <el-descriptions-item label="主机名">{{ s.hostname || "—" }}</el-descriptions-item>
          <el-descriptions-item label="IPv4">{{ s.ipv4 || "—" }}</el-descriptions-item>
          <el-descriptions-item label="IPv6">{{ s.ipv6 || "—" }}</el-descriptions-item>
          <el-descriptions-item label="系统">{{ s.os || "—" }}</el-descriptions-item>
          <el-descriptions-item label="架构">{{ s.arch || "—" }}</el-descriptions-item>
          <el-descriptions-item label="Agent">{{ s.agent_version || "—" }}</el-descriptions-item>
          <el-descriptions-item label="CPU 型号">{{ s.cpu_model || "—" }}</el-descriptions-item>
          <el-descriptions-item label="核数">{{ s.cpu_cores || "—" }}</el-descriptions-item>
          <el-descriptions-item label="内存">{{ s.mem_total ? fmtBytes(s.mem_total) : "—" }}</el-descriptions-item>
          <el-descriptions-item label="运行时间">{{ fmtUptime(s.boot_time) }}</el-descriptions-item>
          <el-descriptions-item label="负载">{{ lm ? `${lm.load1.toFixed(2)} / ${lm.load5.toFixed(2)} / ${lm.load15.toFixed(2)}` : "—" }}</el-descriptions-item>
          <el-descriptions-item label="累计流量">{{ lm ? "↑ " + fmtBytes(lm.net_total_tx) + "  ↓ " + fmtBytes(lm.net_total_rx) : "—" }}</el-descriptions-item>
          <el-descriptions-item label="心跳">{{ fmtTime(s.last_heartbeat) }}</el-descriptions-item>
          <el-descriptions-item label="分组">{{ s.group || "—" }}</el-descriptions-item>
          <el-descriptions-item label="备注">{{ s.note || "—" }}</el-descriptions-item>
        </el-descriptions>
      </el-collapse-item>
    </el-collapse>
  </div>
  <div v-else class="card"><el-empty description="加载中…" /></div>
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import * as echarts from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type MetricRow, type Server } from "../api";
import { useServer } from "../composables/useServers";
echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);
const route = useRoute();
const { server: s, reload } = useServer(() => route.params.id as string);
const loading = ref(true);
// openSecs 次级信息默认折叠：磁盘常显，服务/进程按需展开。
const openSecs = ref<string[]>([]);
const chart = ref<HTMLDivElement>();
const range = ref("24h");
let ch: echarts.ECharts | null = null;
let liveTimer = 0;
let chartTimer = 0;
const lm = computed(() => s.value?.last_metrics);
const cpu = computed(() => lm.value?.cpu_usage ?? 0);
const mem = computed(() => (s.value ? memPct(s.value) : 0));
function pseudoFS(fs: string) { return ["squashfs", "tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "fuse.snapfuse"].includes(fs); }
const disk = computed(() => {
  const ds = (lm.value?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  if (!ds.length) return 0;
  const root = ds.find((d) => d.path === "/");
  return root ? root.usage : Math.max(...ds.map((d) => d.usage));
});
const svcRows = computed(() => Object.entries(lm.value?.services ?? {}).map(([name, status]) => ({ name, status, ok: status === "active" || status === "running" })));
function heat(n: number) { return n >= 90 ? "hot" : n >= 80 ? "warm" : ""; }
async function load() {
  loading.value = true;
  await reload();
  loading.value = false;
}
async function draw() {
  if (!s.value || !ch) return;
  const m = await api.get(`/servers/${s.value.id}/metrics`, { params: { range: range.value } });
  const rows = (m.data.items ?? []) as MetricRow[];
  ch.setOption({
    tooltip: { trigger: "axis" }, legend: {}, grid: { left: 44, right: 12, top: 30, bottom: 24 },
    xAxis: { type: "category", data: rows.map((r) => fmtAxis(r.created_at)) },
    yAxis: { type: "value", max: 100 },
    series: [
      { name: "CPU%", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +r.cpu_usage.toFixed(1)), lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
      { name: "内存%", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +r.memory_usage.toFixed(1)), lineStyle: { color: "#10b981", width: 2 } }
    ]
  });
}
function onResize() { ch?.resize(); }
onMounted(async () => {
  await load();
  await nextTick();
  if (chart.value) ch = echarts.init(chart.value);
  await draw();
  liveTimer = window.setInterval(load, 15000);
  chartTimer = window.setInterval(draw, 60000);
  window.addEventListener("resize", onResize);
});
onUnmounted(() => { window.clearInterval(liveTimer); window.clearInterval(chartTimer); window.removeEventListener("resize", onResize); ch?.dispose(); });
</script>
<style scoped>
.kpis { display: grid; grid-template-columns: repeat(4, 1fr); gap: 14px; }
.kpi { background: var(--surface); border: 1px solid var(--border); border-radius: 14px; padding: 16px 18px; }
.kpi small { color: var(--ink-3); font-size: 12px; }
.kpi b { display: block; font-size: 28px; margin-top: 4px; font-variant-numeric: tabular-nums; }
.kpi b.warm { color: var(--warn); }
.kpi b.hot { color: var(--bad); }
.kpi b.net { font-size: 15px; line-height: 1.45; font-weight: 600; }
.two { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-top: 14px; align-items: start; }
.mores { background: var(--surface); border: 1px solid var(--border); border-radius: 14px; padding: 4px 20px; }
@media (max-width: 900px) {
  .kpis { grid-template-columns: 1fr 1fr; }
  .two { grid-template-columns: 1fr; }
}
@media (max-width: 600px) {
  .kpis { grid-template-columns: 1fr; }
}
</style>
