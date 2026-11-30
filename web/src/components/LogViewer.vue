<template>
  <div v-if="windows && !eventLogCap" class="card">
    <el-alert title="该 Windows 节点未报告事件日志快照能力" type="info" :closable="false" />
  </div>
  <div v-else class="card logcard">
    <div class="toolbar">
      <el-radio-group v-if="!windows" v-model="source" size="small" @change="onParamChange">
        <el-radio-button label="journal">系统日志</el-radio-button>
        <el-radio-button label="file">日志文件</el-radio-button>
        <el-radio-button label="docker">Docker 容器</el-radio-button>
      </el-radio-group>
      <el-select v-if="windows" v-model="eventChannel" size="small" class="w200" @change="onParamChange" aria-label="事件日志通道">
        <el-option v-for="channel in channelOptions" :key="channel" :label="channel" :value="channel" />
      </el-select>
      <el-select v-else-if="source === 'journal'" v-model="service" size="small" filterable clearable
        allow-create default-first-option placeholder="全部服务" class="w200" @change="onParamChange">
        <el-option v-for="s in serviceOptions" :key="s" :label="s" :value="s" />
      </el-select>
      <el-select v-else-if="source === 'file'" v-model="path" size="small" filterable clearable
        allow-create default-first-option placeholder="/var/log/ 下的文件" class="w260" @change="onParamChange">
        <el-option v-for="p in fileOptions" :key="p" :label="p" :value="p" />
      </el-select>
      <el-select v-else v-model="dockerContainer" size="small" filterable clearable
        allow-create default-first-option placeholder="选择或输入容器名" class="w200" @change="onParamChange">
        <el-option v-for="c in containerOptions" :key="c" :label="c" :value="c" />
      </el-select>
      <el-select v-if="!windows && source !== 'file'" v-model="since" size="small" class="w130"
        aria-label="时间范围" @change="onParamChange">
        <el-option label="全部时间" value="all" />
        <el-option label="最近 15 分钟" value="-15m" />
        <el-option label="最近 1 小时" value="-1h" />
        <el-option label="最近 6 小时" value="-6h" />
        <el-option label="今天" value="today" />
      </el-select>
      <el-select v-model="levelFilter" size="small" class="w110" aria-label="级别过滤">
        <template v-if="windows">
          <el-option label="全部级别" value="all" />
          <el-option label="严重" value="sev" />
          <el-option label="错误" value="err" />
          <el-option label="警告" value="warn" />
          <el-option label="信息" value="info" />
          <el-option label="详细" value="verbose" />
        </template>
        <template v-else>
          <el-option label="全部级别" value="all" />
          <el-option label="警告+" value="warn" />
          <el-option label="仅错误" value="err" />
        </template>
      </el-select>
      <el-input v-model="keyword" size="small" clearable placeholder="关键词过滤/高亮" class="w180" />
      <el-tooltip content="按正则表达式匹配；语法无效时自动回退字面匹配" placement="top">
        <el-checkbox v-model="regexMode" size="small">正则</el-checkbox>
      </el-tooltip>
      <span v-if="regexError" class="kw-err">{{ regexError }}</span>
      <span class="grow"></span>
      <el-tooltip content="重新发现日志源" placement="top">
        <el-button size="small" :loading="srcLoading" @click="fetchLogSources(true)">刷新列表</el-button>
      </el-tooltip>
      <el-button size="small" type="primary" :disabled="!canStart || status === 'connecting' || status === 'streaming'"
        :loading="status === 'connecting'" @click="start">开始</el-button>
      <el-button size="small" :disabled="status !== 'streaming' && status !== 'connecting'" @click="stop">停止</el-button>
      <el-dropdown trigger="click">
        <el-button size="small">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item>
              <span class="dd-row"><span>行数</span>
                <el-select v-model="linesN" size="small" class="w110" @change="onParamChange">
                  <el-option v-for="n in [200, 500, 1000, 2000, 5000]" :key="n" :label="windows ? `最近 ${n} 条事件` : `尾 ${n} 行`" :value="n" />
                </el-select>
              </span>
            </el-dropdown-item>
            <el-dropdown-item v-if="windows">
              <span class="dd-row"><span>自动刷新</span>
                <el-select v-model="autoRefresh" size="small" class="w110" aria-label="自动刷新间隔">
                  <el-option label="关" :value="0" />
                  <el-option label="30s" :value="30" />
                  <el-option label="60s" :value="60" />
                </el-select>
              </span>
            </el-dropdown-item>
            <el-dropdown-item v-if="!windows">
              <span class="dd-row"><span>跟随</span>
                <el-switch :model-value="follow" size="small" :disabled="!streamMode" @change="setFollow" />
              </span>
            </el-dropdown-item>
            <el-dropdown-item v-if="windows">
              <span class="dd-row"><span>视图</span>
                <el-radio-group v-model="xmlView" size="small" aria-label="事件展示方式">
                  <el-radio-button label="table">表格</el-radio-button>
                  <el-radio-button label="xml">原始 XML</el-radio-button>
                </el-radio-group>
              </span>
            </el-dropdown-item>
            <el-dropdown-item divided :disabled="!hasOutput" @click="download">
              <span>下载</span>
            </el-dropdown-item>
            <el-dropdown-item :disabled="!hasOutput" @click="clear">
              <span>清屏</span>
            </el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </div>

    <div ref="viewport" class="viewport mono" @scroll="onScroll">
      <template v-if="windows">
        <template v-if="eventXml">
          <template v-if="xmlView === 'table' && eventParseOk">
            <div v-if="viewEvents.length" class="evtable">
              <div class="evhead" aria-hidden="true">
                <span class="evc-caret"></span>
                <span class="evc-time">时间</span>
                <span class="evc-lvl">级别</span>
                <span class="evc-id">EventID</span>
                <span class="evc-src">来源</span>
                <span class="evc-msg">内容</span>
              </div>
              <template v-for="ev in viewEvents" :key="ev.idx">
                <div class="evrow" role="button" tabindex="0" @click="toggleExpand(ev.idx)" @keydown.enter.prevent="toggleExpand(ev.idx)">
                  <span class="evc-caret">{{ expanded.has(ev.idx) ? "▾" : "▸" }}</span>
                  <span class="evc-time">{{ ev.time || "—" }}</span>
                  <span class="evc-lvl"><span class="evlvl" :class="ev.levelCls">{{ ev.levelText }}</span></span>
                  <span class="evc-id">{{ ev.eventId || "—" }}</span>
                  <span class="evc-src" :title="ev.provider">{{ ev.provider || "—" }}</span>
                  <span class="evc-msg" :title="ev.summary" v-html="ev.summaryHtml"></span>
                </div>
                <pre v-if="expanded.has(ev.idx)" class="evfull" @click.stop>{{ ev.xml }}</pre>
              </template>
            </div>
            <div v-else class="empty muted">{{ eventPending ? "解析事件中…" : "暂无日志" }}</div>
          </template>
          <template v-else>
            <el-alert v-if="xmlView === 'table'" type="warning" :closable="false"
              title="事件 XML 解析失败，已降级显示原文" class="mb8" />
            <pre class="event-xml">{{ eventXml }}</pre>
          </template>
        </template>
        <div v-else class="empty muted">{{ status === "idle" ? "暂无日志" : "（暂无事件快照）" }}</div>
      </template>
      <template v-else>
        <div v-for="(l, i) in viewLines" :key="i" class="lline" :class="l.level" v-html="l.html"></div>
        <div v-if="!viewLines.length" class="empty muted">
          {{ status === "idle" ? "暂无日志" : "（无匹配行）" }}
        </div>
      </template>
    </div>

    <div class="statusbar muted">
      <span class="dot" :class="status"></span><span>{{ statusText }}</span>
      <span v-if="streamNotice" class="notice">{{ streamNotice }}</span>
      <span v-if="retryInfo" class="retry">{{ retryInfo }}</span>
      <el-button v-if="canContinueFollow" size="small" text type="primary" @click="continueFollow">继续跟随</el-button>
      <span class="grow"></span>
      <span v-if="windows">
        总计 {{ allEvents.length }} 条<template v-if="filteredEvents.length !== allEvents.length"> · 匹配 {{ filteredEvents.length }} 条</template><template v-if="eventTruncated && xmlView === 'table'">（视图仅渲染最近 5000 条）</template>
      </span>
      <span v-else>
        总计 {{ raw.length }} 行<template v-if="filteredLines.length !== raw.length"> · 匹配 {{ filteredLines.length }} 行</template><template v-if="truncated">（视图仅渲染最近 5000 行）</template>
      </span>
      <el-checkbox v-model="autoscroll" size="small">自动滚动</el-checkbox>
    </div>
    <div v-if="!windows && !streamMode" class="legacy muted">
      当前 Agent 不支持实时跟随，已改为一次性拉取
    </div>
  </div>
