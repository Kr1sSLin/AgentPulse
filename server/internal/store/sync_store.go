package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
)

// ==================== Notifications ====================

type NotificationInput struct {
	Kind       string
	Severity   string
	Title      string
	Body       string
	ProjectID  string
	DeviceID   string
	EntityType string
	EntityID   string
	DedupeKey  string
}

type NotificationFilter struct {
	SinceID    string
	UnreadOnly bool
	Limit      int
}

// InsertNotification creates a notification event idempotently when DedupeKey is provided.
func (s *Store) InsertNotification(ctx context.Context, in NotificationInput) error {
	if strings.TrimSpace(in.Kind) == "" || strings.TrimSpace(in.Title) == "" {
		return fmt.Errorf("%w: notification kind and title are required", ErrInvalidArgument)
	}
	severity := strings.TrimSpace(in.Severity)
	if severity == "" {
		severity = "info"
	}
	evID := s.NewULID()
	now := NowUTC()
	kind := strings.TrimSpace(in.Kind)
	title := strings.TrimSpace(in.Title)
	body := strings.TrimSpace(in.Body)
	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO notification_events(
			id, kind, severity, title, body, project_id, device_id,
			entity_type, entity_id, dedupe_key, is_read, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		evID, kind, severity, title, body,
		NullableString(in.ProjectID), NullableString(in.DeviceID),
		strings.TrimSpace(in.EntityType), strings.TrimSpace(in.EntityID),
		NullableString(in.DedupeKey), now,
	)
	if err != nil {
		return fmt.Errorf("insert notification: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected > 0 {
		s.fireNotificationHook(model.NotificationEvent{
			ID:         evID,
			Kind:       kind,
			Severity:   severity,
			Title:      title,
			Body:       body,
			ProjectID:  strings.TrimSpace(in.ProjectID),
			DeviceID:   strings.TrimSpace(in.DeviceID),
			EntityType: strings.TrimSpace(in.EntityType),
			EntityID:   strings.TrimSpace(in.EntityID),
			IsRead:     false,
			CreatedAt:  now,
		})
	}
	return nil
}

func (s *Store) ListNotifications(ctx context.Context, f NotificationFilter) ([]model.NotificationEvent, error) {
	var where []string
	var args []any
	if strings.TrimSpace(f.SinceID) != "" {
		where = append(where, "id > ?")
		args = append(args, strings.TrimSpace(f.SinceID))
	}
	if f.UnreadOnly {
		where = append(where, "is_read = 0")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}

	q := `
		SELECT id, kind, severity, title, body,
		       COALESCE(project_id, ''), COALESCE(device_id, ''),
		       entity_type, entity_id, is_read, COALESCE(read_at, ''), created_at
		FROM notification_events`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	if strings.TrimSpace(f.SinceID) != "" {
		q += " ORDER BY id ASC LIMIT ?"
	} else {
		q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	}
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	events := []model.NotificationEvent{}
	for rows.Next() {
		var ev model.NotificationEvent
		var isRead int
		if err := rows.Scan(
			&ev.ID, &ev.Kind, &ev.Severity, &ev.Title, &ev.Body,
			&ev.ProjectID, &ev.DeviceID, &ev.EntityType, &ev.EntityID,
			&isRead, &ev.ReadAt, &ev.CreatedAt,
		); err != nil {
			return nil, err
		}
		ev.IsRead = isRead != 0
		events = append(events, ev)
	}
	return events, rows.Err()
}

func (s *Store) MarkNotificationsRead(ctx context.Context, ids []string, markAll bool) (int64, error) {
	now := NowUTC()
	if markAll {
		res, err := s.db.ExecContext(ctx, `UPDATE notification_events SET is_read = 1, read_at = ? WHERE is_read = 0`, now)
		if err != nil {
			return 0, fmt.Errorf("mark all notifications read: %w", err)
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	if len(ids) == 0 {
		return 0, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, now)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	q := fmt.Sprintf(`UPDATE notification_events SET is_read = 1, read_at = ? WHERE is_read = 0 AND id IN (%s)`, strings.Join(placeholders, ","))
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, fmt.Errorf("mark notifications read: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) CountUnreadNotifications(ctx context.Context) (int, error) {
	var cnt int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM notification_events WHERE is_read = 0`).Scan(&cnt); err != nil {
		return 0, err
	}
	return cnt, nil
}

// ==================== Sync Push & Pull ====================

// ProcessSyncPush processes an idempotent sync batch from a device daemon.
func (s *Store) ProcessSyncPush(ctx context.Context, deviceID string, req *model.SyncPushRequest) (*model.SyncPushResponse, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: empty sync push payload", ErrInvalidArgument)
	}

	batchID := strings.TrimSpace(req.BatchID)
	if batchID == "" {
		batchID = s.NewULID()
	}

	resp := &model.SyncPushResponse{
		AcceptedBatchID:  batchID,
		ServerTime:       NowUTC(),
		DeviceID:         deviceID,
		ResolvedProjects: make(map[string]string),
		Conflicts:        []model.SyncConflict{},
	}

	recordResolved := func(fp, localPath, projectID string) {
		if projectID == "" {
			return
		}
		if normFP := model.NormalizeGitFingerprint(fp); normFP != "" {
			resp.ResolvedProjects[normFP] = projectID
		} else if normPath := model.NormalizeLocalPath(localPath); normPath != "" {
			resp.ResolvedProjects[normPath] = projectID
		}
	}

	// 1. Process project_hints first so paths/fingerprints resolve cleanly for downstream records.
	for _, hint := range req.ProjectHints {
		if strings.TrimSpace(hint.GitFingerprint) == "" && strings.TrimSpace(hint.LocalPath) == "" {
			continue
		}
		p, err := s.ResolveOrCreateProject(ctx, "", hint.GitFingerprint, deviceID, hint.LocalPath, hint.Name)
		if err != nil {
			return nil, fmt.Errorf("resolve project hint %q: %w", hint.LocalPath, err)
		}
		recordResolved(hint.GitFingerprint, hint.LocalPath, p.ID)
	}

	// 2. Update device telemetry & heartbeat.
	activeProjectID := ""
	if req.DeviceMeta != nil && (strings.TrimSpace(req.DeviceMeta.ActiveProjectGitFingerprint) != "" || strings.TrimSpace(req.DeviceMeta.ActiveLocalPath) != "") {
		if p, err := s.ResolveOrCreateProject(ctx, "", req.DeviceMeta.ActiveProjectGitFingerprint, deviceID, req.DeviceMeta.ActiveLocalPath, ""); err == nil && p != nil {
			activeProjectID = p.ID
			recordResolved(req.DeviceMeta.ActiveProjectGitFingerprint, req.DeviceMeta.ActiveLocalPath, p.ID)
		}
	}
	if deviceID != "" {
		if err := s.UpdateDeviceMeta(ctx, deviceID, req.DeviceMeta, activeProjectID); err != nil {
			return nil, fmt.Errorf("update device metadata: %w", err)
		}
	}

	// 3. Process task_mutations (idempotent by event_id, field-level LWW on version mismatch).
	for _, tm := range req.TaskMutations {
		projID := strings.TrimSpace(tm.ProjectID)
		if projID == "" && (strings.TrimSpace(tm.ProjectGitFingerprint) != "" || strings.TrimSpace(tm.LocalPath) != "") {
			p, err := s.ResolveOrCreateProject(ctx, "", tm.ProjectGitFingerprint, deviceID, tm.LocalPath, "")
			if err != nil {
				return nil, fmt.Errorf("resolve project for task mutation %s: %w", tm.EventID, err)
			}
			projID = p.ID
			recordResolved(tm.ProjectGitFingerprint, tm.LocalPath, p.ID)
		}
		processed, conflicts, err := s.ApplySyncTaskMutation(ctx, batchID, deviceID, projID, tm)
		if err != nil {
			return nil, fmt.Errorf("apply task mutation %s: %w", tm.EventID, err)
		}
		if processed {
			resp.Processed.TaskMutations++
		}
		if len(conflicts) > 0 {
			resp.Conflicts = append(resp.Conflicts, conflicts...)
		}
	}

	// 4. Process session_deltas before handoffs so handoffs can link session_id immediately when both arrive together.
	for _, sd := range req.SessionDeltas {
		projID := strings.TrimSpace(sd.ProjectID)
		if projID != "" {
			if _, err := s.GetProjectByID(ctx, projID); errors.Is(err, ErrNotFound) {
				projID = ""
			}
		}
		if projID == "" && (strings.TrimSpace(sd.ProjectGitFingerprint) != "" || strings.TrimSpace(sd.LocalPath) != "") {
			p, err := s.ResolveOrCreateProject(ctx, "", sd.ProjectGitFingerprint, deviceID, sd.LocalPath, "")
			if err != nil {
				return nil, fmt.Errorf("resolve project for session %s: %w", sd.ExternalSessionID, err)
			}
			projID = p.ID
			recordResolved(sd.ProjectGitFingerprint, sd.LocalPath, p.ID)
		}
		processed, msgsInserted, err := s.UpsertSessionDelta(ctx, batchID, deviceID, projID, sd)
		if err != nil {
			return nil, fmt.Errorf("ingest session delta %s: %w", sd.ExternalSessionID, err)
		}
		if processed {
			resp.Processed.Sessions++
		}
		resp.Processed.Messages += msgsInserted
	}

	// 5. Process handoffs idempotently by ID.
	for _, ho := range req.Handoffs {
		projID := strings.TrimSpace(ho.ProjectID)
		if projID != "" {
			if _, err := s.GetProjectByID(ctx, projID); errors.Is(err, ErrNotFound) {
				projID = ""
			}
		}
		if projID == "" {
			p, err := s.ResolveOrCreateProject(ctx, "", ho.ProjectGitFingerprint, deviceID, ho.LocalPath, "")
			if err != nil {
				return nil, fmt.Errorf("resolve project for handoff %s: %w", ho.ID, err)
			}
			projID = p.ID
			recordResolved(ho.ProjectGitFingerprint, ho.LocalPath, p.ID)
		}
		_, created, err := s.CreateHandoff(ctx, CreateHandoffInput{
			ID:                ho.ID,
			ProjectID:         projID,
			DeviceID:          deviceID,
			SessionID:         ho.SessionID,
			SessionExternalID: ho.SessionExternalID,
			AgentType:         ho.AgentType,
			Source:            ho.Source,
			Summary:           ho.Summary,
			CompletedItems:    ho.CompletedItems,
			NextSteps:         ho.NextSteps,
			Blockers:          ho.Blockers,
			GitBranch:         ho.GitBranch,
			GitCommit:         ho.GitCommit,
			TouchedFiles:      ho.TouchedFiles,
			CreatedAt:         ho.CreatedAt,
		})
		if err != nil {
			return nil, fmt.Errorf("ingest handoff %s: %w", ho.ID, err)
		}
		if created {
			resp.Processed.Handoffs++
		}
	}

	resp.ServerTime = NowUTC()
	return resp, nil
}

// ProcessSyncPull returns catalog state updated at or after since (or full snapshot if since is empty).
func (s *Store) ProcessSyncPull(ctx context.Context, deviceID, since string) (*model.SyncPullResponse, error) {
	sinceNorm := ""
	if strings.TrimSpace(since) != "" {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(since)); err == nil {
			sinceNorm = t.UTC().Format(time.RFC3339)
		} else if t, err := time.Parse(time.RFC3339, strings.TrimSpace(since)); err == nil {
			sinceNorm = t.UTC().Format(time.RFC3339)
		} else {
			return nil, fmt.Errorf("%w: invalid since timestamp %q (expected RFC3339)", ErrInvalidArgument, since)
		}
	}

	resp := &model.SyncPullResponse{
		ServerTime:      NowUTC(),
		Projects:        []model.Project{},
		ProjectBindings: []model.ProjectBinding{},
		Milestones:      []model.Milestone{},
		Tasks:           []model.Task{},
		Handoffs:        []model.HandoffSnapshot{},
	}

	// Projects
	{
		q := `SELECT id, name, description, git_fingerprint, status, color, created_at, updated_at FROM projects`
		var args []any
		if sinceNorm != "" {
			q += ` WHERE updated_at >= ?`
			args = append(args, sinceNorm)
		}
		q += ` ORDER BY updated_at ASC`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("pull projects: %w", err)
		}
		for rows.Next() {
			p, err := scanProject(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			resp.Projects = append(resp.Projects, *p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// Project bindings (scoped to calling device if deviceID is set)
	{
		var where []string
		var args []any
		if deviceID != "" {
			where = append(where, "device_id = ?")
			args = append(args, deviceID)
		}
		if sinceNorm != "" {
			where = append(where, "updated_at >= ?")
			args = append(args, sinceNorm)
		}
		q := `SELECT id, project_id, device_id, local_path, git_fingerprint, created_at, updated_at FROM project_bindings`
		if len(where) > 0 {
			q += " WHERE " + strings.Join(where, " AND ")
		}
		q += " ORDER BY updated_at ASC"
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("pull project bindings: %w", err)
		}
		for rows.Next() {
			b, err := scanProjectBinding(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			resp.ProjectBindings = append(resp.ProjectBindings, *b)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// Milestones
	{
		q := `SELECT id, project_id, title, description, status, start_date, due_date, progress_pct, sort_order, created_at, updated_at FROM milestones`
		var args []any
		if sinceNorm != "" {
			q += ` WHERE updated_at >= ?`
			args = append(args, sinceNorm)
		}
		q += ` ORDER BY updated_at ASC`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("pull milestones: %w", err)
		}
		for rows.Next() {
			m, err := scanMilestone(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			resp.Milestones = append(resp.Milestones, *m)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// Tasks
	{
		q := `SELECT ` + taskSelectCols + ` FROM tasks`
		var args []any
		if sinceNorm != "" {
			q += ` WHERE updated_at >= ?`
			args = append(args, sinceNorm)
		}
		q += ` ORDER BY updated_at ASC`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("pull tasks: %w", err)
		}
		for rows.Next() {
			t, _, err := scanTaskWithMeta(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			resp.Tasks = append(resp.Tasks, *t)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	// Recent Handoffs
	{
		q := `SELECT ` + handoffSelectCols + ` FROM handoff_snapshots`
		var args []any
		if sinceNorm != "" {
			q += ` WHERE created_at >= ?`
			args = append(args, sinceNorm)
		}
		q += ` ORDER BY created_at DESC LIMIT 100`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("pull handoffs: %w", err)
		}
		for rows.Next() {
			h, err := scanHandoff(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			resp.Handoffs = append(resp.Handoffs, *h)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}

	return resp, nil
}

// ==================== MCP Brief ====================

// GetMCPBrief returns the project brief (active milestones, tasks, last 3 handoffs, active devices).
func (s *Store) GetMCPBrief(ctx context.Context, projectID, gitFingerprint, deviceID, localPath string) (*model.MCPBriefResponse, error) {
	resp := &model.MCPBriefResponse{
		ActiveMilestones: []model.Milestone{},
		Tasks:            []model.Task{},
		RecentHandoffs:   []model.HandoffSnapshot{},
		ActiveDevices:    []model.Device{},
	}

	hasFilter := strings.TrimSpace(projectID) != "" || strings.TrimSpace(gitFingerprint) != "" || strings.TrimSpace(localPath) != ""
	var resolvedProjectID string
	if hasFilter {
		p, err := s.FindProject(ctx, projectID, gitFingerprint, deviceID, localPath)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				// Graceful empty brief for not-yet-synced repository
				devices, _ := s.ListDevices(ctx)
				resp.ActiveDevices = filterActiveDevices(devices, "")
				return resp, nil
			}
			return nil, err
		}
		resp.Project = p
		resolvedProjectID = p.ID
	}

	milestones, err := s.ListMilestones(ctx, resolvedProjectID, "")
	if err != nil {
		return nil, err
	}
	for _, m := range milestones {
		if m.Status == model.MilestoneStatusActive || m.Status == model.MilestoneStatusPlanned {
			resp.ActiveMilestones = append(resp.ActiveMilestones, m)
		}
	}

	tasks, err := s.ListTasks(ctx, TaskFilter{ProjectID: resolvedProjectID})
	if err != nil {
		return nil, err
	}
	// Prioritize non-done tasks, keeping brief concise while still showing recent done if few open tasks exist.
	for _, t := range tasks {
		if t.Status != model.TaskStatusDone {
			resp.Tasks = append(resp.Tasks, t)
		}
	}
	if len(resp.Tasks) == 0 && len(tasks) > 0 {
		limit := min(5, len(tasks))
		resp.Tasks = tasks[:limit]
	}

	handoffs, err := s.ListHandoffs(ctx, HandoffFilter{ProjectID: resolvedProjectID, Limit: 3})
	if err != nil {
		return nil, err
	}
	resp.RecentHandoffs = handoffs

	devices, err := s.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	resp.ActiveDevices = filterActiveDevices(devices, resolvedProjectID)
	return resp, nil
}

func filterActiveDevices(devices []model.Device, projectID string) []model.Device {
	out := []model.Device{}
	for _, d := range devices {
		if d.Status == model.DeviceStatusRevoked {
			continue
		}
		if projectID != "" && d.ActiveProjectID != "" && d.ActiveProjectID != projectID {
			continue
		}
		out = append(out, d)
	}
	return out
}

// ==================== Dashboard Overview & Timeline ====================

func (s *Store) GetDashboardOverview(ctx context.Context) (*model.DashboardOverviewResponse, error) {
	_ = s.CheckMilestoneNotifications(ctx)

	devices, err := s.ListDevices(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := s.ListProjects(ctx, "", "")
	if err != nil {
		return nil, err
	}
	allTasks, err := s.ListTasks(ctx, TaskFilter{})
	if err != nil {
		return nil, err
	}
	allMilestones, err := s.ListMilestones(ctx, "", "")
	if err != nil {
		return nil, err
	}
	recentHandoffs, err := s.ListHandoffs(ctx, HandoffFilter{Limit: 10})
	if err != nil {
		return nil, err
	}
	unreadNotifs, err := s.CountUnreadNotifications(ctx)
	if err != nil {
		return nil, err
	}

	// Build project progress cards
	cardByID := make(map[string]*model.ProjectProgressCard, len(projects))
	cardOrder := make([]string, 0, len(projects))
	for _, p := range projects {
		c := &model.ProjectProgressCard{Project: p}
		cardByID[p.ID] = c
		cardOrder = append(cardOrder, p.ID)
	}

	blockedTasks := []model.Task{}
	openTasks := 0
	for _, t := range allTasks {
		if t.Status != model.TaskStatusDone {
			openTasks++
		}
		if t.Status == model.TaskStatusBlocked {
			blockedTasks = append(blockedTasks, t)
		}
		if c, ok := cardByID[t.ProjectID]; ok {
			c.TotalTasks++
			switch t.Status {
			case model.TaskStatusDone:
				c.DoneTasks++
			case model.TaskStatusInProgress:
				c.InProgressTasks++
			case model.TaskStatusBlocked:
				c.BlockedTasks++
			default:
				c.TodoTasks++
			}
			if t.UpdatedAt > c.LastActivityAt {
				c.LastActivityAt = t.UpdatedAt
			}
		}
	}

	for _, m := range allMilestones {
		if m.Status == model.MilestoneStatusActive || m.Status == model.MilestoneStatusPlanned {
			if c, ok := cardByID[m.ProjectID]; ok {
				c.ActiveMilestones++
			}
		}
	}

	// Session & Handoff counts per project
	if rows, err := s.db.QueryContext(ctx, `SELECT project_id, COUNT(1), MAX(last_active_at) FROM agent_sessions WHERE project_id IS NOT NULL GROUP BY project_id`); err == nil {
		for rows.Next() {
			var pid, maxTS string
			var cnt int
			if rows.Scan(&pid, &cnt, &maxTS) == nil {
				if c, ok := cardByID[pid]; ok {
					c.SessionCount = cnt
					if maxTS > c.LastActivityAt {
						c.LastActivityAt = maxTS
					}
				}
			}
		}
		rows.Close()
	}
	if rows, err := s.db.QueryContext(ctx, `SELECT project_id, COUNT(1), MAX(created_at) FROM handoff_snapshots GROUP BY project_id`); err == nil {
		for rows.Next() {
			var pid, maxTS string
			var cnt int
			if rows.Scan(&pid, &cnt, &maxTS) == nil {
				if c, ok := cardByID[pid]; ok {
					c.HandoffCount = cnt
					if maxTS > c.LastActivityAt {
						c.LastActivityAt = maxTS
					}
				}
			}
		}
		rows.Close()
	}

	projectCards := make([]model.ProjectProgressCard, 0, len(cardOrder))
	for _, pid := range cardOrder {
		c := cardByID[pid]
		if c.TotalTasks > 0 {
			c.ProgressPct = (c.DoneTasks * 100) / c.TotalTasks
		}
		projectCards = append(projectCards, *c)
	}

	// Extract handoff blockers from recent handoffs
	handoffBlockers := []model.HandoffBlocker{}
	for _, h := range recentHandoffs {
		for _, b := range h.Blockers {
			if strings.TrimSpace(b) != "" {
				handoffBlockers = append(handoffBlockers, model.HandoffBlocker{
					HandoffID: h.ID,
					ProjectID: h.ProjectID,
					DeviceID:  h.DeviceID,
					AgentType: h.AgentType,
					Blocker:   b,
					CreatedAt: h.CreatedAt,
				})
			}
		}
	}

	// 30-day UTC activity heatmap
	heatmap, err := s.buildActivityHeatmap(ctx, 30)
	if err != nil {
		return nil, err
	}

	onlineDevices := 0
	for _, d := range devices {
		if d.Status == model.DeviceStatusOnline {
			onlineDevices++
		}
	}

	return &model.DashboardOverviewResponse{
		ServerTime: NowUTC(),
		Devices:    devices,
		Projects:   projectCards,
		Blockers: model.DashboardBlockers{
			BlockedTasks:    blockedTasks,
			HandoffBlockers: handoffBlockers,
		},
		ActivityHeatmap: heatmap,
		RecentHandoffs:  recentHandoffs,
		Summary: model.DashboardSummary{
			TotalProjects:       len(projects),
			OnlineDevices:       onlineDevices,
			TotalDevices:        len(devices),
			OpenTasks:           openTasks,
			BlockedTasks:        len(blockedTasks),
			UnreadNotifications: unreadNotifs,
		},
	}, nil
}

func (s *Store) buildActivityHeatmap(ctx context.Context, days int) ([]model.ActivityDay, error) {
	if days <= 0 {
		days = 30
	}
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -(days - 1))
	startStr := start.Format(time.RFC3339)

	byDate := make(map[string]*model.ActivityDay, days)
	result := make([]model.ActivityDay, days)
	for i := 0; i < days; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		result[i] = model.ActivityDay{Date: d}
		byDate[d] = &result[i]
	}

	countByDay := func(query string, apply func(day *model.ActivityDay, n int)) error {
		rows, err := s.db.QueryContext(ctx, query, startStr)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d string
			var cnt int
			if err := rows.Scan(&d, &cnt); err != nil {
				return err
			}
			if item, ok := byDate[d]; ok {
				apply(item, cnt)
				item.Count += cnt
			}
		}
		return rows.Err()
	}

	if err := countByDay(`SELECT substr(last_active_at, 1, 10), COUNT(1) FROM agent_sessions WHERE last_active_at >= ? GROUP BY substr(last_active_at, 1, 10)`,
		func(day *model.ActivityDay, n int) { day.Sessions += n }); err != nil {
		return nil, err
	}
	if err := countByDay(`SELECT substr(created_at, 1, 10), COUNT(1) FROM handoff_snapshots WHERE created_at >= ? GROUP BY substr(created_at, 1, 10)`,
		func(day *model.ActivityDay, n int) { day.Handoffs += n }); err != nil {
		return nil, err
	}
	if err := countByDay(`SELECT substr(created_at, 1, 10), COUNT(1) FROM task_events WHERE created_at >= ? GROUP BY substr(created_at, 1, 10)`,
		func(day *model.ActivityDay, n int) { day.TaskEvents += n }); err != nil {
		return nil, err
	}

	return result, nil
}

func (s *Store) GetTimeline(ctx context.Context, projectID string, activityLimit int) (*model.TimelineResponse, error) {
	if activityLimit <= 0 {
		activityLimit = 50
	}
	if activityLimit > 200 {
		activityLimit = 200
	}

	var projects []model.Project
	var err error
	if projectID != "" {
		p, err := s.GetProjectByID(ctx, projectID)
		if err != nil {
			return nil, err
		}
		projects = []model.Project{*p}
	} else {
		projects, err = s.ListProjects(ctx, "", "")
		if err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	timelineProjects := make([]model.TimelineProject, 0, len(projects))
	for _, p := range projects {
		milestones, err := s.ListMilestones(ctx, p.ID, "")
		if err != nil {
			return nil, err
		}
		tasks, err := s.ListTasks(ctx, TaskFilter{ProjectID: p.ID})
		if err != nil {
			return nil, err
		}

		tasksByMilestone := make(map[string][]model.Task)
		unassigned := []model.Task{}
		for _, t := range tasks {
			if t.MilestoneID == "" {
				unassigned = append(unassigned, t)
			} else {
				tasksByMilestone[t.MilestoneID] = append(tasksByMilestone[t.MilestoneID], t)
			}
		}

		tMilestones := make([]model.TimelineMilestone, 0, len(milestones))
		for _, m := range milestones {
			mTasks := tasksByMilestone[m.ID]
			if mTasks == nil {
				mTasks = []model.Task{}
			}
			isOverdue := false
			if m.Status != model.MilestoneStatusCompleted && m.Status != model.MilestoneStatusCancelled {
				if due, ok := parseDueDate(m.DueDate); ok && due.Before(today) {
					isOverdue = true
				}
			}
			tMilestones = append(tMilestones, model.TimelineMilestone{
				Milestone: m,
				IsOverdue: isOverdue,
				Tasks:     mTasks,
			})
		}

		timelineProjects = append(timelineProjects, model.TimelineProject{
			Project:         p,
			Milestones:      tMilestones,
			UnassignedTasks: unassigned,
		})
	}

	// Build unified chronological activity feed (handoffs + sessions + task_events)
	activities := []model.TimelineItem{}
	handoffs, _ := s.ListHandoffs(ctx, HandoffFilter{ProjectID: projectID, Limit: activityLimit})
	for _, h := range handoffs {
		activities = append(activities, model.TimelineItem{
			ID:        h.ID,
			Kind:      "handoff",
			ProjectID: h.ProjectID,
			DeviceID:  h.DeviceID,
			AgentType: h.AgentType,
			Title:     "Handoff (" + h.Source + ")",
			Summary:   h.Summary,
			Timestamp: h.CreatedAt,
		})
	}
	sessions, _ := s.ListSessions(ctx, SessionFilter{ProjectID: projectID, Limit: activityLimit})
	for _, sess := range sessions {
		title := sess.Title
		if title == "" {
			title = sess.AgentType + " session"
		}
		activities = append(activities, model.TimelineItem{
			ID:        sess.ID,
			Kind:      "session",
			ProjectID: sess.ProjectID,
			DeviceID:  sess.DeviceID,
			AgentType: sess.AgentType,
			Title:     title,
			Summary:   fmt.Sprintf("%d messages (%s)", sess.MessageCount, sess.AgentType),
			Timestamp: sess.LastActiveAt,
		})
	}

	// Task events
	{
		q := `
			SELECT e.id, t.project_id, COALESCE(e.device_id, ''), e.event_type, t.title, e.note, e.created_at
			FROM task_events e
			JOIN tasks t ON t.id = e.task_id`
		var args []any
		if projectID != "" {
			q += ` WHERE t.project_id = ?`
			args = append(args, projectID)
		}
		q += ` ORDER BY e.created_at DESC LIMIT ?`
		args = append(args, activityLimit)
		if rows, err := s.db.QueryContext(ctx, q, args...); err == nil {
			for rows.Next() {
				var id, pid, devID, evType, title, note, createdAt string
				if rows.Scan(&id, &pid, &devID, &evType, &title, &note, &createdAt) == nil {
					summary := note
					if summary == "" {
						summary = "Task " + evType
					}
					activities = append(activities, model.TimelineItem{
						ID:        id,
						Kind:      "task_event",
						ProjectID: pid,
						DeviceID:  devID,
						Title:     title,
						Summary:   summary,
						Timestamp: createdAt,
					})
				}
			}
			rows.Close()
		}
	}

	// Sort activities descending by timestamp
	for i := 0; i < len(activities); i++ {
		for j := i + 1; j < len(activities); j++ {
			if activities[j].Timestamp > activities[i].Timestamp {
				activities[i], activities[j] = activities[j], activities[i]
			}
		}
	}
	if len(activities) > activityLimit {
		activities = activities[:activityLimit]
	}

	return &model.TimelineResponse{
		ServerTime: NowUTC(),
		Projects:   timelineProjects,
		Activities: activities,
	}, nil
}
