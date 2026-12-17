# 多设备 Agent 开发协同、可视化调度、对话备份与个人知识库 — 需求规格与架构设计（PRD & Architecture）

> [!NOTE]
> 本文档基于 5 轮需求访谈（grill-me）整理而成，已整合 **多设备进度协同 + 可视化调度 + 对话备份 + 个人小型知识库（自接入 LLM 查询）** 四大核心能力，作为项目从 0 到 1 落地的单一事实来源（Single Source of Truth）。当前采用暂定代号 **AgentPulse**（正式命名可在开工前调整）。

---

## 1. 项目定位与核心目标

### 1.1 解决的核心痛点
1. **多设备进度割裂**：在 Linux 与 Windows 之间切换使用 Antigravity（AGY）、Codex、Claude Code 开发同一项目时，任务状态、阶段进展与 Agent 上下文难以无缝衔接。
2. **开发进度缺乏可视化调度**：多个项目、里程碑、任务与不同设备上的 Agent 进展分散在终端与聊天记录里，缺少统一的时间线、甘特图、看板与全局视图。
3. **Agent 对话记录缺少系统化备份**：各家 Agent 的本地会话日志分散在不同 OS 路径、格式各异，换机/重装易丢失，且无法跨设备统一检索与复盘。
4. **开发知识与历史经验难以沉淀复用**：平时记的 Markdown 笔记、收集的 PDF/TXT/网页资料，以及大量已备份的 Agent 排障对话散落各处，缺少一个结合自接入 LLM 的个人轻量知识库来做检索与问答溯源。

### 1.2 核心设计原则
- **自托管与单容器极简运维**：个人单用户多设备架构，服务端以 **Go + SQLite（WAL + FTS5 + 轻量内置向量检索）** 单 Docker 容器部署于个人 VPS/NAS，不引入外部数据库或独立向量库容器。
- **双通道、按需接入 LLM**：任务与交接同步默认走统一 **MCP Server**（零额外 LLM 费用）；后台配置自接入 LLM（BYOK）后，统一赋能 **知识库问答、对话一键提炼沉淀、可选会话兜底摘要**。
- **离线容错与隐私优先**：本地内置离线缓冲队列，断网照常记录、联网自动补传；Agent 原始日志上传前在本地完成敏感凭据脱敏；LLM API Key 在服务端加密存储。
- **明确的非目标（Non-Goals）**：
  - 不做远程唤醒/无人值守自动执行本机 Agent（可视化调度聚焦规划、排期与进度追踪）。
  - 不做跨 OS 原始 Agent 内部运行态会话热迁移（跨设备接续通过「结构化交接摘要 + 历史对话检索 + MCP 注入」实现）。
  - V1 不做多人多租户 RBAC 权限体系，也不引入重型外部向量数据库集群。

---

## 2. 系统总体架构

### 2.1 架构拓扑图

