<template>
  <PageHead title="设置" desc="管理员凭据、系统偏好与通知集成配置">
    <template #icon><SettingsIcon class="hicon" /></template>
  </PageHead>

  <el-alert v-if="must" title="首次登录，请先修改管理员密码以保障安全" type="warning" show-icon :closable="false" style="margin-bottom:16px" />

  <div class="settings-grid">
    <!-- Left Column: Security -->
    <div class="settings-col">
      <div class="card">
        <h3>修改密码</h3>
        <el-form label-width="80px" :model="pw" :rules="pwRules" ref="pwRef">
          <el-form-item label="旧密码" prop="old"><el-input v-model="pw.old" type="password" show-password /></el-form-item>
          <el-form-item label="新密码" prop="new"><el-input v-model="pw.new" type="password" show-password placeholder="至少 8 位" /></el-form-item>
          <el-form-item v-if="mfaEnabled" label="验证码"><el-input v-model="pw.otp" placeholder="当前动态码或恢复码" autocomplete="one-time-code" /></el-form-item>
          <el-form-item><el-button type="primary" :loading="pwBusy" @click="savePw">保存密码</el-button></el-form-item>
        </el-form>
      </div>

      <div class="card">
        <div class="card-header-row">
          <h3>两步验证 (2FA)</h3>
          <el-tag :type="mfaEnabled ? 'success' : 'info'" size="small">
            {{ mfaEnabled ? '已开启' : '未开启' }}
          </el-tag>
        </div>
        <p v-if="mfaEnabled" class="muted" style="margin-top:0">剩余恢复码：{{ recoveryRemaining }} 枚</p>
        <el-form label-width="80px" @submit.prevent>
          <el-form-item label="当前密码"><el-input v-model="mfaPassword" type="password" show-password autocomplete="current-password" /></el-form-item>
          <template v-if="pendingSecret">
            <el-alert title="请在身份验证器中添加下方密钥，并输入动态码确认" type="info" :closable="false" style="margin-bottom:12px" />
            <p style="overflow-wrap:anywhere;margin:0 0 8px"><strong>密钥：</strong><code>{{ pendingSecret }}</code></p>
            <el-input :model-value="pendingURI" type="textarea" :rows="2" readonly aria-label="验证器导入 URI" style="margin-bottom:12px" />
          </template>
          <el-form-item v-if="mfaEnabled || pendingSecret" label="动态码"><el-input v-model="mfaCode" :placeholder="mfaEnabled ? '动态码或恢复码' : '6 位动态码'" autocomplete="one-time-code" /></el-form-item>
          <el-form-item>
            <el-button v-if="!mfaEnabled && !pendingSecret" type="primary" :loading="mfaBusy" @click="setupMFA">开启 2FA</el-button>
            <el-button v-if="pendingSecret" type="primary" :loading="mfaBusy" @click="changeMFA('enable')">确认开启</el-button>
            <el-button v-if="pendingSecret" :disabled="mfaBusy" @click="pendingSecret = ''; pendingURI = ''; mfaCode = ''">取消</el-button>
            <el-button v-if="mfaEnabled" :loading="mfaBusy" @click="changeMFA('recovery-codes')">重置恢复码</el-button>
            <el-button v-if="mfaEnabled" type="danger" plain :loading="mfaBusy" @click="changeMFA('disable')">关闭 2FA</el-button>
          </el-form-item>
        </el-form>
        <div v-if="recoveryCodes.length" style="margin-top:14px">
          <el-alert title="恢复码仅展示一次，请妥善离线保存" type="warning" :closable="false" style="margin-bottom:10px" />
          <pre class="recovery-box">{{ recoveryCodes.join('\n') }}</pre>
          <div style="margin-top:8px;display:flex;gap:8px">
            <el-button size="small" @click="copyRecovery">复制恢复码</el-button>
            <el-button size="small" @click="recoveryCodes = []">已保存并关闭</el-button>
          </div>
        </div>
      </div>
    </div>

    <!-- Right Column: Preferences, Channels & FRP -->
    <div class="settings-col">
      <PanelMaintenance v-if="!must" />
      <PanelMigration v-if="!must" />
      <div class="card">
        <h3>界面与偏好</h3>
        <el-form label-width="80px">
          <el-form-item label="外观主题">
            <el-radio-group v-model="theme" @change="applyTheme">
              <el-radio-button label="light">浅色</el-radio-button>
              <el-radio-button label="dark">深色</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <el-form-item label="显示时区">
            <div style="display:flex;gap:8px;width:100%">
              <el-select v-model="s.timezone" filterable placeholder="选择时区" style="flex:1">
                <el-option v-for="tz in timezones" :key="tz" :label="`${tz}${tz === defaultTz ? '（默认）' : ''}`" :value="tz" />
              </el-select>
              <el-button type="primary" :loading="setBusy" @click="saveSection('timezone')">保存</el-button>
            </div>
          </el-form-item>
        </el-form>
      </div>

      <div class="card">
        <h3>通知渠道</h3>
        <p class="muted" style="margin:0 0 12px">告警通知（Webhook / Telegram / Bark / 飞书 / 企业微信）请在「运维 → 系统维护」中统一配置。</p>
        <h4 style="margin:16px 0 12px;font-size:14px;font-weight:600">邮件通知 (SMTP)</h4>
        <el-form label-width="80px" :model="s">
          <el-form-item label="SMTP 主机"><el-input v-model="s.smtp_host" placeholder="如 smtp.example.com" /></el-form-item>
          <el-form-item label="端口"><el-input-number v-model="s.smtp_port" :min="0" :max="65535" placeholder="默认 25 / 465 / 587" style="width:100%" /></el-form-item>
          <el-form-item label="账号"><el-input v-model="s.smtp_user" placeholder="SMTP 账号（留空为匿名）" /></el-form-item>
          <el-form-item label="密码"><el-input v-model="s.smtp_pass" type="password" show-password placeholder="留空保留原密码" /></el-form-item>
          <el-form-item label="发件人"><el-input v-model="s.smtp_from" placeholder="如 panel@example.com" /></el-form-item>
          <el-form-item label="收件邮箱"><el-input v-model="s.notify_mail" placeholder="接收登录通知的邮箱" /></el-form-item>
          <el-form-item label="登录提醒"><el-switch v-model="s.login_notify" /></el-form-item>
          <el-form-item>
            <el-button type="primary" :loading="setBusy" @click="saveSection('smtp')">保存配置</el-button>
            <el-button :loading="mailBusy" @click="testMail">发送测试邮件</el-button>
          </el-form-item>
        </el-form>
      </div>

      <div class="card">
        <h3>FRP 服务端 (frps)</h3>
        <el-form label-width="80px" :model="s">
          <el-form-item label="服务器地址"><el-input v-model="s.frps_addr" placeholder="如 1.2.3.4:7000" /></el-form-item>
          <el-form-item label="访问 Token"><el-input v-model="s.frps_token" type="password" show-password placeholder="与 frps.toml 保持一致；留空不改" /></el-form-item>
          <el-form-item><el-button type="primary" :loading="setBusy" @click="saveSection('frp')">保存 FRP 设置</el-button></el-form-item>
        </el-form>
      </div>

      <div class="card">
        <h3>三网链路质量探测 (ICMP)</h3>
        <p class="muted" style="font-size:12px;margin:0 0 12px">各节点 Agent 定期 Ping 运营商公网节点计算延迟与丢包，多个 IP 用英文逗号隔开。</p>
        <el-form label-width="80px" :model="s">
          <el-form-item label="中国电信"><el-input v-model="s.probe_telecom" placeholder="如 101.226.94.50, 101.226.94.13" /></el-form-item>
          <el-form-item label="中国联通"><el-input v-model="s.probe_unicom" placeholder="如 58.246.163.108, 58.246.163.241" /></el-form-item>
          <el-form-item label="中国移动"><el-input v-model="s.probe_mobile" placeholder="如 117.185.117.109, 117.185.117.5" /></el-form-item>
          <el-form-item><el-button type="primary" :loading="setBusy" @click="saveSection('probe')">保存探测配置</el-button></el-form-item>
        </el-form>
      </div>
    </div>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { Settings as SettingsIcon } from "lucide-vue-next";
