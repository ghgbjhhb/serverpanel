/**
 * Docker Store installs are CREATE-ONLY. No existing container is stopped, renamed,
 * deleted or overwritten. In-place upgrades need a separate, explicit workflow.
 * All user-supplied arguments are single shell tokens (never raw script fragments).
 */
export type RestartPolicy = "always" | "unless-stopped" | "on-failure";
export type CommandArg = string | { env: string };

export interface DockerInstallSpec {
  name: string;
  image: string;
  managedAppId?: string;
  deploymentId?: string;
  hostPort: number;
  containerPort: number;
  /** Optional protocol for the primary port binding. Defaults to tcp (legacy behaviour). */
  portProtocol?: "tcp" | "udp";
  hostPath?: string;
  containerPath?: string;
  restartPolicy: RestartPolicy;
  environment?: Record<string, string>;
  extraArgs?: readonly string[]; // Trusted app catalog, still quoted as individual arguments.
  commandArgs?: readonly CommandArg[];
}

export interface DockerDeployJob {
  startScript: string;
  statusScript: string;
  logPath: string;
  statusPath: string;
}

export function shellArg(value: string): string {
  if (value.includes("\0")) throw new Error("参数包含无效字符");
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

function validPort(port: number): boolean {
  return Number.isInteger(port) && port >= 1 && port <= 65535;
}

function validPath(value: string): boolean {
  // Docker bind syntax reserves ':'. Control characters make logs/scripts ambiguous.
  return value.startsWith("/") && !/[\x00-\x1f\x7f:]/.test(value) &&
    !value.split("/").includes("..") && value.length <= 4096;
}

export function validateDockerInstall(spec: DockerInstallSpec): void {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(spec.name)) {
    throw new Error("容器名称只允许字母、数字、下划线、点及连字符，最长 128 字符");
  }
  if (!/^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$/.test(spec.image)) {
    throw new Error("Docker 镜像名称不合法");
  }
  if (spec.managedAppId && !/^[a-z0-9][a-z0-9-]{0,63}$/.test(spec.managedAppId)) {
    throw new Error("无效的应用管理标识");
  }
  if (spec.deploymentId && !/^[a-zA-Z0-9-]{8,80}$/.test(spec.deploymentId)) {
    throw new Error("无效的部署任务 ID");
  }
  if (!validPort(spec.hostPort) || !validPort(spec.containerPort)) {
    throw new Error("端口必须是 1–65535 的整数");
  }
  if (spec.portProtocol && !["tcp", "udp"].includes(spec.portProtocol)) {
    throw new Error("无效的端口协议");
  }
  if (!["always", "unless-stopped", "on-failure"].includes(spec.restartPolicy)) {
    throw new Error("无效的容器重启策略");
  }
  if (spec.hostPath && (!spec.containerPath || !validPath(spec.hostPath) || !validPath(spec.containerPath))) {
    throw new Error("数据目录必须是合法的绝对路径，不能包含冒号、控制字符或 .. 路径段");
  }
  if (spec.containerPath && !validPath(spec.containerPath)) {
    throw new Error("容器数据目录不合法");
  }
  for (const [name, value] of Object.entries(spec.environment ?? {})) {
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name) || value.includes("\0")) {
      throw new Error(`环境变量 ${name} 不合法`);
    }
  }
  for (const arg of spec.commandArgs ?? []) {
    if (typeof arg !== "string" && !(arg.env in (spec.environment ?? {}))) {
      throw new Error(`命令参数引用了不存在的环境变量 ${arg.env}`);
    }
  }
}

/**
 * Non-secret fingerprint of container port/mount/command configuration.
 * A managed upgrade must reject installations whose settings differ from
 * the currently reviewed catalog template, rather than silently resetting them.
 * Password values and the image tag are intentionally excluded.
 */
export function managedDockerConfigSignature(spec: DockerInstallSpec): string {
  return encodeURIComponent(JSON.stringify([
    spec.hostPort, spec.containerPort, spec.restartPolicy,
    spec.hostPath ?? "", spec.containerPath ?? "",
    spec.extraArgs ?? [], spec.commandArgs ?? [],
    Object.keys(spec.environment ?? {}).sort()
  ]));
}

