package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentpulse/server/internal/model"
	"github.com/klauspost/compress/zstd"
)

const (
	maxRawChunkDecompressedBytes = 64 * 1024 * 1024 // 64 MiB safety cap per chunk
)

// sanitizeBlobFilename prevents directory traversal and normalizes chunk filenames.
func sanitizeBlobFilename(name string) (string, error) {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" || strings.Contains(base, "..") {
		return "", fmt.Errorf("%w: invalid blob filename %q", ErrInvalidArgument, name)
	}
	var sb strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	out := sb.String()
	if out == "" || out == "." || out == ".." {
		return "", fmt.Errorf("%w: invalid blob filename %q", ErrInvalidArgument, name)
	}
	return out, nil
}

// IngestRawChunk validates a zstd+base64 chunk and stores it idempotently by (session_id, filename, offset).
func (s *Store) IngestRawChunk(ctx context.Context, sessionID string, chunk *model.SyncRawChunk) (bool, error) {
	if chunk == nil {
		return false, nil
	}
	if chunk.Offset < 0 {
		return false, fmt.Errorf("%w: raw_chunk.offset must be >= 0", ErrInvalidArgument)
	}
	if chunk.Encoding != "zstd+base64" {
		return false, fmt.Errorf("%w: unsupported raw_chunk.encoding %q (expected zstd+base64)", ErrInvalidArgument, chunk.Encoding)
	}
	safeFilename, err := sanitizeBlobFilename(chunk.Filename)
	if err != nil {
		return false, err
	}

	// Idempotency check before doing heavy work.
	var existingID string
	err = s.db.QueryRowContext(ctx,
		`SELECT id FROM blob_chunks WHERE session_id = ? AND filename = ? AND offset = ?`,
		sessionID, safeFilename, chunk.Offset,
	).Scan(&existingID)
	if err == nil && existingID != "" {
		return false, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("check existing blob chunk: %w", err)
	}

	compressedBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(chunk.Data))
	if err != nil {
		return false, fmt.Errorf("%w: invalid base64 in raw_chunk.data: %v", ErrInvalidArgument, err)
	}
	if len(compressedBytes) == 0 {
		return false, fmt.Errorf("%w: empty raw_chunk.data", ErrInvalidArgument)
	}

	// Validate zstd stream integrity and determine actual uncompressed byte length.
	zr, err := zstd.NewReader(bytes.NewReader(compressedBytes))
	if err != nil {
		return false, fmt.Errorf("%w: invalid zstd header: %v", ErrInvalidArgument, err)
	}
	limited := io.LimitReader(zr, maxRawChunkDecompressedBytes+1)
	decompressedLen, copyErr := io.Copy(io.Discard, limited)
	zr.Close()
	if copyErr != nil {
		return false, fmt.Errorf("%w: corrupt zstd payload: %v", ErrInvalidArgument, copyErr)
	}
	if decompressedLen > maxRawChunkDecompressedBytes {
		return false, fmt.Errorf("%w: decompressed chunk exceeds limit", ErrInvalidArgument)
	}

	rawSize := chunk.RawSizeBytes
	if rawSize <= 0 {
		rawSize = decompressedLen
	}

	sessionDir := filepath.Join(s.dataDir, "blobs", "sessions", sessionID)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return false, fmt.Errorf("mkdir session blob dir: %w", err)
	}

	chunkFileName := fmt.Sprintf("%s.%020d.zst", safeFilename, chunk.Offset)
	fullPath := filepath.Join(sessionDir, chunkFileName)
	relPath := filepath.ToSlash(filepath.Join("blobs", "sessions", sessionID, chunkFileName))

	// Atomic write via temp file + rename.
	tmpPath := fullPath + ".tmp"
	if err := os.WriteFile(tmpPath, compressedBytes, 0o644); err != nil {
		return false, fmt.Errorf("write temp blob chunk: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		_ = os.Remove(tmpPath)
		return false, fmt.Errorf("commit blob chunk file: %w", err)
	}

	sum := sha256.Sum256(compressedBytes)
	chunkHash := hex.EncodeToString(sum[:])

	res, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO blob_chunks(
			id, session_id, filename, offset, raw_size_bytes, compressed_size_bytes, blob_path, sha256, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.NewULID(), sessionID, safeFilename, chunk.Offset, rawSize, int64(len(compressedBytes)), relPath, chunkHash, NowUTC(),
	)
	if err != nil {
		return false, fmt.Errorf("insert blob_chunk metadata: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return false, nil
	}

	// Refresh session's aggregate raw_blob_path, raw_size_bytes, and compressed_size_bytes.
	sessionRelDir := filepath.ToSlash(filepath.Join("blobs", "sessions", sessionID))
	_, err = s.db.ExecContext(ctx, `
		UPDATE agent_sessions
		SET raw_blob_path = ?,
		    raw_size_bytes = COALESCE((SELECT SUM(raw_size_bytes) FROM blob_chunks WHERE session_id = ?), 0),
		    compressed_size_bytes = COALESCE((SELECT SUM(compressed_size_bytes) FROM blob_chunks WHERE session_id = ?), 0),
		    updated_at = ?
		WHERE id = ?`,
		sessionRelDir, sessionID, sessionID, NowUTC(), sessionID,
	)
	if err != nil {
		return true, fmt.Errorf("update session raw stats: %w", err)
	}
	return true, nil
}

// ListSessionRawFiles returns the distinct filenames stored for a session.
func (s *Store) ListSessionRawFiles(ctx context.Context, sessionID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT filename
		FROM blob_chunks
		WHERE session_id = ?
		GROUP BY filename
		ORDER BY MIN(created_at) ASC, filename ASC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list session raw files: %w", err)
	}
	defer rows.Close()

	files := []string{}
	for rows.Next() {
		var fn string
		if err := rows.Scan(&fn); err != nil {
			return nil, err
		}
		files = append(files, fn)
	}
	return files, rows.Err()
}

