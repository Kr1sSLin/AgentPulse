package syncclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotConfigured is returned when no server URL is set on the client.
var ErrNotConfigured = errors.New("sync client server URL is not configured")

// APIError represents an HTTP error response from the AgentPulse server.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RawBody    string
}

func (e *APIError) Error() string {
	if e.Code != "" || e.Message != "" {
		return fmt.Sprintf("server HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("server HTTP %d: %s", e.StatusCode, e.RawBody)
}

// IsOfflineError returns true when an error indicates the server is unreachable,
// unconfigured, timed out, or experiencing transient 5xx failure.
func IsOfflineError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotConfigured) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500 || apiErr.StatusCode == 429
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var urlErr *url.Error
	return errors.As(err, &urlErr)
}

// ErrorEnvelope matches shared/sync_protocol.md error envelope.
type ErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// --- Sync Push / Pull Wire Contracts ---

type DeviceMeta struct {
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

type ProjectHint struct {
	LocalPath      string `json:"local_path"`
	Name           string `json:"name"`
	GitFingerprint string `json:"git_fingerprint"`
}

type TaskMutation struct {
	EventID               string `json:"event_id"`
	Op                    string `json:"op"` // "create" | "update"
	TaskID                string `json:"task_id"`
	ProjectID             string `json:"project_id"`
	ProjectGitFingerprint string `json:"project_git_fingerprint"`
	LocalPath             string `json:"local_path"`
	MilestoneID           string `json:"milestone_id"`
	Title                 string `json:"title,omitempty"`
	Description           string `json:"description,omitempty"`
	Status                string `json:"status,omitempty"`
	Priority              string `json:"priority,omitempty"`
	ProgressPct           *int   `json:"progress_pct,omitempty"`
	Note                  string `json:"note,omitempty"`
	ExpectedVersion       int    `json:"expected_version"`
	ClientUpdatedAt       string `json:"client_updated_at"`
}

type HandoffPayload struct {
	ID                    string   `json:"id"`
	ProjectID             string   `json:"project_id"`
	ProjectGitFingerprint string   `json:"project_git_fingerprint"`
	LocalPath             string   `json:"local_path"`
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

type SessionMessagePayload struct {
	ID          string `json:"id"`
	Seq         int    `json:"seq"`
	Role        string `json:"role"`
	ContentText string `json:"content_text"`
	ToolName    string `json:"tool_name"`
	ToolSummary string `json:"tool_summary"`
	IsCollapsed bool   `json:"is_collapsed"`
	Timestamp   string `json:"timestamp"`
}

type RawChunkPayload struct {
	Filename     string `json:"filename"`
	Offset       int64  `json:"offset"`
	RawSizeBytes int    `json:"raw_size_bytes"`
	Encoding     string `json:"encoding"` // "zstd+base64"
	Data         string `json:"data"`
}

type SessionDeltaPayload struct {
	EventID               string                  `json:"event_id"`
	AgentType             string                  `json:"agent_type"`
	ExternalSessionID     string                  `json:"external_session_id"`
	ProjectID             string                  `json:"project_id"`
	ProjectGitFingerprint string                  `json:"project_git_fingerprint"`
	LocalPath             string                  `json:"local_path"`
	Title                 string                  `json:"title"`
	StartedAt             string                  `json:"started_at"`
	LastActiveAt          string                  `json:"last_active_at"`
	RedactionCount        int                     `json:"redaction_count"`
	Messages              []SessionMessagePayload `json:"messages"`
	RawChunk              *RawChunkPayload        `json:"raw_chunk,omitempty"`
}

type PushRequest struct {
	BatchID       string                `json:"batch_id"`
	DeviceMeta    *DeviceMeta           `json:"device_meta,omitempty"`
	ProjectHints  []ProjectHint         `json:"project_hints,omitempty"`
	TaskMutations []TaskMutation        `json:"task_mutations,omitempty"`
	Handoffs      []HandoffPayload      `json:"handoffs,omitempty"`
	SessionDeltas []SessionDeltaPayload `json:"session_deltas,omitempty"`
}

type PushProcessed struct {
	TaskMutations int `json:"task_mutations"`
	Handoffs      int `json:"handoffs"`
	Sessions      int `json:"sessions"`
	Messages      int `json:"messages"`
}

type PushResponse struct {
	AcceptedBatchID  string            `json:"accepted_batch_id"`
	ServerTime       string            `json:"server_time"`
	DeviceID         string            `json:"device_id"`
	ResolvedProjects map[string]string `json:"resolved_projects"`
	Processed        PushProcessed     `json:"processed"`
	Conflicts        []json.RawMessage `json:"conflicts"`
}

// --- Catalog / Read Models ---

type Project struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	GitFingerprint string `json:"git_fingerprint"`
	Description    string `json:"description,omitempty"`
	Status         string `json:"status,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type ProjectBinding struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	DeviceID  string `json:"device_id"`
	LocalPath string `json:"local_path"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type Milestone struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status,omitempty"`
	StartDate   string `json:"start_date,omitempty"`
	DueDate     string `json:"due_date,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type Task struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	MilestoneID string `json:"milestone_id,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	Priority    string `json:"priority"`
	ProgressPct int    `json:"progress_pct"`
	Note        string `json:"note,omitempty"`
	Version     int    `json:"version,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type Handoff struct {
	ID                string   `json:"id"`
	ProjectID         string   `json:"project_id"`
	DeviceID          string   `json:"device_id,omitempty"`
	DeviceName        string   `json:"device_name,omitempty"`
	SessionExternalID string   `json:"session_external_id,omitempty"`
	AgentType         string   `json:"agent_type,omitempty"`
	Source            string   `json:"source,omitempty"`
	Summary           string   `json:"summary"`
	CompletedItems    []string `json:"completed_items"`
	NextSteps         []string `json:"next_steps"`
	Blockers          []string `json:"blockers"`
	GitBranch         string   `json:"git_branch,omitempty"`
	GitCommit         string   `json:"git_commit,omitempty"`
	TouchedFiles      []string `json:"touched_files"`
	CreatedAt         string   `json:"created_at,omitempty"`
}

type Device struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	OS           string `json:"os,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
	ActiveBranch string `json:"active_branch,omitempty"`
	ActiveCommit string `json:"active_commit,omitempty"`
	GitDirty     bool   `json:"git_dirty,omitempty"`
	ActiveAgent  string `json:"active_agent,omitempty"`
	LastSeenAt   string `json:"last_seen_at,omitempty"`
	Online       bool   `json:"online,omitempty"`
}

type PullResponse struct {
	ServerTime      string           `json:"server_time"`
	Projects        []Project        `json:"projects"`
	ProjectBindings []ProjectBinding `json:"project_bindings"`
	Milestones      []Milestone      `json:"milestones"`
	Tasks           []Task           `json:"tasks"`
	Handoffs        []Handoff        `json:"handoffs"`
}

type BriefParams struct {
	ProjectID      string
	GitFingerprint string
	LocalPath      string
}

type BriefResponse struct {
	Project          *Project    `json:"project"`
	ActiveMilestones []Milestone `json:"active_milestones"`
	Tasks            []Task      `json:"tasks"`
	RecentHandoffs   []Handoff   `json:"recent_handoffs"`
	ActiveDevices    []Device    `json:"active_devices"`
}

type ListTasksParams struct {
	ProjectID      string
	GitFingerprint string
	LocalPath      string
	Status         string
	MilestoneID    string
}

type CreateTaskRequest struct {
	ID                    string `json:"id,omitempty"`
	ProjectID             string `json:"project_id,omitempty"`
	ProjectGitFingerprint string `json:"project_git_fingerprint,omitempty"`
	LocalPath             string `json:"local_path,omitempty"`
	MilestoneID           string `json:"milestone_id,omitempty"`
	Title                 string `json:"title"`
	Description           string `json:"description,omitempty"`
	Status                string `json:"status,omitempty"`
	Priority              string `json:"priority,omitempty"`
}

type UpdateTaskRequest struct {
	Status          string `json:"status,omitempty"`
	ProgressPct     *int   `json:"progress_pct,omitempty"`
	Note            string `json:"note,omitempty"`
	Title           string `json:"title,omitempty"`
	Description     string `json:"description,omitempty"`
	Priority        string `json:"priority,omitempty"`
	ExpectedVersion int    `json:"expected_version,omitempty"`
}

type CreateHandoffRequest struct {
	ID                    string   `json:"id,omitempty"`
	ProjectID             string   `json:"project_id,omitempty"`
	ProjectGitFingerprint string   `json:"project_git_fingerprint,omitempty"`
	LocalPath             string   `json:"local_path,omitempty"`
	SessionExternalID     string   `json:"session_external_id,omitempty"`
	AgentType             string   `json:"agent_type,omitempty"`
	Source                string   `json:"source,omitempty"`
	Summary               string   `json:"summary"`
	CompletedItems        []string `json:"completed_items"`
	NextSteps             []string `json:"next_steps"`
	Blockers              []string `json:"blockers"`
	GitBranch             string   `json:"git_branch,omitempty"`
	GitCommit             string   `json:"git_commit,omitempty"`
	TouchedFiles          []string `json:"touched_files"`
}

type SearchParams struct {
	Query          string
	ProjectID      string
	GitFingerprint string
	AgentType      string
	DeviceID       string
	Limit          int
}

type SessionHit struct {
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

type HandoffHit struct {
	ID         string `json:"id"`
	HandoffID  string `json:"handoff_id,omitempty"`
	ProjectID  string `json:"project_id"`
	DeviceID   string `json:"device_id,omitempty"`
	AgentType  string `json:"agent_type,omitempty"`
	Source     string `json:"source,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Snippet    string `json:"snippet,omitempty"`
	GitBranch  string `json:"git_branch,omitempty"`
	GitCommit  string `json:"git_commit,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type SearchResponse struct {
	Query       string       `json:"query"`
	SessionHits []SessionHit `json:"session_hits"`
	HandoffHits []HandoffHit `json:"handoff_hits"`
}

// Client is a typed HTTP client for the AgentPulse server sync and MCP REST APIs.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// New creates a new Sync/REST Client authenticated with Bearer deviceToken.
func New(serverURL, deviceToken string) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		token:   strings.TrimSpace(deviceToken),
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// WithHTTPClient allows overriding the underlying *http.Client (useful for tests).
func (c *Client) WithHTTPClient(hc *http.Client) *Client {
	if hc != nil {
		c.httpClient = hc
	}
	return c
}

// Configured reports whether a non-empty server URL is configured.
func (c *Client) Configured() bool {
	return c != nil && c.baseURL != ""
}

func (c *Client) Push(ctx context.Context, req *PushRequest) (*PushResponse, error) {
	var resp PushResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/sync/push", nil, req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) Pull(ctx context.Context, since string) (*PullResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(since) != "" {
		q.Set("since", strings.TrimSpace(since))
	}
	var resp PullResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/sync/pull", q, nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) GetBrief(ctx context.Context, params BriefParams) (*BriefResponse, error) {
	q := url.Values{}
	if params.ProjectID != "" {
		q.Set("project_id", params.ProjectID)
	}
	if params.GitFingerprint != "" {
		q.Set("git_fingerprint", params.GitFingerprint)
	}
	if params.GitFingerprint != "" {
		q.Set("git_fingerprint", params.GitFingerprint)
	}
	if params.LocalPath != "" {
		q.Set("local_path", params.LocalPath)
	}
	var resp BriefResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/mcp/brief", q, nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) ListTasks(ctx context.Context, params ListTasksParams) ([]Task, error) {
	q := url.Values{}
	if params.ProjectID != "" {
		q.Set("project_id", params.ProjectID)
	}
	if params.GitFingerprint != "" {
		q.Set("git_fingerprint", params.GitFingerprint)
	}
	if params.GitFingerprint != "" {
		q.Set("git_fingerprint", params.GitFingerprint)
	}
	if params.LocalPath != "" {
		q.Set("local_path", params.LocalPath)
	}
	if params.Status != "" {
		q.Set("status", params.Status)
	}
	if params.MilestoneID != "" {
		q.Set("milestone_id", params.MilestoneID)
	}
	raw, err := c.doRaw(ctx, http.MethodGet, "/api/v1/tasks", q, nil)
	if err != nil {
		return nil, err
	}
	return decodeTaskList(raw)
}

func (c *Client) CreateTask(ctx context.Context, req CreateTaskRequest) (*Task, error) {
	raw, err := c.doRaw(ctx, http.MethodPost, "/api/v1/tasks", nil, req)
	if err != nil {
		return nil, err
	}
	return decodeTaskObject(raw)
}

func (c *Client) UpdateTask(ctx context.Context, taskID string, req UpdateTaskRequest) (*Task, error) {
	path := "/api/v1/tasks/" + url.PathEscape(taskID)
	raw, err := c.doRaw(ctx, http.MethodPatch, path, nil, req)
	if err != nil {
		return nil, err
	}
	return decodeTaskObject(raw)
}

func (c *Client) CreateHandoff(ctx context.Context, req CreateHandoffRequest) (*Handoff, error) {
	raw, err := c.doRaw(ctx, http.MethodPost, "/api/v1/handoffs", nil, req)
	if err != nil {
		return nil, err
	}
	return decodeHandoffObject(raw)
}

func (c *Client) SearchHistory(ctx context.Context, params SearchParams) (*SearchResponse, error) {
	q := url.Values{}
	q.Set("q", params.Query)
	if params.ProjectID != "" {
		q.Set("project_id", params.ProjectID)
	}
	if params.GitFingerprint != "" {
		q.Set("git_fingerprint", params.GitFingerprint)
	}
	if params.AgentType != "" {
		q.Set("agent_type", params.AgentType)
	}
	if params.DeviceID != "" {
		q.Set("device_id", params.DeviceID)
	}
	if params.Limit > 0 {
		q.Set("limit", strconv.Itoa(params.Limit))
	}
	var resp SearchResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/search", q, nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	raw, err := c.doRaw(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode %s %s response: %w", method, path, err)
	}
	return nil
}

