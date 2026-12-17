# AgentPulse 跨端权威接口与协议契约 (Phase 1 – Phase 5)

本文档为 `server/`、`web/`、`desktop/`（Tauri v2）与 `mobile/`（Flutter Android）之间的**冻结接口契约（Frozen Wire Contract）**。所有 JSON 字段统一使用 `snake_case`，时间戳统一为 UTC `RFC3339`（如 `2026-12-17T04:30:00Z`），日期字段统一为 `YYYY-MM-DD`。

---

## 1. 通用约定与鉴权

### 1.1 标准错误包裹 (`model.ErrorEnvelope`)
所有非 2xx 响应均返回：
```json
{
  "error": {
    "code": "INVALID_ARGUMENT | NOT_FOUND | CONFLICT | VERSION_CONFLICT | ALREADY_INITIALIZED | UNAUTHORIZED | FORBIDDEN | LLM_NOT_CONFIGURED | UPSTREAM_ERROR | INTERNAL_ERROR",
    "message": "human-readable message"
  }
}
```

### 1.2 认证头
- **Admin JWT**：`Authorization: Bearer <access_token>`（SSE 流端点额外支持 `?token=<access_token>` 查询参数）。
- **Device Token**：`Authorization: Bearer ap_dev_<64-hex>`（供本地 Go Daemon & MCP Server 使用）。

---

## 2. Phase 1 & Phase 2 核心调度、同步与对话档案接口

### 2.1 健康检查与管理员认证
- `GET /healthz` -> `200 {"status": "ok", "server_time": "..."}`
- `GET /api/v1/auth/status` -> `200 {"initialized": true|false}`
- `POST /api/v1/auth/setup` (`{"username": "admin", "password": "..."}`) -> `201 {"access_token", "refresh_token", "expires_at", "user"}`
- `POST /api/v1/auth/login` (`{"username", "password"}`) -> `200 {"access_token", "refresh_token", "expires_at", "user"}`
- `POST /api/v1/auth/refresh` (`{"refresh_token"}`) -> `200 {"access_token", "refresh_token", "expires_at", "user"}`
- `POST /api/v1/auth/logout` (`{"refresh_token"}`) -> `200 {"status": "logged_out"}`

### 2.2 设备与目录映射
- `GET /api/v1/devices` -> `200 {"devices": [Device]}`
- `POST /api/v1/devices` (`{"name", "os", "hostname"}`) -> `201 {"device": Device, "token": "ap_dev_..."}`（明文 `token` 仅首次返回）
- `POST /api/v1/devices/{id}/revoke` -> `200 {"device": Device}`
- `DELETE /api/v1/devices/{id}` -> `200 {"deleted": true, "id": "..."}`

### 2.3 项目、里程碑、任务与交接快照
- `GET /api/v1/projects?status=&git_fingerprint=` -> `200 {"projects": [Project]}`
- `POST /api/v1/projects` (`{"name", "description", "git_fingerprint", "status", "color"}`) -> `201 {"project": Project}`
- `PATCH /api/v1/projects/{id}` -> `200 {"project": Project}`
- `DELETE /api/v1/projects/{id}` -> `200 {"deleted": true, "id": "..."}`
- `GET /api/v1/projects/{id}/bindings` -> `200 {"bindings": [ProjectBinding]}`
- `POST /api/v1/projects/{id}/bindings` (`{"device_id", "local_path", "git_fingerprint"}`) -> `201 {"binding": ProjectBinding}`
- `DELETE /api/v1/projects/{id}/bindings/{bindingId}` -> `200 {"deleted": true, "id": "..."}`
- `GET /api/v1/milestones?project_id=&status=` -> `200 {"milestones": [Milestone]}`
- `POST /api/v1/milestones` (`{"project_id", "title", "description", "status", "start_date", "due_date", "progress_pct", "sort_order"}`) -> `201 {"milestone": Milestone}`
- `PATCH /api/v1/milestones/{id}` -> `200 {"milestone": Milestone}`
- `DELETE /api/v1/milestones/{id}` -> `200 {"deleted": true, "id": "..."}`
- `GET /api/v1/tasks?project_id=&milestone_id=&status=&priority=&target_device_id=` -> `200 {"tasks": [Task]}`
- `POST /api/v1/tasks` (`{"project_id", "milestone_id", "title", "description", "status", "priority", "progress_pct", "target_device_id", "start_date", "due_date", "note"}`) -> `201 {"task": Task}`
- `PATCH /api/v1/tasks/{id}`（支持可选 `"expected_version"` 乐观锁校验，冲突返回 `409 VERSION_CONFLICT`）-> `200 {"task": Task}`
- `DELETE /api/v1/tasks/{id}` -> `200 {"deleted": true, "id": "..."}`
- `GET /api/v1/handoffs?project_id=&device_id=&agent_type=&limit=` -> `200 {"handoffs": [HandoffSnapshot]}`
- `POST /api/v1/handoffs` -> `201|200 {"handoff": HandoffSnapshot}`

