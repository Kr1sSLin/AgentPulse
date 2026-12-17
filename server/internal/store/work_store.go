package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
)

// ==================== Milestones ====================

type CreateMilestoneInput struct {
	ProjectID   string
	Title       string
	Description string
	Status      string
	StartDate   string
	DueDate     string
	ProgressPct int
	SortOrder   int
}

type UpdateMilestoneInput struct {
	Title       *string
	Description *string
	Status      *string
	StartDate   *string
	DueDate     *string
	ProgressPct *int
	SortOrder   *int
}

func scanMilestone(scanner interface {
	Scan(dest ...any) error
}) (*model.Milestone, error) {
	m := &model.Milestone{}
	err := scanner.Scan(
		&m.ID, &m.ProjectID, &m.Title, &m.Description, &m.Status,
		&m.StartDate, &m.DueDate, &m.ProgressPct, &m.SortOrder, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) CreateMilestone(ctx context.Context, in CreateMilestoneInput) (*model.Milestone, error) {
	title := strings.TrimSpace(in.Title)
	if in.ProjectID == "" || title == "" {
		return nil, fmt.Errorf("%w: project_id and title are required", ErrInvalidArgument)
	}
	if _, err := s.GetProjectByID(ctx, in.ProjectID); err != nil {
		return nil, err
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = model.MilestoneStatusPlanned
	}
	if !model.IsValidMilestoneStatus(status) {
		return nil, fmt.Errorf("%w: invalid milestone status %q", ErrInvalidArgument, status)
	}
	if in.ProgressPct < 0 || in.ProgressPct > 100 {
		return nil, fmt.Errorf("%w: progress_pct must be between 0 and 100", ErrInvalidArgument)
	}

	now := NowUTC()
	m := &model.Milestone{
		ID:          s.NewULID(),
		ProjectID:   in.ProjectID,
		Title:       title,
		Description: strings.TrimSpace(in.Description),
		Status:      status,
		StartDate:   strings.TrimSpace(in.StartDate),
		DueDate:     strings.TrimSpace(in.DueDate),
		ProgressPct: in.ProgressPct,
		SortOrder:   in.SortOrder,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO milestones(
			id, project_id, title, description, status, start_date, due_date, progress_pct, sort_order, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ProjectID, m.Title, m.Description, m.Status,
		m.StartDate, m.DueDate, m.ProgressPct, m.SortOrder, m.CreatedAt, m.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert milestone: %w", err)
	}
	_ = s.evaluateMilestoneNotification(ctx, m)
	return m, nil
}

func (s *Store) ListMilestones(ctx context.Context, projectID, status string) ([]model.Milestone, error) {
	var where []string
	var args []any
	if projectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, projectID)
	}
	if status != "" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	q := `SELECT id, project_id, title, description, status, start_date, due_date, progress_pct, sort_order, created_at, updated_at FROM milestones`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY sort_order ASC, CASE WHEN due_date = '' THEN 1 ELSE 0 END, due_date ASC, created_at ASC"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list milestones: %w", err)
	}
	defer rows.Close()

	milestones := []model.Milestone{}
	for rows.Next() {
		m, err := scanMilestone(rows)
		if err != nil {
			return nil, err
		}
		milestones = append(milestones, *m)
	}
	return milestones, rows.Err()
}

func (s *Store) GetMilestoneByID(ctx context.Context, id string) (*model.Milestone, error) {
	m, err := scanMilestone(s.db.QueryRowContext(ctx,
		`SELECT id, project_id, title, description, status, start_date, due_date, progress_pct, sort_order, created_at, updated_at FROM milestones WHERE id = ?`,
		id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get milestone: %w", err)
	}
	return m, nil
}

func (s *Store) UpdateMilestone(ctx context.Context, id string, in UpdateMilestoneInput) (*model.Milestone, error) {
	m, err := s.GetMilestoneByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" {
			return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
		}
		m.Title = t
	}
	if in.Description != nil {
		m.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !model.IsValidMilestoneStatus(st) {
			return nil, fmt.Errorf("%w: invalid milestone status %q", ErrInvalidArgument, st)
		}
		m.Status = st
	}
	if in.StartDate != nil {
		m.StartDate = strings.TrimSpace(*in.StartDate)
	}
	if in.DueDate != nil {
		m.DueDate = strings.TrimSpace(*in.DueDate)
	}
	if in.ProgressPct != nil {
		if *in.ProgressPct < 0 || *in.ProgressPct > 100 {
			return nil, fmt.Errorf("%w: progress_pct must be between 0 and 100", ErrInvalidArgument)
		}
		m.ProgressPct = *in.ProgressPct
	}
	if in.SortOrder != nil {
		m.SortOrder = *in.SortOrder
	}
	m.UpdatedAt = NowUTC()

	_, err = s.db.ExecContext(ctx, `
		UPDATE milestones
		SET title = ?, description = ?, status = ?, start_date = ?, due_date = ?, progress_pct = ?, sort_order = ?, updated_at = ?
		WHERE id = ?`,
		m.Title, m.Description, m.Status, m.StartDate, m.DueDate, m.ProgressPct, m.SortOrder, m.UpdatedAt, m.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("update milestone: %w", err)
	}
	_ = s.evaluateMilestoneNotification(ctx, m)
	return m, nil
}

