package model

import (
	"slices"
	"strings"
)

// Protocol constants matching shared/sync_protocol.md.
const (
	AgentAntigravity = "antigravity"
	AgentCodex       = "codex"
	AgentClaudeCode  = "claude_code"

	TaskStatusTodo       = "todo"
	TaskStatusInProgress = "in_progress"
	TaskStatusBlocked    = "blocked"
	TaskStatusDone       = "done"

	TaskPriorityP0 = "p0"
	TaskPriorityP1 = "p1"
	TaskPriorityP2 = "p2"
	TaskPriorityP3 = "p3"

	HandoffSourceMCP         = "mcp"
	HandoffSourceManual      = "manual"
	HandoffSourceLLMFallback = "llm_fallback"

	MessageRoleUser      = "user"
	MessageRoleAssistant = "assistant"
	MessageRoleTool      = "tool"
	MessageRoleSystem    = "system"

	MilestoneStatusPlanned   = "planned"
	MilestoneStatusActive    = "active"
	MilestoneStatusCompleted = "completed"
	MilestoneStatusCancelled = "cancelled"

	ProjectStatusActive   = "active"
	ProjectStatusPaused   = "paused"
	ProjectStatusArchived = "archived"

	DeviceStatusOnline  = "online"
	DeviceStatusOffline = "offline"
	DeviceStatusRevoked = "revoked"

	// Knowledge Base constants (Phase 3)
	KBSourceNote     = "note"
	KBSourceMarkdown = "markdown"
	KBSourceCurated  = "curated"
	KBSourcePDF      = "pdf"
	KBSourceTXT      = "txt"
	KBSourceWebClip  = "webclip"

	KBOwnerDoc     = "kb_doc"
	KBOwnerSession = "agent_session"

	KBAskScopeAll          = "all"
	KBAskScopeKBOnly       = "kb_only"
	KBAskScopeSessionsOnly = "sessions_only"

	// BYOK LLM Hub constants (Phase 3)
	LLMProtocolOpenAICompat = "openai_compat"
	LLMProtocolAnthropic    = "anthropic"
	LLMProtocolGemini       = "gemini"
	LLMProtocolOllama       = "ollama"

	LLMSlotQA        = "qa"
	LLMSlotSummary   = "summary"
	LLMSlotEmbedding = "embedding"

	// Webhook & Notification constants (Phase 5)
	WebhookKindNtfy     = "ntfy"
	WebhookKindFeishu   = "feishu"
	WebhookKindDingTalk = "dingtalk"
	WebhookKindTelegram = "telegram"
	WebhookKindGeneric  = "generic"

	EventMilestoneDue         = "milestone_due"
	EventMilestoneOverdue     = "milestone_overdue"
	EventTaskBlocked          = "task_blocked"
	EventHandoffCreated       = "handoff_created"
	EventLongSessionCompleted = "long_session_completed"
	EventSyncError            = "sync_error"
)

var (
	ValidAgentTypes        = []string{AgentAntigravity, AgentCodex, AgentClaudeCode}
	ValidTaskStatuses      = []string{TaskStatusTodo, TaskStatusInProgress, TaskStatusBlocked, TaskStatusDone}
	ValidTaskPriorities    = []string{TaskPriorityP0, TaskPriorityP1, TaskPriorityP2, TaskPriorityP3}
	ValidHandoffSources    = []string{HandoffSourceMCP, HandoffSourceManual, HandoffSourceLLMFallback}
	ValidMessageRoles      = []string{MessageRoleUser, MessageRoleAssistant, MessageRoleTool, MessageRoleSystem}
	ValidMilestoneStatuses = []string{MilestoneStatusPlanned, MilestoneStatusActive, MilestoneStatusCompleted, MilestoneStatusCancelled}
	ValidProjectStatuses   = []string{ProjectStatusActive, ProjectStatusPaused, ProjectStatusArchived}
	ValidKBSourceTypes     = []string{KBSourceNote, KBSourceMarkdown, KBSourceCurated, KBSourcePDF, KBSourceTXT, KBSourceWebClip}
	ValidKBAskScopes       = []string{KBAskScopeAll, KBAskScopeKBOnly, KBAskScopeSessionsOnly}
	ValidLLMProtocols      = []string{LLMProtocolOpenAICompat, LLMProtocolAnthropic, LLMProtocolGemini, LLMProtocolOllama}
	ValidLLMSlots          = []string{LLMSlotQA, LLMSlotSummary, LLMSlotEmbedding}
	ValidWebhookKinds      = []string{WebhookKindNtfy, WebhookKindFeishu, WebhookKindDingTalk, WebhookKindTelegram, WebhookKindGeneric}
	ValidWebhookEvents     = []string{EventMilestoneDue, EventMilestoneOverdue, EventTaskBlocked, EventHandoffCreated, EventLongSessionCompleted, EventSyncError}
)

