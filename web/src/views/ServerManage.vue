<template>
  <div v-if="s">
    <div class="card">
      <h3>资料</h3>
      <el-form label-width="70px" style="max-width:420px" :model="ed">
        <el-form-item label="名称"><el-input v-model="ed.name" maxlength="60" show-word-limit /></el-form-item>
        <el-form-item label="分组"><el-input v-model="ed.group" maxlength="40" /></el-form-item>
        <el-form-item label="备注"><el-input v-model="ed.note" maxlength="200" /></el-form-item>
        <el-form-item><el-button type="primary" :loading="saving" @click="save">保存</el-button></el-form-item>
      </el-form>
    </div>
    <div class="card" style="margin-top:14px">
      <h3>Agent</h3>
      <p class="muted">版本 {{ s.agent_version || "—" }} · 最近下发 {{ s.last_apply || "—" }}</p>
      <el-button :disabled="s.status !== 'online'" @click="restart">重启 Agent</el-button>
      <el-button :disabled="s.status !== 'online'" @click="upgrade">升级 Agent</el-button>
    </div>
    <div class="card" style="margin-top:14px">
      <h3>Agent 凭据</h3>
      <TokenManager :server-id="sid()" @changed="load" />
    </div>
    <div class="card" style="margin-top:14px">
      <h3>危险操作</h3>
      <el-button type="danger" @click="remove">从面板删除这台服务器</el-button>
    </div>
  </div>
  <div v-else class="card"><el-empty description="加载中…" /></div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg, type Server } from "../api";
import TokenManager from "../components/TokenManager.vue";
const route = useRoute();
const router = useRouter();
const s = ref<Server | null>(null);
const ed = ref({ name: "", group: "", note: "" });
const saving = ref(false);
const sid = () => route.params.id as string;
async function load() {
  try {
    const { data } = await api.get(`/servers/${sid()}`);
    s.value = data;
    ed.value = { name: data.name, group: data.group || "", note: data.note || "" };
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  }
}
async function save() {
  if (!ed.value.name.trim()) { ElMessage.warning("名称不能为空"); return; }
  saving.value = true;
  try {
    const { data } = await api.patch(`/servers/${sid()}`, ed.value);
    s.value = data; ElMessage.success("已保存");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    saving.value = false;
  }
}
async function restart() {
  try {
    await ElMessageBox.confirm("重启该服务器的 Agent？约 5 秒后自动重连。", "确认", { type: "warning" });
    await api.post(`/servers/${sid()}/restart`);
    ElMessage.success("已下发");
  } catch (e: unknown) { if (e !== "cancel") ElMessage.error(errMsg(e, "失败")); }
}
async function upgrade() {
  try {
    await ElMessageBox.confirm("从 Master 拉取新 Agent 二进制并重启？升级失败时 5 分钟内自动回滚。", "确认", { type: "warning" });
    await api.post(`/servers/${sid()}/upgrade`);
    ElMessage.success("已下发升级");
  } catch (e: unknown) { if (e !== "cancel") ElMessage.error(errMsg(e, "失败")); }
}
async function remove() {
  await ElMessageBox.confirm(`删除服务器 ${s.value?.name}？Token 与规则一并清除。`, "确认", { type: "warning" });
  try {
    await api.delete(`/servers/${sid()}?confirm=true`);
    ElMessage.success("已删除");
    router.push("/servers");
  } catch (e: unknown) {
    if (e !== "cancel") ElMessage.error(errMsg(e, "删除失败"));
  }
}
onMounted(load);
</script>
