// 面板共享类型：与后端 JSON 对齐，代替各 view 的 any。
export interface LiveMetrics {
  cpu_usage: number; mem_used: number; mem_total: number;
  disks: { path: string; fstype: string; total: number; used: number; usage: number }[];
  net_rx_bps: number; net_tx_bps: number; net_total_rx: number; net_total_tx: number;
  disk_read_bps?: number; disk_write_bps?: number; disk_total_read?: number; disk_total_write?: number;
  load1: number; load5: number; load15: number;
  procs: { pid: number; user: string; name: string; cmd?: string; cpu: number; mem: number }[];
  services?: Record<string, string>;
  cert_expiry?: Record<string, number>;
}

export interface ProbeSummary {
  latency_ms: number;
  loss_percent: number;
}

// 按模块维度记录的最近一次下发结果，last_apply_by_kind[kind] 对应各功能模块。
export interface ApplyRecord {
  status: string;      // "ok" | "fail" | "error"
  message: string;     // 例如 "firewall ok" / "realm fail: ..."
  updated_at?: string; // RFC3339
}

export interface Server {
  id: string; name: string; hostname: string; ipv4: string; ipv6: string;
  os: string; arch: string; agent_version: string; cpu_model: string; cpu_cores: number;
  mem_total: number; boot_time: number; status: string;
  group?: string; tags?: string[]; note?: string; last_apply?: string;
  last_apply_by_kind?: Record<string, ApplyRecord>;
  traffic_limit_gb?: number; traffic_alert_pct?: number;
  traffic_reset_day?: number;
  traffic_billing_mode?: "rx_tx" | "tx" | "max" | string;
  traffic_offset_gb?: number;
  last_heartbeat: string; last_metrics?: LiveMetrics;
  capabilities?: Record<string, boolean | undefined>;
  probes?: Record<string, ProbeSummary>;
}

export interface PublicServerItem {
  id: string;
  name: string;
  group?: string;
  region: string;
  flag: string;
  status: string;
  os: string;
  arch: string;
  cpu_usage: number;
  mem_used: number;
  mem_total: number;
  mem_percent: number;
  disk_usage: number;
  net_rx_bps: number;
  net_tx_bps: number;
  net_total_rx: number;
  net_total_tx: number;
  boot_time: number;
  last_heartbeat?: string;
  probes?: Record<string, ProbeSummary>;
}

export interface PublicClusterStats {
  total_servers: number;
  online_servers: number;
  offline_servers: number;
  cluster_uptime_pct: number;
  cluster_rx_bps: number;
  cluster_tx_bps: number;
  avg_telecom_ms: number;
  avg_unicom_ms: number;
  avg_mobile_ms: number;
  health_status: "operational" | "degraded" | "critical";
  updated_at: string;
}

export interface PublicStatusData {
  cluster: PublicClusterStats;
  servers: PublicServerItem[];
}

export interface MetricRow {
  cpu_usage: number;
  memory_usage: number;
  disk_usage?: number;
  network_rx?: number;
  network_tx?: number;
  disk_read?: number;
  disk_write?: number;
  load1?: number;
  load5?: number;
  load15?: number;
  created_at: string;
}

export interface AlertItem {
  id: number; server_id: string; kind: string; message: string;
  status: string; created_at: string;
  // 子键：apply 下发失败的模块名（upgrade/firewall/realm/frp/general）或服务名。非必返。
  sub?: string;
  // 告警最近一次活跃时间（持续超限会不断刷新），用于展示「最近活跃」。
  updated_at?: string;
}

export interface AuditItem {
  id: number; action: string; target: string; ip: string;
  status: string; detail?: string; created_at: string;
  user_id?: number; username?: string;
}

export interface BackupItem {
  id: number; filename: string; version: string; size: number; created_at: string;
  available?: boolean;
}

export interface FirewallRule {
  id?: number; protocol: string; port_start: number; port_end: number;
  source: string; action: string; comment?: string; enabled: boolean;
  priority?: number; // 优先级：数字越小越先匹配；旧规则无该字段，后端按创建序处理
}

// 主机实时规则（Agent 巡检上报），与 proto.FirewallLiveRule 对齐。
export interface FirewallLiveRule {
  number?: number;
  action: string;      // allow / deny / reject / limit
  protocol: string;    // tcp / udp / icmp / all
  port?: string;       // "22" / "8000:8100" / ""（icmp）
  source?: string;     // "any" / IP / CIDR
  comment?: string;
  managed?: boolean;   // 是否由本面板纳管
  raw?: string;
}

// 主机防火墙实时巡检快照，与 proto.FirewallInspectResult 对齐。
export interface FirewallInspectResult {
  engine: string;      // ufw / firewalld / nftables / iptables / none
  active: boolean;
  default_in?: string;
  default_out?: string;
  ssh_ports?: number[];
  rules: FirewallLiveRule[];
  raw?: string;
  error?: string;
  observed_at?: string; // RFC3339
}

export interface RealmRule {
  id?: number; name: string; listen_addr: string; remote_addr: string;
  protocol: string; enabled: boolean; remark?: string;
}

export interface FrpProxy {
  id?: number; server_id?: string; name: string; type: string;
  local_host: string; local_port: number; remote_port?: number;
  subdomain?: string; public_url?: string; status?: string; enabled?: boolean;
}

// FrpProxyDraft 新建草稿：name 由后端自动生成（p-<port>），前端可空。
export type FrpProxyDraft = Omit<FrpProxy, "name"> & { name?: string };

export interface SettingsState {
  cpu_warn: number; mem_warn: number; disk_warn: number; offline_sec?: number;
  alert_streak?: number; cert_warn_days?: number; mute_until?: string | null;
  webhook_url: string; frps_addr: string; frps_token: string;
  timezone: string;
  probe_telecom?: string; probe_unicom?: string; probe_mobile?: string;
  smtp_host: string; smtp_port?: number; smtp_user: string; smtp_pass: string;
  smtp_from: string; notify_mail: string; login_notify?: boolean;
}

export interface StatusMonitorBucket {
  start: string; end: string; state: "up" | "down" | "unknown";
}

export interface StatusMonitorNetworkBucket {
  start: string; end: string; latency_ms: number | null; loss_percent: number | null;
  samples: number; sent: number; received: number; errors: number;
}
export interface StatusMonitorNetwork {
  carrier: "telecom" | "unicom" | "mobile"; target: string; sampled_at: string | null;
  fresh: boolean; sent: number; received: number; latency_ms: number | null;
  loss_percent: number | null; error: string; history: StatusMonitorNetworkBucket[];
}
export interface StatusMonitorItem {
  server_id: string; name: string; address: string; status: "up" | "down" | "unknown";
  last_seen: string | null; uptime_percent: number | null; history: StatusMonitorBucket[];
  network: StatusMonitorNetwork[];
}

export interface StatusMonitorReport {
  range: "24h" | "7d"; from: string; to: string; updated_at: string; bucket_seconds: number;
  online?: number; offline?: number; unknown?: number; items: StatusMonitorItem[];
}