/** Generate Docker CLI argv as individually escaped tokens. Also labels managed app instances. */
export function buildDockerRunCommand(spec: DockerInstallSpec): string {
  validateDockerInstall(spec);
  const portBinding = spec.portProtocol === "udp"
    ? `${spec.hostPort}:${spec.containerPort}/udp`
    : `${spec.hostPort}:${spec.containerPort}`;
  const args = ["docker", "run", "-d", "--name", spec.name,
    "--restart", spec.restartPolicy, "-p", portBinding];
  if (spec.managedAppId) {
    args.push("--label", `io.server-panel.app=${spec.managedAppId}`);
    args.push("--label", `io.server-panel.config=${managedDockerConfigSignature(spec)}`);
  }
  if (spec.deploymentId) args.push("--label", `io.server-panel.job=${spec.deploymentId}`);
  if (spec.hostPath && spec.containerPath) args.push("-v", `${spec.hostPath}:${spec.containerPath}`);
  for (const [name, value] of Object.entries(spec.environment ?? {})) args.push("-e", `${name}=${value}`);
  args.push(...(spec.extraArgs ?? []), spec.image);
  for (const arg of spec.commandArgs ?? []) {
    args.push(typeof arg === "string" ? arg : (spec.environment ?? {})[arg.env]);
  }
  return args.map(shellArg).join(" ");
}

/** Build a checked, non-destructive install script. No interpolation is executable. */
export function buildDockerInstallScript(spec: DockerInstallSpec): string {
  validateDockerInstall(spec);
  const q = shellArg;
  return [
    "set -Eeuo pipefail",
    'command -v docker >/dev/null 2>&1 || { echo "DEPLOY_ERROR: Docker 未安装"; exit 10; }',
    'docker info >/dev/null 2>&1 || { echo "DEPLOY_ERROR: Docker 守护进程未运行"; exit 11; }',
    `if docker container inspect ${q(spec.name)} >/dev/null 2>&1; then echo "DEPLOY_EXISTS: 同名容器已存在；不会自动删除或覆盖，请到容器管理页确认"; exit 12; fi`,
    `echo '正在拉取镜像（可能耗时较长）'`,
    `docker pull ${q(spec.image)}`,
    `if docker container inspect ${q(spec.name)} >/dev/null 2>&1; then echo "DEPLOY_EXISTS: 同名容器已存在；停止部署"; exit 12; fi`,
    ...(spec.hostPath && spec.containerPath ? [`mkdir -p -- ${q(spec.hostPath)}`] : []),
    "echo '镜像已拉取，正在创建容器'",
    buildDockerRunCommand(spec),
    "sleep 2",
    `test "$(docker inspect -f '{{.State.Running}}' ${q(spec.name)})" = "true" || { echo "DEPLOY_ERROR: 容器启动后未持续运行，请查看容器日志"; exit 13; }`,
    `test "$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' ${q(spec.name)})" != "unhealthy" || { echo "DEPLOY_ERROR: 健康检查未通过"; exit 14; }`,
    "echo 'DEPLOY_OK: 新容器已启动，未修改任何同名旧容器'"
  ].join("\n");
}

/** Run the long pull in a background process (Agent foreground exec is limited to 30 s). */
export function buildDockerDeployJob(spec: DockerInstallSpec, jobId: string): DockerDeployJob {
  return buildDockerBackgroundJob(buildDockerInstallScript({ ...spec, deploymentId: jobId }), jobId);
}

/** Reusable background execution with durable, secret-free status and cleanup on exit. */
export function buildDockerBackgroundJob(script: string, jobId: string): DockerDeployJob {
  if (!/^[a-zA-Z0-9-]{8,80}$/.test(jobId)) throw new Error("无效的部署任务 ID");
  const logPath = `/tmp/server-panel-deploy-${jobId}.log`;
  const statusPath = `/tmp/server-panel-deploy-${jobId}.status`;
  const scriptPath = `/tmp/server-panel-deploy-${jobId}.sh`;
  const q = shellArg;
  const worker = [
    "set -Eeuo pipefail",
    `trap 'result=$?; if [ "$result" -eq 0 ]; then printf "SUCCESS\\n" > ${q(statusPath)}; else printf "FAILED:%s\\n" "$result" > ${q(statusPath)}; fi; rm -f -- ${q(scriptPath)}' EXIT`,
    script
  ].join("\n");
  const startScript = [
    "set -eu",
    "umask 077",
    `printf 'RUNNING\\n' > ${q(statusPath)}`,
    // The long-lived process receives only a root-readable script path, not secrets in argv.
    `printf '%s\\n' ${q(worker)} > ${q(scriptPath)}`,
    `nohup bash ${q(scriptPath)} > ${q(logPath)} 2>&1 < /dev/null &`,
    'echo "DEPLOY_JOB_STARTED"'
  ].join("\n");
  const statusScript = [
    "set -eu",
    `if test -f ${q(statusPath)}; then printf 'DEPLOY_STATE:'; head -c 60 ${q(statusPath)}; else echo 'DEPLOY_STATE:UNKNOWN'; fi`,
    `if test -f ${q(logPath)}; then tail -c 3500 ${q(logPath)}; fi`
  ].join("\n");
  if (new TextEncoder().encode(startScript).length > 8000) {
    throw new Error("部署参数过长，超过 Agent 的安全指令长度上限");
  }
  return { startScript, statusScript, logPath, statusPath };
}

