<template>
  <div class="docker-store-wrap">
    <PageHead v-if="!hideHead" title="应用商店" desc="Docker 应用一键安装部署与自建服务市场">
      <template #icon><ShoppingBag class="hicon text-brand" /></template>
      <template #actions>
        <span class="lbl-srv">目标服务器：</span>
        <el-select
          v-model="targetServerId"
          placeholder="选择服务器"
          filterable
          style="width: 230px"
          @change="onServerChange"
        >
          <el-option
            v-for="s in servers"
            :key="s.id"
            :label="`${s.name || s.hostname || s.id} (${s.status === 'online' ? '在线' : '离线'})`"
            :value="s.id"
            :disabled="s.status !== 'online'"
          />
        </el-select>
        <el-button @click="goToContainers">容器管理</el-button>
        <el-button type="primary" plain :loading="refreshing" @click="refreshStore">
          <RotateCw class="btn-ico" :class="{ spinning: refreshing }" />
          <span>刷新状态</span>
        </el-button>
      </template>
    </PageHead>

    <!-- 离线提示横幅 -->
    <StatusBanner
      v-if="currentServer && currentServer.status !== 'online'"
      level="error"
      title="当前选中的服务器处于离线状态"
      detail="无法在该机器部署应用，请切换至在线服务器。"
    />

    <!-- 分类筛选与搜索过滤栏 -->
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
        <el-input
          v-model="searchQuery"
          placeholder="搜索应用名称 / 关键词..."
          clearable
          style="width: 220px"
        >
          <template #prefix><Search class="search-ico" /></template>
        </el-input>
      </div>
    </div>

    <!-- 应用市场网格卡片 -->
    <div v-if="filteredApps.length" class="app-grid">
      <div
        v-for="app in filteredApps"
        :key="app.id"
        class="app-card"
        :class="{ 'is-installed': isInstalled(app) }"
      >
        <div class="app-card-head">
          <div class="app-icon-wrap" :style="{ background: app.bg || 'var(--brand-bg)' }">
            <span class="app-emoji">{{ app.icon }}</span>
          </div>
          <div class="app-title-area">
            <div class="app-name-row">
              <strong class="app-name" :title="app.name">{{ app.name }}</strong>
              <span v-if="isInstalled(app)" class="badge-installed">已安装</span>
            </div>
            <div class="app-id mono">{{ app.image.split(':')[0] }}</div>
          </div>
        </div>

        <p class="app-desc" :title="app.desc">{{ app.desc }}</p>

        <div class="app-tags">
          <span class="app-cat-tag">{{ categoryName(app.category) }}</span>
          <span v-if="app.defaultPort" class="app-port-tag mono">默认端口: {{ app.defaultPort }}</span>
        </div>

        <div class="app-card-foot">
          <a v-if="app.docsUrl" :href="app.docsUrl" target="_blank" class="docs-link" title="查看官方主页/文档">
            <span>文档</span>
            <ExternalLink class="ext-ico" />
          </a>
          <span v-else></span>

          <div class="card-btn-wrap">
            <el-button
              v-if="isInstalled(app)"
              size="small"
              type="success"
              plain
              @click="openInstalledApp(app)"
            >
              打开服务 ↗
            </el-button>
            <el-button
              size="small"
              type="primary"
              :disabled="!currentServer || currentServer.status !== 'online'"
              @click="openInstallDialog(app)"
            >
              {{ isInstalled(app) ? '安装新实例' : '一键安装' }}
            </el-button>
            <el-button
              v-if="canUpgradeApp(app)"
              size="small"
              type="warning"
              plain
              :disabled="!currentServer || currentServer.status !== 'online' || deploying"
              title="仅升级由应用商店安装的无状态容器；旧容器会保留为备份"
              @click="confirmUpgrade(app)"
            >
              安全升级
            </el-button>
          </div>
        </div>
      </div>
    </div>

    <div v-else class="card empty-store">
      <el-empty description="没有找到符合筛选条件的应用，试试其他关键词" />
    </div>

    <!-- 一键安装配置抽屉 / 对话框 -->
    <el-dialog
      v-model="installDialogVisible"
      :title="`部署应用 · ${selectedApp?.name || ''}`"
      width="560px"
      destroy-on-close
    >
      <div v-if="selectedApp" class="dialog-content">
        <div class="dialog-app-header">
          <div class="app-icon-wrap small" :style="{ background: selectedApp.bg || 'var(--brand-bg)' }">
            <span class="app-emoji">{{ selectedApp.icon }}</span>
          </div>
          <div class="dialog-app-info">
            <strong>{{ selectedApp.name }}</strong>
            <span class="muted">{{ selectedApp.desc }}</span>
          </div>
        </div>

        <el-form label-position="top" class="install-form">
          <el-form-item label="目标服务器">
            <el-select v-model="targetServerId" style="width: 100%" filterable>
              <el-option
                v-for="s in servers"
                :key="s.id"
                :label="`${s.name || s.hostname || s.id} (${s.status === 'online' ? '在线' : '离线'})`"
                :value="s.id"
                :disabled="s.status !== 'online'"
              />
            </el-select>
          </el-form-item>

          <div class="form-row-2">
            <el-form-item label="容器名称 (Container Name)" required>
              <el-input v-model="installForm.containerName" placeholder="如：alist" />
            </el-form-item>
            <el-form-item label="外部访问端口 (Host Port)" required>
              <el-input-number
                v-model="installForm.hostPort"
                :min="1"
                :max="65535"
                controls-position="right"
                style="width: 100%"
              />
            </el-form-item>
          </div>

          <el-form-item v-if="selectedApp.containerDataPath" label="数据持久化目录 (Host Path)">
            <el-input v-model="installForm.dataPath" placeholder="如：/opt/apps/alist/data" />
            <span class="form-hint">应用配置文件与数据将持久化保存在该宿主机路径下，重启不丢。</span>
          </el-form-item>

          <!-- 针对有特定环境变量的应用展示配置项 -->
          <template v-if="selectedApp.envParams && selectedApp.envParams.length">
            <el-form-item
              v-for="env in selectedApp.envParams"
              :key="env.key"
              :label="env.label"
            >
              <el-input
                v-model="installForm.customEnvs[env.key]"
                :placeholder="env.placeholder"
                :type="env.isPassword ? 'password' : 'text'"
                show-password
              />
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
        <el-button
          type="primary"
          :loading="deploying"
          @click="startDeploy"
        >
          立即部署应用
        </el-button>
      </template>
    </el-dialog>

    <!-- 部署进度与实时回显弹窗 -->
    <el-dialog
      v-model="progressDialogVisible"
      :title="`正在安装 · ${selectedApp?.name || ''}`"
      width="640px"
      :close-on-click-modal="!deploying"
      :close-on-press-escape="!deploying"
      :show-close="!deploying"
    >
      <div class="progress-box">
        <div v-if="deploying" class="deploy-status-head">
          <RotateCw class="spinning text-brand" :size="18" />
          <span>正在后台检查、拉取镜像和启动容器；升级任务会保留旧容器备份。</span>
        </div>
        <div v-else-if="deploySuccess" class="deploy-status-head text-ok">
          <CheckCircle2 :size="20" />
          <strong>操作完成！容器已成功启动，请核对应用服务状态。</strong>
        </div>
        <div v-else class="deploy-status-head text-bad">
          <AlertCircle :size="20" />
          <strong>部署未完成，请查看下方状态及日志；原有容器不会被删除。</strong>
        </div>

        <el-input
          v-model="deployLogs"
          type="textarea"
          :rows="12"
          readonly
          class="deploy-log-area mono"
        />

        <div v-if="deploySuccess && webAccessUrl" class="success-actions">
          <div class="access-url-card">
            <span class="url-label">Web 管理入口：</span>
            <a :href="webAccessUrl" target="_blank" class="url-link">{{ webAccessUrl }}</a>
          </div>
        </div>
      </div>

      <template #footer>
        <div class="dialog-foot-flex">
          <el-button v-if="deploySuccess && webAccessUrl" type="success" @click="openWebUrl(webAccessUrl)">
            打开 Web 页面 ↗
          </el-button>
          <el-button v-if="deploySuccess" type="primary" plain @click="goToContainers">
            查看容器状态
          </el-button>
          <el-button :disabled="deploying" @click="progressDialogVisible = false">关闭</el-button>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ElMessage, ElMessageBox } from "element-plus";
