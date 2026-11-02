<template>
  <div class="public-status-page" :data-theme="theme">
    <!-- 顶部状态栏 -->
    <header class="status-header">
      <div class="header-inner">
        <div class="header-left">
          <div class="brand-wrap">
            <div class="brand-icon">
              <Activity class="icon-svg" />
            </div>
            <div class="brand-text">
              <h1 class="brand-title">集群服务状态</h1>
              <span class="brand-sub">Cluster Realtime Status & Network Monitor</span>
            </div>
          </div>
        </div>

        <div class="header-right">
          <!-- 全网总体脉冲徽章 -->
          <div class="overall-pulse" :class="overallHealthClass">
            <span class="pulse-dot">
              <span class="pulse-ring"></span>
            </span>
            <span class="pulse-label">{{ overallHealthText }}</span>
          </div>

          <!-- 自动刷新与主题切换 -->
          <div class="header-controls">
            <button class="ctrl-btn" :title="`每 15 秒自动刷新（剩余 ${countdown}s）`" @click="fetchData(true)">
              <RotateCw class="ctrl-icon" :class="{ spinning: loading }" />
              <span class="ctrl-label">{{ countdown }}s</span>
            </button>
            <button class="ctrl-btn" :title="theme === 'dark' ? '切换浅色模式' : '切换暗黑模式'" @click="toggleTheme">
              <Sun v-if="theme === 'dark'" class="ctrl-icon" />
              <Moon v-else class="ctrl-icon" />
            </button>
            <router-link to="/login" class="login-link" title="管理面板登录">
              <span>管理后台</span>
              <ArrowRight class="link-icon" />
            </router-link>
          </div>
        </div>
      </div>
    </header>

    <main class="status-body">
      <!-- 宏观集群统计 KPI -->
      <section v-if="data" class="kpi-grid">
        <div class="kpi-box">
          <div class="kpi-box-head">
            <span class="kpi-box-title">节点可用率</span>
            <Server class="kpi-box-icon text-brand" />
          </div>
          <div class="kpi-box-val">
            <b>{{ data.cluster.cluster_uptime_pct }}</b><span class="sub">%</span>
          </div>
          <div class="kpi-box-desc">
            <span class="dot-text ok"><span class="mini-dot ok"></span> {{ data.cluster.online_servers }} 在线</span>
            <span v-if="data.cluster.offline_servers > 0" class="dot-text bad">
              <span class="mini-dot bad"></span> {{ data.cluster.offline_servers }} 离线
            </span>
          </div>
        </div>

        <div class="kpi-box">
          <div class="kpi-box-head">
            <span class="kpi-box-title">集群实时网络吞吐</span>
            <Network class="kpi-box-icon text-info" />
          </div>
          <div class="kpi-box-val double-val">
            <div class="speed-row">
              <span class="dir down">↓</span>
              <b>{{ fmtBps(data.cluster.cluster_rx_bps) }}</b>
            </div>
            <div class="speed-row">
              <span class="dir up">↑</span>
              <b>{{ fmtBps(data.cluster.cluster_tx_bps) }}</b>
            </div>
          </div>
          <div class="kpi-box-desc">
            全网公网出入流量聚合
          </div>
        </div>

        <div class="kpi-box span-2">
          <div class="kpi-box-head">
            <span class="kpi-box-title">三网平均延迟（中国大陆方向）</span>
            <Radio class="kpi-box-icon text-warn" />
          </div>
          <div class="carrier-avg-grid">
            <div class="carrier-col ct">
              <span class="c-tag ct">电信 163</span>
              <span class="c-speed">{{ data.cluster.avg_telecom_ms > 0 ? `${data.cluster.avg_telecom_ms} ms` : '—' }}</span>
            </div>
            <div class="carrier-col cu">
              <span class="c-tag cu">联通 169</span>
              <span class="c-speed">{{ data.cluster.avg_unicom_ms > 0 ? `${data.cluster.avg_unicom_ms} ms` : '—' }}</span>
            </div>
            <div class="carrier-col cm">
              <span class="c-tag cm">移动 CMI</span>
              <span class="c-speed">{{ data.cluster.avg_mobile_ms > 0 ? `${data.cluster.avg_mobile_ms} ms` : '—' }}</span>
            </div>
          </div>
          <div class="kpi-box-desc">
            每 60 秒全国核心骨干节点多点探测
          </div>
        </div>
      </section>

      <!-- 筛选栏与视图切换 -->
      <section class="toolbar">
        <div class="region-tabs">
          <button
            class="rtab"
            :class="{ active: currentRegion === 'all' }"
            @click="currentRegion = 'all'"
          >
            全部节点 ({{ totalNodes }})
          </button>
          <button
            v-for="r in regionGroups"
            :key="r.name"
            class="rtab"
            :class="{ active: currentRegion === r.name }"
            @click="currentRegion = r.name"
          >
            <span class="rflag">{{ r.flag }}</span>
            <span>{{ r.name }}</span>
            <span class="rcount">({{ r.count }})</span>
          </button>
        </div>

        <div class="toolbar-right">
          <div class="search-wrap">
            <Search class="search-icon" />
            <input
              v-model="searchQuery"
              type="text"
              class="search-input"
              placeholder="搜索节点名称/地区..."
            />
          </div>

          <div class="view-switch">
            <button
              class="vbtn"
              :class="{ active: viewType === 'card' }"
              title="卡片视图"
              @click="viewType = 'card'"
            >
              <LayoutGrid class="vbtn-icon" />
            </button>
            <button
              class="vbtn"
              :class="{ active: viewType === 'matrix' }"
              title="高密度状态矩阵"
              @click="viewType = 'matrix'"
            >
              <Grid class="vbtn-icon" />
            </button>
          </div>
        </div>
      </section>

      <!-- 卡片视图 -->
      <section v-if="viewType === 'card'" class="server-cards-grid">
        <div
          v-for="s in filteredServers"
          :key="s.id"
          class="server-card"
          :class="{ 'is-offline': s.status !== 'online' }"
        >
          <!-- 卡片头部 -->
          <div class="scard-header">
            <div class="scard-title-row">
              <span class="scard-flag">{{ s.flag }}</span>
              <strong class="scard-name" :title="s.name">{{ s.name }}</strong>
            </div>
            <div class="scard-status-pill" :class="s.status === 'online' ? 'ok' : 'bad'">
              <span class="spill-dot"></span>
              <span>{{ s.status === 'online' ? '在线' : '离线' }}</span>
            </div>
          </div>

          <!-- 地区与标签 -->
          <div class="scard-meta">
            <span class="region-badge">{{ s.region }}</span>
            <span v-if="s.group" class="group-badge">{{ s.group }}</span>
            <span class="os-badge">{{ s.os || 'Linux' }} · {{ s.arch || 'x86_64' }}</span>
          </div>

          <!-- 在线节点指标详情 -->
          <template v-if="s.status === 'online'">
            <!-- 三网延迟胶囊 -->
            <div class="carrier-capsules">
              <div
                class="capsule ct"
                :class="probeLatencyClass(s.probes?.telecom)"
                :title="probeTooltip('电信', s.probes?.telecom)"
              >
                <span class="cap-name">电信</span>
                <span class="cap-val">{{ formatProbeVal(s.probes?.telecom) }}</span>
              </div>
              <div
                class="capsule cu"
                :class="probeLatencyClass(s.probes?.unicom)"
                :title="probeTooltip('联通', s.probes?.unicom)"
              >
                <span class="cap-name">联通</span>
                <span class="cap-val">{{ formatProbeVal(s.probes?.unicom) }}</span>
              </div>
              <div
                class="capsule cm"
                :class="probeLatencyClass(s.probes?.mobile)"
                :title="probeTooltip('移动', s.probes?.mobile)"
              >
                <span class="cap-name">移动</span>
                <span class="cap-val">{{ formatProbeVal(s.probes?.mobile) }}</span>
              </div>
            </div>

            <!-- CPU / 内存 / 磁盘 进度条 -->
            <div class="resource-bars">
              <div class="rbar-row">
                <span class="rbar-lbl">CPU</span>
                <div class="rbar-track">
                  <div class="rbar-fill" :class="barColor(s.cpu_usage)" :style="{ width: `${Math.min(s.cpu_usage, 100)}%` }"></div>
                </div>
                <span class="rbar-num">{{ s.cpu_usage.toFixed(0) }}%</span>
              </div>

              <div class="rbar-row">
                <span class="rbar-lbl">内存</span>
                <div class="rbar-track">
                  <div class="rbar-fill" :class="barColor(s.mem_percent)" :style="{ width: `${Math.min(s.mem_percent, 100)}%` }"></div>
                </div>
                <span class="rbar-num">{{ s.mem_percent.toFixed(0) }}%</span>
              </div>

              <div class="rbar-row">
                <span class="rbar-lbl">磁盘</span>
                <div class="rbar-track">
                  <div class="rbar-fill" :class="barColor(s.disk_usage)" :style="{ width: `${Math.min(s.disk_usage, 100)}%` }"></div>
                </div>
                <span class="rbar-num">{{ s.disk_usage.toFixed(0) }}%</span>
              </div>
            </div>

            <!-- 网络实时速率与总计 -->
            <div class="scard-net">
              <div class="net-dir down">
                <span class="net-arrow">↓</span>
                <span class="net-speed">{{ fmtBps(s.net_rx_bps) }}</span>
                <span class="net-total">({{ fmtBytes(s.net_total_rx) }})</span>
              </div>
              <div class="net-dir up">
                <span class="net-arrow">↑</span>
                <span class="net-speed">{{ fmtBps(s.net_tx_bps) }}</span>
                <span class="net-total">({{ fmtBytes(s.net_total_tx) }})</span>
              </div>
            </div>

            <!-- 卡片底栏 -->
            <div class="scard-footer">
              <span class="uptime-text">已连续运行 {{ fmtUptime(s.boot_time) }}</span>
              <span class="hb-text">心跳 {{ formatAgo(s.last_heartbeat) }}</span>
            </div>
          </template>

          <!-- 离线占位 -->
          <div v-else class="offline-box">
            <WifiOff class="offline-icon" />
            <div class="offline-msg">
              <strong>节点暂时失联</strong>
              <span>最后心跳 {{ formatAgo(s.last_heartbeat) }}</span>
            </div>
          </div>
        </div>
      </section>

      <!-- 高密度状态矩阵视图 -->
      <section v-else class="matrix-grid">
        <div
          v-for="s in filteredServers"
          :key="s.id"
          class="matrix-cell"
          :class="s.status === 'online' ? 'is-online' : 'is-offline'"
          :title="`${s.name} (${s.region}) · ${s.status === 'online' ? '在线' : '离线'}`"
        >
          <div class="mcell-head">
            <span class="mcell-flag">{{ s.flag }}</span>
            <span class="mcell-status-dot" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
            <strong class="mcell-name">{{ s.name }}</strong>
          </div>

          <div v-if="s.status === 'online'" class="mcell-content">
            <div class="mcell-capsules">
              <span class="mcap ct" :class="probeLatencyClass(s.probes?.telecom)">
                {{ formatProbeVal(s.probes?.telecom) }}
              </span>
              <span class="mcap cu" :class="probeLatencyClass(s.probes?.unicom)">
                {{ formatProbeVal(s.probes?.unicom) }}
              </span>
              <span class="mcap cm" :class="probeLatencyClass(s.probes?.mobile)">
                {{ formatProbeVal(s.probes?.mobile) }}
              </span>
            </div>

            <div class="mcell-meter">
              <span class="meter-text">CPU {{ s.cpu_usage.toFixed(0) }}%</span>
              <div class="meter-bar">
                <div class="meter-fill" :style="{ width: `${s.cpu_usage}%` }"></div>
              </div>
            </div>

            <div class="mcell-speed">
              <span>↓ {{ fmtBps(s.net_rx_bps) }}</span>
              <span>↑ {{ fmtBps(s.net_tx_bps) }}</span>
            </div>
          </div>
          <div v-else class="mcell-offline">
            <span>离线</span>
          </div>
        </div>
      </section>

      <!-- 搜索空状态 -->
      <div v-if="filteredServers.length === 0" class="empty-status">
        <AlertCircle class="empty-icon" />
        <p>没有找到与 "{{ searchQuery }}" 匹配的节点</p>
      </div>
    </main>

    <!-- 页脚版权与免责 -->
    <footer class="status-footer">
      <div class="footer-inner">
        <span>© {{ new Date().getFullYear() }} 集群监控平台 · 数据每 15 秒实时同步</span>
        <span class="footer-dot">·</span>
        <span class="security-shield">安全已脱敏 · 仅展示集群宏观可用率</span>
      </div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import {
  Activity, AlertCircle, ArrowRight, Grid, LayoutGrid, Moon, Network,
  Radio, RotateCw, Search, Server, Sun, WifiOff
} from "lucide-vue-next";
import type { ProbeSummary, PublicServerItem, PublicStatusData } from "../types";

