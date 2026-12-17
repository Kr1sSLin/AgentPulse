package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/agentpulse/server/internal/model"
)

type SessionFilter struct {
	ProjectID string
	DeviceID  string
	AgentType string
	Limit     int
	Offset    int
}

type SearchFilter struct {
	Query     string
	ProjectID string
	AgentType string
	DeviceID  string
	Limit     int
}

func scanSession(scanner interface {
	Scan(dest ...any) error
}) (*model.AgentSession, error) {
	sess := &model.AgentSession{}
	var projectID sql.NullString
	err := scanner.Scan(
		&sess.ID, &sess.ExternalSessionID, &sess.DeviceID, &projectID,
		&sess.AgentType, &sess.LocalPath, &sess.Title,
		&sess.RawBlobPath, &sess.RawSizeBytes, &sess.CompressedSizeBytes, &sess.MessageCount, &sess.RedactionCount,
		&sess.StartedAt, &sess.LastActiveAt, &sess.CreatedAt, &sess.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	sess.ProjectID = projectID.String
	return sess, nil
}

const sessionSelectCols = `
	id, external_session_id, device_id, project_id,
	agent_type, local_path, title,
	raw_blob_path, raw_size_bytes, compressed_size_bytes, message_count, redaction_count,
	started_at, last_active_at, created_at, updated_at`

func (s *Store) ListSessions(ctx context.Context, f SessionFilter) ([]model.AgentSession, error) {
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
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	q := `SELECT ` + sessionSelectCols + ` FROM agent_sessions`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY last_active_at DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	sessions := []model.AgentSession{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, *sess)
	}
	return sessions, rows.Err()
}

func (s *Store) GetSessionByID(ctx context.Context, id string) (*model.AgentSession, error) {
	sess, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionSelectCols+` FROM agent_sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	return sess, nil
}

func (s *Store) ListSessionMessages(ctx context.Context, sessionID string, afterSeq, limit int) ([]model.SessionMessage, error) {
	if _, err := s.GetSessionByID(ctx, sessionID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, seq, role, content_text, tool_name, tool_summary, is_collapsed, timestamp
		FROM session_messages
		WHERE session_id = ? AND seq > ?
		ORDER BY seq ASC
		LIMIT ?`, sessionID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list session messages: %w", err)
	}
	defer rows.Close()

	msgs := []model.SessionMessage{}
	for rows.Next() {
		var m model.SessionMessage
		var collapsed int
		if err := rows.Scan(
			&m.ID, &m.SessionID, &m.Seq, &m.Role, &m.ContentText,
			&m.ToolName, &m.ToolSummary, &collapsed, &m.Timestamp,
		); err != nil {
			return nil, err
		}
		m.IsCollapsed = collapsed != 0
		msgs = append(msgs, m)
	}
	return msgs, rows.Err()
}

