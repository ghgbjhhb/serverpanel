<template>
  <PageHead title="端口转发" desc="生成 realm.toml → Agent 校验生效，失败自动回滚">
    <template #icon><ArrowLeftRight class="hicon" /></template>
    <template #actions><el-button @click="openAdd" type="primary">＋ 新增转发</el-button><el-button :loading="instBusy" @click="installRealm">安装 realm</el-button><el-button v-if="installing" @click="showProgress">安装进度</el-button></template>
  </PageHead>
  <ApplyHint ref="hint" kind="realm" />
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column prop="name" label="名称" /><el-table-column prop="protocol" label="协议" width="90" />
      <el-table-column prop="listen_addr" label="监听" /><el-table-column prop="remote_addr" label="目标" />
      <el-table-column label="启用" width="80"><template #default="{ row }"><el-switch v-model="row.enabled" :disabled="busy" @change="toggle(row)" /></template></el-table-column>
      <el-table-column label="操作" width="150"><template #default="{ row }">
        <el-button size="small" :disabled="busy" @click="openEdit(row)">编辑</el-button>
        <el-button size="small" type="danger" :disabled="busy" @click="remove(row)">删除</el-button>
      </template></el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无转发规则" />
    <p class="muted">Master 生成 realm.toml → Agent 校验 → 生效；失败自动回滚上一份有效配置。</p>
  </div>
  <el-dialog v-model="show" :title="ed.id ? '编辑转发' : '新增转发'" width="440px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="70px">
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" /></el-form-item>
      <el-form-item label="监听" prop="listen_addr"><el-input v-model="ed.listen_addr" placeholder="0.0.0.0:10000" /></el-form-item>
      <el-form-item label="目标" prop="remote_addr"><el-input v-model="ed.remote_addr" placeholder="1.1.1.1:20000" /></el-form-item>
      <el-form-item label="协议"><el-select v-model="ed.protocol"><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="启用"><el-switch v-model="ed.enabled" /></el-form-item>
    </el-form>
    <template #footer><el-button type="primary" :loading="busy" @click="save">保存下发</el-button></template>
  </el-dialog>
  <el-dialog v-model="logShow" title="realm 安装进度" width="560px">
    <p class="muted">后台安装日志（/tmp/realm-install.log）：</p>
    <el-input v-model="logText" type="textarea" :rows="12" readonly />
    <template #footer><el-button :loading="logBusy" @click="showProgress">刷新</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute } from "vue-router";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { ArrowLeftRight } from "lucide-vue-next";
import { api, errMsg, type RealmRule } from "../api";
import PageHead from "../components/PageHead.vue";
import ApplyHint from "../components/ApplyHint.vue";
import { REALM_INSTALL_SCRIPT, REALM_LOG, runExecAndWait, tailInstallLog } from "../utils/installScripts";
const route = useRoute();
const hint = ref<{ load: () => void } | null>(null);
const formRef = ref<FormInstance>();
const rows = ref<RealmRule[]>([]);
const loading = ref(false);
const busy = ref(false);
const show = ref(false);
const ed = ref<RealmRule>({ name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true });
const addrRule = (_r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const s = String(v ?? "");
  if (!/^[^:\s]+:\d+$/.test(s)) cb(new Error("格式 host:port"));
  else {
    const p = Number(s.split(":").pop());
    if (!Number.isInteger(p) || p < 1 || p > 65535) cb(new Error("端口 1-65535"));
    else cb();
  }
};
const rules = {
  name: [{ max: 60, message: "名称过长", trigger: "blur" }],
  listen_addr: [{ required: true, message: "监听必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }],
  remote_addr: [{ required: true, message: "目标必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }]
};
const sid = () => route.params.id as string;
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
function pingApply() { window.setTimeout(() => hint.value?.load(), 1200); }
function openAdd() { ed.value = { name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true }; show.value = true; }
function openEdit(r: RealmRule) { ed.value = { ...r }; show.value = true; }
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (ed.value.listen_addr === ed.value.remote_addr) { ElMessage.warning("监听与目标不能相同"); return; }
  busy.value = true;
  try {
    if (ed.value.id) await api.put(`/servers/${sid()}/realm/rules/${ed.value.id}`, ed.value);
    else await api.post(`/servers/${sid()}/realm/rules`, ed.value);
    ElMessage.success("已下发"); show.value = false; load(); pingApply();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    busy.value = false;
  }
}
async function toggle(r: RealmRule) {
  const prev = r.enabled;
  busy.value = true;
  try { await api.put(`/servers/${sid()}/realm/rules/${r.id}`, r); ElMessage.success("已保存，下发结果见上方提示"); pingApply(); }
  catch (e: unknown) { r.enabled = prev; ElMessage.error(errMsg(e, "失败，已回滚")); }
  finally { busy.value = false; }
}
async function remove(r: RealmRule) {
  await ElMessageBox.confirm(`删除转发 ${r.name}？`, "确认", { type: "warning" });
  busy.value = true;
  try {
    await api.delete(`/servers/${sid()}/realm/rules/${r.id}`);
    ElMessage.success("已删除"); load(); pingApply();
  } catch (e: unknown) {
    if (e !== "cancel") ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    busy.value = false;
  }
}
// 一键安装 realm：目标需 root + 外网（GitHub release）。耗时步骤后台化，
// 前台秒级返回 started 标记，进度看 /tmp/realm-install.log。
const instBusy = ref(false);
const installing = ref(false);
const logShow = ref(false);
const logText = ref("");
const logBusy = ref(false);
async function installRealm() {
  try {
    await ElMessageBox.confirm(
      "在该机器后台安装 realm（官方 release 二进制 + systemd 服务）？需要 root 和外网访问，约 1-2 分钟。",
      "安装 realm", { type: "info", confirmButtonText: "开始安装", cancelButtonText: "取消" });
  } catch { return; }
  instBusy.value = true;
  try {
    const r = await runExecAndWait(sid(), REALM_INSTALL_SCRIPT);
    if (/ALREADY_INSTALLED/.test(r.output)) { ElMessage.info("realm 已安装"); return; }
    if (/NEED_ROOT/.test(r.output)) { ElMessage.error("目标不是 root，无法安装"); return; }
    if (!r.ok || !/INSTALL_STARTED/.test(r.output)) { ElMessage.error(errMsg(new Error(r.output), "安装启动失败")); return; }
    installing.value = true;
    ElMessage.success("安装已在后台开始，1-2 分钟后点“安装进度”查看");
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "安装失败"));
  } finally {
    instBusy.value = false;
  }
}
async function showProgress() {
  logShow.value = true; logBusy.value = true;
  try {
    logText.value = await tailInstallLog(sid(), REALM_LOG);
    if (/realm version|^[0-9]+\.[0-9.]+/m.test(logText.value)) { installing.value = false; ElMessage.success("realm 安装完成，新增规则会自动生效"); }
  } catch (e: unknown) {
    logText.value = errMsg(e, "读取进度失败");
  } finally {
    logBusy.value = false;
  }
}
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
