param(
    [switch]$PrepareOnly
)

$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$DaemonDir = Join-Path $Root "agent-daemon"
$WebDir = Join-Path $Root "web"
$DesktopDir = Join-Path $Root "desktop"
$BinariesDir = Join-Path $DesktopDir "src-tauri\binaries"

New-Item -ItemType Directory -Force -Path $BinariesDir | Out-Null

$GoCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $GoCmd) {
    throw "Go toolchain not found in PATH. Install Go 1.22+ from https://go.dev/dl/ and retry."
}

$Targets = @(
    @{ OS = "windows"; ARCH = "amd64"; Triple = "x86_64-pc-windows-msvc"; Ext = ".exe" },
    @{ OS = "linux";   ARCH = "amd64"; Triple = "x86_64-unknown-linux-gnu"; Ext = "" },
    @{ OS = "linux";   ARCH = "arm64"; Triple = "aarch64-unknown-linux-gnu"; Ext = "" }
)

Write-Host "==> Cross-compiling AgentPulse Go Sidecar binaries into $BinariesDir..."
Push-Location $DaemonDir
try {
    foreach ($t in $Targets) {
        $env:CGO_ENABLED = "0"
        $env:GOOS = $t.OS
        $env:GOARCH = $t.ARCH
        $outFile = Join-Path $BinariesDir ("agentpulse-$($t.Triple)$($t.Ext)")
        Write-Host "  -> [$($t.OS)/$($t.ARCH)] $outFile"
        go build -trimpath -ldflags="-s -w" -o $outFile ./cmd/agentpulse
        if ($LASTEXITCODE -ne 0) {
            throw "go build failed for $($t.OS)/$($t.ARCH) (exit code $LASTEXITCODE)"
        }
        $sizeMB = [Math]::Round((Get-Item $outFile).Length / 1MB, 2)
        Write-Host "     OK ($sizeMB MB)"
    }
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

if ($PrepareOnly) {
    Write-Host "==> PrepareOnly complete: all 3 Tauri Sidecar binaries are ready."
    exit 0
}

$WebPkg = Join-Path $WebDir "package.json"
if (Test-Path $WebPkg) {
    Write-Host "==> Building AgentPulse Web Console (web/dist)..."
    Push-Location $WebDir
    try {
        if (-not (Test-Path (Join-Path $WebDir "node_modules"))) {
            npm.cmd install --no-audit --no-fund
            if ($LASTEXITCODE -ne 0) { throw "web npm install failed with exit code $LASTEXITCODE" }
        }
        npm.cmd run build
        if ($LASTEXITCODE -ne 0) { throw "web npm run build failed with exit code $LASTEXITCODE" }
    } finally {
        Pop-Location
    }
} else {
    Write-Warning "web/package.json not found; skipping web build (make sure web/dist exists before tauri build)."
}

$CargoCmd = Get-Command cargo -ErrorAction SilentlyContinue
if (-not $CargoCmd) {
    Write-Host ""
    Write-Host "ERROR: Rust toolchain (cargo) is not installed on this machine." -ForegroundColor Red
    Write-Host "Sidecar Go binaries have already been compiled into: $BinariesDir" -ForegroundColor Yellow
    Write-Host "To build native Tauri v2 installers (.msi / .exe), install:" -ForegroundColor Yellow
    Write-Host "  1. Rustup (MSVC toolchain): https://rustup.rs/"
    Write-Host "  2. Visual Studio Build Tools (Desktop development with C++)"
    Write-Host "  3. Re-run: powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\package-desktop.ps1"
    Write-Host "Or run with -PrepareOnly to only prepare Go Sidecar binaries."
    exit 1
}

Write-Host "==> Packaging Tauri v2 Desktop Client..."
Push-Location $DesktopDir
try {
    if (-not (Test-Path (Join-Path $DesktopDir "node_modules"))) {
        npm.cmd install --no-audit --no-fund
        if ($LASTEXITCODE -ne 0) { throw "desktop npm install failed with exit code $LASTEXITCODE" }
    }
    npx.cmd tauri build
    if ($LASTEXITCODE -ne 0) { throw "npx tauri build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

Write-Host "==> Desktop packaging complete! Check desktop/src-tauri/target/release/bundle/"
