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
  // 日志
  "POST /api/v1/servers/:id/logs": "快捷拉取日志",
  "logs open": "打开实时日志",
  "logs close": "关闭实时日志",
  // 防火墙
  "POST /api/v1/servers/:id/firewall/rules": "新增防火墙规则",
  "PUT /api/v1/servers/:id/firewall/rules/:ruleID": "修改防火墙规则",
  "DELETE /api/v1/servers/:id/firewall/rules/:ruleID": "删除防火墙规则",
  "POST /api/v1/servers/:id/firewall/reload": "重载防火墙",
  // 端口转发
  "POST /api/v1/servers/:id/realm/rules": "新增端口转发",
  "PUT /api/v1/servers/:id/realm/rules/:ruleID": "修改端口转发",
  "DELETE /api/v1/servers/:id/realm/rules/:ruleID": "删除端口转发",
  // 内网穿透
  "POST /api/v1/frp/proxies": "新增穿透映射",
  "PUT /api/v1/frp/proxies/:id": "修改穿透映射",
  "DELETE /api/v1/frp/proxies/:id": "删除穿透映射",
  "POST /api/v1/frp/proxies/:id/check": "拨测穿透映射",
  "POST /api/v1/frp/push/:serverID": "推送穿透配置",
  // 监控清单
  "PUT /api/v1/servers/:id/watchlist": "更新监控清单",
  // 备份
  "POST /api/v1/backups": "新建备份",
  "DELETE /api/v1/backups/:id": "删除备份",
  "POST /api/v1/backups/:id/restore": "恢复备份",
  // 告警
  "POST /api/v1/alerts/:id/ack": "确认告警",
  // 系统设置
  "PUT /api/v1/settings": "修改系统设置",
  "PUT /api/v1/maintenance": "修改维护配置",
};

/** 筛选下拉的分组（optgroup），value 仍是精确 action 原文以便后端精确匹配。 */
export const AUDIT_GROUPS: { label: string; actions: string[] }[] = [
  { label: "登录与安全", actions: ["POST /api/v1/login", "POST /api/v1/password", "POST /api/v1/mfa/setup", "POST /api/v1/mfa/enable", "POST /api/v1/mfa/disable", "POST /api/v1/mfa/recovery-codes"] },
  { label: "服务器", actions: ["POST /api/v1/servers", "PATCH /api/v1/servers/:id", "DELETE /api/v1/servers/:id", "POST /api/v1/servers/:id/restart", "POST /api/v1/servers/:id/upgrade", "POST /api/v1/servers/:id/token-reset", "POST /api/v1/servers/:id/tokens/rotate", "POST /api/v1/servers/:id/tokens/:tokenID/revoke"] },
  { label: "命令与终端", actions: ["POST /api/v1/servers/:id/exec", "terminal open", "terminal close", "POST /api/v1/servers/:id/share-links", "DELETE /api/v1/servers/:id/share-links/:linkID", "POST /s/:token/exec"] },
  { label: "文件", actions: ["PUT /api/v1/servers/:id/files/content", "POST /api/v1/servers/:id/files/mkdir", "POST /api/v1/servers/:id/files/rename", "DELETE /api/v1/servers/:id/files"] },
  { label: "日志", actions: ["POST /api/v1/servers/:id/logs", "logs open", "logs close"] },
  { label: "防火墙", actions: ["POST /api/v1/servers/:id/firewall/rules", "PUT /api/v1/servers/:id/firewall/rules/:ruleID", "DELETE /api/v1/servers/:id/firewall/rules/:ruleID", "POST /api/v1/servers/:id/firewall/reload"] },
  { label: "端口转发", actions: ["POST /api/v1/servers/:id/realm/rules", "PUT /api/v1/servers/:id/realm/rules/:ruleID", "DELETE /api/v1/servers/:id/realm/rules/:ruleID"] },
  { label: "内网穿透", actions: ["POST /api/v1/frp/proxies", "PUT /api/v1/frp/proxies/:id", "DELETE /api/v1/frp/proxies/:id", "POST /api/v1/frp/proxies/:id/check", "POST /api/v1/frp/push/:serverID"] },
  { label: "监控清单", actions: ["PUT /api/v1/servers/:id/watchlist"] },
  { label: "备份", actions: ["POST /api/v1/backups", "DELETE /api/v1/backups/:id", "POST /api/v1/backups/:id/restore"] },
  { label: "告警", actions: ["POST /api/v1/alerts/:id/ack"] },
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
    default: break;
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
