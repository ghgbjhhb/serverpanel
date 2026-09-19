<template>
  <PageHead title="服务器" desc="全部机器：点一行进入详情">
    <template #icon><ServerIcon class="hicon" /></template>
    <template #actions>
      <div class="filters">
        <el-input v-model="q" placeholder="搜索名称 / IP" clearable style="width:180px" />
        <el-select v-model="filt" placeholder="状态" clearable style="width:110px">
          <el-option label="在线" value="online" /><el-option label="离线" value="offline" />
        </el-select>
        <el-input v-model="grp" placeholder="分组" clearable style="width:140px" />
        <el-button type="primary" @click="add" :loading="adding">＋ 添加服务器</el-button>
      </div>
    </template>
  </PageHead>
  <div class="card">
    <el-empty v-if="!shown.length" description="还没有服务器，添加第一台" />
    <el-table v-else :data="shown" class="click-rows" style="width:100%" v-loading="loading" @row-click="(r: Server) => $router.push(`/servers/${r.id}`)">
      <el-table-column label="状态" width="90">
        <template #default="{ row }"><span class="st" :class="row.status === 'online' ? 'ok' : 'bad'">{{ row.status === 'online' ? '在线' : '离线' }}</span></template>
      </el-table-column>
      <el-table-column prop="name" label="名称" />
      <el-table-column prop="group" label="分组" width="100" />
      <el-table-column prop="ipv4" label="IP" />
      <el-table-column prop="os" label="系统" />
      <el-table-column label="CPU" width="140">
        <template #default="{ row }"><Meter :val="cpuOf(row)" /></template>
      </el-table-column>
      <el-table-column label="内存" width="140">
        <template #default="{ row }"><Meter :val="memPct(row)" /></template>
      </el-table-column>
      <el-table-column label="心跳" width="110"><template #default="{ row }"><span class="muted" :title="fmtTime(row.last_heartbeat)">{{ ago(row.last_heartbeat) }}</span></template></el-table-column>
    </el-table>
    <p class="muted">点一行进入该机器。</p>
  </div>
  <el-dialog v-model="show" title="一键接入命令" width="560px">
    <p class="muted">去目标服务器以 root 执行，有效期至 Agent 上线（Token 可随时重置）：</p>
    <el-input v-model="cmd" type="textarea" :rows="3" readonly />
    <template #footer>
      <el-button @click="copy">复制命令</el-button>
      <el-button type="primary" :disabled="!newId" @click="enter">进入这台</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import { ElMessage } from "element-plus";
import { Server as ServerIcon } from "lucide-vue-next";
import { api, ago, copyText, errMsg, fmtTime, memPct, type Server } from "../api";
import Meter from "../components/Meter.vue";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
const router = useRouter();
const { servers, refresh } = useServers();
const loading = ref(false);
const show = ref(false); const cmd = ref(""); const newId = ref("");
const adding = ref(false);
const filt = ref(""); const grp = ref(""); const q = ref("");
function cpuOf(s: Server) { return s.last_metrics?.cpu_usage ?? 0; }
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
  adding.value = true;
  try {
    const { data } = await api.post("/servers", { name: "", group: grp.value });
    cmd.value = data.install_cmd; newId.value = data.server?.id || ""; show.value = true; load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "添加失败"));
  } finally {
    adding.value = false;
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
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
.click-rows :deep(.el-table__row) { cursor: pointer; }
.filters { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
@media (max-width: 860px) {
  .filters { display: flex; flex-wrap: wrap; gap: 8px; }
}
</style>
