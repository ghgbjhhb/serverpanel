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

      <div class="card" style="margin-top:16px">
        <h3>VPS 资产信息</h3>
        <div class="asset-head">
          <span class="muted">供应商与续费资料，与「VPS 资产」页共用同一份记录。</span>
          <el-tag v-if="assetDays !== null" size="small" :type="assetDays < 0 ? 'danger' : assetDays <= 30 ? 'warning' : 'success'">
            {{ assetDays < 0 ? '逾期 ' + (-assetDays) + ' 天' : assetDays + ' 天' }}
          </el-tag>
        </div>
        <el-form label-width="100px" :model="assetForm" @submit.prevent>
          <el-form-item label="供应商"><el-input v-model="assetForm.provider" maxlength="128" placeholder="如：阿里云 / Vultr" /></el-form-item>
          <el-form-item label="币种">
            <el-select v-model="assetForm.currency" filterable allow-create default-first-option style="width:100%">
              <el-option v-for="c in assetCurrencies" :key="c" :label="c" :value="c" />
            </el-select>
          </el-form-item>
          <el-form-item label="价格"><el-input-number v-model="assetForm.price" :min="0" :max="1000000000" :precision="2" style="width:100%" /></el-form-item>
          <el-form-item label="续费周期">
            <el-select v-model="assetForm.cycle_months" style="width:100%">
              <el-option v-for="c in [1,3,6,12,24,36]" :key="c" :label="c + ' 个月'" :value="c" />
            </el-select>
          </el-form-item>
          <el-form-item label="到期日期"><el-date-picker v-model="assetForm.renewal_date" type="date" value-format="YYYY-MM-DD" :clearable="true" style="width:100%" /></el-form-item>
          <el-form-item label="提前提醒天数"><el-input-number v-model="assetForm.reminder_days" :min="0" :max="365" style="width:100%" /></el-form-item>
          <el-form-item label="带宽 Mbps"><el-input-number v-model="assetForm.bandwidth_mbps" :min="0" :max="10000000" style="width:100%" /></el-form-item>
          <el-form-item><el-button type="primary" :loading="assetSaving" @click="saveAsset">保存资产</el-button></el-form-item>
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
          <div v-if="applyEntries.length" class="apply-rows">
            <div v-for="entry in applyEntries" :key="entry.kind" class="ainfo-row">
              <span class="apply-kind">{{ entry.kind }}</span>
              <span class="apply-badge" :class="entry.ok ? 'ok' : 'bad'">{{ entry.ok ? "成功" : "失败" }}</span>
              <span class="muted apply-msg" :title="entry.message">{{ entry.message }}</span>
            </div>
          </div>
        </div>
        <div class="cap-row">
          <span class="muted cap-label">能力标签</span>
          <div class="cap-tags">
            <span v-for="t in capTags" :key="t.label" class="cap-tag" :class="t.ok ? 'on' : 'off'" :title="t.ok ? '已启用' : '未启用（对应功能页签不显示）'">{{ t.label }}</span>
          </div>
        </div>
        <p v-if="!hasCapManifest" class="muted cap-hint">该 Agent 未上报能力清单（capabilities.v1），以上为按平台与版本的推断，仅作参考。</p>
        <p v-if="!isWindows(s)" class="muted autoup-tip">自动升级{{ autoUpgradeEnabled === null ? "状态未知" : autoUpgradeEnabled ? "已启用" : "未启用" }}：检测到旧版本时后台自动分批推流更新。</p>
        <div v-if="reapplyResults.length" class="reapply-results">
          <div v-for="r in reapplyResults" :key="r.module" class="ainfo-row">
            <span class="apply-kind">{{ r.module }}</span>
            <span class="apply-badge" :class="r.ok ? 'ok' : 'bad'">{{ r.ok ? "成功" : "失败" }}</span>
            <span v-if="r.error" class="muted apply-msg" :title="r.error">{{ r.error }}</span>
          </div>
        </div>
        <div class="agent-ops">
          <el-button v-if="!isWindows(s)" :disabled="s.status !== 'online' || !!busy" @click="restart">重启 Agent</el-button>
          <el-button v-if="!isWindows(s)" :disabled="s.status !== 'online' || !!busy" @click="upgrade">手动立即升级</el-button>
          <el-button type="primary" plain :loading="reapplying" :disabled="s.status !== 'online' || !!busy" @click="reapply">重新下发全部配置</el-button>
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
        <div class="residual-box">
          <p class="muted" style="margin:0 0 8px">从面板移除后，请在该机器上执行以下命令清理 Agent 残留，否则死 Token 会无限重连：</p>
          <div class="residual-cmd">
            <code class="residual-code">{{ uninstallCommand }}</code>
            <el-button size="small" type="danger" plain @click="copyUninstall">复制命令</el-button>
          </div>
          <p class="muted" style="margin:8px 0 0">Windows 节点请以管理员 PowerShell 执行；Linux 命令需 root 权限。</p>
        </div>
      </div>
    </div>
  </div>
  <div v-else class="card"><el-empty description="加载中…" /></div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, copyText, errMsg, type Server } from "../api";
