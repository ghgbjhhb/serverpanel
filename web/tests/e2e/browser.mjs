/**
 * End-to-end smoke test: real Chromium/Edge, compiled SPA, isolated fake API.
 * Run after npm run build; BROWSER_E2E_STORE=1 adds app-store confirmation checks.
 */
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import http from "node:http";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const dist = path.join(root, "dist");
assert.ok(fs.existsSync(path.join(dist, "index.html")), "Run npm run build first");
const candidates = [
  process.env.BROWSER_PATH, "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable",
  "/usr/bin/chromium", "/usr/bin/chromium-browser",
  "/mnt/c/Program Files (x86)/Microsoft/Edge/Application/msedge.exe"
].filter(Boolean);
const browser = candidates.find(candidate => fs.existsSync(candidate));
assert.ok(browser, "Install Chromium or provide BROWSER_PATH");
let listCalls = 0, writes = 0;
let slowDashboardMode = false;
let largeFleetMode = false;
let pendingFileUploadMode = false;
let terminalSwitchMode = false;
const server = http.createServer((req, res) => {
  const url = new URL(req.url || "/", "http://127.0.0.1");
  const reply = (body, type = "text/html; charset=utf-8", status = 200) => {
    const b = Buffer.isBuffer(body) ? body : Buffer.from(body);
    res.writeHead(status, { "content-type": type, "cache-control": "no-store", "content-length": b.length });
    res.end(b);
  };
  const json = data => reply(JSON.stringify(data), "application/json");
  if (url.pathname.startsWith("/api/v1/")) {
    if (terminalSwitchMode && req.method === "POST" && url.pathname === "/api/v1/ws/ticket") {
      writes++;
      return json({ ticket: "mock-ws-ticket" });
    }
    if (pendingFileUploadMode && req.method === "PUT" &&
        url.pathname === "/api/v1/servers/mock-0/files/content") {
      writes++;
      return reply(JSON.stringify({ status: "pending", trace: "mock-pending" }), "application/json", 202);
    }
    if (req.method !== "GET") { writes++; return json({ error: "Writes disabled in browser test" }); }
    if (url.pathname === "/api/v1/servers") {
      listCalls++;
      const response = { items: Array.from({ length: largeFleetMode ? 123 : 3 }, (_, i) => i).map(i => ({
        id: `mock-${i}`, name: `模拟节点 ${i+1}`, hostname: `n${i}.invalid`, ipv4: `10.0.0.${i+1}`,
        ipv6: "", os: "Linux", arch: "amd64", agent_version: "0.6.0",
        cpu_model: "mock", cpu_cores: 4, mem_total: 8192, boot_time: 1,
        status: i === 1 && listCalls % 2 === 1 ? "offline" : "online",
        last_heartbeat: "2026-11-02T00:00:00Z",
        last_metrics: { cpu_usage: 10, mem_used: 2000, mem_total: 8192, disks: [],
          net_rx_bps: 0, net_tx_bps: 0, net_total_rx: 0, net_total_tx: 0 }
      })) };
      if (slowDashboardMode) {
        return setTimeout(() => json(response), 2500);
      }
      return json(response);
    }
    if (url.pathname === "/api/v1/servers/mock-0") {
      return json({
        id: "mock-0", name: "模拟节点 1", ipv4: "10.0.0.1", hostname: "e2e-server",
        os: "Linux Ubuntu", arch: "amd64", agent_version: "0.8.1", status: "online",
        capabilities: { files: true, terminal: true },
        cpu_cores: 8, cpu_model: "Virtual CPU", mem_total: 17179869184, boot_time: 90000,
        last_metrics: {
          cpu_usage: 26.3, mem_used: 6442450944, mem_total: 17179869184,
          load1: 1.1, load5: 0.9, net_rx_bps: 200000, net_tx_bps: 34000,
          net_total_rx: 1234567890, net_total_tx: 800000000,
          disks: [{ path: "/", total: 100000000000, used: 20000000000, usage: 20, fstype: "ext4" }],
          services: { "demo-service": "active" }, procs: []
        }
      });
    }
    if (url.pathname === "/api/v1/servers/mock-2") {
      return json({
        id: "mock-2", name: "模拟节点 3", ipv4: "10.0.0.3",
        hostname: "new-target", os: "Linux", agent_version: "0.8.1",
        status: "online", capabilities: { terminal: true, exec_stream: true, files: true }
      });
    }
    if (url.pathname === "/api/v1/servers/mock-0/files") {
      const dir = url.searchParams.get("path") || "/";
      const entry = (name, directory = false) => ({
        name, dir: directory, size: 16, mode: "0644", mod_time: "2026-11-06T04:00:00Z"
      });
      if (dir === "/etc") {
        return setTimeout(() => json({ status: "ok", entries: [entry("STALE_ETC_FILE")] }), 1500);
      }
      if (dir === "/opt") return json({ status: "ok", entries: [entry("CURRENT_OPT_FILE")] });
      return json({ status: "ok", entries: [entry("etc", true), entry("opt", true)] });
    }
    if (url.pathname === "/api/v1/servers/mock-0/metrics") {
      return json({ items: Array.from({ length: 12 }, (_, i) => ({
        cpu_usage: 15 + i, memory_usage: 25 + i / 2, network_rx: 100000 * i,
        network_tx: 50000 * i, disk_read: 10000 * i, disk_write: 5000 * i,
        load1: 0.6 + i/10, load5: 0.4 + i/10, load15: 0.3 + i/10,
        created_at: new Date(Date.UTC(2026, 10, 2, i)).toISOString()
      })) });
    }
    if (url.pathname === "/api/v1/servers/mock-0/traffic/hourly") {
      return json({ server_id: "mock-0", hours: 24, timezone: "UTC",
        buckets: Array.from({ length: 24 }, (_, i) => ({
          hour: `2026-11-02T${String(i).padStart(2, "0")}`,
          rx_bytes: String((i + 1) * 120000000), tx_bytes: String((i + 1) * 60000000),
          samples: i === 9 ? 0 : 24, resets: 0
        }))
      });
    }
    if (url.pathname === "/api/v1/backups") return json({ items: [
      { id: 1, filename: "backup-has-file.db", version: "v1", size: 100000,
        created_at: "2026-11-06T10:00:00Z", available: true },
      { id: 2, filename: "backup-imported-missing.db", version: "maintenance-auto-v1", size: 300000,
        created_at: "2026-11-06T09:00:00Z", available: false }
    ] });
    if (url.pathname === "/api/v1/traffic/summary") return json({
      items: [
        { server_id: "mock-0", today_rx_bytes: "12300000", today_tx_bytes: "3200000",
          month_rx_bytes: "40000000", month_tx_bytes: "20000000", total_rx_bytes: "60000000", total_tx_bytes: "30000000" },
        { server_id: "mock-1", today_rx_bytes: "8000000", today_tx_bytes: "2000000",
          month_rx_bytes: "30000000", month_tx_bytes: "10000000", total_rx_bytes: "40000000", total_tx_bytes: "20000000" }
      ]
    });
    if (url.pathname.endsWith("/docker")) return json({
      containers: [
        { name: "dozzle", image: "amir20/dozzle:latest", state: "running" },
        { name: "redis", image: "redis:7-alpine", state: "running" }
      ], warnings: [], truncated: false, collected_at: new Date().toISOString()
    });
    if (url.pathname.endsWith("/alerts")) return json({ items: [] });
    if (url.pathname.endsWith("/version")) return json({ agent: "0.6.0" });
    if (url.pathname.endsWith("/me")) return json({ username: "e2e" });
    if (url.pathname.endsWith("/settings")) return json({ timezone: "Asia/Shanghai" });
    return json({});
  }
  if (url.pathname === "/audit-count") return json({ listCalls, writes });
  if (url.pathname === "/e2e") {
    const scenario = url.searchParams.get("scenario");
    slowDashboardMode = scenario === "dashboard";
    largeFleetMode = scenario === "pagination";
    pendingFileUploadMode = scenario === "files-pending";
    terminalSwitchMode = scenario === "terminal-switch";
    const location = scenario === "store" ? "/containers?tab=store&e2e=store" :
      scenario === "traffic" ? "/traffic?e2e=traffic" :
      scenario === "dashboard" ? "/?e2e=dashboard" :
      scenario === "pagination" ? "/servers?e2e=pagination" :
      scenario === "prefetch" ? "/?e2e=prefetch" :
      scenario === "detail" ? "/servers/mock-0?e2e=detail" :
      scenario === "backups" ? "/backups?e2e=backups" :
      scenario === "files" ? "/servers/mock-0/files?e2e=files" :
      scenario === "files-pending" ? "/servers/mock-0/files?e2e=files-pending" :
      scenario === "terminal-switch" ? "/servers/mock-0/terminal?e2e=terminal-switch" :
      scenario === "manage-switch" ? "/servers/mock-0/manage?e2e=manage-switch" : "/servers?e2e=selection";
    return reply(`<html><script>localStorage.setItem("token","mock");localStorage.setItem("username","e2e");location.replace("${location}");</script></html>`);
  }
  if ((url.pathname === "/servers" || url.pathname === "/containers" || url.pathname === "/traffic" ||
       url.pathname === "/backups" || url.pathname === "/" || url.pathname.startsWith("/servers/")) && url.searchParams.has("e2e")) {
    let html = fs.readFileSync(path.join(dist, "index.html"), "utf8");
    const scenario = url.searchParams.get("e2e");
    const injected = fs.readFileSync(path.join(root, "tests", "e2e", scenario + "-client.js"), "utf8");
    if (scenario === "terminal-switch") {
      const socketMock = fs.readFileSync(path.join(root, "tests", "e2e", "terminal-socket-mock.js"), "utf8");
      html = html.replace("</head>", `<script>${socketMock}</script></head>`);
    }
    return reply(html.replace("</body>", `<script>${injected}</script></body>`));
  }
  if (url.pathname === "/") return reply(fs.readFileSync(path.join(dist, "index.html")));
  const file = path.resolve(dist, "." + url.pathname);
  if (!file.startsWith(dist + path.sep) || !fs.existsSync(file) || !fs.statSync(file).isFile()) return reply("not found", "text/plain", 404);
  const type = file.endsWith(".js") ? "text/javascript" : file.endsWith(".css") ? "text/css" : "application/octet-stream";
  return reply(fs.readFileSync(file), type);
});

