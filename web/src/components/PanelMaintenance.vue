<template>
  <div class="card">
    <h3>面板自诊断</h3>
    <p class="muted">检查 Master、数据库、磁盘、Agent、DNS、SSL 和 MCP 网关。</p>
    <el-button :loading="checking" @click="diagnose">开始检查</el-button>
    <div v-if="checks.length" style="margin-top:12px">
      <div v-for="check in checks" :key="check.name" style="padding:8px 0;border-bottom:1px solid var(--el-border-color-lighter)">
        <div style="display:flex;justify-content:space-between;gap:8px">
          <strong>{{ check.name }}</strong>
          <el-tag size="small" :type="check.state === 'ok' ? 'success' : check.state === 'error' ? 'danger' : 'warning'">{{ check.state === 'ok' ? '正常' : check.state === 'error' ? '异常' : '需关注' }}</el-tag>
        </div>
        <div class="muted" style="font-size:12px;margin-top:4px;overflow-wrap:anywhere">{{ check.detail }}</div>
      </div>
      <p v-if="checkedAt" class="muted" style="font-size:12px">检查时间：{{ new Date(checkedAt).toLocaleString() }}</p>
    </div>
  </div>
  <div class="card">
    <h3>面板升级</h3>
    <p class="muted">当前版本：{{ upgrade?.current_version || '—' }}</p>
    <template v-if="upgrade?.supported">
      <p class="muted" style="font-size:12px;line-height:1.7">上传可信来源的 tar.gz 发布包（根目录包含 master 和 dist/，不超过 64 MiB）。升级前创建数据库快照；健康检查失败恢复原程序和前端，不自动覆盖数据库。</p>
      <el-form label-width="84px" @submit.prevent>
        <el-form-item label="新版本"><el-input v-model="version" placeholder="例如 0.8.19" :disabled="busy" /></el-form-item>
        <el-form-item label="发布包"><input type="file" accept=".gz,.tgz" :disabled="busy" @change="selectPackage" style="max-width:100%" /></el-form-item>
        <el-form-item>
          <el-button type="primary" :disabled="busy || !pkg || !version.trim()" :loading="uploading" @click="startUpgrade">开始升级</el-button>
          <el-button @click="refreshUpgrade">刷新状态</el-button>
        </el-form-item>
      </el-form>
      <el-progress v-if="uploading" :percentage="progress" />
    </template>
    <p v-else-if="upgrade" class="muted">当前安装方式不支持网页一键升级。</p>
    <template v-if="upgrade?.status?.phase">
      <el-alert :title="phaseLabels[upgrade.status.phase] || upgrade.status.phase" :description="upgrade.status.message" :type="upgrade.status.phase === 'completed' ? 'success' : ['failed','rolled_back','needs_attention'].includes(upgrade.status.phase) ? 'error' : 'info'" :closable="false" show-icon />
      <p v-if="upgrade.status.backup" class="muted" style="font-size:12px;overflow-wrap:anywhere">数据库备份：{{ upgrade.status.backup }}</p>
      <el-button v-if="upgrade.status.phase === 'completed'" type="primary" link @click="reload">加载新版本页面</el-button>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg } from "../api";

interface Check { name: string; state: string; detail: string }
interface UpgradeInfo {
  supported: boolean;
  current_version: string;
  status: { phase: string; message: string; backup?: string; version?: string };
}
const checks = ref<Check[]>([]);
const checkedAt = ref("");
const checking = ref(false);
const upgrade = ref<UpgradeInfo>();
const version = ref("");
const pkg = ref<File>();
const uploading = ref(false);
const progress = ref(0);
const busy = computed(() => uploading.value || ["preparing","restarting","rolling_back","needs_attention"].includes(upgrade.value?.status.phase || ""));
const phaseLabels: Record<string,string> = {preparing:"正在准备升级",restarting:"正在替换并重启",rolling_back:"正在回滚",completed:"升级完成",rolled_back:"已回滚",failed:"升级失败",needs_attention:"需要人工检查"};
async function diagnose() {
  checking.value = true;
  try {
    const { data } = await api.get<{ checks: Check[]; checked_at: string }>("/settings/diagnostics");
    checks.value = data.checks;
    checkedAt.value = data.checked_at;
  } catch (e: unknown) { ElMessage.error(errMsg(e,"诊断失败")); }
  finally { checking.value = false; }
}
async function refreshUpgrade() {
  try { upgrade.value = (await api.get<UpgradeInfo>("/settings/upgrade")).data; }
  catch { /* Master is briefly unavailable during restart. */ }
}
function selectPackage(e: Event) { pkg.value = (e.target as HTMLInputElement).files?.[0]; }
function reload() { location.reload(); }
async function startUpgrade() {
  const file = pkg.value;
  if (!file || file.size > 64 * 1024 * 1024) { ElMessage.error("请选择不超过 64 MiB 的发布包"); return; }
  try {
    await ElMessageBox.confirm("确认升级到 "+version.value.trim()+"？面板将短暂重启，请确保发布包来自可信构建。","升级 Master",{type:"warning",confirmButtonText:"升级",cancelButtonText:"取消"});
  } catch { return; }
  uploading.value = true;
  progress.value = 0;
  try {
    const hash = Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",await file.arrayBuffer())), b => b.toString(16).padStart(2,"0")).join("");
    await api.post("/settings/upgrade",file,{headers:{"Content-Type":"application/octet-stream","X-Panel-Version":version.value.trim(),"X-Archive-SHA256":hash},onUploadProgress:e=>{ if(e.total)progress.value=Math.round(e.loaded*100/e.total); }});
    await refreshUpgrade();
  } catch (e: unknown) { ElMessage.error(errMsg(e,"升级请求失败")); }
  finally { uploading.value = false; }
}
let timer: ReturnType<typeof setInterval>;
onMounted(() => { void refreshUpgrade(); timer=setInterval(()=>{ if(busy.value)void refreshUpgrade(); },3000); });
onBeforeUnmount(()=>clearInterval(timer));
</script>
