// 常用脚本库：内置预置命令清单 + 用户自定义脚本的 localStorage 持久化。
// 从 Servers.vue 抽离，避免视图组件里堆 JSON 读写与增删样板逻辑。
import { ref } from "vue";

export interface SavedScript {
  id: string;
  name: string;
  script: string;
}

export interface PresetScriptGroup {
  label: string;
  scripts: { name: string; script: string }[];
}

/** 旧站点沿用同一 key，保证升级后用户已保存的脚本不丢。 */
export const SAVED_SCRIPTS_KEY = "server_panel_custom_scripts";

/** 系统预置脚本组（只读，不落盘）。 */
export const PRESET_SCRIPT_GROUPS: PresetScriptGroup[] = [
  {
    label: "📊 系统体检与资源分析",
    scripts: [
      {
        name: "常用综合体检 (系统内核 / 运行时间 / 磁盘分区 / 内存余量)",
        script: `uname -a && echo '--- UPTIME ---' && uptime && echo '--- DISK ---' && df -h / && echo '--- MEMORY ---' && free -m`,
      },
      {
        name: "系统负载与高 CPU 消耗进程 Top 6",
        script: `uptime && echo '--- TOP PROCESSES ---' && ps aux --sort=-%cpu | head -n 7`,
      },
      {
        name: "TCP BBR 拥塞控制与队列规则检查",
        script: `sysctl net.ipv4.tcp_congestion_control net.core.default_qdisc`,
      },
    ],
  },
  {
    label: "🐳 Docker 容器运维",
    scripts: [
      {
        name: "Docker 容器运行清单与端口映射",
        script: `docker ps --format 'table {{.Names}}\\t{{.Status}}\\t{{.Ports}}'`,
      },
      {
        name: "清理未使用的 Docker 镜像、容器与构建缓存",
        script: `docker system prune -f`,
      },
    ],
  },
  {
    label: "🌐 网络诊断与出口测速",
    scripts: [
      {
        name: "三网公网出口 IPv4 探测与测速",
        script: `curl -s4m 5 https://api.ipify.org && echo '' && curl -s4m 5 -o /dev/null -w '测速耗时: %{time_total}s 速度: %{speed_download}B/s\\n' https://speed.hetzner.de/100MB.bin`,
      },
    ],
  },
  {
    label: "🧹 垃圾清理与维护",
    scripts: [
      {
        name: "清理 apt/yum 软件包缓存与 3 天前日志",
        script: `apt-get clean 2>/dev/null || yum clean all 2>/dev/null; journalctl --vacuum-time=3d 2>/dev/null; echo 'Cleanup done.'`,
      },
    ],
  },
];

/** 逐项校验，避免本地被手改成非数组/缺字段后整页白屏。 */
function sanitize(raw: unknown): SavedScript[] {
  if (!Array.isArray(raw)) return [];
  return raw.flatMap((item): SavedScript[] => {
    if (!item || typeof item !== "object") return [];
    const { id, name, script } = item as Partial<SavedScript>;
    if (typeof script !== "string" || !script) return [];
    return [{
      id: typeof id === "string" && id ? id : `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
      name: typeof name === "string" && name ? name : "未命名脚本",
      script,
    }];
  });
}

export function readSavedScripts(): SavedScript[] {
  if (typeof localStorage === "undefined") return [];
  try {
    const raw = localStorage.getItem(SAVED_SCRIPTS_KEY);
    if (!raw) return [];
    return sanitize(JSON.parse(raw));
  } catch (e) {
    console.error("Failed to parse custom scripts", e);
    return [];
  }
}

export function writeSavedScripts(items: readonly SavedScript[]): void {
  if (typeof localStorage === "undefined") return;
  try {
    localStorage.setItem(SAVED_SCRIPTS_KEY, JSON.stringify(items));
  } catch (e) {
    console.error("Failed to save custom scripts", e);
  }
}

export function createSavedScript(name: string, script: string): SavedScript {
  return {
    id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    name,
    script,
  };
}

/** 视图侧统一入口：响应式列表 + 读盘 / 落盘 / 新增 / 删除。 */
export function useSavedScripts() {
  const items = ref<SavedScript[]>([]);

  function load(): void {
    items.value = readSavedScripts();
  }

  function persist(): void {
    writeSavedScripts(items.value);
  }

  function add(name: string, script: string): SavedScript {
    const item = createSavedScript(name, script);
    items.value = [item, ...items.value];
    persist();
    return item;
  }

  function remove(id: string): SavedScript | undefined {
    const index = items.value.findIndex(item => item.id === id);
    if (index < 0) return undefined;
    const [removed] = items.value.splice(index, 1);
    persist();
    return removed;
  }

  return { items, load, persist, add, remove };
}
