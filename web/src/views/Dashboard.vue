<template>
  <PageHead title="总览" desc="每台服务器的实时摘要：状态、负载、网络，点卡片进入详情">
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

  <h3 class="sech">服务器摘要（{{ servers.length }}）</h3>
  <div v-if="servers.length" class="cards">
    <div v-for="s in servers" :key="s.id" class="scard" @click="$router.push(`/servers/${s.id}`)">
      <div class="stop">
        <span class="dot" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
        <strong class="sname">{{ s.name || s.hostname || s.id }}</strong>
        <el-button link size="small" class="renbtn" title="改名" @click.stop="startRename(s)">✎</el-button>
        <span v-if="firingIds.has(s.id)" class="warntag">告警</span>
        <span v-if="failedIds.has(s.id)" class="warntag gray">下发失败</span>
      </div>
      <div class="muted meta">{{ s.ipv4 || s.hostname || '—' }}<template v-if="s.group"> · {{ s.group }}</template></div>
      <div class="note" :class="{ empty: !s.note }" @click.stop="startNote(s)" :title="s.note || '添加备注'">{{ s.note || '＋ 添加备注' }}</div>
      <template v-if="s.status === 'online' && s.last_metrics">
        <div class="bar"><span>CPU {{ cpuOf(s).toFixed(0) }}%</span><Meter :val="cpuOf(s)" /></div>
        <div class="bar"><span>内存 {{ memOf(s).toFixed(0) }}%</span><Meter :val="memOf(s)" /></div>
        <div class="net">
          <span>↓ {{ fmtBps(s.last_metrics.net_rx_bps ?? 0) }}</span>
          <span>↑ {{ fmtBps(s.last_metrics.net_tx_bps ?? 0) }}</span>
          <span>负载 {{ (s.last_metrics.load1 ?? 0).toFixed(2) }}</span>
        </div>
        <div class="traf">{{ trafficText(s.id) }}</div>
        <div class="muted foot">运行 {{ fmtUptime(s.boot_time) }} · 心跳 {{ agoTs(s.last_heartbeat) }}</div>
      </template>
      <div v-else class="muted foot">离线 · 最后心跳 {{ fmtTime(s.last_heartbeat) }}</div>
    </div>
  </div>
  <div v-else class="card"><el-empty description="还没有服务器，先添加第一台" /></div>
  <el-dialog v-model="renShow" title="重命名" width="400px">
    <el-input v-model="renName" maxlength="60" show-word-limit placeholder="服务器名称" @keyup.enter="confirmRename" />
    <template #footer>
      <el-button @click="renShow = false">取消</el-button>
      <el-button type="primary" :loading="renBusy" @click="confirmRename">保存</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="noteShow" title="服务器备注" width="440px">
    <el-input v-model="noteText" type="textarea" :rows="3" maxlength="200" show-word-limit placeholder="如：生产环境 / 负责人 / 到期时间，备注与名称相互独立" />
    <template #footer>
      <el-button @click="noteShow = false">取消</el-button>
      <el-button type="primary" :loading="noteBusy" @click="confirmNote">保存</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
