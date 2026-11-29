<template>
  <PageHead title="转发总览" desc="各服务器端口转发与映射概览">
    <template #icon><Network class="hicon" /></template>
    <template #actions><el-button type="primary" @click="openAdd">＋ 新增转发</el-button><el-button :loading="loading" @click="load">刷新</el-button></template>
  </PageHead>
  <StatusBanner v-if="!loading && failedCount > 0" level="warn" title="部分机器转发配置加载失败"
    :detail="`${failedCount} 台机器的 realm / frp 配置拉取失败（节点离线或接口异常），列表可能不完整`">
    <template #actions><el-button size="small" @click="load">重试</el-button></template>
  </StatusBanner>
  <div class="card" v-loading="loading">
    <el-table :data="rows">
      <el-table-column label="机器" width="200">
        <template #default="{ row }">
          <a class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ row.server_name }}</a>
        </template>
      </el-table-column>
      <el-table-column label="realm 转发" width="130">
        <template #default="{ row }">
          <span class="st ok" v-if="row.realm_total > 0">{{ row.realm_on }}/{{ row.realm_total }} 条</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="frp 映射" width="130">
        <template #default="{ row }">
          <span class="st ok" v-if="row.frp_total > 0">{{ row.frp_on }}/{{ row.frp_total }} 个</span>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="公网入口样例" min-width="180">
        <template #default="{ row }">
          <el-tooltip v-if="row.samples.length" :content="row.samples.join('；')" placement="top">
            <span class="muted">{{ row.samples.join("；") }}</span>
          </el-tooltip>
          <span v-else class="muted">—</span>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="120">
        <template #default="{ row }"><el-button link type="primary" @click="$router.push(`/servers/${row.server_id}/realm`)">配置</el-button></template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length && failedCount === 0" description="暂无转发配置">
      <el-button type="primary" @click="openAdd">＋ 新增转发</el-button>
    </el-empty>
  </div>
  <el-dialog v-model="show" title="新增转发" width="440px">
    <el-form :model="ed" :rules="rules" ref="formRef" label-width="70px">
      <el-form-item label="机器" prop="sid">
        <el-select v-model="ed.sid" placeholder="选择目标机器" filterable style="width:100%">
          <el-option v-for="s in servers" :key="s.id" :disabled="!supportsRealm(s)"
            :label="optionLabel(s)" :value="s.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="名称" prop="name"><el-input v-model="ed.name" maxlength="60" /></el-form-item>
      <el-form-item label="监听" prop="listen_addr"><el-input v-model="ed.listen_addr" placeholder="0.0.0.0:10000 或 [::]:10000" /></el-form-item>
      <el-form-item label="目标" prop="remote_addr"><el-input v-model="ed.remote_addr" placeholder="1.1.1.1:20000 或 [2001:db8::1]:20000" /></el-form-item>
      <el-form-item label="协议"><el-select v-model="ed.protocol"><el-option value="tcp" /><el-option value="udp" /></el-select></el-form-item>
      <el-form-item label="启用"><el-switch v-model="ed.enabled" /></el-form-item>
    </el-form>
    <p class="muted">保存后自动下发并应用转发规则。</p>
    <template #footer><el-button type="primary" :loading="busy" @click="save">保存下发</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
