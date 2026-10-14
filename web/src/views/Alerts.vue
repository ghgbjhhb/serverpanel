<template>
  <PageHead title="告警" desc="监控报警事件与全局阈值配置">
    <template #icon><ShieldAlert class="hicon" /></template>
    <template #actions>
      <el-radio-group v-model="status" size="small" @change="() => { page = 1; load(); }">
        <el-radio-button label="firing">进行中</el-radio-button>
        <el-radio-button label="resolved">已恢复</el-radio-button>
        <el-radio-button label="acked">已忽略</el-radio-button>
        <el-radio-button label="all">全部</el-radio-button>
      </el-radio-group>
      <el-button v-if="status === 'firing' && rows.length" size="small" type="warning" plain @click="ackAll">全部忽略</el-button>
      <el-button v-if="(status === 'resolved' || status === 'acked' || status === 'all') && rows.length" size="small" type="danger" plain @click="clearResolved">清理历史记录</el-button>
    </template>
  </PageHead>
  <el-alert v-if="mutedUntil" type="warning" :closable="false" show-icon style="margin-bottom:14px">
    <template #title>
      维护静默中（至 {{ fmtTime(mutedUntil) }}）：期间不触发新告警，恢复判定不受影响。
      <el-button size="small" style="margin-left:12px" @click="setMute(null)">立即解除静默</el-button>
    </template>
  </el-alert>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column label="级别" width="110">
        <template #default="{ row }"><span class="st" :class="row.status === 'firing' ? 'bad' : 'ok'">{{ kindName(row.kind) }}</span></template>
      </el-table-column>
      <el-table-column label="服务器" width="200">
        <template #default="{ row }">
          <span v-if="row.server_id === 'master'">Master 本机</span>
          <a v-else class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ names[row.server_id] || row.server_id }}</a>
        </template>
      </el-table-column>
      <el-table-column prop="message" label="内容" />
      <el-table-column label="状态" width="90"><template #default="{ row }">{{ statusName(row.status) }}</template></el-table-column>
      <el-table-column label="触发时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="恢复时间" width="180"><template #default="{ row }"><span class="muted">{{ row.resolved_at ? fmtTime(row.resolved_at) : '—' }}</span></template></el-table-column>
      <el-table-column label="操作" width="180">
        <template #default="{ row }">
          <el-button v-if="serviceOf(row)" link type="primary" :loading="fixId === row.id" @click="fix(row)">一键修复</el-button>
          <el-button v-if="row.kind === 'apply' && row.sub === 'upgrade' && row.status === 'firing'" link type="primary" @click="retryUpgrade(row)">重试升级</el-button>
          <el-button v-if="row.status === 'firing'" link type="info" @click="ack(row)">忽略</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="没有告警" />
    <el-pagination v-if="total > size" :current-page="page" :page-size="size" :total="total"
      layout="prev, pager, next" style="margin-top:12px;justify-content:flex-end" @current-change="goto" />
  </div>
  <div class="card" style="margin-top:14px">
    <h3>告警规则（全局阈值）</h3>
    <el-form :inline="true" :model="cfg">
      <el-form-item label="CPU %"><el-input-number v-model="cfg.cpu_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="内存 %"><el-input-number v-model="cfg.mem_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="磁盘 %"><el-input-number v-model="cfg.disk_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="去抖次数" title="连续 N 次超限才告警、连续 N 次恢复才解除">
        <el-input-number v-model="cfg.alert_streak" :min="1" :max="10" />
      </el-form-item>
      <el-form-item label="证书阈值(天)" title="站点证书剩余天数低于此值告警">
        <el-input-number v-model="cfg.cert_warn_days" :min="1" :max="365" />
      </el-form-item>
      <el-form-item>
        <el-button type="primary" :loading="cfgBusy" @click="saveCfg">保存规则</el-button>
        <el-button :disabled="!!mutedUntil" @click="setMute(hoursFromNow(2))">静默 2 小时</el-button>
      </el-form-item>
    </el-form>
    <p class="muted">规则保存后全局生效；运维前可「静默 2 小时」暂停告警通知。</p>
  </div>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { ShieldAlert } from "lucide-vue-next";
