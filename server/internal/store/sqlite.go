package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agentpulse/server/internal/model"
	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrConflict           = errors.New("conflict")
	ErrAlreadyInitialized = errors.New("already initialized")
	ErrInvalidArgument    = errors.New("invalid argument")
)

// ConflictError provides structured details for optimistic concurrency failures.
type ConflictError struct {
	Message        string
	Expected       int
	CurrentVersion int
}

func (e *ConflictError) Error() string {
	return e.Message
}

func (e *ConflictError) Unwrap() error {
	return ErrConflict
}

// Store owns the SQLite database connection and data directory (blobs, backups).
type Store struct {
	db                *sql.DB
	dataDir           string
	dbPath            string
	ulidMu            sync.Mutex
	entropy           *ulid.MonotonicEntropy
	hookMu            sync.RWMutex
	notificationHook  func(model.NotificationEvent)
	sessionIngestHook func(sessionID string)
	kbSearchHook      func(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error)
}

func (s *Store) SetNotificationHook(fn func(model.NotificationEvent)) {
	s.hookMu.Lock()
	s.notificationHook = fn
	s.hookMu.Unlock()
}

func (s *Store) fireNotificationHook(ev model.NotificationEvent) {
	s.hookMu.RLock()
	fn := s.notificationHook
	s.hookMu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

func (s *Store) SetSessionIngestHook(fn func(sessionID string)) {
	s.hookMu.Lock()
	s.sessionIngestHook = fn
	s.hookMu.Unlock()
}

func (s *Store) fireSessionIngestHook(sessionID string) {
	s.hookMu.RLock()
	fn := s.sessionIngestHook
	s.hookMu.RUnlock()
	if fn != nil && sessionID != "" {
		fn(sessionID)
	}
}

func (s *Store) SetKBSearchHook(fn func(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error)) {
	s.hookMu.Lock()
	s.kbSearchHook = fn
	s.hookMu.Unlock()
}

func (s *Store) runKBSearchHook(ctx context.Context, query, projectID string, limit int) []model.KBSearchHit {
	s.hookMu.RLock()
	fn := s.kbSearchHook
	s.hookMu.RUnlock()
	if fn == nil {
		return []model.KBSearchHit{}
	}
	hits, err := fn(ctx, query, projectID, limit)
	if err != nil || hits == nil {
		return []model.KBSearchHit{}
	}
	return hits
}

// Open initializes the data directory, opens SQLite in WAL mode, and runs versioned migrations.
func Open(dataDir string) (*Store, error) {
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	for _, sub := range []string{"blobs/sessions", "blobs/kb", "backups"} {
		if err := os.MkdirAll(filepath.Join(absDir, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create subdir %s: %w", sub, err)
		}
	}

	dbPath := filepath.Join(absDir, "agentpulse.db")
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)",
		filepath.ToSlash(dbPath))

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single pooled connection ensures consistent per-connection pragmas and zero SQLITE_BUSY write contention.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	s := &Store{
		db:      db,
		dataDir: absDir,
		dbPath:  dbPath,
		entropy: ulid.Monotonic(rand.Reader, 0),
	}

	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) DB() *sql.DB {
	return s.db
}

// NewULID generates a monotonically increasing ULID string.
func (s *Store) NewULID() string {
	s.ulidMu.Lock()
	defer s.ulidMu.Unlock()
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), s.entropy).String()
}

// NowUTC returns current UTC timestamp in RFC3339 format.
func NowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func timeNowUTCAddDays(days int) string {
	return time.Now().UTC().AddDate(0, 0, days).Format(time.RFC3339)
}