async function runBrowser(scenario, port) {
  const timeout = scenario === "selection" ? 21500 : scenario === "pagination" ? 14000 : scenario === "traffic" ? 12500 :
    scenario === "dashboard" ? 9500 : scenario === "prefetch" ? 16000 :
    scenario === "detail" ? 14500 : scenario === "backups" ? 9500 :
    scenario === "files" ? 11000 : scenario === "files-pending" ? 8500 :
    scenario === "terminal-switch" ? 15000 : scenario === "manage-switch" ? 14000 : 6500;
  const args = ["--headless=new", "--disable-gpu", "--disable-extensions", "--no-first-run",
    "--no-default-browser-check", "--no-sandbox", "--inprivate", `--virtual-time-budget=${timeout}`,
    "--dump-dom", `http://127.0.0.1:${port}/e2e?scenario=${scenario}`];
  await new Promise((resolve, reject) => {
    const child = spawn(browser, args, { stdio: ["ignore", "pipe", "pipe"] });
    let output = "", stderr = "";
    let settled = false;
    const settle = error => {
      if (settled) return;
      settled = true;
      clearTimeout(watchdog);
      if (error) reject(error);
      else resolve();
    };
    const watchdog = setTimeout(() => {
      child.kill();
      settle(new Error("Browser exceeded real-time limit"));
    }, 55000);
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", chunk => { if (output.length < 2_000_000) output += chunk; });
    child.stderr.setEncoding("utf8");
    child.stderr.on("data", chunk => { if (stderr.length < 10000) stderr += chunk; });
    child.on("error", error => settle(error));
    child.on("close", code => {
      const match = output.match(/id="e2e-result">([^<]+)/);
      const result = match?.[1] || "no result";
      if (code !== 0 || !result.startsWith("PASS")) {
        settle(new Error(`browser ${scenario} failed: ${result}; exit=${code}; ${stderr.slice(0, 400)}`));
      } else {
        console.log(`PASS real-browser ${scenario}: ${result}`);
        settle();
      }
    });
  });
}

