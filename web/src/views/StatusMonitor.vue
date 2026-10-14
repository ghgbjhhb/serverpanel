<template>
  <PageHead title="状态监控" desc="按时间查看已接入服务器的在线情况与离线记录">
    <template #icon><Activity class="hicon" /></template>
    <template #actions>
      <el-radio-group v-model="viewMode" size="small" aria-label="监控视图">
        <el-radio-button label="availability">可用性 · 1 路</el-radio-button>
        <el-radio-button label="network">三网 · 3 家运营商</el-radio-button>
      </el-radio-group>
      <el-radio-group v-model="range" size="small" @change="changeRange">
        <el-radio-button label="24h">近 24 小时</el-radio-button>
        <el-radio-button label="7d">近 7 天</el-radio-button>
      </el-radio-group>
      <span class="bucket-control-label">每格</span>
      <el-radio-group v-model="bucketSize" size="small" @change="() => load()">
        <el-radio-button label="30s" :disabled="range === '7d'">30 秒</el-radio-button>
        <el-radio-button label="1m" :disabled="range === '7d'">1 分钟</el-radio-button>
        <el-radio-button label="10m">10 分钟</el-radio-button>
        <el-radio-button label="30m">30 分钟</el-radio-button>
      </el-radio-group>
      <el-tooltip content="近 7 天数据量较大，使用 10 分钟或 30 分钟粒度；30 秒和 1 分钟粒度可在近 24 小时查看。" placement="bottom">
        <span class="bucket-help" aria-label="粒度说明">?</span>
      </el-tooltip>
      <el-button :loading="loading" @click="() => load()"><RefreshCw class="button-icon" />刷新</el-button>
    </template>
  </PageHead>

  <el-alert v-if="error" type="error" :closable="false" show-icon style="margin-bottom:14px">
    <template #title>{{ error }} <el-button link type="primary" @click="load">重试</el-button></template>
  </el-alert>

  <template v-if="report">
    <template v-if="viewMode === 'availability'">
    <section class="overview" :class="overviewTone">
      <div class="overview-mark" aria-hidden="true">{{ offlineCount ? "!" : allUnknown ? "…" : "✓" }}</div>
      <div class="overview-copy">
        <strong>{{ overviewTitle }}</strong>
        <span>{{ overviewDescription }}</span>
      </div>
      <div class="overview-total">
        <b>{{ onlineCount }}<small> / {{ report.items.length }}</small></b>
        <span>台在线</span>
      </div>
    </section>

    <section class="summary-grid" aria-label="状态摘要">
      <article class="summary-card">
        <span class="summary-dot up"></span>
        <div><b>{{ onlineCount }}</b><span>在线服务器</span></div>
      </article>
      <article class="summary-card">
        <span class="summary-dot down"></span>
        <div><b>{{ offlineCount }}</b><span>离线服务器</span></div>
      </article>
      <article class="summary-card">
        <span class="summary-dot unknown"></span>
        <div><b>{{ unknownCount }}</b><span>尚未接入</span></div>
      </article>
      <article class="summary-card">
        <span class="summary-dot uptime"></span>
        <div><b>{{ fleetUptime }}</b><span>{{ rangeLabel }}平均可用率</span></div>
      </article>
    </section>

    <section class="card history-panel">
      <div class="panel-head">
        <div>
          <h2>服务器可用性历史</h2>
          <p>{{ rangeLabel }} · {{ bucketLabel }} · 每 30 秒自动更新</p>
        </div>
        <div class="legend" aria-label="状态颜色说明">
          <span><i class="legend-dot up"></i>在线</span>
          <span><i class="legend-dot down"></i>离线</span>
          <span><i class="legend-dot unknown"></i>无记录</span>
        </div>
      </div>

      <el-empty v-if="!report.items.length" description="还没有服务器，添加并接入 Agent 后会显示状态历史" />
      <div v-else class="status-list">
        <article v-for="item in report.items" :key="item.server_id" class="status-row">
          <div class="server-meta">
            <button type="button" class="server-name" @click="$router.push(`/servers/${item.server_id}`)">
              {{ item.name || item.address || item.server_id }}
            </button>
            <span class="server-address">{{ item.address || "尚未获取地址" }}</span>
            <span class="server-seen">{{ item.last_seen ? `最近上报 ${fmtTime(item.last_seen)}` : "暂无上报记录" }}</span>
          </div>

          <span class="state-tag" :class="`state-${item.status}`">{{ statusLabel(item.status) }}</span>

          <div class="history-area">
            <div class="history-scroll">
              <div class="beats" :class="range === '7d' ? 'week' : 'day'">
                <span v-for="(beat, index) in item.history" :key="index" class="beat" :class="`beat-${beat.state}`"
                  :title="`${fmtTime(beat.start)} — ${fmtTime(beat.end)} · ${statusLabel(beat.state)}`"
                  :aria-label="`${fmtTime(beat.start)}，${statusLabel(beat.state)}`"></span>
              </div>
              <div class="time-axis" :class="range === '7d' ? 'week' : 'day'" :style="{ width: availabilityTrackWidth(item.history.length) }">
                <span>{{ range === "7d" ? "7 天前" : "24 小时前" }}</span>
                <span>{{ range === "7d" ? "3.5 天前" : "12 小时前" }}</span>
                <span>现在</span>
              </div>
            </div>
          </div>

          <div class="uptime-value">
            <b>{{ percent(item.uptime_percent) }}</b>
            <span>可用率</span>
          </div>
        </article>
      </div>

      <footer class="panel-foot">
        <span>状态按服务器 Agent 连接及离线告警记录统计；短暂断连在离线阈值内会被忽略。</span>
        <span v-if="report.updated_at">更新于 {{ fmtTime(report.updated_at) }}</span>
      </footer>
    </section>
    </template>

    <section v-if="viewMode === 'network'" class="card network-panel">
      <div class="panel-head">
        <div>
          <h2>三网延迟与丢包</h2>
          <p>{{ rangeLabel }} · {{ bucketLabel }}聚合 · 每 20 秒探测一次 · 电信、联通、移动分别统计</p>
        </div>
        <div class="network-legend">
          <span><i class="good"></i>正常</span>
          <span><i class="warn"></i>延迟偏高或有丢包</span>
          <span><i class="bad"></i>丢包严重</span>
          <span><i class="empty"></i>无数据</span>
        </div>
      </div>

      <div v-if="report.items.length" class="network-list">
        <article v-for="item in report.items" :key="item.server_id" class="network-server">
          <div class="network-server-head">
            <button type="button" class="server-name" @click="$router.push('/servers/' + item.server_id)">
              {{ item.name || item.address || item.server_id }}
            </button>
            <span>{{ item.address || "尚未获取地址" }}</span>
          </div>
          <div class="network-grid">
            <article v-for="network in item.network" :key="network.carrier" class="network-card">
              <div class="network-card-head">
                <strong>{{ carrierLabel(network.carrier) }}</strong>
                <span class="probe-state" :class="probeStateClass(network)">{{ probeStateLabel(network) }}</span>
              </div>
              <div class="network-current">
                <div class="latency-value">
                  <b>{{ metricValue(network.latency_ms) }}</b><span v-if="network.latency_ms !== null">ms</span>
                </div>
                <span class="loss-value" :class="lossClass(network.loss_percent)">丢包 {{ percent(network.loss_percent) }}</span>
              </div>
              <div ref="networkHistoryScrolls" class="network-history-scroll" :class="range === '7d' ? 'week' : 'day'" @scroll="rememberNetworkHistoryPosition">
              <div class="network-chart" aria-label="运营商延迟和丢包历史">
                <span v-for="(point, index) in network.history" :key="index" class="network-point" :class="networkPointClass(point)"
                  :title="networkPointTitle(point)"></span>
              </div>
              <div class="network-axis" :style="{ width: networkTrackWidth(network.history.length) }"><span>{{ range === "7d" ? "7 天前" : "24 小时前" }}</span><span>现在</span></div>
              </div>
              <div class="network-foot">
                <span class="network-target" :title="network.target">{{ network.target || "等待 Agent 上报" }}</span>
                <span>{{ network.sampled_at ? fmtTime(network.sampled_at) : "尚无探测记录" }}</span>
              </div>
              <p v-if="network.error && !network.sent" class="probe-error">Agent 无法发起 ICMP 探测：{{ network.error }}</p>
            </article>
            <div v-if="!item.network?.length" class="network-empty">该 Agent 尚未支持三网探测，请升级 Agent 后等待首次采样。</div>
          </div>
        </article>
      </div>
      <el-empty v-else description="添加服务器并接入 Agent 后会显示三网探测数据" />
      <footer class="panel-foot">
        <span>三网数据是从各服务器主动 Ping 对应运营商节点所得；延迟为成功响应的平均 RTT，丢包率按 ICMP 发包与回包数计算。</span>
        <span v-if="report.updated_at">更新于 {{ fmtTime(report.updated_at) }}</span>
      </footer>
    </section>
  </template>
  <div v-else-if="loading" class="card loading-state"><el-skeleton :rows="5" animated /></div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { Activity, RefreshCw } from "lucide-vue-next";
