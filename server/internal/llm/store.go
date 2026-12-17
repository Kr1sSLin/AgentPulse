package llm

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

// providerRecord holds the public LLMProvider projection together with the encrypted key at rest.
type providerRecord struct {
	Provider  model.LLMProvider
	APIKeyEnc string
}

type createProviderInput struct {
	Name          string
	Protocol      string
	BaseURL       string
	APIKey        string
	DefaultModel  string
	CustomHeaders map[string]string
	Enabled       *bool
}

type updateProviderInput struct {
	Name          *string
	Protocol      *string
	BaseURL       *string
	APIKey        *string
	DefaultModel  *string
	CustomHeaders *map[string]string
	Enabled       *bool
}

type slotBindingInput struct {
	Slot       string
	ProviderID string
	ModelID    string
	Dimensions int
}

type usageLogInput struct {
	ProviderID       string
	ProviderName     string
	Slot             string
	ModelID          string
	Operation        string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	DurationMs       int64
	Status           string
	ErrorMsg         string
}

func defaultBaseURLForProtocol(protocol string) string {
	switch protocol {
	case model.LLMProtocolOpenAICompat:
		return "https://api.openai.com/v1"
	case model.LLMProtocolAnthropic:
		return "https://api.anthropic.com"
	case model.LLMProtocolGemini:
		return "https://generativelanguage.googleapis.com"
	case model.LLMProtocolOllama:
		return "http://127.0.0.1:11434"
	default:
		return ""
	}
}

func normalizeBaseURL(protocol, raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		u = defaultBaseURLForProtocol(protocol)
	}
	u = strings.TrimRight(u, "/")
	if u == "" {
		return "", fmt.Errorf("%w: base_url is required", store.ErrInvalidArgument)
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("%w: invalid base_url %q", store.ErrInvalidArgument, raw)
	}
	return u, nil
}

func sanitizeStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		tk := strings.TrimSpace(k)
		if tk == "" {
			continue
		}
		out[tk] = v
	}
	return out
}

