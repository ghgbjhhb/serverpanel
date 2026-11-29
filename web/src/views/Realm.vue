<template>
  <PageHead title="端口转发">
    <template #icon><ArrowLeftRight class="hicon" /></template>
    <template #actions>
      <el-button type="primary" @click="openAdd">＋ 新增转发</el-button>
      <el-button :loading="instBusy" @click="installRealm">安装 realm</el-button>
      <el-button v-if="installing" @click="showProgress">安装进度</el-button>
    </template>
  </PageHead>
  <ApplyHint ref="hint" kind="realm" />

  <!-- 顶部实时运行状态卡 -->
  <div class="card status-card" v-loading="statusBusy">
    <div class="status-head">
      <div class="status-title">
        <span class="dot" :class="'s-' + status.state"></span>
        <strong>realm 运行状态</strong>
        <el-tag size="small" :type="statusTagType">{{ statusText }}</el-tag>
        <span class="muted">最后刷新：{{ status.refreshedAt || "—" }}</span>
      </div>
      <el-button size="small" :loading="statusBusy" @click="refreshStatus">刷新状态</el-button>
    </div>
    <div class="status-grid">
      <div class="status-item"><span class="k">安装状态</span><span class="v">{{ installed ? "已安装" : "未安装" }}</span></div>
      <div class="status-item"><span class="k">版本号</span><span class="v mono">{{ status.version || "—" }}</span></div>
      <div class="status-item"><span class="k">进程 PID</span><span class="v mono">{{ status.mainPid || "—" }}</span></div>
      <div class="status-item"><span class="k">监听端口</span><span class="v mono">{{ status.ports.length ? status.ports.join(", ") : "—" }}</span></div>
    </div>
    <div class="status-actions">
      <template v-if="installed">
        <el-button size="small" type="success" :disabled="svcBusy !== ''" :loading="svcBusy === 'start'" @click="serviceAction('start')">启动</el-button>
        <el-button size="small" type="warning" :disabled="svcBusy !== ''" :loading="svcBusy === 'restart'" @click="serviceAction('restart')">重启</el-button>
        <el-button size="small" type="danger" :disabled="svcBusy !== ''" :loading="svcBusy === 'stop'" @click="serviceAction('stop')">停止</el-button>
        <el-dropdown trigger="click">
          <el-button size="small">更多 ▾</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item @click="logVisible = !logVisible">{{ logVisible ? "收起日志" : "查看日志" }}</el-dropdown-item>
              <el-dropdown-item divided @click="openReinstall">重装 realm</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </template>
      <template v-else>
        <el-button :loading="instBusy" @click="installRealm">安装 realm</el-button>
      </template>
    </div>
    <div v-if="installed && logVisible" class="log-box">
      <div class="log-head"><span>最近 20 行日志</span><el-button link type="primary" size="small" @click="refreshStatus">刷新</el-button></div>
      <pre>{{ status.logs || "(暂无日志)" }}</pre>
    </div>
  </div>

  <div class="card">
    <div class="table-toolbar">
      <div class="toolbar-left">
        <span class="muted">共 {{ rows.length }} 条规则</span>
        <template v-if="selected.length">
          <span class="muted">已选 {{ selected.length }} 条</span>
          <el-button size="small" :disabled="busy" @click="batch('enable')">批量启用</el-button>
          <el-button size="small" :disabled="busy" @click="batch('disable')">批量禁用</el-button>
          <el-button size="small" type="danger" :disabled="busy" @click="batch('delete')">批量删除</el-button>
        </template>
      </div>
      <div class="toolbar-right">
        <el-button size="small" @click="openExport">导出 JSON</el-button>
        <el-button size="small" @click="openImport">导入 JSON</el-button>
      </div>
    </div>
    <el-table :data="rows" v-loading="loading" @selection-change="onSelect">
      <el-table-column type="selection" width="42" />
      <el-table-column prop="name" label="名称" min-width="130" />
      <el-table-column prop="remark" label="备注" min-width="130">
        <template #default="{ row }"><span class="muted">{{ row.remark || "—" }}</span></template>
      </el-table-column>
      <el-table-column prop="protocol" label="协议" width="80">
        <template #default="{ row }"><el-tag size="small" type="info">{{ row.protocol }}</el-tag></template>
      </el-table-column>
      <el-table-column prop="listen_addr" label="本地监听" min-width="200">
        <template #default="{ row }">
          <div class="listen-cell">
            <span>{{ row.listen_addr }}</span>
            <template v-if="portAllowed(row.listen_addr) === true">
              <el-tag size="small" type="success" effect="plain">已放行</el-tag>
            </template>
            <template v-else-if="portAllowed(row.listen_addr) === false">
              <el-tooltip content="该端口未在防火墙放行规则中，外部可能无法访问" placement="top">
                <el-tag size="small" type="warning" effect="plain">未放行</el-tag>
              </el-tooltip>
              <el-button link type="primary" size="small" :loading="fwBusyPort === portOf(row.listen_addr)" :disabled="busy || !!fwBusyPort" @click="allowPort(row)">放行端口</el-button>
            </template>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="remote_addr" label="目标转发地址" min-width="150" />
      <el-table-column label="连通性" width="150">
        <template #default="{ row }">
          <span v-if="testBusyId === row.id" class="muted">拨测中…</span>
          <template v-else-if="testResults[row.id ?? 0]">
            <el-tag v-if="testResults[row.id ?? 0].ok" size="small" type="success" effect="dark">✓ {{ testResults[row.id ?? 0].latency }}</el-tag>
            <el-tooltip v-else :content="testResults[row.id ?? 0].error" placement="top">
              <el-tag size="small" type="danger" effect="dark">✗ {{ testResults[row.id ?? 0].error }}</el-tag>
            </el-tooltip>
          </template>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="启用" width="75">
        <template #default="{ row }"><el-switch v-model="row.enabled" :disabled="busy" @change="toggle(row)" /></template>
      </el-table-column>
      <el-table-column label="操作" width="190" align="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :disabled="busy || !!testBusyId" :loading="testBusyId === row.id" @click="testRule(row)">拨测</el-button>
          <el-button link type="primary" size="small" :disabled="busy" @click="openEdit(row)">编辑</el-button>
          <el-button link type="danger" size="small" :disabled="busy" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无转发规则" />
  </div>

  <el-dialog v-model="show" :title="ed.id ? '编辑转发' : '新增转发'" width="460px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="70px">
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" placeholder="如：转发数据库" /></el-form-item>
      <el-form-item label="备注" prop="remark"><el-input v-model="ed.remark" maxlength="255" placeholder="可选，仅用于展示" /></el-form-item>
      <el-form-item label="监听" prop="listen_addr"><el-input v-model="ed.listen_addr" placeholder="0.0.0.0:10000 或 [::]:80" /></el-form-item>
      <el-form-item label="目标" prop="remote_addr"><el-input v-model="ed.remote_addr" placeholder="1.1.1.1:20000 或 [::1]:8080" /></el-form-item>
      <el-form-item label="协议"><el-select v-model="ed.protocol"><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="启用"><el-switch v-model="ed.enabled" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="show = false">取消</el-button>
      <el-button type="primary" :loading="busy" @click="save">保存并下发</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="exportShow" title="导出规则 JSON" width="620px">
    <p class="muted">以下为该机器的全部转发规则，可复制保存：</p>
    <el-input v-model="exportText" type="textarea" :rows="14" readonly />
    <template #footer>
      <el-button @click="exportShow = false">关闭</el-button>
      <el-button type="primary" @click="copyExport">复制</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="importShow" title="导入规则 JSON" width="620px">
    <p class="muted">粘贴形如 <code>{"rules":[...]}</code> 的 JSON；校验失败或监听冲突的条目将被跳过。</p>
    <el-input v-model="importText" type="textarea" :rows="14" placeholder='{"rules":[{"name":"demo","listen_addr":"0.0.0.0:10000","remote_addr":"1.1.1.1:20000","protocol":"tcp","enabled":true,"remark":"备注"}]}' />
    <template #footer>
      <el-button @click="importShow = false">取消</el-button>
      <el-button type="primary" :loading="busy" @click="doImport">导入</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="logShow" title="realm 安装进度" width="560px">
    <p class="muted">安装日志</p>
    <el-input v-model="logText" type="textarea" :rows="12" readonly />
    <template #footer><el-button :loading="logBusy" @click="showProgress">刷新</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { ArrowLeftRight } from "lucide-vue-next";
