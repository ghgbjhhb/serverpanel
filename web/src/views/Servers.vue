<template>
  <PageHead title="服务器">
    <template #icon><ServerIcon class="hicon" /></template>
    <template #actions>
      <div class="filters">
        <el-input v-model="q" placeholder="搜索名称 / IP / IPv6 / 备注" clearable class="filter-search" />
        <el-select v-model="filt" placeholder="状态" clearable class="filter-status">
          <el-option label="在线" value="online" /><el-option label="离线" value="offline" />
          <el-option :label="alertCount ? `告警中 (${alertCount})` : '告警中'" value="alert" />
        </el-select>
        <el-select v-model="grp" placeholder="全部组" clearable filterable class="filter-group">
          <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
        </el-select>
        <el-dropdown trigger="click" @command="onFilterMore">
          <el-button aria-label="更多">更多 ▾</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="mcp">MCP 接入</el-dropdown-item>
              <el-dropdown-item command="export">批量导出链接</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <el-button type="primary" @click="add" :loading="adding">＋ 添加服务器</el-button>
      </div>
    </template>
  </PageHead>

  <StatusBanner v-if="failed" level="error" title="服务器列表加载失败" detail="本页数据可能过时，请检查网络或刷新重试" />

  <!-- 批量操作悬浮/操作条 -->
  <transition name="el-zoom-in-top">
    <div v-if="selectedServers.length > 0" class="batch-bar card">
      <div class="batch-left">
        <span class="batch-count">已选中 <b>{{ selectedServers.length }}</b> 台服务器</span>
        <span v-if="selectedOfflineCount > 0" class="batch-sub-warn">({{ selectedOfflineCount }} 台离线)</span>
        <el-divider direction="vertical" />
        <el-button link size="small" @click="clearSelection">取消全选</el-button>
        <el-button v-if="shown.length > selectedServers.length" link size="small" type="primary" @click="selectAllFiltered">
          选中全部筛选结果 ({{ shown.length }})
        </el-button>
        <el-button v-if="selectedOfflineCount > 0" link size="small" type="primary" @click="selectOnlyOnline">
          仅选在线 ({{ selectedOnlineCount }})
        </el-button>
      </div>
      <div class="batch-actions">
        <el-button v-if="!selectedServers.some(isWindows)" type="primary" size="small" @click="openBatchExecDialog">
          <Play :size="14" class="btn-icon" />批量命令
        </el-button>
        <el-dropdown trigger="click" @command="onBatchMore">
          <el-button size="small" aria-label="批量更多操作">更多 ▾</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-if="!selectedServers.some(isWindows)" command="restart" :disabled="!!batchBusy">重启 Agent</el-dropdown-item>
              <el-dropdown-item command="reapply" :disabled="!!batchBusy">重推配置</el-dropdown-item>
              <el-dropdown-item command="group">改分组</el-dropdown-item>
              <el-dropdown-item v-if="!selectedServers.some(isWindows)" command="share">导出 AI 终端链接</el-dropdown-item>
              <el-dropdown-item divided command="delete">删除</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>
  </transition>

  <div class="card server-table-card">
    <el-table
      ref="tableRef"
      :data="visibleRows"
      row-key="id"
      class="server-table click-rows"
      v-loading="loading"
      @row-click="onRowClick"
      @selection-change="handleSelectionChange"
    >
      <template #empty>
        <el-empty :description="servers.length ? '没有匹配的服务器，试试清空筛选' : '还没有服务器，添加第一台'">
          <el-button v-if="!servers.length" type="primary" @click="add">＋ 添加服务器</el-button>
        </el-empty>
      </template>
      <el-table-column type="selection" :reserve-selection="true" width="45" />
      <el-table-column label="状态" width="90" sortable :sort-method="(a: Server, b: Server) => a.status.localeCompare(b.status)">
        <template #default="{ row }">
          <span class="st" :class="hasAlert(row) ? 'alert-st' : (row.status === 'online' ? 'ok' : 'bad')" :title="hasAlert(row) ? alertReason(row) : undefined">
            {{ hasAlert(row) ? '告警' : (row.status === 'online' ? '在线' : '离线') }}
          </span>
        </template>
      </el-table-column>
      <el-table-column prop="name" label="名称" min-width="170" sortable :sort-method="(a: Server, b: Server) => (a.name || a.id).localeCompare(b.name || b.id)">
        <template #default="{ row }">
          <span class="nm" :title="row.name || row.hostname || row.id" @click.stop="startRename(row)">{{ row.name || row.hostname || '—' }}</span>
          <el-button link size="small" class="renbtn row-icon-btn" title="重命名" @click.stop="startRename(row)">✎</el-button>
          <el-tag v-if="isOutdated(row)" size="small" type="info" class="tag-outdated mono" title="旧版本 Agent，已计划后台自动静默升级">升级中</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="group" label="分组" width="100" show-overflow-tooltip sortable />
      <el-table-column label="IP" min-width="150">
        <template #default="{ row }">
          <span class="nowrap ip-row mono">
            {{ serverAddress(row) || '—' }}
            <el-button v-if="serverAddress(row)" link size="small" class="copybtn row-icon-btn" title="复制 IP" @click.stop="copyIp(serverAddress(row))">⎘</el-button>
          </span>
        </template>
      </el-table-column>
      <el-table-column label="系统" min-width="100">
        <template #default="{ row }">
          <span class="os-cell nowrap" :title="row.os || '未知'">{{ fmtOS(row.os) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="CPU" width="140" sortable :sort-method="(a: Server, b: Server) => cpuOf(a) - cpuOf(b)">
        <template #default="{ row }"><Meter :val="cpuOf(row)" /></template>
      </el-table-column>
      <el-table-column label="内存" width="140" sortable :sort-method="(a: Server, b: Server) => memPct(a) - memPct(b)">
        <template #default="{ row }"><Meter :val="memPct(row)" /></template>
      </el-table-column>
      <el-table-column label="磁盘" width="140" sortable :sort-method="(a: Server, b: Server) => diskPct(a) - diskPct(b)">
        <template #default="{ row }">
          <span class="mono" :title="diskTitle(row)"><Meter :val="diskPct(row)" /></span>
        </template>
      </el-table-column>
      <el-table-column label="备注" min-width="140" prop="note" show-overflow-tooltip />
      <el-table-column label="心跳" width="120" sortable :sort-method="(a: Server, b: Server) => (new Date(a.last_heartbeat || 0).getTime()) - (new Date(b.last_heartbeat || 0).getTime())">
        <template #default="{ row }"><span class="muted mono" :title="fmtTime(row.last_heartbeat)">{{ agoTs(row.last_heartbeat) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="200" fixed="right" class-name="ops-cell">
        <template #default="{ row }">
          <span class="ops-group">
            <el-button v-if="row.status === 'online' && supportsTerminal(row)" link type="primary" size="small" class="op-btn" @click.stop="$router.push(`/servers/${row.id}/terminal`)">终端</el-button>
            <el-button v-if="row.status === 'online'" link type="primary" size="small" class="op-btn" @click.stop="$router.push(`/servers/${row.id}/files`)">文件</el-button>
            <el-button link type="info" size="small" class="op-btn" @click.stop="$router.push(`/servers/${row.id}`)">详情</el-button>
            <el-dropdown trigger="click" size="small" @command="(cmd: string) => onRowCommand(cmd, row)">
              <el-button link type="info" size="small" class="op-btn more-btn" aria-label="更多运维操作" @click.stop>更多 ▾</el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="firewall" :disabled="!supportsFirewall(row)">防火墙</el-dropdown-item>
                  <el-dropdown-item command="logs" :disabled="!supportsLogs(row)">日志</el-dropdown-item>
                  <el-dropdown-item command="realm" :disabled="!supportsRealm(row)">端口转发</el-dropdown-item>
                  <el-dropdown-item divided command="restart" :disabled="row.status !== 'online' || isWindows(row)">重启 Agent</el-dropdown-item>
                  <el-dropdown-item command="upgrade" :disabled="row.status !== 'online' || isWindows(row)">升级 Agent</el-dropdown-item>
                  <el-dropdown-item command="reapply" :disabled="row.status !== 'online'">重推配置</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button link type="danger" size="small" class="op-btn" :loading="delId === row.id" @click.stop="askRemove(row)">删除</el-button>
          </span>
        </template>
      </el-table-column>
    </el-table>
    <div v-if="shown.length > pageSize" class="server-pagination">
      <span class="muted">共 {{ shown.length }} 台</span>
      <el-pagination
        v-model:current-page="currentPage"
        v-model:page-size="pageSize"
        :page-sizes="[25, 50, 100]"
        :total="shown.length"
        layout="sizes, prev, pager, next"
        background
        small
      />
    </div>
  </div>

  <!-- 添加服务器弹窗 -->
  <el-dialog v-model="showAdd" title="添加服务器" width="440px">
    <el-form :model="form" label-width="64px">
      <el-form-item label="名称"><el-input v-model="form.name" :placeholder="nameHint" maxlength="60" show-word-limit clearable /></el-form-item>
      <el-form-item label="分组"><el-input v-model="form.group" placeholder="可选，如 生产 / 测试" maxlength="40" clearable /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="showAdd = false">取消</el-button>
      <el-button type="primary" :loading="adding" @click="confirmAdd">生成接入命令</el-button>
    </template>
  </el-dialog>

  <!-- 一键接入命令展示弹窗 -->
  <el-dialog v-model="show" title="一键接入命令" width="560px">
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <el-button size="small" class="cmd-copy" @click="copyStr(cmd)">复制</el-button>
    <template v-if="windowsCmd">
      <el-input v-model="windowsCmd" type="textarea" :rows="3" readonly class="cmd-windows" />
      <el-button size="small" class="cmd-copy" @click="copyStr(windowsCmd)">复制</el-button>
    </template>
    <p v-else class="muted cmd-hint">Windows 暂不支持，请升级主控</p>
    <template #footer>
      <el-button type="primary" :disabled="!newId" @click="enter">进入这台</el-button>
    </template>
  </el-dialog>

  <!-- 面板级 MCP 接入 -->
  <el-dialog v-model="mcpShow" title="MCP 接入" width="700px" @open="loadMCPLinks">
    <p class="muted mcp-tip">按工具范围生成链接，项目只读仅限指定目录。</p>
    <div class="mcp-form-row">
      <el-form-item label="名称" class="mcp-form-name">
        <el-input v-model="mcpLabel" maxlength="60" placeholder="如 ChatGPT / Cursor" />
      </el-form-item>
      <el-form-item label="工具范围" class="mcp-form-scope">
        <el-select v-model="mcpScope" class="mcp-full">
          <el-option label="全量（运维）" value="full" />
          <el-option label="远程调试（编程）" value="debug" />
          <el-option label="只读（试用）" value="readonly" />
          <el-option label="项目只读" value="project" />
        </el-select>
      </el-form-item>
      <el-form-item label="有效期" class="mcp-form-ttl">
        <el-select v-model="mcpTTL" class="mcp-full">
          <el-option label="1 天" :value="86400" />
          <el-option label="7 天" :value="604800" />
          <el-option label="30 天" :value="2592000" />
          <el-option label="90 天" :value="7776000" />
          <el-option label="365 天" :value="31536000" />
          <el-option label="长期（10 年）" :value="315360000" />
        </el-select>
      </el-form-item>
      <el-button type="primary" :loading="mcpGenerating" :disabled="mcpScope === 'project' && (!mcpProjectServer || !mcpProjectRoot.trim())" @click="generateMCPLink">生成链接</el-button>
    </div>
    <div v-if="mcpScope === 'project'" class="mcp-project">
      <el-form-item label="项目服务器">
        <el-select v-model="mcpProjectServer" filterable placeholder="选择一台服务器" class="mcp-full">
          <el-option v-for="node in servers" :key="node.id" :value="node.id" :label="node.name || node.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="项目根目录"><el-input v-model="mcpProjectRoot" placeholder="Linux 或 Windows 绝对路径" /></el-form-item>
      <p class="muted mcp-tip">需较新版本 Agent，仅允许读取文件，只读。</p>
    </div>

    <div v-if="mcpURL" class="card mcp-new-link">
      <div class="mcp-section-title">新 MCP 链接</div>
      <el-input :model-value="mcpURL" readonly>
        <template #append><el-button @click="copyStr(mcpURL)">复制</el-button></template>
      </el-input>
      <div class="muted mcp-tip">明文链接仅显示一次。</div>
    </div>

    <div class="mcp-section-title">已创建链接</div>
    <el-table :data="mcpLinks" size="small" max-height="260px" v-loading="mcpLoading">
      <el-table-column prop="label" label="名称" min-width="120" />
      <el-table-column label="范围" width="100">
        <template #default="{ row }">
          <el-tag size="small" :type="row.scope === 'readonly' ? 'info' : (row.scope === 'debug' ? 'warning' : 'success')">
            {{ { full: '全量', debug: '调试', readonly: '只读', project: '项目只读' }[row.scope as string] ?? row.scope ?? '全量' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="项目目录" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.project_root || "—" }}</template>
      </el-table-column>
      <el-table-column label="有效期" min-width="170">
        <template #default="{ row }">{{ fmtTime(row.expires_at) }}</template>
      </el-table-column>
      <el-table-column label="最近使用" min-width="160">
        <template #default="{ row }">{{ row.last_used_at ? fmtTime(row.last_used_at) : '未使用' }}</template>
      </el-table-column>
      <el-table-column label="状态" width="90">
        <template #default="{ row }">
          <el-tag size="small" :type="row.revoked_at ? 'info' : (new Date(row.expires_at).getTime() <= Date.now() ? 'warning' : 'success')">
            {{ row.revoked_at ? '已撤销' : (new Date(row.expires_at).getTime() <= Date.now() ? '已过期' : '有效') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="80">
        <template #default="{ row }">
          <el-button v-if="!row.revoked_at && new Date(row.expires_at).getTime() > Date.now()" link type="danger" size="small" @click="revokeMCP(row.id)">撤销</el-button>
        </template>
      </el-table-column>
    </el-table>
  </el-dialog>

  <!-- 行内重命名弹窗（与 Dashboard 共用同一组件） -->
  <ServerRenameDialog
    v-model:visible="renShow"
    :server-id="renId"
    :initial-name="renName"
    @saved="onRenamed"
  />

  <!-- 批量命令并发执行 / 批量 AI 链接：异步加载，仅在首次点击批量操作时下载 -->
  <ServerBatchExecDialog
    v-model:visible="batchExecShow"
    :servers="selectedServers"
    @manage-bookmarks="onBookmarksChanged"
  />
  <ServerBatchLinksDialog
    v-model:visible="batchShareShow"
    :servers="selectedServers"
  />

  <!-- 批量修改分组弹窗 -->
  <el-dialog v-model="batchGroupShow" title="批量修改分组" width="420px">
    <div class="batch-group-hint">
      将选中的 <b>{{ selectedServers.length }}</b> 台服务器统一修改至以下分组：
    </div>
    <el-select
      v-model="batchTargetGroup"
      filterable
      allow-create
      default-first-option
      placeholder="输入或选择分组名称"
      class="mcp-full"
      clearable
    >
      <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
    </el-select>
    <template #footer>
      <el-button @click="batchGroupShow = false">取消</el-button>
      <el-button type="primary" :loading="batchGroupBusy" @click="confirmBatchGroup">保存分组</el-button>
    </template>
  </el-dialog>

  <!-- 批量逐台结果：成功数 + 失败机器名与原因，便于闭环处理 -->
  <el-dialog v-model="batchReportShow" :title="batchReportTitle" width="560px">
    <div class="report-summary">
      共 <b>{{ batchReportTotal }}</b> 台，成功 <b class="ok">{{ batchReportOk }}</b> 台，
      失败 <b class="bad">{{ batchReportFailures.length }}</b> 台。
      <span v-if="batchReportOk > 0" class="muted">（成功项已生效，无需重试）</span>
    </div>
    <el-table :data="batchReportFailures" size="small" max-height="320px" empty-text="全部成功">
      <el-table-column label="失败服务器" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">{{ row.name }}</template>
      </el-table-column>
      <el-table-column label="原因" min-width="240" show-overflow-tooltip>
        <template #default="{ row }"><span class="fail-reason">{{ row.reason }}</span></template>
      </el-table-column>
    </el-table>
    <template #footer>
      <el-button @click="batchReportShow = false">知道了</el-button>
      <el-button v-if="batchReportFailures.length" type="primary" plain @click="keepFailuresSelected">仅保留失败项勾选</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Server as ServerIcon, Play } from "lucide-vue-next";
import {
  api, ago, copyText, createMCPLink, errMsg, fmtTime, listMCPLinks, memPct, revokeMCPLink,
  type AlertItem, type MCPLink, type Server
} from "../api";
import Meter from "../components/Meter.vue";
import PageHead from "../components/PageHead.vue";
import ServerRenameDialog from "../components/ServerRenameDialog.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
import { loadSharedAlerts } from "../composables/sharedAlerts";
import { resolveSelectedServers, retainSelectedIds } from "../utils/serverSelection";
import { isWindows, supportsFirewall, supportsLogs, supportsRealm, supportsTerminal } from "../utils/nodePlatform";
import { serverAddress } from "../utils/serverAddress";

// 两个重型批量弹窗仅在实际点击批量操作时才加载，避免进入本页就下载其代码。
const ServerBatchExecDialog = defineAsyncComponent(() => import("../components/ServerBatchExecDialog.vue"));
const ServerBatchLinksDialog = defineAsyncComponent(() => import("../components/ServerBatchLinksDialog.vue"));

const router = useRouter();
const { servers, refresh, failed } = useServers();
const loading = ref(false);
const show = ref(false);
const cmd = ref("");
const windowsCmd = ref("");
const newId = ref("");
const adding = ref(false);
const filt = ref("");
const grp = ref("");
const q = ref("");
const masterVer = ref("");
const mcpShow = ref(false);
const mcpLabel = ref("ChatGPT");
const mcpScope = ref("debug");
const mcpProjectServer = ref("");
const mcpProjectRoot = ref("");
const mcpTTL = ref(2592000);
const mcpURL = ref("");
const mcpLinks = ref<MCPLink[]>([]);
const mcpLoading = ref(false);
const mcpGenerating = ref(false);

function openMCPDialog() {
  mcpURL.value = "";
  mcpShow.value = true;
}

function onFilterMore(cmd: string) {
  if (cmd === "mcp") openMCPDialog();
  else if (cmd === "export") openBatchShareDialog();
}

function onBatchMore(cmd: string) {
  if (cmd === "restart") void batchRestartAgent();
  else if (cmd === "reapply") void batchReapply();
  else if (cmd === "group") openBatchGroupDialog();
  else if (cmd === "share") openBatchShareDialog();
  else if (cmd === "delete") void batchDelete();
}

async function loadMCPLinks() {
  mcpLoading.value = true;
  try {
    mcpLinks.value = await listMCPLinks();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "MCP 链接加载失败"));
  } finally {
    mcpLoading.value = false;
  }
}

async function generateMCPLink() {
  mcpGenerating.value = true;
  try {
    const created = await createMCPLink({ label: mcpLabel.value.trim() || "ChatGPT", ttl_seconds: mcpTTL.value, scope: mcpScope.value, ...(mcpScope.value === "project" ? { project_server_id: mcpProjectServer.value, project_root: mcpProjectRoot.value.trim() } : {}) });
    mcpURL.value = created.mcp_url;
    await loadMCPLinks();
    ElMessage.success("MCP 链接已生成");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "MCP 链接生成失败"));
  } finally {
    mcpGenerating.value = false;
  }
}

