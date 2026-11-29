// 审计中文映射：后端 Action 是英文路由模板（如 DELETE /api/v1/servers/:id）与
// terminal open/close，这里翻成中文。未收录的一律原样返回，方便调试新接口。
// 注意：exec 下发会记两条（明细带 sha 的精确审计 + 中间件的通用审计），都可读。

/** 动作原文 -> 中文。与后端路由一一对应，新增接口时在此补一行。 */
export const AUDIT_ACTION_ZH: Record<string, string> = {
  // 登录与安全
  "POST /api/v1/login": "用户登录",
  "POST /api/v1/password": "修改密码",
  "POST /api/v1/mfa/setup": "2FA 开始设置",
  "POST /api/v1/mfa/enable": "2FA 确认开启",
  "POST /api/v1/mfa/disable": "2FA 关闭",
  "POST /api/v1/mfa/recovery-codes": "2FA 恢复码重生成",
  // 服务器
  "POST /api/v1/servers": "添加服务器",
  "PATCH /api/v1/servers/:id": "修改服务器信息",
  "DELETE /api/v1/servers/:id": "删除服务器",
  "POST /api/v1/servers/:id/restart": "重启 Agent",
  "POST /api/v1/servers/:id/upgrade": "升级 Agent",
  "POST /api/v1/servers/:id/token-reset": "重置 Agent 凭证（旧入口）",
  "POST /api/v1/servers/:id/tokens/rotate": "轮换 Agent 凭证",
  "POST /api/v1/servers/:id/tokens/:tokenID/revoke": "吊销 Agent 凭证",
  // 主机运维（0.9+：重推配置 / 电源 / 容器 / 服务控制 / 证书探测）
  "POST /api/v1/servers/:id/reapply": "重新下发节点全部配置",
  "POST /api/v1/servers/:id/power": "节点电源操作（重启/关机）",
  "POST /api/v1/servers/:id/docker/op": "容器结构化操作",
  "POST /api/v1/servers/:id/services/:name/control": "统一系统服务控制",
  "POST /api/v1/servers/:id/watchlist/certs/check": "立即检测站点证书",
  // 命令与终端
  "POST /api/v1/servers/:id/exec": "下发执行脚本",
  "terminal open": "打开终端",
  "terminal close": "关闭终端",
  // 远程链接（share 临时访问）
  "POST /api/v1/servers/:id/share-links": "创建远程链接",
  "DELETE /api/v1/servers/:id/share-links/:linkID": "撤销远程链接",
  "POST /s/:token/exec": "远程链接执行命令",
  // 文件
  "PUT /api/v1/servers/:id/files/content": "写入文件",
  "POST /api/v1/servers/:id/files/mkdir": "新建目录",
  "POST /api/v1/servers/:id/files/rename": "重命名文件",
  "DELETE /api/v1/servers/:id/files": "删除文件",
  // 原生文件操作（Agent 0.8.2+）：分块读写/改权限/复制/移动/打包/解压/原子替换
  "PUT /api/v1/servers/:id/files/chunk": "分块写入文件",
  "POST /api/v1/servers/:id/files/chmod": "修改文件权限",
  "POST /api/v1/servers/:id/files/copy": "复制文件",
  "POST /api/v1/servers/:id/files/move": "移动文件",
  "POST /api/v1/servers/:id/files/archive": "打包归档",
  "POST /api/v1/servers/:id/files/extract": "解压归档",
  "POST /api/v1/servers/:id/files/replace": "原子替换文件",
  // 日志
  "POST /api/v1/servers/:id/logs": "快捷拉取日志",
  "logs open": "打开实时日志",
  "logs close": "关闭实时日志",
  // 防火墙
  "POST /api/v1/servers/:id/firewall/rules": "新增防火墙规则",
  "PUT /api/v1/servers/:id/firewall/rules/:ruleID": "修改防火墙规则",
  "DELETE /api/v1/servers/:id/firewall/rules/:ruleID": "删除防火墙规则",
  "POST /api/v1/servers/:id/firewall/reload": "重载防火墙",
  "POST /api/v1/servers/:id/firewall/reorder": "防火墙规则排序",
  "PUT /api/v1/servers/:id/firewall/policy": "切换防火墙默认策略",
  "POST /api/v1/servers/:id/firewall/import": "导入防火墙规则",
  "POST /api/v1/servers/:id/firewall/batch": "防火墙批量操作",
  // 端口转发
  "POST /api/v1/servers/:id/realm/rules": "新增端口转发",
  "PUT /api/v1/servers/:id/realm/rules/:ruleID": "修改端口转发",
  "DELETE /api/v1/servers/:id/realm/rules/:ruleID": "删除端口转发",
  "POST /api/v1/servers/:id/realm/batch": "端口转发批量操作",
  "POST /api/v1/servers/:id/realm/import": "导入端口转发规则",
  "POST /api/v1/servers/:id/realm/test": "端口转发连通测速",
  "POST /api/v1/servers/:id/realm/service-action": "端口转发服务控制",
  // 内网穿透
  "POST /api/v1/frp/proxies": "新增穿透映射",
  "PUT /api/v1/frp/proxies/:id": "修改穿透映射",
  "DELETE /api/v1/frp/proxies/:id": "删除穿透映射",
  "POST /api/v1/frp/proxies/:id/check": "拨测穿透映射",
  "POST /api/v1/frp/push/:serverID": "推送穿透配置",
  "POST /api/v1/frp/proxies/batch": "穿透映射批量操作",
  "POST /api/v1/frp/rollback/:serverID": "回滚穿透配置",
  "POST /api/v1/frp/service-action/:serverID": "穿透服务控制",
  // 监控清单
  "PUT /api/v1/servers/:id/watchlist": "更新监控清单",
  // 备份
  "POST /api/v1/backups": "新建备份",
  "DELETE /api/v1/backups/:id": "删除备份",
  "POST /api/v1/backups/:id/restore": "恢复备份",
  // 告警
  "POST /api/v1/alerts/:id/ack": "确认告警",
  "DELETE /api/v1/alerts/resolved": "清理已恢复告警",
  // 系统设置
  "PUT /api/v1/settings": "修改系统设置",
  "PUT /api/v1/maintenance": "修改维护配置",
};

