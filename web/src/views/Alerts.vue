<template>
  <PageHead title="告警" desc="离线、CPU / 内存 / 磁盘超线在此出现；阈值在下方规则区配置">
    <template #icon><ShieldAlert class="hicon" /></template>
    <template #actions>
      <el-radio-group v-model="status" size="small" @change="load">
        <el-radio-button label="firing">进行中</el-radio-button>
        <el-radio-button label="resolved">已恢复</el-radio-button>
        <el-radio-button label="acked">已确认</el-radio-button>
        <el-radio-button label="all">全部</el-radio-button>
      </el-radio-group>
    </template>
  </PageHead>
  <el-alert v-if="mutedUntil" type="warning" :closable="false" show-icon style="margin-bottom:14px">
    <template #title>
      维护静默中（至 {{ fmtTime(mutedUntil) }}）：期间不触发新告警，恢复判定不受影响。
      <el-button size="small" style="margin-left:12px" @click="setMute(null)">立即解除静默</el-button>
    </template>
  </el-alert>
  <div class="card">
    <el-table :data="rows" v-loading="loading">
      <el-table-column label="级别" width="90">
        <template #default="{ row }"><span class="st" :class="row.status === 'firing' ? 'bad' : 'ok'">{{ kindName(row.kind) }}</span></template>
      </el-table-column>
      <el-table-column label="服务器" width="200">
        <template #default="{ row }">
          <span v-if="row.server_id === 'master'">Master 本机</span>
          <a v-else class="go" @click.prevent="$router.push(`/servers/${row.server_id}`)">{{ names[row.server_id] || row.server_id }}</a>
        </template>
      </el-table-column>
      <el-table-column prop="message" label="内容" />
      <el-table-column prop="status" label="状态" width="90" />
      <el-table-column label="触发时间" width="180"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      <el-table-column label="恢复时间" width="180"><template #default="{ row }"><span class="muted">{{ row.resolved_at ? fmtTime(row.resolved_at) : '—' }}</span></template></el-table-column>
      <el-table-column label="操作" width="100">
        <template #default="{ row }">
          <el-button v-if="row.status === 'firing'" size="small" @click="ack(row)">确认</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rows.length" description="没有告警" />
    <el-pagination v-if="total > size" :current-page="page" :page-size="size" :total="total"
      layout="prev, pager, next" style="margin-top:12px;justify-content:flex-end" @current-change="goto" />
    <p class="muted">确认只表示已知晓，不代表指标恢复；真正恢复后才记录恢复日期。Webhook / Telegram 触发及恢复通知在维护设置中配置，默认关闭。Master 磁盘与证书只读巡检也在此显示。</p>
  </div>
  <div class="card" style="margin-top:14px">
    <h3>告警规则（全局阈值）</h3>
    <el-form :inline="true" :model="cfg">
      <el-form-item label="CPU %"><el-input-number v-model="cfg.cpu_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="内存 %"><el-input-number v-model="cfg.mem_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="磁盘 %"><el-input-number v-model="cfg.disk_warn" :min="1" :max="100" /></el-form-item>
      <el-form-item label="去抖次数">
        <el-input-number v-model="cfg.alert_streak" :min="1" :max="10" />
        <span class="muted" style="margin-left:8px">连续 N 次超限才告警、连续 N 次恢复才解除</span>
      </el-form-item>
      <el-form-item label="证书阈值">
        <el-input-number v-model="cfg.cert_warn_days" :min="1" :max="365" />
        <span class="muted" style="margin-left:8px">站点证书剩余天数低于此值告警</span>
      </el-form-item>
      <el-form-item>
        <el-button type="primary" :loading="cfgBusy" @click="saveCfg">保存规则</el-button>
        <el-button :disabled="!!mutedUntil" @click="setMute(hoursFromNow(2))">静默 2 小时</el-button>
      </el-form-item>
    </el-form>
    <p class="muted">保存后对全部机器生效；回落 5 个点自动恢复。做运维（重启/换线）前点「静默 2 小时」可避免告警轰炸。</p>
  </div>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { ShieldAlert } from "lucide-vue-next";
import { api, errMsg, fmtTime, type AlertItem } from "../api";
import PageHead from "../components/PageHead.vue";
import { useServers } from "../composables/useServers";
const rows = ref<(AlertItem & { resolved_at?: string | null })[]>([]);
const names = ref<Record<string, string>>({});
const { servers } = useServers();
function syncNames() {
  const m: Record<string, string> = {};
  for (const x of servers.value) m[x.id] = x.name;
  names.value = m;
}
watch(servers, syncNames, { immediate: true });
const status = ref("firing");
const loading = ref(false);
const page = ref(1);
const size = ref(100);
const total = ref(0);
let timer = 0;
const kinds: Record<string, string> = { cpu: "CPU", mem: "内存", disk: "磁盘", offline: "离线", master_disk: "主机磁盘", tls_cert: "证书", cert: "站点证书", service: "服务" };
function kindName(k: string) {
  return kinds[k] || k;
}
async function load() {
  if (document.hidden) return;
  loading.value = true;
  try {
    const { data } = await api.get("/alerts", { params: { status: status.value, page: page.value, size: size.value } });
    rows.value = data.items ?? [];
    // 后端未返总数时按“满页即可能还有”估算，保证分页可用。
    total.value = data.total ?? (rows.value.length === size.value ? page.value * size.value + 1 : (page.value - 1) * size.value + rows.value.length);
    syncNames();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载失败"));
  } finally {
    loading.value = false;
  }
}
function goto(p: number) { page.value = p; load(); }
async function ack(row: AlertItem) {
  try { await api.post(`/alerts/${row.id}/ack`); load(); }
  catch (e: unknown) { ElMessage.error(errMsg(e, "确认失败")); }
}
// 告警规则（全局阈值）：从设置页搬来，看和配在同一处。
const cfg = ref({ cpu_warn: 90, mem_warn: 90, disk_warn: 90, alert_streak: 2, cert_warn_days: 30 });
const cfgBusy = ref(false);
const mutedUntil = ref<string | null>(null);
function hoursFromNow(h: number): string {
  return new Date(Date.now() + h * 3600000).toISOString();
}
async function loadCfg() {
  try {
    const { data } = await api.get("/settings");
    cfg.value = {
      cpu_warn: data.cpu_warn, mem_warn: data.mem_warn, disk_warn: data.disk_warn,
      alert_streak: data.alert_streak ?? 2, cert_warn_days: data.cert_warn_days ?? 30,
    };
    // 过期静默后端会归一化为 null，这里原样展示。
    mutedUntil.value = data.mute_until ?? null;
  } catch { /* ignore */ }
}
async function saveCfg() {
  cfgBusy.value = true;
  try {
    const { data } = await api.get("/settings");
    await api.put("/settings", { ...data, ...cfg.value });
    ElMessage.success("规则已保存");
    loadCfg();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    cfgBusy.value = false;
  }
}
async function setMute(until: string | null) {
  cfgBusy.value = true;
  try {
    const { data } = await api.get("/settings");
    await api.put("/settings", { ...data, mute_until: until });
    ElMessage.success(until ? "已开启 2 小时维护静默" : "已解除静默");
    loadCfg();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "操作失败"));
  } finally {
    cfgBusy.value = false;
  }
}
onMounted(() => { load(); loadCfg(); timer = window.setInterval(load, 15000); });
onUnmounted(() => window.clearInterval(timer));
</script>
<style scoped>
.hicon { width: 22px; height: 22px; color: var(--brand); }
</style>
