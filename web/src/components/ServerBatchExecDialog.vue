<template>
  <el-dialog
    :model-value="visible"
    title="集群批量命令并发执行 (Fleet Batch Exec)"
    width="840px"
    class="batch-exec-dialog"
    :close-on-click-modal="false"
    @update:model-value="onVisibleChange"
  >
    <!-- 头部机器概况 -->
    <div class="exec-head-card">
      <div class="exec-stats">
        <span>目标节点：共 <b>{{ servers.length }}</b> 台</span>
        <el-tag size="small" type="success" style="margin-left: 8px;">
          {{ onlineServers.length }} 台在线可执行
        </el-tag>
        <el-tag v-if="offlineCount > 0" size="small" type="info" style="margin-left: 6px;">
          {{ offlineCount }} 台离线将跳过
        </el-tag>
      </div>
      <div class="exec-server-tags">
        <span
          v-for="s in servers"
          :key="s.id"
          class="server-pill"
          :class="{ online: s.status === 'online', offline: s.status !== 'online' }"
        >
          <span class="pill-dot"></span>
          {{ s.name || s.hostname || s.id }}
        </span>
      </div>
    </div>

    <!-- 脚本配置区域 -->
    <el-form label-position="top" style="margin-top: 14px;">
      <el-form-item>
        <template #label>
          <div style="display:flex; justify-content:space-between; align-items:center; width:100%;">
            <span>常用快捷预置命令</span>
            <div style="display:flex; gap: 8px;">
              <el-button link type="primary" size="small" @click="openSaveBookmarkDialog">
                ⭐ 存为常用脚本
              </el-button>
              <el-button v-if="savedScripts.length" link size="small" @click="manageBookmarksShow = true">
                管理自定义 ({{ savedScripts.length }})
              </el-button>
            </div>
          </div>
        </template>
        <el-select
          v-model="batchExecPreset"
          placeholder="从常用脚本库选择，或在下方直接编写 Bash 命令…"
          clearable
          style="width: 100%"
          @change="onBatchExecPresetChange"
        >
          <el-option-group v-if="savedScripts.length" label="⭐ 我的自定义常用脚本">
            <el-option
              v-for="cs in savedScripts"
              :key="cs.id"
              :label="`⭐ ${cs.name}`"
              :value="cs.script"
            />
          </el-option-group>
          <el-option-group v-for="g in PRESET_SCRIPT_GROUPS" :key="g.label" :label="g.label">
            <el-option v-for="p in g.scripts" :key="p.name" :label="p.name" :value="p.script" />
          </el-option-group>
        </el-select>
      </el-form-item>

      <el-form-item label="Bash 执行脚本 (每台服务器 root 独立并发执行)">
        <el-input
          v-model="batchExecScript"
          type="textarea"
          :rows="4"
          placeholder="请输入需要并发下发的 Shell 脚本，例如：uptime && df -h /"
          class="exec-textarea"
          spellcheck="false"
        />
      </el-form-item>

      <div style="display:flex; justify-content:space-between; align-items:center;">
        <div style="display:flex; align-items:center; gap: 8px;">
          <span class="muted" style="font-size: 13px;">单机等待超时：</span>
          <el-radio-group v-model="batchExecTimeout" size="small">
            <el-radio-button :label="15">15 秒</el-radio-button>
            <el-radio-button :label="30">30 秒</el-radio-button>
          </el-radio-group>
          <span class="muted exec-timeout-note">Agent 单机命令固定 30s 超时（到点强制 kill），等待上限不会更久</span>
        </div>
        <div style="display:flex; gap: 10px;">
          <el-button
            v-if="batchExecRunning"
            type="danger"
            plain
            @click="stopFleetBatchExec()"
          >
            <Square :size="14" style="margin-right: 4px;" />停止等待
          </el-button>
          <el-button
            type="primary"
            :loading="batchExecRunning"
            :disabled="!batchExecScript.trim() || onlineServers.length === 0"
            @click="runFleetBatchExec"
          >
            <Play :size="14" style="margin-right: 4px;" />
            {{ batchExecRunning ? '并发执行中…' : '立即并发下发全部在线节点' }}
          </el-button>
        </div>
      </div>
    </el-form>

    <!-- 执行结果展示与 AI 导出区域 -->
    <div v-if="batchExecResults.length > 0" class="exec-results-wrap">
      <el-divider style="margin: 18px 0 14px;" />

      <!-- 汇总与复制操作栏 -->
      <div class="results-action-bar">
        <div class="results-summary">
          <span class="res-badge ok">成功: {{ batchExecSuccessCount }}</span>
          <span v-if="batchExecFailCount > 0" class="res-badge fail">失败: {{ batchExecFailCount }}</span>
          <span v-if="batchExecTimeoutCount > 0" class="res-badge warn">超时: {{ batchExecTimeoutCount }}</span>
          <span v-if="batchExecCancelledCount > 0" class="res-badge gray">已取消: {{ batchExecCancelledCount }}</span>
          <span v-if="offlineCount > 0" class="res-badge gray">离线跳过: {{ offlineCount }}</span>
        </div>
        <div class="results-copy-btns">
          <el-button
            v-if="batchExecFailCount > 0 || batchExecTimeoutCount > 0"
            type="danger"
            size="small"
            plain
            @click="copyStr(batchExecErrorOnlyGuide)"
          >
            <Bot :size="13" style="margin-right: 4px;" />仅复制报错节点 (AI 精简排障)
          </el-button>
          <el-button type="primary" size="small" @click="copyStr(batchExecMarkdownGuide)">
            <Copy :size="13" style="margin-right: 4px;" />一键复制全部结果 (Markdown / AI 分析)
          </el-button>
          <el-button size="small" @click="copyStr(batchExecJsonGuide)">
            复制 JSON
          </el-button>
        </div>
      </div>

      <!-- 结果状态筛选与快捷展开/折叠栏 -->
      <div class="results-filter-bar">
        <div class="filter-left">
          <span class="filter-label muted">结果筛选：</span>
          <el-radio-group v-model="batchExecFilter" size="small">
            <el-radio-button label="all">全部 ({{ batchExecResults.length }})</el-radio-button>
            <el-radio-button label="error">
              仅看失败与异常 ({{ batchExecFailCount + batchExecTimeoutCount }})
            </el-radio-button>
            <el-radio-button label="cancelled">仅看已取消 ({{ batchExecCancelledCount }})</el-radio-button>
            <el-radio-button label="ok">仅看成功 ({{ batchExecSuccessCount }})</el-radio-button>
          </el-radio-group>
        </div>
        <div class="filter-right">
          <el-button link size="small" @click="setAllExpand(true)">全部展开</el-button>
          <el-divider direction="vertical" />
          <el-button link size="small" @click="setAllExpand(false)">全部折叠</el-button>
        </div>
      </div>

      <!-- 节点执行进度与输出列表 -->
      <div class="nodes-output-list">
        <div
          v-for="r in displayedBatchExecResults"
          :key="r.serverId"
          class="node-output-card"
          :class="r.status"
        >
          <div class="node-output-head" @click="r.expanded = !r.expanded">
            <div class="node-output-left">
              <span class="st-dot" :class="r.status"></span>
              <span class="node-name">{{ r.serverName }}</span>
              <span class="node-ip muted mono">{{ r.serverIp || '—' }}</span>
            </div>
            <div class="node-output-right">
              <span v-if="r.duration != null" class="duration-text mono">{{ (r.duration / 1000).toFixed(1) }}s</span>
              <el-tag size="small" :type="r.status === 'ok' ? 'success' : r.status === 'running' ? 'warning' : r.status === 'pending' ? 'info' : r.status === 'cancelled' ? 'info' : 'danger'">
                {{ STATUS_TEXT[r.status] }}
              </el-tag>
              <component :is="r.expanded ? ChevronUp : ChevronDown" :size="15" class="toggle-icon" />
            </div>
          </div>
          <el-collapse-transition>
            <div v-show="r.expanded" class="node-output-body">
              <pre class="terminal-box">{{ r.output || (r.status === 'running' ? '指令已送达 Agent，正在实时执行中…' : '无标准输出') }}</pre>
            </div>
          </el-collapse-transition>
        </div>
      </div>
    </div>
  </el-dialog>

  <!-- 管理自定义常用脚本弹窗（随组件本地管理，脚本库读写由 useSavedScripts 负责） -->
  <el-dialog v-model="manageBookmarksShow" title="管理自定义常用脚本库" width="560px">
    <div v-if="!savedScripts.length" class="muted" style="text-align: center; padding: 24px 0;">
      暂无自定义常用脚本，可在执行器中输入脚本后点击「⭐ 存为常用脚本」
    </div>
    <el-table v-else :data="savedScripts" size="small" max-height="350px">
      <el-table-column prop="name" label="脚本名称" min-width="140">
        <template #default="{ row }">
          <span style="font-weight: 600;">⭐ {{ row.name }}</span>
        </template>
      </el-table-column>
      <el-table-column prop="script" label="命令内容" min-width="240" show-overflow-tooltip>
        <template #default="{ row }">
          <code class="mono" style="font-size: 11px;">{{ row.script }}</code>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="120" align="center">
        <template #default="{ row }">
          <el-button link type="primary" size="small" @click="useCustomScript(row)">套用</el-button>
          <el-button link type="danger" size="small" @click="deleteCustomScript(row.id)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <template #footer>
      <el-button @click="manageBookmarksShow = false">关闭</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { Bot, ChevronDown, ChevronUp, Copy, Play, Square } from "lucide-vue-next";
