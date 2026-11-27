<template>
  <div v-if="s" class="manage-grid">
    <div class="mcol">
      <div class="card">
        <h3>基本资料</h3>
        <el-form label-width="64px" :model="ed">
          <el-form-item label="名称"><el-input v-model="ed.name" maxlength="60" show-word-limit /></el-form-item>
          <el-form-item label="分组"><el-input v-model="ed.group" maxlength="40" placeholder="如：生产环境 / 数据库" /></el-form-item>
          <el-form-item label="标签"><el-select v-model="ed.tags" multiple filterable allow-create default-first-option placeholder="输入标签并回车" style="width:100%" /></el-form-item>
          <el-form-item label="备注"><el-input v-model="ed.note" maxlength="200" placeholder="主机用途或备注" /></el-form-item>
          <el-form-item><el-button type="primary" :loading="saving" @click="save">保存修改</el-button></el-form-item>
        </el-form>
      </div>

      <div v-if="!isWindows(s) || (s.capabilities?.['service_watch.windows.v1'] && s.capabilities?.['cert_watch.v1'])" class="card" style="margin-top:16px">
        <h3>监控清单（服务 / 证书）</h3>
        <el-form label-width="84px">
          <el-form-item label="监控服务">
            <el-select v-model="wl.services" multiple filterable allow-create default-first-option
              :placeholder="isWindows(s) ? '输入 Windows 服务键名回车（如 Spooler）' : '输入 systemd 服务名回车（如 nginx）'" style="width:100%">
              <el-option v-for="x in serviceSuggestions" :key="x" :label="x" :value="x" />
            </el-select>
            <div v-if="isWindows(s)" class="muted" style="margin-top:6px;width:100%">填写服务键名（不是显示名称）；当前支持字母、数字和 . _ @ : -。</div>
            <div class="muted" style="margin-top:6px;width:100%">
              <template v-if="serviceStatuses.length">
                <span v-for="x in serviceStatuses" :key="x.name" class="svc" :class="x.state">{{ x.name }} · {{ x.state === 'active' ? '运行' : x.state === 'unknown' ? '未知' : '停止' }}</span>
              </template>
              <span v-else>暂无上报服务</span>
            </div>
          </el-form-item>
          <el-form-item label="监控证书">
            <el-select v-model="wl.certs" multiple filterable allow-create default-first-option
              placeholder="输入域名回车（如 panel.example.com）" style="width:100%">
              <el-option v-for="x in wl.certs" :key="x" :label="x" :value="x" />
            </el-select>
            <div class="muted" style="margin-top:6px;width:100%">
              <template v-if="certStatuses.length">
                <span v-for="x in certStatuses" :key="x.domain" class="svc" :class="x.days >= 0 && x.days <= 30 ? 'warn' : 'ok'">{{ x.domain }} · {{ x.days < 0 ? '探测失败' : x.days + '天' }}</span>
              </template>
              <span v-else>证书到期时间将自动上报与告警</span>
            </div>
          </el-form-item>
          <el-form-item>
            <el-button type="primary" :loading="wlBusy" @click="saveWatchlist">保存清单</el-button>
          </el-form-item>
        </el-form>
      </div>
    </div>

    <div class="mcol">
      <div class="card">
        <h3>Agent 状态与维护</h3>
        <div class="agent-info">
          <div class="ainfo-row"><span>Agent 版本</span><span class="mono">{{ s.agent_version || "—" }}</span></div>
          <div class="ainfo-row"><span>最近下发</span><span class="muted">{{ s.last_apply || "—" }}</span></div>
        </div>
        <p v-if="!isWindows(s)" class="muted autoup-tip">自动升级已启用：检测到旧版本时后台自动分批推流更新。</p>
        <div class="agent-ops">
          <el-button v-if="!isWindows(s)" :disabled="s.status !== 'online' || !!busy" @click="restart">重启 Agent</el-button>
          <el-button v-if="!isWindows(s)" :disabled="s.status !== 'online' || !!busy" @click="upgrade">手动立即升级</el-button>
        </div>
      </div>

      <AgentConnection :server-id="sid()" />
      <div class="card" style="margin-top:16px">
        <h3>安全凭据</h3>
        <TokenManager :server-id="sid()" @changed="load" />
      </div>

      <div class="card danger-card" style="margin-top:16px">
        <h3>危险区域</h3>
        <div style="display:flex;gap:10px;flex-wrap:wrap">
          <el-button v-if="!isWindows(s)" type="warning" plain :disabled="s.status !== 'online' || !!busy" @click="rebootHost">重启服务器 (Reboot)</el-button>
          <el-button type="danger" plain @click="remove">从面板移除此机器</el-button>
        </div>
      </div>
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
import AgentConnection from "../components/AgentConnection.vue";
import { runExecAndWait } from "../utils/installScripts";
import { isWindows } from "../utils/nodePlatform";
const route = useRoute();
const router = useRouter();
const s = ref<Server | null>(null);
const ed = ref({ name: "", group: "", note: "", tags: [] as string[] });
const saving = ref(false);
const busy = ref("");
const sid = () => route.params.id as string;
let edInit = false; // 首载成功才灌入表单，TokenManager 触发的刷新不覆盖手工编辑
async function load() {
  try {
    const { data } = await api.get(`/servers/${sid()}`);
    s.value = data;
    if (!edInit) {
      ed.value = { name: data.name, group: data.group || "", note: data.note || "", tags: data.tags || [] };
      edInit = true;
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  }
}
async function save() {
  if (!ed.value.name.trim()) { ElMessage.warning("名称不能为空"); return; }
  saving.value = true;
  try {
    const { data } = await api.patch(`/servers/${sid()}`, ed.value);
    s.value = data;
    ed.value = { name: data.name, group: data.group || "", note: data.note || "", tags: data.tags || [] };
    ElMessage.success("已保存");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    saving.value = false;
  }
}
async function restart() {
  const serverId = sid();
  try {
    await ElMessageBox.confirm("重启该服务器的 Agent？约 5 秒后自动重连。", "确认重启", { type: "warning", confirmButtonText: "重启", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) {
    ElMessage.warning("服务器已切换，取消重启 Agent");
    return;
  }
  busy.value = "restart";
  try {
    await api.post(`/servers/${serverId}/restart`);
    ElMessage.success("已下发");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "失败")); }
  finally { busy.value = ""; }
}
async function upgrade() {
  const serverId = sid();
  try {
    await ElMessageBox.confirm("从 Master 拉取新 Agent 二进制并重启？升级失败时 5 分钟内自动回滚。", "确认升级", { type: "warning", confirmButtonText: "升级", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) {
    ElMessage.warning("服务器已切换，取消升级 Agent");
    return;
  }
  busy.value = "upgrade";
  try {
    await api.post(`/servers/${serverId}/upgrade`);
    ElMessage.success("已下发升级");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "失败")); }
  finally { busy.value = ""; }
}
async function rebootHost() {
  const serverId = sid();
  try {
    await ElMessageBox.confirm(
      `确定要重启服务器 ${s.value?.name || sid()} 吗？重启期间所有连接将中断，预计 1~3 分钟后重新上线。`,
      "高危操作：重启系统",
      { type: "warning", confirmButtonText: "确认重启服务器", cancelButtonText: "取消" }
    );
  } catch { return; }
  if (sid() !== serverId) {
    ElMessage.warning("服务器已切换，取消本次重启");
    return;
  }
  busy.value = "reboot";
  try {
    const result = await runExecAndWait(serverId, "sudo reboot || reboot");
    if (result.ok) {
      ElMessage.success("已确认重启命令执行，正在等待服务器重新上线…");
    } else {
      // A reboot often drops the Agent connection before it can acknowledge.
      // Report uncertainty, not a fabricated success or a definite failure.
      ElMessage.warning(`未收到重启成功回执，请检查在线状态：${result.output.slice(0, 120)}`);
    }
    if (sid() === serverId) setTimeout(load, 3000);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "下发重启指令失败"));
  } finally {
    busy.value = "";
  }
}

