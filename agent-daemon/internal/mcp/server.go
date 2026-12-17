package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentpulse/agent-daemon/internal/config"
	"github.com/agentpulse/agent-daemon/internal/gitmeta"
	"github.com/agentpulse/agent-daemon/internal/outbox"
	"github.com/agentpulse/agent-daemon/internal/redactor"
	"github.com/agentpulse/agent-daemon/internal/syncclient"
)

const (
	DefaultProtocolVersion = "2024-11-05"
	ServerName             = "agentpulse"
	ServerVersion          = "0.1.0"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolCallContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolCallContent `json:"content"`
	IsError bool              `json:"isError,omitempty"`
}

// Server implements a stdio JSON-RPC 2.0 MCP server exposing the 6 unified AgentPulse tools
// with seamless online-first execution and offline SQLite cache + outbox fallback.
type Server struct {
	cfg      *config.Config
	store    *outbox.Store
	client   *syncclient.Client
	redactor *redactor.Redactor
	logger   *log.Logger
}

// New creates a new MCP Server. All diagnostic logs are written exclusively to errOut (typically os.Stderr).
func New(cfg *config.Config, store *outbox.Store, client *syncclient.Client, red *redactor.Redactor, errOut io.Writer) *Server {
	if errOut == nil {
		errOut = io.Discard
	}
	if red == nil {
		red = redactor.NewDefault()
	}
	return &Server{
		cfg:      cfg,
		store:    store,
		client:   client,
		redactor: red,
		logger:   log.New(errOut, "[agentpulse-mcp] ", log.LstdFlags),
	}
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 messages from in and writes responses to out.
// It never writes logs or non-JSON text to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 256*1024)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				if resp := s.HandleMessage(ctx, trimmed); resp != nil {
					if wErr := enc.Encode(resp); wErr != nil {
						return fmt.Errorf("write json-rpc response: %w", wErr)
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// HandleMessage processes a single JSON-RPC 2.0 request or notification.
// Returns nil for notifications that do not expect a response.
func (s *Server) HandleMessage(ctx context.Context, raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		}
	}
	if req.JSONRPC == "" {
		req.JSONRPC = "2.0"
	}

	isNotification := len(bytes.TrimSpace(req.ID)) == 0

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		proto := negotiateProtocolVersion(params.ProtocolVersion)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{
						"listChanged": false,
					},
				},
				"serverInfo": map[string]any{
					"name":    ServerName,
					"version": ServerVersion,
				},
			},
		}

	case "notifications/initialized", "notifications/cancelled":
		return nil

	case "ping":
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.toolDefinitions(),
			},
		}

	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()},
			}
		}
		res := s.callTool(ctx, params.Name, params.Arguments)
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}

	default:
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func negotiateProtocolVersion(requested string) string {
	switch strings.TrimSpace(requested) {
	case "2024-11-05", "2025-03-26", "2025-06-18":
		return strings.TrimSpace(requested)
	default:
		return DefaultProtocolVersion
	}
}

