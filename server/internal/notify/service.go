package notify

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

const defaultWebhookTimeout = 10 * time.Second

// Service implements contracts.WebhookDispatcher for Phase 5 multi-channel Webhook notifications.
type Service struct {
	store      *store.Store
	box        *auth.SecretBox
	httpClient *http.Client
	nowFunc    func() time.Time
}

var _ contracts.WebhookDispatcher = (*Service)(nil)

func NewService(st *store.Store, box *auth.SecretBox) *Service {
	return &Service{
		store: st,
		box:   box,
		httpClient: &http.Client{
			Timeout: defaultWebhookTimeout,
		},
		nowFunc: time.Now,
	}
}

// RegisterRoutes mounts the Phase 5 Webhook management endpoints onto mux (Admin JWT).
func (s *Service) RegisterRoutes(mux *http.ServeMux, mw *auth.Middleware) {
	mux.HandleFunc("GET /api/v1/webhooks", mw.RequireAdmin(s.handleListWebhooks))
	mux.HandleFunc("POST /api/v1/webhooks", mw.RequireAdmin(s.handleCreateWebhook))
	mux.HandleFunc("PATCH /api/v1/webhooks/{id}", mw.RequireAdmin(s.handleUpdateWebhook))
	mux.HandleFunc("DELETE /api/v1/webhooks/{id}", mw.RequireAdmin(s.handleDeleteWebhook))
	mux.HandleFunc("POST /api/v1/webhooks/{id}/test", mw.RequireAdmin(s.handleTestWebhook))
}

// NotifyEvent dispatches a NotificationEvent to all enabled webhooks whose event filter matches ev.Kind.
func (s *Service) NotifyEvent(ctx context.Context, ev model.NotificationEvent) {
	if s.store == nil {
		return
	}
	records, err := s.listEnabledWebhooks(ctx)
	if err != nil || len(records) == 0 {
		return
	}

	for _, rec := range records {
		if !webhookMatchesEvent(rec.Endpoint, ev.Kind) {
			continue
		}
		secret, decErr := s.decryptWebhookSecret(&rec)
		if decErr != nil {
			s.recordDeliveryResult(rec.Endpoint.ID, 0, fmt.Sprintf("decrypt webhook secret: %v", decErr))
			continue
		}

		deliverCtx, cancel := ensureTimeout(ctx, defaultWebhookTimeout)
		statusCode, sendErr := s.deliverWebhook(deliverCtx, rec.Endpoint, secret, ev)
		cancel()

		errMsg := ""
		if sendErr != nil {
			errMsg = sendErr.Error()
		}
		s.recordDeliveryResult(rec.Endpoint.ID, statusCode, errMsg)
	}
}

func webhookMatchesEvent(ep model.WebhookEndpoint, kind string) bool {
	if len(ep.Events) == 0 {
		return true
	}
	return slices.Contains(ep.Events, kind)
}

// ==================== HTTP Handlers ====================

func (s *Service) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	list, err := s.listWebhooks(r.Context())
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"webhooks": list,
	})
}

func (s *Service) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string            `json:"name"`
		Kind        string            `json:"kind"`
		TargetURL   string            `json:"target_url"`
		Secret      string            `json:"secret"`
		ExtraConfig map[string]string `json:"extra_config"`
		Events      []string          `json:"events"`
		Enabled     *bool             `json:"enabled"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	ep, err := s.createWebhook(r.Context(), createWebhookInput{
		Name:        req.Name,
		Kind:        req.Kind,
		TargetURL:   req.TargetURL,
		Secret:      req.Secret,
		ExtraConfig: req.ExtraConfig,
		Events:      req.Events,
		Enabled:     req.Enabled,
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusCreated, map[string]any{
		"webhook": ep,
	})
}

func (s *Service) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name        *string            `json:"name"`
		Kind        *string            `json:"kind"`
		TargetURL   *string            `json:"target_url"`
		Secret      *string            `json:"secret"`
		ExtraConfig *map[string]string `json:"extra_config"`
		Events      *[]string          `json:"events"`
		Enabled     *bool              `json:"enabled"`
	}
	if err := contracts.DecodeJSON(r, &req); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	ep, err := s.updateWebhook(r.Context(), id, updateWebhookInput{
		Name:        req.Name,
		Kind:        req.Kind,
		TargetURL:   req.TargetURL,
		Secret:      req.Secret,
		ExtraConfig: req.ExtraConfig,
		Events:      req.Events,
		Enabled:     req.Enabled,
	})
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"webhook": ep,
	})
}

func (s *Service) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.deleteWebhook(r.Context(), id); err != nil {
		contracts.WriteStoreError(w, err)
		return
	}
	contracts.WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (s *Service) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.getWebhookRecord(r.Context(), id)
	if err != nil {
		contracts.WriteStoreError(w, err)
		return
	}

	secret, decErr := s.decryptWebhookSecret(rec)
	if decErr != nil {
		errMsg := fmt.Sprintf("decrypt webhook secret: %v", decErr)
		s.recordDeliveryResult(rec.Endpoint.ID, 0, errMsg)
		contracts.WriteJSON(w, http.StatusOK, model.WebhookTestResponse{
			OK:         false,
			StatusCode: 0,
			Error:      errMsg,
		})
		return
	}

	testEv := model.NotificationEvent{
		ID:         s.store.NewULID(),
		Kind:       model.EventHandoffCreated,
		Severity:   "info",
		Title:      "AgentPulse Webhook Test",
		Body:       fmt.Sprintf("Connectivity test notification for webhook %q (%s).", rec.Endpoint.Name, rec.Endpoint.Kind),
		EntityType: "webhook",
		EntityID:   rec.Endpoint.ID,
		CreatedAt:  store.NowUTC(),
	}

	testCtx, cancel := ensureTimeout(r.Context(), defaultWebhookTimeout)
	defer cancel()

	statusCode, sendErr := s.deliverWebhook(testCtx, rec.Endpoint, secret, testEv)
	if sendErr != nil {
		s.recordDeliveryResult(rec.Endpoint.ID, statusCode, sendErr.Error())
		contracts.WriteJSON(w, http.StatusOK, model.WebhookTestResponse{
			OK:         false,
			StatusCode: statusCode,
			Error:      sendErr.Error(),
		})
		return
	}

	s.recordDeliveryResult(rec.Endpoint.ID, statusCode, "")
	contracts.WriteJSON(w, http.StatusOK, model.WebhookTestResponse{
		OK:         true,
		StatusCode: statusCode,
	})
}

func ensureTimeout(ctx context.Context, fallback time.Duration) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, fallback)
}
