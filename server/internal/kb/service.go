package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

const (
	maxUploadFileBytes = 25 * 1024 * 1024 // 25 MiB per uploaded file
	embedBatchSize     = 32
	qaHistoryLimit     = 6
)

// Service implements contracts.KBEngine for the Phase 3 Personal Knowledge Base & Hybrid RAG engine.
type Service struct {
	store      *store.Store
	llm        contracts.LLMGateway
	broker     *sse.Broker
	httpClient *http.Client

	vecCache *vectorCache
	loadMu   sync.Mutex

	reindexMu     sync.Mutex
	reindexStatus model.KBReindexStatus
}

var _ contracts.KBEngine = (*Service)(nil)

// NewService constructs the Knowledge Base & Hybrid RAG service.
func NewService(st *store.Store, llmGateway contracts.LLMGateway, broker *sse.Broker) *Service {
	return &Service{
		store:      st,
		llm:        llmGateway,
		broker:     broker,
		httpClient: &http.Client{Timeout: webClipTimeout},
		vecCache:   newVectorCache(),
		reindexStatus: model.KBReindexStatus{
			Running: false,
			Status:  "idle",
		},
	}
}

func (s *Service) publishEvent(eventType string, payload any) {
	if s.broker != nil {
		s.broker.Publish(eventType, payload)
	}
}

// RegisterRoutes registers all Phase 3 Knowledge Base REST & SSE endpoints (Admin JWT protected).
func (s *Service) RegisterRoutes(mux *http.ServeMux, mw *auth.Middleware) {
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		if mw != nil {
			return mw.RequireAdmin(h)
		}
		return h
	}

	// Documents CRUD
	mux.HandleFunc("GET /api/v1/kb/documents", guard(s.handleListDocuments))
	mux.HandleFunc("POST /api/v1/kb/documents", guard(s.handleCreateDocument))
	mux.HandleFunc("GET /api/v1/kb/documents/{id}", guard(s.handleGetDocument))
	mux.HandleFunc("PATCH /api/v1/kb/documents/{id}", guard(s.handleUpdateDocument))
	mux.HandleFunc("DELETE /api/v1/kb/documents/{id}", guard(s.handleDeleteDocument))

	// Ingestion Pipelines
	mux.HandleFunc("POST /api/v1/kb/import/file", guard(s.handleImportFile))
	mux.HandleFunc("POST /api/v1/kb/import/url", guard(s.handleImportURL))
	mux.HandleFunc("POST /api/v1/kb/promote", guard(s.handlePromote))

	// Async Reindex
	mux.HandleFunc("GET /api/v1/kb/reindex", guard(s.handleGetReindexStatus))
	mux.HandleFunc("POST /api/v1/kb/reindex", guard(s.handleStartReindex))

	// Q&A Threads & SSE Ask
	mux.HandleFunc("GET /api/v1/kb/threads", guard(s.handleListThreads))
	mux.HandleFunc("GET /api/v1/kb/threads/{id}/messages", guard(s.handleGetThreadMessages))
	mux.HandleFunc("DELETE /api/v1/kb/threads/{id}", guard(s.handleDeleteThread))
	mux.HandleFunc("POST /api/v1/kb/ask", guard(s.handleAsk))
}

// ==================== Pipeline 3: Agent Session Auto-Indexing ====================

// IndexSession chunks a backed-up agent session into RAG-ready sliding windows, indexes them in
// SQLite FTS5 + optional float32 embeddings, and updates the in-memory vector cache.
func (s *Service) IndexSession(ctx context.Context, sessionID string) error {
	_, _, _, err := s.indexSessionInternal(ctx, sessionID)
	return err
}

func (s *Service) indexSessionInternal(ctx context.Context, sessionID string) (chunkCount int, embeddedCount int, embedErr error, err error) {
	sess, err := s.store.GetSessionByID(ctx, sessionID)
	if err != nil {
		return 0, 0, nil, err
	}

	msgs, err := s.loadAllSessionMessages(ctx, sessionID)
	if err != nil {
		return 0, 0, nil, err
	}

	drafts := ChunkSessionMessages(sess, msgs)
	sessTitle := strings.TrimSpace(sess.Title)
	if sessTitle == "" {
		sessTitle = sess.ExternalSessionID
	}

	prepared, vecEntries, embCount, embErr := s.prepareChunks(ctx, model.KBOwnerSession, sess.ID, sess.ProjectID, sessTitle, drafts)
	if err := s.replaceOwnerChunks(ctx, model.KBOwnerSession, sess.ID, prepared); err != nil {
		return 0, 0, embErr, err
	}
	s.vecCache.SetOwnerChunks(model.KBOwnerSession, sess.ID, vecEntries)
	return len(prepared), embCount, embErr, nil
}

func (s *Service) loadAllSessionMessages(ctx context.Context, sessionID string) ([]model.SessionMessage, error) {
	var all []model.SessionMessage
	afterSeq := -1
	for {
		batch, err := s.store.ListSessionMessages(ctx, sessionID, afterSeq, 1000)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		all = append(all, batch...)
		afterSeq = batch[len(batch)-1].Seq
		if len(batch) < 1000 {
			break
		}
	}
	return all, nil
}

// ==================== Chunk Preparation & Embedding ====================