func (s *Server) toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "get_project_brief",
			Description: "Fetch the current project's active milestones, in-progress/blocked tasks, recent cross-device handoffs, and active devices. Automatically resolves Git remote fingerprint from cwd.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"cwd": map[string]any{
						"type":        "string",
						"description": "Local workspace directory path; automatically inspected for Git remote fingerprint.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Explicit AgentPulse project ULID (optional if cwd is provided).",
					},
				},
			},
		},
		{
			Name:        "list_tasks",
			Description: "List tasks filtered by project (via project_id or cwd), status, or milestone_id.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"cwd": map[string]any{
						"type":        "string",
						"description": "Local workspace directory path used to resolve project fingerprint.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Explicit AgentPulse project ULID.",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"todo", "in_progress", "blocked", "done"},
						"description": "Filter by task status.",
					},
					"milestone_id": map[string]any{
						"type":        "string",
						"description": "Filter by milestone ULID.",
					},
				},
			},
		},
		{
			Name:        "update_task_progress",
			Description: "Update an existing task's status, progress percentage (0-100), and/or progress note. Queues offline automatically if server is unreachable.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"task_id"},
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "ULID of the task to update.",
					},
					"status": map[string]any{
						"type":        "string",
						"enum":        []string{"todo", "in_progress", "blocked", "done"},
						"description": "Updated task status.",
					},
					"progress_pct": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     100,
						"description": "Completion percentage from 0 to 100.",
					},
					"note": map[string]any{
						"type":        "string",
						"description": "Short progress update or blocker note.",
					},
				},
			},
		},
		{
			Name:        "create_task",
			Description: "Create a new task or follow-up TODO item for the current or specified project. Queues offline automatically if server is unreachable.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"cwd": map[string]any{
						"type":        "string",
						"description": "Local workspace directory path used to resolve project fingerprint.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Explicit AgentPulse project ULID.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Concise task title.",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Optional detailed task description.",
					},
					"priority": map[string]any{
						"type":        "string",
						"enum":        []string{"p0", "p1", "p2", "p3"},
						"description": "Task priority (default p2).",
					},
					"milestone_id": map[string]any{
						"type":        "string",
						"description": "Optional milestone ULID to attach the task to.",
					},
				},
			},
		},
		{
			Name:        "create_handoff",
			Description: "Record a structured cross-device handoff snapshot (summary, completed items, next steps, blockers, touched files) with automatic device name, Git branch, and HEAD commit.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"summary"},
				"properties": map[string]any{
					"cwd": map[string]any{
						"type":        "string",
						"description": "Local workspace directory path; automatically inspected for Git fingerprint, branch, HEAD commit, and dirty files.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Explicit AgentPulse project ULID.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Concise summary of current state and work completed.",
					},
					"completed_items": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"next_steps": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"blockers": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"touched_files": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
					"agent_type": map[string]any{
						"type":        "string",
						"enum":        []string{"antigravity", "codex", "claude_code"},
						"description": "Optional agent identifier.",
					},
				},
			},
		},
		{
			Name:        "search_history",
			Description: "Search across backed-up multi-device Agent conversations and historical handoff records.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query keywords.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional workspace path to scope search to the resolved project.",
					},
					"project_id": map[string]any{
						"type":        "string",
						"description": "Optional project ULID filter.",
					},
					"agent_type": map[string]any{
						"type":        "string",
						"enum":        []string{"antigravity", "codex", "claude_code"},
						"description": "Optional agent type filter.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     100,
						"description": "Max hits to return (default 20).",
					},
				},
			},
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, args json.RawMessage) toolCallResult {
	switch name {
	case "get_project_brief":
		return s.handleGetProjectBrief(ctx, args)
	case "list_tasks":
		return s.handleListTasks(ctx, args)
	case "update_task_progress":
		return s.handleUpdateTaskProgress(ctx, args)
	case "create_task":
		return s.handleCreateTask(ctx, args)
	case "create_handoff":
		return s.handleCreateHandoff(ctx, args)
	case "search_history":
		return s.handleSearchHistory(ctx, args)
	default:
		return errorToolResult(fmt.Sprintf("unknown tool: %s", name))
	}
}

type resolvedCtx struct {
	ProjectID      string
	GitFingerprint string
	LocalPath      string
	GitInfo        *gitmeta.GitInfo
}

func (s *Server) resolveProjectContext(cwd, projectID string) resolvedCtx {
	rc := resolvedCtx{
		ProjectID: strings.TrimSpace(projectID),
	}
	cwd = strings.TrimSpace(cwd)
	if cwd != "" {
		expanded := config.ExpandPath(cwd)
		rc.LocalPath = filepath.ToSlash(expanded)
		if info, err := gitmeta.InspectDir(expanded); err == nil && info != nil {
			rc.GitInfo = info
			rc.GitFingerprint = info.Fingerprint
		}
		if rc.ProjectID == "" && s.cfg != nil {
			rc.ProjectID = s.cfg.ResolveProjectBinding(expanded)
		}
	}
	if rc.ProjectID == "" && s.store != nil && (rc.GitFingerprint != "" || rc.LocalPath != "") {
		if proj, err := s.store.FindCachedProject("", rc.GitFingerprint, rc.LocalPath); err == nil && proj != nil {
			rc.ProjectID = proj.ID
		}
	}
	return rc
}

