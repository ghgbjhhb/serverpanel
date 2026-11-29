<template>
  <PageHead title="防火墙规则" desc="安全规则与端口放行管理">
    <template #icon><ShieldHalf class="hicon" /></template>
    <template #actions>
      <el-popconfirm title="重载将全量下发规则到 Agent，继续？" @confirm="reload">
        <template #reference><el-button>重载下发</el-button></template>
      </el-popconfirm>
    </template>
  </PageHead>
  <ApplyHint ref="hint" kind="firewall" />
  
  <div class="card firewall-status" v-loading="statusLoading">
    <div class="status-head">
      <strong>主机防火墙状态</strong>
      <el-button size="small" :disabled="systemBusy || !online" :loading="statusLoading" @click="refreshStatus">刷新状态</el-button>
    </div>
    <div class="status-summary">
      <span class="muted">后端</span><strong>{{ hostStatus?.backend === "none" ? "未检测到" : hostStatus?.backend || "未知" }}</strong>
      <el-tag v-if="hostStatus" :type="hostStatus.state === 'running' ? 'success' : hostStatus.state === 'stopped' ? 'info' : 'warning'">{{ stateLabel[hostStatus.state] }}</el-tag>
      <span v-if="hostStatus?.backend === 'nftables'" class="muted">状态指 systemd 服务，实际内核规则见下方</span>
      <span v-if="hostStatus" class="muted">读取于 {{ new Date(hostStatus.observedAt).toLocaleTimeString() }}{{ statusError || !online ? "（历史状态）" : "" }}</span>
    </div>
    <div v-if="hostStatus?.policy" class="policy-row"><span class="muted">默认策略：</span>{{ hostStatus.policy }}</div>
    <el-alert v-if="!online || statusError" :title="!online ? '服务器离线或连接状态未知' : statusError" type="warning" :closable="false" show-icon />
    <div v-if="canControl" class="status-actions">
      <el-button v-if="hostStatus?.state === 'stopped'" type="success" size="small" :loading="systemBusy" :disabled="statusLoading" @click="systemAction('start')">启动</el-button>
      <el-button v-if="hostStatus?.state === 'running'" type="danger" plain size="small" :loading="systemBusy" :disabled="statusLoading" @click="systemAction('stop')">停止</el-button>
      <el-button v-if="hostStatus?.state === 'running'" size="small" :loading="systemBusy" :disabled="statusLoading" @click="systemAction('reload')">重载服务</el-button>
    </div>
    <el-collapse v-if="hostStatus?.output">
      <el-collapse-item title="主机实际规则及配置" name="actual">
        <pre class="firewall-output">{{ hostStatus.output }}</pre>
      </el-collapse-item>
    </el-collapse>
  </div>
  <div class="card table-card">
    <div class="status-head"><strong>面板期望规则</strong><span class="muted">此列表为保存的配置，不代表主机已实际生效</span></div>
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="protocol" label="协议" width="100" />
      <el-table-column label="端口" width="140">
        <template #default="{ row }">{{ row.port_start === row.port_end ? row.port_start : row.port_start + " - " + row.port_end }}</template>
      </el-table-column>
      <el-table-column prop="source" label="来源" min-width="140">
        <template #default="{ row }">{{ row.source || "所有来源 (0.0.0.0/0)" }}</template>
      </el-table-column>
      <el-table-column prop="action" label="动作" width="90">
        <template #default="{ row }">
          <el-tag size="small" :type="row.action === 'allow' ? 'success' : 'danger'">{{ row.action === 'allow' ? '放行' : '拒绝' }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="comment" label="备注" min-width="120" />
      <el-table-column label="期望启用" width="100">
        <template #default="{ row }"><el-switch v-model="row.enabled" :disabled="busy" @change="toggle(row)" /></template>
      </el-table-column>
      <el-table-column label="操作" width="80" align="right">
        <template #default="{ row }"><el-button link type="danger" size="small" :disabled="busy" @click="remove(row)">删除</el-button></template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无规则" />
  </div>

  <div class="card add-card">
    <div class="add-head">
      <strong>添加放行规则</strong>
      <div class="preset-box">
        <span class="muted">常用预设：</span>
        <el-select v-model="selectedPreset" placeholder="快速选择端口模板" clearable size="small" style="width:200px" @change="applyPreset">
          <el-option v-for="p in presets" :key="p.label" :label="p.label" :value="p.label" />
        </el-select>
      </div>
    </div>
    <el-form :inline="true" :model="f" :rules="rules" ref="formRef" class="rule-form">
      <el-form-item prop="protocol"><el-select v-model="f.protocol" style="width:110px"><el-option value="tcp" /><el-option value="udp" /><el-option value="tcp/udp" /></el-select></el-form-item>
      <el-form-item prop="port_start"><el-input v-model.number="f.port_start" placeholder="起始端口" style="width:110px" /></el-form-item>
      <el-form-item prop="port_end"><el-input v-model.number="f.port_end" placeholder="结束端口" style="width:110px" /></el-form-item>
      <el-form-item prop="source"><el-input v-model="f.source" placeholder="来源 IP/CIDR，空=所有来源" style="width:180px" /></el-form-item>
      <el-form-item prop="action"><el-select v-model="f.action" style="width:100px"><el-option value="allow" label="放行" /><el-option value="deny" label="拒绝" /></el-select></el-form-item>
      <el-form-item><el-input v-model="f.comment" placeholder="备注" style="width:150px" maxlength="60" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="busy" @click="add">添加规则</el-button></el-form-item>
    </el-form>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { ShieldHalf } from "lucide-vue-next";
import { api, errMsg, type FirewallRule } from "../api";
import ApplyHint from "../components/ApplyHint.vue";
import PageHead from "../components/PageHead.vue";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
import { createRequestEpoch } from "../utils/requestEpoch";
const route = useRoute();
const { server } = useServer(() => route.params.id as string);
const online = computed(() => server.value?.status === "online");
type FirewallState = "running" | "stopped" | "unknown" | "missing";
type FirewallBackend = "ufw" | "firewalld" | "nftables" | "none";
interface HostFirewallStatus { backend: FirewallBackend; state: FirewallState; output: string; policy: string; observedAt: number }
const stateLabel: Record<FirewallState, string> = { running: "运行中", stopped: "已停止", unknown: "未知", missing: "未安装" };
const hostStatus = ref<HostFirewallStatus>();
const statusLoading = ref(false);
const systemBusy = ref(false);
const statusError = ref("");
const epoch = createRequestEpoch();
const canControl = computed(() => online.value && !statusError.value && !!hostStatus.value && ["running", "stopped"].includes(hostStatus.value.state));
const statusScript = String.raw`export LC_ALL=C
if command -v ufw >/dev/null 2>&1; then
  printf "BACKEND:ufw\n"
  result=$(ufw status verbose 2>&1) || { printf "%s\n" "$result"; exit 1; }
  case "$result" in
    "Status: active"*) printf "STATE:running\n";;
    "Status: inactive"*) printf "STATE:stopped\n";;
    *) printf "STATE:unknown\n";;
  esac
  printf "RULES:\n%s\n" "$result"
  case "$result" in "Status: inactive"*) printf "\n--- 已保存规则（未启用） ---\n"; ufw show added;; esac
elif command -v firewall-cmd >/dev/null 2>&1; then
  printf "BACKEND:firewalld\n"
  state=$(firewall-cmd --state 2>&1)
  case "$state" in
    running) printf "STATE:running\nRULES:\n默认区域："; firewall-cmd --get-default-zone || exit 1; printf "\n--- 运行规则 ---\n"; firewall-cmd --list-all-zones || exit 1; printf "\n--- 永久配置 ---\n"; firewall-cmd --permanent --list-all-zones || exit 1;;
    "not running") printf "STATE:stopped\nRULES:\nfirewalld 未运行，无法通过运行中的 daemon 读取规则。\n";;
    *) printf "%s\n" "$state"; exit 1;;
  esac
elif command -v nft >/dev/null 2>&1; then
  printf "BACKEND:nftables\n"
  state=$(systemctl is-active nftables 2>/dev/null)
  case "$state" in active) printf "STATE:running\n";; inactive|failed) printf "STATE:stopped\n";; *) printf "STATE:unknown\n";; esac
  printf "RULES:\n--- 内核实际规则 ---\n"
  nft list ruleset || exit 1
else
  printf "BACKEND:none\nSTATE:missing\nRULES:\n未检测到 UFW、Firewalld 或 NFTables。\n"
fi`;
async function refreshStatus() {
  if (!online.value || statusLoading.value) return;
  const serverId = route.params.id as string;
  const request = epoch.issue();
  statusLoading.value = true;
  statusError.value = "";
  try {
    const r = await runExecAndWait(serverId, statusScript);
    if (!epoch.isCurrent(request) || route.params.id !== serverId) return;
    if (!r.ok) { statusError.value = r.output || "读取防火墙失败"; return; }
    const match = /^BACKEND:(ufw|firewalld|nftables|none)\r?\nSTATE:(running|stopped|unknown|missing)\r?\nRULES:\r?\n([\s\S]*)/.exec(r.output);
    if (!match) { statusError.value = "主机返回的防火墙状态无法识别"; return; }
    const output = match[3].trim();
    hostStatus.value = { backend: match[1] as FirewallBackend, state: match[2] as FirewallState, output, policy: match[1] === "ufw" ? (/^Default:\s*(.+)$/m.exec(output)?.[1] || "") : "", observedAt: Date.now() };
  } catch (e: unknown) { if (epoch.isCurrent(request)) statusError.value = errMsg(e, "读取防火墙失败"); }
  finally { if (epoch.isCurrent(request)) statusLoading.value = false; }
}
async function systemAction(action: "start" | "stop" | "reload") {
  const backend = hostStatus.value?.backend;
  const serverId = route.params.id as string;
  if (!backend || backend === "none" || !canControl.value || systemBusy.value || statusLoading.value) return;
  const label = { start: "启动", stop: "停止", reload: "重载" }[action];
  try { await ElMessageBox.confirm(`${label} ${backend} 可能改变当前网络访问状态，确认操作？`, `${label}防火墙`, { type: "warning" }); } catch { return; }
  if (route.params.id !== serverId || !online.value) return;
  systemBusy.value = true;
  try {
    const { data } = await api.post<{ script: string }>(`/servers/${serverId}/firewall/system`, { backend, action });
    const r = await runExecAndWait(serverId, data.script);
    if (route.params.id !== serverId) return;
    if (!r.ok) { ElMessage.error(r.output || `${label}失败`); }
    else ElMessage.success(`${label}命令执行完成，正在回读状态`);
  } catch (e: unknown) { ElMessage.error(errMsg(e, `${label}失败`)); }
  finally { systemBusy.value = false; if (route.params.id === serverId) void refreshStatus(); }
}
watch([() => route.params.id, online], ([id, value], [previousId]) => {
  if (id !== previousId) {
    epoch.invalidate();
    hostStatus.value = undefined;
    statusError.value = "";
    statusLoading.value = false;
  }
  if (value) void refreshStatus();
}, { immediate: true });
onUnmounted(() => epoch.invalidate());
const hint = ref<{ load: () => void } | null>(null);
const formRef = ref<FormInstance>();
const rows = ref<FirewallRule[]>([]);
const loading = ref(false);
const busy = ref(false);
const f = ref<FirewallRule>({ protocol: "tcp", port_start: 22, port_end: 22, source: "", action: "allow", comment: "", enabled: true });

interface PortPreset {
  label: string;
  protocol: "tcp" | "udp" | "tcp/udp";
  port_start: number;
  port_end: number;
  comment: string;
}

const presets: PortPreset[] = [
  { label: "SSH (22)", protocol: "tcp", port_start: 22, port_end: 22, comment: "SSH 远程管理" },
  { label: "HTTP (80)", protocol: "tcp", port_start: 80, port_end: 80, comment: "HTTP 网站" },
  { label: "HTTPS (443)", protocol: "tcp", port_start: 443, port_end: 443, comment: "HTTPS 加密网站" },
  { label: "MySQL (3306)", protocol: "tcp", port_start: 3306, port_end: 3306, comment: "MySQL 数据库" },
  { label: "Redis (6379)", protocol: "tcp", port_start: 6379, port_end: 6379, comment: "Redis 缓存" },
  { label: "PostgreSQL (5432)", protocol: "tcp", port_start: 5432, port_end: 5432, comment: "PostgreSQL 数据库" },
  { label: "Docker Registry (5000)", protocol: "tcp", port_start: 5000, port_end: 5000, comment: "Docker 仓库" },
  { label: "DNS (53)", protocol: "tcp/udp", port_start: 53, port_end: 53, comment: "DNS 解析服务" },
  { label: "NTP (123)", protocol: "udp", port_start: 123, port_end: 123, comment: "NTP 时间同步" },
];

const selectedPreset = ref("");
function applyPreset(label: string) {
  if (!label) return;
  const found = presets.find(p => p.label === label);
  if (found) {
    f.value.protocol = found.protocol;
    f.value.port_start = found.port_start;
    f.value.port_end = found.port_end;
    f.value.comment = found.comment;
    f.value.action = "allow";
  }
}
const portRule = (_r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const n = v as number;
  if (!Number.isInteger(n) || n < 1 || n > 65535) cb(new Error("端口 1-65535"));
  else cb();
};
const rules = {
  port_start: [{ validator: portRule, trigger: "blur" }],
  port_end: [{ validator: portRule, trigger: "blur" }],
  source: [{ max: 64, message: "来源过长", trigger: "blur" }]
};
function dangerOf(r: FirewallRule): string {
  if (r.action === "deny" && r.port_start <= 22 && r.port_end >= 22) return "将拒绝 SSH(22)，可能断连自己，继续？";
  if (r.action === "allow" && r.source === "0.0.0.0/0" && r.port_start === 1 && r.port_end === 65535) return "将放行全部端口，确认？";
  return "";
}
async function load() {
  loading.value = true;
  try {
    const { data } = await api.get(`/servers/${route.params.id}/firewall/rules`);
    rows.value = data.items ?? [];
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
function pingApply() { window.setTimeout(() => hint.value?.load(), 1200); }
async function reload() {
  try { await api.post(`/servers/${route.params.id}/firewall/reload`); ElMessage.success("已提交下发请求，实际状态请刷新确认"); load(); pingApply(); }
  catch (e: unknown) { ElMessage.error(errMsg(e, "下发失败")); }
}
async function toggle(row: FirewallRule) {
  busy.value = true;
  try { await api.put(`/servers/${route.params.id}/firewall/rules/${row.id}`, row); ElMessage.success("已保存，下发结果见上方提示"); pingApply(); }
  catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
    // switch 的 v-model 已改，按服务端真值重渲染还原。
    void load();
  }
  finally { busy.value = false; }
}
async function add() {
  const serverId = route.params.id as string;
  const draft = { ...f.value };
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (draft.port_end < draft.port_start) { ElMessage.warning("结束端口不能小于起始端口"); return; }
  const warn = dangerOf(draft);
  if (warn) {
    try {
      await ElMessageBox.confirm(warn, "高危规则", { type: "warning", confirmButtonText: "确认添加", cancelButtonText: "取消" });
    } catch { return; }
  }
  if (route.params.id !== serverId) {
    ElMessage.warning("服务器已切换，取消添加防火墙规则");
    return;
  }
  busy.value = true;
  try { await api.post(`/servers/${serverId}/firewall/rules`, draft); ElMessage.success("已提交下发请求，实际状态请刷新确认"); load(); pingApply(); }
  catch (e: unknown) { ElMessage.error(errMsg(e, "失败")); }
  finally { busy.value = false; }
}
async function remove(row: FirewallRule) {
  const serverId = route.params.id as string;
  try {
    await ElMessageBox.confirm(`删除 ${row.protocol} ${row.port_start} (${row.action})？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  if (route.params.id !== serverId) {
    ElMessage.warning("服务器已切换，取消删除防火墙规则");
    return;
  }
  busy.value = true;
  try {
    await api.delete(`/servers/${serverId}/firewall/rules/${row.id}`);
    ElMessage.success("期望规则已删除，实际规则请刷新确认"); load(); pingApply();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.table-card { margin-bottom: 20px; }
.firewall-status { margin-bottom: 16px; padding: 16px; }
.status-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; margin-bottom: 12px; }
.status-summary, .status-actions { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; margin: 10px 0; }
.policy-row { margin-bottom: 10px; }
.firewall-output { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 420px; overflow: auto; font: 12px/1.55 monospace; padding: 12px; background: var(--hover); border-radius: 8px; }
.add-card { }
.add-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; flex-wrap: wrap; gap: 10px; }
.add-head strong { font-size: 14px; color: var(--ink); }
.preset-box { display: flex; align-items: center; gap: 8px; }
.rule-form { display: flex; flex-wrap: wrap; gap: 4px; }
.rule-form :deep(.el-form-item) { margin-bottom: 12px; margin-right: 12px; }
</style>