import { api, copyText, errMsg, type Server } from "../api";
import { serverAddress } from "../utils/serverAddress";
import { classifyExecResponse } from "../utils/execResult";
import { PRESET_SCRIPT_GROUPS, useSavedScripts, type SavedScript } from "../utils/savedScripts";

const props = defineProps<{
  visible: boolean;
  servers: Server[];
}>();

const emit = defineEmits<{
  "update:visible": [value: boolean];
  "manage-bookmarks": [unsavedCount: number];
}>();

function onVisibleChange(value: boolean) {
  if (!value) {
    // 关闭弹窗即中止本轮批量任务：停止后续派发与轮询，避免标签页后台空转。
    stopFleetBatchExec(true);
    emit("update:visible", false);
  }
}

// ==================== 集群批量并发命令执行 (Fleet Batch Exec) ====================
type BatchNodeStatus = "pending" | "running" | "ok" | "fail" | "timeout" | "offline" | "cancelled";
interface BatchExecNodeResult {
  serverId: string;
  serverName: string;
  serverIp: string;
  status: BatchNodeStatus;
  output: string;
  duration?: number;
  expanded: boolean;
}

const STATUS_TEXT: Record<BatchNodeStatus, string> = {
  pending: "等待下发",
  running: "执行中…",
  ok: "执行成功",
  fail: "报错失败",
  timeout: "等待超时",
  offline: "离线跳过",
  cancelled: "已取消",
};

