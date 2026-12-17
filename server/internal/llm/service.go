package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

const (
	defaultChatTimeout   = 120 * time.Second
	defaultStreamTimeout = 5 * time.Minute
	defaultTestTimeout   = 15 * time.Second
)

// Service implements contracts.LLMGateway for the Phase 3 BYOK Multi-Model Provider Hub.
type Service struct {
	store      *store.Store
	box        *auth.SecretBox
	broker     *sse.Broker
	httpClient *http.Client
}

var _ contracts.LLMGateway = (*Service)(nil)

func NewService(st *store.Store, box *auth.SecretBox, broker *sse.Broker) *Service {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 120 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
	return &Service{
		store:      st,
		box:        box,
		broker:     broker,
		httpClient: &http.Client{Transport: transport},
	}
}

// RegisterRoutes mounts the Phase 3 BYOK LLM Hub Admin endpoints onto mux.
func (s *Service) RegisterRoutes(mux *http.ServeMux, mw *auth.Middleware) {
	mux.HandleFunc("GET /api/v1/llm/providers", mw.RequireAdmin(s.handleListProviders))
	mux.HandleFunc("POST /api/v1/llm/providers", mw.RequireAdmin(s.handleCreateProvider))
	mux.HandleFunc("PATCH /api/v1/llm/providers/{id}", mw.RequireAdmin(s.handleUpdateProvider))
	mux.HandleFunc("DELETE /api/v1/llm/providers/{id}", mw.RequireAdmin(s.handleDeleteProvider))
	mux.HandleFunc("POST /api/v1/llm/providers/{id}/test", mw.RequireAdmin(s.handleTestProvider))
	mux.HandleFunc("GET /api/v1/llm/slots", mw.RequireAdmin(s.handleGetSlots))
	mux.HandleFunc("PUT /api/v1/llm/slots", mw.RequireAdmin(s.handleUpdateSlots))
	mux.HandleFunc("GET /api/v1/llm/usage", mw.RequireAdmin(s.handleGetUsage))
}

// ==================== contracts.LLMGateway Implementation ====================

func (s *Service) HasSlot(ctx context.Context, slot string) bool {
	if s.store == nil {
		return false
	}
	_, _, err := s.ResolveSlotModel(ctx, slot)
	return err == nil
}

func (s *Service) ResolveSlotModel(ctx context.Context, slot string) (string, string, error) {
	if s.store == nil {
		return "", "", contracts.ErrLLMNotConfigured
	}
	rec, modelID, _, err := s.resolveSlotBinding(ctx, slot)
	if err != nil {
		return "", "", err
	}
	return rec.Provider.ID, modelID, nil
}

func (s *Service) Chat(ctx context.Context, slot string, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	if s.store == nil {
		return nil, contracts.ErrLLMNotConfigured
	}
	rec, modelID, _, err := s.resolveSlotBinding(ctx, slot)
	if err != nil {
		return nil, err
	}
	apiKey, err := s.decryptProviderKey(rec)
	if err != nil {
		return nil, fmt.Errorf("decrypt provider api key: %w", err)
	}

	callCtx, cancel := ensureTimeout(ctx, defaultChatTimeout)
	defer cancel()

	op := strings.TrimSpace(req.Operation)
	if op == "" {
		op = "chat"
	}

	start := time.Now()
	resp, callErr := s.callProviderChat(callCtx, providerCallConfig{
		Provider: rec.Provider,
		APIKey:   apiKey,
		ModelID:  modelID,
	}, req)
	elapsedMs := time.Since(start).Milliseconds()

	if callErr != nil {
		s.recordUsage(ctx, usageLogInput{
			ProviderID:   rec.Provider.ID,
			ProviderName: rec.Provider.Name,
			Slot:         slot,
			ModelID:      modelID,
			Operation:    op,
			PromptTokens: estimatePromptTokens(req),
			DurationMs:   elapsedMs,
			Status:       "error",
			ErrorMsg:     callErr.Error(),
		})
		return nil, callErr
	}

	s.recordUsage(ctx, usageLogInput{
		ProviderID:       rec.Provider.ID,
		ProviderName:     rec.Provider.Name,
		Slot:             slot,
		ModelID:          resp.ModelID,
		Operation:        op,
		PromptTokens:     resp.PromptTokens,
		CompletionTokens: resp.CompletionTokens,
		TotalTokens:      resp.TotalTokens,
		DurationMs:       elapsedMs,
		Status:           "ok",
	})
	return resp, nil
}

