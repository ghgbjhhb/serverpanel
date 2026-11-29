<template>
  <PageHead title="维护设置" desc="每日快照、异地备份与告警通道配置">
    <template #actions>
      <el-button :disabled="loading" @click="load">刷新</el-button>
      <el-button :loading="testingNotify" :disabled="loading || !ready" @click="testNotification(testChannel)">测试通知通道</el-button>
      <el-button type="primary" :loading="saving" :disabled="loading || !ready" @click="save">保存设置</el-button>
    </template>
  </PageHead>
  <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon style="margin-bottom:14px" />
  <div v-loading="loading">
    <div class="card">
      <h3>每日自动快照</h3>
      <el-form label-width="140px" :model="cfg">
        <el-form-item label="启用自动快照"><el-switch v-model="cfg.auto_backup_enabled" /></el-form-item>
        <el-form-item label="执行时间">
          <el-time-select v-model="cfg.backup_time" start="00:00" step="00:01" end="23:59" :clearable="false" style="width:130px" />
          <span class="muted" style="margin-left:10px">按面板设置的时区执行：{{ timezone || "Asia/Shanghai（默认）" }}</span>
        </el-form-item>
        <el-form-item label="快照保留上限"><el-input-number v-model="cfg.backup_keep" :min="1" :max="365" /></el-form-item>
      </el-form>
      <p class="muted">最近自动备份日期：{{ cfg.last_backup_day || '尚未执行' }}</p>
    </div>
    <div class="card">
      <h3>异地备份（推送副本）</h3>
      <el-form label-width="140px">
        <el-form-item label="启用异地推送"><el-switch v-model="cfg.offsite_enabled" :disabled="!offsiteAvailable" />
          <span v-if="!offsiteAvailable" class="muted" style="margin-left:12px">Master 主机未安装 rclone</span>
        </el-form-item>
        <el-form-item label="推送目标">
          <el-input v-model="secrets.offsite_target" :placeholder="offsiteConfigured ? '已配置；留空保留' : '如 b2:panel-backups / s3:bucket/panel'" />
          <el-checkbox v-model="secrets.clear_offsite_target">清除目标</el-checkbox>
        </el-form-item>
      </el-form>
      <el-alert
        v-if="cfg.offsite_enabled && !offsiteRemoteReady"
        title="异地备份尚不可用：rclone 远端未配置或目标目录不存在"
        description="请在 Master 服务器上配置对应的 rclone remote 并验证连接，再刷新此页。启用开关不代表备份已成功。"
        type="warning"
        :closable="false"
        show-icon
        style="margin:12px 0"
      />
      <p class="muted">远端配置检查：{{ offsiteRemoteReady ? '已找到对应目标（尚需实际推送验证）' : '未就绪' }} · rclone：{{ offsiteAvailable ? '已安装' : '未安装' }}</p>
      <p class="muted">上次推送：<template v-if="offsiteLastAt">{{ fmtTime(offsiteLastAt) }} · </template><template v-if="offsiteLastAt !== null">{{ offsiteLastOk ? '成功' : '失败' }}</template><template v-else>尚未推送</template></p>
    </div>
    <div class="card">
      <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:12px;">
        <h3 style="margin:0;">通知通道（触发与恢复）</h3>
        <div style="display:flex;align-items:center;gap:8px">
          <el-select v-model="testChannel" size="small" style="width:180px" placeholder="测试通道">
            <el-option label="全部已配置" value="all" />
            <el-option label="Telegram" value="telegram" />
            <el-option label="企业微信" value="wecom" />
            <el-option label="钉钉" value="dingtalk" />
            <el-option label="飞书" value="feishu" />
            <el-option label="自定义 Webhook" value="webhook" />
            <el-option label="SMTP 邮件" value="smtp" />
          </el-select>
          <el-button size="small" :loading="testingNotify" :disabled="!ready" @click="testNotification(testChannel)">测试通知</el-button>
        </div>
      </div>
      <el-alert
        v-if="testResults.length"
        :type="testResults.every(r => r.ok) ? 'success' : 'warning'"
        :closable="false"
        show-icon
        style="margin-bottom:12px"
      >
        <template #title>测试通知逐通道结果</template>
        <template #default>
          <ul class="notify-results">
            <li v-for="(item, idx) in testResults" :key="idx">
              <el-tag size="small" :type="item.ok ? 'success' : 'danger'">{{ channelLabel(item.channel) }}：{{ item.ok ? '成功' : '失败' }}</el-tag>
              <span v-if="!item.ok && item.error" class="notify-error">{{ item.error }}</span>
            </li>
          </ul>
        </template>
      </el-alert>
      <el-form label-width="160px">
        <!-- Webhook -->
        <el-form-item label="通用 Webhook"><el-switch v-model="cfg.webhook_enabled" /></el-form-item>
        <el-form-item label="Webhook URL">
          <el-input v-model="secrets.webhook_url" type="password" autocomplete="new-password" :placeholder="webhookConfigured ? '已配置；留空保留' : 'http(s) 接收地址'" />
          <el-checkbox v-model="secrets.clear_webhook">清除</el-checkbox>
        </el-form-item>

        <el-divider />

        <!-- Telegram -->
        <el-form-item label="Telegram 通道"><el-switch v-model="cfg.telegram_enabled" /></el-form-item>
        <el-form-item label="Bot Token">
          <el-input v-model="secrets.telegram_token" type="password" autocomplete="new-password" :placeholder="tokenConfigured ? '已配置；留空保留' : 'Telegram Bot Token'" />
          <el-checkbox v-model="secrets.clear_telegram_token">清除</el-checkbox>
        </el-form-item>
        <el-form-item label="Chat ID">
          <el-input v-model="secrets.telegram_chat_id" type="password" autocomplete="new-password" :placeholder="chatConfigured ? '已配置；留空保留' : '接收消息的 Chat ID'" />
          <el-checkbox v-model="secrets.clear_telegram_chat">清除</el-checkbox>
        </el-form-item>

        <el-divider />

        <!-- Bark (iOS 极简推送) -->
        <el-form-item label="Bark 通道 (iOS)"><el-switch v-model="cfg.bark_enabled" /></el-form-item>
        <el-form-item label="Bark URL">
          <el-input v-model="secrets.bark_url" type="password" autocomplete="new-password" :placeholder="barkConfigured ? '已配置；留空保留' : '如 https://api.day.app/YOUR_KEY/'" />
          <el-checkbox v-model="secrets.clear_bark">清除</el-checkbox>
        </el-form-item>

        <el-divider />

        <!-- 飞书机器人 -->
        <el-form-item label="飞书自定义机器人"><el-switch v-model="cfg.feishu_enabled" /></el-form-item>
        <el-form-item label="飞书 Webhook URL">
          <el-input v-model="secrets.feishu_url" type="password" autocomplete="new-password" :placeholder="feishuConfigured ? '已配置；留空保留' : 'https://open.feishu.cn/open-apis/bot/v2/hook/...'" />
          <el-checkbox v-model="secrets.clear_feishu">清除</el-checkbox>
        </el-form-item>

        <el-divider />

        <!-- 企业微信机器人 -->
        <el-form-item label="企业微信群机器人"><el-switch v-model="cfg.wecom_enabled" /></el-form-item>
        <el-form-item label="企微 Webhook URL">
          <el-input v-model="secrets.wecom_url" type="password" autocomplete="new-password" :placeholder="wecomConfigured ? '已配置；留空保留' : 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'" />
          <el-checkbox v-model="secrets.clear_wecom">清除</el-checkbox>
        </el-form-item>
      </el-form>
    </div>
    <div class="card">
      <h3>Master 本地自监控与抑制</h3>
      <el-form label-width="160px">
        <el-form-item label="证书提前预警天数"><el-input-number v-model="cfg.cert_warn_days" :min="1" :max="365" />
          <span class="muted" style="margin-left:10px">仅作用于 Master 面板自身 HTTPS 证书</span>
        </el-form-item>
        <el-form-item label="Master 磁盘阈值 %"><el-input-number v-model="cfg.master_disk_warn" :min="1" :max="100" /></el-form-item>
      </el-form>
      <p class="muted">证书状态：{{ certStates[health.cert_state] || health.cert_state || '未知' }}<template v-if="health.cert_expires"> · 到期 {{ fmtTime(health.cert_expires) }} · 剩余 {{ health.cert_days }} 天</template></p>
      <p class="muted">数据磁盘：<code>{{ health.disk_path }}</code> · 已用 {{ health.disk_percent == null ? '无法读取' : health.disk_percent.toFixed(1) + '%' }}</p>
      <p class="muted">雪崩抑制已启用：单周期失联 ≥3 台节点时，自动合并为 1 条集群告警，抑制消息轰炸。</p>
    </div>
    <div class="card">
      <h3>最近通知记录</h3>
      <el-table :data="logs">
        <el-table-column prop="channel" label="通道" width="120" />
        <el-table-column prop="event_id" label="事件 ID" width="100" />
        <el-table-column label="事件状态" width="120"><template #default="{ row }"><el-tag size="small" :type="row.event_status === 'resolved' ? 'success' : 'danger'">{{ row.event_status === 'resolved' ? '已恢复' : '触发' }}</el-tag></template></el-table-column>
        <el-table-column label="结果" width="120"><template #default="{ row }"><el-tag size="small" :type="row.success ? 'success' : 'danger'">{{ row.success ? '已发送' : '发送失败' }}</el-tag></template></el-table-column>
        <el-table-column label="时间"><template #default="{ row }"><span class="muted">{{ fmtTime(row.created_at) }}</span></template></el-table-column>
      </el-table>
    </div>
  </div>
