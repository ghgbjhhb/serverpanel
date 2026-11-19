<template>
  <section>
    <div class="token-head">
      <h3>Agent 凭证管理</h3>
      <div><el-button :disabled="busy" @click="load">刷新</el-button><el-button type="primary" :loading="busy" @click="rotate">轮换凭证</el-button></div>
    </div>
    <p class="muted">列表仅含元数据，不能查看旧凭证。轮换不主动断开当前节点、不自动分发新凭证；普通升级不会更新凭证。请在重启前使用新安装命令重新部署。</p>
    <el-alert v-if="loadError" :title="loadError" type="error" :closable="false" />
    <el-table :data="tokens" size="small">
      <el-table-column prop="id" label="ID" width="70" />
      <el-table-column label="创建时间" min-width="160"><template #default="{ row }">{{ fmtTime(row.created_at) }}</template></el-table-column>
      <el-table-column label="过期时间" min-width="160"><template #default="{ row }">{{ row.expires_at ? fmtTime(row.expires_at) : '不限' }}</template></el-table-column>
      <el-table-column label="状态" width="100"><template #default="{ row }">{{ row.revoked_at ? '已吊销' : expired(row) ? '已过期' : '有效' }}</template></el-table-column>
      <el-table-column label="操作" min-width="145"><template #default="{ row }"><el-button size="small" type="danger" plain :disabled="busy" @click="revoke(row)">{{ row.revoked_at ? '断开残留连接' : '吊销并断开' }}</el-button></template></el-table-column>
    </el-table>
    <div v-if="installCmd || windowsCmd || rotationComplete" class="token-result">
      <el-alert title="轮换成功：新安装命令仅本次可见，请立即安全保存并重新部署。旧凭证在下次连接时失效；当前连接不会被主动断开。" type="warning" :closable="false" />
      <template v-if="installCmd">
        <p class="muted">Linux：在目标机以 root 执行</p>
        <el-input :model-value="installCmd" type="textarea" :rows="3" readonly aria-label="Linux 安装命令（包含敏感凭证）" />
        <el-button @click="copyCommand(installCmd)">复制 Linux 命令</el-button>
      </template>
      <p class="muted">Windows：以管理员身份打开 PowerShell 并执行</p>
      <template v-if="windowsCmd">
        <el-input :model-value="windowsCmd" type="textarea" :rows="3" readonly aria-label="Windows 安装命令（包含敏感凭证）" />
        <el-button @click="copyCommand(windowsCmd)">复制 Windows 命令</el-button>
      </template>
      <el-alert v-else title="当前主控未提供 Windows 安装命令，请升级主控后重新轮换凭证获取。" type="info" :closable="false" />
      <el-button @click="hideCommand">已安全保存，隐藏</el-button>
    </div>
  </section>
</template>
<script setup lang="ts">
import { ref, watch } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, copyText, errMsg, fmtTime } from "../api";
type TokenMeta = { id: number; created_at: string; expires_at: string | null; revoked_at: string | null };
const props = defineProps<{ serverId: string }>();
const emit = defineEmits<{ changed: [] }>();
const tokens = ref<TokenMeta[]>([]);
const busy = ref(false);
const loadError = ref("");
const installCmd = ref("");
const windowsCmd = ref("");
const rotationComplete = ref(false);
const expired = (row: TokenMeta) => !!row.expires_at && Date.parse(row.expires_at) <= Date.now();
const endpoint = (id: string) => `/servers/${encodeURIComponent(id)}/tokens`;
async function load() {
  const id = props.serverId;
  if (!id) return;
  loadError.value = "";
  try {
    const { data } = await api.get(endpoint(id));
    if (id === props.serverId) tokens.value = data.items || [];
  } catch (e: unknown) { if (id === props.serverId) loadError.value = errMsg(e, "加载凭证失败"); }
}
async function rotate() {
  const id = props.serverId;
  try { await ElMessageBox.confirm("将吊销全部旧凭证。当前连接保留，但断线后必须使用新凭证重连。普通升级不会分发新凭证，请保存返回命令并重新部署。确认继续？", "轮换凭证", { type: "warning", confirmButtonText: "确认轮换", cancelButtonText: "取消" }); }
  catch { return; }
  if (id !== props.serverId) return;
  busy.value = true;
  try {
    const { data } = await api.post(`${endpoint(id)}/rotate`, { confirm: true });
    if (id === props.serverId) {
      installCmd.value = typeof data.install_cmd === "string" ? data.install_cmd : "";
      windowsCmd.value = typeof data.install_cmd_windows === "string" ? data.install_cmd_windows : "";
      rotationComplete.value = true;
    }
    emit("changed");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "轮换失败")); }
  finally { busy.value = false; await load(); }
}
async function revoke(row: TokenMeta) {
  const id = props.serverId;
  try { await ElMessageBox.confirm(`吊销凭证 #${row.id} 并立即断开该节点当前连接。Hub 未记录连接使用的凭证 ID，因此该节点当前连接会被断开；其他有效凭证仍可重连。确认继续？`, "吊销并断开", { type: "warning", confirmButtonText: "确认吊销", cancelButtonText: "取消" }); }
  catch { return; }
  if (id !== props.serverId) return;
  busy.value = true;
  try {
    await api.post(`${endpoint(id)}/${row.id}/revoke`, { confirm: true });
    ElMessage.success("凭证已吊销，节点当前连接已断开"); emit("changed");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "吊销失败")); }
  finally { busy.value = false; await load(); }
}
async function copyCommand(command: string) {
  if (await copyText(command)) ElMessage.success("已复制，请安全保存");
  else ElMessage.warning("复制失败，请手动选择安装命令复制");
}
function clearCommands() { installCmd.value = ""; windowsCmd.value = ""; rotationComplete.value = false; }
async function hideCommand() {
  try { await ElMessageBox.confirm("确认已经安全保存？隐藏后不能再次查看。", "隐藏安装命令"); clearCommands(); } catch { /* cancelled */ }
}
watch(() => props.serverId, () => { tokens.value = []; clearCommands(); void load(); }, { immediate: true });
defineExpose({ load });
</script>
<style scoped>
.token-head { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:8px; }
.token-head h3 { margin:0; }
.token-result { margin-top:14px; }
.token-result .el-textarea { margin:12px 0; }
</style>
