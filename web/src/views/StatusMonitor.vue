<template>
  <PageHead title="状态监控" desc="按时间查看已接入服务器的在线情况、三网质量大盘与离线记录">
    <template #icon><Activity class="hicon" /></template>
    <template #actions>
      <el-radio-group v-model="viewMode" size="small" aria-label="监控视图">
        <el-radio-button label="availability">可用性 · 1 路</el-radio-button>
        <el-radio-button label="network">三网 · 3 家运营商</el-radio-button>
      </el-radio-group>
      <el-radio-group v-if="viewMode === 'network'" v-model="networkLayout" size="small" @change="setNetworkLayout">
        <el-radio-button label="matrix"><Table class="button-icon" />矩阵大盘</el-radio-button>
        <el-radio-button label="cards"><LayoutGrid class="button-icon" />卡片视图</el-radio-button>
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
    <!-- 可用性视图 -->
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
        <el-button class="overview-action" size="small" type="primary" plain @click="$router.push('/alerts')">
          <ShieldAlert class="button-icon" />查看离线/告警记录
        </el-button>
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
          <el-button size="small" type="primary" plain @click="$router.push('/alerts')">
            <ShieldAlert class="button-icon" />查看离线/告警记录
          </el-button>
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

    <!-- 三网网络监控视图 -->
    <template v-if="viewMode === 'network'">
      <!-- 集群三网大盘概览 KPI -->
      <section class="network-kpi-grid">
        <article class="network-kpi-card telecom kpi-clickable" :class="{ 'kpi-active': networkFilter === 'abnormal' }"
          title="点击筛选高延迟/丢包异常节点，再次点击恢复全部" @click="toggleAbnormalFilter">
          <div class="kpi-icon-pill telecom">CT</div>
          <div class="kpi-body">
            <div class="kpi-label">中国电信 · 全网平均</div>
            <div class="kpi-metrics">
              <span class="kpi-latency"><b>{{ telecomStats.avgLatency }}</b><small>ms</small></span>
              <span class="kpi-loss" :class="lossClass(telecomStats.avgLossVal)">丢包 {{ telecomStats.avgLoss }}</span>
            </div>
            <div class="kpi-hint">
              <span>{{ telecomStats.count }} 台在线探测</span>
              <span v-if="telecomStats.badCount" class="kpi-bad-warn">{{ telecomStats.badCount }} 台丢包>5%</span>
            </div>
          </div>
        </article>

        <article class="network-kpi-card unicom kpi-clickable" :class="{ 'kpi-active': networkFilter === 'abnormal' }"
          title="点击筛选高延迟/丢包异常节点，再次点击恢复全部" @click="toggleAbnormalFilter">
          <div class="kpi-icon-pill unicom">CU</div>
          <div class="kpi-body">
            <div class="kpi-label">中国联通 · 全网平均</div>
            <div class="kpi-metrics">
              <span class="kpi-latency"><b>{{ unicomStats.avgLatency }}</b><small>ms</small></span>
              <span class="kpi-loss" :class="lossClass(unicomStats.avgLossVal)">丢包 {{ unicomStats.avgLoss }}</span>
            </div>
            <div class="kpi-hint">
              <span>{{ unicomStats.count }} 台在线探测</span>
              <span v-if="unicomStats.badCount" class="kpi-bad-warn">{{ unicomStats.badCount }} 台丢包>5%</span>
            </div>
          </div>
        </article>

        <article class="network-kpi-card mobile kpi-clickable" :class="{ 'kpi-active': networkFilter === 'abnormal' }"
          title="点击筛选高延迟/丢包异常节点，再次点击恢复全部" @click="toggleAbnormalFilter">
          <div class="kpi-icon-pill mobile">CM</div>
          <div class="kpi-body">
            <div class="kpi-label">中国移动 · 全网平均</div>
            <div class="kpi-metrics">
              <span class="kpi-latency"><b>{{ mobileStats.avgLatency }}</b><small>ms</small></span>
              <span class="kpi-loss" :class="lossClass(mobileStats.avgLossVal)">丢包 {{ mobileStats.avgLoss }}</span>
            </div>
            <div class="kpi-hint">
              <span>{{ mobileStats.count }} 台在线探测</span>
              <span v-if="mobileStats.badCount" class="kpi-bad-warn">{{ mobileStats.badCount }} 台丢包>5%</span>
            </div>
          </div>
        </article>

        <article class="network-kpi-card summary kpi-clickable" :class="{ 'kpi-active': networkFilter === 'abnormal' }"
          :title="abnormalCount ? '点击筛选异常节点，再次点击恢复全部' : '当前全网三网链路健康'"
          @click="toggleAbnormalFilter">
          <div class="kpi-icon-pill summary"><ShieldAlert class="w-4 h-4" /></div>
          <div class="kpi-body">
            <div class="kpi-label">三网健康诊断</div>
            <div class="kpi-metrics">
              <span class="kpi-latency">
                <b>{{ abnormalCount === 0 ? "全部健康" : `${abnormalCount} 台异常` }}</b>
              </span>
            </div>
            <div class="kpi-hint">
              <span v-if="abnormalCount === 0" class="text-green-500 font-medium">全网三网链路极佳</span>
              <span v-else class="kpi-bad-warn">点击筛选可快速定位异常节点</span>
            </div>
          </div>
        </article>
      </section>

      <!-- 快捷工具栏：筛选 & 排序 -->
      <div class="network-toolbar">
        <div class="toolbar-left">
          <el-radio-group v-model="networkFilter" size="small">
            <el-radio-button label="all">全部服务器 ({{ report.items.length }})</el-radio-button>
            <el-radio-button label="abnormal">
              丢包异常 ({{ abnormalCount }})
            </el-radio-button>
            <el-radio-button label="online">在线机器 ({{ onlineCount }})</el-radio-button>
          </el-radio-group>
        </div>
        <div class="toolbar-right">
          <el-input v-model="networkSearch" size="small" clearable placeholder="搜索节点名 / IP…"
            prefix-icon="Search" style="width: 190px" />
          <span class="sort-label"><ArrowUpDown class="button-icon" />排序</span>
          <el-select v-model="networkSort" size="small" style="width: 150px">
            <el-option label="默认顺序" value="default" />
            <el-option label="丢包率 (降序)" value="loss_desc" />
            <el-option label="电信延迟 (升序)" value="telecom_lat" />
            <el-option label="联通延迟 (升序)" value="unicom_lat" />
            <el-option label="移动延迟 (升序)" value="mobile_lat" />
          </el-select>
        </div>
      </div>

      <!-- 模式一：哪吒风格 · 三网高信息密度矩阵全景大盘 (Matrix View) -->
      <section v-if="networkLayout === 'matrix'" class="card matrix-panel">
        <div class="panel-head">
          <div>
            <h2>三网延迟与丢包 · 全景矩阵大盘</h2>
            <p>{{ rangeLabel }} · {{ bucketLabel }}聚合 · 每 20 秒自各服务器发起 ICMP 探测 · 鼠标悬浮查看走势</p>
          </div>
          <div class="network-legend">
            <span><i class="good"></i>极佳(无丢包)</span>
            <span><i class="warn"></i>轻微丢包/高延时</span>
            <span><i class="bad"></i>丢包严重(>5%)</span>
            <span><i class="empty"></i>无数据</span>
          </div>
        </div>

        <div v-if="displayItems.length" class="matrix-wrapper">
          <table class="matrix-table">
            <thead>
              <tr>
                <th class="th-node">服务器节点</th>
                <th class="th-carrier telecom">
                  <div class="th-flex">
                    <span class="carrier-badge ct">电信</span>
                    <span>中国电信 (CT)</span>
                  </div>
                </th>
                <th class="th-carrier unicom">
                  <div class="th-flex">
                    <span class="carrier-badge cu">联通</span>
                    <span>中国联通 (CU)</span>
                  </div>
                </th>
                <th class="th-carrier mobile">
                  <div class="th-flex">
                    <span class="carrier-badge cm">移动</span>
                    <span>中国移动 (CM)</span>
                  </div>
                </th>
                <th class="th-status">综合评级</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in displayItems" :key="item.server_id" class="matrix-tr">
                <!-- 服务器节点 -->
                <td class="td-node">
                  <div class="node-cell">
                    <div class="node-head">
                      <span class="node-status-dot" :class="item.status === 'up' ? 'dot-online' : 'dot-offline'"></span>
                      <button type="button" class="node-title-btn" @click="$router.push('/servers/' + item.server_id)" :title="item.name">
                        {{ item.name || item.address || item.server_id }}
                      </button>
                    </div>
                    <div class="node-address">{{ item.address || "无公网地址" }}</div>
                  </div>
                </td>

                <!-- 三网运营商单元格 -->
                <td v-for="carrier in (['telecom', 'unicom', 'mobile'] as const)" :key="carrier" class="td-carrier">
                  <div v-if="getItemCarrier(item, carrier)" class="carrier-cell-box">
                    <div class="cell-top">
                      <div class="cell-latency">
                        <b>{{ metricValue(getItemCarrier(item, carrier)!.latency_ms) }}</b>
                        <span v-if="getItemCarrier(item, carrier)!.latency_ms !== null">ms</span>
                      </div>
                      <span class="cell-loss" :class="lossClass(getItemCarrier(item, carrier)!.loss_percent)">
                        {{ getItemCarrier(item, carrier)!.loss_percent !== null ? (getItemCarrier(item, carrier)!.loss_percent! > 0 ? `丢包 ${getItemCarrier(item, carrier)!.loss_percent!.toFixed(1)}%` : '0% 丢包') : '无数据' }}
                      </span>
                    </div>

                    <!-- 紧凑迷你时序条 (Beats) -->
                    <div class="cell-mini-beats">
                      <el-tooltip
                        v-for="(point, pIdx) in getItemCarrier(item, carrier)!.history"
                        :key="pIdx"
                        :content="networkPointTitle(point)"
                        placement="top"
                        :show-after="100"
                      >
                        <span class="mini-beat" :class="networkPointClass(point)"></span>
                      </el-tooltip>
                    </div>
                  </div>
                  <div v-else class="cell-empty">未采集</div>
                </td>

                <!-- 综合评级 -->
                <td class="td-status">
                  <span class="rating-badge" :class="`rating-${getItemHealth(item).tag}`">
                    {{ getItemHealth(item).text }}
                  </span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <el-empty v-else description="没有符合条件的服务器" />

        <footer class="panel-foot">
          <span>三网全景矩阵视图：多台服务器一屏纵览各运营商网络状态，点击节点名跳转详情。</span>
          <span v-if="report.updated_at">更新于 {{ fmtTime(report.updated_at) }}</span>
        </footer>
      </section>

      <!-- 模式二：传统卡片视图 (Cards View) -->
      <section v-else class="card network-panel">
        <div class="panel-head">
          <div>
            <h2>三网延迟与丢包 · 详细卡片视图</h2>
            <p>{{ rangeLabel }} · {{ bucketLabel }}聚合 · 每 20 秒探测一次 · 电信、联通、移动分别统计</p>
          </div>
          <div class="network-legend">
            <span><i class="good"></i>正常</span>
            <span><i class="warn"></i>延迟偏高或有丢包</span>
            <span><i class="bad"></i>丢包严重</span>
            <span><i class="empty"></i>无数据</span>
          </div>
        </div>

        <div v-if="displayItems.length" class="network-list">
          <article v-for="item in displayItems" :key="item.server_id" class="network-server">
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
                  <div class="network-axis" :style="{ width: networkTrackWidth(network.history.length) }">
                    <span>{{ range === "7d" ? "7 天前" : "24 小时前" }}</span>
                    <span>现在</span>
                  </div>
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
        <el-empty v-else description="没有符合条件的服务器" />

        <footer class="panel-foot">
          <span>三网数据是从各服务器主动 Ping 对应运营商节点所得；延迟为成功响应的平均 RTT，丢包率按 ICMP 发包与回包数计算。</span>
          <span v-if="report.updated_at">更新于 {{ fmtTime(report.updated_at) }}</span>
        </footer>
      </section>
    </template>
  </template>

  <div v-else-if="loading" class="card loading-state"><el-skeleton :rows="5" animated /></div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { Activity, ArrowUpDown, LayoutGrid, RefreshCw, ShieldAlert, Table } from "lucide-vue-next";
