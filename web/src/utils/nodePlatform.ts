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