import { api, copyText, DEFAULT_TIMEZONE, errMsg, getTimezone, type SettingsState } from "../api";
import PageHead from "../components/PageHead.vue";
import PanelMigration from "../components/PanelMigration.vue";
import PanelMaintenance from "../components/PanelMaintenance.vue";
import { useTheme } from "../composables/useTheme";
import { applyTimezone, COMMON_TIMEZONES } from "../composables/useTimezone";
const timezones = COMMON_TIMEZONES;
const defaultTz = DEFAULT_TIMEZONE;
const { theme, applyTheme } = useTheme();
const must = ref(localStorage.getItem("must_change") === "1");
const pw = ref({ old: "", new: "", otp: "" });
const pwRef = ref<FormInstance>();
const pwBusy = ref(false);
const setBusy = ref(false);
// 最近一次服务端快照：区块独立保存时以它为底，未保存的其它区块不被覆盖或提交。
const lastLoaded = ref<SettingsState | null>(null);
const mfaEnabled = ref(false);
const recoveryRemaining = ref(0);
const mfaPassword = ref("");
const mfaCode = ref("");
const mfaBusy = ref(false);
const pendingSecret = ref("");
const pendingURI = ref("");
const recoveryCodes = ref<string[]>([]);
async function loadMFA() {
  try {
    const { data } = await api.get("/mfa/status");
    mfaEnabled.value = !!data.enabled;
    recoveryRemaining.value = data.recovery_remaining ?? 0;
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载 2FA 状态失败"));
  }
}
async function setupMFA() {
  if (!mfaPassword.value) { ElMessage.warning("请输入当前密码"); return; }
  mfaBusy.value = true;
  try {
    const { data } = await api.post("/mfa/setup", { password: mfaPassword.value, code: "" });
    pendingSecret.value = data.secret;
    pendingURI.value = data.otpauth_url;
    mfaCode.value = "";
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "生成失败"));
  } finally { mfaBusy.value = false; }
}
async function changeMFA(action: "enable" | "disable" | "recovery-codes") {
  if (action !== "enable" && !mfaEnabled.value) return;
  if (!mfaPassword.value || (mfaEnabled.value || pendingSecret.value) && !mfaCode.value.trim()) { ElMessage.warning("请填写当前密码与验证码"); return; }
  if (action !== "enable") {
    try {
      await ElMessageBox.confirm(action === "disable" ? "关闭后登录仅需密码，确认关闭 2FA？" : "旧恢复码将全部作废，其他登录会话失效。确认重新生成并立即保存新恢复码？", "确认", { type: "warning", confirmButtonText: action === "disable" ? "确认关闭" : "确认重置", cancelButtonText: "取消" });
    } catch { return; }
  }
  mfaBusy.value = true;
  try {
    const body = { password: mfaPassword.value, code: mfaCode.value.trim() };
    const { data } = await api.post(`/mfa/${action}`, body);
    if (action === "enable") {
      mfaEnabled.value = true;
      recoveryCodes.value = data.recovery_codes || [];
      pendingSecret.value = ""; pendingURI.value = "";
    } else if (action === "disable") {
      mfaEnabled.value = false;
      recoveryCodes.value = []; recoveryRemaining.value = 0;
    } else {
      recoveryCodes.value = data.recovery_codes || [];
      recoveryRemaining.value = recoveryCodes.value.length;
    }
    if (typeof data.token === "string" && data.token) {
      localStorage.setItem("token", data.token);
      must.value = !!data.must_change;
      if (must.value) localStorage.setItem("must_change", "1");
      else localStorage.removeItem("must_change");
    } else {
      localStorage.removeItem("token");
      ElMessage.warning("账号安全设置已更新，请保存恢复码后重新登录");
    }
    mfaPassword.value = ""; mfaCode.value = "";
    loadMFA();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "失败：动态码可能已过期或被使用，请稍候重试"));
  } finally { mfaBusy.value = false; }
}
async function copyRecovery() {
  // 统一走带 textarea 降级的 copyText：非安全上下文 clipboard API 会失败。
  if (await copyText(recoveryCodes.value.join("\n"))) ElMessage.success("已复制，请妥善离线保存");
  else ElMessage.warning("自动复制失败，请手动选中恢复码复制");
}
const pwRules = {
  old: [{ required: true, message: "旧密码必填", trigger: "blur" }],
  new: [
    { required: true, message: "新密码必填", trigger: "blur" },
    { min: 8, message: "至少 8 位", trigger: "blur" }
  ]
};
const s = ref<SettingsState>({ cpu_warn: 90, mem_warn: 90, disk_warn: 90, webhook_url: "", frps_addr: "", frps_token: "", timezone: getTimezone(), smtp_host: "", smtp_user: "", smtp_pass: "", smtp_from: "", notify_mail: "" });
const mailBusy = ref(false);
async function testMail() {
  mailBusy.value = true;
  try {
    // 密码同 frps_token 规则：含星号视为未修改，传空让后端保留。
    const body = { ...s.value };
    if ((body.smtp_pass || "").includes("*")) body.smtp_pass = "";
    await api.post("/settings/smtp-test", body);
    ElMessage.success("测试邮件已发送，请查收");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "发送失败"));
  } finally {
    mailBusy.value = false;
  }
}
async function load() {
  try {
    const { data } = await api.get("/settings");
    s.value = { ...s.value, ...data };
    lastLoaded.value = { ...s.value };
    if (!s.value.timezone) s.value.timezone = getTimezone();
    applyTimezone(s.value.timezone);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  }
}
function saveSection(sec: "smtp" | "frp" | "timezone" | "probe") {
  let patch: Partial<SettingsState>;
  if (sec === "smtp") {
    patch = { smtp_host: s.value.smtp_host, smtp_port: s.value.smtp_port, smtp_user: s.value.smtp_user, smtp_pass: s.value.smtp_pass, smtp_from: s.value.smtp_from, notify_mail: s.value.notify_mail, login_notify: s.value.login_notify };
  } else if (sec === "frp") {
    patch = { frps_addr: s.value.frps_addr, frps_token: s.value.frps_token };
  } else if (sec === "probe") {
    patch = { probe_telecom: s.value.probe_telecom, probe_unicom: s.value.probe_unicom, probe_mobile: s.value.probe_mobile };
  } else {
    patch = { timezone: s.value.timezone };
  }
  void saveSet(patch);
}
async function savePw() {
  const ok = await pwRef.value?.validate().catch(() => false);
  if (!ok) return;
  pwBusy.value = true;
  try {
    const { data } = await api.post("/password", pw.value);
    if (!data.token) { localStorage.removeItem("token"); location.href = "/login"; return; }
    localStorage.setItem("token", data.token);
    localStorage.removeItem("must_change");
    must.value = false;
    pw.value = { old: "", new: "", otp: "" };
    pendingSecret.value = ""; pendingURI.value = "";
    ElMessage.success("密码已改，其他会话已失效");
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "失败"));
  } finally {
    pwBusy.value = false;
  }
}
async function saveSet(patch?: Partial<SettingsState>) {
  setBusy.value = true;
  try {
    // 区块独立保存：以服务端快照为底合并本区块字段，未在本区块编辑的字段
    // 维持后端现值，不会因点别区保存而连带提交表单里未保存的值。
    const base = lastLoaded.value ? { ...lastLoaded.value } : ({ ...s.value } as SettingsState);
    const body = (patch ? { ...base, ...patch } : { ...base }) as SettingsState;
    // token 脱敏回显：含星号视为未修改，传空让后端保留原值。
    if ((body.frps_token || "").includes("*")) body.frps_token = "";
    if ((body.smtp_pass || "").includes("*")) body.smtp_pass = "";
    // 时区先本地校验，无效不发请求（后端同样会 400 兜底）。
    try {
      Intl.DateTimeFormat("zh-CN", { timeZone: body.timezone || DEFAULT_TIMEZONE });
    } catch {
      ElMessage.error("时区无效，请从下拉选择");
      return;
    }
    if (!body.timezone) body.timezone = DEFAULT_TIMEZONE;
    await api.put("/settings", body);
    // 仅当本区保存含时区时才立即切换全局时区显示。
    if (!patch || patch.timezone !== undefined) applyTimezone(body.timezone);
    // 以 patch 的原始值回填快照（掩码原值保留），不动各区块仍在编辑的 state。
    lastLoaded.value = (patch ? { ...base, ...patch } : { ...base }) as SettingsState;
    ElMessage.success("已保存");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    setBusy.value = false;
  }
}
onMounted(async () => {
  try {
    const { data } = await api.get("/me");
    must.value = !!data.must_change;
    mfaEnabled.value = !!data.mfa_enabled;
    if (must.value) localStorage.setItem("must_change", "1");
    else localStorage.removeItem("must_change");
    await loadMFA();
    if (!must.value) await load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "加载账号状态失败")); }
});
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.settings-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(420px, 1fr));
  gap: 16px;
  align-items: start;
}
.settings-col {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
/* 设置区块卡片：留白与标题/说明层级统一 */
.settings-col > .card { padding: 20px 22px; }
.settings-col > .card h3 { margin: 0 0 14px; font-size: 14px; color: var(--ink); font-weight: 650; }
.settings-col > .card h4 { margin: 16px 0 12px; font-size: 13px; color: var(--ink-2); font-weight: 600; }
.settings-col > .card p.muted { line-height: 1.6; margin: 0 0 12px; }
.settings-col > .card :deep(.el-form-item) { margin-bottom: 16px; }
.settings-col > .card :deep(.el-form-item__label) { color: var(--ink-2); font-weight: 500; }
.settings-col > .card :deep(.el-form-item:last-child) { margin-bottom: 0; }
.card-header-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}
.card-header-row h3 {
  margin: 0;
}
.recovery-box {
  background: var(--term-bg);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px 14px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
  line-height: 1.7;
  color: var(--term-fg);
  margin: 0;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
@media (max-width: 640px) {
  .settings-grid {
    grid-template-columns: 1fr;
  }
}
</style>
