<template>
  <div class="card">
    <div class="diag-head">
      <h3>Agent 连接诊断</h3>
      <el-button size="small" :loading="loading" @click="() => load()">刷新</el-button>
    </div>
    <template v-if="data">
      <div class="connection-grid">
        <span>连接状态</span><strong>{{ data.status === 'online' ? '在线' : '离线' }}</strong>
        <span>最近心跳</span><span class="mono">{{ date(data.last_heartbeat) }}</span>
        <span>最近断开原因</span><span>{{ data.connection.disconnect_reason || '—' }}</span>
        <span>地址</span><span class="mono">{{ address }}</span>
      </div>
      <el-collapse class="diag-more">
        <el-collapse-item name="detail">
          <template #title><span class="diag-more-title">展开详情</span></template>
          <div class="connection-grid">
            <span>最近连接</span><span class="mono">{{ data.connection.connections ? date(data.connection.connected_at) : '尚无记录' }}</span>
            <span>累计连接次数</span><span class="mono">{{ data.connection.connections }}</span>
            <span>最近断开时间</span><span class="mono">{{ date(data.connection.disconnected_at) }}</span>
          </div>
          <h4>Agent 自身上报</h4>
          <div v-if="data.report" class="connection-grid">
            <span>配置连接地址</span><span class="mono">{{ data.report.master_base }}</span>
            <span>实际连接对端</span><span class="mono">{{ data.report.peer || '—' }}</span>
            <span>最近成功连接时的 DNS</span><span class="mono">{{ data.report.dns?.join(', ') || '无解析结果' }}</span>
            <span>上次登记后的连接失败次数</span><span class="mono">{{ data.report.failures }}</span>
            <span>最近连接错误</span><span>{{ errorLabels[data.report.last_error || ''] || data.report.last_error || '无上报错误' }}</span>
            <span>错误时间</span><span class="mono">{{ date(data.report.last_failure_at) }}</span>
            <span>上报时间</span><span class="mono">{{ date(data.connection.reported_at) }}</span>
          </div>
          <p v-else class="muted">当前 Agent 尚未上报自身连接诊断，升级到支持该功能的版本并重连后显示。</p>
        </el-collapse-item>
      </el-collapse>
    </template>
  </div>
</template>
<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { api, errMsg, fmtTime } from "../api";
import { usePolling } from "../composables/usePolling";
interface ConnectionInfo {
  status:string; last_heartbeat?:string; capabilities?:Record<string,boolean>;
  connection:{connected_at:string;disconnected_at?:string;connections:number;peer:string;host:string;disconnect_reason:string;reported_at?:string};
  report?:{master_base:string;peer:string;dns:string[]|null;failures:number;last_error?:string;last_failure_at?:string};
}
const props=defineProps<{serverId:string}>();
const data=ref<ConnectionInfo>();
const loading=ref(false);
// 地址 = Agent 配置的连接地址，无法取得时回退 Master 观察到的来源 IP。
const address=computed(()=>data.value?.connection.host || data.value?.connection.peer || '—');
const errorLabels:Record<string,string>={dns:"DNS 解析失败",tls:"TLS / 证书错误",timeout:"连接超时",refused:"连接被拒绝",unreachable:"网络不可达",handshake:"WebSocket 握手失败",disconnected:"连接断开",other:"其他连接错误"};
function date(value?:string){return value ? fmtTime(value) : "—";}
/** silent=true 时静默轮询：不置 loading 遮罩，也不弹错误提示；仅在成功时更新数据。 */
async function load(silent=false){
  const id=props.serverId;
  if(!silent)loading.value=true;
  try{
    const res=await api.get<ConnectionInfo>("/servers/"+encodeURIComponent(id)+"/connection");
    if(props.serverId===id){
      data.value=res.data;
    }
  }catch(e:unknown){if(!silent)ElMessage.error(errMsg(e,"连接诊断读取失败"));}
  finally{if(!silent)loading.value=false;}
}
watch(()=>props.serverId,()=>{data.value=undefined;void load();},{immediate:true});
// 15s 自动静默轮询：页面隐藏时由 usePolling 跳过，组件卸载时自动清理定时器与监听器。
usePolling(()=>load(true),15000,{immediate:false,pauseWhenHidden:true});
</script>
<style scoped>
.diag-head{display:flex;justify-content:space-between;align-items:center;gap:8px}
.connection-grid{display:grid;grid-template-columns:minmax(110px,auto) 1fr;gap:8px 12px;font-size:13px;overflow-wrap:anywhere}
.connection-grid>span:nth-child(odd){color:var(--ink-3)}
h4{margin:18px 0 10px}
.diag-more{margin-top:12px;border-top:1px solid var(--card-border)}
.diag-more-title{font-size:12px;color:var(--ink-3)}
</style>