func IsValidAgentType(v string) bool {
	return slices.Contains(ValidAgentTypes, v)
}

func IsValidTaskStatus(v string) bool {
	return slices.Contains(ValidTaskStatuses, v)
}

func IsValidTaskPriority(v string) bool {
	return slices.Contains(ValidTaskPriorities, v)
}

func IsValidHandoffSource(v string) bool {
	return slices.Contains(ValidHandoffSources, v)
}

func IsValidMessageRole(v string) bool {
	return slices.Contains(ValidMessageRoles, v)
}

func IsValidMilestoneStatus(v string) bool {
	return slices.Contains(ValidMilestoneStatuses, v)
}

func IsValidProjectStatus(v string) bool {
	return slices.Contains(ValidProjectStatuses, v)
}

func IsValidKBSourceType(v string) bool {
	return slices.Contains(ValidKBSourceTypes, v)
}

func IsValidKBAskScope(v string) bool {
	return slices.Contains(ValidKBAskScopes, v)
}

func IsValidLLMProtocol(v string) bool {
	return slices.Contains(ValidLLMProtocols, v)
}

func IsValidLLMSlot(v string) bool {
	return slices.Contains(ValidLLMSlots, v)
}

func IsValidWebhookKind(v string) bool {
	return slices.Contains(ValidWebhookKinds, v)
}

func IsValidWebhookEvent(v string) bool {
	return slices.Contains(ValidWebhookEvents, v)
}

// NormalizeLocalPath standardizes Windows/Unix paths for consistent binding matching.
func NormalizeLocalPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "\\", "/")
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		// Preserve Windows drive root like "C:/"
		if len(p) == 3 && p[1] == ':' {
			break
		}
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// NormalizeGitFingerprint canonicalizes Git remote URLs (SSH/HTTPS/git://), browser web URLs,
// or pasted `git clone` commands into a unified fingerprint.
// Examples:
//   - git@github.com:User/Repo.git -> github.com/user/repo
//   - https://github.com/User/Repo.git -> github.com/user/repo
//   - https://github.com/User/Repo/tree/main?tab=readme#top -> github.com/user/repo
//   - https://gitlab.com/Org/Sub/Repo/-/merge_requests/1 -> gitlab.com/org/sub/repo
//   - git clone -b dev https://github.com/User/Repo.git -> github.com/user/repo
//   - ssh://git@gitlab.com:2222/Org/Sub/Repo.git -> gitlab.com/org/sub/repo
//   - sha256:abcdef / root:abcdef (root commit fallback) -> sha256:abcdef / root:abcdef
func NormalizeGitFingerprint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = extractGitCloneTarget(s)
	s = strings.Trim(strings.TrimSpace(s), `"'`)
	if s == "" {
		return ""
	}
	// Preserve root-commit fallback hashes like "root:abc123" or "commit:abc123"
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "root:") || strings.HasPrefix(lower, "commit:") || strings.HasPrefix(lower, "sha1:") || strings.HasPrefix(lower, "sha256:") {
		return lower
	}

	// Strip URL query string and fragment if present
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
		lower = strings.ToLower(s)
	}

	// Strip scheme if present
	for _, prefix := range []string{"https://", "http://", "ssh://", "git://"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			lower = strings.ToLower(s)
			break
		}
	}

	// Strip userinfo like "git@" or "user:pass@" before first "/"
	if atIdx := strings.Index(s, "@"); atIdx >= 0 {
		slashIdx := strings.Index(s, "/")
		colonIdx := strings.Index(s, ":")
		if (slashIdx == -1 || atIdx < slashIdx) && (colonIdx == -1 || atIdx < colonIdx) {
			s = s[atIdx+1:]
		}
	}

	// Handle SCP-like syntax "host:owner/repo" or "host:port/owner/repo"
	if colonIdx := strings.Index(s, ":"); colonIdx >= 0 {
		slashIdx := strings.Index(s, "/")
		if slashIdx == -1 || colonIdx < slashIdx {
			host := s[:colonIdx]
			rest := s[colonIdx+1:]
			// If rest starts with digits followed by '/', treat it as a port and drop port
			if nextSlash := strings.Index(rest, "/"); nextSlash > 0 && isAllDigits(rest[:nextSlash]) {
				s = host + rest[nextSlash:]
			} else {
				s = host + "/" + strings.TrimPrefix(rest, "/")
			}
		}
	}

	s = strings.ReplaceAll(s, "\\", "/")
	s = strings.Trim(s, "/")
	if slashIdx := strings.Index(s, "/"); slashIdx > 0 {
		host := s[:slashIdx]
		repoPath := stripGitForgeWebSubpath(s[slashIdx+1:])
		if repoPath != "" {
			s = host + "/" + repoPath
		} else {
			s = host
		}
	}
	s = strings.TrimSuffix(s, "/")
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		s = s[:len(s)-4]
	}
	s = strings.TrimSuffix(s, "/")
	return strings.ToLower(s)
}

