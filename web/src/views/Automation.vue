<template>
  <PageHead title="自动化任务">
    <template #actions>
      <el-button @click="load" :loading="loading">刷新</el-button>
      <el-button type="primary" @click="edit()">新建任务</el-button>
    </template>
  </PageHead>
  <div class="card">
    <el-table :data="rules" v-loading="loading" row-key="id">
      <el-table-column prop="name" label="任务" min-width="150" show-overflow-tooltip />
      <el-table-column label="类型" width="110">
        <template #default="{ row }">{{ row.kind === "recovery" ? "服务自恢复" : "定时命令" }}</template>
      </el-table-column>
      <el-table-column label="目标" min-width="140" show-overflow-tooltip>
        <template #default="{ row }">{{ row.server_ids.map((id: string) => names[id] || id).join("、") }}</template>
      </el-table-column>
      <el-table-column label="间隔" width="90">
        <template #default="{ row }"><span class="mono">{{ row.interval_minutes }}m</span></template>
      </el-table-column>
      <el-table-column label="状态" width="95">
        <template #default="{ row }">
          <el-tag size="small" :type="row.running ? 'warning' : row.enabled ? 'success' : 'info'">
            {{ row.running ? "执行中" : row.enabled ? "已启用" : "已停用" }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="上次执行" width="165">
        <template #default="{ row }"><span class="mono muted">{{ row.last_run ? fmtTime(row.last_run) : "—" }}</span></template>
      </el-table-column>
      <el-table-column label="下次执行" width="165">
        <template #default="{ row }"><span class="mono muted">{{ row.enabled ? fmtTime(row.next_run) : "—" }}</span></template>
      </el-table-column>
      <el-table-column prop="last_result" label="最近结果" min-width="175" show-overflow-tooltip />
      <el-table-column label="操作" width="205" align="right">
        <template #default="{ row }">
          <el-button link type="primary" :disabled="row.running" :loading="runningId === row.id" @click="runNow(row)">立即执行</el-button>
          <el-button link type="primary" :disabled="row.running" :loading="editingId === row.id" @click="edit(row)">编辑</el-button>
          <el-dropdown trigger="click" @command="(cmd: string) => onMore(cmd, row)">
            <el-button link type="primary">更多<el-icon class="el-icon--right"><ArrowDown /></el-icon></el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-if="row.enabled" command="disable">停用</el-dropdown-item>
                <el-dropdown-item v-else :disabled="row.running" command="enable">启用</el-dropdown-item>
                <el-dropdown-item command="history">查看执行记录</el-dropdown-item>
                <el-dropdown-item divided :disabled="row.enabled || row.running" command="delete" class="danger-item">删除</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </template>
      </el-table-column>
    </el-table>
    <el-empty v-if="!loading && !rules.length" description="暂无自动化任务" />
  </div>
  <el-dialog v-model="visible" :title="form.id ? '编辑任务' : '新建任务'" width="min(650px, 95vw)">
    <el-form label-width="94px" @submit.prevent>
      <el-form-item label="任务名称">
        <el-input v-model="form.name" maxlength="128" />
      </el-form-item>
      <el-form-item label="任务类型">
        <el-radio-group v-model="form.kind">
          <el-radio-button value="command">定时命令</el-radio-button>
          <el-radio-button value="recovery">服务自恢复</el-radio-button>
        </el-radio-group>
      </el-form-item>
      <el-form-item label="系统">
        <el-radio-group v-model="form.platform" @change="form.server_ids = []">
          <el-radio-button value="linux">Linux</el-radio-button>
          <el-radio-button value="windows">Windows</el-radio-button>
        </el-radio-group>
      </el-form-item>
      <el-form-item label="目标节点">
        <el-select v-model="form.server_ids" multiple filterable class="full-w" placeholder="选择同一平台的节点">
          <el-option
            v-for="node in candidates"
            :key="node.id"
            :label="node.name + ' · ' + (node.status === 'online' ? '在线' : '离线')"
            :value="node.id"
          />
        </el-select>
        <div class="node-select-foot">
          <el-button link type="primary" @click="selectOnlineCandidates">全选在线节点</el-button>
          <span class="mono" :class="overLimit ? 'over-limit' : 'muted'">已选 {{ form.server_ids.length }} / {{ MAX_SERVERS }}</span>
        </div>
      </el-form-item>
      <el-form-item v-if="form.kind === 'command'" label="执行脚本">
        <el-input
          v-model="form.script"
          type="textarea"
          :rows="7"
          :placeholder="form.platform === 'linux' ? 'Bash 脚本' : 'PowerShell 脚本'"
        />
      </el-form-item>
      <el-form-item v-else label="服务名称" title="仅 stopped/failed 时拉起，按所设间隔重试">
        <el-input
          v-model="form.service"
          :placeholder="form.platform === 'linux' ? '例如 nginx.service' : '例如 Spooler（服务键名）'"
          maxlength="128"
        />
      </el-form-item>
      <el-form-item label="间隔（分钟）" title="按分钟间隔执行；离线节点跳过且不补跑，单规则并发上限 4 台">
        <el-input-number v-model="form.interval_minutes" :min="5" :max="43200" :step="5" />
      </el-form-item>
      <el-form-item label="启用">
        <el-switch v-model="form.enabled" />
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="visible = false">取消</el-button>
      <el-button
        type="primary"
        :loading="saving"
        :disabled="!form.name.trim() || !form.server_ids.length || overLimit"
        @click="save"
      >保存</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import { ArrowDown } from "lucide-vue-next";
import { api, errMsg, fmtTime, type Server } from "../api";
import PageHead from "../components/PageHead.vue";

interface Rule {
  id: string;
  name: string;
  kind: string;
  platform: string;
  server_ids: string[];
  script: string;
  service: string;
  interval_minutes: number;
  enabled: boolean;
  running: boolean;
  next_run: string;
  last_run?: string;
  last_result: string;
}

const MAX_SERVERS = 50;
const router = useRouter();
const rules = ref<Rule[]>([]);
const nodes = ref<Server[]>([]);
const names = computed(() => Object.fromEntries(nodes.value.map((node) => [node.id, node.name])));
const loading = ref(false);
const saving = ref(false);
const visible = ref(false);
const editingId = ref("");
const runningId = ref("");

function empty(): Rule {
  return {
    id: "",
    name: "",
    kind: "command",
    platform: "linux",
    server_ids: [],
    script: "",
    service: "",
    interval_minutes: 60,
    enabled: false,
    running: false,
    next_run: "",
    last_result: "",
  };
}

const form = ref<Rule>(empty());
const candidates = computed(() => nodes.value.filter((node) => node.os.toLowerCase().startsWith(form.value.platform)));
const overLimit = computed(() => form.value.server_ids.length > MAX_SERVERS);
const hasRunning = computed(() => rules.value.some((r) => r.running));

function selectOnlineCandidates() {
  const online = candidates.value.filter((n) => n.status === "online");
  if (!online.length) {
    ElMessage.warning("当前平台暂无在线节点");
    return;
  }
  if (online.length > MAX_SERVERS) {
    form.value.server_ids = online.slice(0, MAX_SERVERS).map((n) => n.id);
    ElMessage.warning(`单条规则最多选择 ${MAX_SERVERS} 台节点，已自动截取前 ${MAX_SERVERS} 台在线节点`);
    return;
  }
  form.value.server_ids = online.map((n) => n.id);
}

let timer: ReturnType<typeof setTimeout> | null = null;
function clearTimer() {
  if (timer !== null) {
    clearTimeout(timer);
    timer = null;
  }
}
function schedulePoll() {
  clearTimer();
  if (visible.value || document.hidden) return;
  const interval = hasRunning.value ? 5000 : 15000;
  timer = setTimeout(() => void load(), interval);
}

async function load() {
  if (loading.value) return;
  loading.value = true;
  try {
    const [a, b] = await Promise.all([
      api.get<{ items: Rule[] }>("/automation"),
      api.get<{ items: Server[] }>("/servers"),
    ]);
    rules.value = a.data.items || [];
    nodes.value = b.data.items || [];
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "加载自动化任务失败"));
  } finally {
    loading.value = false;
    schedulePoll();
  }
}

