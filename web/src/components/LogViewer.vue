<template>
  <div v-if="windows && !eventLogCap" class="card">
    <el-alert title="该 Windows 节点未报告事件日志快照能力" type="info" :closable="false" />
  </div>
  <div v-else class="card logcard">
    <div class="toolbar">
      <el-radio-group v-if="!windows" v-model="source" size="small" @change="onParamChange">
        <el-radio-button label="journal">系统日志</el-radio-button>
        <el-radio-button label="file">日志文件</el-radio-button>
      </el-radio-group>
      <el-select v-if="windows" v-model="eventChannel" size="small" class="w200" @change="onParamChange" aria-label="事件日志通道">
        <el-option v-for="channel in eventChannels" :key="channel" :label="channel" :value="channel" />
      </el-select>
      <el-select v-else-if="source === 'journal'" v-model="service" size="small" filterable clearable
        allow-create default-first-option placeholder="全部服务" class="w200" @change="onParamChange">
        <el-option v-for="s in servicePresets" :key="s" :label="s" :value="s" />
      </el-select>
      <el-select v-else v-model="path" size="small" filterable clearable
        allow-create default-first-option placeholder="/var/log/ 下的文件" class="w260" @change="onParamChange">
        <el-option v-for="p in filePresets" :key="p" :label="p" :value="p" />
      </el-select>
      <el-select v-model="linesN" size="small" class="w110" @change="onParamChange">
        <el-option v-for="n in [200, 500, 1000, 2000, 5000]" :key="n" :label="windows ? `最近 ${n} 条事件` : `尾 ${n} 行`" :value="n" />
      </el-select>
      <el-tooltip :content="windows ? '事件日志仅支持快照，不支持实时跟随' : streamMode ? '开启后持续跟随新日志（最长 10 分钟）' : '旧版 Agent 不支持实时跟随'" placement="top">
        <span><el-switch :model-value="!windows && follow" size="small" active-text="实时" :disabled="windows || !streamMode" @change="setFollow" /></span>
      </el-tooltip>
      <el-select v-if="!windows" v-model="levelFilter" size="small" class="w110">
        <el-option label="全部级别" value="all" />
        <el-option label="警告+" value="warn" />
        <el-option label="仅错误" value="err" />
      </el-select>
      <el-input v-if="!windows" v-model="keyword" size="small" clearable placeholder="关键词过滤/高亮" class="w180" />
      <span class="grow"></span>
      <el-button size="small" type="primary" :disabled="!canStart || status === 'connecting' || status === 'streaming'"
        :loading="status === 'connecting'" @click="start">开始</el-button>
      <el-button size="small" :disabled="status !== 'streaming' && status !== 'connecting'" @click="stop">停止</el-button>
      <el-button size="small" :disabled="!hasOutput" @click="clear">清屏</el-button>
      <el-button size="small" :disabled="!hasOutput" @click="download">下载</el-button>
    </div>

    <div ref="viewport" class="viewport mono" @scroll="onScroll">
      <template v-if="windows">
        <pre v-if="eventXml" class="event-xml">{{ eventXml }}</pre>
        <div v-else class="empty muted">{{ status === 'idle' ? '选择事件通道后点击「开始」获取 XML 快照。' : '（暂无事件快照）' }}</div>
      </template>
      <template v-else>
        <div v-for="(l, i) in viewLines" :key="i" class="lline" :class="l.level" v-html="l.html"></div>
        <div v-if="!viewLines.length" class="empty muted">
          {{ status === 'idle' ? '选好来源后点「开始」拉取日志；支持实时跟随、级别过滤与关键词检索。' : '（无匹配行）' }}
        </div>
      </template>
    </div>

    <div class="statusbar muted">
      <span class="dot" :class="status"></span><span>{{ statusText }}</span>
      <span v-if="streamNotice" class="notice">{{ streamNotice }}</span>
      <span class="grow"></span>
      <span v-if="windows">XML 快照 · 按时间倒序</span>
      <span v-else>{{ viewLines.length }} / {{ raw.length }} 行{{ levelFilter !== 'all' || keyword ? '（已过滤）' : '' }}</span>
      <el-checkbox v-model="autoscroll" size="small">自动滚动</el-checkbox>
    </div>
    <div v-if="!windows && !streamMode" class="legacy muted">
      该机 Agent 版本（{{ server.agent_version }}）较旧，不支持实时跟随，已自动用一次性拉取；在面板「管理」页升级 Agent 后可用实时模式。
    </div>
  </div>
