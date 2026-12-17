import type {
  AgentSession,
  AuthTokensResponse,
  BackupInfo,
  CleanupResult,
  DashboardOverviewResponse,
  Device,
  ErrorEnvelope,
  HandoffSnapshot,
  KBChunk,
  KBDocument,
  KBPromoteRequest,
  KBQAMessage,
  KBQAThread,
  KBReindexStatus,
  LLMModelSlot,
  LLMProtocol,
  LLMProvider,
  LLMProviderTestResponse,
  LLMSlotsConfig,
  LLMUsageSummary,
  Milestone,
  MilestoneStatus,
  NotificationEvent,
  Project,
  ProjectBinding,
  ProjectStatus,
  SearchResponse,
  SessionMessage,
  SystemSettings,
  Task,
  TaskPriority,
  TaskStatus,
  TimelineResponse,
  WebhookEndpoint,
  WebhookEventType,
  WebhookKind,
  WebhookTestResponse,
} from '@shared/contracts';
import {
  clearStoredAuth,
  getServerBaseUrl,
  getStoredAuth,
  setStoredAuth,
} from './storage';
import { parseFilenameFromDisposition } from './format';

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export function buildApiUrl(path: string, baseUrlOverride?: string): string {
  const base = baseUrlOverride !== undefined ? baseUrlOverride.replace(/\/+$/, '') : getServerBaseUrl();
  if (/^https?:\/\//i.test(path)) return path;
  const normalizedPath = path.startsWith('/') ? path : `/${path}`;
  return `${base}${normalizedPath}`;
}

export function buildQueryString(params: Record<string, string | number | boolean | undefined | null>): string {
  const usp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '') continue;
    usp.set(k, String(v));
  }
  const qs = usp.toString();
  return qs ? `?${qs}` : '';
}

let inflightRefresh: Promise<string | null> | null = null;

export async function refreshAccessToken(): Promise<string | null> {
  if (inflightRefresh) return inflightRefresh;
  const current = getStoredAuth();
  if (!current?.refresh_token) {
    clearStoredAuth();
    return null;
  }

  inflightRefresh = (async () => {
    try {
      const resp = await fetch(buildApiUrl('/api/v1/auth/refresh'), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refresh_token: current.refresh_token }),
      });
      if (!resp.ok) {
        clearStoredAuth();
        return null;
      }
      const data = (await resp.json()) as AuthTokensResponse;
      setStoredAuth(data);
      return data.access_token;
    } catch {
      return null;
    } finally {
      inflightRefresh = null;
    }
  })();

  return inflightRefresh;
}

export async function parseErrorResponse(resp: Response): Promise<ApiError> {
  let code = `HTTP_${resp.status}`;
  let message = resp.statusText || `请求失败 (${resp.status})`;
  try {
    const body = (await resp.json()) as Partial<ErrorEnvelope>;
    if (body?.error?.code) code = body.error.code;
    if (body?.error?.message) message = body.error.message;
  } catch {
    // Non-JSON error body
  }
  return new ApiError(resp.status, code, message);
}

interface RequestOptions extends Omit<RequestInit, 'body'> {
  body?: unknown;
  skipAuth?: boolean;
  retryOn401?: boolean;
  baseUrlOverride?: string;
}

export async function apiRequest<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const {
    body,
    skipAuth = false,
    retryOn401 = true,
    baseUrlOverride,
    headers: customHeaders,
    ...rest
  } = options;

  const makeHeaders = (token?: string): Headers => {
    const h = new Headers(customHeaders);
    if (token && !skipAuth) {
      h.set('Authorization', `Bearer ${token}`);
    }
    if (body !== undefined && !(body instanceof FormData) && !h.has('Content-Type')) {
      h.set('Content-Type', 'application/json');
    }
    return h;
  };

  const session = getStoredAuth();
  const payload =
    body === undefined
      ? undefined
      : body instanceof FormData
        ? body
        : JSON.stringify(body);

  let resp = await fetch(buildApiUrl(path, baseUrlOverride), {
    ...rest,
    headers: makeHeaders(session?.access_token),
    body: payload,
  });

  if (resp.status === 401 && !skipAuth && retryOn401) {
    const nextToken = await refreshAccessToken();
    if (nextToken) {
      resp = await fetch(buildApiUrl(path, baseUrlOverride), {
        ...rest,
        headers: makeHeaders(nextToken),
        body: payload,
      });
    } else {
      clearStoredAuth();
    }
  }

  if (!resp.ok) {
    throw await parseErrorResponse(resp);
  }

  if (resp.status === 204) {
    return undefined as T;
  }
  return (await resp.json()) as T;
}