</template>
<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { ElMessage } from 'element-plus';
import { api, errMsg, fmtTime } from '../api';
import PageHead from '../components/PageHead.vue';

const cfg = ref({
  auto_backup_enabled: false,
  backup_time: '03:00',
  backup_keep: 3,
  last_backup_day: '',
  webhook_enabled: false,
  telegram_enabled: false,
  bark_enabled: false,
  feishu_enabled: false,
  wecom_enabled: false,
  cert_warn_days: 30,
  master_disk_warn: 90,
  offsite_enabled: false
});

const emptySecrets = () => ({
  webhook_url: '',
  telegram_token: '',
  telegram_chat_id: '',
  bark_url: '',
  feishu_url: '',
  wecom_url: '',
  offsite_target: '',
  clear_webhook: false,
  clear_telegram_token: false,
  clear_telegram_chat: false,
  clear_bark: false,
  clear_feishu: false,
  clear_wecom: false,
  clear_offsite_target: false
});

const secrets = ref(emptySecrets());
const loading = ref(false), saving = ref(false), testingNotify = ref(false), ready = ref(false), error = ref(''), timezone = ref('');
const webhookConfigured = ref(false), tokenConfigured = ref(false), chatConfigured = ref(false);
const barkConfigured = ref(false), feishuConfigured = ref(false), wecomConfigured = ref(false);
const offsiteConfigured = ref(false), offsiteAvailable = ref(false), offsiteRemoteReady = ref(false), offsiteLastOk = ref(false), offsiteLastAt = ref<string | null>(null);
const health = ref<{cert_path:string;cert_state:string;cert_expires:string|null;cert_days:number;disk_path:string;disk_percent:number|null}>({cert_path:'',cert_state:'',cert_expires:null,cert_days:0,disk_path:'',disk_percent:null});
const logs = ref<{id:number;channel:string;event_id:number;event_status:string;success:boolean;created_at:string}[]>([]);
const certStates:Record<string,string> = { not_configured:'未配置', unreadable:'无法读取', invalid:'证书格式无效', valid:'有效', expired:'已过期', not_yet_valid:'尚未生效' };
const testChannel = ref('all');
interface NotifyResult { channel: string; ok: boolean; error?: string }
const testResults = ref<NotifyResult[]>([]);
const channelNames: Record<string, string> = { all:'全部通道', telegram:'Telegram', wecom:'企业微信', dingtalk:'钉钉', feishu:'飞书', webhook:'自定义 Webhook', smtp:'SMTP 邮件', bark:'Bark' };
function channelLabel(channel: string) { return channelNames[channel] || channel; }