</template>

<script setup lang="ts">
// 日志查看器：单机「日志」tab 与全局「日志中心」共用。
// 新 Agent（0.3.0+）走 /ws/logs 流式通道（实时跟随/停止/断线自动重连）；
// 旧 Agent 自动回退 POST /servers/:id/logs 一次性拉取，体验降级不缺功能。
// Windows 事件日志快照由 DOMParser 解析为结构化表格（失败降级原文）。
import { computed, nextTick, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { api, errMsg, wsLogsURL } from "../api";
import type { Server } from "../types";
import { isWindows, supportsEventLog } from "../utils/nodePlatform";
import { eventChannels, logStartRequest, type EventChannel } from "../utils/logRequest";
import { ElMessage } from "element-plus";
import { ArrowDown } from "@element-plus/icons-vue";
import { escapeHTML } from "../utils/escapeHTML";

const props = defineProps<{ server: Server }>();

const route = useRoute();
const initialService = typeof route.query.service === "string" ? route.query.service : "";
const initialSource = typeof route.query.source === "string" ? route.query.source : "";
const initialPath = typeof route.query.path === "string" ? route.query.path : "";
const initialDocker = initialSource === "docker" ? initialService : "";

const RENDER_LIMIT = 5000;
const MAX_RETRY = 5;
const RETRY_DELAYS = [1500, 3000, 6000, 10000, 15000];

const source = ref<"journal" | "file" | "docker">(
  initialSource === "docker" ? "docker" : initialSource === "file" ? "file" : "journal"
);
const eventChannel = ref<EventChannel>("Application");
const service = ref(initialSource === "docker" ? "" : initialService);
const path = ref(initialPath);
const dockerContainer = ref(initialDocker);

const linesN = ref(500);
const follow = ref(true);
const since = ref<"all" | "-15m" | "-1h" | "-6h" | "today">("all");
function setFollow(value: string | number | boolean) { follow.value = !!value; }
const levelFilter = ref<string>("all");
const keyword = ref("");
const regexMode = ref(false);
const keywordD = ref(""); // debounce 版：避免每次按键都重算全表
let kwTimer = 0;
watch(keyword, (v) => {
  window.clearTimeout(kwTimer);
  kwTimer = window.setTimeout(() => { keywordD.value = v; }, 250);
});
const autoscroll = ref(true);
const raw = ref<string[]>([]);
const eventXml = ref("");
// 快照分块到达，逐块全量重解析代价高：debounce 后再算表格。
const eventXmlD = ref("");
const xmlView = ref<"table" | "xml">("table");
const expanded = ref<Set<number>>(new Set());
const autoRefresh = ref<number>(0);
const hasOutput = computed(() => windows.value ? !!eventXml.value : raw.value.length > 0);
const status = ref<"idle" | "connecting" | "streaming" | "done" | "error">("idle");
const statusMsg = ref("");
const viewport = ref<HTMLDivElement>();
const retryInfo = ref("");
const reconnectAttempts = ref(0);

let ws: WebSocket | null = null;
let carry = "";
let generation = 0;
let connTimer = 0;
let stableTimer = 0;
let retryTimer = 0;
let autoTimer = 0;
let manualStop = false;
let businessError = false;
let activeParams: Record<string, unknown> | null = null;
let activeSnapshot = false;

const servicePresets = ["nginx", "docker", "sshd", "realm", "frpc", "frps", "systemd", "cron", "kernel"];
const filePresets = [
  "/var/log/syslog", "/var/log/messages", "/var/log/auth.log",
  "/var/log/nginx/access.log", "/var/log/nginx/error.log",
  "/var/log/realm.log", "/var/log/redis/redis-server.log", "/var/log/mysql/error.log"
];

// —— 日志源动态发现（GET /servers/:id/log-sources）——
// 新 Agent 返回 services/files/containers/channels；旧 Agent 返回 supported:false
// 或 404/报错时静默回退静态预设，下拉选项保持一期行为不变。
interface LogSources {
  supported?: boolean;
  services?: string[];
  files?: string[];
  containers?: string[];
  channels?: string[];
}
const discovered = ref<LogSources | null>(null);
const srcLoading = ref(false);
function uniqMerge(primary: string[] | undefined, preset: string[]): string[] {
  const out = [...(primary || [])];
  for (const p of preset) if (!out.includes(p)) out.push(p);
  return out;
}
const serviceOptions = computed(() =>
  discovered.value?.services?.length ? uniqMerge(discovered.value.services, servicePresets) : servicePresets
);
const fileOptions = computed(() =>
  discovered.value?.files?.length ? uniqMerge(discovered.value.files, filePresets) : filePresets
);
const containerOptions = computed(() => discovered.value?.containers ?? []);
const channelOptions = computed(() =>
  discovered.value?.channels?.length ? uniqMerge(discovered.value.channels, [...eventChannels]) : [...eventChannels]
);

let srcGeneration = 0;
async function fetchLogSources(manual = false) {
  const serverId = props.server.id;
  const gen = ++srcGeneration;
  srcLoading.value = true;
  try {
    const { data } = await api.get<LogSources>(`/servers/${encodeURIComponent(serverId)}/log-sources`, { timeout: 15000 });
    if (gen !== srcGeneration) return;
    if (!data || data.supported === false) {
      discovered.value = null;
      if (manual) ElMessage.info("当前 Agent 版本不支持自动发现日志源，继续使用内置预设");
      return;
    }
    discovered.value = data;
    if (manual) ElMessage.success("已刷新日志源");
  } catch {
    // 旧 Agent / 超时：静默回退静态预设，不打扰用户。
    if (gen !== srcGeneration) return;
    discovered.value = null;
    if (manual) ElMessage.info("日志源发现不可用，已回退内置预设");
  } finally {
    if (gen === srcGeneration) srcLoading.value = false;
  }
}

const windows = computed(() => isWindows(props.server));
const eventLogCap = computed(() => supportsEventLog(props.server));
const streamMode = computed(() => windows.value ? eventLogCap.value : !!props.server.capabilities?.log_stream);
const canStart = computed(() => {
  if (props.server.status !== "online") return false;
  if (windows.value) return eventLogCap.value;
  if (source.value === "docker") return !!dockerContainer.value.trim() && streamMode.value;
  return source.value === "journal" || !!path.value.trim();
});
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
const canContinueFollow = computed(() =>
  status.value === "done" && !windows.value && streamMode.value && follow.value
);

// —— 搜索：正则开关 + 非法语法回退字面匹配 ——
const keywordTrim = computed(() => keywordD.value.trim());
const regexError = computed(() => {
  if (!regexMode.value || !keywordTrim.value) return "";
  try { new RegExp(keywordTrim.value); return ""; } catch { return "正则语法无效，已回退字面匹配"; }
});
function literalPattern(kw: string): string {
  return kw.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}
const searchTestRe = computed<RegExp | null>(() => {
  const kw = keywordTrim.value;
  if (!kw) return null;
  if (regexMode.value) {
    try { return new RegExp(kw, "i"); } catch { /* fall through */ }
  }
  return new RegExp(literalPattern(kw), "i");
});
const searchHiRe = computed<RegExp | null>(() => {
  const kw = keywordTrim.value;
  if (!kw) return null;
  if (regexMode.value) {
    try { return new RegExp(kw, "gi"); } catch { /* fall through */ }
  }
  return new RegExp(literalPattern(kw), "gi");
});
// 先在原文上分段命中，再逐段转义拼接：既避免 XSS，也避免标记切断 HTML 实体。
function highlight(text: string): string {
  const src = searchHiRe.value;
  if (!src) return escapeHTML(text);
  const re = new RegExp(src.source, "gi");
  let out = "";
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text))) {
    out += escapeHTML(text.slice(last, m.index));
    if (m[0].length) out += `<mark>${escapeHTML(m[0])}</mark>`;
    last = m.index + m[0].length;
    if (!m[0].length) {
      if (re.lastIndex >= text.length) break;
      out += escapeHTML(text[re.lastIndex]);
      last = ++re.lastIndex;
    }
  }
  out += escapeHTML(text.slice(last));
  return out;
}

