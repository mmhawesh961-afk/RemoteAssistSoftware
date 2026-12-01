#!/bin/bash
# Remote Assist — install or upgrade the relay server on RHEL 9-family Linux.
#
#   sudo bash deploy/install.sh <domain> [letsencrypt-email]
#
# Run it from the repository root (the directory that holds go.mod).
# It is idempotent: re-run it after pulling a new version to rebuild and restart.
#
# What it does:
#   * installs Go to /usr/local/go if it is missing (official tarball, checksum verified)
#   * creates the system user "remoteassist" and the directories below
#   * builds the server and cross-compiles the Windows agent with the server URL baked in
#   * installs the hardened systemd unit and opens 443/tcp in firewalld
#
# Layout:
#   /opt/remoteassist/bin/remoteassist          server binary
#   /opt/remoteassist/src                    copy of the source used for the build
#   /etc/remoteassist/config.json            configuration (0640 root:remoteassist)
#   /var/lib/remoteassist/                   links.json, audit.log, autocert/, agent/
set -euo pipefail

GO_VERSION="${GO_VERSION:-1.27.4}"
DOMAIN="${1:-}"
EMAIL="${2:-}"
SRC="$(cd "$(dirname "$0")/.." && pwd)"

if [[ -z "$DOMAIN" ]]; then
  echo "usage: sudo bash deploy/install.sh <domain> [letsencrypt-email]" >&2
  exit 1
fi
if [[ $EUID -ne 0 ]]; then
  echo "run as root (sudo)" >&2
  exit 1
fi
if [[ ! -f "$SRC/go.mod" ]]; then
  echo "cannot find go.mod next to deploy/ ($SRC)" >&2
  exit 1
fi

say() { printf '\n==> %s\n' "$*"; }

# --- swap: a 1 GB box OOMs during the first build without it ---------------
if [[ $(free -m | awk '/^Swap:/{print $2}') -lt 1024 ]]; then
  say "adding a 2 GB swap file (the build needs it on small instances)"
  fallocate -l 2G /swapfile-remoteassist && chmod 600 /swapfile-remoteassist && mkswap /swapfile-remoteassist && swapon /swapfile-remoteassist
  grep -q '/swapfile-remoteassist' /etc/fstab || echo '/swapfile-remoteassist none swap sw 0 0' >> /etc/fstab
fi

# --- Go toolchain -------------------------------------------------------------
if ! /usr/local/go/bin/go version 2>/dev/null | grep -q "go${GO_VERSION} "; then
  say "installing Go ${GO_VERSION}"
  arch=$(uname -m); case "$arch" in x86_64) goarch=amd64;; aarch64) goarch=arm64;; *) echo "unsupported arch $arch"; exit 1;; esac
  tmp=$(mktemp -d)
  curl -fsSL "https://dl.google.com/go/go${GO_VERSION}.linux-${goarch}.tar.gz" -o "$tmp/go.tgz"
  curl -fsSL "https://dl.google.com/go/go${GO_VERSION}.linux-${goarch}.tar.gz.sha256" -o "$tmp/go.sha256"
  want=$(tr -d '[:space:]' < "$tmp/go.sha256" | cut -c1-64); got=$(sha256sum "$tmp/go.tgz" | cut -d' ' -f1)
  [[ "$want" == "$got" ]] || { echo "Go tarball checksum mismatch ($got != $want)" >&2; exit 1; }
  rm -rf /usr/local/go && tar -C /usr/local -xzf "$tmp/go.tgz"
  rm -rf "$tmp"
fi
export PATH=/usr/local/go/bin:$PATH
export GOFLAGS=-mod=mod GOTOOLCHAIN=local HOME=/root GOCACHE=/root/.cache/go-build
go version

# --- user and directories ----------------------------------------------------
if ! id remoteassist &>/dev/null; then
  say "creating system user remoteassist"
  useradd --system --home-dir /var/lib/remoteassist --shell /sbin/nologin remoteassist