async function load() {
  loading.value = true; error.value = ''; ready.value = false;
  try {
    const { data } = await api.get('/maintenance');
    cfg.value = { ...cfg.value, ...data.config };
    health.value = data.status;
    timezone.value = data.timezone;
    webhookConfigured.value = !!data.webhook_configured;
    tokenConfigured.value = !!data.telegram_token_configured;
    chatConfigured.value = !!data.telegram_chat_configured;
    barkConfigured.value = !!data.bark_configured;
    feishuConfigured.value = !!data.feishu_configured;
    wecomConfigured.value = !!data.wecom_configured;
    offsiteConfigured.value = !!data.offsite_configured;
    offsiteAvailable.value = !!data.offsite_available;
    offsiteRemoteReady.value = !!data.offsite_remote_ready;
    offsiteLastOk.value = !!data.offsite_last_ok;
    offsiteLastAt.value = data.offsite_last_at ?? null;
    secrets.value = emptySecrets();
    ready.value = true;
    const result = await api.get('/maintenance/notifications');
    logs.value = result.data.items || [];
  } catch (e) {
    error.value = errMsg(e, '维护模块未接入或状态加载失败');
  } finally {
    loading.value = false;
  }
}

async function save() {
  saving.value = true;
  try {
    await api.put('/maintenance', { ...cfg.value, ...secrets.value });
    ElMessage.success('维护设置已成功保存');
    await load();
  } catch (e) {
    ElMessage.error(errMsg(e, '保存失败'));
  } finally {
    saving.value = false;
  }
}

