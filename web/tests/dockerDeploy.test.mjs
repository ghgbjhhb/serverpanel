import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import {
  shellArg, validateDockerInstall, buildDockerInstallScript, buildManagedDockerUninstallScript,
  buildDockerDeployJob, parseDockerDeployStatus
} from "../src/utils/dockerDeploy.ts";

const base = {
  name: "new-app", image: "redis:7-alpine",
  hostPort: 6379, containerPort: 6379, restartPolicy: "unless-stopped"
};

function fakeDocker(testFn, exists = false) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "panel-deploy-test-"));
  const fakeDockerPath = path.join(root, "docker");
  fs.writeFileSync(fakeDockerPath, `#!/bin/sh
set -eu
printf '%s\\n' "$1" >> "$MOCK_LOG"
case "$1" in
  container) if [ "$MOCK_EXISTS" = "yes" ]; then exit 0; else exit 1; fi ;;
  info) exit 0 ;;
  pull) if [ "$MOCK_PULL_FAIL" = "yes" ]; then exit 28; else exit 0; fi ;;
  run) printf '%s\\n' "$@" > "$MOCK_ARGS"; echo created_mock_container; exit 0 ;;
  inspect) if [ "$2" = "-f" ]; then case "$3" in *Running*) echo true;; *) echo none;; esac; fi ;;
esac
exit 0
`, { mode: 0o755 });
  const log = path.join(root, "docker.log");
  const args = path.join(root, "docker-args.log");
  const env = { ...process.env, PATH: `${root}:${process.env.PATH}`, MOCK_LOG: log, MOCK_ARGS: args, MOCK_PULL_FAIL: "no", MOCK_EXISTS: exists ? "yes" : "no" };
  const cleanup = () => fs.rmSync(root, { recursive: true, force: true });
  try {
    const result = testFn({ root, log, args, env });
    if (result && typeof result.then === "function") return result.finally(cleanup);
    cleanup();
    return result;
  } catch (e) { cleanup(); throw e; }
}

test("strict validation rejects command metacharacters in container names and unsafe paths", () => {
  for (const name of ["a;touch /tmp/should-not-exist", "x$(id)", "--help", "bad name", ""]) {
    assert.throws(() => validateDockerInstall({ ...base, name }));
  }
  for (const hostPath of ["/tmp/a:b", "relative/data", "/tmp/../etc", "/tmp/a\nnew"]) {
    assert.throws(() => validateDockerInstall({ ...base, hostPath, containerPath: "/data" }));
  }
  for (const hostPort of [0, 65536, 80.5, NaN]) {
    assert.throws(() => validateDockerInstall({ ...base, hostPort }));
  }
});

test("all app data and environment values are shell-quoted as literals", () => {
  const marker = `bad'$(touch /tmp/should-not-exist)'$()\\`;
  const quoted = shellArg(marker);
  assert.equal(execFileSync("bash", ["-c", `printf '%s' ${quoted}`], { encoding: "utf8" }), marker);
  const script = buildDockerInstallScript({
    ...base,
    environment: { PASSWORD: marker },
    commandArgs: ["redis-server", "--requirepass", { env: "PASSWORD" }]
  });
  assert.doesNotMatch(script, /docker rm(?: -f)?/);
  assert.equal(spawnSync("bash", ["-n"], { input: script }).status, 0);
});

test("existing container is left untouched: no pull/run/remove even after preflight", () => {
  fakeDocker(({ log, env }) => {
    const result = spawnSync("bash", ["-c", buildDockerInstallScript(base)], { env, encoding: "utf8" });
    assert.equal(result.status, 12);
    assert.match(result.stdout, /DEPLOY_EXISTS/);
    assert.deepEqual(fs.readFileSync(log, "utf8").trim().split("\n"), ["info", "container"]);
  }, true);
});

test("fresh container is pulled and run with no destructive Docker calls", () => {
  fakeDocker(({ log, env }) => {
    const result = spawnSync("bash", ["-c", buildDockerInstallScript(base)], { env, encoding: "utf8" });
    assert.equal(result.status, 0, result.stderr + result.stdout);
    assert.match(result.stdout, /DEPLOY_OK/);
    const commands = fs.readFileSync(log, "utf8").trim().split("\n");
    assert.deepEqual(commands, ["info", "container", "pull", "container", "run", "inspect", "inspect"]);
  });
});

test("hostile password is passed as an argument, never executed as shell syntax", () => {
  fakeDocker(({ root, args, env }) => {
    const marker = path.join(root, "NOT_CREATED");
    const hostile = `a";touch ${marker};echo "b'$(id)`;
    const result = spawnSync("bash", ["-c", buildDockerInstallScript({
      ...base, environment: { PASSWORD: hostile },
      commandArgs: ["redis-server", "--requirepass", { env: "PASSWORD" }]
    })], { env, encoding: "utf8" });
    assert.equal(result.status, 0, result.stderr);
    assert.equal(fs.existsSync(marker), false);
    assert.ok(fs.readFileSync(args, "utf8").includes(hostile));
  });
});

test("failed image pull never creates/replaces a container", () => {
  fakeDocker(({ log, env }) => {
    const result = spawnSync("bash", ["-c", buildDockerInstallScript(base)], {
      env: { ...env, MOCK_PULL_FAIL: "yes" }, encoding: "utf8"
    });
    assert.notEqual(result.status, 0);
    assert.deepEqual(fs.readFileSync(log, "utf8").trim().split("\n"), ["info", "container", "pull"]);
  });
});