const data = ref<PublicStatusData | null>(null);
const loading = ref(false);
const searchQuery = ref("");
const currentRegion = ref("all");
const viewType = ref<"card" | "matrix">("card");
const countdown = ref(15);
const theme = ref<"light" | "dark">(
  (localStorage.getItem("theme") as "light" | "dark") ||
  (window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")
);

let timer: number | null = null;
let pollTimer: number | null = null;

function toggleTheme() {
  theme.value = theme.value === "dark" ? "light" : "dark";
  localStorage.setItem("theme", theme.value);
  document.documentElement.setAttribute("data-theme", theme.value);
}

async function fetchData(manual = false) {
  if (loading.value) return;
  loading.value = true;
  try {
    const res = await fetch("/api/v1/public/status");
    if (!res.ok) throw new Error("status fetch failed");
    const json = (await res.json()) as PublicStatusData;
    data.value = json;
    if (manual) countdown.value = 15;
  } catch (e) {
    console.error("fetchPublicStatus error:", e);
  } finally {
    loading.value = false;
  }
}

// 地区分组
interface RegionGroup {
  name: string;
  flag: string;
  count: number;
}

const regionGroups = computed<RegionGroup[]>(() => {
  if (!data.value?.servers) return [];
  const map = new Map<string, { flag: string; count: number }>();
  for (const s of data.value.servers) {
    const r = s.region || "全球节点";
    if (!map.has(r)) {
      map.set(r, { flag: s.flag || "🌐", count: 0 });
    }
    map.get(r)!.count++;
  }
  const res: RegionGroup[] = [];
  map.forEach((val, name) => {
    res.push({ name, flag: val.flag, count: val.count });
  });
  return res.sort((a, b) => b.count - a.count);
});

const totalNodes = computed(() => data.value?.servers.length || 0);

// 过滤后的服务器
const filteredServers = computed<PublicServerItem[]>(() => {
  if (!data.value?.servers) return [];
  return data.value.servers.filter((s) => {
    if (currentRegion.value !== "all" && s.region !== currentRegion.value) {
      return false;
    }
    if (searchQuery.value.trim()) {
      const q = searchQuery.value.toLowerCase().trim();
      const matchName = s.name.toLowerCase().includes(q);
      const matchRegion = s.region.toLowerCase().includes(q);
      const matchGroup = s.group ? s.group.toLowerCase().includes(q) : false;
      if (!matchName && !matchRegion && !matchGroup) return false;
    }
    return true;
  });
});

// 全网运行状态评估
const overallHealthClass = computed(() => {
  if (!data.value) return "normal";
  if (data.value.cluster.health_status === "critical") return "critical";
  if (data.value.cluster.health_status === "degraded") return "degraded";
  return "operational";
});

const overallHealthText = computed(() => {
  if (!data.value) return "正在探测集群状态...";
  if (data.value.cluster.health_status === "critical") return "服务严重降级";
  if (data.value.cluster.health_status === "degraded") return "部分节点异常";
  return "全部节点运行正常";
});

// 探针工具函数
function formatProbeVal(p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return "—";
  if (p.loss_percent > 0) {
    return `${p.latency_ms.toFixed(0)}ms (${p.loss_percent}%)`;
  }
  return `${p.latency_ms.toFixed(0)}ms`;
}

function probeTooltip(carrierName: string, p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return `${carrierName}: 暂无探测数据`;
  return `${carrierName}: 延时 ${p.latency_ms}ms, 丢包率 ${p.loss_percent}%`;
}

function probeLatencyClass(p?: ProbeSummary): string {
  if (!p || p.latency_ms <= 0) return "empty";
  if (p.loss_percent >= 15 || p.latency_ms >= 250) return "bad";
  if (p.loss_percent > 0 || p.latency_ms >= 120) return "warn";
  return "good";
}

function barColor(val: number): string {
  if (val >= 90) return "crit";
  if (val >= 75) return "warn";
  return "ok";
}

// 格式化函数
function fmtBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let b = bytes;
  let idx = 0;
  while (b >= 1024 && idx < units.length - 1) {
    b /= 1024;
    idx++;
  }
  return `${b.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

function fmtBps(bps: number): string {
  if (!bps || bps <= 0) return "0 B/s";
  const units = ["B/s", "KB/s", "MB/s", "GB/s"];
  let b = bps;
  let idx = 0;
  while (b >= 1024 && idx < units.length - 1) {
    b /= 1024;
    idx++;
  }
  return `${b.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

function fmtUptime(bootTimeSec?: number): string {
  if (!bootTimeSec || bootTimeSec <= 0) return "—";
  const now = Math.floor(Date.now() / 1000);
  const up = Math.max(0, now - bootTimeSec);
  const days = Math.floor(up / 86400);
  const hours = Math.floor((up % 86400) / 3600);
  if (days > 0) return `${days}天 ${hours}小时`;
  const mins = Math.floor((up % 3600) / 60);
  return `${hours}小时 ${mins}分`;
}

function formatAgo(iso?: string): string {
  if (!iso) return "未知";
  const diff = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diff < 30) return "刚刚";
  if (diff < 60) return `${diff} 秒前`;
  if (diff < 3600) return `${Math.floor(diff / 60)} 分前`;
  return `${Math.floor(diff / 3600)} 小时前`;
}

onMounted(() => {
  document.documentElement.setAttribute("data-theme", theme.value);
  fetchData();
  // 倒计时每秒更新
  timer = window.setInterval(() => {
    if (countdown.value > 1) {
      countdown.value--;
    } else {
      countdown.value = 15;
      fetchData();
    }
  }, 1000);
});

onUnmounted(() => {
  if (timer) clearInterval(timer);
  if (pollTimer) clearInterval(pollTimer);
});
</script>

<style scoped>
.public-status-page {
  min-height: 100vh;
  background-color: var(--bg);
  color: var(--ink);
  display: flex;
  flex-direction: column;
  transition: background-color .3s ease, color .3s ease;
}

/* 顶部导航与大屏标题 */
.status-header {
  position: sticky;
  top: 0;
  z-index: 100;
  background: var(--top-bg);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--card-border);
}