// —— Windows 事件日志解析 ——
type ParsedEvent = {
  idx: number;
  time: string;
  level: number;
  levelText: string;
  levelCls: string;
  eventId: string;
  provider: string;
  summary: string;
  summaryHtml: string;
  xml: string;
  haystack: string;
};
const LEVEL_TEXT: Record<number, string> = { 1: "严重", 2: "错误", 3: "警告", 4: "信息", 5: "详细" };
const LEVEL_CLS: Record<number, string> = { 1: "sev", 2: "err", 3: "warn", 4: "info", 5: "verbose" };

function firstBy(root: Element | Document, name: string): Element | null {
  const ns = root.getElementsByTagNameNS("*", name);
  if (ns.length) return ns[0];
  const plain = root.getElementsByTagName(name);
  return plain.length ? plain[0] : null;
}
function formatEventTime(s: string): string {
  if (!s) return "";
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})/.exec(s);
  return m ? `${m[1]}-${m[2]}-${m[3]} ${m[4]}:${m[5]}:${m[6]}` : s;
}
function collapse(s: string): string {
  return (s || "").replace(/\s+/g, " ").trim();
}
function safeSerialize(el: Element): string {
  try { return new XMLSerializer().serializeToString(el); } catch { return el.outerHTML || ""; }
}
function eventDataText(node: Element): string {
  const parts: string[] = [];
  const holders = [firstBy(node, "EventData"), firstBy(node, "UserData")].filter(Boolean) as Element[];
  for (const holder of holders) {
    const datas = Array.from(holder.getElementsByTagNameNS("*", "Data"));
    const items: Element[] = datas.length ? datas : Array.from(holder.children);
    for (const d of items) {
      const val = collapse(d.textContent || "");
      if (!val) continue;
      const name = d.getAttribute("Name") || "";
      parts.push(name ? `${name}=${val}` : val);
    }
  }
  return parts.join(" | ");
}
function parseOneEvent(node: Element, idx: number): ParsedEvent {
  let time = "", level = 0, eventId = "", provider = "";
  try {
    const sys = firstBy(node, "System");
    if (sys) {
      const tc = firstBy(sys, "TimeCreated");
      time = formatEventTime(tc?.getAttribute("SystemTime") || "");
      const lvText = collapse(firstBy(sys, "Level")?.textContent || "");
      level = parseInt(lvText, 10) || 0;
      const idEl = firstBy(sys, "EventID");
      eventId = collapse(idEl?.textContent || "");
      const prov = firstBy(sys, "Provider");
      provider = prov?.getAttribute("Name") || prov?.getAttribute("EventSourceName") || "";
    }
    if (!eventId) eventId = collapse(firstBy(node, "EventID")?.textContent || "");
  } catch { /* 单条解析失败按原文兜底 */ }

  let message = "";
  try {
    const ri = firstBy(node, "RenderingInfo");
    if (ri) message = collapse(firstBy(ri, "Message")?.textContent || "");
  } catch { /* ignore */ }
  let dataText = "";
  try { dataText = eventDataText(node); } catch { /* ignore */ }

  const xml = safeSerialize(node);
  const summary = message || dataText || collapse(xml).slice(0, 300);
  const levelText = LEVEL_TEXT[level] || "未知";
  const levelCls = LEVEL_CLS[level] || "";
  return {
    idx, time, level, levelText, levelCls, eventId, provider, summary,
    summaryHtml: "", xml,
    haystack: `${time} ${levelText} ${eventId} ${provider} ${summary}`,
  };
}
function tryParseXml(s: string): Document | null {
  try {
    const doc = new DOMParser().parseFromString(s, "application/xml");
    const root = doc.documentElement;
    if (root && root.nodeName === "parsererror") return null;
    if (doc.getElementsByTagNameNS("*", "parsererror").length) return null;
    if (doc.getElementsByTagName("parsererror").length) return null;
    return doc;
  } catch {
    return null;
  }
}
function collectEventNodes(doc: Document): Element[] {
  // 只收顶层事件节点，避免嵌套引用（如 <Event>…<Event>）被重复计数。
  const out: Element[] = [];
  let node: Element | null = doc.documentElement;
  if (!node) return out;
  if (node.localName === "Event" || node.nodeName === "Event") return [node];
  for (const el of Array.from(node.children)) {
    if (el.localName === "Event" || el.nodeName === "Event") out.push(el);
  }
  return out;
}
// 兼容三种后端输出：单根 <Events>…</Events>、直接拼接的多个 <Event> 根节点，
// 以及带日志头/尾噪声的拼接串。
function parseEventXml(text: string): { ok: boolean; events: ParsedEvent[] } {
  const body = text.trim();
  if (!body) return { ok: true, events: [] };
  const candidates: string[] = [body];
  const first = body.indexOf("<Event");
  const last = body.lastIndexOf("</Event>");
  if (first >= 0 && last > first) {
    candidates.push(body.slice(first, last + "</Event>".length));
  }
  for (const cand of candidates) {
    const clean = cand.replace(/<\?xml[^>]*\?>/gi, "").trim();
    let doc = tryParseXml(clean);
    let nodes = doc ? collectEventNodes(doc) : [];
    if (!nodes.length && doc && /^(Events|Event)$/.test(doc.documentElement?.localName || "")) {
      // 结构合法但没有事件：视为空快照，而不是解析失败。
      return { ok: true, events: [] };
    }
    if (!nodes.length) {
      doc = tryParseXml(`<Events>${clean}</Events>`);
      nodes = doc ? collectEventNodes(doc) : [];
    }
    if (!nodes.length) continue;
    const events: ParsedEvent[] = [];
    nodes.forEach((node, idx) => {
      try {
        events.push(parseOneEvent(node, idx));
      } catch {
        const xml = safeSerialize(node);
        events.push({
          idx, time: "", level: 0, levelText: "未知", levelCls: "",
          eventId: "", provider: "", summary: collapse(xml).slice(0, 300),
          summaryHtml: "", xml, haystack: xml,
        });
      }
    });
    return { ok: true, events };
  }
  return { ok: false, events: [] };
}