// 自定义常用脚本（读写 / 默认预置 / 增删均下沉到 utils/savedScripts）
const { items: savedScripts, load: loadSavedScripts, add: addSavedScript, remove: removeSavedScript } = useSavedScripts();
const manageBookmarksShow = ref(false);

async function openSaveBookmarkDialog() {
  const currentScript = batchExecScript.value.trim();
  if (!currentScript) {
    ElMessage.warning("当前脚本内容为空，无法保存");
    return;
  }
  try {
    const { value } = await ElMessageBox.prompt(
      "请输入常用脚本的展示名称（例如：查看 Nginx 错误日志 / 检测磁盘大文件）：",
      "保存为自定义常用脚本",
      {
        confirmButtonText: "保存",
        cancelButtonText: "取消",
        inputPlaceholder: "常用脚本名称",
        inputPattern: /\S+/,
        inputErrorMessage: "脚本名称不能为空",
      }
    );
    const name = value.trim();
    if (!name) return;
    const item = addSavedScript(name, currentScript);
    batchExecPreset.value = item.script;
    ElMessage.success(`已保存常用脚本「${name}」`);
    emit("manage-bookmarks", savedScripts.value.length);
  } catch {
    // cancelled
  }
}

function useCustomScript(row: SavedScript) {
  batchExecPreset.value = row.script;
  batchExecScript.value = row.script;
  manageBookmarksShow.value = false;
  ElMessage.success(`已载入脚本「${row.name}」`);
}