async function revokeMCP(id: number) {
  await revokeMCPLink(id);
  await loadMCPLinks();
  ElMessage.success("MCP 链接已撤销");
}

// 表格行对象每 15 秒会随数据快照整体替换；选择必须以稳定的服务器 ID 为准，
// 操作时始终从最新的完整列表取得当前对象（包括被筛选隐藏的服务器）。
const tableRef = ref();
const selectedServerIds = ref<string[]>([]);
// 跨页全选期间抑制 selection-change 的中间态回写，避免选择集合被逐步覆盖抖动。
let suppressSelectionSync = false;
const selectedServers = computed(() => resolveSelectedServers(servers.value, selectedServerIds.value));
const selectedOnlineCount = computed(() => selectedServers.value.filter(s => s.status === "online").length);
const selectedOfflineCount = computed(() => selectedServers.value.filter(s => s.status !== "online").length);

// ==================== 共享告警：状态筛选「告警中」与行标记 ====================
const alerts = ref<AlertItem[]>([]);
const firingAlertIds = computed(() => new Set(alerts.value.filter(a => a.status === "firing").map(a => a.server_id)));

// 下发失败也视为需要处理的告警：优先读模块维度 last_apply_by_kind，回退旧 last_apply 文本。
function failedApplyReason(s: Server): string {
  const byKind = s.last_apply_by_kind;
  if (byKind && typeof byKind === "object") {
    for (const [kind, rec] of Object.entries(byKind)) {
      if (/fail|error/i.test(rec?.status || "")) return `${kind} 下发失败${rec?.message ? `：${rec.message}` : ""}`;
    }
  }
  if (s.last_apply && /fail|error/i.test(s.last_apply)) return `最近下发失败：${s.last_apply}`;
  return "";
}