const parsed = computed(() => parseEventXml(eventXmlD.value));
const eventPending = computed(() => !!eventXml.value && !eventXmlD.value);
const allEvents = computed(() => parsed.value.events);
const eventParseOk = computed(() => parsed.value.ok);
function levelMatch(ev: ParsedEvent): boolean {
  switch (levelFilter.value) {
    case "all": return true;
    case "sev": return ev.level === 1;
    case "err": return ev.level === 2;
    case "warn": return ev.level === 3;
    case "info": return ev.level === 4;
    case "verbose": return ev.level === 5;
  }
  return true;
}
const filteredEvents = computed(() => {
  let list = allEvents.value;
  if (levelFilter.value !== "all") list = list.filter(levelMatch);
  const test = searchTestRe.value;
  if (test) list = list.filter((ev) => test.test(ev.haystack));
  return list;
});
const eventTruncated = computed(() => filteredEvents.value.length > RENDER_LIMIT);
const viewEvents = computed(() =>
  filteredEvents.value.slice(-RENDER_LIMIT).map((ev) => ({ ...ev, summaryHtml: highlight(ev.summary) }))
);

const ERR_RE = /\b(err|crit|fatal|panic|emerg)\b|\berror|\bfail/i;
const WARN_RE = /\bwarn/i;
function levelOf(t: string): "err" | "warn" | "" {
  if (ERR_RE.test(t)) return "err";
  if (WARN_RE.test(t)) return "warn";
  return "";
}
const filteredLines = computed(() => {
  let out = raw.value;
  if (levelFilter.value === "err") out = out.filter((l) => levelOf(l) === "err");
  else if (levelFilter.value === "warn") out = out.filter((l) => levelOf(l) !== "");
  const test = searchTestRe.value;
  if (test) out = out.filter((l) => test.test(l));
  return out;
});
const truncated = computed(() => filteredLines.value.length > RENDER_LIMIT);
const viewLines = computed(() =>
  filteredLines.value.slice(-RENDER_LIMIT).map((text) => ({
    html: highlight(text),
    text,
    level: levelOf(text),
  }))
);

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
  eventXmlD.value = "";
  carry = "";
  statusMsg.value = "";
  expanded.value = new Set<number>();
}

