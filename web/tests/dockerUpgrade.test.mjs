import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import {
  buildManagedDockerUpgradeScript, buildManagedDockerUpgradeJob, canManagedUpgrade
} from "../src/utils/dockerUpgrade.ts";
import { managedDockerConfigSignature, parseDockerDeployStatus } from "../src/utils/dockerDeploy.ts";

const spec = {
  name: "dozzle", managedAppId: "dozzle", image: "amir20/dozzle:latest",
  hostPort: 8080, containerPort: 8080, restartPolicy: "always",
  extraArgs: ["-v", "/var/run/docker.sock:/var/run/docker.sock:ro"]
};
const jobId = "test-upgrade-0088";

function runMock(testFn, overrides = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "panel-upgrade-test-"));
  fs.writeFileSync(path.join(dir, "dozzle"), "old-running");
  const docker = path.join(dir, "docker");
  fs.writeFileSync(docker, `#!/bin/bash
set -eu
printf '%s %s\\n' "$1" "\${2:-}" >> "$MOCK_LOG"
cmd="$1"
shift
case "$cmd" in
  info) exit 0;;
  container)
    [ "$1" = inspect ] || exit 4
    test -f "$MOCK_ROOT/$2";;
  image)
    [ "$1" = inspect ] && [ "$2" = -f ] || exit 4
    printf '%s\\n' "$MOCK_IMAGE_CONFIG";;
  inspect)
    [ "$1" = -f ] || exit 4
    fmt="$2"; name="$3"
    [ -f "$MOCK_ROOT/$name" ] || exit 1
    state="$(cat "$MOCK_ROOT/$name")"
    case "$fmt" in
      *io.server-panel.app*) [ "$state" = old-running ] || [ "$state" = old-stopped ] && printf '%s\\n' "$MOCK_OLD_APP" || printf 'dozzle\\n';;
      *io.server-panel.config*) printf '%s\\n' "$MOCK_CONFIG";;
      *io.server-panel.job*) if [[ "$state" == new* ]]; then echo test-upgrade-0088; else echo none; fi;;
      *RestartPolicy*) if [ -f "$MOCK_ROOT/drift" ]; then echo "unless-stopped/0"; else echo "$MOCK_RESTART"; fi;;
      *PortBindings*) printf '%s\\n' "$MOCK_PORTS";;
      *HostConfig.Binds*) printf '%s\\n' "$MOCK_BINDS";;
      *Mounts*) printf '%s\\n' "$MOCK_MOUNTS";;
      *NetworkMode*) printf '%s\\n' "$MOCK_NETWORK";;
      *Config.Env*) printf '%s\\n' "$MOCK_LIVE_CONFIG";;
      *.Image*) echo old-image-id;;
      *.Id*) if [[ "$state" == old* ]]; then echo original-old-id; else echo fresh-new-id; fi;;
      *.Running*) if [[ "$state" == *running ]]; then echo true; else echo false; fi;;
      *.Health*) if [ "$MOCK_UNHEALTHY" = yes ] && [[ "$state" == new* ]]; then echo unhealthy; else echo none; fi;;
      *) exit 5;;
    esac;;
  pull)
    if [ "$MOCK_PULL_FAIL" = yes ]; then exit 52; fi
    if [ "$MOCK_DRIFT_AFTER_PULL" = yes ]; then touch "$MOCK_ROOT/drift"; fi;;
  stop)
    name="$1"; [ -f "$MOCK_ROOT/$name" ] || exit 1
    state="$(cat "$MOCK_ROOT/$name")"
    echo "\${state%-running}-stopped" > "$MOCK_ROOT/$name"
    if [ "$MOCK_STOP_FAIL" = yes ]; then exit 57; fi;;
  start)
    name="$1"; [ -f "$MOCK_ROOT/$name" ] || exit 1
    state="$(cat "$MOCK_ROOT/$name")"
    echo "\${state%-stopped}-running" > "$MOCK_ROOT/$name";;
  rename)
    mv "$MOCK_ROOT/$1" "$MOCK_ROOT/$2";;
  run)
    name=""
    while [ $# -gt 0 ]; do
      if [ "$1" = --name ]; then name="$2"; break; fi
      shift
    done
    [ -n "$name" ] || exit 6
    echo new-running > "$MOCK_ROOT/$name"
    if [ "$MOCK_RUN_FAIL" = yes ]; then exit 53; fi
    echo new-id;;
  *) exit 99;;
esac
`, { mode: 0o755 });
  const log = path.join(dir, "commands.log");
  const env = {
    ...process.env, PATH: `${dir}:${process.env.PATH}`,
    MOCK_ROOT: dir, MOCK_LOG: log, MOCK_PULL_FAIL: "no", MOCK_RUN_FAIL: "no",
    MOCK_UNHEALTHY: "no", MOCK_STOP_FAIL: "no", MOCK_OLD_APP: "dozzle",
    MOCK_CONFIG: managedDockerConfigSignature(spec), MOCK_RESTART: "always/0",
    MOCK_PORTS: "8080/tcp|:8080", MOCK_BINDS: "/var/run/docker.sock:/var/run/docker.sock:ro",
    MOCK_MOUNTS: "bind|/var/run/docker.sock|/var/run/docker.sock|false", MOCK_NETWORK: "default|bridge ",
    MOCK_LIVE_CONFIG: '["PATH=/usr/bin"]|null|null|""|""|null',
    MOCK_IMAGE_CONFIG: '["PATH=/usr/bin"]|null|null|""|""|null', MOCK_DRIFT_AFTER_PULL: "no", ...overrides
  };
  try {
    testFn({ dir, log, env });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
    fs.rmSync(`/tmp/server-panel-upgrade-${spec.name}.lock`, { recursive: true, force: true });
  }
}

