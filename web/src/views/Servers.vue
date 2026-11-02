<template>
  <PageHead title="服务器" desc="服务器列表与在线健康状态管理">
    <template #icon><ServerIcon class="hicon" /></template>
    <template #actions>
      <div class="filters">
        <el-input v-model="q" placeholder="搜索名称 / IP" clearable style="width:180px" />
        <el-select v-model="filt" placeholder="状态" clearable style="width:110px">
          <el-option label="在线" value="online" /><el-option label="离线" value="offline" />
        </el-select>
        <el-select v-model="grp" placeholder="全部组" clearable filterable style="width:130px">
          <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
        </el-select>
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
        <el-button v-if="selectedOfflineCount > 0" link size="small" type="primary" @click="selectOnlyOnline">
          仅选在线 ({{ selectedOnlineCount }})
        </el-button>
      </div>
      <div class="batch-actions">
        <el-button type="primary" size="small" @click="openBatchShareDialog">
          <Terminal :size="14" style="margin-right: 4px" />批量导出 AI 终端链接
        </el-button>
        <el-button size="small" @click="openBatchGroupDialog">
          <FolderInput :size="14" style="margin-right: 4px" />批量改分组
        </el-button>
        <el-button type="danger" size="small" plain @click="batchDelete">
          <Trash2 :size="14" style="margin-right: 4px" />批量删除
        </el-button>
      </div>
    </div>
  </transition>

  <div class="card server-table-card">
    <el-table
      ref="tableRef"
      :data="shown"
      row-key="id"
      class="click-rows"
      style="width:100%"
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
        <template #default="{ row }"><span class="st" :class="row.status === 'online' ? 'ok' : 'bad'">{{ row.status === 'online' ? '在线' : '离线' }}</span></template>
      </el-table-column>
      <el-table-column prop="name" label="名称" min-width="170" sortable :sort-method="(a: Server, b: Server) => (a.name || a.id).localeCompare(b.name || b.id)">
        <template #default="{ row }">
          <span class="nm" @click.stop="startRename(row)">{{ row.name || row.hostname || '—' }}</span>
          <el-button link size="small" class="renbtn" title="重命名" @click.stop="startRename(row)">✎</el-button>
          <el-tag v-if="isOutdated(row)" size="small" type="warning" class="tag-outdated" title="旧版本 Agent，已计划后台自动静默升级">自动升级中</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="group" label="分组" width="100" show-overflow-tooltip sortable />
      <el-table-column label="IP" min-width="150">
        <template #default="{ row }">
          <span class="nowrap ip-row">
            {{ row.ipv4 || '—' }}
            <el-button v-if="row.ipv4" link size="small" class="copybtn" title="复制 IP" @click.stop="copyIp(row.ipv4)">⎘</el-button>
          </span>
        </template>
      </el-table-column>
      <el-table-column prop="os" label="系统" min-width="120" show-overflow-tooltip />
      <el-table-column label="CPU" width="140" sortable :sort-method="(a: Server, b: Server) => cpuOf(a) - cpuOf(b)">
        <template #default="{ row }"><Meter :val="cpuOf(row)" /></template>
      </el-table-column>
      <el-table-column label="内存" width="140" sortable :sort-method="(a: Server, b: Server) => memPct(a) - memPct(b)">
        <template #default="{ row }"><Meter :val="memPct(row)" /></template>
      </el-table-column>
      <el-table-column label="心跳" width="120" sortable :sort-method="(a: Server, b: Server) => (new Date(a.last_heartbeat || 0).getTime()) - (new Date(b.last_heartbeat || 0).getTime())">
        <template #default="{ row }"><span class="muted" :title="fmtTime(row.last_heartbeat)">{{ agoTs(row.last_heartbeat) }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="180" fixed="right">
        <template #default="{ row }">
          <el-button v-if="row.status === 'online'" link type="primary" size="small" @click.stop="$router.push(`/servers/${row.id}/terminal`)">终端</el-button>
          <el-button v-if="row.status === 'online'" link type="primary" size="small" @click.stop="$router.push(`/servers/${row.id}/files`)">文件</el-button>
          <el-button link type="info" size="small" @click.stop="$router.push(`/servers/${row.id}`)">详情</el-button>
          <el-button link type="danger" size="small" :loading="delId === row.id" @click.stop="askRemove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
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
    <p class="muted">去目标机以 root 执行：</p>
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <template #footer>
      <el-button @click="copy">复制命令</el-button>
      <el-button type="primary" :disabled="!newId" @click="enter">进入这台</el-button>
    </template>
  </el-dialog>

  <!-- 行内重命名弹窗 -->
  <el-dialog v-model="renShow" title="重命名" width="400px">
    <el-input v-model="renName" maxlength="60" show-word-limit placeholder="服务器名称" @keyup.enter="confirmRename" />
    <template #footer>
      <el-button @click="renShow = false">取消</el-button>
      <el-button type="primary" :loading="renBusy" @click="confirmRename">保存</el-button>
    </template>
  </el-dialog>

  <!-- 批量生成/导出 AI 终端链接弹窗 -->
  <el-dialog v-model="batchShareShow" title="批量生成 AI 临时远程链接" width="660px" class="batch-share-dialog">
    <div v-if="batchResults.length === 0">
      <div class="server-tags-box">
        <div class="box-title">目标服务器 ({{ selectedServers.length }} 台):</div>
        <div class="tags-wrap">
          <el-tag
            v-for="s in selectedServers"
            :key="s.id"
            size="small"
            :type="s.status === 'online' ? 'success' : 'danger'"
            effect="light"
            class="srv-tag"
          >
            <span class="st-dot-tiny" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
            {{ s.name || s.hostname || s.id }}
            <span class="srv-tag-ip muted mono">{{ s.ipv4 || '' }}</span>
          </el-tag>
        </div>
        <el-alert
          v-if="selectedOfflineCount > 0"
          :title="`选中的服务器中有 ${selectedOfflineCount} 台当前离线，生成后需待 Agent 上线方可执行命令`"
          type="warning"
          :closable="false"
          show-icon
          style="margin-top: 10px"
        />
      </div>

      <el-form :model="batchForm" label-position="top">
        <el-form-item label="备注说明前缀">
          <el-input v-model="batchForm.label" maxlength="30" placeholder="如：AI批量运维诊断" clearable />
        </el-form-item>
        <div class="form-row-compact">
          <el-form-item label="统一有效期" class="compact-item">
            <div class="ttl-wrap">
              <el-select v-model="batchForm.ttl" style="width: 140px">
                <el-option :value="900" label="15 分钟" />
                <el-option :value="3600" label="1 小时" />
                <el-option :value="86400" label="24 小时" />
                <el-option :value="-1" label="自定义…" />
              </el-select>
              <el-input-number
                v-if="batchForm.ttl === -1"
                v-model="batchForm.customTTL"
                :min="60"
                :max="86400"
                controls-position="right"
                style="width: 120px; margin-left: 8px"
              />
              <span v-if="batchForm.ttl === -1" class="muted" style="margin-left: 6px">秒</span>
            </div>
          </el-form-item>
          <el-form-item label="每台允许执行次数" class="compact-item">
            <div class="uses-wrap">
              <el-input-number
                v-model="batchForm.maxUses"
                :min="0"
                :max="100000"
                controls-position="right"
                style="width: 130px"
              />
              <span class="muted" style="margin-left: 8px; font-size: 12px">0 = 不限</span>
            </div>
          </el-form-item>
        </div>
      </el-form>

      <div class="dialog-foot-actions">
        <el-button @click="batchShareShow = false">取消</el-button>
        <el-button type="primary" :loading="batchGenerating" @click="generateBatchShare">
          立即生成 {{ selectedServers.length }} 台服务器链接
        </el-button>
      </div>
    </div>

    <!-- 生成结果展示卡片与复制入口 -->
    <div v-else>
      <div class="batch-result-card">
        <div class="result-header">
          <div class="result-title">
            <Bot :size="18" class="icon-bot" />
            <span>已成功生成 {{ batchResults.length }} 台服务器的临时远程链接</span>
          </div>
          <el-tag size="small" type="success" effect="plain">
            有效至 {{ fmtTime(batchResults[0].expires_at) }}
          </el-tag>
        </div>

        <div class="result-actions">
          <el-button type="primary" size="large" class="copy-main-btn" @click="copyStr(batchAiGuide)">
            <Copy :size="17" style="margin-right: 6px" />
            一键复制给 AI（含全部服务器链接与使用方法）
          </el-button>
        </div>

        <div class="result-sub-actions">
          <el-button link size="small" @click="copyStr(batchJsonString)">
            复制 JSON 配置清单
          </el-button>
          <span class="divider-dot">·</span>
          <el-button link size="small" @click="copyStr(batchRawUrls)">
            仅复制执行链接列表
          </el-button>
          <span class="divider-dot">·</span>
          <el-button link size="small" @click="showBatchPreview = !showBatchPreview">
            {{ showBatchPreview ? '收起说明详情' : '展开查看说明' }}
            <ChevronUp v-if="showBatchPreview" :size="14" style="margin-left: 2px" />
            <ChevronDown v-else :size="14" style="margin-left: 2px" />
          </el-button>
        </div>

        <el-collapse-transition>
          <div v-if="showBatchPreview" class="preview-box">
            <div class="preview-tabs">
              <span
                class="preview-tab"
                :class="{ active: previewTab === 'prompt' }"
                @click="previewTab = 'prompt'"
              >AI 提示词文本</span>
              <span
                class="preview-tab"
                :class="{ active: previewTab === 'json' }"
                @click="previewTab = 'json'"
              >JSON 配置</span>
            </div>
            <el-input
              type="textarea"
              :model-value="previewTab === 'prompt' ? batchAiGuide : batchJsonString"
              readonly
              :rows="8"
              class="preview-textarea"
            />
          </div>
        </el-collapse-transition>
      </div>

      <div class="result-table-header">
        <span class="table-title-sm">链接明细列表：</span>
        <el-button link size="small" type="primary" @click="batchResults = []">重新配置生成</el-button>
      </div>

      <el-table :data="batchResults" size="small" max-height="220px" class="batch-links-table">
        <el-table-column prop="serverName" label="服务器" min-width="120">
          <template #default="{ row }">
            <span class="font-medium">{{ row.serverName }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="serverIp" label="IP" min-width="120">
          <template #default="{ row }">
            <span class="mono text-xs">{{ row.serverIp || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="执行接口" min-width="220">
          <template #default="{ row }">
            <span class="mono text-xs truncate" :title="row.exec_url">{{ row.exec_url }}</span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="60" align="center">
          <template #default="{ row }">
            <el-button link size="small" @click="copyStr(row.exec_url)">复制</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </el-dialog>

  <!-- 批量修改分组弹窗 -->
  <el-dialog v-model="batchGroupShow" title="批量修改分组" width="420px">
    <div style="margin-bottom: 12px; font-size: 13px; color: var(--ink-2);">
      将选中的 <b>{{ selectedServers.length }}</b> 台服务器统一修改至以下分组：
    </div>
    <el-select
      v-model="batchTargetGroup"
      filterable
      allow-create
      default-first-option
      placeholder="输入或选择分组名称"
      style="width: 100%"
      clearable
    >
      <el-option v-for="g in groupOptions" :key="g" :label="g" :value="g" />
    </el-select>
    <template #footer>
      <el-button @click="batchGroupShow = false">取消</el-button>
      <el-button type="primary" :loading="batchGroupBusy" @click="confirmBatchGroup">保存分组</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox, ElNotification } from "element-plus";
import {
  Server as ServerIcon, Terminal, FolderInput, Trash2, Copy,
  Bot, ChevronDown, ChevronUp
} from "lucide-vue-next";
import {
  api, ago, copyText, createShareLink, errMsg, fmtTime, memPct,
  type Server, type ShareLinkCreated
} from "../api";
import Meter from "../components/Meter.vue";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
import { resolveSelectedServers, retainSelectedIds } from "../utils/serverSelection";

const router = useRouter();
const { servers, refresh, failed } = useServers();
const loading = ref(false);
const show = ref(false);
const cmd = ref("");
const newId = ref("");
const adding = ref(false);
const filt = ref("");
const grp = ref("");
const q = ref("");
const masterVer = ref("");

// 多选与批量操作状态
// 表格行对象每 15 秒会随数据快照整体替换；选择必须以稳定的服务器 ID 为准，
// 操作时始终从最新的完整列表取得当前对象（包括被筛选隐藏的服务器）。
const tableRef = ref();
const selectedServerIds = ref<string[]>([]);
const selectedServers = computed(() => resolveSelectedServers(servers.value, selectedServerIds.value));
const selectedOnlineCount = computed(() => selectedServers.value.filter(s => s.status === "online").length);
const selectedOfflineCount = computed(() => selectedServers.value.filter(s => s.status !== "online").length);

function handleSelectionChange(val: Server[]) {
  selectedServerIds.value = retainSelectedIds(val.map(s => s.id), servers.value);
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

function selectOnlyOnline() {
  tableRef.value?.clearSelection();
  shown.value.forEach(s => {
    if (s.status === "online") {
      tableRef.value?.toggleRowSelection(s, true);
    }
  });
}

function onRowClick(row: Server, column: any) {
  if (column?.type === "selection") return;
  router.push(`/servers/${row.id}`);
}

// 批量生成 AI 终端链接
interface BatchShareResult {
  serverId: string;
  serverName: string;
  serverIp: string;
  status: string;
  exec_url: string;
  info_url: string;
  expires_at: string;
  max_uses: number;
}

const batchShareShow = ref(false);
const batchGenerating = ref(false);
const showBatchPreview = ref(false);
const previewTab = ref<"prompt" | "json">("prompt");
const batchForm = ref({ label: "AI批量运维", ttl: 3600, customTTL: 3600, maxUses: 0 });
const batchResults = ref<BatchShareResult[]>([]);

function openBatchShareDialog() {
  if (!selectedServers.value.length) {
    ElMessage.warning("请先勾选需要操作的服务器");
    return;
  }
  batchResults.value = [];
  showBatchPreview.value = false;
  previewTab.value = "prompt";
  batchShareShow.value = true;
}

async function generateBatchShare() {
  const ttl = batchForm.value.ttl === -1 ? batchForm.value.customTTL : batchForm.value.ttl;
  if (!ttl || ttl < 60 || ttl > 86400) {
    ElMessage.warning("有效期填 60~86400 秒");
    return;
  }
  batchGenerating.value = true;
  batchResults.value = [];
  try {
    const list: BatchShareResult[] = [];
    const prefix = batchForm.value.label.trim() || "AI批量运维";
    for (const s of selectedServers.value) {
      try {
        const res = await createShareLink(s.id, {
          label: `${prefix}-${s.name || s.id}`.slice(0, 120),
          ttl_seconds: ttl,
          max_uses: batchForm.value.maxUses || 0,
        });
        list.push({
          serverId: s.id,
          serverName: s.name || s.hostname || s.id,
          serverIp: s.ipv4 || s.hostname || "",
          status: s.status,
          exec_url: res.exec_url,
          info_url: res.info_url,
          expires_at: res.expires_at,
          max_uses: res.max_uses,
        });
      } catch (err) {
        console.error("Failed to create share link for", s.name, err);
      }
    }
    batchResults.value = list;

    if (list.length > 0) {
      await nextTick();
      if (await copyText(batchAiGuide.value)) {
        ElNotification({
          title: "已自动复制到剪贴板",
          message: `已成功为 ${list.length} 台服务器生成链接并复制 AI 批量执行提示词！可直接粘贴发给 AI。`,
          type: "success",
          duration: 5000,
        });
      } else {
        ElMessage.success(`已为 ${list.length} 台服务器生成临时执行链接`);
      }
    } else {
      ElMessage.error("链接生成失败，请检查服务器状态");
    }
  } finally {
    batchGenerating.value = false;
  }
}

// 格式化复制给 AI 的完整指令内容
const batchAiGuide = computed(() => {
  if (!batchResults.value.length) return "";
  const first = batchResults.value[0];
  const expireStr = fmtTime(first.expires_at);
  const maxUsesStr = first.max_uses === 0 ? "不限次数" : `${first.max_uses} 次`;
  const count = batchResults.value.length;

  const tableRows = batchResults.value.map((r, i) =>
    `| ${i + 1} | ${r.serverName} | ${r.serverIp || '—'} | ${r.status === 'online' ? '在线' : '离线'} | \`${r.exec_url}\` | \`${r.info_url}\` |`
  ).join("\n");

  const jsonArrayStr = JSON.stringify(batchResults.value.map(r => ({
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    exec_url: r.exec_url,
    info_url: r.info_url,
  })), null, 2);

  const shellArrayStr = batchResults.value.map(r => `  "${r.exec_url}"`).join("\n");

  return [
    `# 批量远程 Linux 服务器临时执行权限（供 AI / 自动化 Agent 批量运维调用）`,
    ``,
    `你已获得以下 ${count} 台目标服务器的临时 Shell 命令执行控制权限，可通过 HTTP API 批量或并发运行 Shell 命令。请仔细阅读以下调用规约与脚本示例：`,
    ``,
    `---`,
    ``,
    `### 一、授权服务器清单（共 ${count} 台）`,
    ``,
    `| 序号 | 服务器名称 | IP / 主机名 | 状态 | 命令执行接口 (POST) | 存活探测接口 (GET) |`,
    `| :--- | :--- | :--- | :--- | :--- | :--- |`,
    tableRows,
    ``,
    `---`,
    ``,
    `### 二、权限与环境规约说明`,
    `1. 执行身份：以 root 用户身份执行，操作不可逆，请谨防高危命令。`,
    `2. 授权有效期：至 ${expireStr}（过期后所有请求将被拒绝）。`,
    `3. 允许调用次数：每台机器 ${maxUsesStr}。`,
    `4. 会话机制：One-Shot 进程。每次 POST 均为全新独立的临时子进程。cd 或 export 环境变量在请求结束后即销毁。多步操作必须使用 && 或 ; 连接（例如：cd /opt && ls -la）。`,
    `5. 单命令输出上限：256KB（超限截断，返回 truncated: true）。`,
    `6. 环境脱敏：系统已安全脱敏，所有包含 *TOKEN*、*SECRET*、*PASSWORD*、*KEY* 等敏感字眼的环境变量均已被剥离，请勿依赖 env 探测凭据。`,
    ``,
    `---`,
    ``,
    `### 三、接口调用格式 (POST)`,
    `- 请求头：Content-Type: application/json`,
    `- 请求体结构 (JSON)：`,
    `  {`,
    `    "command": "uname -a",      // [必填] 待执行的 shell 命令行`,
    `    "timeout_seconds": 30       // [可选] 命令超时时长(秒)，范围 5~60，缺省 30`,
    `  }`,
    `- 响应协议：Server-Sent Events (SSE) 事件流 (text/event-stream)`,
    `  * event: ready -> 连接建立`,
    `  * event: chunk -> 实时回显片段 {"seq": 1, "data": "片段文本"}（按 seq 递增累加拼接）`,
    `  * event: done  -> 执行结束 {"exit": 0, "err": "", "duration_ms": 45}（exit: 0 为成功）`,
    ``,
    `---`,
    ``,
    `### 四、直接可运行的批量执行脚本示例`,
    ``,
    `#### 【Python 3 批量并发执行脚本（标准库，无外部依赖）】`,
    `\`\`\`python`,
    `import json`,
    `import urllib.request`,
    `from concurrent.futures import ThreadPoolExecutor`,
    ``,
    `# 服务器清单配置`,
    `SERVERS = ${jsonArrayStr}`,
    ``,
    `COMMAND = "uname -a"  # 在此处填写你需要批量执行的命令`,
    ``,
    `def run_on_server(srv):`,
    `    payload = json.dumps({"command": COMMAND, "timeout_seconds": 30}).encode("utf-8")`,
    `    req = urllib.request.Request(srv["exec_url"], data=payload, headers={"Content-Type": "application/json"})`,
    `    output = []`,
    `    try:`,
    `        with urllib.request.urlopen(req, timeout=35) as resp:`,
    `            for raw_line in resp:`,
    `                line = raw_line.decode("utf-8", errors="replace").rstrip("\\r\\n")`,
    `                if line.startswith("data: "):`,
    `                    try:`,
    `                        msg = json.loads(line[6:])`,
    `                        if "data" in msg:`,
    `                            output.append(msg["data"])`,
    `                        elif "exit" in msg:`,
    `                            exit_code = msg["exit"]`,
    `                            duration = msg.get("duration_ms", 0)`,
    `                            return f"[{srv['name']}] 完成 (exit={exit_code}, 耗时={duration}ms):\\n" + "".join(output).strip()`,
    `                    except Exception:`,
    `                        pass`,
    `        return f"[{srv['name']}] 执行完毕:\\n" + "".join(output).strip()`,
    `    except Exception as e:`,
    `        return f"[{srv['name']}] 请求失败: {e}"`,
    ``,
    `# 使用线程池并发分发到所有服务器`,
    `print(f">>> 开始向 {len(SERVERS)} 台服务器分发命令: {COMMAND}\\n")`,
    `with ThreadPoolExecutor(max_workers=10) as executor:`,
    `    results = list(executor.map(run_on_server, SERVERS))`,
    `    for res in results:`,
    `        print("-" * 50)`,
    `        print(res)`,
    `\`\`\``,
    ``,
    `#### 【Bash / cURL 批量循环执行】`,
    `\`\`\`bash`,
    `COMMAND="uname -a"`,
    `SERVERS=(`,
    shellArrayStr,
    `)`,
    `for URL in "\${SERVERS[@]}"; do`,
    `  echo ">>> 执行中: \$URL"`,
    `  curl -N -s -X POST "\$URL" -H "Content-Type: application/json" -d "{\\"command\\": \\"\$COMMAND\\", \\"timeout_seconds\\": 30}"`,
    `  echo -e "\\n"`,
    `done`,
    `\`\`\``,
  ].join("\n");
});

const batchJsonString = computed(() => {
  return JSON.stringify(batchResults.value.map(r => ({
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    exec_url: r.exec_url,
    info_url: r.info_url,
    expires_at: r.expires_at,
    max_uses: r.max_uses,
  })), null, 2);
});

const batchRawUrls = computed(() => {
  return batchResults.value.map(r => `${r.serverName} (${r.serverIp || '无IP'}): ${r.exec_url}`).join("\n");
});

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
  batchGroupBusy.value = true;
  try {
    await Promise.all(
      selectedServers.value.map(s => api.patch(`/servers/${s.id}`, { group: newGroup }))
    );
    ElMessage.success(`已成功修改 ${selectedServers.value.length} 台服务器的分组`);
    batchGroupShow.value = false;
    clearSelection();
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
  const count = selectedServers.value.length;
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
    await Promise.all(
      selectedServers.value.map(s => api.delete(`/servers/${s.id}?confirm=true`))
    );
    ElMessage.success(`已成功删除 ${count} 台服务器`);
    clearSelection();
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "批量删除失败"));
  } finally {
    loading.value = false;
  }
}

