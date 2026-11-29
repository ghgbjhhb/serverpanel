<template>
  <div ref="rootRef" class="docker-store-wrap">
    <PageHead v-if="!hideHead" title="应用商店" desc="Docker 应用一键安装部署与自建服务市场">
      <template #icon><ShoppingBag class="hicon text-brand" /></template>
      <template #actions>
        <div class="store-head-controls">
          <span class="lbl-srv">{{ isSingleContext ? "当前节点：" : "目标服务器：" }}</span>
          <ServerPicker
            :model-value="targetServerId"
            placeholder="选择服务器"
            width="230px"
            :filter="s => s.status === 'online'"
            :disabled="isSingleContext"
            @update:model-value="onServerChange"
          />
          <el-tag v-if="isSingleContext" size="small" type="info" effect="plain">已锁定</el-tag>
          <el-button @click="goToContainers">容器管理</el-button>
          <el-button type="primary" plain :loading="refreshing" @click="refreshStore">
            <RotateCw class="btn-ico" :class="{ spinning: refreshing }" />
            <span>刷新状态</span>
          </el-button>
          <el-button type="warning" plain :disabled="envBlocked" @click="openCustomDeploy">部署自定义镜像 / Compose</el-button>
        </div>
      </template>
    </PageHead>

    <div v-if="hideHead" class="embedded-store-bar">
      <el-button type="warning" plain size="small" :disabled="envBlocked" @click="openCustomDeploy">部署自定义镜像 / Compose</el-button>
    </div>

    <StatusBanner
      v-if="currentServer && !serverOnline"
      level="error"
      :title="isSingleContext ? '当前节点处于离线状态' : '当前选中的服务器处于离线状态'"
      :detail="isSingleContext ? '无法在该节点部署应用，请先恢复节点在线状态后再刷新。' : '无法在该机器部署应用，请切换至在线服务器。'"
    />

    <StatusBanner
      v-else-if="serverOnline && dockerEnv === 'missing'"
      level="warn"
      title="该服务器尚未安装 Docker"
      detail="应用商店通过 Docker 引擎部署容器，请先安装 Docker 后重新检测。"
    >
      <template #actions>
        <el-button size="small" type="primary" @click="openEnvHelp('missing')">一键排查指引</el-button>
        <el-button size="small" :loading="dockerEnvChecking" @click="checkDockerEnv(true)">重新检测</el-button>
      </template>
    </StatusBanner>

    <StatusBanner
      v-else-if="serverOnline && dockerEnv === 'daemon'"
      level="warn"
      title="Docker 已安装，但守护进程不可用"
      detail="可能未启动或当前账号无 docker 权限；容器无法创建，请按指引排查后重新检测。"
    >
      <template #actions>
        <el-button size="small" type="primary" @click="openEnvHelp('daemon')">一键排查指引</el-button>
        <el-button size="small" :loading="dockerEnvChecking" @click="checkDockerEnv(true)">重新检测</el-button>
      </template>
    </StatusBanner>

    <StatusBanner
      v-else-if="serverOnline && dockerEnv === 'error'"
      level="info"
      title="暂时无法确认 Docker 环境"
      detail="环境检测未拿到明确结果，可稍后重新检测；这不影响部署操作。"
    >
      <template #actions>
        <el-button size="small" :loading="dockerEnvChecking" @click="checkDockerEnv(true)">重新检测</el-button>
      </template>
    </StatusBanner>

    <div class="store-filter-bar">
      <div class="cat-tabs">
        <button
          v-for="cat in categories"
          :key="cat.key"
          class="cat-pill"
          :class="{ active: currentCat === cat.key }"
          @click="currentCat = cat.key"
        >
          <span class="cat-icon">{{ cat.icon }}</span>
          <span>{{ cat.name }}</span>
          <span class="cat-count">({{ catCount(cat.key) }})</span>
        </button>
      </div>
      <div class="search-box">
        <el-input v-model="searchQuery" placeholder="搜索应用名称 / 关键词..." clearable style="width: 220px">
          <template #prefix><Search class="search-ico" /></template>
        </el-input>
      </div>
    </div>

    <div v-if="filteredApps.length" class="app-grid">
      <div v-for="app in filteredApps" :key="app.id" class="app-card" :class="{ 'is-installed': installedOf(app) }">
        <div class="app-card-head">
          <div class="app-icon-wrap" :style="{ background: app.bg || 'var(--brand-bg)' }">
            <span class="app-emoji">{{ app.icon }}</span>
          </div>
          <div class="app-title-area">
            <div class="app-name-row">
              <strong class="app-name" :title="app.name">{{ app.name }}</strong>
              <span v-if="installedOf(app)" class="badge-installed">已安装</span>
            </div>
            <div class="app-id mono">{{ app.image.split(':')[0] }}</div>
          </div>
        </div>

        <p class="app-desc" :title="app.desc">{{ app.desc }}</p>

        <div class="app-tags">
          <span class="app-cat-tag">{{ categoryName(app.category) }}</span>
          <span v-if="app.defaultPort" class="app-port-tag mono">默认端口: {{ app.defaultPort }}</span>
          <span v-if="installedOf(app)?.ports.length" class="app-port-tag mono">实际端口: {{ installedOf(app)!.ports.join(', ') }}</span>
        </div>

        <div class="app-card-foot">
          <a v-if="app.docsUrl" :href="app.docsUrl" target="_blank" rel="noopener noreferrer" class="docs-link" title="查看官方主页/文档">
            <span>文档</span><ExternalLink class="ext-ico" />
          </a>
          <span v-else></span>
          <div class="card-btn-wrap">
            <el-button v-if="installedOf(app)" size="small" type="success" plain @click="openInstalledApp(app)">打开服务 ↗</el-button>
            <el-button v-if="installedOf(app)" size="small" type="primary" plain @click="openManage(app)">管理实例</el-button>
            <el-button
              size="small"
              type="primary"
              :disabled="envBlocked"
              @click="openInstallDialog(app)"
            >
              {{ installedOf(app) ? '安装新实例' : '一键安装' }}
            </el-button>
            <el-button
              v-if="canUpgradeApp(app)"
              size="small"
              type="warning"
              plain
              :disabled="envBlocked || isDeploying"
              title="仅升级由应用商店安装的无状态容器；旧容器会保留为备份"
              @click="confirmUpgrade(app)"
            >
              安全升级
            </el-button>
          </div>
        </div>
      </div>
    </div>
    <div v-else class="card empty-store"><el-empty description="没有找到符合筛选条件的应用，试试其他关键词" /></div>

    <!-- 一键安装配置 -->
    <el-dialog v-model="installDialogVisible" :title="`部署应用 · ${selectedApp?.name || ''}`" width="560px" destroy-on-close>
      <div v-if="selectedApp" class="dialog-content">
        <div v-if="envHint" class="dialog-app-header env-hint">
          <AlertCircle :size="16" />
          <span>{{ envHint }}</span>
          <el-button v-if="dockerEnv === 'missing' || dockerEnv === 'daemon'" link type="primary" size="small" @click="openEnvHelpCurrent">排查指引</el-button>
        </div>
        <div class="dialog-app-header">
          <div class="app-icon-wrap small" :style="{ background: selectedApp.bg || 'var(--brand-bg)' }">
            <span class="app-emoji">{{ selectedApp.icon }}</span>
          </div>
          <div class="dialog-app-info"><strong>{{ selectedApp.name }}</strong><span class="muted">{{ selectedApp.desc }}</span></div>
        </div>
        <el-form label-position="top" class="install-form">
          <el-form-item label="目标服务器">
            <ServerPicker :model-value="targetServerId" width="100%" :filter="s => s.status === 'online'" :disabled="isSingleContext" @update:model-value="onServerChange" />
            <span v-if="isSingleContext" class="form-hint">单机上下文已锁定当前节点，不能切换到其他服务器。</span>
          </el-form-item>
          <div class="form-row-2">
            <el-form-item label="容器名称 (Container Name)" required>
              <el-input v-model="installForm.containerName" placeholder="如：alist" />
            </el-form-item>
            <el-form-item label="外部访问端口 (Host Port)" required>
              <el-input-number v-model="installForm.hostPort" :min="1" :max="65535" controls-position="right" style="width: 100%" />
            </el-form-item>
          </div>
          <el-form-item v-if="selectedApp.containerDataPath" label="数据持久化目录 (Host Path)">
            <el-input v-model="installForm.dataPath" placeholder="如：/opt/apps/alist/data" />
            <span class="form-hint">应用配置文件与数据将持久化保存在该宿主机路径下，重启不丢。</span>
          </el-form-item>
          <template v-if="selectedApp.envParams && selectedApp.envParams.length">
            <el-form-item v-for="env in selectedApp.envParams" :key="env.key" :label="env.label">
              <el-input v-model="installForm.customEnvs[env.key]" :placeholder="env.placeholder" :type="env.isPassword ? 'password' : 'text'" show-password />
            </el-form-item>
          </template>
          <el-form-item label="容器重启策略 (Restart Policy)">
            <el-select v-model="installForm.restartPolicy" style="width: 100%">
              <el-option value="always" label="总是自动重启 (always - 推荐)" />
              <el-option value="unless-stopped" label="除非手动停止 (unless-stopped)" />
              <el-option value="on-failure" label="仅在异常崩溃时重启 (on-failure)" />
            </el-select>
          </el-form-item>
        </el-form>
      </div>
      <template #footer>
        <el-button @click="installDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="isDeploying" :disabled="envBlocked" @click="startDeploy">立即部署应用</el-button>
      </template>
    </el-dialog>

    <!-- 部署进度 -->
    <el-dialog
      v-model="progressDialogVisible"
      :title="`正在安装 · ${progressTitle}`"
      width="640px"
      :close-on-click-modal="!isDeploying"
      :close-on-press-escape="!isDeploying"
      :show-close="!isDeploying"
    >
      <div class="progress-box">
        <div v-if="isDeploying" class="deploy-status-head"><RotateCw class="spinning text-brand" :size="18" /><span>正在后台检查、拉取镜像和启动容器；升级任务会保留旧容器备份。</span></div>
        <div v-else-if="deploySuccess" class="deploy-status-head text-ok"><CheckCircle2 :size="20" /><strong>操作完成！容器已成功启动，请核对应用服务状态。</strong></div>
        <div v-else class="deploy-status-head text-bad"><AlertCircle :size="20" /><strong>部署未完成，请查看下方状态及日志；原有容器不会被删除。</strong></div>
        <el-input v-model="deployLogs" type="textarea" :rows="12" readonly class="deploy-log-area mono" />
        <div v-if="deploySuccess && webAccessUrl" class="success-actions">
          <div class="access-url-card">
            <span class="url-label">Web 管理入口：</span>
            <a :href="webAccessUrl" target="_blank" rel="noopener noreferrer" class="url-link">{{ webAccessUrl }}</a>
          </div>
        </div>
      </div>
      <template #footer>
        <div class="dialog-foot-flex">
          <el-button v-if="deploySuccess && webAccessUrl" type="success" @click="openWebUrl(webAccessUrl)">打开 Web 页面 ↗</el-button>
          <el-button v-if="deploySuccess" type="primary" plain @click="goToContainers">查看容器状态</el-button>
          <el-button :disabled="isDeploying" @click="progressDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>

    <!-- 已安装实例管理抽屉 -->
    <el-drawer v-model="manageVisible" :title="`管理实例 · ${manageApp?.name || ''}`" size="560px" destroy-on-close>
      <div v-if="manageApp && managedContainer" class="manage-body">
        <div class="manage-head">
          <div class="manage-icon" :style="{ background: manageApp.bg || 'var(--brand-bg)' }">{{ manageApp.icon }}</div>
          <div>
            <div class="manage-name">{{ managedContainer.name }}</div>
            <div class="muted mono">{{ managedContainer.image }}</div>
            <el-tag :type="managedContainer.state === 'running' ? 'success' : 'info'" size="small">{{ managedContainer.state }}</el-tag>
          </div>
        </div>
        <div class="manage-info">
          <div><span class="muted">实际宿主端口：</span><span class="mono">{{ managedInfo?.ports.length ? managedInfo.ports.join(', ') : '无公开端口' }}</span></div>
          <div><span class="muted">容器 ID：</span><span class="mono">{{ managedContainer.id }}</span></div>
        </div>
        <el-divider content-position="left">容器操作</el-divider>
        <div class="manage-actions">
          <el-button size="small" type="success" :loading="managedBusy === 'start'" :disabled="managedContainer.state === 'running'" @click="managedControl('start')">启动</el-button>
          <el-button size="small" type="warning" :loading="managedBusy === 'stop'" :disabled="managedContainer.state !== 'running'" @click="managedControl('stop')">停止</el-button>
          <el-button size="small" type="primary" :loading="managedBusy === 'restart'" @click="managedControl('restart')">重启</el-button>
          <el-button size="small" @click="openInstalledLogs">实时日志</el-button>
          <el-button size="small" type="warning" plain @click="reinstallManaged">安全重装（保留配置）</el-button>
          <el-button size="small" type="danger" plain @click="uninstallManaged">卸载清理</el-button>
        </div>
        <p class="form-hint">“卸载清理”默认保留数据卷，只卸载当前这个由应用商店管理的容器；“安全重装”复用已审阅的无状态升级流程，保留真实名称、端口、环境变量、挂载与重启策略，不支持的实例会明确提示不可重装。</p>
      </div>
      <el-empty v-else description="未找到该应用对应的容器实例" />
    </el-drawer>

    <!-- 实例日志弹窗 -->
    <el-dialog
      v-model="manageLogVisible"
      :title="`容器日志 · ${managedContainer?.name || ''}`"
      width="68%"
      destroy-on-close
      class="log-dialog"
      @closed="stopLogAutoRefresh"
    >
      <div class="log-dialog-toolbar">
        <span class="muted">最近 {{ logLines }} 行日志（docker logs --tail {{ logLines }}）</span>
        <el-select v-model="logLines" size="small" style="width: 100px" :disabled="manageLogLoading">
          <el-option :value="100" label="100 行" /><el-option :value="500" label="500 行" /><el-option :value="2000" label="2000 行" />
        </el-select>
        <el-select :model-value="logRefreshInterval" size="small" style="width: 120px" aria-label="日志自动刷新间隔" @update:model-value="onLogRefreshIntervalChange">
          <el-option :value="0" label="不自动刷新" />
          <el-option :value="3000" label="每 3 秒刷新" />
          <el-option :value="5000" label="每 5 秒刷新" />
        </el-select>
        <el-button size="small" :loading="manageLogLoading" @click="fetchManagedLogs">刷新日志</el-button>
        <el-button size="small" @click="copyLogText">复制日志</el-button>
      </div>
      <div class="log-status-line">
        <span v-if="logRefreshInterval > 0" class="live-dot"></span>
        <span class="muted">
          {{ logRefreshInterval > 0 ? `自动刷新中（每 ${logRefreshInterval / 1000}s）` : '自动刷新已关闭' }}
          <template v-if="logUpdatedAt"> · 更新于 {{ logUpdatedAt }}</template>
        </span>
      </div>
      <el-input v-model="manageLogText" type="textarea" :rows="16" readonly class="log-textarea mono" />
    </el-dialog>

    <!-- Docker 环境排查指引 -->
    <el-dialog v-model="envHelpVisible" title="Docker 环境排查指引" width="620px" destroy-on-close>
      <div class="env-help">
        <p class="env-help-lead">
          <AlertCircle :size="16" />
          <span>{{ envHelpKind === 'missing' ? '该服务器尚未安装 Docker，应用商店无法部署容器。' : 'Docker 已安装但守护进程未运行或当前账号无访问权限。' }}</span>
        </p>
        <div class="env-help-steps">
          <div v-for="(step, i) in envHelpSteps" :key="i" class="env-help-step">
            <span class="step-no">{{ i + 1 }}</span>
            <div class="step-body">
              <div class="step-title">{{ step.title }}</div>
              <div class="step-desc muted">{{ step.desc }}</div>
              <code v-if="step.cmd" class="step-cmd">{{ step.cmd }}</code>
            </div>
          </div>
        </div>
        <p class="form-hint">也可直接前往「容器管理」页，那里提供一键安装 Docker / 启动 Docker 服务按钮，完成后回到本页点「重新检测」。</p>
      </div>
      <template #footer>
        <el-button @click="envHelpVisible = false">关闭</el-button>
        <el-button @click="envHelpVisible = false; goToContainers()">前往容器管理排查</el-button>
        <el-button type="primary" :loading="dockerEnvChecking" @click="checkDockerEnv(true)">重新检测</el-button>
      </template>
    </el-dialog>

    <!-- 自定义部署弹窗 -->
    <el-dialog v-model="customDialogVisible" title="部署自定义镜像 / Compose" width="720px" destroy-on-close>
      <el-tabs v-model="customMode">
        <el-tab-pane label="自定义镜像" name="image">
          <el-form label-position="top" class="install-form">
            <div class="form-row-2">
              <el-form-item label="镜像名:Tag" required><el-input v-model="customForm.image" placeholder="例如 ghcr.io/owner/app:latest" /></el-form-item>
              <el-form-item label="容器名称" required><el-input v-model="customForm.name" placeholder="例如 my-app" /></el-form-item>
            </div>
            <el-form-item label="端口映射（宿主机:容器[/tcp|udp]，每行一条）">
              <el-input v-model="customForm.ports" type="textarea" :rows="3" placeholder="8080:80&#10;9000:9000/udp" />
            </el-form-item>
            <el-form-item label="环境变量（KEY=VALUE，每行一条）">
              <el-input v-model="customForm.envs" type="textarea" :rows="3" placeholder="TZ=Asia/Shanghai" />
            </el-form-item>
            <el-form-item label="目录挂载（宿主机:容器[:ro]，每行一条）">
              <el-input v-model="customForm.volumes" type="textarea" :rows="3" placeholder="/opt/app/data:/data" />
            </el-form-item>
            <el-form-item label="重启策略">
              <el-select v-model="customForm.restartPolicy" style="width: 100%">
                <el-option value="always" label="always" /><el-option value="unless-stopped" label="unless-stopped" /><el-option value="on-failure" label="on-failure" />
              </el-select>
            </el-form-item>
          </el-form>
        </el-tab-pane>
        <el-tab-pane label="Compose YAML" name="compose">
          <el-form label-position="top">
            <el-form-item label="项目名称"><el-input v-model="customCompose.project" placeholder="例如 my-stack" /></el-form-item>
            <el-form-item label="docker-compose.yml 内容">
              <el-input v-model="customCompose.yaml" type="textarea" :rows="14" class="mono" placeholder="services:&#10;  web:&#10;    image: nginx:alpine&#10;    ports: ['8080:80']" />
            </el-form-item>
            <span class="form-hint">内容将写入 /opt/server-panel/compose/&lt;项目名&gt;/docker-compose.yml 后执行 docker compose up -d。</span>
          </el-form>
        </el-tab-pane>
      </el-tabs>
      <template #footer>
        <el-button @click="customDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="customBusy" :disabled="envBlocked" @click="submitCustomDeploy">下发部署</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import {
  AlertCircle, CheckCircle2, ExternalLink, RotateCw, Search, ShoppingBag
} from "lucide-vue-next";
import { api, errMsg } from "../api";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import ServerPicker from "../components/ServerPicker.vue";
import { useServers } from "../composables/useServers";
import { createRequestEpoch } from "../utils/requestEpoch";
import { STORE_APPS, type StoreApp } from "../data/storeApps";
import { runExecAndWait } from "../utils/installScripts";
import {
  buildDockerDeployJob, buildDockerBackgroundJob, buildManagedDockerUninstallScript,
  composeCommand, containerControlCommand, escapedCommand, isValidDockerPath,
  parseDockerDeployStatus, validateDockerInstall, writeComposeFileScript,
  type DockerDeployJob, type DockerInstallSpec
} from "../utils/dockerDeploy";
import { buildManagedDockerUpgradeJob, canManagedUpgrade } from "../utils/dockerUpgrade";