```mermaid
flowchart TD
    subgraph DevMachine["开发机 (Linux / Windows)"]
        AGY["Antigravity (AGY)"]
        CDX["Codex CLI"]
        CC["Claude Code"]

        MCP["本地 Go MCP Server (stdio)"]
        DAEMON["本地 Go Daemon (文件监听 / Git 采集 / 脱敏 / 离线 Outbox)"]
        LOCALDB["本地 SQLite 缓冲与状态库"]
        TAURI["Tauri v2 桌面端 (React UI + 系统托盘 + Sidecar 托管)"]

        AGY --> MCP
        CDX --> MCP
        CC --> MCP
        AGY -. "本地会话日志" .-> DAEMON
        CDX -. "本地会话日志" .-> DAEMON
        CC -. "本地会话日志" .-> DAEMON
        MCP --> LOCALDB
        DAEMON --> LOCALDB
        TAURI --> DAEMON
    end

    subgraph Server["自托管中控服务 (Docker on VPS / NAS)"]
        PROXY["HTTPS 反代 (Caddy / Nginx)"]
        API["Go 中控 API 服务 (Auth / Sync / REST / SSE)"]
        WEB["内置 React/TS Web 控制台 (调度 / 对话档案 / 知识库 AI 问答)"]
        KB["知识库与轻量混合检索引擎 (Chunker / FTS5 / 内存向量 RRF)"]
        LLMHUB["多模型接入中心 (OpenAI兼容 / Anthropic / Gemini / Ollama)"]
        SQLITE["SQLite (WAL + FTS5 全文索引 + Float32 向量列)"]
        BLOB["文件归档卷 (Zstd 原始日志 + 知识库原文件 PDF/MD/TXT)"]
        WEBHOOK["通知与 Webhook 引擎 (ntfy / 飞书 / 钉钉 / Telegram)"]

        PROXY --> API
        PROXY --> WEB
        API --> SQLITE
        API --> BLOB
        API --> KB
        API --> WEBHOOK
        KB --> SQLITE
        KB --> LLMHUB
        API -. "按需兜底摘要" .-> LLMHUB
    end

    subgraph ExternalLLM["自接入模型 (云端 API 或局域网 Ollama)"]
        PROVIDER["OpenAI / DeepSeek / Anthropic / Gemini / Ollama"]
    end

    subgraph Mobile["Android 移动端"]
        FLUTTER["Flutter App (时间线 / 里程碑 / 进度 / 对话查阅 / 快捷录入)"]
        WM["WorkManager 后台定时轮询 + 本地系统通知"]
        MOBILEDB["移动端只读缓存"]

        FLUTTER --> MOBILEDB
        WM --> FLUTTER
    end

    DAEMON -- "HTTPS + Device Token (增量同步)" --> PROXY
    TAURI -- "HTTPS + JWT (可视化调度与知识库问答)" --> PROXY
    FLUTTER -- "HTTPS + JWT" --> PROXY
    WM -- "HTTPS 增量事件拉取" --> PROXY
    LLMHUB -- "BYOK 流式推理与可选 Embedding" --> PROVIDER
    WEBHOOK -. "可选实时推送" .-> Mobile
```

### 2.2 技术栈总览

| 模块 | 技术选型 | 核心理由 |
| :--- | :--- | :--- |
| **中控服务端** | Go + SQLite (WAL & FTS5) + Zstd Blob + 纯 Go 向量检索 + Docker | 单二进制、低内存、单容器零外部数据库/向量库依赖 |
| **本地守护进程 & MCP** | Go（Linux / Windows 单文件交叉编译） | 零运行时依赖，统一负责 Agent 监听、脱敏、Git 元数据采集、离线队列与 MCP |
| **Web 前端** | React + TypeScript + Vite + Tailwind CSS + TanStack Query | 甘特图/看板/Markdown 编辑/流式 AI 问答生态成熟，与桌面端 100% 复用 |
| **桌面端 (Linux / Windows)** | Tauri v2 + React 前端 + Go Sidecar | 安装包小、原生系统托盘、自动托管本地守护进程 |
| **Android App** | Flutter (Material 3) + WorkManager + Drift/SQLite | 原生流畅度高、时间线/图表表达力强、无 Google FCM 依赖即可稳定收通知 |

### 2.3 推荐 Monorepo 目录结构

```text
Multi-Device Dev/
├── server/                 # Go 自托管中控服务端
│   ├── internal/api/       # REST + SSE 路由与鉴权
│   ├── internal/sync/      # 设备增量同步与冲突合并
│   ├── internal/kb/        # 知识库文档解析 (MD/PDF/TXT/WebClip)、分块、FTS5+向量混合检索
│   ├── internal/llm/       # 多模型适配器 (OpenAI兼容 / Anthropic / Gemini / Ollama) + 槽位路由
│   ├── internal/notify/    # 事件触发器与 Webhook (ntfy/飞书/钉钉/Telegram)
│   └── internal/store/     # SQLite WAL/FTS5 访问层与 Blob 归档存储
├── agent-daemon/           # Go 本地守护进程 + 统一 MCP Server + 三大 Agent 适配器 + 脱敏器
├── shared/                 # 跨端共享的 OpenAPI / JSON Schema 契约定义
├── web/                    # React + TypeScript Web 控制台（同时供服务端静态托管和 Tauri 打包）
├── desktop/                # Tauri v2 壳（Linux & Windows 系统托盘、Sidecar 生命周期、开机自启）
├── mobile/                 # Flutter Android App（时间线/里程碑/进度/对话查阅/快捷录入/通知）
├── deploy/                 # Dockerfile, docker-compose.yml, Caddyfile 示例
└── docs/                   # 架构文档、Agent 适配指南与 MCP 配置模板
```