type blobChunkRecord struct {
	filename string
	offset   int64
	blobPath string
}

// ResolveSessionRawChunks looks up all ordered zstd chunk paths for a session (and optional filename).
func (s *Store) resolveSessionRawChunks(ctx context.Context, sessionID, filename string) (string, []blobChunkRecord, error) {
	if strings.TrimSpace(filename) == "" {
		files, err := s.ListSessionRawFiles(ctx, sessionID)
		if err != nil {
			return "", nil, err
		}
		if len(files) == 0 {
			return "", nil, ErrNotFound
		}
		// Prefer .jsonl primary transcript if multiple files exist.
		filename = files[0]
		for _, f := range files {
			if strings.HasSuffix(strings.ToLower(f), ".jsonl") {
				filename = f
				break
			}
		}
	} else {
		var err error
		filename, err = sanitizeBlobFilename(filename)
		if err != nil {
			return "", nil, err
		}
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT filename, offset, blob_path
		FROM blob_chunks
		WHERE session_id = ? AND filename = ?
		ORDER BY offset ASC`, sessionID, filename)
	if err != nil {
		return "", nil, fmt.Errorf("query blob chunks: %w", err)
	}
	defer rows.Close()

	var chunks []blobChunkRecord
	for rows.Next() {
		var c blobChunkRecord
		if err := rows.Scan(&c.filename, &c.offset, &c.blobPath); err != nil {
			return "", nil, err
		}
		chunks = append(chunks, c)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if len(chunks) == 0 {
		return "", nil, ErrNotFound
	}
	return filename, chunks, nil
}

// GetSessionRawFile resolves the filename to stream for a session (used to set headers before writing body).
func (s *Store) GetSessionRawFilename(ctx context.Context, sessionID, filename string) (string, error) {
	resolved, _, err := s.resolveSessionRawChunks(ctx, sessionID, filename)
	return resolved, err
}

// StreamSessionRaw writes either concatenated zstd frames (format="zst") or decompressed bytes (format="raw") to w.
func (s *Store) StreamSessionRaw(ctx context.Context, sessionID, filename, format string, w io.Writer) (string, error) {
	if format == "" {
		format = "raw"
	}
	if format != "raw" && format != "zst" {
		return "", fmt.Errorf("%w: format must be 'raw' or 'zst'", ErrInvalidArgument)
	}

	resolvedName, chunks, err := s.resolveSessionRawChunks(ctx, sessionID, filename)
	if err != nil {
		return "", err
	}

	for _, c := range chunks {
		if err := ctx.Err(); err != nil {
			return resolvedName, err
		}
		fullPath := filepath.Join(s.dataDir, filepath.FromSlash(c.blobPath))
		f, err := os.Open(fullPath)
		if err != nil {
			return resolvedName, fmt.Errorf("open blob chunk %s: %w", c.blobPath, err)
		}

		if format == "zst" {
			_, copyErr := io.Copy(w, f)
			_ = f.Close()
			if copyErr != nil {
				return resolvedName, fmt.Errorf("stream zst chunk: %w", copyErr)
			}
			continue
		}

		// format == "raw": decompress each zstd chunk in offset order.
		zr, err := zstd.NewReader(f)
		if err != nil {
			_ = f.Close()
			return resolvedName, fmt.Errorf("init zstd reader: %w", err)
		}
		_, copyErr := io.Copy(w, zr)
		zr.Close()
		_ = f.Close()
		if copyErr != nil {
			return resolvedName, fmt.Errorf("decompress zst chunk: %w", copyErr)
		}
	}

	return resolvedName, nil
}

// CleanupRawBlobs deletes expired or over-quota raw zstd session chunks while preserving
// normalized session_messages, handoff_snapshots, and kb_documents (PRD Section 7.3).
func (s *Store) CleanupRawBlobs(ctx context.Context, retentionDays int, maxMB int) (*model.CleanupResult, error) {
	type chunkRow struct {
		id             string
		sessionID      string
		compressedSize int64
		blobPath       string
		createdAt      string
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, compressed_size_bytes, blob_path, created_at
		FROM blob_chunks
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("query blob_chunks for cleanup: %w", err)
	}
	var all []chunkRow
	var totalBytes int64
	for rows.Next() {
		var r chunkRow
		if err := rows.Scan(&r.id, &r.sessionID, &r.compressedSize, &r.blobPath, &r.createdAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		totalBytes += r.compressedSize
		all = append(all, r)
	}
	_ = rows.Close()

	cutoff := ""
	if retentionDays > 0 {
		cutoff = NowUTC()[:0] // reset
		cutoff = s.retentionCutoff(retentionDays)
	}
	maxBytes := int64(maxMB) * 1024 * 1024

	var deletedChunks int
	var freedBytes int64
	affectedSessions := make(map[string]struct{})

	for _, c := range all {
		expired := cutoff != "" && c.createdAt < cutoff
		overQuota := maxMB > 0 && (totalBytes-freedBytes) > maxBytes
		if !expired && !overQuota {
			continue
		}
		fullPath := filepath.Join(s.dataDir, filepath.FromSlash(c.blobPath))
		_ = os.Remove(fullPath)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM blob_chunks WHERE id = ?`, c.id); err == nil {
			deletedChunks++
			freedBytes += c.compressedSize
			affectedSessions[c.sessionID] = struct{}{}
		}
	}

	now := NowUTC()
	for sid := range affectedSessions {
		_, _ = s.db.ExecContext(ctx, `
			UPDATE agent_sessions
			SET raw_size_bytes = COALESCE((SELECT SUM(raw_size_bytes) FROM blob_chunks WHERE session_id = ?), 0),
			    compressed_size_bytes = COALESCE((SELECT SUM(compressed_size_bytes) FROM blob_chunks WHERE session_id = ?), 0),
			    updated_at = ?
			WHERE id = ?`, sid, sid, now, sid)
	}

	return &model.CleanupResult{
		DeletedChunks:  deletedChunks,
		FreedBytes:     freedBytes,
		RemainingBytes: max(int64(0), totalBytes-freedBytes),
		ExecutedAt:     now,
	}, nil
}

func (s *Store) retentionCutoff(days int) string {
	return timeNowUTCAddDays(-days)
}