function closeWS() {
  window.clearTimeout(stableTimer);
  if (ws) {
    try { ws.onclose = null; ws.close(); } catch { /* ignore */ }
    ws = null;
  }
}

function friendlyErr(msg: string): string {
  if (/event output limit exceeded/i.test(msg)) {
    return "事件输出超出上限：请把「最近 N 条事件」调小后重试";
  }
  return msg;
}

function shouldFollow(): boolean {
  return !!activeParams && activeParams.follow === true && streamMode.value && !activeSnapshot;
}

function scheduleReconnect(gen: number) {
  if (gen !== generation) return;
  window.clearTimeout(retryTimer);
  if (reconnectAttempts.value >= MAX_RETRY) {
    retryInfo.value = "";
    status.value = "error";
    statusMsg.value = `连接中断，已自动重试 ${MAX_RETRY} 次仍未恢复`;
    return;
  }
  const delay = RETRY_DELAYS[Math.min(reconnectAttempts.value, RETRY_DELAYS.length - 1)];
  reconnectAttempts.value += 1;
  status.value = "connecting";
  retryInfo.value = `连接断开，${(delay / 1000).toFixed(delay % 1000 ? 1 : 0)} 秒后重连（${reconnectAttempts.value}/${MAX_RETRY}）`;
  retryTimer = window.setTimeout(() => { void openSocket(gen); }, delay);
}

