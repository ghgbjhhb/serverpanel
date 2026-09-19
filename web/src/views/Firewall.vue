<template>
  <PageHead title="防火墙规则" desc="以数据库为准，变更自动下发 Agent（ufw / firewalld / nft 自适应）">
    <template #icon><ShieldHalf class="hicon" /></template>
    <template #actions>
      <el-popconfirm title="重载将全量下发规则到 Agent，继续？" @confirm="reload"><template #reference><el-button>重载下发</el-button></template></el-popconfirm>
    </template>
  </PageHead>
  <ApplyHint ref="hint" kind="firewall" />
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="protocol" label="协议" width="100" />
      <el-table-column label="端口" width="130"><template #default="{ row }">{{ row.port_start === row.port_end ? row.port_start : row.port_start + "-" + row.port_end }}</template></el-table-column>
      <el-table-column prop="source" label="来源" /><el-table-column prop="action" label="动作" width="90" />
      <el-table-column prop="comment" label="备注" />
      <el-table-column label="启用" width="90"><template #default="{ row }"><el-switch v-model="row.enabled" :disabled="busy" @change="toggle(row)" /></template></el-table-column>
      <el-table-column label="操作" width="90"><template #default="{ row }"><el-button size="small" type="danger" :disabled="busy" @click="remove(row)">删除</el-button></template></el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无规则，先添加一条放行" />
    <el-divider />
    <el-form :inline="true" :model="f" :rules="rules" ref="formRef">
      <el-form-item prop="protocol"><el-select v-model="f.protocol" style="width:110px"><el-option value="tcp" /><el-option value="udp" /><el-option value="tcp/udp" /></el-select></el-form-item>
      <el-form-item prop="port_start"><el-input v-model.number="f.port_start" placeholder="端口" style="width:100px" /></el-form-item>
      <el-form-item prop="port_end"><el-input v-model.number="f.port_end" placeholder="结束" style="width:100px" /></el-form-item>
      <el-form-item prop="source"><el-input v-model="f.source" placeholder="来源 IP/CIDR，空=所有来源" style="width:150px" /></el-form-item>
      <el-form-item prop="action"><el-select v-model="f.action" style="width:100px"><el-option value="allow" /><el-option value="deny" /></el-select></el-form-item>
      <el-form-item><el-input v-model="f.comment" placeholder="备注" style="width:140px" maxlength="60" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="busy" @click="add">添加</el-button></el-form-item>
    </el-form>
    <p class="muted">规则以数据库为准，变更自动下发 Agent（ufw / firewalld / nft 自适应）。危险操作请二次确认。</p>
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
  // 开关先快照：失败回滚行状态，避免 v-model 先变 UI 造成误导。
  const prev = row.enabled;
  busy.value = true;
  try { await api.put(`/servers/${route.params.id}/firewall/rules/${row.id}`, row); ElMessage.success("已保存，下发结果见上方提示"); pingApply(); }
  catch (e: unknown) { row.enabled = prev; ElMessage.error(errMsg(e, "失败，已回滚")); }
  finally { busy.value = false; }
}
async function add() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (f.value.port_end < f.value.port_start) { ElMessage.warning("结束端口不能小于起始端口"); return; }
  const warn = dangerOf(f.value);
  if (warn) {
    try {
      await ElMessageBox.confirm(warn, "高危规则", { type: "warning" });
    } catch { return; }
  }
  busy.value = true;
  try { await api.post(`/servers/${route.params.id}/firewall/rules`, f.value); ElMessage.success("已下发"); load(); pingApply(); }
  catch (e: unknown) { if (e !== "cancel") ElMessage.error(errMsg(e, "失败")); }
  finally { busy.value = false; }
}
async function remove(row: FirewallRule) {
  const warn = dangerOf(row);
  if (warn) await ElMessageBox.confirm(warn, "高危规则", { type: "warning" });
  else await ElMessageBox.confirm(`删除 ${row.protocol} ${row.port_start} (${row.action})？`, "确认", { type: "warning" });
  busy.value = true;
  try {
    await api.delete(`/servers/${route.params.id}/firewall/rules/${row.id}`);
    ElMessage.success("已删除并下发"); load(); pingApply();
  } catch (e: unknown) {
    if (e !== "cancel") ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
