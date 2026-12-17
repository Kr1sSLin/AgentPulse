package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/store"
)

// ==================== Projects & Bindings ====================

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projects, err := s.store.ListProjects(r.Context(), strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("git_fingerprint")))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projects": projects,
	})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Description    string `json:"description"`
		GitFingerprint string `json:"git_fingerprint"`
		Status         string `json:"status"`
		Color          string `json:"color"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	proj, err := s.store.CreateProject(r.Context(), store.CreateProjectInput{
		ID:             req.ID,
		Name:           req.Name,
		Description:    req.Description,
		GitFingerprint: req.GitFingerprint,
		Status:         req.Status,
		Color:          req.Color,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("project.created", proj)
	writeJSON(w, http.StatusCreated, map[string]any{
		"project": proj,
	})
}

func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name           *string `json:"name"`
		Description    *string `json:"description"`
		GitFingerprint *string `json:"git_fingerprint"`
		Status         *string `json:"status"`
		Color          *string `json:"color"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	proj, err := s.store.UpdateProject(r.Context(), id, store.UpdateProjectInput{
		Name:           req.Name,
		Description:    req.Description,
		GitFingerprint: req.GitFingerprint,
		Status:         req.Status,
		Color:          req.Color,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("project.updated", proj)
	writeJSON(w, http.StatusOK, map[string]any{
		"project": proj,
	})
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteProject(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("project.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleListProjectBindings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	bindings, err := s.store.ListProjectBindings(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bindings": bindings,
	})
}

func (s *Server) handleCreateProjectBinding(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req struct {
		DeviceID       string `json:"device_id"`
		LocalPath      string `json:"local_path"`
		GitFingerprint string `json:"git_fingerprint"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	b, err := s.store.UpsertProjectBinding(r.Context(), projectID, req.DeviceID, req.LocalPath, req.GitFingerprint)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"binding": b,
	})
}

func (s *Server) handleDeleteProjectBinding(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	bindingID := r.PathValue("bindingId")
	if err := s.store.DeleteProjectBinding(r.Context(), projectID, bindingID); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": bindingID})
}

// ==================== Milestones ====================

func (s *Server) handleListMilestones(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	milestones, err := s.store.ListMilestones(r.Context(), strings.TrimSpace(q.Get("project_id")), strings.TrimSpace(q.Get("status")))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"milestones": milestones,
	})
}

func (s *Server) handleCreateMilestone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID   string `json:"project_id"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Status      string `json:"status"`
		StartDate   string `json:"start_date"`
		DueDate     string `json:"due_date"`
		ProgressPct int    `json:"progress_pct"`
		SortOrder   int    `json:"sort_order"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	m, err := s.store.CreateMilestone(r.Context(), store.CreateMilestoneInput{
		ProjectID:   req.ProjectID,
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		StartDate:   req.StartDate,
		DueDate:     req.DueDate,
		ProgressPct: req.ProgressPct,
		SortOrder:   req.SortOrder,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("milestone.created", m)
	writeJSON(w, http.StatusCreated, map[string]any{
		"milestone": m,
	})
}

func (s *Server) handleUpdateMilestone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		StartDate   *string `json:"start_date"`
		DueDate     *string `json:"due_date"`
		ProgressPct *int    `json:"progress_pct"`
		SortOrder   *int    `json:"sort_order"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	m, err := s.store.UpdateMilestone(r.Context(), id, store.UpdateMilestoneInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		StartDate:   req.StartDate,
		DueDate:     req.DueDate,
		ProgressPct: req.ProgressPct,
		SortOrder:   req.SortOrder,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("milestone.updated", m)
	writeJSON(w, http.StatusOK, map[string]any{
		"milestone": m,
	})
}

func (s *Server) handleDeleteMilestone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteMilestone(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("milestone.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// ==================== Tasks ====================

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectID := strings.TrimSpace(q.Get("project_id"))
	gitFP := strings.TrimSpace(q.Get("git_fingerprint"))
	localPath := strings.TrimSpace(q.Get("local_path"))

	if projectID == "" && (gitFP != "" || localPath != "") {
		deviceID := ""
		if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
			deviceID = p.DeviceID
		}
		proj, err := s.store.FindProject(r.Context(), "", gitFP, deviceID, localPath)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeJSON(w, http.StatusOK, map[string]any{"tasks": []any{}})
				return
			}
			writeStoreError(w, err)
			return
		}
		projectID = proj.ID
	}

	tasks, err := s.store.ListTasks(r.Context(), store.TaskFilter{
		ProjectID:      projectID,
		MilestoneID:    strings.TrimSpace(q.Get("milestone_id")),
		Status:         strings.TrimSpace(q.Get("status")),
		Priority:       strings.TrimSpace(q.Get("priority")),
		TargetDeviceID: strings.TrimSpace(q.Get("target_device_id")),
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks": tasks,
	})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID                    string `json:"id"`
		ProjectID             string `json:"project_id"`
		ProjectGitFingerprint string `json:"project_git_fingerprint"`
		LocalPath             string `json:"local_path"`
		MilestoneID           string `json:"milestone_id"`
		Title                 string `json:"title"`
		Description           string `json:"description"`
		Status                string `json:"status"`
		Priority              string `json:"priority"`
		ProgressPct           int    `json:"progress_pct"`
		TargetDeviceID        string `json:"target_device_id"`
		StartDate             string `json:"start_date"`
		DueDate               string `json:"due_date"`
		Note                  string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}

	actorType := "user"
	actorDeviceID := ""
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		actorType = "device"
		actorDeviceID = p.DeviceID
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" && (strings.TrimSpace(req.ProjectGitFingerprint) != "" || strings.TrimSpace(req.LocalPath) != "") {
		proj, err := s.store.ResolveOrCreateProject(r.Context(), "", req.ProjectGitFingerprint, actorDeviceID, req.LocalPath, "")
		if err != nil {
			writeStoreError(w, err)
			return
		}
		projectID = proj.ID
	}

	t, err := s.store.CreateTask(r.Context(), store.CreateTaskInput{
		ID:             req.ID,
		ProjectID:      projectID,
		MilestoneID:    req.MilestoneID,
		Title:          req.Title,
		Description:    req.Description,
		Status:         req.Status,
		Priority:       req.Priority,
		ProgressPct:    req.ProgressPct,
		TargetDeviceID: req.TargetDeviceID,
		StartDate:      req.StartDate,
		DueDate:        req.DueDate,
		Note:           req.Note,
		ActorType:      actorType,
		ActorDeviceID:  actorDeviceID,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("task.created", t)
	writeJSON(w, http.StatusCreated, map[string]any{
		"task": t,
	})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		MilestoneID     *string `json:"milestone_id"`
		Title           *string `json:"title"`
		Description     *string `json:"description"`
		Status          *string `json:"status"`
		Priority        *string `json:"priority"`
		ProgressPct     *int    `json:"progress_pct"`
		TargetDeviceID  *string `json:"target_device_id"`
		StartDate       *string `json:"start_date"`
		DueDate         *string `json:"due_date"`
		Note            string  `json:"note"`
		ExpectedVersion *int    `json:"expected_version"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}

	actorType := "user"
	actorDeviceID := ""
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		actorType = "device"
		actorDeviceID = p.DeviceID
	}

	t, err := s.store.UpdateTask(r.Context(), id, store.UpdateTaskInput{
		MilestoneID:     req.MilestoneID,
		Title:           req.Title,
		Description:     req.Description,
		Status:          req.Status,
		Priority:        req.Priority,
		ProgressPct:     req.ProgressPct,
		TargetDeviceID:  req.TargetDeviceID,
		StartDate:       req.StartDate,
		DueDate:         req.DueDate,
		Note:            req.Note,
		ExpectedVersion: req.ExpectedVersion,
		ActorType:       actorType,
		ActorDeviceID:   actorDeviceID,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("task.updated", t)
	writeJSON(w, http.StatusOK, map[string]any{
		"task": t,
	})
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteTask(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("task.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// ==================== Handoffs ====================

func (s *Server) handleListHandoffs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.store.ListHandoffs(r.Context(), store.HandoffFilter{
		ProjectID: strings.TrimSpace(q.Get("project_id")),
		DeviceID:  strings.TrimSpace(q.Get("device_id")),
		AgentType: strings.TrimSpace(q.Get("agent_type")),
		Limit:     parseIntQuery(r, "limit", 20),
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"handoffs": list,
	})
}

func (s *Server) handleCreateHandoff(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID                    string   `json:"id"`
		ProjectID             string   `json:"project_id"`
		ProjectGitFingerprint string   `json:"project_git_fingerprint"`
		LocalPath             string   `json:"local_path"`
		DeviceID              string   `json:"device_id"`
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
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}

	deviceID := strings.TrimSpace(req.DeviceID)
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		deviceID = p.DeviceID
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" && (strings.TrimSpace(req.ProjectGitFingerprint) != "" || strings.TrimSpace(req.LocalPath) != "") {
		proj, err := s.store.ResolveOrCreateProject(r.Context(), "", req.ProjectGitFingerprint, deviceID, req.LocalPath, "")
		if err != nil {
			writeStoreError(w, err)
			return
		}
		projectID = proj.ID
	}

	h, created, err := s.store.CreateHandoff(r.Context(), store.CreateHandoffInput{
		ID:                req.ID,
		ProjectID:         projectID,
		DeviceID:          deviceID,
		SessionID:         req.SessionID,
		SessionExternalID: req.SessionExternalID,
		AgentType:         req.AgentType,
		Source:            req.Source,
		Summary:           req.Summary,
		CompletedItems:    req.CompletedItems,
		NextSteps:         req.NextSteps,
		Blockers:          req.Blockers,
		GitBranch:         req.GitBranch,
		GitCommit:         req.GitCommit,
		TouchedFiles:      req.TouchedFiles,
		CreatedAt:         req.CreatedAt,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.broker.Publish("handoff.created", h)
	}
	writeJSON(w, status, map[string]any{
		"handoff": h,
	})
}

// ==================== Sessions & Search ====================

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.store.ListSessions(r.Context(), store.SessionFilter{
		ProjectID: strings.TrimSpace(q.Get("project_id")),
		DeviceID:  strings.TrimSpace(q.Get("device_id")),
		AgentType: strings.TrimSpace(q.Get("agent_type")),
		Limit:     parseIntQuery(r, "limit", 50),
		Offset:    parseIntQuery(r, "offset", 0),
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": list,
	})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSessionByID(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	rawFiles, _ := s.store.ListSessionRawFiles(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"session":   sess,
		"raw_files": rawFiles,
	})
}

func (s *Server) handleListSessionMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	msgs, err := s.store.ListSessionMessages(
		r.Context(),
		id,
		parseIntQuery(r, "after_seq", 0),
		parseIntQuery(r, "limit", 200),
	)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": msgs,
	})
}

func (s *Server) handleDownloadSessionRaw(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSessionByID(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "raw"
	}
	if format != "raw" && format != "zst" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "format must be 'raw' or 'zst'")
		return
	}
	reqFile := strings.TrimSpace(r.URL.Query().Get("filename"))
	resolvedName, err := s.store.GetSessionRawFilename(r.Context(), id, reqFile)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	downloadName := resolvedName
	if format == "zst" {
		downloadName = resolvedName + ".zst"
		w.Header().Set("Content-Type", "application/zstd")
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", downloadName))
	w.WriteHeader(http.StatusOK)

	_, _ = s.store.StreamSessionRaw(r.Context(), id, resolvedName, format, w)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	projectID := strings.TrimSpace(q.Get("project_id"))
	gitFP := strings.TrimSpace(q.Get("git_fingerprint"))
	if projectID == "" && gitFP != "" {
		deviceID := ""
		if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
			deviceID = p.DeviceID
		}
		if proj, err := s.store.FindProject(r.Context(), "", gitFP, deviceID, ""); err == nil && proj != nil {
			projectID = proj.ID
		}
	}
	resp, err := s.store.Search(r.Context(), store.SearchFilter{
		Query:     strings.TrimSpace(q.Get("q")),
		ProjectID: projectID,
		AgentType: strings.TrimSpace(q.Get("agent_type")),
		DeviceID:  strings.TrimSpace(q.Get("device_id")),
		Limit:     parseIntQuery(r, "limit", 20),
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
