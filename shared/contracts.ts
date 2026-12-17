// Frozen cross-platform TypeScript contracts shared by web/, desktop/, and verification scripts.
// DO NOT modify in Stage 2 worker tasks without Coordinator approval.

export type AgentType = 'antigravity' | 'codex' | 'claude_code';
export type TaskStatus = 'todo' | 'in_progress' | 'blocked' | 'done';
export type TaskPriority = 'p0' | 'p1' | 'p2' | 'p3';
export type HandoffSource = 'mcp' | 'manual' | 'llm_fallback';
export type MessageRole = 'user' | 'assistant' | 'tool' | 'system';
export type MilestoneStatus = 'planned' | 'active' | 'completed' | 'cancelled';
export type ProjectStatus = 'active' | 'paused' | 'archived';
export type DeviceStatus = 'online' | 'offline' | 'revoked';

export type KBSourceType = 'note' | 'markdown' | 'curated' | 'pdf' | 'txt' | 'webclip';
export type KBOwnerType = 'kb_doc' | 'agent_session';
export type KBAskScope = 'all' | 'kb_only' | 'sessions_only';

export type LLMProtocol = 'openai_compat' | 'anthropic' | 'gemini' | 'ollama';
export type LLMSlotName = 'qa' | 'summary' | 'embedding';

export type WebhookKind = 'ntfy' | 'feishu' | 'dingtalk' | 'telegram' | 'generic';
export type WebhookEventType =
  | 'milestone_due'
  | 'milestone_overdue'
  | 'task_blocked'
  | 'handoff_created'
  | 'long_session_completed'
  | 'sync_error';

export interface ErrorEnvelope {
  error: {
    code: string;
    message: string;
  };
}

export interface User {
  id: string;
  username: string;
  created_at: string;
  updated_at: string;
}

export interface AuthTokensResponse {
  access_token: string;
  refresh_token: string;
  expires_at: string;
  user: User;
}

export interface Device {
  id: string;
  name: string;
  os: string;
  hostname: string;
  token_prefix: string;
  status: DeviceStatus;
  active_project_id?: string;
  active_project_git_fingerprint?: string;
  active_local_path?: string;
  active_branch?: string;
  active_commit?: string;
  git_dirty: boolean;
  active_agent?: string;
  last_seen_at?: string;
  revoked_at?: string;
  created_at: string;
  updated_at: string;
}

export interface Project {
  id: string;
  name: string;
  description: string;
  git_fingerprint: string;
  status: ProjectStatus;
  color: string;
  created_at: string;
  updated_at: string;
}

export interface ProjectBinding {
  id: string;
  project_id: string;
  device_id: string;
  local_path: string;
  git_fingerprint: string;
  created_at: string;
  updated_at: string;
}

export interface Milestone {
  id: string;
  project_id: string;
  title: string;
  description: string;
  status: MilestoneStatus;
  start_date: string;
  due_date: string;
  progress_pct: number;
  sort_order: number;
  created_at: string;
  updated_at: string;
}

export interface Task {
  id: string;
  project_id: string;
  milestone_id: string;
  title: string;
  description: string;
  status: TaskStatus;
  priority: TaskPriority;
  progress_pct: number;
  target_device_id: string;
  start_date: string;
  due_date: string;
  version: number;
  created_at: string;
  updated_at: string;
}

export interface HandoffSnapshot {
  id: string;
  project_id: string;
  device_id: string;
  session_id: string;
  session_external_id: string;
  agent_type: string;
  source: HandoffSource;
  summary: string;
  completed_items: string[];
  next_steps: string[];
  blockers: string[];
  git_branch: string;
  git_commit: string;
  touched_files: string[];
  created_at: string;
}

export interface AgentSession {
  id: string;
  external_session_id: string;
  device_id: string;
  project_id: string;
  agent_type: AgentType;
  local_path: string;
  title: string;
  raw_blob_path: string;
  raw_size_bytes: number;
  compressed_size_bytes: number;
  message_count: number;
  redaction_count: number;
  started_at: string;
  last_active_at: string;
  created_at: string;
  updated_at: string;
}

export interface SessionMessage {
  id: string;
  session_id: string;
  seq: number;
  role: MessageRole;
  content_text: string;
  tool_name: string;
  tool_summary: string;
  is_collapsed: boolean;
  timestamp: string;
}

export interface NotificationEvent {
  id: string;
  kind: string;
  severity: 'info' | 'warning' | 'critical' | string;
  title: string;
  body: string;
  project_id: string;
  device_id: string;
  entity_type: string;
  entity_id: string;
  is_read: boolean;
  read_at?: string;
  created_at: string;
}

