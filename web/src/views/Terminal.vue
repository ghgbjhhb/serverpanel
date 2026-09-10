<template>
  <div class="page-head"><h1>终端 <span class="muted mono">{{ $route.params.id }}</span></h1><el-button @click="$router.back()">返回</el-button></div>
  <div class="term"><div ref="box" style="height:72vh" /></div>
  <p class="muted">经 Master 透传到 Agent 本地 PTY，浏览器不直连 SSH、不存口令。会话起止已记审计日志。</p>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
const box = ref<HTMLDivElement>();
const route = useRoute();
let term: Terminal | null = null;
let ws: WebSocket | null = null;
let fit: FitAddon | null = null;
onMounted(() => {
  term = new Terminal({ cursorBlink: true, fontSize: 14 });
  fit = new FitAddon();
  term.loadAddon(fit);
  term.open(box.value!);
  fit.fit();
  const session = "web-" + Date.now();
  const proto = location.protocol === "https:" ? "wss" : "ws";
  const tk = localStorage.getItem("token");
  void tk;
  ws = new WebSocket(`${proto}://${location.host}/api/v1/ws/terminal/${route.params.id}?session=${session}&token=${localStorage.getItem("token")}`);
  ws.onmessage = (e) => term?.write(e.data);
  term.onData((d) => ws?.send(d));
  term.writeln("connecting to agent PTY ...");
  window.addEventListener("resize", () => fit?.fit());
});
onUnmounted(() => { ws?.close(); term?.dispose(); });
</script>
<style scoped>.term { background: #0b1220; border-radius: 14px; padding: 14px; border: 1px solid var(--border); }</style>