import TokenManager from "../components/TokenManager.vue";
import AgentConnection from "../components/AgentConnection.vue";
import { runExecAndWait } from "../utils/installScripts";
import { isWindows, supportsTerminal, supportsFiles, supportsFirewall, supportsRealm, supportsFrp, supportsContainers, supportsLogs, supportsEventLog } from "../utils/nodePlatform";
const route = useRoute();
const router = useRouter();
const s = ref<Server | null>(null);
const reapplying = ref(false);
interface ReapplyResult { module: string; ok: boolean; error?: string }
const reapplyResults = ref<ReapplyResult[]>([]);
const autoUpgradeEnabled = ref<boolean | null>(null); // null = 未获取到（静默兼容）
// 操作后局部刷新定时器（3s / 7s），卸载与切机时统一清理。
const refreshTimers: number[] = [];
function clearRefreshTimers() {
  for (const t of refreshTimers) window.clearTimeout(t);
  refreshTimers.length = 0;
}
function scheduleRefresh() {
  clearRefreshTimers();
  for (const delay of [3000, 7000]) {
    refreshTimers.push(window.setTimeout(() => { void load(); }, delay));
  }
}
const ed = ref({ name: "", group: "", note: "", tags: [] as string[] });
const saving = ref(false);
const busy = ref("");
const sid = () => route.params.id as string;
// 移除节点后的 Agent 残留清理命令：与 install-agent.sh / install-agent-windows.ps1 的落盘路径一一对应。
const uninstallCommand = computed(() => isWindows(s.value)
  ? `Stop-Service -Name ServerPanelAgent -Force; (Get-Service -Name ServerPanelAgent).WaitForStatus('Stopped','00:00:30'); sc.exe delete ServerPanelAgent; Remove-Item -LiteralPath "$env:ProgramData\\ServerPanelAgent" -Recurse -Force`
  : "systemctl disable --now server-panel-agent && rm -f /etc/systemd/system/server-panel-agent.service /usr/local/bin/server-panel-agent && rm -rf /opt/server-panel-agent && systemctl daemon-reload");
async function copyUninstall() {
  if (await copyText(uninstallCommand.value)) ElMessage.success("清理命令已复制");
}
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
    ElMessage.success("已下发，正在等待 Agent 重连…");
    scheduleRefresh();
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
    ElMessage.success("已下发升级，正在等待 Agent 重启…");
    scheduleRefresh();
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
    scheduleRefresh();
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

