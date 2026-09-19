#!/usr/bin/env bash
# Agent 一键安装：面板 -> 添加服务器 -> 复制命令到子机执行。
set -euo pipefail
TOKEN=""; SERVER_ID=""; MASTER=""
while [ $# -gt 0 ]; do
  case "$1" in
    --token) TOKEN="$2"; shift 2 ;;
    --server-id) SERVER_ID="$2"; shift 2 ;;
    --master) MASTER="$2"; shift 2 ;;
    *) echo "unknown arg $1"; exit 1 ;;
  esac
done
[ -z "$TOKEN" ] && { echo "--token required"; exit 1; }
[ -z "$SERVER_ID" ] && { echo "--server-id required"; exit 1; }
[ -z "$MASTER" ] && { echo "--master required"; exit 1; }
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "unsupported arch $ARCH"; exit 1 ;;
esac
VERSION="${VERSION:-v0.1.0}"
BASE_URL="${BASE_URL:-https://github.com/example/server-panel/releases/download}"
mkdir -p /opt/server-panel-agent
curl -fsSL "$BASE_URL/$VERSION/agent-linux-$ARCH.tar.gz" -o /tmp/agent.tgz
# 可选完整性校验：SHA256_<ARCH> 环境变量传入参考哈希时强制比对。
EXPECTED="${SHA256_AMD64:-}"; [ "$ARCH" = "arm64" ] && EXPECTED="${SHA256_ARM64:-}"
if [ -n "$EXPECTED" ]; then
  ACTUAL="$(sha256sum /tmp/agent.tgz | awk '{print $1}')"
  if [ "$ACTUAL" != "$EXPECTED" ]; then echo "FATAL: sha256 mismatch: $ACTUAL != $EXPECTED"; exit 1; fi
fi
tar xzf /tmp/agent.tgz -C /opt/server-panel-agent
# 新旧两套变量名都写：新二进制读 AGENT_*，旧二进制读裸名。
cat > /opt/server-panel-agent/agent.env <<EOF
AGENT_MASTER=$MASTER
AGENT_TOKEN=$TOKEN
AGENT_SERVER_ID=$SERVER_ID
MASTER=$MASTER
TOKEN=$TOKEN
SERVER_ID=$SERVER_ID
EOF
chmod 600 /opt/server-panel-agent/agent.env
cat > /etc/systemd/system/server-panel-agent.service <<EOF
[Unit]
Description=Server Panel Agent
After=network.target
[Service]
EnvironmentFile=/opt/server-panel-agent/agent.env
ExecStart=/opt/server-panel-agent/agent
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now server-panel-agent
echo "agent installed, check panel for Server Online"