import { api, errMsg, fmtTime, type StatusMonitorItem, type StatusMonitorNetwork, type StatusMonitorNetworkBucket, type StatusMonitorReport } from "../api";
import PageHead from "../components/PageHead.vue";

const range = ref<"24h" | "7d">("24h");
const bucketSize = ref<"30s" | "1m" | "10m" | "30m">("30m");
const viewMode = ref<"availability" | "network">("network");
const networkLayout = ref<"matrix" | "cards">(
  (localStorage.getItem("status_network_layout") as "matrix" | "cards") || "matrix"
);
const networkFilter = ref<"all" | "abnormal" | "online">(
  (localStorage.getItem("status_network_filter") as "all" | "abnormal" | "online") || "all"
);
const networkSort = ref<"default" | "loss_desc" | "telecom_lat" | "unicom_lat" | "mobile_lat">(
  (localStorage.getItem("status_network_sort") as "default" | "loss_desc" | "telecom_lat" | "unicom_lat" | "mobile_lat") || "default"
);
const networkSearch = ref("");

// 筛选 / 排序偏好持久化
watch(networkFilter, (value) => localStorage.setItem("status_network_filter", value));
watch(networkSort, (value) => localStorage.setItem("status_network_sort", value));

function toggleAbnormalFilter() {
  networkFilter.value = networkFilter.value === "abnormal" ? "all" : "abnormal";
}

