package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/kb"
	"github.com/agentpulse/server/internal/llm"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/notify"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
	"github.com/agentpulse/server/internal/webdist"
)

const maxJSONBodyBytes = 32 * 1024 * 1024 // 32 MiB (accommodates sync batches with raw zstd chunks)

// ServerOption configures optional dependencies on Server.
type ServerOption func(*serverConfig)

type serverConfig struct {
	masterKey []byte
}

// WithMasterKey supplies an explicit 32-byte master key for AES-256-GCM secret encryption.
func WithMasterKey(key []byte) ServerOption {
	return func(c *serverConfig) {
		c.masterKey = key
	}
}

// Server wires all REST, SSE, Knowledge Base, LLM Hub, Webhook, and embedded Web SPA endpoints for AgentPulse.
type Server struct {
	store  *store.Store
	auth   *auth.Manager
	mw     *auth.Middleware
	broker *sse.Broker
	box    *auth.SecretBox
	llm    contracts.LLMGateway
	kb     contracts.KBEngine
	notify contracts.WebhookDispatcher
	mux    *http.ServeMux
}

func NewServer(st *store.Store, authMgr *auth.Manager, broker *sse.Broker, opts ...ServerOption) *Server {
	if broker == nil {
		broker = sse.NewBroker()
	}
	var cfg serverConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	masterKey := cfg.masterKey
	if len(masterKey) == 0 && st != nil {
		masterKey, _ = auth.LoadOrCreateKey(filepath.Join(st.DataDir(), "master.key"), "")
	}
	box := auth.NewSecretBox(masterKey)

	llmSvc := llm.NewService(st, box, broker)
	notifySvc := notify.NewService(st, box)
	kbSvc := kb.NewService(st, llmSvc, broker)

	s := &Server{
		store:  st,
		auth:   authMgr,
		mw:     auth.NewMiddleware(authMgr, st),
		broker: broker,
		box:    box,
		llm:    llmSvc,
		kb:     kbSvc,
		notify: notifySvc,
		mux:    http.NewServeMux(),
	}

	if st != nil {
		st.SetNotificationHook(func(ev model.NotificationEvent) {
			broker.Publish("notification.created", ev)
			go notifySvc.NotifyEvent(context.Background(), ev)
		})
		st.SetSessionIngestHook(func(sessionID string) {
			_ = kbSvc.IndexSession(context.Background(), sessionID)
		})
		st.SetKBSearchHook(func(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error) {
			return kbSvc.SearchChunks(ctx, query, projectID, limit)
		})
	}

	s.registerRoutes()
	return s
}

// LLM returns the configured LLMGateway (used by background workers such as fallback session summarization).
func (s *Server) LLM() contracts.LLMGateway {
	return s.llm
}

