<template>
  <el-dialog
    :model-value="visible"
    title="批量生成 AI 临时远程链接"
    width="660px"
    class="batch-share-dialog"
    @update:model-value="onVisibleChange"
  >
    <div v-if="batchResults.length === 0">
      <div class="server-tags-box">
        <div class="box-title">目标服务器 ({{ servers.length }} 台):</div>
        <div class="tags-wrap">
          <el-tag
            v-for="s in servers"
            :key="s.id"
            size="small"
            :type="s.status === 'online' ? 'success' : 'danger'"
            effect="light"
            class="srv-tag"
          >
            <span class="st-dot-tiny" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
            {{ s.name || s.hostname || s.id }}
            <span class="srv-tag-ip muted mono">{{ serverAddress(s) }}</span>
          </el-tag>
        </div>
        <el-alert
          v-if="offlineCount > 0"
          :title="`选中的服务器中有 ${offlineCount} 台当前离线，生成后需待 Agent 上线方可执行命令`"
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
        <el-button @click="close">取消</el-button>
        <el-button type="primary" :loading="batchGenerating" @click="generateBatchShare">
          立即生成 {{ servers.length }} 台服务器链接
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
        <el-button link size="small" type="primary" @click="resetResults">重新配置生成</el-button>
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
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import { ElMessage, ElNotification } from "element-plus";
import { Bot, ChevronDown, ChevronUp, Copy } from "lucide-vue-next";
import { copyText, createShareLink, fmtTime, type Server } from "../api";
import { serverAddress } from "../utils/serverAddress";

const props = defineProps<{
  visible: boolean;
  servers: Server[];
  baseUrl?: string;
}>();

const emit = defineEmits<{
  "update:visible": [value: boolean];
}>();

// 站点基址用于展示：接口返回的 exec_url 若为相对路径，则补全为可点击的完整地址。
const siteBaseUrl = computed(() => props.baseUrl || (typeof window !== "undefined" ? window.location.origin : ""));

function fullUrl(url: string): string {
  if (!url) return url;
  if (/^https?:\/\//i.test(url)) return url;
  return `${siteBaseUrl.value.replace(/\/$/, "")}/${url.replace(/^\//, "")}`;
}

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

const batchGenerating = ref(false);
const showBatchPreview = ref(false);
const previewTab = ref<"prompt" | "json">("prompt");
const batchForm = ref({ label: "AI批量运维", ttl: 3600, customTTL: 3600, maxUses: 0 });
const batchResults = ref<BatchShareResult[]>([]);

const offlineCount = computed(() => props.servers.filter(s => s.status !== "online").length);

function close() {
  emit("update:visible", false);
}

function onVisibleChange(value: boolean) {
  if (!value) close();
}

function resetResults() {
  batchResults.value = [];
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
    for (const s of props.servers) {
      try {
        const res = await createShareLink(s.id, {
          label: `${prefix}-${s.name || s.id}`.slice(0, 120),
          ttl_seconds: ttl,
          max_uses: batchForm.value.maxUses || 0,
        });
        list.push({
          serverId: s.id,
          serverName: s.name || s.hostname || s.id,
          serverIp: serverAddress(s) || s.hostname || "",
          status: s.status,
          exec_url: fullUrl(res.exec_url),
          info_url: fullUrl(res.info_url),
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

// 每次打开时回到配置态，避免上一次的链接与预览残留。
watch(
  () => props.visible,
  (open) => {
    if (open) {
      batchResults.value = [];
      showBatchPreview.value = false;
      previewTab.value = "prompt";
    }
  }
);
</script>

<style scoped>
.batch-share-dialog :deep(.el-dialog__body) {
  padding-top: 8px;
}
.server-tags-box {
  background: var(--hover);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  margin-bottom: 14px;
  color: var(--ink-2);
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
  border: 1px solid var(--border);
  border-left: 3px solid var(--brand);
  border-radius: 10px;
  padding: 14px 16px;
  margin-bottom: 14px;
  color: var(--ink);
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
  box-shadow: 0 2px 10px color-mix(in srgb, var(--brand) 28%, transparent);
}
.copy-main-btn:hover { box-shadow: 0 4px 14px color-mix(in srgb, var(--brand) 38%, transparent); }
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
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 10px 12px;
  background: var(--surface);
}
.preview-tabs {
  display: flex;
  gap: 16px;
  margin-bottom: 8px;
  font-size: 12px;
  border-bottom: 1px solid var(--border);
}
.preview-tab {
  cursor: pointer;
  color: var(--ink-3);
  padding: 0 0 5px;
  transition: color .15s;
}
.preview-tab:hover { color: var(--ink-2); }
.preview-tab.active {
  color: var(--brand);
  font-weight: 600;
  border-bottom: 2px solid var(--brand);
  margin-bottom: -1px;
}
.preview-textarea :deep(.el-textarea__inner) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  font-size: 11px;
  line-height: 1.5;
  background: var(--term-bg);
  color: var(--term-fg);
  border-color: var(--border);
  border-radius: 6px;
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
  .form-row-compact { flex-direction: column; gap: 0; }
}
</style>