import { api, errMsg, type RealmRule } from "../api";
import PageHead from "../components/PageHead.vue";
import ApplyHint from "../components/ApplyHint.vue";
import { REALM_INSTALL_SCRIPT, REALM_LOG, runExecAndWait, tailInstallLog } from "../utils/installScripts";

// 后端 Rule 含 remark，前端类型尚无该字段，这里做本地扩展避免 TS 报错。
type Rule = RealmRule & { remark?: string };
type StatusState = "active" | "inactive" | "failed" | "not_installed";
type StatusInfo = {
  state: StatusState;
  installed: boolean;
  version: string;
  mainPid: string;
  ports: string[];
  logs: string;
  refreshedAt: string;
};
// 防火墙页面期望规则（与 types.ts FirewallRule 对齐，此处仅用所需字段）。
type FwRule = { port_start: number; port_end: number; protocol: string; source: string; action: string; enabled: boolean };
// 单条规则的拨测结果：成功展示延迟文本，失败展示原因。
type TestResult = { ok: boolean; latency: string; error: string };

const route = useRoute();
const hint = ref<{ pollAfterWrite: () => void } | null>(null);
const formRef = ref<FormInstance>();
const rows = ref<Rule[]>([]);
const selected = ref<Rule[]>([]);
const loading = ref(false);
const busy = ref(false);
const show = ref(false);
const ed = ref<Rule>({ name: "", remark: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true });

