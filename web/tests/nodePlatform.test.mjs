import test from "node:test";
import assert from "node:assert/strict";
import { filePathParts, fileRoot, isWindows, joinFilePath, normalizeFilePath, parentFilePath, supportsFiles, supportsTerminal } from "../src/utils/nodePlatform.ts";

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
