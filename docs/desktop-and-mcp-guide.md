# AgentPulse 桌面端（Tauri v2）安装、打包与三大 Agent MCP 接入指南

AgentPulse 桌面客户端基于 **Tauri v2** 构建，100% 复用 `web/dist` React 控制台（含多项目仪表盘、甘特图、看板、对话档案、个人知识库与 AI 问答），并原生集成 **Go Sidecar 本地守护进程托管**、**系统托盘常驻五态指示**、**Windows/Linux 开机自启** 与 **三大 Agent 一键 MCP 配置**。

---

## 1. 桌面端架构与核心特性

| 能力模块 | 实现位置 | 说明 |
| :--- | :--- | :--- |
| **Web UI 100% 复用** | `desktop/src-tauri/tauri.conf.json` | `frontendDist = "../../web/dist"`，开发模式连接 `http://localhost:5173` |
| **Go Sidecar 自动托管** | `desktop/src-tauri/src/sidecar.rs` | 自动查找内置 `externalBin` / 仓库 `bin/` / `PATH` 中的 `agentpulse`，隐藏控制台窗口（`CREATE_NO_WINDOW`）拉起 `agentpulse daemon`，异常退出指数退避自动重拉（2s -> 60s） |
| **五态同步指示 & 事件广播** | `sidecar.rs` -> `daemon://status` | 后台每 5 秒轮询 `agentpulse status --json`，实时计算 `synced` / `syncing` / `offline_pending` / `error` / `stopped` 五态并推送给前端与系统托盘 |
| **原生系统托盘常驻** | `desktop/src-tauri/src/tray.rs` | 关闭主窗口时自动最小化至系统托盘继续后台同步；提供打开控制台、立即同步、暂停/恢复监听、开机自启与退出菜单 |
| **跨平台开机自启** | `desktop/src-tauri/src/autostart.rs` | Windows 读写 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`；Linux 管理 `~/.config/autostart/agentpulse.desktop`（启动携带 `--minimized` 静默驻留托盘） |
| **冻结 IPC 命令** | `desktop/src-tauri/src/commands.rs` | 完整实现 `shared/contracts.ts` 中定义的 6 个 `desktop_*` Tauri Commands |

---

## 2. 跨平台打包与构建

### 2.1 仅交叉编译三平台 Go Sidecar（无需安装 Rust）

当只需准备 `desktop/src-tauri/binaries/` 下符合 Tauri `externalBin` 命名规范的 Go Sidecar 二进制（如 CI 预构建或本地校验）时，执行：

- **Windows (PowerShell)**：
  ```powershell
  $env:GOPROXY = 'https://goproxy.cn,direct'
  powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\package-desktop.ps1 -PrepareOnly
  ```
- **Linux / macOS (Bash)**：
  ```bash
  ./scripts/package-desktop.sh --prepare-only
  ```

生成产物：
- `desktop/src-tauri/binaries/agentpulse-x86_64-pc-windows-msvc.exe`
- `desktop/src-tauri/binaries/agentpulse-x86_64-unknown-linux-gnu`
- `desktop/src-tauri/binaries/agentpulse-aarch64-unknown-linux-gnu`

### 2.2 完整打包桌面端安装包（Windows `.msi` / `.exe`、Linux `.deb` / `.AppImage`）

#### 前置环境
- **Go 1.22+**（交叉编译 `agent-daemon` Sidecar）
- **Node.js 20+**（构建 `web/` 前端与调用 `@tauri-apps/cli`）
- **Rust 1.77.2+ (`cargo`)**：[https://rustup.rs/](https://rustup.rs/)
- **Windows 额外依赖**：Visual Studio Build Tools（「使用 C++ 的桌面开发」）与 Edge WebView2 Runtime（Win10/11 默认内置）
- **Linux (Debian / Ubuntu) 额外依赖**：
  ```bash
  sudo apt update && sudo apt install -y \
    libwebkit2gtk-4.1-dev build-essential curl wget file \
    libxdo-dev libssl-dev libayatana-appindicator3-dev librsvg2-dev
  ```

#### 执行全量打包
- **Windows**：
  ```powershell
  powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\package-desktop.ps1
  ```
- **Linux**：
  ```bash
  ./scripts/package-desktop.sh
  ```

安装包将输出至 `desktop/src-tauri/target/release/bundle/`。

### 2.3 桌面端开发热重载模式
```bash
# 1. 先准备本机 Sidecar 二进制
./scripts/package-desktop.sh --prepare-only   # 或 Windows 下 -PrepareOnly

