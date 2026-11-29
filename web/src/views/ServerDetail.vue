<template>
  <div v-if="s" class="detail-container">
    <div class="detail-intro">
      <div>
        <div class="detail-eyebrow">SERVER INSIGHTS</div>
        <h2>运行概览 <span>系统资源与网络流量监测</span></h2>
      </div>
      <div class="detail-intro-state">
        <span class="live-indicator" :class="{ offline: s.status !== 'online' }">
          <i class="live-dot"></i>{{ s.status === 'online' ? '运行正常' : '当前离线' }}
        </span>
        <span class="intro-refresh">实时指标每 15 秒更新</span>
      </div>
    </div>
    <!-- 主机硬件与系统规格画卷 -->
    <div class="card host-spec-card">
      <div class="spec-grid">
        <div class="spec-item">
          <span class="spec-label">公网 IP</span>
          <div class="spec-val-row mono">
            <span class="spec-ip" @click="copy(serverAddress(s))" title="点击复制">{{ serverAddress(s) || "—" }}</span>
            <button v-if="serverAddress(s)" class="copy-btn" @click="copy(serverAddress(s))" title="复制 IP">⎘</button>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">系统与架构</span>
          <div class="spec-val" :title="s.os || '—'">{{ s.os || "—" }} <span class="tag-arch">{{ s.arch || "—" }}</span></div>
        </div>

        <div class="spec-item">
          <span class="spec-label">处理器规格</span>
          <div class="spec-val" :title="s.cpu_model || '—'">
            {{ s.cpu_cores ? `${s.cpu_cores} 核` : '—' }}
            <span v-if="s.cpu_model" class="sub-text">({{ s.cpu_model }})</span>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">物理内存总量</span>
          <div class="spec-val mono">{{ s.mem_total ? fmtBytes(s.mem_total) : "—" }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">开机运行时间</span>
          <div class="spec-val">{{ fmtUptime(s.boot_time) }}</div>
        </div>

        <div class="spec-item">
          <span class="spec-label">Agent 版本</span>
          <div class="spec-val mono">
            <span class="agent-tag">v{{ s.agent_version || "—" }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- 4 大核心资源指标卡片 -->
    <div class="metric-kpis">
      <!-- CPU 卡片 -->
      <div class="kpi-box kpi-cpu">
        <RingGauge :val="cpu" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">CPU 使用率</div>
          <div class="kpi-main" :class="heat(cpu)">{{ cpu.toFixed(1) }}%</div>
          <div v-if="!isWindows(s)" class="kpi-sub mono" title="1 / 5 / 15 分钟平均负载">
            负载 {{ lm ? `${lm.load1.toFixed(2)} / ${lm.load5.toFixed(2)}` : "—" }}
          </div>
        </div>
      </div>

      <!-- 内存卡片 -->
      <div class="kpi-box kpi-memory">
        <RingGauge :val="mem" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">内存占用</div>
          <div class="kpi-main" :class="heat(mem)">{{ mem.toFixed(1) }}%</div>
          <div class="kpi-sub mono">
            {{ lm ? `${fmtBytes(lm.mem_used)} / ${fmtBytes(lm.mem_total)}` : "—" }}
          </div>
        </div>
      </div>

      <!-- 磁盘卡片 -->
      <div class="kpi-box kpi-storage">
        <RingGauge :val="disk" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">系统根盘</div>
          <div class="kpi-main" :class="heat(disk)">{{ disk.toFixed(1) }}%</div>
          <div class="kpi-sub mono">
            {{ rootDisk ? `${fmtBytes(rootDisk.used)} / ${fmtBytes(rootDisk.total)}` : "—" }}
          </div>
        </div>
        <div class="disk-io-stat" title="实时磁盘读写速率">
          <div class="kpi-name">实时 I/O 速率</div>
          <div class="kpi-disk-speed mono">
            <span class="io-read">读 {{ lm && lm.disk_read_bps !== undefined ? fmtBps(lm.disk_read_bps) : "—" }}</span>
            <span class="io-write">写 {{ lm && lm.disk_write_bps !== undefined ? fmtBps(lm.disk_write_bps) : "—" }}</span>
          </div>
          <div class="kpi-sub mono" title="累计磁盘读写总量">
            累计 读{{ lm && lm.disk_total_read !== undefined ? fmtBytes(lm.disk_total_read) : "—" }} 写{{ lm && lm.disk_total_write !== undefined ? fmtBytes(lm.disk_total_write) : "—" }}
          </div>
        </div>
      </div>

      <!-- 实时网络与累计卡片 -->
      <div class="kpi-box kpi-network">
        <div class="net-icon-wrap">
          <Activity class="net-icon" />
        </div>
        <div class="kpi-detail">
          <div class="kpi-name">实时网络速率</div>
          <div class="kpi-net-speed mono">
            <span class="rx">↓ {{ lm ? fmtBps(lm.net_rx_bps) : "—" }}</span>
            <span class="tx">↑ {{ lm ? fmtBps(lm.net_tx_bps) : "—" }}</span>
          </div>
          <div class="kpi-sub mono" title="累计网络流量">
            累计 ↓{{ lm ? fmtBytes(lm.net_total_rx) : "—" }} ↑{{ lm ? fmtBytes(lm.net_total_tx) : "—" }}
          </div>
        </div>
      </div>
    </div>

    <!-- 历史监控图表 -->
    <div class="card chart-card">
      <div class="chart-head">
        <div class="chart-title">
          <h3>性能趋势 <span class="chart-title-tag">LIVE METRICS</span></h3>
          <span class="muted">实时指标与历史波动 · 按时间范围切换</span>
        </div>
        <div class="chart-radios">
          <el-radio-group v-model="metricType" size="small" @change="draw">
            <el-radio-button label="cpu_mem">CPU 与内存</el-radio-button>
            <el-radio-button v-if="!isWindows(s)" label="load">系统平均负载</el-radio-button>
            <el-radio-button label="net">网络速率吞吐</el-radio-button>
            <el-radio-button label="disk_io">磁盘读写速率</el-radio-button>
          </el-radio-group>
          <el-radio-group v-model="range" size="small" style="margin-left:10px" @change="draw">
            <el-radio-button label="1h">1小时</el-radio-button>
            <el-radio-button label="6h">6小时</el-radio-button>
            <el-radio-button label="24h">24小时</el-radio-button>
            <el-radio-button label="7d">7天</el-radio-button>
          </el-radio-group>
        </div>
      </div>
      <div class="trend-legend" aria-label="性能趋势图例">
        <span v-for="item in trendLegend" :key="item.name" class="legend-pill">
          <i class="legend-line" :style="{ '--legend-color': item.color }"></i>{{ item.name }}
        </span>
      </div>
      <div ref="chart" class="performance-chart" role="img" :aria-label="'性能趋势：' + trendLegend.map(e => e.name).join('、')"></div>
    </div>

    <!-- 按小时累计的真实流量；不同于上方网络速率图 B/s -->
    <div class="card hourly-card">
      <div class="hourly-head">
        <div class="chart-title">
          <div class="hourly-heading"><span class="hourly-symbol">↗</span><h3>近 24 小时流量分布</h3><span class="chart-title-tag">RX / TX</span></div>
          <span class="muted">逐小时流量累计 · UTC 时区 · 不同于实时网络速率</span>
        </div>
        <div class="hourly-actions">
          <span class="hourly-period">过去 24 小时</span>
          <el-button size="small" :loading="hourlyLoading" @click="refreshHourly">刷新数据</el-button>
        </div>
      </div>
      <div class="hourly-stats">
        <div class="hourly-stat"><span class="hourly-stat-label"><i class="stat-dot rx-dot"></i>接收 RX</span><strong class="mono">{{ hourlyTotals.validHours ? fmtBytes(hourlyTotals.rx) : "—" }}</strong></div>
        <div class="hourly-stat"><span class="hourly-stat-label"><i class="stat-dot tx-dot"></i>发送 TX</span><strong class="mono">{{ hourlyTotals.validHours ? fmtBytes(hourlyTotals.tx) : "—" }}</strong></div>
        <div class="hourly-stat hourly-stat-muted"><span class="hourly-stat-label">有采样的小时</span><strong class="mono">{{ hourlyTotals.validHours }} <small>/ 24</small></strong></div>
      </div>
      <div class="hourly-graph-area" v-loading="hourlyLoading && !hourlyReport">
        <div v-show="hourlyHasData" ref="hourlyChart" class="hourly-chart" role="img" aria-label="最近24小时接收和发送流量面积图"></div>
        <div v-if="hourlyError" class="hourly-placeholder"><span>流量数据暂时无法读取</span><el-button link type="primary" @click="refreshHourly">重试</el-button></div>
        <div v-else-if="!hourlyHasData && !hourlyLoading" class="hourly-placeholder">这段时间暂无可用的流量采样数据</div>
      </div>
      <div class="hourly-note"><span>数据基于 Agent 累计流量计数器，按采样结束小时归属</span><span>未采样的时段不视作零流量</span></div>
    </div>

    <!-- 下半区：磁盘挂载分布 + 服务/进程 -->
    <div class="detail-two-col">
      <!-- 磁盘挂载列表 -->
      <div class="card sub-card">
        <div class="card-title-bar">
          <h3>磁盘挂载点</h3>
          <span class="muted">{{ (lm?.disks ?? []).length }} 个挂载分区</span>
        </div>
        <el-table :data="lm?.disks ?? []" size="small" v-loading="loading">
          <el-table-column prop="path" label="挂载路径" min-width="100" />
          <el-table-column label="已用 / 总量" min-width="120">
            <template #default="{ row }">
              <span class="mono">{{ fmtBytes(row.used) }} / {{ fmtBytes(row.total) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="使用率" width="130">
            <template #default="{ row }">
              <div class="disk-bar-wrap">
                <span class="disk-val mono" :class="heat(row.usage)">{{ row.usage.toFixed(0) }}%</span>
                <div class="m-bar-bg">
                  <div class="m-bar-fill" :class="heat(row.usage)" :style="{ width: Math.min(row.usage, 100) + '%' }"></div>
                </div>
              </div>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-if="!loading && !(lm?.disks ?? []).length" description="暂无磁盘数据" />
      </div>

      <!-- 服务状态与进程切换卡 -->
      <div class="card sub-card">
        <div class="card-title-bar">
          <div class="tab-switch">
            <button class="switch-btn" :class="{ on: activeTab === 'svc' }" @click="activeTab = 'svc'">
              服务状态 ({{ svcRows.length }})
            </button>
            <button class="switch-btn" :class="{ on: activeTab === 'proc' }" @click="activeTab = 'proc'">
              进程 Top ({{ (lm?.procs ?? []).length }})
            </button>
          </div>
        </div>

        <!-- 服务状态列表 -->
        <div v-show="activeTab === 'svc'">
          <el-table :data="svcRows" size="small" v-loading="loading">
            <el-table-column prop="name" label="服务名称" min-width="120" />
            <el-table-column label="运行状态" width="90">
              <template #default="{ row }">
                <span class="st" :class="row.ok ? 'ok' : 'bad'">{{ row.status }}</span>
              </template>
            </el-table-column>
            <el-table-column v-if="!isWindows(s) || s?.capabilities?.['service_control.windows.v1']" label="操作" width="150" align="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'restart')">重启</el-button>
                <el-button v-if="!row.ok" link type="success" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'start')">启动</el-button>
                <el-button v-if="row.ok" link type="danger" size="small" :loading="svcBusy === row.name" @click="controlSvc(row.name, 'stop')">停止</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !svcRows.length" description="暂无服务上报数据" />
        </div>

        <!-- 进程 Top 列表 -->
        <div v-show="activeTab === 'proc'">
          <el-table :data="lm?.procs ?? []" size="small" v-loading="loading">
            <el-table-column prop="pid" label="PID" width="70" />
            <el-table-column prop="name" label="进程名" min-width="120" show-overflow-tooltip />
            <el-table-column label="CPU" width="75">
              <template #default="{ row }"><span class="mono">{{ row.cpu.toFixed(1) }}%</span></template>
            </el-table-column>
            <el-table-column label="内存" width="75">
              <template #default="{ row }"><span class="mono">{{ row.mem.toFixed(1) }}%</span></template>
            </el-table-column>
            <el-table-column v-if="!isWindows(s)" label="操作" width="65" align="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" @click="killProc(row)">结束</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !(lm?.procs ?? []).length" description="暂无进程数据" />
        </div>
      </div>
    </div>
  </div>

  <div v-else-if="error" class="card"><el-empty description="加载失败，请刷新重试" /></div>
  <div v-else class="card"><el-empty description="正在读取服务器实时监控…" /></div>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Activity } from "lucide-vue-next";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import * as echarts from "echarts/core";
import { api, copyText, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type MetricRow } from "../api";
import { useServer } from "../composables/useServers";
import { usePolling } from "../composables/usePolling";
import { useECharts } from "../composables/useECharts";
import { useTheme } from "../composables/useTheme";
import { createRequestEpoch } from "../utils/requestEpoch";
import { makeHourlySeries, type HourlyTrafficReport } from "../utils/hourlyTraffic";
import { runExecAndWait } from "../utils/installScripts";
import { isWindows } from "../utils/nodePlatform";
import { serverAddress } from "../utils/serverAddress";
import RingGauge from "../components/RingGauge.vue";

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);

const route = useRoute();
const { theme } = useTheme();
// 图表系列色固定（两套主题均保持高对比）；轴/网格/tooltip 颜色按主题读取 CSS 变量。
const chartPalette = {
  cpu: "#6366f1", mem: "#10b981", warn: "#f59e0b",
  net: "#06b6d4", rxDot: "#6366f1", txDot: "#10b981"
};
function cssVar(name: string, fallback: string) {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return v || fallback;
}
/** 每次绘制读取一次主题色，确保切换主题后重绘立即生效。 */
function chartColors() {
  const dark = theme.value === "dark";
  return {
    dark,
    text: cssVar("--ink-3", dark ? "#cbd5e1" : "#64748b"),
    label: cssVar("--ink-2", dark ? "#e2e8f0" : "#1e293b"),
    line: cssVar("--border", dark ? "#1e293b" : "#dce5f1"),
    split: dark ? cssVar("--border", "#1e293b") : "rgba(143,160,186,.17)",
    tipBg: cssVar("--surface", dark ? "#131b2e" : "#ffffff"),
    tipBorder: cssVar("--border", dark ? "#1e293b" : "#e2e8f0")
  };
}
/** 趋势图与流量图共用的轴/网格/tooltip 主题片段。 */
function chartBase(c: ReturnType<typeof chartColors>) {
  return {
    tooltip: {
      backgroundColor: c.tipBg,
      borderColor: c.tipBorder,
      borderWidth: 1,
      textStyle: { color: c.label }
    },
    xAxis: {
      axisLine: { lineStyle: { color: c.line } },
      axisTick: { show: false },
      axisLabel: { color: c.text, fontSize: 11 }
    },
    yAxis: {
      axisLine: { show: false },
      axisTick: { show: false },
      axisLabel: { color: c.text, fontSize: 11 },
      splitLine: { lineStyle: { color: c.split } }
    }
  };
}
const { server: s, reload, error } = useServer(() => route.params.id as string);
const loading = ref(true);

const activeTab = ref<"svc" | "proc">("svc");
const chart = ref<HTMLElement>();

const trendApi = useECharts(chart);
const range = ref("24h");
const metricType = ref<"cpu_mem" | "load" | "net" | "disk_io">("cpu_mem");
// DOM legends avoid Canvas text rendering bugs caused by CSS var() strings.
const trendLegend = computed(() => ({
  cpu_mem: [{ name: "CPU 使用率", color: chartPalette.cpu }, { name: "内存占用", color: chartPalette.mem }],
  load: [{ name: "1分钟负载", color: chartPalette.cpu }, { name: "5分钟负载", color: chartPalette.warn }, { name: "15分钟负载", color: chartPalette.mem }],
  net: [{ name: "接收 RX", color: chartPalette.cpu }, { name: "发送 TX", color: chartPalette.mem }],
  disk_io: [{ name: "磁盘读取", color: chartPalette.net }, { name: "磁盘写入", color: chartPalette.warn }]
})[metricType.value]);
const hourlyChart = ref<HTMLElement>();
const hourlyApi = useECharts(hourlyChart);
const hourlyReport = ref<HourlyTrafficReport | null>(null);
const hourlyLoading = ref(false);
const hourlyError = ref(false);
const hourlyTotals = computed(() => makeHourlySeries(hourlyReport.value).totals);
const hourlyHasData = computed(() => hourlyTotals.value.validHours > 0);
const hourlyEpoch = createRequestEpoch();
let hourlyAbort: AbortController | null = null;
// service-control / kill 后的延迟刷新定时器（卸载时必须清理）
const pendingTimers = new Set<number>();
function scheduleReload(delay: number) {
  const id = window.setTimeout(() => {
    pendingTimers.delete(id);
    reload();
  }, delay);
  pendingTimers.add(id);
}

const lm = computed(() => s.value?.last_metrics);
const cpu = computed(() => lm.value?.cpu_usage ?? 0);
const mem = computed(() => (s.value ? memPct(s.value) : 0));

function pseudoFS(fs: string) {
  return ["squashfs", "tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "fuse.snapfuse"].includes(fs);
}

const rootDisk = computed(() => {
  const ds = (lm.value?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  return ds.find((d) => d.path === "/") || ds[0] || null;
});

const disk = computed(() => {
  if (rootDisk.value) return rootDisk.value.usage;
  const ds = (lm.value?.disks ?? []).filter((d) => !pseudoFS(d.fstype));
  if (!ds.length) return 0;
  return Math.max(...ds.map((d) => d.usage));
});

const svcRows = computed(() =>
  Object.entries(lm.value?.services ?? {}).map(([name, status]) => ({
    name,
    status,
    ok: status === "active" || status === "running"
  }))
);

function heat(n: number) {
  return n >= 90 ? "hot" : n >= 75 ? "warm" : "";
}

async function copy(text: string) {
  if (!text) return;
  await copyText(text);
  ElMessage.success("已复制到剪贴板");
}

async function load() {
  loading.value = true;
  await reload();
  loading.value = false;
}

const svcBusy = ref("");
async function controlSvc(name: string, act: "start" | "stop" | "restart") {
  const serverId = route.params.id as string;
  const actNames = { start: "启动", stop: "停止", restart: "重启" };
  try {
    await ElMessageBox.confirm(`确定${actNames[act]}服务 ${name}？`, `${actNames[act]}服务`, {
      type: act === "stop" ? "warning" : "info",
      confirmButtonText: "确定",
      cancelButtonText: "取消"
    });
  } catch {
    return;
  }
  if (route.params.id !== serverId || s.value?.id !== serverId) {
    ElMessage.warning("服务器已切换，取消服务操作");
    return;
  }
  svcBusy.value = name;
  try {
    if (isWindows(s.value)) {
      const { data } = await api.post(`/servers/${encodeURIComponent(serverId)}/service-control`, { name, action: act, confirm: true });
      if (data?.status !== "accepted") throw new Error("服务操作未获确认，请检查服务状态");
      ElMessage.success(`已向 Windows 提交${actNames[act]}请求，请稍后查看服务状态`);
      scheduleReload(3000);
      return;
    }
    const res = await runExecAndWait(serverId, `systemctl ${act} ${name}`);
    if (res.ok) {
      ElMessage.success(`服务 ${name} 已执行${actNames[act]}`);
      scheduleReload(1200);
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
  const serverId = route.params.id as string;
  try {
    await ElMessageBox.confirm(`结束进程 ${row.name} (PID: ${row.pid})？强制结束可能导致未保存数据丢失。`, "结束进程", {
      type: "warning",
      confirmButtonText: "结束进程",
      cancelButtonText: "取消"
    });
  } catch {
    return;
  }
  if (route.params.id !== serverId || s.value?.id !== serverId) {
    ElMessage.warning("服务器已切换，取消结束进程");
    return;
  }
  try {
    const res = await runExecAndWait(serverId, `kill -9 ${row.pid}`);
    if (res.ok) {
      ElMessage.success(`已向进程 ${row.pid} 发送 SIGKILL`);
      scheduleReload(1200);
    } else {
      ElMessage.error(`结束失败: ${res.output}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  }
}

async function draw() {
  if (!s.value || document.hidden) return;
  const trend = trendApi.ensure();
  if (!trend) return;
  try {
    const serverID = s.value.id;
    const selectedRange = range.value;
    const selectedMetric = metricType.value;
    const m = await api.get(`/servers/${encodeURIComponent(serverID)}/metrics`, { params: { range: selectedRange } });
    if (s.value?.id !== serverID || selectedRange !== range.value || selectedMetric !== metricType.value) return;
    const rows = (m.data.items ?? []) as MetricRow[];
    const xData = rows.map((r) => fmtAxis(r.created_at));
    const c = chartColors();

    if (metricType.value === "cpu_mem") {
      trend.setOption({
        tooltip: { ...chartBase(c).tooltip, trigger: "axis" },
        legend: { show: false },
        grid: { left: 48, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { type: "value", max: 100, ...chartBase(c).yAxis },
        series: [
          {
            name: "CPU 使用率%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.cpu_usage.toFixed(1)),
            lineStyle: { color: chartPalette.cpu, width: 2 },
            areaStyle: { color: "rgba(99, 102, 241, 0.12)" }
          },
          {
            name: "内存占用%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.memory_usage.toFixed(1)),
            lineStyle: { color: chartPalette.mem, width: 2 },
            areaStyle: { color: "rgba(16, 185, 129, 0.08)" }
          }
        ]
      }, true);
    } else if (metricType.value === "load") {
      trend.setOption({
        tooltip: { ...chartBase(c).tooltip, trigger: "axis" },
        legend: { show: false },
        grid: { left: 48, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { type: "value", ...chartBase(c).yAxis },
        series: [
          { name: "1分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load1 || 0).toFixed(2)), lineStyle: { color: chartPalette.cpu, width: 2 } },
          { name: "5分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load5 || 0).toFixed(2)), lineStyle: { color: chartPalette.warn, width: 2 } },
          { name: "15分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load15 || 0).toFixed(2)), lineStyle: { color: chartPalette.mem, width: 2 } }
        ]
      }, true);
    } else if (metricType.value === "net") {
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
      trend.setOption({
        tooltip: {
          ...chartBase(c).tooltip,
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { show: false },
        grid: { left: 56, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { ...chartBase(c).yAxis, type: "value", axisLabel: { ...chartBase(c).yAxis.axisLabel, formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          { name: "下行 Rx", type: "line", smooth: true, showSymbol: false, data: rxRates, lineStyle: { color: chartPalette.cpu, width: 2 }, areaStyle: { color: "rgba(99, 102, 241, 0.12)" } },
          { name: "上行 Tx", type: "line", smooth: true, showSymbol: false, data: txRates, lineStyle: { color: chartPalette.mem, width: 2 }, areaStyle: { color: "rgba(16, 185, 129, 0.08)" } }
        ]
      }, true);
    } else if (metricType.value === "disk_io") {
      const readRates: number[] = [];
      const writeRates: number[] = [];
      for (let i = 0; i < rows.length; i++) {
        const curr = rows[i];
        const prev = rows[i - 1];
        if (i === 0 || !curr || !prev) {
          readRates.push(0);
          writeRates.push(0);
          continue;
        }
        const dt = (new Date(curr.created_at).getTime() - new Date(prev.created_at).getTime()) / 1000;
        const curRead = curr.disk_read ?? 0;
        const prevRead = prev.disk_read ?? 0;
        const curWrite = curr.disk_write ?? 0;
        const prevWrite = prev.disk_write ?? 0;
        // 兼容历史老数据（原记录中 disk_read/write 为 0）以及计数器重置
        const readRate = (dt > 0 && prevRead > 0 && curRead >= prevRead) ? Math.round((curRead - prevRead) / dt) : 0;
        const writeRate = (dt > 0 && prevWrite > 0 && curWrite >= prevWrite) ? Math.round((curWrite - prevWrite) / dt) : 0;
        readRates.push(readRate);
        writeRates.push(writeRate);
      }
      trend.setOption({
        tooltip: {
          ...chartBase(c).tooltip,
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { show: false },
        grid: { left: 56, right: 16, top: 12, bottom: 30, containLabel: true },
        xAxis: { type: "category", data: xData, ...chartBase(c).xAxis },
        yAxis: { ...chartBase(c).yAxis, type: "value", axisLabel: { ...chartBase(c).yAxis.axisLabel, formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          {
            name: "磁盘读取",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: readRates,
            lineStyle: { color: chartPalette.net, width: 2 },
            areaStyle: { color: "rgba(6, 182, 212, 0.12)" }
          },
          {
            name: "磁盘写入",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: writeRates,
            lineStyle: { color: chartPalette.warn, width: 2 },
            areaStyle: { color: "rgba(245, 158, 11, 0.08)" }
          }
        ]
      }, true);
    }
  } catch {
    /* 指标接口偶发失败不应中断 */
  }
}

function drawHourly() {
  if (!hourlyChart.value || !hourlyHasData.value || document.hidden) return;
  const series = makeHourlySeries(hourlyReport.value);
  const hourlyChartInstance = hourlyApi.ensure();
  if (!hourlyChartInstance) return;
  const c = chartColors();
  hourlyChartInstance.setOption({
    animationDuration: 400,
    color: [chartPalette.rxDot, chartPalette.txDot],
    tooltip: {
      ...chartBase(c).tooltip,
      trigger: "axis",
      axisPointer: { type: "line", lineStyle: { color: c.text } },
      valueFormatter: (v: unknown) => v === null || v === undefined ? "暂无采样" : fmtBytes(Number(v))
    },
    legend: { show: false },
    grid: { left: 18, right: 20, top: 18, bottom: 16, containLabel: true },
    xAxis: {
      type: "category", boundaryGap: false, data: series.labels,
      axisLine: { lineStyle: { color: c.line } },
      axisTick: { show: false },
      axisLabel: { color: c.text, interval: 3, fontSize: 11, margin: 14 }
    },
    yAxis: {
      type: "value", min: 0, splitNumber: 4,
      axisLine: { show: false }, axisTick: { show: false },
      splitLine: { lineStyle: { color: c.split } },
      axisLabel: { color: c.text, formatter: (v: number) => fmtBytes(v) }
    },
    series: [
      {
        name: "接收 RX", type: "line", smooth: 0.32, showSymbol: true, symbolSize: 5,
        connectNulls: false, data: series.rx, lineStyle: { width: 2.5 },
        itemStyle: { color: chartPalette.rxDot },
        areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: "rgba(99,102,241,.25)" },
          { offset: 1, color: "rgba(99,102,241,.015)" }
        ]) }
      },
      {
        name: "发送 TX", type: "line", smooth: 0.32, showSymbol: true, symbolSize: 5,
        connectNulls: false, data: series.tx, lineStyle: { width: 2.5 },
        itemStyle: { color: chartPalette.txDot },
        areaStyle: { color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: "rgba(16,185,129,.20)" },
          { offset: 1, color: "rgba(16,185,129,.01)" }
        ]) }
      }
    ]
  }, true);
  hourlyChartInstance.resize();
}

async function loadHourly(id: string) {
  if (document.hidden || !id) return;
  hourlyAbort?.abort();
  hourlyAbort = new AbortController();
  const signal = hourlyAbort.signal;
  const request = hourlyEpoch.issue();
  hourlyLoading.value = true;
  hourlyError.value = false;
  try {
    const { data } = await api.get<HourlyTrafficReport>(`/servers/${encodeURIComponent(id)}/traffic/hourly`, {
      params: { hours: 24 }, timeout: 15000, signal
    });
    if (!hourlyEpoch.isCurrent(request) || s.value?.id !== id || signal.aborted) return;
    hourlyReport.value = data;
    await nextTick();
    drawHourly();
  } catch {
    if (!hourlyEpoch.isCurrent(request) || signal.aborted) return;
    hourlyError.value = true;
  } finally {
    if (hourlyEpoch.isCurrent(request)) hourlyLoading.value = false;
  }
}

function refreshHourly() {
  if (s.value) void loadHourly(s.value.id);
}

// 主题切换后无需刷新页面：复用已加载的数据立即重绘两张趋势图表。
watch(theme, () => {
  void draw();
  drawHourly();
});

// 切换服务器必须刷新 BOTH charts; the former chart only drew on
// the first mount and could keep displaying the previous server's history.
watch(() => s.value?.id, async (id) => {
  const request = hourlyEpoch.issue();
  hourlyAbort?.abort();
  hourlyReport.value = null;
  hourlyError.value = false;
  // 切机时清空旧图表，避免上一台的数据残留到新图表。
  hourlyApi.setOption({ series: [] }, true);
  trendApi.setOption({ series: [] }, true);
  if (!id) return;
  await nextTick();
  if (!hourlyEpoch.isCurrent(request) || s.value?.id !== id) return;
  void draw();
  void loadHourly(id);
});

// 15s 实时指标刷新 + 120s 历史图表刷新。usePolling 自带可见性暂停与卸载清理。
usePolling(load, 15000);
usePolling(() => {
  void draw();
  refreshHourly();
}, 120000);

// 卸载时：中止在途流量请求、清理延迟刷新定时器（ECharts 由 useECharts 自动释放）。
onUnmounted(() => {
  hourlyEpoch.invalidate();
  hourlyAbort?.abort();
  for (const id of pendingTimers) window.clearTimeout(id);
  pendingTimers.clear();
});
</script>

<style scoped>
.detail-container { display: flex; flex-direction: column; gap: 18px; }
/* Compact, responsive and deliberately blur-free for smooth painting. */
.detail-intro {
  display: flex; align-items: center; justify-content: space-between; gap: 18px;
  padding: 21px 25px; border-radius: 16px;
  background: linear-gradient(110deg, var(--surface) 0%, var(--surface) 60%, var(--brand-bg) 100%);
  border: 1px solid var(--card-border);
  box-shadow: 0 10px 28px -24px color-mix(in srgb, var(--ink) 22%, transparent);
}
.detail-eyebrow { font-size: 10px; letter-spacing: .17em; font-weight: 750; color: var(--brand); margin-bottom: 7px; }
.detail-intro h2 { margin: 0; font-size: 22px; font-weight: 760; color: var(--ink); letter-spacing: -.035em; }
.detail-intro h2 span { font-size: 12px; font-weight: 450; color: var(--ink-3); letter-spacing: 0; margin-left: 12px; }
.detail-intro-state { display: flex; align-items: center; gap: 12px; white-space: nowrap; }
.live-indicator { display: inline-flex; align-items: center; gap: 7px; padding: 7px 11px; border-radius: 99px; font-size: 12px; font-weight: 700; background: var(--ok-bg); color: var(--ok); }
.live-indicator.offline { background: var(--bad-bg); color: var(--bad); }
.live-dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; box-shadow: 0 0 0 3px color-mix(in srgb, currentColor 18%, transparent); }
.intro-refresh { color: var(--ink-3); font-size: 11px; }


/* 主机规格条卡 */
.host-spec-card { padding: 19px 24px; border-radius: 15px; }
.spec-grid { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 18px; }
.spec-item { display: flex; flex-direction: column; min-width: 0; gap: 5px; }
.spec-item:not(:first-child) { border-left: 1px solid var(--card-border); padding-left: 16px; }
.spec-label {
  font-size: 11px;
  color: var(--ink-3);
  font-weight: 500;
  margin-bottom: 2px;
}
.spec-val-row {
  display: flex;
  align-items: center;
  gap: 4px;
}
.spec-ip {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  cursor: copy;
}
.spec-ip:hover { color: var(--brand); }
.copy-btn {
  background: none;
  border: none;
  color: var(--ink-3);
  cursor: pointer;
  padding: 0 2px;
  font-size: 12px;
}
.copy-btn:hover { color: var(--brand); }
.spec-val {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tag-arch {
  font-size: 11px;
  background: var(--hover);
  color: var(--ink-2);
  padding: 1px 5px;
  border-radius: 4px;
  font-weight: 500;
  margin-left: 4px;
}
.sub-text {
  font-size: 11px;
  font-weight: 400;
  color: var(--ink-3);
  margin-left: 2px;
}
.agent-tag {
  background: var(--brand-bg);
  color: var(--brand);
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 4px;
  font-weight: 600;
}

/* 4 大核心 KPI 卡片 */
.metric-kpis { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
.kpi-box {
  --kpi-accent: var(--brand);
  position: relative; overflow: hidden;
  background: var(--surface); border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 16px; padding: 20px 19px; min-height: 135px;
  display: flex; align-items: center; gap: 15px;
  transition: border-color .18s ease, box-shadow .18s ease, transform .18s ease;
}
.kpi-box::before { content: ""; position: absolute; top: 0; inset-inline: 18px; height: 3px; border-radius: 0 0 5px 5px; background: var(--kpi-accent); opacity: .85; }
.kpi-cpu { --kpi-accent: var(--brand); }
.kpi-memory { --kpi-accent: var(--ok); }
.kpi-storage { --kpi-accent: var(--warn); }
.kpi-network { --kpi-accent: var(--info); }
.kpi-memory :deep(.gauge-bar.ok) { stroke: var(--ok); }
.kpi-storage :deep(.gauge-bar.ok) { stroke: var(--warn); }
.kpi-network .net-icon-wrap { color: var(--info); background: var(--info-bg); }
.kpi-box:hover { transform: translateY(-2px); border-color: color-mix(in srgb, var(--brand) 40%, transparent); box-shadow: var(--card-shadow-hover); }
.kpi-detail {
  flex: 1;
  min-width: 0;
}
.kpi-name {
  font-size: 12px;
  color: var(--ink-3);
  font-weight: 500;
}
.kpi-main {
  font-size: 25px;
  font-weight: 770;
  color: var(--ink);
  font-variant-numeric: tabular-nums;
  margin: 2px 0;
}
.kpi-main.warm { color: var(--warn); }
.kpi-main.hot { color: var(--bad); }
.kpi-sub {
  font-size: 11px;
  color: var(--ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.net-icon-wrap {
  width: 54px;
  height: 54px;
  border-radius: 50%;
  background: var(--info-bg);
  color: var(--brand);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.net-icon { width: 24px; height: 24px; }
.kpi-net-speed {
  display: flex;
  flex-direction: column;
  font-size: 13px;
  font-weight: 700;
  margin: 2px 0;
}
.kpi-net-speed .rx { color: var(--info); }
.kpi-net-speed .tx { color: var(--ok); }

.disk-io-stat {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  border-left: 1px solid var(--border);
  padding-left: 13px;
  flex-shrink: 0;
}
.kpi-disk-speed {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 12.5px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  margin: 3px 0;
}
.kpi-disk-speed .io-read { color: var(--info); }
.kpi-disk-speed .io-write { color: var(--warn); }

/* 趋势图卡片 */
.chart-card { padding: 22px 25px 16px; border-radius: 16px; }
.chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
  flex-wrap: wrap;
  gap: 8px;
}
.chart-title h3 { margin: 0; font-size: 16px; font-weight: 750; color: var(--ink); letter-spacing: -.02em; }
.chart-title-tag { vertical-align: 2px; display: inline-flex; margin-left: 6px; padding: 4px 6px; border-radius: 5px; background: var(--brand-bg); color: var(--brand); font-size: 9px; letter-spacing: .08em; font-weight: 800; }
.chart-title .muted {
  font-size: 11px;
}
.chart-radios { display: flex; align-items: center; flex-wrap: wrap; gap: 9px; }
.chart-radios :deep(.el-radio-group) { display: inline-flex; flex-wrap: wrap; gap: 2px; padding: 3px; border-radius: 9px; background: var(--hover); }
.chart-radios :deep(.el-radio-button__inner) { background: transparent; border: 0; border-radius: 6px !important; box-shadow: none !important; padding: 7px 10px; color: var(--ink-2); font-weight: 550; }
.chart-radios :deep(.el-radio-button__original-radio:checked + .el-radio-button__inner) { background: var(--surface); color: var(--brand); box-shadow: var(--card-shadow) !important; }
.trend-legend { display: flex; flex-wrap: wrap; justify-content: center; gap: 9px; min-height: 25px; margin: 4px 0 6px; }
.legend-pill { display: inline-flex; align-items: center; gap: 7px; font-size: 11px; font-weight: 600; color: var(--ink-2); padding: 5px 9px; border: 1px solid var(--card-border); border-radius: 99px; background: var(--surface); }
.legend-line { width: 17px; height: 3px; border-radius: 3px; background: var(--legend-color); position: relative; }
.legend-line::after { content: ""; width: 6px; height: 6px; border: 2px solid var(--legend-color); background: var(--surface); border-radius: 100%; position: absolute; left: 5px; top: -3.5px; }
.performance-chart { height: 270px; width: 100%; }

/* The hourly traffic chart is cumulative bytes per UTC hour (not B/s). */
.hourly-card { padding: 23px 25px 17px; border-radius: 16px; }
.hourly-head { display: flex; align-items: center; justify-content: space-between; gap: 16px; margin-bottom: 18px; flex-wrap: wrap; }
.hourly-heading { display: flex; align-items: center; gap: 10px; margin-bottom: 6px; }
.hourly-heading .chart-title-tag { margin-left: 0; }
.hourly-symbol { display: inline-flex; align-items: center; justify-content: center; width: 28px; height: 28px; border-radius: 9px; background: var(--brand-bg); color: var(--brand); font-size: 18px; font-weight: 700; }
.hourly-actions { display: inline-flex; align-items: center; gap: 12px; }
.hourly-period { font-size: 11px; font-weight: 650; padding: 7px 10px; color: var(--ink-2); background: var(--hover); border-radius: 8px; white-space: nowrap; }
.hourly-stats { display: flex; flex-wrap: wrap; gap: 10px; }
.hourly-stat { flex: 0 1 195px; min-width: 150px; display: flex; flex-direction: column; gap: 6px; border: 1px solid var(--card-border); border-radius: 11px; background: var(--surface); padding: 12px 15px; }
.hourly-stat-label { display: inline-flex; align-items: center; gap: 7px; font-size: 11px; color: var(--ink-3); }
.hourly-stat strong { font-size: 21px; font-weight: 770; color: var(--ink); letter-spacing: -.03em; line-height: 1.2; }
.hourly-stat strong small { font-size: 12px; font-weight: 500; color: var(--ink-3); }
.hourly-stat-muted { flex: 0 1 165px; }
.stat-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; }
.rx-dot { background: var(--brand); box-shadow: 0 0 0 3px color-mix(in srgb, var(--brand) 18%, transparent); }
.tx-dot { background: var(--ok); box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 18%, transparent); }
.hourly-graph-area { position: relative; min-height: 295px; margin-top: 12px; }
.hourly-chart { height: 295px; width: 100%; }
.hourly-placeholder { min-height: 295px; display: flex; flex-direction: column; gap: 12px; justify-content: center; align-items: center; color: var(--ink-3); font-size: 13px; }
.hourly-note { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding-top: 14px; margin-top: 2px; border-top: 1px solid var(--card-border); color: var(--ink-3); font-size: 11px; }
/* 磁盘与服务/进程二分栏 */
.detail-two-col { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; align-items: start; }
.sub-card { padding: 21px 22px; min-height: 205px; border-radius: 16px; }
.card-title-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.card-title-bar h3 {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.disk-bar-wrap {
  display: flex;
  align-items: center;
  gap: 6px;
}
.disk-val {
  width: 32px;
  font-size: 12px;
  font-weight: 600;
}
.disk-val.warm { color: var(--warn); }
.disk-val.hot { color: var(--bad); }
.m-bar-bg {
  flex: 1;
  height: 6px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
}
.m-bar-fill {
  height: 100%;
  border-radius: 99px;
  background: var(--brand);
}
.m-bar-fill.warm { background: var(--warn); }
.m-bar-fill.hot { background: var(--bad); }

/* Tab 切换按纽 */
.tab-switch {
  display: flex;
  gap: 4px;
  background: var(--hover);
  padding: 2px;
  border-radius: 8px;
}
.switch-btn {
  background: transparent;
  border: none;
  font-size: 12px;
  color: var(--ink-3);
  padding: 4px 10px;
  border-radius: 6px;
  cursor: pointer;
  font-weight: 500;
  transition: background-color .15s ease, color .15s ease;
}
.switch-btn:hover { color: var(--ink); }
.switch-btn.on {
  background: var(--surface);
  color: var(--brand);
  font-weight: 600;
  box-shadow: var(--card-shadow);
}

/* 响应式适配 */
@media (max-width: 1240px) {
  .metric-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .spec-item:nth-child(4) { border-left: 0; padding-left: 0; }
}
@media (max-width: 1100px) {
  .spec-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; }
  .spec-item:nth-child(4) { border-left: 0; padding-left: 0; }
  .detail-two-col { grid-template-columns: 1fr; }
}
@media (max-width: 700px) {
  .detail-container { gap: 12px; }
  .detail-intro { padding: 17px; flex-direction: column; align-items: flex-start; }
  .detail-intro h2 { font-size: 19px; }
  .detail-intro h2 span { display: block; margin: 6px 0 0; }
  .detail-intro-state { flex-wrap: wrap; white-space: normal; }
  .host-spec-card { padding: 17px; }
  .spec-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .spec-item { border-left: 0 !important; padding-left: 0 !important; }
  .spec-item:nth-child(even) { border-left: 1px solid var(--card-border) !important; padding-left: 12px !important; }
  .metric-kpis { grid-template-columns: 1fr; gap: 10px; }
  .kpi-box { min-height: 111px; }
  .chart-card, .hourly-card, .sub-card { padding: 17px; }
  .chart-head, .hourly-head { flex-direction: column; align-items: stretch; }
  .chart-radios { flex-direction: column; align-items: stretch; gap: 6px; }
  .chart-radios .el-radio-group { margin-left: 0 !important; }
  .hourly-stats { gap: 8px; }
  .hourly-stat { flex: 1 1 45%; min-width: 130px; }
  .hourly-stat strong { font-size: 18px; }
  .hourly-stat-muted { flex-basis: 100%; }
  .performance-chart { height: 250px; }
  .hourly-chart, .hourly-graph-area, .hourly-placeholder { min-height: 245px; height: 245px; }
}
@media (prefers-reduced-motion: reduce) {
  .kpi-box { transition: none; }
  .kpi-box:hover { transform: none; }
}
</style>