func (s *Service) ChatStream(ctx context.Context, slot string, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	if s.store == nil {
		return nil, contracts.ErrLLMNotConfigured
	}
	rec, modelID, _, err := s.resolveSlotBinding(ctx, slot)
	if err != nil {
		return nil, err
	}
	apiKey, err := s.decryptProviderKey(rec)
	if err != nil {
		return nil, fmt.Errorf("decrypt provider api key: %w", err)
	}

	callCtx, cancel := ensureTimeout(ctx, defaultStreamTimeout)
	defer cancel()

	op := strings.TrimSpace(req.Operation)
	if op == "" {
		op = "stream"
	}

	start := time.Now()
	resp, callErr := s.callProviderChatStream(callCtx, providerCallConfig{
		Provider: rec.Provider,
		APIKey:   apiKey,
		ModelID:  modelID,
	}, req, onDelta)
	elapsedMs := time.Since(start).Milliseconds()

	if callErr != nil {
		promptTok := estimatePromptTokens(req)
		compTok := 0
		if resp != nil {
			promptTok = resp.PromptTokens
			compTok = resp.CompletionTokens
		}
		s.recordUsage(ctx, usageLogInput{
			ProviderID:       rec.Provider.ID,
			ProviderName:     rec.Provider.Name,
			Slot:             slot,
			ModelID:          modelID,
			Operation:        op,
			PromptTokens:     promptTok,
			CompletionTokens: compTok,
			DurationMs:       elapsedMs,
			Status:           "error",
			ErrorMsg:         callErr.Error(),
		})
		return resp, callErr
	}

	s.recordUsage(ctx, usageLogInput{
		ProviderID:       rec.Provider.ID,
		ProviderName:     rec.Provider.Name,
		Slot:             slot,
		ModelID:          resp.ModelID,
		Operation:        op,
		PromptTokens:     resp.PromptTokens,
		CompletionTokens: resp.CompletionTokens,
		TotalTokens:      resp.TotalTokens,
		DurationMs:       elapsedMs,
		Status:           "ok",
	})
	return resp, nil
}

func (s *Service) Embed(ctx context.Context, texts []string) ([][]float32, string, error) {
	if s.store == nil {
		return nil, "", contracts.ErrLLMNotConfigured
	}
	rec, modelID, dims, err := s.resolveSlotBinding(ctx, model.LLMSlotEmbedding)
	if err != nil {
		return nil, "", err
	}
	if len(texts) == 0 {
		return [][]float32{}, modelID, nil
	}
	apiKey, err := s.decryptProviderKey(rec)
	if err != nil {
		return nil, "", fmt.Errorf("decrypt provider api key: %w", err)
	}

	callCtx, cancel := ensureTimeout(ctx, defaultChatTimeout)
	defer cancel()

	start := time.Now()
	res, callErr := s.callProviderEmbed(callCtx, providerCallConfig{
		Provider: rec.Provider,
		APIKey:   apiKey,
		ModelID:  modelID,
	}, texts)
	elapsedMs := time.Since(start).Milliseconds()

	if callErr != nil {
		promptEst := 0
		for _, t := range texts {
			promptEst += estimateTokens(t)
		}
		s.recordUsage(ctx, usageLogInput{
			ProviderID:   rec.Provider.ID,
			ProviderName: rec.Provider.Name,
			Slot:         model.LLMSlotEmbedding,
			ModelID:      modelID,
			Operation:    "embed",
			PromptTokens: promptEst,
			DurationMs:   elapsedMs,
			Status:       "error",
			ErrorMsg:     callErr.Error(),
		})
		return nil, "", callErr
	}

	if len(res.Vectors) > 0 && len(res.Vectors[0]) > 0 && dims != len(res.Vectors[0]) {
		s.updateEmbeddingDimensions(ctx, len(res.Vectors[0]))
	}

	s.recordUsage(ctx, usageLogInput{
		ProviderID:   rec.Provider.ID,
		ProviderName: rec.Provider.Name,
		Slot:         model.LLMSlotEmbedding,
		ModelID:      res.ModelID,
		Operation:    "embed",
		PromptTokens: res.PromptTokens,
		TotalTokens:  res.PromptTokens,
		DurationMs:   elapsedMs,
		Status:       "ok",
	})
	return res.Vectors, res.ModelID, nil
}

