package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/agentpulse/server/internal/model"
)

type PrincipalKind string

const (
	PrincipalAdmin  PrincipalKind = "admin"
	PrincipalDevice PrincipalKind = "device"
)

// Principal represents the authenticated caller attached to a request context.
type Principal struct {
	Kind     PrincipalKind
	UserID   string
	Username string
	DeviceID string
	Device   *model.Device
}

func (p *Principal) IsAdmin() bool {
	return p != nil && p.Kind == PrincipalAdmin
}

func (p *Principal) IsDevice() bool {
	return p != nil && p.Kind == PrincipalDevice
}

type contextKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(*Principal)
	return p, ok && p != nil
}

// DeviceLookup resolves an active (non-revoked) device by its SHA-256 token hash.
type DeviceLookup interface {
	GetActiveDeviceByTokenHash(ctx context.Context, tokenHash string) (*model.Device, error)
}

// Middleware authenticates Admin JWTs and scoped Device Tokens.
type Middleware struct {
	manager *Manager
	devices DeviceLookup
}

func NewMiddleware(manager *Manager, devices DeviceLookup) *Middleware {
	return &Middleware{
		manager: manager,
		devices: devices,
	}
}

func extractBearer(r *http.Request, allowQueryToken bool) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			return strings.TrimSpace(parts[1])
		}
	}
	if allowQueryToken {
		if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
			return q
		}
	}
	return ""
}

func writeAuthError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(model.ErrorEnvelope{
		Error: model.ErrorDetail{
			Code:    code,
			Message: msg,
		},
	})
}

func (m *Middleware) authenticate(r *http.Request, allowDevice bool, allowQueryToken bool) (*Principal, int, string, string) {
	token := extractBearer(r, allowQueryToken)
	if token == "" {
		return nil, http.StatusUnauthorized, "UNAUTHORIZED", "missing bearer token"
	}

	if IsDeviceToken(token) {
		if !allowDevice {
			return nil, http.StatusForbidden, "FORBIDDEN", "device token is not permitted for this endpoint"
		}
		if m.devices == nil {
			return nil, http.StatusUnauthorized, "UNAUTHORIZED", "device authentication unavailable"
		}
		dev, err := m.devices.GetActiveDeviceByTokenHash(r.Context(), HashToken(token))
		if err != nil || dev == nil {
			return nil, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or revoked device token"
		}
		return &Principal{
			Kind:     PrincipalDevice,
			DeviceID: dev.ID,
			Device:   dev,
		}, 0, "", ""
	}

	claims, err := m.manager.VerifyAccessToken(token)
	if err != nil {
		return nil, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or expired access token"
	}
	return &Principal{
		Kind:     PrincipalAdmin,
		UserID:   claims.UserID,
		Username: claims.Username,
	}, 0, "", ""
}

// RequireAdmin allows only Admin JWT authentication.
func (m *Middleware) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, status, code, msg := m.authenticate(r, false, false)
		if p == nil {
			writeAuthError(w, status, code, msg)
			return
		}
		next(w, r.WithContext(WithPrincipal(r.Context(), p)))
	}
}

// RequireAdminSSE allows only Admin JWT authentication via Bearer header or ?token= query param.
func (m *Middleware) RequireAdminSSE(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, status, code, msg := m.authenticate(r, false, true)
		if p == nil {
			writeAuthError(w, status, code, msg)
			return
		}
		next(w, r.WithContext(WithPrincipal(r.Context(), p)))
	}
}

// RequireAdminOrDevice allows either Admin JWT or an active Device Token.
func (m *Middleware) RequireAdminOrDevice(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, status, code, msg := m.authenticate(r, true, false)
		if p == nil {
			writeAuthError(w, status, code, msg)
			return
		}
		next(w, r.WithContext(WithPrincipal(r.Context(), p)))
	}
}