test("background task writes durable success status for completed job", async () => {
  await fakeDocker(async ({ env }) => {
    const id = "unit-" + String(Date.now());
    const job = buildDockerDeployJob(base, id);
    const launch = spawnSync("bash", ["-c", job.startScript], { env, encoding: "utf8" });
    assert.equal(launch.status, 0, launch.stderr);
    assert.match(launch.stdout, /DEPLOY_JOB_STARTED/);
    for (let i = 0; i < 70; i++) {
      const result = spawnSync("bash", ["-c", job.statusScript], { env, encoding: "utf8" });
      assert.equal(result.status, 0, result.stderr);
      const state = parseDockerDeployStatus(result.stdout);
      if (state === "success") {
        assert.match(result.stdout, /DEPLOY_OK/);
        assert.equal(fs.existsSync(job.statusPath.replace(/\.status$/, ".sh")), false,
          "temporary root-readable worker must self-delete after completion");
        fs.rmSync(job.statusPath, { force: true });
        fs.rmSync(job.logPath, { force: true });
        return;
      }
      if (state === "failed") throw new Error(result.stdout);
      await new Promise(r => setTimeout(r, 50));
    }
    throw new Error("worker did not complete");
  });
});

test("managed uninstall verifies app label at execution time and never prunes globally", () => {
  const spec = { name: "alist", expectedAppId: "alist" };
  const plain = buildManagedDockerUninstallScript(spec);
  assert.equal(spawnSync("bash", ["-n"], { input: plain }).status, 0);
  assert.match(plain, /docker inspect -f .*io\.server-panel\.app/);
  assert.match(plain, /docker rm -f/);
  assert.doesNotMatch(plain, /volume prune|docker volume rm|docker rmi|docker rm -f [^"']*\$/);
  assert.match(plain, /UNINSTALL_OK/);

  const withVolumes = buildManagedDockerUninstallScript({ ...spec, removeNamedVolumes: true });
  assert.equal(spawnSync("bash", ["-n"], { input: withVolumes }).status, 0);
  assert.match(withVolumes, /docker volume rm "\$vol"/);
  assert.match(withVolumes, /docker ps -a --filter "volume=\$vol" -q/);
  assert.doesNotMatch(withVolumes, /volume prune/);
  assert.throws(() => buildManagedDockerUninstallScript({ name: "a;rm -rf /", expectedAppId: "alist" }));
  assert.throws(() => buildManagedDockerUninstallScript({ name: "alist", expectedAppId: "BAD ID" }));
});

test("uninstall mock: label mismatch aborts; named volumes in use are preserved", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "panel-uninstall-test-"));
  const docker = path.join(root, "docker");
  fs.writeFileSync(docker, `#!/bin/sh
set -eu
printf '%s %s\\n' "$1" "\${2:-}" >> "$MOCK_LOG"
case "$1" in
  info) exit 0;;
  container) test -f "$MOCK_ROOT/$3";;
  inspect)
    [ "$2" = -f ] || exit 4
    case "$3" in
      *io.server-panel.app*) printf '%s\\n' "$MOCK_APP";;
      *Mounts*) printf '%s\\n' "$MOCK_VOLUMES";;
      *) exit 5;;
    esac;;
  rm)
    if [ "$2" = -f ]; then rm -f "$MOCK_ROOT/$3"; else rm -f "$MOCK_ROOT/$2"; fi;;
  volume)
    if [ "$2" = rm ]; then
      printf '%s\\n' "$3" >> "$MOCK_REMOVED"
      rm -f "$MOCK_ROOT/vol-$3"
    fi;;
  ps)
    filter=""
    for arg in "$@"; do case "$arg" in volume=*) filter="\${arg#volume=}";; esac; done
    if printf '%s\\n' "$MOCK_USED" | grep -qx "$filter"; then echo other-container; fi;;
  *) exit 99;;
esac
`, { mode: 0o755 });
  fs.writeFileSync(path.join(root, "alist"), "container");
  const log = path.join(root, "commands.log");
  const removed = path.join(root, "removed.log");
  const env = {
    ...process.env, PATH: `${root}:${process.env.PATH}`, MOCK_ROOT: root, MOCK_LOG: log,
    MOCK_REMOVED: removed, MOCK_APP: "alist", MOCK_USED: "shared-volume",
    MOCK_VOLUMES: "data-volume\nshared-volume"
  };
  try {
    let result = spawnSync("bash", ["-c", buildManagedDockerUninstallScript({ name: "alist", expectedAppId: "other" })], { env, encoding: "utf8" });
    assert.equal(result.status, 13, result.stdout + result.stderr);
    assert.match(result.stdout, /UNINSTALL_UNMANAGED/);
    assert.ok(fs.existsSync(path.join(root, "alist")), "mismatched label must not delete container");

    result = spawnSync("bash", ["-c", buildManagedDockerUninstallScript({ name: "alist", expectedAppId: "alist", removeNamedVolumes: true })], { env, encoding: "utf8" });
    assert.equal(result.status, 0, result.stdout + result.stderr);
    assert.match(result.stdout, /UNINSTALL_OK/);
    assert.equal(fs.existsSync(path.join(root, "alist")), false);
    assert.deepEqual(fs.readFileSync(removed, "utf8").trim().split("\n"), ["data-volume"]);
    assert.ok(!fs.readFileSync(log, "utf8").includes("prune"));
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("parse status distinguishes running, failed, success and unknown", () => {
  assert.equal(parseDockerDeployStatus("DEPLOY_STATE:RUNNING\n"), "running");
  assert.equal(parseDockerDeployStatus("DEPLOY_STATE:FAILED:12\nDEPLOY_EXISTS"), "failed");
  assert.equal(parseDockerDeployStatus("DEPLOY_STATE:SUCCESS\nDEPLOY_OK"), "success");
  assert.equal(parseDockerDeployStatus("DEPLOY_STATE:UNKNOWN\n"), "unknown");
});