const networkHistoryScrolls = ref<HTMLElement[]>([]);
const report = ref<StatusMonitorReport | null>(null);
const loading = ref(false);
const error = ref("");
let timer = 0;
let requestID = 0;
let networkHistoryAtLatest = true;

function setNetworkLayout(layout: "matrix" | "cards") {
  networkLayout.value = layout;
  localStorage.setItem("status_network_layout", layout);
}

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

// 三网全局平均统计
function calcCarrierStats(carrier: string) {
  let count = 0;
  let latSum = 0;
  let lossSum = 0;
  let badCount = 0;
  for (const item of report.value?.items ?? []) {
    const net = item.network?.find((n) => n.carrier === carrier);
    if (net && net.fresh && net.latency_ms !== null) {
      count++;
      latSum += net.latency_ms;
      const loss = net.loss_percent ?? 0;
      lossSum += loss;
      if (loss > 5) badCount++;
    }
  }
  const avgLat = count ? latSum / count : null;
  const avgLoss = count ? lossSum / count : null;
  return {
    count,
    avgLatency: avgLat !== null ? avgLat.toFixed(1) : "—",
    avgLoss: avgLoss !== null ? `${avgLoss.toFixed(1)}%` : "—",
    avgLossVal: avgLoss,
    badCount,
  };
}