func (s *Server) Handler() http.Handler {
	return corsMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	// Health
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Auth (public)
	s.mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/v1/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/v1/auth/refresh", s.handleAuthRefresh)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleAuthLogout)

	// Devices (Admin JWT only)
	s.mux.HandleFunc("GET /api/v1/devices", s.mw.RequireAdmin(s.handleListDevices))
	s.mux.HandleFunc("POST /api/v1/devices", s.mw.RequireAdmin(s.handleCreateDevice))
	s.mux.HandleFunc("DELETE /api/v1/devices/{id}", s.mw.RequireAdmin(s.handleDeleteDevice))
	s.mux.HandleFunc("POST /api/v1/devices/{id}/revoke", s.mw.RequireAdmin(s.handleRevokeDevice))

	// Projects & Bindings
	s.mux.HandleFunc("GET /api/v1/projects", s.mw.RequireAdminOrDevice(s.handleListProjects))
	s.mux.HandleFunc("POST /api/v1/projects", s.mw.RequireAdminOrDevice(s.handleCreateProject))
	s.mux.HandleFunc("PATCH /api/v1/projects/{id}", s.mw.RequireAdmin(s.handleUpdateProject))
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}", s.mw.RequireAdmin(s.handleDeleteProject))
	s.mux.HandleFunc("GET /api/v1/projects/{id}/bindings", s.mw.RequireAdmin(s.handleListProjectBindings))
	s.mux.HandleFunc("POST /api/v1/projects/{id}/bindings", s.mw.RequireAdmin(s.handleCreateProjectBinding))
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}/bindings/{bindingId}", s.mw.RequireAdmin(s.handleDeleteProjectBinding))

	// Milestones
	s.mux.HandleFunc("GET /api/v1/milestones", s.mw.RequireAdminOrDevice(s.handleListMilestones))
	s.mux.HandleFunc("POST /api/v1/milestones", s.mw.RequireAdmin(s.handleCreateMilestone))
	s.mux.HandleFunc("PATCH /api/v1/milestones/{id}", s.mw.RequireAdmin(s.handleUpdateMilestone))
	s.mux.HandleFunc("DELETE /api/v1/milestones/{id}", s.mw.RequireAdmin(s.handleDeleteMilestone))

	// Tasks
	s.mux.HandleFunc("GET /api/v1/tasks", s.mw.RequireAdminOrDevice(s.handleListTasks))
	s.mux.HandleFunc("POST /api/v1/tasks", s.mw.RequireAdminOrDevice(s.handleCreateTask))
	s.mux.HandleFunc("PATCH /api/v1/tasks/{id}", s.mw.RequireAdminOrDevice(s.handleUpdateTask))
	s.mux.HandleFunc("DELETE /api/v1/tasks/{id}", s.mw.RequireAdmin(s.handleDeleteTask))

	// Handoffs
	s.mux.HandleFunc("GET /api/v1/handoffs", s.mw.RequireAdminOrDevice(s.handleListHandoffs))
	s.mux.HandleFunc("POST /api/v1/handoffs", s.mw.RequireAdminOrDevice(s.handleCreateHandoff))

	// Sessions & Raw Blobs
	s.mux.HandleFunc("GET /api/v1/sessions", s.mw.RequireAdminOrDevice(s.handleListSessions))
	s.mux.HandleFunc("GET /api/v1/sessions/{id}", s.mw.RequireAdminOrDevice(s.handleGetSession))
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/messages", s.mw.RequireAdminOrDevice(s.handleListSessionMessages))
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/raw", s.mw.RequireAdmin(s.handleDownloadSessionRaw))

	// Search
	s.mux.HandleFunc("GET /api/v1/search", s.mw.RequireAdminOrDevice(s.handleSearch))

	// MCP Brief
	s.mux.HandleFunc("GET /api/v1/mcp/brief", s.mw.RequireAdminOrDevice(s.handleMCPBrief))

	// Sync (Daemon)
	s.mux.HandleFunc("POST /api/v1/sync/push", s.mw.RequireAdminOrDevice(s.handleSyncPush))
	s.mux.HandleFunc("GET /api/v1/sync/pull", s.mw.RequireAdminOrDevice(s.handleSyncPull))

	// Dashboard, Timeline, Notifications, SSE, System Settings & Admin Maintenance
	s.mux.HandleFunc("GET /api/v1/dashboard/overview", s.mw.RequireAdmin(s.handleDashboardOverview))
	s.mux.HandleFunc("GET /api/v1/timeline", s.mw.RequireAdmin(s.handleTimeline))
	s.mux.HandleFunc("GET /api/v1/notifications", s.mw.RequireAdmin(s.handleListNotifications))
	s.mux.HandleFunc("POST /api/v1/notifications/read", s.mw.RequireAdmin(s.handleMarkNotificationsRead))
	s.mux.HandleFunc("GET /api/v1/events/stream", s.mw.RequireAdminSSE(s.handleEventStream))
	s.mux.HandleFunc("GET /api/v1/settings", s.mw.RequireAdmin(s.handleGetSettings))
	s.mux.HandleFunc("PUT /api/v1/settings", s.mw.RequireAdmin(s.handleUpdateSettings))
	s.mux.HandleFunc("POST /api/v1/admin/backup", s.mw.RequireAdmin(s.handleAdminBackup))
	s.mux.HandleFunc("POST /api/v1/admin/cleanup", s.mw.RequireAdmin(s.handleAdminCleanup))

	// Phase 3 & Phase 5 modular route registration
	if s.llm != nil {
		s.llm.RegisterRoutes(s.mux, s.mw)
	}
	if s.kb != nil {
		s.kb.RegisterRoutes(s.mux, s.mw)
	}
	if s.notify != nil {
		s.notify.RegisterRoutes(s.mux, s.mw)
	}

	// Phase 2 embedded React/TS Web Console & SPA fallback
	s.mux.Handle("/", webdist.NewSPAHandler())
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, model.ErrorEnvelope{
		Error: model.ErrorDetail{
			Code:    code,
			Message: msg,
		},
	})
}

func writeStoreError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var conflictErr *store.ConflictError
	if errors.As(err, &conflictErr) {
		writeError(w, http.StatusConflict, "VERSION_CONFLICT", conflictErr.Error())
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, store.ErrAlreadyInitialized):
		writeError(w, http.StatusConflict, "ALREADY_INITIALIZED", err.Error())
	case errors.Is(err, store.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return fmt.Errorf("%w: empty request body", store.ErrInvalidArgument)
	}
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: empty JSON body", store.ErrInvalidArgument)
		}
		return fmt.Errorf("%w: invalid JSON: %v", store.ErrInvalidArgument, err)
	}
	return nil
}

func parseIntQuery(r *http.Request, key string, def int) int {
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