---

## 3. 核心工作流与关键技术方案

### 3.1 跨设备接续与双通道进度同步

```mermaid
sequenceDiagram
    participant LinuxAgent as Linux 端 Agent (AGY/Codex/CC)
    participant LocalMCP as 本地 Go MCP Server
    participant Daemon as 本地 Go Daemon (脱敏/离线队列)
    participant Server as Docker 中控服务端
    participant WinAgent as Windows 端 Agent
    participant Android as Flutter Android App

    Note over LinuxAgent,Server: 场景 A：Linux 开发并提交交接摘要
    LinuxAgent->>LocalMCP: 调用 get_project_brief() 获取当前任务与上次交接
    LocalMCP-->>LinuxAgent: 返回进行中任务、里程碑与最近 Handoff
    LinuxAgent->>LocalMCP: 完成阶段工作后调用 create_handoff() & update_task()
    LocalMCP->>Daemon: 写入本地 Outbox 队列（断网可暂存）
    Daemon->>Daemon: 后台捕获原始对话日志 -> 敏感信息脱敏 -> 解析统一消息
    Daemon->>Server: HTTPS 批量增量推送（Handoff + 任务事件 + 脱敏日志 + 原始归档）
    Server->>Server: 落库 SQLite -> 更新 FTS5 与知识库对话索引 -> 触发通知规则

    Note over Server,Android: 场景 B：手机随时查看进度
    Android->>Server: 拉取时间线/里程碑/活动流/未读事件
    Server-->>Android: 返回最新进度并触发本地系统通知

    Note over Server,WinAgent: 场景 C：切换到 Windows 继续开发
    WinAgent->>Server: (经本地 MCP) get_project_brief(git_remote)
    Server-->>WinAgent: 返回 Linux 最新 Handoff 摘要、未完成子项与相关对话片段
```

#### 双通道与 LLM 兜底策略
1. **主通道（MCP 主动上报，零 API 成本）**：AGY / Codex / Claude Code 统一接入本地 MCP Server（`stdio` 模式），配合轻量 Skill/Rule 指令主动拉取上次交接并汇报新进度。
2. **副通道（Daemon 静默采集，全自动）**：后台静默监听三家 Agent 会话目录，上报设备在线心跳、只读 Git 状态（分支/HEAD/是否 dirty）并增量备份脱敏对话。
3. **可选 LLM 兜底摘要（默认关闭）**：当会话静默超过阈值且未关联 MCP Handoff 时，若在多模型中心配置了 `summary_model`，服务端可异步对脱敏对话生成补全交接摘要（标记来源为 `llm_fallback`）。

---

### 3.2 多设备项目识别、离线队列与冲突解决

1. **跨 OS 项目指纹自动匹配**：
   - 主策略：自动提取工作目录的 Git Remote URL 并规范化为统一指纹（如 `git@github.com:User/Repo.git` 与 `https://github.com/user/repo` 均映射为 `github.com/user/repo`）；无 remote 时回退到 Root Commit Hash。
   - 非 Git 目录兜底：支持在 Web/桌面端手动维护 `device_path -> project_id` 映射，不向目标仓库写入侵入式配置文件。
2. **离线缓冲与冲突合并**：
   - 本地 SQLite Outbox 缓存所有待同步事件与对话分片，附带全局 `ULID`，断网无感、联网幂等补传。
   - 追加型实体（对话消息、Handoff、活动日志、知识库引用）按 `ULID` 幂等合并；可变型实体（Task / Milestone / Note 元数据）采用字段级 Last-Write-Wins + 乐观版本号校验。

---

### 3.3 三大 Agent 适配与对话备份引擎

采用解耦的 `AgentAdapter` 接口，按文件字节偏移（offset）增量采集，绝不阻塞原始文件备份：

