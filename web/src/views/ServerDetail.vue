<template>
  <div v-if="s" class="detail-container">
    <!-- 主机硬件与系统规格画卷 -->
    <div class="card host-spec-card">
      <div class="spec-grid">
        <div class="spec-item">
          <span class="spec-label">公网 IPv4</span>
          <div class="spec-val-row mono">
            <span class="spec-ip" @click="copy(s.ipv4 || '')" title="点击复制">{{ s.ipv4 || "—" }}</span>
            <button v-if="s.ipv4" class="copy-btn" @click="copy(s.ipv4)" title="复制 IP">⎘</button>
          </div>
        </div>

        <div class="spec-item">
          <span class="spec-label">系统与架构</span>
          <div class="spec-val" :title="s.os || '—'">{{ s.os || "Linux" }} <span class="tag-arch">{{ s.arch || "amd64" }}</span></div>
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
      <div class="kpi-box">
        <RingGauge :val="cpu" :size="64" :stroke-width="6" />
        <div class="kpi-detail">
          <div class="kpi-name">CPU 使用率</div>
          <div class="kpi-main" :class="heat(cpu)">{{ cpu.toFixed(1) }}%</div>
          <div class="kpi-sub mono" title="1 / 5 / 15 分钟平均负载">
            负载 {{ lm ? `${lm.load1.toFixed(2)} / ${lm.load5.toFixed(2)}` : "—" }}
          </div>
        </div>
      </div>

      <!-- 内存卡片 -->
      <div class="kpi-box">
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
      <div class="kpi-box">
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
      <div class="kpi-box">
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
          <h3>性能趋势图</h3>
          <span class="muted">实时指标与历史波动监测</span>
        </div>
        <div class="chart-radios">
          <el-radio-group v-model="metricType" size="small" @change="draw">
            <el-radio-button label="cpu_mem">CPU 与内存</el-radio-button>
            <el-radio-button label="load">系统平均负载</el-radio-button>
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
      <div ref="chart" style="height:250px; width:100%"></div>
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
            <el-table-column label="操作" width="150" align="right">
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
            <el-table-column label="操作" width="65" align="right">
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
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Activity } from "lucide-vue-next";
import "echarts/theme/v5";
import * as echarts from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, copyText, errMsg, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type MetricRow, type Server } from "../api";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
import RingGauge from "../components/RingGauge.vue";

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);

const route = useRoute();
const { server: s, reload, error } = useServer(() => route.params.id as string);
const loading = ref(true);

