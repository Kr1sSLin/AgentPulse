# AgentPulse Desktop (Tauri v2)

Cross-platform Linux & Windows desktop shell for AgentPulse, reusing `../web/dist` and bundling the Go `agentpulse` Sidecar (`agent-daemon`).

See [docs/desktop-and-mcp-guide.md](../docs/desktop-and-mcp-guide.md) for complete build, packaging, system tray, and MCP setup instructions.

## Quick Commands

```powershell
# 1. Cross-compile Go Sidecar binaries (Windows/Linux amd64 + Linux arm64)
powershell -NoProfile -ExecutionPolicy Bypass -File ..\scripts\package-desktop.ps1 -PrepareOnly

# 2. Verify desktop manifests, Rust IPC contracts, binary icons, and Sidecar executables
node ..\scripts\verify-desktop.mjs

# 3. Build full native desktop installer (requires Rust/Cargo + Node.js)
powershell -NoProfile -ExecutionPolicy Bypass -File ..\scripts\package-desktop.ps1
```