function alertReason(s: Server): string {
  const reasons: string[] = [];
  if (firingAlertIds.value.has(s.id)) {
    const msgs = alerts.value.filter(a => a.status === "firing" && a.server_id === s.id).map(a => a.message).filter(Boolean);
    reasons.push(msgs.length ? msgs.slice(0, 2).join("；") : "存在未恢复告警");
  }
  const applied = failedApplyReason(s);
  if (applied) reasons.push(applied);
  return reasons.join("；") || "正常";
}

function hasAlert(s: Server): boolean {
  return firingAlertIds.value.has(s.id) || !!failedApplyReason(s);
}

const alertCount = computed(() => servers.value.filter(hasAlert).length);

async function loadAlerts() {
  try {
    const snap = await loadSharedAlerts();
    alerts.value = snap.items;
  } catch {
    // 告警为辅助筛选维度：加载失败不清空已有快照，也不阻断主表。
  }
}

// 真正删除了服务器时才取消其选择；普通轮询、状态变化、筛选和重新排序都保留选择。
watch(servers, (items) => {
  const valid = new Set(items.map(s => s.id));
  const remaining = retainSelectedIds(selectedServerIds.value, items);
  if (remaining.length !== selectedServerIds.value.length) selectedServerIds.value = remaining;
  for (const row of (tableRef.value?.getSelectionRows() ?? []) as Server[]) {
    if (!valid.has(row.id)) tableRef.value?.toggleRowSelection(row, false);
  }
}, { flush: "post" });

