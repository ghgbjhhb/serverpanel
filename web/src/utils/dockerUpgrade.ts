import {
  buildDockerBackgroundJob, buildDockerRunCommand, managedDockerConfigSignature,
  shellArg, validateDockerInstall,
  type DockerDeployJob, type DockerInstallSpec
} from "./dockerDeploy.ts";

/**
 * Only explicitly reviewed STATELESS app templates may perform managed upgrades.
 * Stateful services, databases and unknown/manual containers require an external
 * backup and a service-specific migration/rollback plan.
 */
export const SAFE_UPGRADE_APP_IDS = ["dozzle", "speedtest-x", "it-tools"] as const;
export function canManagedUpgrade(appId: string, hasPersistentData: boolean): boolean {
  return !hasPersistentData && (SAFE_UPGRADE_APP_IDS as readonly string[]).includes(appId);
}

export function buildManagedDockerUpgradeScript(spec: DockerInstallSpec, jobId: string): string {
  validateDockerInstall(spec);
  if (!spec.managedAppId || !canManagedUpgrade(spec.managedAppId, !!spec.hostPath || !!spec.containerPath)) {
    throw new Error("该应用可能包含持久化数据，不能进行自动升级，请先单独备份并制定迁移方案");
  }
  if (!/^[a-zA-Z0-9-]{8,80}$/.test(jobId)) throw new Error("无效的升级任务 ID");
  if (spec.deploymentId && spec.deploymentId !== jobId) throw new Error("升级任务 ID 不一致");

  const q = shellArg;
  const name = q(spec.name);
  const app = q(spec.managedAppId);
  const backup = q(`panel-backup-${jobId}`);
  const failed = q(`panel-failed-${jobId}`);
  const lock = q(`/tmp/server-panel-upgrade-${spec.name}.lock`);
  const run = buildDockerRunCommand({ ...spec, deploymentId: jobId });
  const tmplID = q("{{.Id}}");
  const tmplRunning = q("{{.State.Running}}");
  const tmplHealthy = q("{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}");
  const tmplApp = q('{{index .Config.Labels "io.server-panel.app"}}');
  const tmplConfig = q('{{index .Config.Labels "io.server-panel.config"}}');
  const configSignature = q(managedDockerConfigSignature({ ...spec, deploymentId: jobId }));
  const tmplJob = q('{{index .Config.Labels "io.server-panel.job"}}');
  if (Object.keys(spec.environment ?? {}).length || spec.commandArgs?.length) throw new Error("自定义环境变量或启动命令暂不支持自动升级");
  const binds = spec.extraArgs?.length ? spec.extraArgs : [];
  const socketBind = "/var/run/docker.sock:/var/run/docker.sock:ro";
  if (binds.length && (binds.length !== 2 || binds[0] !== "-v" || binds[1] !== socketBind || spec.managedAppId !== "dozzle")) throw new Error("存在无法无损验证的额外参数");
  const tmplRestart = q('{{printf "%s/%d" .HostConfig.RestartPolicy.Name .HostConfig.RestartPolicy.MaximumRetryCount}}');
  const tmplPorts = q('{{range $p,$b := .HostConfig.PortBindings}}{{range $b}}{{printf "%s|%s:%s\\n" $p .HostIp .HostPort}}{{end}}{{end}}');
  const tmplBinds = q('{{range .HostConfig.Binds}}{{println .}}{{end}}');
  const tmplMounts = q('{{range .Mounts}}{{printf "%s|%s|%s|%t\\n" .Type .Source .Destination .RW}}{{end}}');
  const tmplNetwork = q('{{.HostConfig.NetworkMode}}|{{range $n,$v := .NetworkSettings.Networks}}{{$n}} {{end}}');
  const tmplConfigLive = q("{{json .Config.Env}}|{{json .Config.Cmd}}|{{json .Config.Entrypoint}}|{{json .Config.User}}|{{json .Config.WorkingDir}}|{{json .Config.Healthcheck}}");
  const tmplImage = q("{{.Image}}");
  const wantPorts = q(`${spec.containerPort}/${spec.portProtocol ?? "tcp"}|:${spec.hostPort}`);
  const wantBinds = q(binds.length ? socketBind : "");
  const wantMounts = q(binds.length ? "bind|/var/run/docker.sock|/var/run/docker.sock|false" : "");
  const mismatch = 'echo "UPGRADE_CONFIG_CHANGED: 实际容器配置与模板不符，拒绝替换"; exit 19';

  return [
    "set -Eeuo pipefail",
    'command -v docker >/dev/null 2>&1 || { echo "UPGRADE_ERROR: Docker 未安装"; exit 10; }',
    'docker info >/dev/null 2>&1 || { echo "UPGRADE_ERROR: Docker daemon 不可用"; exit 11; }',
    `mkdir -- ${lock} 2>/dev/null || { echo "UPGRADE_LOCKED: 同名容器正在升级或需要人工检查"; exit 20; }`,
    "OLD_STOPPED=0",
    "BACKED_UP=0",
    "UPGRADE_DONE=0",
    "rollback_upgrade() {",
    "  result=$?",
    "  trap - EXIT",
    '  if [ "$result" -ne 0 ] && [ "$UPGRADE_DONE" -ne 1 ]; then',
    `    if [ "$BACKED_UP" -eq 1 ] || { [ "$OLD_STOPPED" -eq 1 ] && docker container inspect ${backup} >/dev/null 2>&1; }; then`,
    `      if docker container inspect ${name} >/dev/null 2>&1; then`,
    `        if [ "$(docker inspect -f ${tmplJob} ${name})" = ${q(jobId)} ]; then`,
    `          docker stop ${name} >/dev/null 2>&1 || true`,
    `          docker rename ${name} ${failed} || echo "UPGRADE_RECOVERY: 无法保留失败容器，需人工恢复"`,
    "        else",
    '          echo "UPGRADE_RECOVERY: 发现非本任务容器占用原名称，请人工恢复备份；未停止其他容器"',
    "        fi",
    "      fi",
    `      if ! docker container inspect ${name} >/dev/null 2>&1; then`,
    `        docker rename ${backup} ${name} && docker start ${name} || echo "UPGRADE_RECOVERY: 旧容器自动恢复失败，需人工干预"`,
    "      fi",
    '    elif [ "$OLD_STOPPED" -eq 1 ]; then',
    `      if [ "$(docker inspect -f ${tmplRunning} ${name} 2>/dev/null || echo false)" != true ]; then docker start ${name} || echo "UPGRADE_RECOVERY: 旧容器重启失败，需人工干预"; fi`,
    "    fi",
    "  fi",
    `  rmdir -- ${lock} 2>/dev/null || true`,
    '  exit "$result"',
    "}",
    "trap rollback_upgrade EXIT",
    "panel_verify_live_config() {",
    "  local old_image live_config image_config network",
    `  [ "$(docker inspect -f ${tmplRestart} ${name})" = ${q(`${spec.restartPolicy}/0`)} ] || { ${mismatch}; }`,
    `  [ "$(docker inspect -f ${tmplPorts} ${name})" = ${wantPorts} ] || { ${mismatch}; }`,
    `  [ "$(docker inspect -f ${tmplBinds} ${name})" = ${wantBinds} ] || { ${mismatch}; }`,
    `  [ "$(docker inspect -f ${tmplMounts} ${name})" = ${wantMounts} ] || { ${mismatch}; }`,
    `  network="$(docker inspect -f ${tmplNetwork} ${name})" || { ${mismatch}; }`,
    `  case "$network" in "default|bridge "|"bridge|bridge ") ;; *) ${mismatch};; esac`,
    `  old_image="$(docker inspect -f ${tmplImage} ${name})" || { ${mismatch}; }`,
    `  live_config="$(docker inspect -f ${tmplConfigLive} ${name})" || { ${mismatch}; }`,
    `  image_config="$(docker image inspect -f ${tmplConfigLive} "$old_image")" || { ${mismatch}; }`,
    `  [ "$live_config" = "$image_config" ] || { ${mismatch}; }`,
    "}",
    `old_id="$(docker inspect -f ${tmplID} ${name})" || { echo "UPGRADE_ERROR: 容器不存在"; exit 12; }`,
    `old_app="$(docker inspect -f ${tmplApp} ${name})"`,
    `[ "$old_app" = ${app} ] || { echo "UPGRADE_UNMANAGED: 该容器并非应用商店管理的实例，拒绝替换"; exit 13; }`,
    `[ "$(docker inspect -f ${tmplConfig} ${name})" = ${configSignature} ] || { echo "UPGRADE_CONFIG_CHANGED: 旧容器配置与模板不符，必须手动迁移"; exit 19; }`,
    `[ "$(docker inspect -f ${tmplRunning} ${name})" = true ] || { echo "UPGRADE_ERROR: 旧容器未运行"; exit 14; }`,
    `if docker container inspect ${backup} >/dev/null 2>&1; then echo "UPGRADE_ERROR: 备份名称被占用"; exit 15; fi`,
    `if docker container inspect ${failed} >/dev/null 2>&1; then echo "UPGRADE_ERROR: 失败容器名称被占用"; exit 15; fi`,
    "panel_verify_live_config",
    "echo '正在拉取新镜像；旧容器仍在运行'",
    `docker pull ${q(spec.image)}`,
    `[ "$(docker inspect -f ${tmplID} ${name})" = "$old_id" ] || { echo "UPGRADE_ERROR: 旧容器在准备过程中被其他操作替换"; exit 16; }`,
    "panel_verify_live_config",
    "echo '新镜像已就绪，开始短暂停机切换（旧容器将保留）'",
    "OLD_STOPPED=1",
    `docker stop ${name}`,
    `docker rename ${name} ${backup}`,
    "BACKED_UP=1",
    run,
    "sleep 2",
    `[ "$(docker inspect -f ${tmplRunning} ${name})" = true ] || { echo "UPGRADE_ERROR: 新容器未正常运行，准备自动恢复旧容器"; exit 17; }`,
    `[ "$(docker inspect -f ${tmplHealthy} ${name})" != unhealthy ] || { echo "UPGRADE_ERROR: 健康检查失败，准备自动恢复旧容器"; exit 18; }`,
    "UPGRADE_DONE=1",
    `echo ${q(`UPGRADE_OK: 新容器运行正常，旧容器已保留为 panel-backup-${jobId}`)}`
  ].join("\n");
}

export function buildManagedDockerUpgradeJob(spec: DockerInstallSpec, jobId: string): DockerDeployJob {
  return buildDockerBackgroundJob(buildManagedDockerUpgradeScript(spec, jobId), jobId);
}