/**
 * Additive helper: render a minimal docker-compose.yml from a declarative spec.
 * Values are YAML-escaped; the file itself is written to an absolute host path
 * by the caller with shellArg(). Kept separate from install scripts so legacy
 * tests and signatures are untouched.
 */
export interface ComposeSpec {
  services: {
    name: string;
    image: string;
    containerName?: string;
    restartPolicy?: RestartPolicy;
    ports?: string[];
    environment?: Record<string, string>;
    volumes?: string[];
    command?: string;
  }[];
  volumes?: string[];
  networks?: string[];
}

export function buildComposeFile(spec: ComposeSpec): string {
  if (!spec.services.length) throw new Error("Compose 配置至少需要一个服务");
  const lines = ["version: '3.8'", "services:"];
  for (const svc of spec.services) {
    if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(svc.name)) throw new Error("服务名称不合法");
    if (!/^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$/.test(svc.image)) throw new Error("镜像名称不合法");
    lines.push(`  ${svc.name}:`);
    lines.push(`    image: ${yamlString(svc.image)}`);
    if (svc.containerName) {
      if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(svc.containerName)) throw new Error("容器名称不合法");
      lines.push(`    container_name: ${yamlString(svc.containerName)}`);
    }
    if (svc.restartPolicy) lines.push(`    restart: ${yamlString(svc.restartPolicy)}`);
    if (svc.ports?.length) {
      lines.push("    ports:");
      for (const p of svc.ports) {
        if (!/^\d{1,5}:\d{1,5}(\/(tcp|udp))?$/.test(p)) throw new Error(`端口映射不合法：${p}`);
        const [h, c] = p.split(":");
        if (!validPort(Number(h)) || !validPort(Number(c.split("/")[0]))) throw new Error(`端口必须在 1-65535：${p}`);
        lines.push(`      - ${yamlString(p)}`);
      }
    }
    if (svc.environment && Object.keys(svc.environment).length) {
      lines.push("    environment:");
      for (const [k, v] of Object.entries(svc.environment)) {
        if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) throw new Error(`环境变量名不合法：${k}`);
        lines.push(`      ${k}: ${yamlString(v)}`);
      }
    }
    if (svc.volumes?.length) {
      lines.push("    volumes:");
      for (const v of svc.volumes) {
        if (!/^[^:\s]+:[^:\s]+(:[rozw]+)?$/.test(v)) throw new Error(`目录挂载不合法：${v}`);
        lines.push(`      - ${yamlString(v)}`);
      }
    }
    if (svc.command) lines.push(`    command: ${yamlString(svc.command)}`);
  }
  if (spec.volumes?.length) {
    lines.push("volumes:");
    for (const v of spec.volumes) {
      if (!/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,62}$/.test(v)) throw new Error("卷名称不合法");
      lines.push(`  ${v}:`);
    }
  }
  if (spec.networks?.length) {
    lines.push("networks:");
    for (const n of spec.networks) {
      if (!/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,62}$/.test(n)) throw new Error("网络名称不合法");
      lines.push(`  ${n}:`);
    }
  }
  return lines.join("\n") + "\n";
}

/** Build a heredoc-free, append-only config write script (single quoted literal). */
export function writeComposeFileScript(filePath: string, content: string): string {
  if (!validPath(filePath)) throw new Error("Compose 文件路径不合法");
  if (/[\x00]/.test(content) || content.includes("\r")) throw new Error("Compose 内容包含无效字符");
  return [
    "set -eu",
    `mkdir -p -- ${shellArg(filePath.replace(/\/[^/]+$/, ""))}`,
    `printf '%s\\n' ${shellArg(content.replace(/\n$/, ""))} > ${shellArg(filePath)}`,
    `echo 'COMPOSE_FILE_WRITTEN'`
  ].join("\n");
}

/**
 * Extra helpers for the direct-management console. These are additive: the legacy
 * exports above keep their exact signatures and behaviour for existing callers/tests.
 */

/** Absolute path validation shared by compose and volume helpers. */
export function isValidDockerPath(value: string): boolean { return validPath(value); }
export function isValidDockerPort(port: number): boolean { return validPort(port); }

/** Escape a value for use inside a double-quoted `docker compose` config file. */
export function yamlString(value: string): string {
  return `"${value.replace(/\\/g, "\\\\").replace(/"/g, '\\"').replace(/\r?\n/g, "\\n")}"`;
}