.header-inner {
  max-width: 1400px;
  margin: 0 auto;
  padding: 16px 24px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
}

.brand-wrap {
  display: flex;
  align-items: center;
  gap: 12px;
}

.brand-icon {
  width: 42px;
  height: 42px;
  border-radius: 10px;
  background: var(--brand-bg);
  color: var(--brand);
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(79, 70, 229, 0.15);
}

.brand-icon .icon-svg {
  width: 24px;
  height: 24px;
}

.brand-title {
  margin: 0;
  font-size: 20px;
  font-weight: 700;
  letter-spacing: -0.02em;
}

.brand-sub {
  font-size: 12px;
  color: var(--ink-3);
  display: block;
}

.header-right {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
}

/* 脉冲徽章 */
.overall-pulse {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 14px;
  border-radius: 99px;
  font-size: 13px;
  font-weight: 600;
  border: 1px solid transparent;
}

.overall-pulse.operational {
  background: var(--ok-bg);
  color: var(--ok);
  border-color: rgba(22, 163, 74, 0.2);
}

.overall-pulse.degraded {
  background: var(--warn-bg);
  color: var(--warn);
  border-color: rgba(217, 119, 6, 0.2);
}

.overall-pulse.critical {
  background: var(--bad-bg);
  color: var(--bad);
  border-color: rgba(220, 38, 38, 0.2);
}

