<template>
  <PageHead title="转发总览" desc="各机器的 realm 端口转发与 frp 映射汇总，点机器进入单机配置">
    <template #icon><Network class="hicon" /></template>
    <template #actions><el-button :loading="loading" @click="load">刷新</el-button></template>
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
        <template #default="{ row }"><el-button size="small" @click="$router.push(`/servers/${row.server_id}/realm`)">去配置</el-button></template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="暂无转发配置，去某台机器新增" />
  </div>
</template>
<script setup lang="ts">
// 网络分组归属页：只做跨机器汇总展示，配置仍在单机 tab（realm/frp 不合并）。
import { onMounted, ref } from "vue";
import { Network } from "lucide-vue-next";
import { ElMessage } from "element-plus";
import { api, errMsg, type RealmRule, type FrpProxy, type Server } from "../api";
import PageHead from "../components/PageHead.vue";
interface Row { server_id: string; server_name: string; realm: number; frp: number; sample: string }
const rows = ref<Row[]>([]);
const loading = ref(false);
async function load() {
  loading.value = true;
  try {
    const { data } = await api.get("/servers");
    const servers = (data.items ?? []) as Server[];
    // 并发 4 拉取各机 realm+frp：串行 N*2 在 10 台以上明显卡顿。
    const out: Row[] = [];
    for (let i = 0; i < servers.length; i += 4) {
      const batch = await Promise.all(servers.slice(i, i + 4).map(async (s) => {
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
