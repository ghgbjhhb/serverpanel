<template>
  <PageHead title="内网穿透" desc="基于 FRP 的内网服务公网穿透与映射">
    <template #icon><Cable class="hicon" /></template>
    <template #actions><el-button type="primary" @click="openAdd">＋ 新建映射</el-button></template>
  </PageHead>
  <div class="card">
    <div class="filter-bar">
      <el-select v-model="sid" clearable placeholder="筛选服务器（全部）" style="width:200px" @change="load">
        <el-option v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
      </el-select>
      <el-button :disabled="!sid" :loading="pushing" @click="push">下发到该机器</el-button>
    </div>
    <el-table :data="rows" v-loading="loading">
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
      <el-table-column label="操作" width="140" align="right">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :disabled="busy" @click="check(row)">拨测</el-button>
          <el-button link type="danger" size="small" :disabled="busy" @click="remove(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无映射配置" />
    <el-input v-if="toml" v-model="toml" type="textarea" :rows="8" readonly class="mono" style="margin-top:14px" />
  </div>
  <el-dialog v-model="show" title="新建映射" width="440px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="90px">
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" /></el-form-item>
      <el-form-item label="机器" prop="server_id">
        <el-select v-model="ed.server_id" style="width:100%">
          <el-option v-for="s in servers" :key="s.id" :label="s.name" :value="s.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="类型"><el-select v-model="ed.type"><el-option value="tcp" /><el-option value="udp" /><el-option value="http" /><el-option value="https" /></el-select></el-form-item>
      <el-form-item label="本地地址"><el-input v-model="ed.local_host" placeholder="127.0.0.1" /></el-form-item>
      <el-form-item label="本地端口" prop="local_port"><el-input v-model.number="ed.local_port" :min="1" :max="65535" /></el-form-item>
      <el-form-item label="远端端口"><el-input v-model.number="ed.remote_port" :min="0" :max="65535" /></el-form-item>
      <el-form-item label="公网 URL"><el-input v-model="ed.public_url" placeholder="可选，用于拨测" /></el-form-item>
    </el-form>
    <template #footer><el-button type="primary" :loading="busy" @click="save">创建并下发</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { onMounted, ref, watch } from "vue";
import { ElMessage, ElMessageBox, type FormInstance } from "element-plus";
import { Cable } from "lucide-vue-next";
import { api, errMsg, type FrpProxy, type FrpProxyDraft } from "../api";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
const rows = ref<FrpProxy[]>([]);
const { servers } = useServers();
const sid = ref("");
const toml = ref("");
const show = ref(false);
const loading = ref(false);
const busy = ref(false);
const pushing = ref(false);
const formRef = ref<FormInstance>();
const ed = ref<FrpProxyDraft>({ type: "tcp", local_host: "127.0.0.1", local_port: 80 });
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
function openAdd() { ed.value = { type: "tcp", local_host: "127.0.0.1", local_port: 80, server_id: sid.value }; show.value = true; }
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  busy.value = true;
  try {
    await api.post("/frp/proxies", ed.value);
    ElMessage.success("已创建"); show.value = false; load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "创建失败"));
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
    await api.post(`/frp/push/${serverId}`);
    ElMessage.success("已下发"); load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "下发失败"));
  } finally {
    pushing.value = false;
  }
}
async function check(r: FrpProxy) {
  busy.value = true;
  try {
    const { data } = await api.post(`/frp/proxies/${r.id}/check`);
    ElMessage.success("状态: " + data.status); load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "拨测失败"));
  } finally {
    busy.value = false;
  }
}
async function remove(r: FrpProxy) {
  try {
    await ElMessageBox.confirm(`删除映射 ${r.name}？`, "确认删除", { type: "error", confirmButtonText: "删除", cancelButtonText: "取消" });
  } catch { return; }
  busy.value = true;
  try {
    await api.delete(`/frp/proxies/${r.id}`); load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  } finally {
    busy.value = false;
  }
}
function nameOf(id: string) {
  return servers.value.find((s) => s.id === id)?.name || id;
}
// 机器列表走 useServers 共享缓存：同页不再直调 /servers，各页刷新周期统一 15s。
watch(servers, () => { if (!sid.value && servers.value.length) { sid.value = servers.value[0].id; load(); } });
onMounted(load);
</script>

<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.filter-bar { display: flex; align-items: center; gap: 12px; margin-bottom: 16px; flex-wrap: wrap; }
</style>
