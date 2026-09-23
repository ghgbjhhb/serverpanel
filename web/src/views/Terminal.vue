<template>
  <div v-if="blocked" class="card"><p>Agent 不在线，无法打开终端。</p><el-button @click="retry">重试</el-button></div>
  <template v-else>
    <div class="tlayout">
      <div class="term"><div ref="box" style="height:68vh" /></div>
      <div class="snips card">
        <div class="shead"><strong>常用命令</strong><el-button link type="primary" size="small" @click="openAdd">＋ 添加</el-button></div>
        <p class="muted tip">点 ▶ 一键下发到当前终端（自动回车执行）。存本机浏览器，各机器通用。</p>
        <div v-for="s in snips" :key="s.id" class="snip" :title="s.cmd">
          <div class="sname">{{ s.name }}</div>
          <div class="scmd mono">{{ s.cmd }}</div>
          <div class="sops">
            <el-button link type="primary" size="small" @click="run(s)">▶ 运行</el-button>
            <el-button link size="small" @click="openEdit(s)">编辑</el-button>
            <el-button link type="danger" size="small" @click="remove(s)">删除</el-button>
          </div>
        </div>
        <el-empty v-if="!snips.length" description="暂无常用命令，点右上添加" />
      </div>
    </div>
    <p class="muted">经 Master 透传到 Agent 本地 PTY，浏览器不直连 SSH、不存口令。会话起止已记审计日志。</p>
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
</template>
<script setup lang="ts">
import { nextTick, onActivated, onDeactivated, onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { api, wsTerminalURL } from "../api";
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
    await ElMessageBox.confirm(`删除常用命令「${s.name}」？`, "确认", { type: "warning" });
  } catch { return; }
  snips.value = snips.value.filter((x) => x.id !== s.id);
  persist();
}
const box = ref<HTMLDivElement>();
const route = useRoute();
const blocked = ref(false);
const connected = ref(false);
let term: Terminal | null = null;
let ws: WebSocket | null = null;
let fit: FitAddon | null = null;
let opened = false;
let dataDisp: { dispose(): void } | null = null;
function sendResize() {
  fit?.fit();
  if (ws?.readyState === WebSocket.OPEN && term) {
    ws.send(JSON.stringify({ op: "resize", cols: term.cols, rows: term.rows }));
  }
}
function onResize() { sendResize(); }
// closeConn keep-alive 切 tab 时释放 WS + 输入监听：activated 重建，避免残留多条连接/重复输入。
function closeConn() {
  connected.value = false;
  try { dataDisp?.dispose(); } catch { /* ignore */ }
  dataDisp = null;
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
  } catch { blocked.value = true; return; }
  await nextTick();
  term = new Terminal({ cursorBlink: true, fontSize: 14 });
  fit = new FitAddon();
  term.loadAddon(fit);
  term.open(box.value!);
  fit.fit();
  connect();
  window.addEventListener("resize", onResize);
}
function connect() {
  closeConn();
  const session = "web-" + Date.now();
  void openSocket(session);
}
// openSocket ticket 换取是异步的：失败直接提示不断线重连循环。
async function openSocket(session: string) {
  let url: string;
  try {
    url = await wsTerminalURL(route.params.id as string, session);
  } catch {
    if (term) term.writeln("\r\n\x1b[31m── 鉴权失败，请刷新页面重试 ──\x1b[0m");
    return;
  }
  // 换 ticket 期间若已切走/重建，不挂旧 socket。
  if (!term) return;
  ws = new WebSocket(url);
  ws.onmessage = (e) => term?.write(e.data);
  ws.onopen = () => { connected.value = true; sendResize(); };
  // 断线不再静默冻住：写出提示，用户按任意键即重连。
  ws.onclose = () => {
    ws = null;
    connected.value = false;
    if (term) term.writeln("\r\n\x1b[33m── 连接已断开，按任意键重连 ──\x1b[0m");
  };
  dataDisp = term?.onData((d) => {
    if (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
      connect();
      return;
    }
    if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ op: "input", data: d }));
  }) ?? null;
  term?.writeln("connecting to agent PTY ...");
}
function retry() {
  blocked.value = false;
  opened = false;
  open();
}
onMounted(open);
onActivated(() => { if (opened && !ws) connect(); else sendResize(); });
onDeactivated(closeConn);
onUnmounted(() => { window.removeEventListener("resize", onResize); closeConn(); term?.dispose(); term = null; opened = false; });
</script>
<style scoped>
.tlayout { display: flex; gap: 14px; align-items: stretch; }
.term { flex: 1; min-width: 0; background: var(--term-bg); border-radius: 14px; padding: 14px; border: 1px solid var(--border); }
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