import {
  AlertCircle, CheckCircle2, ExternalLink, RotateCw, Search, ShoppingBag
} from "lucide-vue-next";
import { api, errMsg } from "../api";
import type { Server } from "../types";
import PageHead from "../components/PageHead.vue";
import StatusBanner from "../components/StatusBanner.vue";
import { runExecAndWait } from "../utils/installScripts";
import { buildDockerDeployJob, parseDockerDeployStatus, type DockerDeployJob } from "../utils/dockerDeploy";
import { buildManagedDockerUpgradeJob, canManagedUpgrade } from "../utils/dockerUpgrade";

const props = withDefaults(defineProps<{
  serverId?: string;
  hideHead?: boolean;
}>(), {
  serverId: "",
  hideHead: false
});

const emit = defineEmits<{
  (e: "update:serverId", val: string): void;
  (e: "goToContainers"): void;
  (e: "deployed"): void;
}>();

const router = useRouter();

// 应用定义接口
export interface StoreApp {
  id: string;
  name: string;
  category: "proxy" | "monitor" | "tools" | "database" | "media" | "ai";
  icon: string;
  bg?: string;
  desc: string;
  image: string;
  defaultPort: number;
  containerPort: number;
  defaultDataPath?: string;
  containerDataPath?: string;
  docsUrl?: string;
  commandArgs?: (string | { env: string })[];
  envParams?: { key: string; label: string; placeholder: string; defaultValue?: string; isPassword?: boolean; required?: boolean }[];
  extraArgs?: string[];
}

