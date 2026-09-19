<template>
  <PageHead title="流量报表" desc="UTC 日报 / 月报 · 全网卡累计计数器的观测增量，不是供应商计费流量">
    <template #actions>
      <el-select v-model="sid" placeholder="选择服务器" filterable aria-label="服务器" style="width:220px">
        <el-option v-for="s in servers" :key="s.id" :label="s.name || s.hostname || s.id" :value="s.id" />
      </el-select>
      <label class="month">月份（UTC）<input v-model="month" type="month" aria-label="报表月份" /></label>
      <el-button :loading="loading" :disabled="!sid || !month" @click="load">刷新报表</el-button>
    </template>
  </PageHead>
  <p class="notice">口径说明：包含虚拟网卡、回环等，可能重复统计。跨日增量归入结束采样所在的 UTC 日期，不按天精确拆分；计数器下降的方向丢弃该区间增量并重新建立基线。无法识别所有重启或网卡变化，不能用于精确账单。</p>
  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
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
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { api, errMsg, fmtBytes } from "../api";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
interface Day {
  day: string; rx_bytes: string; tx_bytes: string; samples: number; first_sample?: string; last_sample?: string;
  observed_seconds: number; resets: number; gaps: number; boundary_intervals: number;
}
interface Report {
  month: string; rx_bytes: string; tx_bytes: string; coverage_percent: number; observed_seconds: number;
  first_sample: string | null; last_sample: string | null; days: Day[];
}
const route = useRoute();
const { servers } = useServers();
const sid = ref(String(route.params.id || route.query.server_id || ""));
const month = ref(new Date().toISOString().slice(0, 7));
const report = ref<Report | null>(null);
const loading = ref(false);
const error = ref("");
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
  report.value = null; error.value = ""; loading.value = false;
  if (!sid.value || !/^\d{4}-\d{2}$/.test(month.value)) return;
  loading.value = true;
  try {
    const { data } = await api.get<Report>(`/servers/${encodeURIComponent(sid.value)}/traffic`, { params: { month: month.value }, signal: controller.signal, timeout: 15000 });
    if (seq === generation) report.value = data;
  } catch (e) { if (seq === generation && !controller.signal.aborted) error.value = errMsg(e, "流量报表加载失败"); }
  finally { if (seq === generation) loading.value = false; }
}
watch([sid, month], () => void load());
watch(() => route.params.id, id => { if (id) sid.value = String(id); });
// 下拉走 useServers 共享缓存：首帧若已有列表直接选中，不再直调 /servers。
watch(servers, () => { if (!sid.value && servers.value.length) sid.value = servers.value[0].id; }, { immediate: true });
onMounted(() => { if (sid.value) void load(); });
onUnmounted(() => { generation++; controller?.abort(); });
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
