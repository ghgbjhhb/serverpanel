<template>
  <div v-if="blocked" class="card"><p>Agent 不在线，无法打开终端。</p><el-button @click="retry">重试</el-button></div>
  <template v-else>
    <div class="sharebar">
      <el-button type="primary" plain size="small" :disabled="!shareCap" @click="openShare">临时远程链接</el-button>
      <span v-if="opened && !shareCap" class="muted">Agent 需升级到 0.6.0+ 启用远程链接</span>
      <div class="term-actions">
        <span class="conn-status" :class="{ on: connected }"><span class="dot"></span>{{ connected ? "已连接" : "重连中" }}</span>
        <el-button size="small" @click="toggleFullscreen">{{ isFullscreen ? '退出全屏 (Esc)' : '全屏终端' }}</el-button>
      </div>
    </div>
    <div class="tlayout">
      <div class="term" :class="{ 'term-fullscreen': isFullscreen }">
        <div v-if="isFullscreen" class="fs-exit-bar">
          <span class="fs-title">终端全屏模式</span>
          <el-button size="small" type="primary" plain @click="toggleFullscreen">退出全屏 (Esc)</el-button>
        </div>
        <div ref="box" :style="{ height: isFullscreen ? 'calc(100vh - 54px)' : '68vh' }" />
      </div>
      <div class="snips card">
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
  <el-dialog v-model="showShare" title="远程链接（给 AI 的临时执行入口）" width="640px">
    <el-form :model="shareForm" label-width="76px">
      <el-form-item label="备注"><el-input v-model="shareForm.label" maxlength="30" placeholder="如：给AI排障" /></el-form-item>
      <el-form-item label="有效期">
        <el-select v-model="shareForm.ttl" style="width:150px">
          <el-option :value="900" label="15 分钟" />
          <el-option :value="3600" label="1 小时" />
          <el-option :value="86400" label="24 小时" />
          <el-option :value="-1" label="自定义…" />
        </el-select>
        <el-input-number v-if="shareForm.ttl === -1" v-model="shareForm.customTTL" :min="60" :max="86400" style="margin-left:8px" />
        <span v-if="shareForm.ttl === -1" class="muted" style="margin-left:6px">秒（60~86400）</span>
      </el-form-item>
      <el-form-item label="使用次数">
        <el-input-number v-model="shareForm.maxUses" :min="0" :max="100000" />
        <span class="muted" style="margin-left:6px">0 = 不限次数</span>
      </el-form-item>
    </el-form>
    <el-button type="primary" :loading="creating" @click="createShare">生成链接</el-button>
    <div v-if="shareResult" class="sresult">
      <p class="warnline">链接明文只显示这一次，复制后发给 AI，刷新也找不回。</p>
      <div class="srow"><span>执行地址</span><el-input :model-value="shareResult.exec_url" readonly /><el-button size="small" @click="copyStr(shareResult.exec_url)">复制</el-button></div>
      <div class="srow"><span>探测地址</span><el-input :model-value="shareResult.info_url" readonly /><el-button size="small" @click="copyStr(shareResult.info_url)">复制</el-button></div>
      <p class="muted">AI 调用示例（SSE 实时流，-N 不缓冲；先 GET 探测地址确认有效再 POST 命令）：</p>
      <pre class="scurl">{{ curlExample }}</pre>
      <el-button size="small" @click="copyStr(curlExample)">复制 curl</el-button>
      <el-button size="small" type="primary" plain @click="copyStr(aiGuide)">复制 AI 使用说明</el-button>
    </div>
    <el-divider />
    <div><strong>已有链接</strong><span class="muted">（明文不存库，只展示元数据；不用了就撤销）</span></div>
    <el-table :data="shareLinks" size="small" style="margin-top:8px">
      <el-table-column prop="label" label="备注" min-width="110" />
      <el-table-column prop="expires_at" label="过期" min-width="150" :formatter="fmtExp" />
      <el-table-column label="已用/限次" width="100" :formatter="fmtUses" />
      <el-table-column label="状态" width="80" :formatter="fmtShareState" />
      <el-table-column label="操作" width="80">
        <template #default="sp"><el-button link type="danger" size="small" @click="revokeShare(sp.row)">撤销</el-button></template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!shareLinks.length" description="暂无链接" />
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, nextTick, onActivated, onDeactivated, onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { api, copyText, errMsg, fmtTime, wsTerminalURL } from "../api";
import { createShareLink, listShareLinks, revokeShareLink } from "../api";
import type { ShareLink, ShareLinkCreated } from "../api";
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
const blocked = ref(false);
const connected = ref(false);
const isFullscreen = ref(false);
let term: Terminal | null = null;
let ws: WebSocket | null = null;
let fit: FitAddon | null = null;
let opened = false;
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
// closeConn 仅用于页面卸载/重连：关闭 WS（服务端据此回收 PTY），并让 connSeq+1
// 使挂起的 ticket 请求作废；输入监听不释放（全生命周期单例，见 onData 注释）。
function closeConn() {
  connSeq++;
  connected.value = false;
  try { ws?.close(); } catch { /* ignore */ }
  ws = null;
}
// 一键运行：命令 + 回车直接发 PTY（与手工输入同一通道）。
// 连接可能被中间链路静默掐断：非 OPEN 时自动重连一次再下发，而不是点也白点。
async function run(s: Snip) {
  const payload = JSON.stringify({ op: "input", data: s.cmd + "\r" });
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(payload);
    ElMessage.success(`已下发：${s.name}`);
    return;
  }
  ElMessage.info("终端重连中，连上后自动下发");
  connect();
  if (await waitOpen(8000) && ws && ws.readyState === WebSocket.OPEN) {
    ws.send(payload);
    ElMessage.success(`已下发：${s.name}`);
  } else {
    ElMessage.error("重连失败，请在终端按任意键重连后重试");
  }
}
function waitOpen(ms: number): Promise<boolean> {
  return new Promise((resolve) => {
    const t0 = Date.now();
    const tick = () => {
      if (ws && ws.readyState === WebSocket.OPEN) resolve(true);
      else if (Date.now() - t0 > ms) resolve(false);
      else window.setTimeout(tick, 200);
    };
    tick();
  });
}
async function open() {
  if (opened) return;
  opened = true;
  try {
    const { data } = await api.get(`/servers/${route.params.id}`);
    if (data.status !== "online") { blocked.value = true; return; }
    shareCap.value = !!data.capabilities?.exec_stream;
  } catch { blocked.value = true; return; }
  await nextTick();
  term = new Terminal({ cursorBlink: true, fontSize: 14 });
  fit = new FitAddon();
  term.loadAddon(fit);
  term.open(box.value!);
  fit.fit();
  // 输入监听全生命周期只注册一次：每次重连都 onData 会叠加监听，一键变多键。
  if (!dataDisp) {
    dataDisp = term.onData((d) => {
      if (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
        bufferInput(d);
        connect();
        return;
      }
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ op: "input", data: d }));
      else bufferInput(d); // CONNECTING：暂存，待 open 补发，不再丢键
    });
  }
  connect();
  window.addEventListener("resize", onResize);
  window.addEventListener("keydown", onKeyDown);
  // 侧栏折叠/抽屉打开只改变容器宽度、不触发 window.resize：用 RO 监听
  // 终端外壳尺寸，避免 PTY 列数与服务端不一致（输出换行错位）。
  if (typeof ResizeObserver !== "undefined" && box.value) {
    ro = new ResizeObserver(() => sendResize());
    ro.observe(box.value);
  }
}
function connect() {
  // 先占代次再关旧 socket：close 会触发旧 onclose，但 handler 认 sock 身份，不会误清新连接。
  connSeq++;
  const mySeq = connSeq;
  try { ws?.close(); } catch { /* ignore */ }
  ws = null;
  connected.value = false;
  const session = "web-" + Date.now();
  void openSocket(session, mySeq);
}
// openSocket ticket 换取是异步的：失败直接提示不断线重连循环。
async function openSocket(session: string, mySeq: number) {
  let url: string;
  try {
    url = await wsTerminalURL(route.params.id as string, session);
  } catch {
    if (mySeq === connSeq && term) term.writeln("\r\n\x1b[31m── 鉴权失败，请刷新页面重试 ──\x1b[0m");
    return;
  }
  // 换 ticket 期间若已切走/重建/销毁，丢弃本次结果，不挂旧 socket、不覆盖新 ws。
  if (mySeq !== connSeq || !term) return;
  const sock = new WebSocket(url);
  ws = sock;
  sock.onmessage = (e) => {
    if (ws !== sock) return;
    term?.write(e.data);
  };
  sock.onopen = () => {
    if (ws !== sock) { try { sock.close(); } catch { /* ignore */ } return; }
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
    connected.value = false;
    if (term) term.writeln("\r\n\x1b[33m── 连接已断开，按任意键重连 ──\x1b[0m");
  };
  term?.writeln("connecting to agent PTY ...");
}
function retry() {
  blocked.value = false;
  opened = false;
  open();
}
// 远程链接：给 AI 的临时命令执行入口（share token，有效期+次数+可撤销）。
// shareCap 老 Agent（<0.6.0）不懂 exec_stream，按钮禁用并提示升级。
const shareCap = ref(true);
const showShare = ref(false);
const creating = ref(false);
const shareForm = ref({ label: "", ttl: 3600, customTTL: 3600, maxUses: 0 });
const shareLinks = ref<ShareLink[]>([]);
const shareResult = ref<ShareLinkCreated | null>(null);
const curlExample = computed(() => shareResult.value
  ? `echo {"command":"uname -a"} > body.json\ncurl -N -X POST "${shareResult.value.exec_url}" -H "Content-Type: application/json" --data-binary @body.json`
  : "");