// ==================== Auth & Health ====================

export async function checkHealth(baseUrlOverride?: string): Promise<{ status: string; server_time: string }> {
  return apiRequest('/healthz', { skipAuth: true, baseUrlOverride });
}

export async function getAuthStatus(baseUrlOverride?: string): Promise<{ initialized: boolean }> {
  return apiRequest('/api/v1/auth/status', { skipAuth: true, baseUrlOverride });
}

export async function setupAdmin(username: string, password: string): Promise<AuthTokensResponse> {
  const data = await apiRequest<AuthTokensResponse>('/api/v1/auth/setup', {
    method: 'POST',
    body: { username, password },
    skipAuth: true,
  });
  setStoredAuth(data);
  return data;
}

export async function login(username: string, password: string): Promise<AuthTokensResponse> {
  const data = await apiRequest<AuthTokensResponse>('/api/v1/auth/login', {
    method: 'POST',
    body: { username, password },
    skipAuth: true,
  });
  setStoredAuth(data);
  return data;
}

export async function logout(): Promise<void> {
  const auth = getStoredAuth();
  try {
    if (auth?.refresh_token) {
      await apiRequest('/api/v1/auth/logout', {
        method: 'POST',
        body: { refresh_token: auth.refresh_token },
        skipAuth: true,
      });
    }
  } finally {
    clearStoredAuth();
  }
}

// ==================== Devices ====================

export async function listDevices(): Promise<Device[]> {
  const data = await apiRequest<{ devices: Device[] }>('/api/v1/devices');
  return data.devices ?? [];
}

export async function createDevice(input: {
  name: string;
  os: string;
  hostname: string;
}): Promise<{ device: Device; token: string }> {
  return apiRequest('/api/v1/devices', { method: 'POST', body: input });
}

export async function revokeDevice(id: string): Promise<Device> {
  const data = await apiRequest<{ device: Device }>(`/api/v1/devices/${encodeURIComponent(id)}/revoke`, {
    method: 'POST',
  });
  return data.device;
}

export async function deleteDevice(id: string): Promise<void> {
  await apiRequest(`/api/v1/devices/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// ==================== Projects & Bindings ====================

export async function listProjects(filters?: { status?: string; git_fingerprint?: string }): Promise<Project[]> {
  const qs = buildQueryString({
    status: filters?.status,
    git_fingerprint: filters?.git_fingerprint,
  });
  const data = await apiRequest<{ projects: Project[] }>(`/api/v1/projects${qs}`);
  return data.projects ?? [];
}

export async function createProject(input: {
  name: string;
  description?: string;
  git_fingerprint?: string;
  status?: ProjectStatus;
  color?: string;
}): Promise<Project> {
  const data = await apiRequest<{ project: Project }>('/api/v1/projects', {
    method: 'POST',
    body: input,
  });
  return data.project;
}

export async function updateProject(
  id: string,
  input: Partial<{
    name: string;
    description: string;
    git_fingerprint: string;
    status: ProjectStatus;
    color: string;
  }>,
): Promise<Project> {
  const data = await apiRequest<{ project: Project }>(`/api/v1/projects/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: input,
  });
  return data.project;
}

