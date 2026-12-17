package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "DB_UNAVAILABLE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"server_time": store.NowUTC(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hasUsers, err := s.store.HasUsers(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": hasUsers,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		req.Username = "admin"
	}
	if len(req.Password) < 6 {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "password must be at least 6 characters")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	user, err := s.store.CreateInitialAdmin(r.Context(), req.Username, hash)
	if err != nil {
		writeStoreError(w, err)
		return
	}

	accessTok, exp, err := s.auth.IssueAccessToken(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	refreshTok, refreshHash, refreshExp, err := s.auth.GenerateRefreshToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	if err := s.store.StoreRefreshToken(r.Context(), user.ID, refreshHash, refreshExp); err != nil {
		writeStoreError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"expires_at":    exp.UTC().Format(time.RFC3339),
		"user":          user,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	if strings.TrimSpace(req.Username) == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "username and password are required")
		return
	}

	user, err := s.store.GetUserByUsername(r.Context(), req.Username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid username or password")
			return
		}
		writeStoreError(w, err)
		return
	}
	ok, err := auth.VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid username or password")
		return
	}

	accessTok, exp, err := s.auth.IssueAccessToken(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	refreshTok, refreshHash, refreshExp, err := s.auth.GenerateRefreshToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	if err := s.store.StoreRefreshToken(r.Context(), user.ID, refreshHash, refreshExp); err != nil {
		writeStoreError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  accessTok,
		"refresh_token": refreshTok,
		"expires_at":    exp.UTC().Format(time.RFC3339),
		"user":          user,
	})
}

func (s *Server) handleAuthRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	tok := strings.TrimSpace(req.RefreshToken)
	if tok == "" {
		writeError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "refresh_token is required")
		return
	}

	newRefresh, newRefreshHash, newExp, err := s.auth.GenerateRefreshToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}

	user, err := s.store.RotateRefreshToken(r.Context(), auth.HashToken(tok), newRefreshHash, newExp)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "INVALID_TOKEN", "invalid, expired, or revoked refresh token")
			return
		}
		writeStoreError(w, err)
		return
	}

	accessTok, exp, err := s.auth.IssueAccessToken(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  accessTok,
		"refresh_token": newRefresh,
		"expires_at":    exp.UTC().Format(time.RFC3339),
		"user":          user,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	if tok := strings.TrimSpace(req.RefreshToken); tok != "" {
		if err := s.store.RevokeRefreshToken(r.Context(), auth.HashToken(tok)); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

// ==================== Devices ====================

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.store.ListDevices(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"devices": devices,
	})
}

func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		OS       string `json:"os"`
		Hostname string `json:"hostname"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	plainToken, tokenHash, prefix, err := auth.GenerateDeviceToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	dev, err := s.store.CreateDevice(r.Context(), req.Name, req.OS, req.Hostname, tokenHash, prefix)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("device.created", dev)
	writeJSON(w, http.StatusCreated, map[string]any{
		"device": dev,
		"token":  plainToken,
	})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dev, err := s.store.RevokeDevice(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("device.revoked", dev)
	writeJSON(w, http.StatusOK, map[string]any{
		"device": dev,
	})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteDevice(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	s.broker.Publish("device.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// ==================== Admin Backup, Settings & Cleanup ====================

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.GetSystemSettings(r.Context()))
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req model.SystemSettings
	if err := decodeJSON(r, &req); err != nil {
		writeStoreError(w, err)
		return
	}
	updated, err := s.store.UpdateSystemSettings(r.Context(), req)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminBackup(w http.ResponseWriter, r *http.Request) {
	info, err := s.store.CreateBackup(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleAdminCleanup(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.GetSystemSettings(r.Context())
	var req struct {
		RetentionDays *int `json:"retention_days"`
		MaxRawMB      *int `json:"max_raw_mb"`
	}
	if r.Body != nil {
		defer r.Body.Close()
		var bodyBytes []byte
		bodyBytes, _ = io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if len(strings.TrimSpace(string(bodyBytes))) > 0 {
			r.Body = io.NopCloser(strings.NewReader(string(bodyBytes)))
			if err := decodeJSON(r, &req); err != nil {
				writeStoreError(w, err)
				return
			}
		}
	}
	days := cfg.RawBlobRetentionDays
	maxMB := cfg.RawBlobMaxMB
	if req.RetentionDays != nil {
		days = *req.RetentionDays
	}
	if req.MaxRawMB != nil {
		maxMB = *req.MaxRawMB
	}
	res, err := s.store.CleanupRawBlobs(r.Context(), days, maxMB)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