.pulse-dot {
  position: relative;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: currentColor;
}

.pulse-ring {
  position: absolute;
  top: -4px;
  left: -4px;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.4;
  animation: pulse-wave 2s infinite ease-out;
}

@keyframes pulse-wave {
  0% { transform: scale(0.6); opacity: 0.8; }
  100% { transform: scale(2.2); opacity: 0; }
}

.header-controls {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ctrl-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink-2);
  cursor: pointer;
  font-size: 13px;
  transition: all .15s ease;
}

.ctrl-btn:hover {
  background: var(--hover);
  color: var(--ink);
}

.ctrl-icon {
  width: 15px;
  height: 15px;
}

.ctrl-icon.spinning {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  100% { transform: rotate(360deg); }
}

.login-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 14px;
  border-radius: 8px;
  background: var(--brand);
  color: #fff;
  text-decoration: none;
  font-size: 13px;
  font-weight: 500;
  transition: opacity .15s ease;
}

.login-link:hover {
  opacity: 0.9;
}

.link-icon {
  width: 14px;
  height: 14px;
}

/* 主体容器 */
.status-body {
  max-width: 1400px;
  width: 100%;
  margin: 0 auto;
  padding: 24px;
  flex: 1;
}

/* 宏观 KPI */
.kpi-grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 16px;
  margin-bottom: 24px;
}