const telecomStats = computed(() => calcCarrierStats("telecom"));
const unicomStats = computed(() => calcCarrierStats("unicom"));
const mobileStats = computed(() => calcCarrierStats("mobile"));

function getItemCarrier(item: StatusMonitorItem, carrier: string): StatusMonitorNetwork | undefined {
  return item.network?.find((n) => n.carrier === carrier);
}

function getItemMaxLoss(item: StatusMonitorItem): number {
  let maxLoss = 0;
  for (const net of item.network ?? []) {
    if (net.fresh && net.loss_percent !== null && net.loss_percent > maxLoss) {
      maxLoss = net.loss_percent;
    }
  }
  return maxLoss;
}

function getItemHealth(item: StatusMonitorItem) {
  if (item.status === "down") return { text: "主机离线", tag: "bad" };
  const maxLoss = getItemMaxLoss(item);
  if (maxLoss > 20) return { text: `丢包 ${maxLoss.toFixed(1)}%`, tag: "bad" };
  if (maxLoss > 5) return { text: `轻微丢包 ${maxLoss.toFixed(1)}%`, tag: "warn" };
  const hasFresh = item.network?.some((n) => n.fresh && n.sent > 0);
  if (!hasFresh) return { text: "等待数据", tag: "muted" };
  return { text: "网络极佳", tag: "good" };
}

function isAbnormalItem(item: StatusMonitorItem): boolean {
  if (item.status === "down") return true;
  return item.network?.some((n) => n.fresh && ((n.loss_percent ?? 0) > 5 || (n.latency_ms ?? 0) > 250)) ?? false;
}

const abnormalCount = computed(() => {
  return (report.value?.items ?? []).filter(isAbnormalItem).length;
});

