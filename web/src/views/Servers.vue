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
  <div class="card">
    <el-empty v-if="!shown.length" :description="servers.length ? '没有匹配的服务器，试试清空筛选' : '还没有服务器，添加第一台'">
      <el-button v-if="!servers.length" type="primary" @click="add">＋ 添加服务器</el-button>
    </el-empty>
    <el-table v-else :data="shown" class="click-rows" style="width:100%" v-loading="loading" @row-click="(r: Server) => $router.push(`/servers/${r.id}`)">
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
  <el-dialog v-model="show" title="一键接入命令" width="560px">
    <p class="muted">去目标机以 root 执行：</p>
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <template #footer>
      <el-button @click="copy">复制命令</el-button>
      <el-button type="primary" :disabled="!newId" @click="enter">进入这台</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="renShow" title="重命名" width="400px">
    <el-input v-model="renName" maxlength="60" show-word-limit placeholder="服务器名称" @keyup.enter="confirmRename" />
    <template #footer>
      <el-button @click="renShow = false">取消</el-button>
      <el-button type="primary" :loading="renBusy" @click="confirmRename">保存</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { Server as ServerIcon } from "lucide-vue-next";
import { api, ago, copyText, errMsg, fmtTime, memPct, type Server } from "../api";
import Meter from "../components/Meter.vue";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { useServers } from "../composables/useServers";
const router = useRouter();
const { servers, refresh, failed } = useServers();
const loading = ref(false);
const show = ref(false); const cmd = ref(""); const newId = ref("");
const adding = ref(false);
const filt = ref(""); const grp = ref(""); const q = ref("");
const masterVer = ref("");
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
    cmd.value = data.install_cmd; newId.value = data.server?.id || "";
    showAdd.value = false; show.value = true; load();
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
  renId.value = row.id; renName.value = row.name || "";
  renShow.value = true;
}
async function confirmRename() {
  const name = renName.value.trim();
  if (!name) { ElMessage.warning("名称不能为空"); return; }
  renBusy.value = true;
  try {
    await api.patch(`/servers/${renId.value}`, { name });
    renShow.value = false; load();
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
@media (max-width: 860px) {
  .filters { display: flex; flex-wrap: wrap; gap: 8px; }
}
</style>