func extractGitCloneTarget(s string) string {
	fields := strings.Fields(s)
	if len(fields) < 3 || !strings.EqualFold(fields[0], "git") || !strings.EqualFold(fields[1], "clone") {
		return s
	}
	flagsWithValue := map[string]struct{}{
		"-b": {}, "--branch": {},
		"--depth": {}, "--shallow-since": {}, "--shallow-exclude": {},
		"--reference": {}, "--reference-if-able": {},
		"-o": {}, "--origin": {},
		"-u": {}, "--upload-pack": {},
		"-c": {}, "--config": {},
		"--separate-git-dir": {}, "--filter": {}, "--template": {},
		"-j": {}, "--jobs": {},
	}
	for i := 2; i < len(fields); i++ {
		tok := fields[i]
		if tok == "--" {
			if i+1 < len(fields) {
				return fields[i+1]
			}
			break
		}
		if strings.HasPrefix(tok, "-") {
			if !strings.Contains(tok, "=") {
				if _, needsVal := flagsWithValue[tok]; needsVal {
					i++
				}
			}
			continue
		}
		return tok
	}
	return s
}

func stripGitForgeWebSubpath(repoPath string) string {
	rawParts := strings.Split(strings.Trim(repoPath, "/"), "/")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 3 {
		return strings.Join(parts, "/")
	}
	// GitLab web routes always use `/-/` after arbitrary subgroup depth.
	for i := 2; i < len(parts); i++ {
		if parts[i] == "-" {
			return strings.Join(parts[:i], "/")
		}
	}
	// Common forge web UI subpaths right after owner/repo.
	switch strings.ToLower(parts[2]) {
	case "tree", "blob", "commits", "commit", "pull", "pulls", "issues",
		"releases", "actions", "wiki", "compare", "blame", "raw", "src",
		"merge_requests", "pipelines":
		return strings.Join(parts[:2], "/")
	}
	return strings.Join(parts, "/")
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ErrorEnvelope is the standard wire error format.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Domain Models

type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type Device struct {
	ID                          string `json:"id"`
	Name                        string `json:"name"`
	OS                          string `json:"os"`
	Hostname                    string `json:"hostname"`
	TokenHash                   string `json:"-"`
	TokenPrefix                 string `json:"token_prefix"`
	Status                      string `json:"status"`
	ActiveProjectID             string `json:"active_project_id,omitempty"`
	ActiveProjectGitFingerprint string `json:"active_project_git_fingerprint,omitempty"`
	ActiveLocalPath             string `json:"active_local_path,omitempty"`
	ActiveBranch                string `json:"active_branch,omitempty"`
	ActiveCommit                string `json:"active_commit,omitempty"`
	GitDirty                    bool   `json:"git_dirty"`
	ActiveAgent                 string `json:"active_agent,omitempty"`
	LastSeenAt                  string `json:"last_seen_at,omitempty"`
	RevokedAt                   string `json:"revoked_at,omitempty"`
	CreatedAt                   string `json:"created_at"`
	UpdatedAt                   string `json:"updated_at"`
}

type Project struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	GitFingerprint string `json:"git_fingerprint"`
	Status         string `json:"status"`
	Color          string `json:"color"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type ProjectBinding struct {
	ID             string `json:"id"`
	ProjectID      string `json:"project_id"`
	DeviceID       string `json:"device_id"`
	LocalPath      string `json:"local_path"`
	GitFingerprint string `json:"git_fingerprint"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type Milestone struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
	StartDate   string `json:"start_date"`
	DueDate     string `json:"due_date"`
	ProgressPct int    `json:"progress_pct"`
	SortOrder   int    `json:"sort_order"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type Task struct {
	ID             string `json:"id"`
	ProjectID      string `json:"project_id"`
	MilestoneID    string `json:"milestone_id"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Status         string `json:"status"`
	Priority       string `json:"priority"`
	ProgressPct    int    `json:"progress_pct"`
	TargetDeviceID string `json:"target_device_id"`
	StartDate      string `json:"start_date"`
	DueDate        string `json:"due_date"`
	Version        int    `json:"version"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type TaskEvent struct {
	ID        string `json:"id"`
	EventID   string `json:"event_id,omitempty"`
	TaskID    string `json:"task_id"`
	DeviceID  string `json:"device_id,omitempty"`
	ActorType string `json:"actor_type"`
	EventType string `json:"event_type"`
	Note      string `json:"note"`
	Changes   string `json:"changes_json"`
	CreatedAt string `json:"created_at"`
}

type HandoffSnapshot struct {
	ID                string   `json:"id"`
	ProjectID         string   `json:"project_id"`
	DeviceID          string   `json:"device_id"`
	SessionID         string   `json:"session_id"`
	SessionExternalID string   `json:"session_external_id"`
	AgentType         string   `json:"agent_type"`
	Source            string   `json:"source"`
	Summary           string   `json:"summary"`
	CompletedItems    []string `json:"completed_items"`
	NextSteps         []string `json:"next_steps"`
	Blockers          []string `json:"blockers"`
	GitBranch         string   `json:"git_branch"`
	GitCommit         string   `json:"git_commit"`
	TouchedFiles      []string `json:"touched_files"`
	CreatedAt         string   `json:"created_at"`
}

type AgentSession struct {
	ID                  string `json:"id"`
	ExternalSessionID   string `json:"external_session_id"`
	DeviceID            string `json:"device_id"`
	ProjectID           string `json:"project_id"`
	AgentType           string `json:"agent_type"`
	LocalPath           string `json:"local_path"`
	Title               string `json:"title"`
	RawBlobPath         string `json:"raw_blob_path"`
	RawSizeBytes        int64  `json:"raw_size_bytes"`
	CompressedSizeBytes int64  `json:"compressed_size_bytes"`
	MessageCount        int    `json:"message_count"`
	RedactionCount      int    `json:"redaction_count"`
	StartedAt           string `json:"started_at"`
	LastActiveAt        string `json:"last_active_at"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

type SessionMessage struct {
	ID          string `json:"id"`
	SessionID   string `json:"session_id"`
	Seq         int    `json:"seq"`
	Role        string `json:"role"`
	ContentText string `json:"content_text"`
	ToolName    string `json:"tool_name"`
	ToolSummary string `json:"tool_summary"`
	IsCollapsed bool   `json:"is_collapsed"`
	Timestamp   string `json:"timestamp"`
}

type NotificationEvent struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	ProjectID  string `json:"project_id"`
	DeviceID   string `json:"device_id"`
	EntityType string `json:"entity_type"`
	EntityID   string `json:"entity_id"`
	IsRead     bool   `json:"is_read"`
	ReadAt     string `json:"read_at,omitempty"`
	CreatedAt  string `json:"created_at"`
}

