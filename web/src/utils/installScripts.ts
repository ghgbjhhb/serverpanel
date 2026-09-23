// 一键安装脚本：走现有 exec 下发通道（confirm 门 + 审计留痕），无需后端改动。
// 约束：Agent 侧单次 exec 30s 超时，因此耗时安装必须 nohup 后台化，前台只回 started 标记，
// 进度看 /tmp/*.log（查看进度按钮用 tail 拉）。
import { api } from "../api";

export const REALM_VERSION = "v2.9.4";
export const DOCKER_LOG = "/tmp/docker-install.log";
export const REALM_LOG = "/tmp/realm-install.log";

// Docker 安装：已装则直接报版本；后台 apt/dnf/yum/apk，兜底官方脚本。
export const DOCKER_INSTALL_SCRIPT = [
  `if command -v docker >/dev/null 2>&1; then docker --version; echo ALREADY_INSTALLED; exit 0; fi`,
  `[ "$(id -u)" = "0" ] || { echo NEED_ROOT; exit 1; }`,
  `nohup bash -c 'if command -v apt-get >/dev/null 2>&1; then apt-get update && apt-get install -y docker.io && systemctl enable --now docker; elif command -v dnf >/dev/null 2>&1; then dnf install -y docker && systemctl enable --now docker; elif command -v yum >/dev/null 2>&1; then yum install -y docker && systemctl enable --now docker; elif command -v apk >/dev/null 2>&1; then apk add docker && rc-update add docker default && service docker start; else curl -fsSL https://get.docker.com | sh; fi; docker --version' >${DOCKER_LOG} 2>&1 &`,
  `echo INSTALL_STARTED`,
].join("\n");

// Docker 纯启动：已装但 daemon 没跑时用，前台 30s 内完成。
export const DOCKER_START_SCRIPT = [
  `command -v docker >/dev/null 2>&1 || { echo DOCKER_MISSING; exit 1; }`,
  `if command -v systemctl >/dev/null 2>&1; then systemctl enable --now docker; elif command -v service >/dev/null 2>&1; then service docker start; elif command -v rc-service >/dev/null 2>&1; then rc-service docker start; fi`,
  `docker info >/dev/null 2>&1 && echo DOCKER_RUNNING || { echo DOCKER_START_FAILED; exit 1; }`,
].join("\n");

// realm 安装：按 arch 取官方 release 二进制，落 /usr/local/bin，注册 systemd（enable 不 start，
// 首条规则下发时 Agent 会 restart 拉起；空配置写 endpoints = [] 占位）。
export const REALM_INSTALL_SCRIPT = [
  `command -v realm >/dev/null 2>&1 && { echo ALREADY_INSTALLED; exit 0; }`,
  `[ "$(id -u)" = "0" ] || { echo NEED_ROOT; exit 1; }`,
  `nohup bash -c 'set -e; V=${REALM_VERSION}; arch=$(uname -m); case $arch in x86_64) T=x86_64-unknown-linux-gnu;; aarch64|arm64) T=aarch64-unknown-linux-gnu;; *) echo "unsupported arch: $arch"; exit 1;; esac; cd /tmp; curl -fsSL -o realm.tgz https://github.com/zhboner/realm/releases/download/$V/realm-$T.tar.gz; tar xzf realm.tgz; install -m 755 realm /usr/local/bin/realm; mkdir -p /etc/realm; [ -f /etc/realm/config.toml ] || printf "endpoints = []\\n" > /etc/realm/config.toml; printf "[Unit]\\nDescription=realm relay\\nAfter=network-online.target\\n\\n[Service]\\nExecStart=/usr/local/bin/realm -c /etc/realm/config.toml\\nRestart=always\\nRestartSec=3\\n\\n[Install]\\nWantedBy=multi-user.target\\n" > /etc/systemd/system/realm.service; systemctl daemon-reload; systemctl enable realm; /usr/local/bin/realm --version' >${REALM_LOG} 2>&1 &`,
  `echo INSTALL_STARTED`,
].join("\n");

export interface ExecOutcome { ok: boolean; output: string }

/** 下发脚本并轮询回执：后台脚本秒级返回，轮询 15×3s 足够；前台长任务靠 Agent 30s 熔断。 */
export async function runExecAndWait(serverId: string, script: string, rounds = 15): Promise<ExecOutcome> {
  const post = await api.post(`/servers/${encodeURIComponent(serverId)}/exec`, { script, confirm: true });
  const trace = post.data?.trace_id as string;
  if (!trace) return { ok: false, output: "下发失败：无回执 ID" };
  for (let i = 0; i < rounds; i++) {
    let res;
    try {
      res = await api.get(`/servers/${encodeURIComponent(serverId)}/exec/${encodeURIComponent(trace)}`);
    } catch (e: unknown) {
      const code = (e as { response?: { status?: number } })?.response?.status;
      if (code === 202) continue;
      if (code === 404) return { ok: false, output: "回执过期或未知（trace 丢失）" };
      throw e;
    }
    const st = res.data?.status as string;
    const out = String(res.data?.output ?? "");
    if (st === "ok") return { ok: true, output: out };
    if (st === "fail" || st === "busy") return { ok: false, output: out || st };
    // 202 pending 在上面 catch 处理；200 但无 status 视为完成兜底。
    if (res.status === 200) return { ok: st !== "fail", output: out };
  }
  return { ok: false, output: "等待超时：命令可能仍在执行，稍后刷新查看" };
}

/** 拉安装日志尾部（后台安装进度查看）。 */
export async function tailInstallLog(serverId: string, logPath: string): Promise<string> {
  const r = await runExecAndWait(serverId, `tail -c 4000 ${logPath} 2>/dev/null || echo LOG_EMPTY`, 6);
  return r.output || "(空)";
}

/** 安装类错误特征：调用方据此决定展示“安装/启动”按钮。 */
export function dockerProblemKind(message: string): "missing" | "daemon" | "other" {
  const m = (message || "").toLowerCase();
  if (m.includes("not installed")) return "missing";
  if (m.includes("daemon") || m.includes("command failed") || m.includes("cannot connect")) return "daemon";
  return "other";
}