### 2.4 对话档案、全局检索、仪表盘、时间线与实时事件
- `GET /api/v1/sessions?project_id=&device_id=&agent_type=&limit=&offset=` -> `200 {"sessions": [AgentSession]}`
- `GET /api/v1/sessions/{id}` -> `200 {"session": AgentSession, "raw_files": ["transcript.jsonl"]}`
- `GET /api/v1/sessions/{id}/messages?after_seq=0&limit=200` -> `200 {"messages": [SessionMessage]}`
- `GET /api/v1/sessions/{id}/raw?format=raw|zst&filename=` -> 文件流下载
- `GET /api/v1/search?q=...&project_id=&agent_type=&device_id=&limit=20` -> `200 {"query", "session_hits": [SessionSearchHit], "handoff_hits": [HandoffSearchHit], "kb_hits": [KBSearchHit]}`
- `GET /api/v1/dashboard/overview` -> `200 DashboardOverviewResponse`
- `GET /api/v1/timeline?project_id=&limit=50` -> `200 TimelineResponse`
- `GET /api/v1/notifications?since_id=&unread_only=true|false&limit=50` -> `200 {"notifications": [NotificationEvent], "unread_count": 0}`
- `POST /api/v1/notifications/read` (`{"ids": [...], "mark_all": false}`) -> `200 {"updated": N}`
- `GET /api/v1/events/stream?token=<jwt>` -> 标准 SSE 流（事件含 `connected`, `device.heartbeat`, `tasks.synced`, `handoffs.synced`, `sessions.synced`, `project.*`, `milestone.*`, `task.*`, `handoff.created`, `kb.*`, `notification.created`）

---

## 3. Phase 3 个人知识库与 BYOK 多模型中心接口

### 3.1 多模型接入中心 (`/api/v1/llm/*`, Admin JWT)
- `GET /api/v1/llm/providers` -> `200 {"providers": [LLMProvider]}`
- `POST /api/v1/llm/providers`
  - 请求：`{"name", "protocol": "openai_compat|anthropic|gemini|ollama", "base_url", "api_key", "default_model", "custom_headers": {}, "enabled": true}`
  - 响应：`201 {"provider": LLMProvider}`（密钥以 AES-256-GCM 落库，响应仅含 `api_key_masked` 与 `has_api_key`）
- `PATCH /api/v1/llm/providers/{id}`
  - 请求：同上各字段均可选指针；`api_key` 省略或 `null` 表示保留原密钥，空字符串 `""` 表示清空密钥，非空字符串表示更新加密密钥。
  - 响应：`200 {"provider": LLMProvider}`
- `DELETE /api/v1/llm/providers/{id}` -> `200 {"deleted": true, "id": "..."}`
- `POST /api/v1/llm/providers/{id}/test`
  - 请求（可选 body）：`{"model_id": "...", "mode": "chat|embedding"}`
  - 响应：`200 {"ok": true|false, "latency_ms": 123, "model_id": "...", "reply": "...", "dimensions": 0, "error": "..."}`
- `GET /api/v1/llm/slots` -> `200 LLMSlotsConfig`
  ```json
  {
    "slots": [
      {"slot": "qa", "provider_id": "...", "model_id": "gpt-4o-mini", "dimensions": 0, "updated_at": "..."},
      {"slot": "summary", "provider_id": "...", "model_id": "deepseek-chat", "dimensions": 0, "updated_at": "..."},
      {"slot": "embedding", "provider_id": "...", "model_id": "bge-m3", "dimensions": 1024, "updated_at": "..."}
    ],
    "fallback_summary_enabled": false,
    "fallback_silence_threshold_sec": 1800
  }
  ```