// Sync Protocol DTOs (shared/sync_protocol.md)

type SyncPushRequest struct {
	BatchID       string              `json:"batch_id"`
	DeviceMeta    *SyncDeviceMeta     `json:"device_meta,omitempty"`
	ProjectHints  []SyncProjectHint   `json:"project_hints,omitempty"`
	TaskMutations []SyncTaskMutation  `json:"task_mutations,omitempty"`
	Handoffs      []SyncHandoffInput  `json:"handoffs,omitempty"`
	SessionDeltas []SyncSessionDelta  `json:"session_deltas,omitempty"`
}

type SyncDeviceMeta struct {
	OS                          string `json:"os"`
	Hostname                    string `json:"hostname"`
	ActiveProjectGitFingerprint string `json:"active_project_git_fingerprint"`
	ActiveLocalPath             string `json:"active_local_path"`
	ActiveBranch                string `json:"active_branch"`
	ActiveCommit                string `json:"active_commit"`
	GitDirty                    bool   `json:"git_dirty"`
	ActiveAgent                 string `json:"active_agent"`
	SentAt                      string `json:"sent_at"`
}

type SyncProjectHint struct {
	LocalPath      string `json:"local_path"`
	Name           string `json:"name"`
	GitFingerprint string `json:"git_fingerprint"`
}

