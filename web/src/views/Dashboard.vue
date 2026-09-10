<template>
  <div>
    <el-row :gutter="12">
      <el-col :span="6" v-for="s in stats" :key="s.label">
        <el-card><div>{{ s.label }}</div><b>{{ s.value }}</b></el-card>
      </el-col>
    </el-row>
    <el-card style="margin-top:12px"><div ref="chart" style="height:300px" /></el-card>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import * as echarts from "echarts";
import { api } from "../api";

const stats = ref<{label:string;value:any}[]>([]);
const chart = ref<HTMLDivElement>();

onMounted(async () => {
  const { data } = await api.get("/servers");
  const items = data.items ?? [];
  const online = items.filter((s: any) => s.status === "online").length;
  stats.value = [
    { label: "Total", value: items.length },
    { label: "Online", value: online },
    { label: "Offline", value: items.length - online }
  ];
  const c = echarts.init(chart.value!);
  c.setOption({ xAxis: { type: "category", data: items.map((s: any) => s.name) }, yAxis: {}, series: [{ type: "bar", data: items.map(() => 1) }] });
});
</script>