</template>

<script setup lang="ts">
// 日志查看器：单机「日志」tab 与全局「日志中心」共用。
// 新 Agent（0.3.0+）走 /ws/logs 流式通道（实时跟随/停止/掉线通知）；
// 旧 Agent 自动回退 POST /servers/:id/logs 一次性拉取，体验降级不缺功能。
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { api, errMsg, wsLogsURL } from "../api";
import type { Server } from "../types";
import { isWindows, supportsEventLog } from "../utils/nodePlatform";
import { eventChannels, logStartRequest, type EventChannel } from "../utils/logRequest";

const props = defineProps<{ server: Server }>();

const source = ref<"journal" | "file">("journal");
const eventChannel = ref<EventChannel>("Application");
const service = ref("");
const path = ref("");
const linesN = ref(500);
const follow = ref(true);
function setFollow(value: string | number | boolean) { follow.value = !!value; }
const levelFilter = ref<"all" | "warn" | "err">("all");
const keyword = ref("");
const keywordD = ref(""); // debounce 版：避免每次按键都重算全表
let kwTimer = 0;
watch(keyword, (v) => {
  window.clearTimeout(kwTimer);
  kwTimer = window.setTimeout(() => { keywordD.value = v; }, 250);
});
const autoscroll = ref(true);
const raw = ref<string[]>([]);
const eventXml = ref("");
const hasOutput = computed(() => windows.value ? !!eventXml.value : raw.value.length > 0);
const status = ref<"idle" | "connecting" | "streaming" | "done" | "error">("idle");
const statusMsg = ref("");
const viewport = ref<HTMLDivElement>();

let ws: WebSocket | null = null;
let carry = "";
let generation = 0;
let connTimer = 0;

const servicePresets = ["nginx", "docker", "sshd", "realm", "frpc", "frps", "systemd", "cron", "kernel"];
const filePresets = [
  "/var/log/syslog", "/var/log/messages", "/var/log/auth.log",
  "/var/log/nginx/access.log", "/var/log/nginx/error.log",
  "/var/log/realm.log", "/var/log/redis/redis-server.log", "/var/log/mysql/error.log"
];

const windows = computed(() => isWindows(props.server));
const eventLogCap = computed(() => supportsEventLog(props.server));
const streamMode = computed(() => windows.value ? eventLogCap.value : !!props.server.capabilities?.log_stream);
const canStart = computed(() =>
  props.server.status === "online" && (windows.value ? eventLogCap.value :
  (source.value === "journal" || !!path.value.trim()))
);
const streamNotice = computed(() => {
  if (!streamMode.value || windows.value) return "";
  if (follow.value) return "跟随中，10 分钟或 50MB 后自动停";
  return "";
});
const statusText = computed(() => {
  switch (status.value) {
    case "idle": return "待开始";
    case "connecting": return "连接 Agent…";
    case "streaming": return !windows.value && follow.value && streamMode.value ? "实时跟随中" : "拉取中…";
    case "done": return statusMsg.value || "已结束";
    case "error": return statusMsg.value || "出错";
  }
  return "";
});

