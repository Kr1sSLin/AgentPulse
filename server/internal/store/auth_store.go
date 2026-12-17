package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
)

const deviceOnlineWindow = 5 * time.Minute

// HasUsers reports whether at least one admin user exists.
func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var cnt int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&cnt); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return cnt > 0, nil
}

// CreateInitialAdmin creates the first admin user only when no users exist yet.
func (s *Store) CreateInitialAdmin(ctx context.Context, username, passwordHash string) (*model.User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, fmt.Errorf("%w: username is required", ErrInvalidArgument)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var cnt int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&cnt); err != nil {
		return nil, err
	}
	if cnt > 0 {
		return nil, ErrAlreadyInitialized
	}

	now := NowUTC()
	u := &model.User{
		ID:           s.NewULID(),
		Username:     username,
		PasswordHash: passwordHash,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users(id, username, password_hash, created_at, updated_at) VALUES(?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.CreatedAt, u.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert admin user: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*model.User, error) {
	u := &model.User{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, created_at, updated_at FROM users WHERE username = ?`,
		strings.TrimSpace(username),
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user by username: %w", err)
	}
	return u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*model.User, error) {
	u := &model.User{}
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, created_at, updated_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	return u, nil
}

// Refresh Token Store

func (s *Store) StoreRefreshToken(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO refresh_tokens(id, user_id, token_hash, expires_at, created_at) VALUES(?, ?, ?, ?, ?)`,
		s.NewULID(), userID, tokenHash, expiresAt.UTC().Format(time.RFC3339), NowUTC(),
	)
	if err != nil {
		return fmt.Errorf("store refresh token: %w", err)
	}
	return nil
}

// RotateRefreshToken atomically verifies an active refresh token, revokes it, and inserts the replacement.
func (s *Store) RotateRefreshToken(ctx context.Context, oldHash, newHash string, newExpiresAt time.Time) (*model.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var tokenID, userID, expiresAtStr string
	var revokedAt sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT id, user_id, expires_at, revoked_at FROM refresh_tokens WHERE token_hash = ?`,
		oldHash,
	).Scan(&tokenID, &userID, &expiresAtStr, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup refresh token: %w", err)
	}
	if revokedAt.Valid && revokedAt.String != "" {
		return nil, ErrNotFound
	}
	exp, err := time.Parse(time.RFC3339, expiresAtStr)
	if err != nil || time.Now().UTC().After(exp) {
		return nil, ErrNotFound
	}

	now := NowUTC()
	if _, err := tx.ExecContext(ctx,
		`UPDATE refresh_tokens SET revoked_at = ? WHERE id = ?`,
		now, tokenID,
	); err != nil {
		return nil, fmt.Errorf("revoke old refresh token: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO refresh_tokens(id, user_id, token_hash, expires_at, created_at) VALUES(?, ?, ?, ?, ?)`,
		s.NewULID(), userID, newHash, newExpiresAt.UTC().Format(time.RFC3339), now,
	); err != nil {
		return nil, fmt.Errorf("insert rotated refresh token: %w", err)
	}

	u := &model.User{}
	if err := tx.QueryRowContext(ctx,
		`SELECT id, username, password_hash, created_at, updated_at FROM users WHERE id = ?`,
		userID,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt); err != nil {
		return nil, fmt.Errorf("load user for rotated token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Store) RevokeRefreshToken(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE refresh_tokens SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL`,
		NowUTC(), tokenHash,
	)
	return err
}

func (s *Store) RevokeAllUserRefreshTokens(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE refresh_tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
		NowUTC(), userID,
	)
	return err
}

// Device Store

func computeDeviceStatus(d *model.Device) {
	if d.RevokedAt != "" || d.Status == model.DeviceStatusRevoked {
		d.Status = model.DeviceStatusRevoked
		return
	}
	if d.LastSeenAt != "" {
		if t, err := time.Parse(time.RFC3339, d.LastSeenAt); err == nil {
			if time.Since(t) <= deviceOnlineWindow {
				d.Status = model.DeviceStatusOnline
				return
			}
		}
	}
	d.Status = model.DeviceStatusOffline
}

