import type { Server } from "../types";

// The current API exposes OS as a string and legacy version-derived flags only.
export function isWindows(server: Pick<Server, "os"> | null | undefined): boolean {
  return /windows/i.test(server?.os || "");
}

export function supportsTerminal(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (caps?.["capabilities.v1"] === true) return caps["terminal.v1"] === true;
  if (isWindows(server)) return false;
  if (typeof caps?.terminal === "boolean") return caps.terminal;
  return true;
}

export function supportsFiles(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (caps?.["capabilities.v1"] === true) return caps["file_ops.v1"] === true;
  return caps?.files === true;
}

// 是否声明了 v1 能力清单：只有显式声明时才严格按能力清单门控。
// 离线节点或无 capabilities.v1 的旧节点走回退逻辑，避免误隐藏 Tab。
function hasCapabilityManifest(server: Server | null | undefined): boolean {
  return server?.capabilities?.["capabilities.v1"] === true;
}

// 防火墙：v1 清单下 Linux/Windows 任一后端可用即支持；否则回退为「非 Windows 支持」。
export function supportsFirewall(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (hasCapabilityManifest(server)) {
    return caps?.["firewall.linux.v1"] === true || caps?.["firewall.windows.v1"] === true;
  }
  return !isWindows(server);
}

// Realm 端口转发：v1 清单下仅 Linux 后端；否则回退为「非 Windows 支持」。
export function supportsRealm(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (hasCapabilityManifest(server)) return caps?.["realm.linux.v1"] === true;
  return !isWindows(server);
}

// FRP 内网穿透：v1 清单下仅 Linux 后端；否则回退为「非 Windows 支持」。
export function supportsFrp(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (hasCapabilityManifest(server)) return caps?.["frp.linux.v1"] === true;
  return !isWindows(server);
}

// 容器：v1 清单下需 docker_view.v1；否则回退为「非 Windows 支持」。
export function supportsContainers(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (hasCapabilityManifest(server)) return caps?.["docker_view.v1"] === true;
  return !isWindows(server);
}

// 日志：v1 清单下任意受支持的日志能力即可；否则回退为「非 Windows 或支持 Windows 事件日志快照」。
export function supportsLogs(server: Server | null | undefined): boolean {
  if (!server) return false;
  const caps = server.capabilities;
  if (hasCapabilityManifest(server)) {
    return caps?.["logs.systemd.v1"] === true
      || caps?.["logs.file.v1"] === true
      || caps?.["logs.eventlog.snapshot.v1"] === true
      || caps?.["log_stream"] === true;
  }
  return !isWindows(server) || supportsEventLog(server);
}

export function supportsEventLog(server: Server | null | undefined): boolean {
  return isWindows(server) && server?.capabilities?.["logs.eventlog.snapshot.v1"] === true;
}

export function fileRoot(server: Pick<Server, "os" | "last_metrics"> | null | undefined): string {
  if (!isWindows(server)) return "/";
  const disk = server?.last_metrics?.disks?.find(d => /^[a-z]:[\\/]/i.test(d.path));
  return disk ? disk.path.slice(0, 2).toUpperCase() + "\\" : "C:\\";
}

export function normalizeFilePath(path: string, windows: boolean): string | null {
  const p = path.trim();
  if (windows) {
    if (!/^[a-z]:[\\/]/i.test(p)) return null;
    const parts: string[] = [];
    for (const part of p.slice(3).split(/[\\/]+/)) {
      if (!part || part === ".") continue;
      if (part === "..") parts.pop();
      else parts.push(part);
    }
    return p.slice(0, 2).toUpperCase() + "\\" + parts.join("\\");
  }
  if (!p.startsWith("/")) return null;
  const parts: string[] = [];
  for (const part of p.split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") parts.pop();
    else parts.push(part);
  }
  return "/" + parts.join("/");
}

export function filePathParts(path: string, windows: boolean): { root: string; segments: string[] } {
  if (windows) return { root: path.slice(0, 3), segments: path.slice(3).split("\\").filter(Boolean) };
  return { root: "/", segments: path.split("/").filter(Boolean) };
}

export function joinFilePath(dir: string, name: string, windows: boolean): string {
  const sep = windows ? "\\" : "/";
  const relative = windows ? name.replace(/\//g, "\\") : name;
  return (dir.endsWith(sep) ? dir : dir + sep) + relative;
}

export function parentFilePath(path: string, windows: boolean): string {
  const { root, segments } = filePathParts(path, windows);
  return segments.length ? root + segments.slice(0, -1).join(windows ? "\\" : "/") : root;
}