func (s *Service) prepareChunks(
	ctx context.Context,
	ownerType, ownerID, projectID, titleHint string,
	drafts []DraftChunk,
) (chunks []preparedChunk, vecEntries []vectorEntry, embeddedCount int, embedErr error) {
	if len(drafts) == 0 {
		return nil, nil, 0, nil
	}

	now := store.NowUTC()
	chunks = make([]preparedChunk, len(drafts))
	embedInputs := make([]string, len(drafts))

	for i, d := range drafts {
		tokenInput := d.ContentText
		if d.HeadingPath != "" {
			tokenInput = d.HeadingPath + "\n" + tokenInput
		}
		if titleHint != "" && !strings.Contains(d.HeadingPath, titleHint) {
			tokenInput = titleHint + "\n" + tokenInput
		}

		chunks[i] = preparedChunk{
			ID:              s.store.NewULID(),
			OwnerType:       ownerType,
			OwnerID:         ownerID,
			ProjectID:       projectID,
			ChunkIndex:      i,
			HeadingPath:     d.HeadingPath,
			ContentText:     d.ContentText,
			TokensSegmented: store.TokenizeForIndex(tokenInput),
			SourceMeta:      d.SourceMeta,
			CreatedAt:       now,
		}
		embedInputs[i] = tokenInput
	}

	if s.llm != nil && s.llm.HasSlot(ctx, model.LLMSlotEmbedding) {
		for start := 0; start < len(embedInputs); start += embedBatchSize {
			end := min(start+embedBatchSize, len(embedInputs))
			vecs, modelID, err := s.llm.Embed(ctx, embedInputs[start:end])
			if err != nil {
				// Graceful zero-degradation: keep FTS5 chunks intact even if embedding call fails.
				if embedErr == nil {
					embedErr = err
				}
				break
			}
			for j := 0; j < len(vecs) && start+j < len(chunks); j++ {
				vec := vecs[j]
				if len(vec) == 0 {
					continue
				}
				norm := VectorNorm(vec)
				if norm == 0 {
					continue
				}
				idx := start + j
				chunks[idx].EmbeddingVec = vec
				chunks[idx].EmbeddingBlob = EncodeVector(vec)
				chunks[idx].EmbeddingModel = modelID
				embeddedCount++
				vecEntries = append(vecEntries, vectorEntry{
					ChunkID:        chunks[idx].ID,
					OwnerType:      ownerType,
					OwnerID:        ownerID,
					ProjectID:      projectID,
					EmbeddingModel: modelID,
					Vec:            vec,
					Norm:           norm,
				})
			}
		}
	}

	return chunks, vecEntries, embeddedCount, embedErr
}

func draftChunksForDocument(sourceType, content string) []DraftChunk {
	switch sourceType {
	case model.KBSourceTXT, model.KBSourcePDF:
		return ChunkSlidingWindow(content, defaultWindowTarget, defaultWindowOverlap)
	default:
		return ChunkMarkdown(content, defaultMarkdownMaxRunes)
	}
}

func (s *Service) ensureVectorCacheLoaded(ctx context.Context) {
	if s.vecCache.IsLoaded() {
		return
	}
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if s.vecCache.IsLoaded() {
		return
	}
	entries, err := s.loadAllVectorEntries(ctx)
	if err != nil {
		return
	}
	s.vecCache.LoadInitial(entries)
}

// ==================== Hybrid Retrieval Engine (FTS5 + Float32 Cosine + RRF) ====================

type retrieveOptions struct {
	Query     string
	Scope     string
	ProjectID string
	Tags      []string
	TopK      int
}

// SearchChunks implements contracts.KBEngine for global /api/v1/search integration.
func (s *Service) SearchChunks(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []model.KBSearchHit{}, nil
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	cits, err := s.retrieve(ctx, retrieveOptions{
		Query:     query,
		Scope:     model.KBAskScopeAll,
		ProjectID: strings.TrimSpace(projectID),
		TopK:      limit,
	})
	if err != nil {
		return nil, err
	}
	hits := make([]model.KBSearchHit, 0, len(cits))
	for _, c := range cits {
		hits = append(hits, model.KBSearchHit{
			ChunkID:     c.ChunkID,
			OwnerType:   c.OwnerType,
			OwnerID:     c.OwnerID,
			ProjectID:   c.ProjectID,
			Title:       c.Title,
			SourceType:  c.SourceType,
			HeadingPath: c.HeadingPath,
			Snippet:     c.Snippet,
			Score:       c.Score,
		})
	}
	return hits, nil
}

