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
  
  <div class="card table-card">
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
      <el-table-column label="启用" width="90">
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
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { ShieldHalf } from "lucide-vue-next";
import { api, errMsg, type FirewallRule } from "../api";
import ApplyHint from "../components/ApplyHint.vue";
import PageHead from "../components/PageHead.vue";
const route = useRoute();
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
  { label: "Web (80, 443)", protocol: "tcp", port_start: 80, port_end: 443, comment: "Web 网站端口" },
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
  try { await api.post(`/servers/${route.params.id}/firewall/reload`); ElMessage.success("已下发"); load(); pingApply(); }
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
  try { await api.post(`/servers/${serverId}/firewall/rules`, draft); ElMessage.success("已下发"); load(); pingApply(); }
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
    ElMessage.success("已删除并下发"); load(); pingApply();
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
.add-card { }
.add-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; flex-wrap: wrap; gap: 10px; }
.add-head strong { font-size: 14px; color: var(--ink); }
.preset-box { display: flex; align-items: center; gap: 8px; }
.rule-form { display: flex; flex-wrap: wrap; gap: 4px; }
.rule-form :deep(.el-form-item) { margin-bottom: 12px; margin-right: 12px; }
</style>
