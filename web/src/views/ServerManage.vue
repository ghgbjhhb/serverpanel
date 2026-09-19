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
      <h3>监控清单（服务 / 证书）</h3>
      <el-form label-width="110px" style="max-width:640px">
        <el-form-item label="监控的服务">
          <el-select v-model="wl.services" multiple filterable allow-create default-first-option
            placeholder="输入 systemd 服务名后回车，如 frps / nginx / xray" style="width:100%">
            <el-option v-for="x in serviceSuggestions" :key="x" :label="x" :value="x" />
          </el-select>
          <div class="muted" style="margin-top:4px;width:100%">
            当前状态：<template v-if="serviceStatuses.length">
              <span v-for="x in serviceStatuses" :key="x.name" class="svc" :class="x.state">{{ x.name }}·{{ x.state === 'active' ? '运行' : x.state === 'unknown' ? '未知' : '停止' }}</span>
            </template>
            <span v-else>暂无上报（Agent 0.4.0+ 支持自定义清单）</span>
          </div>
        </el-form-item>
        <el-form-item label="监控的证书">
          <el-select v-model="wl.certs" multiple filterable allow-create default-first-option
            placeholder="输入站点域名后回车，如 panel.example.com" style="width:100%">
            <el-option v-for="x in wl.certs" :key="x" :label="x" :value="x" />
          </el-select>
          <div class="muted" style="margin-top:4px;width:100%">
            <template v-if="certStatuses.length">
              <span v-for="x in certStatuses" :key="x.domain" class="svc" :class="x.days >= 0 && x.days <= 30 ? 'warn' : 'ok'">{{ x.domain }}·{{ x.days < 0 ? '探测失败' : x.days + '天' }}</span>
            </template>
            <span v-else>到期剩余天数会显示在此并计入告警（阈值在「告警」页配置）</span>
          </div>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" :loading="wlBusy" @click="saveWatchlist">保存清单</el-button>
          <span class="muted" style="margin-left:12px">保存即下发到 Agent；服务逐个探测、证书每 5 分钟探测一次</span>
        </el-form-item>
      </el-form>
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
import { computed, onMounted, ref } from "vue";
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

// 监控清单：服务（systemd is-active）+ 站点证书（TLS 到期探测）。
const serviceSuggestions = ["nginx", "docker", "sshd", "frps", "frpc", "realm", "xray", "gost", "1panel", "mysql", "redis", "postgres"];
const wl = ref<{ services: string[]; certs: string[] }>({ services: [], certs: [] });
const wlBusy = ref(false);
async function loadWatchlist() {
  try {
    const { data } = await api.get(`/servers/${sid()}/watchlist`);
    wl.value = { services: data.services ?? [], certs: data.certs ?? [] };
  } catch { /* 模块未启用时静默 */ }
}
async function saveWatchlist() {
  wlBusy.value = true;
  try {
    const { data } = await api.put(`/servers/${sid()}/watchlist`, wl.value);
    wl.value = { services: data.services ?? [], certs: data.certs ?? [] };
    ElMessage.success("清单已保存并下发");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    wlBusy.value = false;
  }
}
const serviceStatuses = computed(() => {
  const map = s.value?.last_metrics?.services;
  if (!map) return [];
  const names = new Set([...wl.value.services, ...Object.keys(map)]);
  return [...names].map((name) => ({ name, state: map[name] || "unknown" }));
});
const certStatuses = computed(() => {
  const map = s.value?.last_metrics?.cert_expiry;
  if (!map) return [];
  return Object.entries(map).map(([domain, days]) => ({ domain, days }));
});
onMounted(loadWatchlist);
onMounted(load);
onMounted(loadWatchlist);
</script>
<style scoped>
.svc { display:inline-block; margin:0 10px 4px 0; padding:1px 8px; border-radius:99px; font-size:12px; background: var(--hover); }
.svc.ok { color: var(--ok); }
.svc.warn { color: var(--warn); }
.svc.inactive, .svc.failed { color: var(--bad); }
.muted { font-size: 12px; }
</style>