const ERR_RE = /\b(err|crit|fatal|panic|emerg)\b|\berror|\bfail/i;
const WARN_RE = /\bwarn/i;
function levelOf(t: string): "err" | "warn" | "" {
  if (ERR_RE.test(t)) return "err";
  if (WARN_RE.test(t)) return "warn";
  return "";
}
function esc(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}
const kwRe = computed(() => {
  const kw = keywordD.value.trim();
  if (!kw) return null;
  try { return new RegExp(kw.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi"); } catch { return null; }
});
// viewLines 过滤 + 高亮一次性算好；v-html 内容已转义，关键词片段再包 <mark>。
const viewLines = computed(() => {
  let out = raw.value;
  if (levelFilter.value === "err") out = out.filter((l) => levelOf(l) === "err");
  else if (levelFilter.value === "warn") out = out.filter((l) => levelOf(l) !== "");
  const re = kwRe.value;
  if (re) {
    const low = keywordD.value.trim().toLowerCase();
    out = out.filter((l) => l.toLowerCase().includes(low));
  }
  if (out.length > 5000) out = out.slice(-5000);
  return out.map((text) => {
    let html = esc(text);
    if (re) html = html.replace(re, (m) => `<mark>${m}</mark>`);
    return { html, text, level: levelOf(text) };
  });
});

function pushLine(t: string) {
  raw.value.push(t.replace(/\r$/, ""));
  if (raw.value.length > 20000) raw.value.splice(0, raw.value.length - 20000);
}
function appendChunk(data: string, flush = false) {
  carry += data;
  const parts = carry.split("\n");
  carry = flush ? "" : (parts.pop() ?? "");
  for (const p of parts) pushLine(p);
}

function resetOutput() {
  raw.value = [];
  eventXml.value = "";
  carry = "";
  statusMsg.value = "";
}

function closeWS() {
  if (ws) {
    try { ws.onclose = null; ws.close(); } catch { /* ignore */ }
    ws = null;
  }
}

async function start() {
  if (!canStart.value) return;
  const eventSnapshot = windows.value;
  const params = logStartRequest({
    eventSnapshot, eventChannel: eventChannel.value, source: source.value,
    service: service.value, path: path.value, lines: linesN.value, follow: follow.value,
  });
  const gen = ++generation;
  closeWS();
  resetOutput();
  if (!streamMode.value) { void legacyFetch(gen); return; }
  status.value = "connecting";
  const session = "logs-" + Date.now();
  let url: string;
  try {
    url = await wsLogsURL(props.server.id, session);
  } catch {
    if (gen !== generation) return;
    status.value = "error";
    statusMsg.value = "鉴权失败，请刷新重试";
    return;
  }
  if (gen !== generation) return;
  const sock = new WebSocket(url);
  ws = sock;
  sock.onopen = () => {
    if (gen !== generation) return;
    status.value = "streaming";
    window.clearTimeout(connTimer);
    sock.send(JSON.stringify(params));
  };
  sock.onmessage = (e) => {
    if (gen !== generation) return;
    try {
      const p = JSON.parse(e.data) as { data?: string; done?: boolean; err?: string };
      if (p.err) {
        status.value = "error";
        statusMsg.value = p.err;
      }
      if (p.data) {
        if (eventSnapshot) eventXml.value += p.data;
        else appendChunk(p.data);
      }
      if (p.done) {
        if (!eventSnapshot) appendChunk("", true);
        if (status.value !== "error") {
          status.value = "done";
          if (!p.err) statusMsg.value = "已结束";
        }
        closeWS();
      }
    } catch { /* 非 JSON 忽略 */ }
  };
  sock.onclose = () => {
    if (gen !== generation) return;
    if (!eventSnapshot) appendChunk("", true);
    if (status.value === "streaming" || status.value === "connecting") {
      status.value = "done";
      statusMsg.value = "连接已关闭";
    }
    ws = null;
  };
  sock.onerror = () => {
    if (gen !== generation) return;
    window.clearTimeout(connTimer);
    status.value = "error";
    statusMsg.value = "连接失败（Agent 离线或网络中断）";
  };
  // 连接 / 握手卡死时给明确反馈，否则「连接中」状态两个按钮都灰掉、无法重试。
  connTimer = window.setTimeout(() => {
    if (gen !== generation) return;
    if (status.value === "connecting") {
      status.value = "error";
      statusMsg.value = "连接超时，请检查 Agent 在线状态与版本";
      closeWS();
    }
  }, 10000);
}

function stop() {
  generation++;
  window.clearTimeout(connTimer);
  if (ws?.readyState === WebSocket.OPEN) {
    try { ws.send(JSON.stringify({ op: "stop" })); } catch { /* ignore */ }
  }
  closeWS();
  appendChunk("", true);
  if (status.value === "streaming" || status.value === "connecting") {
    status.value = "done";
    statusMsg.value = "已手动停止";
  }
}

// 旧 Agent 回退：exec 一次性拉取 + 轮询回执（与旧版页面同协议）。
async function legacyFetch(gen: number) {
  status.value = "connecting";
  try {
    const { data } = await api.post(`/servers/${props.server.id}/logs`, {
      service: source.value === "journal" ? service.value.trim() : "",
      path: source.value === "file" ? path.value.trim() : "",
      lines: linesN.value,
    });
    for (let i = 0; i < 20; i++) {
      if (gen !== generation) return;
      if (i > 0) await new Promise((r) => setTimeout(r, 2000));
      const r = await api.get(`/servers/${props.server.id}/exec/${data.trace_id}`);
      if (r.status === 202) continue;
      const d = r.data as { output?: string };
      if (d.output) appendChunk(d.output, true);
      status.value = "done";
      if (!d.output) statusMsg.value = "(无输出)";
      return;
    }
    status.value = "error";
    statusMsg.value = "Agent 超时未回（>40s），命令可能仍在执行，请稍后刷新或重试";
  } catch (e: unknown) {
    status.value = "error";
    statusMsg.value = errMsg(e, "查询失败");
  }
}

function clear() {
  resetOutput();
  status.value = "idle";
}
function download() {
  const content = windows.value ? eventXml.value : viewLines.value.map((l) => l.text).join("\n");
  const blob = new Blob([content], { type: windows.value ? "application/xml;charset=utf-8" : "text/plain;charset=utf-8" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `logs-${props.server.name}-${new Date().toISOString().slice(0, 19).replace(/[T:]/g, "-")}.${windows.value ? "xml" : "txt"}`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}
// viewLines 同时携带原文（text）与高亮 html：下载用原文，渲染用 html。
function onParamChange() {
  // 参数变化即停旧流：避免"改了服务名却还在跟旧流"的错觉。
  if (status.value === "streaming" || status.value === "connecting") stop();
  if (windows.value) resetOutput();
  status.value = "idle";
}
function onScroll() {
  const el = viewport.value;
  if (!el) return;
  autoscroll.value = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
}
function scrollToBottom() {
  const el = viewport.value;
  if (el && autoscroll.value) el.scrollTop = el.scrollHeight;
}
watch(() => raw.value.length, () => nextTick(scrollToBottom));
watch(() => eventXml.value.length, () => nextTick(scrollToBottom));
watch(() => props.server.id, () => {
  generation++;
  window.clearTimeout(connTimer);
  closeWS();
  resetOutput();
  eventChannel.value = "Application";
  status.value = "idle";
});
onUnmounted(() => {
  generation++;
  window.clearTimeout(connTimer);
  window.clearTimeout(kwTimer);
  closeWS();
});
</script>

<style scoped>
.logcard { padding: 12px 14px 8px; }
.toolbar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; margin-bottom: 10px; }
.w200 { width: 200px; } .w260 { width: 260px; } .w110 { width: 110px; } .w180 { width: 180px; }
.grow { flex: 1; }
.viewport {
  height: 56vh; overflow: auto; background: var(--term-bg); color: var(--term-fg);
  border: 1px solid var(--border); border-radius: 10px; padding: 10px 12px;
  font-size: 12px; line-height: 1.55; white-space: pre-wrap; word-break: break-all;
}
.event-xml { margin: 0; font: inherit; white-space: pre-wrap; overflow-wrap: anywhere; }
.lline { min-height: 1.2em; }
.lline.err { color: #f87171; }
.lline.warn { color: #fbbf24; }
mark { background: #fbbf2466; color: inherit; border-radius: 2px; padding: 0 1px; }
.empty { padding: 40px 0; text-align: center; }
.statusbar { display: flex; align-items: center; gap: 10px; padding: 8px 2px 4px; font-size: 12px; flex-wrap: wrap; }
.dot { width: 8px; height: 8px; border-radius: 99px; background: var(--ink-3); display: inline-block; }
.dot.streaming { background: var(--ok); animation: pulse 1.2s infinite; }
.dot.connecting { background: var(--warn); }
.dot.done { background: var(--ink-3); }
.dot.error { background: var(--bad); }
@keyframes pulse { 50% { opacity: .35; } }
.notice { color: var(--ink-3); }
.legacy { padding: 4px 2px 2px; font-size: 12px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
</style>