# 2. 启动 Tauri v2 开发模式（会自动运行 web dev server）
cd desktop && npm install && npm run dev
```

---

## 3. 首次配置向导与系统托盘使用

1. 启动 AgentPulse 桌面端，连接你的自托管中控服务器地址（例如 `https://pulse.example.com`）并登录管理员账号。
2. 前往 **设置中心 -> 设备与本地守护进程（Desktop Sidecar）**：
   - 在服务端为当前电脑创建一个设备，复制一次性明文 `ap_dev_...` Token。
   - 将 **Server URL** 与 **Device Token** 填入桌面端本地配置表单，按需调整三大 Agent 的会话日志监听目录或自定义脱敏正则，点击 **保存并重启 Sidecar**。
   - 配置文件自动写入 `~/.agentpulse/config.json`（Linux 下自动设置 `0600` 权限保护 Token）。
3. **系统托盘操作**：
   - 点击窗口右上角关闭按钮不会终止同步，程序会隐藏到系统托盘常驻运行。
   - 右键托盘图标可实时查看同步状态（`正常` / `同步中` / `离线待补传 N 条` / `同步异常` / `已暂停监听`），并一键执行 **立即同步 (Sync Now)**、**暂停/恢复本地监听**、开关 **开机自启** 或 **退出 AgentPulse**（退出时安全终止 Sidecar 子进程）。

---

## 4. 三大 Agent 一键 MCP 接入指南

AgentPulse 桌面端可在 **设置中心 -> MCP 配置向导** 中自动解析当前机器上真实的 `agentpulse` 二进制绝对路径与 `~/.agentpulse/config.json` 路径，生成即拷即用的配置片段（等价于 `desktop_get_mcp_snippets` 命令）。

> **提示**：以下示例中的 `<BINARY_PATH>` 与 `<CONFIG_PATH>` 可直接在桌面端一键复制，也可在命令行运行 `agentpulse mcp-config` 查看。

### 4.1 Antigravity (AGY)

编辑 `~/.gemini/antigravity/mcp_config.json`（Windows 为 `%USERPROFILE%\.gemini\antigravity\mcp_config.json`），将以下配置合并至 `mcpServers`：

```json
{
  "mcpServers": {
    "agentpulse": {
      "command": "<BINARY_PATH>",
      "args": ["mcp", "--config", "<CONFIG_PATH>"]
    }
  }
}
```

### 4.2 Claude Code

**方式 A — CLI 一键注册（推荐）**：
```bash
claude mcp add agentpulse -- "<BINARY_PATH>" mcp --config "<CONFIG_PATH>"
```

**方式 B — 手动写入 `~/.claude.json` 或项目根目录 `.mcp.json`**：
```json
{
  "mcpServers": {
    "agentpulse": {
      "command": "<BINARY_PATH>",
      "args": ["mcp", "--config", "<CONFIG_PATH>"]
    }
  }
}
```

### 4.3 Codex CLI

编辑 `~/.codex/config.toml`（Windows 下路径中的反斜杠须使用双反斜杠 `\\`，桌面端生成的代码已自动转义）：

```toml
[mcp_servers.agentpulse]
command = "<TOML_ESCAPED_BINARY_PATH>"
args = ["mcp", "--config", "<TOML_ESCAPED_CONFIG_PATH>"]
```

### 4.4 接入后可用的统一 MCP 工具

成功连接后，AGY / Claude Code / Codex 均可在对话中直接调用以下 6 个本地 `stdio` 工具（零额外 LLM 费用，断网时自动写入本地 SQLite Outbox 队列并由 Sidecar 补传）：

| MCP Tool | 典型用法 |
| :--- | :--- |
| `get_project_brief` | 切换设备开工前拉取当前 Git 仓库的活跃里程碑、进行中/阻塞任务与最近 3 条跨设备 Handoff |
| `list_tasks` | 按项目/状态/里程碑查询待办与阻塞项 |
| `update_task_progress` | 推进开发时实时更新任务状态与进度百分比 |
| `create_task` | 记录新发现的子任务或技术债 |
| `create_handoff` | 结束本机阶段工作时提交结构化跨设备交接摘要（自动附带设备名、Git 分支与 HEAD Commit） |
| `search_history` | 跨设备检索所有历史 Agent 对话与过往 Handoff 记录 |

---

## 5. 常见问题排查

- **托盘显示「离线待补传 N 条」**：本机网络暂时无法访问中控服务器，所有对话日志与 MCP 交接已安全保存在 `~/.agentpulse/local.db` Outbox 表中。网络恢复后 Sidecar 会自动按指数退避补传，也可在托盘点击 **立即同步 (Sync Now)** 触发 `agentpulse sync --force` 立即重试。
- **Linux 系统托盘图标不显示**：GNOME 桌面需安装 `gnome-shell-extension-appindicator` 并启用 `AppIndicator and KStatusNotifierItem Support`，且系统已安装 `libayatana-appindicator3-1`。
- **桌面端校验自检**：运行 `node .\scripts\verify-desktop.mjs` 可一键校验 Tauri v2 配置、IPC 契约对齐、Rust 源码完整性、图标二进制头与三平台 Go Sidecar 产物。