function deleteCustomScript(id: string) {
  if (!removeSavedScript(id)) return;
  emit("manage-bookmarks", savedScripts.value.length);
  ElMessage.success("已删除该常用脚本");
}

const batchExecScript = ref("uname -a && uptime && df -h / && free -m");
const batchExecPreset = ref("");
const batchExecTimeout = ref(30);
const batchExecRunning = ref(false);
const batchExecResults = ref<BatchExecNodeResult[]>([]);
const batchExecFilter = ref<"all" | "error" | "ok" | "cancelled">("all");

const onlineServers = computed(() => props.servers.filter(s => s.status === "online"));
const offlineCount = computed(() => props.servers.filter(s => s.status !== "online").length);

const batchExecSuccessCount = computed(() => batchExecResults.value.filter(r => r.status === "ok").length);
const batchExecFailCount = computed(() => batchExecResults.value.filter(r => r.status === "fail").length);
const batchExecTimeoutCount = computed(() => batchExecResults.value.filter(r => r.status === "timeout").length);
const batchExecCancelledCount = computed(() => batchExecResults.value.filter(r => r.status === "cancelled").length);

const displayedBatchExecResults = computed(() => {
  if (batchExecFilter.value === "error") {
    return batchExecResults.value.filter(r => r.status === "fail" || r.status === "timeout");
  }
  if (batchExecFilter.value === "ok") {
    return batchExecResults.value.filter(r => r.status === "ok");
  }
  if (batchExecFilter.value === "cancelled") {
    return batchExecResults.value.filter(r => r.status === "cancelled");
  }
  return batchExecResults.value;
});

function setAllExpand(expanded: boolean) {
  displayedBatchExecResults.value.forEach(r => {
    r.expanded = expanded;
  });
}

function onBatchExecPresetChange(val: string) {
  if (val) {
    batchExecScript.value = val;
  }
}

// 每轮批量任务一个 AbortController：停止等待 / 关闭弹窗 / 卸载组件都能立刻掐断
// 后续节点派发与在途轮询，未开始节点统一标记「已取消」。
let batchExecAbort: AbortController | null = null;
const batchExecStopping = ref(false);

/** sleep，可被 abort 立即唤醒（避免 abort 后仍空等满一个轮询周期）。 */
function abortableSleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) { resolve(); return; }
    const timer = window.setTimeout(finish, ms);
    function finish() {
      window.clearTimeout(timer);
      signal.removeEventListener("abort", finish);
      resolve();
    }
    signal.addEventListener("abort", finish, { once: true });
  });
}

function cancelPendingNodes(reason = "已手动停止等待，该节点尚未开始执行") {
  for (const node of batchExecResults.value) {
    if (node.status === "pending") {
      node.status = "cancelled";
      node.output = reason;
    }
  }
}

/** 停止当前批量任务；silent 用于关闭弹窗/卸载时的静默清理。 */
function stopFleetBatchExec(silent = false) {
  if (!batchExecAbort && !batchExecRunning.value) {
    cancelPendingNodes();
    return;
  }
  batchExecStopping.value = true;
  batchExecAbort?.abort();
  cancelPendingNodes();
  batchExecRunning.value = false;
  batchExecAbort = null;
  if (!silent) {
    ElMessage.info("已停止等待：未开始的节点标为已取消，已完成的结果保留");
  }
}