func (s *Service) retrieve(ctx context.Context, opts retrieveOptions) ([]model.KBCitation, error) {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return []model.KBCitation{}, nil
	}
	scope := strings.TrimSpace(opts.Scope)
	if scope == "" {
		scope = model.KBAskScopeAll
	}
	topK := opts.TopK
	if topK <= 0 {
		topK = 8
	}
	if topK > 50 {
		topK = 50
	}

	tags := normalizeTags(opts.Tags)
	filter := vectorFilter{
		Scope:     scope,
		ProjectID: strings.TrimSpace(opts.ProjectID),
	}
	if len(tags) > 0 {
		if scope == model.KBAskScopeSessionsOnly {
			return []model.KBCitation{}, nil
		}
		allowedDocIDs, err := s.findDocumentIDsByTags(ctx, filter.ProjectID, tags)
		if err != nil {
			return nil, err
		}
		if len(allowedDocIDs) == 0 {
			return []model.KBCitation{}, nil
		}
		filter.AllowedDocIDs = allowedDocIDs
	}

	candLimit := max(20, topK*2)

	// 1. SQLite FTS5 BM25 Top-20 (with graceful LIKE fallback on empty FTS expression)
	ftsHits, err := s.searchChunksFTS(ctx, query, filter, candLimit)
	if err != nil {
		return nil, err
	}

	// 2. Optional in-memory float32 cosine similarity Top-20 when Embedding slot is configured
	var vecHits []vectorMatch
	if s.llm != nil && s.llm.HasSlot(ctx, model.LLMSlotEmbedding) {
		s.ensureVectorCacheLoaded(ctx)
		if s.vecCache.Count() > 0 {
			vecs, modelID, embErr := s.llm.Embed(ctx, []string{query})
			if embErr == nil && len(vecs) > 0 && len(vecs[0]) > 0 {
				vecHits = s.vecCache.SearchTopK(vecs[0], modelID, filter, candLimit)
			}
		}
	}

	// 3. Fuse results: RRF (FTS5 + Vector) when vector hits exist; pure FTS5 + gentle source/recency boost otherwise.
	type fusedItem struct {
		chunkID  string
		score    float64
		vecScore float64
		ftsRank  int
	}

	candidates := make(map[string]*fusedItem, len(ftsHits)+len(vecHits))
	getCand := func(id string) *fusedItem {
		c, ok := candidates[id]
		if !ok {
			c = &fusedItem{chunkID: id, ftsRank: 1 << 20}
			candidates[id] = c
		}
		return c
	}

	if len(vecHits) > 0 {
		for i, h := range ftsHits {
			c := getCand(h.ChunkID)
			c.score += rrfScore(i + 1)
			c.ftsRank = i + 1
		}
		for i, v := range vecHits {
			c := getCand(v.ChunkID)
			c.score += rrfScore(i + 1)
			c.vecScore = v.Score
		}
	} else {
		now := time.Now().UTC()
		for i, h := range ftsHits {
			c := getCand(h.ChunkID)
			score := rrfScore(i + 1)
			// Gentle source & recency tie-break weight without overriding stronger BM25 ranks.
			if h.OwnerType == model.KBOwnerDoc {
				score += 0.00010
			}
			if ts, parseErr := time.Parse(time.RFC3339, h.CreatedAt); parseErr == nil {
				age := now.Sub(ts)
				if age <= 7*24*time.Hour {
					score += 0.00008
				} else if age <= 30*24*time.Hour {
					score += 0.00004
				}
			}
			c.score = score
			c.ftsRank = i + 1
		}
	}

	if len(candidates) == 0 {
		return []model.KBCitation{}, nil
	}

	ranked := make([]*fusedItem, 0, len(candidates))
	for _, c := range candidates {
		ranked = append(ranked, c)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].vecScore != ranked[j].vecScore {
			return ranked[i].vecScore > ranked[j].vecScore
		}
		if ranked[i].ftsRank != ranked[j].ftsRank {
			return ranked[i].ftsRank < ranked[j].ftsRank
		}
		return ranked[i].chunkID < ranked[j].chunkID
	})
	if len(ranked) > topK {
		ranked = ranked[:topK]
	}

	// 4. Hydrate chunk records & parent document/session metadata
	topIDs := make([]string, len(ranked))
	for i, r := range ranked {
		topIDs[i] = r.chunkID
	}
	chunkMap, err := s.loadChunksByIDs(ctx, topIDs)
	if err != nil {
		return nil, err
	}

	docIDSet := make(map[string]struct{})
	sessIDSet := make(map[string]struct{})
	for _, ch := range chunkMap {
		if ch.OwnerType == model.KBOwnerDoc {
			docIDSet[ch.OwnerID] = struct{}{}
		} else if ch.OwnerType == model.KBOwnerSession {
			sessIDSet[ch.OwnerID] = struct{}{}
		}
	}

	docIDs := make([]string, 0, len(docIDSet))
	for id := range docIDSet {
		docIDs = append(docIDs, id)
	}
	sessIDs := make([]string, 0, len(sessIDSet))
	for id := range sessIDSet {
		sessIDs = append(sessIDs, id)
	}

	docsMeta, err := s.loadDocMetaByIDs(ctx, docIDs)
	if err != nil {
		return nil, err
	}
	sessionsMeta, err := s.loadSessionMetaByIDs(ctx, sessIDs)
	if err != nil {
		return nil, err
	}

	citations := make([]model.KBCitation, 0, len(ranked))
	for _, item := range ranked {
		ch, ok := chunkMap[item.chunkID]
		if !ok {
			continue
		}
		cit := model.KBCitation{
			Index:       len(citations) + 1,
			ChunkID:     ch.ID,
			OwnerType:   ch.OwnerType,
			OwnerID:     ch.OwnerID,
			ProjectID:   ch.ProjectID,
			HeadingPath: ch.HeadingPath,
			ContentText: ch.ContentText,
			Snippet:     store.BuildSnippet(ch.ContentText, query, 220),
			Score:       item.score,
		}

		if ch.OwnerType == model.KBOwnerDoc {
			if dm, exists := docsMeta[ch.OwnerID]; exists {
				cit.Title = dm.Title
				cit.SourceType = dm.SourceType
				cit.SourceRef = dm.SourceRef
				if cit.ProjectID == "" {
					cit.ProjectID = dm.ProjectID
				}
			} else {
				cit.Title = ch.OwnerID
				cit.SourceType = model.KBSourceNote
			}
		} else {
			cit.SourceType = model.KBOwnerSession
			cit.SourceRef = "session:" + ch.OwnerID
			if sm, exists := sessionsMeta[ch.OwnerID]; exists {
				cit.DeviceID = sm.DeviceID
				cit.AgentType = sm.AgentType
				cit.Title = strings.TrimSpace(sm.Title)
				if cit.Title == "" {
					cit.Title = sm.ExternalSessionID
				}
				if cit.ProjectID == "" {
					cit.ProjectID = sm.ProjectID
				}
			}
			if ch.SourceMeta != nil {
				if cit.DeviceID == "" {
					cit.DeviceID = ch.SourceMeta["device_id"]
				}
				if cit.AgentType == "" {
					cit.AgentType = ch.SourceMeta["agent_type"]
				}
				if cit.Title == "" {
					cit.Title = ch.SourceMeta["title"]
				}
				if seqStr := ch.SourceMeta["message_seq"]; seqStr != "" {
					if seq, parseErr := strconv.Atoi(seqStr); parseErr == nil {
						cit.MessageSeq = seq
					}
				}
			}
			if cit.Title == "" {
				cit.Title = ch.OwnerID
			}
		}

		citations = append(citations, cit)
	}

	return citations, nil
}