@media (max-width: 1024px) {
  .kpi-grid {
    grid-template-columns: repeat(2, 1fr);
  }
}

@media (max-width: 640px) {
  .kpi-grid {
    grid-template-columns: 1fr;
  }
}

.kpi-box {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 18px 20px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
}

.kpi-box.span-2 {
  grid-column: span 2;
}

@media (max-width: 1024px) {
  .kpi-box.span-2 {
    grid-column: span 2;
  }
}
@media (max-width: 640px) {
  .kpi-box.span-2 {
    grid-column: span 1;
  }
}

.kpi-box-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}

.kpi-box-title {
  font-size: 13px;
  color: var(--ink-3);
  font-weight: 600;
}

.kpi-box-icon {
  width: 18px;
  height: 18px;
}

.text-brand { color: var(--brand); }
.text-info { color: var(--info); }
.text-warn { color: var(--warn); }

.kpi-box-val {
  font-size: 26px;
  font-weight: 700;
  line-height: 1.2;
  color: var(--ink);
  font-variant-numeric: tabular-nums;
  margin-bottom: 8px;
}

.kpi-box-val .sub {
  font-size: 14px;
  font-weight: 500;
  color: var(--ink-3);
  margin-left: 4px;
}

.kpi-box-val.double-val {
  display: flex;
  align-items: center;
  gap: 16px;
  font-size: 17px;
}