// NormalizeTimestamp validates an RFC3339 string and normalizes it to UTC, or returns fallback.
func NormalizeTimestamp(raw string, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return fallback
}

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "phase1_initial_schema",
		sql: `
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS refresh_tokens (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user_id ON refresh_tokens(user_id);

CREATE TABLE IF NOT EXISTS projects (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    git_fingerprint TEXT,
    status TEXT NOT NULL DEFAULT 'active',
    color TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_projects_git_fingerprint
    ON projects(git_fingerprint) WHERE git_fingerprint IS NOT NULL AND git_fingerprint != '';

CREATE TABLE IF NOT EXISTS devices (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    os TEXT NOT NULL DEFAULT '',
    hostname TEXT NOT NULL DEFAULT '',
    token_hash TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'offline',
    active_project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    active_project_git_fingerprint TEXT NOT NULL DEFAULT '',
    active_local_path TEXT NOT NULL DEFAULT '',
    active_branch TEXT NOT NULL DEFAULT '',
    active_commit TEXT NOT NULL DEFAULT '',
    git_dirty INTEGER NOT NULL DEFAULT 0,
    active_agent TEXT NOT NULL DEFAULT '',
    last_seen_at TEXT,
    revoked_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_devices_token_hash ON devices(token_hash);

CREATE TABLE IF NOT EXISTS project_bindings (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    local_path TEXT NOT NULL,
    git_fingerprint TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(device_id, local_path)
);
CREATE INDEX IF NOT EXISTS idx_project_bindings_project_id ON project_bindings(project_id);
CREATE INDEX IF NOT EXISTS idx_project_bindings_device_id ON project_bindings(device_id);

CREATE TABLE IF NOT EXISTS milestones (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'planned',
    start_date TEXT NOT NULL DEFAULT '',
    due_date TEXT NOT NULL DEFAULT '',
    progress_pct INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_milestones_project_id ON milestones(project_id);
CREATE INDEX IF NOT EXISTS idx_milestones_due_date ON milestones(due_date);

CREATE TABLE IF NOT EXISTS tasks (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    milestone_id TEXT REFERENCES milestones(id) ON DELETE SET NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'todo',
    priority TEXT NOT NULL DEFAULT 'p2',
    progress_pct INTEGER NOT NULL DEFAULT 0,
    target_device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    start_date TEXT NOT NULL DEFAULT '',
    due_date TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    field_updated_at_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_project_id ON tasks(project_id);
CREATE INDEX IF NOT EXISTS idx_tasks_milestone_id ON tasks(milestone_id);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);

CREATE TABLE IF NOT EXISTS task_events (
    id TEXT PRIMARY KEY,
    event_id TEXT UNIQUE,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    actor_type TEXT NOT NULL DEFAULT 'user',
    event_type TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    changes_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_task_events_task_id ON task_events(task_id);
CREATE INDEX IF NOT EXISTS idx_task_events_created_at ON task_events(created_at DESC);

CREATE TABLE IF NOT EXISTS agent_sessions (
    id TEXT PRIMARY KEY,
    external_session_id TEXT NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    agent_type TEXT NOT NULL,
    local_path TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    raw_blob_path TEXT NOT NULL DEFAULT '',
    raw_size_bytes INTEGER NOT NULL DEFAULT 0,
    compressed_size_bytes INTEGER NOT NULL DEFAULT 0,
    message_count INTEGER NOT NULL DEFAULT 0,
    redaction_count INTEGER NOT NULL DEFAULT 0,
    started_at TEXT NOT NULL,
    last_active_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(device_id, agent_type, external_session_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_project_id ON agent_sessions(project_id, last_active_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_device_id ON agent_sessions(device_id, last_active_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_last_active ON agent_sessions(last_active_at DESC);

CREATE TABLE IF NOT EXISTS handoff_snapshots (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    session_id TEXT REFERENCES agent_sessions(id) ON DELETE SET NULL,
    session_external_id TEXT NOT NULL DEFAULT '',
    agent_type TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'mcp',
    summary TEXT NOT NULL,
    completed_items_json TEXT NOT NULL DEFAULT '[]',
    next_steps_json TEXT NOT NULL DEFAULT '[]',
    blockers_json TEXT NOT NULL DEFAULT '[]',
    git_branch TEXT NOT NULL DEFAULT '',
    git_commit TEXT NOT NULL DEFAULT '',
    touched_files_json TEXT NOT NULL DEFAULT '[]',
    tokens_segmented TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_handoff_snapshots_project_id ON handoff_snapshots(project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_handoff_snapshots_created_at ON handoff_snapshots(created_at DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS handoff_snapshots_fts USING fts5(
    handoff_id UNINDEXED,
    tokens_segmented,
    tokenize = 'unicode61 remove_diacritics 0'
);

CREATE TABLE IF NOT EXISTS session_messages (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    role TEXT NOT NULL,
    content_text TEXT NOT NULL DEFAULT '',
    tool_name TEXT NOT NULL DEFAULT '',
    tool_summary TEXT NOT NULL DEFAULT '',
    is_collapsed INTEGER NOT NULL DEFAULT 0,
    tokens_segmented TEXT NOT NULL DEFAULT '',
    timestamp TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE(session_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_session_messages_session_seq ON session_messages(session_id, seq ASC);
CREATE INDEX IF NOT EXISTS idx_session_messages_timestamp ON session_messages(timestamp DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS session_messages_fts USING fts5(
    message_id UNINDEXED,
    session_id UNINDEXED,
    tokens_segmented,
    tokenize = 'unicode61 remove_diacritics 0'
);

CREATE TABLE IF NOT EXISTS sync_events (
    event_id TEXT PRIMARY KEY,
    batch_id TEXT NOT NULL DEFAULT '',
    device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    event_type TEXT NOT NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sync_events_batch_id ON sync_events(batch_id);
CREATE INDEX IF NOT EXISTS idx_sync_events_device_id ON sync_events(device_id);

CREATE TABLE IF NOT EXISTS blob_chunks (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    filename TEXT NOT NULL,
    offset INTEGER NOT NULL,
    raw_size_bytes INTEGER NOT NULL DEFAULT 0,
    compressed_size_bytes INTEGER NOT NULL DEFAULT 0,
    blob_path TEXT NOT NULL,
    sha256 TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    UNIQUE(session_id, filename, offset)
);
CREATE INDEX IF NOT EXISTS idx_blob_chunks_session_file ON blob_chunks(session_id, filename, offset ASC);

CREATE TABLE IF NOT EXISTS notification_events (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    severity TEXT NOT NULL DEFAULT 'info',
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    device_id TEXT REFERENCES devices(id) ON DELETE SET NULL,
    entity_type TEXT NOT NULL DEFAULT '',
    entity_id TEXT NOT NULL DEFAULT '',
    dedupe_key TEXT UNIQUE,
    is_read INTEGER NOT NULL DEFAULT 0,
    read_at TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notification_events_created_at ON notification_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_notification_events_is_read ON notification_events(is_read, id);
`,
	},
	{
		version: 2,
		name:    "phase3_and_5_kb_llm_webhooks",
		sql: `
CREATE TABLE IF NOT EXISTS system_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    protocol TEXT NOT NULL,
    base_url TEXT NOT NULL,
    api_key_enc TEXT NOT NULL DEFAULT '',
    api_key_masked TEXT NOT NULL DEFAULT '',
    default_model TEXT NOT NULL DEFAULT '',
    custom_headers_json TEXT NOT NULL DEFAULT '{}',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_model_slots (
    slot TEXT PRIMARY KEY,
    provider_id TEXT NOT NULL REFERENCES llm_providers(id) ON DELETE CASCADE,
    model_id TEXT NOT NULL,
    dimensions INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_usage_logs (
    id TEXT PRIMARY KEY,
    provider_id TEXT REFERENCES llm_providers(id) ON DELETE SET NULL,
    provider_name TEXT NOT NULL DEFAULT '',
    slot TEXT NOT NULL DEFAULT '',
    model_id TEXT NOT NULL,
    operation TEXT NOT NULL DEFAULT 'chat',
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'ok',
    error_msg TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_llm_usage_logs_created_at ON llm_usage_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_llm_usage_logs_model ON llm_usage_logs(provider_id, model_id);

CREATE TABLE IF NOT EXISTS kb_documents (
    id TEXT PRIMARY KEY,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    title TEXT NOT NULL,
    source_type TEXT NOT NULL,
    source_ref TEXT NOT NULL DEFAULT '',
    content_md TEXT NOT NULL DEFAULT '',
    tags_json TEXT NOT NULL DEFAULT '[]',
    raw_blob_path TEXT NOT NULL DEFAULT '',
    chunk_count INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_kb_documents_project_id ON kb_documents(project_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_kb_documents_source_type ON kb_documents(source_type, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_kb_documents_updated_at ON kb_documents(updated_at DESC);

CREATE TABLE IF NOT EXISTS kb_chunks (
    id TEXT PRIMARY KEY,
    owner_type TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    chunk_index INTEGER NOT NULL,
    heading_path TEXT NOT NULL DEFAULT '',
    content_text TEXT NOT NULL,
    tokens_segmented TEXT NOT NULL DEFAULT '',
    embedding BLOB,
    embedding_model TEXT NOT NULL DEFAULT '',
    source_meta_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    UNIQUE(owner_type, owner_id, chunk_index)
);
CREATE INDEX IF NOT EXISTS idx_kb_chunks_owner ON kb_chunks(owner_type, owner_id, chunk_index ASC);
CREATE INDEX IF NOT EXISTS idx_kb_chunks_project ON kb_chunks(project_id);

CREATE VIRTUAL TABLE IF NOT EXISTS kb_chunks_fts USING fts5(
    chunk_id UNINDEXED,
    owner_type UNINDEXED,
    owner_id UNINDEXED,
    tokens_segmented,
    tokenize = 'unicode61 remove_diacritics 0'
);

CREATE TABLE IF NOT EXISTS kb_qa_threads (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    scope TEXT NOT NULL DEFAULT 'all',
    tags_json TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_kb_qa_threads_updated_at ON kb_qa_threads(updated_at DESC);

CREATE TABLE IF NOT EXISTS kb_qa_messages (
    id TEXT PRIMARY KEY,
    thread_id TEXT NOT NULL REFERENCES kb_qa_threads(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    content_md TEXT NOT NULL,
    citations_json TEXT NOT NULL DEFAULT '[]',
    model_id TEXT NOT NULL DEFAULT '',
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_kb_qa_messages_thread_id ON kb_qa_messages(thread_id, created_at ASC, id ASC);

CREATE TABLE IF NOT EXISTS webhooks (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    target_url TEXT NOT NULL,
    secret_enc TEXT NOT NULL DEFAULT '',
    secret_masked TEXT NOT NULL DEFAULT '',
    extra_config_json TEXT NOT NULL DEFAULT '{}',
    events_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1,
    last_triggered_at TEXT,
    last_status_code INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`,
	},
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at TEXT NOT NULL
		);
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, m.version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", m.version, err)
		}
		if exists > 0 {
			continue
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
			m.version, m.name, NowUTC(),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

// NullableString converts an empty string to sql.NullString{Valid: false}.
func NullableString(v string) sql.NullString {
	v = strings.TrimSpace(v)
	if v == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: v, Valid: true}
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed")
}