export async function deleteProject(id: string): Promise<void> {
  await apiRequest(`/api/v1/projects/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listProjectBindings(projectId: string): Promise<ProjectBinding[]> {
  const data = await apiRequest<{ bindings: ProjectBinding[] }>(
    `/api/v1/projects/${encodeURIComponent(projectId)}/bindings`,
  );
  return data.bindings ?? [];
}

export async function createProjectBinding(
  projectId: string,
  input: { device_id: string; local_path: string; git_fingerprint?: string },
): Promise<ProjectBinding> {
  const data = await apiRequest<{ binding: ProjectBinding }>(
    `/api/v1/projects/${encodeURIComponent(projectId)}/bindings`,
    { method: 'POST', body: input },
  );
  return data.binding;
}

export async function deleteProjectBinding(projectId: string, bindingId: string): Promise<void> {
  await apiRequest(
    `/api/v1/projects/${encodeURIComponent(projectId)}/bindings/${encodeURIComponent(bindingId)}`,
    { method: 'DELETE' },
  );
}

// ==================== Milestones ====================

export async function listMilestones(filters?: { project_id?: string; status?: string }): Promise<Milestone[]> {
  const qs = buildQueryString({
    project_id: filters?.project_id,
    status: filters?.status,
  });
  const data = await apiRequest<{ milestones: Milestone[] }>(`/api/v1/milestones${qs}`);
  return data.milestones ?? [];
}

export async function createMilestone(input: {
  project_id: string;
  title: string;
  description?: string;
  status?: MilestoneStatus;
  start_date?: string;
  due_date?: string;
  progress_pct?: number;
  sort_order?: number;
}): Promise<Milestone> {
  const data = await apiRequest<{ milestone: Milestone }>('/api/v1/milestones', {
    method: 'POST',
    body: input,
  });
  return data.milestone;
}

export async function updateMilestone(
  id: string,
  input: Partial<{
    title: string;
    description: string;
    status: MilestoneStatus;
    start_date: string;
    due_date: string;
    progress_pct: number;
    sort_order: number;
  }>,
): Promise<Milestone> {
  const data = await apiRequest<{ milestone: Milestone }>(`/api/v1/milestones/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: input,
  });
  return data.milestone;
}

export async function deleteMilestone(id: string): Promise<void> {
  await apiRequest(`/api/v1/milestones/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// ==================== Tasks ====================

export async function listTasks(filters?: {
  project_id?: string;
  milestone_id?: string;
  status?: string;
  priority?: string;
  target_device_id?: string;
}): Promise<Task[]> {
  const qs = buildQueryString(filters ?? {});
  const data = await apiRequest<{ tasks: Task[] }>(`/api/v1/tasks${qs}`);
  return data.tasks ?? [];
}

export async function createTask(input: {
  project_id: string;
  milestone_id?: string;
  title: string;
  description?: string;
  status?: TaskStatus;
  priority?: TaskPriority;
  progress_pct?: number;
  target_device_id?: string;
  start_date?: string;
  due_date?: string;
  note?: string;
}): Promise<Task> {
  const data = await apiRequest<{ task: Task }>('/api/v1/tasks', {
    method: 'POST',
    body: input,
  });
  return data.task;
}

export async function updateTask(
  id: string,
  input: Partial<{
    milestone_id: string;
    title: string;
    description: string;
    status: TaskStatus;
    priority: TaskPriority;
    progress_pct: number;
    target_device_id: string;
    start_date: string;
    due_date: string;
    note: string;
    expected_version: number;
  }>,
): Promise<Task> {
  const data = await apiRequest<{ task: Task }>(`/api/v1/tasks/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: input,
  });
  return data.task;
}

