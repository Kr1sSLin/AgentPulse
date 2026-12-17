package outbox

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/agentpulse/agent-daemon/internal/syncclient"
	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite"
)

const (
	KindSessionDelta = "session_delta"
	KindTaskMutation = "task_mutation"
	KindHandoff      = "handoff"
	KindProjectHint  = "project_hint"
)

// OutboxEvent represents one persisted item waiting to be flushed to POST /api/v1/sync/push.
type OutboxEvent struct {
	ID          string
	Kind        string
	PayloadJSON string
	RetryCount  int
	NextRetryAt time.Time
	LastError   string
	CreatedAt   time.Time
}

// Stats summarizes local SQLite daemon state for `agentpulse status`.
type Stats struct {
	PendingOutbox    int    `json:"pending_outbox"`
	TrackedFiles     int    `json:"tracked_files"`
	CachedProjects   int    `json:"cached_projects"`
	CachedMilestones int    `json:"cached_milestones"`
	CachedTasks      int    `json:"cached_tasks"`
	CachedHandoffs   int    `json:"cached_handoffs"`
	CachedSessions   int    `json:"cached_sessions"`
	LastSyncAt       string `json:"last_sync_at"`
	LastPullAt       string `json:"last_pull_at"`
	DeviceID         string `json:"device_id"`
}

// Store wraps the local pure-Go SQLite database storing file cursors, offline outbox events,
// and the local read cache powering offline MCP operations.
type Store struct {
	db *sql.DB
}

var (
	ulidMu      sync.Mutex
	ulidEntropy = ulid.Monotonic(rand.Reader, 0)
)

// NewULID generates a monotonic ULID string.
func NewULID() string {
	ulidMu.Lock()
	defer ulidMu.Unlock()
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), ulidEntropy).String()
}

