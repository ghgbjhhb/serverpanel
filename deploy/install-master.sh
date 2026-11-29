#!/usr/bin/env bash
# Master 一键安装：默认使用当前项目版本 v0.9.0，可通过 VERSION 覆盖。
set -euo pipefail
VERSION="${VERSION:-v0.9.0}"
BASE_URL="${BASE_URL:-https://github.com/example/server-panel/releases/download}"
INSTALL_DIR="/opt/server-panel"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "unsupported arch $ARCH"; exit 1 ;;
esac
mkdir -p "$INSTALL_DIR"
curl -fsSL "$BASE_URL/$VERSION/master-linux-$ARCH.tar.gz" -o /tmp/master.tgz
tar xzf /tmp/master.tgz -C "$INSTALL_DIR"
if [ -z "${JWT_SECRET:-}" ] && [ ! -f "$INSTALL_DIR/.env" ]; then
  JWT_SECRET="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d " \n")"
  echo "JWT_SECRET=$JWT_SECRET" > "$INSTALL_DIR/.env"
  chmod 600 "$INSTALL_DIR/.env"
fi
cat > /etc/systemd/system/server-panel-master.service <<EOF
[Unit]
Description=Server Panel Master
After=network.target
[Service]
EnvironmentFile=$INSTALL_DIR/.env
ExecStart=$INSTALL_DIR/master --listen :8080 --data $INSTALL_DIR/data
Restart=always
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now server-panel-master
echo "Panel: http://$(hostname -I | awk "{print \$1}"):8080 (生产环境请配置反向代理或 TLS 参数)"
echo "Username: admin (initial password in journalctl -u server-panel-master)"
