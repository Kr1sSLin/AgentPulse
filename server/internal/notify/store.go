package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

type webhookRecord struct {
	Endpoint  model.WebhookEndpoint
	SecretEnc string
}

type createWebhookInput struct {
	Name        string
	Kind        string
	TargetURL   string
	Secret      string
	ExtraConfig map[string]string
	Events      []string
	Enabled     *bool
}

type updateWebhookInput struct {
	Name        *string
	Kind        *string
	TargetURL   *string
	Secret      *string
	ExtraConfig *map[string]string
	Events      *[]string
	Enabled     *bool
}

func validateTargetURL(kind, raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		if kind == model.WebhookKindTelegram {
			return "", nil
		}
		return "", fmt.Errorf("%w: target_url is required for webhook kind %q", store.ErrInvalidArgument, kind)
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("%w: invalid target_url %q", store.ErrInvalidArgument, raw)
	}
	return u, nil
}

func sanitizeExtraConfig(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		tk := strings.TrimSpace(k)
		if tk == "" {
			continue
		}
		out[tk] = strings.TrimSpace(v)
	}
	return out
}

func normalizeWebhookEvents(events []string) ([]string, error) {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		t := strings.TrimSpace(ev)
		if t == "" {
			continue
		}
		if !model.IsValidWebhookEvent(t) {
			return nil, fmt.Errorf("%w: invalid webhook event %q", store.ErrInvalidArgument, t)
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

func scanWebhookRecord(scanner interface {
	Scan(dest ...any) error
}) (*webhookRecord, error) {
	rec := &webhookRecord{
		Endpoint: model.WebhookEndpoint{
			ExtraConfig: map[string]string{},
			Events:      []string{},
		},
	}
	var extraJSON, eventsJSON string
	var enabled int
	var lastTriggered sql.NullString
	err := scanner.Scan(
		&rec.Endpoint.ID,
		&rec.Endpoint.Name,
		&rec.Endpoint.Kind,
		&rec.Endpoint.TargetURL,
		&rec.SecretEnc,
		&rec.Endpoint.SecretMasked,
		&extraJSON,
		&eventsJSON,
		&enabled,
		&lastTriggered,
		&rec.Endpoint.LastStatusCode,
		&rec.Endpoint.LastError,
		&rec.Endpoint.CreatedAt,
		&rec.Endpoint.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.Endpoint.Enabled = enabled != 0
	rec.Endpoint.HasSecret = strings.TrimSpace(rec.SecretEnc) != ""
	rec.Endpoint.LastTriggeredAt = lastTriggered.String
	if strings.TrimSpace(extraJSON) != "" {
		_ = json.Unmarshal([]byte(extraJSON), &rec.Endpoint.ExtraConfig)
	}
	if rec.Endpoint.ExtraConfig == nil {
		rec.Endpoint.ExtraConfig = map[string]string{}
	}
	if strings.TrimSpace(eventsJSON) != "" {
		_ = json.Unmarshal([]byte(eventsJSON), &rec.Endpoint.Events)
	}
	if rec.Endpoint.Events == nil {
		rec.Endpoint.Events = []string{}
	}
	return rec, nil
}

func (s *Service) decryptWebhookSecret(rec *webhookRecord) (string, error) {
	if rec == nil || strings.TrimSpace(rec.SecretEnc) == "" {
		return "", nil
	}
	if s.box == nil {
		return "", errors.New("secret box is not configured")
	}
	return s.box.Decrypt(rec.SecretEnc)
}

func (s *Service) listWebhooks(ctx context.Context) ([]model.WebhookEndpoint, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, name, kind, target_url, secret_enc, secret_masked,
		       extra_config_json, events_json, enabled, last_triggered_at,
		       last_status_code, last_error, created_at, updated_at
		FROM webhooks
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}

	out := []model.WebhookEndpoint{}
	for rows.Next() {
		rec, scanErr := scanWebhookRecord(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		out = append(out, rec.Endpoint)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return out, nil
}

func (s *Service) listEnabledWebhooks(ctx context.Context) ([]webhookRecord, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, name, kind, target_url, secret_enc, secret_masked,
		       extra_config_json, events_json, enabled, last_triggered_at,
		       last_status_code, last_error, created_at, updated_at
		FROM webhooks
		WHERE enabled = 1
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list enabled webhooks: %w", err)
	}

	out := []webhookRecord{}
	for rows.Next() {
		rec, scanErr := scanWebhookRecord(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		out = append(out, *rec)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return out, nil
}

func (s *Service) getWebhookRecord(ctx context.Context, id string) (*webhookRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, store.ErrNotFound
	}
	rec, err := scanWebhookRecord(s.store.DB().QueryRowContext(ctx, `
		SELECT id, name, kind, target_url, secret_enc, secret_masked,
		       extra_config_json, events_json, enabled, last_triggered_at,
		       last_status_code, last_error, created_at, updated_at
		FROM webhooks
		WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get webhook: %w", err)
	}
	return rec, nil
}

func (s *Service) createWebhook(ctx context.Context, in createWebhookInput) (*model.WebhookEndpoint, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", store.ErrInvalidArgument)
	}
	kind := strings.TrimSpace(in.Kind)
	if !model.IsValidWebhookKind(kind) {
		return nil, fmt.Errorf("%w: invalid webhook kind %q", store.ErrInvalidArgument, kind)
	}
	targetURL, err := validateTargetURL(kind, in.TargetURL)
	if err != nil {
		return nil, err
	}
	events, err := normalizeWebhookEvents(in.Events)
	if err != nil {
		return nil, err
	}
	extra := sanitizeExtraConfig(in.ExtraConfig)

	secret := strings.TrimSpace(in.Secret)
	secretEnc := ""
	secretMasked := ""
	if secret != "" {
		enc, encErr := s.box.Encrypt(secret)
		if encErr != nil {
			return nil, fmt.Errorf("encrypt webhook secret: %w", encErr)
		}
		secretEnc = enc
		secretMasked = auth.MaskSecret(secret)
	}

	extraBytes, err := json.Marshal(extra)
	if err != nil {
		return nil, fmt.Errorf("marshal extra_config: %w", err)
	}
	eventsBytes, err := json.Marshal(events)
	if err != nil {
		return nil, fmt.Errorf("marshal events: %w", err)
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}

	now := store.NowUTC()
	ep := &model.WebhookEndpoint{
		ID:           s.store.NewULID(),
		Name:         name,
		Kind:         kind,
		TargetURL:    targetURL,
		SecretMasked: secretMasked,
		HasSecret:    secretEnc != "",
		ExtraConfig:  extra,
		Events:       events,
		Enabled:      enabled,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	_, err = s.store.DB().ExecContext(ctx, `
		INSERT INTO webhooks(
			id, name, kind, target_url, secret_enc, secret_masked,
			extra_config_json, events_json, enabled, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ep.ID, ep.Name, ep.Kind, ep.TargetURL, secretEnc, ep.SecretMasked,
		string(extraBytes), string(eventsBytes), enabledInt, ep.CreatedAt, ep.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert webhook: %w", err)
	}
	return ep, nil
}

func (s *Service) updateWebhook(ctx context.Context, id string, in updateWebhookInput) (*model.WebhookEndpoint, error) {
	rec, err := s.getWebhookRecord(ctx, id)
	if err != nil {
		return nil, err
	}

	ep := rec.Endpoint
	secretEnc := rec.SecretEnc

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: name cannot be empty", store.ErrInvalidArgument)
		}
		ep.Name = name
	}
	if in.Kind != nil {
		kind := strings.TrimSpace(*in.Kind)
		if !model.IsValidWebhookKind(kind) {
			return nil, fmt.Errorf("%w: invalid webhook kind %q", store.ErrInvalidArgument, kind)
		}
		ep.Kind = kind
	}
	if in.TargetURL != nil {
		targetURL, urlErr := validateTargetURL(ep.Kind, *in.TargetURL)
		if urlErr != nil {
			return nil, urlErr
		}
		ep.TargetURL = targetURL
	} else if in.Kind != nil {
		// Re-validate existing URL against the updated kind.
		if _, urlErr := validateTargetURL(ep.Kind, ep.TargetURL); urlErr != nil {
			return nil, urlErr
		}
	}
	if in.Secret != nil {
		trimmed := strings.TrimSpace(*in.Secret)
		if trimmed == "" {
			secretEnc = ""
			ep.SecretMasked = ""
			ep.HasSecret = false
		} else {
			enc, encErr := s.box.Encrypt(trimmed)
			if encErr != nil {
				return nil, fmt.Errorf("encrypt webhook secret: %w", encErr)
			}
			secretEnc = enc
			ep.SecretMasked = auth.MaskSecret(trimmed)
			ep.HasSecret = true
		}
	}
	if in.ExtraConfig != nil {
		ep.ExtraConfig = sanitizeExtraConfig(*in.ExtraConfig)
	}
	if in.Events != nil {
		events, evErr := normalizeWebhookEvents(*in.Events)
		if evErr != nil {
			return nil, evErr
		}
		ep.Events = events
	}
	if in.Enabled != nil {
		ep.Enabled = *in.Enabled
	}

	extraBytes, err := json.Marshal(ep.ExtraConfig)
	if err != nil {
		return nil, fmt.Errorf("marshal extra_config: %w", err)
	}
	eventsBytes, err := json.Marshal(ep.Events)
	if err != nil {
		return nil, fmt.Errorf("marshal events: %w", err)
	}
	enabledInt := 0
	if ep.Enabled {
		enabledInt = 1
	}
	ep.UpdatedAt = store.NowUTC()

	_, err = s.store.DB().ExecContext(ctx, `
		UPDATE webhooks
		SET name = ?, kind = ?, target_url = ?, secret_enc = ?, secret_masked = ?,
		    extra_config_json = ?, events_json = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		ep.Name, ep.Kind, ep.TargetURL, secretEnc, ep.SecretMasked,
		string(extraBytes), string(eventsBytes), enabledInt, ep.UpdatedAt, ep.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("update webhook: %w", err)
	}
	return &ep, nil
}

func (s *Service) deleteWebhook(ctx context.Context, id string) error {
	res, err := s.store.DB().ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return fmt.Errorf("delete webhook: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Service) recordDeliveryResult(id string, statusCode int, errMsg string) {
	if s.store == nil || strings.TrimSpace(id) == "" {
		return
	}
	errMsg = strings.TrimSpace(errMsg)
	if len(errMsg) > 512 {
		errMsg = errMsg[:512]
	}
	now := store.NowUTC()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, _ = s.store.DB().ExecContext(ctx, `
		UPDATE webhooks
		SET last_triggered_at = ?, last_status_code = ?, last_error = ?, updated_at = ?
		WHERE id = ?`,
		now, statusCode, errMsg, now, id,
	)
}