// 一键复制给 AI 的整段说明：链接 + 调用规约 + 有效期（过期时间自动填好）。
const aiGuide = computed(() => {
  const r = shareResult.value;
  if (!r) return "";
  return [
    `服务器临时访问授权（有效期至 ${fmtTime(r.expires_at)}，过期即焚，不要外传）：`,
    "",
    "1. 先探测有效性：",
    `   GET ${r.info_url}`,
    `   返回 {"server_name","expires_at","uses_left"}，404 = 已失效别再试。`,
    "",
    "2. 执行命令（以 root 身份，谨慎操作；one-shot：export/cd 只在本次内有效，多步用 && 或 ; 连写）：",
    `   POST ${r.exec_url}`,
    `   Body: {"command":"uname -a","timeout_seconds":30}（timeout 5..60s 可选，缺省 30s）`,
    `   返回 SSE 流：event: ready（建连）→ event: chunk 多条 {"seq":1,"data":"片段"}（seq 自增，按序拼接）→ event: done {"exit":0,"err":"","signal":"","truncated":false,"bytes":123,"limit":262144,"duration_ms":456}。`,
    "   curl（Linux/macOS）：",
    `   curl -N -X POST "${r.exec_url}" -H "Content-Type: application/json" --data-binary @body.json`,
    `   body.json 内容：{"command":"uname -a"}`,
    "   PowerShell（curl.exe 引号坑多，用文件传参）：",
    `   @{command="uname -a"} | ConvertTo-Json | Out-File -Encoding utf8 body.json`,
    `   Invoke-RestMethod -Method Post -Uri "${r.exec_url}" -ContentType "application/json" -InFile body.json`,
    "   Python：",
    `   import json, urllib.request`,
    `   req = urllib.request.Request("${r.exec_url}", data=json.dumps({"command":"uname -a"}).encode(), headers={"Content-Type":"application/json"})`,
    `   for line in urllib.request.urlopen(req): print(line.decode().rstrip())`,
    "",
    "3. 单命令输出上限 256KB（截断即 truncated:true + bytes/limit）；exit 非零看 err；环境已脱敏（*TOKEN*/*SECRET*/密码类变量不可见），别指望 env 里找凭证。",
  ].join("\n");
});
function openShare() {
  shareResult.value = null;
  showShare.value = true;
  void loadShares();
}
async function loadShares() {
  try {
    shareLinks.value = await listShareLinks(route.params.id as string);
  } catch { /* ignore */ }
}
async function createShare() {
  const ttl = shareForm.value.ttl === -1 ? shareForm.value.customTTL : shareForm.value.ttl;
  if (!ttl || ttl < 60 || ttl > 86400) { ElMessage.warning("有效期填 60~86400 秒"); return; }
  creating.value = true;
  try {
    shareResult.value = await createShareLink(route.params.id as string, {
      label: shareForm.value.label.trim(), ttl_seconds: ttl, max_uses: shareForm.value.maxUses || 0,
    });
    ElMessage.success("链接已生成，复制后发给 AI");
    void loadShares();
  } catch (e) {
    ElMessage.error(errMsg(e));
  } finally {
    creating.value = false;
  }
}
async function copyStr(s: string) {
  if (await copyText(s)) ElMessage.success("已复制");
  else ElMessage.error("复制失败，请手动选择复制");
}
async function revokeShare(row: ShareLink) {
  try {
    await ElMessageBox.confirm(`撤销远程链接「${row.label || row.id}」？AI 将立即无法使用。`, "确认撤销", { type: "warning", confirmButtonText: "撤销", cancelButtonText: "取消" });
  } catch { return; }
  try {
    await revokeShareLink(route.params.id as string, row.id);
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
onMounted(open);
onActivated(() => {
  // WS 已死（网络抖动/Master 重启）才重连；正常切 tab 保留远端 shell 与 xterm 缓冲，
  // 不再 closeConn —— 之前切走会杀掉远端进程（cd 状态、跑了一半的命令全丢），
  // 重来的是一个全新空 shell，而注释却说"重连恢复"，体验断层。
  if (opened && (!ws || ws.readyState !== WebSocket.OPEN)) {
    connect();
  } else {
    sendResize();
  }
  term?.focus();
});
onDeactivated(() => {
  // keep-alive 切走仅隐藏：不关 WS、不销毁 xterm，会话持续。页面卸载才 onUnmounted 清理。
});
onUnmounted(() => {
  window.removeEventListener("resize", onResize);
  window.removeEventListener("keydown", onKeyDown);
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
.sharebar { display: flex; align-items: center; gap: 10px; margin-bottom: 12px; }
.term-actions { margin-left: auto; display: flex; align-items: center; gap: 10px; }
.conn-status { font-size: 12px; color: var(--ink-3); display: flex; align-items: center; gap: 6px; }
.conn-status .dot { width: 7px; height: 7px; border-radius: 50%; background: #94a3b8; }
.conn-status.on { color: var(--ok); }
.conn-status.on .dot { background: var(--ok); box-shadow: 0 0 6px rgba(22, 163, 74, 0.4); }
.sresult { margin-top: 12px; border: 1px dashed var(--border); border-radius: 8px; padding: 10px 12px; }
.warnline { color: #b54708; margin: 0 0 8px; }
.srow { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
.srow > span { flex-shrink: 0; width: 64px; font-size: 13px; }
.scurl { background: var(--term-bg); border-radius: 8px; padding: 10px 12px; white-space: pre-wrap; word-break: break-all; font-size: 12px; }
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
  border-bottom: 1px solid rgba(255, 255, 255, 0.15);
}
.fs-title {
  color: #e5e7eb;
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
@media (max-width: 900px) {
  .tlayout { flex-direction: column; }
  .snips { width: auto; max-height: none; }
}
</style>
