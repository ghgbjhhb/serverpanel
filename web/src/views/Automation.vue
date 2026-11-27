<template>
  <PageHead title="自动化任务" desc="批量执行定时脚本，或对指定服务进行故障恢复">
    <template #actions>
      <el-button @click="load" :loading="loading">刷新</el-button>
      <el-button type="primary" @click="edit()">新建任务</el-button>
    </template>
  </PageHead>
  <div class="card">
    <p class="muted" style="margin-top:0;font-size:13px">按分钟间隔执行，离线节点跳过，不补跑历史任务。每条规则最多同时执行 4 台节点，停用后不再下发新命令；已发出的命令允许完成。</p>
    <el-table :data="rules" v-loading="loading" row-key="id">
      <el-table-column prop="name" label="任务" min-width="155" show-overflow-tooltip />
      <el-table-column label="类型" width="120"><template #default="{row}">{{ row.kind==='recovery'?'服务自恢复':'定时命令' }}</template></el-table-column>
      <el-table-column label="目标" min-width="140" show-overflow-tooltip><template #default="{row}">{{ row.server_ids.map((id:string)=>names[id]||id).join('、') }}</template></el-table-column>
      <el-table-column label="间隔" width="95"><template #default="{row}">{{ row.interval_minutes }} 分钟</template></el-table-column>
      <el-table-column label="状态" width="100"><template #default="{row}"><el-tag size="small" :type="row.running?'warning':row.enabled?'success':'info'">{{ row.running?'执行中':row.enabled?'已启用':'已停用' }}</el-tag></template></el-table-column>
      <el-table-column label="下次执行" min-width="165"><template #default="{row}">{{ row.enabled?fmtTime(row.next_run):'—' }}</template></el-table-column>
      <el-table-column prop="last_result" label="最近结果" min-width="190" show-overflow-tooltip />
      <el-table-column label="操作" width="190"><template #default="{row}">
        <el-button link type="primary" :disabled="row.running" @click="edit(row)">编辑</el-button>
        <el-button v-if="row.enabled" link type="warning" @click="disable(row)">停用</el-button>
        <el-button v-else link type="primary" :disabled="row.running" @click="edit(row,true)">启用</el-button>
        <el-button link type="danger" :disabled="row.enabled||row.running" @click="remove(row)">删除</el-button>
      </template></el-table-column>
    </el-table>
    <p class="muted" style="font-size:12px">执行结果可在 <router-link to="/tasks">任务中心</router-link> 查看。服务正常时不重复写入执行日志。</p>
  </div>
  <el-dialog v-model="visible" :title="form.id?'编辑任务':'新建任务'" width="min(650px,95vw)">
    <el-form label-width="94px" @submit.prevent>
      <el-form-item label="任务名称"><el-input v-model="form.name" maxlength="128" /></el-form-item>
      <el-form-item label="任务类型">
        <el-radio-group v-model="form.kind"><el-radio-button value="command">定时命令</el-radio-button><el-radio-button value="recovery">服务自恢复</el-radio-button></el-radio-group>
      </el-form-item>
      <el-form-item label="系统">
        <el-radio-group v-model="form.platform" @change="form.server_ids=[]"><el-radio-button value="linux">Linux</el-radio-button><el-radio-button value="windows">Windows</el-radio-button></el-radio-group>
      </el-form-item>
      <el-form-item label="目标节点">
        <el-select v-model="form.server_ids" multiple filterable style="width:100%" placeholder="选择同一平台的节点">
          <el-option v-for="node in candidates" :key="node.id" :label="node.name+' · '+(node.status==='online'?'在线':'离线')" :value="node.id" />
        </el-select>
        <el-button link @click="form.server_ids=candidates.map(node=>node.id)">全选当前平台</el-button>
      </el-form-item>
      <el-form-item v-if="form.kind==='command'" label="执行脚本">
        <el-input v-model="form.script" type="textarea" :rows="7" :placeholder="form.platform==='linux'?'Bash 脚本':'PowerShell 脚本'" />
      </el-form-item>
      <el-form-item v-else label="服务名称">
        <el-input v-model="form.service" :placeholder="form.platform==='linux'?'例如 nginx.service':'例如 Spooler（服务键名）'" maxlength="128" />
        <p class="muted" style="font-size:12px;line-height:1.6;margin:4px 0">仅在服务明确停止或失败时启动恢复，其他状态不强制重启。下一次尝试按所设间隔进行，不会连续重启。</p>
      </el-form-item>
      <el-form-item label="间隔（分钟）"><el-input-number v-model="form.interval_minutes" :min="5" :max="43200" :step="5" /></el-form-item>
      <el-form-item label="启用"><el-switch v-model="form.enabled" /><span class="muted" style="margin-left:8px">保存后在下个间隔开始执行</span></el-form-item>
    </el-form>
    <template #footer><el-button @click="visible=false">取消</el-button><el-button type="primary" :loading="saving" :disabled="!form.name.trim()||!form.server_ids.length" @click="save">保存</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg, fmtTime, type Server } from "../api";
