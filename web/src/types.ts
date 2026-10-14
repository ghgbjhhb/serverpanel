// 面板共享类型：与后端 JSON 对齐，代替各 view 的 any。
export interface LiveMetrics {
  cpu_usage: number; mem_used: number; mem_total: number;
  disks: { path: string; fstype: string; total: number; used: number; usage: number }[];
  net_rx_bps: number; net_tx_bps: number; net_total_rx: number; net_total_tx: number;
  load1: number; load5: number; load15: number;
  procs: { pid: number; user: string; name: string; cpu: number; mem: number }[];
  services?: Record<string, string>;
  cert_expiry?: Record<string, number>;
}

export interface Server {
  id: string; name: string; hostname: string; ipv4: string; ipv6: string;
  os: string; arch: string; agent_version: string; cpu_model: string; cpu_cores: number;
  mem_total: number; boot_time: number; status: string;
  group?: string; note?: string; last_apply?: string;
  last_heartbeat: string; last_metrics?: LiveMetrics;
  capabilities?: { log_stream?: boolean; files?: boolean; exec_stream?: boolean };
}

export interface MetricRow {
  cpu_usage: number;
  memory_usage: number;
  disk_usage?: number;
  network_rx?: number;
  network_tx?: number;
  load1?: number;
  load5?: number;
  load15?: number;
  created_at: string;
}

export interface AlertItem {
  id: number; server_id: string; kind: string; message: string;
  status: string; created_at: string;
}

export interface AuditItem {
  id: number; action: string; target: string; ip: string;
  status: string; detail?: string; created_at: string;
}

export interface BackupItem {
  id: number; filename: string; version: string; size: number; created_at: string;
}

export interface FirewallRule {
  id?: number; protocol: string; port_start: number; port_end: number;
  source: string; action: string; comment?: string; enabled: boolean;
}

export interface RealmRule {
  id?: number; name: string; listen_addr: string; remote_addr: string;
  protocol: string; enabled: boolean;
}

export interface FrpProxy {
  id?: number; server_id?: string; name: string; type: string;
  local_host: string; local_port: number; remote_port?: number;
  subdomain?: string; public_url?: string; status?: string;
}

// FrpProxyDraft 新建草稿：name 由后端自动生成（p-<port>），前端可空。
export type FrpProxyDraft = Omit<FrpProxy, "name"> & { name?: string };

export interface SettingsState {
  cpu_warn: number; mem_warn: number; disk_warn: number; offline_sec?: number;
  alert_streak?: number; cert_warn_days?: number; mute_until?: string | null;
  webhook_url: string; frps_addr: string; frps_token: string;
  timezone: string;
  smtp_host: string; smtp_port?: number; smtp_user: string; smtp_pass: string;
  smtp_from: string; notify_mail: string; login_notify?: boolean;
}