// Open opens (or creates) the local SQLite database at dbPath and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("dbPath must not be empty")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db}
	if err := s.initPragmasAndSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) initPragmasAndSchema() error {
	stmts := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA busy_timeout=5000;`,
		`PRAGMA synchronous=NORMAL;`,
		`PRAGMA foreign_keys=OFF;`,
		`CREATE TABLE IF NOT EXISTS file_cursors (
			file_path TEXT PRIMARY KEY,
			byte_offset INTEGER NOT NULL DEFAULT 0,
			last_seq INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS outbox_events (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			retry_count INTEGER NOT NULL DEFAULT 0,
			next_retry_at TEXT NOT NULL,
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_outbox_retry ON outbox_events(next_retry_at, created_at);`,
		`CREATE TABLE IF NOT EXISTS cached_projects (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			git_fingerprint TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cached_projects_fp ON cached_projects(git_fingerprint);`,
		`CREATE TABLE IF NOT EXISTS cached_project_bindings (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			device_id TEXT NOT NULL DEFAULT '',
			local_path TEXT NOT NULL,
			updated_at TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE TABLE IF NOT EXISTS cached_milestones (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT '',
			start_date TEXT NOT NULL DEFAULT '',
			due_date TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS cached_tasks (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL DEFAULT '',
			milestone_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'todo',
			priority TEXT NOT NULL DEFAULT 'p2',
			progress_pct INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			version INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cached_tasks_proj ON cached_tasks(project_id, status);`,
		`CREATE TABLE IF NOT EXISTS cached_handoffs (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL DEFAULT '',
			device_id TEXT NOT NULL DEFAULT '',
			agent_type TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			git_branch TEXT NOT NULL DEFAULT '',
			git_commit TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cached_handoffs_proj ON cached_handoffs(project_id, created_at DESC);`,
		`CREATE TABLE IF NOT EXISTS cached_sessions (
			id TEXT PRIMARY KEY,
			external_session_id TEXT NOT NULL DEFAULT '',
			project_id TEXT NOT NULL DEFAULT '',
			agent_type TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			local_path TEXT NOT NULL DEFAULT '',
			last_active_at TEXT NOT NULL DEFAULT '',
			raw_json TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS cached_session_messages (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			agent_type TEXT NOT NULL DEFAULT '',
			seq INTEGER NOT NULL DEFAULT 0,
			role TEXT NOT NULL DEFAULT '',
			content_text TEXT NOT NULL DEFAULT '',
			timestamp TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cached_msgs_session ON cached_session_messages(session_id, seq);`,
		`CREATE TABLE IF NOT EXISTS kv_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("init sqlite schema (%s): %w", stmt[:min(40, len(stmt))], err)
		}
	}
	return nil
}

// --- File Cursors (implements adapters.CursorStore) ---

func (s *Store) GetCursor(filePath string) (byteOffset int64, lastSeq int, err error) {
	err = s.db.QueryRow(
		`SELECT byte_offset, last_seq FROM file_cursors WHERE file_path = ?`,
		filePath,
	).Scan(&byteOffset, &lastSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return byteOffset, lastSeq, err
}

func (s *Store) SetCursor(filePath string, byteOffset int64, lastSeq int) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO file_cursors(file_path, byte_offset, last_seq, updated_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(file_path) DO UPDATE SET
		   byte_offset = excluded.byte_offset,
		   last_seq = excluded.last_seq,
		   updated_at = excluded.updated_at`,
		filePath, byteOffset, lastSeq, now,
	)
	return err
}

// --- Outbox Queue ---

func (s *Store) Enqueue(id, kind string, payload any) (string, error) {
	if id == "" {
		id = NewULID()
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal outbox payload: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.Exec(
		`INSERT OR IGNORE INTO outbox_events(id, kind, payload_json, retry_count, next_retry_at, last_error, created_at)
		 VALUES(?, ?, ?, 0, ?, '', ?)`,
		id, kind, string(b), now, now,
	)
	return id, err
}

// EnqueueWithCursor atomically enqueues an outbox event AND advances the corresponding file cursor.
func (s *Store) EnqueueWithCursor(id, kind string, payload any, filePath string, byteOffset int64, lastSeq int) (string, error) {
	return s.EnqueueWithCursorAt(id, kind, payload, filePath, byteOffset, lastSeq, time.Now().UTC())
}

// EnqueueWithCursorAt is like EnqueueWithCursor with an explicit reference clock (for deterministic backoff tests).
func (s *Store) EnqueueWithCursorAt(id, kind string, payload any, filePath string, byteOffset int64, lastSeq int, refNow time.Time) (string, error) {
	if id == "" {
		id = NewULID()
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal outbox payload: %w", err)
	}
	now := refNow.UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO outbox_events(id, kind, payload_json, retry_count, next_retry_at, last_error, created_at)
		 VALUES(?, ?, ?, 0, ?, '', ?)`,
		id, kind, string(b), now, now,
	); err != nil {
		return "", err
	}

	if _, err := tx.Exec(
		`INSERT INTO file_cursors(file_path, byte_offset, last_seq, updated_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(file_path) DO UPDATE SET
		   byte_offset = excluded.byte_offset,
		   last_seq = excluded.last_seq,
		   updated_at = excluded.updated_at`,
		filePath, byteOffset, lastSeq, now,
	); err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

// ListDueOutbox returns up to limit outbox events eligible for delivery at or before now.
func (s *Store) ListDueOutbox(now time.Time, limit int) ([]OutboxEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	nowStr := now.UTC().Format(time.RFC3339)
	rows, err := s.db.Query(
		`SELECT id, kind, payload_json, retry_count, next_retry_at, last_error, created_at
		 FROM outbox_events
		 WHERE next_retry_at <= ?
		 ORDER BY created_at ASC, id ASC
		 LIMIT ?`,
		nowStr, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []OutboxEvent
	for rows.Next() {
		var ev OutboxEvent
		var nextRetryStr, createdStr string
		if err := rows.Scan(&ev.ID, &ev.Kind, &ev.PayloadJSON, &ev.RetryCount, &nextRetryStr, &ev.LastError, &createdStr); err != nil {
			return nil, err
		}
		ev.NextRetryAt, _ = time.Parse(time.RFC3339, nextRetryStr)
		ev.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		events = append(events, ev)
	}
	return events, rows.Err()
}

// ListAllOutbox returns all pending outbox events regardless of backoff schedule.
func (s *Store) ListAllOutbox(limit int) ([]OutboxEvent, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(
		`SELECT id, kind, payload_json, retry_count, next_retry_at, last_error, created_at
		 FROM outbox_events
		 ORDER BY created_at ASC, id ASC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []OutboxEvent
	for rows.Next() {
		var ev OutboxEvent
		var nextRetryStr, createdStr string
		if err := rows.Scan(&ev.ID, &ev.Kind, &ev.PayloadJSON, &ev.RetryCount, &nextRetryStr, &ev.LastError, &createdStr); err != nil {
			return nil, err
		}
		ev.NextRetryAt, _ = time.Parse(time.RFC3339, nextRetryStr)
		ev.CreatedAt, _ = time.Parse(time.RFC3339, createdStr)
		events = append(events, ev)
	}
	return events, rows.Err()
}

func (s *Store) DeleteOutbox(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare(`DELETE FROM outbox_events WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range ids {
		if _, err := stmt.Exec(id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkOutboxFailure increments retry_count and schedules exponential backoff
// (5s * 2^retry_count, capped at 5 minutes).
func (s *Store) MarkOutboxFailure(ids []string, errMsg string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, id := range ids {
		var retryCount int
		if err := tx.QueryRow(`SELECT retry_count FROM outbox_events WHERE id = ?`, id).Scan(&retryCount); err != nil {
			continue
		}
		delaySec := 5.0 * math.Pow(2, float64(retryCount))
		if delaySec > 300 {
			delaySec = 300
		}
		nextRetry := now.UTC().Add(time.Duration(delaySec) * time.Second).Format(time.RFC3339)
		if _, err := tx.Exec(
			`UPDATE outbox_events
			 SET retry_count = retry_count + 1,
			     next_retry_at = ?,
			     last_error = ?
			 WHERE id = ?`,
			nextRetry, truncateStr(errMsg, 500), id,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResetOutboxBackoff sets next_retry_at to now for all queued items (used for manual `sync` or testing).
func (s *Store) ResetOutboxBackoff(now time.Time) error {
	_, err := s.db.Exec(`UPDATE outbox_events SET next_retry_at = ?`, now.UTC().Format(time.RFC3339))
	return err
}

// --- KV Metadata ---

func (s *Store) GetKV(key string) (string, error) {
	var val string
	err := s.db.QueryRow(`SELECT value FROM kv_meta WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) SetKV(key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO kv_meta(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, now,
	)
	return err
}

// --- Local Read Cache (Offline MCP Support) ---

func (s *Store) ApplyPull(resp *syncclient.PullResponse) error {
	if resp == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, p := range resp.Projects {
		raw, _ := json.Marshal(p)
		if _, err := tx.Exec(
			`INSERT INTO cached_projects(id, name, git_fingerprint, description, updated_at, raw_json)
			 VALUES(?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   name = excluded.name,
			   git_fingerprint = excluded.git_fingerprint,
			   description = excluded.description,
			   updated_at = excluded.updated_at,
			   raw_json = excluded.raw_json`,
			p.ID, p.Name, p.GitFingerprint, p.Description, p.UpdatedAt, string(raw),
		); err != nil {
			return err
		}
	}

	for _, b := range resp.ProjectBindings {
		if _, err := tx.Exec(
			`INSERT INTO cached_project_bindings(id, project_id, device_id, local_path, updated_at)
			 VALUES(?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   project_id = excluded.project_id,
			   device_id = excluded.device_id,
			   local_path = excluded.local_path,
			   updated_at = excluded.updated_at`,
			b.ID, b.ProjectID, b.DeviceID, b.LocalPath, b.UpdatedAt,
		); err != nil {
			return err
		}
	}

	for _, m := range resp.Milestones {
		raw, _ := json.Marshal(m)
		if _, err := tx.Exec(
			`INSERT INTO cached_milestones(id, project_id, title, status, start_date, due_date, updated_at, raw_json)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   project_id = excluded.project_id,
			   title = excluded.title,
			   status = excluded.status,
			   start_date = excluded.start_date,
			   due_date = excluded.due_date,
			   updated_at = excluded.updated_at,
			   raw_json = excluded.raw_json`,
			m.ID, m.ProjectID, m.Title, m.Status, m.StartDate, m.DueDate, m.UpdatedAt, string(raw),
		); err != nil {
			return err
		}
	}

	for _, t := range resp.Tasks {
		raw, _ := json.Marshal(t)
		if _, err := tx.Exec(
			`INSERT INTO cached_tasks(id, project_id, milestone_id, title, description, status, priority, progress_pct, note, version, updated_at, raw_json)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   project_id = excluded.project_id,
			   milestone_id = excluded.milestone_id,
			   title = excluded.title,
			   description = excluded.description,
			   status = excluded.status,
			   priority = excluded.priority,
			   progress_pct = excluded.progress_pct,
			   note = excluded.note,
			   version = excluded.version,
			   updated_at = excluded.updated_at,
			   raw_json = excluded.raw_json`,
			t.ID, t.ProjectID, t.MilestoneID, t.Title, t.Description, t.Status, t.Priority, t.ProgressPct, t.Note, t.Version, t.UpdatedAt, string(raw),
		); err != nil {
			return err
		}
	}

	for _, h := range resp.Handoffs {
		raw, _ := json.Marshal(h)
		if _, err := tx.Exec(
			`INSERT INTO cached_handoffs(id, project_id, device_id, agent_type, source, summary, git_branch, git_commit, created_at, raw_json)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET
			   project_id = excluded.project_id,
			   device_id = excluded.device_id,
			   agent_type = excluded.agent_type,
			   source = excluded.source,
			   summary = excluded.summary,
			   git_branch = excluded.git_branch,
			   git_commit = excluded.git_commit,
			   created_at = excluded.created_at,
			   raw_json = excluded.raw_json`,
			h.ID, h.ProjectID, h.DeviceID, h.AgentType, h.Source, h.Summary, h.GitBranch, h.GitCommit, h.CreatedAt, string(raw),
		); err != nil {
			return err
		}
	}

	if resp.ServerTime != "" {
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.Exec(
			`INSERT INTO kv_meta(key, value, updated_at) VALUES('last_pull_at', ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			resp.ServerTime, now,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) UpsertCachedProject(p syncclient.Project) error {
	if p.ID == "" {
		return nil
	}
	raw, _ := json.Marshal(p)
	_, err := s.db.Exec(
		`INSERT INTO cached_projects(id, name, git_fingerprint, description, updated_at, raw_json)
		 VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   name = CASE WHEN excluded.name != '' THEN excluded.name ELSE cached_projects.name END,
		   git_fingerprint = CASE WHEN excluded.git_fingerprint != '' THEN excluded.git_fingerprint ELSE cached_projects.git_fingerprint END,
		   description = CASE WHEN excluded.description != '' THEN excluded.description ELSE cached_projects.description END,
		   updated_at = excluded.updated_at,
		   raw_json = excluded.raw_json`,
		p.ID, p.Name, p.GitFingerprint, p.Description, p.UpdatedAt, string(raw),
	)
	return err
}

func (s *Store) UpsertCachedTask(t syncclient.Task) error {
	if t.ID == "" {
		return nil
	}
	if t.UpdatedAt == "" {
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	raw, _ := json.Marshal(t)
	_, err := s.db.Exec(
		`INSERT INTO cached_tasks(id, project_id, milestone_id, title, description, status, priority, progress_pct, note, version, updated_at, raw_json)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   project_id = CASE WHEN excluded.project_id != '' THEN excluded.project_id ELSE cached_tasks.project_id END,
		   milestone_id = CASE WHEN excluded.milestone_id != '' THEN excluded.milestone_id ELSE cached_tasks.milestone_id END,
		   title = CASE WHEN excluded.title != '' THEN excluded.title ELSE cached_tasks.title END,
		   description = CASE WHEN excluded.description != '' THEN excluded.description ELSE cached_tasks.description END,
		   status = excluded.status,
		   priority = CASE WHEN excluded.priority != '' THEN excluded.priority ELSE cached_tasks.priority END,
		   progress_pct = excluded.progress_pct,
		   note = excluded.note,
		   version = excluded.version,
		   updated_at = excluded.updated_at,
		   raw_json = excluded.raw_json`,
		t.ID, t.ProjectID, t.MilestoneID, t.Title, t.Description, t.Status, t.Priority, t.ProgressPct, t.Note, t.Version, t.UpdatedAt, string(raw),
	)
	return err
}

func (s *Store) GetCachedTask(taskID string) (*syncclient.Task, error) {
	var raw string
	err := s.db.QueryRow(`SELECT raw_json FROM cached_tasks WHERE id = ?`, taskID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t syncclient.Task
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) UpsertCachedHandoff(h syncclient.Handoff) error {
	if h.ID == "" {
		return nil
	}
	if h.CreatedAt == "" {
		h.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	raw, _ := json.Marshal(h)
	_, err := s.db.Exec(
		`INSERT INTO cached_handoffs(id, project_id, device_id, agent_type, source, summary, git_branch, git_commit, created_at, raw_json)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   project_id = excluded.project_id,
		   summary = excluded.summary,
		   git_branch = excluded.git_branch,
		   git_commit = excluded.git_commit,
		   raw_json = excluded.raw_json`,
		h.ID, h.ProjectID, h.DeviceID, h.AgentType, h.Source, h.Summary, h.GitBranch, h.GitCommit, h.CreatedAt, string(raw),
	)
	return err
}

// CacheSessionDelta caches locally scanned (and already redacted!) session messages
// so offline `search_history` can find recent local agent conversations immediately.
func (s *Store) CacheSessionDelta(delta syncclient.SessionDeltaPayload) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	sessKey := delta.AgentType + ":" + delta.ExternalSessionID
	raw, _ := json.Marshal(map[string]any{
		"external_session_id": delta.ExternalSessionID,
		"agent_type":          delta.AgentType,
		"project_id":          delta.ProjectID,
		"title":               delta.Title,
		"local_path":          delta.LocalPath,
		"last_active_at":      delta.LastActiveAt,
	})
	if _, err := tx.Exec(
		`INSERT INTO cached_sessions(id, external_session_id, project_id, agent_type, title, local_path, last_active_at, raw_json)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   project_id = CASE WHEN excluded.project_id != '' THEN excluded.project_id ELSE cached_sessions.project_id END,
		   title = CASE WHEN excluded.title != '' THEN excluded.title ELSE cached_sessions.title END,
		   local_path = CASE WHEN excluded.local_path != '' THEN excluded.local_path ELSE cached_sessions.local_path END,
		   last_active_at = excluded.last_active_at,
		   raw_json = excluded.raw_json`,
		sessKey, delta.ExternalSessionID, delta.ProjectID, delta.AgentType, delta.Title, delta.LocalPath, delta.LastActiveAt, string(raw),
	); err != nil {
		return err
	}

	for _, m := range delta.Messages {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO cached_session_messages(id, session_id, project_id, agent_type, seq, role, content_text, timestamp)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
			m.ID, sessKey, delta.ProjectID, delta.AgentType, m.Seq, m.Role, m.ContentText, m.Timestamp,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CacheBriefResponse refreshes local cache entries returned by GET /api/v1/mcp/brief.
func (s *Store) CacheBriefResponse(resp *syncclient.BriefResponse) error {
	if resp == nil {
		return nil
	}
	pull := &syncclient.PullResponse{
		Milestones: resp.ActiveMilestones,
		Tasks:      resp.Tasks,
		Handoffs:   resp.RecentHandoffs,
	}
	if resp.Project != nil && resp.Project.ID != "" {
		pull.Projects = []syncclient.Project{*resp.Project}
	}
	return s.ApplyPull(pull)
}

// FindCachedProject resolves a project by ID, git_fingerprint, or cached local_path binding.
func (s *Store) FindCachedProject(projectID, gitFingerprint, localPath string) (*syncclient.Project, error) {
	if projectID != "" {
		var raw string
		err := s.db.QueryRow(`SELECT raw_json FROM cached_projects WHERE id = ?`, projectID).Scan(&raw)
		if err == nil {
			var p syncclient.Project
			if json.Unmarshal([]byte(raw), &p) == nil {
				return &p, nil
			}
		}
	}
	if gitFingerprint != "" {
		var raw string
		err := s.db.QueryRow(`SELECT raw_json FROM cached_projects WHERE lower(git_fingerprint) = lower(?) LIMIT 1`, gitFingerprint).Scan(&raw)
		if err == nil {
			var p syncclient.Project
			if json.Unmarshal([]byte(raw), &p) == nil {
				return &p, nil
			}
		}
	}
	if localPath != "" {
		norm := normalizePathForMatch(localPath)
		rows, err := s.db.Query(`SELECT project_id, local_path FROM cached_project_bindings`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var pid, lp string
				if rows.Scan(&pid, &lp) == nil {
					nl := normalizePathForMatch(lp)
					if norm == nl || strings.HasPrefix(norm, nl+"/") {
						return s.FindCachedProject(pid, "", "")
					}
				}
			}
		}
	}
	return nil, nil
}

// GetOfflineBrief builds a BriefResponse from local SQLite read cache.
func (s *Store) GetOfflineBrief(projectID, gitFingerprint, localPath string) (*syncclient.BriefResponse, error) {
	proj, err := s.FindCachedProject(projectID, gitFingerprint, localPath)
	if err != nil {
		return nil, err
	}
	resolvedID := projectID
	if proj != nil {
		resolvedID = proj.ID
	}

	milestones, err := s.listCachedMilestones(resolvedID)
	if err != nil {
		return nil, err
	}
	tasks, err := s.ListCachedTasks(resolvedID, "", "")
	if err != nil {
		return nil, err
	}
	handoffs, err := s.listCachedHandoffs(resolvedID, 3)
	if err != nil {
		return nil, err
	}

	return &syncclient.BriefResponse{
		Project:          proj,
		ActiveMilestones: milestones,
		Tasks:            tasks,
		RecentHandoffs:   handoffs,
		ActiveDevices:    []syncclient.Device{},
	}, nil
}

func (s *Store) listCachedMilestones(projectID string) ([]syncclient.Milestone, error) {
	query := `SELECT raw_json FROM cached_milestones`
	var args []any
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY due_date ASC, id ASC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := []syncclient.Milestone{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m syncclient.Milestone
		if json.Unmarshal([]byte(raw), &m) == nil {
			res = append(res, m)
		}
	}
	return res, rows.Err()
}

func (s *Store) ListCachedTasks(projectID, status, milestoneID string) ([]syncclient.Task, error) {
	query := `SELECT raw_json FROM cached_tasks WHERE 1=1`
	var args []any
	if projectID != "" {
		query += ` AND project_id = ?`
		args = append(args, projectID)
	}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	if milestoneID != "" {
		query += ` AND milestone_id = ?`
		args = append(args, milestoneID)
	}
	query += ` ORDER BY updated_at DESC, id DESC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := []syncclient.Task{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var t syncclient.Task
		if json.Unmarshal([]byte(raw), &t) == nil {
			res = append(res, t)
		}
	}
	return res, rows.Err()
}

func (s *Store) listCachedHandoffs(projectID string, limit int) ([]syncclient.Handoff, error) {
	if limit <= 0 {
		limit = 3
	}
	query := `SELECT raw_json FROM cached_handoffs`
	var args []any
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := []syncclient.Handoff{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var h syncclient.Handoff
		if json.Unmarshal([]byte(raw), &h) == nil {
			res = append(res, h)
		}
	}
	return res, rows.Err()
}

// SearchOffline searches cached_session_messages and cached_handoffs using case-insensitive substring match.
func (s *Store) SearchOffline(queryStr, projectID, agentType string, limit int) (*syncclient.SearchResponse, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	like := "%" + strings.ToLower(strings.TrimSpace(queryStr)) + "%"

	resp := &syncclient.SearchResponse{
		Query:       queryStr,
		SessionHits: []syncclient.SessionHit{},
		HandoffHits: []syncclient.HandoffHit{},
	}

	// Search cached session messages
	msgQ := `SELECT id, session_id, project_id, agent_type, seq, role, content_text, timestamp
	         FROM cached_session_messages
	         WHERE lower(content_text) LIKE ?`
	msgArgs := []any{like}
	if projectID != "" {
		msgQ += ` AND project_id = ?`
		msgArgs = append(msgArgs, projectID)
	}
	if agentType != "" {
		msgQ += ` AND agent_type = ?`
		msgArgs = append(msgArgs, agentType)
	}
	msgQ += ` ORDER BY timestamp DESC LIMIT ?`
	msgArgs = append(msgArgs, limit)

	rows, err := s.db.Query(msgQ, msgArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var hit syncclient.SessionHit
		var content string
		if err := rows.Scan(&hit.MessageID, &hit.SessionID, &hit.ProjectID, &hit.AgentType, &hit.Seq, &hit.Role, &content, &hit.Timestamp); err == nil {
			hit.Snippet = buildSnippet(content, queryStr, 200)
			resp.SessionHits = append(resp.SessionHits, hit)
		}
	}
	rows.Close()

	// Search cached handoffs
	hQ := `SELECT id, project_id, device_id, agent_type, source, summary, git_branch, git_commit, created_at
	       FROM cached_handoffs
	       WHERE lower(summary) LIKE ? OR lower(raw_json) LIKE ?`
	hArgs := []any{like, like}
	if projectID != "" {
		hQ += ` AND project_id = ?`
		hArgs = append(hArgs, projectID)
	}
	if agentType != "" {
		hQ += ` AND agent_type = ?`
		hArgs = append(hArgs, agentType)
	}
	hQ += ` ORDER BY created_at DESC LIMIT ?`
	hArgs = append(hArgs, limit)

	hRows, err := s.db.Query(hQ, hArgs...)
	if err != nil {
		return nil, err
	}
	for hRows.Next() {
		var hit syncclient.HandoffHit
		if err := hRows.Scan(&hit.ID, &hit.ProjectID, &hit.DeviceID, &hit.AgentType, &hit.Source, &hit.Summary, &hit.GitBranch, &hit.GitCommit, &hit.CreatedAt); err == nil {
			hit.HandoffID = hit.ID
			hit.Snippet = buildSnippet(hit.Summary, queryStr, 200)
			resp.HandoffHits = append(resp.HandoffHits, hit)
		}
	}
	hRows.Close()

	return resp, nil
}

// GetStats returns aggregate row counts and sync timestamps for `agentpulse status`.
func (s *Store) GetStats() (*Stats, error) {
	st := &Stats{}
	queries := []struct {
		sql  string
		dest *int
	}{
		{`SELECT COUNT(*) FROM outbox_events`, &st.PendingOutbox},
		{`SELECT COUNT(*) FROM file_cursors`, &st.TrackedFiles},
		{`SELECT COUNT(*) FROM cached_projects`, &st.CachedProjects},
		{`SELECT COUNT(*) FROM cached_milestones`, &st.CachedMilestones},
		{`SELECT COUNT(*) FROM cached_tasks`, &st.CachedTasks},
		{`SELECT COUNT(*) FROM cached_handoffs`, &st.CachedHandoffs},
		{`SELECT COUNT(*) FROM cached_sessions`, &st.CachedSessions},
	}
	for _, q := range queries {
		if err := s.db.QueryRow(q.sql).Scan(q.dest); err != nil {
			return nil, err
		}
	}
	st.LastSyncAt, _ = s.GetKV("last_sync_at")
	st.LastPullAt, _ = s.GetKV("last_pull_at")
	st.DeviceID, _ = s.GetKV("device_id")
	return st, nil
}

func buildSnippet(text, query string, maxLen int) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	if len(cleaned) <= maxLen {
		return cleaned
	}
	idx := strings.Index(strings.ToLower(cleaned), strings.ToLower(strings.TrimSpace(query)))
	if idx < 0 {
		return cleaned[:maxLen] + "..."
	}
	start := idx - maxLen/3
	if start < 0 {
		start = 0
	}
	end := start + maxLen
	if end > len(cleaned) {
		end = len(cleaned)
	}
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(cleaned) {
		suffix = "..."
	}
	return prefix + cleaned[start:end] + suffix
}

func normalizePathForMatch(p string) string {
	s := strings.TrimRight(filepath.ToSlash(filepath.Clean(p)), "/")
	if runtime.GOOS == "windows" {
		s = strings.ToLower(s)
	}
	return s
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
