<template>
  <PageHead title="防火墙规则" desc="安全规则与端口放行管理">
    <template #icon><ShieldHalf class="hicon" /></template>
    <template #actions>
      <el-popconfirm title="重载将全量下发规则到 Agent，继续？" @confirm="reload">
        <template #reference><el-button :disabled="!online" :loading="busy">重载下发</el-button></template>
      </el-popconfirm>
    </template>
  </PageHead>
  <ApplyHint ref="hint" kind="firewall" />

  <!-- 顶部实时状态卡 -->
  <div class="card firewall-status" v-loading="statusLoading">
    <div class="status-head">
      <strong>{{ isWindowsMode ? 'Windows Defender 防火墙实时状态' : '主机防火墙实时状态' }}</strong>
      <div class="status-tools">
        <el-tag v-if="live" :type="live.engine === 'none' ? 'info' : 'primary'" effect="dark" size="small">{{ engineLabel }}</el-tag>
        <el-tag v-if="live" :type="live.active ? 'success' : 'danger'" effect="dark" size="small">{{ live.active ? '● 运行中' : '○ 已停止' }}</el-tag>
        <el-button size="small" :disabled="systemBusy || !online" :loading="statusLoading" @click="refreshStatus">
          <el-icon><RefreshCw /></el-icon>&nbsp;刷新状态
        </el-button>
      </div>
    </div>
    <template v-if="live">
      <div class="status-grid">
        <template v-if="isWindowsMode">
          <div class="stat"><span class="muted">配置档</span><strong>{{ windowsProfilesLabel }}</strong></div>
          <div class="stat"><span class="muted">保护端口</span><strong>RDP 3389 / SSH 22</strong></div>
          <div class="stat"><span class="muted">已启用规则</span><strong>{{ live.rules.length }}</strong></div>
          <div class="stat"><span class="muted">入站默认行为</span><strong :class="live.default_in === 'allow' ? 'bad' : 'ok'">{{ policyLabel(live.default_in) }}</strong></div>
          <div class="stat stat-time"><span class="muted">上次检测</span><strong>{{ observedLabel }}</strong></div>
        </template>
        <template v-else>
          <div class="stat"><span class="muted">默认入站</span><strong :class="live.default_in === 'deny' || live.default_in === 'reject' ? 'bad' : 'ok'">{{ policyLabel(live.default_in) }}</strong></div>
          <div class="stat"><span class="muted">默认出站</span><strong :class="live.default_out === 'deny' || live.default_out === 'reject' ? 'bad' : 'ok'">{{ policyLabel(live.default_out) }}</strong></div>
          <div class="stat"><span class="muted">SSH 保护端口</span><strong>{{ live.ssh_ports?.length ? live.ssh_ports.map(p => `SSH: ${p}`).join('，') : '未探测到' }}</strong></div>
          <div class="stat"><span class="muted">实时规则数</span><strong>{{ live.rules.length }}</strong></div>
          <div class="stat stat-time"><span class="muted">上次检测</span><strong>{{ observedLabel }}</strong></div>
        </template>
      </div>
      <div v-if="live.error" class="status-error"><el-alert :title="`巡检提示：${live.error}`" type="warning" :closable="false" show-icon /></div>
      <div v-if="inspectMode === 'fallback'" class="status-error"><el-alert title="旧版 Agent 不支持 inspect 接口，已通过兼容脚本回退探测" type="info" :closable="false" show-icon /></div>
      <div v-if="isWindowsMode" class="status-error">
        <el-alert type="info" :closable="false" show-icon title="Windows 节点通过防火墙结构化规则纳管；系统级启停与默认策略请使用 netsh / Windows Defender 防火墙面板操作。" />
      </div>
      <div class="status-actions">
        <template v-if="canControl && !isWindowsMode">
          <el-button v-if="!live.active" type="success" size="small" :loading="systemBusy" @click="systemAction('start')">启用防火墙</el-button>
          <template v-else>
            <el-button type="danger" plain size="small" :loading="systemBusy" @click="systemAction('stop')">停止防火墙</el-button>
            <el-button size="small" :loading="systemBusy" @click="systemAction('reload')">重载防火墙</el-button>
          </template>
          <el-divider direction="vertical" />
          <el-button size="small" :loading="policyBusy" :disabled="!online" @click="toggleDefaultPolicy">
            切换默认入站策略（当前 {{ policyLabel(live.default_in) }} → {{ live.default_in === 'deny' || live.default_in === 'reject' ? '允许' : '拒绝' }}）
          </el-button>
        </template>
        <el-button v-else-if="isWindowsMode" size="small" disabled>Windows 引擎：仅支持结构化规则增删改与漂移对比</el-button>
        <el-button v-else size="small" disabled>主机不可控（离线或未检测到受支持引擎）</el-button>
      </div>
      <el-collapse class="raw-collapse">
        <el-collapse-item title="查看主机原始巡检输出" name="raw">
          <pre class="firewall-output">{{ live.raw || fallbackOutput || '（无原始输出）' }}</pre>
        </el-collapse-item>
      </el-collapse>
    </template>
    <el-empty v-else-if="!statusLoading" :description="statusError || '暂无实时状态'" />
  </div>

  <!-- 规则表格：面板规则 / 主机实际规则 -->
  <div class="card table-card">
    <div class="status-head">
      <strong>规则管理</strong>
      <div class="table-tools">
        <el-button size="small" :disabled="!unmanagedRules.length || !online" @click="openImport">导入主机规则（{{ unmanagedRules.length }}）</el-button>
        <el-popconfirm title="删除所选规则并全量下发，继续？" :disabled="!selected.length" @confirm="batchAction('delete')">
          <template #reference><el-button size="small" type="danger" plain :disabled="!selected.length" :loading="busy">批量删除（{{ selected.length }}）</el-button></template>
        </el-popconfirm>
        <el-button size="small" :disabled="!selected.length" :loading="busy" @click="batchAction('enable')">批量启用</el-button>
        <el-button size="small" :disabled="!selected.length" :loading="busy" @click="batchAction('disable')">批量停用</el-button>
      </div>
    </div>
    <el-tabs v-model="activeTab">
      <el-tab-pane label="面板规则" name="panel">
        <el-table :data="rows" v-loading="loading" @selection-change="onSelect">
          <el-table-column type="selection" width="42" />
          <el-table-column label="优先级" width="90" align="center">
            <template #default="{ row, $index }">
              <div class="order-cell">
                <el-button link size="small" :disabled="busy || $index === 0" title="上移" @click="moveRule(row, -1)">▲</el-button>
                <span>{{ row.priority ?? $index + 1 }}</span>
                <el-button link size="small" :disabled="busy || $index === rows.length - 1" title="下移" @click="moveRule(row, 1)">▼</el-button>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="protocol" label="协议" width="90">
            <template #default="{ row }">{{ row.protocol === 'icmp' ? 'ICMP' : row.protocol }}</template>
          </el-table-column>
          <el-table-column label="端口" width="120">
            <template #default="{ row }">{{ row.protocol === 'icmp' ? '— (Ping)' : (row.port_start === row.port_end ? row.port_start : `${row.port_start} - ${row.port_end}`) }}</template>
          </el-table-column>
          <el-table-column prop="source" label="来源" min-width="130">
            <template #default="{ row }">{{ row.source || '所有来源 (0.0.0.0/0)' }}</template>
          </el-table-column>
          <el-table-column prop="action" label="动作" width="80">
            <template #default="{ row }">
              <el-tag size="small" :type="row.action === 'allow' ? 'success' : 'danger'">{{ row.action === 'allow' ? '放行' : '拒绝' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="comment" label="备注" min-width="110" />
          <el-table-column label="生效状态" width="130">
            <template #default="{ row }">
              <el-tooltip :content="statusTip(row)" placement="top" :disabled="!statusTip(row)">
                <el-tag size="small" :type="effectStatus(row).type">{{ effectStatus(row).text }}</el-tag>
              </el-tooltip>
            </template>
          </el-table-column>
          <el-table-column label="期望启用" width="90">
            <template #default="{ row }"><el-switch v-model="row.enabled" :disabled="busy" @change="toggle(row)" /></template>
          </el-table-column>
          <el-table-column label="操作" width="130" align="right">
            <template #default="{ row }">
              <el-button link type="primary" size="small" :disabled="busy" @click="openEdit(row)">编辑</el-button>
              <el-button link type="danger" size="small" :disabled="busy" @click="remove(row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>
        <el-empty v-if="!loading && !rows.length" description="暂无面板规则" />
      </el-tab-pane>
      <el-tab-pane :label="`主机实际规则 (${live?.rules.length || 0})`" name="host">
        <div class="host-note">
          <el-alert type="info" :closable="false" show-icon title="以下为主机实时读取的规则；“未纳管”表示主机已有但面板库中不存在，可勾选后一键导入。" />
        </div>
        <el-table :data="live?.rules || []" v-loading="statusLoading" @selection-change="onHostSelect">
          <el-table-column type="selection" width="42" :selectable="hostSelectable" />
          <el-table-column prop="number" label="编号" width="70" />
          <el-table-column prop="action" label="动作" width="90">
            <template #default="{ row }"><el-tag size="small" :type="['allow', 'accept'].includes(row.action) ? 'success' : 'danger'">{{ row.action }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="protocol" label="协议" width="80" />
          <el-table-column prop="port" label="端口" width="110"><template #default="{ row }">{{ row.port || '—' }}</template></el-table-column>
          <el-table-column prop="source" label="来源" min-width="120"><template #default="{ row }">{{ row.source || 'any' }}</template></el-table-column>
          <el-table-column prop="comment" label="备注" min-width="120" />
          <el-table-column label="纳管状态" width="110">
            <template #default="{ row }">
              <el-tag size="small" :type="row.managed || isCovered(row) ? 'success' : 'warning'">{{ row.managed || isCovered(row) ? '已纳管' : '未纳管' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="raw" label="原始规则" min-width="180" show-overflow-tooltip />
        </el-table>
        <el-empty v-if="!statusLoading && !live?.rules.length" description="未读取到主机实时规则" />
        <div class="host-footer">
          <el-button type="primary" size="small" :disabled="!hostSelected.length" :loading="busy" @click="doImport">导入选中规则（{{ hostSelected.length }}）</el-button>
          <span v-if="unmanagedRules.length" class="muted">共 {{ unmanagedRules.length }} 条未纳管规则</span>
        </div>
      </el-tab-pane>
    </el-tabs>
  </div>

  <!-- 编辑规则弹窗 -->
  <el-dialog v-model="editVisible" :title="editForm.id ? '编辑规则' : '添加规则'" width="620px" destroy-on-close>
    <el-form :model="editForm" :rules="editRules" ref="editFormRef" label-width="80px">
      <el-form-item label="协议" prop="protocol">
        <el-select v-model="editForm.protocol" style="width:100%" @change="onEditProtocol">
          <el-option value="tcp" label="TCP" /><el-option value="udp" label="UDP" />
          <el-option value="tcp/udp" label="TCP/UDP" /><el-option value="icmp" label="ICMP (Ping)" />
        </el-select>
      </el-form-item>
      <template v-if="editForm.protocol !== 'icmp'">
        <el-form-item label="起始端口" prop="port_start"><el-input-number v-model="editForm.port_start" :min="1" :max="65535" style="width:100%" /></el-form-item>
        <el-form-item label="结束端口" prop="port_end"><el-input-number v-model="editForm.port_end" :min="1" :max="65535" style="width:100%" /></el-form-item>
      </template>
      <div v-else class="icmp-note">ICMP (Ping) 规则无需端口，下发时自动使用端口 0。</div>
      <el-form-item label="来源" prop="source"><el-input v-model="editForm.source" placeholder="来源 IP/CIDR，空=所有来源" maxlength="64" /></el-form-item>
      <el-form-item label="动作" prop="action">
        <el-select v-model="editForm.action" style="width:100%"><el-option value="allow" label="放行" /><el-option value="deny" label="拒绝" /></el-select>
      </el-form-item>
      <el-form-item label="备注" prop="comment"><el-input v-model="editForm.comment" placeholder="可选备注" maxlength="255" /></el-form-item>
      <el-form-item v-if="editForm.id" label="启用"><el-switch v-model="editForm.enabled" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="editVisible = false">取消</el-button>
      <el-button type="primary" :loading="busy" @click="saveEdit">保存并下发</el-button>
    </template>
  </el-dialog>

  <!-- 添加规则区（含快捷预设） -->
  <div class="card add-card">
    <div class="add-head">
      <strong>添加放行规则</strong>
      <div class="preset-box">
        <span class="muted">常用预设：</span>
        <el-select v-model="selectedPreset" placeholder="快速选择端口模板" clearable size="small" style="width:220px" @change="applyPreset">
          <el-option v-for="p in presets" :key="p.label" :label="p.label" :value="p.label" />
        </el-select>
      </div>
    </div>
    <el-form :inline="true" :model="f" :rules="rules" ref="formRef" class="rule-form">
      <el-form-item prop="protocol">
        <el-select v-model="f.protocol" style="width:120px" @change="onAddProtocol">
          <el-option value="tcp" label="TCP" /><el-option value="udp" label="UDP" />
          <el-option value="tcp/udp" label="TCP/UDP" /><el-option value="icmp" label="ICMP (Ping)" />
        </el-select>
      </el-form-item>
      <template v-if="f.protocol !== 'icmp'">
        <el-form-item prop="port_start"><el-input v-model.number="f.port_start" placeholder="起始端口" style="width:105px" /></el-form-item>
        <el-form-item prop="port_end"><el-input v-model.number="f.port_end" placeholder="结束端口" style="width:105px" /></el-form-item>
      </template>
      <span v-else class="icmp-note">ICMP 无需端口</span>
      <el-form-item prop="source"><el-input v-model="f.source" placeholder="来源 IP/CIDR，空=所有来源" style="width:180px" /></el-form-item>
      <el-form-item prop="action"><el-select v-model="f.action" style="width:100px"><el-option value="allow" label="放行" /><el-option value="deny" label="拒绝" /></el-select></el-form-item>
      <el-form-item><el-input v-model="f.comment" placeholder="备注" style="width:150px" maxlength="60" /></el-form-item>
      <el-form-item><el-button type="primary" :loading="busy" @click="add">添加规则</el-button></el-form-item>
    </el-form>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { RefreshCw, ShieldHalf } from "lucide-vue-next";
import { api, errMsg, type FirewallRule } from "../api";
import type { FirewallInspectResult, FirewallLiveRule } from "../types";
import ApplyHint from "../components/ApplyHint.vue";
import PageHead from "../components/PageHead.vue";
import { useServer } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";
import { createRequestEpoch } from "../utils/requestEpoch";
import { isWindows } from "../utils/nodePlatform";

const route = useRoute();
const { server } = useServer(() => route.params.id as string);
const online = computed(() => server.value?.status === "online");
const sid = () => route.params.id as string;
const epoch = createRequestEpoch();

/* ============ 实时状态：优先 inspect，旧 Agent 回退脚本 ============ */
const live = ref<FirewallInspectResult>();
const statusLoading = ref(false);
const statusError = ref("");
const systemBusy = ref(false);
const policyBusy = ref(false);
const inspectMode = ref<"inspect" | "fallback">("inspect");
const fallbackOutput = ref("");
const canControl = computed(() => online.value && !!live.value && live.value.engine !== "none");

/** Windows 引擎识别：inspect 上报 engine === "windows" 或节点 OS 为 Windows。 */
const isWindowsMode = computed(() => live.value?.engine?.toLowerCase() === "windows" || isWindows(server.value));
/** Windows 巡检若回传配置档（domain/private/public）则展示；无则给出通用提示。 */
const windowsProfilesLabel = computed(() => {
  const raw = (live.value?.raw || "").toLowerCase();
  const hit = ["domain", "private", "public"].filter(p => raw.includes(p));
  if (!hit.length) return "域 / 专用 / 公用";
  const names: Record<string, string> = { domain: "域", private: "专用", public: "公用" };
  return hit.map(p => names[p] || p).join(" / ");
});

const engineLabel = computed(() => {
  if (isWindowsMode.value) return "Windows Defender 防火墙";
  const names: Record<string, string> = { ufw: "UFW", firewalld: "Firewalld", nftables: "nftables", iptables: "iptables", none: "未检测到" };
  return names[live.value?.engine || ""] || live.value?.engine || "未知";
});
const observedLabel = computed(() => {
  const raw = live.value?.observed_at;
  if (!raw) return "未知";
  const d = new Date(raw);
  return isNaN(d.getTime()) ? raw : d.toLocaleString();
});
function policyLabel(v?: string): string {
  if (v === "allow" || v === "accept") return "允许";
  if (v === "deny" || v === "reject" || v === "drop") return "拒绝";
  return v || "未知";
}

// 旧 Agent 回退脚本：输出与 inspect 结构对齐的纯文本，解析为同一 FireallInspectResult。
const fallbackScript = String.raw`export LC_ALL=C
if command -v ufw >/dev/null 2>&1; then
  printf "ENGINE:ufw\n"
  if ufw status verbose 2>&1 | grep -qi '^Status: active'; then printf "ACTIVE:1\n"; else printf "ACTIVE:0\n"; fi
  out=$(ufw status verbose 2>&1)
  printf "DEFAULT_IN:%s\n" "$(printf '%s' "$out" | sed -n 's/^Default:[[:space:]]*\([^[:space:]]*\).*/\1/p' | head -1)"
  printf "DEFAULT_OUT:%s\n" "$(printf '%s' "$out" | sed -n 's/.*Default:[[:space:]]*[^[:space:]]*[[:space:]]*\([^[:space:]]*\).*/\1/p' | head -1)"
  printf "SSH_PORTS:%s\n" "$(ss -tlnp 2>/dev/null | grep -i sshd | sed -n 's/.*:\([0-9][0-9]*\) .*/\1/p' | sort -u | tr '\n' ',')"
  printf "RULES_BEGIN\n%s\nRULES_END\n" "$out"
elif command -v firewall-cmd >/dev/null 2>&1; then
  printf "ENGINE:firewalld\n"
  if firewall-cmd --state 2>/dev/null | grep -qi running; then printf "ACTIVE:1\n"; else printf "ACTIVE:0\n"; fi
  printf "DEFAULT_IN:%s\n" "$(firewall-cmd --get-default-zone 2>/dev/null)"
  printf "DEFAULT_OUT:%s\n" "unknown"
  printf "SSH_PORTS:%s\n" "$(ss -tlnp 2>/dev/null | grep -i sshd | sed -n 's/.*:\([0-9][0-9]*\) .*/\1/p' | sort -u | tr '\n' ',')"
  printf "RULES_BEGIN\n"; firewall-cmd --list-all-zones 2>/dev/null; printf "RULES_END\n"
elif command -v nft >/dev/null 2>&1; then
  printf "ENGINE:nftables\n"
  if systemctl is-active nftables 2>/dev/null | grep -qi active; then printf "ACTIVE:1\n"; else printf "ACTIVE:0\n"; fi
  printf "DEFAULT_IN:unknown\nDEFAULT_OUT:unknown\nSSH_PORTS:\nRULES_BEGIN\n"; nft list ruleset 2>/dev/null; printf "RULES_END\n"
else
  printf "ENGINE:none\nACTIVE:0\nDEFAULT_IN:unknown\nDEFAULT_OUT:unknown\nSSH_PORTS:\nRULES_BEGIN\n未检测到 UFW / Firewalld / NFTables\nRULES_END\n"
fi`;

function parseLiveRules(raw: string, engine: string): FirewallLiveRule[] {
  if (!raw.trim()) return [];
  // ufw 文本行： "22/tcp                     ALLOW IN    Anywhere"
  if (engine === "ufw") {
    return raw.split("\n").map(line => line.trim()).filter(l => /\s(ALLOW|DENY|REJECT|LIMIT)\s+IN\b/i.test(l)).map<FirewallLiveRule | null>((line, i) => {
      const m = /^(\S+)\s+(ALLOW|DENY|REJECT|LIMIT)\s+IN\s+(.+)$/i.exec(line);
      if (!m) return null;
      const portProto = m[1];
      const pm = /^(.*?)\/(\S+)$/.exec(portProto);
      const proto = pm ? pm[2].toLowerCase() : "all";
      const ports = pm ? pm[1] : portProto;
      const port = ports.replace(/(\d+):(\d+)/, "$1:$2");
      return { number: i + 1, action: m[2].toLowerCase() === "limit" ? "limit" : m[2].toLowerCase(), protocol: proto, port: port === "Anywhere" ? "" : port, source: m[3] || "any", raw: line };
    }).filter((r): r is FirewallLiveRule => r !== null);
  }
  // firewalld / nftables 原文行作为规则展示，保留 Raw 便于人工核对。
  return raw.split("\n").map(l => l.trim()).filter(l => l && !/^(RULES_|默认|default)/i.test(l)).slice(0, 200).map((line, i) => ({
    number: i + 1,
    action: /reject|drop|deny/i.test(line) ? "deny" : "allow",
    protocol: /icmp/i.test(line) ? "icmp" : /udp/i.test(line) ? "udp" : /tcp/i.test(line) ? "tcp" : "all",
    port: /\b(\d+(:\d+)?)\b/.exec(line)?.[1] || "",
    source: /\b\d{1,3}(\.\d{1,3}){3}(\/\d+)?\b/.exec(line)?.[0] || "any",
    raw: line,
  }));
}

function parseFallback(text: string): FirewallInspectResult {
  const get = (k: string) => new RegExp(`^${k}:(.*)$`, "m").exec(text)?.[1]?.trim() || "";
  const raw = /RULES_BEGIN\r?\n([\s\S]*?)\r?\n?RULES_END/.exec(text)?.[1]?.trim() || "";
  const engine = get("ENGINE") || "none";
  return {
    engine,
    active: get("ACTIVE") === "1",
    default_in: get("DEFAULT_IN") || "unknown",
    default_out: get("DEFAULT_OUT") || "unknown",
    ssh_ports: get("SSH_PORTS").split(",").map(Number).filter(n => Number.isInteger(n) && n > 0),
    rules: parseLiveRules(raw, engine),
    raw,
    observed_at: new Date().toISOString(),
  };
}

async function refreshStatus() {
  if (!online.value || statusLoading.value) return;
  const serverId = sid();
  const request = epoch.issue();
  statusLoading.value = true;
  statusError.value = "";
  try {
    let result: FirewallInspectResult | undefined;
    try {
      const { data } = await api.get<FirewallInspectResult & { supported?: boolean; fallback_script?: string }>(`/servers/${serverId}/firewall/inspect`);
      if (!epoch.isCurrent(request) || route.params.id !== serverId) return;
      if (data?.supported === true) {
        result = data;
        inspectMode.value = "inspect";
      }
    } catch {
      // inspect 不可用（旧 Master/Agent）：走回退脚本，静默降级。
    }
    if (!result) {
      // Windows 节点不能执行 Linux 回退脚本：旧 Agent 直接提示升级即可。
      if (isWindows(server.value)) {
        statusError.value = "旧版 Agent 不支持 Windows 防火墙巡检，请升级 Agent 后重试";
        return;
      }
      let script = fallbackScript;
      try {
        const { data } = await api.get<{ supported?: boolean; fallback_script?: string; statusScript?: string }>(`/servers/${serverId}/firewall/inspect`);
        if (data?.fallback_script) script = data.fallback_script;
        else if (data?.statusScript) script = data.statusScript;
      } catch { /* 使用内置脚本 */ }
      const r = await runExecAndWait(serverId, script);
      if (!epoch.isCurrent(request) || route.params.id !== serverId) return;
      if (!r.ok) { statusError.value = r.output || "读取防火墙失败"; return; }
      fallbackOutput.value = r.output;
      result = parseFallback(r.output);
      inspectMode.value = "fallback";
    }
    if (epoch.isCurrent(request) && route.params.id === serverId) live.value = result;
  } catch (e: unknown) {
    if (epoch.isCurrent(request)) statusError.value = errMsg(e, "读取防火墙失败");
  } finally {
    if (epoch.isCurrent(request)) statusLoading.value = false;
  }
}

/* ============ 主机控制 ============ */
async function systemAction(action: "start" | "stop" | "reload") {
  const engine = live.value?.engine;
  const serverId = sid();
  if (isWindowsMode.value) {
    ElMessage.warning("Windows 节点请在系统「Windows Defender 防火墙」或 netsh 中启停防火墙");
    return;
  }
  if (!engine || engine === "none" || !canControl.value || systemBusy.value || statusLoading.value) return;
  const label = { start: "启用", stop: "停止", reload: "重载" }[action];
  let msg = `${label}主机防火墙（${engine}）将立即改变网络访问状态，确认继续？`;
  if (action === "stop") msg = `⚠ 高风险：停止防火墙将暴露所有端口，可能导致主机失去防护！确认停止 ${engine} 吗？`;
  try { await ElMessageBox.confirm(msg, `${label}防火墙`, { type: "warning", confirmButtonText: "确认", cancelButtonText: "取消" }); } catch { return; }
  if (route.params.id !== serverId || !online.value) return;
  systemBusy.value = true;
  try {
    const { data } = await api.post<{ script: string }>(`/servers/${serverId}/firewall/system`, { backend: engine, action });
    const r = await runExecAndWait(serverId, data.script);
    if (route.params.id !== serverId) return;
    if (!r.ok) ElMessage.error(r.output || `${label}失败`);
    else ElMessage.success(`${label}命令执行完成，正在回读状态`);
  } catch (e: unknown) { ElMessage.error(errMsg(e, `${label}失败`)); }
  finally { systemBusy.value = false; if (route.params.id === serverId) void refreshStatus(); }
}

async function toggleDefaultPolicy() {
  if (!live.value || policyBusy.value || !online.value) return;
  if (isWindowsMode.value) {
    ElMessage.warning("Windows 节点的默认入站策略请使用 Windows Defender 防火墙高级设置调整");
    return;
  }
  const serverId = sid();
  const deny = live.value.default_in !== "deny" && live.value.default_in !== "reject";
  if (deny) {
    try {
      await ElMessageBox.confirm(
        "将默认入站策略切换为「拒绝」后，未显式放行的端口都会被阻断。面板已自动保护探测到的 SSH 端口"
        + (live.value.ssh_ports?.length ? `（${live.value.ssh_ports.map(p => `SSH: ${p}`).join("，")}）` : "（未探测到 SSH 端口，请确认已添加放行规则）")
        + "。确认继续？",
        "切换默认入站策略", { type: "warning", confirmButtonText: "确认切换", cancelButtonText: "取消" },
      );
    } catch { return; }
  }
  if (route.params.id !== serverId) return;
  policyBusy.value = true;
  try {
    const { data } = await api.put<{ script?: string; pushed?: boolean; push_error?: string }>(`/servers/${serverId}/firewall/policy`, { default_in: deny ? "deny" : "allow" });
    if (data?.script) {
      const r = await runExecAndWait(serverId, data.script);
      if (!r.ok) { ElMessage.error(r.output || "策略切换失败"); return; }
    }
    handleWriteResult(data, `默认入站策略已切换为「${deny ? "拒绝" : "允许"}」`);
    await refreshStatus();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "策略切换失败")); }
  finally { policyBusy.value = false; }
}

/* ============ 面板规则 CRUD / 排序 / 批量 ============ */
const hint = ref<{ load: () => void; pollAfterWrite: () => void } | null>(null);
const formRef = ref<FormInstance>();
const editFormRef = ref<FormInstance>();
const rows = ref<FirewallRule[]>([]);
const loading = ref(false);
const busy = ref(false);
const activeTab = ref("panel");
const selected = ref<FirewallRule[]>([]);
const hostSelected = ref<FirewallLiveRule[]>([]);
const editVisible = ref(false);
const editForm = ref<FirewallRule>({ protocol: "tcp", port_start: 22, port_end: 22, source: "", action: "allow", comment: "", enabled: true });
const f = ref<FirewallRule>({ protocol: "tcp", port_start: 22, port_end: 22, source: "", action: "allow", comment: "", enabled: true });

interface PortPreset { label: string; protocol: string; port_start: number; port_end: number; comment: string }
const presets: PortPreset[] = [
  { label: "SSH (22)", protocol: "tcp", port_start: 22, port_end: 22, comment: "SSH 远程管理" },
  { label: "HTTP (80)", protocol: "tcp", port_start: 80, port_end: 80, comment: "HTTP 网站" },
  { label: "HTTPS (443)", protocol: "tcp", port_start: 443, port_end: 443, comment: "HTTPS 加密网站" },
  { label: "MySQL (3306)", protocol: "tcp", port_start: 3306, port_end: 3306, comment: "MySQL 数据库" },
  { label: "Redis (6379)", protocol: "tcp", port_start: 6379, port_end: 6379, comment: "Redis 缓存" },
  { label: "PostgreSQL (5432)", protocol: "tcp", port_start: 5432, port_end: 5432, comment: "PostgreSQL 数据库" },
  { label: "Docker Registry (5000)", protocol: "tcp", port_start: 5000, port_end: 5000, comment: "Docker 仓库" },
  { label: "DNS (53)", protocol: "tcp/udp", port_start: 53, port_end: 53, comment: "DNS 解析服务" },
  { label: "NTP (123)", protocol: "udp", port_start: 123, port_end: 123, comment: "NTP 时间同步" },
  { label: "允许 Ping (ICMP)", protocol: "icmp", port_start: 0, port_end: 0, comment: "允许 ICMP Ping" },
  { label: "禁止 Ping (ICMP)", protocol: "icmp", port_start: 0, port_end: 0, comment: "禁止 ICMP Ping" },
];
const selectedPreset = ref("");
function applyPreset(label: string) {
  const p = presets.find(x => x.label === label);
  if (!p) return;
  f.value.protocol = p.protocol;
  f.value.port_start = p.port_start;
  f.value.port_end = p.port_end;
  f.value.comment = p.comment;
  f.value.action = label.startsWith("禁止") ? "deny" : "allow";
}
function onAddProtocol() { if (f.value.protocol === "icmp") { f.value.port_start = 0; f.value.port_end = 0; } else if (f.value.port_start === 0) { f.value.port_start = 22; f.value.port_end = 22; } }
function onEditProtocol() { if (editForm.value.protocol === "icmp") { editForm.value.port_start = 0; editForm.value.port_end = 0; } else if (editForm.value.port_start === 0) { editForm.value.port_start = 22; editForm.value.port_end = 22; } }

const portRule = (r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const proto = (r as { protocol?: string })?.protocol ?? f.value.protocol;
  if (proto === "icmp") { cb(); return; }
  const n = v as number;
  if (!Number.isInteger(n) || n < 1 || n > 65535) cb(new Error("端口 1-65535"));
  else cb();
};
const rules = {
  port_start: [{ validator: portRule, trigger: "blur" }],
  port_end: [{ validator: portRule, trigger: "blur" }],
  source: [{ max: 64, message: "来源过长", trigger: "blur" }],
};
const editRules = {
  port_start: [{ validator: portRule, trigger: "blur" }],
  port_end: [{ validator: portRule, trigger: "blur" }],
  source: [{ max: 64, message: "来源过长", trigger: "blur" }],
};
function dangerOf(r: FirewallRule): string {
  if (r.action === "deny" && r.port_start <= 22 && r.port_end >= 22 && r.protocol !== "icmp") return "将拒绝 SSH(22)，可能断连自己，继续？";
  if (r.action === "allow" && ["0.0.0.0/0", "", "any"].includes(r.source) && r.port_start === 1 && r.port_end === 65535) return "将放行全部端口，确认？";
  return "";
}
async function confirmDanger(r: FirewallRule): Promise<boolean> {
  const warn = dangerOf(r);
  if (!warn) return true;
  try { await ElMessageBox.confirm(warn, "高危规则", { type: "warning", confirmButtonText: "确认", cancelButtonText: "取消" }); return true; }
  catch { return false; }
}

/** 统一处理写操作响应：pushed === false 显示警告，否则提示成功。 */
function handleWriteResult(data: { pushed?: boolean; push_error?: string } | undefined, successMsg: string) {
  if (data?.pushed === false) ElMessage.warning(`已保存，但下发失败/节点离线：${data.push_error || "请检查节点状态"}`);
  else ElMessage.success(successMsg);
  pingApply();
  window.setTimeout(() => { if (route.params.id === sid()) void refreshStatus(); }, 1500);
}
function pingApply() { hint.value?.pollAfterWrite(); }

async function load() {
  loading.value = true;
  try {
    const { data } = await api.get(`/servers/${sid()}/firewall/rules`);
    rows.value = (data.items ?? []).map((r: FirewallRule, i: number) => ({ ...r, priority: r.priority ?? i + 1 }));
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}

async function reload() {
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/firewall/reload`);
    handleWriteResult(data, "已提交下发请求，实际状态请刷新确认");
    void load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "下发失败")); }
}

async function toggle(row: FirewallRule) {
  const old = row.enabled;
  busy.value = true;
  try {
    const { data } = await api.put<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/firewall/rules/${row.id}`, row);
    handleWriteResult(data, "已保存，下发结果见上方提示");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
    row.enabled = old;
    void load();
  } finally { busy.value = false; }
}

function openEdit(row: FirewallRule) {
  editForm.value = { ...row };
  editVisible.value = true;
}
async function saveEdit() {
  const ok = await editFormRef.value?.validate().catch(() => false);
  if (!ok) return;
  const payload = { ...editForm.value };
  if (payload.protocol === "icmp") { payload.port_start = 0; payload.port_end = 0; }
  if (payload.port_end < payload.port_start) { ElMessage.warning("结束端口不能小于起始端口"); return; }
  if (!await confirmDanger(payload)) return;
  const serverId = sid();
  busy.value = true;
  try {
    const { data } = payload.id
      ? await api.put<{ pushed?: boolean; push_error?: string }>(`/servers/${serverId}/firewall/rules/${payload.id}`, payload)
      : await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${serverId}/firewall/rules`, payload);
    editVisible.value = false;
    handleWriteResult(data, payload.id ? "规则已更新并下发" : "规则已添加并下发");
    void load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "保存失败")); }
  finally { busy.value = false; }
}

async function add() {
  const serverId = sid();
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  const draft = { ...f.value };
  if (draft.protocol === "icmp") { draft.port_start = 0; draft.port_end = 0; }
  if (draft.port_end < draft.port_start) { ElMessage.warning("结束端口不能小于起始端口"); return; }
  if (!await confirmDanger(draft)) return;
  if (route.params.id !== serverId) { ElMessage.warning("服务器已切换，取消添加防火墙规则"); return; }
  busy.value = true;
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${serverId}/firewall/rules`, draft);
    handleWriteResult(data, "规则已添加并下发");
    selectedPreset.value = "";
    void load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "添加失败")); }
  finally { busy.value = false; }
}

