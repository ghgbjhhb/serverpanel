import test from "node:test";
import assert from "node:assert/strict";
import { eventChannels, logStartRequest } from "../src/utils/logRequest.ts";
import { supportsEventLog } from "../src/utils/nodePlatform.ts";

const base = { eventSnapshot: false, eventChannel: "Application", source: "journal", service: " nginx ", path: " /var/log/syslog ", lines: 500, follow: true };

test("Windows event snapshots use the exact channel and never follow or send a path", () => {
  for (const channel of eventChannels) {
    assert.deepEqual(logStartRequest({ ...base, eventSnapshot: true, eventChannel: channel }), {
      op: "start", source: "eventlog", service: channel, path: "", lines: 500, follow: false,
    });
  }
});

test("Linux journal and file requests preserve their existing behavior", () => {
  assert.deepEqual(logStartRequest(base), { op: "start", source: "journal", service: "nginx", path: "", lines: 500, follow: true });
  assert.deepEqual(logStartRequest({ ...base, source: "file", follow: false }), { op: "start", source: "file", service: "", path: "/var/log/syslog", lines: 500, follow: false });
});

test("Windows event logs require explicit snapshot capability", () => {
  assert.equal(supportsEventLog({ os: "Windows Server", capabilities: { "logs.eventlog.snapshot.v1": true } }), true);
  assert.equal(supportsEventLog({ os: "Windows Server", capabilities: { log_stream: true } }), false);
  assert.equal(supportsEventLog({ os: "Linux", capabilities: { "logs.eventlog.snapshot.v1": true } }), false);
});