function commands(log) {
  return fs.readFileSync(log, "utf8").trim().split("\n").map(l => l.split(" ")[0]);
}

test("allowlist denies stateful and unmanaged apps", () => {
  assert.equal(canManagedUpgrade("dozzle", false), true);
  assert.equal(canManagedUpgrade("redis", false), false);
  assert.equal(canManagedUpgrade("dozzle", true), false);
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, managedAppId: "redis" }, jobId));
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, hostPath: "/data", containerPath: "/data" }, jobId));
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, name: "dozzle; echo BAD" }, jobId));
});

test("upgrade script compiles and preserves old container until image is pulled", () => {
  const script = buildManagedDockerUpgradeScript(spec, jobId);
  assert.equal(spawnSync("bash", ["-n"], { input: script }).status, 0);
  assert.doesNotMatch(script, /\bdocker rm\b|\bdocker rmi\b/);
});

test("unmanaged existing container is rejected without stopping it", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_OLD_APP: "manual" }, encoding: "utf8"
    });
    assert.equal(res.status, 13, res.stdout + res.stderr);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.ok(!commands(log).includes("stop"));
    assert.ok(!commands(log).includes("pull"));
  });
});

test("custom port/configuration mismatch is rejected before interruption", () => {
  runMock(({ dir, log, env }) => {
    const result = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_CONFIG: "modified-configuration" }, encoding: "utf8"
    });
    assert.equal(result.status, 19, result.stdout + result.stderr);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.ok(!commands(log).includes("stop"));
    assert.ok(!commands(log).includes("pull"));
  });
});

test("failed image pull leaves old container running", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_PULL_FAIL: "yes" }, encoding: "utf8"
    });
    assert.notEqual(res.status, 0);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.ok(!commands(log).includes("stop"));
  });
});

test("partial failure to stop original attempts to restart the original", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_STOP_FAIL: "yes" }, encoding: "utf8"
    });
    assert.notEqual(res.status, 0);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.ok(commands(log).includes("start"));
    assert.ok(!commands(log).includes("run"));
  });
});

test("successful upgrade keeps original container as a stopped named backup", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env, encoding: "utf8"
    });
    assert.equal(res.status, 0, res.stdout + res.stderr);
    assert.match(res.stdout, /UPGRADE_OK/);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "new-running");
    assert.equal(fs.readFileSync(path.join(dir, `panel-backup-${jobId}`), "utf8").trim(), "old-stopped");
    assert.ok(!commands(log).includes("rm"));
  });
});

test("new container failing to run restores original and preserves failed candidate", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_RUN_FAIL: "yes" }, encoding: "utf8"
    });
    assert.notEqual(res.status, 0);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.equal(fs.readFileSync(path.join(dir, `panel-failed-${jobId}`), "utf8").trim(), "new-stopped");
    assert.ok(!commands(log).includes("rm"));
  });
});

test("unhealthy new container restores original and preserves failed candidate", () => {
  runMock(({ dir, log, env }) => {
    const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], {
      env: { ...env, MOCK_UNHEALTHY: "yes" }, encoding: "utf8"
    });
    assert.equal(res.status, 18, res.stdout + res.stderr);
    assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
    assert.equal(fs.readFileSync(path.join(dir, `panel-failed-${jobId}`), "utf8").trim(), "new-stopped");
  });
});

test("upgrade background job uses the same durable status model as install", () => {
  const job = buildManagedDockerUpgradeJob(spec, jobId);
  assert.match(job.startScript, /DEPLOY_JOB_STARTED/);
  assert.match(job.statusScript, /DEPLOY_STATE:/);
  assert.equal(parseDockerDeployStatus("DEPLOY_STATE:SUCCESS\nUPGRADE_OK"), "success");
});

for (const [field, override] of [
  ["restart", { MOCK_RESTART: "on-failure/3" }],
  ["ports", { MOCK_PORTS: "8080/tcp|:9999" }],
  ["binds", { MOCK_BINDS: "" }],
  ["mounts", { MOCK_MOUNTS: "volume|/data|/data|true" }],
  ["network", { MOCK_NETWORK: "default|bridge other " }],
  ["env/command", { MOCK_LIVE_CONFIG: "SECRET=not-in-output" }],
  ["drift after pull", { MOCK_DRIFT_AFTER_PULL: "yes" }]
]) {
  test(`actual ${field} mismatch preserves original container`, () => {
    runMock(({ dir, log, env }) => {
      const res = spawnSync("bash", ["-c", buildManagedDockerUpgradeScript(spec, jobId)], { env: { ...env, ...override }, encoding: "utf8" });
      assert.equal(res.status, 19, res.stdout + res.stderr);
      assert.equal(fs.readFileSync(path.join(dir, "dozzle"), "utf8").trim(), "old-running");
      assert.ok(!commands(log).includes("stop"));
      assert.doesNotMatch(res.stdout + res.stderr, /SECRET=not-in-output/);
    });
  });
}

test("unsupported settings are rejected before upgrade script creation", () => {
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, environment: { TZ: "UTC" } }, jobId));
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, commandArgs: ["--debug"] }, jobId));
  assert.throws(() => buildManagedDockerUpgradeScript({ ...spec, extraArgs: ["--network", "host"] }, jobId));
});