func (s *Store) DeleteMilestone(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM milestones WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete milestone: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func parseDueDate(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		y, m, d := t.UTC().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), true
	}
	return time.Time{}, false
}

func (s *Store) evaluateMilestoneNotification(ctx context.Context, m *model.Milestone) error {
	if m == nil || m.Status == model.MilestoneStatusCompleted || m.Status == model.MilestoneStatusCancelled {
		return nil
	}
	due, ok := parseDueDate(m.DueDate)
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dueKey := due.Format("2006-01-02")

	if due.Before(today) {
		return s.InsertNotification(ctx, NotificationInput{
			Kind:       "milestone_overdue",
			Severity:   "critical",
			Title:      fmt.Sprintf("Milestone overdue: %s", m.Title),
			Body:       fmt.Sprintf("Milestone %q was due on %s (progress: %d%%).", m.Title, dueKey, m.ProgressPct),
			ProjectID:  m.ProjectID,
			EntityType: "milestone",
			EntityID:   m.ID,
			DedupeKey:  fmt.Sprintf("milestone_overdue:%s:%s", m.ID, dueKey),
		})
	}
	if !due.After(today.AddDate(0, 0, 3)) {
		return s.InsertNotification(ctx, NotificationInput{
			Kind:       "milestone_due",
			Severity:   "warning",
			Title:      fmt.Sprintf("Milestone due soon: %s", m.Title),
			Body:       fmt.Sprintf("Milestone %q is due on %s (progress: %d%%).", m.Title, dueKey, m.ProgressPct),
			ProjectID:  m.ProjectID,
			EntityType: "milestone",
			EntityID:   m.ID,
			DedupeKey:  fmt.Sprintf("milestone_due:%s:%s", m.ID, dueKey),
		})
	}
	return nil
}