function clearSelection() {
  selectedServerIds.value = [];
  tableRef.value?.clearSelection();
}

// 失败项重选统一入口：以 servers.value 完整列表定位行对象（而非 visibleRows 当前页/筛选结果），
// suppressSelectionSync 包裹避免 selection-change 中途覆盖选择集合；以仍存在的失败 ID 为唯一
// 目标集合，跨页行依赖 reserve-selection 按 row-key 保留，分组/筛选变化后仍正确勾选。
function reselectFailedServers(ids: string[]): number {
  const wanted = new Set(ids);
  const rows = servers.value.filter(s => wanted.has(s.id));
  suppressSelectionSync = true;
  try {
    tableRef.value?.clearSelection();
    for (const row of rows) tableRef.value?.toggleRowSelection(row, true, false);
  } finally {
    suppressSelectionSync = false;
  }
  selectedServerIds.value = rows.map(s => s.id);
  return rows.length;
}

function selectOnlyOnline() {
  tableRef.value?.clearSelection();
  shown.value.forEach(s => {
    if (s.status === "online") {
      tableRef.value?.toggleRowSelection(s, true);
    }
  });
}

// 跨页全选：一次性把「全部筛选结果」选中，而不是只勾当前页。
// el-table 已开启 reserve-selection，非当前页行通过 row-key 保留在表格内部的选中集里，
// 因此这里对全部筛选结果逐行 toggle 即可；批量操作始终以完整列表为准。
async function selectAllFiltered() {
  const targets = shown.value;
  if (!targets.length) {
    ElMessage.info("当前筛选结果为空");
    return;
  }
  suppressSelectionSync = true;
  try {
    tableRef.value?.clearSelection();
    for (const row of targets) tableRef.value?.toggleRowSelection(row, true, false);
  } finally {
    suppressSelectionSync = false;
  }
  await nextTick();
  // 以筛选结果为准写入选择集合（轮询快照替换时行对象可能已被换新）。
  selectedServerIds.value = targets.map(s => s.id);
  const pageCount = visibleRows.value.length;
  ElMessage.success(
    `已选中全部筛选结果 ${targets.length} 台` + (pageCount < targets.length ? `（当前页 ${pageCount} 台，其余跨页保留）` : "")
  );
}

function handleSelectionChange(val: Server[]) {
  // 跨页全选期间由 selectAllFiltered 统一写入 ID，逐行勾选产生的中途事件需忽略，
  // 否则每勾一台都会用「当前已勾集合」覆盖一次，导致选择抖动。
  if (suppressSelectionSync) return;
  // reserve-selection 保留了跨页选中行，selection-change 返回的是完整选中集；
  // 仍以服务器 ID 为唯一依据，避免快照换行对象后引用失配。
  selectedServerIds.value = retainSelectedIds(val.map(s => s.id), servers.value);
}