/** 筛选下拉的分组（optgroup），value 仍是精确 action 原文以便后端精确匹配。 */
export const AUDIT_GROUPS: { label: string; actions: string[] }[] = [
  { label: "登录与安全", actions: ["POST /api/v1/login", "POST /api/v1/password", "POST /api/v1/mfa/setup", "POST /api/v1/mfa/enable", "POST /api/v1/mfa/disable", "POST /api/v1/mfa/recovery-codes"] },
  { label: "服务器", actions: ["POST /api/v1/servers", "PATCH /api/v1/servers/:id", "DELETE /api/v1/servers/:id", "POST /api/v1/servers/:id/restart", "POST /api/v1/servers/:id/upgrade", "POST /api/v1/servers/:id/reapply", "POST /api/v1/servers/:id/power", "POST /api/v1/servers/:id/docker/op", "POST /api/v1/servers/:id/services/:name/control", "POST /api/v1/servers/:id/token-reset", "POST /api/v1/servers/:id/tokens/rotate", "POST /api/v1/servers/:id/tokens/:tokenID/revoke"] },
  { label: "命令与终端", actions: ["POST /api/v1/servers/:id/exec", "terminal open", "terminal close", "POST /api/v1/servers/:id/share-links", "DELETE /api/v1/servers/:id/share-links/:linkID", "POST /s/:token/exec"] },
  { label: "文件", actions: ["PUT /api/v1/servers/:id/files/content", "POST /api/v1/servers/:id/files/mkdir", "POST /api/v1/servers/:id/files/rename", "DELETE /api/v1/servers/:id/files", "PUT /api/v1/servers/:id/files/chunk", "POST /api/v1/servers/:id/files/chmod", "POST /api/v1/servers/:id/files/copy", "POST /api/v1/servers/:id/files/move", "POST /api/v1/servers/:id/files/archive", "POST /api/v1/servers/:id/files/extract", "POST /api/v1/servers/:id/files/replace"] },
  { label: "日志", actions: ["POST /api/v1/servers/:id/logs", "logs open", "logs close"] },
  { label: "防火墙", actions: ["POST /api/v1/servers/:id/firewall/rules", "PUT /api/v1/servers/:id/firewall/rules/:ruleID", "DELETE /api/v1/servers/:id/firewall/rules/:ruleID", "POST /api/v1/servers/:id/firewall/reload", "POST /api/v1/servers/:id/firewall/reorder", "PUT /api/v1/servers/:id/firewall/policy", "POST /api/v1/servers/:id/firewall/import", "POST /api/v1/servers/:id/firewall/batch"] },
  { label: "端口转发", actions: ["POST /api/v1/servers/:id/realm/rules", "PUT /api/v1/servers/:id/realm/rules/:ruleID", "DELETE /api/v1/servers/:id/realm/rules/:ruleID", "POST /api/v1/servers/:id/realm/batch", "POST /api/v1/servers/:id/realm/import", "POST /api/v1/servers/:id/realm/test", "POST /api/v1/servers/:id/realm/service-action"] },
  { label: "内网穿透", actions: ["POST /api/v1/frp/proxies", "POST /api/v1/frp/proxies/batch", "PUT /api/v1/frp/proxies/:id", "DELETE /api/v1/frp/proxies/:id", "POST /api/v1/frp/proxies/:id/check", "POST /api/v1/frp/push/:serverID", "POST /api/v1/frp/rollback/:serverID", "POST /api/v1/frp/service-action/:serverID"] },
  { label: "监控清单", actions: ["PUT /api/v1/servers/:id/watchlist", "POST /api/v1/servers/:id/watchlist/certs/check"] },
  { label: "备份", actions: ["POST /api/v1/backups", "DELETE /api/v1/backups/:id", "POST /api/v1/backups/:id/restore"] },
  { label: "告警", actions: ["POST /api/v1/alerts/:id/ack", "DELETE /api/v1/alerts/resolved"] },
  { label: "系统设置", actions: ["PUT /api/v1/settings", "PUT /api/v1/maintenance"] },
];

