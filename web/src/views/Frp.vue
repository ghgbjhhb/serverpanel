<template>
  <PageHead title="内网穿透">
    <template #icon><Cable class="hicon" /></template>
    <template #actions><el-button type="primary" @click="openAdd">＋ 新建映射</el-button></template>
  </PageHead>

  <!-- 单机模式：frpc 实时状态卡 -->
  <div v-if="singleMode" class="card status-card" v-loading="statusLoading">
    <div class="status-head">
      <div class="status-title">
        <strong>frpc 运行状态</strong>
        <span class="muted mono">{{ nameOf(sid) }}</span>
      </div>
      <div class="status-actions">
        <el-button size="small" :loading="serviceBusy" :disabled="serviceBusy" @click="serviceAction('start')">启动</el-button>
        <el-button size="small" :loading="serviceBusy" :disabled="serviceBusy" @click="serviceAction('restart')">重启</el-button>
        <el-button size="small" type="danger" plain :loading="serviceBusy" :disabled="serviceBusy" @click="serviceAction('stop')">停止</el-button>
        <el-dropdown trigger="click">
          <el-button size="small">更多 ▾</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item divided :disabled="!sid || rollbackBusy" @click="rollback">回滚配置</el-dropdown-item>
              <el-dropdown-item @click="loadStatus">刷新状态</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>
    <div class="status-grid">
      <div class="status-item"><span class="label">安装状态</span>
        <span class="value" :class="frpcInfo.installed ? 'ok' : 'bad'">{{ frpcInfo.installed ? "已安装" : "未安装" }}</span>
      </div>
      <div class="status-item"><span class="label">版本</span><span class="value mono">{{ frpcInfo.version || "—" }}</span></div>
      <div class="status-item"><span class="label">服务状态</span>
        <span class="value" :class="serviceClass">{{ frpcInfo.service || "—" }}</span>
      </div>
      <div class="status-item"><span class="label">进程 PID</span><span class="value mono">{{ frpcInfo.pid || "—" }}</span></div>
    </div>
    <template v-if="!frpcInfo.installed">
      <el-alert class="install-alert" type="warning" :closable="false"
        title="尚未安装 frpc，请先安装 frpc 并注册服务。" />
      <div class="install-actions">
        <el-button size="small" @click="openInstall">查看安装命令</el-button>
      </div>
    </template>
    <el-collapse v-if="frpcInfo.logs" class="log-collapse">
      <el-collapse-item title="查看最近日志" name="logs">
        <pre class="mono">{{ frpcInfo.logs }}</pre>
      </el-collapse-item>
    </el-collapse>
  </div>

  <div class="card">
    <div class="filter-bar">
      <el-select v-if="!singleMode" v-model="sid" clearable placeholder="筛选服务器（全部）" style="width:200px" @change="load">
        <el-option v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
      </el-select>
      <el-button :disabled="!sid" :loading="pushing" @click="push">下发到该机器</el-button>
      <el-button :disabled="!selection.length" :loading="batchBusy" @click="batchAction('enable')">批量启用</el-button>
      <el-button :disabled="!selection.length" :loading="batchBusy" @click="batchAction('disable')">批量禁用</el-button>
      <el-button type="danger" plain :disabled="!selection.length" :loading="batchBusy" @click="batchAction('delete')">批量删除</el-button>
    </div>
    <el-table :data="rows" v-loading="loading" @selection-change="onSelectionChange">
      <el-table-column type="selection" width="44" />
      <el-table-column prop="name" label="名称" min-width="130" />
      <el-table-column prop="type" label="类型" width="90">
        <template #default="{ row }"><el-tag size="small" type="info">{{ row.type }}</el-tag></template>
      </el-table-column>
      <el-table-column label="本地地址" min-width="160"><template #default="{ row }">{{ row.local_host }}:{{ row.local_port }}</template></el-table-column>
      <el-table-column prop="remote_port" label="远端端口" width="110" />
      <el-table-column label="所属机器" min-width="150">
        <template #default="{ row }">
          <a v-if="row.server_id" class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ nameOf(row.server_id) }}</a>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column prop="status" label="状态" width="90" />
      <el-table-column label="启用" width="80">
        <template #default="{ row }">
          <el-switch :model-value="row.enabled !== false" :loading="row._busy" @change="(v: boolean) => toggle(row, v)" />
        </template>
      </el-table-column>
      <el-table-column label="操作" width="200" align="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :disabled="busy" @click="openEdit(row)">编辑</el-button>
          <el-button link type="primary" size="small" :disabled="busy" @click="check(row)">拨测</el-button>
          <el-button link type="danger" size="small" :disabled="busy" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无映射配置" />
    <el-input v-if="toml" v-model="toml" type="textarea" :rows="8" readonly class="mono" style="margin-top:14px" />
  </div>

  <el-dialog v-model="show" :title="editing ? '编辑映射' : '新建映射'" width="440px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="90px">
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" /></el-form-item>
      <el-form-item label="机器" prop="server_id">
        <el-select v-model="ed.server_id" style="width:100%" :disabled="singleMode">
          <el-option v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="类型"><el-select v-model="ed.type"><el-option value="tcp" /><el-option value="udp" /><el-option value="http" /><el-option value="https" /><el-option value="stcp" label="stcp（安全隧道）" /><el-option value="xtcp" label="xtcp（点对点）" /></el-select></el-form-item>
      <el-form-item label="本地地址"><el-input v-model="ed.local_host" placeholder="127.0.0.1" /></el-form-item>
      <el-form-item label="本地端口" prop="local_port"><el-input v-model.number="ed.local_port" :min="1" :max="65535" /></el-form-item>
      <el-form-item label="远端端口"><el-input v-model.number="ed.remote_port" :min="0" :max="65535" /></el-form-item>
      <el-form-item v-if="ed.type === 'stcp' || ed.type === 'xtcp'" label="密钥">
        <el-input v-model="ed.secret_key" :type="showSecret ? 'text' : 'password'" placeholder="可选，留空则不修改；stcp/xtcp 需与对端一致" maxlength="255">
          <template #suffix>
            <el-button link @click="showSecret = !showSecret">{{ showSecret ? '隐藏' : '显示' }}</el-button>
          </template>
        </el-input>
      </el-form-item>
      <el-form-item label="域名"><el-input v-model="ed.custom_domains" placeholder="可选，多个用逗号分隔" /></el-form-item>
      <el-form-item label="子域名"><el-input v-model="ed.subdomain" placeholder="可选" /></el-form-item>
      <el-form-item label="公网 URL"><el-input v-model="ed.public_url" placeholder="可选，用于拨测" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="show = false">取消</el-button>
      <el-button type="primary" :loading="busy" @click="save">{{ editing ? "保存并下发" : "创建并下发" }}</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="installShow" title="frpc 安装指引" width="640px">
    <el-alert type="info" :closable="false" title="下列命令由后端生成，token 已脱敏；执行前请确认目标机器可访问 frps 服务。" />
    <div class="install-preview mono">{{ installCmd }}</div>
    <template #footer>
      <el-button @click="installShow = false">关闭</el-button>
      <el-button type="primary" :loading="installBusy" @click="runInstall">一键执行安装命令</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { Cable } from "lucide-vue-next";