// 精选应用模板库
const STORE_APPS: StoreApp[] = [
  // 1. 网络与代理
  {
    id: "nginx-proxy-manager",
    name: "Nginx Proxy Manager",
    category: "proxy",
    icon: "🌐",
    bg: "rgba(59, 130, 246, 0.15)",
    desc: "现代化可视化反向代理管理面板，一键为域名自动申请与续签免费 SSL 证书，支持访问控制与负载均衡。",
    image: "jc21/nginx-proxy-manager:latest",
    defaultPort: 81,
    containerPort: 81,
    defaultDataPath: "/opt/apps/npm/data",
    containerDataPath: "/data",
    docsUrl: "https://nginxproxymanager.com/",
    extraArgs: ["-v", "/opt/apps/npm/letsencrypt:/etc/letsencrypt", "-p", "80:80", "-p", "443:443"]
  },
  {
    id: "alist",
    name: "Alist",
    category: "tools",
    icon: "📁",
    bg: "rgba(16, 185, 129, 0.15)",
    desc: "强大的多存储文件列表与网盘聚合挂载工具，支持阿里云盘、百度网盘、OneDrive、WebDAV、本地磁盘等数十种协议。",
    image: "xhofe/alist:latest",
    defaultPort: 5244,
    containerPort: 5244,
    defaultDataPath: "/opt/apps/alist/data",
    containerDataPath: "/opt/alist/data",
    docsUrl: "https://alist.nn.ci/"
  },
  {
    id: "uptime-kuma",
    name: "Uptime Kuma",
    category: "monitor",
    icon: "🐻",
    bg: "rgba(245, 158, 11, 0.15)",
    desc: "超高颜值的自建服务状态监控平台，支持 HTTP(s)、TCP、Ping、DNS 探测，故障时秒级推送多渠道告警。",
    image: "louislam/uptime-kuma:1",
    defaultPort: 3001,
    containerPort: 3001,
    defaultDataPath: "/opt/apps/uptime-kuma/data",
    containerDataPath: "/app/data",
    docsUrl: "https://uptime.kuma.pet/"
  },
  {
    id: "dozzle",
    name: "Dozzle",
    category: "tools",
    icon: "📜",
    bg: "rgba(139, 92, 246, 0.15)",
    desc: "极简轻量级 Docker 容器实时日志 Web 流式查看器，内存占用仅 10MB，无需复杂配置，开箱即用。",
    image: "amir20/dozzle:latest",
    defaultPort: 8080,
    containerPort: 8080,
    docsUrl: "https://dozzle.dev/",
    extraArgs: ["-v", "/var/run/docker.sock:/var/run/docker.sock:ro"]
  },
  {
    id: "vaultwarden",
    name: "Vaultwarden",
    category: "tools",
    icon: "🔐",
    bg: "rgba(37, 99, 235, 0.15)",
    desc: "轻量级 Rust 自建密码安全管理器，完全兼容 Bitwarden 官方浏览器插件、手机 App 与桌面客户端。",
    image: "vaultwarden/server:latest",
    defaultPort: 8088,
    containerPort: 80,
    defaultDataPath: "/opt/apps/vaultwarden/data",
    containerDataPath: "/data",
    docsUrl: "https://github.com/dani-garcia/vaultwarden"
  },
  {
    id: "speedtest-x",
    name: "Speedtest-X",
    category: "tools",
    icon: "⚡",
    bg: "rgba(239, 68, 68, 0.15)",
    desc: "基于 LibreSpeed 核心的极简测速服务，测定 VPS 与客户端之间的上下行真实带宽吞吐与网络延迟。",
    image: "badapple9/speedtest-x:latest",
    defaultPort: 8989,
    containerPort: 80,
    docsUrl: "https://github.com/badapple9/speedtest-x"
  },
  {
    id: "redis",
    name: "Redis 7",
    category: "database",
    icon: "🔺",
    bg: "rgba(220, 38, 38, 0.15)",
    desc: "高性能内存键值数据库与缓存服务，支持 AOF 持久化与密码访问控制。",
    image: "redis:7-alpine",
    defaultPort: 6379,
    containerPort: 6379,
    defaultDataPath: "/opt/apps/redis/data",
    containerDataPath: "/data",
    envParams: [
      { key: "PASSWORD", label: "连接访问密码（必填）", placeholder: "请设置随机强密码", required: true, isPassword: true }
    ],
    commandArgs: ["redis-server", "--appendonly", "yes", "--requirepass", { env: "PASSWORD" }]
  },
  {
    id: "mysql",
    name: "MySQL 8.0",
    category: "database",
    icon: "🐬",
    bg: "rgba(2, 132, 199, 0.15)",
    desc: "全球最流行的开源关系型数据库管理系统，企业级高可用与数据存储基石。",
    image: "mysql:8.0",
    defaultPort: 3306,
    containerPort: 3306,
    defaultDataPath: "/opt/apps/mysql/data",
    containerDataPath: "/var/lib/mysql",
    envParams: [
      { key: "MYSQL_ROOT_PASSWORD", label: "Root 管理员密码", placeholder: "请输入强密码", required: true, isPassword: true }
    ]
  },
  {
    id: "postgres",
    name: "PostgreSQL 16",
    category: "database",
    icon: "🐘",
    bg: "rgba(30, 58, 138, 0.15)",
    desc: "功能强大、以可靠性和数据完整性著称的高级开源对象关系型数据库系统。",
    image: "postgres:16-alpine",
    defaultPort: 5432,
    containerPort: 5432,
    defaultDataPath: "/opt/apps/postgres/data",
    containerDataPath: "/var/lib/postgresql/data",
    envParams: [
      { key: "POSTGRES_PASSWORD", label: "postgres 用户密码", placeholder: "请设置随机强密码", required: true, isPassword: true }
    ]
  },
  {
    id: "minio",
    name: "MinIO 对象存储",
    category: "database",
    icon: "🪣",
    bg: "rgba(190, 18, 60, 0.15)",
    desc: "高性能兼容 AWS S3 API 的私有对象存储服务，自带简洁现代的 Web Console 控制台。",
    image: "minio/minio:latest",
    defaultPort: 9001,
    containerPort: 9001,
    defaultDataPath: "/opt/apps/minio/data",
    containerDataPath: "/data",
    envParams: [
      { key: "MINIO_ROOT_USER", label: "管理员账号", placeholder: "minioadmin", defaultValue: "minioadmin" },
      { key: "MINIO_ROOT_PASSWORD", label: "管理员密码 (至少8位)", placeholder: "minioadmin", required: true, isPassword: true }
    ],
    commandArgs: ["server", "/data", "--console-address", ":9001"],
    extraArgs: ["-p", "9000:9000"]
  },
  {
    id: "qbittorrent",
    name: "qBittorrent",
    category: "media",
    icon: "🌊",
    bg: "rgba(14, 165, 233, 0.15)",
    desc: "广受欢迎的开源 BT / PT 离线下载客户端，包含强大便捷的远程 Web UI 管理界面。",
    image: "linuxserver/qbittorrent:latest",
    defaultPort: 8085,
    containerPort: 8080,
    defaultDataPath: "/opt/apps/qbittorrent/config",
    containerDataPath: "/config",
    docsUrl: "https://www.qbittorrent.org/",
    extraArgs: ["-v", "/opt/apps/qbittorrent/downloads:/downloads", "-p", "6881:6881", "-p", "6881:6881/udp", "-e", "WEBUI_PORT=8080"]
  },
  {
    id: "ollama",
    name: "Ollama 本地大模型",
    category: "ai",
    icon: "🦙",
    bg: "rgba(244, 63, 94, 0.15)",
    desc: "轻量级开源大模型部署与运行引擎，一行命令在 VPS 上运行 DeepSeek、Llama3、Qwen、Gemma 等模型。",
    image: "ollama/ollama:latest",
    defaultPort: 11434,
    containerPort: 11434,
    defaultDataPath: "/opt/apps/ollama",
    containerDataPath: "/root/.ollama",
    docsUrl: "https://ollama.com/"
  },
  {
    id: "open-webui",
    name: "Open WebUI",
    category: "ai",
    icon: "🤖",
    bg: "rgba(99, 102, 241, 0.15)",
    desc: "极致优雅的自建 AI Web UI 交互界面，功能对齐 ChatGPT，原生支持直连 Ollama 本地模型。",
    image: "ghcr.io/open-webui/open-webui:main",
    defaultPort: 3000,
    containerPort: 8080,
    defaultDataPath: "/opt/apps/open-webui",
    containerDataPath: "/app/backend/data",
    docsUrl: "https://openwebui.com/"
  },
  {
    id: "portainer",
    name: "Portainer CE",
    category: "tools",
    icon: "🐳",
    bg: "rgba(6, 182, 212, 0.15)",
    desc: "业内最知名的容器管理看板，通过现代化 Web 页面可视化管理 Docker 容器、镜像、网络与数据卷。",
    image: "portainer/portainer-ce:latest",
    defaultPort: 9000,
    containerPort: 9000,
    defaultDataPath: "/opt/apps/portainer/data",
    containerDataPath: "/data",
    docsUrl: "https://www.portainer.io/",
    extraArgs: ["-v", "/var/run/docker.sock:/var/run/docker.sock", "-p", "9443:9443"]
  },
  {
    id: "it-tools",
    name: "IT-Tools 开发者工具箱",
    category: "tools",
    icon: "🧰",
    bg: "rgba(234, 88, 12, 0.15)",
    desc: "为开发者和系统管理员打造的便携瑞士军刀工具箱，收集了数十种常用编解码、转换器、JWT 测试与网络实用工具。",
    image: "corentinth/it-tools:latest",
    defaultPort: 8086,
    containerPort: 80,
    docsUrl: "https://it-tools.tech/"
  }
];