fi
install -d -m 0755 /opt/remoteassist /opt/remoteassist/bin
install -d -m 0750 -o root -g remoteassist /etc/remoteassist
install -d -m 0750 -o remoteassist -g remoteassist /var/lib/remoteassist /var/lib/remoteassist/agent
install -d -m 0700 -o remoteassist -g remoteassist /var/lib/remoteassist/autocert

# --- source copy and build ---------------------------------------------------
say "copying source to /opt/remoteassist/src"
rm -rf /opt/remoteassist/src
mkdir -p /opt/remoteassist/src
tar -C "$SRC" --exclude=.git --exclude='*.exe' -cf - . | tar -C /opt/remoteassist/src -xf -
cd /opt/remoteassist/src

say "building server"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /opt/remoteassist/bin/remoteassist.new ./server
mv -f /opt/remoteassist/bin/remoteassist.new /opt/remoteassist/bin/remoteassist

say "cross-compiling Windows agent for https://${DOMAIN}"
bash deploy/build-agent.sh "https://${DOMAIN}" /var/lib/remoteassist/agent/RemoteAssist.exe
chown remoteassist:remoteassist /var/lib/remoteassist/agent/RemoteAssist.exe
chmod 0640 /var/lib/remoteassist/agent/RemoteAssist.exe
chmod 0755 /opt/remoteassist/bin/remoteassist
# Go builds in /tmp and renames into place, which keeps the tmp_t SELinux label;
# systemd then refuses to exec the binary. Relabel to the directory defaults.
if command -v restorecon &>/dev/null; then
  restorecon -R /opt/remoteassist /var/lib/remoteassist
fi

# --- config ------------------------------------------------------------------
if [[ ! -f /etc/remoteassist/config.json ]]; then
  say "writing /etc/remoteassist/config.json from the example (add technicians!)"
  sed -e "s/support.example.com/${DOMAIN}/" -e "s/soc@example.com/${EMAIL:-admin@${DOMAIN}}/" \
      deploy/config.example.json > /etc/remoteassist/config.json
  # the example technician cannot log in until the hash is replaced
  python3 - <<'EOF' 2>/dev/null || true
import json
p='/etc/remoteassist/config.json'
c=json.load(open(p)); c['technicians']=[]; json.dump(c,open(p,'w'),indent=2)
EOF
else
  say "keeping existing /etc/remoteassist/config.json"
fi
chown root:remoteassist /etc/remoteassist/config.json
chmod 0640 /etc/remoteassist/config.json
/opt/remoteassist/bin/remoteassist -config /etc/remoteassist/config.json -check

# --- systemd + firewall -------------------------------------------------------
say "installing systemd unit"
install -m 0644 deploy/remoteassist.service /etc/systemd/system/remoteassist.service
cp -f README.md SECURITY.md /opt/remoteassist/ 2>/dev/null || true
systemctl daemon-reload
systemctl enable remoteassist >/dev/null

if command -v firewall-cmd &>/dev/null && systemctl is-active firewalld &>/dev/null; then
  say "firewalld: allowing 443/tcp only"
  firewall-cmd --permanent --add-service=https >/dev/null
  firewall-cmd --reload >/dev/null
fi

say "restarting service"
systemctl restart remoteassist
sleep 2
systemctl --no-pager --lines=5 status remoteassist || true

cat <<EOF

Done.
  * Add technicians: /opt/remoteassist/bin/remoteassist hash-password  → paste into /etc/remoteassist/config.json → systemctl restart remoteassist
  * Console:        https://${DOMAIN}/login
  * Audit log:      /var/lib/remoteassist/audit.log
  * REMEMBER: open 443/tcp in the cloud provider security group (cloud console → Subnet → Security List → Ingress) as well as firewalld,
    and remove any old 80/21115-21119 rules you no longer need.
  * The first HTTPS request triggers the Let's Encrypt certificate (TLS-ALPN-01 on 443). Watch:
      journalctl -u remoteassist -f
EOF