import { api, errMsg, fmtTime, type AlertItem } from "../api";
import { runExecAndWait } from "../utils/installScripts";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
const rows = ref<(AlertItem & { resolved_at?: string | null })[]>([]);
const names = ref<Record<string, string>>({});
const { servers } = useServers();
function syncNames() {
  const m: Record<string, string> = {};
  for (const x of servers.value) m[x.id] = x.name;
  names.value = m;
}
watch(servers, syncNames, { immediate: true });
const status = ref("firing");
const loading = ref(false);
const page = ref(1);
const size = ref(100);
const total = ref(0);
let timer = 0;
const kinds: Record<string, string> = { cpu: "CPU", mem: "内存", disk: "磁盘", offline: "离线", master_disk: "主机磁盘", tls_cert: "证书", cert: "站点证书", service: "服务", apply: "下发故障" };
function kindName(k: string) {
  return kinds[k] || k;
}
const statusNames: Record<string, string> = { firing: "进行中", resolved: "已恢复", acked: "已忽略" };
function statusName(s: string) {
  return statusNames[s] || s;
}
async function load() {
  if (document.hidden) return;
  loading.value = true;
  try {
    const { data } = await api.get("/alerts", { params: { status: status.value, page: page.value, size: size.value } });
    rows.value = data.items ?? [];
    // 后端未返总数时按“满页即可能还有”估算，保证分页可用。
    total.value = data.total ?? (rows.value.length === size.value ? page.value * size.value + 1 : (page.value - 1) * size.value + rows.value.length);
    syncNames();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
function goto(p: number) { page.value = p; load(); }
async function ack(row: AlertItem) {
  try { await api.post(`/alerts/${row.id}/ack`); load(); }
  catch (e: unknown) { ElMessage.error(errMsg(e, "忽略失败")); }
}
async function retryUpgrade(row: AlertItem) {
  try {
    await api.post(`/servers/${row.server_id}/upgrade`);
    ElMessage.success("已触发升级重试命令");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "触发重试失败"));
  }
}
async function ackAll() {
  try {
    await ElMessageBox.confirm("确定将当前所有进行中的告警标记为已忽略？", "全部忽略", { type: "warning", confirmButtonText: "全部忽略", cancelButtonText: "取消" });
  } catch { return; }
  try {
    const { data } = await api.post("/alerts/ack-all");
    ElMessage.success(`已忽略 ${data.count ?? 0} 条告警`);
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  }
}
async function clearResolved() {
  try {
    await ElMessageBox.confirm("确定清除所有已恢复和已忽略的历史告警记录？", "清理历史告警", { type: "warning", confirmButtonText: "清除", cancelButtonText: "取消" });
  } catch { return; }
  try {
    const { data } = await api.delete("/alerts/resolved");
    ElMessage.success(`已清理 ${data.count ?? 0} 条历史记录`);
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  }
}
// serviceOf 从内容解析服务名（后端格式：服务 <名> 状态 <inactive|failed>）。
// 名称严格校验后才允许修复，防止拼进 exec 的单元名越权。
function serviceOf(row: AlertItem): string {
  if (row.kind !== "service" || row.status !== "firing") return "";
  const m = /^服务 (.+) 状态 (inactive|failed)$/.exec((row.message || "").trim());
  if (!m) return "";
  const name = m[1];
  return /^[A-Za-z0-9_.@:-]{1,64}$/.test(name) ? name : "";
}
const fixId = ref(0);
async function fix(row: AlertItem & { server_id: string }) {
  const name = serviceOf(row);
  if (!name) return;
  if (row.server_id === "master") { ElMessage.warning("Master 本机服务请直接登录主机处理"); return; }
  try {
    await ElMessageBox.confirm(`在 ${names.value[row.server_id] || row.server_id} 上执行 systemctl restart ${name}？约 1-2 分钟后自动复检，恢复后告警自动解除。`, "一键修复", { type: "info", confirmButtonText: "重启服务", cancelButtonText: "取消" });
  } catch { return; }
  fixId.value = row.id;
  try {
    const r = await runExecAndWait(row.server_id, `systemctl restart ${name} && systemctl is-active ${name}`);
    if (r.ok && /active/.test(r.output)) {
      ElMessage.success(`${name} 已拉起，复检后告警自动解除`);
      load();
    } else {
      ElMessage.error(`重启未生效：${(r.output || "未知错误").slice(0, 120)}；若服务未安装请先安装，或从监控清单移除该服务`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "修复失败"));
  } finally {
    fixId.value = 0;
  }
}
// 告警规则（全局阈值）：从设置页搬来，看和配在同一处。
const cfg = ref({ cpu_warn: 90, mem_warn: 90, disk_warn: 90, alert_streak: 2, cert_warn_days: 30 });
const cfgBusy = ref(false);
const cfgLoaded = ref(false);
const mutedUntil = ref<string | null>(null);
function hoursFromNow(h: number): string {
  return new Date(Date.now() + h * 3600000).toISOString();
}
async function loadCfg() {
  try {
    const { data } = await api.get("/settings");
    cfg.value = {
      cpu_warn: data.cpu_warn, mem_warn: data.mem_warn, disk_warn: data.disk_warn,
      alert_streak: data.alert_streak ?? 2, cert_warn_days: data.cert_warn_days ?? 30,
    };
    cfgLoaded.value = true;
    // 过期静默后端会归一化为 null，这里原样展示。
    mutedUntil.value = data.mute_until ?? null;
  } catch (e: unknown) {
    cfgLoaded.value = false; // 规则未加载成功则禁止保存，防止用默认值覆盖真实阈值
    ElMessage.error(errMsg(e, "规则加载失败，保存已禁用请刷新"));
  }
}
async function saveCfg() {
  if (!cfgLoaded.value) { ElMessage.warning("规则未加载成功，无法保存"); return; }
  cfgBusy.value = true;
  try {
    const { data } = await api.get("/settings");
    await api.put("/settings", { ...data, ...cfg.value });
    ElMessage.success("规则已保存");
    loadCfg();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    cfgBusy.value = false;
  }
}
async function setMute(until: string | null) {
  cfgBusy.value = true;
  try {
    const { data } = await api.get("/settings");
    await api.put("/settings", { ...data, mute_until: until });
    ElMessage.success(until ? "已开启 2 小时维护静默" : "已解除静默");
    loadCfg();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  } finally {
    cfgBusy.value = false;
  }
}
onMounted(() => { load(); loadCfg(); timer = window.setInterval(load, 15000); });
onUnmounted(() => window.clearInterval(timer));
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