async function edit(row?: Rule, enable = false) {
  if (!row) {
    form.value = empty();
    visible.value = true;
    return;
  }
  if (editingId.value) return;
  editingId.value = row.id;
  try {
    const { data } = await api.get<Rule>("/automation/" + encodeURIComponent(row.id));
    form.value = {
      ...data,
      server_ids: [...(data.server_ids || [])],
      enabled: enable || data.enabled,
    };
    visible.value = true;
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "获取任务详情失败"));
  } finally {
    editingId.value = "";
  }
}

async function save() {
  const data = form.value;
  if (data.server_ids.length > MAX_SERVERS) {
    ElMessage.error(`单条规则最多选择 ${MAX_SERVERS} 台节点`);
    return;
  }
  if (data.enabled) {
    try {
      await ElMessageBox.confirm(
        `确认启用「${data.name}」？将按设定间隔在 ${data.server_ids.length} 台节点执行${data.kind === "recovery" ? "服务恢复。" : "脚本。"}`,
        "启用自动化",
        { type: "warning", confirmButtonText: "确认", cancelButtonText: "取消" }
      );
    } catch {
      return;
    }
  }
  saving.value = true;
  try {
    if (data.id) await api.put("/automation/" + encodeURIComponent(data.id), { ...data, confirm: true });
    else await api.post("/automation", { ...data, confirm: true });
    visible.value = false;
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "保存失败"));
  } finally {
    saving.value = false;
  }
}

