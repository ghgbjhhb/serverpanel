<template>
  <PageHead title="设置" desc="管理员密码、通知渠道、FRP 服务端、外观主题、显示时区">
    <template #icon><SettingsIcon class="hicon" /></template>
  </PageHead>
  <div class="card" v-if="must">
    <p class="err">首次登录请先修改管理员密码。</p>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>账号安全 · 修改密码</h3>
    <el-form label-width="90px" style="max-width:420px" :model="pw" :rules="pwRules" ref="pwRef">
      <el-form-item label="旧密码" prop="old"><el-input v-model="pw.old" type="password" show-password /></el-form-item>
      <el-form-item label="新密码" prop="new"><el-input v-model="pw.new" type="password" show-password placeholder="至少 8 位" /></el-form-item>
      <el-form-item v-if="mfaEnabled" label="验证码"><el-input v-model="pw.otp" placeholder="当前动态码或一次性恢复码" autocomplete="one-time-code" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="pwBusy" @click="savePw">保存密码</el-button></el-form-item>
    </el-form>
    <p class="muted">改密后其他会话立即失效，本页面自动更新登录凭证。</p>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>账号安全 · 两步验证（可选）</h3>
    <p>状态：{{ mfaEnabled ? '已开启' : '未开启' }}<span v-if="mfaEnabled">，剩余恢复码 {{ recoveryRemaining }} 枚</span></p>
    <p class="muted">使用支持标准 TOTP 的验证器。未完成确认前不会启用；动态码只可使用一次，连续操作请等待下一枚码。</p>
    <el-form label-width="100px" style="max-width:560px" @submit.prevent>
      <el-form-item label="当前密码"><el-input v-model="mfaPassword" type="password" show-password autocomplete="current-password" /></el-form-item>
      <template v-if="pendingSecret">
        <el-alert title="请在验证器中手动添加下方密钥，再输入生成的动态码确认。此设置十分钟内有效。" type="info" :closable="false" />
        <p style="overflow-wrap:anywhere"><strong>密钥</strong> {{ pendingSecret }}</p>
        <el-input :model-value="pendingURI" type="textarea" readonly aria-label="验证器导入 URI" />
      </template>
      <el-form-item v-if="mfaEnabled || pendingSecret" label="验证码" style="margin-top:12px"><el-input v-model="mfaCode" :placeholder="mfaEnabled ? '当前动态码或未使用的恢复码' : '验证器当前 6 位动态码'" autocomplete="one-time-code" /></el-form-item>
      <el-form-item>
        <el-button v-if="!mfaEnabled && !pendingSecret" type="primary" :loading="mfaBusy" @click="setupMFA">开始设置 2FA</el-button>
        <el-button v-if="pendingSecret" type="primary" :loading="mfaBusy" @click="changeMFA('enable')">确认开启</el-button>
        <el-button v-if="pendingSecret" :disabled="mfaBusy" @click="pendingSecret = ''; pendingURI = ''; mfaCode = ''">取消设置</el-button>
        <el-button v-if="mfaEnabled" :loading="mfaBusy" @click="changeMFA('recovery-codes')">重新生成恢复码</el-button>
        <el-button v-if="mfaEnabled" type="danger" :loading="mfaBusy" @click="changeMFA('disable')">关闭 2FA</el-button>
      </el-form-item>
    </el-form>
    <el-alert title="丢失验证器时，可用当前密码和未使用的恢复码登录、关闭 2FA 或重新生成恢复码。请将恢复码离线妥善保存。" type="warning" :closable="false" />
    <div v-if="recoveryCodes.length" style="margin-top:14px">
      <el-alert title="恢复码仅展示这一次，请立即离线保存；每枚只能使用一次。刷新或离开页面后无法重新查看。" type="warning" :closable="false" />
      <pre style="white-space:pre-wrap;overflow-wrap:anywhere">{{ recoveryCodes.join('\n') }}</pre>
      <el-button @click="copyRecovery">复制恢复码</el-button>
      <el-button @click="recoveryCodes = []">我已安全保存，隐藏</el-button>
    </div>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>通知渠道</h3>
    <el-form label-width="110px" style="max-width:480px" :model="s">
      <el-form-item label="Webhook"><el-input v-model="s.webhook_url" placeholder="告警 POST JSON，可空" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="setBusy" @click="saveSet">保存设置</el-button></el-form-item>
    </el-form>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>外观主题</h3>
    <el-form label-width="110px" style="max-width:480px">
      <el-form-item label="主题">
        <el-radio-group v-model="theme" @change="applyTheme">
          <el-radio-button label="light">浅色</el-radio-button>
          <el-radio-button label="dark">深色</el-radio-button>
        </el-radio-group>
      </el-form-item>
    </el-form>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>显示时区</h3>
    <el-form label-width="110px" style="max-width:480px" :model="s">
      <el-form-item label="时区">
        <el-select v-model="s.timezone" filterable placeholder="选择时区" style="width:100%">
          <el-option v-for="tz in timezones" :key="tz" :label="`${tz}${tz === defaultTz ? '（默认）' : ''}`" :value="tz" />
        </el-select>
      </el-form-item>
      <el-form-item><el-button type="primary" :loading="setBusy" @click="saveSet">保存设置</el-button></el-form-item>
    </el-form>
    <p class="muted">全站时间（心跳、审计、图表、备份）按此时区显示，默认上海。保存后即时生效。</p>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>邮件通知（登录提醒）</h3>
    <el-form label-width="110px" style="max-width:480px" :model="s">
      <el-form-item label="SMTP 主机"><el-input v-model="s.smtp_host" placeholder="如 smtp.example.com" /></el-form-item>
      <el-form-item label="SMTP 端口"><el-input-number v-model="s.smtp_port" :min="0" :max="65535" placeholder="25/465/587，空=25" /></el-form-item>
      <el-form-item label="账号"><el-input v-model="s.smtp_user" placeholder="可空（匿名发送）" /></el-form-item>
      <el-form-item label="密码"><el-input v-model="s.smtp_pass" type="password" show-password placeholder="留空不改" /></el-form-item>
      <el-form-item label="发件人"><el-input v-model="s.smtp_from" placeholder="如 panel@example.com" /></el-form-item>
      <el-form-item label="收件邮箱"><el-input v-model="s.notify_mail" placeholder="登录成功通知发到这里" /></el-form-item>
      <el-form-item label="登录提醒"><el-switch v-model="s.login_notify" /></el-form-item>
      <el-form-item>
        <el-button type="primary" :loading="setBusy" @click="saveSet">保存设置</el-button>
        <el-button :loading="mailBusy" @click="testMail">发送测试邮件</el-button>
      </el-form-item>
    </el-form>
    <p class="muted">465 端口隐式 TLS，其余按服务端支持 STARTTLS。开启后每次登录成功异步发一封（失败不挡登录）。</p>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>FRP 服务端（frps）</h3>
    <el-form label-width="110px" style="max-width:480px" :model="s">
      <el-form-item label="地址"><el-input v-model="s.frps_addr" placeholder="1.2.3.4:7000" /></el-form-item>
      <el-form-item label="Token"><el-input v-model="s.frps_token" type="password" show-password placeholder="与 frps 一致；留空不改" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="setBusy" @click="saveSet">保存设置</el-button></el-form-item>
    </el-form>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { Settings as SettingsIcon } from "lucide-vue-next";
import { api, copyText, DEFAULT_TIMEZONE, errMsg, getTimezone, type SettingsState } from "../api";
import PageHead from "../components/PageHead.vue";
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
      await ElMessageBox.confirm(action === "disable" ? "关闭后登录仅需密码，确认关闭 2FA？" : "旧恢复码将全部作废，其他登录会话失效。确认重新生成并立即保存新恢复码？", "确认", { type: "warning" });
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
    if (!s.value.timezone) s.value.timezone = getTimezone();
    applyTimezone(s.value.timezone);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  }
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
async function saveSet() {
  setBusy.value = true;
  try {
    // token 脱敏回显：含星号视为未修改，传空让后端保留原值。
    const body = { ...s.value };
    if (body.frps_token.includes("*")) body.frps_token = "";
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
    applyTimezone(body.timezone);
    ElMessage.success("已保存");
    load();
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
<style scoped>.err { color: var(--bad); margin: 0; }
.hicon { width: 22px; height: 22px; color: var(--brand); }</style>