export interface SessionSearchHit {
  session_id: string;
  message_id: string;
  seq: number;
  project_id: string;
  device_id: string;
  agent_type: string;
  role: string;
  snippet: string;
  timestamp: string;
}

export interface HandoffSearchHit {
  handoff_id: string;
  project_id: string;
  device_id: string;
  agent_type: string;
  source: string;
  summary: string;
  snippet: string;
  created_at: string;
}

export interface KBSearchHit {
  chunk_id: string;
  owner_type: KBOwnerType;
  owner_id: string;
  project_id?: string;
  title: string;
  source_type: string;
  heading_path?: string;
  snippet: string;
  score: number;
}

export interface SearchResponse {
  query: string;
  session_hits: SessionSearchHit[];
  handoff_hits: HandoffSearchHit[];
  kb_hits?: KBSearchHit[];
}

export interface ProjectProgressCard {
  project: Project;
  total_tasks: number;
  done_tasks: number;
  in_progress_tasks: number;
  blocked_tasks: number;
  todo_tasks: number;
  progress_pct: number;
  active_milestones: number;
  session_count: number;
  handoff_count: number;
  last_activity_at?: string;
}

export interface HandoffBlocker {
  handoff_id: string;
  project_id: string;
  device_id: string;
  agent_type: string;
  blocker: string;
  created_at: string;
}

export interface DashboardBlockers {
  blocked_tasks: Task[];
  handoff_blockers: HandoffBlocker[];
}

export interface ActivityDay {
  date: string;
  count: number;
  sessions: number;
  handoffs: number;
  task_events: number;
}

export interface DashboardSummary {
  total_projects: number;
  online_devices: number;
  total_devices: number;
  open_tasks: number;
  blocked_tasks: number;
  unread_notifications: number;
}

export interface DashboardOverviewResponse {
  server_time: string;
  devices: Device[];
  projects: ProjectProgressCard[];
  blockers: DashboardBlockers;
  activity_heatmap: ActivityDay[];
  recent_handoffs: HandoffSnapshot[];
  summary: DashboardSummary;
}

export interface TimelineMilestone {
  milestone: Milestone;
  is_overdue: boolean;
  tasks: Task[];
}

export interface TimelineProject {
  project: Project;
  milestones: TimelineMilestone[];
  unassigned_tasks: Task[];
}

export interface TimelineItem {
  id: string;
  kind: 'handoff' | 'session' | 'task_event' | string;
  project_id: string;
  device_id: string;
  agent_type?: string;
  title: string;
  summary: string;
  timestamp: string;
}

export interface TimelineResponse {
  server_time: string;
  projects: TimelineProject[];
  activities: TimelineItem[];
}

// ==================== Phase 3: Knowledge Base & BYOK LLM ====================

export interface KBDocument {
  id: string;
  project_id?: string;
  title: string;
  source_type: KBSourceType;
  source_ref?: string;
  content_md: string;
  tags: string[];
  raw_blob_path?: string;
  chunk_count: number;
  created_at: string;
  updated_at: string;
}

export interface KBChunk {
  id: string;
  owner_type: KBOwnerType;
  owner_id: string;
  project_id?: string;
  chunk_index: number;
  heading_path?: string;
  content_text: string;
  embedding_model?: string;
  source_meta?: Record<string, string>;
  created_at: string;
}

export interface KBCitation {
  index: number;
  chunk_id: string;
  owner_type: KBOwnerType;
  owner_id: string;
  project_id?: string;
  title: string;
  source_type: string;
  source_ref?: string;
  heading_path?: string;
  snippet: string;
  content_text: string;
  device_id?: string;
  agent_type?: string;
  message_seq?: number;
  score: number;
}

export interface KBQAThread {
  id: string;
  title: string;
  project_id?: string;
  scope: KBAskScope;
  tags: string[];
  created_at: string;
  updated_at: string;
}

export interface KBQAMessage {
  id: string;
  thread_id: string;
  role: 'user' | 'assistant';
  content_md: string;
  citations: KBCitation[];
  model_id?: string;
  prompt_tokens?: number;
  completion_tokens?: number;
  created_at: string;
}

export interface KBPromoteRequest {
  session_id?: string;
  handoff_id?: string;
  project_id?: string;
  title?: string;
  content_md?: string;
  tags?: string[];
  use_llm_distill?: boolean;
}

export interface KBAskRequest {
  query: string;
  thread_id?: string;
  scope?: KBAskScope;
  project_id?: string;
  tags?: string[];
  top_k?: number;
}

export interface KBReindexStatus {
  running: boolean;
  status: 'idle' | 'running' | 'completed' | 'failed';
  total_docs: number;
  processed_docs: number;
  total_sessions: number;
  processed_sessions: number;
  total_chunks: number;
  embedded_chunks: number;
  embedding_model?: string;
  started_at?: string;
  finished_at?: string;
  last_error?: string;
}