func (s *Server) handleGetProjectBrief(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		Cwd       string `json:"cwd"`
		ProjectID string `json:"project_id"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}

	rc := s.resolveProjectContext(args.Cwd, args.ProjectID)

	if s.client != nil && s.client.Configured() {
		brief, err := s.client.GetBrief(ctx, syncclient.BriefParams{
			ProjectID:      rc.ProjectID,
			GitFingerprint: rc.GitFingerprint,
			LocalPath:      rc.LocalPath,
		})
		if err == nil {
			if s.store != nil {
				_ = s.store.CacheBriefResponse(brief)
			}
			return jsonToolResult(map[string]any{
				"mode":            "online",
				"git_fingerprint": rc.GitFingerprint,
				"brief":           brief,
			})
		}
		if !syncclient.IsOfflineError(err) {
			return errorToolResult("get_project_brief failed: " + err.Error())
		}
		s.logger.Printf("get_project_brief online call failed (%v), falling back to local cache", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local cache unavailable")
	}
	brief, err := s.store.GetOfflineBrief(rc.ProjectID, rc.GitFingerprint, rc.LocalPath)
	if err != nil {
		return errorToolResult("offline cache query failed: " + err.Error())
	}
	return jsonToolResult(map[string]any{
		"mode":            "offline_cache",
		"git_fingerprint": rc.GitFingerprint,
		"brief":           brief,
	})
}

func (s *Server) handleListTasks(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		Cwd         string `json:"cwd"`
		ProjectID   string `json:"project_id"`
		Status      string `json:"status"`
		MilestoneID string `json:"milestone_id"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return errorToolResult("invalid arguments: " + err.Error())
		}
	}

	rc := s.resolveProjectContext(args.Cwd, args.ProjectID)

	if s.client != nil && s.client.Configured() {
		tasks, err := s.client.ListTasks(ctx, syncclient.ListTasksParams{
			ProjectID:      rc.ProjectID,
			GitFingerprint: rc.GitFingerprint,
			LocalPath:      rc.LocalPath,
			Status:         args.Status,
			MilestoneID:    args.MilestoneID,
		})
		if err == nil {
			if s.store != nil {
				for _, t := range tasks {
					_ = s.store.UpsertCachedTask(t)
				}
			}
			return jsonToolResult(map[string]any{
				"mode":  "online",
				"count": len(tasks),
				"tasks": tasks,
			})
		}
		if !syncclient.IsOfflineError(err) {
			return errorToolResult("list_tasks failed: " + err.Error())
		}
		s.logger.Printf("list_tasks online call failed (%v), falling back to local cache", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local cache unavailable")
	}
	tasks, err := s.store.ListCachedTasks(rc.ProjectID, args.Status, args.MilestoneID)
	if err != nil {
		return errorToolResult("offline list_tasks failed: " + err.Error())
	}
	return jsonToolResult(map[string]any{
		"mode":  "offline_cache",
		"count": len(tasks),
		"tasks": tasks,
	})
}