function onRowClick(row: Server, column: any) {
  if (column?.type === "selection") return;
  router.push(`/servers/${row.id}`);
}

// 批量弹窗的打开入口与轻量状态；重型逻辑已迁入两个 async 子组件。
const batchExecShow = ref(false);
const batchShareShow = ref(false);

function openBatchExecDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchExecShow.value = true;
}

function openBatchShareDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchShareShow.value = true;
}

// 自定义常用脚本的增删发生在批量执行弹窗内部（localStorage 持久化），
// 这里只保留事件联动入口，便于后续扩展父级同步。
function onBookmarksChanged(_count: number) {}

async function copyStr(text: string) {
  if (await copyText(text)) {
    ElMessage.success("已复制到剪贴板");
  } else {
    ElMessage.warning("复制失败，请手动选择复制");
  }
}

// 批量修改分组
const batchGroupShow = ref(false);
const batchGroupBusy = ref(false);
const batchTargetGroup = ref("");
// 批量运维进行中的动作（restart / reapply），用于按钮 loading 与防重复点击。
const batchBusy = ref<"" | "restart" | "reapply">("");
// 行内运维进行中的服务器 ID（重启/升级/重推）。
const rowBusyId = ref("");

function openBatchGroupDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchTargetGroup.value = "";
  batchGroupShow.value = true;
}

async function confirmBatchGroup() {
  const newGroup = batchTargetGroup.value.trim();
  const targets = selectedServers.value.slice();
  if (!targets.length) return;
  batchGroupBusy.value = true;
  try {
    // allSettled：单台 404/离线不会让整体报错，也不会误清其它成功项。
    const results = await Promise.allSettled(
      targets.map(s => api.patch(`/servers/${s.id}`, { group: newGroup }))
    );
    const failures: BatchFailure[] = [];
    results.forEach((r, i) => {
      if (r.status === "rejected") failures.push({ name: serverLabel(targets[i]), reason: errMsg(r.reason, "未知错误") });
    });
    const ok = targets.length - failures.length;
    if (!failures.length) {
      ElMessage.success(`已成功修改 ${ok} 台服务器的分组`);
      batchGroupShow.value = false;
      clearSelection();
    } else {
      ElMessage.warning(`${ok} 台分组修改成功，${failures.length} 台失败`);
      batchGroupShow.value = false;
      // 仅保留失败机器的勾选，便于直接重试。
      const failedIds = targets.filter((_, i) => results[i].status === "rejected").map(s => s.id);
      reselectFailedServers(failedIds);
      showBatchReport("批量修改分组：部分失败", ok, failures, failedIds);
    }
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "批量修改分组失败"));
  } finally {
    batchGroupBusy.value = false;
  }
}

