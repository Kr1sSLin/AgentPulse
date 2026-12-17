package kb

import (
	"encoding/binary"
	"math"
	"sort"
	"sync"

	"github.com/agentpulse/server/internal/model"
)

// EncodeVector serializes a float32 slice into Little-Endian raw bytes (4 * dim bytes).
func EncodeVector(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	out := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

// DecodeVector deserializes Little-Endian bytes into a float32 slice.
func DecodeVector(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
	}
	return out
}

// VectorNorm computes the L2 norm of a float32 vector.
func VectorNorm(vec []float32) float64 {
	var sum float64
	for _, v := range vec {
		fv := float64(v)
		sum += fv * fv
	}
	return math.Sqrt(sum)
}

// CosineSimilarity computes exact cosine similarity using precomputed L2 norms.
func CosineSimilarity(a []float32, normA float64, b []float32, normB float64) float64 {
	if len(a) == 0 || len(a) != len(b) || normA == 0 || normB == 0 {
		return 0
	}
	var dot float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot / (normA * normB)
}

type vectorEntry struct {
	ChunkID        string
	OwnerType      string
	OwnerID        string
	ProjectID      string
	EmbeddingModel string
	Vec            []float32
	Norm           float64
}

type vectorFilter struct {
	Scope         string
	ProjectID     string
	AllowedDocIDs map[string]struct{} // non-nil when tag filter is active
}

type vectorMatch struct {
	ChunkID string
	Score   float64
}

// vectorCache maintains an in-memory concurrency-safe index of chunk embeddings with precomputed L2 norms.
type vectorCache struct {
	mu            sync.RWMutex
	loaded        bool
	touchedOwners map[string]struct{}
	entries       map[string]vectorEntry       // chunk_id -> entry
	byOwner       map[string]map[string]struct{} // "owner_type:owner_id" -> set of chunk_ids
}

func newVectorCache() *vectorCache {
	return &vectorCache{
		touchedOwners: make(map[string]struct{}),
		entries:       make(map[string]vectorEntry),
		byOwner:       make(map[string]map[string]struct{}),
	}
}

func ownerCacheKey(ownerType, ownerID string) string {
	return ownerType + ":" + ownerID
}

func (c *vectorCache) IsLoaded() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loaded
}

// LoadInitial populates the cache from SQLite on first search without clobbering concurrent writes.
func (c *vectorCache) LoadInitial(items []vectorEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded {
		return
	}
	for _, it := range items {
		if len(it.Vec) == 0 {
			continue
		}
		ok := ownerCacheKey(it.OwnerType, it.OwnerID)
		if _, touched := c.touchedOwners[ok]; touched {
			continue
		}
		if it.Norm == 0 {
			it.Norm = VectorNorm(it.Vec)
		}
		if it.Norm == 0 {
			continue
		}
		c.entries[it.ChunkID] = it
		set := c.byOwner[ok]
		if set == nil {
			set = make(map[string]struct{})
			c.byOwner[ok] = set
		}
		set[it.ChunkID] = struct{}{}
	}
	c.loaded = true
	c.touchedOwners = nil
}

// LoadAll replaces the entire cache from a full SQLite snapshot and marks it loaded.
func (c *vectorCache) LoadAll(items []vectorEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]vectorEntry, len(items))
	c.byOwner = make(map[string]map[string]struct{})
	for _, it := range items {
		if len(it.Vec) == 0 {
			continue
		}
		if it.Norm == 0 {
			it.Norm = VectorNorm(it.Vec)
		}
		if it.Norm == 0 {
			continue
		}
		c.entries[it.ChunkID] = it
		ok := ownerCacheKey(it.OwnerType, it.OwnerID)
		set := c.byOwner[ok]
		if set == nil {
			set = make(map[string]struct{})
			c.byOwner[ok] = set
		}
		set[it.ChunkID] = struct{}{}
	}
	c.loaded = true
	c.touchedOwners = nil
}

// SetOwnerChunks atomically replaces cached vectors belonging to (ownerType, ownerID).
func (c *vectorCache) SetOwnerChunks(ownerType, ownerID string, items []vectorEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := ownerCacheKey(ownerType, ownerID)
	if !c.loaded && c.touchedOwners != nil {
		c.touchedOwners[ok] = struct{}{}
	}
	if prev, exists := c.byOwner[ok]; exists {
		for cid := range prev {
			delete(c.entries, cid)
		}
		delete(c.byOwner, ok)
	}
	if len(items) == 0 {
		return
	}
	set := make(map[string]struct{}, len(items))
	for _, it := range items {
		if len(it.Vec) == 0 {
			continue
		}
		if it.Norm == 0 {
			it.Norm = VectorNorm(it.Vec)
		}
		if it.Norm == 0 {
			continue
		}
		c.entries[it.ChunkID] = it
		set[it.ChunkID] = struct{}{}
	}
	if len(set) > 0 {
		c.byOwner[ok] = set
	}
}

// DeleteOwner removes all cached vectors belonging to (ownerType, ownerID).
func (c *vectorCache) DeleteOwner(ownerType, ownerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ok := ownerCacheKey(ownerType, ownerID)
	if !c.loaded && c.touchedOwners != nil {
		c.touchedOwners[ok] = struct{}{}
	}
	if prev, exists := c.byOwner[ok]; exists {
		for cid := range prev {
			delete(c.entries, cid)
		}
		delete(c.byOwner, ok)
	}
}

// Count returns the number of vectors currently cached in memory.
func (c *vectorCache) Count() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

// SearchTopK scans matching vectors in memory and returns the top-K chunks by cosine similarity.
func (c *vectorCache) SearchTopK(queryVec []float32, modelID string, filter vectorFilter, topK int) []vectorMatch {
	if len(queryVec) == 0 || topK <= 0 {
		return nil
	}
	qNorm := VectorNorm(queryVec)
	if qNorm == 0 {
		return nil
	}

	c.mu.RLock()
	matches := make([]vectorMatch, 0, min(len(c.entries), topK*2))
	for _, e := range c.entries {
		if modelID != "" && e.EmbeddingModel != modelID {
			continue
		}
		if len(e.Vec) != len(queryVec) {
			continue
		}
		if !matchesVectorFilter(e, filter) {
			continue
		}
		sim := CosineSimilarity(queryVec, qNorm, e.Vec, e.Norm)
		if sim <= 0 {
			continue
		}
		matches = append(matches, vectorMatch{
			ChunkID: e.ChunkID,
			Score:   sim,
		})
	}
	c.mu.RUnlock()

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].ChunkID < matches[j].ChunkID
	})
	if len(matches) > topK {
		matches = matches[:topK]
	}
	return matches
}

func matchesVectorFilter(e vectorEntry, f vectorFilter) bool {
	switch f.Scope {
	case model.KBAskScopeKBOnly:
		if e.OwnerType != model.KBOwnerDoc {
			return false
		}
	case model.KBAskScopeSessionsOnly:
		if e.OwnerType != model.KBOwnerSession {
			return false
		}
	}
	if f.ProjectID != "" && e.ProjectID != f.ProjectID {
		return false
	}
	if f.AllowedDocIDs != nil {
		if e.OwnerType != model.KBOwnerDoc {
			return false
		}
		if _, ok := f.AllowedDocIDs[e.OwnerID]; !ok {
			return false
		}
	}
	return true
}

// rrfScore computes Reciprocal Rank Fusion contribution for a 1-based rank.
func rrfScore(rank int) float64 {
	const k = 60.0
	return 1.0 / (k + float64(rank))
}