type SyncTaskMutation struct {
	EventID               string  `json:"event_id"`
	Op                    string  `json:"op"` // create | update | delete
	TaskID                string  `json:"task_id"`
	ProjectID             string  `json:"project_id"`
	ProjectGitFingerprint string  `json:"project_git_fingerprint"`
	LocalPath             string  `json:"local_path"`
	MilestoneID           *string `json:"milestone_id,omitempty"`
	Title                 *string `json:"title,omitempty"`
	Description           *string `json:"description,omitempty"`
	Status                *string `json:"status,omitempty"`
	Priority              *string `json:"priority,omitempty"`
	ProgressPct           *int    `json:"progress_pct,omitempty"`
	TargetDeviceID        *string `json:"target_device_id,omitempty"`
	StartDate             *string `json:"start_date,omitempty"`
	DueDate               *string `json:"due_date,omitempty"`
	Note                  string  `json:"note"`
	ExpectedVersion       int     `json:"expected_version"`
	ClientUpdatedAt       string  `json:"client_updated_at"`
}

type SyncHandoffInput struct {
	ID                    string   `json:"id"`
	ProjectID             string   `json:"project_id"`
	ProjectGitFingerprint string   `json:"project_git_fingerprint"`
	LocalPath             string   `json:"local_path"`
	SessionID             string   `json:"session_id"`
	SessionExternalID     string   `json:"session_external_id"`
	AgentType             string   `json:"agent_type"`
	Source                string   `json:"source"`
	Summary               string   `json:"summary"`
	CompletedItems        []string `json:"completed_items"`
	NextSteps             []string `json:"next_steps"`
	Blockers              []string `json:"blockers"`
	GitBranch             string   `json:"git_branch"`
	GitCommit             string   `json:"git_commit"`
	TouchedFiles          []string `json:"touched_files"`
	CreatedAt             string   `json:"created_at"`
}

type SyncSessionDelta struct {
	EventID               string               `json:"event_id"`
	AgentType             string               `json:"agent_type"`
	ExternalSessionID     string               `json:"external_session_id"`
	ProjectID             string               `json:"project_id"`
	ProjectGitFingerprint string               `json:"project_git_fingerprint"`
	LocalPath             string               `json:"local_path"`
	Title                 string               `json:"title"`
	StartedAt             string               `json:"started_at"`
	LastActiveAt          string               `json:"last_active_at"`
	RedactionCount        int                  `json:"redaction_count"`
	Messages              []SyncSessionMessage `json:"messages"`
	RawChunk              *SyncRawChunk        `json:"raw_chunk,omitempty"`
}

type SyncSessionMessage struct {
	ID          string `json:"id"`
	Seq         int    `json:"seq"`
	Role        string `json:"role"`
	ContentText string `json:"content_text"`
	ToolName    string `json:"tool_name"`
	ToolSummary string `json:"tool_summary"`
	IsCollapsed bool   `json:"is_collapsed"`
	Timestamp   string `json:"timestamp"`
}

type SyncRawChunk struct {
	Filename     string `json:"filename"`
	Offset       int64  `json:"offset"`
	RawSizeBytes int64  `json:"raw_size_bytes"`
	Encoding     string `json:"encoding"`
	Data         string `json:"data"`
}

type SyncPushResponse struct {
	AcceptedBatchID  string            `json:"accepted_batch_id"`
	ServerTime       string            `json:"server_time"`
	DeviceID         string            `json:"device_id"`
	ResolvedProjects map[string]string `json:"resolved_projects"`
	Processed        SyncProcessed     `json:"processed"`
	Conflicts        []SyncConflict    `json:"conflicts"`
}

type SyncProcessed struct {
	TaskMutations int `json:"task_mutations"`
	Handoffs      int `json:"handoffs"`
	Sessions      int `json:"sessions"`
	Messages      int `json:"messages"`
}

type SyncConflict struct {
	EventID       string `json:"event_id"`
	TaskID        string `json:"task_id"`
	Field         string `json:"field,omitempty"`
	Reason        string `json:"reason"`
	ServerVersion int    `json:"server_version"`
	Resolution    string `json:"resolution"`
}

type SyncPullResponse struct {
	ServerTime      string            `json:"server_time"`
	Projects        []Project         `json:"projects"`
	ProjectBindings []ProjectBinding  `json:"project_bindings"`
	Milestones      []Milestone       `json:"milestones"`
	Tasks           []Task            `json:"tasks"`
	Handoffs        []HandoffSnapshot `json:"handoffs"`
}

