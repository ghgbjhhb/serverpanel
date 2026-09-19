<template>
  <div v-if="blocked" class="card"><p>Agent 不在线，无法打开终端。</p><el-button @click="retry">重试</el-button></div>
  <template v-else>
    <div class="term"><div ref="box" style="height:68vh" /></div>
    <p class="muted">经 Master 透传到 Agent 本地 PTY，浏览器不直连 SSH、不存口令。会话起止已记审计日志。</p>
  </template>
</template>
<script setup lang="ts">
import { nextTick, onActivated, onDeactivated, onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { api, wsTerminalURL } from "../api";
import "@xterm/xterm/css/xterm.css";
defineOptions({ name: "ServerTerminal" });
const box = ref<HTMLDivElement>();
const route = useRoute();
const blocked = ref(false);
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
  try { dataDisp?.dispose(); } catch { /* ignore */ }
  dataDisp = null;
  try { ws?.close(); } catch { /* ignore */ }
  ws = null;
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
  ws = new WebSocket(wsTerminalURL(route.params.id as string, session));
  ws.onmessage = (e) => term?.write(e.data);
  ws.onopen = () => sendResize();
  // 断线不再静默冻住：写出提示，用户按任意键即重连。
  ws.onclose = () => {
    ws = null;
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
<style scoped>.term { background: var(--term-bg); border-radius: 14px; padding: 14px; border: 1px solid var(--border); }</style>