// ------- 防火墙联动检测 -------
// null 表示尚未加载/加载失败（此时不做放行判断，避免误报）；数组为已拉取的期望规则。
const fwRules = ref<FwRule[] | null>(null);
const fwBusyPort = ref<number | "">("");

/** 从 host:port 或 [IPv6]:port 中解析端口，解析失败返回 0。 */
function portOf(addr: string): number {
  const m = /:(\d+)$/.exec(String(addr ?? "").trim());
  if (!m) return 0;
  const p = Number(m[1]);
  return Number.isInteger(p) && p >= 1 && p <= 65535 ? p : 0;
}

/** 静默拉取该机防火墙期望规则；失败忽略（旧 Master/Agent 可能无此接口）。 */
async function loadFirewallRules() {
  const serverId = sid();
  try {
    const { data } = await api.get(`/servers/${serverId}/firewall/rules`);
    if (sid() !== serverId) return;
    fwRules.value = (data?.items ?? []) as FwRule[];
  } catch {
    fwRules.value = null;
  }
}

/**
 * 判断某监听端口是否已被“已启用的 allow 规则”覆盖。
 * 返回 true=已放行，false=未放行，null=防火墙规则未知（不展示标签）。
 */
function portAllowed(addr: string): boolean | null {
  if (!fwRules.value) return null;
  const port = portOf(addr);
  if (!port) return null;
  return fwRules.value.some(r =>
    r.enabled === true && String(r.action).toLowerCase() === "allow" &&
    (r.protocol === "all" || r.protocol === "tcp/udp" || r.protocol === (addr.startsWith("[") ? "tcp6" : "tcp") ||
      (!addr.startsWith("[") && r.protocol === "tcp")) &&
    Number(r.port_start) <= port && Number(r.port_end) >= port
  );
}

/** 一键为监听端口添加防火墙放行规则。 */
async function allowPort(row: Rule) {
  const port = portOf(row.listen_addr);
  if (!port) { ElMessage.warning("无法解析监听端口，请检查监听地址格式"); return; }
  const serverId = sid();
  fwBusyPort.value = port;
  try {
    await api.post(`/servers/${serverId}/firewall/rules`, {
      protocol: row.protocol || "tcp",
      port_start: port,
      port_end: port,
      source: "0.0.0.0/0",
      action: "allow",
      comment: "realm: " + row.name
    });
    ElMessage.success(`已添加端口 ${port} 的放行规则`);
    await loadFirewallRules();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "放行端口失败"));
  } finally {
    fwBusyPort.value = "";
  }
}