// ==================== HTTP Handlers: Documents CRUD ====================

func (s *Service) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	docs, err := s.listDocuments(r.Context(), kbDocFilter{
		ProjectID:  strings.TrimSpace(q.Get("project_id")),
		SourceType: strings.TrimSpace(q.Get("source_type")),
		Tag:        strings.TrimSpace(q.Get("tag")),
		Query:      strings.TrimSpace(q.Get("q")),
		Limit:      contracts.ParseIntQuery(r, "limit", 50),
		Offset:     contracts.ParseIntQuery(r, "offset", 0),
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"documents": docs,
	})
}

func (s *Service) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.getDocumentByID(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	chunks, err := s.listChunksByOwner(r.Context(), model.KBOwnerDoc, id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"document": doc,
		"chunks":   chunks,
	})
}

func (s *Service) handleCreateDocument(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID  string   `json:"project_id"`
		Title      string   `json:"title"`
		SourceType string   `json:"source_type"`
		SourceRef  string   `json:"source_ref"`
		ContentMD  string   `json:"content_md"`
		Tags       []string `json:"tags"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		contracts.WriteStoreError(w, fmt.Errorf("%w: title is required", store.ErrInvalidArgument))
		return
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID != "" {
		if _, err := s.store.GetProjectByID(r.Context(), projectID); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}

	sourceType := strings.TrimSpace(req.SourceType)
	if sourceType == "" {
		sourceType = model.KBSourceNote
	}
	if !model.IsValidKBSourceType(sourceType) {
		contracts.WriteStoreError(w, fmt.Errorf("%w: invalid source_type %q", store.ErrInvalidArgument, sourceType))
		return
	}

	now := store.NowUTC()
	doc := &model.KBDocument{
		ID:         s.store.NewULID(),
		ProjectID:  projectID,
		Title:      title,
		SourceType: sourceType,
		SourceRef:  strings.TrimSpace(req.SourceRef),
		ContentMD:  req.ContentMD,
		Tags:       normalizeTags(req.Tags),
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
	prepared, vecEntries, _, _ := s.prepareChunks(r.Context(), model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
	if err := s.insertDocumentWithChunks(r.Context(), doc, prepared); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	s.vecCache.SetOwnerChunks(model.KBOwnerDoc, doc.ID, vecEntries)
	s.publishEvent("kb.document_created", doc)

	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"document": doc,
	})
}

func (s *Service) handleUpdateDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.getDocumentByID(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	var req struct {
		ProjectID *string   `json:"project_id"`
		Title     *string   `json:"title"`
		ContentMD *string   `json:"content_md"`
		Tags      *[]string `json:"tags"`
		SourceRef *string   `json:"source_ref"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	needsReindex := false
	if req.ProjectID != nil {
		pid := strings.TrimSpace(*req.ProjectID)
		if pid != "" {
			if _, err := s.store.GetProjectByID(r.Context(), pid); err != nil {
				contracts.WriteStoreError(w, err)
				return
			}
		}
		if pid != doc.ProjectID {
			doc.ProjectID = pid
			needsReindex = true
		}
	}
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" {
			contracts.WriteStoreError(w, fmt.Errorf("%w: title cannot be empty", store.ErrInvalidArgument))
			return
		}
		if t != doc.Title {
			doc.Title = t
			needsReindex = true
		}
	}
	if req.SourceRef != nil {
		doc.SourceRef = strings.TrimSpace(*req.SourceRef)
	}
	if req.Tags != nil {
		doc.Tags = normalizeTags(*req.Tags)
	}
	if req.ContentMD != nil {
		if *req.ContentMD != doc.ContentMD {
			doc.ContentMD = *req.ContentMD
			needsReindex = true
		}
	}
	doc.UpdatedAt = store.NowUTC()

	var prepared []preparedChunk
	var vecEntries []vectorEntry
	if needsReindex {
		drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
		prepared, vecEntries, _, _ = s.prepareChunks(r.Context(), model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
	}

	if err := s.updateDocumentWithChunks(r.Context(), doc, prepared, needsReindex); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	if needsReindex {
		s.vecCache.SetOwnerChunks(model.KBOwnerDoc, doc.ID, vecEntries)
	}
	s.publishEvent("kb.document_updated", doc)

	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"document": doc,
	})
}