// GetSetting reads a raw string value from system_settings, returning def if absent.
func (s *Store) GetSetting(ctx context.Context, key, def string) string {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM system_settings WHERE key = ?`, key).Scan(&val)
	if err != nil {
		return def
	}
	return val
}

// SetSetting upserts a key-value pair into system_settings.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO system_settings(key, value, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, NowUTC(),
	)
	return err
}

// GetSystemSettings returns strongly-typed system retention & LLM fallback settings with defaults.
func (s *Store) GetSystemSettings(ctx context.Context) model.SystemSettings {
	cfg := model.SystemSettings{
		RawBlobRetentionDays:        90,
		RawBlobMaxMB:                4096,
		FallbackSummaryEnabled:      false,
		FallbackSilenceThresholdSec: 1800,
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM system_settings`)
	if err != nil {
		return cfg
	}
	kv := make(map[string]string)
	for rows.Next() {
		var k, v string
		if scanErr := rows.Scan(&k, &v); scanErr == nil {
			kv[k] = v
		}
	}
	_ = rows.Close()

	if v, ok := kv["raw_blob_retention_days"]; ok {
		fmt.Sscanf(v, "%d", &cfg.RawBlobRetentionDays)
	}
	if v, ok := kv["raw_blob_max_mb"]; ok {
		fmt.Sscanf(v, "%d", &cfg.RawBlobMaxMB)
	}
	if v, ok := kv["fallback_summary_enabled"]; ok {
		cfg.FallbackSummaryEnabled = strings.EqualFold(v, "true") || v == "1"
	}
	if v, ok := kv["fallback_silence_threshold_sec"]; ok {
		fmt.Sscanf(v, "%d", &cfg.FallbackSilenceThresholdSec)
	}
	if cfg.FallbackSilenceThresholdSec <= 0 {
		cfg.FallbackSilenceThresholdSec = 1800
	}
	return cfg
}