async function openSocket(gen: number) {
  if (gen !== generation) return;
  status.value = "connecting";
  if (reconnectAttempts.value > 0) {
    retryInfo.value = `重连中（${reconnectAttempts.value}/${MAX_RETRY}）`;
  }
  const session = "logs-" + Date.now() + "-" + reconnectAttempts.value;
  let url: string;
  try {
    // 每次（重）连接都换一张新 ticket，避免过期票复用。
    url = await wsLogsURL(props.server.id, session);
  } catch {
    if (gen !== generation) return;
    status.value = "error";
    statusMsg.value = "鉴权失败，请刷新重试";
    retryInfo.value = "";
    return;
  }
  if (gen !== generation) return;
  const sock = new WebSocket(url);
  ws = sock;
  sock.onopen = () => {
    if (gen !== generation) return;
    status.value = "streaming";
    retryInfo.value = reconnectAttempts.value ? `已重连（第 ${reconnectAttempts.value} 次）` : "";
    window.clearTimeout(connTimer);
    // 连接稳定存活 45s 才清零重试计数：避免“连上即断”把 5 次配额空转掉。
    window.clearTimeout(stableTimer);
    stableTimer = window.setTimeout(() => {
      if (gen === generation && status.value === "streaming") reconnectAttempts.value = 0;
    }, 45000);
    try { sock.send(JSON.stringify(activeParams)); } catch { /* ignore */ }
  };
  sock.onmessage = (e) => {
    if (gen !== generation) return;
    try {
      const p = JSON.parse(e.data) as { data?: string; done?: boolean; err?: string };
      if (p.err) {
        businessError = true;
        status.value = "error";
        statusMsg.value = friendlyErr(p.err);
      }
      if (p.data) {
        if (activeSnapshot) eventXml.value += p.data;
        else appendChunk(p.data);
      }
      if (p.done) {
        if (!activeSnapshot) appendChunk("", true);
        window.clearTimeout(connTimer);
        if (!p.err) {
          status.value = "done";
          statusMsg.value = "已结束";
          retryInfo.value = "";
        }
        closeWS();
      }
    } catch { /* 非 JSON 忽略 */ }
  };
  sock.onclose = () => {
    if (gen !== generation) return;
    window.clearTimeout(connTimer);
    if (ws === sock) ws = null;
    if (!activeSnapshot) appendChunk("", true);
    if (manualStop || businessError) return;
    if (status.value !== "streaming" && status.value !== "connecting") return;
    if (!shouldFollow()) {
      status.value = "done";
      statusMsg.value = "连接已关闭";
      return;
    }
    scheduleReconnect(gen);
  };
  sock.onerror = () => {
    if (gen !== generation) return;
    // 跟随模式下交给 onclose 统一走退避重连，避免覆盖状态。
    if (shouldFollow()) return;
    window.clearTimeout(connTimer);
    status.value = "error";
    statusMsg.value = "连接失败（Agent 离线或网络中断）";
  };
  // 连接 / 握手卡死时给明确反馈；跟随模式则自动重连。
  connTimer = window.setTimeout(() => {
    if (gen !== generation) return;
    if (status.value !== "connecting") return;
    if (shouldFollow()) {
      retryInfo.value = "连接超时，准备重连…";
      try { sock.close(); } catch { /* ignore */ }
    } else {
      status.value = "error";
      statusMsg.value = "连接超时，请检查 Agent 在线状态与版本";
      closeWS();
    }
  }, 10000);
}

