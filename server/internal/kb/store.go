package kb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

type kbDocFilter struct {
	ProjectID  string
	SourceType string
	Tag        string
	Query      string
	Limit      int
	Offset     int
}

type preparedChunk struct {
	ID              string
	OwnerType       string
	OwnerID         string
	ProjectID       string
	ChunkIndex      int
	HeadingPath     string
	ContentText     string
	TokensSegmented string
	EmbeddingBlob   []byte
	EmbeddingVec    []float32
	EmbeddingModel  string
	SourceMeta      map[string]string
	CreatedAt       string
}

type ftsHit struct {
	ChunkID   string
	OwnerType string
	BM25      float64
	CreatedAt string
}

type chunkRecord struct {
	ID             string
	OwnerType      string
	OwnerID        string
	ProjectID      string
	ChunkIndex     int
	HeadingPath    string
	ContentText    string
	EmbeddingModel string
	SourceMeta     map[string]string
	CreatedAt      string
}

type docMeta struct {
	ID         string
	ProjectID  string
	Title      string
	SourceType string
	SourceRef  string
}

type sessionMeta struct {
	ID                string
	ProjectID         string
	DeviceID          string
	AgentType         string
	Title             string
	ExternalSessionID string
}

// ==================== Tag & JSON Helpers ====================

func normalizeTags(raw []string) []string {
	out := []string{}
	seen := make(map[string]struct{}, len(raw))
	for _, t := range raw {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func parseTagsParam(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	if strings.HasPrefix(raw, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(raw), &arr); err == nil {
			return normalizeTags(arr)
		}
	}
	return normalizeTags(strings.Split(raw, ","))
}

func parseTagsJSON(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		return []string{}
	}
	return out
}

func parseSourceMetaJSON(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "{}" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return nil
	}
	return m
}

func hasAnyTag(docTags, wanted []string) bool {
	if len(wanted) == 0 {
		return true
	}
	for _, dt := range docTags {
		for _, w := range wanted {
			if strings.EqualFold(strings.TrimSpace(dt), strings.TrimSpace(w)) {
				return true
			}
		}
	}
	return false
}

// ==================== KB Documents ====================

const kbDocSelectCols = `
	id, project_id, title, source_type, source_ref, content_md,
	tags_json, raw_blob_path, chunk_count, created_at, updated_at`