const displayItems = computed(() => {
  let list = (report.value?.items ?? []).slice();
  if (networkFilter.value === "abnormal") {
    list = list.filter(isAbnormalItem);
  } else if (networkFilter.value === "online") {
    list = list.filter((item) => item.status === "up");
  }

  const q = networkSearch.value.trim().toLowerCase();
  if (q) {
    list = list.filter((item) =>
      (item.name || "").toLowerCase().includes(q) ||
      (item.address || "").toLowerCase().includes(q)
    );
  }

  if (networkSort.value === "loss_desc") {
    list.sort((a, b) => getItemMaxLoss(b) - getItemMaxLoss(a));
  } else if (networkSort.value === "telecom_lat") {
    list.sort((a, b) => (getItemCarrier(a, "telecom")?.latency_ms ?? 9999) - (getItemCarrier(b, "telecom")?.latency_ms ?? 9999));
  } else if (networkSort.value === "unicom_lat") {
    list.sort((a, b) => (getItemCarrier(a, "unicom")?.latency_ms ?? 9999) - (getItemCarrier(b, "unicom")?.latency_ms ?? 9999));
  } else if (networkSort.value === "mobile_lat") {
    list.sort((a, b) => (getItemCarrier(a, "mobile")?.latency_ms ?? 9999) - (getItemCarrier(b, "mobile")?.latency_ms ?? 9999));
  }
  return list;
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
    if (viewMode.value === "network" && networkLayout.value === "cards") void scrollNetworkHistoryToLatest();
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
.button-icon { width: 14px; height: 14px; margin-right: 4px; vertical-align: -2px; }
.bucket-control-label { color: var(--ink-3); font-size: 11px; white-space: nowrap; }
.bucket-help { display: inline-grid; width: 16px; height: 16px; place-items: center; border: 1px solid var(--border); border-radius: 50%; color: var(--ink-3); font-size: 10px; cursor: help; }

/* 概览条 */
.overview { display: flex; align-items: center; gap: 14px; border: 1px solid var(--border); border-radius: 14px; padding: 18px 22px; margin-bottom: 14px; background: var(--surface); }
.overview-up { border-color: color-mix(in srgb, var(--ok) 28%, var(--border)); background: color-mix(in srgb, var(--ok-bg) 42%, var(--surface)); }
.overview-down { border-color: color-mix(in srgb, var(--bad) 30%, var(--border)); background: color-mix(in srgb, var(--bad-bg) 46%, var(--surface)); }
.overview-unknown { background: color-mix(in srgb, var(--info-bg) 45%, var(--surface)); }
.overview-mark { width: 40px; height: 40px; flex: 0 0 40px; display: grid; place-items: center; border-radius: 50%; background: var(--ok-bg); color: var(--ok); font-size: 23px; font-weight: 700; }
.overview-down .overview-mark { background: var(--bad-bg); color: var(--bad); }
.overview-unknown .overview-mark { background: var(--info-bg); color: var(--info); }
.overview-copy { display: flex; flex: 1; min-width: 0; flex-direction: column; }
.overview-copy strong { font-size: 16px; font-weight: 700; }
.overview-copy span { margin-top: 2px; color: var(--ink-3); font-size: 12px; }
.overview-total { display: flex; flex-direction: column; align-items: flex-end; font-variant-numeric: tabular-nums; }
.overview-total b { font-size: 20px; line-height: 1.2; font-weight: 700; }
.overview-total small { color: var(--ink-3); font-size: 13px; font-weight: 500; }
.overview-total span { color: var(--ink-3); font-size: 11px; }
.overview-action { flex-shrink: 0; white-space: nowrap; }

/* 状态摘要卡片 */
.summary-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 14px; }
.summary-card { display: flex; align-items: center; gap: 11px; min-width: 0; background: var(--surface); border: 1px solid var(--card-border); border-radius: 12px; padding: 13px 16px; box-shadow: var(--card-shadow); }
.summary-card div { display: flex; min-width: 0; flex-direction: column; }
.summary-card b { font-size: 18px; line-height: 1.25; font-variant-numeric: tabular-nums; font-weight: 700; }
.summary-card span:not(.summary-dot) { color: var(--ink-3); font-size: 11px; }
.summary-dot, .legend-dot { display: inline-block; width: 9px; height: 9px; flex: 0 0 9px; border-radius: 50%; }
.summary-dot.up, .legend-dot.up { background: var(--ok); }
.summary-dot.down, .legend-dot.down { background: var(--bad); }
.summary-dot.unknown, .legend-dot.unknown { background: var(--ink-3); opacity: .6; }
.summary-dot.uptime { background: var(--brand); }

/* 三网全局 KPI 卡片 */
.network-kpi-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin-bottom: 14px; }
.network-kpi-card { display: flex; align-items: center; gap: 14px; background: var(--surface); border: 1px solid var(--card-border); border-radius: 12px; padding: 14px 18px; box-shadow: var(--card-shadow); transition: transform 0.15s, box-shadow 0.15s; }
.network-kpi-card:hover { transform: translateY(-1px); box-shadow: var(--shadow); }
.network-kpi-card.kpi-clickable { cursor: pointer; }
.network-kpi-card.kpi-clickable:hover { border-color: var(--brand); }
.network-kpi-card.kpi-active { border-color: var(--brand); box-shadow: 0 0 0 1px var(--brand), var(--card-shadow); }
.network-kpi-card.kpi-active:hover { transform: none; }
.kpi-icon-pill { width: 38px; height: 38px; border-radius: 10px; display: grid; place-items: center; font-weight: 800; font-size: 13px; letter-spacing: -0.5px; }
.kpi-icon-pill.telecom { background: var(--info-bg); color: var(--info); border: 1px solid color-mix(in srgb, var(--info) 25%, transparent); }
.kpi-icon-pill.unicom { background: var(--warn-bg); color: var(--warn); border: 1px solid color-mix(in srgb, var(--warn) 25%, transparent); }
.kpi-icon-pill.mobile { background: var(--ok-bg); color: var(--ok); border: 1px solid color-mix(in srgb, var(--ok) 25%, transparent); }
.kpi-icon-pill.summary { background: var(--brand-bg); color: var(--brand); border: 1px solid color-mix(in srgb, var(--brand) 25%, transparent); }
.kpi-body { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.kpi-label { font-size: 11px; color: var(--ink-3); font-weight: 500; }
.kpi-metrics { display: flex; align-items: baseline; gap: 8px; margin-top: 3px; font-variant-numeric: tabular-nums; }
.kpi-latency { font-size: 19px; line-height: 1.1; font-weight: 800; color: var(--ink); }
.kpi-latency small { font-size: 11px; font-weight: 500; color: var(--ink-3); margin-left: 2px; }
.kpi-loss { font-size: 10px; font-weight: 600; padding: 1px 6px; border-radius: 4px; border: 1px solid currentColor; }
.kpi-hint { display: flex; align-items: center; justify-content: space-between; gap: 6px; font-size: 10px; color: var(--ink-3); margin-top: 4px; }
.kpi-bad-warn { color: var(--bad); font-weight: 600; }

/* 工具栏 */
.network-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 12px; padding: 0 4px; }
.toolbar-left { display: flex; align-items: center; gap: 8px; }
.toolbar-right { display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--ink-3); }
.sort-label { display: flex; align-items: center; font-size: 11px; color: var(--ink-3); }