import { api, errMsg, fmtTime, type StatusMonitorNetwork, type StatusMonitorNetworkBucket, type StatusMonitorReport } from "../api";
import PageHead from "../components/PageHead.vue";

const range = ref<"24h" | "7d">("24h");
const bucketSize = ref<"30s" | "1m" | "10m" | "30m">("30m");
const viewMode = ref<"availability" | "network">("availability");
const networkHistoryScrolls = ref<HTMLElement[]>([]);
const report = ref<StatusMonitorReport | null>(null);
const loading = ref(false);
const error = ref("");
let timer = 0;
let requestID = 0;
let networkHistoryAtLatest = true;

const onlineCount = computed(() => report.value?.items.filter((item) => item.status === "up").length ?? 0);
const offlineCount = computed(() => report.value?.items.filter((item) => item.status === "down").length ?? 0);
const unknownCount = computed(() => report.value?.items.filter((item) => item.status === "unknown").length ?? 0);
const knownUptimes = computed(() => (report.value?.items ?? [])
  .map((item) => item.uptime_percent)
  .filter((value): value is number => value !== null));
const fleetUptime = computed(() => knownUptimes.value.length
  ? `${(knownUptimes.value.reduce((sum, value) => sum + value, 0) / knownUptimes.value.length).toFixed(2)}%`
  : "—");