async function runNow(row: Rule) {
  try {
    await ElMessageBox.confirm(
      `立即在 ${row.server_ids.length} 台节点执行「${row.name}」？不影响原有定时计划。`,
      "立即执行",
      { type: "warning", confirmButtonText: "执行", cancelButtonText: "取消" }
    );
  } catch {
    return;
  }
  runningId.value = row.id;
  try {
    await api.post("/automation/" + encodeURIComponent(row.id) + "/run");
    ElMessage.success("已触发执行");
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "触发失败"));
  } finally {
    runningId.value = "";
  }
}

async function disable(row: Rule) {
  try {
    await api.post("/automation/" + encodeURIComponent(row.id) + "/disable");
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "停用失败"));
  }
}

async function remove(row: Rule) {
  try {
    await ElMessageBox.confirm(`删除「${row.name}」？`, "删除任务", { type: "warning" });
  } catch {
    return;
  }
  try {
    await api.delete("/automation/" + encodeURIComponent(row.id));
    await load();
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "删除失败"));
  }
}

function onMore(cmd: string, row: Rule) {
  if (cmd === "disable") void disable(row);
  else if (cmd === "enable") void edit(row, true);
  else if (cmd === "history") void router.push({ path: "/tasks", query: { kind: row.kind === "recovery" ? "recovery" : "automation" } });
  else if (cmd === "delete") void remove(row);
}

function onVisibilityChange() {
  if (document.hidden) clearTimer();
  else void load();
}

watch(visible, () => schedulePoll());

onMounted(() => {
  document.addEventListener("visibilitychange", onVisibilityChange);
  void load();
});
onBeforeUnmount(() => {
  clearTimer();
  document.removeEventListener("visibilitychange", onVisibilityChange);
});
</script>

<style scoped>
.full-w { width: 100%; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-variant-numeric: tabular-nums; }
.node-select-foot { display: flex; align-items: center; justify-content: space-between; width: 100%; margin-top: 4px; font-size: 12px; }
.over-limit { color: var(--bad); font-weight: 600; }
:deep(.danger-item:not(.is-disabled)) { color: var(--bad); }
</style>
