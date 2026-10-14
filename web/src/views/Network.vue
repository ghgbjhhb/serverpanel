<template>
  <PageHead title="转发总览" desc="各服务器端口转发与映射概览">
    <template #icon><Network class="hicon" /></template>
    <template #actions><el-button type="primary" @click="openAdd">＋ 新增转发</el-button><el-button :loading="loading" @click="load">刷新</el-button></template>
  </PageHead>
  <div class="card" v-loading="loading">
    <el-table :data="rows">
      <el-table-column label="机器" width="200">
        <template #default="{ row }">
          <a class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ row.server_name }}</a>
        </template>
      </el-table-column>
      <el-table-column label="realm 转发" width="120">
        <template #default="{ row }"><span class="st ok" v-if="row.realm > 0">{{ row.realm }} 条</span><span v-else class="muted">—</span></template>
      </el-table-column>
      <el-table-column label="frp 映射" width="120">
        <template #default="{ row }"><span class="st ok" v-if="row.frp > 0">{{ row.frp }} 个</span><span v-else class="muted">—</span></template>
      </el-table-column>
      <el-table-column label="样例">
        <template #default="{ row }"><span class="muted">{{ row.sample || "—" }}</span></template>
      </el-table-column>
      <el-table-column label="操作" width="120">
        <template #default="{ row }"><el-button link type="primary" @click="$router.push(`/servers/${row.server_id}/realm`)">配置</el-button></template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无转发配置">
      <el-button type="primary" @click="openAdd">＋ 新增转发</el-button>
    </el-empty>
  </div>
  <el-dialog v-model="show" title="新增转发" width="440px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="70px">
      <el-form-item label="机器" prop="sid">
        <el-select v-model="ed.sid" placeholder="选择目标机器" filterable style="width:100%">
          <el-option v-for="s in servers" :key="s.id" :label="`${s.name || s.hostname || s.id}（${s.status === 'online' ? '在线' : '离线'}）`" :value="s.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" /></el-form-item>
      <el-form-item label="监听" prop="listen_addr"><el-input v-model="ed.listen_addr" placeholder="0.0.0.0:10000" /></el-form-item>
      <el-form-item label="目标" prop="remote_addr"><el-input v-model="ed.remote_addr" placeholder="1.1.1.1:20000" /></el-form-item>
      <el-form-item label="协议"><el-select v-model="ed.protocol"><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="启用"><el-switch v-model="ed.enabled" /></el-form-item>
    </el-form>
    <p class="muted">保存后自动下发并应用转发规则。</p>
    <template #footer><el-button type="primary" :loading="busy" @click="save">保存下发</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
// 网络分组归属页：只做跨机器汇总展示，配置仍在单机 tab（realm/frp 不合并）。
import { onMounted, ref } from "vue";
import { Network } from "lucide-vue-next";
import { ElMessage, type FormInstance } from "element-plus";
import { api, errMsg, type RealmRule, type FrpProxy, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
interface Row { server_id: string; server_name: string; realm: number; frp: number; sample: string }
const rows = ref<Row[]>([]);
const servers = ref<Server[]>([]);
const loading = ref(false);
// 新增转发（直接落到指定机器，与单机转发页同一接口）。
const formRef = ref<FormInstance>();
const show = ref(false);
const busy = ref(false);
const ed = ref({ sid: "", name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true });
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
  sid: [{ required: true, message: "请选择目标机器", trigger: "change" }],
  name: [{ max: 60, message: "名称过长", trigger: "blur" }],
  listen_addr: [{ required: true, message: "监听必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }],
  remote_addr: [{ required: true, message: "目标必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }]
};
function openAdd() {
  ed.value = { sid: servers.value.find((s) => s.status === "online")?.id || "", name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true };
  show.value = true;
}
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (ed.value.listen_addr === ed.value.remote_addr) { ElMessage.warning("监听与目标不能相同"); return; }
  busy.value = true;
  try {
    await api.post(`/servers/${ed.value.sid}/realm/rules`, {
      name: ed.value.name, listen_addr: ed.value.listen_addr,
      remote_addr: ed.value.remote_addr, protocol: ed.value.protocol, enabled: ed.value.enabled
    });
    ElMessage.success("已下发"); show.value = false; load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    busy.value = false;
  }
}
async function load() {
  loading.value = true;
  try {
    const { data } = await api.get("/servers");
    const list = (data.items ?? []) as Server[];
    servers.value = list;
    // 并发 4 拉取各机 realm+frp：串行 N*2 在 10 台以上明显卡顿。
    const out: Row[] = [];
    for (let i = 0; i < list.length; i += 4) {
      const batch = await Promise.all(list.slice(i, i + 4).map(async (s) => {
        let realm: RealmRule[] = [];
        let frp: FrpProxy[] = [];
        try {
          const r = await api.get(`/servers/${s.id}/realm/rules`);
          realm = r.data.items ?? [];
        } catch { /* ignore */ }
        try {
          const f = await api.get("/frp/proxies", { params: { server_id: s.id } });
          frp = f.data.items ?? [];
        } catch { /* ignore */ }
        if (!realm.length && !frp.length) return null;
        return {
          server_id: s.id, server_name: s.name,
          realm: realm.length, frp: frp.length,
          sample: realm[0]?.listen_addr || (frp[0] ? `${frp[0].local_host}:${frp[0].local_port}` : "")
        } as Row;
      }));
      for (const r of batch) if (r) out.push(r);
    }
    rows.value = out;
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
onMounted(load);
</script>
<style scoped>.hicon { width: 22px; height: 22px; color: var(--brand); }</style>