// 组装 WS start 载荷：docker 源走 {source:"docker", service:容器名}；
// journal/docker 附带 since（file 与 eventlog 不支持时间范围，显式不发）。
function buildStartParams(followNow: boolean) {
  if (!windows.value && source.value === "docker") {
    const req: Record<string, unknown> = {
      op: "start", source: "docker", service: dockerContainer.value.trim(),
      path: "", lines: linesN.value, follow: followNow,
    };
    if (since.value !== "all") req.since = since.value;
    return req;
  }
  const base = logStartRequest({
    eventSnapshot: windows.value, eventChannel: eventChannel.value,
    source: source.value === "file" ? "file" : "journal",
    service: service.value, path: path.value, lines: linesN.value, follow: followNow,
  });
  if (!windows.value && source.value === "journal" && since.value !== "all") {
    return { ...base, since: since.value };
  }
  return base;
}

async function start() {
  if (!canStart.value) return;
  manualStop = false;
  businessError = false;
  reconnectAttempts.value = 0;
  retryInfo.value = "";
  window.clearTimeout(retryTimer);
  activeSnapshot = windows.value;
  activeParams = buildStartParams(follow.value);
  const gen = ++generation;
  closeWS();
  resetOutput();
  if (!streamMode.value) { void legacyFetch(gen); return; }
  await openSocket(gen);
}

function refresh() {
  if (status.value === "streaming" || status.value === "connecting") stop();
  void start();
}

// 一键「继续跟随」：流结束/10 分钟到期后重开 WS，保留已收到的日志继续追加。
function continueFollow() {
  if (!canContinueFollow.value) return;
  manualStop = false;
  businessError = false;
  reconnectAttempts.value = 0;
  retryInfo.value = "";
  window.clearTimeout(retryTimer);
  activeSnapshot = false;
  activeParams = buildStartParams(true);
  const gen = ++generation;
  closeWS();
  carry = "";
  statusMsg.value = "";
  void openSocket(gen);
}