| Agent | 典型本地存储路径（均可配置覆写） | 原始格式特点 | 解析与归档策略 |
| :--- | :--- | :--- | :--- |
| **Antigravity (AGY)** | Win: `%USERPROFILE%\.gemini\antigravity\brain\<id>\` <br> Linux: `~/.gemini/antigravity/brain/<id>/` | `.system_generated/logs/transcript.jsonl`、`transcript_full.jsonl` 与 Markdown Artifacts | 优先增量解析 `transcript.jsonl`，关联 Artifact 清单；原始文件 Zstd 压缩归档 |
| **Claude Code** | `~/.claude/projects/<encoded-path>/<session-id>.jsonl` | JSONL 事件流（user / assistant / tool_use / tool_result / summary） | 按字节 offset 增量解析；自动提取 cwd 计算 Git 指纹 |
| **Codex CLI** | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` 与 `~/.codex/history.jsonl` | JSONL rollout 日志，含工具调用与命令输出 | 按 offset 增量解析；归一化消息角色与工具摘要 |

#### 本地上传前自动脱敏引擎（Pre-Upload Redactor）
数据离开本机前，在 Daemon 内执行多规则脱敏：
- 覆盖主流云/AI API Key（OpenAI / Anthropic / Google / GitHub / AWS 等）、`Bearer` 令牌、PEM 私钥块、数据库连接串密码、`.env` 常见敏感变量。
- 高熵字符串启发式检测 + 语义占位符替换（如 `[REDACTED:OPENAI_KEY]`）+ 用户可控白名单。

---

### 3.4 个人小型知识库与自接入多模型 LLM 引擎（新增核心模块）

本模块完全复用服务端单一 **Go + SQLite** 架构，实现轻量、高精准、可溯源的个人知识库与问答系统。

#### 1. 四类知识内容接入管道

| 内容来源 | 接入与解析方式 | 分块与归档策略 |
| :--- | :--- | :--- |
| **手动 Markdown 笔记与文档** | Web/桌面端内置 Markdown 编辑器新建/编辑，或拖拽导入 `.md` 文件；支持项目归属与多标签 | 按 Markdown 标题层级（`H1`-`H3`）语义切分，保留上级标题路径作为上下文前缀 |
| **对话与 Handoff 一键沉淀** | 在对话档案或 Handoff 卡片点击「沉淀为知识」：可手动编辑，或调用自接入 `summary_model` 一键提炼「问题背景 / 根因 / 解决方案 / 关键代码 / 标签」 | 生成独立结构化 `kb_document`（`source_type = curated`），并记录原 `session_id` / `handoff_id` 反向溯源链接 |
| **备份 Agent 对话直接纳入 RAG 语料** | 已脱敏并落库的 `session_messages` 自动按「提问-关键回复-改文件摘要」滑动窗口生成检索分块（自动跳过大段纯命令日志噪音） | 与知识文档统一参与混合检索；问答引用可直接定位到具体设备、Agent 与对话轮次 |
| **PDF / TXT / 网页剪藏** | Web/桌面端上传 `.pdf` / `.txt`（Docker 镜像内嵌轻量 PDF 文本抽取），或粘贴 URL 由服务端抓取消噪转为干净 Markdown（Readability 抽取） | 原文件持久化至 `/data/blobs/kb/`；正文清洗后按段落滑动窗口（如 600~900 字符、15% 重叠）切分入库 |

#### 2. 单容器轻量混合检索引擎（SQLite FTS5 + 内置向量 RRF）

```mermaid
flowchart LR
    Q["用户提问 + 范围筛选 (全部/笔记/对话/指定项目)"] --> PREP["查询预处理 (中英文分词 / 可选查询改写)"]
    PREP --> FTS["SQLite FTS5 BM25 检索 (Top-20)"]
    PREP --> CHECK{"是否已配置 Embedding 模型?"}
    CHECK -- "是" --> EMB["调用 Embedding 模型生成查询向量"]
    EMB --> VEC["纯 Go 内存 Float32 余弦相似度扫描 (Top-20)"]
    FTS --> RRF["RRF 倒数排名融合 (BM25 + 向量)"]
    VEC --> RRF
    CHECK -- "否 (自动零降级)" --> RANK["纯 FTS5 BM25 + 时间/来源加权"]
    RRF --> CTX["组装带引用编号的 Context 片段"]
    RANK --> CTX
    CTX --> LLM["自接入问答模型 (qa_model) 流式生成"]
    LLM --> OUT["SSE 流式回答 + 可点击溯源引用卡片"]
```