import { api, errMsg, type FrpProxy, type FrpProxyDraft } from "../api";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
import { runExecAndWait } from "../utils/installScripts";

type ProxyRow = FrpProxy & { enabled?: boolean; custom_domains?: string; secret_key?: string; _busy?: boolean };
type Draft = FrpProxyDraft & { custom_domains?: string; secret_key?: string };

const route = useRoute();
const { servers } = useServers();
const routeId = computed(() => (route.params.id as string | undefined) || "");
// 单机模式由路由参数锁定，不受列表加载时序影响；watch(servers) 不得覆盖 sid。
const singleMode = computed(() => !!routeId.value);
const sid = ref(routeId.value);
const rows = ref<ProxyRow[]>([]);
const selection = ref<ProxyRow[]>([]);
const toml = ref("");
const show = ref(false);
const editing = ref(false);
const loading = ref(false);
const busy = ref(false);
const pushing = ref(false);
const batchBusy = ref(false);
const formRef = ref<FormInstance>();
const ed = ref<Draft>({ type: "tcp", local_host: "127.0.0.1", local_port: 80 });

const statusLoading = ref(false);
const serviceBusy = ref(false);
const rollbackBusy = ref(false);
const showSecret = ref(false);
const installBusy = ref(false);
const installShow = ref(false);
const installCmd = ref("");
const frpcInfo = ref({ installed: false, version: "", service: "", pid: "", logs: "" });

const portRule = (_r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const n = v as number;
  if (!Number.isInteger(n) || n < 1 || n > 65535) cb(new Error("端口 1-65535"));
  else cb();
};
const rules = {
  name: [{ max: 60, message: "名称过长", trigger: "blur" }],
  server_id: [{ required: true, message: "请选择机器", trigger: "change" }],
  local_port: [{ required: true, message: "本地端口必填", trigger: "blur" }, { validator: portRule, trigger: "blur" }]
};