// 分类列表
const categories = [
  { key: "all", name: "全部应用", icon: "✨" },
  { key: "proxy", name: "网关与代理", icon: "🌐" },
  { key: "monitor", name: "监控与探针", icon: "📊" },
  { key: "tools", name: "实用工具", icon: "🛠️" },
  { key: "database", name: "数据库存储", icon: "💾" },
  { key: "media", name: "下载影音", icon: "📥" },
  { key: "ai", name: "AI 与大模型", icon: "🤖" },
];

const servers = ref<Server[]>([]);
const targetServerId = ref(localStorage.getItem("last_store_server") || "");
const currentCat = ref("all");
const searchQuery = ref("");
const refreshing = ref(false);
const runningContainers = ref<{ name: string; image: string; state?: string }[]>([]);
let containerSnapshotVersion = 0;

// 对话框状态
const installDialogVisible = ref(false);
const selectedApp = ref<StoreApp | null>(null);
const deploying = ref(false);
const progressDialogVisible = ref(false);
const deploySuccess = ref(false);
const deployLogs = ref("");
const webAccessUrl = ref("");

const installForm = ref({
  containerName: "",
  hostPort: 80,
  dataPath: "",
  restartPolicy: "always",
  customEnvs: {} as Record<string, string>
});

const currentServer = computed(() => servers.value.find(s => s.id === targetServerId.value));