func scanProviderRecord(scanner interface {
	Scan(dest ...any) error
}) (*providerRecord, error) {
	rec := &providerRecord{
		Provider: model.LLMProvider{
			CustomHeaders: map[string]string{},
		},
	}
	var headersJSON string
	var enabled int
	err := scanner.Scan(
		&rec.Provider.ID,
		&rec.Provider.Name,
		&rec.Provider.Protocol,
		&rec.Provider.BaseURL,
		&rec.APIKeyEnc,
		&rec.Provider.APIKeyMasked,
		&rec.Provider.DefaultModel,
		&headersJSON,
		&enabled,
		&rec.Provider.CreatedAt,
		&rec.Provider.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.Provider.Enabled = enabled != 0
	rec.Provider.HasAPIKey = strings.TrimSpace(rec.APIKeyEnc) != ""
	if strings.TrimSpace(headersJSON) != "" {
		_ = json.Unmarshal([]byte(headersJSON), &rec.Provider.CustomHeaders)
	}
	if rec.Provider.CustomHeaders == nil {
		rec.Provider.CustomHeaders = map[string]string{}
	}
	return rec, nil
}

func (s *Service) decryptProviderKey(rec *providerRecord) (string, error) {
	if rec == nil || strings.TrimSpace(rec.APIKeyEnc) == "" {
		return "", nil
	}
	if s.box == nil {
		return "", errors.New("secret box is not configured")
	}
	return s.box.Decrypt(rec.APIKeyEnc)
}

func (s *Service) listProviders(ctx context.Context) ([]model.LLMProvider, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT id, name, protocol, base_url, api_key_enc, api_key_masked,
		       default_model, custom_headers_json, enabled, created_at, updated_at
		FROM llm_providers
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list llm providers: %w", err)
	}

	providers := []model.LLMProvider{}
	for rows.Next() {
		rec, scanErr := scanProviderRecord(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		providers = append(providers, rec.Provider)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return providers, nil
}

func (s *Service) getProviderRecord(ctx context.Context, id string) (*providerRecord, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, store.ErrNotFound
	}
	rec, err := scanProviderRecord(s.store.DB().QueryRowContext(ctx, `
		SELECT id, name, protocol, base_url, api_key_enc, api_key_masked,
		       default_model, custom_headers_json, enabled, created_at, updated_at
		FROM llm_providers
		WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get llm provider: %w", err)
	}
	return rec, nil
}

func (s *Service) createProvider(ctx context.Context, in createProviderInput) (*model.LLMProvider, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", store.ErrInvalidArgument)
	}
	protocol := strings.TrimSpace(in.Protocol)
	if !model.IsValidLLMProtocol(protocol) {
		return nil, fmt.Errorf("%w: invalid llm protocol %q", store.ErrInvalidArgument, protocol)
	}
	baseURL, err := normalizeBaseURL(protocol, in.BaseURL)
	if err != nil {
		return nil, err
	}

	apiKey := strings.TrimSpace(in.APIKey)
	apiKeyEnc := ""
	apiKeyMasked := ""
	if apiKey != "" {
		enc, encErr := s.box.Encrypt(apiKey)
		if encErr != nil {
			return nil, fmt.Errorf("encrypt api key: %w", encErr)
		}
		apiKeyEnc = enc
		apiKeyMasked = auth.MaskSecret(apiKey)
	}

	headers := sanitizeStringMap(in.CustomHeaders)
	headersBytes, err := json.Marshal(headers)
	if err != nil {
		return nil, fmt.Errorf("marshal custom_headers: %w", err)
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
	p := &model.LLMProvider{
		ID:            s.store.NewULID(),
		Name:          name,
		Protocol:      protocol,
		BaseURL:       baseURL,
		APIKeyMasked:  apiKeyMasked,
		HasAPIKey:     apiKeyEnc != "",
		DefaultModel:  strings.TrimSpace(in.DefaultModel),
		CustomHeaders: headers,
		Enabled:       enabled,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	_, err = s.store.DB().ExecContext(ctx, `
		INSERT INTO llm_providers(
			id, name, protocol, base_url, api_key_enc, api_key_masked,
			default_model, custom_headers_json, enabled, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Protocol, p.BaseURL, apiKeyEnc, p.APIKeyMasked,
		p.DefaultModel, string(headersBytes), enabledInt, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert llm provider: %w", err)
	}
	return p, nil
}

func (s *Service) updateProvider(ctx context.Context, id string, in updateProviderInput) (*model.LLMProvider, error) {
	rec, err := s.getProviderRecord(ctx, id)
	if err != nil {
		return nil, err
	}

	p := rec.Provider
	apiKeyEnc := rec.APIKeyEnc

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: name cannot be empty", store.ErrInvalidArgument)
		}
		p.Name = name
	}
	if in.Protocol != nil {
		proto := strings.TrimSpace(*in.Protocol)
		if !model.IsValidLLMProtocol(proto) {
			return nil, fmt.Errorf("%w: invalid llm protocol %q", store.ErrInvalidArgument, proto)
		}
		p.Protocol = proto
	}
	if in.BaseURL != nil {
		baseURL, urlErr := normalizeBaseURL(p.Protocol, *in.BaseURL)
		if urlErr != nil {
			return nil, urlErr
		}
		p.BaseURL = baseURL
	}
	if in.APIKey != nil {
		trimmedKey := strings.TrimSpace(*in.APIKey)
		if trimmedKey == "" {
			apiKeyEnc = ""
			p.APIKeyMasked = ""
			p.HasAPIKey = false
		} else {
			enc, encErr := s.box.Encrypt(trimmedKey)
			if encErr != nil {
				return nil, fmt.Errorf("encrypt api key: %w", encErr)
			}
			apiKeyEnc = enc
			p.APIKeyMasked = auth.MaskSecret(trimmedKey)
			p.HasAPIKey = true
		}
	}
	if in.DefaultModel != nil {
		p.DefaultModel = strings.TrimSpace(*in.DefaultModel)
	}
	if in.CustomHeaders != nil {
		p.CustomHeaders = sanitizeStringMap(*in.CustomHeaders)
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}

	headersBytes, err := json.Marshal(p.CustomHeaders)
	if err != nil {
		return nil, fmt.Errorf("marshal custom_headers: %w", err)
	}
	enabledInt := 0
	if p.Enabled {
		enabledInt = 1
	}
	p.UpdatedAt = store.NowUTC()

	_, err = s.store.DB().ExecContext(ctx, `
		UPDATE llm_providers
		SET name = ?, protocol = ?, base_url = ?, api_key_enc = ?, api_key_masked = ?,
		    default_model = ?, custom_headers_json = ?, enabled = ?, updated_at = ?
		WHERE id = ?`,
		p.Name, p.Protocol, p.BaseURL, apiKeyEnc, p.APIKeyMasked,
		p.DefaultModel, string(headersBytes), enabledInt, p.UpdatedAt, p.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("update llm provider: %w", err)
	}
	return &p, nil
}

func (s *Service) deleteProvider(ctx context.Context, id string) error {
	res, err := s.store.DB().ExecContext(ctx, `DELETE FROM llm_providers WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return fmt.Errorf("delete llm provider: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Service) getSlotsConfig(ctx context.Context) (model.LLMSlotsConfig, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT slot, provider_id, model_id, dimensions, updated_at
		FROM llm_model_slots`)
	if err != nil {
		return model.LLMSlotsConfig{}, fmt.Errorf("list llm model slots: %w", err)
	}

	bySlot := make(map[string]model.LLMModelSlot, len(model.ValidLLMSlots))
	for rows.Next() {
		var slot model.LLMModelSlot
		if scanErr := rows.Scan(&slot.Slot, &slot.ProviderID, &slot.ModelID, &slot.Dimensions, &slot.UpdatedAt); scanErr != nil {
			_ = rows.Close()
			return model.LLMSlotsConfig{}, scanErr
		}
		bySlot[slot.Slot] = slot
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return model.LLMSlotsConfig{}, rowsErr
	}

	slots := make([]model.LLMModelSlot, 0, len(model.ValidLLMSlots))
	for _, slotName := range model.ValidLLMSlots {
		if existing, ok := bySlot[slotName]; ok {
			slots = append(slots, existing)
		} else {
			slots = append(slots, model.LLMModelSlot{Slot: slotName})
		}
	}

	sysCfg := s.store.GetSystemSettings(ctx)
	return model.LLMSlotsConfig{
		Slots:                       slots,
		FallbackSummaryEnabled:      sysCfg.FallbackSummaryEnabled,
		FallbackSilenceThresholdSec: sysCfg.FallbackSilenceThresholdSec,
	}, nil
}

func (s *Service) updateSlotsConfig(ctx context.Context, slots []slotBindingInput, fallbackEnabled *bool, silenceThresholdSec *int) (model.LLMSlotsConfig, error) {
	if silenceThresholdSec != nil && *silenceThresholdSec < 0 {
		return model.LLMSlotsConfig{}, fmt.Errorf("%w: fallback_silence_threshold_sec must be >= 0", store.ErrInvalidArgument)
	}

	// Validate inputs before opening a transaction so we never nest queries inside open rows.
	type resolvedSlot struct {
		slot       string
		providerID string
		modelID    string
		dimensions int
	}
	resolved := make([]resolvedSlot, 0, len(slots))
	for _, item := range slots {
		slotName := strings.TrimSpace(item.Slot)
		if !model.IsValidLLMSlot(slotName) {
			return model.LLMSlotsConfig{}, fmt.Errorf("%w: invalid llm slot %q", store.ErrInvalidArgument, item.Slot)
		}
		providerID := strings.TrimSpace(item.ProviderID)
		if providerID == "" {
			resolved = append(resolved, resolvedSlot{slot: slotName})
			continue
		}
		rec, err := s.getProviderRecord(ctx, providerID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return model.LLMSlotsConfig{}, fmt.Errorf("%w: provider_id %q not found", store.ErrInvalidArgument, providerID)
			}
			return model.LLMSlotsConfig{}, err
		}
		modelID := strings.TrimSpace(item.ModelID)
		if modelID == "" {
			modelID = rec.Provider.DefaultModel
		}
		if modelID == "" {
			return model.LLMSlotsConfig{}, fmt.Errorf("%w: model_id is required for slot %q", store.ErrInvalidArgument, slotName)
		}
		dims := item.Dimensions
		if dims < 0 {
			dims = 0
		}
		resolved = append(resolved, resolvedSlot{
			slot:       slotName,
			providerID: providerID,
			modelID:    modelID,
			dimensions: dims,
		})
	}

	now := store.NowUTC()
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return model.LLMSlotsConfig{}, err
	}
	defer func() { _ = tx.Rollback() }()

	for _, r := range resolved {
		if r.providerID == "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM llm_model_slots WHERE slot = ?`, r.slot); err != nil {
				return model.LLMSlotsConfig{}, fmt.Errorf("unbind slot %s: %w", r.slot, err)
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO llm_model_slots(slot, provider_id, model_id, dimensions, updated_at)
			VALUES(?, ?, ?, ?, ?)
			ON CONFLICT(slot) DO UPDATE SET
				provider_id = excluded.provider_id,
				model_id = excluded.model_id,
				dimensions = excluded.dimensions,
				updated_at = excluded.updated_at`,
			r.slot, r.providerID, r.modelID, r.dimensions, now,
		); err != nil {
			return model.LLMSlotsConfig{}, fmt.Errorf("upsert slot %s: %w", r.slot, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return model.LLMSlotsConfig{}, err
	}

	if fallbackEnabled != nil || silenceThresholdSec != nil {
		sysCfg := s.store.GetSystemSettings(ctx)
		if fallbackEnabled != nil {
			sysCfg.FallbackSummaryEnabled = *fallbackEnabled
		}
		if silenceThresholdSec != nil {
			sysCfg.FallbackSilenceThresholdSec = *silenceThresholdSec
		}
		if _, err := s.store.UpdateSystemSettings(ctx, sysCfg); err != nil {
			return model.LLMSlotsConfig{}, err
		}
	}

	return s.getSlotsConfig(ctx)
}

func (s *Service) resolveSlotBinding(ctx context.Context, slot string) (*providerRecord, string, int, error) {
	slot = strings.TrimSpace(slot)
	if !model.IsValidLLMSlot(slot) {
		return nil, "", 0, fmt.Errorf("%w: invalid slot %q", contracts.ErrLLMNotConfigured, slot)
	}

	var providerID, modelID string
	var dimensions int
	err := s.store.DB().QueryRowContext(ctx, `
		SELECT s.provider_id, s.model_id, s.dimensions
		FROM llm_model_slots s
		JOIN llm_providers p ON p.id = s.provider_id
		WHERE s.slot = ? AND p.enabled = 1`, slot,
	).Scan(&providerID, &modelID, &dimensions)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", 0, fmt.Errorf("%w: slot %q is not bound to an enabled provider", contracts.ErrLLMNotConfigured, slot)
	}
	if err != nil {
		return nil, "", 0, fmt.Errorf("resolve llm slot %q: %w", slot, err)
	}

	rec, err := s.getProviderRecord(ctx, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, "", 0, fmt.Errorf("%w: provider for slot %q not found", contracts.ErrLLMNotConfigured, slot)
		}
		return nil, "", 0, err
	}
	if !rec.Provider.Enabled {
		return nil, "", 0, fmt.Errorf("%w: provider %q is disabled", contracts.ErrLLMNotConfigured, rec.Provider.Name)
	}
	if strings.TrimSpace(modelID) == "" {
		modelID = rec.Provider.DefaultModel
	}
	if strings.TrimSpace(modelID) == "" {
		return nil, "", 0, fmt.Errorf("%w: no model_id configured for slot %q", contracts.ErrLLMNotConfigured, slot)
	}
	return rec, modelID, dimensions, nil
}

func (s *Service) updateEmbeddingDimensions(ctx context.Context, dims int) {
	if dims <= 0 || s.store == nil {
		return
	}
	_, _ = s.store.DB().ExecContext(ctx, `
		UPDATE llm_model_slots
		SET dimensions = ?, updated_at = ?
		WHERE slot = ? AND dimensions != ?`,
		dims, store.NowUTC(), model.LLMSlotEmbedding, dims,
	)
}

func (s *Service) recordUsage(ctx context.Context, in usageLogInput) {
	if s.store == nil {
		return
	}
	if in.TotalTokens <= 0 && (in.PromptTokens > 0 || in.CompletionTokens > 0) {
		in.TotalTokens = in.PromptTokens + in.CompletionTokens
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "ok"
	}
	op := strings.TrimSpace(in.Operation)
	if op == "" {
		op = "chat"
	}
	errMsg := strings.TrimSpace(in.ErrorMsg)
	if len(errMsg) > 512 {
		errMsg = errMsg[:512]
	}

	// Use a detached short context so canceled caller contexts still log usage cleanly.
	logCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, _ = s.store.DB().ExecContext(logCtx, `
		INSERT INTO llm_usage_logs(
			id, provider_id, provider_name, slot, model_id, operation,
			prompt_tokens, completion_tokens, total_tokens, duration_ms, status, error_msg, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.store.NewULID(),
		store.NullableString(in.ProviderID),
		strings.TrimSpace(in.ProviderName),
		strings.TrimSpace(in.Slot),
		strings.TrimSpace(in.ModelID),
		op,
		maxInt(0, in.PromptTokens),
		maxInt(0, in.CompletionTokens),
		maxInt(0, in.TotalTokens),
		maxInt64(0, in.DurationMs),
		status,
		errMsg,
		store.NowUTC(),
	)
}