/** 409 端口冲突与 pushed=false 的离线提示统一处理。 */
function writeError(e: unknown, fallback: string) {
  const status = (e as { response?: { status?: number } })?.response?.status;
  if (status === 409) {
    ElMessage.error("远端端口冲突：同机器同类型下该远端端口已被启用的映射占用，请更换端口或先禁用占用规则");
    return;
  }
  ElMessage.error(errMsg(e, fallback));
}
function pushWarn(data: { pushed?: boolean; push_error?: string } | undefined, okMsg: string) {
  if (data?.pushed === false) {
    ElMessage.warning(`已保存，但下发失败/节点离线：${data.push_error || "请检查节点状态"}`);
  } else {
    ElMessage.success(okMsg);
  }
}

async function load() {
  loading.value = true;
  try {
    const p: Record<string, string> = {};
    if (sid.value) p.server_id = sid.value;
    const { data } = await api.get("/frp/proxies", { params: p });
    rows.value = data.items ?? [];
    if (sid.value) {
      const t = await api.get("/frp/toml", { params: { server_id: sid.value } });
      toml.value = t.data.toml || "";
    } else toml.value = "";
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}

/** 解析只读探测脚本输出：安装/版本/服务状态/MainPID/最近日志。 */
function parseStatus(output: string) {
  const text = output || "";
  const installed = !/frpc not found/i.test(text);
  const binaryBlock = (text.split("== frpc binary ==")[1] || "").split("==")[0] || "";
  const versionLine = binaryBlock.split("\n").map((l) => l.trim()).find((l) => l && !/frpc not found/i.test(l) && !/unavailable/i.test(l)) || "";
  const version = installed ? versionLine.replace(/^frpc version\s*/i, "") : "";
  const stateLine = text.split("== service state ==")[1]?.split("==")[0]?.trim().split("\n")[0] || "";
  const pidLine = text.split("== main pid ==")[1]?.split("==")[0]?.trim().split("\n")[0] || "";
  const logs = (text.split("== recent logs ==")[1] || "").trim();
  frpcInfo.value = {
    installed,
    version,
    service: stateLine,
    pid: /^\d+$/.test(pidLine) ? pidLine : "",
    logs
  };
}
const serviceClass = computed(() => {
  const s = frpcInfo.value.service;
  if (s === "active") return "ok";
  if (s === "failed" || s === "inactive") return "bad";
  return "";
});
async function loadStatus() {
  if (!sid.value) return;
  statusLoading.value = true;
  try {
    const { data } = await api.get(`/frp/status-script/${encodeURIComponent(sid.value)}`);
    if (!data?.script) {
      ElMessage.error("获取状态探测脚本失败");
      return;
    }
    const outcome = await runExecAndWait(sid.value, data.script, 8);
    parseStatus(outcome.output || "");
    if (!outcome.ok && !outcome.output) ElMessage.warning("状态探测未返回结果，请检查节点在线状态");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "状态探测失败"));
  } finally {
    statusLoading.value = false;
  }
}
async function serviceAction(action: "start" | "restart" | "stop") {
  if (!sid.value) return;
  serviceBusy.value = true;
  try {
    const { data } = await api.post(`/frp/service-action/${encodeURIComponent(sid.value)}`, { action });
    if (!data?.script) throw new Error("未获取到服务控制脚本");
    const outcome = await runExecAndWait(sid.value, data.script, 8);
    if (outcome.ok) {
      ElMessage.success(`frpc ${action} 已执行`);
      await loadStatus();
    } else {
      ElMessage.error(`操作失败：${outcome.output || "节点离线或执行失败"}`);
    }
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "服务操作失败"));
  } finally {
    serviceBusy.value = false;
  }
}
/** 一键回滚上一版 frpc 配置：后端生成安全脚本，经 exec 通道执行后刷新状态。 */
async function rollback() {
  const serverId = sid.value;
  if (!serverId) return;
  try {
    await ElMessageBox.confirm(
      "将 frpc 配置回滚到上一版本并重启 frpc？当前配置会被覆盖，请确认已保存需要保留的改动。",
      "回滚上一版配置", { type: "warning", confirmButtonText: "确认回滚", cancelButtonText: "取消" }
    );
  } catch { return; }
  if (sid.value !== serverId) { ElMessage.warning("服务器已切换，取消回滚"); return; }
  rollbackBusy.value = true;
  try {
    const { data } = await api.post<{ script?: string }>(`/frp/rollback/${encodeURIComponent(serverId)}`);
    if (!data?.script) throw new Error("未获取到回滚脚本");
    const outcome = await runExecAndWait(serverId, data.script, 12);
    if (outcome.ok) {
      ElMessage.success("已回滚到上一版配置");
      await loadStatus();
      await load();
    } else {
      ElMessage.error(`回滚失败：${outcome.output || "节点离线或执行失败"}`);
    }
  } catch (e: unknown) {
    writeError(e, "回滚失败");
  } finally {
    rollbackBusy.value = false;
  }
}
async function openInstall() {
  installBusy.value = true;
  try {
    const { data } = await api.get("/frp/frpc-install", { params: { server_id: sid.value } });
    installCmd.value = data?.run_cmd || data?.frpc_toml || "未获取到安装命令";
    installShow.value = true;
  } catch (e: unknown) {
    writeError(e, "获取安装命令失败");
  } finally {
    installBusy.value = false;
  }
}
async function runInstall() {
  if (!installCmd.value || !sid.value) return;
  installBusy.value = true;
  try {
    const outcome = await runExecAndWait(sid.value, installCmd.value, 10);
    if (outcome.ok) {
      ElMessage.success("安装命令已执行，请刷新状态确认");
      installShow.value = false;
      await loadStatus();
    } else {
      ElMessage.error(`安装失败/节点离线：${outcome.output || "请检查节点状态"}`);
    }
  } catch (e: unknown) {
    writeError(e, "安装执行失败");
  } finally {
    installBusy.value = false;
  }
}