function catCount(catKey: string): number {
  if (catKey === "all") return STORE_APPS.length;
  return STORE_APPS.filter(a => a.category === catKey).length;
}

function categoryName(key: string): string {
  const found = categories.find(c => c.key === key);
  return found ? found.name : key;
}

const filteredApps = computed(() => {
  return STORE_APPS.filter(app => {
    if (currentCat.value !== "all" && app.category !== currentCat.value) return false;
    if (searchQuery.value.trim()) {
      const q = searchQuery.value.toLowerCase().trim();
      const matchName = app.name.toLowerCase().includes(q);
      const matchDesc = app.desc.toLowerCase().includes(q);
      const matchImg = app.image.toLowerCase().includes(q);
      if (!matchName && !matchDesc && !matchImg) return false;
    }
    return true;
  });
});

function canUpgradeApp(app: StoreApp): boolean {
  return canManagedUpgrade(app.id, !!app.containerDataPath) &&
    runningContainers.value.some(c => c.name === app.id && c.state === "running");
}

function isInstalled(app: StoreApp): boolean {
  const imageRepo = app.image.split(":")[0].toLowerCase();
  return runningContainers.value.some(c =>
    c.name.toLowerCase() === app.id ||
    c.image.toLowerCase() === imageRepo ||
    c.image.toLowerCase().startsWith(imageRepo + ":")
  );
}

async function loadServers() {
  try {
    const { data } = await api.get<{ items: Server[] }>("/servers");
    servers.value = data.items || [];
    if (props.serverId && servers.value.some(s => s.id === props.serverId)) {
      targetServerId.value = props.serverId;
    } else if (!targetServerId.value || !servers.value.some(s => s.id === targetServerId.value)) {
      const firstOnline = servers.value.find(s => s.status === "online");
      if (firstOnline) {
        targetServerId.value = firstOnline.id;
        localStorage.setItem("last_store_server", firstOnline.id);
      }
    }
    if (targetServerId.value) {
      void fetchRunningContainers(targetServerId.value);
    }
  } catch (e) {
    console.error("loadServers error:", e);
  }
}

watch(() => props.serverId, (newId) => {
  if (newId && newId !== targetServerId.value) {
    targetServerId.value = newId;
    void fetchRunningContainers(newId);
  }
});

async function fetchRunningContainers(sid: string) {
  const request = ++containerSnapshotVersion;
  runningContainers.value = [];
  if (!sid) return;
  try {
    const res = await api.get<{ containers: { name: string; image: string; state?: string }[] }>(`/servers/${encodeURIComponent(sid)}/docker`, {
      timeout: 20000,
      validateStatus: s => s === 200 || s === 202
    });
    if (request !== containerSnapshotVersion || sid !== targetServerId.value) return;
    if (res.status === 200 && Array.isArray(res.data?.containers)) {
      runningContainers.value = res.data.containers;
    }
  } catch {
    if (request === containerSnapshotVersion) runningContainers.value = [];
  }
}

function onServerChange(newId: string) {
  localStorage.setItem("last_store_server", newId);
  emit("update:serverId", newId);
  void fetchRunningContainers(newId);
}

async function refreshStore() {
  refreshing.value = true;
  await loadServers();
  ElMessage.success("状态已刷新");
  refreshing.value = false;
}