- **中英文混合分词优化**：SQLite 默认 `unicode61` 对中文分词较弱；本系统为 FTS5 索引列引入 **中英文混合分词预处理（Go 轻量分词 + 英文原词/Trigram 兜底）**，确保中文技术术语（如「多设备同步」「跨域」）与英文符号（如 `sqlite-vec`、`CORS`）都能精准命中。
- **零外部向量库设计**：个人小型知识库通常在数千到数万个分块量级（例如 20,000 个 1536 维 `float32` 向量仅占 ~120MB 内存，512~1024 维仅 ~40–80MB）。向量以 `BLOB` 存于 SQLite，服务端启动或更新时按需加载轻量索引缓存，纯 Go 计算精确余弦相似度仅需毫秒级，彻底省去维护 Qdrant/Milvus 的运维成本。
- **优雅降级**：若用户暂未配置 Embedding 模型，或更换了 Embedding 模型尚未重建索引，检索自动无缝退化为纯 FTS5 混合加权，不影响可用性；设置页提供一键「重建/补全向量索引」任务进度条。

#### 3. 自接入多模型中心（BYOK LLM Provider Hub）
- **多协议适配器**：
  - **OpenAI 兼容协议**：支持自定义 `Base URL`、`API Key`、`Model ID`、自定义 Header（兼容 OpenAI、DeepSeek、硅基流动、OpenRouter、OneAPI/NewAPI、vLLM 等）。
  - **Anthropic 原生协议**：直接对接 `/v1/messages` 流式输出。
  - **Google Gemini 原生协议**：直接对接 Gemini API。
  - **Ollama 本地协议**：对接本机或局域网 Ollama（`/api/chat` 与 `/api/embed`），免 API Key，支持纯私有化推理。
- **按场景分配模型槽位（Model Slots）**：
  - `qa_model`（必填用于 AI 问答）：知识库问答与多轮追问主力模型。
  - `summary_model`（可选）：对话一键沉淀提炼、未主动汇报会话的兜底摘要（可选性价比更高的轻量模型）。
  - `embedding_model`（可选）：开启混合向量检索的 Embedding 模型（支持云端或本地 Ollama `bge-m3` / `nomic-embed-text` 等）。
- **安全与可观测性**：所有 Provider API Key 均在服务端通过主密钥 **AES-256-GCM 加密落库**，前端保存后仅显示脱敏掩码；内置「连通性测试」与每日/每模型 Token 用量统计。

---

## 4. 核心数据模型（SQLite + FTS5 + Blob Store）

```mermaid
erDiagram
    PROJECT ||--o{ PROJECT_BINDING : "maps device paths"
    DEVICE ||--o{ PROJECT_BINDING : "hosts"
    PROJECT ||--o{ MILESTONE : "contains"
    PROJECT ||--o{ TASK : "contains"
    MILESTONE ||--o{ TASK : "groups"
    PROJECT ||--o{ AGENT_SESSION : "tracks"
    DEVICE ||--o{ AGENT_SESSION : "runs on"
    AGENT_SESSION ||--o{ SESSION_MESSAGE : "has normalized messages"
    PROJECT ||--o{ HANDOFF_SNAPSHOT : "records context"
    AGENT_SESSION ||--o{ HANDOFF_SNAPSHOT : "produces"
    PROJECT ||--o{ KB_DOCUMENT : "organizes"
    AGENT_SESSION ||--o{ KB_DOCUMENT : "promoted to curated doc"
    KB_DOCUMENT ||--o{ KB_CHUNK : "split into"
    KB_QA_THREAD ||--o{ KB_QA_MESSAGE : "contains turns"
    LLM_PROVIDER ||--o{ LLM_MODEL_SLOT : "assigned to"
    DEVICE ||--o{ NOTIFICATION_EVENT : "triggers"
```

### 核心数据表要点

