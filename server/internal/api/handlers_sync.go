package api

import (
	"net/http"
	"strings"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

func (s *Server) handleSyncPush(w http.ResponseWriter, r *http.Request) {
	var req model.SyncPushRequest
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	deviceID := ""
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		deviceID = p.DeviceID
	} else if qDev := strings.TrimSpace(r.URL.Query().Get("device_id")); qDev != "" {
		deviceID = qDev
	}
	if deviceID == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "sync/push requires a device token or device_id")
		return
	}

	resp, err := s.store.ProcessSyncPush(r.Context(), deviceID, &req)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	// Publish real-time SSE notifications for live dashboards.
	if req.DeviceMeta != nil {
		s.broker.Publish("device.heartbeat", map[string]any{
			"device_id":     deviceID,
			"active_branch": req.DeviceMeta.ActiveBranch,
			"active_agent":  req.DeviceMeta.ActiveAgent,
			"git_dirty":     req.DeviceMeta.GitDirty,
		})
	}
	if resp.Processed.TaskMutations > 0 {
		s.broker.Publish("tasks.synced", map[string]any{
			"device_id": deviceID,
			"count":     resp.Processed.TaskMutations,
		})
	}
	if resp.Processed.Handoffs > 0 {
		s.broker.Publish("handoffs.synced", map[string]any{
			"device_id": deviceID,
			"count":     resp.Processed.Handoffs,
		})
	}
	if resp.Processed.Sessions > 0 || resp.Processed.Messages > 0 {
		s.broker.Publish("sessions.synced", map[string]any{
			"device_id": deviceID,
			"sessions":  resp.Processed.Sessions,
			"messages":  resp.Processed.Messages,
		})
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	deviceID := ""
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		deviceID = p.DeviceID
	} else {
		deviceID = strings.TrimSpace(r.URL.Query().Get("device_id"))
	}
	since := strings.TrimSpace(r.URL.Query().Get("since"))

	resp, err := s.store.ProcessSyncPull(r.Context(), deviceID, since)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleMCPBrief(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	deviceID := ""
	if p, ok := auth.FromContext(r.Context()); ok && p.IsDevice() {
		deviceID = p.DeviceID
	}
	resp, err := s.store.GetMCPBrief(
		r.Context(),
		strings.TrimSpace(q.Get("project_id")),
		strings.TrimSpace(q.Get("git_fingerprint")),
		deviceID,
		strings.TrimSpace(q.Get("local_path")),
	)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDashboardOverview(w http.ResponseWriter, r *http.Request) {
	resp, err := s.store.GetDashboardOverview(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := s.store.GetTimeline(
		r.Context(),
		strings.TrimSpace(q.Get("project_id")),
		parseIntQuery(r, "limit", 50),
	)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	_ = s.store.CheckMilestoneNotifications(r.Context())
	q := r.URL.Query()
	unreadOnly := strings.EqualFold(strings.TrimSpace(q.Get("unread_only")), "true") || q.Get("unread_only") == "1"

	events, err := s.store.ListNotifications(r.Context(), store.NotificationFilter{
		SinceID:    strings.TrimSpace(q.Get("since_id")),
		UnreadOnly: unreadOnly,
		Limit:      parseIntQuery(r, "limit", 50),
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	unreadCount, _ := s.store.CountUnreadNotifications(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"notifications": events,
		"unread_count":  unreadCount,
	})
}

func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs     []string `json:"ids"`
		MarkAll bool     `json:"mark_all"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	updated, err := s.store.MarkNotificationsRead(r.Context(), req.IDs, req.MarkAll)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": updated,
	})
}

func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	s.broker.ServeHTTP(w, r)
}