.speed-row {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.dir.down { color: var(--ok); }
.dir.up { color: var(--info); }

.kpi-box-desc {
  font-size: 12px;
  color: var(--ink-3);
  display: flex;
  align-items: center;
  gap: 12px;
}

.dot-text {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.dot-text.ok { color: var(--ok); }
.dot-text.bad { color: var(--bad); }

.mini-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.mini-dot.ok { background: var(--ok); }
.mini-dot.bad { background: var(--bad); }

/* 三网平均延时网格 */
.carrier-avg-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 10px;
  margin-bottom: 8px;
}

.carrier-col {
  background: var(--bg);
  border-radius: 8px;
  padding: 8px 12px;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.c-tag {
  font-size: 11px;
  font-weight: 600;
  padding: 2px 6px;
  border-radius: 4px;
}

.c-tag.ct { background: rgba(37, 99, 235, 0.12); color: #2563eb; }
.c-tag.cu { background: rgba(217, 119, 6, 0.12); color: #d97706; }
.c-tag.cm { background: rgba(22, 163, 74, 0.12); color: #16a34a; }

.c-speed {
  font-weight: 700;
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}

/* 过滤工具栏 */
.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 20px;
  flex-wrap: wrap;
}

.region-tabs {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.rtab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 14px;
  border-radius: 99px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink-2);
  cursor: pointer;
  font-size: 13px;
  font-weight: 500;
  transition: all .15s ease;
}

.rtab:hover {
  background: var(--hover);
  color: var(--ink);
}

.rtab.active {
  background: var(--ink);
  color: var(--bg);
  border-color: var(--ink);
}

.rflag {
  font-size: 14px;
}

.rcount {
  font-size: 11px;
  opacity: 0.7;
}

.toolbar-right {
  display: flex;
  align-items: center;
  gap: 12px;
}

.search-wrap {
  position: relative;
  display: flex;
  align-items: center;
}

.search-icon {
  position: absolute;
  left: 10px;
  width: 15px;
  height: 15px;
  color: var(--ink-3);
  pointer-events: none;
}

.search-input {
  padding: 6px 12px 6px 32px;
  border-radius: 8px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink);
  font-size: 13px;
  outline: none;
  width: 190px;
  transition: border-color .15s ease;
}

.search-input:focus {
  border-color: var(--brand);
}

.view-switch {
  display: flex;
  border-radius: 8px;
  background: var(--surface);
  border: 1px solid var(--border);
  padding: 2px;
}

.vbtn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 30px;
  border-radius: 6px;
  border: 0;
  background: transparent;
  color: var(--ink-3);
  cursor: pointer;
  transition: all .15s ease;
}

.vbtn:hover {
  color: var(--ink);
}

.vbtn.active {
  background: var(--hover);
  color: var(--brand);
}

.vbtn-icon {
  width: 16px;
  height: 16px;
}

/* 卡片视图网格 */
.server-cards-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 16px;
}