async function testNotification(channel: string = testChannel.value) {
  testingNotify.value = true;
  testResults.value = [];
  try {
    const res = await api.post('/maintenance/test-notify', { channel });
    const results = res.data?.results;
    if (Array.isArray(results) && results.length) {
      testResults.value = results.map((r: NotifyResult) => ({
        channel: r.channel, ok: !!r.ok, error: r.error || ''
      }));
      const failed = testResults.value.filter(r => !r.ok).length;
      if (failed) ElMessage.warning(`${testResults.value.length} 个通道中 ${failed} 个测试失败，请查看下方详情`);
      else ElMessage.success('所有已配置通道测试成功');
    } else {
      // 旧版后端仅返回 message，无逐通道结果时回退原提示。
      ElMessage.success(res.data?.message || '测试通知已投递，请在接收端查看');
    }
    const result = await api.get('/maintenance/notifications');
    logs.value = result.data.items || [];
  } catch (e) {
    ElMessage.error(errMsg(e, '测试通知投递失败，请检查通道配置'));
  } finally {
    testingNotify.value = false;
  }
}

onMounted(load);
</script>
<style scoped>
.card { margin-bottom:16px; margin-top:16px; }
.el-input { max-width:520px; margin-right:12px; }
.muted { font-size:13px; }
code { overflow-wrap:anywhere; }
.notify-results { margin:6px 0 0; padding-left:18px; line-height:1.9; }
.notify-results li { display:flex; align-items:center; gap:8px; flex-wrap:wrap; }
.notify-error { color:var(--danger); font-size:12px; }
</style>