const props = withDefaults(defineProps<{
  serverId?: string;
  hideHead?: boolean;
  containers?: { id?: string; name: string; image: string; state?: string; ports?: Record<string, { HostIp?: string; HostPort?: string }[] | null> }[];
}>(), { serverId: "", hideHead: false, containers: () => [] });

const emit = defineEmits<{
  (e: "update:serverId", val: string): void;
  (e: "goToContainers"): void;
  (e: "deployed"): void;
}>();

const router = useRouter();
const route = useRoute();
const categories = [
  { key: "all", name: "全部应用", icon: "✨" },
  { key: "proxy", name: "网关与代理", icon: "🌐" },
  { key: "monitor", name: "监控与探针", icon: "📊" },
  { key: "tools", name: "实用工具", icon: "🛠️" },
  { key: "database", name: "数据库存储", icon: "💾" },
  { key: "media", name: "下载影音", icon: "📥" },
  { key: "ai", name: "AI 与大模型", icon: "🤖" },
];

/** 单机上下文：作为 /servers/:id 子页嵌入时锁定该节点，不读写全局记忆。 */
function readRouteServerId(): string {
  const id = route.params.id;
  return typeof id === "string" && id ? id : "";
}
const routeServerId = ref(readRouteServerId());
/** 单机上下文：位于 /servers/:id/* 下，目标节点强锁定。 */
const isSingleContext = computed(() => !!routeServerId.value);
/** 父页托管（全局容器页内嵌，传入 serverId）：目标由父页持有，不回写全局记忆。 */
const isParentManaged = computed(() => !isSingleContext.value && (props.hideHead || !!props.serverId));
/** 锁定节点：路由 :id 优先，其次父页传入的 serverId。 */
const lockedServerId = computed(() => routeServerId.value || props.serverId || "");
const { servers, refresh } = useServers();
const targetServerId = ref(lockedServerId.value || localStorage.getItem("last_store_server") || "");
const currentServer = computed(() => servers.value.find(s => s.id === targetServerId.value));
const serverOnline = computed(() => currentServer.value?.status === "online");
const currentCat = ref("all");
const searchQuery = ref("");
const refreshing = ref(false);