.server-card {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 18px 20px;
  display: flex;
  flex-direction: column;
  gap: 14px;
  transition: transform .15s ease, box-shadow .15s ease;
}

.server-card:hover {
  transform: translateY(-2px);
  box-shadow: var(--card-shadow-hover);
}

.server-card.is-offline {
  opacity: 0.75;
  filter: grayscale(0.2);
}

.scard-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.scard-title-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.scard-flag {
  font-size: 18px;
}

.scard-name {
  font-size: 15px;
  font-weight: 700;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.scard-status-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 99px;
  font-size: 11px;
  font-weight: 600;
}

.scard-status-pill.ok {
  background: var(--ok-bg);
  color: var(--ok);
}

.scard-status-pill.bad {
  background: var(--bad-bg);
  color: var(--bad);
}

.spill-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.scard-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.region-badge, .group-badge, .os-badge {
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 4px;
  background: var(--bg);
  color: var(--ink-3);
  font-weight: 500;
}

/* 三网微胶囊 */
.carrier-capsules {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 6px;
}

.capsule {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 5px 4px;
  border-radius: 6px;
  font-size: 11px;
  background: var(--bg);
  border: 1px solid var(--border);
  transition: all .15s ease;
}

.cap-name {
  font-size: 10px;
  font-weight: 600;
  opacity: 0.8;
  margin-bottom: 2px;
}