async function remove(row: FirewallRule) {
  const serverId = sid();
  try {
    await ElMessageBox.confirm(`删除 ${row.protocol} ${row.port_start} (${row.action})？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  if (route.params.id !== serverId) return;
  busy.value = true;
  try {
    const { data } = await api.delete<{ pushed?: boolean; push_error?: string }>(`/servers/${serverId}/firewall/rules/${row.id}`);
    handleWriteResult(data, "规则已删除并下发");
    void load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "删除失败")); }
  finally { busy.value = false; }
}

async function batchAction(action: "enable" | "disable" | "delete") {
  const ids = selected.value.map(r => r.id).filter((id): id is number => !!id);
  if (!ids.length) return;
  const serverId = sid();
  busy.value = true;
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string; affected?: number }>(`/servers/${serverId}/firewall/batch`, { ids, action });
    handleWriteResult(data, `批量${action === "delete" ? "删除" : action === "enable" ? "启用" : "停用"} ${data?.affected ?? ids.length} 条规则成功`);
    selected.value = [];
    void load();
  } catch (e: unknown) { ElMessage.error(errMsg(e, "批量操作失败")); }
  finally { busy.value = false; }
}

async function moveRule(row: FirewallRule, dir: -1 | 1) {
  const idx = rows.value.findIndex(r => r.id === row.id);
  const target = idx + dir;
  if (idx < 0 || target < 0 || target >= rows.value.length) return;
  const next = rows.value.slice();
  [next[idx], next[target]] = [next[target], next[idx]];
  next.forEach((r, i) => { r.priority = i + 1; });
  rows.value = next;
  busy.value = true;
  try {
    const ids = next.map(r => r.id).filter((id): id is number => !!id);
    const { data } = await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/firewall/reorder`, { ids });
    handleWriteResult(data, "优先级已调整并下发");
  } catch (e: unknown) { ElMessage.error(errMsg(e, "排序失败")); void load(); }
  finally { busy.value = false; }
}

