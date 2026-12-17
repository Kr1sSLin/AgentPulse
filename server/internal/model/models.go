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
)

var (
	ValidAgentTypes        = []string{AgentAntigravity, AgentCodex, AgentClaudeCode}
	ValidTaskStatuses      = []string{TaskStatusTodo, TaskStatusInProgress, TaskStatusBlocked, TaskStatusDone}
	ValidTaskPriorities    = []string{TaskPriorityP0, TaskPriorityP1, TaskPriorityP2, TaskPriorityP3}
	ValidHandoffSources    = []string{HandoffSourceMCP, HandoffSourceManual, HandoffSourceLLMFallback}
	ValidMessageRoles      = []string{MessageRoleUser, MessageRoleAssistant, MessageRoleTool, MessageRoleSystem}
	ValidMilestoneStatuses = []string{MilestoneStatusPlanned, MilestoneStatusActive, MilestoneStatusCompleted, MilestoneStatusCancelled}
	ValidProjectStatuses   = []string{ProjectStatusActive, ProjectStatusPaused, ProjectStatusArchived}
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

// NormalizeGitFingerprint canonicalizes Git remote URLs (SSH/HTTPS/git://) into a unified fingerprint.
// Examples:
//   - git@github.com:User/Repo.git -> github.com/user/repo
//   - https://github.com/User/Repo.git -> github.com/user/repo
//   - ssh://git@gitlab.com:2222/Org/Sub/Repo.git -> gitlab.com/org/sub/repo
//   - sha256:abcdef (root commit fallback) -> sha256:abcdef
func NormalizeGitFingerprint(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Preserve root-commit fallback hashes like "root:abc123" or "commit:abc123"
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "root:") || strings.HasPrefix(lower, "commit:") || strings.HasPrefix(lower, "sha1:") || strings.HasPrefix(lower, "sha256:") {
		return lower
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

	s = strings.TrimSuffix(s, "/")
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		s = s[:len(s)-4]
	}
	s = strings.TrimSuffix(s, "/")
	return strings.ToLower(s)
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