// ------- 目标连通性一键拨测 -------
const testResults = ref<Record<number, TestResult>>({});
const testBusyId = ref<number | "">("");

/** 拨测单条转发目标；兼容旧 Agent 返回 supported:false 的友好提示。 */
async function testRule(row: Rule) {
  if (!row.id) { ElMessage.warning("请先保存规则后再拨测"); return; }
  const serverId = sid();
  testBusyId.value = row.id;
  try {
    const { data } = await api.post<{
      ok?: boolean; supported?: boolean; latency_ms?: number;
      error?: string; message?: string;
    }>(`/servers/${serverId}/realm/test`, { rule_id: row.id });
    if (sid() !== serverId) return;
    if (data?.supported === false) {
      ElMessage.warning("当前 Agent 不支持连通性拨测，请升级到 0.8.9+ 后重试");
      return;
    }
    const ok = data?.ok === true;
    const latency = typeof data?.latency_ms === "number" ? `${data.latency_ms.toFixed(1)}ms` : "连通";
    testResults.value = {
      ...testResults.value,
      [row.id]: ok
        ? { ok: true, latency, error: "" }
        : { ok: false, latency: "", error: data?.error || data?.message || "拨测失败" }
    };
  } catch (e: unknown) {
    const msg = errMsg(e, "拨测失败");
    testResults.value = { ...testResults.value, [row.id]: { ok: false, latency: "", error: msg } };
    ElMessage.error(msg);
  } finally {
    testBusyId.value = "";
  }
}