function openInstallDialog(app: StoreApp) {
  if (localStorage.getItem(DEPLOY_JOB_KEY)) {
    ElMessage.warning("尚有部署任务需要确认，请先查看状态");
    resumeDeployment();
    return;
  }
  selectedApp.value = app;
  const defEnvs: Record<string, string> = {};
  if (app.envParams) {
    for (const p of app.envParams) {
      defEnvs[p.key] = p.defaultValue || "";
    }
  }
  installForm.value = {
    containerName: app.id,
    hostPort: app.defaultPort,
    dataPath: app.containerDataPath ? (app.defaultDataPath || `/opt/apps/${app.id}/data`) : "",
    restartPolicy: "always",
    customEnvs: defEnvs
  };
  installDialogVisible.value = true;
}

// 后台任务仅持久化 ID 和服务器信息；不把密码或命令写入浏览器存储。
const DEPLOY_JOB_KEY = "server_panel_docker_deploy_job";
interface StoredDeployJob {
  serverId: string; appId: string; jobId: string; port: number; startedAt: number;
  mode?: "install" | "upgrade";
}
let deployGeneration = 0;

function restoreJobPlan(job: StoredDeployJob): DockerDeployJob {
  // jobId 在恢复时再次校验，防止本地存储中的值进入 Shell。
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

async function monitorDeployment(job: StoredDeployJob, plan: DockerDeployJob, generation: number) {
  let errors = 0;
  for (let attempt = 0; attempt < 180 && generation === deployGeneration; attempt++) {
    try {
      const response = await runExecAndWait(job.serverId, plan.statusScript, 6);
      if (generation !== deployGeneration) return;
      if (!response.ok) throw new Error(response.output || "获取任务状态失败");
      errors = 0;
      const state = parseDockerDeployStatus(response.output);
      deployLogs.value = response.output.replace(/^DEPLOY_STATE:[^\n]*\n?/, "") || "等待远端部署日志…";
      if (state === "success") {
        deploySuccess.value = true;
        deploying.value = false;
        localStorage.removeItem(DEPLOY_JOB_KEY);
        const srv = servers.value.find(s => s.id === job.serverId);
        const host = srv?.ipv4 || srv?.hostname || window.location.hostname;
        webAccessUrl.value = `http://${host}:${job.port}`;
        ElMessage.success(job.mode === "upgrade" ? "升级完成，旧容器已保留为备份" : "新应用容器已成功创建");
        emit("deployed");
        if (job.serverId === targetServerId.value) void fetchRunningContainers(job.serverId);
        return;
      }
      if (state === "failed") {
        deploySuccess.value = false;
        deploying.value = false;
        localStorage.removeItem(DEPLOY_JOB_KEY);
        ElMessage.error(job.mode === "upgrade"
          ? "升级未完成，请检查旧容器恢复情况和日志"
          : "部署失败；未删除同名旧容器，请查看日志");
        return;
      }
      if (state === "unknown" && attempt > 4) throw new Error("远端任务状态不存在");
    } catch (e: unknown) {
      if (generation !== deployGeneration) return;
      if (++errors >= 5) {
        deploying.value = false;
        deployLogs.value += `\n状态暂时无法查询：${errMsg(e, "网络错误")}。任务可能仍在运行，重新进入应用商店可继续查看。`;
        ElMessage.warning("部署结果未确认，请勿立即重复部署");
        return;
      }
    }
    await new Promise<void>(resolve => window.setTimeout(resolve, 3000));
  }
  if (generation === deployGeneration) {
    deploying.value = false;
    deployLogs.value += "\n任务检查超时。后台任务可能仍在运行，重新进入应用商店可继续查看。";
    ElMessage.warning("尚未确认最终部署结果，请勿重复部署");
  }
}

function resumeDeployment() {
  const raw = localStorage.getItem(DEPLOY_JOB_KEY);
  if (!raw || deploying.value) return;
  try {
    const job = JSON.parse(raw) as StoredDeployJob;
    if (!job.serverId || !job.appId || !Number.isInteger(job.port) ||
      Date.now() - job.startedAt > 86400000) {
      localStorage.removeItem(DEPLOY_JOB_KEY);
      return;
    }
    const plan = restoreJobPlan(job);
    selectedApp.value = STORE_APPS.find(app => app.id === job.appId) ?? null;
    deploying.value = true;
    deploySuccess.value = false;
    progressDialogVisible.value = true;
    deployLogs.value = "正在恢复远端部署任务状态…";
    void monitorDeployment(job, plan, ++deployGeneration);
  } catch {
    localStorage.removeItem(DEPLOY_JOB_KEY);
  }
}

async function startDeploy() {
  if (deploying.value || !selectedApp.value || !targetServerId.value) return;
  const app = selectedApp.value;
  const srv = currentServer.value;
  if (!srv || srv.status !== "online") {
    ElMessage.error("目标服务器离线，无法部署");
    return;
  }
  if (localStorage.getItem(DEPLOY_JOB_KEY)) {
    ElMessage.warning("存在尚未确认的部署任务，请先查看任务状态");
    resumeDeployment();
    return;
  }
  let plan: DockerDeployJob;
  // getRandomValues 可用于非 HTTPS 的内网管理面板，randomUUID 在非安全上下文可能不存在。
  const randomBytes = new Uint8Array(16);
  crypto.getRandomValues(randomBytes);
  const jobId = Array.from(randomBytes, b => b.toString(16).padStart(2, "0")).join("");
  try {
    const environment: Record<string, string> = {};
    for (const param of app.envParams ?? []) {
      const value = installForm.value.customEnvs[param.key] ?? param.defaultValue ?? "";
      if (param.required && value.length < 12) throw new Error(`${param.label}必须至少 12 个字符`);
      if (value) environment[param.key] = value;
    }
    plan = buildDockerDeployJob({
      name: installForm.value.containerName.trim() || app.id,
      image: app.image,
      managedAppId: app.id,
      hostPort: installForm.value.hostPort,
      containerPort: app.containerPort,
      hostPath: installForm.value.dataPath.trim(),
      containerPath: app.containerDataPath,
      restartPolicy: installForm.value.restartPolicy as "always" | "unless-stopped" | "on-failure",
      environment,
      extraArgs: app.extraArgs,
      commandArgs: app.commandArgs
    }, jobId);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "部署参数不合法"));
    return;
  }
  deploying.value = true;
  deploySuccess.value = false;
  deployLogs.value = "正在提交远端后台部署任务…";
  const job: StoredDeployJob = {
    serverId: targetServerId.value, appId: app.id, jobId,
    port: installForm.value.hostPort, startedAt: Date.now(), mode: "install"
  };
  await submitBackgroundJob(job, plan);
}