const allUnknown = computed(() => report.value?.items.length === 0 || unknownCount.value === report.value?.items.length);
const rangeLabel = computed(() => range.value === "7d" ? "近 7 天" : "近 24 小时");
const bucketLabel = computed(() => `每格 ${({ "30s": "30 秒", "1m": "1 分钟", "10m": "10 分钟", "30m": "30 分钟" } as const)[bucketSize.value]}`);
const overviewTone = computed(() => offlineCount.value ? "overview-down" : allUnknown.value ? "overview-unknown" : "overview-up");
const overviewTitle = computed(() => {
  if (!report.value?.items.length) return "暂无监控目标";
  if (offlineCount.value) return `${offlineCount.value} 台服务器离线`;
  if (allUnknown.value) return "等待服务器接入";
  return "服务器运行正常";
});
const overviewDescription = computed(() => {
  if (!report.value?.items.length) return "添加服务器并连接 Agent 后，这里会出现可用性历史。";
  if (offlineCount.value) return "请查看离线服务器的连接状态和最近心跳。";
  if (allUnknown.value) return "目前还没有可用于绘制状态历史的 Agent 心跳记录。";
  return `当前 ${onlineCount.value} 台在线，历史状态每 30 秒刷新。`;
});

function percent(value: number | null) {
  return value === null ? "—" : `${value.toFixed(2)}%`;
}
function metricValue(value: number | null) {
  return value === null ? "—" : value.toFixed(1);
}
function availabilityTrackWidth(count: number) {
  return `${Math.max(0, count * 13 - 3)}px`;
}
function networkTrackWidth(count: number) {
  return `${Math.max(0, count * 12 - 2)}px`;
}
function statusLabel(state: string) {
  if (state === "up") return "在线";
  if (state === "down") return "离线";
  return "无记录";
}
function carrierLabel(carrier: string) {
  return ({ telecom: "中国电信", unicom: "中国联通", mobile: "中国移动" } as Record<string, string>)[carrier] || carrier;
}
function probeStateLabel(network: StatusMonitorNetwork) {
  if (!network.sampled_at) return "等待采样";
  if (!network.fresh) return "数据已过期";
  if (!network.sent && network.error) return "探测受限";
  if (!network.sent) return "无有效数据";
  if ((network.loss_percent ?? 0) > 0) return "有丢包";
  return "正常";
}
function probeStateClass(network: StatusMonitorNetwork) {
  if (!network.sampled_at || !network.fresh || (!network.sent && network.error)) return "state-muted";
  if ((network.loss_percent ?? 0) > 5) return "state-bad";
  if ((network.loss_percent ?? 0) > 0) return "state-warn";
  return "state-good";
}
function lossClass(value: number | null) {
  if (value === null) return "loss-muted";
  if (value > 5) return "loss-bad";
  if (value > 0) return "loss-warn";
  return "loss-good";
}
function networkPointClass(point: StatusMonitorNetworkBucket) {
  if (!point.samples || !point.sent) return point.errors ? "point-error" : "point-empty";
  if ((point.loss_percent ?? 0) > 5) return "point-bad";
  if ((point.loss_percent ?? 0) > 0 || (point.latency_ms ?? 0) > 250) return "point-warn";
  return "point-good";
}
function networkPointTitle(point: StatusMonitorNetworkBucket) {
  const latency = point.latency_ms === null ? "无有效响应" : `平均 ${point.latency_ms.toFixed(1)} ms`;
  const loss = point.loss_percent === null ? "丢包 —" : `丢包 ${point.loss_percent.toFixed(2)}%`;
  return `${fmtTime(point.start)} — ${fmtTime(point.end)} · ${latency} · ${loss} · ${point.samples} 次采样`;
}

