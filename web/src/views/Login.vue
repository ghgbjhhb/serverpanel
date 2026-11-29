<template>
  <div class="wrap">
    <div class="box">
      <h1>◈ Panel</h1>
      <p class="muted">多服务器统一管理面板</p>
      <el-input v-model="username" placeholder="用户名" style="margin:0 0 14px" @keyup.enter="go" />
      <el-input v-model="password" type="password" placeholder="密码" show-password @keyup.enter="go" />
      <!-- 只在服务端确认该账户开启了 2FA（mfa_required）后才出现验证码框，
           未开启 2FA 的账户登录页保持干净，避免误以为被强制 2FA。 -->
      <template v-if="otpRequired">
        <el-input v-model="otp" placeholder="输入 6 位动态码或恢复码" autocomplete="one-time-code" style="margin-top:14px" @keyup.enter="go">
          <template #prefix><ShieldCheck style="width:14px;height:14px;align-self:center" /></template>
        </el-input>
        <p class="muted" style="font-size:12px;margin:6px 0 0">已开启两步验证：请输入 6 位动态码或恢复码</p>
      </template>
      <!-- 多次失败后服务端要求验证码：图形 4 位，点图可换一张 -->
      <template v-if="captchaRequired">
        <div class="caprow">
          <el-input v-model="captcha" placeholder="输入右侧验证码" maxlength="8" style="margin-top:14px" @keyup.enter="go" />
          <img v-if="captchaSVG" :src="captchaSVG" alt="验证码" title="看不清？点我换一张" @click="loadCaptcha" />
        </div>
      </template>
      <el-button type="primary" size="large" :loading="loading" @click="go" style="width:100%;margin-top:22px;border-radius:10px">登 录</el-button>
      <p v-if="err" class="err">{{ err }}</p>
    </div>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { ShieldCheck } from "lucide-vue-next";
import { api } from "../api";
const router = useRouter();
const username = ref("admin");
const password = ref("");
const otp = ref("");
const loading = ref(false);
const err = ref("");
const otpRequired = ref(false);
const captchaRequired = ref(false);
const captchaId = ref("");
const captchaSVG = ref("");
const captcha = ref("");
async function loadCaptcha() {
  try {
    const { data } = await api.get("/captcha");
    captchaId.value = data.id || "";
    captchaSVG.value = data.svg || "";
    captcha.value = "";
  } catch { /* ignore：提交时服务端会再提示 */ }
}
onMounted(() => {
  if (sessionStorage.getItem("auth_expired")) {
    err.value = "登录已过期，请重新登录";
    sessionStorage.removeItem("auth_expired");
  }
});
async function go() {
  if (!username.value.trim() || !password.value) { err.value = "请输入用户名和密码"; return; }
  loading.value = true; err.value = "";
  try {
    const { data } = await api.post("/login", {
      username: username.value.trim(), password: password.value,
      otp: otp.value.trim(), captcha_id: captchaId.value, captcha: captcha.value.trim(),
    });
    localStorage.setItem("token", data.token);
    localStorage.setItem("username", data.username || username.value);
    if (data.must_change) localStorage.setItem("must_change", "1");
    else localStorage.removeItem("must_change");
    ElMessage.success("登录成功");
    router.push(data.must_change ? "/settings" : "/");
  } catch (e: any) {
    if (e.response?.data?.code === "captcha_required") {
      captchaRequired.value = true;
      err.value = "请先完成验证码";
      loadCaptcha();
    } else if (e.response?.status === 429) {
      err.value = "尝试过多，请一分钟后重试";
    } else if (e.response?.data?.mfa_required) {
      // 密码正确但账户开了 2FA：此刻才亮出验证码框。
      otpRequired.value = true;
      err.value = "此账户已开启 2FA，请输入动态码或未使用的恢复码";
    } else {
      err.value = "用户名、密码或验证码错误（动态码不可重复使用）";
    }
  } finally {
    loading.value = false;
  }
}
</script>
<style scoped>
.wrap {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: radial-gradient(circle at 50% 30%, var(--brand-bg) 0%, var(--bg) 80%);
}
.box {
  background: var(--surface);
  border: 1px solid var(--card-border);
  border-radius: 20px;
  padding: 40px 36px;
  width: 380px;
  box-shadow: var(--card-shadow), 0 0 0 1px color-mix(in srgb, var(--surface) 60%, transparent) inset;
}
.box h1 { margin: 0 0 4px; font-size: 24px; font-weight: 700; letter-spacing: -0.02em; }
.err { color: var(--bad); font-size: 13px; margin: 10px 0 0; text-align: center; }
.caprow { display: flex; gap: 8px; align-items: center; }
.caprow img { height: 40px; border-radius: 8px; border: 1px solid var(--border); cursor: pointer; margin-top: 14px; background: var(--surface); filter: brightness(1.05); }
[data-theme="dark"] .caprow img { filter: brightness(0.92) contrast(1.05); border-radius: 9px; }
</style>
