import test from "node:test";
import assert from "node:assert/strict";
import { filePathParts, fileRoot, isWindows, joinFilePath, normalizeFilePath, parentFilePath, supportsContainers, supportsFiles, supportsFirewall, supportsFrp, supportsLogs, supportsRealm, supportsTerminal } from "../src/utils/nodePlatform.ts";

test("Windows drive paths navigate and join folder uploads without losing the drive root", () => {
  assert.equal(normalizeFilePath("d:/Projects/../Users/", true), "D:\\Users");
  assert.equal(normalizeFilePath("D:", true), null);
  assert.equal(normalizeFilePath("/etc", true), null);
  assert.equal(joinFilePath("D:\\", "dir/sub/file.txt", true), "D:\\dir\\sub\\file.txt");
  assert.equal(parentFilePath("D:\\dir", true), "D:\\");
  assert.equal(parentFilePath("D:\\", true), "D:\\");
  assert.deepEqual(filePathParts("D:\\dir\\sub", true), { root: "D:\\", segments: ["dir", "sub"] });
  assert.equal(fileRoot({ os: "Windows Server", last_metrics: { disks: [{ path: "E:\\" }] } }), "E:\\");
});

test("Linux paths remain rooted and support normal navigation", () => {
  assert.equal(normalizeFilePath("/var/log/../tmp/", false), "/var/tmp");
  assert.equal(joinFilePath("/", "etc/nginx", false), "/etc/nginx");
  assert.equal(parentFilePath("/var", false), "/");
  assert.equal(isWindows({ os: "Ubuntu" }), false);
});

test("versioned feature declarations override legacy flags without breaking old agents", () => {
  const legacy = { os: "Linux", capabilities: { files: true } };
  const windows = { os: "Windows", capabilities: { files: true } };
  const modern = { os: "Windows", capabilities: { "capabilities.v1": true, "terminal.v1": false, "file_ops.v1": true, terminal: true, files: false } };
  assert.equal(supportsTerminal(legacy), true);
  assert.equal(supportsTerminal(windows), false);
  assert.equal(supportsTerminal({ ...windows, capabilities: { terminal: true } }), false);
  assert.equal(supportsFiles(legacy), true);
  assert.equal(supportsTerminal(modern), false);
  assert.equal(supportsFiles(modern), true);
  assert.equal(supportsTerminal({ ...modern, capabilities: { ...modern.capabilities, "terminal.v1": true } }), true);
  assert.equal(supportsFiles({ os: "Windows", capabilities: { "capabilities.v1": true, files: true } }), false);
});

test("Windows ConPTY nodes are gated strictly by the v1 terminal capability", () => {
  // 带 capabilities.v1 的 Windows 节点：显式声明 terminal.v1 才放行，避免旧逻辑误伤。
  const windows = { os: "Windows Server 2022", status: "online" };
  const withV1 = { ...windows, capabilities: { "capabilities.v1": true, "terminal.v1": true, terminal: false } };
  assert.equal(supportsTerminal(withV1), true);
  // 同样声明 v1 但缺少 terminal.v1：必须拒绝，即使遗留 terminal 标志为真。
  const withoutTerminal = { ...windows, capabilities: { "capabilities.v1": true, terminal: true } };
  assert.equal(supportsTerminal(withoutTerminal), false);
  assert.equal(supportsTerminal({ ...withoutTerminal, capabilities: { ...withoutTerminal.capabilities, "terminal.v1": false } }), false);
});