// 放宽监听/目标校验：IPv4:port、域名:port、[IPv6]:port。
// 与后端 checkAddr 对齐：禁止空白/引号/控制字符，端口严格 1-65535。
const addrRule = (_r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const s = String(v ?? "");
  if (/[\s"'\\]/.test(s) || /[\x00-\x20\x7f]/.test(s)) { cb(new Error("地址不能包含空白或非法字符")); return; }
  let host: string;
  let port: string;
  if (s.startsWith("[")) {
    const m = /^\[([0-9A-Fa-f:.]+)\]:(\d+)$/.exec(s);
    if (!m || !m[1].includes(":")) { cb(new Error("IPv6 格式应为 [::1]:8080")); return; }
    host = m[1]; port = m[2];
    // 用 URL 解析辅助校验 IPv6 合法性。
    try { new URL(`http://[${host}]:${port}/`); } catch { cb(new Error("IPv6 地址不合法")); return; }
  } else {
    const m = /^([A-Za-z0-9][A-Za-z0-9.-]*):(\d+)$/.exec(s);
    if (!m) { cb(new Error("格式 host:port，IPv6 请用 [::1]:8080")); return; }
    host = m[1]; port = m[2];
    if (host.length > 253) { cb(new Error("域名过长")); return; }
  }
  const p = Number(port);
  if (!Number.isInteger(p) || p < 1 || p > 65535) { cb(new Error("端口 1-65535")); return; }
  void host;
  cb();
};
const rules = {
  name: [{ required: true, message: "名称必填", trigger: "blur" }, { max: 60, message: "名称过长", trigger: "blur" }],
  listen_addr: [{ required: true, message: "监听必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }],
  remote_addr: [{ required: true, message: "目标必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }]
};

const sid = () => route.params.id as string;
function pingApply() { hint.value?.pollAfterWrite(); }
function finishWrite() { void load(); pingApply(); void refreshStatus(); }

async function load() {
  loading.value = true;
  try {
    const { data } = await api.get(`/servers/${sid()}/realm/rules`);
    rows.value = data.items ?? [];
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}

/** 409 监听端口冲突的清晰提示。 */
function notifyWriteError(e: unknown, fallback: string) {
  const status = (e as { response?: { status?: number } })?.response?.status;
  if (status === 409) {
    ElMessage.error("监听端口已被占用：该机器上已有规则使用相同 listen_addr，请更换监听地址后重试");
  } else {
    ElMessage.error(errMsg(e, fallback));
  }
}

function onSelect(items: Rule[]) { selected.value = items; }

function openAdd() { ed.value = { name: "", remark: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true }; show.value = true; }
function openEdit(r: Rule) { ed.value = { ...r }; show.value = true; }
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (ed.value.listen_addr === ed.value.remote_addr) { ElMessage.warning("监听与目标不能相同"); return; }
  busy.value = true;
  try {
    const pushInfo = ed.value.id
      ? (await api.put<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/realm/rules/${ed.value.id}`, ed.value)).data
      : (await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/realm/rules`, ed.value)).data;
    if (pushInfo?.pushed === false) {
      ElMessage.warning(`规则已保存，但下发失败/节点离线：${pushInfo.push_error || "请检查节点状态"}`);
    } else {
      ElMessage.success("已下发");
    }
    show.value = false; finishWrite();
  } catch (e: unknown) {
    notifyWriteError(e, "保存失败");
  } finally {
    busy.value = false;
  }
}
async function toggle(r: Rule) {
  busy.value = true;
  try {
    const { data: info } = await api.put<{ pushed?: boolean; push_error?: string }>(`/servers/${sid()}/realm/rules/${r.id}`, r);
    ElMessage.success(info?.pushed === false ? `规则已保存，但下发失败/节点离线：${info.push_error || "请检查节点状态"}` : "已保存，下发结果见上方提示");
    finishWrite();
  }
  catch (e: unknown) {
    notifyWriteError(e, "保存失败");
    void load();
  }
  finally { busy.value = false; }
}
async function remove(r: RealmRule) {
  const serverId = sid();
  try {
    await ElMessageBox.confirm(`删除转发 ${r.name}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) { ElMessage.warning("服务器已切换，取消删除转发"); return; }
  busy.value = true;
  try {
    await api.delete(`/servers/${serverId}/realm/rules/${r.id}`);
    ElMessage.success("已删除"); finishWrite();
  } catch (e: unknown) {
    notifyWriteError(e, "删除失败");
  } finally { busy.value = false; }
}

// 批量启用/禁用/删除
async function batch(action: "enable" | "disable" | "delete") {
  const serverId = sid();
  const ids = selected.value.map(r => r.id).filter((id): id is number => !!id);
  if (!ids.length) { ElMessage.warning("请先选择规则"); return; }
  const label = { enable: "启用", disable: "禁用", delete: "删除" }[action];
  try {
    await ElMessageBox.confirm(`确定要批量${label}选中的 ${ids.length} 条规则？`, `批量${label}`, {
      type: action === "delete" ? "error" : "warning", confirmButtonText: label, cancelButtonText: "取消"
    });
  } catch { return; }
  if (sid() !== serverId) { ElMessage.warning("服务器已切换，取消操作"); return; }
  busy.value = true;
  try {
    const { data: info } = await api.post<{ affected?: number; pushed?: boolean; push_error?: string }>(`/servers/${serverId}/realm/batch`, { action, ids });
    if (info?.pushed === false) ElMessage.warning(`已${label}，但下发失败：${info.push_error || "请检查节点状态"}`);
    else ElMessage.success(`已${label} ${info?.affected ?? ids.length} 条规则`);
    selected.value = []; finishWrite();
  } catch (e: unknown) {
    notifyWriteError(e, `批量${label}失败`);
  } finally { busy.value = false; }
}

// 导出 / 导入 JSON
const exportShow = ref(false);
const exportText = ref("");
const importShow = ref(false);
const importText = ref("");
async function openExport() {
  try {
    const { data } = await api.get(`/servers/${sid()}/realm/export`);
    exportText.value = JSON.stringify({ rules: data.rules ?? [] }, null, 2);
    exportShow.value = true;
  } catch (e: unknown) { ElMessage.error(errMsg(e, "导出失败")); }
}
async function copyExport() {
  try { await navigator.clipboard.writeText(exportText.value); ElMessage.success("已复制"); }
  catch { ElMessage.warning("复制失败，请手动选择文本复制"); }
}
function openImport() { importText.value = ""; importShow.value = true; }
async function doImport() {
  let parsed: unknown;
  try { parsed = JSON.parse(importText.value); }
  catch { ElMessage.error("JSON 解析失败，请检查格式"); return; }
  if (!parsed || typeof parsed !== "object" || !Array.isArray((parsed as { rules?: unknown }).rules)) {
    ElMessage.error('JSON 需包含 rules 数组'); return;
  }
  busy.value = true;
  try {
    const { data: info } = await api.post<{ imported?: number; skipped?: number; pushed?: boolean; push_error?: string }>(`/servers/${sid()}/realm/import`, parsed);
    const skipped = info?.skipped ? `，跳过 ${info.skipped} 条（校验失败或端口冲突）` : "";
    if (info?.pushed === false) ElMessage.warning(`导入 ${info?.imported ?? 0} 条，但下发失败：${info.push_error || "请检查节点状态"}${skipped}`);
    else ElMessage.success(`导入成功 ${info?.imported ?? 0} 条${skipped}`);
    importShow.value = false; finishWrite();
  } catch (e: unknown) { notifyWriteError(e, "导入失败"); }
  finally { busy.value = false; }
}

// ------- 实时运行状态 -------
const status = ref<StatusInfo>({ state: "not_installed", installed: false, version: "", mainPid: "", ports: [], logs: "", refreshedAt: "" });
const statusBusy = ref(false);
const svcBusy = ref<"start" | "stop" | "restart" | "">("");
const logVisible = ref(false);
const installed = computed(() => status.value.installed);
const statusText = computed(() => ({ active: "运行中", inactive: "已停止", failed: "异常", not_installed: "未安装" })[status.value.state]);
const statusTagType = computed(() => ({ active: "success", inactive: "info", failed: "danger", not_installed: "warning" })[status.value.state] as "success" | "info" | "danger" | "warning");

/** 从状态脚本输出解析各字段。脚本有固定 == 段标记，按段取内容。 */
function section(out: string, marker: string): string {
  const escaped = marker.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const re = new RegExp(`^== ${escaped} ==\\s*\\n([\\s\\S]*?)(?=^== |$)`, "m");
  return (re.exec(out)?.[1] ?? "").trim();
}
function parseStatus(out: string): StatusInfo {
  const binary = section(out, "realm binary");
  const isInstalled = !/not found/i.test(binary) && binary.length > 0;
  const version = section(out, "realm version").split("\n")[0].trim();
  const active = section(out, "systemctl is-active").split("\n")[0].trim().toLowerCase();
  const mainPidRaw = section(out, "MainPID").split("\n")[0].trim();
  const mainPid = /^\d+$/.test(mainPidRaw) && mainPidRaw !== "0" ? mainPidRaw : "";
  const logs = section(out, "recent journal (20 lines)");
  // ss -lntup 输出中抓取 realm 进程实际监听的 :端口。
  const ports = Array.from(new Set(
    section(out, "listening ports").split("\n")
      .filter(l => /realm/i.test(l))
      .map(l => {
        const m = /[:.](\d{1,5})\s/.exec(l) || /[:\]](\d{1,5})$/.exec(l.trim());
        return m ? m[1] : "";
      })
      .filter(Boolean)
  ));
  const state: StatusState = !isInstalled ? "not_installed" : active === "active" ? "active" : /failed|error/i.test(active) ? "failed" : "inactive";
  return { state, installed: isInstalled, version: /^\S+/.test(version) ? version : "", mainPid, ports, logs, refreshedAt: new Date().toLocaleTimeString() };
}
async function refreshStatus() {
  const serverId = sid();
  statusBusy.value = true;
  try {
    const { data } = await api.get<{ script: string }>(`/servers/${serverId}/realm/status-script`);
    if (!data?.script) throw new Error("状态脚本为空");
    if (sid() !== serverId) return;
    const result = await runExecAndWait(serverId, data.script, 6);
    status.value = result.ok ? parseStatus(result.output) : {
      state: "failed", installed: false, version: "", mainPid: "", ports: [],
      logs: `状态探测失败：${result.output}`, refreshedAt: new Date().toLocaleTimeString()
    };
  } catch (e: unknown) {
    status.value = { state: "failed", installed: false, version: "", mainPid: "", ports: [], logs: errMsg(e, "状态探测失败"), refreshedAt: new Date().toLocaleTimeString() };
  } finally { statusBusy.value = false; }
}
async function serviceAction(action: "start" | "stop" | "restart") {
  const serverId = sid();
  svcBusy.value = action;
  try {
    const { data } = await api.post<{ script: string }>(`/servers/${serverId}/realm/service-action`, { action });
    if (!data?.script) throw new Error("服务脚本为空");
    const result = await runExecAndWait(serverId, data.script);
    if (result.ok) ElMessage.success(`realm 已${action === "start" ? "启动" : action === "stop" ? "停止" : "重启"}`);
    else ElMessage.error(`操作失败：${result.output}`);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "服务操作失败")); }
  finally { svcBusy.value = ""; void refreshStatus(); }
}

// 一键安装 realm（未安装时主按钮 / 已安装时次要重装入口共用）。
const instBusy = ref(false);
const installing = ref(false);
const logShow = ref(false);
const logText = ref("");
const logBusy = ref(false);
function openReinstall() { installRealm(); }
async function installRealm() {
  const serverId = sid();
  try {
    await ElMessageBox.confirm(
      "在该机器后台安装 realm（官方 release 二进制 + systemd 服务）？需要 root 和外网访问，约 1-2 分钟。",
      "安装 realm", { type: "info", confirmButtonText: "开始安装", cancelButtonText: "取消" });
  } catch { return; }
  if (sid() !== serverId) { ElMessage.warning("服务器已切换，取消安装 Realm"); return; }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(serverId, REALM_INSTALL_SCRIPT);
    if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("realm 已安装"); void refreshStatus(); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!/INSTALL_STARTED/.test(r.output)) { ElMessage.error("未确认 realm 安装任务启动"); return; }
    installing.value = true;
    ElMessage.success("安装已在后台开始，1-2 分钟后点“安装进度”查看");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "安装失败"));
  } finally { instBusy.value = false; }
}
async function showProgress() {
  logShow.value = true; logBusy.value = true;
  try {
    logText.value = await tailInstallLog(sid(), REALM_LOG);
    if (/realm version|^[0-9]+\.[0-9.]+/m.test(logText.value)) { installing.value = false; ElMessage.success("realm 安装完成，新增规则会自动生效"); void refreshStatus(); }
  } catch (e: unknown) {
    logText.value = errMsg(e, "读取进度失败");
  } finally { logBusy.value = false; }
}
onMounted(() => { void load(); void refreshStatus(); void loadFirewallRules(); });
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.muted { color: var(--el-text-color-secondary); font-size: 12px; }
.status-card { margin-bottom: 14px; padding: 14px 16px; }
.status-head { display: flex; align-items: center; justify-content: space-between; }
.status-title { display: flex; align-items: center; gap: 8px; }
.dot { width: 9px; height: 9px; border-radius: 50%; background: var(--ink-3); }
.dot.s-active { background: var(--ok); }
.dot.s-inactive { background: var(--ink-3); }
.dot.s-failed { background: var(--bad); }
.dot.s-not_installed { background: var(--warn); }
.status-grid { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin: 12px 0; }
.status-item { display: flex; flex-direction: column; gap: 4px; }
.status-item .k { color: var(--el-text-color-secondary); font-size: 12px; }
.status-item .v { font-size: 14px; font-weight: 500; }
.status-item .v.mono { font-variant-numeric: tabular-nums; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.status-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.log-box { margin-top: 12px; border: 1px solid var(--el-border-color-lighter); border-radius: 4px; padding: 8px; }
.log-head { display: flex; justify-content: space-between; align-items: center; font-size: 12px; color: var(--el-text-color-secondary); margin-bottom: 6px; }
.log-box pre { margin: 0; max-height: 240px; overflow: auto; font-size: 12px; line-height: 1.5; white-space: pre-wrap; word-break: break-all; }
.table-toolbar { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; }
.toolbar-left, .toolbar-right { display: flex; align-items: center; gap: 8px; }
.listen-cell { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
</style>
