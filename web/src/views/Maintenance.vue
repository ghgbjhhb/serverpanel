<template>
  <PageHead title="维护设置" desc="每日数据库快照、通知通道和 Master 本地健康状态；默认不自动备份、不向外发送通知" />
  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
  <div v-loading="loading">
    <div class="card">
      <h3>每日自动快照</h3>
      <el-form label-width="150px" :model="cfg">
        <el-form-item label="启用自动快照"><el-switch v-model="cfg.auto_backup_enabled" /></el-form-item>
        <el-form-item label="每日时间"><el-time-select v-model="cfg.backup_time" start="00:00" step="00:01" end="23:59" :clearable="false" /> <span class="muted">Master 时区 {{ timezone }}；巡检约每 10 分钟执行一次</span></el-form-item>
        <el-form-item label="自动快照保留上限"><el-input-number v-model="cfg.backup_keep" :min="1" :max="365" /></el-form-item>
      </el-form>
      <p class="muted">仅清理本维护模块创建并明确标记的自动快照。手动快照、恢复前安全快照和已有备份永不自动清理。降低上限在下一次自动快照成功后生效。</p>
      <p>最近自动备份日期 {{ cfg.last_backup_day || '尚未执行' }}</p>
    </div>
    <div class="card">
      <h3>异地备份（自动快照后推送副本）</h3>
      <el-form label-width="150px">
        <el-form-item label="启用异地推送"><el-switch v-model="cfg.offsite_enabled" :disabled="!offsiteAvailable" />
          <span v-if="!offsiteAvailable" class="muted" style="margin-left:12px">Master 主机未安装 rclone，安装并配置后才能开启</span>
        </el-form-item>
        <el-form-item label="推送目标">
          <el-input v-model="secrets.offsite_target" :placeholder="offsiteConfigured ? '已配置；留空保留' : '如 b2:panel-backups / s3:bucket/panel / /mnt/nas/panel'" />
          <el-checkbox v-model="secrets.clear_offsite_target">显式清除目标</el-checkbox>
        </el-form-item>
      </el-form>
      <p>上次推送：<template v-if="offsiteLastAt">{{ fmtTime(offsiteLastAt) }} · </template><template v-if="offsiteLastAt !== null">{{ offsiteLastOk ? '成功' : '失败' }}</template><template v-else>尚未推送</template></p>
      <p class="muted">用 rclone 推送每日自动快照（目标支持对象存储/SFTP/本机另一块盘）。要求 Master 主机已安装 rclone 且已用 `rclone config` 配好对应远端；远端保留策略自行管理（面板不做远端清理）。推送失败不影响本地备份。</p>
    </div>
    <div class="card">
      <h3>通知通道（触发与恢复）</h3>
      <el-form label-width="150px">
        <el-form-item label="启用 Webhook"><el-switch v-model="cfg.webhook_enabled" /></el-form-item>
        <el-form-item label="Webhook URL"><el-input v-model="secrets.webhook_url" type="password" autocomplete="new-password" :placeholder="webhookConfigured ? '已配置；留空保留' : '未配置；http(s) URL'" /><el-checkbox v-model="secrets.clear_webhook">显式清除 URL</el-checkbox></el-form-item>
        <el-form-item label="启用 Telegram"><el-switch v-model="cfg.telegram_enabled" /></el-form-item>
        <el-form-item label="Bot token"><el-input v-model="secrets.telegram_token" type="password" autocomplete="new-password" :placeholder="tokenConfigured ? '已配置；留空保留' : '未配置'" /><el-checkbox v-model="secrets.clear_telegram_token">显式清除 token</el-checkbox></el-form-item>
        <el-form-item label="Chat ID"><el-input v-model="secrets.telegram_chat_id" type="password" autocomplete="new-password" :placeholder="chatConfigured ? '已配置；留空保留' : '未配置'" /><el-checkbox v-model="secrets.clear_telegram_chat">显式清除 Chat ID</el-checkbox></el-form-item>
      </el-form>
      <p class="muted">凭据不回显；保存空值保留原值。清除前请关闭对应通道。保存不会发送测试消息；旧设置页的 Webhook 不会自动启用。请只配置可信接收地址。</p>
    </div>
    <div class="card">
      <h3>Master 本地自监控（只读）</h3>
      <el-form label-width="150px">
        <el-form-item label="证书到期提前天数"><el-input-number v-model="cfg.cert_warn_days" :min="1" :max="365" /></el-form-item>
        <el-form-item label="Master 磁盘阈值 %"><el-input-number v-model="cfg.master_disk_warn" :min="1" :max="100" /></el-form-item>
      </el-form>
      <p>证书路径 <code>{{ health.cert_path || '未配置（反向代理终止 TLS 时属正常）' }}</code></p>
      <p>证书状态 {{ certStates[health.cert_state] || health.cert_state || '未知' }}<template v-if="health.cert_expires"> · 到期 {{ fmtTime(health.cert_expires) }} · 剩余 {{ health.cert_days }} 天</template></p>
      <p>数据磁盘 <code>{{ health.disk_path }}</code> · 已用 {{ health.disk_percent == null ? '无法读取' : health.disk_percent.toFixed(1) + '%' }}</p>
      <p class="muted">路径由 Master 启动参数提供，页面不能修改；仅解析公开证书，不读取私钥、不续签、不探测外部网络。</p>
    </div>
    <el-button type="primary" :loading="saving" :disabled="loading || !ready" @click="save">保存维护设置</el-button>
    <el-button :disabled="loading" @click="load">刷新状态</el-button>
    <div class="card">
      <h3>最近通知记录</h3>
      <el-table :data="logs">
        <el-table-column prop="channel" label="通道" />
        <el-table-column prop="event_id" label="事件 ID" />
        <el-table-column label="事件状态"><template #default="{ row }">{{ row.event_status === 'resolved' ? '已恢复' : '触发' }}</template></el-table-column>
        <el-table-column label="结果"><template #default="{ row }">{{ row.success ? '已发送' : '发送失败' }}</template></el-table-column>
        <el-table-column label="时间"><template #default="{ row }">{{ fmtTime(row.created_at) }}</template></el-table-column>
      </el-table>
      <p class="muted">仅记录通道、事件和结果，不记录 URL、token 或响应正文。通道关闭时不发送，也不生成发送记录。</p>
    </div>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { ElMessage } from 'element-plus';