function rememberNetworkHistoryPosition(event: Event) {
  const element = event.currentTarget as HTMLElement;
  networkHistoryAtLatest = element.scrollWidth - element.clientWidth - element.scrollLeft < 12;
}

async function scrollNetworkHistoryToLatest() {
  await nextTick();
  if (!networkHistoryAtLatest) return;
  for (const element of networkHistoryScrolls.value) element.scrollLeft = element.scrollWidth;
}

watch([viewMode, range], () => {
  networkHistoryAtLatest = true;
  void scrollNetworkHistoryToLatest();
});

function changeRange(nextRange: "24h" | "7d") {
  if (nextRange === "7d" && (bucketSize.value === "30s" || bucketSize.value === "1m")) {
    bucketSize.value = "10m";
  }
  void load();
}

async function load(showLoading = true) {
  if (document.hidden) return;
  const id = ++requestID;
  if (showLoading) loading.value = true;
  try {
    const { data } = await api.get<StatusMonitorReport>("/status-monitor", { params: { range: range.value, bucket: bucketSize.value } });
    if (id !== requestID) return;
    report.value = data;
    error.value = "";
    if (viewMode.value === "network") void scrollNetworkHistoryToLatest();
  } catch (e: unknown) {
    if (id !== requestID) return;
    error.value = errMsg(e, "状态监控数据加载失败");
  } finally {
    if (id === requestID && showLoading) loading.value = false;
  }
}