// ---- Docker 环境检测与分流提示 ----
type DockerEnv = "checking" | "ok" | "missing" | "daemon" | "error" | "unknown";
const rootRef = ref<HTMLElement | null>(null);
/** 作为父页 v-show 隐藏时不必发起远端检测，首次可见再测。 */
const storeVisible = ref(false);
let visibilityObserver: IntersectionObserver | undefined;
const dockerEnv = ref<DockerEnv>("unknown");
/** 由状态派生，避免多次提前返回导致 loading 卡死。 */
const dockerEnvChecking = computed(() => dockerEnv.value === "checking");
const dockerEnvServerId = ref("");
const envBlocked = computed(() => !serverOnline.value || dockerEnv.value === "missing" || dockerEnv.value === "daemon");
const ENV_CHECK_SCRIPT = [
  "command -v docker >/dev/null 2>&1 || { echo ENV:DOCKER_MISSING; exit 0; }",
  "docker info >/dev/null 2>&1 && echo ENV:DOCKER_OK || echo ENV:DOCKER_DAEMON"
].join("\n");
async function checkDockerEnv(force = false) {
  const serverId = targetServerId.value;
  if (!serverId) { dockerEnv.value = "unknown"; dockerEnvServerId.value = ""; return; }
  // 离线节点无法执行检测，等其恢复在线后由 watch 重新触发。
  if (!serverOnline.value) { dockerEnv.value = "unknown"; dockerEnvServerId.value = ""; return; }
  if (!force && dockerEnvServerId.value === serverId && dockerEnv.value !== "error" && dockerEnv.value !== "unknown") return;
  // 父页已提供容器快照：说明 Docker 正常，强制刷新时不必再下发远端探测命令。
  if (!force && props.containers.length > 0) {
    dockerEnv.value = "ok";
    dockerEnvServerId.value = serverId;
    return;
  }
  dockerEnvServerId.value = serverId;
  dockerEnv.value = "checking";
  try {
    const r = await runExecAndWait(serverId, ENV_CHECK_SCRIPT, 3);
    // 期间切换了节点则丢弃旧结果，避免把 A 机环境显示到 B 机。
    if (targetServerId.value !== serverId) return;
    if (/ENV:DOCKER_OK/.test(r.output)) dockerEnv.value = "ok";
    else if (/ENV:DOCKER_MISSING/.test(r.output)) dockerEnv.value = "missing";
    else if (/ENV:DOCKER_DAEMON/.test(r.output)) dockerEnv.value = "daemon";
    else dockerEnv.value = "error";
  } catch {
    if (targetServerId.value === serverId) dockerEnv.value = "error";
  }
}
/** 仅在组件可见时自动检测，避免隐藏 Tab 也下发远端命令。 */
function checkEnvIfVisible() {
  if (storeVisible.value && serverOnline.value) void checkDockerEnv(true);
}