async function runFleetBatchExec() {
  const script = batchExecScript.value.trim();
  if (!script) {
    ElMessage.warning("请输入要执行的脚本");
    return;
  }
  const online = onlineServers.value;
  if (!online.length) {
    ElMessage.warning("所选服务器中没有在线节点");
    return;
  }

  // 上一轮若仍在跑，先干净收尾再开新的一轮。
  if (batchExecAbort) stopFleetBatchExec(true);
  const controller = new AbortController();
  batchExecAbort = controller;
  const signal = controller.signal;
  batchExecStopping.value = false;

  batchExecRunning.value = true;
  const list: BatchExecNodeResult[] = props.servers.map(s => {
    const isOnline = s.status === "online";
    return {
      serverId: s.id,
      serverName: s.name || s.hostname || s.id,
      serverIp: serverAddress(s) || s.hostname || "",
      status: isOnline ? "pending" : "offline",
      output: isOnline ? "" : "服务器当前离线，已自动跳过执行",
      expanded: true
    };
  });
  batchExecResults.value = list;

  const timeoutMs = batchExecTimeout.value * 1000;

  await Promise.all(
    list.filter(item => item.status === "pending").map(async (node) => {
      if (signal.aborted) { node.status = "cancelled"; node.output = "已手动停止等待，该节点尚未开始执行"; return; }
      node.status = "running";
      const start = Date.now();
      try {
        const post = await api.post(`/servers/${encodeURIComponent(node.serverId)}/exec`, {
          script,
          confirm: true
        }, { signal });
        if (signal.aborted) {
          node.status = "cancelled";
          node.output = "已手动停止等待（指令已下发，结果不再跟踪）";
          node.duration = Date.now() - start;
          return;
        }
        const trace = post.data?.trace_id as string;
        if (!trace) {
          node.status = "fail";
          node.output = "下发失败：主控未返回 trace_id";
          node.duration = Date.now() - start;
          return;
        }

        while (!signal.aborted) {
          const elapsed = Date.now() - start;
          if (elapsed >= timeoutMs) break;
          await abortableSleep(Math.min(1000, Math.max(0, timeoutMs - elapsed)), signal);
          if (signal.aborted) break;
          try {
            const res = await api.get(`/servers/${encodeURIComponent(node.serverId)}/exec/${encodeURIComponent(trace)}`, { signal });
            // 严格判定：只有 status === "ok" 算成功；202 / pending 继续等；
            // 未知 200 载荷按失败处理并展示原因，绝不再默认当成功。
            const verdict = classifyExecResponse(res.status, res.data);
            if (verdict === null) continue;
            node.status = verdict.ok ? "ok" : "fail";
            node.output = verdict.output;
            node.duration = Date.now() - start;
            return;
          } catch (e: any) {
            if (signal.aborted || e?.code === "ERR_CANCELED" || e?.name === "CanceledError") break;
            const httpStatus = e?.response?.status;
            if (httpStatus === 202) continue;
            const verdict = httpStatus ? classifyExecResponse(httpStatus, e.response?.data) : null;
            if (verdict === null && !httpStatus) {
              // 网络抖断：保留跟踪，继续下一轮轮询直到超时，而不是直接判失败。
              continue;
            }
            node.status = verdict?.ok ? "ok" : "fail";
            node.output = verdict?.output ?? errMsg(e, "轮询回执出错");
            node.duration = Date.now() - start;
            return;
          }
        }

        if (signal.aborted) {
          node.status = "cancelled";
          node.output = "已手动停止等待（指令可能仍在远端运行，结果不再跟踪）";
        } else {
          node.status = "timeout";
          node.output = `等待 ${batchExecTimeout.value}s 未收到 Agent 结果；Agent 侧命令上限 30s，超时会强制 kill，可稍后重试`;
        }
        node.duration = Date.now() - start;
      } catch (err: any) {
        if (signal.aborted || err?.code === "ERR_CANCELED" || err?.name === "CanceledError") {
          node.status = "cancelled";
          node.output = "已手动停止等待，该节点未完成下发";
          node.duration = Date.now() - start;
          return;
        }
        node.status = "fail";
        node.output = errMsg(err, "下发指令失败");
        node.duration = Date.now() - start;
      }
    })
  );

  if (batchExecAbort === controller) batchExecAbort = null;
  batchExecRunning.value = false;
  if (signal.aborted || batchExecStopping.value) {
    batchExecStopping.value = false;
    ElMessage.info(`批量任务已停止：${batchExecSuccessCount.value} 成功, ${batchExecCancelledCount.value} 已取消, 结果已保留`);
    return;
  }
  const failSummary = batchExecFailCount.value + batchExecTimeoutCount.value;
  if (failSummary > 0) {
    ElMessage.warning(`批量执行完成：${batchExecSuccessCount.value} 成功, ${failSummary} 失败/超时`);
  } else {
    ElMessage.success(`批量执行完成：${batchExecSuccessCount.value} 成功`);
  }
}