// UpsertSessionDelta ingests a session delta (metadata, messages, and optional zstd raw chunk) idempotently.
func (s *Store) UpsertSessionDelta(ctx context.Context, batchID, deviceID, projectID string, d model.SyncSessionDelta) (sessionProcessed bool, messagesInserted int, err error) {
	agentType := strings.TrimSpace(d.AgentType)
	if !model.IsValidAgentType(agentType) {
		return false, 0, fmt.Errorf("%w: invalid agent_type %q", ErrInvalidArgument, agentType)
	}
	extID := strings.TrimSpace(d.ExternalSessionID)
	if extID == "" {
		return false, 0, fmt.Errorf("%w: external_session_id is required", ErrInvalidArgument)
	}

	// Check event-level idempotency first
	eventAlreadySeen := false
	if d.EventID != "" {
		var cnt int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sync_events WHERE event_id = ?`, d.EventID).Scan(&cnt); err != nil {
			return false, 0, err
		}
		eventAlreadySeen = cnt > 0
	}

	now := NowUTC()
	startedAt := NormalizeTimestamp(d.StartedAt, now)
	lastActiveAt := NormalizeTimestamp(d.LastActiveAt, startedAt)
	normPath := model.NormalizeLocalPath(d.LocalPath)
	title := strings.TrimSpace(d.Title)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// Find or create agent_sessions row
	var sessionID string
	var existingStartedAt, existingLastActive, existingTitle string
	var existingProjectID sql.NullString
	var existingRedactions int
	err = tx.QueryRowContext(ctx, `
		SELECT id, project_id, title, started_at, last_active_at, redaction_count
		FROM agent_sessions
		WHERE device_id = ? AND agent_type = ? AND external_session_id = ?`,
		deviceID, agentType, extID,
	).Scan(&sessionID, &existingProjectID, &existingTitle, &existingStartedAt, &existingLastActive, &existingRedactions)

	if errors.Is(err, sql.ErrNoRows) {
		sessionID = s.NewULID()
		_, err = tx.ExecContext(ctx, `
			INSERT INTO agent_sessions(
				id, external_session_id, device_id, project_id, agent_type, local_path,
				title, redaction_count, started_at, last_active_at, created_at, updated_at
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sessionID, extID, deviceID, NullableString(projectID), agentType, normPath,
			title, maxInt(0, d.RedactionCount), startedAt, lastActiveAt, now, now,
		)
		if err != nil {
			return false, 0, fmt.Errorf("insert agent_session: %w", err)
		}
	} else if err != nil {
		return false, 0, fmt.Errorf("lookup agent_session: %w", err)
	} else {
		newProjectID := existingProjectID.String
		if projectID != "" {
			newProjectID = projectID
		}
		newTitle := existingTitle
		if title != "" {
			newTitle = title
		}
		newStarted := existingStartedAt
		if startedAt != "" && (newStarted == "" || startedAt < newStarted) {
			newStarted = startedAt
		}
		newLastActive := existingLastActive
		if lastActiveAt != "" && lastActiveAt > newLastActive {
			newLastActive = lastActiveAt
		}
		newRedactions := existingRedactions
		if !eventAlreadySeen && d.RedactionCount > 0 {
			newRedactions += d.RedactionCount
		}

		_, err = tx.ExecContext(ctx, `
			UPDATE agent_sessions
			SET project_id = ?,
			    local_path = CASE WHEN ? != '' THEN ? ELSE local_path END,
			    title = ?,
			    redaction_count = ?,
			    started_at = ?,
			    last_active_at = ?,
			    updated_at = ?
			WHERE id = ?`,
			NullableString(newProjectID), normPath, normPath,
			newTitle, newRedactions, newStarted, newLastActive, now, sessionID,
		)
		if err != nil {
			return false, 0, fmt.Errorf("update agent_session: %w", err)
		}
	}

	// Backfill session_id on any handoff_snapshots that arrived before this session
	_, _ = tx.ExecContext(ctx, `
		UPDATE handoff_snapshots
		SET session_id = ?
		WHERE session_id IS NULL AND device_id = ? AND session_external_id = ?`,
		sessionID, deviceID, extID,
	)

	// Ingest messages idempotently on (session_id, seq) and id
	for _, msg := range d.Messages {
		role := strings.TrimSpace(msg.Role)
		if !model.IsValidMessageRole(role) {
			return false, 0, fmt.Errorf("%w: invalid message role %q", ErrInvalidArgument, role)
		}
		msgID := strings.TrimSpace(msg.ID)
		if msgID == "" {
			msgID = s.NewULID()
		}
		msgTS := NormalizeTimestamp(msg.Timestamp, lastActiveAt)
		collapsed := 0
		if msg.IsCollapsed {
			collapsed = 1
		}

		searchable := msg.ContentText
		if msg.ToolName != "" || msg.ToolSummary != "" {
			searchable = strings.TrimSpace(searchable + "\n" + msg.ToolName + " " + msg.ToolSummary)
		}
		tokensSeg := TokenizeForIndex(searchable)

		res, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO session_messages(
				id, session_id, seq, role, content_text, tool_name, tool_summary,
				is_collapsed, tokens_segmented, timestamp, created_at
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			msgID, sessionID, msg.Seq, role, msg.ContentText,
			strings.TrimSpace(msg.ToolName), strings.TrimSpace(msg.ToolSummary),
			collapsed, tokensSeg, msgTS, now,
		)
		if err != nil {
			return false, 0, fmt.Errorf("insert session_message: %w", err)
		}
		affected, _ := res.RowsAffected()
		if affected > 0 {
			messagesInserted++
			if tokensSeg != "" {
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO session_messages_fts(message_id, session_id, tokens_segmented) VALUES(?, ?, ?)`,
					msgID, sessionID, tokensSeg,
				); err != nil {
					return false, 0, fmt.Errorf("index session_message in fts: %w", err)
				}
			}
		}
	}

	// Keep exact message_count synchronized
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_sessions
		SET message_count = (SELECT COUNT(1) FROM session_messages WHERE session_id = ?),
		    updated_at = ?
		WHERE id = ?`, sessionID, now, sessionID); err != nil {
		return false, 0, fmt.Errorf("recount session messages: %w", err)
	}

	if d.EventID != "" && !eventAlreadySeen {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO sync_events(event_id, batch_id, device_id, event_type, created_at) VALUES(?, ?, ?, 'session_delta', ?)`,
			d.EventID, batchID, NullableString(deviceID), now,
		); err != nil {
			return false, 0, fmt.Errorf("record session_delta sync_event: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, 0, err
	}

	// Trigger RAG indexing and long-session notification outside SQLite transaction.
	if messagesInserted > 0 {
		s.fireSessionIngestHook(sessionID)
		var totalMsgs int
		if err := s.db.QueryRowContext(ctx, `SELECT message_count FROM agent_sessions WHERE id = ?`, sessionID).Scan(&totalMsgs); err == nil && totalMsgs >= 20 {
			notifTitle := title
			if notifTitle == "" {
				notifTitle = extID
			}
			_ = s.InsertNotification(ctx, NotificationInput{
				Kind:       model.EventLongSessionCompleted,
				Severity:   "info",
				Title:      fmt.Sprintf("Long session archived: %s", notifTitle),
				Body:       fmt.Sprintf("Agent %s session reached %d backed-up turns.", agentType, totalMsgs),
				ProjectID:  projectID,
				DeviceID:   deviceID,
				EntityType: "session",
				EntityID:   sessionID,
				DedupeKey:  "long_session_completed:" + sessionID,
			})
		}
	}

	// Ingest optional raw zstd chunk outside SQLite tx (handles its own atomic file write + idempotency)
	chunkInserted := false
	if d.RawChunk != nil {
		var chunkErr error
		chunkInserted, chunkErr = s.IngestRawChunk(ctx, sessionID, d.RawChunk)
		if chunkErr != nil {
			return false, messagesInserted, chunkErr
		}
	}

	processed := !eventAlreadySeen || messagesInserted > 0 || chunkInserted
	return processed, messagesInserted, nil
}

// Search executes hybrid Chinese + English FTS5 full-text search across session_messages and handoff_snapshots.
func (s *Store) Search(ctx context.Context, f SearchFilter) (*model.SearchResponse, error) {
	query := strings.TrimSpace(f.Query)
	if query == "" {
		return nil, fmt.Errorf("%w: query parameter 'q' is required", ErrInvalidArgument)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	resp := &model.SearchResponse{
		Query:       query,
		SessionHits: []model.SessionSearchHit{},
		HandoffHits: []model.HandoffSearchHit{},
		KBHits:      []model.KBSearchHit{},
	}

	ftsExpr := BuildFTSQuery(query)
	if ftsExpr == "" {
		return resp, nil
	}

	// 1. Search session_messages_fts
	{
		var where []string
		var args []any
		where = append(where, "session_messages_fts MATCH ?")
		args = append(args, ftsExpr)
		if f.ProjectID != "" {
			where = append(where, "s.project_id = ?")
			args = append(args, f.ProjectID)
		}
		if f.AgentType != "" {
			where = append(where, "s.agent_type = ?")
			args = append(args, f.AgentType)
		}
		if f.DeviceID != "" {
			where = append(where, "s.device_id = ?")
			args = append(args, f.DeviceID)
		}
		args = append(args, limit)

		q := `
			SELECT m.session_id, m.id, m.seq, COALESCE(s.project_id, ''), s.device_id,
			       s.agent_type, m.role, m.content_text, m.tool_name, m.tool_summary, m.timestamp
			FROM session_messages_fts f
			JOIN session_messages m ON m.id = f.message_id
			JOIN agent_sessions s ON s.id = m.session_id
			WHERE ` + strings.Join(where, " AND ") + `
			ORDER BY bm25(session_messages_fts), m.timestamp DESC
			LIMIT ?`

		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("fts search session messages: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var hit model.SessionSearchHit
			var contentText, toolName, toolSummary string
			if err := rows.Scan(
				&hit.SessionID, &hit.MessageID, &hit.Seq, &hit.ProjectID, &hit.DeviceID,
				&hit.AgentType, &hit.Role, &contentText, &toolName, &toolSummary, &hit.Timestamp,
			); err != nil {
				return nil, err
			}
			sourceText := contentText
			if strings.TrimSpace(sourceText) == "" {
				sourceText = strings.TrimSpace(toolName + " " + toolSummary)
			}
			hit.Snippet = BuildSnippet(sourceText, query, 180)
			resp.SessionHits = append(resp.SessionHits, hit)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	// 2. Search handoff_snapshots_fts
	{
		var where []string
		var args []any
		where = append(where, "handoff_snapshots_fts MATCH ?")
		args = append(args, ftsExpr)
		if f.ProjectID != "" {
			where = append(where, "h.project_id = ?")
			args = append(args, f.ProjectID)
		}
		if f.AgentType != "" {
			where = append(where, "h.agent_type = ?")
			args = append(args, f.AgentType)
		}
		if f.DeviceID != "" {
			where = append(where, "h.device_id = ?")
			args = append(args, f.DeviceID)
		}
		args = append(args, limit)

		q := `
			SELECT h.id, h.project_id, COALESCE(h.device_id, ''), h.agent_type, h.source,
			       h.summary, h.completed_items_json, h.next_steps_json, h.blockers_json, h.created_at
			FROM handoff_snapshots_fts f
			JOIN handoff_snapshots h ON h.id = f.handoff_id
			WHERE ` + strings.Join(where, " AND ") + `
			ORDER BY bm25(handoff_snapshots_fts), h.created_at DESC
			LIMIT ?`

		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("fts search handoffs: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var hit model.HandoffSearchHit
			var completedJSON, nextJSON, blockersJSON string
			if err := rows.Scan(
				&hit.HandoffID, &hit.ProjectID, &hit.DeviceID, &hit.AgentType, &hit.Source,
				&hit.Summary, &completedJSON, &nextJSON, &blockersJSON, &hit.CreatedAt,
			); err != nil {
				return nil, err
			}
			combined := hit.Summary + " " + completedJSON + " " + nextJSON + " " + blockersJSON
			hit.Snippet = BuildSnippet(combined, query, 180)
			resp.HandoffHits = append(resp.HandoffHits, hit)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	resp.KBHits = s.runKBSearchHook(ctx, query, f.ProjectID, limit)
	return resp, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