const activeTab = ref<"svc" | "proc">("svc");
const chart = ref<HTMLDivElement>();
const range = ref("24h");
const metricType = ref<"cpu_mem" | "load" | "net" | "disk_io">("cpu_mem");
let ch: echarts.ECharts | null = null;
let liveTimer = 0;
let chartTimer = 0;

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
  } catch {
    return;
  }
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
        tooltip: { trigger: "axis" },
        legend: { textStyle: { color: "var(--ink-2)" } },
        grid: { left: 44, right: 14, top: 32, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value", max: 100 },
        series: [
          {
            name: "CPU 使用率%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.cpu_usage.toFixed(1)),
            lineStyle: { color: "#4f46e5", width: 2 },
            areaStyle: { color: "rgba(79, 70, 229, 0.12)" }
          },
          {
            name: "内存占用%",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: rows.map((r) => +r.memory_usage.toFixed(1)),
            lineStyle: { color: "#10b981", width: 2 },
            areaStyle: { color: "rgba(16, 185, 129, 0.08)" }
          }
        ]
      }, true);
    } else if (metricType.value === "load") {
      ch.setOption({
        tooltip: { trigger: "axis" },
        legend: { textStyle: { color: "var(--ink-2)" } },
        grid: { left: 44, right: 14, top: 32, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value" },
        series: [
          { name: "1分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load1 || 0).toFixed(2)), lineStyle: { color: "#4f46e5", width: 2 } },
          { name: "5分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load5 || 0).toFixed(2)), lineStyle: { color: "#f59e0b", width: 2 } },
          { name: "15分钟负载", type: "line", smooth: true, showSymbol: false, data: rows.map((r) => +(r.load15 || 0).toFixed(2)), lineStyle: { color: "#10b981", width: 2 } }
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
      ch.setOption({
        tooltip: {
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { textStyle: { color: "var(--ink-2)" } },
        grid: { left: 56, right: 14, top: 32, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value", axisLabel: { formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          { name: "下行 Rx", type: "line", smooth: true, showSymbol: false, data: rxRates, lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "rgba(79, 70, 229, 0.12)" } },
          { name: "上行 Tx", type: "line", smooth: true, showSymbol: false, data: txRates, lineStyle: { color: "#10b981", width: 2 }, areaStyle: { color: "rgba(16, 185, 129, 0.08)" } }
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
      ch.setOption({
        tooltip: {
          trigger: "axis",
          valueFormatter: (v: unknown) => fmtBps(Number(v || 0))
        },
        legend: { textStyle: { color: "var(--ink-2)" } },
        grid: { left: 56, right: 14, top: 32, bottom: 24 },
        xAxis: { type: "category", data: xData },
        yAxis: { type: "value", axisLabel: { formatter: (v: number) => fmtBytes(v) + "/s" } },
        series: [
          {
            name: "磁盘读取",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: readRates,
            lineStyle: { color: "#06b6d4", width: 2 },
            areaStyle: { color: "rgba(6, 182, 212, 0.12)" }
          },
          {
            name: "磁盘写入",
            type: "line",
            smooth: true,
            showSymbol: false,
            data: writeRates,
            lineStyle: { color: "#f59e0b", width: 2 },
            areaStyle: { color: "rgba(245, 158, 11, 0.08)" }
          }
        ]
      }, true);
    }
  } catch {
    /* 指标接口偶发失败不应中断 */
  }
}

function onResize() {
  ch?.resize();
}

watch(s, async () => {
  if (!s.value || ch) return;
  await nextTick();
  if (chart.value) {
    ch = echarts.init(chart.value, "v5");
    resizeObs?.observe(chart.value);
    void draw();
  }
});

let resizeObs: ResizeObserver | null = null;
if (typeof ResizeObserver !== "undefined") {
  resizeObs = new ResizeObserver(() => ch?.resize());
}

onMounted(async () => {
  await load();
  await nextTick();
  if (chart.value) {
    ch = echarts.init(chart.value, "v5");
    resizeObs?.observe(chart.value);
  }
  await draw();
  liveTimer = window.setInterval(load, 15000);
  chartTimer = window.setInterval(draw, 60000);
  window.addEventListener("resize", onResize);
});

onUnmounted(() => {
  window.clearInterval(liveTimer);
  window.clearInterval(chartTimer);
  window.removeEventListener("resize", onResize);
  resizeObs?.disconnect();
  ch?.dispose();
});
</script>

<style scoped>
.detail-container { display: flex; flex-direction: column; gap: 14px; }

/* 主机规格条卡 */
.host-spec-card {
  padding: 14px 20px;
}
.spec-grid {
  display: grid;
  grid-template-columns: repeat(6, 1fr);
  gap: 16px;
}
.spec-item {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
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
.metric-kpis {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 14px;
}
.kpi-box {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 16px 18px;
  display: flex;
  align-items: center;
  gap: 14px;
  transition: all .2s ease;
}
.kpi-box:hover {
  transform: translateY(-1px);
  box-shadow: var(--card-shadow-hover);
}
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
  font-size: 22px;
  font-weight: 700;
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
.kpi-net-speed .rx { color: var(--brand); }
.kpi-net-speed .tx { color: var(--ok); }

.disk-io-stat {
  display: flex;
  flex-direction: column;
  justify-content: center;
  border-left: 1px solid var(--border);
  padding-left: 12px;
  flex-shrink: 0;
}
.kpi-disk-speed {
  display: flex;
  flex-direction: column;
  font-size: 13px;
  font-weight: 700;
  margin: 2px 0;
}
.kpi-disk-speed .io-read { color: #0284c7; }
.kpi-disk-speed .io-write { color: var(--warn); }
[data-theme="dark"] .kpi-disk-speed .io-read { color: #38bdf8; }

/* 趋势图卡片 */
.chart-card {
  padding: 16px 20px;
}
.chart-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
  flex-wrap: wrap;
  gap: 8px;
}
.chart-title h3 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  color: var(--ink);
}
.chart-title .muted {
  font-size: 11px;
}
.chart-radios {
  display: flex;
  align-items: center;
}

/* 磁盘与服务/进程二分栏 */
.detail-two-col {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
  align-items: start;
}
.sub-card {
  padding: 16px 18px;
}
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
[data-theme="dark"] .m-bar-bg { background: rgba(255, 255, 255, 0.08); }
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
  transition: all .15s;
}
.switch-btn:hover { color: var(--ink); }
.switch-btn.on {
  background: var(--surface);
  color: var(--brand);
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.05);
}

/* 响应式适配 */
@media (max-width: 1240px) {
  .metric-kpis { grid-template-columns: repeat(2, 1fr); }
}
@media (max-width: 1100px) {
  .spec-grid { grid-template-columns: repeat(3, 1fr); gap: 12px; }
  .detail-two-col { grid-template-columns: 1fr; }
}
@media (max-width: 700px) {
  .spec-grid { grid-template-columns: 1fr 1fr; }
  .metric-kpis { grid-template-columns: 1fr; }
  .chart-head { flex-direction: column; align-items: stretch; }
  .chart-radios { flex-direction: column; align-items: stretch; gap: 6px; }
  .chart-radios .el-radio-group { margin-left: 0 !important; }
}
</style>