// ---- Docker 未就绪排查指引 ----
const envHelpVisible = ref(false);
const envHelpKind = ref<"missing" | "daemon">("missing");
interface EnvHelpStep { title: string; desc: string; cmd?: string }
const envHelpSteps = computed<EnvHelpStep[]>(() => envHelpKind.value === "missing" ? [
  { title: "确认系统与权限", desc: "使用 root 或有 sudo 权限的账号登录该服务器。", cmd: "id -u" },
  { title: "一键安装 Docker", desc: "返回容器管理页点「一键安装 Docker」，或手动执行：", cmd: "curl -fsSL https://get.docker.com | sh" },
  { title: "确认安装完成", desc: "安装后校验版本与守护进程状态：", cmd: "docker --version && docker info" },
  { title: "回到本页重新检测", desc: "点击横幅上的「重新检测」；检测通过后即可一键部署应用。" }
] : [
  { title: "检查守护进程状态", desc: "确认 docker 服务已启动并设为开机自启：", cmd: "systemctl status docker || service docker status" },
  { title: "启动 Docker 服务", desc: "可在容器管理页点「启动 Docker 服务」，或手动执行：", cmd: "systemctl enable --now docker" },
  { title: "检查当前账号权限", desc: "若提示 permission denied，需要 root 或将账号加入 docker 组：", cmd: "sudo usermod -aG docker $USER" },
  { title: "查看守护进程日志", desc: "启动失败时读取最近的错误信息：", cmd: "journalctl -u docker -n 50 --no-pager" },
  { title: "回到本页重新检测", desc: "确认 docker info 可用后点「重新检测」。" }
]);
function openEnvHelp(kind: "missing" | "daemon") { envHelpKind.value = kind; envHelpVisible.value = true; }
/** 模板用：按当前检测结果打开对应指引（避免模板内对 ref 做类型收窄）。 */
function openEnvHelpCurrent() {
  openEnvHelp(dockerEnv.value === "daemon" ? "daemon" : "missing");
}
const envHint = computed(() => {
  if (!serverOnline.value) return "当前节点离线，无法部署应用。";
  if (dockerEnv.value === "missing") return "该服务器尚未安装 Docker，部署前请先安装。";
  if (dockerEnv.value === "daemon") return "Docker 守护进程不可用，部署前请先启动服务。";
  return "";
});

/** 应用商店安装器实际解析的宿主端口，优先使用快照中的真实映射。 */
interface InstalledInfo { container: { id?: string; name: string; image: string; state?: string }; ports: string[]; url?: string }
const installedIndex = computed(() => {
  const srv = currentServer.value;
  const host = srv?.ipv4 || srv?.hostname || window.location.hostname;
  const map = new Map<string, InstalledInfo>();
  for (const c of props.containers) {
    const imageRepo = c.image.split(":")[0].toLowerCase();
    const ports: string[] = [];
    const hostIps = new Set<string>();
    for (const [containerPort, bindings] of Object.entries(c.ports || {})) {
      if (!bindings?.length) continue;
      for (const b of bindings) {
        if (!b.HostPort) continue;
        ports.push(b.HostPort);
        if (b.HostIp && b.HostIp !== "0.0.0.0" && b.HostIp !== "::" && b.HostIp !== "[::]") hostIps.add(b.HostIp);
      }
      void containerPort;
    }
    const primary = ports[0];
    const proto = Object.keys(c.ports || {}).some(k => k.startsWith("443")) ? "https" : "http";
    const targetHost = hostIps.size === 1 ? [...hostIps][0] : host;
    const info: InstalledInfo = {
      container: c, ports,
      url: primary ? `${proto}://${targetHost}:${primary}` : undefined
    };
    map.set(c.name.toLowerCase(), info);
    map.set(imageRepo, info);
    if (!map.has(`${imageRepo}:latest`)) map.set(`${imageRepo}:latest`, info);
  }
  return map;
});
function installedOf(app: StoreApp): InstalledInfo | undefined {
  return installedIndex.value.get(app.id.toLowerCase()) || installedIndex.value.get(app.image.toLowerCase());
}

const installDialogVisible = ref(false);
const selectedApp = ref<StoreApp | null>(null);
const installForm = ref({
  containerName: "", hostPort: 80, dataPath: "", restartPolicy: "always",
  customEnvs: {} as Record<string, string>
});

/** per (serverId, appId) 部署任务队列：并发部署互不影响。 */
const DEPLOY_JOB_KEY = "server_panel_docker_deploy_jobs";
interface StoredDeployJob {
  serverId: string; appId: string; jobId: string; port: number; startedAt: number;
  mode?: "install" | "upgrade" | "custom"; title?: string;
}
const deployEpoch = createRequestEpoch();
const perJobEpoch = new Map<string, ReturnType<typeof createRequestEpoch>>();
const perJobBusy = new Map<string, boolean>();
function jobKey(serverId: string, appId: string): string { return `${serverId}::${appId}`; }
function readJobs(): StoredDeployJob[] {
  try {
    const raw = localStorage.getItem(DEPLOY_JOB_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed) ? parsed.filter((j): j is StoredDeployJob => !!j && typeof j === "object") : [];
  } catch { return []; }
}
function writeJobs(jobs: StoredDeployJob[]): void {
  try {
    if (jobs.length) localStorage.setItem(DEPLOY_JOB_KEY, JSON.stringify(jobs));
    else localStorage.removeItem(DEPLOY_JOB_KEY);
  } catch { /* storage disabled */ }
}
function removeJob(job: StoredDeployJob): void {
  writeJobs(readJobs().filter(j => !(j.serverId === job.serverId && j.appId === job.appId && j.jobId === job.jobId)));
}
function findJob(serverId: string, appId: string): StoredDeployJob | undefined {
  return readJobs().find(j => j.serverId === serverId && j.appId === appId);
}
const progressTitle = ref("");
const deployLogs = ref("");
const deploySuccess = ref(false);
const webAccessUrl = ref("");
const progressDialogVisible = ref(false);
const progressJob = ref<StoredDeployJob | null>(null);
const isDeploying = computed(() => {
  if (progressJob.value && perJobBusy.get(jobKey(progressJob.value.serverId, progressJob.value.appId))) return true;
  for (const v of perJobBusy.values()) if (v) return true;
  return false;
});

function restoreJobPlan(job: StoredDeployJob): DockerDeployJob {
  if (!/^[a-zA-Z0-9-]{8,80}$/.test(job.jobId)) throw new Error("无效的任务 ID");
  const logPath = `/tmp/server-panel-deploy-${job.jobId}.log`;
  const statusPath = `/tmp/server-panel-deploy-${job.jobId}.status`;
  return {
    logPath, statusPath, startScript: "",
    statusScript: [
      "set -eu",
      `if test -f '${statusPath}'; then printf 'DEPLOY_STATE:'; head -c 60 '${statusPath}'; else echo 'DEPLOY_STATE:UNKNOWN'; fi`,
      `if test -f '${logPath}'; then tail -c 3500 '${logPath}'; fi`
    ].join("\n")
  };
}