func (s *Service) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deleted, err := s.deleteDocumentRow(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	s.vecCache.DeleteOwner(model.KBOwnerDoc, id)
	if deleted.RawBlobPath != "" {
		RemoveKBBlob(s.store.DataDir(), id, deleted.RawBlobPath)
	}
	s.publishEvent("kb.document_deleted", map[string]string{"id": id})

	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

// ==================== Pipeline 4a: File Import (.md / .txt / .pdf) ====================

func (s *Service) handleImportFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadFileBytes+2*1024*1024)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		contracts.WriteStoreError(w, fmt.Errorf("%w: invalid multipart form: %v", store.ErrInvalidArgument, err))
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		contracts.WriteStoreError(w, fmt.Errorf("%w: multipart field 'file' is required", store.ErrInvalidArgument))
		return
	}
	defer file.Close()

	rawBytes, err := io.ReadAll(io.LimitReader(file, maxUploadFileBytes+1))
	if err != nil {
		contracts.WriteStoreError(w, fmt.Errorf("%w: read uploaded file: %v", store.ErrInvalidArgument, err))
		return
	}
	if len(rawBytes) == 0 {
		contracts.WriteStoreError(w, fmt.Errorf("%w: uploaded file is empty", store.ErrInvalidArgument))
		return
	}
	if len(rawBytes) > maxUploadFileBytes {
		contracts.WriteStoreError(w, fmt.Errorf("%w: uploaded file exceeds 25MB limit", store.ErrInvalidArgument))
		return
	}

	filename := strings.TrimSpace(header.Filename)
	ext := strings.ToLower(filepath.Ext(filename))
	var sourceType string
	switch ext {
	case ".md", ".markdown":
		sourceType = model.KBSourceMarkdown
	case ".txt", ".log":
		sourceType = model.KBSourceTXT
	case ".pdf":
		sourceType = model.KBSourcePDF
	default:
		contracts.WriteStoreError(w, fmt.Errorf("%w: unsupported file extension %q (allowed: .md, .markdown, .txt, .log, .pdf)", store.ErrInvalidArgument, ext))
		return
	}

	projectID := strings.TrimSpace(r.FormValue("project_id"))
	if projectID != "" {
		if _, err := s.store.GetProjectByID(r.Context(), projectID); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		stem := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(filename, "\\", "/")), filepath.Ext(filename))
		title = strings.TrimSpace(stem)
		if title == "" {
			title = SanitizeKBFilename(filename)
		}
	}
	tags := parseTagsParam(r.FormValue("tags"))

	var contentMD string
	switch sourceType {
	case model.KBSourceMarkdown, model.KBSourceTXT:
		cleaned := bytes.TrimPrefix(rawBytes, []byte{0xEF, 0xBB, 0xBF})
		contentMD = strings.TrimSpace(normalizeNewlines(string(cleaned)))
	case model.KBSourcePDF:
		extracted, extractErr := ExtractPDFText(rawBytes)
		if extractErr != nil {
			contracts.WriteStoreError(w, extractErr)
			return
		}
		if strings.TrimSpace(extracted) == "" {
			contracts.WriteStoreError(w, fmt.Errorf("%w: unable to extract readable text from pdf", store.ErrInvalidArgument))
			return
		}
		contentMD = extracted
	}

	docID := s.store.NewULID()
	rawBlobPath, err := WriteKBBlobAtomic(s.store.DataDir(), docID, filename, rawBytes)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	now := store.NowUTC()
	doc := &model.KBDocument{
		ID:          docID,
		ProjectID:   projectID,
		Title:       title,
		SourceType:  sourceType,
		SourceRef:   filepath.Base(strings.ReplaceAll(filename, "\\", "/")),
		ContentMD:   contentMD,
		Tags:        tags,
		RawBlobPath: rawBlobPath,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
	prepared, vecEntries, _, _ := s.prepareChunks(r.Context(), model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
	if err := s.insertDocumentWithChunks(r.Context(), doc, prepared); err != nil {
		RemoveKBBlob(s.store.DataDir(), docID, rawBlobPath)
		contracts.WriteStoreError(w, err)
		return
	}
	s.vecCache.SetOwnerChunks(model.KBOwnerDoc, doc.ID, vecEntries)
	s.publishEvent("kb.document_created", doc)

	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"document": doc,
	})
}

// ==================== Pipeline 4b: Web URL Clipping ====================

