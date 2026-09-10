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
mkdir -p /opt/server-panel-agent
curl -fsSL "$MASTER/dl/agent-linux-$ARCH" -o /opt/server-panel-agent/agent
chmod +x /opt/server-panel-agent/agent
cat > /etc/systemd/system/server-panel-agent.service <<EOF
[Unit]
Description=Server Panel Agent
After=network.target
[Service]
ExecStart=/opt/server-panel-agent/agent --master ${MASTER} --token ${TOKEN} --server-id ${SERVER_ID}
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