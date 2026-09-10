<template>
  <div v-if="s">
    <div class="page-head">
      <h1>{{ s.name }} <span class="st" :class="s.status === 'online' ? 'ok' : 'bad'">{{ s.status === 'online' ? '在线' : '离线' }}</span> <span v-if="s.status !== 'online'" class="muted">快照 {{ ago(s.last_heartbeat) }}，仅供参考</span></h1>
      <div>
        <el-button :disabled="s.status !== 'online'" @click="$router.push(`/terminal/${s.id}`)">终端</el-button>
        <el-button :disabled="s.status !== 'online'" @click="$router.push(`/realm/${s.id}`)">转发</el-button>
        <el-button :disabled="s.status !== 'online'" @click="$router.push(`/firewall/${s.id}`)">防火墙</el-button>
        <el-button :disabled="s.status !== 'online'" @click="$router.push(`/logs/${s.id}`)">日志</el-button>
        <el-button :disabled="s.status !== 'online'" @click="restartAgent">重启Agent</el-button>
      </div>
    </div>
    <div class="card"><h3>基础信息</h3>
      <el-descriptions :column="3" border>
        <el-descriptions-item label="主机名">{{ s.hostname || "—" }}</el-descriptions-item>
        <el-descriptions-item label="IPv4">{{ s.ipv4 || "—" }}</el-descriptions-item>
        <el-descriptions-item label="IPv6">{{ s.ipv6 || "—" }}</el-descriptions-item>
        <el-descriptions-item label="系统">{{ s.os || "—" }}</el-descriptions-item>
        <el-descriptions-item label="架构">{{ s.arch || "—" }}</el-descriptions-item>
        <el-descriptions-item label="Agent">{{ s.agent_version || "—" }}</el-descriptions-item>
        <el-descriptions-item label="CPU 型号">{{ s.cpu_model || "—" }}</el-descriptions-item>
        <el-descriptions-item label="CPU 核数">{{ s.cpu_cores || "—" }}</el-descriptions-item>
        <el-descriptions-item label="内存总量">{{ s.mem_total ? fmtBytes(s.mem_total) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="运行时间">{{ fmtUptime(s.boot_time) }}</el-descriptions-item>
        <el-descriptions-item label="累计上行">{{ lm ? fmtBytes(lm.net_total_tx) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="累计下行">{{ lm ? fmtBytes(lm.net_total_rx) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="CPU">{{ lm ? lm.cpu_usage.toFixed(1) + "%" : "—" }}</el-descriptions-item>
        <el-descriptions-item label="内存">{{ lm ? fmtBytes(lm.mem_used) + " / " + fmtBytes(lm.mem_total) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="负载">{{ lm ? `${lm.load1.toFixed(2)} / ${lm.load5.toFixed(2)} / ${lm.load15.toFixed(2)}` : "—" }}</el-descriptions-item>
        <el-descriptions-item label="上行">{{ lm ? fmtBps(lm.net_tx_bps) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="下行">{{ lm ? fmtBps(lm.net_rx_bps) : "—" }}</el-descriptions-item>
        <el-descriptions-item label="最后心跳">{{ fmtTime(s.last_heartbeat) }}</el-descriptions-item>
      </el-descriptions>
    </div>
    <div class="card" style="margin-top:14px"><h3>历史曲线
      <el-radio-group v-model="range" size="small" style="margin-left:12px" @change="draw">
        <el-radio-button label="1h" /><el-radio-button label="6h" /><el-radio-button label="24h" /><el-radio-button label="7d" />
      </el-radio-group></h3>
      <div ref="chart" style="height:240px"></div>
    </div>
    <div class="two">
      <div class="card"><h3>磁盘</h3>
        <el-table :data="lm?.disks ?? []" size="small"><el-table-column prop="path" label="挂载" /><el-table-column label="已用/总量"><template #default="{ row }">{{ fmtBytes(row.used) }} / {{ fmtBytes(row.total) }}</template></el-table-column><el-table-column label="使用率"><template #default="{ row }">{{ row.usage.toFixed(0) }}%</template></el-table-column></el-table>
      </div>
      <div class="card"><h3>服务状态</h3>
        <el-table :data="svcRows" size="small"><el-table-column prop="name" label="服务" /><el-table-column label="状态"><template #default="{ row }"><span class="st" :class="row.ok ? 'ok' : 'bad'">{{ row.status }}</span></template></el-table-column></el-table>
      </div>
      <div class="card"><h3>进程 Top</h3>
        <el-table :data="lm?.procs ?? []" size="small"><el-table-column prop="pid" label="PID" width="80" /><el-table-column prop="name" label="进程" /><el-table-column label="CPU%"><template #default="{ row }">{{ row.cpu.toFixed(1) }}</template></el-table-column><el-table-column label="MEM%"><template #default="{ row }">{{ row.mem.toFixed(1) }}</template></el-table-column></el-table>
      </div>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { useRoute } from "vue-router";
import * as echarts from "echarts";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, ago, fmtAxis, fmtBps, fmtBytes, fmtTime, fmtUptime, type Server } from "../api";
const route = useRoute();
const s = ref<Server | null>(null);
const chart = ref<HTMLDivElement>();
const range = ref("24h");
let ch: echarts.ECharts | null = null;
let timer = 0;
const lm = computed(() => s.value?.last_metrics);
const svcRows = computed(() => Object.entries(lm.value?.services ?? {}).map(([name, status]) => ({ name, status, ok: status === "active" || status === "running" })));
async function restartAgent() {
  try {
    await ElMessageBox.confirm("重启该服务器的 Agent？约 5 秒后自动重连。", "确认", { type: "warning" });
    await api.post(`/servers/${s.value!.id}/restart`);
    ElMessage.success("已下发，等待重连");
  } catch (e: any) {
    if (e !== "cancel") ElMessage.error(e.response?.data?.error || "下发失败");
  }
}
async function load() {
  const { data } = await api.get(`/servers/${route.params.id}`);
  s.value = data; draw();
}
async function draw() {
  if (!s.value || !ch) return;
  const m = await api.get(`/servers/${s.value.id}/metrics`, { params: { range: range.value } });
  const rows = m.data.items ?? [];
  ch.setOption({
    tooltip: { trigger: "axis" }, legend: {}, grid: { left: 44, right: 12, top: 30, bottom: 24 },
    xAxis: { type: "category", data: rows.map((r: any) => fmtAxis(r.created_at)) },
    yAxis: { type: "value", max: 100 },
    series: [
      { name: "CPU%", type: "line", smooth: true, showSymbol: false, data: rows.map((r: any) => +r.cpu_usage.toFixed(1)), lineStyle: { color: "#4f46e5", width: 2 }, areaStyle: { color: "#4f46e522" } },
      { name: "内存%", type: "line", smooth: true, showSymbol: false, data: rows.map((r: any) => +r.memory_usage.toFixed(1)), lineStyle: { color: "#10b981", width: 2 } }
    ]
  });
}
onMounted(async () => { ch = echarts.init(chart.value!); await load(); timer = window.setInterval(load, 15000); });
onUnmounted(() => { window.clearInterval(timer); ch?.dispose(); });
</script>
<style scoped>.two { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 14px; margin-top: 14px; }</style>