func (s *Service) handleImportURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL       string   `json:"url"`
		ProjectID string   `json:"project_id"`
		Title     string   `json:"title"`
		Tags      []string `json:"tags"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	parsedURL, err := ValidateWebClipURL(req.URL)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID != "" {
		if _, err := s.store.GetProjectByID(r.Context(), projectID); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}

	rawHTML, finalURL, err := FetchWebPage(r.Context(), s.httpClient, parsedURL.String())
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	extractedTitle, md, err := ExtractWebClip(rawHTML, finalURL)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = extractedTitle
	}
	if title == "" {
		title = parsedURL.Host + parsedURL.Path
	}

	docID := s.store.NewULID()
	rawBlobPath, err := WriteKBBlobAtomic(s.store.DataDir(), docID, "snapshot.html", rawHTML)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	now := store.NowUTC()
	doc := &model.KBDocument{
		ID:          docID,
		ProjectID:   projectID,
		Title:       title,
		SourceType:  model.KBSourceWebClip,
		SourceRef:   parsedURL.String(),
		ContentMD:   md,
		Tags:        normalizeTags(req.Tags),
		RawBlobPath: rawBlobPath,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
	prepared, vecEntries, _, _ := s.prepareChunks(r.Context(), model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
	if err := s.insertDocumentWithChunks(r.Context(), doc, prepared); err != nil {
		RemoveKBBlob(s.store.DataDir(), docID, rawBlobPath)
		contracts.WriteStoreError(w, err)
		return
	}
	s.vecCache.SetOwnerChunks(model.KBOwnerDoc, doc.ID, vecEntries)
	s.publishEvent("kb.document_created", doc)

	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"document": doc,
	})
}

// ==================== Pipeline 2: Promote Session / Handoff to Curated Note ====================

func (s *Service) handlePromote(w http.ResponseWriter, r *http.Request) {
	var req model.KBPromoteRequest
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	sessionID := strings.TrimSpace(req.SessionID)
	handoffID := strings.TrimSpace(req.HandoffID)
	if sessionID == "" && handoffID == "" {
		contracts.WriteStoreError(w, fmt.Errorf("%w: either session_id or handoff_id is required", store.ErrInvalidArgument))
		return
	}

	var handoff *model.HandoffSnapshot
	var sess *model.AgentSession
	var msgs []model.SessionMessage
	var err error

	if handoffID != "" {
		handoff, err = s.store.GetHandoffByID(r.Context(), handoffID)
		if err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}
	if sessionID != "" {
		sess, err = s.store.GetSessionByID(r.Context(), sessionID)
		if err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
		msgs, err = s.loadAllSessionMessages(r.Context(), sessionID)
		if err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	} else if handoff != nil && handoff.SessionID != "" {
		// Best-effort enrichment from linked session when promoting a handoff.
		if linkedSess, sErr := s.store.GetSessionByID(r.Context(), handoff.SessionID); sErr == nil {
			sess = linkedSess
			if linkedMsgs, mErr := s.loadAllSessionMessages(r.Context(), handoff.SessionID); mErr == nil {
				msgs = linkedMsgs
			}
		}
	}

	sourceRef := ""
	if handoffID != "" {
		sourceRef = "handoff:" + handoffID
	} else {
		sourceRef = "session:" + sessionID
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" && handoff != nil {
		projectID = handoff.ProjectID
	}
	if projectID == "" && sess != nil {
		projectID = sess.ProjectID
	}
	if projectID != "" {
		if _, err := s.store.GetProjectByID(r.Context(), projectID); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		if handoff != nil && strings.TrimSpace(handoff.Summary) != "" {
			title = store.BuildSnippet(handoff.Summary, "", 72)
		} else if sess != nil && strings.TrimSpace(sess.Title) != "" {
			title = strings.TrimSpace(sess.Title)
		} else {
			title = "Curated Note (" + sourceRef + ")"
		}
	}

	contentMD := strings.TrimSpace(req.ContentMD)
	if req.UseLLMDistill {
		slot := ""
		if s.llm != nil {
			if s.llm.HasSlot(r.Context(), model.LLMSlotSummary) {
				slot = model.LLMSlotSummary
			} else if s.llm.HasSlot(r.Context(), model.LLMSlotQA) {
				slot = model.LLMSlotQA
			}
		}
		if slot == "" {
			if contentMD == "" {
				contracts.WriteStoreError(w, contracts.ErrLLMNotConfigured)
				return
			}
		} else {
			sourceMaterial := BuildDistillSourceText(handoff, sess, msgs, contentMD)
			chatResp, chatErr := s.llm.Chat(r.Context(), slot, contracts.ChatRequest{
				SystemPrompt: distillSystemPrompt,
				Messages: []contracts.ChatMessage{
					{
						Role:    "user",
						Content: "请将以下开发交接/Agent 对话记录提炼为结构化个人知识库笔记（Markdown）：\n\n" + sourceMaterial,
					},
				},
				Temperature: 0.2,
				MaxTokens:   2048,
				Operation:   "distill",
			})
			if chatErr != nil {
				contracts.WriteStoreError(w, chatErr)
				return
			}
			if distilled := strings.TrimSpace(chatResp.Content); distilled != "" {
				contentMD = distilled
			}
		}
	}

	if contentMD == "" {
		contentMD = BuildPromoteTemplate(title, handoff, sess, msgs)
	}

	now := store.NowUTC()
	doc := &model.KBDocument{
		ID:         s.store.NewULID(),
		ProjectID:  projectID,
		Title:      title,
		SourceType: model.KBSourceCurated,
		SourceRef:  sourceRef,
		ContentMD:  contentMD,
		Tags:       normalizeTags(req.Tags),
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
	prepared, vecEntries, _, _ := s.prepareChunks(r.Context(), model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
	if err := s.insertDocumentWithChunks(r.Context(), doc, prepared); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	s.vecCache.SetOwnerChunks(model.KBOwnerDoc, doc.ID, vecEntries)
	s.publishEvent("kb.document_created", doc)

	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"document": doc,
	})
}

const distillSystemPrompt = `你是一位资深软件工程知识库整理助手。请将给定的 AI Coding Agent 对话或跨设备 Handoff 交接记录，提炼为一份简洁、高密度、易于后续检索复用的结构化 Markdown 笔记。
要求：
1. 必须包含以下二级标题结构：
   - ## 问题背景
   - ## 根因分析
   - ## 解决方案
   - ## 关键代码或变更
