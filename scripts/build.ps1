$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$BinDir = Join-Path $Root "bin"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$Targets = @(
    @{ OS = "windows"; ARCH = "amd64"; Ext = ".exe" },
    @{ OS = "linux";   ARCH = "amd64"; Ext = "" },
    @{ OS = "linux";   ARCH = "arm64"; Ext = "" }
)

Write-Host "==> Building AgentPulse Server..."
Push-Location (Join-Path $Root "server")
try {
    foreach ($t in $Targets) {
        $env:CGO_ENABLED = "0"
        $env:GOOS = $t.OS
        $env:GOARCH = $t.ARCH
        $out = Join-Path $BinDir ("agentpulse-server-$($t.OS)-$($t.ARCH)$($t.Ext)")
        Write-Host "  -> $out"
        go build -trimpath -ldflags="-s -w" -o $out ./cmd/agentpulse-server
    }
} finally {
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
    }
} finally {
    Pop-Location
}

Write-Host "Done! Artifacts written to $BinDir"