func (s *Server) handleUpdateTaskProgress(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		TaskID      string `json:"task_id"`
		Status      string `json:"status"`
		ProgressPct *int   `json:"progress_pct"`
		Note        string `json:"note"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	args.TaskID = strings.TrimSpace(args.TaskID)
	if args.TaskID == "" {
		return errorToolResult("task_id is required")
	}
	if args.ProgressPct != nil && (*args.ProgressPct < 0 || *args.ProgressPct > 100) {
		return errorToolResult("progress_pct must be between 0 and 100")
	}

	redNote, _ := s.redactor.Redact(args.Note)

	var existing *syncclient.Task
	if s.store != nil {
		existing, _ = s.store.GetCachedTask(args.TaskID)
	}
	expectedVersion := 0
	if existing != nil {
		expectedVersion = existing.Version
	}

	if s.client != nil && s.client.Configured() {
		req := syncclient.UpdateTaskRequest{
			Status:          args.Status,
			ProgressPct:     args.ProgressPct,
			Note:            redNote,
			ExpectedVersion: expectedVersion,
		}
		updated, err := s.client.UpdateTask(ctx, args.TaskID, req)
		// If cached local version lagged behind a Web/Mobile edit (409), retry incremental progress merge once.
		var conflictErr *syncclient.APIError
		if errors.As(err, &conflictErr) && conflictErr.StatusCode == 409 && expectedVersion > 0 {
			req.ExpectedVersion = 0
			updated, err = s.client.UpdateTask(ctx, args.TaskID, req)
		}
		if err == nil {
			if s.store != nil {
				_ = s.store.UpsertCachedTask(*updated)
			}
			return jsonToolResult(map[string]any{
				"mode":           "online",
				"queued_offline": false,
				"task":           updated,
			})
		}
		// Fall back offline if network/5xx error OR if task only exists locally offline (404).
		var apiErr *syncclient.APIError
		isLocalOnly404 := errors.As(err, &apiErr) && apiErr.StatusCode == 404 && existing != nil
		if !syncclient.IsOfflineError(err) && !isLocalOnly404 {
			return errorToolResult("update_task_progress failed: " + err.Error())
		}
		s.logger.Printf("update_task_progress online call failed (%v), queuing offline mutation", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local outbox unavailable")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	eventID := outbox.NewULID()

	localTask := syncclient.Task{
		ID:        args.TaskID,
		UpdatedAt: now,
	}
	if existing != nil {
		localTask = *existing
		localTask.UpdatedAt = now
	}
	if args.Status != "" {
		localTask.Status = args.Status
	}
	if args.ProgressPct != nil {
		localTask.ProgressPct = *args.ProgressPct
	}
	if redNote != "" {
		localTask.Note = redNote
	}

	mut := syncclient.TaskMutation{
		EventID:         eventID,
		Op:              "update",
		TaskID:          args.TaskID,
		ProjectID:       localTask.ProjectID,
		MilestoneID:     localTask.MilestoneID,
		Status:          args.Status,
		ProgressPct:     args.ProgressPct,
		Note:            redNote,
		ExpectedVersion: expectedVersion,
		ClientUpdatedAt: now,
	}
	if _, err := s.store.Enqueue(eventID, outbox.KindTaskMutation, mut); err != nil {
		return errorToolResult("enqueue offline task update failed: " + err.Error())
	}
	_ = s.store.UpsertCachedTask(localTask)

	return jsonToolResult(map[string]any{
		"mode":           "offline_queued",
		"queued_offline": true,
		"event_id":       eventID,
		"task":           localTask,
	})
}

func (s *Server) handleCreateTask(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		Cwd         string `json:"cwd"`
		ProjectID   string `json:"project_id"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Priority    string `json:"priority"`
		MilestoneID string `json:"milestone_id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	args.Title = strings.TrimSpace(args.Title)
	if args.Title == "" {
		return errorToolResult("title is required")
	}
	if args.Priority == "" {
		args.Priority = "p2"
	}

	redTitle, _ := s.redactor.Redact(args.Title)
	redDesc, _ := s.redactor.Redact(args.Description)
	rc := s.resolveProjectContext(args.Cwd, args.ProjectID)
	taskID := outbox.NewULID()

	if s.client != nil && s.client.Configured() {
		created, err := s.client.CreateTask(ctx, syncclient.CreateTaskRequest{
			ID:                    taskID,
			ProjectID:             rc.ProjectID,
			ProjectGitFingerprint: rc.GitFingerprint,
			LocalPath:             rc.LocalPath,
			MilestoneID:           args.MilestoneID,
			Title:                 redTitle,
			Description:           redDesc,
			Status:                "todo",
			Priority:              args.Priority,
		})
		if err == nil {
			if s.store != nil {
				_ = s.store.UpsertCachedTask(*created)
			}
			return jsonToolResult(map[string]any{
				"mode":           "online",
				"queued_offline": false,
				"task":           created,
			})
		}
		if !syncclient.IsOfflineError(err) {
			return errorToolResult("create_task failed: " + err.Error())
		}
		s.logger.Printf("create_task online call failed (%v), queuing offline task creation", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local outbox unavailable")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	eventID := outbox.NewULID()
	zero := 0
	mut := syncclient.TaskMutation{
		EventID:               eventID,
		Op:                    "create",
		TaskID:                taskID,
		ProjectID:             rc.ProjectID,
		ProjectGitFingerprint: rc.GitFingerprint,
		LocalPath:             rc.LocalPath,
		MilestoneID:           args.MilestoneID,
		Title:                 redTitle,
		Description:           redDesc,
		Status:                "todo",
		Priority:              args.Priority,
		ProgressPct:           &zero,
		ExpectedVersion:       0,
		ClientUpdatedAt:       now,
	}
	if _, err := s.store.Enqueue(eventID, outbox.KindTaskMutation, mut); err != nil {
		return errorToolResult("enqueue offline task creation failed: " + err.Error())
	}

	localTask := syncclient.Task{
		ID:          taskID,
		ProjectID:   rc.ProjectID,
		MilestoneID: args.MilestoneID,
		Title:       redTitle,
		Description: redDesc,
		Status:      "todo",
		Priority:    args.Priority,
		ProgressPct: 0,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_ = s.store.UpsertCachedTask(localTask)

	return jsonToolResult(map[string]any{
		"mode":           "offline_queued",
		"queued_offline": true,
		"event_id":       eventID,
		"task":           localTask,
	})
}

func (s *Server) handleCreateHandoff(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		Cwd            string   `json:"cwd"`
		ProjectID      string   `json:"project_id"`
		Summary        string   `json:"summary"`
		CompletedItems []string `json:"completed_items"`
		NextSteps      []string `json:"next_steps"`
		Blockers       []string `json:"blockers"`
		TouchedFiles   []string `json:"touched_files"`
		AgentType      string   `json:"agent_type"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	args.Summary = strings.TrimSpace(args.Summary)
	if args.Summary == "" {
		return errorToolResult("summary is required")
	}

	rc := s.resolveProjectContext(args.Cwd, args.ProjectID)
	gitBranch := ""
	gitCommit := ""
	touched := args.TouchedFiles
	if rc.GitInfo != nil && rc.GitInfo.IsGitRepo {
		gitBranch = rc.GitInfo.Branch
		gitCommit = rc.GitInfo.HeadCommit
		if len(touched) == 0 && len(rc.GitInfo.TouchedFiles) > 0 {
			touched = rc.GitInfo.TouchedFiles
		}
	}

	redSummary, _ := s.redactor.Redact(args.Summary)
	completed := redactSlice(s.redactor, args.CompletedItems)
	nextSteps := redactSlice(s.redactor, args.NextSteps)
	blockers := redactSlice(s.redactor, args.Blockers)
	if touched == nil {
		touched = []string{}
	}

	handoffID := outbox.NewULID()
	now := time.Now().UTC().Format(time.RFC3339)
	deviceName := ""
	if s.cfg != nil {
		deviceName = s.cfg.DeviceName
	}

	if s.client != nil && s.client.Configured() {
		created, err := s.client.CreateHandoff(ctx, syncclient.CreateHandoffRequest{
			ID:                    handoffID,
			ProjectID:             rc.ProjectID,
			ProjectGitFingerprint: rc.GitFingerprint,
			LocalPath:             rc.LocalPath,
			AgentType:             args.AgentType,
			Source:                "mcp",
			Summary:               redSummary,
			CompletedItems:        completed,
			NextSteps:             nextSteps,
			Blockers:              blockers,
			GitBranch:             gitBranch,
			GitCommit:             gitCommit,
			TouchedFiles:          touched,
		})
		if err == nil {
			if s.store != nil {
				_ = s.store.UpsertCachedHandoff(*created)
			}
			return jsonToolResult(map[string]any{
				"mode":           "online",
				"queued_offline": false,
				"device_name":    deviceName,
				"handoff":        created,
			})
		}
		if !syncclient.IsOfflineError(err) {
			return errorToolResult("create_handoff failed: " + err.Error())
		}
		s.logger.Printf("create_handoff online call failed (%v), queuing offline handoff", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local outbox unavailable")
	}

	payload := syncclient.HandoffPayload{
		ID:                    handoffID,
		ProjectID:             rc.ProjectID,
		ProjectGitFingerprint: rc.GitFingerprint,
		LocalPath:             rc.LocalPath,
		AgentType:             args.AgentType,
		Source:                "mcp",
		Summary:               redSummary,
		CompletedItems:        completed,
		NextSteps:             nextSteps,
		Blockers:              blockers,
		GitBranch:             gitBranch,
		GitCommit:             gitCommit,
		TouchedFiles:          touched,
		CreatedAt:             now,
	}
	if _, err := s.store.Enqueue(handoffID, outbox.KindHandoff, payload); err != nil {
		return errorToolResult("enqueue offline handoff failed: " + err.Error())
	}

	localHandoff := syncclient.Handoff{
		ID:             handoffID,
		ProjectID:      rc.ProjectID,
		DeviceName:     deviceName,
		AgentType:      args.AgentType,
		Source:         "mcp",
		Summary:        redSummary,
		CompletedItems: completed,
		NextSteps:      nextSteps,
		Blockers:       blockers,
		GitBranch:      gitBranch,
		GitCommit:      gitCommit,
		TouchedFiles:   touched,
		CreatedAt:      now,
	}
	_ = s.store.UpsertCachedHandoff(localHandoff)

	return jsonToolResult(map[string]any{
		"mode":           "offline_queued",
		"queued_offline": true,
		"device_name":    deviceName,
		"handoff":        localHandoff,
	})
}

func (s *Server) handleSearchHistory(ctx context.Context, raw json.RawMessage) toolCallResult {
	var args struct {
		Query     string `json:"query"`
		Cwd       string `json:"cwd"`
		ProjectID string `json:"project_id"`
		AgentType string `json:"agent_type"`
		Limit     int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	args.Query = strings.TrimSpace(args.Query)
	if args.Query == "" {
		return errorToolResult("query is required")
	}
	if args.Limit <= 0 {
		args.Limit = 20
	}

	rc := s.resolveProjectContext(args.Cwd, args.ProjectID)

	if s.client != nil && s.client.Configured() {
		results, err := s.client.SearchHistory(ctx, syncclient.SearchParams{
			Query:          args.Query,
			ProjectID:      rc.ProjectID,
			GitFingerprint: rc.GitFingerprint,
			AgentType:      args.AgentType,
			Limit:          args.Limit,
		})
		if err == nil {
			return jsonToolResult(map[string]any{
				"mode":    "online",
				"results": results,
			})
		}
		if !syncclient.IsOfflineError(err) {
			return errorToolResult("search_history failed: " + err.Error())
		}
		s.logger.Printf("search_history online call failed (%v), falling back to local cache", err)
	}

	if s.store == nil {
		return errorToolResult("server unreachable and local cache unavailable")
	}
	results, err := s.store.SearchOffline(args.Query, rc.ProjectID, args.AgentType, args.Limit)
	if err != nil {
		return errorToolResult("offline search_history failed: " + err.Error())
	}
	return jsonToolResult(map[string]any{
		"mode":    "offline_cache",
		"results": results,
	})
}

func redactSlice(r *redactor.Redactor, in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	for i, item := range in {
		out[i], _ = r.Redact(item)
	}
	return out
}

func jsonToolResult(v any) toolCallResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errorToolResult("marshal tool response: " + err.Error())
	}
	return toolCallResult{
		Content: []toolCallContent{
			{Type: "text", Text: string(b)},
		},
	}
}

func errorToolResult(msg string) toolCallResult {
	return toolCallResult{
		IsError: true,
		Content: []toolCallContent{
			{Type: "text", Text: msg},
		},
	}
}