2. 保留关键文件路径、命令、配置项与核心结论，去除冗长的终端噪音和寒暄。
3. 严禁编造原文中不存在的事实。`

// ==================== Async Index Rebuilding ====================

func (s *Service) handleGetReindexStatus(w http.ResponseWriter, r *http.Request) {
	s.reindexMu.Lock()
	st := s.reindexStatus
	s.reindexMu.Unlock()
	contracts.WriteJSON(w, http.StatusOK, st)
}

func (s *Service) handleStartReindex(w http.ResponseWriter, r *http.Request) {
	s.reindexMu.Lock()
	if s.reindexStatus.Running {
		st := s.reindexStatus
		s.reindexMu.Unlock()
		contracts.WriteJSON(w, http.StatusAccepted, st)
		return
	}

	embModel := ""
	if s.llm != nil && s.llm.HasSlot(r.Context(), model.LLMSlotEmbedding) {
		if _, mID, err := s.llm.ResolveSlotModel(r.Context(), model.LLMSlotEmbedding); err == nil {
			embModel = mID
		}
	}

	s.reindexStatus = model.KBReindexStatus{
		Running:        true,
		Status:         "running",
		EmbeddingModel: embModel,
		StartedAt:      store.NowUTC(),
	}
	st := s.reindexStatus
	s.reindexMu.Unlock()

	go s.runReindex()

	contracts.WriteJSON(w, http.StatusAccepted, st)
}

func (s *Service) runReindex() {
	ctx := context.Background()

	docIDs, err := s.listAllDocumentIDs(ctx)
	if err != nil {
		s.finishReindex("failed", err.Error())
		return
	}
	sessIDs, err := s.listAllSessionIDs(ctx)
	if err != nil {
		s.finishReindex("failed", err.Error())
		return
	}

	s.reindexMu.Lock()
	s.reindexStatus.TotalDocs = len(docIDs)
	s.reindexStatus.TotalSessions = len(sessIDs)
	s.reindexMu.Unlock()

	var allEntries []vectorEntry
	var lastEmbedErr string

	for _, docID := range docIDs {
		doc, getErr := s.getDocumentByID(ctx, docID)
		if getErr != nil {
			s.incrementReindex(true, false, 0, 0, "")
			continue
		}
		drafts := draftChunksForDocument(doc.SourceType, doc.ContentMD)
		prepared, vecEntries, embCount, embErr := s.prepareChunks(ctx, model.KBOwnerDoc, doc.ID, doc.ProjectID, doc.Title, drafts)
		if embErr != nil && lastEmbedErr == "" {
			lastEmbedErr = embErr.Error()
		}
		if err := s.replaceOwnerChunks(ctx, model.KBOwnerDoc, doc.ID, prepared); err != nil {
			s.finishReindex("failed", err.Error())
			return
		}
		allEntries = append(allEntries, vecEntries...)
		s.incrementReindex(true, false, len(prepared), embCount, firstEmbeddingModel(vecEntries))
	}

	for _, sessID := range sessIDs {
		chunkCnt, embCnt, embErr, idxErr := s.indexSessionInternal(ctx, sessID)
		if idxErr != nil {
			s.finishReindex("failed", idxErr.Error())
			return
		}
		if embErr != nil && lastEmbedErr == "" {
			lastEmbedErr = embErr.Error()
		}
		s.incrementReindex(false, true, chunkCnt, embCnt, "")
	}

	// Reload vector cache cleanly from SQLite so it reflects exact rebuilt state.
	if freshEntries, loadErr := s.loadAllVectorEntries(ctx); loadErr == nil {
		s.vecCache.LoadAll(freshEntries)
	} else {
		s.vecCache.LoadAll(allEntries)
	}

	s.finishReindex("completed", lastEmbedErr)
}

func firstEmbeddingModel(entries []vectorEntry) string {
	for _, e := range entries {
		if e.EmbeddingModel != "" {
			return e.EmbeddingModel
		}
	}
	return ""
}

func (s *Service) incrementReindex(isDoc, isSess bool, chunks, embedded int, embModel string) {
	s.reindexMu.Lock()
	if isDoc {
		s.reindexStatus.ProcessedDocs++
	}
	if isSess {
		s.reindexStatus.ProcessedSessions++
	}
	s.reindexStatus.TotalChunks += chunks
	s.reindexStatus.EmbeddedChunks += embedded
	if embModel != "" && s.reindexStatus.EmbeddingModel == "" {
		s.reindexStatus.EmbeddingModel = embModel
	}
	s.reindexMu.Unlock()
}

func (s *Service) finishReindex(status, lastErr string) {
	s.reindexMu.Lock()
	s.reindexStatus.Running = false
	s.reindexStatus.Status = status
	s.reindexStatus.FinishedAt = store.NowUTC()
	if lastErr != "" {
		s.reindexStatus.LastError = lastErr
	}
	st := s.reindexStatus
	s.reindexMu.Unlock()

	s.publishEvent("kb.reindexed", st)
}

// ==================== Multi-Turn Q&A Threads & SSE Streaming Ask ====================

func (s *Service) handleListThreads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	threads, err := s.listQAThreads(r.Context(), strings.TrimSpace(q.Get("project_id")), contracts.ParseIntQuery(r, "limit", 50))
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"threads": threads,
	})
}

func (s *Service) handleGetThreadMessages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	thread, err := s.getQAThreadByID(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	msgs, err := s.listQAMessages(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"thread":   thread,
		"messages": msgs,
	})
}

func (s *Service) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.deleteQAThread(r.Context(), id); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (s *Service) handleAsk(w http.ResponseWriter, r *http.Request) {
	var req model.KBAskRequest
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	query := strings.TrimSpace(req.Query)
	if query == "" {
		contracts.WriteStoreError(w, fmt.Errorf("%w: query is required", store.ErrInvalidArgument))
		return
	}

	// Verify QA LLM slot is configured BEFORE upgrading response to text/event-stream.
	if s.llm == nil || !s.llm.HasSlot(r.Context(), model.LLMSlotQA) {
		contracts.WriteStoreError(w, contracts.ErrLLMNotConfigured)
		return
	}

	scope := strings.TrimSpace(req.Scope)
	if scope != "" && !model.IsValidKBAskScope(scope) {
		contracts.WriteStoreError(w, fmt.Errorf("%w: invalid scope %q", store.ErrInvalidArgument, scope))
		return
	}

	topK := req.TopK
	if topK <= 0 {
		topK = 8
	}
	if topK > 20 {
		topK = 20
	}

	projectID := strings.TrimSpace(req.ProjectID)
	if projectID != "" {
		if _, err := s.store.GetProjectByID(r.Context(), projectID); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}
	tags := normalizeTags(req.Tags)

	// Resolve existing thread or create a new one.
	now := store.NowUTC()
	var thread *model.KBQAThread
	var err error
	threadID := strings.TrimSpace(req.ThreadID)
	if threadID != "" {
		thread, err = s.getQAThreadByID(r.Context(), threadID)
		if err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
		if scope == "" && thread.Scope != "" {
			scope = thread.Scope
		}
	}
	if scope == "" {
		scope = model.KBAskScopeAll
	}
	if thread == nil {
		thread = &model.KBQAThread{
			ID:        s.store.NewULID(),
			Title:     store.BuildSnippet(query, "", 60),
			ProjectID: projectID,
			Scope:     scope,
			Tags:      tags,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := s.createQAThread(r.Context(), thread); err != nil {
			contracts.WriteStoreError(w, err)
			return
		}
	}

	// Load recent 6 historical turns BEFORE persisting the new user turn.
	history, err := s.listRecentQAMessages(r.Context(), thread.ID, qaHistoryLimit)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	// Persist user message immediately.
	userMsg := &model.KBQAMessage{
		ID:        s.store.NewULID(),
		ThreadID:  thread.ID,
		Role:      "user",
		ContentMD: query,
		Citations: []model.KBCitation{},
		CreatedAt: store.NowUTC(),
	}
	if err := s.insertQAMessage(r.Context(), userMsg); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	_ = s.touchQAThread(r.Context(), thread.ID, userMsg.CreatedAt)

	// Retrieve top-K hybrid citations.
	citations, err := s.retrieve(r.Context(), retrieveOptions{
		Query:     query,
		Scope:     scope,
		ProjectID: projectID,
		Tags:      tags,
		TopK:      topK,
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	if citations == nil {
		citations = []model.KBCitation{}
	}

	// Build multi-turn RAG prompt with numbered [1]..[K] citations.
	chatMessages := make([]contracts.ChatMessage, 0, len(history)+1)
	for _, h := range history {
		if h.Role == "user" || h.Role == "assistant" {
			chatMessages = append(chatMessages, contracts.ChatMessage{
				Role:    h.Role,
				Content: h.ContentMD,
			})
		}
	}
	chatMessages = append(chatMessages, contracts.ChatMessage{
		Role:    "user",
		Content: buildRAGUserPrompt(query, citations),
	})

	// Upgrade HTTP response to Server-Sent Events stream.
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Frame 1: meta
	writeSSEFrame(w, flusher, "meta", map[string]any{
		"thread_id":       thread.ID,
		"user_message_id": userMsg.ID,
	})

	// Frame 2: citations
	writeSSEFrame(w, flusher, "citations", map[string]any{
		"citations": citations,
	})

	// Frame 3: streaming delta tokens from QA slot
	var answerBuf strings.Builder
	streamedAny := false
	chatResp, streamErr := s.llm.ChatStream(r.Context(), model.LLMSlotQA, contracts.ChatRequest{
		SystemPrompt: ragQASystemPrompt,
		Messages:     chatMessages,
		Temperature:  0.2,
		MaxTokens:    2048,
		Operation:    "qa",
	}, func(delta string) error {
		if delta == "" {
			return nil
		}
		streamedAny = true
		answerBuf.WriteString(delta)
		writeSSEFrame(w, flusher, "delta", map[string]any{
			"delta": delta,
		})
		return nil
	})

	if streamErr != nil {
		writeSSEFrame(w, flusher, "error", map[string]any{
			"code":    "UPSTREAM_ERROR",
			"message": streamErr.Error(),
		})
		return
	}

	finalAnswer := answerBuf.String()
	if !streamedAny && chatResp != nil && chatResp.Content != "" {
		finalAnswer = chatResp.Content
		writeSSEFrame(w, flusher, "delta", map[string]any{
			"delta": finalAnswer,
		})
	} else if finalAnswer == "" && chatResp != nil {
		finalAnswer = chatResp.Content
	}

	modelID := ""
	promptTokens := 0
	completionTokens := 0
	if chatResp != nil {
		modelID = chatResp.ModelID
		promptTokens = chatResp.PromptTokens
		completionTokens = chatResp.CompletionTokens
	}

	// Persist assistant response with citations and token accounting.
	assistantMsg := &model.KBQAMessage{
		ID:               s.store.NewULID(),
		ThreadID:         thread.ID,
		Role:             "assistant",
		ContentMD:        finalAnswer,
		Citations:        citations,
		ModelID:          modelID,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		CreatedAt:        store.NowUTC(),
	}
	// Use background context for final persistence so transient client disconnect after LLM finishes doesn't lose the message.
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.insertQAMessage(persistCtx, assistantMsg); err != nil {
		writeSSEFrame(w, flusher, "error", map[string]any{
			"code":    "INTERNAL_ERROR",
			"message": err.Error(),
		})
		return
	}
	_ = s.touchQAThread(persistCtx, thread.ID, assistantMsg.CreatedAt)

	// Frame 4: done
	writeSSEFrame(w, flusher, "done", map[string]any{
		"thread_id":            thread.ID,
		"assistant_message_id": assistantMsg.ID,
		"model_id":             modelID,
		"prompt_tokens":        promptTokens,
		"completion_tokens":    completionTokens,
	})
}

const ragQASystemPrompt = `你是 AgentPulse 个人开发知识库与历史对话问答助手。
请严格基于提供的编号参考片段 [1]、[2]... 回答用户问题：
1. 在引用对应事实、代码或结论时，在句末标注对应的引用编号（例如 [1]、[2]）。
2. 回答应使用清晰的 Markdown 格式，包含必要的代码、路径或操作步骤。
3. 若参考片段中不包含足以回答问题的信息，请如实说明知识库中未检索到直接依据，切勿凭空编造。`

func buildRAGUserPrompt(query string, citations []model.KBCitation) string {
	var sb strings.Builder
	if len(citations) == 0 {
		sb.WriteString("【检索结果】知识库与历史会话中未命中直接相关片段。\n\n")
	} else {
		sb.WriteString("【参考片段】\n")
		for _, c := range citations {
			header := fmt.Sprintf("[%d] %s (source=%s", c.Index, c.Title, c.SourceType)
			if c.HeadingPath != "" {
				header += ", path=" + c.HeadingPath
			}
			if c.AgentType != "" {
				header += ", agent=" + c.AgentType
			}
			if c.DeviceID != "" {
				header += ", device=" + c.DeviceID
			}
			if c.MessageSeq > 0 {
				header += fmt.Sprintf(", turn=#%d", c.MessageSeq)
			}
			header += ")"
			sb.WriteString(header)
			sb.WriteByte('\n')
			sb.WriteString(c.ContentText)
			sb.WriteString("\n\n")
		}
	}
	sb.WriteString("【用户问题】\n")
	sb.WriteString(query)
	return sb.String()
}

func writeSSEFrame(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
	data := bytes.TrimRight(buf.Bytes(), "\n")
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	if flusher != nil {
		flusher.Flush()
	}
}
