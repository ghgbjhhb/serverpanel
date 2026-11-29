<template>
  <p v-if="text" class="hint" :class="fail ? 'bad' : 'ok'">最近下发：{{ text }}</p>
</template>
<script setup lang="ts">
// 下发提示：由父页写操作后显式 load()/load({ poll: true }) 刷新。
// 优先读取按模块维度的 last_apply_by_kind[kind]，无数据时回退旧 last_apply，避免模块串台。
import { computed, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { api, ago, type ApplyRecord } from "../api";
const props = defineProps<{ kind?: string }>();
const route = useRoute();
const text = ref("");
const fail = computed(() => /失败|fail|error/i.test(text.value));
const serverId = () => route.params.id as string;

// 模块内部 key → 中文名，避免把 firewall / realm 等术语直接暴露在界面上。
const kindNames: Record<string, string> = {
  firewall: "防火墙", realm: "端口转发", frp: "内网穿透", container: "容器",
  containers: "容器", docker: "容器", logs: "日志", terminal: "终端",
  system: "系统", dns: "DNS", automation: "自动化", backup: "备份", sites: "站点"
};
function kindLabel(kind: string): string {
  return kindNames[kind.toLowerCase()] || kind.charAt(0).toUpperCase() + kind.slice(1);
}
function statusLabel(status: string): string {
  const s = status.toLowerCase();
  if (s === "ok" || s === "success") return "成功";
  if (s === "fail" || s === "error") return "失败";
  return status;
}

// 短轮询定时器，写操作后可自动跟进出结果；任何情况下都会清理。
const pollTimers: number[] = [];
function clearPoll() {
  for (const t of pollTimers) window.clearTimeout(t);
  pollTimers.length = 0;
}

function formatRecord(rec: ApplyRecord): string {
  const agoText = rec.updated_at ? `（${ago(rec.updated_at)}）` : "";
  return `${statusLabel(rec.status)} ${rec.message || ""}${agoText}`.trim();
}

// 兼容旧数据：没有 by_kind 时，仅当 last_apply 属于当前 kind（或未指定 kind）才展示。
function legacyText(raw: string): string {
  if (!raw) return "";
  if (!props.kind) return raw;
  return raw.toLowerCase().startsWith(props.kind.toLowerCase()) ? raw : "";
}

// 单次拉取：返回展示文本与该模块记录的 updated_at，供短轮询判断是否已更新。
async function fetchOnce(): Promise<{ text: string; updatedAt?: string }> {
  if (document.hidden) return { text: text.value };
  try {
    const { data } = await api.get(`/servers/${serverId()}`);
    const byKind: Record<string, ApplyRecord> | undefined = data?.last_apply_by_kind;
    let updatedAt: string | undefined;
    let display: string;
    if (props.kind && byKind && byKind[props.kind]) {
      const rec = byKind[props.kind];
      updatedAt = rec.updated_at;
      display = formatRecord(rec);
    } else if (!props.kind && byKind && typeof byKind === "object") {
      const parts = Object.entries(byKind).map(([kind, rec]) => `${kindLabel(kind)}：${formatRecord(rec)}`);
      display = parts.length ? parts.join("；") : legacyText(data?.last_apply || "");
      updatedAt = Object.values(byKind).map(rec => rec?.updated_at).filter(Boolean).sort().pop();
    } else {
      display = legacyText(data?.last_apply || "");
    }
    return { text: display, updatedAt };
  } catch {
    return { text: "" };
  }
}

async function load(opts?: { poll?: boolean }) {
  clearPoll();
  const target = serverId();
  const first = await fetchOnce();
  text.value = first.text;
  if (!opts?.poll || document.hidden) return;
  // 短轮询 3 次（1.2s / 2.8s / 5s）：updated_at 变化时立即停止，否则到上限停止。
  [1200, 2800, 5000].forEach((delay) => {
    pollTimers.push(window.setTimeout(async () => {
      if (serverId() !== target || document.hidden) return;
      const next = await fetchOnce();
      text.value = next.text;
      if (first.updatedAt && next.updatedAt && next.updatedAt !== first.updatedAt) clearPoll();
    }, delay));
  });
}

function pollAfterWrite() { void load({ poll: true }); }
defineExpose({ load, pollAfterWrite });
// 切机与卸载都清理全部定时器，避免跨机器串数据。
watch(() => route.params.id, () => { clearPoll(); void load(); }, { immediate: true });
onUnmounted(clearPoll);
</script>
<style scoped>
.hint { margin: 0 0 12px; font-size: 12px; }
.hint.ok { color: var(--ok); }
.hint.bad { color: var(--bad); }
</style>