// 总览：异常驱动 + 每机摘要卡（1Panel 风格）。列表接口自带 last_metrics，
// 摘要零额外请求；旧集群 24h 图需拉 N 台历史，已砍掉。
import { computed, onMounted, onUnmounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { DatabaseBackup, LayoutDashboard, Server, ShieldAlert, WifiOff } from "lucide-vue-next";
import { api, ago, errMsg, fmtBps, fmtBytes, fmtTime, fmtUptime, memPct, type AlertItem, type Server as Srv } from "../api";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import Meter from "../components/Meter.vue";
import { useServers } from "../composables/useServers";
const { servers, refresh } = useServers();
const alerts = ref<AlertItem[]>([]);
const firingCount = ref(0);
const backupText = ref("—");
const backupOk = ref(true);
let t1 = 0;
// 秒级时钟：心跳“x秒前”每秒推进（与服务器列表页同机制）。
const now = ref(Date.now());
let clock = 0;
function agoTs(s: string) { void now.value; return ago(s); }
const total = computed(() => servers.value.length);
const online = computed(() => servers.value.filter((s) => s.status === "online").length);
const offline = computed(() => servers.value.filter((s) => s.status !== "online"));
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
function memOf(s: Srv) { return memPct(s); }
// 流量汇总：一次拉全（/traffic/summary），卡片按 server_id 取今日/累计。
interface TrafSum { server_id: string; today_rx_bytes: string; today_tx_bytes: string; total_rx_bytes: string; total_tx_bytes: string }
const traf = ref(new Map<string, TrafSum>());
function bytesOf(v: string): string {
  const n = Number(v);
  return Number.isFinite(n) && n >= 0 ? fmtBytes(n) : "—";
}
function trafficText(id: string): string {
  const t = traf.value.get(id);
  if (!t) return "流量 今日 — · 累计 —";
  return `流量 今日 ↓${bytesOf(t.today_rx_bytes)} ↑${bytesOf(t.today_tx_bytes)} · 累计 ↓${bytesOf(t.total_rx_bytes)} ↑${bytesOf(t.total_tx_bytes)}`;
}
async function loadTraffic() {
  try {
    const { data } = await api.get("/traffic/summary");
    traf.value = new Map((data.items ?? []).map((t: TrafSum) => [t.server_id, t]));
  } catch { /* ignore：卡片显示 — */ }
}
// 卡片改名（与服务器列表页同接口，只改 name）。
const renShow = ref(false);
const renId = ref("");
const renName = ref("");
const renBusy = ref(false);
function startRename(s: Srv) {
  renId.value = s.id; renName.value = s.name || "";
  renShow.value = true;
}
async function confirmRename() {
  const name = renName.value.trim();
  if (!name) { ElMessage.warning("名称不能为空"); return; }
  renBusy.value = true;
  try {
    await api.patch(`/servers/${renId.value}`, { name });
    renShow.value = false; await refresh();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重命名失败"));
  } finally {
    renBusy.value = false;
  }
}
// 备注与名称相互独立：PATCH {note}，空字符串即清空。
const noteShow = ref(false);
const noteId = ref("");
const noteText = ref("");
const noteBusy = ref(false);
function startNote(s: Srv) {
  noteId.value = s.id; noteText.value = s.note || "";
  noteShow.value = true;
}
async function confirmNote() {
  noteBusy.value = true;
  try {
    await api.patch(`/servers/${noteId.value}`, { note: noteText.value.trim() });
    noteShow.value = false; await refresh();
    ElMessage.success("备注已保存");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    noteBusy.value = false;
  }
}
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
onMounted(async () => {
  await loadSide();
  void loadTraffic();
  t1 = window.setInterval(loadSide, 15000);
  clock = window.setInterval(() => { now.value = Date.now(); }, 1000);
});
onUnmounted(() => { window.clearInterval(t1); window.clearInterval(clock); });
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
.cards { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 14px; }
.scard { background: var(--surface); border: 1px solid var(--border); border-radius: 14px; padding: 16px 18px; cursor: pointer; }
.scard:hover { border-color: var(--brand); }
.stop { display: flex; align-items: center; gap: 8px; }
.dot { width: 9px; height: 9px; border-radius: 99px; flex-shrink: 0; }
.dot.ok { background: var(--ok); }
.dot.bad { background: var(--bad); }
.sname { font-size: 15px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.renbtn { opacity: 0; margin-left: 2px; }
.scard:hover .renbtn { opacity: 1; }
.warntag { font-size: 11px; color: var(--bad); border: 1px solid var(--bad); border-radius: 99px; padding: 0 8px; white-space: nowrap; }
.warntag.gray { color: var(--ink-3); border-color: var(--border); }
.meta { font-size: 12px; margin: 6px 0 4px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.note { font-size: 12px; color: var(--ink-2); background: var(--hover); border-radius: 6px; padding: 3px 8px; margin-bottom: 6px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.note.empty { color: var(--ink-3); }
.bar { margin-top: 8px; }
.bar span { font-size: 12px; color: var(--ink-2); }
.net { display: flex; gap: 14px; flex-wrap: wrap; font-size: 13px; margin-top: 10px; font-variant-numeric: tabular-nums; }
.traf { font-size: 12px; color: var(--ink-2); margin-top: 6px; font-variant-numeric: tabular-nums; }
.foot { font-size: 12px; margin-top: 8px; }
@media (max-width: 1100px) { .cards { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 860px) {
  .stats { grid-template-columns: 1fr 1fr; }
  .cards { grid-template-columns: 1fr; }
  .row { flex-wrap: wrap; }
  .name { flex-basis: 100%; }
}
</style>
