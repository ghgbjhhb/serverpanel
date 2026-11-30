<template>
  <PageHead title="告警" desc="监控报警事件与全局阈值配置">
    <template #icon><ShieldAlert class="hicon" /></template>
    <template #actions>
      <div class="alert-filter-bar">
        <el-radio-group v-model="status" size="small" @change="() => { page = 1; load(); }">
          <el-radio-button label="firing">进行中</el-radio-button>
          <el-radio-button label="resolved">已恢复</el-radio-button>
          <el-radio-button label="acked">已忽略</el-radio-button>
          <el-radio-button label="all">全部</el-radio-button>
        </el-radio-group>
        <el-button v-if="status === 'firing' && rows.length" size="small" type="warning" plain @click="ackAll">全部忽略</el-button>
        <el-button v-if="(status === 'resolved' || status === 'acked' || status === 'all') && rows.length" size="small" type="danger" plain @click="clearResolved">清理历史记录</el-button>
      </div>
    </template>
  </PageHead>
  <el-alert v-if="mutedUntil" type="warning" :closable="false" show-icon style="margin-bottom:14px">
    <template #title>
      维护静默至 {{ fmtTime(mutedUntil) }}
      <el-button size="small" style="margin-left:12px" @click="setMute(null)">立即解除静默</el-button>
    </template>
  </el-alert>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column label="级别" width="110">
        <template #default="{ row }"><span class="st" :class="row.status === 'firing' ? 'bad' : 'ok'">{{ kindName(row.kind) }}</span></template>
      </el-table-column>
      <el-table-column label="服务器" width="200" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.server_id === 'master'" class="tag-static">面板主控</span>
          <span v-else-if="row.server_id === 'cluster'" class="tag-static">集群告警</span>
          <a v-else class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ names[row.server_id] || row.server_id }}</a>
        </template>
      </el-table-column>
      <el-table-column prop="message" label="内容" min-width="280" show-overflow-tooltip />
      <el-table-column label="状态" width="90"><template #default="{ row }">{{ statusName(row.status) }}</template></el-table-column>
      <el-table-column label="触发时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="最近活跃" width="140">
        <template #default="{ row }">
          <el-tooltip v-if="lastActive(row)" :content="fmtTime(lastActive(row))" placement="top">
            <span class="muted">{{ ago(lastActive(row)) }}</span>
          </el-tooltip>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="恢复时间" width="180"><template #default="{ row }"><span class="muted">{{ row.resolved_at ? fmtTime(row.resolved_at) : '—' }}</span></template></el-table-column>
      <el-table-column label="操作" width="180" class-name="alert-actions">
        <template #default="{ row }">
          <el-button v-if="serviceOf(row)" link type="primary" :loading="fixId === row.id" @click="fix(row)">一键修复</el-button>
          <el-button v-if="row.status === 'firing'" link type="info" @click="ack(row)">忽略</el-button>
          <el-dropdown trigger="click" @command="(cmd: string) => onAction(cmd, row)">
            <el-button link type="primary">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-if="isUpgradeAlert(row)" command="retry">重试升级</el-dropdown-item>
                <el-dropdown-item command="ai">AI 排障</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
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
      <el-form-item label="证书阈值(天)" title="各节点监控清单中站点 TLS 证书的剩余天数阈值（面板自身证书阈值在「维护」页设置）">
        <el-input-number v-model="cfg.cert_warn_days" :min="1" :max="365" />
      </el-form-item>
      <el-form-item>
        <el-button type="primary" :loading="cfgBusy" @click="saveCfg">保存规则</el-button>
        <el-button :disabled="!!mutedUntil" @click="setMute(hoursFromNow(2))">静默 2 小时</el-button>
      </el-form-item>
    </el-form>
  </div>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { ShieldAlert, ArrowDown } from "lucide-vue-next";
import { api, copyText, errMsg, fmtTime, ago, type AlertItem } from "../api";
import { runExecAndWait } from "../utils/installScripts";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
type AlertRow = AlertItem & { resolved_at?: string | null; fired_at?: string };
const rows = ref<AlertRow[]>([]);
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
const kinds: Record<string, string> = {
  cpu: "CPU", mem: "内存", disk: "磁盘", offline: "离线", master_disk: "主机磁盘",
  tls_cert: "证书", cert: "站点证书", service: "服务", apply: "下发故障",
  traffic: "流量限额", renewal: "VPS 续费", avalanche_offline: "集群雪崩", automation: "自动化"
};
function kindName(k: string) {
  return kinds[k] || k;
}
const statusNames: Record<string, string> = { firing: "进行中", resolved: "已恢复", acked: "已忽略" };
function statusName(s: string) {
  return statusNames[s] || s;
}
// lastActive 持续告警的最近活跃时间：优先后端刷新的 updated_at，缺失时回退 fired_at/created_at。
// 零值时间（0001-01-01）视为缺失，避免「最近活跃」显示成离谱的天数。
function lastActive(row: AlertRow): string {
  for (const s of [row.updated_at, row.fired_at, row.created_at]) {
    if (!s) continue;
    const t = new Date(s).getTime();
    if (Number.isFinite(t) && t > 0) return s;
  }
  return "";
}
// isUpgradeAlert 升级下发失败告警：sub 为 upgrade；后端 App 未透出 sub 时按内容兜底识别。
function isUpgradeAlert(row: AlertRow): boolean {
  if (row.kind !== "apply" || row.status !== "firing") return false;
  if (row.server_id === "master" || row.server_id === "cluster") return false;
  if (row.sub) return row.sub === "upgrade";
  return /下发失败\s*\(\s*upgrade\s*\)/i.test(row.message || "");
}