.cap-val {
  font-size: 11px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.capsule.good .cap-val { color: var(--ok); }
.capsule.warn .cap-val { color: var(--warn); }
.capsule.bad .cap-val { color: var(--bad); }
.capsule.empty .cap-val { color: var(--ink-3); opacity: 0.5; }

/* 资源进度条 */
.resource-bars {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.rbar-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12px;
}

.rbar-lbl {
  width: 32px;
  color: var(--ink-3);
  font-weight: 600;
}

.rbar-track {
  flex: 1;
  height: 6px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
}

.rbar-fill {
  height: 100%;
  border-radius: 99px;
  transition: width .3s ease;
}

.rbar-fill.ok { background: var(--ok); }
.rbar-fill.warn { background: var(--warn); }
.rbar-fill.crit { background: var(--bad); }

.rbar-num {
  width: 34px;
  text-align: right;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

/* 实时网络 */
.scard-net {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 10px;
  background: var(--bg);
  border-radius: 8px;
  font-size: 12px;
}

.net-dir {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.net-arrow {
  font-weight: 700;
}

.net-dir.down .net-arrow { color: var(--ok); }
.net-dir.up .net-arrow { color: var(--info); }

.net-speed {
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.net-total {
  font-size: 11px;
  color: var(--ink-3);
  margin-left: 2px;
}

.scard-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11px;
  color: var(--ink-3);
  padding-top: 6px;
  border-top: 1px solid var(--border);
}

.offline-box {
  padding: 24px 12px;
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  color: var(--ink-3);
}

.offline-icon {
  width: 28px;
  height: 28px;
  color: var(--bad);
  opacity: 0.8;
}

.offline-msg strong {
  display: block;
  font-size: 13px;
  color: var(--ink);
  margin-bottom: 2px;
}

/* 高密度矩阵视图 */
.matrix-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
  gap: 12px;
}

.matrix-cell {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 10px;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  transition: transform .15s ease, border-color .15s ease;
}

.matrix-cell:hover {
  transform: translateY(-2px);
  border-color: var(--brand);
}

.matrix-cell.is-offline {
  opacity: 0.6;
}

.mcell-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.mcell-flag {
  font-size: 14px;
}

.mcell-status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.mcell-status-dot.ok { background: var(--ok); }
.mcell-status-dot.bad { background: var(--bad); }

.mcell-name {
  font-size: 13px;
  font-weight: 700;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mcell-capsules {
  display: flex;
  gap: 4px;
}

.mcap {
  flex: 1;
  text-align: center;
  font-size: 10px;
  font-weight: 700;
  padding: 2px 0;
  border-radius: 4px;
  background: var(--bg);
}

.mcap.good { color: var(--ok); }
.mcap.warn { color: var(--warn); }
.mcap.bad { color: var(--bad); }
.mcap.empty { color: var(--ink-3); opacity: 0.4; }

.mcell-meter {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 11px;
}

.meter-text {
  color: var(--ink-3);
  font-size: 10px;
  white-space: nowrap;
}

.meter-bar {
  flex: 1;
  height: 4px;
  background: var(--hover);
  border-radius: 99px;
  overflow: hidden;
}

.meter-fill {
  height: 100%;
  background: var(--brand);
  border-radius: 99px;
}

.mcell-speed {
  display: flex;
  justify-content: space-between;
  font-size: 10px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.mcell-offline {
  font-size: 12px;
  color: var(--bad);
  text-align: center;
  padding: 8px 0;
}

/* 空状态 */
.empty-status {
  text-align: center;
  padding: 60px 20px;
  color: var(--ink-3);
}

.empty-icon {
  width: 36px;
  height: 36px;
  margin-bottom: 8px;
  opacity: 0.5;
}

/* 页脚 */
.status-footer {
  border-top: 1px solid var(--card-border);
  padding: 20px;
  text-align: center;
  font-size: 12px;
  color: var(--ink-3);
}

.footer-inner {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  justify-content: center;
}

.footer-dot {
  opacity: 0.5;
}

.security-shield {
  color: var(--brand);
}
</style>