/** Generate `docker compose -f <path> up -d` (or down) with escaped file path. */
export function composeCommand(action: "up -d" | "down" | "ps" | "logs", filePath: string): string {
  if (!validPath(filePath)) throw new Error("Compose 文件路径不合法");
  return `docker compose -f ${shellArg(filePath)} ${action}`;
}

/** Build the shell command for an arbitrary container lifecycle action. */
export function containerControlCommand(
  action: "start" | "stop" | "restart" | "pause" | "unpause" | "rm" | "rm -f",
  name: string
): string {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(name)) throw new Error("容器名称不合法");
  if (!["start", "stop", "restart", "pause", "unpause", "rm", "rm -f"].includes(action)) {
    throw new Error("无效的容器操作");
  }
  return `docker ${action} ${shellArg(name)}`;
}

/**
 * Uninstall exactly one panel-managed container. The io.server-panel.app label is
 * re-read with docker inspect at execution time; a snapshot match alone is never
 * authority to delete. Volumes are preserved by default. Optional cleanup is
 * strictly limited to named volumes mounted by this container that no other
 * container uses: bind mounts and unrelated volumes are never touched, and there
 * is no global prune.
 */
export interface DockerUninstallSpec {
  name: string;
  expectedAppId: string;
  removeNamedVolumes?: boolean;
}

export function buildManagedDockerUninstallScript(spec: DockerUninstallSpec): string {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(spec.name)) throw new Error("容器名称不合法");
  if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(spec.expectedAppId)) throw new Error("无效的应用管理标识");
  const q = shellArg;
  const name = q(spec.name);
  const app = q(spec.expectedAppId);
  const tmplApp = q('{{index .Config.Labels "io.server-panel.app"}}');
  const tmplNamedVolumes = q('{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}}{{"\\n"}}{{end}}{{end}}');
  const lines = [
    "set -Eeuo pipefail",
    'command -v docker >/dev/null 2>&1 || { echo "UNINSTALL_ERROR: Docker 未安装"; exit 10; }',
    'docker info >/dev/null 2>&1 || { echo "UNINSTALL_ERROR: Docker daemon 不可用"; exit 11; }',
    `docker container inspect ${name} >/dev/null 2>&1 || { echo "UNINSTALL_ERROR: 目标容器不存在"; exit 12; }`,
    `installed_app="$(docker inspect -f ${tmplApp} ${name})"`,
    `[ "$installed_app" = ${app} ] || { echo ${q(`UNINSTALL_UNMANAGED: 该容器并非应用商店管理的 ${spec.expectedAppId} 实例，拒绝卸载`)}; exit 13; }`,
    `named_volumes="$(docker inspect -f ${tmplNamedVolumes} ${name})"`,
    `docker rm -f ${name} >/dev/null`
  ];
  if (spec.removeNamedVolumes) {
    lines.push(
      `printf '%s\\n' "$named_volumes" | while IFS= read -r vol; do`,
      '  [ -n "$vol" ] || continue',
      '  case "$vol" in',
      '    [a-zA-Z0-9_][a-zA-Z0-9_.-]*) ;;',
      '    *) echo "UNINSTALL_VOLUME_SKIP: 卷名不合法，已保留"; continue ;;',
      '  esac',
      '  if [ -z "$(docker ps -a --filter "volume=$vol" -q)" ]; then',
      '    docker volume rm "$vol" >/dev/null && echo "UNINSTALL_VOLUME_REMOVED: $vol" || echo "UNINSTALL_VOLUME_SKIP: $vol 删除失败，已保留"',
      '  else',
      '    echo "UNINSTALL_VOLUME_IN_USE: $vol 仍被其他容器使用，已保留"',
      '  fi',
      'done'
    );
  }
  lines.push(`echo ${q(spec.removeNamedVolumes
    ? `UNINSTALL_OK: ${spec.name} 已卸载；仅清理该容器未被其他容器使用的命名卷`
    : `UNINSTALL_OK: ${spec.name} 已卸载；所有数据卷均已保留`)}`);
  return lines.join("\n");
}

/** Build a shell command with individually escaped arguments (no shell injection). */
export function escapedCommand(args: string[]): string {
  if (!args.length) throw new Error("命令不能为空");
  return args.map(shellArg).join(" ");
}

export function parseDockerDeployStatus(output: string): "running" | "success" | "failed" | "unknown" {
  const state = output.match(/(?:^|\n)DEPLOY_STATE:(RUNNING|SUCCESS|FAILED:\d+|UNKNOWN)(?:\r?\n|$)/)?.[1];
  if (state === "SUCCESS") return "success";
  if (state?.startsWith("FAILED:")) return "failed";
  if (state === "RUNNING") return "running";
  return "unknown";
}