async function remove() {
  const serverId = sid();
  try {
    await ElMessageBox.confirm(`删除服务器 ${s.value?.name}？Token 与规则一并清除。`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) {
    ElMessage.warning("服务器已切换，取消本次删除");
    return;
  }
  busy.value = "remove";
  try {
    await api.delete(`/servers/${serverId}?confirm=true`);
    ElMessage.success("已删除");
    router.push("/servers");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  } finally { busy.value = ""; }
}

// 按节点平台展示服务键名；证书监控使用相同的 TLS 探测。
const serviceSuggestions = computed(() => isWindows(s.value)
  ? ["Spooler", "W32Time", "Dnscache", "WinRM"]
  : ["nginx", "docker", "sshd", "frps", "frpc", "realm", "xray", "gost", "1panel", "mysql", "redis", "postgres"]);
const wl = ref<{ services: string[]; certs: string[] }>({ services: [], certs: [] });
const wlBusy = ref(false);
const wlLoaded = ref(false);
async function loadWatchlist() {
  try {
    const { data } = await api.get(`/servers/${sid()}/watchlist`);
    wl.value = { services: data.services ?? [], certs: data.certs ?? [] };
    wlLoaded.value = true;
  } catch {
    wlLoaded.value = false; // 模块未启用或网络失败：保留保存入口的保护
  }
}
async function saveWatchlist() {
  if (!wlLoaded.value) { ElMessage.warning("清单未能加载成功，请刷新后再保存"); return; }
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
onMounted(() => {
  void loadWatchlist();
  void load();
});
</script>
<style scoped>
.manage-grid { display: grid; grid-template-columns: 1.15fr 1fr; gap: 16px; align-items: start; }
.mcol { display: flex; flex-direction: column; }
.agent-info { background: var(--bg); border-radius: 8px; padding: 12px 14px; margin-bottom: 12px; }
.ainfo-row { display: flex; justify-content: space-between; align-items: center; font-size: 13px; padding: 4px 0; }
.autoup-tip { margin: 8px 0 14px; font-size: 12px; line-height: 1.6; }
.agent-ops { display: flex; gap: 10px; flex-wrap: wrap; }
.danger-card { border-color: rgba(220, 38, 38, 0.2); }
.danger-card h3 { color: var(--bad); }
.svc { display:inline-block; margin:0 8px 4px 0; padding:2px 9px; border-radius:99px; font-size:12px; background: var(--hover); }
.svc.ok, .svc.active { color: var(--ok); }
.svc.warn { color: var(--warn); }
.svc.inactive, .svc.failed { color: var(--bad); }
.muted { font-size: 12px; color: var(--ink-3); }
@media (max-width: 900px) {
  .manage-grid { grid-template-columns: 1fr; }
}
</style>
