<template>
  <PageHead title="流量报表" desc="UTC 日报 / 月报 · 全网卡累计计数器的观测增量，不是供应商计费流量">
    <template #actions>
      <el-select v-model="sid" placeholder="选择服务器" filterable aria-label="服务器" style="width:220px">
        <el-option v-for="s in servers" :key="s.id" :label="s.name || s.hostname || s.id" :value="s.id" />
      </el-select>
      <el-radio-group v-model="dim" size="small" @change="onDim">
        <el-radio-button label="day">每天</el-radio-button>
        <el-radio-button label="hour">每小时</el-radio-button>
      </el-radio-group>
      <label v-if="dim === 'day'" class="month">月份（UTC）<input v-model="month" type="month" aria-label="报表月份" /></label>
      <el-select v-if="dim === 'hour'" v-model="hours" aria-label="小时范围" style="width:130px">
        <el-option :value="12" label="最近 12 小时" /><el-option :value="24" label="最近 24 小时" />
        <el-option :value="72" label="最近 3 天" /><el-option :value="168" label="最近 7 天" />
      </el-select>
      <el-button :loading="loading" :disabled="!sid || (dim === 'day' && !month)" @click="load">刷新报表</el-button>
    </template>
  </PageHead>
  <p class="notice">口径说明：包含虚拟网卡、回环等，可能重复统计。跨日/跨小时间隔归入结束采样所在的日期/小时，不按区间精确拆分；计数器下降的方向丢弃该区间增量并重新建立基线。无法识别所有重启或网卡变化，不能用于精确账单。小时维度直接读原始采样，仅覆盖指标保留期（默认 7 天）。</p>
  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
  <div v-if="dim === 'day' && report" class="card chart-wrap"><h3>每日流量（UTC）</h3><div ref="chart" style="height:240px"></div></div>
  <div v-if="dim === 'hour' && hourly" class="card chart-wrap"><h3>每小时流量（UTC）</h3><div ref="chart" style="height:240px"></div></div>
  <div v-if="report" class="report">
    <div class="totals">
      <div class="card"><span class="muted">{{ report.month }} 接收 RX</span><strong :title="report.rx_bytes + ' B'">{{ bytes(report.rx_bytes) }}</strong></div>
      <div class="card"><span class="muted">{{ report.month }} 发送 TX</span><strong :title="report.tx_bytes + ' B'">{{ bytes(report.tx_bytes) }}</strong></div>
      <div class="card"><span class="muted">整月观测覆盖（保守值）</span><strong>{{ report.coverage_percent.toFixed(2) }}%</strong><small>{{ duration(report.observed_seconds) }}</small></div>
    </div>
    <p class="muted">起始采样：{{ timestamp(report.first_sample) }} · 最后采样：{{ timestamp(report.last_sample) }}（UTC）</p>
    <p class="muted">仅同日、未重置且相邻采样间隔 ≤ 5 分钟计入覆盖。长间隔仍保留累计增量但不算连续覆盖。覆盖分母为完整自然月，当前月尚未发生时段也未覆盖。历史仅从尚存的 server_metrics 回填；已经删除的历史不能恢复。</p>
    <div class="card table-wrap">
      <el-table :data="days" empty-text="该月没有日期" stripe>
        <el-table-column prop="day" label="日期（UTC）" width="125" />
        <el-table-column label="接收 RX" min-width="125"><template #default="{ row }"><span :title="row.rx_bytes ? row.rx_bytes + ' B' : ''">{{ row.samples ? bytes(row.rx_bytes) : '未知' }}</span></template></el-table-column>
        <el-table-column label="发送 TX" min-width="125"><template #default="{ row }"><span :title="row.tx_bytes ? row.tx_bytes + ' B' : ''">{{ row.samples ? bytes(row.tx_bytes) : '未知' }}</span></template></el-table-column>
        <el-table-column label="覆盖 / 采样数" min-width="150"><template #default="{ row }">{{ row.samples ? `${duration(row.observed_seconds)} / ${row.samples}` : '无观测' }}</template></el-table-column>
        <el-table-column label="起止采样（UTC）" min-width="220"><template #default="{ row }"><div>{{ timestamp(row.first_sample) }}</div><div>{{ timestamp(row.last_sample) }}</div></template></el-table-column>
        <el-table-column label="不确定区间" min-width="200"><template #default="{ row }"><span v-if="row.samples">重置 {{ row.resets }} · 长间隔 {{ row.gaps }} · 跨日 {{ row.boundary_intervals }}</span><span v-else>未知，不等于零流量</span></template></el-table-column>
      </el-table>
    </div>
  </div>
  <el-empty v-else-if="!loading && !error" description="选择服务器和月份查看流量观测报表" />