/** 单个任务的监控，多个任务可并行运行。 */
async function monitorDeployment(job: StoredDeployJob, plan: DockerDeployJob, request: number) {
  const key = jobKey(job.serverId, job.appId);
  const epoch = perJobEpoch.get(key) || createRequestEpoch();
  perJobEpoch.set(key, epoch);
  let errors = 0;
  for (let attempt = 0; attempt < 180 && epoch.isCurrent(request); attempt++) {
    try {
      const response = await runExecAndWait(job.serverId, plan.statusScript, 6);
      if (!epoch.isCurrent(request)) return;
      if (!response.ok) throw new Error(response.output || "获取任务状态失败");
      errors = 0;
      const state = parseDockerDeployStatus(response.output);
      if (progressJob.value?.jobId === job.jobId) {
        deployLogs.value = response.output.replace(/^DEPLOY_STATE:[^\n]*\n?/, "") || "等待远端部署日志…";
      }
      if (state === "success") {
        perJobBusy.set(key, false);
        removeJob(job);
        if (progressJob.value?.jobId === job.jobId) {
          deploySuccess.value = true;
          if (job.port >= 1 && job.port <= 65535) {
            const srv = servers.value.find(s => s.id === job.serverId);
            const host = srv?.ipv4 || srv?.hostname || window.location.hostname;
            webAccessUrl.value = `http://${host}:${job.port}`;
          } else {
            webAccessUrl.value = "";
          }
          ElMessage.success(job.mode === "upgrade" ? "升级完成，旧容器已保留为备份" : "新应用容器已成功创建");
        }
        emit("deployed");
        return;
      }
      if (state === "failed") {
        perJobBusy.set(key, false);
        removeJob(job);
        if (progressJob.value?.jobId === job.jobId) {
          deploySuccess.value = false;
          ElMessage.error(job.mode === "upgrade" ? "升级未完成，请检查旧容器恢复情况和日志" : "部署失败；请查看日志");
        }
        return;
      }
      if (state === "unknown" && attempt > 4) throw new Error("远端任务状态不存在");
    } catch (e: unknown) {
      if (!epoch.isCurrent(request)) return;
      if (++errors >= 5) {
        perJobBusy.set(key, false);
        if (progressJob.value?.jobId === job.jobId) {
          deployLogs.value += `\n状态暂时无法查询：${errMsg(e, "网络错误")}。任务可能仍在运行。`;
          ElMessage.warning("部署结果未确认，请勿立即重复部署");
        }
        return;
      }
    }
    await new Promise<void>(resolve => window.setTimeout(resolve, 3000));
  }
  if (epoch.isCurrent(request)) {
    perJobBusy.set(key, false);
    if (progressJob.value?.jobId === job.jobId) {
      deployLogs.value += "\n任务检查超时。后台任务可能仍在运行。";
      ElMessage.warning("尚未确认最终部署结果，请勿重复部署");
    }
  }
}

function showProgressFor(job: StoredDeployJob, restoring = false) {
  progressJob.value = job;
  progressTitle.value = job.title || job.appId;
  deploySuccess.value = false;
  deployLogs.value = restoring ? "正在恢复远端部署任务状态…" : "正在提交远端后台部署任务…";
  progressDialogVisible.value = true;
}

function resumeDeployment(onlyServerId?: string) {
  const jobs = readJobs();
  for (const job of jobs) {
    if (onlyServerId && job.serverId !== onlyServerId) continue;
    if (Date.now() - job.startedAt > 86400000) { removeJob(job); continue; }
    if (!/^[a-zA-Z0-9-]{8,80}$/.test(job.jobId) ||
        !(Number.isInteger(job.port) && job.port >= 1 && job.port <= 65535)) { removeJob(job); continue; }
    const key = jobKey(job.serverId, job.appId);
    if (perJobBusy.get(key)) continue;
    let plan: DockerDeployJob;
    try { plan = restoreJobPlan(job); } catch { removeJob(job); continue; }
    perJobBusy.set(key, true);
    selectedApp.value = STORE_APPS.find(app => app.id === job.appId) ?? null;
    showProgressFor(job, true);
    void monitorDeployment(job, plan, (perJobEpoch.get(key) || createRequestEpoch()).issue());
  }
}

async function submitBackgroundJob(job: StoredDeployJob, plan: DockerDeployJob) {
  const key = jobKey(job.serverId, job.appId);
  perJobBusy.set(key, true);
  writeJobs([...readJobs().filter(j => j.serverId !== job.serverId || j.appId !== job.appId), job]);
  try {
    const outcome = await runExecAndWait(job.serverId, plan.startScript, 6);
    if (!outcome.ok || !outcome.output.includes("DEPLOY_JOB_STARTED")) {
      throw new Error(outcome.output || "未收到后台任务启动回执");
    }
    installDialogVisible.value = false;
    customDialogVisible.value = false;
    showProgressFor(job);
    void monitorDeployment(job, plan, (perJobEpoch.get(key) || createRequestEpoch()).issue());
  } catch (e: unknown) {
    perJobBusy.set(key, false);
    removeJob(job);
    progressTitle.value = job.title || job.appId;
    deployLogs.value = `启动任务未得到确认：${errMsg(e, "网络错误")}。请检查远端容器状态后重试。`;
    progressDialogVisible.value = true;
    ElMessage.warning("无法确认部署是否启动");
  }
}

function newJobId(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");
}

function openInstallDialog(app: StoreApp) {
  const job = findJob(targetServerId.value, app.id);
  if (job) { ElMessage.warning("该应用尚有部署任务需要确认"); showProgressFor(job, true); resumeDeployment(); return; }
  selectedApp.value = app;
  const defEnvs: Record<string, string> = {};
  for (const p of app.envParams ?? []) defEnvs[p.key] = p.defaultValue || "";
  installForm.value = {
    containerName: app.id, hostPort: app.defaultPort,
    dataPath: app.containerDataPath ? (app.defaultDataPath || `/opt/apps/${app.id}/data`) : "",
    restartPolicy: "always", customEnvs: defEnvs
  };
  installDialogVisible.value = true;
}

async function startDeploy() {
  if (isDeploying || !selectedApp.value || !targetServerId.value) return;
  const app = selectedApp.value;
  if (!currentServer.value || currentServer.value.status !== "online") { ElMessage.error("目标服务器离线，无法部署"); return; }
  if (envBlocked.value) { ElMessage.error(envHint.value || "Docker 环境未就绪，无法部署"); openEnvHelpCurrent(); return; }
  const jobId = newJobId();
  let plan: DockerDeployJob;
  try {
    const environment: Record<string, string> = {};
    for (const param of app.envParams ?? []) {
      const value = installForm.value.customEnvs[param.key] ?? param.defaultValue ?? "";
      if (param.required && value.length < 12) throw new Error(`${param.label}必须至少 12 个字符`);
      if (value) environment[param.key] = value;
    }
    plan = buildDockerDeployJob({
      name: installForm.value.containerName.trim() || app.id,
      image: app.image, managedAppId: app.id,
      hostPort: installForm.value.hostPort, containerPort: app.containerPort,
      hostPath: installForm.value.dataPath.trim(), containerPath: app.containerDataPath,
      restartPolicy: installForm.value.restartPolicy as "always" | "unless-stopped" | "on-failure",
      environment, extraArgs: app.extraArgs, commandArgs: app.commandArgs
    }, jobId);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "部署参数不合法")); return; }
  const job: StoredDeployJob = {
    serverId: targetServerId.value, appId: app.id, jobId,
    port: installForm.value.hostPort, startedAt: Date.now(), mode: "install", title: app.name
  };
  await submitBackgroundJob(job, plan);
}

async function confirmUpgrade(app: StoreApp) {
  const srv = currentServer.value;
  if (!canUpgradeApp(app) || !srv || srv.status !== "online") { ElMessage.error("该应用不支持自动升级，或当前服务器不可用"); return; }
  const job = findJob(srv.id, app.id);
  if (job) { ElMessage.warning("该应用尚有部署任务需要确认"); resumeDeployment(); return; }
  try {
    await ElMessageBox.prompt(
      `即将升级服务器“${srv.name || srv.hostname || srv.id}”上的 ${app.id}。此操作会短暂停止原容器，成功后保留原容器备份；失败时尝试恢复原容器。请输入容器名称“${app.id}”确认。`,
      "确认无状态容器升级",
      { inputPlaceholder: app.id, inputValidator: value => value === app.id || "请输入完整、正确的容器名称", confirmButtonText: "确认停机并升级", cancelButtonText: "取消", type: "warning" }
    );
  } catch { return; }
  const jobId = newJobId();
  let plan: DockerDeployJob;
  try {
    plan = buildManagedDockerUpgradeJob({
      name: app.id, image: app.image, managedAppId: app.id,
      hostPort: app.defaultPort, containerPort: app.containerPort, restartPolicy: "always",
      extraArgs: app.extraArgs, commandArgs: app.commandArgs
    }, jobId);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "升级参数不合法")); return; }
  selectedApp.value = app;
  const stored: StoredDeployJob = { serverId: srv.id, appId: app.id, jobId, port: app.defaultPort, startedAt: Date.now(), mode: "upgrade", title: `${app.name} 升级` };
  await submitBackgroundJob(stored, plan);
}