async function copyAiPrompt(row: AlertRow) {
  const isMaster = row.server_id === "master";
  const isCluster = row.server_id === "cluster";
  const s = servers.value.find(x => x.id === row.server_id);
  const srvName = isCluster ? "集群（多节点集合告警）" : isMaster ? "Master 本机" : (s?.name || s?.hostname || row.server_id);
  const srvIp = isCluster ? "集群内多节点" : isMaster ? "127.0.0.1 / 本机" : (s?.ipv4 || s?.ipv6 || "未知");
  const srvOs = isCluster ? "多节点混合" : isMaster ? "Linux" : (s ? `${s.os || 'Linux'} (${s.arch || ''})` : "未知");
  const srvCpu = s ? `${s.cpu_cores || '?'} 核 (${s.cpu_model || '通用 CPU'})` : "未知";
  const srvMem = s?.mem_total ? `${(s.mem_total / (1024 * 1024 * 1024)).toFixed(1)} GB` : "未知";

  let metricBlock = "";
  if (s?.last_metrics) {
    const m = s.last_metrics;
    const cpu = m.cpu_usage != null ? `${m.cpu_usage.toFixed(1)}%` : "—";
    const memUsed = m.mem_used ? `${(m.mem_used / 1024 / 1024).toFixed(0)} MB` : "—";
    const memTotal = m.mem_total ? `${(m.mem_total / 1024 / 1024).toFixed(0)} MB` : "—";
    const load = (m.load1 != null) ? `${m.load1}, ${m.load5}, ${m.load15}` : "—";
    const disks = (m.disks || []).map(d => `${d.path} (${d.usage?.toFixed(1)}%, ${(d.used / 1024 / 1024 / 1024).toFixed(1)}G/${(d.total / 1024 / 1024 / 1024).toFixed(1)}G)`).join("; ") || "—";
    const procs = (m.procs || []).slice(0, 5).map(p => `  - PID: ${p.pid} | 用户: ${p.user} | CPU: ${p.cpu}% | MEM: ${p.mem}% | 命令: ${p.name}`).join("\n");

    metricBlock = [
      `### 最近实时监控快照:`,
      `- **CPU 使用率**: ${cpu}`,
      `- **内存使用**: ${memUsed} / ${memTotal}`,
      `- **系统负载 (1/5/15m)**: ${load}`,
      `- **磁盘分区占用**: ${disks}`,
      procs ? `- **高资源消耗进程 Top 5**:\n${procs}` : ""
    ].filter(Boolean).join("\n");
  }

  const prompt = [
    `# 运维排障求助：服务器监控告警诊断与修复建议`,
    ``,
    `## 一、告警事件明细`,
    `- **告警类型**: ${kindName(row.kind)} (${row.kind})`,
    `- **告警状态**: ${statusName(row.status)}`,
    `- **触发时间**: ${fmtTime(row.created_at)}`,
    row.resolved_at ? `- **恢复时间**: ${fmtTime(row.resolved_at)}` : null,
    `- **告警核心内容**:`,
    `> ${row.message}`,
    ``,
    `## 二、目标服务器画像`,
    `- **服务器标识**: \`${row.server_id}\``,
    `- **服务器名称**: ${srvName}`,
    `- **主公网 IP**: ${srvIp}`,
    `- **操作系统**: ${srvOs}`,
    `- **配置规格**: CPU: ${srvCpu} | 物理内存: ${srvMem}`,
    metricBlock ? `\n${metricBlock}\n` : null,
    ``,
    `## 三、给 AI 的排障指令`,
    `请你扮演资深 Linux SRE 架构师与运维专家，根据上述告警信息与服务器画像提供分析方案：`,
    `1. **根本原因推测 (Root Cause)**：分析可能导致此告警的最核心原因；`,
    `2. **快速排查命令清单**：提供一组可以在目标服务器终端直接执行的诊断/取证 Bash 命令（请给出带注释的完整命令行）；`,
    `3. **应急恢复与止血措施**：提供最快恢复服务或解除告警的处置方案；`,
    `4. **长效防范建议**：提供未来避免同类告警重复发生的最优配置或维护建议。`
  ].filter(line => line !== null).join("\n");

  if (await copyText(prompt)) {
    ElMessage.success("已复制针对该告警的 AI 专属排障提示词！");
  } else {
    ElMessage.warning("复制失败，请重试");
  }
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
// 操作列收敛后的统一分发：更多菜单内动作走这里。
function onAction(cmd: string, row: AlertRow) {
  if (cmd === "retry") retryUpgrade(row);
  else if (cmd === "ai") void copyAiPrompt(row);
}
async function retryUpgrade(row: AlertRow) {
  if (!isUpgradeAlert(row)) return;
  retryId.value = row.id;
  try {
    await api.post(`/servers/${row.server_id}/upgrade`);
    ElMessage.success("已触发升级重试命令");
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "触发重试失败"));
  } finally {
    retryId.value = 0;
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
const retryId = ref(0);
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
/* 顶部筛选区换行对齐 */
.alert-filter-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
/* 超长节点名/告警原因省略，悬浮查看完整内容 */
:deep(.el-table .go) { display: inline-block; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: middle; }
/* 非节点实体（面板主控 / 集群告警）只做静态标识，不可点击跳转 */
:deep(.el-table .tag-static) { display: inline-block; padding: 0 7px; border-radius: 4px; font-size: 12px; line-height: 20px; color: var(--el-text-color-secondary); background: var(--el-fill-color-light); }
/* 操作按钮间距均匀、不折行 */
:deep(.el-table .alert-actions .cell) { white-space: nowrap; }
:deep(.el-table .alert-actions .cell .el-button + .el-button) { margin-left: 10px; }
</style>