const groupOptions = computed(() => {
  const s = new Set<string>();
  for (const row of servers.value) {
    if (row.group && row.group.trim()) s.add(row.group.trim());
  }
  return Array.from(s);
});

function isOutdated(row: Server): boolean {
  if (!masterVer.value || !row.agent_version || row.status !== "online") return false;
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

// 行内重命名
const renShow = ref(false);
const renId = ref("");
const renName = ref("");
const renBusy = ref(false);
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }

// 本地秒级时钟：ago() 是纯函数，只在依赖变化时重算；读 now 形成响应式依赖，
// 让“x秒前”每秒推进，而不是等 15s 轮询数据回来才跳一次。
const now = ref(Date.now());
let clock = 0;
function agoTs(s: string) { void now.value; return ago(s); }

const shown = computed(() => {
  const qq = q.value.trim().toLowerCase();
  const g = grp.value.trim().toLowerCase();
  return servers.value.filter((s) => {
    if (filt.value && s.status !== filt.value) return false;
    if (g && !(s.group || "").toLowerCase().includes(g)) return false;
    if (qq) {
      const blob = `${s.name} ${s.ipv4} ${s.hostname} ${s.os}`.toLowerCase();
      if (!blob.includes(qq)) return false;
    }
    return true;
  });
});

async function load() {
  loading.value = true;
  await refresh();
  loading.value = false;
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
    cmd.value = data.install_cmd;
    newId.value = data.server?.id || "";
    showAdd.value = false;
    show.value = true;
    load();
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

async function confirmRename() {
  const name = renName.value.trim();
  if (!name) { ElMessage.warning("名称不能为空"); return; }
  renBusy.value = true;
  try {
    await api.patch(`/servers/${renId.value}`, { name });
    renShow.value = false;
    load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重命名失败"));
  } finally {
    renBusy.value = false;
  }
}

async function copy() {
  if (await copyText(cmd.value)) ElMessage.success("已复制");
  else ElMessage.warning("复制失败，请手动选择复制");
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
onMounted(() => { clock = window.setInterval(() => { now.value = Date.now(); }, 1000); });
onUnmounted(() => { window.clearInterval(clock); });
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.click-rows :deep(.el-table__row) { cursor: pointer; }
.nowrap { white-space: nowrap; }
.nm { cursor: pointer; font-weight: 500; }
.nm:hover { color: var(--brand); text-decoration: underline; }
.renbtn { opacity: 0; margin-left: 2px; vertical-align: middle; }
.el-table__row:hover .renbtn { opacity: 1; }
.ip-row { display: inline-flex; align-items: center; gap: 4px; }
.copybtn { opacity: 0; padding: 0 4px; font-size: 14px; }
.el-table__row:hover .copybtn { opacity: 1; }
.tag-outdated { margin-left: 6px; font-size: 11px; }
.filters { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }

/* 批量操作条 */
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
  background: var(--brand-bg);
  border: 1px solid var(--brand);
  border-radius: 10px;
  box-shadow: var(--card-shadow);
}
/* 保持稳定的末尾滚动空间，最后一行也不会被浮动操作栏遮住。 */
.server-table-card { margin-bottom: 100px; }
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

/* 批量弹窗内部样式 */
.batch-share-dialog :deep(.el-dialog__body) {
  padding-top: 8px;
}
.server-tags-box {
  background: var(--hover);
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 14px;
}
.box-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-3);
  margin-bottom: 8px;
}
.tags-wrap {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 120px;
  overflow-y: auto;
}
.srv-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.st-dot-tiny {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
}
.st-dot-tiny.ok { background: var(--ok); }
.st-dot-tiny.bad { background: var(--bad); }
.srv-tag-ip { font-size: 10px; margin-left: 2px; }