/* 矩阵大盘 (Matrix Table) */
.matrix-panel { padding: 0; overflow: hidden; margin-bottom: 14px; }
.matrix-wrapper { width: 100%; overflow-x: auto; }
.matrix-table { width: 100%; border-collapse: collapse; text-align: left; font-size: 12px; }
.matrix-table th { padding: 12px 14px; font-weight: 600; color: var(--ink-2); background: var(--bg); border-bottom: 1px solid var(--border); white-space: nowrap; font-size: 11px; }
.th-node { width: 210px; }
.th-carrier { width: 28%; min-width: 200px; }
.th-flex { display: flex; align-items: center; gap: 6px; }
.carrier-badge { display: inline-block; padding: 1px 5px; border-radius: 4px; font-size: 10px; font-weight: 700; line-height: 1.2; }
.carrier-badge.ct { background: var(--info-bg); color: var(--info); }
.carrier-badge.cu { background: var(--warn-bg); color: var(--warn); }
.carrier-badge.cm { background: var(--ok-bg); color: var(--ok); }
.th-status { width: 110px; text-align: center; }

.matrix-tr { border-bottom: 1px solid var(--card-border); transition: background 0.12s; }
.matrix-tr:hover { background: color-mix(in srgb, var(--surface) 60%, var(--bg)); }
.matrix-tr:last-child { border-bottom: 0; }
.matrix-table td { padding: 10px 14px; vertical-align: middle; }

