/** 只储存 ID，批量操作始终使用本次最新的服务器快照，避免旧对象失效。 */
export function resolveSelectedServers<T extends { id: string }>(
  servers: readonly T[], selectedIds: readonly string[]
): T[] {
  const byId = new Map(servers.map(server => [server.id, server]));
  return selectedIds.flatMap(id => {
    const server = byId.get(id);
    return server ? [server] : [];
  });
}

/** 只在服务器被真正删除后剔除选择，不受表格筛选结果影响。 */
export function retainSelectedIds(
  selectedIds: readonly string[], servers: readonly { id: string }[]
): string[] {
  const existing = new Set(servers.map(server => server.id));
  return selectedIds.filter(id => existing.has(id));
}
