<template>
  <PageHead title="VPS 资产" desc="管理服务器供应商、续费周期、到期日期及费用">
    <template #actions><el-button :loading="loading" @click="load">刷新</el-button></template>
  </PageHead>
  <div class="asset-summary">
    <div class="card"><span class="muted">已登记 / 全部节点</span><h2>{{ assets.length }} / {{ nodes.length }}</h2></div>
    <div class="card"><span class="muted">30 天内到期 / 已过期</span><h2>{{ dueCount }} / {{ expiredCount }}</h2></div>
    <div v-for="item in costs" :key="item.currency" class="card">
      <span class="muted">{{ item.currency }} · 折合月费用</span><h2>{{ money(item.month) }}</h2>
      <span class="muted">折合年费用 {{ money(item.month*12) }}</span>
    </div>
    <div class="card fx-card">
      <div class="fx-head" @click="fxCollapsed = !fxCollapsed">
        <span class="fx-label">参考汇率折算总览（非精确账目）</span>
        <el-button link size="small" type="primary">{{ fxCollapsed ? '展开 ▾' : '收起 ▴' }}</el-button>
      </div>
      <template v-if="!fxCollapsed">
        <h2 class="fx-total">¥ {{ money(fxTotals.month) }}</h2>
        <span class="fx-sub">参考折合月费 · 折合年费 ¥ {{ money(fxTotals.month*12) }}</span>
        <div class="fx-rates">
          <span v-for="currency in fxCurrencies" :key="currency" class="fx-rate">
            <label>{{ currency }}</label>
            <el-input-number v-model="fxRates[currency]" :min="0" :max="1000000" :step="0.01" :precision="3" size="small" controls-position="right" @change="saveRates" />
          </span>
        </div>
        <el-button link size="small" type="primary" @click="resetRates">恢复默认汇率</el-button>
      </template>
    </div>
  </div>
  <div class="card">
    <p class="muted" style="font-size:13px;margin-top:0">各币种分别汇总，不进行汇率换算（精确账目）。参考汇率折算仅为补充，不作为结算依据。到期日按 UTC 日期计算，续期后自动顺延并更新告警。</p>
    <el-input v-model="query" clearable placeholder="搜索节点或供应商" style="width:240px;max-width:100%;margin-bottom:12px" />
    <el-table :data="rows" v-loading="loading" row-key="id">
      <el-table-column label="服务器" min-width="185" show-overflow-tooltip><template #default="{row}">{{ row.name }}</template></el-table-column>
      <el-table-column label="供应商" min-width="130" show-overflow-tooltip><template #default="{row}">{{ row.asset?.provider || '—' }}</template></el-table-column>
      <el-table-column label="续费价格" min-width="150"><template #default="{row}">{{ row.asset ? money(row.asset.price)+' '+row.asset.currency+' / '+row.asset.cycle_months+'月' : '—' }}</template></el-table-column>
      <el-table-column label="到期日" width="125"><template #default="{row}">{{ row.asset?.renewal_date || '—' }}</template></el-table-column>
      <el-table-column label="剩余时间" width="110"><template #default="{row}"><el-tag v-if="row.days!==null" size="small" :type="row.days<0?'danger':row.days<=30?'warning':'success'">{{ row.days<0?'逾期 '+(-row.days)+'天':row.days+' 天' }}</el-tag><span v-else>—</span></template></el-table-column>
      <el-table-column label="带宽" width="110"><template #default="{row}">{{ row.asset?.bandwidth_mbps ? row.asset.bandwidth_mbps+' Mbps' : '—' }}</template></el-table-column>
      <el-table-column label="提醒" width="100"><template #default="{row}">{{ row.asset?.reminder_days ? '提前 '+row.asset.reminder_days+'天' : '关闭' }}</template></el-table-column>
      <el-table-column label="操作" width="210" class-name="asset-actions"><template #default="{row}">
        <el-button link type="primary" @click="edit(row)">编辑</el-button>
        <el-button v-if="row.asset?.renewal_date" link type="success" @click="renew(row)">续期 +{{ row.asset.cycle_months }}月</el-button>
        <el-button v-if="row.asset" link type="danger" @click="remove(row)">清除</el-button>
      </template></el-table-column>
    </el-table>
  </div>
  <el-dialog v-model="visible" :title="'资产资料 · '+selectedName" width="min(580px,95vw)">
    <el-form label-width="100px" @submit.prevent>
      <el-form-item label="供应商"><el-input v-model="form.provider" maxlength="128" /></el-form-item>
      <el-form-item label="币种"><el-select v-model="form.currency" filterable allow-create default-first-option style="width:100%"><el-option v-for="currency in currencies" :key="currency" :label="currency" :value="currency" /></el-select></el-form-item>
      <el-form-item label="每期费用"><el-input-number v-model="form.price" :min="0" :max="1000000000" :precision="2" /></el-form-item>
      <el-form-item label="续费周期"><el-select v-model="form.cycle_months"><el-option v-for="cycle in [1,3,6,12,24,36]" :key="cycle" :label="cycle+' 个月'" :value="cycle" /></el-select></el-form-item>
      <el-form-item label="到期日期"><el-date-picker v-model="form.renewal_date" type="date" value-format="YYYY-MM-DD" :clearable="true" /></el-form-item>
      <el-form-item label="带宽 Mbps"><el-input-number v-model="form.bandwidth_mbps" :min="0" :max="10000000" /><span class="muted" style="margin-left:8px">0 为未填写</span></el-form-item>
      <el-form-item label="提前提醒天数"><el-input-number v-model="form.reminder_days" :min="0" :max="365" /><span class="muted" style="margin-left:8px">0 为关闭</span></el-form-item>
    </el-form>
    <template #footer><el-button @click="visible=false">取消</el-button><el-button type="primary" :loading="saving" @click="save">保存</el-button></template>
  </el-dialog>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ElMessage, ElMessageBox } from "element-plus";