/* ============ 规则漂移对比 ============ */
function portTokens(port?: string): string[] {
  if (!port) return [];
  return String(port).split(/[,\s]+/).filter(Boolean).map(p => p.trim().toLowerCase());
}
function isCovered(lr: FirewallLiveRule): boolean {
  const ipv4 = (ip: string) => /^\d+\.\d+\.\d+\.\d+$/.test(ip) || /^\d+\.\d+\.\d+\.\d+\/\d+$/.test(ip);
  const normProto = (p: string) => ({ accept: "allow", reject: "deny", drop: "deny", limit: "allow" } as Record<string, string>)[p] || p;
  return rows.value.some(r => {
    if (normProto(r.action) !== normProto(lr.action || "")) return false;
    const rp = r.protocol === "tcp/udp" ? ["tcp", "udp"] : [r.protocol];
    if (!rp.includes((lr.protocol || "").toLowerCase()) && (lr.protocol || "").toLowerCase() !== "all" && r.protocol !== "icmp") return false;
    const src = r.source || "0.0.0.0/0";
    if (lr.source && !["any", "0.0.0.0/0", "::/0"].includes(lr.source.toLowerCase()) && src !== lr.source && !(ipv4(lr.source) && ["any", "0.0.0.0/0"].includes(src))) return false;
    if (lr.protocol === "icmp" || r.protocol === "icmp") return true;
    const tokens = portTokens(lr.port);
    if (!tokens.length) return false;
    return tokens.some(t => {
      const range = /^(\d+):(\d+)$/.exec(t);
      if (range) return Number(range[1]) <= r.port_end && Number(range[2]) >= r.port_start;
      const n = Number(t);
      return Number.isInteger(n) && n >= r.port_start && n <= r.port_end;
    });
  });
}
function effectStatus(row: FirewallRule): { text: string; type: "success" | "warning" | "info" } {
  if (!row.enabled) return { text: "已禁用", type: "info" };
  if (!live.value || live.value.engine === "none") return { text: "待生效", type: "warning" };
  if (!live.value.rules.some(lr => isCovered(lr))) return { text: "待生效/漂移", type: "warning" };
  return { text: "已同步", type: "success" };
}
function statusTip(row: FirewallRule): string {
  const s = effectStatus(row);
  if (s.text === "已同步") return "主机实时规则中发现与此面板规则匹配的条目";
  if (s.text === "已禁用") return "面板规则已禁用，期望不会下发";
  return "主机实时规则中未发现匹配条目：可能尚未下发、节点离线，或主机规则被改动（漂移）";
}
const unmanagedRules = computed(() => (live.value?.rules || []).filter(r => !r.managed && !isCovered(r)));
function onSelect(rows: FirewallRule[]) { selected.value = rows; }
function onHostSelect(rows: FirewallLiveRule[]) { hostSelected.value = rows; }
function hostSelectable(row: FirewallLiveRule) { return !row.managed && !isCovered(row); }
function openImport() {
  activeTab.value = "host";
  ElMessage.info("已切换到主机实际规则，请勾选未纳管规则后导入");
}
function liveToRule(lr: FirewallLiveRule): FirewallRule | null {
  let start = 0, end = 0;
  const t = portTokens(lr.port)[0] || "";
  const range = /^(\d+):(\d+)$/.exec(t);
  if (range) { start = Number(range[1]); end = Number(range[2]); }
  else if (t) { start = Number(t); end = Number(t); }
  let action = (lr.action || "").toLowerCase();
  if (action === "accept" || action === "limit") action = "allow";
  if (!["allow", "deny"].includes(action)) return null;
  let protocol = (lr.protocol || "tcp").toLowerCase();
  if (!["tcp", "udp", "tcp/udp", "icmp"].includes(protocol)) protocol = "tcp";
  if (protocol === "icmp") { start = 0; end = 0; }
  if (protocol !== "icmp" && (!Number.isInteger(start) || start < 1 || start > 65535 || end < start || end > 65535)) return null;
  return {
    protocol, port_start: start, port_end: end,
    source: lr.source && !["any", "0.0.0.0/0"].includes(lr.source.toLowerCase()) ? lr.source : "",
    action, comment: lr.comment || lr.raw || "", enabled: true,
  };
}
async function doImport() {
  const serverId = sid();
  const payload = hostSelected.value.filter(r => !r.managed && !isCovered(r)).map(liveToRule).filter((r): r is FirewallRule => !!r);
  if (!payload.length) { ElMessage.warning("没有可导入的有效规则"); return; }
  busy.value = true;
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string; imported?: number; skipped?: number }>(`/servers/${serverId}/firewall/import`, { rules: payload });
    if (data?.pushed === false) ElMessage.warning(`规则已导入面板库，但下发失败/节点离线：${data.push_error || "请检查节点状态"}`);
    else ElMessage.success(`成功导入 ${data?.imported ?? payload.length} 条规则${data?.skipped ? `，跳过 ${data.skipped} 条重复/无效规则` : ""}`);
    hostSelected.value = [];
    pingApply();
    void load();
    window.setTimeout(() => { if (route.params.id === serverId) void refreshStatus(); }, 1500);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "导入失败")); }
  finally { busy.value = false; }
}