function openAdd() {
  editing.value = false;
  ed.value = { type: "tcp", local_host: "127.0.0.1", local_port: 80, server_id: sid.value, secret_key: "" };
  showSecret.value = false;
  formRef.value?.clearValidate();
  show.value = true;
}
function openEdit(r: ProxyRow) {
  editing.value = true;
  ed.value = {
    id: r.id, name: r.name, server_id: r.server_id, type: r.type,
    local_host: r.local_host, local_port: r.local_port, remote_port: r.remote_port,
    public_url: r.public_url, custom_domains: r.custom_domains, subdomain: r.subdomain,
    secret_key: ""
  };
  showSecret.value = false;
  formRef.value?.clearValidate();
  show.value = true;
}
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  const body: Record<string, unknown> = { ...ed.value };
  // 密钥留空则不传（新建不设置，编辑保留原值）。
  if (ed.value.type !== "stcp" && ed.value.type !== "xtcp") delete body.secret_key;
  else if (!String(ed.value.secret_key ?? "").trim()) delete body.secret_key;
  busy.value = true;
  try {
    if (editing.value && ed.value.id) {
      const { data } = await api.put<{ pushed?: boolean; push_error?: string }>(`/frp/proxies/${ed.value.id}`, body);
      pushWarn(data, "已保存并下发");
    } else {
      const { data } = await api.post<{ pushed?: boolean; push_error?: string }>("/frp/proxies", body);
      pushWarn(data, "已创建并下发");
    }
    show.value = false;
    await load();
  } catch (e: unknown) {
    writeError(e, editing.value ? "保存失败" : "创建失败");
  } finally {
    busy.value = false;
  }
}
async function push() {
  const serverId = sid.value;
  if (!serverId) return;
  try {
    await ElMessageBox.confirm("下发 frpc.toml 并重启 frpc？若配置错误可能中断 frp 隧道。", "确认下发", { type: "warning", confirmButtonText: "下发", cancelButtonText: "取消" });
  } catch { return; }
  if (sid.value !== serverId) {
    ElMessage.warning("服务器已切换，取消下发 FRP 配置");
    return;
  }
  pushing.value = true;
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string }>(`/frp/push/${serverId}`);
    pushWarn(data, "已下发");
    await load();
    if (singleMode.value) await loadStatus();
  } catch (e: unknown) {
    writeError(e, "下发失败");
  } finally {
    pushing.value = false;
  }
}
async function check(r: FrpProxy) {
  busy.value = true;
  try {
    const { data } = await api.post(`/frp/proxies/${r.id}/check`);
    ElMessage.success("状态: " + data.status + (data.hint ? `（${data.hint}）` : ""));
    await load();
  } catch (e: unknown) {
    writeError(e, "拨测失败");
  } finally {
    busy.value = false;
  }
}
async function remove(r: ProxyRow) {
  try {
    await ElMessageBox.confirm(`删除映射 ${r.name}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  busy.value = true;
  try {
    const { data } = await api.delete<{ pushed?: boolean; push_error?: string }>(`/frp/proxies/${r.id}`);
    pushWarn(data, "已删除");
    await load();
  } catch (e: unknown) {
    writeError(e, "删除失败");
  } finally {
    busy.value = false;
  }
}
async function toggle(r: ProxyRow, enabled: boolean) {
  r._busy = true;
  try {
    // 后端 update 整体覆盖字段，只发 enabled 会清空名称/端口并触发校验失败，必须带完整记录。
    const body = {
      name: r.name, server_id: r.server_id, type: r.type,
      local_host: r.local_host, local_port: r.local_port, remote_port: r.remote_port,
      subdomain: r.subdomain, public_url: r.public_url, custom_domains: r.custom_domains,
      secret_key: r.secret_key || undefined,
      enabled
    };
    const { data } = await api.put<{ pushed?: boolean; push_error?: string }>(`/frp/proxies/${r.id}`, body);
    r.enabled = enabled;
    pushWarn(data, enabled ? "已启用" : "已禁用");
    await load();
  } catch (e: unknown) {
    writeError(e, enabled ? "启用失败" : "禁用失败");
  } finally {
    r._busy = false;
  }
}
function onSelectionChange(rows: ProxyRow[]) { selection.value = rows; }
async function batchAction(action: "enable" | "disable" | "delete") {
  const ids = selection.value.map((r) => r.id).filter((id): id is number => !!id);
  if (!ids.length) return;
  const serverIds = [...new Set(selection.value.map((r) => r.server_id).filter(Boolean))];
  if (serverIds.length > 1) {
    ElMessage.warning("批量操作仅支持同一台机器的映射");
    return;
  }
  const target = serverIds[0] || sid.value;
  if (!target) { ElMessage.warning("无法确定映射所属机器"); return; }
  const label = { enable: "启用", disable: "禁用", delete: "删除" }[action];
  try {
    await ElMessageBox.confirm(`确定${label}选中的 ${ids.length} 条映射？`, "批量操作", { type: action === "delete" ? "error" : "warning", confirmButtonText: label, cancelButtonText: "取消" });
  } catch { return; }
  batchBusy.value = true;
  try {
    const { data } = await api.post<{ pushed?: boolean; push_error?: string }>("/frp/proxies/batch", { server_id: target, action, ids });
    pushWarn(data, `已${label} ${ids.length} 条映射`);
    selection.value = [];
    await load();
  } catch (e: unknown) {
    writeError(e, `批量${label}失败`);
  } finally {
    batchBusy.value = false;
  }
}
function nameOf(id?: string) {
  if (!id) return "—";
  return servers.value.find((s) => s.id === id)?.name || id;
}

// 全局模式沿用共享缓存的首次机器选择；单机模式 sid 由路由锁定，绝不自动切换。
watch(servers, () => {
  if (!singleMode.value && !sid.value && servers.value.length) {
    sid.value = servers.value[0].id;
    load();
  }
});
watch(routeId, (id) => {
  if (id) { sid.value = id; load(); loadStatus(); }
  else { sid.value = ""; toml.value = ""; frpcInfo.value = { installed: false, version: "", service: "", pid: "", logs: "" }; }
});
onMounted(() => {
  load();
  if (singleMode.value) loadStatus();
});
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.filter-bar { display: flex; align-items: center; gap: 12px; margin-bottom: 16px; flex-wrap: wrap; }
.single-hint { font-size: 12px; }
.go { color: var(--brand); cursor: pointer; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.muted { color: var(--ink-2); }
.status-card { margin-bottom: 16px; padding: 16px; }
.status-head { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.status-title { display: flex; align-items: center; gap: 10px; font-size: 14px; }
.status-actions, .install-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.status-grid { display: grid; grid-template-columns: repeat(4, minmax(120px, 1fr)); gap: 10px; margin-top: 14px; }
.status-item { display: flex; flex-direction: column; gap: 4px; background: var(--hover); border: 1px solid var(--card-border); border-radius: 10px; padding: 10px 12px; }
.status-item .label { font-size: 11px; color: var(--ink-2); }
.status-item .value { font-size: 13px; font-weight: 650; }
.status-item .value.ok { color: var(--ok); }
.status-item .value.bad { color: var(--bad); }
.install-alert { margin-top: 14px; }
.log-block { margin-top: 14px; }
.log-title { font-size: 12px; font-weight: 650; color: var(--ink-2); margin-bottom: 6px; }
.log-block pre { max-height: 220px; overflow: auto; margin: 0; padding: 10px 12px; background: var(--hover); border: 1px solid var(--card-border); border-radius: 10px; line-height: 1.5; white-space: pre-wrap; word-break: break-all; }
.install-preview { max-height: 320px; overflow: auto; white-space: pre-wrap; word-break: break-all; background: var(--hover); padding: 12px; border-radius: 10px; margin-top: 12px; }
@media (max-width: 700px) { .status-grid { grid-template-columns: repeat(2, 1fr); } }
</style>