try {
  await new Promise(resolve => server.listen(0, "0.0.0.0", resolve));
  const port = server.address().port;
  await runBrowser("selection", port);
  if (process.env.BROWSER_E2E_STORE === "1") await runBrowser("store", port);
  if (process.env.BROWSER_E2E_CHARTS === "1") await runBrowser("traffic", port);
  if (process.env.BROWSER_E2E_DASHBOARD === "1") await runBrowser("dashboard", port);
  if (process.env.BROWSER_E2E_PAGINATION === "1") await runBrowser("pagination", port);
  if (process.env.BROWSER_E2E_PREFETCH === "1") await runBrowser("prefetch", port);
  if (process.env.BROWSER_E2E_SERVER_DETAIL === "1") await runBrowser("detail", port);
  if (process.env.BROWSER_E2E_BACKUPS === "1") await runBrowser("backups", port);
  if (process.env.BROWSER_E2E_FILES === "1") await runBrowser("files", port);
  if (process.env.BROWSER_E2E_FILES_PENDING === "1") await runBrowser("files-pending", port);
  if (process.env.BROWSER_E2E_TERMINAL_SWITCH === "1") await runBrowser("terminal-switch", port);
  if (process.env.BROWSER_E2E_MANAGE_SWITCH === "1") await runBrowser("manage-switch", port);
} finally {
  server.closeAllConnections();
  await new Promise(resolve => server.close(resolve));
}
