<template><div ref="box" style="height:80vh;background:#000" /></template>
<script setup lang="ts">
// xterm.js + Master透传WS：浏览器不直连SSH，无口令落地。
import { onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";

const box = ref<HTMLDivElement>();
const route = useRoute();
let term: Terminal | null = null;
let ws: WebSocket | null = null;

onMounted(() => {
  term = new Terminal({ cursorBlink: true });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(box.value!);
  fit.fit();
  const session = "web-" + Date.now();
  const proto = location.protocol === "https:" ? "wss" : "ws";
  ws = new WebSocket(`${proto}://${location.host}/api/v1/ws/terminal/${route.params.id}?session=${session}`);
  ws.onmessage = (e) => term?.write(e.data);
  term.onData((d) => ws?.send(d));
  window.addEventListener("resize", () => fit.fit());
});

onUnmounted(() => { ws?.close(); term?.dispose(); });
</script>
