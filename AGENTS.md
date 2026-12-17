# AgentPulse 多智能体协同架构与工程规范 (AGENTS.md)

本文件定义 `AgentPulse` Monorepo 的模块边界、**冻结公共契约（Frozen Contracts）**、SQLite 并发铁律，以及各子工程的局部与全局真实验证命令。

---

## 一、仓库目录与职责边界

```text
AgentPulse/
├── AGENTS.md               # 工作区架构、契约边界与验证门禁规范（主代理维护）
├── prd_and_architecture.md # 单一事实来源 PRD & Architecture（P1-P5）
├── shared/                 # 跨端冻结协议与共享类型契约（阶段二只读）
│   ├── api_contracts.md    # REST / SSE / Tauri IPC / Webhook 权威协议规格
│   └── contracts.ts        # Web / Tauri Desktop / 校验脚本共用的 TypeScript 契约类型
├── server/                 # Go 自托管中控服务端（Go + SQLite WAL/FTS5 + 内置向量 RRF + 内嵌 Web SPA）
│   ├── cmd/agentpulse-server/
│   └── internal/
│       ├── model/          # 全局领域模型与协议 DTO（冻结契约）
│       ├── contracts/      # 跨子域 Go 接口定义与统一 HTTP 响应辅助函数（冻结契约）
│       ├── auth/           # Argon2id / JWT / Device Token / AES-256-GCM SecretBox（冻结契约）
│       ├── store/          # SQLite WAL/FTS5 Schema 迁移、核心存储与事件钩子（冻结契约）
│       ├── sse/            # 实时 SSE 事件总线（冻结契约）
│       ├── webdist/        # go:embed Web 前端静态产物托管与 SPA 路由回退（冻结契约）
│       ├── api/            # 顶层 HTTP 路由装配与系统管理端点（冻结契约）
│       ├── llm/            # Phase 3: BYOK 多模型接入中心（OpenAI兼容/Anthropic/Gemini/Ollama + 槽位 + 兜底摘要）
│       ├── kb/             # Phase 3: 个人知识库（4 类接入管道 + FTS5/内存 Float32 向量 RRF 混合检索 + SSE 问答）
│       └── notify/         # Phase 5: 多渠道 Webhook 通知引擎（ntfy / 飞书 / 钉钉 / Telegram / Generic HMAC）
├── agent-daemon/           # Phase 1: 本地 Go 守护进程 + 脱敏器 + 离线 Outbox + 统一 stdio MCP Server
├── web/                    # Phase 2 & 3: React + TypeScript + Vite + Tailwind CSS + TanStack Query 控制台
├── desktop/                # Phase 4: Tauri v2 桌面端（系统托盘、Go Sidecar 托管、开机自启、一键 MCP 配置向导）
├── mobile/                 # Phase 5: Flutter Android 客户端（Material 3、4 Tab + 3秒 FAB、离线缓存、无 FCM WorkManager 通知）
├── deploy/                 # Dockerfile（多阶段构建 Web + Go 单容器）、docker-compose.yml、Caddyfile
├── scripts/                # 跨平台构建、桌面端 Sidecar 打包与跨端契约静态校验脚本
└── docs/                   # 桌面端、MCP 接入与自托管运维指南
```

---

## 二、公共契约权威路径（阶段二所有编码子代理严禁修改）

以下文件在阶段一由主代理（Coordinator）统一冻结，阶段二期间任何编码子代理（Worker）**严禁修改**：

1. `AGENTS.md`、`prd_and_architecture.md`
2. `shared/api_contracts.md`、`shared/contracts.ts`
3. `server/go.mod`、`server/go.sum`
4. `server/cmd/agentpulse-server/main.go`
5. `server/internal/model/models.go`
6. `server/internal/contracts/contracts.go`
7. `server/internal/auth/*`
8. `server/internal/store/*`
9. `server/internal/sse/*`
10. `server/internal/webdist/*`
11. `server/internal/api/*`
12. `agent-daemon/**`
13. `deploy/*`、`scripts/build.ps1`、`scripts/build.sh`