// ==================== HTTP Handlers ====================

func (s *Service) handleListProviders(w http.ResponseWriter, r *http.Request) {
	providers, err := s.listProviders(r.Context())
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"providers": providers,
	})
}

func (s *Service) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string            `json:"name"`
		Protocol      string            `json:"protocol"`
		BaseURL       string            `json:"base_url"`
		APIKey        string            `json:"api_key"`
		DefaultModel  string            `json:"default_model"`
		CustomHeaders map[string]string `json:"custom_headers"`
		Enabled       *bool             `json:"enabled"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	p, err := s.createProvider(r.Context(), createProviderInput{
		Name:          req.Name,
		Protocol:      req.Protocol,
		BaseURL:       req.BaseURL,
		APIKey:        req.APIKey,
		DefaultModel:  req.DefaultModel,
		CustomHeaders: req.CustomHeaders,
		Enabled:       req.Enabled,
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"provider": p,
	})
}

func (s *Service) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name          *string            `json:"name"`
		Protocol      *string            `json:"protocol"`
		BaseURL       *string            `json:"base_url"`
		APIKey        *string            `json:"api_key"`
		DefaultModel  *string            `json:"default_model"`
		CustomHeaders *map[string]string `json:"custom_headers"`
		Enabled       *bool              `json:"enabled"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	p, err := s.updateProvider(r.Context(), id, updateProviderInput{
		Name:          req.Name,
		Protocol:      req.Protocol,
		BaseURL:       req.BaseURL,
		APIKey:        req.APIKey,
		DefaultModel:  req.DefaultModel,
		CustomHeaders: req.CustomHeaders,
		Enabled:       req.Enabled,
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"provider": p,
	})
}

