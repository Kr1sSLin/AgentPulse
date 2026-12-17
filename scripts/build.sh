#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${ROOT_DIR}/bin"
mkdir -p "${BIN_DIR}"

TARGETS=(
  "linux amd64 "
  "linux arm64 "
  "windows amd64 .exe"
)

echo "==> Building AgentPulse Server..."
(
  cd "${ROOT_DIR}/server"
  for entry in "${TARGETS[@]}"; do
    read -r OS ARCH EXT <<< "${entry}"
    OUT="${BIN_DIR}/agentpulse-server-${OS}-${ARCH}${EXT}"
    echo "  -> ${OUT}"
    CGO_ENABLED=0 GOOS="${OS}" GOARCH="${ARCH}" go build -trimpath -ldflags="-s -w" -o "${OUT}" ./cmd/agentpulse-server
  done
)

echo "==> Building AgentPulse Daemon & MCP..."
(
  cd "${ROOT_DIR}/agent-daemon"
  for entry in "${TARGETS[@]}"; do
    read -r OS ARCH EXT <<< "${entry}"
    OUT="${BIN_DIR}/agentpulse-${OS}-${ARCH}${EXT}"
    echo "  -> ${OUT}"
    CGO_ENABLED=0 GOOS="${OS}" GOARCH="${ARCH}" go build -trimpath -ldflags="-s -w" -o "${OUT}" ./cmd/agentpulse
  done
)

echo "Done! Artifacts written to ${BIN_DIR}"