func scanKBDocument(scanner interface {
	Scan(dest ...any) error
}) (*model.KBDocument, error) {
	doc := &model.KBDocument{Tags: []string{}}
	var projectID sql.NullString
	var tagsJSON string
	err := scanner.Scan(
		&doc.ID, &projectID, &doc.Title, &doc.SourceType, &doc.SourceRef, &doc.ContentMD,
		&tagsJSON, &doc.RawBlobPath, &doc.ChunkCount, &doc.CreatedAt, &doc.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	doc.ProjectID = projectID.String
	doc.Tags = parseTagsJSON(tagsJSON)
	return doc, nil
}

func (s *Service) getDocumentByID(ctx context.Context, id string) (*model.KBDocument, error) {
	doc, err := scanKBDocument(s.store.DB().QueryRowContext(ctx,
		`SELECT `+kbDocSelectCols+` FROM kb_documents WHERE id = ?`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get kb document: %w", err)
	}
	return doc, nil
}

func (s *Service) listDocuments(ctx context.Context, f kbDocFilter) ([]model.KBDocument, error) {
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

	// If q is provided, gather FTS5-matched kb_doc owner IDs first (closing rows immediately).
	var ftsDocIDs []string
	qTrim := strings.TrimSpace(f.Query)
	if qTrim != "" {
		if ftsExpr := store.BuildFTSQuery(qTrim); ftsExpr != "" {
			rows, err := s.store.DB().QueryContext(ctx, `
				SELECT DISTINCT owner_id
				FROM kb_chunks_fts
				WHERE owner_type = ? AND kb_chunks_fts MATCH ?
				LIMIT 200`, model.KBOwnerDoc, ftsExpr)
			if err == nil {
				for rows.Next() {
					var oid string
					if scanErr := rows.Scan(&oid); scanErr == nil {
						ftsDocIDs = append(ftsDocIDs, oid)
					}
				}
				_ = rows.Close()
			}
		}
	}

	var where []string
	var args []any
	if f.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, f.ProjectID)
	}
	if f.SourceType != "" {
		where = append(where, "source_type = ?")
		args = append(args, f.SourceType)
	}
	if qTrim != "" {
		likePat := "%" + strings.ToLower(qTrim) + "%"
		conds := []string{
			"LOWER(title) LIKE ?",
			"LOWER(content_md) LIKE ?",
			"LOWER(source_ref) LIKE ?",
			"LOWER(tags_json) LIKE ?",
		}
		args = append(args, likePat, likePat, likePat, likePat)
		if len(ftsDocIDs) > 0 {
			placeholders := make([]string, len(ftsDocIDs))
			for i, id := range ftsDocIDs {
				placeholders[i] = "?"
				args = append(args, id)
			}
			conds = append(conds, "id IN ("+strings.Join(placeholders, ",")+")")
		}
		where = append(where, "("+strings.Join(conds, " OR ")+")")
	}

	sqlQuery := `SELECT ` + kbDocSelectCols + ` FROM kb_documents`
	if len(where) > 0 {
		sqlQuery += " WHERE " + strings.Join(where, " AND ")
	}
	sqlQuery += " ORDER BY updated_at DESC, id DESC"

	// When filtering by exact tag, apply pagination in Go after exact case-insensitive tag match.
	tagFilter := strings.TrimSpace(f.Tag)
	if tagFilter == "" {
		sqlQuery += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}

	rows, err := s.store.DB().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("list kb documents: %w", err)
	}
	docs := []model.KBDocument{}
	for rows.Next() {
		doc, scanErr := scanKBDocument(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if tagFilter != "" && !hasAnyTag(doc.Tags, []string{tagFilter}) {
			continue
		}
		docs = append(docs, *doc)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}

	if tagFilter != "" {
		if offset >= len(docs) {
			return []model.KBDocument{}, nil
		}
		end := offset + limit
		if end > len(docs) {
			end = len(docs)
		}
		docs = docs[offset:end]
	}

	return docs, nil
}

func (s *Service) insertDocumentWithChunks(ctx context.Context, doc *model.KBDocument, chunks []preparedChunk) error {
	doc.Tags = normalizeTags(doc.Tags)
	tagsJSON, _ := json.Marshal(doc.Tags)
	doc.ChunkCount = len(chunks)

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin insert kb document tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO kb_documents(
			id, project_id, title, source_type, source_ref, content_md,
			tags_json, raw_blob_path, chunk_count, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		doc.ID, store.NullableString(doc.ProjectID), doc.Title, doc.SourceType, doc.SourceRef,
		doc.ContentMD, string(tagsJSON), doc.RawBlobPath, doc.ChunkCount, doc.CreatedAt, doc.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert kb_documents: %w", err)
	}

	if err := replaceOwnerChunksTx(ctx, tx, model.KBOwnerDoc, doc.ID, chunks); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit insert kb document: %w", err)
	}
	return nil
}