// 批量删除
async function batchDelete() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  const targets = selectedServers.value.slice();
  const count = targets.length;
  try {
    await ElMessageBox.confirm(
      `确定要删除选中的 ${count} 台服务器吗？其 Token、监控数据与规则将一并清除，在线 Agent 会被断开。此操作不可恢复！`,
      "确认批量删除",
      { type: "error", confirmButtonText: `批量删除 (${count}台)`, cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  loading.value = true;
  try {
    const results = await Promise.allSettled(
      targets.map(s => api.delete(`/servers/${s.id}?confirm=true`))
    );
    const failures: BatchFailure[] = [];
    const failedIds: string[] = [];
    results.forEach((r, i) => {
      if (r.status === "rejected") {
        // 404 表示该机器已被其它会话删除，视为“已达成目标”，不列入失败。
        const status = (r.reason as { response?: { status?: number } })?.response?.status;
        if (status === 404) return;
        failures.push({ name: serverLabel(targets[i]), reason: errMsg(r.reason, "未知错误") });
        failedIds.push(targets[i].id);
      }
    });
    const ok = count - failures.length;
    await load();
    if (!failures.length) {
      ElMessage.success(`已成功删除 ${ok} 台服务器`);
      clearSelection();
    } else {
      // 只取消成功删除的机器，失败项保留勾选以便重试。
      reselectFailedServers(failedIds);
      ElMessage.warning(`${ok} 台删除成功，${failures.length} 台失败`);
      showBatchReport("批量删除：部分失败", ok, failures, failedIds);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "批量删除失败"));
  } finally {
    loading.value = false;
  }
}

// ==================== 逐台结果闭环：失败节点清单 ====================
interface BatchFailure { name: string; reason: string }
const batchReportShow = ref(false);
const batchReportTitle = ref("");
const batchReportOk = ref(0);
const batchReportFailures = ref<BatchFailure[]>([]);
const batchReportTotal = ref(0);
// 失败机器 ID：用于「仅保留失败项勾选」，让用户可以直接重试。
const batchReportFailedIds = ref<string[]>([]);

function showBatchReport(title: string, ok: number, failures: BatchFailure[], failedIds: string[] = []) {
  batchReportTitle.value = title;
  batchReportOk.value = ok;
  batchReportFailures.value = failures;
  batchReportTotal.value = ok + failures.length;
  batchReportFailedIds.value = failedIds;
  batchReportShow.value = true;
}

function keepFailuresSelected() {
  const ids = batchReportFailedIds.value;
  if (!ids.length) {
    batchReportShow.value = false;
    return;
  }
  const count = reselectFailedServers(ids);
  batchReportShow.value = false;
  if (count) ElMessage.info(`已保留 ${count} 台失败服务器的勾选，可直接重试`);
}

function serverLabel(s: Server): string {
  return s.name || s.hostname || serverAddress(s) || s.id;
}

// 批量运维统一入口：并发下发、逐台收集结果，失败不中断其它机器。
async function runBatch(
  title: string,
  targets: Server[],
  action: (s: Server) => Promise<unknown>,
  reasonOf?: (s: Server, result: unknown) => string
): Promise<number> {
  const results = await Promise.allSettled(targets.map(action));
  const failures: BatchFailure[] = [];
  const failedIds: string[] = [];
  results.forEach((r, i) => {
    if (r.status === "rejected") {
      failures.push({ name: serverLabel(targets[i]), reason: errMsg(r.reason, "未知错误") });
      failedIds.push(targets[i].id);
      return;
    }
    const extra = reasonOf?.(targets[i], r.value) || "";
    if (extra) {
      failures.push({ name: serverLabel(targets[i]), reason: extra });
      failedIds.push(targets[i].id);
    }
  });
  const ok = targets.length - failures.length;
  if (failures.length) {
    ElMessage.warning(`${title}：${ok} 台成功，${failures.length} 台失败`);
    showBatchReport(`${title}：部分失败`, ok, failures, failedIds);
  } else {
    ElMessage.success(`${title}：${ok} 台全部成功`);
  }
  return ok;
}

function batchTargets(predicate: (s: Server) => boolean, label: string): Server[] {
  const all = selectedServers.value;
  const targets = all.filter(predicate);
  const skipped = all.length - targets.length;
  if (!targets.length) {
    ElMessage.warning(`没有可${label}的服务器（${skipped} 台因离线或平台不支持被跳过）`);
    return [];
  }
  return targets;
}

// 重新下发单台配置，返回失败模块摘要（成功返回空串）。
async function reapplyOne(s: Server): Promise<string> {
  const { data } = await api.post<{ ok?: boolean; results?: { module: string; ok: boolean; error?: string }[] }>(
    `/servers/${s.id}/reapply`, { confirm: true }
  );
  if (data?.ok === false) {
    const bad = (data.results || []).filter(r => !r.ok).map(r => `${r.module}${r.error ? `(${r.error})` : ""}`);
    return bad.length ? `模块下发失败：${bad.join("、")}` : "部分配置下发失败";
  }
  return "";
}

// 批量重启 Agent（仅在线且非 Windows 节点）。
async function batchRestartAgent() {
  const targets = batchTargets(s => s.status === "online" && !isWindows(s), "重启 Agent ");
  if (!targets.length) return;
  try {
    await ElMessageBox.confirm(
      `将向选中的 ${targets.length} 台在线服务器下发「重启 Agent」指令，约 5 秒后自动重连；重启期间终端/文件等操作会短暂中断。`,
      "确认批量重启 Agent",
      { type: "warning", confirmButtonText: `重启 (${targets.length}台)`, cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  batchBusy.value = "restart";
  try {
    await runBatch("批量重启 Agent", targets, s => api.post(`/servers/${s.id}/restart`));
    // Agent 重启后版本/心跳会变化，稍后刷新一次列表。
    window.setTimeout(() => { void load(); }, 4000);
  } finally {
    batchBusy.value = "";
  }
}

// 批量重推配置（仅在线节点，Windows 也可用）。
async function batchReapply() {
  const targets = batchTargets(s => s.status === "online", "重推配置 ");
  if (!targets.length) return;
  try {
    await ElMessageBox.confirm(
      `将向选中的 ${targets.length} 台在线服务器重新下发全部已保存配置（防火墙、端口转发、容器等），并按模块返回结果。`,
      "确认批量重推配置",
      { type: "warning", confirmButtonText: `重推 (${targets.length}台)`, cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  batchBusy.value = "reapply";
  try {
    // reapplyOne 成功返回空串、失败返回模块摘要：非空即失败，避免整体误报成功。
    await runBatch("批量重推配置", targets, reapplyOne, (_s, result) => typeof result === "string" ? result : "");
    await load();
  } finally {
    batchBusy.value = "";
  }
}

// 行内「更多」菜单：快捷跳转 + 原地运维（均带二次确认与明确后果提示）。
async function onRowCommand(cmd: string, row: Server) {
  switch (cmd) {
    case "firewall":
      void router.push(`/servers/${row.id}/firewall`);
      return;
    case "logs":
      void router.push(`/servers/${row.id}/logs`);
      return;
    case "realm":
      void router.push(`/servers/${row.id}/realm`);
      return;
    case "restart":
      await rowRestart(row);
      return;
    case "upgrade":
      await rowUpgrade(row);
      return;
    case "reapply":
      await rowReapply(row);
      return;
  }
}

async function rowRestart(row: Server) {
  if (row.status !== "online" || isWindows(row)) return;
  try {
    await ElMessageBox.confirm(
      `重启服务器 ${serverLabel(row)} 的 Agent？指令下发后进程退出并由 systemd 自动拉起，约 5 秒后重连，期间终端/文件操作会中断。`,
      "确认重启 Agent",
      { type: "warning", confirmButtonText: "重启", cancelButtonText: "取消" }
    );
  } catch { return; }
  rowBusyId.value = row.id;
  try {
    await api.post(`/servers/${row.id}/restart`);
    ElMessage.success(`已向 ${serverLabel(row)} 下发重启指令`);
    window.setTimeout(() => { void load(); }, 4000);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重启 Agent 失败"));
  } finally {
    rowBusyId.value = "";
  }
}

async function rowUpgrade(row: Server) {
  if (row.status !== "online" || isWindows(row)) return;
  try {
    await ElMessageBox.confirm(
      `从主控拉取新 Agent 二进制并重启 ${serverLabel(row)}？升级失败时 5 分钟内自动回滚，升级期间该节点会短暂离线。`,
      "确认升级 Agent",
      { type: "warning", confirmButtonText: "升级", cancelButtonText: "取消" }
    );
  } catch { return; }
  rowBusyId.value = row.id;
  try {
    await api.post(`/servers/${row.id}/upgrade`);
    ElMessage.success(`已向 ${serverLabel(row)} 下发升级指令`);
    window.setTimeout(() => { void load(); }, 4000);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "升级 Agent 失败"));
  } finally {
    rowBusyId.value = "";
  }
}

async function rowReapply(row: Server) {
  if (row.status !== "online") return;
  try {
    await ElMessageBox.confirm(
      `重新向 ${serverLabel(row)} 下发全部已保存配置（防火墙、端口转发、容器等）？已有配置会被主控记录覆盖。`,
      "确认重推配置",
      { type: "warning", confirmButtonText: "重新下发", cancelButtonText: "取消" }
    );
  } catch { return; }
  rowBusyId.value = row.id;
  try {
    const reason = await reapplyOne(row);
    if (reason) {
      ElMessage.warning(`${serverLabel(row)}：${reason}`);
    } else {
      ElMessage.success(`已向 ${serverLabel(row)} 重推全部配置`);
    }
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重推配置失败"));
  } finally {
    rowBusyId.value = "";
  }
}

const groupOptions = computed(() => {
  const s = new Set<string>();
  for (const row of servers.value) {
    if (row.group && row.group.trim()) s.add(row.group.trim());
  }
  return Array.from(s);
});

// 系统列只展示精简发行版名；完整原始字符串通过单元格 title 提供 tooltip。
// 匹配顺序：具体发行版优先于通用家族，避免 "windows Microsoft Windows..." 这类冗余。
function fmtOS(raw?: string): string {
  if (!raw) return "—";
  const s = raw.toLowerCase();
  const known: Array<[RegExp, string]> = [
    [/ubuntu/, "Ubuntu"], [/debian/, "Debian"], [/alpine/, "Alpine"],
    [/centos/, "CentOS"], [/rocky/, "Rocky"], [/alma/, "AlmaLinux"],
    [/redhat|rhel|red hat/, "RedHat"], [/fedora/, "Fedora"],
    [/arch/, "Arch"], [/opensuse|suse/, "openSUSE"],
    [/oracle/, "Oracle Linux"], [/amazon/, "Amazon Linux"],
    [/windows/, "Windows"], [/darwin|macos/, "macOS"],
    [/linux/, "Linux"], [/freebsd/, "FreeBSD"],
  ];
  for (const [re, label] of known) if (re.test(s)) return label;
  // 兜底：去掉常见的平台前缀后截取首个词，保留可辨识的发行版名。
  const cleaned = raw.replace(/^(linux|windows)\s+/i, "").trim();
  return cleaned ? cleaned.split(/\s+/)[0].slice(0, 18) : "—";
}

function isOutdated(row: Server): boolean {
  if (isWindows(row) || !masterVer.value || !row.agent_version || row.status !== "online") return false;
  const parse = (v: string) => v.split(".").map(n => parseInt(n) || 0);
  const a = parse(row.agent_version);
  const m = parse(masterVer.value);
  for (let i = 0; i < 3; i++) {
    const av = a[i] || 0;
    const mv = m[i] || 0;
    if (av < mv) return true;
    if (av > mv) return false;
  }
  return false;
}

async function copyIp(ip: string) {
  if (await copyText(ip)) ElMessage.success(`已复制 IP: ${ip}`);
}

// 添加对话框：名称可自定义，默认按当前时间给出建议值。
const showAdd = ref(false);
const form = ref({ name: "", group: "" });
const nameHint = computed(() => {
  const d = new Date();
  const p = (n: number) => String(n).padStart(2, "0");
  return `server-${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}`;
});

// 行内重命名：弹窗与保存逻辑交由共享组件，这里只负责选中目标与刷新列表。
const renShow = ref(false);
const renId = ref("");
const renName = ref("");
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }

// 磁盘列：优先根分区 "/"，Windows 取系统盘，否则取占用率最高的真实分区。
// 忽略 tmpfs / overlay 等伪文件系统，避免显示 100% 误导。
const PSEUDO_FS = new Set(["tmpfs", "devtmpfs", "ramfs", "proc", "sysfs", "devfs", "overlay", "squashfs", "fuse.snapfuse"]);
function realDisks(s: Server) {
  return (s.last_metrics?.disks ?? []).filter(d => d && !PSEUDO_FS.has((d.fstype || "").toLowerCase()));
}
function primaryDisk(s: Server) {
  const ds = realDisks(s);
  if (!ds.length) return null;
  return ds.find(d => d.path === "/")
    ?? ds.find(d => /^[a-z]:[\\/]?$/i.test(d.path) || /^[a-z]:\\?$/i.test(d.path))
    ?? ds.reduce((max, d) => (d.usage > max.usage ? d : max), ds[0]);
}
function diskPct(s: Server): number {
  if (s.status !== "online") return 0;
  const d = primaryDisk(s);
  if (!d) return 0;
  return Number.isFinite(d.usage) ? d.usage : 0;
}
function diskTitle(s: Server): string {
  const ds = realDisks(s);
  if (!ds.length) return s.status === "online" ? "暂无磁盘数据" : "离线，无磁盘数据";
  return ds.map(d => `${d.path} (${d.fstype || "?"}) ${d.usage.toFixed(0)}%`).join(" · ");
}

// 本地秒级时钟：ago() 是纯函数，只在依赖变化时重算；读 now 形成响应式依赖，
// 让“x秒前”每秒推进，而不是等 15s 轮询数据回来才跳一次。
const now = ref(Date.now());
let clock = 0;
function agoTs(s: string) { void now.value; return ago(s); }

// At normal fleet sizes keep all rows visible. Above 50, limit DOM cost
// without narrowing bulk operations: selection remains keyed to the full list.
const currentPage = ref(1);
const pageSize = ref(50);
watch([q, filt, grp], () => { currentPage.value = 1; });

const shown = computed(() => {
  const qq = q.value.trim().toLowerCase();
  const g = grp.value.trim().toLowerCase();
  return servers.value.filter((s) => {
    if (filt.value === "alert") {
      if (!hasAlert(s)) return false;
    } else if (filt.value && s.status !== filt.value) return false;
    if (g && !(s.group || "").toLowerCase().includes(g)) return false;
    if (qq) {
      // 备注 note 也纳入搜索，便于按用途/责任人快速定位。
      const blob = `${s.name || ''} ${s.ipv4 || ''} ${s.ipv6 || ''} ${s.hostname || ''} ${s.os || ''} ${s.group || ''} ${s.note || ''} ${(s.tags || []).join(' ')}`.toLowerCase();
      if (!blob.includes(qq)) return false;
    }
    return true;
  });
});

const visibleRows = computed(() => {
  const pageCount = Math.max(1, Math.ceil(shown.value.length / pageSize.value));
  const page = Math.min(currentPage.value, pageCount);
  const start = (page - 1) * pageSize.value;
  return shown.value.slice(start, start + pageSize.value);
});
watch(() => shown.value.length, length => {
  const lastPage = Math.max(1, Math.ceil(length / pageSize.value));
  if (currentPage.value > lastPage) currentPage.value = lastPage;
});
watch(pageSize, () => { currentPage.value = 1; });

async function load() {
  loading.value = true;
  // 手动刷新（添加/删除/改名/批量操作后）不受页面隐藏暂停影响，保证结果立即可见。
  try { await refresh(true); }
  finally { loading.value = false; }
}

async function add() {
  form.value = { name: "", group: grp.value };
  showAdd.value = true;
}

async function confirmAdd() {
  adding.value = true;
  try {
    const name = form.value.name.trim() || nameHint.value;
    const { data } = await api.post("/servers", { name, group: form.value.group });
    cmd.value = typeof data.install_cmd === "string" ? data.install_cmd : "";
    windowsCmd.value = typeof data.install_cmd_windows === "string" ? data.install_cmd_windows : "";
    newId.value = data.server?.id || "";
    showAdd.value = false;
    show.value = true;
    void load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "添加失败"));
  } finally {
    adding.value = false;
  }
}

const delId = ref("");
async function askRemove(row: Server) {
  try {
    await ElMessageBox.confirm(
      `删除服务器 ${row.name || row.hostname || row.id}？其 Token、监控数据与规则一并清除，在线 Agent 会被断开。此操作不可恢复。`,
      "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  delId.value = row.id;
  try {
    await api.delete(`/servers/${row.id}?confirm=true`);
    ElMessage.success("已删除");
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    delId.value = "";
  }
}

function startRename(row: Server) {
  renId.value = row.id;
  renName.value = row.name || "";
  renShow.value = true;
}

async function onRenamed() {
  await load();
}

function enter() {
  if (!newId.value) return;
  show.value = false;
  router.push(`/servers/${newId.value}`);
}

onMounted(load);
onMounted(async () => {
  try {
    const { data } = await api.get("/version");
    masterVer.value = data.agent || "";
  } catch {}
});
// Relative heartbeat strings need not re-render an entire table every second.
onMounted(() => { clock = window.setInterval(() => { if (!document.hidden) now.value = Date.now(); }, 15000); });
onUnmounted(() => { window.clearInterval(clock); });
</script>

<style scoped>
.server-table-card {
  margin-bottom: 100px;
  /* 卡片自身留白收敛，横向不溢出；表格行高由 el-table 自身内边距控制。 */
  padding: 14px 16px 12px;
}
.server-table-card :deep(.el-table__cell) { padding: 8px 0; }
.server-table-card :deep(.el-table__header th.el-table__cell) { padding: 10px 0; }
.server-pagination {
  display: flex; justify-content: space-between; align-items: center;
  flex-wrap: wrap; gap: 12px; padding: 14px 0 0;
}
.hicon { width: 22px; height: 22px; color: var(--brand); }
.click-rows :deep(.el-table__row) { cursor: pointer; }
.nowrap { white-space: nowrap; }
.nm {
  display: inline-block; max-width: calc(100% - 28px);
  overflow: hidden; text-overflow: ellipsis; vertical-align: middle;
  cursor: pointer; font-weight: 500;
}
.nm:hover { color: var(--brand); text-decoration: underline; }
/* 行内小图标：桌面端悬浮/键盘聚焦时柔和浮现，触屏设备始终可点击。 */
.renbtn, .copybtn {
  opacity: 0; transition: opacity .15s ease, color .15s ease;
  vertical-align: middle;
}
.copybtn { padding: 0 4px; font-size: 14px; }
.renbtn { margin-left: 2px; }
.el-table__row:hover .renbtn, .el-table__row:hover .copybtn,
.row-icon-btn:focus-visible, .el-table__row:focus-within .row-icon-btn { opacity: 1; }
@media (hover: none) {
  .renbtn, .copybtn { opacity: .65; }
}
.ip-row { display: inline-flex; align-items: center; gap: 4px; max-width: 100%; }
.os-cell {
  display: inline-block; max-width: 100%;
  overflow: hidden; text-overflow: ellipsis;
  color: var(--ink-2);
}
/* 操作列：按钮紧致均匀，多按钮共用同一行且不换行撑高。 */
.ops-cell :deep(.cell) { padding-right: 8px; }
.ops-group { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
.op-btn { margin: 0; padding: 0 2px; font-size: 12px; }
.op-btn + .op-btn { position: relative; }
.tag-outdated {
  margin-left: 6px; font-size: 11px; line-height: 1;
  height: 18px; padding: 0 6px; border-radius: 9px;
  vertical-align: middle;
}
/* 顶部筛选：统一控件高度与对齐，分组/状态标签不挤压。 */
.filters { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.filters .filter-search { width: 188px; }
.filters .filter-status { width: 108px; }
.filters .filter-group { width: 132px; }
.filters :deep(.el-button) { margin-left: 0; }

/* 批量操作条：暗色下用清晰边界、微毛玻璃与柔和投影与表格文字区分。 */
.batch-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 10px 18px;
  max-height: 50vh;
  overflow-y: auto;
  /* 脱离文档流：勾选时不会把表格向下推，鼠标目标位置始终稳定。 */
  position: fixed;
  left: max(260px, calc(50vw - 520px));
  right: max(32px, calc(50vw - 520px));
  bottom: 18px;
  z-index: 8;
  margin-bottom: 0;
  color: var(--ink-2);
  background: var(--surface);
  background: color-mix(in srgb, var(--surface) 88%, transparent);
  -webkit-backdrop-filter: blur(8px);
  backdrop-filter: blur(8px);
  border: 1px solid var(--border);
  border-radius: 12px;
  box-shadow: var(--card-shadow-hover);
}
/* 保持稳定的末尾滚动空间，最后一行也不会被浮动操作栏遮住。 */
.batch-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  font-size: 13px;
}
.batch-count {
  color: var(--ink);
}
.batch-count b {
  color: var(--brand);
  font-size: 15px;
}
.batch-sub-warn {
  color: var(--bad);
  font-size: 12px;
}
.batch-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.st.alert-st { background: var(--bad-bg); color: var(--bad); }
.btn-icon { margin-right: 4px; }
.server-table { width: 100%; }
.cmd-copy { margin-top: 6px; }
.cmd-windows { margin-top: 10px; }
.cmd-hint { margin: 8px 0 0; font-size: 12px; }
/* MCP 弹窗与批量分组：紧凑表单，去内联样式 */
.mcp-tip { margin: 0 0 12px; font-size: 12px; }
.mcp-form-row { display: flex; gap: 10px; align-items: flex-end; margin: 16px 0; }
.mcp-form-name { flex: 1; margin-bottom: 0; }
.mcp-form-scope { width: 170px; margin-bottom: 0; }
.mcp-form-ttl { width: 150px; margin-bottom: 0; }
.mcp-full { width: 100%; }
.mcp-project { margin-bottom: 16px; }
.mcp-new-link { padding: 14px; margin-bottom: 16px; }
.mcp-section-title { font-weight: 600; margin-bottom: 8px; }
.batch-group-hint { margin-bottom: 12px; font-size: 13px; color: var(--ink-2); }

@media (max-width: 860px) {
  .filters { display: flex; flex-wrap: wrap; gap: 8px; }
  .filters .filter-search { width: 150px; }
  .batch-bar { left: 14px; right: 14px; bottom: 14px; flex-direction: column; align-items: stretch; gap: 10px; }
  .server-table-card { margin-bottom: 160px; padding: 10px 8px 8px; }
}
</style>