watch([() => route.params.id, online], ([id, value], [previousId]) => {
  if (id !== previousId) {
    epoch.invalidate();
    live.value = undefined;
    statusError.value = "";
    statusLoading.value = false;
    rows.value = [];
    selected.value = [];
    hostSelected.value = [];
  }
  if (value) { void refreshStatus(); void load(); }
}, { immediate: true });
onMounted(() => { if (online.value) void load(); });
onUnmounted(() => epoch.invalidate());
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.firewall-status { margin-bottom: 16px; padding: 16px; }
.status-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; margin-bottom: 12px; }
.status-tools, .table-tools { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.status-grid { display: flex; flex-wrap: wrap; gap: 12px 24px; padding: 8px 0 14px; }
.stat { display: flex; flex-direction: column; gap: 4px; min-width: 96px; }
.stat strong { font-size: 14px; color: var(--ink); }
.stat strong.ok { color: var(--ok); }
.stat strong.bad { color: var(--bad); }
.stat-time { margin-left: auto; }
.status-error { margin: 8px 0; }
.status-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin: 10px 0; }
.raw-collapse { margin-top: 8px; }
.firewall-output { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 360px; overflow: auto; font: 12px/1.55 monospace; padding: 12px; background: var(--hover); border-radius: 8px; }
.table-card { margin-bottom: 20px; }
.order-cell { display: flex; align-items: center; justify-content: center; gap: 2px; }
.host-note { margin-bottom: 12px; }
.host-footer { display: flex; align-items: center; gap: 12px; margin-top: 12px; }
.icmp-note { color: var(--muted); font-size: 12px; padding: 6px 0; }
.add-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; flex-wrap: wrap; gap: 10px; }
.add-head strong { font-size: 14px; color: var(--ink); }
.preset-box { display: flex; align-items: center; gap: 8px; }
.rule-form { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; }
.rule-form :deep(.el-form-item) { margin-bottom: 12px; margin-right: 12px; }
.muted { color: var(--muted); }
</style>