async function submitBackgroundJob(job: StoredDeployJob, plan: DockerDeployJob) {
  localStorage.setItem(DEPLOY_JOB_KEY, JSON.stringify(job));
  try {
    const outcome = await runExecAndWait(job.serverId, plan.startScript, 6);
    if (!outcome.ok || !outcome.output.includes("DEPLOY_JOB_STARTED")) {
      throw new Error(outcome.output || "未收到后台任务启动回执");
    }
    installDialogVisible.value = false;
    progressDialogVisible.value = true;
    void monitorDeployment(job, plan, ++deployGeneration);
  } catch (e: unknown) {
    deploying.value = false;
    deployLogs.value = `启动任务未得到确认：${errMsg(e, "网络错误")}。请检查远端容器状态后重试。`;
    progressDialogVisible.value = true;
    ElMessage.warning("无法确认部署是否启动，任务记录已保留，重新进入页面可检查状态");
  }
}

/**
 * Explicit opt-in upgrade for reviewed stateless catalog apps only.
 * Never assumes an arbitrary same-name container is managed: the Agent-side
 * script verifies the management label and current Docker identity.
 */
async function confirmUpgrade(app: StoreApp) {
  const srv = currentServer.value;
  if (!canUpgradeApp(app) || !srv || srv.status !== "online") {
    ElMessage.error("该应用不支持自动升级，或当前服务器不可用");
    return;
  }
  if (localStorage.getItem(DEPLOY_JOB_KEY)) {
    ElMessage.warning("已有尚未确认的部署任务，请先查看状态");
    resumeDeployment();
    return;
  }
  try {
    await ElMessageBox.prompt(
      `即将升级服务器“${srv.name || srv.hostname || srv.id}”上的 ${app.id}。此操作会短暂停止原容器，成功后保留原容器备份；失败时尝试恢复原容器。仅支持应用商店管理的无状态实例，不会迁移持久化数据。请输入容器名称“${app.id}”确认。`,
      "确认无状态容器升级",
      {
        inputPlaceholder: app.id,
        inputValidator: value => value === app.id || "请输入完整、正确的容器名称",
        confirmButtonText: "确认停机并升级",
        cancelButtonText: "取消",
        type: "warning"
      }
    );
  } catch {
    return;
  }
  const randomBytes = new Uint8Array(16);
  crypto.getRandomValues(randomBytes);
  const jobId = Array.from(randomBytes, b => b.toString(16).padStart(2, "0")).join("");
  let plan: DockerDeployJob;
  try {
    plan = buildManagedDockerUpgradeJob({
      name: app.id,
      image: app.image,
      managedAppId: app.id,
      hostPort: app.defaultPort,
      containerPort: app.containerPort,
      restartPolicy: "always",
      extraArgs: app.extraArgs,
      commandArgs: app.commandArgs
    }, jobId);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "升级参数不合法"));
    return;
  }
  selectedApp.value = app;
  deploying.value = true;
  deploySuccess.value = false;
  deployLogs.value = "正在预检旧容器与拉取升级镜像；旧容器在拉取阶段继续运行…";
  const job: StoredDeployJob = {
    serverId: srv.id, appId: app.id, jobId,
    port: app.defaultPort, startedAt: Date.now(), mode: "upgrade"
  };
  await submitBackgroundJob(job, plan);
}

