$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$BinDir = Join-Path $Root "bin"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$WebDir = Join-Path $Root "web"
$WebPkg = Join-Path $WebDir "package.json"
$EmbedDist = Join-Path $Root "server\internal\webdist\dist"

if (Test-Path $WebPkg) {
    Write-Host "==> Building AgentPulse Web Console (React + TypeScript)..."
    Push-Location $WebDir
    try {
        if (-not (Test-Path (Join-Path $WebDir "node_modules"))) {
            npm.cmd install --no-audit --no-fund
            if ($LASTEXITCODE -ne 0) { throw "npm install failed with exit code $LASTEXITCODE" }
        }
        npm.cmd run build
        if ($LASTEXITCODE -ne 0) { throw "npm run build failed with exit code $LASTEXITCODE" }
    } finally {
        Pop-Location
    }

    Write-Host "==> Syncing web/dist into server/internal/webdist/dist..."
    if (Test-Path $EmbedDist) {
        Remove-Item -Recurse -Force $EmbedDist
    }
    New-Item -ItemType Directory -Force -Path $EmbedDist | Out-Null
    Copy-Item -Recurse -Force (Join-Path $WebDir "dist\*") $EmbedDist
}

$Targets = @(
    @{ OS = "windows"; ARCH = "amd64"; Ext = ".exe" },
    @{ OS = "linux";   ARCH = "amd64"; Ext = "" },
    @{ OS = "linux";   ARCH = "arm64"; Ext = "" }
)

Write-Host "==> Building AgentPulse Server (with embedded Web Console)..."
Push-Location (Join-Path $Root "server")
try {
    foreach ($t in $Targets) {
        $env:CGO_ENABLED = "0"
        $env:GOOS = $t.OS
        $env:GOARCH = $t.ARCH
        $out = Join-Path $BinDir ("agentpulse-server-$($t.OS)-$($t.ARCH)$($t.Ext)")
        Write-Host "  -> $out"
        go build -trimpath -ldflags="-s -w" -o $out ./cmd/agentpulse-server
        if ($LASTEXITCODE -ne 0) { throw "go build server failed for $($t.OS)/$($t.ARCH)" }
    }
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

Write-Host "==> Building AgentPulse Daemon & MCP..."
Push-Location (Join-Path $Root "agent-daemon")
try {
    foreach ($t in $Targets) {
        $env:CGO_ENABLED = "0"
        $env:GOOS = $t.OS
        $env:GOARCH = $t.ARCH
        $out = Join-Path $BinDir ("agentpulse-$($t.OS)-$($t.ARCH)$($t.Ext)")
        Write-Host "  -> $out"
        go build -trimpath -ldflags="-s -w" -o $out ./cmd/agentpulse
        if ($LASTEXITCODE -ne 0) { throw "go build daemon failed for $($t.OS)/$($t.ARCH)" }
    }
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

Write-Host "Done! Artifacts written to $BinDir"
