package contracts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

const MaxJSONBodyBytes = 32 * 1024 * 1024 // 32 MiB

var (
	ErrLLMNotConfigured = errors.New("llm model slot not configured")
	ErrUpstreamLLM      = errors.New("upstream llm provider error")
)

// ChatMessage represents a single turn passed to a BYOK LLM provider.
type ChatMessage struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

// ChatRequest configures a chat/completion call routed through an LLM slot.
type ChatRequest struct {
	SystemPrompt string
	Messages     []ChatMessage
	Temperature  float64
	MaxTokens    int
	Operation    string // qa | distill | fallback_summary | test
}

// ChatResponse captures the final completion text, resolved model, and token accounting.
type ChatResponse struct {
	Content          string
	ModelID          string
	ProviderID       string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// RouteModule is implemented by domain subsystems that register HTTP handlers onto the server mux.
type RouteModule interface {
	RegisterRoutes(mux *http.ServeMux, mw *auth.Middleware)
}

// LLMGateway decouples Knowledge Base RAG & fallback summarizers from concrete BYOK LLM provider implementations.
type LLMGateway interface {
	RouteModule
	HasSlot(ctx context.Context, slot string) bool
	ResolveSlotModel(ctx context.Context, slot string) (providerID string, modelID string, err error)
	Chat(ctx context.Context, slot string, req ChatRequest) (*ChatResponse, error)
	ChatStream(ctx context.Context, slot string, req ChatRequest, onDelta func(delta string) error) (*ChatResponse, error)
	Embed(ctx context.Context, texts []string) (vectors [][]float32, modelID string, err error)
	RunFallbackSummaryPass(ctx context.Context) (generated int, err error)
}

// KBEngine decouples session ingestion and global search from concrete Knowledge Base internals.
type KBEngine interface {
	RouteModule
	IndexSession(ctx context.Context, sessionID string) error
	SearchChunks(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error)
}

// WebhookDispatcher decouples notification creation from multi-channel outbound webhook delivery.
type WebhookDispatcher interface {
	RouteModule
	NotifyEvent(ctx context.Context, ev model.NotificationEvent)
}

// WriteJSON serializes payload as UTF-8 JSON without HTML escaping.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

// WriteError writes a standard model.ErrorEnvelope JSON response.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	WriteJSON(w, status, model.ErrorEnvelope{
		Error: model.ErrorDetail{
			Code:    code,
			Message: msg,
		},
	})
}

// WriteStoreError maps domain/store/contract sentinel errors to standard HTTP status codes and error envelopes.
func WriteStoreError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var conflictErr *store.ConflictError
	if errors.As(err, &conflictErr) {
		WriteError(w, http.StatusConflict, "VERSION_CONFLICT", conflictErr.Error())
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, store.ErrConflict):
		WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, store.ErrAlreadyInitialized):
		WriteError(w, http.StatusConflict, "ALREADY_INITIALIZED", err.Error())
	case errors.Is(err, store.ErrInvalidArgument):
		WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
	case errors.Is(err, ErrLLMNotConfigured):
		WriteError(w, http.StatusBadRequest, "LLM_NOT_CONFIGURED", err.Error())
	case errors.Is(err, ErrUpstreamLLM):
		WriteError(w, http.StatusBadGateway, "UPSTREAM_ERROR", err.Error())
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
}

// DecodeJSON safely decodes a size-bounded JSON request body into dst.
func DecodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return fmt.Errorf("%w: empty request body", store.ErrInvalidArgument)
	}
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, MaxJSONBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: empty JSON body", store.ErrInvalidArgument)
		}
		return fmt.Errorf("%w: invalid JSON: %v", store.ErrInvalidArgument, err)
	}
	return nil
}

// ParseIntQuery parses an optional integer query parameter with a fallback default.
func ParseIntQuery(r *http.Request, key string, def int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}