function openInstalledApp(app: StoreApp) {
  const srv = currentServer.value;
  const host = srv?.ipv4 || srv?.hostname || window.location.hostname;
  window.open(`http://${host}:${app.defaultPort}`, "_blank");
}

function openWebUrl(url: string) {
  window.open(url, "_blank");
}

function goToContainers() {
  progressDialogVisible.value = false;
  emit("goToContainers");
  router.push("/containers");
}

onMounted(async () => {
  await loadServers();
  resumeDeployment();
});
onUnmounted(() => { deployGeneration++; });
</script>

<style scoped>
.lbl-srv {
  font-size: 13px;
  color: var(--ink-3);
  margin-right: -4px;
}
.btn-ico {
  width: 14px;
  height: 14px;
  margin-right: 4px;
}
.btn-ico.spinning {
  animation: spin 1s linear infinite;
}
@keyframes spin { 100% { transform: rotate(360deg); } }

/* 分类与搜索过滤栏 */
.store-filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 20px;
  gap: 16px;
  flex-wrap: wrap;
}

.cat-tabs {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.cat-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 14px;
  border-radius: 99px;
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--ink-2);
  cursor: pointer;
  font-size: 13px;
  font-weight: 500;
  transition: all .15s ease;
}

.cat-pill:hover {
  background: var(--hover);
  color: var(--ink);
}

.cat-pill.active {
  background: var(--ink);
  color: var(--bg);
  border-color: var(--ink);
}

.cat-icon { font-size: 14px; }
.cat-count { font-size: 11px; opacity: 0.7; }
.search-ico { width: 14px; height: 14px; color: var(--ink-3); }

/* 应用网格 */
.app-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 18px;
}

.app-card {
  background: var(--surface);
  border: 1px solid var(--card-border);
  box-shadow: var(--card-shadow);
  border-radius: 12px;
  padding: 20px;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  transition: transform .15s ease, box-shadow .15s ease, border-color .15s ease;
}

.app-card:hover {
  transform: translateY(-2px);
  box-shadow: var(--card-shadow-hover);
  border-color: var(--brand);
}

.app-card.is-installed {
  border-color: rgba(22, 163, 74, 0.4);
}

.app-card-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}

.app-icon-wrap {
  width: 48px;
  height: 48px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.app-icon-wrap.small {
  width: 42px;
  height: 42px;
}

.app-emoji {
  font-size: 24px;
}

.app-title-area {
  flex: 1;
  min-width: 0;
}

.app-name-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.app-name {
  font-size: 15px;
  font-weight: 700;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.badge-installed {
  font-size: 10px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: 99px;
  background: var(--ok-bg);
  color: var(--ok);
  white-space: nowrap;
}

.app-id {
  font-size: 11.5px;
  color: var(--ink-3);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.app-desc {
  font-size: 12.5px;
  color: var(--ink-2);
  line-height: 1.5;
  margin: 0 0 14px;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  height: 38px;
}

.app-tags {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.app-cat-tag, .app-port-tag {
  font-size: 11px;
  padding: 2px 7px;
  border-radius: 4px;
  background: var(--bg);
  color: var(--ink-3);
}

.app-port-tag {
  font-weight: 600;
  color: var(--brand);
}

.app-card-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}

.docs-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 12px;
  color: var(--ink-3);
  text-decoration: none;
  transition: color .15s ease;
}
.docs-link:hover { color: var(--brand); }
.ext-ico { width: 13px; height: 13px; }

.card-btn-wrap {
  display: flex;
  gap: 8px;
}

/* 弹窗样式 */
.dialog-app-header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px;
  background: var(--bg);
  border-radius: 8px;
  margin-bottom: 18px;
}

.dialog-app-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.dialog-app-info strong {
  font-size: 14px;
  color: var(--ink);
}

.form-row-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
}

.form-hint {
  font-size: 11.5px;
  color: var(--ink-3);
  margin-top: 4px;
  display: block;
}

.deploy-status-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  margin-bottom: 12px;
}

.deploy-log-area {
  font-size: 12px;
  line-height: 1.5;
  background: var(--term-bg, #0b0f19);
  color: var(--term-fg, #e2e8f0);
}

.success-actions {
  margin-top: 14px;
}

.access-url-card {
  display: flex;
  align-items: center;
  padding: 10px 14px;
  background: var(--ok-bg);
  border: 1px solid rgba(22, 163, 74, 0.2);
  border-radius: 8px;
  font-size: 13px;
}

.url-label {
  color: var(--ink-3);
  font-weight: 500;
}

.url-link {
  color: var(--ok);
  font-weight: 700;
  font-family: monospace;
  text-decoration: underline;
}

.dialog-foot-flex {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  width: 100%;
}

.empty-store {
  padding: 50px 20px;
  text-align: center;
}
</style>
