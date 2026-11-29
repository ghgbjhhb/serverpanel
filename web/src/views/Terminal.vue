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
    <p>{{ blockedNote || '目标服务器未在线或连接异常，无法打开终端。' }}</p>
    <el-button type="primary" size="small" @click="retry">重试连接</el-button>
  </div>
  <template v-else>
    <!-- 多标签栏：最多 8 个同时在线会话，切换标签不销毁其他会话 -->
    <div class="term-tabs">
      <div
        v-for="t in tabs"
        :key="t.id"
        class="term-tab"
        :class="{ active: t.id === activeTabId, offline: !t.connected }"
        @click="switchTab(t.id)"
      >
        <span class="tab-dot"></span>
        <span class="tab-name">{{ t.title }}</span>
        <span class="tab-host">{{ t.serverId }}</span>
        <button class="tab-close" title="关闭标签（销毁会话）" @click.stop="closeTab(t.id)">×</button>
      </div>
      <button class="tab-add" :disabled="tabs.length >= MAX_SESSIONS" title="新建标签（最多 8 个）" @click="newTab()">
        ＋ 新建标签
      </button>
      <span class="tab-count muted">{{ tabs.length }}/{{ MAX_SESSIONS }} 会话</span>
    </div>

    <div class="sharebar">
      <div v-if="activeTab && !isWindows(tabServerInfo(activeTab))" class="sharebar-left">
        <el-button type="primary" plain size="small" :disabled="!shareCap" @click="openShare">临时远程链接</el-button>
        <span v-if="activeTab?.opened && !shareCap" class="muted">需 Agent 0.6.0+</span>
      </div>
      <div class="term-actions">
        <!-- 字体设置（持久化） -->
        <div class="font-controls">
          <button class="t-btn" title="减小字体" @click="adjustFontSize(-1)">A-</button>
          <span class="t-font-lbl">{{ fontSize }}px</span>
          <button class="t-btn" title="增大字体" @click="adjustFontSize(1)">A+</button>
        </div>
        <el-select v-model="fontFamily" size="small" style="width:150px" @change="applyPrefs">
          <el-option v-for="f in FONT_OPTIONS" :key="f.label" :label="f.label" :value="f.value" />
        </el-select>
        <el-select v-model="themePreset" size="small" style="width:120px" @change="applyPrefs">
          <el-option v-for="p in THEME_PRESETS" :key="p.name" :label="p.name" :value="p.name" />
        </el-select>
        <el-button size="small" @click="clearTerminal">清屏</el-button>
        <el-button size="small" @click="pasteFromClipboard">粘贴</el-button>
        <el-button size="small" @click="retry">重连</el-button>
        <span class="conn-status" :class="{ on: connState === 'connected', warn: connState === 'reconnecting' }"><span class="dot"></span>{{ connStateText }}</span>
        <el-button size="small" @click="toggleFullscreen">{{ isFullscreen ? '退出全屏 (Esc)' : '全屏终端' }}</el-button>
      </div>
    </div>

    <!-- 输出缓冲关键字查找框（不依赖 npm 包） -->
    <div class="find-bar">
      <el-input v-model="findQuery" size="small" clearable placeholder="在当前标签输出缓冲中查找关键字（Ctrl+F）" style="width:320px" @keyup.enter="findNext">
        <template #prefix><Search :size="13" /></template>
      </el-input>
      <el-button size="small" :disabled="!findQuery" @click="findNext">下一个</el-button>
      <el-button size="small" :disabled="!findQuery" @click="findPrev">上一个</el-button>
      <span v-if="findQuery" class="find-count muted">第 {{ findMatches.length ? findIndex + 1 : 0 }} / {{ findMatches.length }} 处</span>
    </div>

    <!-- 连接提示栏 -->
    <div class="conn-hint" :class="{ 'is-on': connState === 'connected', 'is-err': connState === 'disconnected' }">
      <span class="conn-hint-dot"></span>
      <span>{{ connHintText }}</span>
      <span v-if="connState !== 'connected'" class="conn-hint-note">
        <el-button link type="primary" size="small" @click="retry">立即重连</el-button>
      </span>
    </div>

    <!-- 高频常用命令胶囊栏：Linux 与 Windows 分别展示适配当前 Shell 的快捷命令 -->
    <div v-if="activeTab" class="quick-pills-bar">
      <span class="qp-label">常用快捷：</span>
      <button
        v-for="cmd in activeQuickCommands"
        :key="cmd.label"
        class="qp-pill"
        :class="{ danger: cmd.danger }"
        :title="cmd.cmd"
        @click="runCmdDirect(cmd)"
      >
        {{ cmd.label }}
      </button>
    </div>

    <div class="tlayout">
      <div class="term" :class="{ 'term-fullscreen': isFullscreen }">
        <div v-if="isFullscreen" class="fs-exit-bar">
          <span class="fs-title">终端全屏模式 · {{ activeTab?.title || '' }}</span>
          <el-button size="small" type="primary" plain @click="toggleFullscreen">退出全屏 (Esc)</el-button>
        </div>
        <!-- 所有标签容器常驻 DOM：用 v-show 保活，切机器不 reset -->
        <div
          v-for="t in tabs"
          :key="t.id"
          v-show="t.id === activeTabId"
          class="term-instance"
        >
          <div :ref="el => setBoxRef(t.id, el)" :style="{ height: isFullscreen ? 'calc(100vh - 54px)' : '68vh' }" />
          <div v-if="t.tried && (t.connState === 'reconnecting' || t.connState === 'disconnected')" class="reconnect-overlay">
            <div class="reconnect-box">
              <span v-if="t.connState === 'reconnecting'" class="reconnect-tip">连接已断开，正在自动重连（{{ t.retryCount }}/{{ MAX_RECONNECT }}）…</span>
              <span v-else class="reconnect-tip">连接已断开</span>
              <el-button type="primary" size="small" @click="reconnectTab(t.id)">立即重连</el-button>
            </div>
          </div>
        </div>
      </div>
      <div v-if="activeTab" class="snips card">
        <div class="shead"><strong>常用命令</strong><el-button link type="primary" size="small" @click="openAdd">＋ 添加</el-button></div>
        <div v-for="s in snips" :key="s.id" class="snip" :title="s.script">
          <div class="sname">{{ s.name }}</div>
          <div class="scmd mono">{{ s.script }}</div>
          <div class="sops">
            <el-button link type="primary" size="small" @click="run(s)">▶ 运行</el-button>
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
  <el-dialog v-model="showShare" title="给 AI 的临时远程链接" width="760px" class="share-dialog">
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
        <el-button link size="small" @click="copyStr(curlExample)">复制 cURL 示例</el-button>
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
        <el-table-column prop="label" label="备注" min-width="100">
          <template #default="{ row }">
            <span>{{ row.label || '无备注' }}</span>
            <el-button link type="primary" size="small" style="margin-left:4px" @click="editShareLabel(row)">编辑</el-button>
          </template>
        </el-table-column>
        <el-table-column prop="expires_at" label="有效期至" min-width="130" :formatter="fmtExp" />
        <el-table-column label="已用" width="70">
          <template #default="{ row }"><span class="mono">{{ row.used_count }}</span></template>
        </el-table-column>
        <el-table-column label="最近使用" width="140">
          <template #default="{ row }"><span class="muted">{{ row.last_used_at ? fmtTime(row.last_used_at) : '未使用' }}</span></template>
        </el-table-column>
        <el-table-column label="状态" width="85">
          <template #default="{ row }">
            <el-tag size="small" :type="getShareStatusType(row)" effect="light">
              {{ fmtShareState(row) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" align="center">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="copyShareExample(row)">示例</el-button>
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
import { computed, nextTick, onActivated, onDeactivated, onMounted, onUnmounted, ref, shallowRef, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox, ElNotification } from "element-plus";
import { Bot, ChevronDown, ChevronUp, Copy, Search, TerminalSquare } from "lucide-vue-next";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { api, copyText, errMsg, fmtTime, wsTerminalURL } from "../api";
import { createShareLink, listShareLinks, revokeShareLink } from "../api";
import type { ShareLink, ShareLinkCreated } from "../api";
import type { Server } from "../types";
import { isWindows, supportsTerminal } from "../utils/nodePlatform";
import { useSavedScripts, type SavedScript } from "../utils/savedScripts";
import { createRequestEpoch } from "../utils/requestEpoch";
import { useServers } from "../composables/useServers";
import PageHead from "../components/PageHead.vue";
import "@xterm/xterm/css/xterm.css";
defineOptions({ name: "ServerTerminal" });

// Agent 侧 pty.go maxTermSessions = 8：前端标签数与之对齐。
const MAX_SESSIONS = 8;
// 自动重连：最多 5 次，指数退避 1.5s / 3s / 6s / 10s / 15s；每次重连都重新换 ticket。
const MAX_RECONNECT = 5;
const RECONNECT_DELAYS = [1500, 3000, 6000, 10000, 15000];
type ConnState = "connecting" | "connected" | "reconnecting" | "disconnected";
interface TermTab {
  id: string;
  serverId: string;
  title: string;
  requestedPath: string;
  term: Terminal | null;
  fit: FitAddon | null;
  ws: WebSocket | null;
  dataDisp: { dispose(): void } | null;
  ro: ResizeObserver | null;
  contextHandler: ((e: MouseEvent) => void) | null;
  box: HTMLDivElement | null;
  epoch: ReturnType<typeof createRequestEpoch>;
  connSeq: number;
  pendingInput: string;
  outputBuf: string;
  connected: boolean;
  connState: ConnState;
  retryCount: number;
  retryTimer: number | null;
  waitTimer: number | null;
  waitResolve: ((ok: boolean) => void) | null;
  userClosed: boolean;
  opened: boolean;
  tried: boolean;
  info: Server | null;
  shareCap: boolean;
}
function newTabObj(serverId: string, requestedPath = ""): TermTab {
  return {
    id: `t${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
    serverId, title: "", requestedPath,
    term: null, fit: null, ws: null, dataDisp: null, ro: null, contextHandler: null, box: null,
    epoch: createRequestEpoch(), connSeq: 0, pendingInput: "", outputBuf: "",
    connected: false, connState: "connecting", retryCount: 0, retryTimer: null,
    waitTimer: null, waitResolve: null, userClosed: false,
    opened: false, tried: false, info: null, shareCap: false,
  };
}

// 统一脚本库：与批量执行弹窗共享 useSavedScripts（同一 localStorage key）。
const { items: snips, load: loadSnips, add: addScript, remove: removeScript } = useSavedScripts();
const LEGACY_SNIP_KEY = "term-snippets";
// 终端页原内置预设（一二期已有功能）：迁移进统一库，避免升级后常用命令消失。
const DEFAULT_SNIPS = [
  { name: "看磁盘", cmd: "df -h" },
  { name: "看内存", cmd: "free -h" },
  { name: "看容器", cmd: "docker ps" },
];
// 终端页历史自定义脚本一次性迁移进统一脚本库，保留原预设并去重（按 name+script）。
function migrateLegacySnips() {
  try {
    const raw = localStorage.getItem(LEGACY_SNIP_KEY);
    const existing = readLegacyFromStore();
    let added = 0;
    const merge = (list: { name?: string; cmd?: string }[]) => {
      for (const s of list) {
        if (!s || !s.cmd) continue;
        const name = (s.name || "未命名脚本").trim();
        const cmd = s.cmd.trim();
        if (!cmd || existing.some(x => x.name === name && x.script === cmd)) continue;
        addScript(name, cmd);
        existing.push({ name, script: cmd });
        added++;
      }
    };
    // 原终端页默认预设无条件保留（统一库已有的按内容去重）。
    merge(DEFAULT_SNIPS);
    if (raw !== null) {
      let arr: unknown = [];
      try { arr = JSON.parse(raw); } catch { /* ignore malformed legacy data */ }
      if (Array.isArray(arr)) merge(arr as { name?: string; cmd?: string }[]);
      localStorage.removeItem(LEGACY_SNIP_KEY); // 迁移完成，避免重复导入
    }
    if (added) ElMessage.success(`已迁移 ${added} 条历史常用命令到统一脚本库`);
  } catch { /* ignore */ }
}
function readLegacyFromStore(): { name: string; script: string }[] {
  // 直接从统一库当前 items 快照取，避免依赖未导出的 readSavedScripts。
  return snips.value.map(s => ({ name: s.name, script: s.script }));
}
loadSnips();
migrateLegacySnips();

const show = ref(false);
const ed = ref({ id: "", name: "", cmd: "" });
function openAdd() { ed.value = { id: "", name: "", cmd: "" }; show.value = true; }
function save() {
  const name = ed.value.name.trim();
  const cmd = ed.value.cmd.trim();
  if (!name || !cmd) { ElMessage.warning("备注和命令都要填"); return; }
  if (snips.value.some(s => s.name === name && s.script === cmd)) { ElMessage.info("该脚本已存在"); show.value = false; return; }
  addScript(name, cmd);
  show.value = false;
}
async function remove(s: SavedScript) {
  try {
    await ElMessageBox.confirm(`删除常用命令「${s.name}」？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  removeScript(s.id);
}

const route = useRoute();
const router = useRouter();
// ?cmd= 初始命令仅消费一次：首次 WS 连接成功后下发，重连不再重复执行。
const pendingInitialCmd = ref(String(route.query.cmd || ""));
watch(() => route.query.cmd, (v) => { if (v) pendingInitialCmd.value = String(v); });
const { servers: serverList, refresh: refreshServers } = useServers();
const activeServerId = ref(localStorage.getItem("last_term_server") || "");
const isGlobalView = computed(() => !route.params.id);
const currentServerId = computed(() => (route.params.id as string) || activeServerId.value);

// ==================== 终端偏好（持久化） ====================
const TERM_PREFS_KEY = "term-prefs-v1";
interface TermPrefs { fontSize: number; fontFamily: string; theme: string }
const FONT_OPTIONS = [
  { label: "等宽默认", value: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace' },
  { label: "Consolas", value: 'Consolas, "Courier New", monospace' },
  { label: "JetBrains Mono", value: '"JetBrains Mono", Menlo, Consolas, monospace' },
  { label: "Courier New", value: '"Courier New", Courier, monospace' },
];
const THEME_PRESETS = [
  { name: "暗色经典", fg: "#dbe4f3", bg: "#05080f", cursor: "#7aa2ff", selection: "#264578" },
  { name: "深蓝", fg: "#c8d8ee", bg: "#0b1426", cursor: "#38bdf8", selection: "#1e3a5f" },
  { name: "护眼绿", fg: "#d6e9d6", bg: "#0d1710", cursor: "#6ee7a0", selection: "#1d4730" },
  { name: "浅色", fg: "#1f2937", bg: "#f8fafc", cursor: "#2563eb", selection: "#bfdbfe" },
  { name: "琥珀终端", fg: "#f5d99a", bg: "#100c05", cursor: "#fbbf24", selection: "#4a3208" },
];
function loadPrefs(): TermPrefs {
  const defaults: TermPrefs = { fontSize: 14, fontFamily: FONT_OPTIONS[0].value, theme: "暗色经典" };
  try {
    const raw = localStorage.getItem(TERM_PREFS_KEY);
    if (!raw) return defaults;
    const p = JSON.parse(raw) as Partial<TermPrefs>;
    return {
      fontSize: typeof p.fontSize === "number" ? Math.min(24, Math.max(10, p.fontSize)) : defaults.fontSize,
      fontFamily: typeof p.fontFamily === "string" ? p.fontFamily : defaults.fontFamily,
      theme: THEME_PRESETS.some(t => t.name === p.theme) ? p.theme! : defaults.theme,
    };
  } catch { return defaults; }
}
const initialPrefs = loadPrefs();
const fontSize = ref(initialPrefs.fontSize);
const fontFamily = ref(initialPrefs.fontFamily);
const themePreset = ref(initialPrefs.theme);
function activeTheme() { return THEME_PRESETS.find(t => t.name === themePreset.value) || THEME_PRESETS[0]; }
function persistPrefs() {
  try {
    localStorage.setItem(TERM_PREFS_KEY, JSON.stringify({ fontSize: fontSize.value, fontFamily: fontFamily.value, theme: themePreset.value }));
  } catch { /* ignore */ }
}
function applyPrefs() {
  persistPrefs();
  for (const t of tabs.value) {
    if (!t.term) continue;
    t.term.options.fontSize = fontSize.value;
    t.term.options.fontFamily = fontFamily.value;
    const th = activeTheme();
    t.term.options.theme = { foreground: th.fg, background: th.bg, cursor: th.cursor, selectionBackground: th.selection };
    sendResize(t);
  }
}
function adjustFontSize(delta: number) {
  const next = Math.min(24, Math.max(10, fontSize.value + delta));
  if (next !== fontSize.value) { fontSize.value = next; applyPrefs(); }
}

// ==================== 多标签会话管理 ====================
const tabs = shallowRef<TermTab[]>([]);
const activeTabId = ref("");
const activeTab = computed(() => tabs.value.find(t => t.id === activeTabId.value) || null);
const blocked = ref(false);
const blockedNote = ref("");
const isFullscreen = ref(false);
const findQuery = ref("");
const findMatches = ref<number[]>([]);
const findIndex = ref(-1);
const connState = computed<ConnState>(() => activeTab.value?.connState ?? "disconnected");
const connStateText = computed(() => {
  const t = activeTab.value;
  if (!t) return "未连接";
  if (t.connState === "connected") return "已连接";
  if (t.connState === "reconnecting") return `重连中 ${t.retryCount}/${MAX_RECONNECT}`;
  if (t.connState === "connecting") return "连接中";
  return "已断开";
});
const connHintText = computed(() => {
  const t = activeTab.value;
  if (!t) return "请新建或选择终端标签";
  if (t.connState === "connected") return "终端已连接，可直接输入命令";
  if (t.connState === "reconnecting") return `连接已断开，正在自动重连（第 ${t.retryCount}/${MAX_RECONNECT} 次）…`;
  if (t.connState === "connecting") return "正在连接 Agent PTY，连接后可直接输入命令";
  return "连接已断开，可点击「立即重连」手动恢复";
});

function tabServerInfo(t: TermTab | null): Server | null { return t?.info || null }
function setBoxRef(id: string, el: unknown) {
  const t = tabs.value.find(x => x.id === id);
  if (!t) return;
  t.box = (el as HTMLDivElement) || null;
  if (el && t.term && !t.term.element) attachTerminal(t, el as HTMLDivElement);
}
function attachTerminal(t: TermTab, box: HTMLDivElement) {
  const th = activeTheme();
  t.term = new Terminal({
    cursorBlink: true, fontSize: fontSize.value, fontFamily: fontFamily.value,
    theme: { foreground: th.fg, background: th.bg, cursor: th.cursor, selectionBackground: th.selection },
  });
  t.fit = new FitAddon();
  t.term.loadAddon(t.fit);
  t.term.open(box);
  // Ctrl+Shift+C 有选区时复制并拦截（避免误发 Ctrl+C 中断远端进程）；
  // Ctrl+Shift+V 从剪贴板读取并写入终端；无选区时 Ctrl+Shift+C 不拦截，保留原生发送。
  t.term.attachCustomKeyEventHandler((e: KeyboardEvent) => {
    if (!e.ctrlKey || !e.shiftKey) return true;
    const key = e.key.toLowerCase();
    if (key === "c" && t.term!.hasSelection()) {
      e.preventDefault();
      void copyText(t.term!.getSelection()).then(ok => {
        if (ok) ElMessage.success("已复制选区");
      });
      return false;
    }
    if (key === "v") {
      e.preventDefault();
      void pasteFromClipboard();
      return false;
    }
    return true;
  });
  // 右键菜单：有选区时复制，否则粘贴剪贴板内容。
  const contextHandler = (e: MouseEvent) => {
    e.preventDefault();
    if (t.term?.hasSelection()) {
      void copyText(t.term.getSelection()).then(ok => {
        if (ok) ElMessage.success("已复制选区");
      });
    } else {
      void pasteFromClipboard();
    }
  };
  t.contextHandler = contextHandler;
  box.addEventListener("contextmenu", contextHandler);
  t.dataDisp = t.term.onData((d) => {
    if (!t.ws || t.connSeq !== (t.ws as any).__seq || t.ws.readyState === WebSocket.CLOSED || t.ws.readyState === WebSocket.CLOSING) {
      bufferInput(t, d); reconnectTab(t.id); return;
    }
    if (t.ws.readyState === WebSocket.OPEN) t.ws!.send(JSON.stringify({ op: "input", data: d }));
    else bufferInput(t, d);
  });
  if (typeof ResizeObserver !== "undefined") {
    t.ro = new ResizeObserver(() => {
      if (t.id === activeTabId.value) sendResize(t);
    });
    t.ro.observe(box);
  }
}
function bufferInput(t: TermTab, d: string) {
  t.pendingInput += d;
  if (t.pendingInput.length > 4096) t.pendingInput = "";
}
// 从剪贴板读取文本写入当前终端（Ctrl+Shift+V / 右键菜单 / 工具栏「粘贴」共用）。
async function pasteFromClipboard() {
  const t = activeTab.value;
  if (!t) return;
  try {
    const text = await navigator.clipboard.readText();
    if (!text) return;
    if (t.ws?.readyState === WebSocket.OPEN && t.connSeq === (t.ws as any).__seq) {
      t.ws.send(JSON.stringify({ op: "input", data: text }));
    } else {
      bufferInput(t, text); // 断线时缓存，重连后自动下发
      ElMessage.info("终端重连中，剪贴板内容将在连接后写入");
    }
  } catch {
    ElMessage.warning("无法读取剪贴板，请使用 Ctrl+V 或浏览器允许的剪贴板权限");
  }
}
function sendResize(t: TermTab) {
  if (!t.fit || !t.box || !t.box.isConnected || t.box.offsetParent === null) return;
  try { t.fit.fit(); } catch { /* 隐藏标签无尺寸，跳过 */ }
  if (t.ws?.readyState === WebSocket.OPEN && t.term) {
    t.ws.send(JSON.stringify({ op: "resize", cols: t.term.cols, rows: t.term.rows }));
  }
}
function writeTab(t: TermTab, text: string) {
  if (!t.term) return;
  t.term.write(text);
  t.outputBuf = (t.outputBuf + text.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, "")).slice(-200000);
}

function switchTab(id: string) {
  if (id === activeTabId.value) return;
  activeTabId.value = id;
  const t = tabs.value.find(x => x.id === id);
  if (t) {
    blocked.value = false;
    findMatches.value = [];
    findIndex.value = -1;
    if (findQuery.value.trim()) { refreshFindMatches(); findIndex.value = findMatches.value.length ? 0 : -1; }
    nextTick(() => { sendResize(t); t.term?.focus(); });
  }
}
function newTab(serverId = currentServerId.value, requestedPath = ""): TermTab | null {
  if (!serverId) { ElMessage.warning("请先选择目标服务器"); return null; }
  if (tabs.value.length >= MAX_SESSIONS) { ElMessage.warning(`最多同时保持 ${MAX_SESSIONS} 个终端会话，请先关闭一个标签`); return null; }
  const t = newTabObj(serverId, requestedPath);
  tabs.value = [...tabs.value, t];
  activeTabId.value = t.id;
  blocked.value = false;
  nextTick(() => {
    if (!t.box) t.box = document.querySelector(`.term-instance:nth-of-type(${tabs.value.length}) > div:first-child`) as HTMLDivElement;
    void openTab(t);
  });
  return t;
}
function closeTab(id: string) {
  const i = tabs.value.findIndex(t => t.id === id);
  if (i < 0) return;
  const t = tabs.value[i];
  closeConn(t, true);
  clearWaitTimer(t);
  t.epoch.invalidate();
  try { t.dataDisp?.dispose(); } catch { /* ignore */ }
  t.dataDisp = null;
  if (t.contextHandler && t.box) { try { t.box.removeEventListener("contextmenu", t.contextHandler); } catch { /* ignore */ } }
  t.contextHandler = null;
  try { t.ro?.disconnect(); } catch { /* ignore */ }
  t.ro = null;
  try { t.term?.dispose(); } catch { /* ignore */ }
  t.term = null; t.fit = null; t.box = null;
  tabs.value = tabs.value.filter(x => x.id !== id);
  if (activeTabId.value === id) {
    const nextTab = tabs.value[Math.min(i, tabs.value.length - 1)];
    activeTabId.value = nextTab?.id || "";
    if (nextTab) nextTick(() => { sendResize(nextTab); nextTab.term?.focus(); });
  }
}
function clearRetryTimer(t: TermTab) {
  if (t.retryTimer !== null) { window.clearTimeout(t.retryTimer); t.retryTimer = null; }
}
function clearWaitTimer(t: TermTab) {
  if (t.waitTimer !== null) { window.clearTimeout(t.waitTimer); t.waitTimer = null; }
}
// 关闭/重连时让挂起的 waitOpen 立刻结束，避免 await 永久悬挂。
function resolveWait(t: TermTab, ok: boolean) {
  clearWaitTimer(t);
  const r = t.waitResolve;
  t.waitResolve = null;
  if (r) r(ok);
}
function closeConn(t: TermTab, userClosed = false) {
  clearRetryTimer(t);
  resolveWait(t, false);
  t.connSeq++;
  t.connected = false;
  try { (t.ws as any).__seq = -1; t.ws?.close(); } catch { /* ignore */ }
  t.ws = null;
  if (userClosed) { t.userClosed = true; t.connState = "disconnected"; }
}

function retry() {
  const t = activeTab.value;
  if (!t) { void openDefault(); return; }
  retryTab(t);
}
function retryTab(t: TermTab) {
  t.epoch.invalidate();
  t.pendingInput = "";
  blocked.value = false;
  t.opened = false;
  t.tried = false;
  t.userClosed = false;
  closeConn(t);
  void openTab(t);
}
// 手动「立即重连」：清空退避计数，立刻用新 ticket 重连。
function reconnectTab(id: string) {
  const t = tabs.value.find(x => x.id === id);
  if (!t) return;
  if (activeTabId.value !== id) switchTab(id);
  t.pendingInput = "";
  t.userClosed = false;
  connect(t);
}

function onServerChange(newId: string) {
  if (!newId) return;
  activeServerId.value = newId;
  localStorage.setItem("last_term_server", newId);
  if (isGlobalView.value && !tabs.value.length) void openDefault();
  else ElMessage.info("已选择目标服务器，点击「＋ 新建标签」可开新会话");
}
async function openDefault() {
  if (!currentServerId.value || tabs.value.length) return;
  newTab(currentServerId.value, String(route.query.path || ""));
}
async function openTab(t: TermTab) {
  const request = t.epoch.issue();
  if (isGlobalView.value && !serverList.value.length) {
    await refreshServers();
    if (!t.epoch.isCurrent(request)) return;
  }
  if (isGlobalView.value && serverList.value.length &&
      (!t.serverId || !serverList.value.some(s => s.id === t.serverId))) {
    const first = serverList.value.find(s => s.status === "online");
    if (first) {
      t.serverId = first.id;
      activeServerId.value = first.id;
      localStorage.setItem("last_term_server", first.id);
    }
  }
  if (!t.epoch.isCurrent(request) || !tabs.value.includes(t)) return;
  if (!t.serverId) { blocked.value = true; return; }
  if (t.opened) return;
  t.opened = true;
  t.tried = true;
  try {
    const { data } = await api.get(`/servers/${t.serverId}`);
    if (!t.epoch.isCurrent(request) || !tabs.value.includes(t)) return;
    t.info = data;
    if (data.status !== "online" || !supportsTerminal(data)) {
      if (activeTab.value === t) {
        blockedNote.value = !supportsTerminal(data) ? "该节点未报告交互终端能力。" : "目标服务器未在线或连接异常，无法打开终端。";
        blocked.value = true;
      }
      t.opened = false;
      t.connState = "disconnected";
      return;
    }
    t.shareCap = !!data.capabilities?.exec_stream;
    t.title = data.name || data.hostname || t.serverId;
  } catch {
    if (t.epoch.isCurrent(request) && activeTab.value === t) {
      blockedNote.value = "目标服务器未在线或连接异常，无法打开终端。";
      blocked.value = true;
    }
    t.opened = false;
    t.connState = "disconnected";
    return;
  }
  await nextTick();
  if (!t.epoch.isCurrent(request) || !tabs.value.includes(t) || !t.box) return;
  if (!t.term) attachTerminal(t, t.box);
  connect(t);
}
function connect(t: TermTab, isRetry = false) {
  if (!t.serverId || !tabs.value.includes(t)) return;
  clearRetryTimer(t);
  closeConn(t);
  if (!isRetry) { t.retryCount = 0; t.userClosed = false; }
  t.connState = isRetry ? "reconnecting" : "connecting";
  t.connected = false;
  tabs.value = [...tabs.value];
  const mySeq = t.connSeq;
  const session = `web-${Date.now()}-${mySeq}-${t.id}`;
  void openSocket(t, session, mySeq);
}
// 非用户主动断开：指数退避自动重连，每次重连都会重新换取新 ticket。
function scheduleReconnect(t: TermTab) {
  if (t.userClosed || !tabs.value.includes(t)) { t.connState = "disconnected"; return; }
  if (t.retryTimer !== null) return; // 已有待执行的重连，避免叠加
  if (t.retryCount >= MAX_RECONNECT) {
    t.connState = "disconnected";
    tabs.value = [...tabs.value];
    writeTab(t, "\r\n\x1b[31m── 自动重连已达上限（5/5），已停止重连，请点击「立即重连」手动恢复 ──\x1b[0m\r\n");
    return;
  }
  const attempt = t.retryCount + 1;
  t.retryCount = attempt;
  t.connState = "reconnecting";
  tabs.value = [...tabs.value];
  const delay = RECONNECT_DELAYS[attempt - 1];
  writeTab(t, `\x1b[33m── 第 ${attempt}/${MAX_RECONNECT} 次自动重连将在 ${(delay / 1000).toFixed(1)}s 后开始 ──\x1b[0m\r\n`);
  clearRetryTimer(t);
  t.retryTimer = window.setTimeout(() => {
    t.retryTimer = null;
    if (t.userClosed || !tabs.value.includes(t)) return;
    connect(t, true);
  }, delay);
}
async function openSocket(t: TermTab, session: string, mySeq: number) {
  let url: string;
  try {
    url = await wsTerminalURL(t.serverId, session);
  } catch {
    if (mySeq === t.connSeq && tabs.value.includes(t) && t.term) {
      writeTab(t, "\r\n\x1b[31m── 获取终端 ticket 失败，稍后自动重连，也可点击「立即重连」──\x1b[0m\r\n");
      scheduleReconnect(t);
    }
    return;
  }
  if (mySeq !== t.connSeq || !tabs.value.includes(t) || !t.term) return;
  const sock = new WebSocket(url);
  (sock as any).__seq = mySeq;
  t.ws = sock;
  sock.onmessage = (e) => {
    if (t.ws !== sock || (sock as any).__seq !== mySeq) return;
    writeTab(t, String(e.data));
  };
  sock.onopen = () => {
    if (t.ws !== sock || (sock as any).__seq !== mySeq) { try { sock.close(); } catch { /* ignore */ } return; }
    t.connected = true;
    t.connState = "connected";
    t.retryCount = 0;
    clearRetryTimer(t);
    resolveWait(t, true);
    if (activeTab.value === t) { blocked.value = false; }
    tabs.value = [...tabs.value];
    sendResize(t);
    if (t.pendingInput) {
      const data = t.pendingInput; t.pendingInput = "";
      try { sock.send(JSON.stringify({ op: "input", data })); } catch { /* ignore */ }
    }
    // URL ?cmd= 一次性初始命令（例如容器页「交互终端」跳转）：连接成功后下发，随后清除 query 防止刷新重复执行。
    if (pendingInitialCmd.value) {
      const initialCmd = pendingInitialCmd.value;
      pendingInitialCmd.value = "";
      void router.replace({ query: { ...route.query, cmd: undefined } });
      try { sock.send(JSON.stringify({ op: "input", data: initialCmd + "\r" })); } catch { /* ignore */ }
    }
    // URL ?path= 自动 cd：路径先 base64 编码，远端 base64 -d 还原后经 printf %q 安全引用。
    if (t.requestedPath) {
      const p = t.requestedPath;
      t.requestedPath = "";
      const payload = `cd "${b64ShellPath(p)}" 2>/dev/null || cd ${shQuotePosix(p)}; clear\r`;
      try { sock.send(JSON.stringify({ op: "input", data: payload })); } catch { /* ignore */ }
    }
  };
  sock.onclose = () => {
    if (t.ws !== sock || (sock as any).__seq !== mySeq) return;
    t.ws = null;
    t.connected = false;
    tabs.value = [...tabs.value];
    if (t.userClosed || !tabs.value.includes(t)) { t.connState = "disconnected"; return; }
    if (t.retryCount === 0) {
      writeTab(t, "\r\n\x1b[33m── 与服务器的连接已断开（远端关闭 / 网络异常）。正在尝试自动重连，5 次失败后请点击「立即重连」手动恢复 ──\x1b[0m\r\n");
    }
    scheduleReconnect(t);
  };
  writeTab(t, "connecting to agent PTY ...\r\n");
}
function b64ShellPath(p: string): string {
  const b64 = btoa(unescape(encodeURIComponent(p))).replace(/=+$/, "");
  return `$(printf '%s' '${b64}' | base64 -d)`;
}
function shQuotePosix(s: string): string { return `'${s.replace(/'/g, "'\\''")}'`; }

// 一键运行：命令 + 回车直接发 PTY。
async function run(s: SavedScript) {
  const t = activeTab.value;
  if (!t) { ElMessage.warning("请先打开终端标签"); return; }
  sendToTab(t, s.script + "\r", s.name);
}
function runCmdDirect(cmd: { label: string; cmd: string; danger?: boolean }) {
  const t = activeTab.value;
  if (!t) { ElMessage.warning("请先打开终端标签"); return; }
  const execute = () => sendToTab(t, cmd.cmd + "\r", cmd.label);
  if (cmd.danger) {
    ElMessageBox.confirm(`高危命令「${cmd.label}」将在服务器上执行：\n${cmd.cmd}`, "高危操作确认", {
      type: "warning", confirmButtonText: "确认执行", cancelButtonText: "取消",
    }).then(execute).catch(() => {});
  } else execute();
}
async function sendToTab(t: TermTab, data: string, label: string) {
  if (t.ws?.readyState === WebSocket.OPEN && t.connected) {
    t.ws.send(JSON.stringify({ op: "input", data }));
    ElMessage.success(`已下发：${label}`);
    return;
  }
  ElMessage.info("终端重连中，连上后自动下发");
  connect(t);
  const mySeq = t.connSeq;
  if (await waitOpen(8000, t, mySeq)) {
    t.ws?.send(JSON.stringify({ op: "input", data }));
    ElMessage.success(`已下发：${label}`);
  } else {
    ElMessage.error("重连失败，命令未下发，请重试");
  }
}
function waitOpen(ms: number, t: TermTab, mySeq: number): Promise<boolean> {
  return new Promise((resolve) => {
    const t0 = Date.now();
    const tick = () => {
      clearWaitTimer(t);
      if (!tabs.value.includes(t) || mySeq !== t.connSeq) resolve(false);
      else if (t.ws?.readyState === WebSocket.OPEN && t.connected) resolve(true);
      else if (Date.now() - t0 > ms) resolve(false);
      else t.waitTimer = window.setTimeout(tick, 200);
    };
    tick();
  });
}

function clearTerminal() {
  const t = activeTab.value;
  if (!t?.term) return;
  t.term.clear();
  t.outputBuf = "";
  findMatches.value = [];
  findIndex.value = -1;
  if (t.ws?.readyState === WebSocket.OPEN) t.ws.send(JSON.stringify({ op: "input", data: "\x0c" }));
}
function toggleFullscreen() {
  isFullscreen.value = !isFullscreen.value;
  nextTick(() => {
    const t = activeTab.value;
    if (t) sendResize(t);
    t?.term?.focus();
  });
}
function onKeyDown(e: KeyboardEvent) {
  if (e.key === "Escape" && isFullscreen.value) toggleFullscreen();
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
    e.preventDefault();
    (document.querySelector(".find-bar input") as HTMLInputElement | null)?.focus();
  }
}
function onWindowResize() { const t = activeTab.value; if (t) sendResize(t); }
let windowListenersAttached = false;
function attachWindowListeners() {
  if (windowListenersAttached) return;
  window.addEventListener("resize", onWindowResize);
  window.addEventListener("keydown", onKeyDown);
  windowListenersAttached = true;
}
function detachWindowListeners() {
  if (!windowListenersAttached) return;
  window.removeEventListener("resize", onWindowResize);
  window.removeEventListener("keydown", onKeyDown);
  windowListenersAttached = false;
}

// ==================== 输出缓冲关键字查找 ====================
// 匹配集合为终端缓冲区中的绝对行号；游标 findIndex 记录当前命中位置。
function collectMatches(t: TermTab, q: string): number[] {
  const term = t.term;
  if (!term || !q) return [];
  const buf = term.buffer.active;
  const needle = q.toLowerCase();
  const out: number[] = [];
  for (let i = 0; i < buf.length; i++) {
    const line = buf.getLine(i);
    if (!line) continue;
    if (line.translateToString(true).toLowerCase().includes(needle)) {
      out.push(i);
      if (out.length >= 1000) break;
    }
  }
  return out;
}
function refreshFindMatches(): number[] {
  const t = activeTab.value;
  const q = findQuery.value.trim();
  if (!t || !q) { findMatches.value = []; findIndex.value = -1; return []; }
  const m = collectMatches(t, q);
  findMatches.value = m;
  if (!m.length) findIndex.value = -1;
  else if (findIndex.value >= m.length) findIndex.value = m.length - 1;
  return m;
}
function jumpToMatch(index: number) {
  const t = activeTab.value;
  const m = findMatches.value;
  if (!t?.term || !m.length) return;
  const i = ((index % m.length) + m.length) % m.length;
  findIndex.value = i;
  const line = m[i];
  try { t.term.scrollToLine(line); } catch { /* ignore */ }
  const needle = findQuery.value.trim().toLowerCase();
  const row = t.term.buffer.active.getLine(line);
  if (row && needle) {
    const col = row.translateToString(true).toLowerCase().indexOf(needle);
    if (col >= 0) { try { t.term.select(col, line, needle.length); } catch { /* ignore */ } }
  }
}
function findNext() {
  const m = refreshFindMatches();
  if (!m.length) { findIndex.value = -1; ElMessage.info("未找到匹配"); return; }
  jumpToMatch(findIndex.value < 0 ? 0 : findIndex.value + 1);
}
function findPrev() {
  const m = refreshFindMatches();
  if (!m.length) { findIndex.value = -1; ElMessage.info("未找到匹配"); return; }
  jumpToMatch(findIndex.value < 0 ? m.length - 1 : findIndex.value - 1);
}
watch(findQuery, (q) => {
  if (!q.trim()) { findMatches.value = []; findIndex.value = -1; return; }
  refreshFindMatches();
  findIndex.value = findMatches.value.length ? 0 : -1;
  if (findMatches.value.length) jumpToMatch(0);
});

type QuickCmdItem = { label: string; cmd: string; danger?: boolean };
const QUICK_COMMANDS: QuickCmdItem[] = [
  { label: "htop", cmd: "htop" },
  { label: "docker ps", cmd: "docker ps" },
  { label: "df -h", cmd: "df -h" },
  { label: "free -m", cmd: "free -m" },
  { label: "ss -tulpn", cmd: "ss -tulpn" },
  { label: "公网IP", cmd: "curl -s ifconfig.me && echo" },
  { label: "BBR状态", cmd: "sysctl net.ipv4.tcp_congestion_control" },
  { label: "清理缓存", cmd: "sync; echo 3 > /proc/sys/vm/drop_caches && echo '缓存已清理'", danger: true },
];
// Windows ConPTY 节点：展示适配 PowerShell 的快捷命令（不再整块隐藏快捷面板）。
const WINDOWS_QUICK_COMMANDS: QuickCmdItem[] = [
  { label: "Get-Process", cmd: "Get-Process | Sort-Object CPU -Descending | Select-Object -First 10" },
  { label: "Get-Service", cmd: "Get-Service | Where-Object {$_.Status -eq 'Running'} | Select-Object -First 20" },
  { label: "netstat -ano", cmd: "netstat -ano | findstr LISTENING" },
  { label: "磁盘空间", cmd: "Get-PSDrive -PSProvider FileSystem | Select-Object Name,Used,Free" },
  { label: "系统信息", cmd: "systeminfo | Select-Object -First 20" },
  { label: "IP 配置", cmd: "ipconfig" },
];
const activeQuickCommands = computed(() => isWindows(tabServerInfo(activeTab.value)) ? WINDOWS_QUICK_COMMANDS : QUICK_COMMANDS);

// ==================== 分享链接 ====================
const shareCap = computed(() => !!activeTab.value?.shareCap);
const showShare = ref(false);
const showPreview = ref(false);
const creating = ref(false);
const shareForm = ref({ label: "", ttl: 3600, customTTL: 3600, maxUses: 0 });
const shareLinks = ref<ShareLink[]>([]);
const shareResult = ref<ShareLinkCreated | null>(null);
const curlExample = computed(() => {
  const r = shareResult.value;
  if (!r) return "";
  return `curl -N -X POST "${r.exec_url}" -H "Content-Type: application/json" -d '{"command":"uname -a","timeout_seconds":30}'`;
});

// 一键复制给 AI 的完整指令与规约说明（带有效期的完整结构化 Prompt）
const aiGuide = computed(() => {
  const r = shareResult.value;
  if (!r) return "";
  const srv = activeTab.value?.info || null;
  const srvName = srv?.name || activeTab.value?.serverId || currentServerId.value;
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
    `  {"server_id":"${activeTab.value?.serverId || currentServerId.value}","server_name":"${srvName}","expires_at":"${r.expires_at}","uses_left":${r.max_uses === 0 ? -1 : r.max_uses}}`,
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
  const t = activeTab.value;
  if (!t) return;
  const serverId = t.serverId;
  shareResult.value = null;
  showPreview.value = false;
  showShare.value = true;
  if (!t.info) {
    try {
      const { data } = await api.get(`/servers/${serverId}`);
      if (activeTab.value?.id === t.id) t.info = data;
    } catch { /* ignore */ }
  }
  if (activeTab.value?.serverId !== serverId) return;
  void loadShares();
}

async function loadShares() {
  const t = activeTab.value;
  if (!t) return;
  const serverId = t.serverId;
  try {
    const links = await listShareLinks(serverId);
    if (activeTab.value?.serverId === serverId) shareLinks.value = links;
  } catch { /* ignore */ }
}

async function createShare() {
  const t = activeTab.value;
  if (!t) return;
  const serverId = t.serverId;
  const ttl = shareForm.value.ttl === -1 ? shareForm.value.customTTL : shareForm.value.ttl;
  if (!ttl || ttl < 60 || ttl > 86400) { ElMessage.warning("有效期填 60~86400 秒"); return; }
  creating.value = true;
  try {
    const link = await createShareLink(serverId, {
      label: shareForm.value.label.trim(), ttl_seconds: ttl, max_uses: shareForm.value.maxUses || 0,
    });
    if (activeTab.value?.serverId !== serverId) {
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
        type: "success", duration: 4500,
      });
    } else {
      ElMessage.success("临时链接已生成，请点击一键复制发给 AI");
    }
  } catch (e) { ElMessage.error(errMsg(e)); }
  finally { creating.value = false; }
}

async function copyStr(s: string) {
  if (await copyText(s)) ElMessage.success("已复制到剪贴板");
  else ElMessage.error("复制失败，请手动选择复制");
}

async function editShareLabel(row: ShareLink) {
  let label: string;
  try {
    const r = await ElMessageBox.prompt("修改链接备注（仅本地展示标记，服务端备注不可变）", "编辑备注", {
      inputValue: row.label || "", inputPlaceholder: "如：给 AI 排障", inputValidator: (value: string) => value.length <= 30 || "备注最多 30 字",
    });
    label = r.value.trim();
  } catch { return; }
  const i = shareLinks.value.findIndex(l => l.id === row.id);
  if (i >= 0) shareLinks.value[i] = { ...row, label };
  ElMessage.success("备注已更新（本次会话有效）");
}

function copyShareExample(row: ShareLink) {
  const origin = location.origin;
  const example = [
    `curl -N -X POST "${origin}/api/v1/share/${row.id}/exec" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -H "Authorization: Bearer <YOUR_SHARE_TOKEN>" \\`,
    `  -d '{"command":"uname -a","timeout_seconds":30}'`,
    `# 链接备注：${row.label || '无备注'} | 已用：${row.used_count}/${row.max_uses || '∞'} | 最近使用：${row.last_used_at ? fmtTime(row.last_used_at) : '未使用'}`,
  ].join("\n");
  void copyStr(example);
}

async function revokeShare(row: ShareLink) {
  const t = activeTab.value;
  if (!t) return;
  const serverId = t.serverId;
  try {
    await ElMessageBox.confirm(`撤销远程链接「${row.label || row.id}」？AI 将立即无法使用。`, "确认撤销", { type: "warning", confirmButtonText: "撤销", cancelButtonText: "取消" });
  } catch { return; }
  if (activeTab.value?.serverId !== serverId) {
    ElMessage.warning("目标服务器已切换，已取消撤销操作");
    return;
  }
  try {
    await revokeShareLink(serverId, row.id);
    ElMessage.success("已撤销");
    void loadShares();
  } catch (e) { ElMessage.error(errMsg(e)); }
}

function fmtExp(row: ShareLink): string { return fmtTime(row.expires_at); }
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
// 全局视图下切换下拉目标只影响「新建标签」的默认服务器，旧标签完全保活。
watch(currentServerId, (newId, oldId) => {
  if (newId === oldId || !newId) return;
  if (!isGlobalView.value) return; // 单机路由由 route.params.id 的 watch 负责切机
  if (!tabs.value.length) void openDefault();
  else ElMessage.info("目标服务器已切换，点击「＋ 新建标签」可在新服务器上开会话");
});
// 单机路由 /servers/:id/terminal：params.id 变化时立即切到新机器，绝不停留在旧画面。
watch(() => route.params.id as string | undefined, (newId, oldId) => {
  if (!newId || newId === oldId || isGlobalView.value) return;
  const existing = tabs.value.find(t => t.serverId === newId);
  if (existing) { switchTab(existing.id); return; }
  if (tabs.value.length >= MAX_SESSIONS) {
    ElMessage.warning(`最多同时保持 ${MAX_SESSIONS} 个终端会话，请先关闭一个标签再切换到新服务器`);
    return;
  }
  newTab(newId, String(route.query.path || ""));
});
onMounted(() => {
  attachWindowListeners();
  void openDefault();
});
onActivated(() => {
  attachWindowListeners();
  // 自动重连由各标签自己的退避定时器负责，这里只做尺寸修复，避免重复换票。
  for (const t of tabs.value) sendResize(t);
  activeTab.value?.term?.focus();
});
onDeactivated(() => {
  // keep-alive 切走仅隐藏：不断开任何标签的 WS，保活全部会话。
  detachWindowListeners();
});
onUnmounted(() => {
  detachWindowListeners();
  for (const t of [...tabs.value]) closeTab(t.id);
  tabs.value = [];
});
</script>
<style scoped>
/* 多标签栏 */
.term-tabs { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-bottom: 10px; padding: 6px 8px; background: var(--surface); border: 1px solid var(--border); border-radius: 10px; }
.term-tab { display: inline-flex; align-items: center; gap: 6px; max-width: 240px; padding: 5px 10px; border: 1px solid var(--border); border-radius: 7px; cursor: pointer; font-size: 12px; color: var(--ink-2); background: var(--hover); }
.term-tab:hover { border-color: var(--brand); }
.term-tab.active { background: var(--brand-bg); border-color: var(--brand); color: var(--brand); }
.tab-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--ink-3); flex-shrink: 0; }
.term-tab:not(.offline) .tab-dot { background: var(--ok); }
.tab-name { max-width: 110px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
.tab-host { color: var(--ink-3); font-size: 10px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 80px; }
.tab-close { border: 0; background: none; color: var(--ink-3); font-size: 15px; line-height: 1; cursor: pointer; padding: 0 2px; }
.tab-close:hover { color: var(--bad); }
.tab-add { border: 1px dashed var(--border); background: transparent; color: var(--brand); border-radius: 7px; padding: 5px 10px; font-size: 12px; cursor: pointer; }
.tab-add:hover { background: var(--brand-bg); border-color: var(--brand); }
.tab-add:disabled { opacity: .45; cursor: not-allowed; }
.tab-count { font-size: 11px; margin-left: auto; }
.term-instance { position: relative; }
.reconnect-overlay { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,.45); z-index: 3; }
.reconnect-box { display: flex; flex-direction: column; align-items: center; gap: 10px; padding: 14px 18px; border-radius: 10px; background: rgba(10,14,22,.82); border: 1px solid var(--border); }
.reconnect-tip { color: #f5d99a; font-size: 12px; }
.tlayout { display: flex; gap: 14px; align-items: stretch; }
.sharebar { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 8px; }
.sharebar-left { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.term-head-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.term-actions { margin-left: auto; display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.find-bar { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; flex-wrap: wrap; }
.find-count { font-size: 12px; }
.conn-status { font-size: 12px; color: var(--ink-3); display: flex; align-items: center; gap: 6px; }
.conn-status .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ink-3); }
.conn-status.on { color: var(--ok); }
.conn-status.on .dot { background: var(--ok); box-shadow: 0 0 6px var(--ok-bg); }
.conn-status.warn { color: var(--warn); }
.conn-status.warn .dot { background: var(--warn); }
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
.conn-hint.is-err { border-color: var(--bad-bg); background: var(--bad-bg); color: var(--bad); }
.conn-hint-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; flex-shrink: 0; }
.conn-hint-note { margin-left: auto; font-size: 11px; }
.share-dialog :deep(.el-dialog__body) { padding-top: 8px; }
.form-row-compact { display: flex; gap: 16px; align-items: flex-start; }
.compact-item { flex: 1; margin-bottom: 12px; }
.ttl-wrap, .uses-wrap { display: flex; align-items: center; }
.gen-btn-wrap { margin-top: 2px; margin-bottom: 4px; }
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
.share-card-header { display: flex; align-items: center; justify-content: space-between; }
.share-card-title { display: flex; align-items: center; gap: 6px; font-weight: 600; font-size: 14px; color: var(--brand); }
.icon-bot { color: var(--brand); }
.share-meta-badges { display: flex; gap: 6px; }
.share-actions { display: flex; flex-direction: column; }
.copy-main-btn { width: 100%; font-weight: 600; font-size: 14px; height: 42px; letter-spacing: 0.3px; display: flex; align-items: center; justify-content: center; box-shadow: 0 2px 8px var(--brand-bg); }
.share-sub-actions { display: flex; align-items: center; justify-content: center; gap: 8px; font-size: 12px; flex-wrap: wrap; }
.divider-dot { color: var(--ink-3); opacity: 0.5; }
.preview-box { margin-top: 4px; border-top: 1px dashed var(--border); padding-top: 10px; }
.preview-label { font-size: 12px; color: var(--ink-3); margin-bottom: 6px; }
.preview-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  font-size: 12px; line-height: 1.6; background: var(--term-bg); color: var(--term-fg); border-color: var(--border);
}
.share-history-section { margin-top: 6px; }
.share-history-title { display: flex; align-items: center; gap: 6px; font-weight: 600; font-size: 13px; color: var(--ink); margin-bottom: 10px; }
.count-badge { background: var(--hover); color: var(--ink-3); font-size: 11px; padding: 1px 7px; border-radius: 10px; font-weight: normal; }
.share-table { border-radius: 8px; overflow: hidden; border: 1px solid var(--border); }
.term { flex: 1; min-width: 0; background: var(--term-bg); border-radius: 14px; padding: 14px; border: 1px solid var(--border); }
.term-fullscreen {
  position: fixed !important; inset: 0 !important; z-index: 2100 !important; width: 100vw !important; height: 100vh !important;
  border-radius: 0 !important; padding: 12px 16px !important; box-sizing: border-box !important;
}
.fs-exit-bar { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; padding-bottom: 6px; border-bottom: 1px solid var(--border); }
.fs-title { color: var(--term-fg); font-size: 13px; font-weight: 500; }
.snips { width: 264px; flex-shrink: 0; padding: 14px 16px; max-height: 68vh; overflow-y: auto; }
.shead { display: flex; align-items: center; justify-content: space-between; }
.snip { border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; margin-bottom: 8px; }
.sname { font-weight: 600; font-size: 13px; }
.scmd { font-size: 12px; color: var(--ink-3); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; margin: 2px 0 4px; }
.sops { display: flex; gap: 2px; }
.mono { font-family: monospace; }
.lbl-srv { font-size: 13px; color: var(--ink-2); font-weight: 500; }
.font-controls { display: inline-flex; align-items: center; border: 1px solid var(--border); border-radius: 6px; background: var(--surface); overflow: hidden; height: 28px; }
.t-btn { background: transparent; border: none; cursor: pointer; padding: 0 8px; height: 100%; font-size: 11px; font-weight: 700; color: var(--ink-2); transition: all 0.15s ease; }
.t-btn:hover { background: var(--hover); color: var(--brand); }
.t-font-lbl { font-size: 11px; color: var(--ink-3); padding: 0 4px; min-width: 32px; text-align: center; border-left: 1px solid var(--border); border-right: 1px solid var(--border); user-select: none; }
.quick-pills-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 12px; padding: 8px 12px; background: var(--surface); border: 1px solid var(--border); border-radius: 8px; }
.qp-label { font-size: 12px; color: var(--ink-3); font-weight: 500; }
.qp-pill { border: 1px solid var(--border); background: var(--hover); color: var(--ink-2); border-radius: 14px; padding: 2px 10px; font-size: 12px; font-family: monospace; cursor: pointer; transition: all 0.15s ease; }
.qp-pill:hover { border-color: var(--brand); background: var(--brand-bg); color: var(--brand); transform: translateY(-1px); }
.qp-pill.danger { border-color: var(--bad-bg); color: var(--bad); }
@media (max-width: 900px) {
  .tlayout { flex-direction: column; }
  .snips { width: auto; max-height: none; }
}
</style>
