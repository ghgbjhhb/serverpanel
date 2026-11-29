<template>
  <PageHead v-if="isGlobalView" title="Web 终端" desc="多服务器全功能实时 SSH / PTY 命令行终端">
    <template #icon><TerminalSquare class="hicon text-brand" /></template>
    <template #actions>
      <div class="term-head-controls">
        <span class="lbl-srv">目标服务器：</span>
        <el-select
          v-model="activeServerId"
          placeholder="选择服务器"
          filterable
          style="width: 230px"
          @change="onServerChange"
        >
          <el-option
            v-for="s in serverList"
            :key="s.id"
            :label="`${s.name || s.hostname || s.id} (${s.status === 'online' ? '在线' : '离线'})`"
            :value="s.id"
            :disabled="s.status !== 'online'"
          />
        </el-select>
      </div>
    </template>
  </PageHead>

  <div v-if="blocked" class="card">
    <p>{{ serverInfo && !supportsTerminal(serverInfo) ? '该节点未报告交互终端能力。' : '目标服务器未在线或连接异常，无法打开终端。' }}</p>
    <el-button type="primary" size="small" @click="retry">重试连接</el-button>
  </div>
  <template v-else>
    <div class="sharebar">
      <div v-if="!isWindows(serverInfo)" class="sharebar-left">
        <el-button type="primary" plain size="small" :disabled="!shareCap" @click="openShare">临时远程链接</el-button>
        <span v-if="opened && !shareCap" class="muted">需 Agent 0.6.0+</span>
      </div>
      <div class="term-actions">
        <!-- 字体缩放控制 -->
        <div class="font-controls">
          <button class="t-btn" title="减小字体" @click="adjustFontSize(-1)">A-</button>
          <span class="t-font-lbl">{{ fontSize }}px</span>
          <button class="t-btn" title="增大字体" @click="adjustFontSize(1)">A+</button>
        </div>
        <el-button size="small" @click="clearTerminal">清屏</el-button>
        <el-button size="small" @click="retry">重连</el-button>
        <span class="conn-status" :class="{ on: connected }"><span class="dot"></span>{{ connected ? "已连接" : "重连中" }}</span>
        <el-button size="small" @click="toggleFullscreen">{{ isFullscreen ? '退出全屏 (Esc)' : '全屏终端' }}</el-button>
      </div>
    </div>

    <!-- 连接提示栏 -->
    <div class="conn-hint" :class="{ 'is-on': connected }">
      <span class="conn-hint-dot"></span>
      <span>{{ connected ? '终端已连接，可直接输入命令' : '正在连接 Agent PTY，连接后可直接输入命令' }}</span>
      <span class="conn-hint-note">连接断开时按任意键自动重连</span>
    </div>

    <!-- 高频常用命令胶囊栏 -->
    <div v-if="!isWindows(serverInfo)" class="quick-pills-bar">
      <span class="qp-label">常用快捷：</span>
      <button
        v-for="cmd in QUICK_COMMANDS"
        :key="cmd.label"
        class="qp-pill"
        :title="cmd.cmd"
        @click="runCmdDirect(cmd.cmd)"
      >
        {{ cmd.label }}
      </button>
    </div>

    <div class="tlayout">
      <div class="term" :class="{ 'term-fullscreen': isFullscreen }">
        <div v-if="isFullscreen" class="fs-exit-bar">
          <span class="fs-title">终端全屏模式</span>
          <el-button size="small" type="primary" plain @click="toggleFullscreen">退出全屏 (Esc)</el-button>
        </div>
        <div ref="box" :style="{ height: isFullscreen ? 'calc(100vh - 54px)' : '68vh' }" />
      </div>
      <div v-if="!isWindows(serverInfo)" class="snips card">
        <div class="shead"><strong>常用命令</strong><el-button link type="primary" size="small" @click="openAdd">＋ 添加</el-button></div>
        <div v-for="s in snips" :key="s.id" class="snip" :title="s.cmd">
          <div class="sname">{{ s.name }}</div>
          <div class="scmd mono">{{ s.cmd }}</div>
          <div class="sops">
            <el-button link type="primary" size="small" @click="run(s)">▶ 运行</el-button>
            <el-button link size="small" @click="openEdit(s)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(s)">删除</el-button>
          </div>
        </div>
        <el-empty v-if="!snips.length" description="暂无常用命令" />
      </div>
    </div>
  </template>
  <el-dialog v-model="show" :title="ed.id ? '编辑命令' : '添加命令'" width="440px">
    <el-form :model="ed" label-width="52px">
      <el-form-item label="备注" required><el-input v-model="ed.name" maxlength="30" show-word-limit placeholder="如：看磁盘" /></el-form-item>
      <el-form-item label="命令" required><el-input v-model="ed.cmd" type="textarea" :rows="3" maxlength="500" show-word-limit placeholder="如：df -h" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="show = false">取消</el-button>
      <el-button type="primary" @click="save">保存</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="showShare" title="给 AI 的临时远程链接" width="600px" class="share-dialog">
    <el-form :model="shareForm" label-position="top" class="share-form">
      <el-form-item label="备注说明">
        <el-input v-model="shareForm.label" maxlength="30" placeholder="如：给 AI 排障诊断（选填）" clearable />
      </el-form-item>
      <div class="form-row-compact">
        <el-form-item label="有效期" class="compact-item">
          <div class="ttl-wrap">
            <el-select v-model="shareForm.ttl" style="width: 140px">
              <el-option :value="900" label="15 分钟" />
              <el-option :value="3600" label="1 小时" />
              <el-option :value="86400" label="24 小时" />
              <el-option :value="-1" label="自定义…" />
            </el-select>
            <el-input-number
              v-if="shareForm.ttl === -1"
              v-model="shareForm.customTTL"
              :min="60"
              :max="86400"
              controls-position="right"
              style="width: 120px; margin-left: 8px"
            />
            <span v-if="shareForm.ttl === -1" class="muted" style="margin-left: 6px">秒</span>
          </div>
        </el-form-item>
        <el-form-item label="允许执行次数" class="compact-item">
          <div class="uses-wrap">
            <el-input-number
              v-model="shareForm.maxUses"
              :min="0"
              :max="100000"
              controls-position="right"
              style="width: 130px"
            />
            <span class="muted" style="margin-left: 8px; font-size: 12px">0 = 不限</span>
          </div>
        </el-form-item>
      </div>
    </el-form>

    <div class="gen-btn-wrap">
      <el-button type="primary" :loading="creating" @click="createShare" style="width: 100%; height: 38px; font-weight: 500">
        生成临时链接
      </el-button>
    </div>

    <!-- 生成结果卡片：一键复制给 AI + 折叠预览 -->
    <div v-if="shareResult" class="share-card">
      <div class="share-card-header">
        <div class="share-card-title">
          <Bot :size="18" class="icon-bot" />
          <span>临时授权已就绪</span>
        </div>
        <div class="share-meta-badges">
          <el-tag size="small" type="success" effect="plain">
            至 {{ fmtExp({ expires_at: shareResult.expires_at } as any) }}
          </el-tag>
          <el-tag size="small" type="info" effect="plain">
            {{ shareResult.max_uses === 0 ? '不限次数' : `限 ${shareResult.max_uses} 次` }}
          </el-tag>
        </div>
      </div>

      <div class="share-actions">
        <el-button type="primary" size="large" class="copy-main-btn" @click="copyStr(aiGuide)">
          <Copy :size="17" style="margin-right: 6px" />
          一键复制给 AI（含完整执行链接与使用方法）
        </el-button>
      </div>

      <div class="share-sub-actions">
        <el-button link size="small" @click="copyStr(shareResult.exec_url)">仅复制执行链接</el-button>
        <span class="divider-dot">·</span>
        <el-button link size="small" @click="copyStr(shareResult.info_url)">仅复制探测链接</el-button>
        <span class="divider-dot">·</span>
        <el-button link size="small" @click="showPreview = !showPreview">
          {{ showPreview ? '收起说明详情' : '展开查看说明' }}
          <ChevronUp v-if="showPreview" :size="14" style="margin-left: 2px" />
          <ChevronDown v-else :size="14" style="margin-left: 2px" />
        </el-button>
      </div>

      <el-collapse-transition>
        <div v-if="showPreview" class="preview-box">
          <div class="preview-label">复制给 AI 的完整指令内容：</div>
          <el-input
            type="textarea"
            :model-value="aiGuide"
            readonly
            :rows="8"
            class="preview-textarea"
          />
        </div>
      </el-collapse-transition>
    </div>

    <el-divider style="margin: 20px 0 16px" />

    <!-- 历史已生成链接列表 -->
    <div class="share-history-section">
      <div class="share-history-title">
        <span>已有链接</span>
        <span v-if="shareLinks.length" class="count-badge">{{ shareLinks.length }}</span>
      </div>
      <el-table :data="shareLinks" size="small" class="share-table" max-height="240px">
        <el-table-column prop="label" label="备注" min-width="110">
          <template #default="{ row }">
            {{ row.label || '无备注' }}
          </template>
        </el-table-column>
        <el-table-column prop="expires_at" label="有效期至" min-width="140" :formatter="fmtExp" />
        <el-table-column label="已用/限次" width="95" :formatter="fmtUses" />
        <el-table-column label="状态" width="85">
          <template #default="{ row }">
            <el-tag size="small" :type="getShareStatusType(row)" effect="light">
              {{ fmtShareState(row) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="65" align="center">
          <template #default="{ row }">
            <el-button
              link
              type="danger"
              size="small"
              :disabled="!!row.revoked_at || new Date(row.expires_at).getTime() < Date.now()"
              @click="revokeShare(row)"
            >撤销</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-empty v-if="!shareLinks.length" description="暂无历史链接" :image-size="60" style="padding: 16px 0" />
    </div>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, nextTick, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, ElNotification } from "element-plus";
import { Bot, ChevronDown, ChevronUp, Copy, TerminalSquare } from "lucide-vue-next";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { api, copyText, errMsg, fmtTime, wsTerminalURL } from "../api";
import { createShareLink, listShareLinks, revokeShareLink } from "../api";
import type { ShareLink, ShareLinkCreated } from "../api";
import type { Server } from "../types";
import { isWindows, supportsTerminal } from "../utils/nodePlatform";
import { createRequestEpoch } from "../utils/requestEpoch";
import { useServers } from "../composables/useServers";
import PageHead from "../components/PageHead.vue";
import "@xterm/xterm/css/xterm.css";
defineOptions({ name: "ServerTerminal" });
// 常用命令：本机 localStorage，各机器通用；备注必填方便辨认。
interface Snip { id: string; name: string; cmd: string }
const SNIP_KEY = "term-snippets";
const DEFAULT_SNIPS: Snip[] = [
  { id: "d1", name: "看磁盘", cmd: "df -h" },
  { id: "d2", name: "看内存", cmd: "free -h" },
  { id: "d3", name: "看容器", cmd: "docker ps" },
];
function loadSnips(): Snip[] {
  try {
    const raw = localStorage.getItem(SNIP_KEY);
    if (raw === null) {
      localStorage.setItem(SNIP_KEY, JSON.stringify(DEFAULT_SNIPS));
      return [...DEFAULT_SNIPS];
    }
    const arr = JSON.parse(raw) as Snip[];
    return Array.isArray(arr) ? arr.filter((s) => s && s.cmd) : [];
  } catch { return []; }
}
const snips = ref<Snip[]>(loadSnips());
function persist() {
  try { localStorage.setItem(SNIP_KEY, JSON.stringify(snips.value)); } catch { /* ignore */ }
}
const show = ref(false);
const ed = ref<Snip>({ id: "", name: "", cmd: "" });
function openAdd() { ed.value = { id: "", name: "", cmd: "" }; show.value = true; }
function openEdit(s: Snip) { ed.value = { ...s }; show.value = true; }
function save() {
  const name = ed.value.name.trim();
  const cmd = ed.value.cmd.trim();
  if (!name || !cmd) { ElMessage.warning("备注和命令都要填"); return; }
  if (ed.value.id) {
    const i = snips.value.findIndex((s) => s.id === ed.value.id);
    if (i >= 0) snips.value[i] = { ...ed.value, name, cmd };
  } else {
    snips.value.push({ id: "s" + Date.now(), name, cmd });
  }
  persist(); show.value = false;
}
async function remove(s: Snip) {
  try {
    await ElMessageBox.confirm(`删除常用命令「${s.name}」？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  snips.value = snips.value.filter((x) => x.id !== s.id);
  persist();
}
const box = ref<HTMLDivElement>();
const route = useRoute();
const { servers: serverList, refresh: refreshServers } = useServers();
const activeServerId = ref(localStorage.getItem("last_term_server") || "");
const isGlobalView = computed(() => !route.params.id);
const currentServerId = computed(() => (route.params.id as string) || activeServerId.value);

const fontSize = ref(14);
function adjustFontSize(delta: number) {
  const next = Math.min(22, Math.max(11, fontSize.value + delta));
  if (next !== fontSize.value) {
    fontSize.value = next;
    if (term) {
      term.options.fontSize = next;
      sendResize();
    }
  }
}

function clearTerminal() {
  if (term) {
    term.clear();
    if (ws?.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ op: "input", data: "\x0c" }));
    }
  }
}

const QUICK_COMMANDS = [
  { label: "htop", cmd: "htop" },
  { label: "docker ps", cmd: "docker ps" },
  { label: "df -h", cmd: "df -h" },
  { label: "free -m", cmd: "free -m" },
  { label: "ss -tulpn", cmd: "ss -tulpn" },
  { label: "公网IP", cmd: "curl -s ifconfig.me && echo" },
  { label: "BBR状态", cmd: "sysctl net.ipv4.tcp_congestion_control" },
  { label: "清理缓存", cmd: "sync; echo 3 > /proc/sys/vm/drop_caches && echo '缓存已清理'" },
];

function runCmdDirect(cmd: string) {
  run({ id: "q", name: cmd, cmd });
}

function onServerChange(newId: string) {
  if (!newId) return;
  activeServerId.value = newId;
  localStorage.setItem("last_term_server", newId);
  // One watcher handles both dropdown switches and route-parameter changes.
}

function retry() {
  openEpoch.invalidate();
  pendingInput = "";
  blocked.value = false;
  opened = false;
  closeConn();
  if (term) term.reset();
  void open();
}

const blocked = ref(false);
const connected = ref(false);
const isFullscreen = ref(false);
const serverInfo = ref<Server | null>(null);
let term: Terminal | null = null;
let ws: WebSocket | null = null;
let fit: FitAddon | null = null;
let opened = false;
const openEpoch = createRequestEpoch();
let connectedServerId = "";
let dataDisp: { dispose(): void } | null = null;

function toggleFullscreen() {
  isFullscreen.value = !isFullscreen.value;
  nextTick(() => {
    sendResize();
    term?.focus();
  });
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === "Escape" && isFullscreen.value) {
    toggleFullscreen();
  }
}
// connSeq 连接代次：ticket 换取是异步的，切 tab/重连并发时旧请求后返回会覆盖 ws
// 并残留 onData 监听，导致一键双发 + 双路回显（打 1 个字母显示 2 个）。
// 因此 onData 全生命周期只注册一次，openSocket 用代次鉴 stale，过期直接丢弃。
let connSeq = 0;
let ro: ResizeObserver | null = null;
// 断线重连期间用户键入的内容：连上创回补发，避免"点了没反应"。
let pendingInput = "";
function bufferInput(d: string) {
  pendingInput += d;
  if (pendingInput.length > 4096) pendingInput = ""; // 上限保护，防重连一直没成时的内存/内容错乱
}
function sendResize() {
  fit?.fit();
  if (ws?.readyState === WebSocket.OPEN && term) {
    ws.send(JSON.stringify({ op: "resize", cols: term.cols, rows: term.rows }));
  }
}
function onResize() { sendResize(); }
let windowListenersAttached = false;
function attachWindowListeners() {
  if (windowListenersAttached) return;
  window.addEventListener("resize", onResize);
  window.addEventListener("keydown", onKeyDown);
  windowListenersAttached = true;
}
function detachWindowListeners() {
  if (!windowListenersAttached) return;
  window.removeEventListener("resize", onResize);
  window.removeEventListener("keydown", onKeyDown);
  windowListenersAttached = false;
}
// closeConn 仅用于页面卸载/重连：关闭 WS（服务端据此回收 PTY），并让 connSeq+1
// 使挂起的 ticket 请求作废；输入监听不释放（全生命周期单例，见 onData 注释）。
function closeConn() {
  connSeq++;
  connected.value = false;
  connectedServerId = "";
  try { ws?.close(); } catch { /* ignore */ }
  ws = null;
}
// 一键运行：命令 + 回车直接发 PTY（与手工输入同一通道）。
// 连接可能被中间链路静默掐断：非 OPEN 时自动重连一次再下发，而不是点也白点。
async function run(s: Snip) {
  const target = currentServerId.value;
  if (!target) { ElMessage.warning("请先选择目标服务器"); return; }
  const payload = JSON.stringify({ op: "input", data: s.cmd + "\r" });
  if (ws?.readyState === WebSocket.OPEN && connectedServerId === target) {
    ws.send(payload);
    ElMessage.success(`已下发：${s.name}`);
    return;
  }
  ElMessage.info("终端重连中，连上后自动下发");
  connect();
  const requestSeq = connSeq;
  if (await waitOpen(8000, requestSeq, target) &&
      ws?.readyState === WebSocket.OPEN && connectedServerId === target) {
    ws.send(payload);
    ElMessage.success(`已下发：${s.name}`);
  } else if (currentServerId.value !== target || connSeq !== requestSeq) {
    ElMessage.warning("终端目标或连接已切换，旧命令已取消");
  } else {
    ElMessage.error("重连失败，命令未下发，请重试");
  }
}
function waitOpen(ms: number, requestSeq: number, target: string): Promise<boolean> {
  return new Promise((resolve) => {
    const t0 = Date.now();
    const tick = () => {
      if (requestSeq !== connSeq || currentServerId.value !== target) resolve(false);
      else if (ws?.readyState === WebSocket.OPEN && connectedServerId === target) resolve(true);
      else if (Date.now() - t0 > ms) resolve(false);
      else window.setTimeout(tick, 200);
    };
    tick();
  });
}
async function open() {
  const request = openEpoch.issue();
  if (isGlobalView.value && !serverList.value.length) {
    await refreshServers();
    if (!openEpoch.isCurrent(request)) return;
  }
  if (isGlobalView.value && serverList.value.length &&
      (!activeServerId.value || !serverList.value.some(s => s.id === activeServerId.value))) {
    const first = serverList.value.find(s => s.status === "online");
    if (first) {
      activeServerId.value = first.id;
      localStorage.setItem("last_term_server", first.id);
    }
  }

  if (!openEpoch.isCurrent(request)) return;
  const sid = currentServerId.value;
  if (!sid) {
    blocked.value = true;
    return;
  }

  if (opened) return;
  opened = true;
  try {
    const { data } = await api.get(`/servers/${sid}`);
    if (!openEpoch.isCurrent(request) || currentServerId.value !== sid) return;
    serverInfo.value = data;
    if (data.status !== "online" || !supportsTerminal(data)) { blocked.value = true; return; }
    shareCap.value = !!data.capabilities?.exec_stream;
  } catch {
    if (openEpoch.isCurrent(request) && currentServerId.value === sid) blocked.value = true;
    return;
  }
  await nextTick();
  if (!openEpoch.isCurrent(request) || currentServerId.value !== sid) return;
  if (!term) {
    term = new Terminal({ cursorBlink: true, fontSize: fontSize.value });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(box.value!);
  }
  fit?.fit();
  // 输入监听全生命周期只注册一次：每次重连都 onData 会叠加监听，一键变多键。
  if (!dataDisp && term) {
    dataDisp = term.onData((d) => {
      if (!ws || connectedServerId !== currentServerId.value ||
          ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
        bufferInput(d);
        connect();
        return;
      }
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ op: "input", data: d }));
      else bufferInput(d); // CONNECTING：暂存，待 open 补发，不再丢键
    });
  }
  connect();
  attachWindowListeners();
  // 侧栏折叠/抽屉打开只改变容器宽度、不触发 window.resize：用 RO 监听
  // 终端外壳尺寸，避免 PTY 列数与服务端不一致（输出换行错位）。
  if (typeof ResizeObserver !== "undefined" && box.value && !ro) {
    ro = new ResizeObserver(() => sendResize());
    ro.observe(box.value);
  }
}
function connect() {
  const serverId = currentServerId.value;
  if (!serverId || blocked.value) return;
  // 先占代次再关旧 socket：close 会触发旧 onclose，但 handler 认 sock 身份，不会误清新连接。
  connSeq++;
  const mySeq = connSeq;
  try { ws?.close(); } catch { /* ignore */ }
  ws = null;
  connected.value = false;
  connectedServerId = "";
  const session = "web-" + Date.now() + "-" + mySeq;
  void openSocket(serverId, session, mySeq);
}
// openSocket ticket 换取是异步的：失败直接提示不断线重连循环。
async function openSocket(serverId: string, session: string, mySeq: number) {
  let url: string;
  try {
    url = await wsTerminalURL(serverId, session);
  } catch {
    if (mySeq === connSeq && term) term.writeln("\r\n\x1b[31m── 鉴权失败，请刷新页面重试 ──\x1b[0m");
    return;
  }
  // 换 ticket 期间若已切走/重建/销毁，丢弃本次结果，不挂旧 socket、不覆盖新 ws。
  if (mySeq !== connSeq || currentServerId.value !== serverId || !term) return;
  const sock = new WebSocket(url);
  ws = sock;
  connectedServerId = serverId;
  sock.onmessage = (e) => {
    if (ws !== sock) return;
    term?.write(e.data);
  };
  sock.onopen = () => {
    if (ws !== sock || currentServerId.value !== serverId) {
      try { sock.close(); } catch { /* ignore */ }
      return;
    }
    connected.value = true; sendResize();
    // 补发重连期间缓冲的输入。
    if (pendingInput) {
      const data = pendingInput;
      pendingInput = "";
      try { ws?.send(JSON.stringify({ op: "input", data })); } catch { /* ignore */ }
    }
  };
  // 断线不再静默冻住：写出提示，用户按任意键即重连。
  // 只有当前代次的 socket 才写提示，过期 socket 静默关闭，避免双提示/双回显。
  sock.onclose = () => {
    if (ws !== sock) return;
    ws = null;
    connectedServerId = "";
    connected.value = false;
    if (term) term.writeln("\r\n\x1b[33m── 连接已断开，按任意键重连 ──\x1b[0m");
  };
  term?.writeln("connecting to agent PTY ...");
}
// 远程链接：给 AI 的临时命令执行入口（share token，有效期+次数+可撤销）。
// shareCap 老 Agent（<0.6.0）不懂 exec_stream，按钮禁用并提示升级。
const shareCap = ref(true);
const showShare = ref(false);
const showPreview = ref(false);
const creating = ref(false);
const shareForm = ref({ label: "", ttl: 3600, customTTL: 3600, maxUses: 0 });
const shareLinks = ref<ShareLink[]>([]);
const shareResult = ref<ShareLinkCreated | null>(null);

// 一键复制给 AI 的完整指令与规约说明（带有效期的完整结构化 Prompt）
const aiGuide = computed(() => {
  const r = shareResult.value;
  if (!r) return "";
  const srv = serverInfo.value;
  const srvName = srv?.name || currentServerId.value;
  const srvIP = srv?.ipv4 || srv?.hostname || "";
  const maxUsesStr = r.max_uses === 0 ? "不限次数" : `${r.max_uses} 次`;
  const expireStr = fmtTime(r.expires_at);

  return [
    `# 远程 Linux 服务器临时执行权限（供 AI 自动化调用）`,
    ``,
    `你已获得目标服务器【${srvName}】的临时执行控制权限，可通过 HTTP API 直接在目标服务器上运行 Shell 命令。请仔细阅读以下调用规约与代码示例：`,
    ``,
    `---`,
    ``,
    `### 一、权限与环境说明`,
    `1. 目标服务器：${srvName}${srvIP ? ` (${srvIP})` : ""}`,
    `2. 执行身份：root 用户身份（全权执行，操作不可逆，请谨防高危命令）。`,
    `3. 授权有效期：至 ${expireStr}（过期后请求将被自动拒绝）。`,
    `4. 可用次数：${maxUsesStr}。`,
    `5. 会话机制：One-Shot 进程。每次 POST 均为全新独立的临时子进程。cd 目录变更或 export 环境变量不会在多次请求间持久保留！多步操作请使用 && 或 ; 连接（例如：cd /opt && ls -la）。`,
    `6. 输出大小限制：单次命令回显上限 256KB（超限截断，返回 truncated: true）。`,
    `7. 环境安全脱敏：系统已安全脱敏，所有包含 *TOKEN*、*SECRET*、*PASSWORD*、*KEY* 等敏感字眼的环境变量均已被剥离，请勿依赖 env 探测面板凭据。`,
    ``,
    `---`,
    ``,
    `### 二、API 接口定义`,
    ``,
    `#### 1. 存活与有效性探测 (GET)`,
    `- 接口地址：${r.info_url}`,
    `- 请求方法：GET`,
    `- 作用说明：在下发任务前探测当前 Token 是否有效以及剩余可用次数。`,
    `- 响应格式 (JSON)：`,
    `  {"server_id":"${currentServerId.value}","server_name":"${srvName}","expires_at":"${r.expires_at}","uses_left":${r.max_uses === 0 ? -1 : r.max_uses}}`,
    `  (注: uses_left 为 -1 表示不限次数；若返回 HTTP 404 或 401 表示该授权已过期、用尽或被撤销，请立即停止请求并向用户汇报)`,
    ``,
    `#### 2. 命令执行接口 (POST - SSE 流式响应)`,
    `- 接口地址：${r.exec_url}`,
    `- 请求方法：POST`,
    `- 请求头：Content-Type: application/json`,
    `- 请求体结构 (JSON)：`,
    `  {`,
    `    "command": "uname -a",      // [必填] 待执行的 shell 命令行`,
    `    "timeout_seconds": 30       // [可选] 命令超时时间(秒)，范围 5~60，缺省为 30`,
    `  }`,
    `- 响应协议：Server-Sent Events (SSE) 事件流 (text/event-stream)`,
    `  * event: ready -> 连接建立就绪`,
    `  * event: chunk -> 实时回显片段，数据格式为 {"seq": 1, "data": "片段内容..."}（seq 自增，需按序累加拼接完整回显）`,
    `  * event: done  -> 执行结束，数据格式为 {"exit": 0, "err": "", "signal": "", "truncated": false, "bytes": 123, "duration_ms": 45}`,
    `    - exit: 进程退出码（0 表示成功，非 0 表示命令执行异常）`,
    `    - err: 错误原因描述（如超时 kill 会提示 timed out）`,
    `    - truncated: 输出是否超过 256KB 阈值`,
    ``,
    `---`,
    ``,
    `### 三、直接可运行的代码调用示例`,
    ``,
    `#### 【cURL 命令行（Linux / macOS / Git Bash）】`,
    `# 务必添加 -N / --no-buffer 禁用缓冲以接收流式输出`,
    `curl -N -X POST "${r.exec_url}" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"command": "uname -a", "timeout_seconds": 30}'`,
    ``,
    `#### 【Python 3 脚本（标准库，无外部依赖）】`,
    `import json`,
    `import urllib.request`,
    ``,
    `exec_url = "${r.exec_url}"`,
    `payload = json.dumps({"command": "uname -a", "timeout_seconds": 30}).encode("utf-8")`,
    `req = urllib.request.Request(exec_url, data=payload, headers={"Content-Type": "application/json"})`,
    ``,
    `print(">>> 执行中...")`,
    `with urllib.request.urlopen(req) as resp:`,
    `    for raw_line in resp:`,
    `        line = raw_line.decode("utf-8", errors="replace").rstrip("\\r\\n")`,
    `        if line.startswith("data: "):`,
    `            try:`,
    `                msg = json.loads(line[6:])`,
    `                if "data" in msg:`,
    `                    print(msg["data"], end="", flush=True)`,
    `                elif "exit" in msg:`,
    `                    print(f"\\n>>> 执行完毕 (exit={msg['exit']}, 耗时={msg.get('duration_ms')}ms)")`,
    `            except Exception:`,
    `                pass`,
    ``,
    `#### 【Windows PowerShell】`,
    `$body = @{ command = "uname -a"; timeout_seconds = 30 } | ConvertTo-Json`,
    `Invoke-RestMethod -Method Post -Uri "${r.exec_url}" -ContentType "application/json" -Body $body`,
  ].join("\n");
});

async function openShare() {
  const serverId = currentServerId.value;
  shareResult.value = null;
  showPreview.value = false;
  showShare.value = true;
  if (!serverInfo.value) {
    try {
      const { data } = await api.get(`/servers/${serverId}`);
      if (serverId === currentServerId.value) serverInfo.value = data;
    } catch { /* ignore */ }
  }
  if (currentServerId.value !== serverId) return;
  void loadShares();
}

async function loadShares() {
  const serverId = currentServerId.value;
  try {
    const links = await listShareLinks(serverId);
    if (serverId === currentServerId.value) shareLinks.value = links;
  } catch { /* ignore */ }
}

async function createShare() {
  const serverId = currentServerId.value;
  const ttl = shareForm.value.ttl === -1 ? shareForm.value.customTTL : shareForm.value.ttl;
  if (!ttl || ttl < 60 || ttl > 86400) { ElMessage.warning("有效期填 60~86400 秒"); return; }
  creating.value = true;
  try {
    const link = await createShareLink(serverId, {
      label: shareForm.value.label.trim(), ttl_seconds: ttl, max_uses: shareForm.value.maxUses || 0,
    });
    if (currentServerId.value !== serverId) {
      ElMessage.warning("目标服务器已切换，旧服务器生成的链接不会展示；请在原服务器查看或撤销");
      return;
    }
    shareResult.value = link;
    void loadShares();
    await nextTick();
    if (await copyText(aiGuide.value)) {
      ElNotification({
        title: "已自动复制到剪贴板",
        message: "临时链接与 AI 使用说明已生成并自动复制，可直接粘贴发给 AI！",
        type: "success",
        duration: 4500,
      });
    } else {
      ElMessage.success("临时链接已生成，请点击一键复制发给 AI");
    }
  } catch (e) {
    ElMessage.error(errMsg(e));
  } finally {
    creating.value = false;
  }
}

async function copyStr(s: string) {
  if (await copyText(s)) ElMessage.success("已复制到剪贴板");
  else ElMessage.error("复制失败，请手动选择复制");
}

async function revokeShare(row: ShareLink) {
  const serverId = currentServerId.value;
  try {
    await ElMessageBox.confirm(`撤销远程链接「${row.label || row.id}」？AI 将立即无法使用。`, "确认撤销", { type: "warning", confirmButtonText: "撤销", cancelButtonText: "取消" });
  } catch { return; }
  if (currentServerId.value !== serverId) {
    ElMessage.warning("目标服务器已切换，已取消撤销操作");
    return;
  }
  try {
    await revokeShareLink(serverId, row.id);
    ElMessage.success("已撤销");
    void loadShares();
  } catch (e) {
    ElMessage.error(errMsg(e));
  }
}

function fmtExp(row: ShareLink): string {
  return fmtTime(row.expires_at);
}

function fmtUses(row: ShareLink): string {
  return `${row.used_count}/${row.max_uses === 0 ? "∞" : row.max_uses}`;
}

function fmtShareState(row: ShareLink): string {
  if (row.revoked_at) return "已撤销";
  if (new Date(row.expires_at).getTime() < Date.now()) return "已过期";
  if (row.max_uses > 0 && row.used_count >= row.max_uses) return "已用完";
  return "有效";
}

function getShareStatusType(row: ShareLink): "" | "success" | "warning" | "info" | "danger" {
  if (row.revoked_at) return "danger";
  if (new Date(row.expires_at).getTime() < Date.now()) return "info";
  if (row.max_uses > 0 && row.used_count >= row.max_uses) return "warning";
  return "success";
}
watch(serverList, (list) => {
  if (!isGlobalView.value || (activeServerId.value && list.some(s => s.id === activeServerId.value))) return;
  const first = list.find(s => s.status === "online");
  if (first) {
    activeServerId.value = first.id;
    localStorage.setItem("last_term_server", first.id);
  }
});
watch(currentServerId, (newId, oldId) => {
  if (newId === oldId) return;
  openEpoch.invalidate();
  pendingInput = ""; // Never replay old machine's keystrokes on another host.
  closeConn();
  opened = false;
  blocked.value = false;
  serverInfo.value = null;
  shareCap.value = false;
  shareResult.value = null;
  shareLinks.value = [];
  showShare.value = false;
  term?.reset();
  if (newId) void open();
});
onMounted(open);
onActivated(() => {
  if (opened) attachWindowListeners();
  // WS 已死（网络抖动/Master 重启）才重连；正常切 tab 保留远端 shell 与 xterm 缓冲，
  // 不再 closeConn —— 之前切走会杀掉远端进程（cd 状态、跑了一半的命令全丢），
  // 重来的是一个全新空 shell，而注释却说"重连恢复"，体验断层。
  if (opened && term && !blocked.value && (!ws || ws.readyState !== WebSocket.OPEN)) {
    connect();
  } else {
    sendResize();
  }
  term?.focus();
});
onDeactivated(() => {
  detachWindowListeners();
  // keep-alive 切走仅隐藏：不关 WS、不销毁 xterm，会话持续。页面卸载才 onUnmounted 清理。
});
onUnmounted(() => {
  openEpoch.invalidate();
  pendingInput = "";
  detachWindowListeners();
  ro?.disconnect();
  ro = null;
  closeConn();
  try { dataDisp?.dispose(); } catch { /* ignore */ }
  dataDisp = null;
  term?.dispose();
  term = null;
  fit = null;
  opened = false;
});
</script>
<style scoped>
.tlayout { display: flex; gap: 14px; align-items: stretch; }
.sharebar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 8px; }
.sharebar-left { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.term-head-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.term-actions { margin-left: auto; display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.conn-status { font-size: 12px; color: var(--ink-3); display: flex; align-items: center; gap: 6px; }
.conn-status .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ink-3); }
.conn-status.on { color: var(--ok); }
.conn-status.on .dot { background: var(--ok); box-shadow: 0 0 6px var(--ok-bg); }
/* 连接提示栏：语义变量，暗色下与终端外壳一致 */
.conn-hint {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 10px;
  padding: 7px 12px;
  border: 1px solid var(--warn-bg);
  border-radius: 8px;
  background: var(--warn-bg);
  color: var(--warn);
  font-size: 12px;
  line-height: 1.5;
}
.conn-hint.is-on { border-color: var(--card-border); background: var(--ok-bg); color: var(--ok); }
.conn-hint-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; flex-shrink: 0; }
.conn-hint-note { margin-left: auto; color: var(--ink-3); font-size: 11px; }
.share-dialog :deep(.el-dialog__body) {
  padding-top: 8px;
}
.form-row-compact {
  display: flex;
  gap: 16px;
  align-items: flex-start;
}
.compact-item {
  flex: 1;
  margin-bottom: 12px;
}
.ttl-wrap, .uses-wrap {
  display: flex;
  align-items: center;
}
.gen-btn-wrap {
  margin-top: 2px;
  margin-bottom: 4px;
}
.share-card {
  margin-top: 14px;
  background: var(--brand-bg);
  border: 1px solid var(--brand);
  border-radius: 10px;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.share-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.share-card-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  font-size: 14px;
  color: var(--brand);
}
.icon-bot {
  color: var(--brand);
}
.share-meta-badges {
  display: flex;
  gap: 6px;
}
.share-actions {
  display: flex;
  flex-direction: column;
}
.copy-main-btn {
  width: 100%;
  font-weight: 600;
  font-size: 14px;
  height: 42px;
  letter-spacing: 0.3px;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px var(--brand-bg);
}
.share-sub-actions {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  font-size: 12px;
}
.divider-dot {
  color: var(--ink-3);
  opacity: 0.5;
}
.preview-box {
  margin-top: 4px;
  border-top: 1px dashed var(--border);
  padding-top: 10px;
}
.preview-label {
  font-size: 12px;
  color: var(--ink-3);
  margin-bottom: 6px;
}
.preview-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  font-size: 12px;
  line-height: 1.6;
  background: var(--term-bg);
  color: var(--term-fg);
  border-color: var(--border);
}
.share-history-section {
  margin-top: 6px;
}
.share-history-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  font-size: 13px;
  color: var(--ink);
  margin-bottom: 10px;
}
.count-badge {
  background: var(--hover);
  color: var(--ink-3);
  font-size: 11px;
  padding: 1px 7px;
  border-radius: 10px;
  font-weight: normal;
}
.share-table {
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--border);
}
.term { flex: 1; min-width: 0; background: var(--term-bg); border-radius: 14px; padding: 14px; border: 1px solid var(--border); }
.term-fullscreen {
  position: fixed !important;
  inset: 0 !important;
  z-index: 2100 !important;
  width: 100vw !important;
  height: 100vh !important;
  border-radius: 0 !important;
  padding: 12px 16px !important;
  box-sizing: border-box !important;
}
.fs-exit-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--border);
}
.fs-title {
  color: var(--term-fg);
  font-size: 13px;
  font-weight: 500;
}
.snips { width: 264px; flex-shrink: 0; padding: 14px 16px; max-height: 68vh; overflow-y: auto; }
.shead { display: flex; align-items: center; justify-content: space-between; }
.tip { margin: 6px 0 10px; }
.snip { border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; margin-bottom: 8px; }
.sname { font-weight: 600; font-size: 13px; }
.scmd { font-size: 12px; color: var(--ink-3); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; margin: 2px 0 4px; }
.sops { display: flex; gap: 2px; }
.mono { font-family: monospace; }
.lbl-srv { font-size: 13px; color: var(--ink-2); font-weight: 500; }
.font-controls {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  overflow: hidden;
  height: 28px;
}
.t-btn {
  background: transparent;
  border: none;
  cursor: pointer;
  padding: 0 8px;
  height: 100%;
  font-size: 11px;
  font-weight: 700;
  color: var(--ink-2);
  transition: all 0.15s ease;
}
.t-btn:hover {
  background: var(--hover);
  color: var(--brand);
}
.t-font-lbl {
  font-size: 11px;
  color: var(--ink-3);
  padding: 0 4px;
  min-width: 32px;
  text-align: center;
  border-left: 1px solid var(--border);
  border-right: 1px solid var(--border);
  user-select: none;
}
.quick-pills-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
  padding: 8px 12px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 8px;
}
.qp-label {
  font-size: 12px;
  color: var(--ink-3);
  font-weight: 500;
}
.qp-pill {
  border: 1px solid var(--border);
  background: var(--hover);
  color: var(--ink-2);
  border-radius: 14px;
  padding: 2px 10px;
  font-size: 12px;
  font-family: monospace;
  cursor: pointer;
  transition: all 0.15s ease;
}
.qp-pill:hover {
  border-color: var(--brand);
  background: var(--brand-bg);
  color: var(--brand);
  transform: translateY(-1px);
}
@media (max-width: 900px) {
  .tlayout { flex-direction: column; }
  .snips { width: auto; max-height: none; }
}
</style>
