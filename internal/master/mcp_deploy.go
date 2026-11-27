package master

import (
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
)

type mcpDeployRequest struct {
	BuildServer   string `json:"build_server"`
	ProjectDir    string `json:"project_dir"`
	BuildCommand  string `json:"build_command"`
	ArtifactPath  string `json:"artifact_path"`
	TargetServer  string `json:"target_server"`
	TargetPath    string `json:"target_path"`
	Service       string `json:"service"`
	HealthCommand string `json:"health_command"`
	Timeout       int    `json:"timeout_seconds"`
}

func (a *App) runMCPDeploy(ctx context.Context, args mcpDeployRequest, id, deployID string, state *mcpTransferState) gin.H {
	buildID, _, err := a.resolveMCPServer(args.BuildServer)
	if err != nil {
		return gin.H{"ok": false, "error": err.Error()}
	}
	targetID, _, err := a.resolveMCPServer(args.TargetServer)
	if err != nil {
		return gin.H{"ok": false, "error": err.Error()}
	}
	if args.Timeout == 0 {
		args.Timeout = 600
	}
	if args.Timeout < 5 || args.Timeout > 600 || (args.Timeout > 60 && !a.agentSupports(buildID, "extended_exec")) {
		return gin.H{"ok": false, "error": "build timeout is invalid or build agent requires upgrade"}
	}
	build := a.runMCPCommand(ctx, buildID, "cd "+shellSingleQuote(args.ProjectDir)+" && "+args.BuildCommand, args.Timeout)
	if build.Exit != 0 {
		return gin.H{"ok": false, "stage": "build", "build": build}
	}
	incoming := args.TargetPath + ".incoming." + id
	transferred := a.mcpTransfer(ctx, buildID, args.ArtifactPath, targetID, incoming, "0755", id, state)
	if transferred["ok"] != true {
		return gin.H{"ok": false, "stage": "transfer", "transfer": transferred}
	}
	health := args.HealthCommand
	if strings.TrimSpace(health) == "" {
		health = "systemctl is-active --quiet " + shellSingleQuote(args.Service)
	}
	backup := args.TargetPath + ".backup." + id
	script := fmt.Sprintf(`set -Eeuo pipefail
sleep 2
if [ ! -s %s ]; then
  echo "ERROR: incoming binary is empty" >&2
  rm -f -- %s
  exit 1
fi
if [ "$(uname -s)" = "Linux" ]; then
  magic=$(dd if=%s bs=1 count=4 2>/dev/null | od -An -tx1 | tr -d ' 
')
  if [ "$magic" != "7f454c46" ] && [ "${magic:0:4}" != "2321" ]; then
    echo "ERROR: incoming artifact is not a valid Linux ELF binary or script (magic=$magic)" >&2
    rm -f -- %s
    exit 1
  fi
fi
chmod 0755 -- %s
if [ -f %s ]; then
  cp -p -- %s %s
fi
rollback() {
  rc=$?
  trap - ERR
  set +e
  if [ -f %s ]; then
    cp -p -- %s %s
    mv -f -- %s %s
  fi
  systemctl restart %s
  exit "$rc"
}
trap rollback ERR
mv -f -- %s %s
systemctl restart %s
for i in $(seq 1 30); do
  if bash -c %s; then
    trap - ERR
    ls -1t -- %s.backup.* 2>/dev/null | tail -n +4 | xargs -r rm -f --
    exit 0
  fi
  sleep 1
done
false`,
		shellSingleQuote(incoming), shellSingleQuote(incoming),
		shellSingleQuote(incoming), shellSingleQuote(incoming),
		shellSingleQuote(incoming),
		shellSingleQuote(args.TargetPath), shellSingleQuote(args.TargetPath), shellSingleQuote(backup),
		shellSingleQuote(backup), shellSingleQuote(backup), shellSingleQuote(args.TargetPath+".rollback."+id),
		shellSingleQuote(args.TargetPath+".rollback."+id), shellSingleQuote(args.TargetPath),
		shellSingleQuote(args.Service),
		shellSingleQuote(incoming), shellSingleQuote(args.TargetPath),
		shellSingleQuote(args.Service),
		shellSingleQuote(health),
		shellSingleQuote(args.TargetPath),
	)
	jobID, err := a.startMCPJob(ctx, targetID, script, 0, deployID)
	if err != nil {
		return gin.H{"ok": false, "stage": "schedule", "error": err.Error()}
	}
	a.DB.Model(&TaskRecord{}).Where("id = ?", jobID).Update("kind", "deploy_apply")
	return gin.H{"ok": true, "state": "scheduled", "deploy_job_id": jobID, "backup": backup, "sha256": transferred["sha256"]}
}
