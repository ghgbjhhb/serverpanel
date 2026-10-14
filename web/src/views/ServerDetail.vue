<template>
  <div v-if="s">
    <div class="kpis">
      <div class="kpi"><small>CPU</small><b :class="heat(cpu)">{{ cpu.toFixed(0) }}%</b></div>
      <div class="kpi"><small>内存</small><b :class="heat(mem)">{{ mem.toFixed(0) }}%</b></div>
      <div class="kpi"><small>磁盘</small><b :class="heat(disk)">{{ disk.toFixed(0) }}%</b></div>
      <div class="kpi"><small>网络</small><b class="net">↓ {{ lm ? fmtBps(lm.net_rx_bps) : "—" }}<br>↑ {{ lm ? fmtBps(lm.net_tx_bps) : "—" }}</b></div>
    </div>
    <div class="card" style="margin-top:14px">
      <div class="chart-head">
        <h3>历史曲线</h3>
        <div class="chart-radios">
          <el-radio-group v-model="metricType" size="small" @change="draw">
            <el-radio-button label="cpu_mem">CPU / 内存</el-radio-button>
            <el-radio-button label="load">系统负载</el-radio-button>
            <el-radio-button label="net">网络速率</el-radio-button>
          </el-radio-group>
          <el-radio-group v-model="range" size="small" style="margin-left:12px" @change="draw">
            <el-radio-button label="1h" /><el-radio-button label="6h" /><el-radio-button label="24h" /><el-radio-button label="7d" />
          </el-radio-group>
        </div>
      </div>
      <div ref="chart" style="height:240px"></div>
    </div>
    <div class="two">
      <div class="card"><h3>磁盘</h3>
        <el-table :data="lm?.disks ?? []" size="small" v-loading="loading"><el-table-column prop="path" label="挂载" /><el-table-column label="已用/总量"><template #default="{ row }">{{ fmtBytes(row.used) }} / {{ fmtBytes(row.total) }}</template></el-table-column><el-table-column label="使用率"><template #default="{ row }">{{ row.usage.toFixed(0) }}%</template></el-table-column></el-table>
        <el-empty v-if="!loading && !(lm?.disks ?? []).length" description="暂无磁盘数据" />
      </div>
      <el-collapse class="mores" v-model="openSecs">
        <el-collapse-item title="服务状态" name="svc">
          <el-table :data="svcRows" size="small" v-loading="loading">
            <el-table-column prop="name" label="服务" />
            <el-table-column label="状态" width="80"><template #default="{ row }"><span class="st" :class="row.ok ? 'ok' : 'bad'">{{ row.status }}</span></template></el-table-column>
            <el-table-column label="操作" width="160">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'restart')">重启</el-button>
                <el-button v-if="!row.ok" link type="success" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'start')">启动</el-button>
                <el-button v-if="row.ok" link type="danger" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'stop')">停止</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !svcRows.length" description="暂无服务数据" />
        </el-collapse-item>
        <el-collapse-item title="进程 Top" name="proc">
          <el-table :data="lm?.procs ?? []" size="small" v-loading="loading">
            <el-table-column prop="pid" label="PID" width="70" />
            <el-table-column prop="name" label="进程" min-width="120" show-overflow-tooltip />
            <el-table-column label="CPU%" width="70"><template #default="{ row }">{{ row.cpu.toFixed(1) }}</template></el-table-column>
            <el-table-column label="MEM%" width="70"><template #default="{ row }">{{ row.mem.toFixed(1) }}</template></el-table-column>
            <el-table-column label="操作" width="65">
              <template #default="{ row }">
                <el-button link type="danger" size="small" @click="killProc(row)">结束</el-button>
              </template>
            </el-table-column>
          </el-table>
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
  <div v-else-if="error" class="card"><el-empty description="加载失败，请刷新重试" /></div>
  <div v-else class="card"><el-empty description="加载中…" /></div>
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import * as echarts from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type MetricRow, type Server } from "../api";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);
const route = useRoute();
const { server: s, reload, error } = useServer(() => route.params.id as string);
const loading = ref(true);
// openSecs 次级信息默认折叠：磁盘常显，服务/进程按需展开。
const openSecs = ref<string[]>([]);
const chart = ref<HTMLDivElement>();
const range = ref("24h");
const metricType = ref<"cpu_mem" | "load" | "net">("cpu_mem");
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