func (c *Client) doRaw(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	if !c.Configured() {
		return nil, ErrNotConfigured
	}
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{
			StatusCode: resp.StatusCode,
			RawBody:    strings.TrimSpace(string(respBytes)),
		}
		var env ErrorEnvelope
		if json.Unmarshal(respBytes, &env) == nil && (env.Error.Code != "" || env.Error.Message != "") {
			apiErr.Code = env.Error.Code
			apiErr.Message = env.Error.Message
		}
		return nil, apiErr
	}

	return respBytes, nil
}

// Flexible decoders supporting both bare entities/arrays and wrapped envelopes ({"tasks":[...]}, {"task":{...}}, etc.).

func decodeTaskList(raw []byte) ([]Task, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return []Task{}, nil
	}
	if trimmed[0] == '[' {
		var list []Task
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, err
		}
		if list == nil {
			return []Task{}, nil
		}
		return list, nil
	}
	var env struct {
		Tasks []Task `json:"tasks"`
		Items []Task `json:"items"`
		Data  []Task `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	switch {
	case env.Tasks != nil:
		return env.Tasks, nil
	case env.Items != nil:
		return env.Items, nil
	case env.Data != nil:
		return env.Data, nil
	default:
		return []Task{}, nil
	}
}

func decodeTaskObject(raw []byte) (*Task, error) {
	trimmed := bytes.TrimSpace(raw)
	var env struct {
		Task *Task `json:"task"`
		Data *Task `json:"data"`
	}
	if json.Unmarshal(trimmed, &env) == nil {
		if env.Task != nil {
			return env.Task, nil
		}
		if env.Data != nil {
			return env.Data, nil
		}
	}
	var t Task
	if err := json.Unmarshal(trimmed, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func decodeHandoffObject(raw []byte) (*Handoff, error) {
	trimmed := bytes.TrimSpace(raw)
	var env struct {
		Handoff *Handoff `json:"handoff"`
		Data    *Handoff `json:"data"`
	}
	if json.Unmarshal(trimmed, &env) == nil {
		if env.Handoff != nil {
			return env.Handoff, nil
		}
		if env.Data != nil {
			return env.Data, nil
		}
	}
	var h Handoff
	if err := json.Unmarshal(trimmed, &h); err != nil {
		return nil, err
	}
	return &h, nil
}