export interface LLMProvider {
  id: string;
  name: string;
  protocol: LLMProtocol;
  base_url: string;
  api_key_masked: string;
  has_api_key: boolean;
  default_model: string;
  custom_headers: Record<string, string>;
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface LLMModelSlot {
  slot: LLMSlotName;
  provider_id: string;
  model_id: string;
  dimensions?: number;
  updated_at: string;
}

export interface LLMSlotsConfig {
  slots: LLMModelSlot[];
  fallback_summary_enabled: boolean;
  fallback_silence_threshold_sec: number;
}

export interface LLMProviderTestResponse {
  ok: boolean;
  latency_ms: number;
  model_id: string;
  reply?: string;
  dimensions?: number;
  error?: string;
}

export interface LLMUsageBucket {
  date: string;
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
}

export interface LLMUsageModelStat {
  provider_id: string;
  provider_name: string;
  slot: string;
  model_id: string;
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
}

export interface LLMUsageSummary {
  days: number;
  total_calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  by_day: LLMUsageBucket[];
  by_model: LLMUsageModelStat[];
}

// ==================== Phase 4: Tauri v2 Desktop IPC ====================

export type DesktopSyncState = 'synced' | 'syncing' | 'offline_pending' | 'error' | 'stopped';
export type DesktopDaemonAction = 'start' | 'stop' | 'restart' | 'sync_now';

export interface DaemonRuntimeStatus {
  running: boolean;
  watcher_enabled: boolean;
  sync_state: DesktopSyncState;
  pending_outbox: number;
  tracked_files: number;
  server_url: string;
  device_name: string;
  token_configured: boolean;
  last_sync_at?: string;
  last_error?: string;
  autostart_enabled: boolean;
  config_path: string;
  binary_path: string;
}

export interface LocalAdapterConfig {
  enabled: boolean;
  watch_paths: string[];
}

export interface LocalExtraPattern {
  name?: string;
  pattern: string;
}

export interface LocalRedactorConfig {
  enabled: boolean;
  extra_patterns: LocalExtraPattern[];
  whitelist_patterns: string[];
}

export interface LocalDaemonConfig {
  server_url: string;
  device_token: string;
  device_name: string;
  db_path: string;
  poll_interval_seconds: number;
  watch_workspaces: string[];
  project_bindings: Record<string, string>;
  adapters: Record<AgentType | string, LocalAdapterConfig>;
  redactor: LocalRedactorConfig;
}

export interface MCPSnippets {
  binary_path: string;
  config_path: string;
  antigravity_json: string;
  claude_code_json: string;
  claude_code_cli: string;
  codex_toml: string;
}

export interface LocalGitRepoInfo {
  is_git_repo: boolean;
  repo_root: string;
  remote_url: string;
  fingerprint: string;
  repo_name: string;
  branch: string;
  head_commit: string;
  is_dirty: boolean;
  touched_files: string[];
}

export interface PickDirectoryResult {
  path: string | null;
}

export const TAURI_COMMANDS = {
  GET_DAEMON_STATUS: 'desktop_get_daemon_status',
  LOAD_LOCAL_CONFIG: 'desktop_load_local_config',
  SAVE_LOCAL_CONFIG: 'desktop_save_local_config',
  CONTROL_DAEMON: 'desktop_control_daemon',
  GET_MCP_SNIPPETS: 'desktop_get_mcp_snippets',
  SET_AUTOSTART: 'desktop_set_autostart',
  PICK_DIRECTORY: 'desktop_pick_directory',
  INSPECT_GIT_REPO: 'desktop_inspect_git_repo',
  SCAN_GIT_REPOS: 'desktop_scan_git_repos',
} as const;

// ==================== Phase 5: Webhooks, Settings & Retention ====================

export interface WebhookEndpoint {
  id: string;
  name: string;
  kind: WebhookKind;
  target_url: string;
  secret_masked: string;
  has_secret: boolean;
  extra_config: Record<string, string>;
  events: WebhookEventType[];
  enabled: boolean;
  last_triggered_at?: string;
  last_status_code?: number;
  last_error?: string;
  created_at: string;
  updated_at: string;
}

export interface WebhookTestResponse {
  ok: boolean;
  status_code: number;
  error?: string;
}

export interface SystemSettings {
  raw_blob_retention_days: number;
  raw_blob_max_mb: number;
  fallback_summary_enabled: boolean;
  fallback_silence_threshold_sec: number;
}

export interface BackupInfo {
  backup_file: string;
  path: string;
  size_bytes: number;
  created_at: string;
}

export interface CleanupResult {
  deleted_chunks: number;
  freed_bytes: number;
  remaining_bytes: number;
  executed_at: string;
}