const svcBusy = ref("");
async function controlSvc(name: string, act: "start" | "stop" | "restart") {
  const actNames = { start: "启动", stop: "停止", restart: "重启" };
  try {
    await ElMessageBox.confirm(`确定${actNames[act]}服务 ${name}？`, `${actNames[act]}服务`, {
      type: act === "stop" ? "warning" : "info",
      confirmButtonText: "确定",
      cancelButtonText: "取消"
    });
  } catch { return; }
  svcBusy.value = name;
  try {
    const res = await runExecAndWait(s.value!.id, `systemctl ${act} ${name}`);
    if (res.ok) {
      ElMessage.success(`服务 ${name} 已执行${actNames[act]}`);
      setTimeout(reload, 1200);
    } else {
      ElMessage.error(`执行失败: ${res.output}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  } finally {
    svcBusy.value = "";
  }
}

async function killProc(row: { pid: number; name: string }) {
  try {
    await ElMessageBox.confirm(`结束进程 ${row.name} (PID: ${row.pid})？强制结束可能导致未保存数据丢失。`, "结束进程", {
      type: "warning",
      confirmButtonText: "结束进程",
      cancelButtonText: "取消"
    });
  } catch { return; }
  try {
    const res = await runExecAndWait(s.value!.id, `kill -9 ${row.pid}`);
    if (res.ok) {
      ElMessage.success(`已向进程 ${row.pid} 发送 SIGKILL`);
      setTimeout(reload, 1200);
    } else {
      ElMessage.error(`结束失败: ${res.output}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  }
}

async function draw() {
  if (!s.value || !ch || document.hidden) return;
  try {
    const m = await api.get(`/servers/${s.value.id}/metrics`, { params: { range: range.value } });
    const rows = (m.data.items ?? []) as MetricRow[];
    const xData = rows.map((r) => fmtAxis(r.created_at));

    if (metricType.value === "cpu_mem") {
      ch.setOption({
        tooltip: { trigger: "axis" }, legend: {}, grid: { left: 44, right: 12, top: 30, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value", max: 100 },
        series: [
          { name: "CPU%", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +r.cpu_usage.toFixed(1)), lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
          { name: "内存%", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +r.memory_usage.toFixed(1)), lineStyle: { color: "#10b981", width: 2 } }
        ]
      }, true);
    } else if (metricType.value === "load") {
      ch.setOption({
        tooltip: { trigger: "axis" }, legend: {}, grid: { left: 44, right: 12, top: 30, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value" },
        series: [
          { name: "1分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load1 || 0).toFixed(2)), lineStyle: { color: "#4f46e5", width: 2 } },
          { name: "5分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load5 || 0).toFixed(2)), lineStyle: { color: "#f59e0b", width: 2 } },
          { name: "15分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load15 || 0).toFixed(2)), lineStyle: { color: "#10b981", width: 2 } }
        ]
      }, true);
    } else {
      // 网络速率 Rx/Tx (bps)
      const rxRates: number[] = [];
      const txRates: number[] = [];
      for (let i = 0; i < rows.length; i++) {
        const curr = rows[i];
        const prev = rows[i - 1];
        if (i === 0 || !curr || !prev) {
          rxRates.push(0);
          txRates.push(0);
          continue;
        }
        const dt = (new Date(curr.created_at).getTime() - new Date(prev.created_at).getTime()) / 1000;
        const curRx = curr.network_rx ?? 0;
        const prevRx = prev.network_rx ?? 0;
        const curTx = curr.network_tx ?? 0;
        const prevTx = prev.network_tx ?? 0;
        if (dt <= 0 || curRx < prevRx || curTx < prevTx) {
          rxRates.push(0);
          txRates.push(0);
        } else {
          rxRates.push(Math.round((curRx - prevRx) / dt));
          txRates.push(Math.round((curTx - prevTx) / dt));
        }
      }
      ch.setOption({
        tooltip: {
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: {}, grid: { left: 56, right: 12, top: 30, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value", axisLabel: { formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          { name: "下行 Rx", type: "line", smooth: true, showSymbol: false, data: rxRates, lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
          { name: "上行 Tx", type: "line", smooth: true, showSymbol: false, data: txRates, lineStyle: { color: "#10b981", width: 2 } }
        ]
      }, true);
    }
  } catch {
    /* 指标接口偶发失败不应中断自动刷新 */
  }
}
function onResize() { ch?.resize(); }
// 初始加载失败后重试成功时，需要补建 chart（避免 ch 恒为 null 导致永不绘制）。
watch(s, async () => {
  if (!s.value || ch) return;
  await nextTick();
  if (chart.value) { ch = echarts.init(chart.value); resizeObs?.observe(chart.value); void draw(); }
});
let resizeObs: ResizeObserver | null = null;
if (typeof ResizeObserver !== "undefined") {
  resizeObs = new ResizeObserver(() => ch?.resize());
}
onMounted(async () => {
  await load();
  await nextTick();
  if (chart.value) { ch = echarts.init(chart.value); resizeObs?.observe(chart.value); }
  await draw();
  liveTimer = window.setInterval(load, 15000);
  chartTimer = window.setInterval(draw, 60000);
  window.addEventListener("resize", onResize);
});
onUnmounted(() => { window.clearInterval(liveTimer); window.clearInterval(chartTimer); window.removeEventListener("resize", onResize); resizeObs?.disconnect(); ch?.dispose(); });
</script>
<style scoped>
.chart-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 12px; flex-wrap: wrap; gap: 8px; }
.chart-head h3 { margin: 0; font-size: 14px; font-weight: 600; }
.chart-radios { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.kpis { display: grid; grid-template-columns: repeat(4, 1fr); gap: 14px; margin-bottom: 2px; }
.kpi { background: var(--surface); border: 1px solid var(--card-border); box-shadow: var(--card-shadow); border-radius: 12px; padding: 16px 20px; transition: all .2s ease; }
.kpi:hover { transform: translateY(-1px); box-shadow: var(--card-shadow-hover); }
.kpi small { color: var(--ink-3); font-size: 12px; font-weight: 500; }
.kpi b { display: block; font-size: 26px; font-weight: 700; margin-top: 4px; font-variant-numeric: tabular-nums; letter-spacing: -0.02em; }
.kpi b.warm { color: var(--warn); }
.kpi b.hot { color: var(--bad); }
.kpi b.net { font-size: 14px; line-height: 1.45; font-weight: 600; margin-top: 6px; }
.two { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-top: 16px; align-items: start; }
.mores { background: var(--surface); border: 1px solid var(--card-border); box-shadow: var(--card-shadow); border-radius: 12px; padding: 6px 20px; }
.mores :deep(.el-collapse-item__header) { font-weight: 600; font-size: 13px; color: var(--ink-2); border-bottom-color: rgba(0, 0, 0, 0.04); }
.mores :deep(.el-collapse-item__wrap) { border-bottom: 0; }
@media (max-width: 900px) {
  .kpis { grid-template-columns: 1fr 1fr; }
  .two { grid-template-columns: 1fr; }
}
@media (max-width: 600px) {
  .kpis { grid-template-columns: 1fr; }
}
</style>