// CheckMilestoneNotifications evaluates all open milestones and creates deduped due/overdue notifications.
func (s *Store) CheckMilestoneNotifications(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, title, description, status, start_date, due_date, progress_pct, sort_order, created_at, updated_at
		FROM milestones
		WHERE status IN ('planned', 'active') AND due_date != ''`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var list []*model.Milestone
	for rows.Next() {
		m, err := scanMilestone(rows)
		if err != nil {
			return err
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range list {
		_ = s.evaluateMilestoneNotification(ctx, m)
	}
	return nil
}

// ==================== Tasks ====================

type CreateTaskInput struct {
	ID             string
	EventID        string
	ProjectID      string
	MilestoneID    string
	Title          string
	Description    string
	Status         string
	Priority       string
	ProgressPct    int
	TargetDeviceID string
	StartDate      string
	DueDate        string
	Note           string
	ActorType      string
	ActorDeviceID  string
	ClientTime     string
}

type UpdateTaskInput struct {
	MilestoneID     *string
	Title           *string
	Description     *string
	Status          *string
	Priority        *string
	ProgressPct     *int
	TargetDeviceID  *string
	StartDate       *string
	DueDate         *string
	Note            string
	ExpectedVersion *int
	ActorType       string
	ActorDeviceID   string
}

type TaskFilter struct {
	ProjectID      string
	MilestoneID    string
	Status         string
	Priority       string
	TargetDeviceID string
}

func scanTaskWithMeta(scanner interface {
	Scan(dest ...any) error
}) (*model.Task, map[string]string, error) {
	t := &model.Task{}
	var milestoneID, targetDeviceID sql.NullString
	var fieldMetaJSON string
	err := scanner.Scan(
		&t.ID, &t.ProjectID, &milestoneID, &t.Title, &t.Description,
		&t.Status, &t.Priority, &t.ProgressPct, &targetDeviceID, &t.StartDate, &t.DueDate,
		&t.Version, &fieldMetaJSON, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, nil, err
	}
	t.MilestoneID = milestoneID.String
	t.TargetDeviceID = targetDeviceID.String

	fieldTimes := make(map[string]string)
	if strings.TrimSpace(fieldMetaJSON) != "" {
		_ = json.Unmarshal([]byte(fieldMetaJSON), &fieldTimes)
	}
	return t, fieldTimes, nil
}

const taskSelectCols = `
	id, project_id, milestone_id, title, description,
	status, priority, progress_pct, target_device_id, start_date, due_date,
	version, field_updated_at_json, created_at, updated_at`

func (s *Store) CreateTask(ctx context.Context, in CreateTaskInput) (*model.Task, error) {
	title := strings.TrimSpace(in.Title)
	if in.ProjectID == "" || title == "" {
		return nil, fmt.Errorf("%w: project_id and title are required", ErrInvalidArgument)
	}
	if _, err := s.GetProjectByID(ctx, in.ProjectID); err != nil {
		return nil, err
	}

	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = model.TaskStatusTodo
	}
	if !model.IsValidTaskStatus(status) {
		return nil, fmt.Errorf("%w: invalid task status %q", ErrInvalidArgument, status)
	}

	priority := strings.TrimSpace(in.Priority)
	if priority == "" {
		priority = model.TaskPriorityP2
	}
	if !model.IsValidTaskPriority(priority) {
		return nil, fmt.Errorf("%w: invalid task priority %q", ErrInvalidArgument, priority)
	}

	if in.ProgressPct < 0 || in.ProgressPct > 100 {
		return nil, fmt.Errorf("%w: progress_pct must be between 0 and 100", ErrInvalidArgument)
	}

	if in.MilestoneID != "" {
		if _, err := s.GetMilestoneByID(ctx, in.MilestoneID); err != nil {
			return nil, fmt.Errorf("%w: invalid milestone_id", ErrInvalidArgument)
		}
	}
	if in.TargetDeviceID != "" {
		if _, err := s.GetDeviceByID(ctx, in.TargetDeviceID); err != nil {
			return nil, fmt.Errorf("%w: invalid target_device_id", ErrInvalidArgument)
		}
	}

	now := NowUTC()
	ts := NormalizeTimestamp(in.ClientTime, now)
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = s.NewULID()
	}

	fieldTimes := map[string]string{
		"title":            ts,
		"description":      ts,
		"status":           ts,
		"priority":         ts,
		"progress_pct":     ts,
		"milestone_id":     ts,
		"target_device_id": ts,
		"start_date":       ts,
		"due_date":         ts,
	}
	fieldTimesBytes, _ := json.Marshal(fieldTimes)

	actorType := in.ActorType
	if actorType == "" {
		actorType = "user"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	t := &model.Task{
		ID:             id,
		ProjectID:      in.ProjectID,
		MilestoneID:    strings.TrimSpace(in.MilestoneID),
		Title:          title,
		Description:    strings.TrimSpace(in.Description),
		Status:         status,
		Priority:       priority,
		ProgressPct:    in.ProgressPct,
		TargetDeviceID: strings.TrimSpace(in.TargetDeviceID),
		StartDate:      strings.TrimSpace(in.StartDate),
		DueDate:        strings.TrimSpace(in.DueDate),
		Version:        1,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO tasks(
			id, project_id, milestone_id, title, description,
			status, priority, progress_pct, target_device_id, start_date, due_date,
			version, field_updated_at_json, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ProjectID, NullableString(t.MilestoneID), t.Title, t.Description,
		t.Status, t.Priority, t.ProgressPct, NullableString(t.TargetDeviceID), t.StartDate, t.DueDate,
		t.Version, string(fieldTimesBytes), t.CreatedAt, t.UpdatedAt,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: task id %q already exists", ErrConflict, t.ID)
		}
		return nil, fmt.Errorf("insert task: %w", err)
	}

	changesBytes, _ := json.Marshal(map[string]any{
		"title":        t.Title,
		"status":       t.Status,
		"priority":     t.Priority,
		"progress_pct": t.ProgressPct,
	})
	_, err = tx.ExecContext(ctx, `
		INSERT INTO task_events(id, event_id, task_id, device_id, actor_type, event_type, note, changes_json, created_at)
		VALUES(?, ?, ?, ?, ?, 'created', ?, ?, ?)`,
		s.NewULID(), NullableString(in.EventID), t.ID, NullableString(in.ActorDeviceID),
		actorType, strings.TrimSpace(in.Note), string(changesBytes), now,
	)
	if err != nil {
		return nil, fmt.Errorf("insert task created event: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if t.Status == model.TaskStatusBlocked {
		_ = s.InsertNotification(ctx, NotificationInput{
			Kind:       model.EventTaskBlocked,
			Severity:   "warning",
			Title:      fmt.Sprintf("Task blocked: %s", t.Title),
			Body:       strings.TrimSpace(in.Note),
			ProjectID:  t.ProjectID,
			DeviceID:   in.ActorDeviceID,
			EntityType: "task",
			EntityID:   t.ID,
			DedupeKey:  fmt.Sprintf("task_blocked:%s:%d", t.ID, t.Version),
		})
	}
	return t, nil
}

func (s *Store) ListTasks(ctx context.Context, f TaskFilter) ([]model.Task, error) {
	var where []string
	var args []any
	if f.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, f.ProjectID)
	}
	if f.MilestoneID != "" {
		where = append(where, "milestone_id = ?")
		args = append(args, f.MilestoneID)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.Priority != "" {
		where = append(where, "priority = ?")
		args = append(args, f.Priority)
	}
	if f.TargetDeviceID != "" {
		where = append(where, "target_device_id = ?")
		args = append(args, f.TargetDeviceID)
	}

	q := `SELECT ` + taskSelectCols + ` FROM tasks`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += ` ORDER BY
		CASE status WHEN 'blocked' THEN 0 WHEN 'in_progress' THEN 1 WHEN 'todo' THEN 2 ELSE 3 END,
		CASE priority WHEN 'p0' THEN 0 WHEN 'p1' THEN 1 WHEN 'p2' THEN 2 ELSE 3 END,
		updated_at DESC`

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	tasks := []model.Task{}
	for rows.Next() {
		t, _, err := scanTaskWithMeta(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, *t)
	}
	return tasks, rows.Err()
}

func (s *Store) GetTaskByID(ctx context.Context, id string) (*model.Task, error) {
	t, _, err := scanTaskWithMeta(s.db.QueryRowContext(ctx, `SELECT `+taskSelectCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	return t, nil
}

// UpdateTask applies a REST PATCH with strict optimistic version checking when expected_version > 0.
func (s *Store) UpdateTask(ctx context.Context, id string, in UpdateTaskInput) (*model.Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, fieldTimes, err := scanTaskWithMeta(tx.QueryRowContext(ctx, `SELECT `+taskSelectCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load task for update: %w", err)
	}

	if in.ExpectedVersion != nil && *in.ExpectedVersion > 0 && *in.ExpectedVersion != existing.Version {
		return nil, &ConflictError{
			Message:        fmt.Sprintf("version conflict on task %s: expected %d, current is %d", id, *in.ExpectedVersion, existing.Version),
			Expected:       *in.ExpectedVersion,
			CurrentVersion: existing.Version,
		}
	}

	now := NowUTC()
	changes := make(map[string]any)
	prevStatus := existing.Status

	if in.Title != nil {
		v := strings.TrimSpace(*in.Title)
		if v == "" {
			return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
		}
		if v != existing.Title {
			changes["title"] = map[string]any{"from": existing.Title, "to": v}
			existing.Title = v
		}
		fieldTimes["title"] = now
	}
	if in.Description != nil {
		v := strings.TrimSpace(*in.Description)
		if v != existing.Description {
			changes["description"] = map[string]any{"from": existing.Description, "to": v}
			existing.Description = v
		}
		fieldTimes["description"] = now
	}
	if in.Status != nil {
		v := strings.TrimSpace(*in.Status)
		if !model.IsValidTaskStatus(v) {
			return nil, fmt.Errorf("%w: invalid task status %q", ErrInvalidArgument, v)
		}
		if v != existing.Status {
			changes["status"] = map[string]any{"from": existing.Status, "to": v}
			existing.Status = v
		}
		fieldTimes["status"] = now
	}
	if in.Priority != nil {
		v := strings.TrimSpace(*in.Priority)
		if !model.IsValidTaskPriority(v) {
			return nil, fmt.Errorf("%w: invalid task priority %q", ErrInvalidArgument, v)
		}
		if v != existing.Priority {
			changes["priority"] = map[string]any{"from": existing.Priority, "to": v}
			existing.Priority = v
		}
		fieldTimes["priority"] = now
	}
	if in.ProgressPct != nil {
		v := *in.ProgressPct
		if v < 0 || v > 100 {
			return nil, fmt.Errorf("%w: progress_pct must be between 0 and 100", ErrInvalidArgument)
		}
		if v != existing.ProgressPct {
			changes["progress_pct"] = map[string]any{"from": existing.ProgressPct, "to": v}
			existing.ProgressPct = v
		}
		fieldTimes["progress_pct"] = now
	}
	if in.MilestoneID != nil {
		v := strings.TrimSpace(*in.MilestoneID)
		if v != "" {
			var cnt int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM milestones WHERE id = ?`, v).Scan(&cnt); err != nil || cnt == 0 {
				return nil, fmt.Errorf("%w: invalid milestone_id", ErrInvalidArgument)
			}
		}
		if v != existing.MilestoneID {
			changes["milestone_id"] = map[string]any{"from": existing.MilestoneID, "to": v}
			existing.MilestoneID = v
		}
		fieldTimes["milestone_id"] = now
	}
	if in.TargetDeviceID != nil {
		v := strings.TrimSpace(*in.TargetDeviceID)
		if v != "" {
			var cnt int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM devices WHERE id = ?`, v).Scan(&cnt); err != nil || cnt == 0 {
				return nil, fmt.Errorf("%w: invalid target_device_id", ErrInvalidArgument)
			}
		}
		if v != existing.TargetDeviceID {
			changes["target_device_id"] = map[string]any{"from": existing.TargetDeviceID, "to": v}
			existing.TargetDeviceID = v
		}
		fieldTimes["target_device_id"] = now
	}
	if in.StartDate != nil {
		v := strings.TrimSpace(*in.StartDate)
		if v != existing.StartDate {
			changes["start_date"] = map[string]any{"from": existing.StartDate, "to": v}
			existing.StartDate = v
		}
		fieldTimes["start_date"] = now
	}
	if in.DueDate != nil {
		v := strings.TrimSpace(*in.DueDate)
		if v != existing.DueDate {
			changes["due_date"] = map[string]any{"from": existing.DueDate, "to": v}
			existing.DueDate = v
		}
		fieldTimes["due_date"] = now
	}

	existing.Version++
	existing.UpdatedAt = now
	fieldTimesBytes, _ := json.Marshal(fieldTimes)

	res, err := tx.ExecContext(ctx, `
		UPDATE tasks
		SET milestone_id = ?, title = ?, description = ?, status = ?, priority = ?,
		    progress_pct = ?, target_device_id = ?, start_date = ?, due_date = ?, version = ?,
		    field_updated_at_json = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		NullableString(existing.MilestoneID), existing.Title, existing.Description,
		existing.Status, existing.Priority, existing.ProgressPct,
		NullableString(existing.TargetDeviceID), existing.StartDate, existing.DueDate, existing.Version,
		string(fieldTimesBytes), existing.UpdatedAt, existing.ID, existing.Version-1,
	)
	if err != nil {
		return nil, fmt.Errorf("update task: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, &ConflictError{
			Message:        "concurrent modification conflict",
			CurrentVersion: existing.Version - 1,
		}
	}

	eventType := "updated"
	if prevStatus != existing.Status {
		eventType = "status_changed"
	} else if _, ok := changes["progress_pct"]; ok {
		eventType = "progress_updated"
	}
	actorType := in.ActorType
	if actorType == "" {
		actorType = "user"
	}
	changesBytes, _ := json.Marshal(changes)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO task_events(id, task_id, device_id, actor_type, event_type, note, changes_json, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		s.NewULID(), existing.ID, NullableString(in.ActorDeviceID),
		actorType, eventType, strings.TrimSpace(in.Note), string(changesBytes), now,
	)
	if err != nil {
		return nil, fmt.Errorf("insert task update event: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if prevStatus != model.TaskStatusBlocked && existing.Status == model.TaskStatusBlocked {
		_ = s.InsertNotification(ctx, NotificationInput{
			Kind:       model.EventTaskBlocked,
			Severity:   "warning",
			Title:      fmt.Sprintf("Task blocked: %s", existing.Title),
			Body:       strings.TrimSpace(in.Note),
			ProjectID:  existing.ProjectID,
			DeviceID:   in.ActorDeviceID,
			EntityType: "task",
			EntityID:   existing.ID,
			DedupeKey:  fmt.Sprintf("task_blocked:%s:%d", existing.ID, existing.Version),
		})
	}
	return existing, nil
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete task: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ApplySyncTaskMutation applies a task mutation from POST /api/v1/sync/push with event_id idempotency,
// optimistic version checking, and field-level LWW conflict resolution.
func (s *Store) ApplySyncTaskMutation(ctx context.Context, batchID, deviceID, projectID string, m model.SyncTaskMutation) (bool, []model.SyncConflict, error) {
	now := NowUTC()
	if m.EventID != "" {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sync_events WHERE event_id = ?`, m.EventID).Scan(&exists); err != nil {
			return false, nil, err
		}
		if exists > 0 {
			return false, nil, nil
		}
	}

	op := strings.ToLower(strings.TrimSpace(m.Op))
	if op == "" {
		op = "update"
	}

	recordEvent := func() error {
		if m.EventID == "" {
			return nil
		}
		_, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO sync_events(event_id, batch_id, device_id, event_type, created_at) VALUES(?, ?, ?, 'task_mutation', ?)`,
			m.EventID, batchID, NullableString(deviceID), now,
		)
		return err
	}

	switch op {
	case "delete":
		if m.TaskID != "" {
			_ = s.DeleteTask(ctx, m.TaskID)
		}
		if err := recordEvent(); err != nil {
			return false, nil, err
		}
		return true, nil, nil

	case "create":
		if m.TaskID != "" {
			if existing, err := s.GetTaskByID(ctx, m.TaskID); err == nil && existing != nil {
				// Already created (idempotent replay without matching event_id)
				_ = recordEvent()
				return false, nil, nil
			}
		}
		title := ""
		if m.Title != nil {
			title = *m.Title
		}
		desc := ""
		if m.Description != nil {
			desc = *m.Description
		}
		status := model.TaskStatusTodo
		if m.Status != nil && *m.Status != "" {
			status = *m.Status
		}
		priority := model.TaskPriorityP2
		if m.Priority != nil && *m.Priority != "" {
			priority = *m.Priority
		}
		progress := 0
		if m.ProgressPct != nil {
			progress = *m.ProgressPct
		}
		milestoneID := ""
		if m.MilestoneID != nil {
			milestoneID = *m.MilestoneID
		}
		targetDev := ""
		if m.TargetDeviceID != nil {
			targetDev = *m.TargetDeviceID
		}
		startDate := ""
		if m.StartDate != nil {
			startDate = *m.StartDate
		}
		dueDate := ""
		if m.DueDate != nil {
			dueDate = *m.DueDate
		}

		_, err := s.CreateTask(ctx, CreateTaskInput{
			ID:             m.TaskID,
			EventID:        m.EventID,
			ProjectID:      projectID,
			MilestoneID:    milestoneID,
			Title:          title,
			Description:    desc,
			Status:         status,
			Priority:       priority,
			ProgressPct:    progress,
			TargetDeviceID: targetDev,
			StartDate:      startDate,
			DueDate:        dueDate,
			Note:           m.Note,
			ActorType:      "device",
			ActorDeviceID:  deviceID,
			ClientTime:     m.ClientUpdatedAt,
		})
		if err != nil {
			if errors.Is(err, ErrConflict) {
				_ = recordEvent()
				return false, nil, nil
			}
			return false, nil, err
		}
		if err := recordEvent(); err != nil {
			return false, nil, err
		}
		return true, nil, nil

	default: // "update" or "upsert"
		existing, fieldTimes, err := scanTaskWithMeta(s.db.QueryRowContext(ctx, `SELECT `+taskSelectCols+` FROM tasks WHERE id = ?`, m.TaskID))
		if errors.Is(err, sql.ErrNoRows) {
			// Upsert if title is supplied
			if m.Title != nil && strings.TrimSpace(*m.Title) != "" && projectID != "" {
				mCopy := m
				mCopy.Op = "create"
				return s.ApplySyncTaskMutation(ctx, batchID, deviceID, projectID, mCopy)
			}
			_ = recordEvent()
			return false, []model.SyncConflict{{
				EventID:    m.EventID,
				TaskID:     m.TaskID,
				Reason:     "task_not_found",
				Resolution: "skipped",
			}}, nil
		}
		if err != nil {
			return false, nil, err
		}

		clientTS := NormalizeTimestamp(m.ClientUpdatedAt, now)
		versionMismatch := m.ExpectedVersion > 0 && m.ExpectedVersion != existing.Version
		var conflicts []model.SyncConflict
		changes := make(map[string]any)
		appliedAny := false

		// Field-level LWW helper
		shouldApply := func(field string) bool {
			serverTS := fieldTimes[field]
			if !versionMismatch {
				if serverTS == "" || clientTS >= serverTS {
					return true
				}
				conflicts = append(conflicts, model.SyncConflict{
					EventID:       m.EventID,
					TaskID:        existing.ID,
					Field:         field,
					Reason:        "stale_timestamp",
					ServerVersion: existing.Version,
					Resolution:    "lww_server_wins",
				})
				return false
			}
			// Version mismatch: resolve via field-level LWW and report resolution
			if serverTS == "" || clientTS >= serverTS {
				conflicts = append(conflicts, model.SyncConflict{
					EventID:       m.EventID,
					TaskID:        existing.ID,
					Field:         field,
					Reason:        "version_mismatch",
					ServerVersion: existing.Version,
					Resolution:    "lww_client_wins",
				})
				return true
			}
			conflicts = append(conflicts, model.SyncConflict{
				EventID:       m.EventID,
				TaskID:        existing.ID,
				Field:         field,
				Reason:        "version_mismatch",
				ServerVersion: existing.Version,
				Resolution:    "lww_server_wins",
			})
			return false
		}

		if m.Title != nil && strings.TrimSpace(*m.Title) != "" {
			if shouldApply("title") {
				v := strings.TrimSpace(*m.Title)
				changes["title"] = map[string]any{"from": existing.Title, "to": v}
				existing.Title = v
				fieldTimes["title"] = clientTS
				appliedAny = true
			}
		}
		if m.Description != nil {
			if shouldApply("description") {
				v := strings.TrimSpace(*m.Description)
				changes["description"] = map[string]any{"from": existing.Description, "to": v}
				existing.Description = v
				fieldTimes["description"] = clientTS
				appliedAny = true
			}
		}
		if m.Status != nil && *m.Status != "" {
			v := strings.TrimSpace(*m.Status)
			if !model.IsValidTaskStatus(v) {
				return false, nil, fmt.Errorf("%w: invalid status %q", ErrInvalidArgument, v)
			}
			if shouldApply("status") {
				changes["status"] = map[string]any{"from": existing.Status, "to": v}
				existing.Status = v
				fieldTimes["status"] = clientTS
				appliedAny = true
			}
		}
		if m.Priority != nil && *m.Priority != "" {
			v := strings.TrimSpace(*m.Priority)
			if !model.IsValidTaskPriority(v) {
				return false, nil, fmt.Errorf("%w: invalid priority %q", ErrInvalidArgument, v)
			}
			if shouldApply("priority") {
				changes["priority"] = map[string]any{"from": existing.Priority, "to": v}
				existing.Priority = v
				fieldTimes["priority"] = clientTS
				appliedAny = true
			}
		}
		if m.ProgressPct != nil {
			v := *m.ProgressPct
			if v < 0 || v > 100 {
				return false, nil, fmt.Errorf("%w: invalid progress_pct %d", ErrInvalidArgument, v)
			}
			if shouldApply("progress_pct") {
				changes["progress_pct"] = map[string]any{"from": existing.ProgressPct, "to": v}
				existing.ProgressPct = v
				fieldTimes["progress_pct"] = clientTS
				appliedAny = true
			}
		}
		if m.MilestoneID != nil {
			if shouldApply("milestone_id") {
				v := strings.TrimSpace(*m.MilestoneID)
				changes["milestone_id"] = map[string]any{"from": existing.MilestoneID, "to": v}
				existing.MilestoneID = v
				fieldTimes["milestone_id"] = clientTS
				appliedAny = true
			}
		}
		if m.TargetDeviceID != nil {
			if shouldApply("target_device_id") {
				v := strings.TrimSpace(*m.TargetDeviceID)
				changes["target_device_id"] = map[string]any{"from": existing.TargetDeviceID, "to": v}
				existing.TargetDeviceID = v
				fieldTimes["target_device_id"] = clientTS
				appliedAny = true
			}
		}
		if m.StartDate != nil {
			if shouldApply("start_date") {
				v := strings.TrimSpace(*m.StartDate)
				changes["start_date"] = map[string]any{"from": existing.StartDate, "to": v}
				existing.StartDate = v
				fieldTimes["start_date"] = clientTS
				appliedAny = true
			}
		}
		if m.DueDate != nil {
			if shouldApply("due_date") {
				v := strings.TrimSpace(*m.DueDate)
				changes["due_date"] = map[string]any{"from": existing.DueDate, "to": v}
				existing.DueDate = v
				fieldTimes["due_date"] = clientTS
				appliedAny = true
			}
		}

		if appliedAny || strings.TrimSpace(m.Note) != "" {
			existing.Version++
			existing.UpdatedAt = now
			fieldTimesBytes, _ := json.Marshal(fieldTimes)
			_, err = s.db.ExecContext(ctx, `
				UPDATE tasks
				SET milestone_id = ?, title = ?, description = ?, status = ?, priority = ?,
				    progress_pct = ?, target_device_id = ?, start_date = ?, due_date = ?, version = ?,
				    field_updated_at_json = ?, updated_at = ?
				WHERE id = ?`,
				NullableString(existing.MilestoneID), existing.Title, existing.Description,
				existing.Status, existing.Priority, existing.ProgressPct,
				NullableString(existing.TargetDeviceID), existing.StartDate, existing.DueDate, existing.Version,
				string(fieldTimesBytes), existing.UpdatedAt, existing.ID,
			)
			if err != nil {
				return false, conflicts, fmt.Errorf("apply lww task update: %w", err)
			}
			changesBytes, _ := json.Marshal(changes)
			_, _ = s.db.ExecContext(ctx, `
				INSERT OR IGNORE INTO task_events(id, event_id, task_id, device_id, actor_type, event_type, note, changes_json, created_at)
				VALUES(?, ?, ?, ?, 'device', 'updated', ?, ?, ?)`,
				s.NewULID(), NullableString(m.EventID), existing.ID, NullableString(deviceID),
				strings.TrimSpace(m.Note), string(changesBytes), now,
			)
		}

		if err := recordEvent(); err != nil {
			return false, conflicts, err
		}
		return true, conflicts, nil
	}
}

// ==================== Handoff Snapshots ====================

type CreateHandoffInput struct {
	ID                string
	ProjectID         string
	DeviceID          string
	SessionID         string
	SessionExternalID string
	AgentType         string
	Source            string
	Summary           string
	CompletedItems    []string
	NextSteps         []string
	Blockers          []string
	GitBranch         string
	GitCommit         string
	TouchedFiles      []string
	CreatedAt         string
}

type HandoffFilter struct {
	ProjectID string
	DeviceID  string
	AgentType string
	Limit     int
}

func scanHandoff(scanner interface {
	Scan(dest ...any) error
}) (*model.HandoffSnapshot, error) {
	h := &model.HandoffSnapshot{
		CompletedItems: []string{},
		NextSteps:      []string{},
		Blockers:       []string{},
		TouchedFiles:   []string{},
	}
	var deviceID, sessionID sql.NullString
	var completedJSON, nextJSON, blockersJSON, touchedJSON string
	err := scanner.Scan(
		&h.ID, &h.ProjectID, &deviceID, &sessionID, &h.SessionExternalID,
		&h.AgentType, &h.Source, &h.Summary,
		&completedJSON, &nextJSON, &blockersJSON,
		&h.GitBranch, &h.GitCommit, &touchedJSON, &h.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	h.DeviceID = deviceID.String
	h.SessionID = sessionID.String
	_ = json.Unmarshal([]byte(completedJSON), &h.CompletedItems)
	_ = json.Unmarshal([]byte(nextJSON), &h.NextSteps)
	_ = json.Unmarshal([]byte(blockersJSON), &h.Blockers)
	_ = json.Unmarshal([]byte(touchedJSON), &h.TouchedFiles)
	if h.CompletedItems == nil {
		h.CompletedItems = []string{}
	}
	if h.NextSteps == nil {
		h.NextSteps = []string{}
	}
	if h.Blockers == nil {
		h.Blockers = []string{}
	}
	if h.TouchedFiles == nil {
		h.TouchedFiles = []string{}
	}
	return h, nil
}

const handoffSelectCols = `
	id, project_id, device_id, session_id, session_external_id,
	agent_type, source, summary,
	completed_items_json, next_steps_json, blockers_json,
	git_branch, git_commit, touched_files_json, created_at`

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// CreateHandoff inserts a handoff snapshot idempotently by ID, indexes it in FTS5, and emits a notification.
func (s *Store) CreateHandoff(ctx context.Context, in CreateHandoffInput) (*model.HandoffSnapshot, bool, error) {
	summary := strings.TrimSpace(in.Summary)
	if in.ProjectID == "" || summary == "" {
		return nil, false, fmt.Errorf("%w: project_id and summary are required", ErrInvalidArgument)
	}
	if _, err := s.GetProjectByID(ctx, in.ProjectID); err != nil {
		return nil, false, err
	}

	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = model.HandoffSourceMCP
	}
	if !model.IsValidHandoffSource(source) {
		return nil, false, fmt.Errorf("%w: invalid handoff source %q", ErrInvalidArgument, source)
	}
	agentType := strings.TrimSpace(in.AgentType)
	if agentType != "" && !model.IsValidAgentType(agentType) {
		return nil, false, fmt.Errorf("%w: invalid agent_type %q", ErrInvalidArgument, agentType)
	}

	id := strings.TrimSpace(in.ID)
	if id != "" {
		existing, err := s.GetHandoffByID(ctx, id)
		if err == nil && existing != nil {
			return existing, false, nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, false, err
		}
	} else {
		id = s.NewULID()
	}

	// Attempt to link session_id from session_external_id if not provided
	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" && strings.TrimSpace(in.SessionExternalID) != "" && in.DeviceID != "" {
		var foundSessionID string
		if agentType != "" {
			_ = s.db.QueryRowContext(ctx,
				`SELECT id FROM agent_sessions WHERE device_id = ? AND agent_type = ? AND external_session_id = ?`,
				in.DeviceID, agentType, strings.TrimSpace(in.SessionExternalID),
			).Scan(&foundSessionID)
		} else {
			_ = s.db.QueryRowContext(ctx,
				`SELECT id FROM agent_sessions WHERE device_id = ? AND external_session_id = ? LIMIT 1`,
				in.DeviceID, strings.TrimSpace(in.SessionExternalID),
			).Scan(&foundSessionID)
		}
		sessionID = foundSessionID
	}

	completed := nonNilSlice(in.CompletedItems)
	nextSteps := nonNilSlice(in.NextSteps)
	blockers := nonNilSlice(in.Blockers)
	touched := nonNilSlice(in.TouchedFiles)

	completedJSON, _ := json.Marshal(completed)
	nextJSON, _ := json.Marshal(nextSteps)
	blockersJSON, _ := json.Marshal(blockers)
	touchedJSON, _ := json.Marshal(touched)

	createdAt := NormalizeTimestamp(in.CreatedAt, NowUTC())

	// Build combined searchable corpus for FTS5
	var corpus strings.Builder
	corpus.WriteString(summary)
	for _, list := range [][]string{completed, nextSteps, blockers, touched} {
		for _, item := range list {
			corpus.WriteByte('\n')
			corpus.WriteString(item)
		}
	}
	if in.GitBranch != "" {
		corpus.WriteByte('\n')
		corpus.WriteString(in.GitBranch)
	}
	tokensSeg := TokenizeForIndex(corpus.String())

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO handoff_snapshots(
			id, project_id, device_id, session_id, session_external_id,
			agent_type, source, summary,
			completed_items_json, next_steps_json, blockers_json,
			git_branch, git_commit, touched_files_json, tokens_segmented, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, in.ProjectID, NullableString(in.DeviceID), NullableString(sessionID), strings.TrimSpace(in.SessionExternalID),
		agentType, source, summary,
		string(completedJSON), string(nextJSON), string(blockersJSON),
		strings.TrimSpace(in.GitBranch), strings.TrimSpace(in.GitCommit), string(touchedJSON), tokensSeg, createdAt,
	)
	if err != nil {
		return nil, false, fmt.Errorf("insert handoff_snapshot: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		_ = tx.Rollback()
		existing, err := s.GetHandoffByID(ctx, id)
		return existing, false, err
	}

	if tokensSeg != "" {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO handoff_snapshots_fts(handoff_id, tokens_segmented) VALUES(?, ?)`,
			id, tokensSeg,
		); err != nil {
			return nil, false, fmt.Errorf("index handoff in fts: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}

	// Emit notification for new handoff arrival
	severity := "info"
	if len(blockers) > 0 {
		severity = "warning"
	}
	_ = s.InsertNotification(ctx, NotificationInput{
		Kind:       "handoff_created",
		Severity:   severity,
		Title:      "New cross-device handoff",
		Body:       BuildSnippet(summary, "", 140),
		ProjectID:  in.ProjectID,
		DeviceID:   in.DeviceID,
		EntityType: "handoff",
		EntityID:   id,
		DedupeKey:  "handoff_created:" + id,
	})

	h, err := s.GetHandoffByID(ctx, id)
	return h, true, err
}

func (s *Store) GetHandoffByID(ctx context.Context, id string) (*model.HandoffSnapshot, error) {
	h, err := scanHandoff(s.db.QueryRowContext(ctx, `SELECT `+handoffSelectCols+` FROM handoff_snapshots WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get handoff: %w", err)
	}
	return h, nil
}

func (s *Store) ListHandoffs(ctx context.Context, f HandoffFilter) ([]model.HandoffSnapshot, error) {
	var where []string
	var args []any
	if f.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, f.ProjectID)
	}
	if f.DeviceID != "" {
		where = append(where, "device_id = ?")
		args = append(args, f.DeviceID)
	}
	if f.AgentType != "" {
		where = append(where, "agent_type = ?")
		args = append(args, f.AgentType)
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	q := `SELECT ` + handoffSelectCols + ` FROM handoff_snapshots`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list handoffs: %w", err)
	}
	defer rows.Close()

	list := []model.HandoffSnapshot{}
	for rows.Next() {
		h, err := scanHandoff(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *h)
	}
	return list, rows.Err()
}