/** 使用快照里的真实宿主端口打开服务；无公开端口时明确提示用户。 */
function openInstalledApp(app: StoreApp) {
  const info = installedOf(app);
  if (!info) { ElMessage.warning("未找到运行中的实例容器"); return; }
  if (!info.ports.length || !info.url) { ElMessage.warning("该容器没有公开端口映射，无法确定 Web 访问地址；请检查容器端口配置"); return; }
  window.open(info.url, "_blank", "noopener,noreferrer");
}
function openWebUrl(url: string) { window.open(url, "_blank", "noopener,noreferrer"); }

/** 容器页跳转：单机上下文内保持 /servers/:id/containers，不跳出当前节点。 */
function goToContainers() {
  progressDialogVisible.value = false;
  emit("goToContainers");
  // 嵌在容器页（单机或全局 Tab）：父组件已切回容器列表 Tab，不能再 push 造成路由重挂。
  const inContainersRoute = /\/containers\/?$/.test(route.path);
  if (props.hideHead || inContainersRoute) return;
  const sid = lockedServerId.value || readRouteServerId() || targetServerId.value;
  if (sid) router.push(`/servers/${encodeURIComponent(sid)}/containers`);
  else router.push("/containers");
}

// ---- 已安装实例管理 ----
const manageVisible = ref(false);
const manageApp = ref<StoreApp | null>(null);
const managedBusy = ref("");
const manageLogVisible = ref(false);
const manageLogText = ref("");
const manageLogLoading = ref(false);
const logLines = ref(100);
const logRefreshInterval = ref(0);
const logUpdatedAt = ref("");
let logTimer: number | undefined;

function stopLogAutoRefresh() {
  if (logTimer) { window.clearInterval(logTimer); logTimer = undefined; }
}
function startLogAutoRefresh() {
  stopLogAutoRefresh();
  if (logRefreshInterval.value <= 0 || !manageLogVisible.value) return;
  logTimer = window.setInterval(() => {
    if (!manageLogVisible.value) { stopLogAutoRefresh(); return; }
    if (!manageLogLoading.value) void fetchManagedLogs();
  }, logRefreshInterval.value);
}
function onLogRefreshIntervalChange(value: unknown) {
  const next = Number(value);
  logRefreshInterval.value = Number.isFinite(next) && next > 0 ? next : 0;
  startLogAutoRefresh();
}
async function copyLogText() {
  if (!manageLogText.value) return;
  try { await navigator.clipboard.writeText(manageLogText.value); ElMessage.success("日志已复制"); }
  catch { ElMessage.warning("复制失败，请手动选择复制"); }
}
const managedInfo = computed(() => manageApp.value ? installedOf(manageApp.value) : undefined);
const managedContainer = computed(() => managedInfo.value?.container);

function openManage(app: StoreApp) {
  manageApp.value = app;
  manageVisible.value = true;
}
async function managedControl(action: "start" | "stop" | "restart") {
  const c = managedContainer.value;
  if (!c || !targetServerId.value) return;
  managedBusy.value = action;
  try {
    const r = await runExecAndWait(targetServerId.value, containerControlCommand(action, c.name));
    if (!r.ok) { ElMessage.error(errMsg(new Error(r.output), "操作失败")); return; }
    ElMessage.success(`已${action === "start" ? "启动" : action === "stop" ? "停止" : "重启"} ${c.name}`);
    emit("deployed");
  } finally { managedBusy.value = ""; }
}
async function openInstalledLogs() {
  manageLogVisible.value = true;
  await fetchManagedLogs();
  startLogAutoRefresh();
}
async function fetchManagedLogs() {
  const c = managedContainer.value;
  const serverId = targetServerId.value;
  if (!c || !serverId) return;
  manageLogLoading.value = true;
  try {
    const r = await runExecAndWait(serverId, escapedCommand(["docker", "logs", `--tail=${logLines.value}`, c.name]));
    // 请求期间切换了服务器/关闭了弹窗时，丢弃过期结果。
    if (targetServerId.value !== serverId) return;
    manageLogText.value = r.ok ? (r.output || "（无日志输出）") : errMsg(new Error(r.output), "获取日志失败");
    logUpdatedAt.value = new Date().toLocaleTimeString();
  } finally { manageLogLoading.value = false; }
}
async function uninstallManaged() {
  const c = managedContainer.value;
  const app = manageApp.value;
  const serverId = targetServerId.value;
  if (!c || !app || !serverId || managedBusy.value) return;
  let removeNamedVolumes = false;
  try {
    const res = await ElMessageBox.confirm(
      `确认卸载容器 “${c.name}”？\n\n执行时会再次通过 docker inspect 校验 io.server-panel.app 标签，仅匹配当前应用时才会删除该容器。默认保留全部数据卷。`,
      "卸载实例",
      { type: "warning", distinguishCancelAndClose: true, confirmButtonText: "确认卸载（保留卷）", cancelButtonText: "取消" }
    );
    void res;
  } catch { return; }
  try {
    await ElMessageBox.confirm(
      `可选：同时删除 “${c.name}” 挂载的命名卷？\n\n仅删除该容器实际挂载且经确认未被任何其他容器使用的命名卷；绑定挂载、其他容器使用的卷以及无关卷都会保留，不会执行全局卷清理。`,
      "数据卷处理（可选）",
      { type: "warning", confirmButtonText: "删除符合条件的命名卷", cancelButtonText: "保留全部数据卷", distinguishCancelAndClose: true }
    );
    removeNamedVolumes = true;
  } catch (e: unknown) {
    if (e !== "cancel") return;
  }
  managedBusy.value = "uninstall";
  try {
    const script = buildManagedDockerUninstallScript({
      name: c.name, expectedAppId: app.id, removeNamedVolumes
    });
    const r = await runExecAndWait(serverId, script, 8);
    if (!r.ok || !/UNINSTALL_OK/.test(r.output)) {
      ElMessage.error(errMsg(new Error(r.output), "卸载失败；容器和数据卷未被确认删除"));
      return;
    }
    ElMessage.success(removeNamedVolumes ? "容器已卸载；符合条件的命名卷已清理，其余数据卷保留" : "容器已卸载，数据卷已保留");
    manageVisible.value = false;
    emit("deployed");
  } finally { managedBusy.value = ""; }
}

/** Only reviewed template-default instances can be losslessly reconstructed. */
function managedReinstallSpec(app: StoreApp, c: { name: string }): DockerInstallSpec | null {
  if (!canManagedUpgrade(app.id, !!app.containerDataPath)) return null;
  const defaultEnv: Record<string, string> = {};
  for (const param of app.envParams ?? []) {
    const value = param.defaultValue ?? "";
    if (value) defaultEnv[param.key] = value;
  }
  const spec: DockerInstallSpec = {
    name: c.name, image: app.image, managedAppId: app.id,
    hostPort: app.defaultPort, containerPort: app.containerPort,
    restartPolicy: "always", environment: defaultEnv,
    extraArgs: app.extraArgs, commandArgs: app.commandArgs
  };
  try { validateDockerInstall(spec); } catch { return null; }
  return spec;
}

async function reinstallManaged() {
  const app = manageApp.value;
  const c = managedContainer.value;
  const serverId = targetServerId.value;
  if (!app || !c || !serverId || managedBusy.value) return;
  const spec = managedReinstallSpec(app, c);
  if (!spec) {
    ElMessage.warning("该实例使用了自定义端口、名称、环境变量、挂载或属于有状态应用，无法无损重装；请使用“安全升级”或在容器管理页手动处理");
    return;
  }
  const job = findJob(serverId, app.id);
  if (job) { ElMessage.warning("该应用尚有部署任务需要确认"); showProgressFor(job, true); resumeDeployment(); return; }
  try {
    await ElMessageBox.confirm(
      `将对 “${c.name}” 执行安全重装：会短暂停止该容器，保留原容器为备份，使用相同名称、端口、环境变量、挂载与重启策略创建新容器；失败时自动恢复原容器。确认继续？`,
      "安全重装", { type: "warning", confirmButtonText: "确认安全重装", cancelButtonText: "取消" }
    );
  } catch { return; }
  const jobId = newJobId();
  let plan: DockerDeployJob;
  try {
    plan = buildManagedDockerUpgradeJob(spec, jobId);
  } catch (e: unknown) { ElMessage.error(errMsg(e, "重装参数不合法")); return; }
  const stored: StoredDeployJob = {
    serverId, appId: app.id, jobId, port: app.defaultPort,
    startedAt: Date.now(), mode: "upgrade", title: `${app.name} 安全重装`
  };
  manageVisible.value = false;
  await submitBackgroundJob(stored, plan);
}

