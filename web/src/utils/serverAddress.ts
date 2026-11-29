// Prefer IPv4 when available, but keep IPv6-only nodes visible.
export function serverAddress(server: { ipv4?: string | null; ipv6?: string | null } | null | undefined): string {
  return server?.ipv4?.trim() || server?.ipv6?.trim() || "";
}
