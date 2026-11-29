// 应用商店精选应用模板库。与视图解耦，供 DockerStore 及后续页面复用。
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

export const STORE_APPS: StoreApp[] = [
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