// ---- 自定义镜像 / Compose 部署 ----
const customDialogVisible = ref(false);
const customMode = ref<"image" | "compose">("image");
const customBusy = ref(false);
const customForm = ref({ image: "", name: "", ports: "", envs: "", volumes: "", restartPolicy: "always" });
const customCompose = ref({ project: "", yaml: "" });

function openCustomDeploy() { customDialogVisible.value = true; }

function parseLines(text: string): string[] {
  return text.split(/\r?\n/).map(s => s.trim()).filter(Boolean);
}
function parsePortLines(text: string): { host: number; container: number; protocol: "tcp" | "udp" }[] {
  return parseLines(text).map(line => {
    const m = line.match(/^(\d{1,5}):(\d{1,5})(?:\/(tcp|udp))?$/);
    if (!m) throw new Error(`端口映射格式不合法：${line}`);
    const host = Number(m[1]), container = Number(m[2]);
    if (host < 1 || host > 65535 || container < 1 || container > 65535) throw new Error(`端口必须在 1-65535：${line}`);
    return { host, container, protocol: (m[3] as "tcp" | "udp") || "tcp" };
  });
}
function parseEnvLines(text: string): Record<string, string> {
  const envs: Record<string, string> = {};
  for (const line of parseLines(text)) {
    const idx = line.indexOf("=");
    if (idx <= 0) throw new Error(`环境变量格式不合法：${line}`);
    const key = line.slice(0, idx);
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) throw new Error(`环境变量名不合法：${key}`);
    envs[key] = line.slice(idx + 1);
  }
  return envs;
}

async function submitCustomDeploy() {
  if (!targetServerId.value || customBusy.value) return;
  if (!currentServer.value || currentServer.value.status !== "online") { ElMessage.error("目标服务器离线，无法部署"); return; }
  if (envBlocked.value) { ElMessage.error(envHint.value || "Docker 环境未就绪，无法部署"); openEnvHelpCurrent(); return; }
  const appId = customMode.value === "image" ? `custom-${customForm.value.name}` : `compose-${customCompose.value.project}`;
  const job = findJob(targetServerId.value, appId);
  if (job) { ElMessage.warning("该任务尚未确认，请先查看状态"); showProgressFor(job, true); resumeDeployment(); return; }
  customBusy.value = true;
  const jobId = newJobId();
  try {
    let plan: DockerDeployJob;
    let port = 0;
    if (customMode.value === "image") {
      const f = customForm.value;
      const ports = parsePortLines(f.ports);
      const envs = parseEnvLines(f.envs);
      const volumes = parseLines(f.volumes);
      for (const v of volumes) {
        const parts = v.split(":");
        if (parts.length < 2 || parts.length > 3 || !isValidDockerPath(parts[0]) || !parts[1].startsWith("/")) {
          throw new Error(`目录挂载不合法：${v}`);
        }
      }
      if (!ports.length) throw new Error("请至少填写一条端口映射");
      // 复用 buildDockerDeployJob 生成经过校验的后台任务；多条映射通过 extraArgs 传入。
      plan = buildDockerDeployJob({
        name: f.name.trim(), image: f.image.trim(),
        hostPort: ports[0].host, containerPort: ports[0].container,
        portProtocol: ports[0].protocol,
        restartPolicy: f.restartPolicy as "always" | "unless-stopped" | "on-failure",
        environment: envs,
        extraArgs: [
          ...ports.slice(1).flatMap(p => ["-p", `${p.host}:${p.container}${p.protocol === "udp" ? "/udp" : ""}`]),
          ...volumes.flatMap(v => ["-v", v])
        ]
      }, jobId);
      port = ports[0].host;
    } else {
      const project = customCompose.value.project.trim();
      if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(project)) throw new Error("项目名称只允许小写字母、数字和连字符");
      if (!customCompose.value.yaml.trim()) throw new Error("请填写 Compose YAML 内容");
      const dir = `/opt/server-panel/compose/${project}`;
      const file = `${dir}/docker-compose.yml`;
      const write = writeComposeFileScript(file, customCompose.value.yaml);
      const up = composeCommand("up -d", file);
      plan = buildDockerBackgroundJob([write, up].join("\n"), jobId);
      port = 0;
    }
    const stored: StoredDeployJob = {
      serverId: targetServerId.value, appId, jobId, port, startedAt: Date.now(),
      mode: "custom", title: customMode.value === "image" ? `自定义镜像 · ${customForm.value.name}` : `Compose · ${customCompose.value.project}`
    };
    await submitBackgroundJob(stored, plan);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "部署参数不合法"));
  } finally { customBusy.value = false; }
}

/** 单机/父页托管上下文只认锁定节点；全局模式才读写 last_store_server。 */
function loadServers() {
  const locked = lockedServerId.value;
  if (locked) { targetServerId.value = locked; return; }
  if (!targetServerId.value || !servers.value.some(s => s.id === targetServerId.value)) {
    const first = servers.value.find(s => s.status === "online");
    if (first) {
      targetServerId.value = first.id;
      if (!isParentManaged.value) localStorage.setItem("last_store_server", first.id);
    }
  }
}
function catCount(key: string): number { return key === "all" ? STORE_APPS.length : STORE_APPS.filter(a => a.category === key).length; }
function categoryName(key: string): string { return categories.find(c => c.key === key)?.name || key; }
const filteredApps = computed(() => STORE_APPS.filter(a => {
  if (currentCat.value !== "all" && a.category !== currentCat.value) return false;
  const q = searchQuery.value.trim().toLowerCase();
  return !q || a.name.toLowerCase().includes(q) || a.desc.toLowerCase().includes(q) || a.image.toLowerCase().includes(q);
}));
function canUpgradeApp(appItem: StoreApp): boolean {
  const info = installedOf(appItem);
  return canManagedUpgrade(appItem.id, !!appItem.containerDataPath) && !!info && info.container.state === "running";
}
function onServerChange(id: string) {
  if (isSingleContext.value) {
    // 单机上下文禁止改目标：始终回到锁定节点。
    targetServerId.value = lockedServerId.value;
    return;
  }
  targetServerId.value = id;
  // 父页托管时由父页保存选择，不污染全局 last_store_server。
  if (!isParentManaged.value) localStorage.setItem("last_store_server", id);
  emit("update:serverId", id);
}
async function refreshStore() {
  refreshing.value = true;
  try {
    await refresh();
    loadServers();
    await checkDockerEnv(true);
    ElMessage.success("状态已刷新");
  } finally { refreshing.value = false; }
}