export async function deleteTask(id: string): Promise<void> {
  await apiRequest(`/api/v1/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// ==================== Handoffs ====================

export async function listHandoffs(filters?: {
  project_id?: string;
  device_id?: string;
  agent_type?: string;
  limit?: number;
}): Promise<HandoffSnapshot[]> {
  const qs = buildQueryString(filters ?? {});
  const data = await apiRequest<{ handoffs: HandoffSnapshot[] }>(`/api/v1/handoffs${qs}`);
  return data.handoffs ?? [];
}

export async function createHandoff(input: {
  project_id: string;
  device_id?: string;
  session_id?: string;
  agent_type?: string;
  source?: string;
  summary: string;
  completed_items?: string[];
  next_steps?: string[];
  blockers?: string[];
  git_branch?: string;
  git_commit?: string;
  touched_files?: string[];
}): Promise<HandoffSnapshot> {
  const data = await apiRequest<{ handoff: HandoffSnapshot }>('/api/v1/handoffs', {
    method: 'POST',
    body: input,
  });
  return data.handoff;
}

// ==================== Sessions & Search ====================

export async function listSessions(filters?: {
  project_id?: string;
  device_id?: string;
  agent_type?: string;
  limit?: number;
  offset?: number;
}): Promise<AgentSession[]> {
  const qs = buildQueryString(filters ?? {});
  const data = await apiRequest<{ sessions: AgentSession[] }>(`/api/v1/sessions${qs}`);
  return data.sessions ?? [];
}

export async function getSession(id: string): Promise<{ session: AgentSession; raw_files: string[] }> {
  const data = await apiRequest<{ session: AgentSession; raw_files?: string[] }>(
    `/api/v1/sessions/${encodeURIComponent(id)}`,
  );
  return { session: data.session, raw_files: data.raw_files ?? [] };
}

export async function listSessionMessages(
  id: string,
  params?: { after_seq?: number; limit?: number },
): Promise<SessionMessage[]> {
  const qs = buildQueryString(params ?? {});
  const data = await apiRequest<{ messages: SessionMessage[] }>(
    `/api/v1/sessions/${encodeURIComponent(id)}/messages${qs}`,
  );
  return data.messages ?? [];
}

export async function downloadSessionRaw(
  id: string,
  format: 'raw' | 'zst',
  filename?: string,
): Promise<void> {
  const qs = buildQueryString({ format, filename });
  const url = buildApiUrl(`/api/v1/sessions/${encodeURIComponent(id)}/raw${qs}`);
  const doFetch = (token?: string) =>
    fetch(url, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });

  let resp = await doFetch(getStoredAuth()?.access_token);
  if (resp.status === 401) {
    const nextToken = await refreshAccessToken();
    if (nextToken) {
      resp = await doFetch(nextToken);
    }
  }
  if (!resp.ok) {
    throw await parseErrorResponse(resp);
  }
  const blob = await resp.blob();
  const fallback = `${filename || `session-${id}.jsonl`}${format === 'zst' ? '.zst' : ''}`;
  const downloadName = parseFilenameFromDisposition(resp.headers.get('Content-Disposition'), fallback);
  const objectUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objectUrl;
  a.download = downloadName;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(objectUrl);
}

export async function searchAll(params: {
  q: string;
  project_id?: string;
  agent_type?: string;
  device_id?: string;
  limit?: number;
}): Promise<SearchResponse> {
  const qs = buildQueryString(params);
  const data = await apiRequest<SearchResponse>(`/api/v1/search${qs}`);
  return {
    query: data.query ?? params.q,
    session_hits: data.session_hits ?? [],
    handoff_hits: data.handoff_hits ?? [],
    kb_hits: data.kb_hits ?? [],
  };
}

// ==================== Dashboard, Timeline, Notifications ====================

export async function getDashboardOverview(): Promise<DashboardOverviewResponse> {
  return apiRequest('/api/v1/dashboard/overview');
}

export async function getTimeline(params?: { project_id?: string; limit?: number }): Promise<TimelineResponse> {
  const qs = buildQueryString(params ?? {});
  return apiRequest(`/api/v1/timeline${qs}`);
}

export async function listNotifications(params?: {
  since_id?: string;
  unread_only?: boolean;
  limit?: number;
}): Promise<{ notifications: NotificationEvent[]; unread_count: number }> {
  const qs = buildQueryString(params ?? {});
  const data = await apiRequest<{ notifications?: NotificationEvent[]; unread_count?: number }>(
    `/api/v1/notifications${qs}`,
  );
  return {
    notifications: data.notifications ?? [],
    unread_count: data.unread_count ?? 0,
  };
}

export async function markNotificationsRead(input: { ids?: string[]; mark_all?: boolean }): Promise<number> {
  const data = await apiRequest<{ updated: number }>('/api/v1/notifications/read', {
    method: 'POST',
    body: {
      ids: input.ids ?? [],
      mark_all: Boolean(input.mark_all),
    },
  });
  return data.updated ?? 0;
}

// ==================== Phase 3: LLM Hub ====================

export async function listLLMProviders(): Promise<LLMProvider[]> {
  const data = await apiRequest<{ providers: LLMProvider[] }>('/api/v1/llm/providers');
  return data.providers ?? [];
}

export async function createLLMProvider(input: {
  name: string;
  protocol: LLMProtocol;
  base_url: string;
  api_key?: string;
  default_model?: string;
  custom_headers?: Record<string, string>;
  enabled?: boolean;
}): Promise<LLMProvider> {
  const data = await apiRequest<{ provider: LLMProvider }>('/api/v1/llm/providers', {
    method: 'POST',
    body: input,
  });
  return data.provider;
}

export async function updateLLMProvider(
  id: string,
  input: {
    name?: string;
    protocol?: LLMProtocol;
    base_url?: string;
    api_key?: string | null;
    default_model?: string;
    custom_headers?: Record<string, string>;
    enabled?: boolean;
  },
): Promise<LLMProvider> {
  const data = await apiRequest<{ provider: LLMProvider }>(
    `/api/v1/llm/providers/${encodeURIComponent(id)}`,
    { method: 'PATCH', body: input },
  );
  return data.provider;
}

export async function deleteLLMProvider(id: string): Promise<void> {
  await apiRequest(`/api/v1/llm/providers/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function testLLMProvider(
  id: string,
  input?: { model_id?: string; mode?: 'chat' | 'embedding' },
): Promise<LLMProviderTestResponse> {
  return apiRequest(`/api/v1/llm/providers/${encodeURIComponent(id)}/test`, {
    method: 'POST',
    body: input ?? {},
  });
}

export async function getLLMSlots(): Promise<LLMSlotsConfig> {
  return apiRequest('/api/v1/llm/slots');
}

export async function updateLLMSlots(input: {
  slots: Array<Pick<LLMModelSlot, 'slot' | 'provider_id' | 'model_id' | 'dimensions'>>;
  fallback_summary_enabled: boolean;
  fallback_silence_threshold_sec: number;
}): Promise<LLMSlotsConfig> {
  return apiRequest('/api/v1/llm/slots', {
    method: 'PUT',
    body: input,
  });
}

export async function getLLMUsage(days = 30): Promise<LLMUsageSummary> {
  return apiRequest(`/api/v1/llm/usage${buildQueryString({ days })}`);
}

// ==================== Phase 3: Knowledge Base ====================

export async function listKBDocuments(filters?: {
  project_id?: string;
  source_type?: string;
  tag?: string;
  q?: string;
  limit?: number;
  offset?: number;
}): Promise<KBDocument[]> {
  const qs = buildQueryString(filters ?? {});
  const data = await apiRequest<{ documents: KBDocument[] }>(`/api/v1/kb/documents${qs}`);
  return data.documents ?? [];
}

export async function getKBDocument(id: string): Promise<{ document: KBDocument; chunks: KBChunk[] }> {
  const data = await apiRequest<{ document: KBDocument; chunks?: KBChunk[] }>(
    `/api/v1/kb/documents/${encodeURIComponent(id)}`,
  );
  return { document: data.document, chunks: data.chunks ?? [] };
}

export async function createKBDocument(input: {
  project_id?: string;
  title: string;
  source_type?: 'note' | 'markdown';
  source_ref?: string;
  content_md: string;
  tags?: string[];
}): Promise<KBDocument> {
  const data = await apiRequest<{ document: KBDocument }>('/api/v1/kb/documents', {
    method: 'POST',
    body: {
      source_type: 'note',
      ...input,
    },
  });
  return data.document;
}

export async function updateKBDocument(
  id: string,
  input: Partial<{
    project_id: string;
    title: string;
    content_md: string;
    tags: string[];
    source_ref: string;
  }>,
): Promise<KBDocument> {
  const data = await apiRequest<{ document: KBDocument }>(
    `/api/v1/kb/documents/${encodeURIComponent(id)}`,
    { method: 'PATCH', body: input },
  );
  return data.document;
}

export async function deleteKBDocument(id: string): Promise<void> {
  await apiRequest(`/api/v1/kb/documents/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function importKBFile(input: {
  file: File;
  project_id?: string;
  title?: string;
  tags?: string[];
}): Promise<KBDocument> {
  const fd = new FormData();
  fd.append('file', input.file);
  if (input.project_id) fd.append('project_id', input.project_id);
  if (input.title) fd.append('title', input.title);
  if (input.tags?.length) fd.append('tags', input.tags.join(','));
  const data = await apiRequest<{ document: KBDocument }>('/api/v1/kb/import/file', {
    method: 'POST',
    body: fd,
  });
  return data.document;
}

export async function importKBUrl(input: {
  url: string;
  project_id?: string;
  title?: string;
  tags?: string[];
}): Promise<KBDocument> {
  const data = await apiRequest<{ document: KBDocument }>('/api/v1/kb/import/url', {
    method: 'POST',
    body: input,
  });
  return data.document;
}

export async function promoteToKB(input: KBPromoteRequest): Promise<KBDocument> {
  const data = await apiRequest<{ document: KBDocument }>('/api/v1/kb/promote', {
    method: 'POST',
    body: input,
  });
  return data.document;
}

export async function getKBReindexStatus(): Promise<KBReindexStatus> {
  return apiRequest('/api/v1/kb/reindex');
}

export async function triggerKBReindex(): Promise<KBReindexStatus> {
  return apiRequest('/api/v1/kb/reindex', { method: 'POST' });
}

export async function listKBThreads(params?: { project_id?: string; limit?: number }): Promise<KBQAThread[]> {
  const qs = buildQueryString(params ?? {});
  const data = await apiRequest<{ threads: KBQAThread[] }>(`/api/v1/kb/threads${qs}`);
  return data.threads ?? [];
}

export async function getKBThreadMessages(
  threadId: string,
): Promise<{ thread: KBQAThread; messages: KBQAMessage[] }> {
  const data = await apiRequest<{ thread: KBQAThread; messages?: KBQAMessage[] }>(
    `/api/v1/kb/threads/${encodeURIComponent(threadId)}/messages`,
  );
  return { thread: data.thread, messages: data.messages ?? [] };
}

export async function deleteKBThread(threadId: string): Promise<void> {
  await apiRequest(`/api/v1/kb/threads/${encodeURIComponent(threadId)}`, { method: 'DELETE' });
}

// ==================== Phase 5: Webhooks & Admin Settings ====================

export async function listWebhooks(): Promise<WebhookEndpoint[]> {
  const data = await apiRequest<{ webhooks: WebhookEndpoint[] }>('/api/v1/webhooks');
  return data.webhooks ?? [];
}

export async function createWebhook(input: {
  name: string;
  kind: WebhookKind;
  target_url: string;
  secret?: string;
  extra_config?: Record<string, string>;
  events: WebhookEventType[];
  enabled?: boolean;
}): Promise<WebhookEndpoint> {
  const data = await apiRequest<{ webhook: WebhookEndpoint }>('/api/v1/webhooks', {
    method: 'POST',
    body: input,
  });
  return data.webhook;
}

export async function updateWebhook(
  id: string,
  input: {
    name?: string;
    kind?: WebhookKind;
    target_url?: string;
    secret?: string | null;
    extra_config?: Record<string, string>;
    events?: WebhookEventType[];
    enabled?: boolean;
  },
): Promise<WebhookEndpoint> {
  const data = await apiRequest<{ webhook: WebhookEndpoint }>(
    `/api/v1/webhooks/${encodeURIComponent(id)}`,
    { method: 'PATCH', body: input },
  );
  return data.webhook;
}

export async function deleteWebhook(id: string): Promise<void> {
  await apiRequest(`/api/v1/webhooks/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function testWebhook(id: string): Promise<WebhookTestResponse> {
  return apiRequest(`/api/v1/webhooks/${encodeURIComponent(id)}/test`, { method: 'POST' });
}

export async function getSystemSettings(): Promise<SystemSettings> {
  return apiRequest('/api/v1/settings');
}

export async function updateSystemSettings(input: SystemSettings): Promise<SystemSettings> {
  return apiRequest('/api/v1/settings', { method: 'PUT', body: input });
}

export async function triggerBackup(): Promise<BackupInfo> {
  return apiRequest('/api/v1/admin/backup', { method: 'POST' });
}

export async function triggerCleanup(input?: {
  retention_days?: number;
  max_raw_mb?: number;
}): Promise<CleanupResult> {
  return apiRequest('/api/v1/admin/cleanup', {
    method: 'POST',
    body: input ?? {},
  });
}