// 按模块维度的下发状态：status 为 fail/error 视为失败，其它视为成功。
const applyEntries = computed(() => {
  const byKind = s.value?.last_apply_by_kind;
  if (!byKind || typeof byKind !== "object") return [];
  return Object.entries(byKind).map(([kind, rec]) => ({
    kind,
    ok: rec?.status === "ok" || !/fail|error/i.test(rec?.status || ""),
    message: rec?.message || rec?.status || "",
  }));
});

// Agent 能力标签：复用侧栏 Tab 的门控函数，管理员可据此理解部分功能页为何不显示。
const capTags = computed(() => {
  const sv = s.value;
  if (!sv) return [];
  return [
    { label: "终端", ok: supportsTerminal(sv) },
    { label: "文件", ok: supportsFiles(sv) },
    { label: "防火墙", ok: supportsFirewall(sv) },
    { label: "端口转发", ok: supportsRealm(sv) },
    { label: "内网穿透", ok: supportsFrp(sv) },
    { label: "容器", ok: supportsContainers(sv) },
    { label: "日志", ok: supportsLogs(sv) },
    ...(isWindows(sv) ? [{ label: "事件日志", ok: supportsEventLog(sv) }] : []),
  ];
});
// 未声明 capabilities.v1 的旧 Agent：能力为推断值，提示仅供参考。
const hasCapManifest = computed(() => s.value?.capabilities?.["capabilities.v1"] === true);
async function reapply() {
  const serverId = sid();
  if (s.value?.status !== "online") return;
  try {
    await ElMessageBox.confirm("重新下发全部已保存配置（防火墙、转发、容器等）？离线节点将无法下发。", "确认重新下发", { type: "warning", confirmButtonText: "重新下发", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) {
    ElMessage.warning("服务器已切换，取消重新下发");
    return;
  }
  reapplying.value = true;
  try {
    const { data } = await api.post<{ ok: boolean; results: ReapplyResult[] }>(`/servers/${serverId}/reapply`, { confirm: true });
    reapplyResults.value = data?.results || [];
    if (data?.ok === false) {
      ElMessage.warning("部分配置下发失败，详见模块结果");
    } else {
      ElMessage.success("全部配置已重新下发");
    }
    scheduleRefresh();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重新下发失败（服务器可能离线）"));
  } finally {
    reapplying.value = false;
  }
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
// GET /settings 的 auto_upgrade_enabled 为只读展示；undefined 视为未启用不误导，失败则静默保持 null。
async function loadAutoUpgrade() {
  try {
    const { data } = await api.get<{ auto_upgrade_enabled?: boolean }>("/settings");
    // 旧后端未返回该字段时保持 null（模板显示“状态未知”），避免误报已启用/未启用。
    autoUpgradeEnabled.value = typeof data?.auto_upgrade_enabled === "boolean" ? data.auto_upgrade_enabled : null;
  } catch {
    autoUpgradeEnabled.value = null;
  }
}
// ==================== VPS 资产信息卡（复用后端 PUT /assets/:id） ====================
interface Asset {
  server_id: string; provider: string; currency: string; price: number;
  cycle_months: number; renewal_date: string; reminder_days: number; bandwidth_mbps: number;
}
const assetCurrencies = ["USD", "CNY", "HKD", "EUR", "GBP", "JPY", "SGD", "AUD", "CAD"];
const assetForm = ref<Asset>({
  server_id: "", provider: "", currency: "USD", price: 0, cycle_months: 1,
  renewal_date: "", reminder_days: 7, bandwidth_mbps: 0,
});
const assetSaving = ref(false);
const assetDays = computed(() => {
  const d = assetForm.value.renewal_date;
  if (!d) return null;
  const today = new Date().toISOString().slice(0, 10);
  return Math.round((Date.parse(d) - Date.parse(today)) / 86400000);
});
async function loadAsset() {
  const serverId = sid();
  try {
    const { data } = await api.get<{ items: Asset[] }>("/assets");
    if (sid() !== serverId) return;
    const found = (data?.items || []).find(a => a.server_id === serverId);
    assetForm.value = found
      ? { ...found }
      : { server_id: serverId, provider: "", currency: "USD", price: 0, cycle_months: 1, renewal_date: "", reminder_days: 7, bandwidth_mbps: 0 };
  } catch {
    // 资产信息为附属卡片，加载失败不打断主页面操作。
  }
}
async function saveAsset() {
  if (assetSaving.value) return;
  assetSaving.value = true;
  try {
    await api.put("/assets/" + encodeURIComponent(assetForm.value.server_id), {
      ...assetForm.value, renewal_date: assetForm.value.renewal_date || "",
    });
    ElMessage.success("资产信息已保存");
    await loadAsset();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存资产失败"));
  } finally {
    assetSaving.value = false;
  }
}

onMounted(() => {
  void loadWatchlist();
  void load();
  void loadAutoUpgrade();
  void loadAsset();
});
watch(() => route.params.id, () => {
  clearRefreshTimers();
  reapplyResults.value = [];
  void loadAsset();
});
onUnmounted(clearRefreshTimers);
</script>
<style scoped>
.manage-grid { display: grid; grid-template-columns: 1.15fr 1fr; gap: 16px; align-items: start; }
.mcol { display: flex; flex-direction: column; }
.agent-info { background: var(--bg); border-radius: 8px; padding: 12px 14px; margin-bottom: 12px; }
.ainfo-row { display: flex; justify-content: space-between; align-items: center; font-size: 13px; padding: 4px 0; }
.autoup-tip { margin: 8px 0 14px; font-size: 12px; line-height: 1.6; }
.agent-ops { display: flex; gap: 10px; flex-wrap: wrap; }
.apply-rows { margin-top: 6px; padding-top: 6px; border-top: 1px solid var(--card-border); }
.apply-badge { display: inline-block; padding: 1px 8px; border-radius: 99px; font-size: 11px; font-weight: 650; }
.apply-badge.ok { color: var(--ok); background: var(--ok-bg); }
.apply-badge.bad { color: var(--bad); background: var(--bad-bg); }
.apply-kind { font-size: 12px; color: var(--ink-2); min-width: 64px; }
.apply-msg { flex: 1; text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 200px; }
.reapply-results { margin: 8px 0; padding: 8px 10px; background: var(--bg); border-radius: 8px; }
.cap-row { display: flex; align-items: flex-start; gap: 10px; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--card-border); }
.cap-label { white-space: nowrap; line-height: 22px; }
.cap-tags { display: flex; gap: 6px; flex-wrap: wrap; }
.cap-tag { display: inline-block; padding: 2px 10px; border-radius: 99px; font-size: 12px; font-weight: 500; background: var(--hover); color: var(--ink-2); }
.cap-tag.on { color: var(--ok); background: var(--ok-bg); }
.cap-tag.off { opacity: 0.45; }
.cap-hint { margin: 8px 0 0; }
.residual-box { margin-top: 14px; padding: 12px 14px; background: var(--bg); border-radius: 8px; }
.residual-cmd { display: flex; align-items: center; gap: 10px; }
.residual-code { flex: 1; min-width: 0; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 12px; line-height: 1.6; word-break: break-all; color: var(--ink-2); background: var(--surface); border: 1px solid var(--card-border); border-radius: 6px; padding: 8px 10px; }
.danger-card { border-color: rgba(220, 38, 38, 0.2); }
.danger-card h3 { color: var(--bad); }
.svc { display:inline-block; margin:0 8px 4px 0; padding:2px 9px; border-radius:99px; font-size:12px; background: var(--hover); }
.svc.ok, .svc.active { color: var(--ok); }
.svc.warn { color: var(--warn); }
.svc.inactive, .svc.failed { color: var(--bad); }
.asset-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 12px; }
.muted { font-size: 12px; color: var(--ink-3); }
@media (max-width: 900px) {
  .manage-grid { grid-template-columns: 1fr; }
}
</style>