function stop() {
  manualStop = true;
  generation++;
  window.clearTimeout(connTimer);
  window.clearTimeout(retryTimer);
  retryInfo.value = "";
  reconnectAttempts.value = 0;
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
function toggleExpand(idx: number) {
  const next = new Set(expanded.value);
  if (next.has(idx)) next.delete(idx);
  else next.add(idx);
  expanded.value = next;
}
function sanitizeName(s: string): string {
  return s.replace(/[\\/:*?"<>|\s]+/g, "_").slice(0, 80) || "logs";
}
const sourceLabel = computed(() => {
  if (windows.value) return `eventlog-${eventChannel.value}`;
  if (source.value === "file") {
    const base = path.value.trim().split("/").pop() || "log";
    return `file-${base}`;
  }
  if (source.value === "docker") return `docker-${dockerContainer.value.trim() || "all"}`;
  return `journal-${service.value.trim() || "all"}`;
});
function download() {
  // 导出完整原始内容（非过滤后的视图），文件名带来源与时间戳。
  const content = windows.value ? eventXml.value : raw.value.join("\n");
  const blob = new Blob([content], { type: windows.value ? "application/xml;charset=utf-8" : "text/plain;charset=utf-8" });
  const a = document.createElement("a");
  const stamp = new Date().toISOString().slice(0, 19).replace(/[T:]/g, "-");
  a.href = URL.createObjectURL(blob);
  a.download = `logs-${sanitizeName(props.server.name)}-${sanitizeName(sourceLabel.value)}-${stamp}.${windows.value ? "xml" : "txt"}`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}
// 参数变化即停旧流：避免"改了服务名却还在跟旧流"的错觉。
function onParamChange() {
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
let evTimer = 0;
watch(eventXml, (v) => {
  window.clearTimeout(evTimer);
  evTimer = window.setTimeout(() => { eventXmlD.value = v; }, 250);
});
// 自动刷新：关闭 / 30s / 60s；切机与卸载时清理。
watch(autoRefresh, () => {
  window.clearInterval(autoTimer);
  autoTimer = 0;
  if (!autoRefresh.value) return;
  autoTimer = window.setInterval(() => {
    if (status.value === "connecting" || status.value === "streaming") return;
    refresh();
  }, autoRefresh.value * 1000);
});
watch(windows, () => {
  levelFilter.value = "all";
  xmlView.value = "table";
});
watch(() => props.server.id, () => {
  generation++;
  window.clearTimeout(connTimer);
  window.clearTimeout(retryTimer);
  window.clearInterval(autoTimer);
  autoTimer = 0;
  autoRefresh.value = 0;
  window.clearTimeout(evTimer);
  closeWS();
  resetOutput();
  eventChannel.value = "Application";
  service.value = "";
  path.value = "";
  dockerContainer.value = "";
  since.value = "all";
  discovered.value = null;
  srcGeneration++;
  reconnectAttempts.value = 0;
  retryInfo.value = "";
  status.value = "idle";
  // 切机后重新发现日志源（旧 Agent 静默回退静态预设）。
  void fetchLogSources();
});
// 首次挂载即发现日志源；route.query 指定的初始来源保留不动。
void fetchLogSources();
onUnmounted(() => {
  generation++;
  window.clearTimeout(connTimer);
  window.clearTimeout(retryTimer);
  window.clearInterval(autoTimer);
  window.clearTimeout(kwTimer);
  window.clearTimeout(evTimer);
  closeWS();
});
</script>

<style scoped>
.logcard { padding: 12px 14px 8px; }
.toolbar { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; margin-bottom: 10px; }
.w200 { width: 200px; } .w260 { width: 260px; } .w110 { width: 110px; } .w180 { width: 180px; }
.w130 { width: 130px; }
.grow { flex: 1; }
.viewport {
  height: 56vh; overflow: auto; background: var(--term-bg); color: var(--term-fg);
  border: 1px solid var(--border); border-radius: 10px; padding: 10px 12px;
  font-size: 12px; line-height: 1.55; white-space: pre-wrap; word-break: break-all;
}
.event-xml { margin: 0; font: inherit; white-space: pre-wrap; overflow-wrap: anywhere; }
.lline { min-height: 1.2em; }
.lline.err { color: var(--bad); }
.lline.warn { color: var(--warn); }
:deep(mark) { background: var(--warn-bg); color: inherit; border-radius: 2px; padding: 0 1px; }
.empty { padding: 40px 0; text-align: center; }
.statusbar { display: flex; align-items: center; gap: 10px; padding: 8px 2px 4px; font-size: 12px; flex-wrap: wrap; }
.dot { width: 8px; height: 8px; border-radius: 99px; background: var(--ink-3); display: inline-block; }
.dot.streaming { background: var(--ok); animation: pulse 1.2s infinite; }
.dot.connecting { background: var(--warn); }
.dot.done { background: var(--ink-3); }
.dot.error { background: var(--bad); }
@keyframes pulse { 50% { opacity: .35; } }
.notice { color: var(--ink-3); }
.retry { color: var(--warn); }
.kw-err { color: var(--warn); font-size: 12px; }
.legacy { padding: 4px 2px 2px; font-size: 12px; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }

/* —— Windows 事件表格 —— */
.evtable { display: flex; flex-direction: column; white-space: normal; word-break: normal; }
.evhead, .evrow {
  display: grid; gap: 6px; align-items: center; padding: 4px 2px;
  grid-template-columns: 14px 148px 58px 78px 150px minmax(0, 1fr);
}
.evhead {
  position: sticky; top: -10px; z-index: 1; color: var(--ink-3); font-size: 11px;
  background: var(--term-bg); border-bottom: 1px solid var(--border);
}
.evrow { cursor: pointer; border-bottom: 1px solid var(--border); }
.evrow:hover { background: var(--hover); }
.evrow:focus-visible { outline: 1px solid var(--border); outline-offset: -1px; }
.evc-caret { color: var(--ink-3); font-size: 10px; }
.evc-time, .evc-id { font-variant-numeric: tabular-nums; white-space: nowrap; }
.evc-src, .evc-msg { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.evlvl {
  display: inline-block; min-width: 40px; text-align: center; padding: 0 6px;
  border-radius: 6px; font-size: 11px; line-height: 18px;
  background: var(--hover); color: var(--ink-2);
}
.evlvl.sev, .evlvl.err { background: var(--bad-bg); color: var(--bad); }
.evlvl.warn { background: var(--warn-bg); color: var(--warn); }
.dd-row { display: inline-flex; align-items: center; gap: 8px; }
.dd-row > span:first-child { color: var(--ink-3); font-size: 12px; }
.evfull {
  margin: 4px 0 8px; padding: 8px 10px; font-size: 11px; white-space: pre-wrap;
  overflow-wrap: anywhere; background: var(--hover);
  border: 1px solid var(--border); border-radius: 8px;
}
.mb8 { margin-bottom: 8px; }
</style>