import PageHead from "../components/PageHead.vue";

interface Rule {
  id:string; name:string; kind:string; platform:string; server_ids:string[]; script:string; service:string;
  interval_minutes:number; enabled:boolean; running:boolean; next_run:string; last_run?:string; last_result:string;
}
const rules=ref<Rule[]>([]);
const nodes=ref<Server[]>([]);
const names=computed(()=>Object.fromEntries(nodes.value.map(node=>[node.id,node.name])));
const loading=ref(false);
const saving=ref(false);
const visible=ref(false);
function empty():Rule{return {id:"",name:"",kind:"command",platform:"linux",server_ids:[],script:"",service:"",interval_minutes:60,enabled:false,running:false,next_run:"",last_result:""};}
const form=ref<Rule>(empty());
const candidates=computed(()=>nodes.value.filter(node=>node.os.toLowerCase().startsWith(form.value.platform)));
async function load(){
  if(loading.value)return;
  loading.value=true;
  try {
    const [a,b]=await Promise.all([api.get<{items:Rule[]}>("/automation"),api.get<{items:Server[]}>("/servers")]);
    rules.value=a.data.items||[];
    nodes.value=b.data.items||[];
  }catch(e:unknown){ElMessage.error(errMsg(e,"加载自动化任务失败"));}
  finally{loading.value=false;}
}
function edit(row?:Rule,enable=false){
  form.value=row?{...row,server_ids:[...row.server_ids],enabled:enable||row.enabled}:empty();
  visible.value=true;
}
async function save(){
  const data=form.value;
  if(data.enabled){
    try{await ElMessageBox.confirm("确认启用「"+data.name+"」？将按设定间隔在 "+data.server_ids.length+" 台节点执行"+(data.kind==="recovery"?"服务恢复。":"脚本。"),"启用自动化",{type:"warning",confirmButtonText:"确认",cancelButtonText:"取消"});}
    catch{return;}
  }
  saving.value=true;
  try{
    if(data.id)await api.put("/automation/"+data.id,{...data,confirm:true});
    else await api.post("/automation",{...data,confirm:true});
    visible.value=false;
    await load();
  }catch(e:unknown){ElMessage.error(errMsg(e,"保存失败"));}
  finally{saving.value=false;}
}
async function disable(row:Rule){
  try{await api.post("/automation/"+row.id+"/disable");await load();}
  catch(e:unknown){ElMessage.error(errMsg(e,"停用失败"));}
}
async function remove(row:Rule){
  try{await ElMessageBox.confirm("删除「"+row.name+"」？","删除任务",{type:"warning"});}
  catch{return;}
  try{await api.delete("/automation/"+row.id);await load();}
  catch(e:unknown){ElMessage.error(errMsg(e,"删除失败"));}
}
let timer:ReturnType<typeof setInterval>;
onMounted(()=>{void load();timer=setInterval(()=>{if(!visible.value)void load();},10000);});
onBeforeUnmount(()=>clearInterval(timer));
</script>