</template>
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import * as echarts from "echarts/core";
import { BarChart } from "echarts/charts";
import { GridComponent, TooltipComponent, LegendComponent } from "echarts/components";
import { CanvasRenderer } from "echarts/renderers";
import { api, errMsg, fmtBytes } from "../api";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
echarts.use([BarChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer]);
interface Day {
  day: string; rx_bytes: string; tx_bytes: string; samples: number; first_sample?: string; last_sample?: string;
  observed_seconds: number; resets: number; gaps: number; boundary_intervals: number;
}
interface Report {
  month: string; rx_bytes: string; tx_bytes: string; coverage_percent: number; observed_seconds: number;
  first_sample: string | null; last_sample: string | null; days: Day[];
}
interface HourBucket { hour: string; rx_bytes: string; tx_bytes: string; samples: number; resets: number }
interface Hourly { server_id: string; hours: number; buckets: HourBucket[] }
const route = useRoute();
const { servers } = useServers();
const sid = ref(String(route.params.id || route.query.server_id || ""));
const month = ref(new Date().toISOString().slice(0, 7));
// 维度：day=月报（TrafficDay 聚合，长期保留）/ hour=小时（原始采样，仅保留期内）。
const dim = ref<"day" | "hour">("day");
const hours = ref(24);
const report = ref<Report | null>(null);
const hourly = ref<Hourly | null>(null);
const loading = ref(false);
const error = ref("");
const chart = ref<HTMLDivElement>();
let ch: echarts.ECharts | null = null;
let controller: AbortController | undefined;
let generation = 0;
const days = computed(() => {
  if (!report.value) return [];
  const [year, m] = report.value.month.split("-").map(Number);
  const count = new Date(Date.UTC(year, m, 0)).getUTCDate();
  const byDay = new Map(report.value.days.map(d => [d.day, d]));
  return Array.from({ length: count }, (_, i) => {
    const day = `${report.value!.month}-${String(i + 1).padStart(2, "0")}`;
    return byDay.get(day) || { day, samples: 0 };
  });
});
// 字节显示统一走 fmtBytes（KB/MB），精确整数仍保留在 title tooltip。
function bytes(value: string): string {
  const n = Number(value);
  if (!Number.isFinite(n) || n < 0) return value + " B";
  return fmtBytes(n);
}
function duration(seconds: number): string { return `${(seconds / 3600).toFixed(2)} 小时`; }
function timestamp(value?: string | null): string { return value ? new Date(value).toISOString().replace("T", " ").slice(0, 19) : "—"; }
async function load() {
  const seq = ++generation;
  controller?.abort(); controller = new AbortController();
  report.value = null; hourly.value = null; error.value = ""; loading.value = false;
  if (!sid.value) return;
  if (dim.value === "day") {
    if (!/^\d{4}-\d{2}$/.test(month.value)) return;
    loading.value = true;
    try {
      const { data } = await api.get<Report>(`/servers/${encodeURIComponent(sid.value)}/traffic`, { params: { month: month.value }, signal: controller.signal, timeout: 15000 });
      if (seq === generation) { report.value = data; await nextTick(); drawDay(); }
    } catch (e) { if (seq === generation && !controller.signal.aborted) error.value = errMsg(e, "流量报表加载失败"); }
    finally { if (seq === generation) loading.value = false; }
    return;
  }
  loading.value = true;
  try {
    const { data } = await api.get<Hourly>(`/servers/${encodeURIComponent(sid.value)}/traffic/hourly`, { params: { hours: hours.value }, signal: controller.signal, timeout: 15000 });
    if (seq === generation) { hourly.value = data; await nextTick(); drawHour(); }
  } catch (e) { if (seq === generation && !controller.signal.aborted) error.value = errMsg(e, "小时流量加载失败"); }
  finally { if (seq === generation) loading.value = false; }
}
// 维度切换时 chart 容器随 v-if 重建：绘制前确保实例绑定当前 DOM。
function ensureChart() {
  if (!chart.value) return false;
  if (!ch || ch.getDom() !== chart.value) { ch?.dispose(); ch = echarts.init(chart.value); }
  return true;
}
// 图表统一按字节画柱：无采样显示 0（未知≠零流量，表格中仍标“未知”）。
function drawBars(labels: string[], rx: number[], tx: number[]) {
  if (!ensureChart() || !ch) return;
  ch.setOption({
    tooltip: {
      trigger: "axis",
      valueFormatter: (v: unknown) => fmtBytes(Number(v ?? 0))
    },
    legend: {}, grid: { left: 56, right: 12, top: 30, bottom: 24 },
    xAxis: { type: "category", data: labels },
    yAxis: { type: "value", axisLabel: { formatter: (v: number) => fmtBytes(v) } },
    series: [
      { name: "接收 RX", type: "bar", data: rx, itemStyle: { color: "#4f46e5" } },
      { name: "发送 TX", type: "bar", data: tx, itemStyle: { color: "#10b981" } }
    ]
  }, true);
}
function drawDay() {
  // days 含占位 {day, samples:0}（无采样日期），按 Day 取，缺失按 0。
  const num = (d: (typeof days.value)[number], k: "rx_bytes" | "tx_bytes") => {
    const v = (d as Day)[k];
    return Number(v ?? 0) || 0;
  };
  drawBars(
    days.value.map((d) => d.day.slice(5)),
    days.value.map((d) => num(d, "rx_bytes")),
    days.value.map((d) => num(d, "tx_bytes"))
  );
}
function drawHour() {
  const bs = hourly.value?.buckets ?? [];
  drawBars(
    bs.map((b) => b.hour.slice(5).replace("T", " ") + ":00"),
    bs.map((b) => Number(b.rx_bytes ?? 0)),
    bs.map((b) => Number(b.tx_bytes ?? 0))
  );
}
function onDim() { void load(); }
function onResize() { ch?.resize(); }
watch([sid, month, hours], () => void load());
watch(() => route.params.id, id => { if (id) sid.value = String(id); });
// 下拉走 useServers 共享缓存：首帧若已有列表直接选中，不再直调 /servers。
watch(servers, () => { if (!sid.value && servers.value.length) sid.value = servers.value[0].id; }, { immediate: true });
onMounted(() => {
  if (chart.value) ch = echarts.init(chart.value);
  window.addEventListener("resize", onResize);
  if (sid.value) void load();
});
onUnmounted(() => { generation++; controller?.abort(); window.removeEventListener("resize", onResize); ch?.dispose(); ch = null; });
</script>
<style scoped>
.notice { padding: 14px; background: var(--brand-bg); border-radius: 8px; line-height: 1.7; }
.month { display: flex; gap: 8px; align-items: center; }
.month input { padding: 7px; border: 1px solid var(--border); border-radius: 6px; background: var(--card-bg); color: var(--ink); }
.report { margin-top: 16px; }
.totals { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
.totals strong { display: block; font-size: 25px; margin-top: 8px; }
.table-wrap { overflow-x: auto; }
@media (max-width: 700px) { .totals { grid-template-columns: 1fr; } }
</style>