// 网络分组归属页：只做跨机器汇总展示，配置仍在单机 tab（realm/frp 不合并）。
import { onMounted, onUnmounted, ref } from "vue";
import { Network } from "lucide-vue-next";
import { ElMessage, type FormInstance } from "element-plus";
import { api, errMsg, type RealmRule, type FrpProxy, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { supportsRealm } from "../utils/nodePlatform";
import { createRequestEpoch } from "../utils/requestEpoch";
interface Row {
  server_id: string; server_name: string;
  realm_on: number; realm_total: number;
  frp_on: number; frp_total: number;
  samples: string[];
}
const rows = ref<Row[]>([]);
const servers = ref<Server[]>([]);
const loading = ref(false);
const failedCount = ref(0);
// 卸载/重发后让未完成请求失效：防止晚到响应覆盖新一轮状态。
const epoch = createRequestEpoch();
onUnmounted(() => epoch.invalidate());

// custom_domains 不在 FrpProxy 基础接口中，但 /frp/proxies 实际返回（见 Frp.vue 同源字段）。
type ProxyLike = FrpProxy & { custom_domains?: string };
/** FRP 样例展示公网入口（remote_port / custom_domains / subdomain），而不是 local_host:local_port。 */
function frpEntry(p: ProxyLike): string {
  const parts: string[] = [];
  if (p.custom_domains) parts.push(String(p.custom_domains).split(",")[0].trim());
  if (p.subdomain) parts.push(String(p.subdomain));
  if (typeof p.remote_port === "number" && p.remote_port > 0) parts.push(`端口 ${p.remote_port}`);
  return parts.join("，");
}
/** 下拉框标签：禁用项注明原因，可用项标注在线状态。 */
function optionLabel(s: Server): string {
  const base = `${s.name || s.hostname || s.id}（${s.status === "online" ? "在线" : "离线"}）`;
  if (!supportsRealm(s)) return `${base} — 不支持 realm 转发（Windows 节点）`;
  return base;
}

// 新增转发（直接落到指定机器，与单机转发页同一接口）。
const formRef = ref<FormInstance>();
const show = ref(false);
const busy = ref(false);
const ed = ref({ sid: "", name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true });
/** 允许 IPv6：host:port、[::]:80、[::1]:8080、[2001:db8::1]:443。 */
const addrRule = (_r: unknown, v: unknown, cb: (e?: Error) => void) => {
  const s = String(v ?? "").trim();
  let port: string;
  if (s.startsWith("[")) {
    const m = /^\[([0-9a-fA-F:]+)\]:(\d+)$/.exec(s);
    if (!m) { cb(new Error("IPv6 格式应为 [地址]:端口")); return; }
    port = m[2];
  } else {
    const idx = s.lastIndexOf(":");
    if (idx <= 0 || s.indexOf(":") !== idx) { cb(new Error("格式 host:port 或 [IPv6]:port")); return; }
    port = s.slice(idx + 1);
    if (!/^\d+$/.test(port)) { cb(new Error("端口须为数字")); return; }
  }
  const p = Number(port);
  if (!Number.isInteger(p) || p < 1 || p > 65535) cb(new Error("端口 1-65535"));
  else cb();
};
const rules = {
  sid: [{ required: true, message: "请选择目标机器", trigger: "change" }],
  name: [{ max: 60, message: "名称过长", trigger: "blur" }],
  listen_addr: [{ required: true, message: "监听必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }],
  remote_addr: [{ required: true, message: "目标必填", trigger: "blur" }, { validator: addrRule, trigger: "blur" }]
};
function openAdd() {
  ed.value = {
    sid: servers.value.find((s) => s.status === "online" && supportsRealm(s))?.id || "",
    name: "", listen_addr: "", remote_addr: "", protocol: "tcp", enabled: true
  };
  show.value = true;
}
/** 409 监听端口冲突的友好提示。 */
function notifyWriteError(e: unknown, fallback: string) {
  const status = (e as { response?: { status?: number } })?.response?.status;
  if (status === 409) {
    ElMessage.error("监听端口已被本机其他转发规则占用，请更换监听地址后重试");
  } else {
    ElMessage.error(errMsg(e, fallback));
  }
}
async function save() {
  const ok = await formRef.value?.validate().catch(() => false);
  if (!ok) return;
  if (ed.value.listen_addr === ed.value.remote_addr) { ElMessage.warning("监听与目标不能相同"); return; }
  busy.value = true;
  try {
    const { data: info } = await api.post<{ pushed?: boolean; push_error?: string }>(`/servers/${ed.value.sid}/realm/rules`, {
      name: ed.value.name, listen_addr: ed.value.listen_addr,
      remote_addr: ed.value.remote_addr, protocol: ed.value.protocol, enabled: ed.value.enabled
    });
    // 后端 200 也可能 pushed=false（节点离线/下发失败）：不能无条件报“已下发”。
    if (info?.pushed === false) {
      ElMessage.warning(`规则已保存，但下发失败/节点离线：${info.push_error || "请检查节点状态"}`);
    } else {
      ElMessage.success("已下发");
    }
    show.value = false; load();
  } catch (e: unknown) {
    notifyWriteError(e, "保存失败");
  } finally {
    busy.value = false;
  }
}
async function load() {
  const request = epoch.issue();
  loading.value = true;
  try {
    const { data } = await api.get("/servers");
    if (!epoch.isCurrent(request)) return;
    const list = (data.items ?? []) as Server[];
    servers.value = list;
    // 并发 4 拉取各机 realm+frp：串行 N*2 在 10 台以上明显卡顿。
    const out: Row[] = [];
    let failed = 0;
    for (let i = 0; i < list.length; i += 4) {
      const batch = await Promise.all(list.slice(i, i + 4).map(async (s) => {
        let realm: RealmRule[] = [];
        let frp: ProxyLike[] = [];
        let realmOk = true;
        let frpOk = true;
        try {
          const r = await api.get(`/servers/${s.id}/realm/rules`);
          realm = r.data.items ?? [];
        } catch { realmOk = false; }
        try {
          const f = await api.get("/frp/proxies", { params: { server_id: s.id } });
          frp = f.data.items ?? [];
        } catch { frpOk = false; }
        if (!realmOk && !frpOk) return { failed: 1, row: null };
        // 部分成功也计入失败数，提示「列表可能不完整」。
        return {
          failed: (realmOk ? 0 : 1) + (frpOk ? 0 : 1),
          row: (!realm.length && !frp.length)
            ? null
            : {
                server_id: s.id, server_name: s.name,
                realm_on: realm.filter((x) => x.enabled).length, realm_total: realm.length,
                frp_on: frp.filter((x) => x.enabled !== false).length, frp_total: frp.length,
                samples: [
                  ...realm.filter((x) => x.enabled).slice(0, 2).map((x) => `realm ${x.listen_addr}`),
                  ...frp.slice(0, 2).map((p) => `frp ${frpEntry(p)}`)
                ]
              } as Row
        };
      }));
      if (!epoch.isCurrent(request)) return;
      for (const r of batch) {
        failed += r.failed;
        if (r.row) out.push(r.row);
      }
    }
    if (!epoch.isCurrent(request)) return;
    rows.value = out;
    failedCount.value = failed;
  } catch (e: unknown) {
    if (!epoch.isCurrent(request)) return;
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    if (epoch.isCurrent(request)) loading.value = false;
  }
}
onMounted(load);
</script>
<style scoped>.hicon { width: 22px; height: 22px; color: var(--brand); }</style>