| 领域 | 数据表 | 核心字段与索引说明 |
| :--- | :--- | :--- |
| **设备与项目** | `devices`, `projects`, `project_bindings` | 设备在线态、Git 分支/dirty、Git Remote 规范化指纹、多设备目录映射 |
| **调度与交接** | `milestones`, `tasks`, `handoff_snapshots` | 里程碑起止日期、任务状态/优先级/目标设备/版本号、结构化跨设备交接卡片 |
| **对话备份** | `agent_sessions`, `session_messages`, `session_messages_fts` | 三家 Agent 会话主表、Zstd 原始归档路径、脱敏计数、统一可读消息与 FTS5 索引 |
| **知识库文档** | `kb_documents` | `id`, `project_id` (nullable), `title`, `source_type` (`note`/`markdown`/`curated`/`pdf`/`txt`/`webclip`), `source_ref` (原 URL 或 `session_id`/`handoff_id`), `content_md`, `tags_json`, `raw_blob_path`, `updated_at` |
| **知识库分块与检索** | `kb_chunks`, `kb_chunks_fts` | `id`, `owner_type` (`kb_doc`/`agent_session`), `owner_id`, `project_id`, `chunk_index`, `heading_path`, `content_text`, `tokens_segmented` (FTS5 索引), `embedding` (`BLOB` float32 nullable), `embedding_model`, `source_meta_json` |
| **知识库问答记录** | `kb_qa_threads`, `kb_qa_messages` | 保留用户向知识库提问的多轮历史与每条回答的 `citations_json`（溯源锚点数组） |
| **多模型配置** | `llm_providers`, `llm_model_slots`, `llm_usage_logs` | 多协议配置、加密存储的 `api_key_enc`、角色槽位映射（`qa`/`summary`/`embedding`）、Token 消耗记录 |
| **通知事件** | `notification_events` | 里程碑临期、同步异常、长会话完成等事件队列，供 Android WorkManager 拉取与 Webhook 推送 |

---

## 5. 接口与 MCP 协议设计

### 5.1 统一 MCP Server 能力规范（供 AGY / Codex / Claude Code 调用）

本地 Go 二进制提供 `agentpulse mcp` 子命令（`stdio` 模式），暴露精简高价值工具：

| MCP Tool | 输入参数 | 作用 |
| :--- | :--- | :--- |
| `get_project_brief` | `cwd`（可选，自动解析 Git 指纹） | 一键获取当前项目的活跃里程碑、进行中/阻塞任务及最近 3 条跨设备 Handoff |
| `list_tasks` | `project_id` / `cwd`, `status`, `milestone_id` | 查询待办、进行中或阻塞任务 |
| `update_task_progress` | `task_id`, `status`, `progress_pct`, `note` | Agent 推进任务时实时更新进度与状态 |
| `create_task` | `project_id` / `cwd`, `title`, `priority`, `milestone_id` | 记录开发中发现的新子任务或待办项 |
| `create_handoff` | `cwd`, `summary`, `completed_items[]`, `next_steps[]`, `blockers[]`, `touched_files[]` | 提交结构化跨设备交接卡片，自动附带设备名、Git 分支与 HEAD commit |
| `search_history` | `query`, `project_id`, `agent_type`, `limit` | 跨设备检索过去所有 Agent 对话与历史交接记录（后续也可轻量扩展检索知识库） |

### 5.2 中控服务端核心 REST & SSE 接口概览

- **认证与同步**：
  - `POST /api/v1/auth/login` & `/refresh`（JWT 鉴权）；`POST /api/v1/sync/push` & `GET /api/v1/sync/pull`（Device Token 幂等同步）。
- **可视化调度与对话档案**：
  - `CRUD /api/v1/projects|milestones|tasks`、`GET /api/v1/dashboard/overview`、`GET /api/v1/timeline`、`GET /api/v1/sessions/:id/messages|raw`、`GET /api/v1/search?q=...`、`GET /api/v1/events/stream`（SSE）。
- **知识库与多模型 LLM（新增）**：
  - `GET/POST/PATCH/DELETE /api/v1/kb/documents`：Markdown 笔记新建/编辑、标签筛选与检索。
  - `POST /api/v1/kb/import/file`（上传 `.md`/`.txt`/`.pdf`）& `POST /api/v1/kb/import/url`（网页剪藏转 Markdown）。
  - `POST /api/v1/kb/promote`：从指定 `session_id` 或 `handoff_id` 一键沉淀为知识条目（支持 `use_llm_distill: true` 自动提炼结构化笔记）。
  - `POST /api/v1/kb/ask`（**SSE 流式接口**）：输入问题、多轮 `thread_id` 与检索范围（`scope: all | kb_only | sessions_only`、`project_id`、`tags`），先返回命中的引用溯源列表，再流式输出带 `[1][2]` 引用标记的回答。
  - `POST /api/v1/kb/reindex`：异步触发或查看向量/FTS 索引重建进度。
  - `CRUD /api/v1/llm/providers`、`POST /api/v1/llm/providers/:id/test`、`PUT /api/v1/llm/slots`、`GET /api/v1/llm/usage`。
