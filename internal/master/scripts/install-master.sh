#!/usr/bin/env bash
# Panel master one-liner. Served by this Master for redistribution.
set -euo pipefail
VERSION="${VERSION:-v0.1.0}"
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
  head -c 32 /dev/urandom | od -An -tx1 | tr -d " \n" | sed "s/^/JWT_SECRET=/" > "$INSTALL_DIR/.env"
  chmod 600 "$INSTALL_DIR/.env"
fi
cat > /etc/systemd/system/server-panel-master.service <<EOF
[Unit]
Description=Server Panel Master
After=network.target
[Service]
WorkingDirectory=$INSTALL_DIR
EnvironmentFile=$INSTALL_DIR/.env
ExecStart=$INSTALL_DIR/master --listen 127.0.0.1:18081 --data $INSTALL_DIR/data
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now server-panel-master
echo "done. journalctl -u server-panel-master for initial admin password"