import { api, errMsg, fmtTime } from '../api';
import PageHead from '../components/PageHead.vue';
const cfg = ref({ auto_backup_enabled:false, backup_time:'03:00', backup_keep:7, last_backup_day:'', webhook_enabled:false, telegram_enabled:false, cert_warn_days:30, master_disk_warn:90, offsite_enabled:false });
const emptySecrets = () => ({ webhook_url:'', telegram_token:'', telegram_chat_id:'', offsite_target:'', clear_webhook:false, clear_telegram_token:false, clear_telegram_chat:false, clear_offsite_target:false });
const secrets = ref(emptySecrets());
const loading = ref(false), saving = ref(false), ready = ref(false), error = ref(''), timezone = ref('');
const webhookConfigured = ref(false), tokenConfigured = ref(false), chatConfigured = ref(false);
const offsiteConfigured = ref(false), offsiteAvailable = ref(false), offsiteLastOk = ref(false), offsiteLastAt = ref<string | null>(null);
const health = ref<{cert_path:string;cert_state:string;cert_expires:string|null;cert_days:number;disk_path:string;disk_percent:number|null}>({cert_path:'',cert_state:'',cert_expires:null,cert_days:0,disk_path:'',disk_percent:null});
const logs = ref<{id:number;channel:string;event_id:number;event_status:string;success:boolean;created_at:string}[]>([]);
const certStates:Record<string,string> = { not_configured:'未配置', unreadable:'无法读取', invalid:'证书格式无效', valid:'有效', expired:'已过期', not_yet_valid:'尚未生效' };
async function load() {
  loading.value = true; error.value = ''; ready.value = false;
  try {
    const { data } = await api.get('/maintenance');
    cfg.value = data.config; health.value = data.status; timezone.value = data.timezone;
    webhookConfigured.value = data.webhook_configured; tokenConfigured.value = data.telegram_token_configured; chatConfigured.value = data.telegram_chat_configured;
    offsiteConfigured.value = !!data.offsite_configured; offsiteAvailable.value = !!data.offsite_available;
    offsiteLastOk.value = !!data.offsite_last_ok; offsiteLastAt.value = data.offsite_last_at ?? null;
    secrets.value = emptySecrets(); ready.value = true;
    const result = await api.get('/maintenance/notifications'); logs.value = result.data.items || [];
  } catch (e) { error.value = errMsg(e, '维护模块未接入或状态加载失败'); }
  finally { loading.value = false; }
}
async function save() {
  saving.value = true;
  try { await api.put('/maintenance', { ...cfg.value, ...secrets.value }); ElMessage.success('设置已保存，未发送测试通知'); await load(); }
  catch (e) { ElMessage.error(errMsg(e, '保存失败')); }
  finally { saving.value = false; }
}
onMounted(load);
</script>
<style scoped>
.card { margin-bottom:16px; margin-top:16px; }
.el-input { max-width:520px; margin-right:12px; }
.muted { font-size:13px; }
code { overflow-wrap:anywhere; }
</style>
