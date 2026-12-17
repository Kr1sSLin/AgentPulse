package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/agentpulse/server/internal/model"
)

type CreateProjectInput struct {
	ID             string
	Name           string
	Description    string
	GitFingerprint string
	Status         string
	Color          string
}

type UpdateProjectInput struct {
	Name           *string
	Description    *string
	GitFingerprint *string
	Status         *string
	Color          *string
}

func scanProject(scanner interface {
	Scan(dest ...any) error
}) (*model.Project, error) {
	p := &model.Project{}
	var gitFP sql.NullString
	err := scanner.Scan(&p.ID, &p.Name, &p.Description, &gitFP, &p.Status, &p.Color, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	p.GitFingerprint = gitFP.String
	return p, nil
}

func (s *Store) CreateProject(ctx context.Context, in CreateProjectInput) (*model.Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrInvalidArgument)
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = model.ProjectStatusActive
	}
	if !model.IsValidProjectStatus(status) {
		return nil, fmt.Errorf("%w: invalid project status %q", ErrInvalidArgument, status)
	}

	normFP := model.NormalizeGitFingerprint(in.GitFingerprint)
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = s.NewULID()
	}
	now := NowUTC()

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO projects(id, name, description, git_fingerprint, status, color, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, strings.TrimSpace(in.Description), NullableString(normFP), status, strings.TrimSpace(in.Color), now, now,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: project with git_fingerprint %q already exists", ErrConflict, normFP)
		}
		return nil, fmt.Errorf("insert project: %w", err)
	}
	return s.GetProjectByID(ctx, id)
}

func (s *Store) ListProjects(ctx context.Context, statusFilter, gitFingerprintFilter string) ([]model.Project, error) {
	var where []string
	var args []any
	if statusFilter != "" {
		where = append(where, "status = ?")
		args = append(args, statusFilter)
	}
	if gitFingerprintFilter != "" {
		where = append(where, "git_fingerprint = ?")
		args = append(args, model.NormalizeGitFingerprint(gitFingerprintFilter))
	}

	q := `SELECT id, name, description, git_fingerprint, status, color, created_at, updated_at FROM projects`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY updated_at DESC, created_at DESC"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	projects := []model.Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		projects = append(projects, *p)
	}
	return projects, rows.Err()
}

func (s *Store) GetProjectByID(ctx context.Context, id string) (*model.Project, error) {
	p, err := scanProject(s.db.QueryRowContext(ctx,
		`SELECT id, name, description, git_fingerprint, status, color, created_at, updated_at FROM projects WHERE id = ?`,
		id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project by id: %w", err)
	}
	return p, nil
}

func (s *Store) GetProjectByGitFingerprint(ctx context.Context, rawFP string) (*model.Project, error) {
	normFP := model.NormalizeGitFingerprint(rawFP)
	if normFP == "" {
		return nil, ErrNotFound
	}
	p, err := scanProject(s.db.QueryRowContext(ctx,
		`SELECT id, name, description, git_fingerprint, status, color, created_at, updated_at FROM projects WHERE git_fingerprint = ?`,
		normFP,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get project by git fingerprint: %w", err)
	}
	return p, nil
}

func (s *Store) UpdateProject(ctx context.Context, id string, in UpdateProjectInput) (*model.Project, error) {
	existing, err := s.GetProjectByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: project name cannot be empty", ErrInvalidArgument)
		}
		existing.Name = name
	}
	if in.Description != nil {
		existing.Description = strings.TrimSpace(*in.Description)
	}
	if in.GitFingerprint != nil {
		existing.GitFingerprint = model.NormalizeGitFingerprint(*in.GitFingerprint)
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !model.IsValidProjectStatus(st) {
			return nil, fmt.Errorf("%w: invalid project status %q", ErrInvalidArgument, st)
		}
		existing.Status = st
	}
	if in.Color != nil {
		existing.Color = strings.TrimSpace(*in.Color)
	}
	existing.UpdatedAt = NowUTC()

	_, err = s.db.ExecContext(ctx, `
		UPDATE projects
		SET name = ?, description = ?, git_fingerprint = ?, status = ?, color = ?, updated_at = ?
		WHERE id = ?`,
		existing.Name, existing.Description, NullableString(existing.GitFingerprint),
		existing.Status, existing.Color, existing.UpdatedAt, existing.ID,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, fmt.Errorf("%w: git_fingerprint already assigned to another project", ErrConflict)
		}
		return nil, fmt.Errorf("update project: %w", err)
	}
	return existing, nil
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Project Bindings