.form-row-compact {
  display: flex;
  gap: 16px;
  align-items: flex-start;
}
.compact-item {
  flex: 1;
  margin-bottom: 12px;
}
.ttl-wrap, .uses-wrap {
  display: flex;
  align-items: center;
}
.dialog-foot-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 18px;
}

.batch-result-card {
  background: var(--brand-bg);
  border: 1px solid var(--brand);
  border-radius: 10px;
  padding: 14px 16px;
  margin-bottom: 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.result-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.result-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  font-size: 14px;
  color: var(--brand);
}
.icon-bot { color: var(--brand); }

.copy-main-btn {
  width: 100%;
  font-weight: 600;
  font-size: 14px;
  height: 42px;
  letter-spacing: 0.3px;
  display: flex;
  align-items: center;
  justify-content: center;
  box-shadow: 0 2px 8px rgba(79, 70, 229, 0.25);
}
.result-sub-actions {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  font-size: 12px;
}
.divider-dot { color: var(--ink-3); opacity: 0.5; }

.preview-box {
  margin-top: 4px;
  border-top: 1px dashed var(--border);
  padding-top: 10px;
}
.preview-tabs {
  display: flex;
  gap: 12px;
  margin-bottom: 6px;
  font-size: 12px;
}
.preview-tab {
  cursor: pointer;
  color: var(--ink-3);
  padding-bottom: 2px;
}
.preview-tab.active {
  color: var(--brand);
  font-weight: 600;
  border-bottom: 2px solid var(--brand);
}
.preview-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 11px;
  line-height: 1.5;
  background: var(--surface);
  color: var(--ink);
}

.result-table-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}
.table-title-sm {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.batch-links-table {
  border-radius: 8px;
  overflow: hidden;
  border: 1px solid var(--border);
}

.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }
.truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

@media (max-width: 860px) {
  .filters { display: flex; flex-wrap: wrap; gap: 8px; }
  .batch-bar { left: 14px; right: 14px; bottom: 14px; flex-direction: column; align-items: stretch; gap: 10px; }
  .server-table-card { margin-bottom: 160px; }
  .form-row-compact { flex-direction: column; gap: 0; }
}
</style>