/* 节点单元格 */
.node-cell { display: flex; flex-direction: column; min-width: 0; max-width: 200px; }
.node-head { display: flex; align-items: center; gap: 7px; min-width: 0; }
.node-status-dot { width: 8px; height: 8px; flex: 0 0 8px; border-radius: 50%; }
.dot-online { background: var(--ok); box-shadow: 0 0 0 2px color-mix(in srgb, var(--ok) 20%, transparent); }
.dot-offline { background: var(--bad); }
.node-title-btn { border: 0; padding: 0; background: none; color: var(--ink); font-weight: 700; font-size: 13px; text-align: left; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.node-title-btn:hover { color: var(--brand); }
.node-address { font-size: 11px; color: var(--ink-3); margin-top: 2px; font-family: ui-monospace, monospace; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

/* 运营商单元格 */
.carrier-cell-box { display: flex; flex-direction: column; gap: 5px; }
.cell-top { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
.cell-latency { display: flex; align-items: baseline; gap: 3px; font-variant-numeric: tabular-nums; }
.cell-latency b { font-size: 16px; font-weight: 800; color: var(--ink); line-height: 1; }
.cell-latency span { font-size: 10px; color: var(--ink-3); }
.cell-loss { font-size: 10px; font-weight: 600; padding: 2px 6px; border-radius: 4px; border: 1px solid currentColor; font-variant-numeric: tabular-nums; white-space: nowrap; }
.cell-empty { color: var(--ink-3); font-size: 11px; font-style: italic; }

/* 单元格迷你微缩走势条 (Mini Beats) */
.cell-mini-beats { display: flex; align-items: center; gap: 1.5px; height: 12px; width: 100%; overflow: hidden; }
.mini-beat { flex: 1; min-width: 3px; max-width: 8px; height: 10px; border-radius: 1.5px; transition: transform 0.1s, filter 0.1s; cursor: pointer; }
.mini-beat:hover { transform: scaleY(1.3); filter: brightness(0.8); }

/* 评级标签 */
.td-status { text-align: center; }
.rating-badge { display: inline-block; padding: 3px 8px; border-radius: 99px; font-size: 10px; font-weight: 700; white-space: nowrap; }
.rating-good { background: var(--ok-bg); color: var(--ok); }
.rating-warn { background: var(--warn-bg); color: var(--warn); }
.rating-bad { background: var(--bad-bg); color: var(--bad); }
.rating-muted { background: var(--bg); color: var(--ink-3); }

/* 面板通用 */
.history-panel { padding: 0; overflow: hidden; margin-bottom: 14px; }
.panel-head { display: flex; align-items: center; justify-content: space-between; gap: 14px; padding: 16px 20px; border-bottom: 1px solid var(--card-border); }
.panel-head h2 { margin: 0; font-size: 15px; font-weight: 700; }
.panel-head p { margin: 3px 0 0; color: var(--ink-3); font-size: 11px; }
.legend { display: flex; align-items: center; gap: 14px; color: var(--ink-3); font-size: 11px; white-space: nowrap; }
.legend span { display: inline-flex; align-items: center; gap: 5px; }

.status-list { padding: 0 22px; }
.status-row { display: grid; grid-template-columns: minmax(135px, 190px) 70px minmax(180px, 1fr) 72px; align-items: center; gap: 12px; min-height: 86px; border-bottom: 1px solid var(--card-border); }
.status-row:last-child { border-bottom: 0; }
.server-meta { display: flex; flex-direction: column; min-width: 0; }
.server-name { overflow: hidden; border: 0; padding: 0; background: none; color: var(--ink); font: inherit; font-weight: 700; text-align: left; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.server-name:hover { color: var(--brand); }
.server-address { overflow: hidden; color: var(--ink-3); font-size: 11px; text-overflow: ellipsis; white-space: nowrap; }
.server-seen { overflow: hidden; color: var(--ink-3); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.state-tag { justify-self: start; border-radius: 99px; padding: 2px 9px; font-size: 11px; white-space: nowrap; font-weight: 600; }
.state-up { color: var(--ok); background: var(--ok-bg); }
.state-down { color: var(--bad); background: var(--bad-bg); }
.state-unknown { color: var(--ink-3); background: var(--bg); }
.history-area { min-width: 0; }
.history-scroll { overflow-x: auto; scrollbar-width: thin; }
.beats { display: flex; align-items: center; gap: 3px; width: max-content; height: 17px; }
.beats.day { min-width: 621px; }
.beats.week { min-width: 2181px; }
.beat { width: 10px; height: 10px; flex: 0 0 10px; border-radius: 3px; background: var(--ok); transition: filter .15s ease, transform .15s ease; }
.beat:hover { filter: brightness(.86); transform: translateY(-2px); }
.beat-down { background: var(--bad); }
.beat-unknown { background: color-mix(in srgb, var(--ink-3) 35%, var(--surface)); }
.time-axis { display: flex; justify-content: space-between; gap: 8px; margin-top: 5px; color: var(--ink-3); font-size: 10px; white-space: nowrap; }
.time-axis.day { width: 621px; }
.time-axis.week { width: 2181px; }
.uptime-value { display: flex; flex-direction: column; align-items: flex-end; font-variant-numeric: tabular-nums; }
.uptime-value b { font-size: 13px; font-weight: 700; }
.uptime-value span { color: var(--ink-3); font-size: 10px; }
.panel-foot { display: flex; justify-content: space-between; gap: 10px; padding: 12px 20px; color: var(--ink-3); font-size: 10px; border-top: 1px solid var(--card-border); background: color-mix(in srgb, var(--bg) 35%, var(--surface)); }

/* 卡片视图 */
.network-panel { margin-top: 10px; padding: 0; overflow: hidden; }
.network-legend { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; color: var(--ink-3); font-size: 10px; }
.network-legend span { display: inline-flex; align-items: center; gap: 5px; }
.network-legend i { display: inline-block; width: 8px; height: 8px; border-radius: 2px; }
.network-legend .good { background: var(--ok); }
.network-legend .warn { background: var(--warn); }
.network-legend .bad { background: var(--bad); }
.network-legend .empty { background: var(--ink-3); opacity: .55; }
.network-list { padding: 0 20px; }
.network-server { padding: 16px 0 18px; border-bottom: 1px solid var(--card-border); }
.network-server:last-child { border-bottom: 0; }
.network-server-head { display: flex; align-items: baseline; gap: 10px; margin-bottom: 11px; }
.network-server-head > span { overflow: hidden; color: var(--ink-3); font-size: 10px; text-overflow: ellipsis; white-space: nowrap; }
.network-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.network-card { min-width: 0; padding: 12px; border: 1px solid var(--card-border); border-radius: 10px; background: color-mix(in srgb, var(--bg) 58%, var(--surface)); }
.network-card-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.network-card-head strong { font-size: 12px; font-weight: 700; }
.probe-state { border-radius: 99px; padding: 2px 7px; font-size: 9px; white-space: nowrap; font-weight: 600; }
.state-good { color: var(--ok); background: var(--ok-bg); }
.state-warn { color: var(--warn); background: var(--warn-bg); }
.state-bad { color: var(--bad); background: var(--bad-bg); }
.state-muted { color: var(--ink-3); background: var(--surface); }
.network-current { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; margin: 8px 0 10px; }
.latency-value { display: flex; align-items: baseline; gap: 4px; font-variant-numeric: tabular-nums; }
.latency-value b { font-size: 24px; line-height: 1.1; font-weight: 800; color: var(--ink); }
.latency-value span { color: var(--ink-3); font-size: 10px; }
.loss-value { border: 1px solid currentColor; border-radius: 6px; padding: 3px 6px; font-size: 10px; font-variant-numeric: tabular-nums; white-space: nowrap; font-weight: 600; }
.loss-good { color: var(--ok); }
.loss-warn { color: var(--warn); }
.loss-bad { color: var(--bad); }
.loss-muted { color: var(--ink-3); }
.network-history-scroll { overflow-x: auto; scrollbar-width: thin; }
.network-chart { display: flex; align-items: center; gap: 2px; width: max-content; height: 18px; }
.network-point { width: 10px; height: 10px; flex: 0 0 10px; border-radius: 2px; transition: filter .15s ease, transform .15s ease; }
.network-point:hover { filter: brightness(.75); }
.point-good { background: var(--ok); }
.point-warn { background: var(--warn); }
.point-bad { background: var(--bad); }
.point-error, .point-empty { background: var(--ink-3); opacity: .35; }
.network-axis { display: flex; justify-content: space-between; margin-top: 2px; color: var(--ink-3); font-size: 9px; }
.network-history-scroll.day .network-axis { width: 574px; }
.network-history-scroll.week .network-axis { width: 2014px; }
.network-foot { display: flex; justify-content: space-between; gap: 6px; margin-top: 8px; color: var(--ink-3); font-size: 9px; }
.network-target { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.probe-error { margin: 7px 0 0; color: var(--bad); font-size: 9px; overflow-wrap: anywhere; }
.network-empty { grid-column: 1 / -1; color: var(--ink-3); font-size: 11px; }
.loading-state { margin-top: 12px; }

@media (max-width: 1000px) {
  .network-kpi-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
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
  .network-kpi-grid { grid-template-columns: 1fr; }
  .overview { padding: 14px; }
  .overview-total { display: none; }
  .overview-action { align-self: flex-start; }
  .summary-grid { gap: 8px; }
  .summary-card { padding: 11px; }
  .legend { gap: 9px; }
  .status-row { grid-template-columns: minmax(95px, 1fr) 62px 68px; }
  .uptime-value { grid-column: 3; }
  .network-toolbar { flex-direction: column; align-items: stretch; }
  .toolbar-right { justify-content: flex-end; }
}
</style>