func (s *Service) getUsageSummary(ctx context.Context, days int) (*model.LLMUsageSummary, error) {
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		days = 365
	}

	now := time.Now().UTC()
	startDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	cutoff := startDay.Format(time.RFC3339)

	summary := &model.LLMUsageSummary{
		Days:    days,
		ByDay:   []model.LLMUsageBucket{},
		ByModel: []model.LLMUsageModelStat{},
	}

	// Query 1: Aggregate by UTC day (close rows before starting Query 2 to honor MaxOpenConns(1)).
	rowsDay, err := s.store.DB().QueryContext(ctx, `
		SELECT substr(created_at, 1, 10) AS day,
		       COUNT(1) AS calls,
		       COALESCE(SUM(prompt_tokens), 0),
		       COALESCE(SUM(completion_tokens), 0),
		       COALESCE(SUM(total_tokens), 0)
		FROM llm_usage_logs
		WHERE created_at >= ?
		GROUP BY day
		ORDER BY day ASC`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("aggregate llm usage by day: %w", err)
	}
	for rowsDay.Next() {
		var b model.LLMUsageBucket
		if scanErr := rowsDay.Scan(&b.Date, &b.Calls, &b.PromptTokens, &b.CompletionTokens, &b.TotalTokens); scanErr != nil {
			_ = rowsDay.Close()
			return nil, scanErr
		}
		summary.ByDay = append(summary.ByDay, b)
		summary.TotalCalls += b.Calls
		summary.PromptTokens += b.PromptTokens
		summary.CompletionTokens += b.CompletionTokens
		summary.TotalTokens += b.TotalTokens
	}
	dayErr := rowsDay.Err()
	_ = rowsDay.Close()
	if dayErr != nil {
		return nil, dayErr
	}

	// Query 2: Aggregate by (provider_id, provider_name, slot, model_id).
	rowsModel, err := s.store.DB().QueryContext(ctx, `
		SELECT COALESCE(provider_id, ''),
		       provider_name,
		       slot,
		       model_id,
		       COUNT(1) AS calls,
		       COALESCE(SUM(prompt_tokens), 0),
		       COALESCE(SUM(completion_tokens), 0),
		       COALESCE(SUM(total_tokens), 0)
		FROM llm_usage_logs
		WHERE created_at >= ?
		GROUP BY COALESCE(provider_id, ''), provider_name, slot, model_id
		ORDER BY SUM(total_tokens) DESC, COUNT(1) DESC, model_id ASC`, cutoff)
	if err != nil {
		return nil, fmt.Errorf("aggregate llm usage by model: %w", err)
	}
	for rowsModel.Next() {
		var st model.LLMUsageModelStat
		if scanErr := rowsModel.Scan(
			&st.ProviderID, &st.ProviderName, &st.Slot, &st.ModelID,
			&st.Calls, &st.PromptTokens, &st.CompletionTokens, &st.TotalTokens,
		); scanErr != nil {
			_ = rowsModel.Close()
			return nil, scanErr
		}
		summary.ByModel = append(summary.ByModel, st)
	}
	modelErr := rowsModel.Err()
	_ = rowsModel.Close()
	if modelErr != nil {
		return nil, modelErr
	}

	return summary, nil
}

func estimateTokens(text string) int {
	n := len(strings.TrimSpace(text))
	if n == 0 {
		return 0
	}
	t := (n + 3) / 4
	if t < 1 {
		return 1
	}
	return t
}

func estimatePromptTokens(req contracts.ChatRequest) int {
	total := estimateTokens(req.SystemPrompt)
	for _, m := range req.Messages {
		total += estimateTokens(m.Content)
	}
	return total
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