func (s *Service) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.deleteProvider(r.Context(), id); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (s *Service) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.getProviderRecord(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	var req struct {
		ModelID string `json:"model_id"`
		Mode    string `json:"mode"`
	}
	if err := decodeOptionalJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "chat"
	}
	if mode != "chat" && mode != "embedding" {
		contracts.WriteError(w, http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf("invalid test mode %q (expected chat or embedding)", mode))
		return
	}

	modelID := strings.TrimSpace(req.ModelID)
	if modelID == "" {
		modelID = rec.Provider.DefaultModel
	}
	if modelID == "" {
		contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
			OK:        false,
			LatencyMs: 0,
			ModelID:   "",
			Error:     "model_id is required (set default_model on provider or pass model_id in test body)",
		})
		return
	}

	apiKey, err := s.decryptProviderKey(rec)
	if err != nil {
		contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
			OK:        false,
			LatencyMs: 0,
			ModelID:   modelID,
			Error:     fmt.Sprintf("decrypt api key: %v", err),
		})
		return
	}

	testCtx, cancel := context.WithTimeout(r.Context(), defaultTestTimeout)
	defer cancel()

	cfg := providerCallConfig{
		Provider: rec.Provider,
		APIKey:   apiKey,
		ModelID:  modelID,
	}

	start := time.Now()
	if mode == "embedding" {
		probeText := "AgentPulse connectivity probe"
		res, callErr := s.callProviderEmbed(testCtx, cfg, []string{probeText})
		latencyMs := time.Since(start).Milliseconds()
		if callErr != nil {
			s.recordUsage(r.Context(), usageLogInput{
				ProviderID:   rec.Provider.ID,
				ProviderName: rec.Provider.Name,
				ModelID:      modelID,
				Operation:    "test",
				PromptTokens: estimateTokens(probeText),
				DurationMs:   latencyMs,
				Status:       "error",
				ErrorMsg:     callErr.Error(),
			})
			contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
				OK:        false,
				LatencyMs: latencyMs,
				ModelID:   modelID,
				Error:     callErr.Error(),
			})
			return
		}
		dims := 0
		if len(res.Vectors) > 0 {
			dims = len(res.Vectors[0])
		}
		s.recordUsage(r.Context(), usageLogInput{
			ProviderID:   rec.Provider.ID,
			ProviderName: rec.Provider.Name,
			ModelID:      res.ModelID,
			Operation:    "test",
			PromptTokens: res.PromptTokens,
			TotalTokens:  res.PromptTokens,
			DurationMs:   latencyMs,
			Status:       "ok",
		})
		contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
			OK:         true,
			LatencyMs:  latencyMs,
			ModelID:    res.ModelID,
			Dimensions: dims,
		})
		return
	}

	probeReq := contracts.ChatRequest{
		SystemPrompt: "You are a connectivity test assistant.",
		Messages: []contracts.ChatMessage{
			{Role: "user", Content: "Reply with OK."},
		},
		Temperature: 0,
		MaxTokens:   32,
		Operation:   "test",
	}
	resp, callErr := s.callProviderChat(testCtx, cfg, probeReq)
	latencyMs := time.Since(start).Milliseconds()
	if callErr != nil {
		s.recordUsage(r.Context(), usageLogInput{
			ProviderID:   rec.Provider.ID,
			ProviderName: rec.Provider.Name,
			ModelID:      modelID,
			Operation:    "test",
			PromptTokens: estimatePromptTokens(probeReq),
			DurationMs:   latencyMs,
			Status:       "error",
			ErrorMsg:     callErr.Error(),
		})
		contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
			OK:        false,
			LatencyMs: latencyMs,
			ModelID:   modelID,
			Error:     callErr.Error(),
		})
		return
	}

	s.recordUsage(r.Context(), usageLogInput{
		ProviderID:       rec.Provider.ID,
		ProviderName:     rec.Provider.Name,
		ModelID:          resp.ModelID,
		Operation:        "test",
		PromptTokens:     resp.PromptTokens,
		CompletionTokens: resp.CompletionTokens,
		TotalTokens:      resp.TotalTokens,
		DurationMs:       latencyMs,
		Status:           "ok",
	})
	contracts.WriteJSON(w, http.StatusOK, model.LLMProviderTestResponse{
		OK:        true,
		LatencyMs: latencyMs,
		ModelID:   resp.ModelID,
		Reply:     strings.TrimSpace(resp.Content),
	})
}

func (s *Service) handleGetSlots(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.getSlotsConfig(r.Context())
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, cfg)
}

func (s *Service) handleUpdateSlots(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slots []struct {
			Slot       string `json:"slot"`
			ProviderID string `json:"provider_id"`
			ModelID    string `json:"model_id"`
			Dimensions int    `json:"dimensions"`
		} `json:"slots"`
		FallbackSummaryEnabled      *bool `json:"fallback_summary_enabled"`
		FallbackSilenceThresholdSec *int  `json:"fallback_silence_threshold_sec"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	inputs := make([]slotBindingInput, 0, len(req.Slots))
	for _, sl := range req.Slots {
		inputs = append(inputs, slotBindingInput{
			Slot:       sl.Slot,
			ProviderID: sl.ProviderID,
			ModelID:    sl.ModelID,
			Dimensions: sl.Dimensions,
		})
	}
	cfg, err := s.updateSlotsConfig(r.Context(), inputs, req.FallbackSummaryEnabled, req.FallbackSilenceThresholdSec)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, cfg)
}

func (s *Service) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	days := contracts.ParseIntQuery(r, "days", 30)
	summary, err := s.getUsageSummary(r.Context(), days)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, summary)
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, contracts.MaxJSONBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("%w: invalid JSON: %v", store.ErrInvalidArgument, err)
	}
	return nil
}

func ensureTimeout(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, fallback)
}
