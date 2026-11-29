<template>
  <div class="card">
    <h3>面板迁移</h3>
    <p class="muted" style="margin-top:0;font-size:13px">仅迁移面板自身程序、数据与 Agent，不动其他业务。</p>
    <el-form label-width="92px" @submit.prevent>
      <el-form-item label="目标服务器">
        <el-select v-model="form.target_id" filterable placeholder="选择在线 Linux 服务器" style="width:100%" :disabled="running">
          <el-option v-for="node in targets" :key="node.id" :value="node.id" :label="node.name + ' · ' + node.ipv4" />
        </el-select>
      </el-form-item>
      <el-form-item label="面板域名">
        <el-input v-model="form.domain" placeholder="https://panel.example.com" :disabled="running" />
      </el-form-item>
      <el-form-item label="SSL 证书">
        <el-checkbox v-model="form.copy_ssl" :disabled="running || !info?.has_ssl">迁移证书及可识别的续期配置</el-checkbox>
      </el-form-item>
      <template v-if="!form.copy_ssl">
        <el-form-item label="证书路径"><el-input v-model="form.cert_file" placeholder="目标机 fullchain.pem 绝对路径" :disabled="running" /></el-form-item>
        <el-form-item label="私钥路径"><el-input v-model="form.key_file" placeholder="目标机 privkey.pem 绝对路径" :disabled="running" /></el-form-item>
      </template>
      <el-collapse style="margin:0 0 14px">
        <el-collapse-item title="迁移须知" name="notes">
          <p class="muted" style="font-size:12px;line-height:1.7;margin:0">默认沿用域名；证书须覆盖旧域名和新域名。目标需有可访问的公网 IP，所需端口不能被其他业务占用。切换 DNS 后将自动停止旧 Master，完整传输最终数据；旧文件保留，不关机、不删除其他服务。</p>
        </el-collapse-item>
      </el-collapse>
      <el-form-item>
        <el-button type="primary" :loading="busy" :disabled="running || !form.target_id || !form.domain" @click="start">开始迁移</el-button>
        <el-button :loading="refreshing" @click="refresh()">刷新状态</el-button>
      </el-form-item>
    </el-form>
    <template v-if="status.phase">
      <el-alert :title="phaseLabels[status.phase] || status.phase" :type="status.phase === 'completed' ? 'success' : status.phase === 'failed' || status.phase === 'needs_attention' ? 'error' : 'info'" :closable="false" show-icon :description="status.message" />
      <p v-if="status.warning" class="muted" style="font-size:12px;overflow-wrap:anywhere">{{ status.warning }}</p>
      <div v-if="status.phase === 'waiting_dns'" style="margin-top:12px">
        <strong>请修改 DNS</strong>
        <div v-for="host in dnsHosts" :key="host" style="margin-top:6px;overflow-wrap:anywhere"><code>{{ host }} → {{ status.target_ip }}</code>（A 记录）</div>
        <p class="muted" style="font-size:12px">旧域名仍用于离线 Agent 重连。请移除仍指向其他地址的 AAAA 记录。检测到 DNS 后自动继续，无需再次点击。</p>
      </div>
      <a v-if="status.new_base && status.phase === 'completed'" :href="status.new_base" target="_blank" rel="noopener" style="display:block;margin-top:10px">打开新面板：{{ status.new_base }}</a>
      <template v-if="status.phase === 'completed'">
        <p style="margin:12px 0 8px">Agent 地址已确认：{{ confirmed }} / {{ nodes.length }}（离线节点重连后自动处理）</p>
        <div v-for="node in nodes" :key="node.id" style="display:flex;justify-content:space-between;gap:8px;margin:5px 0;font-size:12px">
          <span>{{ node.name }}</span>
          <span :title="info?.agent_results?.[node.id]?.message || ''" class="muted">{{ agentLabel(node) }}</span>
        </div>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg } from "../api";
import type { Server } from "../types";
import { useServers } from "../composables/useServers";

interface MigrationStatus {
  phase: string;
  message: string;
  target_ip?: string;
  old_base?: string;
  new_base?: string;
  warning?: string;
}
interface MigrationInfo {
  public_base: string;
  has_ssl: boolean;
  hostname: string;
  arch: string;
  status: MigrationStatus;
  agent_results: Record<string, { state: string; message: string }>;
}

const info = ref<MigrationInfo>();
const { servers: nodes, refresh: refreshServers } = useServers();
const form = ref({ target_id: "", domain: "", copy_ssl: true, cert_file: "", key_file: "" });
const busy = ref(false);
const refreshing = ref(false);
const status = computed<MigrationStatus>(() => info.value?.status || { phase: "", message: "" });
const running = computed(() => ["preparing", "waiting_dns", "transferring", "activating", "needs_attention"].includes(status.value.phase));
const targets = computed(() => nodes.value.filter(node => node.status === "online" && node.os.startsWith("linux") && node.ipv4 && node.hostname !== info.value?.hostname && node.arch.replace("x86_64", "amd64").replace("aarch64", "arm64") === info.value?.arch));
const phaseLabels: Record<string, string> = {
  preparing: "正在准备目标服务器",
  waiting_dns: "等待 DNS 切换",
  transferring: "正在传输最终数据",
  activating: "正在接管",
  completed: "迁移完成",
  failed: "迁移失败，旧数据保留",
  needs_attention: "需要检查迁移状态",
};
const dnsHosts = computed(() => [...new Set([status.value.old_base, status.value.new_base].filter((v): v is string => !!v).map(v => new URL(v).hostname))]);
const confirmed = computed(() => nodes.value.filter(n => info.value?.agent_results[n.id]?.state === "done").length);
function agentLabel(node: Server) {
  const result = info.value?.agent_results[node.id];
  if (result?.state === "done") return "地址已确认";
  if (result?.state === "restarting") return "等待重连确认";
  if (result?.state === "failed") return "切换失败";
  return node.status === "online" ? "正在检查" : "待上线";
}
async function refresh(initial = false) {
  if (refreshing.value) return;
  refreshing.value = true;
  try {
    const [migration] = await Promise.all([api.get<MigrationInfo>("/settings/migration"), refreshServers()]);
    info.value = migration.data;
    if (initial) {
      form.value.domain = info.value.public_base || location.origin;
      form.value.copy_ssl = info.value.has_ssl;
      const host = new URL(form.value.domain).hostname;
      form.value.cert_file = "/root/cert/" + host + "/fullchain.pem";
      form.value.key_file = "/root/cert/" + host + "/privkey.pem";
    }
  } catch (e: unknown) {
    if (initial) ElMessage.error(errMsg(e, "加载迁移配置失败"));
  } finally { refreshing.value = false; }
}
async function start() {
  try {
    await ElMessageBox.confirm("迁移完成准备后，请按提示修改 DNS。旧 Master 将停止，最终数据传输期间面板暂时不可用。确认开始？", "迁移 Server Panel", { type: "warning", confirmButtonText: "开始迁移", cancelButtonText: "取消" });
  } catch { return; }
  busy.value = true;
  try {
    await api.post("/settings/migration", { ...form.value, confirm: true });
    await refresh();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "启动迁移失败")); }
  finally { busy.value = false; }
}
let timer: ReturnType<typeof setInterval>;
onMounted(async () => {
  await refresh(true);
  timer = setInterval(() => {
    if (!document.hidden && (running.value || (status.value.phase === "completed" && confirmed.value < nodes.value.length))) void refresh();
  }, 4000);
});
onBeforeUnmount(() => clearInterval(timer));
</script>
