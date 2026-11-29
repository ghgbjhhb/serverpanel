<template>
  <PageHead title="任务中心" desc="统一查看远程任务、文件传输、部署及面板维护状态">
    <template #actions>
      <el-button :loading="loading" @click="load">刷新列表</el-button>
    </template>
  </PageHead>
  <div v-if="lifecycle.length" class="card" style="margin-bottom:16px">
    <h3>面板维护任务</h3>
    <div v-for="item in lifecycle" :key="item.name" class="lifecycle-row">
      <div class="lifecycle-line">
        <strong>{{ item.name }}</strong><el-tag size="small" :type="tagType(item.phase)">{{ stateLabel(item.phase) }}</el-tag>
        <span v-if="item.version">{{ item.version }}</span>
        <span class="muted">{{ item.updated_at ? fmtTime(item.updated_at) : '' }}</span>
      </div>
      <p class="muted lifecycle-msg">{{ item.message }}</p>
    </div>
  </div>
  <div class="card">
    <div style="display:flex;align-items:center;gap:10px;margin-bottom:12px;flex-wrap:wrap">
      <el-select v-model="kind" clearable placeholder="全部任务" style="width:150px">
        <el-option v-for="(label,value) in kinds" :key="value" :value="value" :label="label" />
      </el-select>
      <el-select v-model="state" clearable placeholder="全部状态" style="width:150px">
        <el-option v-for="value in states" :key="value" :value="value" :label="stateLabel(value)" />
      </el-select>
      <span class="muted" style="font-size:12px">最近 100 项；保留 7 天。远端命令状态以最近一次查询为准。</span>
    </div>
    <el-table :data="filtered" v-loading="loading" row-key="id">
      <el-table-column label="类型" width="125"><template #default="{ row }">{{ kinds[row.kind] || row.kind }}</template></el-table-column>
      <el-table-column label="目标" min-width="180" show-overflow-tooltip><template #default="{ row }">{{ names[row.target] || row.target }}</template></el-table-column>
      <el-table-column label="状态" width="110"><template #default="{ row }"><el-tag size="small" :type="tagType(row.state)">{{ stateLabel(row.state) }}</el-tag></template></el-table-column>
      <el-table-column label="进度" width="145" class-name="progress-cell"><template #default="{ row }"><el-progress v-if="row.progress >= 0" :percentage="row.progress" :show-text="true" /><span v-else class="muted">—</span></template></el-table-column>
      <el-table-column label="最近更新" min-width="165"><template #default="{ row }">{{ fmtTime(row.updated_at) }}</template></el-table-column>
      <el-table-column label="操作" width="100"><template #default="{ row }"><el-button link type="primary" @click="open(row)">详情</el-button></template></el-table-column>
    </el-table>
  </div>
  <el-dialog v-model="visible" title="任务详情" width="min(800px, 95vw)">
    <template v-if="detail">
      <p><strong>{{ kinds[detail.task.kind] || detail.task.kind }}</strong> · {{ stateLabel(detail.task.state) }} <span v-if="detail.task.exit !== null">（退出码 {{ detail.task.exit }}）</span></p>
      <p class="muted" style="overflow-wrap:anywhere">{{ detail.task.id }}</p>
      <p v-if="detail.task.message">{{ detail.task.message }}</p>
      <el-alert v-if="detail.notice" :title="detail.notice" type="warning" :closable="false" />
      <pre class="task-log">{{ detail.log || "暂无执行日志" }}</pre>
    </template>
    <template #footer><el-button :loading="detailBusy" @click="refreshDetail">刷新状态与日志</el-button><el-button @click="visible=false">关闭</el-button></template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ElMessage } from "element-plus";
import { api, errMsg, fmtTime, type Server } from "../api";
import PageHead from "../components/PageHead.vue";

interface Task { id:string; kind:string; target:string; state:string; progress:number; exit:number|null; message:string; updated_at:string }
interface Lifecycle { phase:string; message:string; version?:string; updated_at?:string }
interface Detail {task:Task; log:string; notice?:string}
const kinds:Record<string,string>={command:"远程命令",transfer:"文件传输",deploy:"构建部署",deploy_apply:"部署执行",automation:"定时命令",recovery:"服务自恢复"};
const labels:Record<string,string>={running:"执行中",completed:"完成",failed:"失败",scheduled:"已调度",interrupted:"已中断",preparing:"准备中",waiting_dns:"等待 DNS",transferring:"传输中",activating:"接管中",restarting:"重启中",rolling_back:"回滚中",rolled_back:"已回滚",needs_attention:"需人工检查"};
const rows=ref<Task[]>([]);
const lifecycle=ref<(Lifecycle & {name:string})[]>([]);
const names=ref<Record<string,string>>({});
const kind=ref("");
const state=ref("");
const loading=ref(false);
const visible=ref(false);
const detail=ref<Detail>();
const selected=ref("");
const detailBusy=ref(false);
const states=computed(()=>[...new Set(rows.value.map(row=>row.state))]);
const filtered=computed(()=>rows.value.filter(row=>(!kind.value || row.kind===kind.value)&&(!state.value || row.state===state.value)));
function stateLabel(s:string){return labels[s]||s;}
function tagType(s:string){return s==="completed"?"success": ["failed","interrupted","needs_attention","rolled_back"].includes(s)?"danger":s==="running"?"primary":"info";}
async function load(){
  if(loading.value)return;
  loading.value=true;
  try{
    const {data}=await api.get<{items:Task[];upgrade:Lifecycle;migration:Lifecycle}>("/tasks");
    rows.value=data.items||[];
    lifecycle.value=[{name:"面板升级",...data.upgrade},{name:"面板迁移",...data.migration}].filter(item=>item.phase);
  }catch(e:unknown){ElMessage.error(errMsg(e,"加载任务失败"));}
  finally{loading.value=false;}
}
async function refreshDetail(){
  if(detailBusy.value||!selected.value)return;
  const id=selected.value;
  detailBusy.value=true;
  try{
    const {data}=await api.get<Detail>("/tasks/"+encodeURIComponent(id));
    if(selected.value===id)detail.value=data;
    const index=rows.value.findIndex(row=>row.id===id);
    if(index>=0)rows.value[index]=data.task;
  }catch(e:unknown){ElMessage.error(errMsg(e,"查询任务失败"));}
  finally{detailBusy.value=false;}
}
function open(row:Task){selected.value=row.id;detail.value={task:row,log:""};visible.value=true;void refreshDetail();}
let timer:ReturnType<typeof setInterval>;
onMounted(async()=>{
  void load();
  try{const {data}=await api.get<{items:Server[]}>("/servers"); names.value=Object.fromEntries(data.items.map(node=>[node.id,node.name]));}catch{/* task IDs remain visible */}
  timer=setInterval(()=>{if(visible.value&&detail.value?.task.state==="running")void refreshDetail();else if(!visible.value)void load();},2000);
});
onBeforeUnmount(()=>clearInterval(timer));
</script>
<style scoped>
.lifecycle-row { padding: 12px 0; border-bottom: 1px solid var(--border); }
.lifecycle-row:last-child { border-bottom: 0; padding-bottom: 2px; }
.lifecycle-line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.lifecycle-msg { margin: 6px 0 0; overflow-wrap: anywhere; line-height: 1.6; }
:deep(.el-table .progress-cell .cell) { padding-right: 18px; }
.task-log { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 50vh; overflow: auto; background: var(--term-bg); color: var(--term-fg); border: 1px solid var(--border); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; padding: 12px; border-radius: 6px; font-size: 12px; line-height: 1.6; }
</style>