// UpdateSystemSettings persists updated system settings atomically.
func (s *Store) UpdateSystemSettings(ctx context.Context, in model.SystemSettings) (model.SystemSettings, error) {
	if in.RawBlobRetentionDays < 0 {
		return model.SystemSettings{}, fmt.Errorf("%w: raw_blob_retention_days must be >= 0", ErrInvalidArgument)
	}
	if in.RawBlobMaxMB < 0 {
		return model.SystemSettings{}, fmt.Errorf("%w: raw_blob_max_mb must be >= 0", ErrInvalidArgument)
	}
	if in.FallbackSilenceThresholdSec <= 0 {
		in.FallbackSilenceThresholdSec = 1800
	}
	enabledStr := "false"
	if in.FallbackSummaryEnabled {
		enabledStr = "true"
	}
	pairs := map[string]string{
		"raw_blob_retention_days":        fmt.Sprintf("%d", in.RawBlobRetentionDays),
		"raw_blob_max_mb":                fmt.Sprintf("%d", in.RawBlobMaxMB),
		"fallback_summary_enabled":      enabledStr,
		"fallback_silence_threshold_sec": fmt.Sprintf("%d", in.FallbackSilenceThresholdSec),
	}
	for k, v := range pairs {
		if err := s.SetSetting(ctx, k, v); err != nil {
			return model.SystemSettings{}, err
		}
	}
	return s.GetSystemSettings(ctx), nil
}