/** 动作是否被中文映射收录。 */
export function isKnownAuditAction(action: string): boolean {
  return Object.prototype.hasOwnProperty.call(AUDIT_ACTION_ZH, action);
}

/** 动作中文：收录的翻中文，未收录的原样返回（方便调试）。 */
export function auditActionLabel(action: string): string {
  return AUDIT_ACTION_ZH[action] ?? action;
}

/** 明细中文：收录的翻译，未收录的原样返回，空的显示破折号。 */
export function auditDetailLabel(action: string, detail: string): string {
  const d = (detail || "").trim();
  if (!d) return "—";
  if (action === "POST /api/v1/servers/:id/exec" || action === "POST /servers/:id/exec" || action === "POST /s/:token/exec") {
    const sha = d.match(/^share exec sha=([0-9a-f]+)\s+len=(\d+)$/) || d.match(/^sha=([0-9a-f]+)\s+len=(\d+)$/);
    if (sha) return `脚本指纹 ${sha[1].slice(0, 12)}…（${sha[2]} 字节，原文不存）`;
    const len = d.match(/^exec len=(\d+)$/);
    if (len) return `下发脚本（请求 ${len[1]} 字节）`;
    return d;
  }
  switch (d) {
    case "logs query": return "查询日志";
    case "firewall change": return "防火墙规则变更";
    case "realm change": return "端口转发规则变更";
    case "frp change": return "穿透映射变更";
    case "agent upgrade": return "Agent 升级";
    case "db restore": return "数据库恢复";
    case "token reset": return "Agent 凭证重置";
    case "reapply config": return "重新下发节点全部配置";
    case "power op": return "节点电源操作（重启/关机）";
    case "probe certs now": return "立即检测站点证书";
    case "file copy": return "复制文件";
    case "file move": return "移动文件";
    case "file archive": return "打包归档";
    case "file extract": return "解压归档";
    case "log sources discover": return "发现日志源";
    case "host inspect": return "主机信息巡检";
    default: break;
  }
  // 结构化容器操作：detail 形如 "docker op: restart web"。
  const dockerOp = d.match(/^docker op: (\w+)(?:\s+(.*))?$/);
  if (dockerOp) {
    const zh: Record<string, string> = {
      start: "启动", stop: "停止", restart: "重启", pause: "暂停", unpause: "恢复",
      rm: "删除容器", image_pull: "拉取镜像", image_rm: "删除镜像", image_prune: "清理悬空镜像",
      net_rm: "删除网络", vol_rm: "删除卷",
      compose_up: "启动 Compose", compose_down: "停止 Compose", compose_restart: "重启 Compose", compose_pull: "拉取 Compose 镜像",
    };
    return `容器操作：${zh[dockerOp[1]] ?? dockerOp[1]}${dockerOp[2] ? `（${dockerOp[2]}）` : ""}`;
  }
  // 统一服务控制：detail 形如 "service control: restart nginx"。
  const svc = d.match(/^service control: (\w+)(?:\s+(.*))?$/);
  if (svc) {
    const zh: Record<string, string> = {
      start: "启动", stop: "停止", restart: "重启",
      enable: "设为开机自启", disable: "取消开机自启", pause: "暂停", continue: "恢复",
    };
    return `服务控制：${svc[2] ?? ""}${zh[svc[1]] ? `（${zh[svc[1]]}）` : svc[1] ? `（${svc[1]}）` : ""}`;
  }
  const fileOp = d.match(/^file op: (\w+)$/);
  if (fileOp) {
    const m: Record<string, string> = { PUT: "写入", POST: "新建/改名", DELETE: "删除", GET: "读取" };
    return `文件操作（${m[fileOp[1]] ?? fileOp[1]}）`;
  }
  return d;
}

/** 结果中文。 */
export function auditStatusLabel(status: string): string {
  if (status === "ok") return "成功";
  if (status === "fail") return "失败";
  return status || "—";
}