- **通知与 Webhook**：
  - `GET /api/v1/notifications?since_id=...`、`POST /api/v1/notifications/read`、`CRUD /api/v1/webhooks`。

---

## 6. 各端产品与功能规格

### 6.1 Web 端 & Tauri v2 桌面端（Linux / Windows）

桌面端与 Web 端共享同一套 React/TS 前端，包含六大核心页面：

1. **多项目总览仪表盘（Dashboard）**：多设备实时状态条（OS、在线态、当前项目/Git 分支/Agent）、项目进度卡、开发活跃热力图、全局阻塞项清单。
2. **里程碑与时间线 / 甘特图（Timeline & Gantt）**：周/月/季度缩放，`项目 -> 里程碑 -> 任务` 层级排期、拖拽调期、进度条与逾期风险高亮。
3. **可视化任务看板（Kanban）**：待办 / 进行中 / 阻塞 / 已完成四列拖拽、优先级与目标设备标签、关联会话计数。
4. **多设备开发活动时间流（Activity & Handoffs）**：按时间聚合各设备会话起止与 Handoff 交接卡片，支持一键复制 Markdown 或一键「沉淀为知识」。
5. **Agent 对话档案库（Conversation Archive）**：多维度筛选 + FTS5 全文搜索、统一可读对话视图（冗长工具输出默认折叠）、下载原始 Zstd 归档、一键沉淀为知识条目。
6. **个人知识库 & AI 问答（Knowledge Base & Ask AI）**：
   - **AI 问答视图（主入口）**：支持多轮追问、范围切换（全库 / 仅知识笔记 / 仅 Agent 对话 / 指定项目）、流式 Markdown + 代码高亮输出；右侧或底部展示 **引用溯源卡片**，点击 `[1]` 直接侧滑展开对应的知识笔记原文、PDF 片段，或跳转定位到原 Agent 对话的对应轮次。
   - **知识库管理视图**：轻量文档列表与标签/项目筛选、内置 Markdown 双栏编辑器、拖拽上传 `.md`/`.txt`/`.pdf`、粘贴网页 URL 剪藏。
   - **设置中心新增「模型接入（LLM Hub）」**：配置多个自接入模型供应商、连通性测试、分别绑定问答/摘要/向量槽位、查看索引状态与 Token 消耗。

#### Tauri v2 桌面端专属能力
- 系统托盘实时展示同步状态（正常 / 同步中 / 离线待补传 / 异常）、快捷操作与开关监听。
- 自动拉起与托管本地 Go Daemon Sidecar，提供图形化首次配置向导与三大 Agent 的一键 MCP 配置复制。

---

### 6.2 Android App（Flutter）

坚持 **「浏览为主、防误触、轻快捷录入」** 定位，聚焦移动端最高频场景：

1. **4 Tab 底部导航**：
   - **总览 & 动态**：多设备活跃状态条 + 最近开发活动流与 Handoff 交接卡片。
   - **时间线 & 里程碑**：竖屏友好型里程碑时间轴与进度追踪视图。
   - **任务进度**：按项目/状态分组的清晰清单（主列表只读防误触，详情页支持显式切换任务状态）。
   - **对话档案**：跨设备检索并流畅阅读脱敏后的 Agent 对话记录。
2. **悬浮快捷录入（FAB）**：3 秒新建灵感/待办任务并归属到指定项目与优先级。
3. **离线缓存与无 FCM 通知**：本地缓存最新进度供弱网秒开；`WorkManager` 定时增量拉取通知事件弹原生系统通知，搭配服务端可选 Webhook（ntfy/飞书/钉钉/Telegram）实现实时触达。

---

## 7. 安全、隐私与部署方案

1. **Docker 单容器开箱即用**：
   - 服务端提供 `linux/amd64` 与 `linux/arm64` 镜像，所有持久化数据统一挂载至单个卷 `/data`（含 `agentpulse.db`、`blobs/sessions/`、`blobs/kb/`）。
   - 提供 `deploy/docker-compose.yml` + 可选 Caddy 自动 HTTPS 反向代理模板。