const batchExecMarkdownGuide = computed(() => {
  if (!batchExecResults.value.length) return "";
  const now = new Date().toLocaleString("zh-CN", { hour12: false });
  const script = batchExecScript.value.trim();
  const total = batchExecResults.value.length;
  const ok = batchExecSuccessCount.value;
  const fail = batchExecFailCount.value;
  const timeout = batchExecTimeoutCount.value;
  const cancelled = batchExecCancelledCount.value;

  const lines = [
    `# 集群批量命令执行报告`,
    `- 执行脚本: \`${script}\``,
    `- 执行时间: ${now}`,
    `- 节点统计: 共 ${total} 台 (成功: ${ok}, 失败: ${fail}, 超时: ${timeout}, 已取消: ${cancelled}, 离线跳过: ${offlineCount.value})`,
    ``,
    `---`,
    ``
  ];

  batchExecResults.value.forEach((r, idx) => {
    const dur = r.duration != null ? ` | 耗时: ${(r.duration / 1000).toFixed(1)}s` : "";
    const stText = STATUS_TEXT[r.status];
    lines.push(`## ${idx + 1}. ${r.serverName} (\`${r.serverIp || '无IP'}\` | ID: \`${r.serverId}\`) [状态: ${stText}${dur}]`);
    lines.push("```bash");
    lines.push(r.output ? r.output.trim() : "(无输出)");
    lines.push("```");
    lines.push("");
  });

  return lines.join("\n");
});

const batchExecErrorOnlyGuide = computed(() => {
  const errNodes = batchExecResults.value.filter(r => r.status === "fail" || r.status === "timeout");
  if (!errNodes.length) {
    return `# 集群批量命令执行报告（全部正常）\n所有节点均执行成功，无报错或超时节点。`;
  }
  const now = new Date().toLocaleString("zh-CN", { hour12: false });
  const script = batchExecScript.value.trim();
  const lines = [
    `# 集群批量命令执行异常分析求助 (仅含报错与超时节点)`,
    `- **执行脚本**: \`${script}\``,
    `- **执行时间**: ${now}`,
    `- **集群整体概况**: 共下发 ${batchExecResults.value.length} 台，其中【${batchExecSuccessCount.value} 台成功】，【${errNodes.length} 台异常】（已自动过滤正常节点日志以节省分析 Token）`,
    ``,
    `---`,
    ``,
    `## 异常节点执行回执与日志明细:`,
    ``
  ];

  errNodes.forEach((r, idx) => {
    const dur = r.duration != null ? ` | 耗时: ${(r.duration / 1000).toFixed(1)}s` : "";
    const stText = r.status === "fail" ? "执行失败 (exit != 0)" : "执行超时";
    lines.push(`### [异常节点 ${idx + 1}] ${r.serverName} (\`${r.serverIp || '无IP'}\` | ID: \`${r.serverId}\`)`);
    lines.push(`- 节点状态: **${stText}**${dur}`);
    lines.push("```bash");
    lines.push(r.output ? r.output.trim() : "(无输出)");
    lines.push("```");
    lines.push("");
  });

  lines.push("---");
  lines.push("## 给 AI 的排障指令:");
  lines.push("请分析上述异常节点在执行该脚本时的失败/超时原因（对比其他成功节点可能存在的环境依赖缺失、系统权限限制、端口占用或网络不通），并针对每一台报错节点给出修复排查的 Bash 命令。");

  return lines.join("\n");
});

const batchExecJsonGuide = computed(() => {
  return JSON.stringify(batchExecResults.value.map(r => ({
    server_id: r.serverId,
    name: r.serverName,
    ip: r.serverIp,
    status: r.status,
    duration_ms: r.duration,
    output: r.output
  })), null, 2);
});

async function copyStr(text: string) {
  if (await copyText(text)) {
    ElMessage.success("已复制到剪贴板");
  } else {
    ElMessage.warning("复制失败，请手动选择复制");
  }
}

// 每次打开时重置执行结果，避免沿用上一次的目标/输出。
watch(
  () => props.visible,
  (open) => {
    if (open) {
      batchExecResults.value = [];
      batchExecFilter.value = "all";
    } else {
      stopFleetBatchExec(true);
    }
  }
);