onMounted(() => {
  void load();
  timer = window.setInterval(() => { void load(false); }, 30000);
});
onUnmounted(() => {
  requestID++;
  window.clearInterval(timer);
});
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.button-icon { width: 15px; height: 15px; margin-right: 5px; vertical-align: -3px; }
.bucket-control-label { color: var(--ink-3); font-size: 11px; white-space: nowrap; }
.bucket-help { display: inline-grid; width: 16px; height: 16px; place-items: center; border: 1px solid var(--border); border-radius: 50%; color: var(--ink-3); font-size: 10px; cursor: help; }
.overview { display: flex; align-items: center; gap: 14px; border: 1px solid var(--border); border-radius: 14px; padding: 18px 22px; margin-bottom: 14px; background: var(--surface); }
.overview-up { border-color: color-mix(in srgb, var(--ok) 28%, var(--border)); background: color-mix(in srgb, var(--ok-bg) 42%, var(--surface)); }
.overview-down { border-color: color-mix(in srgb, var(--bad) 30%, var(--border)); background: color-mix(in srgb, var(--bad-bg) 46%, var(--surface)); }
.overview-unknown { background: color-mix(in srgb, var(--info-bg) 45%, var(--surface)); }
.overview-mark { width: 40px; height: 40px; flex: 0 0 40px; display: grid; place-items: center; border-radius: 50%; background: var(--ok-bg); color: var(--ok); font-size: 23px; font-weight: 700; }
.overview-down .overview-mark { background: var(--bad-bg); color: var(--bad); }
.overview-unknown .overview-mark { background: var(--info-bg); color: var(--info); }
.overview-copy { display: flex; flex: 1; min-width: 0; flex-direction: column; }
.overview-copy strong { font-size: 16px; }
.overview-copy span { margin-top: 2px; color: var(--ink-3); font-size: 12px; }
.overview-total { display: flex; flex-direction: column; align-items: flex-end; font-variant-numeric: tabular-nums; }
.overview-total b { font-size: 20px; line-height: 1.2; }
.overview-total small { color: var(--ink-3); font-size: 13px; font-weight: 500; }
.overview-total span { color: var(--ink-3); font-size: 11px; }
.summary-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 14px; }
.summary-card { display: flex; align-items: center; gap: 11px; min-width: 0; background: var(--surface); border: 1px solid var(--border); border-radius: 12px; padding: 13px 16px; }
.summary-card div { display: flex; min-width: 0; flex-direction: column; }
.summary-card b { font-size: 18px; line-height: 1.25; font-variant-numeric: tabular-nums; }
.summary-card span:not(.summary-dot) { color: var(--ink-3); font-size: 11px; }
.summary-dot, .legend-dot { display: inline-block; width: 9px; height: 9px; flex: 0 0 9px; border-radius: 50%; }
.summary-dot.up, .legend-dot.up { background: #22c55e; }
.summary-dot.down, .legend-dot.down { background: #ef4444; }
.summary-dot.unknown, .legend-dot.unknown { background: #9ca3af; }
.summary-dot.uptime { background: var(--brand); }
.history-panel { padding: 0; overflow: hidden; }
.panel-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; padding: 18px 22px 14px; border-bottom: 1px solid var(--border); }
.panel-head h2 { margin: 0; font-size: 15px; }
.panel-head p { margin: 3px 0 0; color: var(--ink-3); font-size: 11px; }
.legend { display: flex; align-items: center; gap: 14px; color: var(--ink-3); font-size: 11px; white-space: nowrap; }
.legend span { display: inline-flex; align-items: center; gap: 5px; }
.status-list { padding: 0 22px; }
.status-row { display: grid; grid-template-columns: minmax(135px, 190px) 70px minmax(180px, 1fr) 72px; align-items: center; gap: 12px; min-height: 86px; border-bottom: 1px solid var(--border); }
.status-row:last-child { border-bottom: 0; }
.server-meta { display: flex; flex-direction: column; min-width: 0; }
.server-name { overflow: hidden; border: 0; padding: 0; background: none; color: var(--ink); font: inherit; font-weight: 600; text-align: left; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.server-name:hover { color: var(--brand); }
.server-address { overflow: hidden; color: var(--ink-3); font-size: 11px; text-overflow: ellipsis; white-space: nowrap; }
.server-seen { overflow: hidden; color: var(--ink-3); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.state-tag { justify-self: start; border-radius: 99px; padding: 2px 9px; font-size: 11px; white-space: nowrap; }
.state-up { color: var(--ok); background: var(--ok-bg); }
.state-down { color: var(--bad); background: var(--bad-bg); }
.state-unknown { color: var(--ink-3); background: var(--bg); }
.history-area { min-width: 0; }
.history-scroll { overflow-x: auto; scrollbar-width: thin; }
.beats { display: flex; align-items: center; gap: 3px; width: max-content; height: 17px; }
.beats.day { min-width: 621px; }
.beats.week { min-width: 2181px; }
.beat { width: 10px; height: 10px; flex: 0 0 10px; border-radius: 3px; background: #22c55e; transition: filter .15s ease, transform .15s ease; }
.beat:hover { filter: brightness(.86); transform: translateY(-2px); }
.beat-down { background: #ef4444; }
.beat-unknown { background: var(--border); }
.time-axis { display: flex; justify-content: space-between; gap: 8px; margin-top: 5px; color: var(--ink-3); font-size: 10px; white-space: nowrap; }
.time-axis.day { width: 621px; }
.time-axis.week { width: 2181px; }
.uptime-value { display: flex; flex-direction: column; align-items: flex-end; font-variant-numeric: tabular-nums; }
.uptime-value b { font-size: 13px; }
.uptime-value span { color: var(--ink-3); font-size: 10px; }
.panel-foot { display: flex; justify-content: space-between; gap: 10px; padding: 12px 22px; color: var(--ink-3); font-size: 10px; }
.network-panel { margin-top: 14px; padding: 0; overflow: hidden; }
.network-legend { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; color: var(--ink-3); font-size: 10px; }
.network-legend span { display: inline-flex; align-items: center; gap: 5px; }
.network-legend i { display: inline-block; width: 8px; height: 8px; border-radius: 2px; }
.network-legend .good { background: #22c55e; }
.network-legend .warn { background: #f59e0b; }
.network-legend .bad { background: #ef4444; }
.network-legend .empty { background: #a1a1aa; }
.network-list { padding: 0 22px; }
.network-server { padding: 16px 0 18px; border-bottom: 1px solid var(--border); }
.network-server:last-child { border-bottom: 0; }
.network-server-head { display: flex; align-items: baseline; gap: 10px; margin-bottom: 11px; }
.network-server-head > span { overflow: hidden; color: var(--ink-3); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.network-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.network-card { min-width: 0; padding: 12px; border: 1px solid var(--border); border-radius: 10px; background: color-mix(in srgb, var(--bg) 58%, var(--surface)); }
.network-card-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.network-card-head strong { font-size: 12px; }
.probe-state { border-radius: 99px; padding: 2px 7px; font-size: 9px; white-space: nowrap; }
.state-good { color: var(--ok); background: var(--ok-bg); }
.state-warn { color: #b45309; background: #fef3c7; }
.state-bad { color: var(--bad); background: var(--bad-bg); }
.state-muted { color: var(--ink-3); background: var(--surface); }
.network-current { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; margin: 8px 0 10px; }
.latency-value { display: flex; align-items: baseline; gap: 4px; font-variant-numeric: tabular-nums; }
.latency-value b { font-size: 25px; line-height: 1.1; }
.latency-value span { color: var(--ink-3); font-size: 10px; }
.loss-value { border: 1px solid currentColor; border-radius: 6px; padding: 3px 6px; font-size: 10px; font-variant-numeric: tabular-nums; white-space: nowrap; }
.loss-good { color: var(--ok); }
.loss-warn { color: #b45309; }
.loss-bad { color: var(--bad); }
.loss-muted { color: var(--ink-3); }
.network-history-scroll { overflow-x: auto; scrollbar-width: thin; }
.network-chart { display: flex; align-items: center; gap: 2px; width: max-content; height: 18px; }
.network-point { width: 10px; height: 10px; flex: 0 0 10px; border-radius: 2px; transition: filter .15s ease, transform .15s ease; }
.network-point:hover { filter: brightness(.75); }
.point-good { background: #22c55e; }
.point-warn { background: #f59e0b; }
.point-bad { background: #ef4444; }
.point-error, .point-empty { background: #a1a1aa; opacity: .35; }
.network-axis { display: flex; justify-content: space-between; margin-top: 2px; color: var(--ink-3); font-size: 9px; }
.network-history-scroll.day .network-axis { width: 574px; }
.network-history-scroll.week .network-axis { width: 2014px; }
.network-foot { display: flex; justify-content: space-between; gap: 6px; margin-top: 8px; color: var(--ink-3); font-size: 9px; }
.network-target { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.probe-error { margin: 7px 0 0; color: var(--bad); font-size: 9px; overflow-wrap: anywhere; }
.network-empty { grid-column: 1 / -1; color: var(--ink-3); font-size: 11px; }
.loading-state { margin-top: 12px; }
@media (max-width: 900px) {
  .summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .status-list { padding: 0 14px; }
  .status-row { grid-template-columns: minmax(120px, 1fr) 66px minmax(0, 2fr); gap: 8px; padding: 12px 0; }
  .history-area { grid-column: 1 / -1; grid-row: 2; }
  .uptime-value { grid-column: 3; grid-row: 1; }
  .state-tag { grid-column: 2; grid-row: 1; }
  .panel-head { align-items: flex-start; flex-direction: column; padding: 16px; }
  .network-list { padding: 0 14px; }
  .network-grid { grid-template-columns: 1fr; }
  .panel-foot { flex-direction: column; padding: 12px 16px; }
}
@media (max-width: 520px) {
  .overview { padding: 14px; }
  .overview-total { display: none; }
  .summary-grid { gap: 8px; }
  .summary-card { padding: 11px; }
  .legend { gap: 9px; }
  .status-row { grid-template-columns: minmax(95px, 1fr) 62px 68px; }
  .uptime-value { grid-column: 3; }
}
</style>