func scanProjectBinding(scanner interface {
	Scan(dest ...any) error
}) (*model.ProjectBinding, error) {
	b := &model.ProjectBinding{}
	err := scanner.Scan(&b.ID, &b.ProjectID, &b.DeviceID, &b.LocalPath, &b.GitFingerprint, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Store) ListProjectBindings(ctx context.Context, projectID string) ([]model.ProjectBinding, error) {
	if _, err := s.GetProjectByID(ctx, projectID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, device_id, local_path, git_fingerprint, created_at, updated_at
		FROM project_bindings
		WHERE project_id = ?
		ORDER BY created_at ASC`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project bindings: %w", err)
	}
	defer rows.Close()

	bindings := []model.ProjectBinding{}
	for rows.Next() {
		b, err := scanProjectBinding(rows)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, *b)
	}
	return bindings, rows.Err()
}

func (s *Store) UpsertProjectBinding(ctx context.Context, projectID, deviceID, localPath, gitFingerprint string) (*model.ProjectBinding, error) {
	normPath := model.NormalizeLocalPath(localPath)
	if projectID == "" || deviceID == "" || normPath == "" {
		return nil, fmt.Errorf("%w: project_id, device_id, and local_path are required", ErrInvalidArgument)
	}
	if _, err := s.GetProjectByID(ctx, projectID); err != nil {
		return nil, err
	}
	if _, err := s.GetDeviceByID(ctx, deviceID); err != nil {
		return nil, err
	}

	normFP := model.NormalizeGitFingerprint(gitFingerprint)
	now := NowUTC()

	var existingID string
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM project_bindings WHERE device_id = ? AND local_path = ?`,
		deviceID, normPath,
	).Scan(&existingID)
	if err == nil && existingID != "" {
		_, err = s.db.ExecContext(ctx, `
			UPDATE project_bindings
			SET project_id = ?, git_fingerprint = CASE WHEN ? != '' THEN ? ELSE git_fingerprint END, updated_at = ?
			WHERE id = ?`,
			projectID, normFP, normFP, now, existingID,
		)
		if err != nil {
			return nil, fmt.Errorf("update project binding: %w", err)
		}
		return scanProjectBinding(s.db.QueryRowContext(ctx,
			`SELECT id, project_id, device_id, local_path, git_fingerprint, created_at, updated_at FROM project_bindings WHERE id = ?`,
			existingID,
		))
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup project binding: %w", err)
	}

	id := s.NewULID()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO project_bindings(id, project_id, device_id, local_path, git_fingerprint, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		id, projectID, deviceID, normPath, normFP, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("insert project binding: %w", err)
	}
	return scanProjectBinding(s.db.QueryRowContext(ctx,
		`SELECT id, project_id, device_id, local_path, git_fingerprint, created_at, updated_at FROM project_bindings WHERE id = ?`,
		id,
	))
}

func (s *Store) DeleteProjectBinding(ctx context.Context, projectID, bindingID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM project_bindings WHERE id = ? AND project_id = ?`,
		bindingID, projectID,
	)
	if err != nil {
		return fmt.Errorf("delete project binding: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// FindProject resolves an existing project by ID, normalized git_fingerprint, or (device_id, local_path) binding.
func (s *Store) FindProject(ctx context.Context, projectID, gitFingerprint, deviceID, localPath string) (*model.Project, error) {
	if id := strings.TrimSpace(projectID); id != "" {
		return s.GetProjectByID(ctx, id)
	}
	if normFP := model.NormalizeGitFingerprint(gitFingerprint); normFP != "" {
		p, err := s.GetProjectByGitFingerprint(ctx, normFP)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	if normPath := model.NormalizeLocalPath(localPath); normPath != "" {
		var pid string
		var err error
		if deviceID != "" {
			err = s.db.QueryRowContext(ctx,
				`SELECT project_id FROM project_bindings WHERE device_id = ? AND local_path = ?`,
				deviceID, normPath,
			).Scan(&pid)
		} else {
			err = s.db.QueryRowContext(ctx,
				`SELECT project_id FROM project_bindings WHERE local_path = ? ORDER BY updated_at DESC LIMIT 1`,
				normPath,
			).Scan(&pid)
		}
		if err == nil && pid != "" {
			return s.GetProjectByID(ctx, pid)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("lookup project by binding: %w", err)
		}
	}
	return nil, ErrNotFound
}

// ResolveOrCreateProject automatically matches cross-device projects via git_fingerprint or local_path binding,
// creating the project and upserting the device binding when needed.
func (s *Store) ResolveOrCreateProject(ctx context.Context, projectID, gitFingerprint, deviceID, localPath, suggestedName string) (*model.Project, error) {
	normFP := model.NormalizeGitFingerprint(gitFingerprint)
	normPath := model.NormalizeLocalPath(localPath)

	// 1. Explicit project_id
	if id := strings.TrimSpace(projectID); id != "" {
		p, err := s.GetProjectByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if deviceID != "" && normPath != "" {
			_, _ = s.UpsertProjectBinding(ctx, p.ID, deviceID, normPath, normFP)
		}
		return p, nil
	}

	// 2. Match by normalized git_fingerprint across all devices (Linux & Windows auto-match!)
	if normFP != "" {
		p, err := s.GetProjectByGitFingerprint(ctx, normFP)
		if err == nil {
			if deviceID != "" && normPath != "" {
				_, _ = s.UpsertProjectBinding(ctx, p.ID, deviceID, normPath, normFP)
			}
			return p, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}

		// Auto-create project from git_fingerprint
		name := deriveProjectName(suggestedName, normFP, normPath)
		p, err = s.CreateProject(ctx, CreateProjectInput{
			Name:           name,
			GitFingerprint: normFP,
			Status:         model.ProjectStatusActive,
		})
		if err != nil {
			if errors.Is(err, ErrConflict) {
				p, err = s.GetProjectByGitFingerprint(ctx, normFP)
			}
			if err != nil {
				return nil, err
			}
		}
		if deviceID != "" && normPath != "" {
			_, _ = s.UpsertProjectBinding(ctx, p.ID, deviceID, normPath, normFP)
		}
		return p, nil
	}

	// 3. Fallback to non-git binding by (device_id, local_path)
	if normPath != "" {
		p, err := s.FindProject(ctx, "", "", deviceID, normPath)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}

		name := deriveProjectName(suggestedName, "", normPath)
		p, err = s.CreateProject(ctx, CreateProjectInput{
			Name:   name,
			Status: model.ProjectStatusActive,
		})
		if err != nil {
			return nil, err
		}
		if deviceID != "" {
			_, _ = s.UpsertProjectBinding(ctx, p.ID, deviceID, normPath, "")
		}
		return p, nil
	}

	return nil, fmt.Errorf("%w: unable to resolve project (provide project_id, git_fingerprint, or local_path)", ErrInvalidArgument)
}

func deriveProjectName(suggested, normFP, normPath string) string {
	if s := strings.TrimSpace(suggested); s != "" {
		return s
	}
	if normFP != "" {
		if base := path.Base(normFP); base != "" && base != "." && base != "/" {
			return base
		}
		return normFP
	}
	if normPath != "" {
		if base := path.Base(normPath); base != "" && base != "." && base != "/" {
			return base
		}
	}
	return "Untitled Project"
}