2. **数据与凭据安全**：
   - 管理员密码采用 Argon2id 哈希；每台开发机签发独立 `Device Token` 支持单独吊销。
   - 本地 Daemon 在上传前自动脱敏 Agent 对话日志；服务端对用户录入的自接入 LLM API Key 使用 AES-256-GCM 加密存储。
   - 向云端第三方 LLM 发起知识库问答时，仅发送已脱敏且经过检索命中的 Top-K 文本片段；若追求绝对数据不出内网，只需将模型槽位全部指向局域网 **Ollama** 即可。
3. **备份与清理**：SQLite 开启 WAL 模式并支持定时在线热备（`VACUUM INTO`）；原始日志归档支持按保留天数或体积上限自动清理（保留可读摘要与知识条目）。

---

## 8. 分期研发路线图（Phased Roadmap）

调整为 **5 个可独立验收的垂直阶段**（把知识库与多模型引擎作为清晰独立的阶段，避免 Phase 1/2 膨胀过重）：

| 阶段 | 核心交付物 | 验收里程碑（Definition of Done） |
| :--- | :--- | :--- |
| **Phase 1：数据底座与本地采集闭环** | Go 中控服务端 + SQLite/FTS5 + Docker 部署；Go 本地 Daemon（离线 Outbox + 脱敏引擎 + Git 指纹 + AGY/Codex/Claude Code 适配器）；统一 MCP Server | Linux 与 Windows 上用三大 Agent 开发时，能通过 MCP 读写任务与交接摘要，对话日志自动脱敏压缩备份到 Docker 服务端并可全文检索 |
| **Phase 2：可视化调度 Web 控制台** | React/TS Web 前端（内嵌到 Go 服务端）：总览仪表盘、里程碑甘特图/时间线、看板、多设备活动流、对话档案搜索阅读器、设备与脱敏设置 | 浏览器打开自托管地址即可完成项目排期、看板拖拽、多设备状态监控与对话检索下载 |
| **Phase 3：个人知识库与自接入 LLM 引擎** | Go 多模型接入中心（OpenAI兼容/Anthropic/Gemini/Ollama + 加密存储 + 槽位路由）；知识库解析（MD/PDF/TXT/网页剪藏/对话一键沉淀）与 FTS5+内存向量混合检索；Web 端知识库管理与流式引用溯源 AI 问答页；可选 LLM 会话兜底摘要 | 在后台填入任意自接入 LLM，可导入笔记/PDF/网页或一键沉淀对话，在问答页流式查询全部笔记与历史 Agent 对话并点击引用直达原文 |
| **Phase 4：Linux & Windows 桌面客户端** | Tauri v2 桌面端封装（完整复用含知识库的 Web UI）+ 系统托盘 + Go Sidecar 托管 + 一键配置 MCP 向导 + 跨平台打包脚本 | 在 Linux 和 Windows 上双击安装运行，托盘常驻同步，一站式完成调度、对话查阅与知识库问答 |
| **Phase 5：Android App 与通知生态** | Flutter Android App（总览/时间线里程碑/任务进度/对话查阅/悬浮快捷录入/离线缓存/WorkManager 通知）+ 服务端 Webhook（ntfy/飞书/钉钉/Telegram） | 安装 APK 连接自托管服务器，外网随时看时间线、里程碑、进度与备份对话，稳定接收提醒并可随手记待办 |

---

## 9. 开工前待你确认的 3 个小问题

在正式进入 **Phase 1** 搭建 Monorepo 并编码之前，请确认：
1. **文档审核**：整合「个人知识库 + 自接入多模型 LLM」后的整体架构、混合检索方案与 5 阶段路线图是否符合预期？有没有还想增删或微调的地方？
2. **项目命名**：是否沿用暂定名 `AgentPulse`，或你已有心仪的项目名？
3. **本机开发环境**：这台 Windows（以及你后续用来验证的 Linux）目前安装了哪些工具链（`Go`、`Node.js`、`Rust`、`Flutter`、`Docker`）？确认后我就可以直接按你的环境启动 Phase 1！