import { api, errMsg } from "../api";
import { useServers } from "../composables/useServers";
import PageHead from "../components/PageHead.vue";

interface Asset {server_id:string;provider:string;currency:string;price:number;cycle_months:number;renewal_date:string;reminder_days:number;bandwidth_mbps:number}
interface AssetRow {id:string;name:string;asset?:Asset;days:number|null}
const { servers: nodes, refresh: refreshServers } = useServers();
const assets=ref<Asset[]>([]);
const query=ref("");
const loading=ref(false);
const saving=ref(false);
const visible=ref(false);
const selectedName=ref("");
const currencies=["USD","CNY","HKD","EUR","GBP","JPY","SGD","AUD","CAD"];
const form=ref<Asset>({server_id:"",provider:"",currency:"USD",price:0,cycle_months:1,renewal_date:"",reminder_days:7,bandwidth_mbps:0});
const today=ref(new Date().toISOString().slice(0,10));
function days(date?:string){return date ? Math.round((Date.parse(date)-Date.parse(today.value))/86400000) : null;}
function money(value:number){return value.toLocaleString(undefined,{minimumFractionDigits:2,maximumFractionDigits:2});}
const dueCount=computed(()=>assets.value.filter(asset=>{const d=days(asset.renewal_date);return d!==null&&d>=0&&d<=30;}).length);
const expiredCount=computed(()=>assets.value.filter(asset=>{const d=days(asset.renewal_date);return d!==null&&d<0;}).length);
const costs=computed(()=>{
  const totals=new Map<string,number>();
  for(const asset of assets.value)totals.set(asset.currency,(totals.get(asset.currency)||0)+asset.price/asset.cycle_months);
  return [...totals].map(([currency,month])=>({currency,month})).sort((a,b)=>a.currency.localeCompare(b.currency));
});
// 参考汇率只是补充展示；精确账目仍按上方各币种独立汇总。
const defaultRates:Record<string,number>={CNY:1,USD:7.25,HKD:0.93,EUR:7.85,GBP:9.15,JPY:0.048,SGD:5.35};
const rateKey="asset_fx_rates_v1";
function loadRates():Record<string,number>{
  try{
    const saved=JSON.parse(localStorage.getItem(rateKey)||"{}") as Record<string,number>;
    const rates={...defaultRates};
    for(const [currency,value] of Object.entries(saved||{})){
      if(typeof value==="number"&&Number.isFinite(value)&&value>=0)rates[currency]=value;
    }
    return rates;
  }catch{return {...defaultRates};}
}
const fxCurrencies=["USD","HKD","EUR","GBP","JPY","SGD","CNY"];
const fxRates=ref<Record<string,number>>(loadRates());
// 多种币种时自动展开；也可随时手动折叠/展开调整。
const fxCollapsed=ref(new Set(costs.value.map(item=>item.currency)).size<=1);
function saveRates(){
  try{localStorage.setItem(rateKey,JSON.stringify(fxRates.value));}catch{/* 存储不可用时仅保留本次会话 */ }
}
function resetRates(){fxRates.value={...defaultRates};saveRates();}
const fxTotals=computed(()=>{
  let month=0;
  for(const item of costs.value)month+=item.month*(fxRates.value[item.currency]??1);
  return {month};
});
const rows=computed<AssetRow[]>(()=>{
  const byId=new Map(assets.value.map(asset=>[asset.server_id,asset]));
  const q=query.value.trim().toLowerCase();
  return nodes.value.map(node=>{const asset=byId.get(node.id);return {id:node.id,name:node.name,asset,days:days(asset?.renewal_date)};})
    .filter(row=>!q||row.name.toLowerCase().includes(q)||row.asset?.provider.toLowerCase().includes(q))
    .sort((a,b)=>(a.days??Infinity)-(b.days??Infinity)||a.name.localeCompare(b.name));
});
async function load(){
  loading.value=true;
  try{
    const [a]=await Promise.all([api.get<{items:Asset[]}>("/assets"),refreshServers(true)]);
    assets.value=a.data.items||[];today.value=new Date().toISOString().slice(0,10);
  }catch(e:unknown){ElMessage.error(errMsg(e,"加载资产失败"));}
  finally{loading.value=false;}
}
function edit(row:AssetRow){
  selectedName.value=row.name;
  form.value=row.asset?{...row.asset}:{server_id:row.id,provider:"",currency:"USD",price:0,cycle_months:1,renewal_date:"",reminder_days:7,bandwidth_mbps:0};
  visible.value=true;
}
async function save(){
  saving.value=true;
  try{await api.put("/assets/"+encodeURIComponent(form.value.server_id),{...form.value,renewal_date:form.value.renewal_date||""});visible.value=false;await load();}
  catch(e:unknown){ElMessage.error(errMsg(e,"保存资产失败"));}
  finally{saving.value=false;}
}
async function renew(row:AssetRow){
  if(!row.asset)return;
  try{
    await ElMessageBox.confirm(
      "将「"+row.name+"」的到期日按 "+row.asset.cycle_months+" 个月顺延并更新告警？",
      "一键续期",{type:"info"}
    );
  }catch{return;}
  try{
    const {data}=await api.post<Asset>("/assets/"+encodeURIComponent(row.id)+"/renew",{months:row.asset.cycle_months});
    ElMessage.success("已续期至 "+data.renewal_date);
    await load();
  }catch(e:unknown){ElMessage.error(errMsg(e,"续期失败"));}
}
async function remove(row:AssetRow){
  try{await ElMessageBox.confirm("清除「"+row.name+"」的资产资料？不会删除服务器或流量配置。","清除资产",{type:"warning"});}
  catch{return;}
  try{await api.delete("/assets/"+encodeURIComponent(row.id));await load();}
  catch(e:unknown){ElMessage.error(errMsg(e,"清除资产失败"));}
}
onMounted(load);
</script>
<style scoped>
.asset-summary {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 14px;
  margin-bottom: 16px;
  align-items: stretch;
}
.asset-summary > .card {
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  padding: 16px 18px;
}
.asset-summary h2 {
  margin: 8px 0 6px;
  font-size: 22px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  color: var(--ink);
  line-height: 1.2;
}
.asset-summary .muted { font-size: 12px; line-height: 1.5; }
.fx-card { grid-column: span 1; display: flex; flex-direction: column; }
.fx-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  cursor: pointer;
}
.fx-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-2);
  line-height: 1.5;
}
.fx-total { color: var(--brand); }
.fx-sub { display: block; color: var(--ink-3); font-size: 12px; line-height: 1.5; }
.fx-rates { display: flex; flex-wrap: wrap; gap: 6px; margin: 10px 0 4px; }
.fx-rate { display: inline-flex; align-items: center; gap: 4px; }
.fx-rate label { font-size: 12px; color: var(--ink-3); }
.fx-rate :deep(.el-input-number) { width: 100px; }
/* 操作列均匀留白，按钮不折行 */
:deep(.el-table .asset-actions .cell) { white-space: nowrap; }
:deep(.el-table .asset-actions .cell .el-button + .el-button) { margin-left: 10px; }
</style>
