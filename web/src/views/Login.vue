<template>
  <div class="wrap">
    <div class="box">
      <h1>◈ Panel</h1>
      <p class="muted">多服务器统一管理面板</p>
      <el-input v-model="username" placeholder="用户名" style="margin:14px 0" @keyup.enter="go" />
      <el-input v-model="password" type="password" placeholder="密码" show-password @keyup.enter="go" />
      <el-button type="primary" :loading="loading" @click="go" style="width:100%;margin-top:16px">登录</el-button>
      <p v-if="err" class="err">{{ err }}</p>
    </div>
  </div>
</template>
<script setup lang="ts">
import { ref } from "vue";
import { useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { api } from "../api";
const router = useRouter();
const username = ref("admin");
const password = ref("");
const loading = ref(false);
const err = ref("");
async function go() {
  loading.value = true; err.value = "";
  try {
    const { data } = await api.post("/login", { username: username.value, password: password.value });
    localStorage.setItem("token", data.token);
    localStorage.setItem("username", data.username || username.value);
    ElMessage.success("登录成功");
    router.push("/");
  } catch {
    err.value = "用户名或密码错误";
  } finally {
    loading.value = false;
  }
}
</script>
<style scoped>
.wrap { min-height: 100vh; display: flex; align-items: center; justify-content: center; background: linear-gradient(135deg, #eef0ff, #f5f6f8); }
.box { background: #fff; border: 1px solid var(--border); border-radius: 16px; padding: 36px 40px; width: 360px; box-shadow: 0 12px 40px #4f46e514; }
.box h1 { margin: 0; font-size: 22px; }
.err { color: var(--bad); font-size: 13px; }
</style>