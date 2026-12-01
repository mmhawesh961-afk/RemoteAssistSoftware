#!/bin/bash
# Cross-compile the Windows agent with the server URL baked in.
#
#   bash deploy/build-agent.sh https://support.example.com [output.exe]
#
# Requires Go on PATH. No cgo, no Windows SDK: the agent is pure Go + syscalls.
set -euo pipefail
URL="${1:-}"
OUT="${2:-dist/RemoteAssist.exe}"
if [[ -z "$URL" ]]; then
  echo "usage: bash deploy/build-agent.sh https://<domain> [output.exe]" >&2
  exit 1
fi
cd "$(dirname "$0")/.."
mkdir -p "$(dirname "$OUT")"
VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -H windowsgui -X main.serverURL=${URL} -X main.buildVersion=${VERSION}" \
  -o "$OUT" ./agent
echo "built $OUT for $URL ($(stat -c %s "$OUT" 2>/dev/null || stat -f %z "$OUT") bytes)"
