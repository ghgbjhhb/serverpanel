<template>
  <div>
    <el-button type="primary" @click="add">Add Server</el-button>
    <el-dialog v-model="showCmd" title="One-key install">
      <el-input v-model="cmd" type="textarea" :rows="3" readonly />
      <template #footer><el-button @click="copy">Copy</el-button></template>
    </el-dialog>
    <el-row :gutter="12" style="margin-top:12px">
      <el-col :span="8" v-for="s in servers" :key="s.id">
        <el-card>
          <template #header>{{ s.name }} <el-tag :type="s.status==='online'?'success':'danger'">{{ s.status }}</el-tag></template>
          <div>{{ s.ipv4 }} {{ s.os }} {{ s.arch }}</div>
          <el-button-group>
            <el-button @click="$router.push(`/terminal/${s.id}`)">Terminal</el-button>
            <el-button @click="$router.push(`/realm/${s.id}`)">Realm</el-button>
            <el-button @click="$router.push(`/firewall/${s.id}`)">Firewall</el-button>
          </el-button-group>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ElMessage } from "element-plus";
import { api } from "../api";

const servers = ref<any[]>([]);
const showCmd = ref(false);
const cmd = ref("");

async function load() {
  const { data } = await api.get("/servers");
  servers.value = data.items ?? [];
}
async function add() {
  const { data } = await api.post("/servers", { name: "server-" + Date.now() });
  cmd.value = data.install_cmd;
  showCmd.value = true;
  load();
}
function copy() {
  navigator.clipboard.writeText(cmd.value);
  ElMessage.success("copied");
}
onMounted(load);
</script>