- `PUT /api/v1/llm/slots`
  - 请求：`{"slots": [{"slot": "qa|summary|embedding", "provider_id": "...", "model_id": "...", "dimensions": 0}], "fallback_summary_enabled": false, "fallback_silence_threshold_sec": 1800}`（当某个 slot 的 `provider_id` 为空时解绑该槽位）
  - 响应：`200 LLMSlotsConfig`
- `GET /api/v1/llm/usage?days=30` -> `200 LLMUsageSummary`

### 3.2 知识库文档管理、四类接入管道与索引重建 (`/api/v1/kb/*`, Admin JWT)
- `GET /api/v1/kb/documents?project_id=&source_type=&tag=&q=&limit=50&offset=0` -> `200 {"documents": [KBDocument]}`
- `GET /api/v1/kb/documents/{id}` -> `200 {"document": KBDocument, "chunks": [KBChunk]}`
- `POST /api/v1/kb/documents`
  - 请求：`{"project_id": "", "title": "...", "source_type": "note|markdown", "source_ref": "", "content_md": "...", "tags": ["go", "sqlite"]}`
  - 响应：`201 {"document": KBDocument}`
- `PATCH /api/v1/kb/documents/{id}`
  - 请求：`{"project_id"?, "title"?, "content_md"?, "tags"?, "source_ref"?}`
  - 响应：`200 {"document": KBDocument}`
- `DELETE /api/v1/kb/documents/{id}` -> `200 {"deleted": true, "id": "..."}`
- `POST /api/v1/kb/import/file` (`multipart/form-data`)
  - 表单字段：`file`（支持 `.md`, `.markdown`, `.txt`, `.log`, `.pdf`）、可选 `project_id`、`title`、`tags`（逗号分隔或 JSON 数组字符串）
  - 响应：`201 {"document": KBDocument}`
- `POST /api/v1/kb/import/url`
  - 请求：`{"url": "https://...", "project_id": "", "title": "", "tags": []}`
  - 响应：`201 {"document": KBDocument}`（`source_type = "webclip"`, `source_ref = url`）
- `POST /api/v1/kb/promote`
  - 请求：`{"session_id": "", "handoff_id": "", "project_id": "", "title": "", "content_md": "", "tags": [], "use_llm_distill": false}`（`session_id` 与 `handoff_id` 至少提供一个）
  - 响应：`201 {"document": KBDocument}`（`source_type = "curated"`, `source_ref = "session:<id>" | "handoff:<id>"`）
- `GET /api/v1/kb/reindex` -> `200 KBReindexStatus`
- `POST /api/v1/kb/reindex` -> `202 KBReindexStatus`（异步触发全量 FTS5 + 向量索引重建/补全）

### 3.3 知识库多轮问答与 SSE 引用溯源流 (`/api/v1/kb/threads*`, `/api/v1/kb/ask`, Admin JWT)
- `GET /api/v1/kb/threads?project_id=&limit=50` -> `200 {"threads": [KBQAThread]}`
- `GET /api/v1/kb/threads/{id}/messages` -> `200 {"thread": KBQAThread, "messages": [KBQAMessage]}`
- `DELETE /api/v1/kb/threads/{id}` -> `200 {"deleted": true, "id": "..."}`
- `POST /api/v1/kb/ask`（`Content-Type: application/json`，响应 `Content-Type: text/event-stream`）
  - 请求：`{"query": "...", "thread_id": "", "scope": "all|kb_only|sessions_only", "project_id": "", "tags": [], "top_k": 8}`
  - 若 `qa` 模型槽位未配置，直接返回 HTTP `400` 标准 `ErrorEnvelope` (`code: "LLM_NOT_CONFIGURED"`)；配置就绪时返回 HTTP `200 text/event-stream`，按顺序推送以下 SSE 帧：
    1. `event: meta` -> `data: {"thread_id": "...", "user_message_id": "..."}`
    2. `event: citations` -> `data: {"citations": [KBCitation]}`（编号 `index` 从 `1` 递增，对应回答中的 `[1]`, `[2]`）
    3. `event: delta` -> `data: {"delta": "..."}`（零个或多个流式文本分片）
    4. `event: done` -> `data: {"thread_id": "...", "assistant_message_id": "...", "model_id": "...", "prompt_tokens": 0, "completion_tokens": 0}`
    5. （流式期间异常时）`event: error` -> `data: {"code": "UPSTREAM_ERROR", "message": "..."}`