type MCPBriefResponse struct {
	Project          *Project          `json:"project"`
	ActiveMilestones []Milestone       `json:"active_milestones"`
	Tasks            []Task            `json:"tasks"`
	RecentHandoffs   []HandoffSnapshot `json:"recent_handoffs"`
	ActiveDevices    []Device          `json:"active_devices"`
}

type SearchResponse struct {
	Query       string             `json:"query"`
	SessionHits []SessionSearchHit `json:"session_hits"`
	HandoffHits []HandoffSearchHit `json:"handoff_hits"`
	KBHits      []KBSearchHit      `json:"kb_hits"`
}

type KBSearchHit struct {
	ChunkID     string  `json:"chunk_id"`
	OwnerType   string  `json:"owner_type"`
	OwnerID     string  `json:"owner_id"`
	ProjectID   string  `json:"project_id,omitempty"`
	Title       string  `json:"title"`
	SourceType  string  `json:"source_type"`
	HeadingPath string  `json:"heading_path,omitempty"`
	Snippet     string  `json:"snippet"`
	Score       float64 `json:"score"`
}

type SessionSearchHit struct {
	SessionID string `json:"session_id"`
	MessageID string `json:"message_id"`
	Seq       int    `json:"seq"`
	ProjectID string `json:"project_id"`
	DeviceID  string `json:"device_id"`
	AgentType string `json:"agent_type"`
	Role      string `json:"role"`
	Snippet   string `json:"snippet"`
	Timestamp string `json:"timestamp"`
}

type HandoffSearchHit struct {
	HandoffID string `json:"handoff_id"`
	ProjectID string `json:"project_id"`
	DeviceID  string `json:"device_id"`
	AgentType string `json:"agent_type"`
	Source    string `json:"source"`
	Summary   string `json:"summary"`
	Snippet   string `json:"snippet"`
	CreatedAt string `json:"created_at"`
}

// Dashboard & Timeline DTOs

type DashboardOverviewResponse struct {
	ServerTime      string                `json:"server_time"`
	Devices         []Device              `json:"devices"`
	Projects        []ProjectProgressCard `json:"projects"`
	Blockers        DashboardBlockers     `json:"blockers"`
	ActivityHeatmap []ActivityDay         `json:"activity_heatmap"`
	RecentHandoffs  []HandoffSnapshot     `json:"recent_handoffs"`
	Summary         DashboardSummary      `json:"summary"`
}

type ProjectProgressCard struct {
	Project          Project `json:"project"`
	TotalTasks       int     `json:"total_tasks"`
	DoneTasks        int     `json:"done_tasks"`
	InProgressTasks  int     `json:"in_progress_tasks"`
	BlockedTasks     int     `json:"blocked_tasks"`
	TodoTasks        int     `json:"todo_tasks"`
	ProgressPct      int     `json:"progress_pct"`
	ActiveMilestones int     `json:"active_milestones"`
	SessionCount     int     `json:"session_count"`
	HandoffCount     int     `json:"handoff_count"`
	LastActivityAt   string  `json:"last_activity_at,omitempty"`
}

type DashboardBlockers struct {
	BlockedTasks    []Task            `json:"blocked_tasks"`
	HandoffBlockers []HandoffBlocker  `json:"handoff_blockers"`
}

type HandoffBlocker struct {
	HandoffID string `json:"handoff_id"`
	ProjectID string `json:"project_id"`
	DeviceID  string `json:"device_id"`
	AgentType string `json:"agent_type"`
	Blocker   string `json:"blocker"`
	CreatedAt string `json:"created_at"`
}

type ActivityDay struct {
	Date       string `json:"date"`
	Count      int    `json:"count"`
	Sessions   int    `json:"sessions"`
	Handoffs   int    `json:"handoffs"`
	TaskEvents int    `json:"task_events"`
}

type DashboardSummary struct {
	TotalProjects       int `json:"total_projects"`
	OnlineDevices       int `json:"online_devices"`
	TotalDevices        int `json:"total_devices"`
	OpenTasks           int `json:"open_tasks"`
	BlockedTasks        int `json:"blocked_tasks"`
	UnreadNotifications int `json:"unread_notifications"`
}

type TimelineResponse struct {
	ServerTime string            `json:"server_time"`
	Projects   []TimelineProject `json:"projects"`
	Activities []TimelineItem    `json:"activities"`
}

