#!/usr/bin/env bash
# Panel agent one-liner. Served by Master with {{BASE}} prefilled.
set -euo pipefail
TOKEN=""; SERVER_ID=""; MASTER="{{BASE}}"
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
# Master 渲染时注入的参考哈希；两个占位都为空说明 Master 上没放二进制，跳过校验仅告警。
EXPECTED_AMD64="{{SHA256_AMD64}}"
EXPECTED_ARM64="{{SHA256_ARM64}}"
mkdir -p /opt/server-panel-agent
curl -fsSL "$MASTER/dl/agent-linux-$ARCH" -o /opt/server-panel-agent/agent
EXPECTED="$EXPECTED_AMD64"; [ "$ARCH" = "arm64" ] && EXPECTED="$EXPECTED_ARM64"
if [ -n "$EXPECTED" ]; then
  ACTUAL="$(sha256sum /opt/server-panel-agent/agent | awk '{print $1}')"
  if [ "$ACTUAL" != "$EXPECTED" ]; then
    echo "FATAL: agent binary sha256 mismatch: $ACTUAL != $EXPECTED"; rm -f /opt/server-panel-agent/agent; exit 1
  fi
else
  echo "WARN: Master 未提供参考 sha256（downloads/ 或 release/ 缺二进制），跳过完整性校验"
fi
chmod +x /opt/server-panel-agent/agent
# Token 落 0600 文件，systemd 经 EnvironmentFile 注入，不再展开进 ExecStart（防 ps/日志泄漏）。
# 新旧两套变量名都写：新二进制读 AGENT_*，旧二进制读裸名，滚动升级不脱节。
cat > /opt/server-panel-agent/agent.env <<EOF
AGENT_MASTER=${MASTER}
AGENT_TOKEN=${TOKEN}
AGENT_SERVER_ID=${SERVER_ID}
MASTER=${MASTER}
TOKEN=${TOKEN}
SERVER_ID=${SERVER_ID}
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
sleep 2
systemctl is-active server-panel-agent
echo "agent installed, check panel for Server Online"