test("v1 capability manifest strictly gates firewall / realm / frp / containers / logs", () => {
  const full = {
    os: "Linux", status: "online",
    capabilities: {
      "capabilities.v1": true,
      "firewall.linux.v1": true, "realm.linux.v1": true, "frp.linux.v1": true,
      "docker_view.v1": true, "logs.systemd.v1": true,
    },
  };
  assert.equal(supportsFirewall(full), true);
  assert.equal(supportsRealm(full), true);
  assert.equal(supportsFrp(full), true);
  assert.equal(supportsContainers(full), true);
  assert.equal(supportsLogs(full), true);

  // 已声明 v1 但能力清单缺失：严格门控，全部不可用（Windows 防火墙后端例外见下）。
  const empty = { os: "Linux", status: "online", capabilities: { "capabilities.v1": true } };
  assert.equal(supportsFirewall(empty), false);
  assert.equal(supportsRealm(empty), false);
  assert.equal(supportsFrp(empty), false);
  assert.equal(supportsContainers(empty), false);
  assert.equal(supportsLogs(empty), false);

  // 逐项能力独立生效，互不串台。
  assert.equal(supportsFirewall({ os: "Linux", capabilities: { "capabilities.v1": true, "firewall.windows.v1": true } }), true);
  assert.equal(supportsLogs({ os: "Linux", capabilities: { "capabilities.v1": true, "logs.file.v1": true } }), true);
  assert.equal(supportsLogs({ os: "Linux", capabilities: { "capabilities.v1": true, "logs.eventlog.snapshot.v1": true } }), true);
  assert.equal(supportsLogs({ os: "Linux", capabilities: { "capabilities.v1": true, log_stream: true } }), true);
  assert.equal(supportsRealm({ os: "Linux", capabilities: { "capabilities.v1": true, "frp.linux.v1": true } }), false);
});

test("offline and legacy agents without v1 manifest keep sensible Linux fallbacks", () => {
  // 离线 Linux 节点不声明 v1：不能因为「离线」丢掉 Tab。
  const offline = { os: "Linux", status: "offline" };
  assert.equal(supportsFirewall(offline), true);
  assert.equal(supportsRealm(offline), true);
  assert.equal(supportsFrp(offline), true);
  assert.equal(supportsContainers(offline), true);
  assert.equal(supportsLogs(offline), true);

  // 旧版 Linux Agent：无 capabilities.v1，同样回退为支持。
  const legacy = { os: "Ubuntu 20.04", agent_version: "0.8", capabilities: { files: true } };
  assert.equal(supportsFirewall(legacy), true);
  assert.equal(supportsRealm(legacy), true);
  assert.equal(supportsFrp(legacy), true);
  assert.equal(supportsContainers(legacy), true);
  assert.equal(supportsLogs(legacy), true);

  // 声明了 v1 的离线节点则严格按清单（契约要求，防止下发到不支持的离线节点）。
  const offlineV1 = { os: "Linux", status: "offline", capabilities: { "capabilities.v1": true, "firewall.linux.v1": true } };
  assert.equal(supportsFirewall(offlineV1), true);
  assert.equal(supportsRealm(offlineV1), false);
});

test("Windows nodes gate on manifest and eventlog snapshot fallback", () => {
  const windowsLegacy = { os: "Windows Server 2022", status: "online" };
  assert.equal(supportsFirewall(windowsLegacy), false);
  assert.equal(supportsRealm(windowsLegacy), false);
  assert.equal(supportsFrp(windowsLegacy), false);
  assert.equal(supportsContainers(windowsLegacy), false);
  assert.equal(supportsLogs(windowsLegacy), false);

  // Windows 事件日志快照回退：日志 Tab 可用，但其余仍不可用。
  const windowsEventlog = { os: "Windows", capabilities: { "logs.eventlog.snapshot.v1": true } };
  assert.equal(supportsLogs(windowsEventlog), true);
  assert.equal(supportsFirewall(windowsEventlog), false);

  // Windows + v1 清单：按清单给出的能力放行。
  const windowsV1 = {
    os: "Windows", capabilities: {
      "capabilities.v1": true, "firewall.windows.v1": true,
      "logs.eventlog.snapshot.v1": true,
    },
  };
  assert.equal(supportsFirewall(windowsV1), true);
  assert.equal(supportsLogs(windowsV1), true);
  assert.equal(supportsRealm(windowsV1), false);
  assert.equal(supportsContainers(windowsV1), false);

  assert.equal(supportsFirewall(null), false);
  assert.equal(supportsLogs(undefined), false);
});