type TimelineProject struct {
	Project         Project             `json:"project"`
	Milestones      []TimelineMilestone `json:"milestones"`
	UnassignedTasks []Task              `json:"unassigned_tasks"`
}

type TimelineMilestone struct {
	Milestone Milestone `json:"milestone"`
	IsOverdue bool      `json:"is_overdue"`
	Tasks     []Task    `json:"tasks"`
}

type TimelineItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // handoff | session | task_event
	ProjectID string `json:"project_id"`
	DeviceID  string `json:"device_id"`
	AgentType string `json:"agent_type,omitempty"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Timestamp string `json:"timestamp"`
}

type BackupInfo struct {
	BackupFile string `json:"backup_file"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size_bytes"`
	CreatedAt  string `json:"created_at"`
}

// ==================== Phase 3: Knowledge Base & BYOK LLM Models ====================

type KBDocument struct {
	ID          string   `json:"id"`
	ProjectID   string   `json:"project_id,omitempty"`
	Title       string   `json:"title"`
	SourceType  string   `json:"source_type"`
	SourceRef   string   `json:"source_ref,omitempty"`
	ContentMD   string   `json:"content_md"`
	Tags        []string `json:"tags"`
	RawBlobPath string   `json:"raw_blob_path,omitempty"`
	ChunkCount  int      `json:"chunk_count"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

type KBChunk struct {
	ID             string            `json:"id"`
	OwnerType      string            `json:"owner_type"` // kb_doc | agent_session
	OwnerID        string            `json:"owner_id"`
	ProjectID      string            `json:"project_id,omitempty"`
	ChunkIndex     int               `json:"chunk_index"`
	HeadingPath    string            `json:"heading_path,omitempty"`
	ContentText    string            `json:"content_text"`
	EmbeddingModel string            `json:"embedding_model,omitempty"`
	SourceMeta     map[string]string `json:"source_meta,omitempty"`
	CreatedAt      string            `json:"created_at"`
}

type KBCitation struct {
	Index       int     `json:"index"` // 1-based [1], [2]...
	ChunkID     string  `json:"chunk_id"`
	OwnerType   string  `json:"owner_type"` // kb_doc | agent_session
	OwnerID     string  `json:"owner_id"`   // doc_id or session_id
	ProjectID   string  `json:"project_id,omitempty"`
	Title       string  `json:"title"`
	SourceType  string  `json:"source_type"`
	SourceRef   string  `json:"source_ref,omitempty"`
	HeadingPath string  `json:"heading_path,omitempty"`
	Snippet     string  `json:"snippet"`
	ContentText string  `json:"content_text"`
	DeviceID    string  `json:"device_id,omitempty"`
	AgentType   string  `json:"agent_type,omitempty"`
	MessageSeq  int     `json:"message_seq,omitempty"`
	Score       float64 `json:"score"`
}

type KBQAThread struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	ProjectID string   `json:"project_id,omitempty"`
	Scope     string   `json:"scope"`
	Tags      []string `json:"tags"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

type KBQAMessage struct {
	ID               string       `json:"id"`
	ThreadID         string       `json:"thread_id"`
	Role             string       `json:"role"` // user | assistant
	ContentMD        string       `json:"content_md"`
	Citations        []KBCitation `json:"citations"`
	ModelID          string       `json:"model_id,omitempty"`
	PromptTokens     int          `json:"prompt_tokens,omitempty"`
	CompletionTokens int          `json:"completion_tokens,omitempty"`
	CreatedAt        string       `json:"created_at"`
}

type KBPromoteRequest struct {
	SessionID     string   `json:"session_id,omitempty"`
	HandoffID     string   `json:"handoff_id,omitempty"`
	ProjectID     string   `json:"project_id,omitempty"`
	Title         string   `json:"title,omitempty"`
	ContentMD     string   `json:"content_md,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	UseLLMDistill bool     `json:"use_llm_distill"`
}

type KBAskRequest struct {
	Query     string   `json:"query"`
	ThreadID  string   `json:"thread_id,omitempty"`
	Scope     string   `json:"scope,omitempty"` // all | kb_only | sessions_only
	ProjectID string   `json:"project_id,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	TopK      int      `json:"top_k,omitempty"`
}

type KBReindexStatus struct {
	Running           bool   `json:"running"`
	Status            string `json:"status"` // idle | running | completed | failed
	TotalDocs         int    `json:"total_docs"`
	ProcessedDocs     int    `json:"processed_docs"`
	TotalSessions     int    `json:"total_sessions"`
	ProcessedSessions int    `json:"processed_sessions"`
	TotalChunks       int    `json:"total_chunks"`
	EmbeddedChunks    int    `json:"embedded_chunks"`
	EmbeddingModel    string `json:"embedding_model,omitempty"`
	StartedAt         string `json:"started_at,omitempty"`
	FinishedAt        string `json:"finished_at,omitempty"`
	LastError         string `json:"last_error,omitempty"`
}

type LLMProvider struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Protocol      string            `json:"protocol"` // openai_compat | anthropic | gemini | ollama
	BaseURL       string            `json:"base_url"`
	APIKeyMasked  string            `json:"api_key_masked"`
	HasAPIKey     bool              `json:"has_api_key"`
	DefaultModel  string            `json:"default_model"`
	CustomHeaders map[string]string `json:"custom_headers"`
	Enabled       bool              `json:"enabled"`
	CreatedAt     string            `json:"created_at"`
	UpdatedAt     string            `json:"updated_at"`
}

