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
  const args = ["docker", "run", "-d", "--name", spec.name,
    "--restart", spec.restartPolicy, "-p", `${spec.hostPort}:${spec.containerPort}`];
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

export function parseDockerDeployStatus(output: string): "running" | "success" | "failed" | "unknown" {
  const state = output.match(/(?:^|\n)DEPLOY_STATE:(RUNNING|SUCCESS|FAILED:\d+|UNKNOWN)(?:\r?\n|$)/)?.[1];
  if (state === "SUCCESS") return "success";
  if (state?.startsWith("FAILED:")) return "failed";
  if (state === "RUNNING") return "running";
  return "unknown";
}