若子代理在编码中发现契约字段缺失或签名冲突，**必须立即暂停**并在 `swarm` 看板 `@coordinator` 报告 `BLOCKED` 与具体契约变更诉求，严禁越界私改。

---

## 三、核心技术铁律

1. **SQLite 单连接池防死锁铁律**：
   `store.Store` 显式设置了 `db.SetMaxOpenConns(1)` 以彻底避免 `SQLITE_BUSY` 写锁冲突。因此，任何使用 `db.QueryContext` 返回 `*sql.Rows` 的代码，**必须先将全部行扫描到内存切片并立即调用 `rows.Close()`**，随后才允许发起新的 `db.Query*`、`db.Exec*` 或 `db.BeginTx`，严禁在 `for rows.Next()` 循环体内嵌套访问 `db`！
2. **零外部运行时与纯 Go 编译（`CGO_ENABLED=0`）**：
   服务端与本地守护进程均采用纯 Go（`modernc.org/sqlite`）编译，PDF 文本提取、网页剪藏清洗、Float32 余弦相似度检索与 Webhook 签名必须使用纯 Go 标准库实现，不依赖外部二进制或 CGO。
3. **安全与隐私红线**：
   - 所有自接入 LLM Provider API Key 与 Webhook Secret 必须通过 `auth.SecretBox`（AES-256-GCM）加密存储，REST 响应仅返回脱敏掩码（`api_key_masked` / `secret_masked`）。
   - 测试用例必须全部使用本地 `httptest.Server`、内存/临时目录 SQLite 与合成测试数据，**严禁**在自动化测试中请求真实付费大模型或外部公网服务。

---

## 四、局部自检与全局验收命令

### 1. 子工程局部自检命令
- **Go 服务端 — LLM & Webhook 模块**：
  ```powershell
  $env:GOPROXY = 'https://goproxy.cn,direct'
  Push-Location server; try { go test ./internal/llm/... ./internal/notify/... -count=1 } finally { Pop-Location }
  ```
- **Go 服务端 — 知识库与混合 RAG 模块**：
  ```powershell
  $env:GOPROXY = 'https://goproxy.cn,direct'
  Push-Location server; try { go test ./internal/kb/... -count=1 } finally { Pop-Location }
  ```
- **Web 控制台（React + TypeScript + Vitest + Vite Build）**：
  ```powershell
  Push-Location web; try {
    npm.cmd run typecheck
    if ($LASTEXITCODE -eq 0) { npm.cmd test }
    if ($LASTEXITCODE -eq 0) { npm.cmd run build }
  } finally { Pop-Location }
  ```
- **Tauri v2 桌面端（Sidecar 预构建 + Rust/Tauri 契约与静态完整性门禁）**：
  ```powershell
  powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\package-desktop.ps1 -PrepareOnly
  node .\scripts\verify-desktop.mjs
  ```
- **Flutter Android 移动端（Dart 语法/结构完整性 + 跨端 API 契约一致性门禁）**：
  ```powershell
  node .\scripts\verify-mobile.mjs
  ```

### 2. 仓库级全局验收门禁（主代理阶段三必跑）
```powershell
git diff --check
$env:GOPROXY = 'https://goproxy.cn,direct'
Push-Location agent-daemon; try { go vet ./...; if ($LASTEXITCODE -eq 0) { go test ./... -count=1 } } finally { Pop-Location }
Push-Location web; try { npm.cmd run typecheck; if ($LASTEXITCODE -eq 0) { npm.cmd test }; if ($LASTEXITCODE -eq 0) { npm.cmd run build } } finally { Pop-Location }
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\build.ps1
Push-Location server; try { go vet ./...; if ($LASTEXITCODE -eq 0) { go test ./... -count=1 } } finally { Pop-Location }
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\package-desktop.ps1 -PrepareOnly
node .\scripts\verify-desktop.mjs
node .\scripts\verify-mobile.mjs
```