func scanDevice(scanner interface {
	Scan(dest ...any) error
}) (*model.Device, error) {
	d := &model.Device{}
	var activeProjectID, lastSeenAt, revokedAt sql.NullString
	var gitDirty int
	err := scanner.Scan(
		&d.ID, &d.Name, &d.OS, &d.Hostname, &d.TokenHash, &d.TokenPrefix,
		&d.Status, &activeProjectID, &d.ActiveProjectGitFingerprint,
		&d.ActiveLocalPath, &d.ActiveBranch, &d.ActiveCommit, &gitDirty,
		&d.ActiveAgent, &lastSeenAt, &revokedAt, &d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	d.ActiveProjectID = activeProjectID.String
	d.LastSeenAt = lastSeenAt.String
	d.RevokedAt = revokedAt.String
	d.GitDirty = gitDirty != 0
	computeDeviceStatus(d)
	return d, nil
}

const deviceSelectCols = `
	id, name, os, hostname, token_hash, token_prefix,
	status, active_project_id, active_project_git_fingerprint,
	active_local_path, active_branch, active_commit, git_dirty,
	active_agent, last_seen_at, revoked_at, created_at, updated_at`

func (s *Store) CreateDevice(ctx context.Context, name, osName, hostname, tokenHash, tokenPrefix string) (*model.Device, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: device name is required", ErrInvalidArgument)
	}
	now := NowUTC()
	d := &model.Device{
		ID:          s.NewULID(),
		Name:        name,
		OS:          strings.TrimSpace(osName),
		Hostname:    strings.TrimSpace(hostname),
		TokenHash:   tokenHash,
		TokenPrefix: tokenPrefix,
		Status:      model.DeviceStatusOffline,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO devices(
			id, name, os, hostname, token_hash, token_prefix, status, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, d.OS, d.Hostname, d.TokenHash, d.TokenPrefix, d.Status, d.CreatedAt, d.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert device: %w", err)
	}
	return d, nil
}

func (s *Store) ListDevices(ctx context.Context) ([]model.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceSelectCols+` FROM devices ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()

	devices := []model.Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		devices = append(devices, *d)
	}
	return devices, rows.Err()
}

func (s *Store) GetDeviceByID(ctx context.Context, id string) (*model.Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceSelectCols+` FROM devices WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get device by id: %w", err)
	}
	return d, nil
}

// GetActiveDeviceByTokenHash implements auth.DeviceLookup.
func (s *Store) GetActiveDeviceByTokenHash(ctx context.Context, tokenHash string) (*model.Device, error) {
	d, err := scanDevice(s.db.QueryRowContext(ctx,
		`SELECT `+deviceSelectCols+` FROM devices WHERE token_hash = ? AND revoked_at IS NULL AND status != 'revoked'`,
		tokenHash,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get active device by token hash: %w", err)
	}
	return d, nil
}

func (s *Store) RevokeDevice(ctx context.Context, id string) (*model.Device, error) {
	now := NowUTC()
	res, err := s.db.ExecContext(ctx,
		`UPDATE devices SET status = 'revoked', revoked_at = ?, updated_at = ? WHERE id = ?`,
		now, now, id,
	)
	if err != nil {
		return nil, fmt.Errorf("revoke device: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetDeviceByID(ctx, id)
}

func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete device: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateDeviceMeta(ctx context.Context, deviceID string, meta *model.SyncDeviceMeta, activeProjectID string) error {
	now := NowUTC()
	if meta == nil {
		_, err := s.db.ExecContext(ctx,
			`UPDATE devices SET status = 'online', last_seen_at = ?, updated_at = ? WHERE id = ? AND revoked_at IS NULL`,
			now, now, deviceID,
		)
		return err
	}

	seenAt := NormalizeTimestamp(meta.SentAt, now)
	// Ensure server receives an accurate online heartbeat even if client clock slightly lags.
	if t, err := time.Parse(time.RFC3339, seenAt); err != nil || time.Since(t) > 2*time.Minute {
		seenAt = now
	}

	dirtyInt := 0
	if meta.GitDirty {
		dirtyInt = 1
	}

	normFP := model.NormalizeGitFingerprint(meta.ActiveProjectGitFingerprint)
	normPath := model.NormalizeLocalPath(meta.ActiveLocalPath)

	_, err := s.db.ExecContext(ctx, `
		UPDATE devices
		SET os = CASE WHEN ? != '' THEN ? ELSE os END,
		    hostname = CASE WHEN ? != '' THEN ? ELSE hostname END,
		    status = 'online',
		    active_project_id = CASE WHEN ? != '' THEN ? ELSE active_project_id END,
		    active_project_git_fingerprint = ?,
		    active_local_path = ?,
		    active_branch = ?,
		    active_commit = ?,
		    git_dirty = ?,
		    active_agent = ?,
		    last_seen_at = ?,
		    updated_at = ?
		WHERE id = ? AND revoked_at IS NULL`,
		strings.TrimSpace(meta.OS), strings.TrimSpace(meta.OS),
		strings.TrimSpace(meta.Hostname), strings.TrimSpace(meta.Hostname),
		activeProjectID, activeProjectID,
		normFP, normPath, strings.TrimSpace(meta.ActiveBranch), strings.TrimSpace(meta.ActiveCommit),
		dirtyInt, strings.TrimSpace(meta.ActiveAgent), seenAt, now, deviceID,
	)
	if err != nil {
		return fmt.Errorf("update device meta: %w", err)
	}
	return nil
}
