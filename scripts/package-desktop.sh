#!/usr/bin/env bash
set -euo pipefail

PREPARE_ONLY=false

while [[ $# -gt 0 ]]; do
  case "$1" in
    --prepare-only)
      PREPARE_ONLY=true
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: ./scripts/package-desktop.sh [--prepare-only]

Options:
  --prepare-only  Cross-compile the 3 Go Sidecar binaries into desktop/src-tauri/binaries/
                  and exit without running Tauri/Cargo bundling.
EOF
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DAEMON_DIR="${ROOT_DIR}/agent-daemon"
WEB_DIR="${ROOT_DIR}/web"
DESKTOP_DIR="${ROOT_DIR}/desktop"
BINARIES_DIR="${DESKTOP_DIR}/src-tauri/binaries"

mkdir -p "${BINARIES_DIR}"

if ! command -v go >/dev/null 2>&1; then
  echo "ERROR: Go toolchain not found in PATH. Install Go 1.22+ from https://go.dev/dl/" >&2
  exit 1
fi

TARGETS=(
  "windows amd64 x86_64-pc-windows-msvc .exe"
  "linux amd64 x86_64-unknown-linux-gnu "
  "linux arm64 aarch64-unknown-linux-gnu "
)

echo "==> Cross-compiling AgentPulse Go Sidecar binaries into ${BINARIES_DIR}..."
(
  cd "${DAEMON_DIR}"
  for entry in "${TARGETS[@]}"; do
    read -r OS ARCH TRIPLE EXT <<< "${entry}"
    OUT="${BINARIES_DIR}/agentpulse-${TRIPLE}${EXT}"
    echo "  -> [${OS}/${ARCH}] ${OUT}"
    CGO_ENABLED=0 GOOS="${OS}" GOARCH="${ARCH}" go build -trimpath -ldflags="-s -w" -o "${OUT}" ./cmd/agentpulse
    if [[ "${OS}" == "linux" ]]; then
      chmod +x "${OUT}"
    fi
  done
)

if [[ "${PREPARE_ONLY}" == "true" ]]; then
  echo "==> --prepare-only complete: all 3 Tauri Sidecar binaries are ready."
  exit 0
fi

if [[ -f "${WEB_DIR}/package.json" ]]; then
  echo "==> Building AgentPulse Web Console (web/dist)..."
  (
    cd "${WEB_DIR}"
    if [[ ! -d "node_modules" ]]; then
      npm install --no-audit --no-fund
    fi
    npm run build
  )
else
  echo "WARNING: web/package.json not found; skipping web build." >&2
fi

if ! command -v cargo >/dev/null 2>&1; then
  cat >&2 <<EOF

ERROR: Rust toolchain (cargo) is not installed on this machine.
Sidecar Go binaries have already been compiled into: ${BINARIES_DIR}

To build native Linux Tauri v2 packages (.deb / .AppImage), install:
  1. Rustup: curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh
  2. Linux system libraries (Debian/Ubuntu):
     sudo apt update && sudo apt install -y \\
       libwebkit2gtk-4.1-dev build-essential curl wget file \\
       libxdo-dev libssl-dev libayatana-appindicator3-dev librsvg2-dev
  3. Re-run: ./scripts/package-desktop.sh

Or run with --prepare-only to only prepare Go Sidecar binaries.
EOF
  exit 1
fi

echo "==> Packaging Tauri v2 Desktop Client..."
(
  cd "${DESKTOP_DIR}"
  if [[ ! -d "node_modules" ]]; then
    npm install --no-audit --no-fund
  fi
  npx tauri build
)

echo "==> Desktop packaging complete! Check desktop/src-tauri/target/release/bundle/"