func (s *Service) updateDocumentWithChunks(ctx context.Context, doc *model.KBDocument, chunks []preparedChunk, replaceChunks bool) error {
	doc.Tags = normalizeTags(doc.Tags)
	tagsJSON, _ := json.Marshal(doc.Tags)
	if replaceChunks {
		doc.ChunkCount = len(chunks)
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin update kb document tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		UPDATE kb_documents
		SET project_id = ?, title = ?, source_ref = ?, content_md = ?,
		    tags_json = ?, chunk_count = ?, updated_at = ?
		WHERE id = ?`,
		store.NullableString(doc.ProjectID), doc.Title, doc.SourceRef, doc.ContentMD,
		string(tagsJSON), doc.ChunkCount, doc.UpdatedAt, doc.ID,
	)
	if err != nil {
		return fmt.Errorf("update kb_documents: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.ErrNotFound
	}

	if replaceChunks {
		if err := replaceOwnerChunksTx(ctx, tx, model.KBOwnerDoc, doc.ID, chunks); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update kb document: %w", err)
	}
	return nil
}

func (s *Service) deleteDocumentRow(ctx context.Context, id string) (*model.KBDocument, error) {
	doc, err := s.getDocumentByID(ctx, id)
	if err != nil {
		return nil, err
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete kb document tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_chunks_fts WHERE owner_type = ? AND owner_id = ?`, model.KBOwnerDoc, id); err != nil {
		return nil, fmt.Errorf("delete kb_chunks_fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_chunks WHERE owner_type = ? AND owner_id = ?`, model.KBOwnerDoc, id); err != nil {
		return nil, fmt.Errorf("delete kb_chunks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_documents WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("delete kb_documents: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete kb document: %w", err)
	}
	return doc, nil
}

func (s *Service) replaceOwnerChunks(ctx context.Context, ownerType, ownerID string, chunks []preparedChunk) error {
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace chunks tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := replaceOwnerChunksTx(ctx, tx, ownerType, ownerID, chunks); err != nil {
		return err
	}
	if ownerType == model.KBOwnerDoc {
		if _, err := tx.ExecContext(ctx, `UPDATE kb_documents SET chunk_count = ? WHERE id = ?`, len(chunks), ownerID); err != nil {
			return fmt.Errorf("update kb_documents chunk_count: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit replace chunks: %w", err)
	}
	return nil
}

func replaceOwnerChunksTx(ctx context.Context, tx *sql.Tx, ownerType, ownerID string, chunks []preparedChunk) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_chunks_fts WHERE owner_type = ? AND owner_id = ?`, ownerType, ownerID); err != nil {
		return fmt.Errorf("clear kb_chunks_fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_chunks WHERE owner_type = ? AND owner_id = ?`, ownerType, ownerID); err != nil {
		return fmt.Errorf("clear kb_chunks: %w", err)
	}

	for _, ch := range chunks {
		metaJSON := "{}"
		if len(ch.SourceMeta) > 0 {
			if b, err := json.Marshal(ch.SourceMeta); err == nil {
				metaJSON = string(b)
			}
		}
		var embParam any
		if len(ch.EmbeddingBlob) > 0 {
			embParam = ch.EmbeddingBlob
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO kb_chunks(
				id, owner_type, owner_id, project_id, chunk_index, heading_path,
				content_text, tokens_segmented, embedding, embedding_model, source_meta_json, created_at
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ch.ID, ch.OwnerType, ch.OwnerID, store.NullableString(ch.ProjectID), ch.ChunkIndex, ch.HeadingPath,
			ch.ContentText, ch.TokensSegmented, embParam, ch.EmbeddingModel, metaJSON, ch.CreatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert kb_chunks[%d]: %w", ch.ChunkIndex, err)
		}
		if ch.TokensSegmented != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO kb_chunks_fts(chunk_id, owner_type, owner_id, tokens_segmented)
				VALUES(?, ?, ?, ?)`,
				ch.ID, ch.OwnerType, ch.OwnerID, ch.TokensSegmented,
			); err != nil {
				return fmt.Errorf("insert kb_chunks_fts[%d]: %w", ch.ChunkIndex, err)
			}
		}
	}
	return nil
}

func (s *Service) listChunksByOwner(ctx context.Context, ownerType, ownerID string) ([]model.KBChunk, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, owner_type, owner_id, project_id, chunk_index, heading_path,
		       content_text, embedding_model, source_meta_json, created_at
		FROM kb_chunks
		WHERE owner_type = ? AND owner_id = ?
		ORDER BY chunk_index ASC`, ownerType, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list kb_chunks: %w", err)
	}
	chunks := []model.KBChunk{}
	for rows.Next() {
		var ch model.KBChunk
		var projectID sql.NullString
		var metaJSON string
		if scanErr := rows.Scan(
			&ch.ID, &ch.OwnerType, &ch.OwnerID, &projectID, &ch.ChunkIndex,
			&ch.HeadingPath, &ch.ContentText, &ch.EmbeddingModel, &metaJSON, &ch.CreatedAt,
		); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		ch.ProjectID = projectID.String
		ch.SourceMeta = parseSourceMetaJSON(metaJSON)
		chunks = append(chunks, ch)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return chunks, nil
}

func (s *Service) loadAllVectorEntries(ctx context.Context) ([]vectorEntry, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, owner_type, owner_id, COALESCE(project_id, ''), embedding, embedding_model
		FROM kb_chunks
		WHERE embedding IS NOT NULL AND length(embedding) > 0`)
	if err != nil {
		return nil, fmt.Errorf("load kb embeddings: %w", err)
	}
	var entries []vectorEntry
	for rows.Next() {
		var e vectorEntry
		var raw []byte
		if scanErr := rows.Scan(&e.ChunkID, &e.OwnerType, &e.OwnerID, &e.ProjectID, &raw, &e.EmbeddingModel); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		vec := DecodeVector(raw)
		if len(vec) == 0 {
			continue
		}
		norm := VectorNorm(vec)
		if norm == 0 {
			continue
		}
		e.Vec = vec
		e.Norm = norm
		entries = append(entries, e)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return entries, nil
}

func (s *Service) findDocumentIDsByTags(ctx context.Context, projectID string, tags []string) (map[string]struct{}, error) {
	var args []any
	q := `SELECT id, tags_json FROM kb_documents`
	if projectID != "" {
		q += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	rows, err := s.store.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query kb_documents for tags: %w", err)
	}
	allowed := make(map[string]struct{})
	for rows.Next() {
		var id, tagsJSON string
		if scanErr := rows.Scan(&id, &tagsJSON); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if hasAnyTag(parseTagsJSON(tagsJSON), tags) {
			allowed[id] = struct{}{}
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return allowed, nil
}

// ==================== FTS5 & Fallback Retrieval Queries ====================

func (s *Service) searchChunksFTS(ctx context.Context, query string, filter vectorFilter, limit int) ([]ftsHit, error) {
	if limit <= 0 {
		limit = 20
	}
	if filter.AllowedDocIDs != nil && len(filter.AllowedDocIDs) == 0 {
		return nil, nil
	}

	ftsExpr := store.BuildFTSQuery(query)
	if ftsExpr == "" {
		return s.searchChunksLikeFallback(ctx, query, filter, limit)
	}

	hits, err := s.execFTSQuery(ctx, ftsExpr, filter, limit)
	if err != nil {
		// Safety fallback to LIKE if FTS5 rejects an unusual expression.
		return s.searchChunksLikeFallback(ctx, query, filter, limit)
	}

	// For multi-term natural language RAG queries, strict AND may miss chunks lacking filler words.
	// Backfill remaining slots using relaxed OR while keeping strict AND matches ranked strictly ahead.
	minWanted := min(5, limit)
	if len(hits) < minWanted && strings.Contains(ftsExpr, " AND ") {
		relaxed := strings.ReplaceAll(ftsExpr, " AND ", " OR ")
		if extra, extraErr := s.execFTSQuery(ctx, relaxed, filter, limit); extraErr == nil && len(extra) > 0 {
			seen := make(map[string]struct{}, len(hits))
			for _, h := range hits {
				seen[h.ChunkID] = struct{}{}
			}
			for _, h := range extra {
				if _, ok := seen[h.ChunkID]; ok {
					continue
				}
				seen[h.ChunkID] = struct{}{}
				hits = append(hits, h)
				if len(hits) >= limit {
					break
				}
			}
		}
	}

	if len(hits) == 0 {
		return s.searchChunksLikeFallback(ctx, query, filter, limit)
	}
	return hits, nil
}

func (s *Service) execFTSQuery(ctx context.Context, ftsExpr string, filter vectorFilter, limit int) ([]ftsHit, error) {
	where, args, postFilterIDs := buildChunkFilterSQL(filter)
	where = append([]string{"kb_chunks_fts MATCH ?"}, where...)
	args = append([]any{ftsExpr}, args...)

	sqlLimit := limit
	if postFilterIDs != nil {
		sqlLimit = max(limit*4, 80)
	}
	args = append(args, sqlLimit)

	q := `
		SELECT c.id, c.owner_type, c.owner_id, bm25(kb_chunks_fts), c.created_at
		FROM kb_chunks_fts f
		JOIN kb_chunks c ON c.id = f.chunk_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY bm25(kb_chunks_fts), c.created_at DESC
		LIMIT ?`

	rows, err := s.store.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var hits []ftsHit
	for rows.Next() {
		var h ftsHit
		var ownerID string
		if scanErr := rows.Scan(&h.ChunkID, &h.OwnerType, &ownerID, &h.BM25, &h.CreatedAt); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if postFilterIDs != nil {
			if _, ok := postFilterIDs[ownerID]; !ok {
				continue
			}
		}
		hits = append(hits, h)
		if len(hits) >= limit {
			break
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return hits, nil
}

func (s *Service) searchChunksLikeFallback(ctx context.Context, query string, filter vectorFilter, limit int) ([]ftsHit, error) {
	qTrim := strings.TrimSpace(query)
	if qTrim == "" {
		return nil, nil
	}
	where, args, postFilterIDs := buildChunkFilterSQL(filter)
	pat := "%" + strings.ToLower(qTrim) + "%"
	where = append(where, "(LOWER(c.content_text) LIKE ? OR LOWER(c.heading_path) LIKE ?)")
	args = append(args, pat, pat)

	sqlLimit := limit
	if postFilterIDs != nil {
		sqlLimit = max(limit*4, 80)
	}
	args = append(args, sqlLimit)

	q := `
		SELECT c.id, c.owner_type, c.owner_id, c.created_at
		FROM kb_chunks c
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY c.created_at DESC, c.id DESC
		LIMIT ?`

	rows, err := s.store.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("like fallback search: %w", err)
	}
	var hits []ftsHit
	for rows.Next() {
		var h ftsHit
		var ownerID string
		if scanErr := rows.Scan(&h.ChunkID, &h.OwnerType, &ownerID, &h.CreatedAt); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if postFilterIDs != nil {
			if _, ok := postFilterIDs[ownerID]; !ok {
				continue
			}
		}
		hits = append(hits, h)
		if len(hits) >= limit {
			break
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return hits, nil
}

func buildChunkFilterSQL(filter vectorFilter) (where []string, args []any, postFilterIDs map[string]struct{}) {
	switch filter.Scope {
	case model.KBAskScopeKBOnly:
		where = append(where, "c.owner_type = ?")
		args = append(args, model.KBOwnerDoc)
	case model.KBAskScopeSessionsOnly:
		where = append(where, "c.owner_type = ?")
		args = append(args, model.KBOwnerSession)
	}
	if filter.ProjectID != "" {
		where = append(where, "c.project_id = ?")
		args = append(args, filter.ProjectID)
	}
	if filter.AllowedDocIDs != nil {
		where = append(where, "c.owner_type = ?")
		args = append(args, model.KBOwnerDoc)
		if len(filter.AllowedDocIDs) <= 400 {
			ids := make([]string, 0, len(filter.AllowedDocIDs))
			for id := range filter.AllowedDocIDs {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			placeholders := make([]string, len(ids))
			for i, id := range ids {
				placeholders[i] = "?"
				args = append(args, id)
			}
			where = append(where, "c.owner_id IN ("+strings.Join(placeholders, ",")+")")
		} else {
			postFilterIDs = filter.AllowedDocIDs
		}
	}
	return where, args, postFilterIDs
}

func (s *Service) loadChunksByIDs(ctx context.Context, ids []string) (map[string]chunkRecord, error) {
	result := make(map[string]chunkRecord, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, owner_type, owner_id, COALESCE(project_id, ''), chunk_index,
		       heading_path, content_text, embedding_model, source_meta_json, created_at
		FROM kb_chunks
		WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("load chunks by ids: %w", err)
	}
	for rows.Next() {
		var r chunkRecord
		var metaJSON string
		if scanErr := rows.Scan(
			&r.ID, &r.OwnerType, &r.OwnerID, &r.ProjectID, &r.ChunkIndex,
			&r.HeadingPath, &r.ContentText, &r.EmbeddingModel, &metaJSON, &r.CreatedAt,
		); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		r.SourceMeta = parseSourceMetaJSON(metaJSON)
		result[r.ID] = r
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return result, nil
}

func (s *Service) loadDocMetaByIDs(ctx context.Context, ids []string) (map[string]docMeta, error) {
	result := make(map[string]docMeta, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, COALESCE(project_id, ''), title, source_type, source_ref
		FROM kb_documents
		WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("load doc meta: %w", err)
	}
	for rows.Next() {
		var m docMeta
		if scanErr := rows.Scan(&m.ID, &m.ProjectID, &m.Title, &m.SourceType, &m.SourceRef); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		result[m.ID] = m
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return result, nil
}

func (s *Service) loadSessionMetaByIDs(ctx context.Context, ids []string) (map[string]sessionMeta, error) {
	result := make(map[string]sessionMeta, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, COALESCE(project_id, ''), device_id, agent_type, title, external_session_id
		FROM agent_sessions
		WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("load session meta: %w", err)
	}
	for rows.Next() {
		var m sessionMeta
		if scanErr := rows.Scan(&m.ID, &m.ProjectID, &m.DeviceID, &m.AgentType, &m.Title, &m.ExternalSessionID); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		result[m.ID] = m
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return result, nil
}

func (s *Service) listAllDocumentIDs(ctx context.Context) ([]string, error) {
	rows, err := s.store.DB().QueryContext(ctx, `SELECT id FROM kb_documents ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list all kb_document ids: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	return ids, rowsErr
}

func (s *Service) listAllSessionIDs(ctx context.Context) ([]string, error) {
	rows, err := s.store.DB().QueryContext(ctx, `SELECT id FROM agent_sessions ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list all agent_session ids: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	return ids, rowsErr
}

// ==================== QA Threads & Messages ====================

func scanQAThread(scanner interface {
	Scan(dest ...any) error
}) (*model.KBQAThread, error) {
	t := &model.KBQAThread{Tags: []string{}}
	var projectID sql.NullString
	var tagsJSON string
	err := scanner.Scan(&t.ID, &t.Title, &projectID, &t.Scope, &tagsJSON, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.ProjectID = projectID.String
	t.Tags = parseTagsJSON(tagsJSON)
	return t, nil
}

func (s *Service) listQAThreads(ctx context.Context, projectID string, limit int) ([]model.KBQAThread, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var args []any
	q := `SELECT id, title, project_id, scope, tags_json, created_at, updated_at FROM kb_qa_threads`
	if projectID != "" {
		q += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	q += ` ORDER BY updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.store.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list kb qa threads: %w", err)
	}
	threads := []model.KBQAThread{}
	for rows.Next() {
		t, scanErr := scanQAThread(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		threads = append(threads, *t)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	return threads, rowsErr
}

func (s *Service) getQAThreadByID(ctx context.Context, id string) (*model.KBQAThread, error) {
	t, err := scanQAThread(s.store.DB().QueryRowContext(ctx,
		`SELECT id, title, project_id, scope, tags_json, created_at, updated_at FROM kb_qa_threads WHERE id = ?`, id,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get kb qa thread: %w", err)
	}
	return t, nil
}

func (s *Service) createQAThread(ctx context.Context, t *model.KBQAThread) error {
	t.Tags = normalizeTags(t.Tags)
	tagsJSON, _ := json.Marshal(t.Tags)
	_, err := s.store.DB().ExecContext(ctx, `
		INSERT INTO kb_qa_threads(id, title, project_id, scope, tags_json, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, store.NullableString(t.ProjectID), t.Scope, string(tagsJSON), t.CreatedAt, t.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert kb_qa_threads: %w", err)
	}
	return nil
}

func (s *Service) touchQAThread(ctx context.Context, id, updatedAt string) error {
	_, err := s.store.DB().ExecContext(ctx, `UPDATE kb_qa_threads SET updated_at = ? WHERE id = ?`, updatedAt, id)
	return err
}

func (s *Service) deleteQAThread(ctx context.Context, id string) error {
	res, err := s.store.DB().ExecContext(ctx, `DELETE FROM kb_qa_threads WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete kb_qa_threads: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.ErrNotFound
	}
	return nil
}

func scanQAMessage(scanner interface {
	Scan(dest ...any) error
}) (*model.KBQAMessage, error) {
	m := &model.KBQAMessage{Citations: []model.KBCitation{}}
	var citJSON string
	err := scanner.Scan(
		&m.ID, &m.ThreadID, &m.Role, &m.ContentMD, &citJSON,
		&m.ModelID, &m.PromptTokens, &m.CompletionTokens, &m.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(citJSON) != "" {
		_ = json.Unmarshal([]byte(citJSON), &m.Citations)
	}
	if m.Citations == nil {
		m.Citations = []model.KBCitation{}
	}
	return m, nil
}

func (s *Service) listQAMessages(ctx context.Context, threadID string) ([]model.KBQAMessage, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, thread_id, role, content_md, citations_json,
		       model_id, prompt_tokens, completion_tokens, created_at
		FROM kb_qa_messages
		WHERE thread_id = ?
		ORDER BY created_at ASC, id ASC`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list kb qa messages: %w", err)
	}
	msgs := []model.KBQAMessage{}
	for rows.Next() {
		m, scanErr := scanQAMessage(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		msgs = append(msgs, *m)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	return msgs, rowsErr
}

func (s *Service) listRecentQAMessages(ctx context.Context, threadID string, limit int) ([]model.KBQAMessage, error) {
	if limit <= 0 {
		limit = 6
	}
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, thread_id, role, content_md, citations_json,
		       model_id, prompt_tokens, completion_tokens, created_at
		FROM kb_qa_messages
		WHERE thread_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent kb qa messages: %w", err)
	}
	var desc []model.KBQAMessage
	for rows.Next() {
		m, scanErr := scanQAMessage(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		desc = append(desc, *m)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	// Reverse to chronological ascending order.
	for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
		desc[i], desc[j] = desc[j], desc[i]
	}
	return desc, nil
}

func (s *Service) insertQAMessage(ctx context.Context, msg *model.KBQAMessage) error {
	cits := msg.Citations
	if cits == nil {
		cits = []model.KBCitation{}
	}
	citBytes, _ := json.Marshal(cits)
	_, err := s.store.DB().ExecContext(ctx, `
		INSERT INTO kb_qa_messages(
			id, thread_id, role, content_md, citations_json,
			model_id, prompt_tokens, completion_tokens, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.ID, msg.ThreadID, msg.Role, msg.ContentMD, string(citBytes),
		msg.ModelID, msg.PromptTokens, msg.CompletionTokens, msg.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert kb_qa_messages: %w", err)
	}
	return nil
}