// 切换目标节点：清空上一节点的日志弹窗与环境状态，避免串台。
watch(targetServerId, (id, old) => {
  if (id === old) return;
  stopLogAutoRefresh();
  manageLogVisible.value = false;
  manageLogText.value = "";
  logUpdatedAt.value = "";
  envHelpVisible.value = false;
  dockerEnv.value = "unknown";
  dockerEnvServerId.value = "";
  checkEnvIfVisible();
});
watch(() => props.serverId, id => {
  if (id && id !== targetServerId.value) targetServerId.value = id;
});
// 同一路由组件内切换节点（/servers/A/containers → /servers/B/containers）也要锁新节点。
watch(() => readRouteServerId(), id => {
  routeServerId.value = id;
  if (id && id !== targetServerId.value) targetServerId.value = id;
});
watch(serverOnline, online => {
  if (!online) { dockerEnv.value = "unknown"; dockerEnvServerId.value = ""; return; }
  checkEnvIfVisible();
});
onMounted(async () => {
  await refresh();
  loadServers();
  resumeDeployment(lockedServerId.value || undefined);
  // 父页用 v-show 切 Tab 时组件仍在 DOM：用交叉观察判断是否真正可见。
  if (rootRef.value) {
    storeVisible.value = rootRef.value.offsetParent !== null;
    if (typeof IntersectionObserver !== "undefined") {
      visibilityObserver = new IntersectionObserver(entries => {
        const visible = !!entries[0]?.isIntersecting;
        const wasHidden = !storeVisible.value;
        storeVisible.value = visible;
        if (visible && wasHidden) checkEnvIfVisible();
      }, { threshold: 0 });
      visibilityObserver.observe(rootRef.value);
    }
  } else {
    storeVisible.value = true;
  }
  if (storeVisible.value) checkEnvIfVisible();
});
onUnmounted(() => {
  stopLogAutoRefresh();
  visibilityObserver?.disconnect();
  visibilityObserver = undefined;
  deployEpoch.invalidate();
  for (const e of perJobEpoch.values()) e.invalidate();
  perJobEpoch.clear();
  perJobBusy.clear();
});
</script>

<style scoped>
.embedded-store-bar { display: flex; justify-content: flex-end; margin-bottom: 12px; }
.store-head-controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.lbl-srv { font-size: 13px; color: var(--ink-3); line-height: 1.5; }
.btn-ico { width: 14px; height: 14px; margin-right: 4px; }
.btn-ico.spinning { animation: spin 1s linear infinite; }
@keyframes spin { 100% { transform: rotate(360deg); } }
.store-filter-bar { display: flex; align-items: center; justify-content: space-between; margin-bottom: 20px; gap: 16px; flex-wrap: wrap; }
.cat-tabs { display: flex; gap: 8px; flex-wrap: wrap; }
.cat-pill { display: inline-flex; align-items: center; gap: 6px; padding: 6px 14px; border-radius: 99px; border: 1px solid var(--border); background: var(--surface); color: var(--ink-2); cursor: pointer; font-size: 13px; font-weight: 500; transition: all .15s ease; }
.cat-pill:hover { background: var(--hover); color: var(--ink); }
.cat-pill.active { background: var(--ink); color: var(--bg); border-color: var(--ink); }
.cat-icon { font-size: 14px; }
.cat-count { font-size: 11px; opacity: .7; }
.search-ico { width: 14px; height: 14px; color: var(--ink-3); }
.app-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 16px; align-items: stretch; }
.app-card { background: var(--surface); border: 1px solid var(--card-border); box-shadow: var(--card-shadow); border-radius: 12px; padding: 20px; display: flex; flex-direction: column; justify-content: space-between; transition: transform .15s ease, box-shadow .15s ease, border-color .15s ease; }
.app-card:hover { transform: translateY(-2px); box-shadow: var(--card-shadow-hover); border-color: var(--brand); }
.app-card.is-installed { border-color: rgba(22, 163, 74, .4); }
.app-card-head { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; }
.app-icon-wrap { width: 48px; height: 48px; border-radius: 10px; display: flex; align-items: center; justify-content: center; flex-shrink: 0; }
.app-icon-wrap.small { width: 42px; height: 42px; }
.app-emoji { font-size: 24px; }
.app-title-area { flex: 1; min-width: 0; }
.app-name-row { display: flex; align-items: center; gap: 8px; }
.app-name { font-size: 15px; font-weight: 700; color: var(--ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.badge-installed { font-size: 10px; font-weight: 600; padding: 1px 6px; border-radius: 99px; background: var(--ok-bg); color: var(--ok); white-space: nowrap; }
.app-id { font-size: 11.5px; color: var(--ink-3); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.app-desc { font-size: 12.5px; color: var(--ink-2); line-height: 1.5; margin: 0 0 14px; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; height: 38px; }
.app-tags { display: flex; align-items: center; gap: 6px; margin-bottom: 16px; flex-wrap: wrap; }
.app-cat-tag, .app-port-tag { font-size: 11px; padding: 2px 7px; border-radius: 4px; background: var(--bg); color: var(--ink-3); }
.app-port-tag { font-weight: 600; color: var(--brand); }
.app-card-foot { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; padding-top: 14px; border-top: 1px solid var(--border); }
.docs-link { display: inline-flex; align-items: center; gap: 3px; font-size: 12px; color: var(--ink-3); text-decoration: none; transition: color .15s ease; }
.docs-link:hover { color: var(--brand); }
.ext-ico { width: 13px; height: 13px; }
.card-btn-wrap { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.dialog-content :deep(.el-form-item) { margin-bottom: 18px; }
.dialog-content :deep(.el-form-item__label) { font-weight: 500; }
.dialog-app-header { display: flex; align-items: center; gap: 12px; padding: 12px 14px; background: var(--hover); border: 1px solid var(--border); border-radius: 8px; margin-bottom: 18px; }
.dialog-app-info { display: flex; flex-direction: column; gap: 2px; }
.dialog-app-info strong { font-size: 14px; color: var(--ink); }
.form-row-2 { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
.form-hint { font-size: 11.5px; color: var(--ink-3); margin-top: 4px; display: block; }
.deploy-status-head { display: flex; align-items: center; gap: 8px; font-size: 13px; line-height: 1.6; margin-bottom: 12px; }
.deploy-log-area :deep(.el-textarea__inner) { background: var(--term-bg, #0b0f19); color: var(--term-fg, #e2e8f0); border-color: var(--border); line-height: 1.6; }
.success-actions { margin-top: 14px; }
.access-url-card { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 10px 14px; background: var(--ok-bg); border: 1px solid var(--card-border); border-radius: 8px; font-size: 13px; }
.url-label { color: var(--ink-3); font-weight: 500; }
.url-link { color: var(--ok); font-weight: 700; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; overflow-wrap: anywhere; text-decoration: underline; }
.dialog-foot-flex { display: flex; justify-content: flex-end; gap: 8px; flex-wrap: wrap; width: 100%; }
.empty-store { padding: 50px 20px; text-align: center; }
.manage-body { display: flex; flex-direction: column; gap: 12px; }
.manage-head { display: flex; gap: 12px; align-items: center; }
.manage-icon { width: 44px; height: 44px; border-radius: 10px; display: flex; align-items: center; justify-content: center; font-size: 22px; }
.manage-name { font-size: 16px; font-weight: 700; color: var(--ink); }
.manage-info { display: flex; flex-direction: column; gap: 6px; font-size: 12px; }
.manage-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.log-dialog-toolbar { display: flex; justify-content: space-between; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 10px; }
.log-status-line { display: flex; align-items: center; gap: 6px; font-size: 11.5px; margin-bottom: 8px; }
.live-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ok); animation: pulse 1.6s ease-in-out infinite; }
@keyframes pulse { 0%, 100% { opacity: 1; } 50% { opacity: .25; } }
.env-hint { gap: 8px; color: var(--warn); background: var(--warn-bg); border-color: var(--warn); font-size: 12.5px; line-height: 1.5; }
.env-help { display: flex; flex-direction: column; gap: 14px; }
.env-help-lead { display: flex; align-items: flex-start; gap: 8px; margin: 0; font-size: 13px; color: var(--ink); line-height: 1.6; }
.env-help-steps { display: flex; flex-direction: column; gap: 12px; }
.env-help-step { display: flex; gap: 10px; }
.step-no { width: 20px; height: 20px; flex-shrink: 0; border-radius: 50%; background: var(--ink); color: var(--bg); font-size: 11px; font-weight: 700; display: flex; align-items: center; justify-content: center; }
.step-body { flex: 1; min-width: 0; }
.step-title { font-size: 13px; font-weight: 600; color: var(--ink); margin-bottom: 2px; }
.step-desc { font-size: 12px; line-height: 1.6; }
.step-cmd { display: block; margin-top: 6px; padding: 6px 10px; border-radius: 6px; background: var(--term-bg, #0b0f19); color: var(--term-fg, #e2e8f0); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; overflow-x: auto; white-space: pre; }
.log-textarea :deep(.el-textarea__inner) { background: var(--term-bg, #0b0f19); color: var(--term-fg, #e2e8f0); border-color: var(--border); line-height: 1.6; }
.mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
.muted { color: var(--ink-3); }
</style>