type LLMModelSlot struct {
	Slot       string `json:"slot"` // qa | summary | embedding
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
	Dimensions int    `json:"dimensions,omitempty"`
	UpdatedAt  string `json:"updated_at"`
}

type LLMSlotsConfig struct {
	Slots                       []LLMModelSlot `json:"slots"`
	FallbackSummaryEnabled      bool           `json:"fallback_summary_enabled"`
	FallbackSilenceThresholdSec int            `json:"fallback_silence_threshold_sec"`
}

type LLMProviderTestResponse struct {
	OK         bool   `json:"ok"`
	LatencyMs  int64  `json:"latency_ms"`
	ModelID    string `json:"model_id"`
	Reply      string `json:"reply,omitempty"`
	Dimensions int    `json:"dimensions,omitempty"`
	Error      string `json:"error,omitempty"`
}

type LLMUsageBucket struct {
	Date             string `json:"date"`
	Calls            int    `json:"calls"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TotalTokens      int    `json:"total_tokens"`
}

type LLMUsageModelStat struct {
	ProviderID       string `json:"provider_id"`
	ProviderName     string `json:"provider_name"`
	Slot             string `json:"slot"`
	ModelID          string `json:"model_id"`
	Calls            int    `json:"calls"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TotalTokens      int    `json:"total_tokens"`
}

type LLMUsageSummary struct {
	Days             int                 `json:"days"`
	TotalCalls       int                 `json:"total_calls"`
	PromptTokens     int                 `json:"prompt_tokens"`
	CompletionTokens int                 `json:"completion_tokens"`
	TotalTokens      int                 `json:"total_tokens"`
	ByDay            []LLMUsageBucket    `json:"by_day"`
	ByModel          []LLMUsageModelStat `json:"by_model"`
}

// ==================== Phase 5: Webhooks, Settings & Cleanup Models ====================

type WebhookEndpoint struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Kind            string            `json:"kind"` // ntfy | feishu | dingtalk | telegram | generic
	TargetURL       string            `json:"target_url"`
	SecretMasked    string            `json:"secret_masked"`
	HasSecret       bool              `json:"has_secret"`
	ExtraConfig     map[string]string `json:"extra_config"`
	Events          []string          `json:"events"`
	Enabled         bool              `json:"enabled"`
	LastTriggeredAt string            `json:"last_triggered_at,omitempty"`
	LastStatusCode  int               `json:"last_status_code,omitempty"`
	LastError       string            `json:"last_error,omitempty"`
	CreatedAt       string            `json:"created_at"`
	UpdatedAt       string            `json:"updated_at"`
}

type WebhookTestResponse struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	Error      string `json:"error,omitempty"`
}

type SystemSettings struct {
	RawBlobRetentionDays        int  `json:"raw_blob_retention_days"`
	RawBlobMaxMB                int  `json:"raw_blob_max_mb"`
	FallbackSummaryEnabled      bool `json:"fallback_summary_enabled"`
	FallbackSilenceThresholdSec int  `json:"fallback_silence_threshold_sec"`
}

type CleanupResult struct {
	DeletedChunks  int   `json:"deleted_chunks"`
	FreedBytes     int64 `json:"freed_bytes"`
	RemainingBytes int64 `json:"remaining_bytes"`
	ExecutedAt     string `json:"executed_at"`
}