onMounted(loadSavedScripts);
onUnmounted(() => stopFleetBatchExec(true));
</script>

<style scoped>
.batch-exec-dialog :deep(.el-dialog__body) {
  padding-top: 10px;
}
.exec-head-card {
  background: var(--hover);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 14px;
}
.exec-stats {
  font-size: 13px;
  font-weight: 500;
  display: flex;
  align-items: center;
  margin-bottom: 8px;
}
.exec-server-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 90px;
  overflow-y: auto;
}
.server-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11px;
  padding: 2px 8px;
  border-radius: 4px;
  background: var(--surface);
  border: 1px solid var(--border);
  color: var(--ink-2);
}
.server-pill .pill-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--bad);
}
.server-pill.online .pill-dot {
  background: var(--ok);
}
.exec-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 13px;
  line-height: 1.5;
  background: var(--term-bg);
  color: var(--term-fg);
  border: 1px solid var(--border);
  border-radius: 6px;
}
.exec-textarea :deep(.el-textarea__inner::placeholder) { color: var(--ink-3); }
.exec-textarea :deep(.el-textarea__inner:focus) { box-shadow: 0 0 0 1px var(--brand) inset; }
.results-action-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}
.results-summary {
  display: flex;
  gap: 8px;
  align-items: center;
}
.res-badge {
  font-size: 12px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 999px;
  border: 1px solid transparent;
}
.res-badge.ok { background: var(--ok-bg); color: var(--ok); border-color: color-mix(in srgb, var(--ok) 30%, transparent); }
.res-badge.fail { background: var(--bad-bg); color: var(--bad); border-color: color-mix(in srgb, var(--bad) 30%, transparent); }
.res-badge.warn { background: var(--warn-bg); color: var(--warn); border-color: color-mix(in srgb, var(--warn) 30%, transparent); }
.res-badge.gray { background: var(--hover); color: var(--ink-3); border-color: var(--border); }
.results-copy-btns {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}
.results-filter-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
  padding: 4px 0;
  font-size: 13px;
}
.filter-left {
  display: flex;
  align-items: center;
  gap: 8px;
}
.filter-right {
  display: flex;
  align-items: center;
}

.nodes-output-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 380px;
  overflow-y: auto;
  padding-right: 4px;
}
.node-output-card {
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  overflow: hidden;
  transition: border-color 0.15s, box-shadow 0.15s;
}
.node-output-card:hover { box-shadow: var(--card-shadow-hover); }
.node-output-card.ok { border-left: 3px solid var(--ok); }
.node-output-card.fail { border-left: 3px solid var(--bad); }
.node-output-card.timeout { border-left: 3px solid var(--warn); }
.node-output-card.offline { border-left: 3px solid var(--border); opacity: 0.7; }
.node-output-card.running { border-left: 3px solid var(--brand); }

.node-output-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 8px 12px;
  cursor: pointer;
  background: var(--hover);
  user-select: none;
}
.node-output-left {
  display: flex;
  align-items: center;
  gap: 8px;
}
.node-output-left .st-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--ink-3);
}
.node-output-left .st-dot.offline { background: var(--ink-3); }
.node-output-left .st-dot.ok { background: var(--ok); }
.node-output-left .st-dot.fail { background: var(--bad); }
.node-output-left .st-dot.timeout { background: var(--warn); }
.node-output-left .st-dot.running { background: var(--brand); animation: pulse 1.2s infinite; }
.node-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
}
.node-ip {
  font-size: 12px;
}
.node-output-right {
  display: flex;
  align-items: center;
  gap: 8px;
}
.duration-text {
  font-size: 11px;
  color: var(--ink-3);
}
.toggle-icon {
  color: var(--ink-3);
}
.node-output-body {
  padding: 0;
}
.terminal-box {
  margin: 0;
  padding: 10px 14px;
  background: var(--term-bg);
  color: var(--term-fg);
  border-top: 1px solid var(--border);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 220px;
  overflow-y: auto;
}
@keyframes pulse { 50% { opacity: .35; } }

.mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; }
</style>