---

## 4. Phase 4 Tauri v2 桌面端 IPC 契约 (`desktop/` <-> `web/`)

当 Web 前端运行于 Tauri v2 WebView（检测到 `window.__TAURI_INTERNALS__`）时，通过 `@tauri-apps/api/core` `invoke`（或统一 `window.__TAURI_INTERNALS__.invoke` 轻量封装）调用以下冻结 Rust 命令：

| Tauri Command | 参数 | 返回类型 | 说明 |
| :--- | :--- | :--- | :--- |
| `desktop_get_daemon_status` | `{}` | `DaemonRuntimeStatus` | 返回本地 Sidecar 运行态、同步状态枚举（`synced`/`syncing`/`offline_pending`/`error`/`stopped`）、待补传 Outbox 数、自启状态 |
| `desktop_load_local_config` | `{}` | `LocalDaemonConfig` | 读取本机 `~/.agentpulse/config.json`（若不存在返回当前 OS 默认模板） |
| `desktop_save_local_config` | `{ config: LocalDaemonConfig, restartDaemon?: boolean }` | `DaemonRuntimeStatus` | 保存本机 Daemon 配置（Server URL、Device Token、三大 Agent 监听路径、脱敏规则）并按需热重启 Sidecar |
| `desktop_control_daemon` | `{ action: "start" \| "stop" \| "restart" \| "sync_now" }` | `DaemonRuntimeStatus` | 控制本地 Go Daemon Sidecar 或立即触发一次 `agentpulse sync --force` |
| `desktop_get_mcp_snippets` | `{}` | `MCPSnippets` | 基于当前解析出的 Sidecar 绝对路径与配置路径，生成 Antigravity / Claude Code / Codex CLI 一键复制配置 |
| `desktop_set_autostart` | `{ enabled: boolean }` | `{ enabled: boolean }` | 切换 Windows 注册表 `HKCU\...\Run` 或 Linux `~/.config/autostart/agentpulse.desktop` 开机自启 |
| `desktop_pick_directory` | `{ title?: string }` | `PickDirectoryResult` | 打开 OS 原生文件夹选择器并返回选中目录的本地绝对路径（取消时 `path: null`） |
| `desktop_inspect_git_repo` | `{ path: string }` | `LocalGitRepoInfo` | 调用本地 Go Sidecar 检测指定目录的 Git 仓库信息、Remote URL 与规范化指纹（无 remote 时自动回退 `root:<sha>`） |
| `desktop_scan_git_repos` | `{ rootPath: string, maxDepth?: number }` | `LocalGitRepoInfo[]` | 扫描指定代码根目录下的本地 Git 仓库并批量返回自动识别出的规范化指纹与分支信息 |

---

## 5. Phase 5 Webhook 通知生态、系统设置与日志清理接口

### 5.1 Webhook 管理 (`/api/v1/webhooks*`, Admin JWT)
- `GET /api/v1/webhooks` -> `200 {"webhooks": [WebhookEndpoint]}`
- `POST /api/v1/webhooks`
  - 请求：`{"name", "kind": "ntfy|feishu|dingtalk|telegram|generic", "target_url", "secret", "extra_config": {"chat_id": "", "topic": "", "priority": ""}, "events": ["milestone_due", "milestone_overdue", "task_blocked", "handoff_created", "long_session_completed", "sync_error"], "enabled": true}`
  - 响应：`201 {"webhook": WebhookEndpoint}`
- `PATCH /api/v1/webhooks/{id}` -> `200 {"webhook": WebhookEndpoint}`
- `DELETE /api/v1/webhooks/{id}` -> `200 {"deleted": true, "id": "..."}`
- `POST /api/v1/webhooks/{id}/test` -> `200 {"ok": true|false, "status_code": 200, "error": "..."}`

### 5.2 系统设置、热备份与归档自动清理 (Admin JWT)
- `GET /api/v1/settings` -> `200 SystemSettings`
- `PUT /api/v1/settings` -> `200 SystemSettings`
- `POST /api/v1/admin/backup` -> `200 BackupInfo`
- `POST /api/v1/admin/cleanup`（可选 body `{"retention_days": 30, "max_raw_mb": 2048}`）-> `200 CleanupResult`
