package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
)

const (
	anthropicAPIVersion   = "2023-06-01"
	defaultAnthropicMax   = 4096
	maxSSELineBytes       = 4 * 1024 * 1024
	maxErrorResponseBytes = 4096
)

type providerCallConfig struct {
	Provider model.LLMProvider
	APIKey   string
	ModelID  string
}

type embedResult struct {
	Vectors      [][]float32
	ModelID      string
	PromptTokens int
}

// ==================== Dispatchers ====================

func (s *Service) callProviderChat(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	switch cfg.Provider.Protocol {
	case model.LLMProtocolOpenAICompat:
		return s.openAIChat(ctx, cfg, req)
	case model.LLMProtocolAnthropic:
		return s.anthropicChat(ctx, cfg, req)
	case model.LLMProtocolGemini:
		return s.geminiChat(ctx, cfg, req)
	case model.LLMProtocolOllama:
		return s.ollamaChat(ctx, cfg, req)
	default:
		return nil, fmt.Errorf("%w: unsupported protocol %q", contracts.ErrUpstreamLLM, cfg.Provider.Protocol)
	}
}

func (s *Service) callProviderChatStream(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	switch cfg.Provider.Protocol {
	case model.LLMProtocolOpenAICompat:
		return s.openAIChatStream(ctx, cfg, req, onDelta)
	case model.LLMProtocolAnthropic:
		return s.anthropicChatStream(ctx, cfg, req, onDelta)
	case model.LLMProtocolGemini:
		return s.geminiChatStream(ctx, cfg, req, onDelta)
	case model.LLMProtocolOllama:
		return s.ollamaChatStream(ctx, cfg, req, onDelta)
	default:
		return nil, fmt.Errorf("%w: unsupported protocol %q", contracts.ErrUpstreamLLM, cfg.Provider.Protocol)
	}
}

func (s *Service) callProviderEmbed(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	if len(texts) == 0 {
		return &embedResult{
			Vectors: [][]float32{},
			ModelID: cfg.ModelID,
		}, nil
	}
	switch cfg.Provider.Protocol {
	case model.LLMProtocolOpenAICompat:
		return s.openAIEmbed(ctx, cfg, texts)
	case model.LLMProtocolAnthropic:
		return s.anthropicEmbed(ctx, cfg, texts)
	case model.LLMProtocolGemini:
		return s.geminiEmbed(ctx, cfg, texts)
	case model.LLMProtocolOllama:
		return s.ollamaEmbed(ctx, cfg, texts)
	default:
		return nil, fmt.Errorf("%w: unsupported protocol %q", contracts.ErrUpstreamLLM, cfg.Provider.Protocol)
	}
}

// ==================== Shared HTTP Helpers ====================

func (s *Service) doJSONRequest(ctx context.Context, method, endpoint string, headers map[string]string, customHeaders map[string]string, payload any) (*http.Response, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal upstream request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", contracts.ErrUpstreamLLM, err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	for k, v := range customHeaders {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", contracts.ErrUpstreamLLM, err)
	}
	return resp, nil
}

func parseUpstreamHTTPError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorResponseBytes))
	msg := strings.TrimSpace(string(raw))
	if msg != "" {
		var env struct {
			Error   any    `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &env) == nil {
			switch v := env.Error.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					msg = strings.TrimSpace(v)
				}
			case map[string]any:
				if m, ok := v["message"].(string); ok && strings.TrimSpace(m) != "" {
					msg = strings.TrimSpace(m)
				}
			}
			if env.Message != "" && msg == strings.TrimSpace(string(raw)) {
				msg = strings.TrimSpace(env.Message)
			}
		}
	}
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("%w: status %d: %s", contracts.ErrUpstreamLLM, resp.StatusCode, msg)
}

func finalizeChatTokens(resp *contracts.ChatResponse, req contracts.ChatRequest) *contracts.ChatResponse {
	if resp.PromptTokens <= 0 {
		resp.PromptTokens = estimatePromptTokens(req)
	}
	if resp.CompletionTokens <= 0 && strings.TrimSpace(resp.Content) != "" {
		resp.CompletionTokens = estimateTokens(resp.Content)
	}
	if resp.TotalTokens <= 0 {
		resp.TotalTokens = resp.PromptTokens + resp.CompletionTokens
	}
	return resp
}

func buildUnifiedMessages(req contracts.ChatRequest) []contracts.ChatMessage {
	msgs := make([]contracts.ChatMessage, 0, len(req.Messages)+1)
	if sys := strings.TrimSpace(req.SystemPrompt); sys != "" {
		msgs = append(msgs, contracts.ChatMessage{Role: "system", Content: sys})
	}
	for _, m := range req.Messages {
		role := strings.TrimSpace(m.Role)
		if role == "" {
			role = "user"
		}
		msgs = append(msgs, contracts.ChatMessage{Role: role, Content: m.Content})
	}
	return msgs
}

func newLargeScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxSSELineBytes)
	return sc
}

// ==================== 1. OpenAI-Compatible Adapter ====================

func openAIEndpoint(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultBaseURLForProtocol(model.LLMProtocolOpenAICompat)
	}
	if strings.HasSuffix(base, suffix) {
		return base
	}
	if hasVersionPathSuffix(base) {
		return base + suffix
	}
	return base + "/v1" + suffix
}

func hasVersionPathSuffix(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		return false
	}
	lastSlash := strings.LastIndex(path, "/")
	seg := strings.ToLower(path[lastSlash+1:])
	if len(seg) < 2 || seg[0] != 'v' {
		return false
	}
	for i := 1; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

func (s *Service) openAIHeaders(apiKey string) map[string]string {
	h := map[string]string{}
	if strings.TrimSpace(apiKey) != "" {
		h["Authorization"] = "Bearer " + strings.TrimSpace(apiKey)
	}
	return h
}

func (s *Service) openAIChat(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	body := map[string]any{
		"model":    cfg.ModelID,
		"messages": buildUnifiedMessages(req),
		"stream":   false,
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}

	endpoint := openAIEndpoint(cfg.Provider.BaseURL, "/chat/completions")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.openAIHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode openai response: %v", contracts.ErrUpstreamLLM, err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("%w: openai returned empty choices", contracts.ErrUpstreamLLM)
	}

	modelID := cfg.ModelID
	if strings.TrimSpace(parsed.Model) != "" {
		modelID = strings.TrimSpace(parsed.Model)
	}
	return finalizeChatTokens(&contracts.ChatResponse{
		Content:          parsed.Choices[0].Message.Content,
		ModelID:          modelID,
		ProviderID:       cfg.Provider.ID,
		PromptTokens:     parsed.Usage.PromptTokens,
		CompletionTokens: parsed.Usage.CompletionTokens,
		TotalTokens:      parsed.Usage.TotalTokens,
	}, req), nil
}

func (s *Service) openAIChatStream(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	body := map[string]any{
		"model":    cfg.ModelID,
		"messages": buildUnifiedMessages(req),
		"stream":   true,
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}

	headers := s.openAIHeaders(cfg.APIKey)
	headers["Accept"] = "text/event-stream"

	endpoint := openAIEndpoint(cfg.Provider.BaseURL, "/chat/completions")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, headers, cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	out := &contracts.ChatResponse{
		ModelID:    cfg.ModelID,
		ProviderID: cfg.Provider.ID,
	}
	var content strings.Builder
	scanner := newLargeScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}

		var chunk struct {
			Model   string `json:"model"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if strings.TrimSpace(chunk.Model) != "" {
			out.ModelID = strings.TrimSpace(chunk.Model)
		}
		if chunk.Usage != nil {
			out.PromptTokens = chunk.Usage.PromptTokens
			out.CompletionTokens = chunk.Usage.CompletionTokens
			out.TotalTokens = chunk.Usage.TotalTokens
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			delta := chunk.Choices[0].Delta.Content
			content.WriteString(delta)
			if onDelta != nil {
				if err := onDelta(delta); err != nil {
					out.Content = content.String()
					return finalizeChatTokens(out, req), err
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: read openai stream: %v", contracts.ErrUpstreamLLM, err)
	}

	out.Content = content.String()
	return finalizeChatTokens(out, req), nil
}

func (s *Service) openAIEmbed(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	endpoint := openAIEndpoint(cfg.Provider.BaseURL, "/embeddings")
	return s.callOpenAIStyleEmbed(ctx, endpoint, s.openAIHeaders(cfg.APIKey), cfg, texts)
}

func (s *Service) callOpenAIStyleEmbed(ctx context.Context, endpoint string, headers map[string]string, cfg providerCallConfig, texts []string) (*embedResult, error) {
	body := map[string]any{
		"model": cfg.ModelID,
		"input": texts,
	}
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, headers, cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed struct {
		Model string `json:"model"`
		Data  []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode embeddings response: %v", contracts.ErrUpstreamLLM, err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("%w: embeddings count mismatch: expected %d, got %d", contracts.ErrUpstreamLLM, len(texts), len(parsed.Data))
	}

	vectors := make([][]float32, len(texts))
	used := make([]bool, len(texts))
	for i, item := range parsed.Data {
		idx := item.Index
		if idx < 0 || idx >= len(texts) || used[idx] {
			idx = i
		}
		vectors[idx] = item.Embedding
		used[idx] = true
	}

	modelID := cfg.ModelID
	if strings.TrimSpace(parsed.Model) != "" {
		modelID = strings.TrimSpace(parsed.Model)
	}
	promptTokens := parsed.Usage.PromptTokens
	if promptTokens <= 0 {
		promptTokens = parsed.Usage.TotalTokens
	}
	if promptTokens <= 0 {
		for _, t := range texts {
			promptTokens += estimateTokens(t)
		}
	}
	return &embedResult{
		Vectors:      vectors,
		ModelID:      modelID,
		PromptTokens: promptTokens,
	}, nil
}

// ==================== 2. Anthropic Messages Adapter ====================

func anthropicEndpoint(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultBaseURLForProtocol(model.LLMProtocolAnthropic)
	}
	if strings.HasSuffix(base, suffix) {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		return base + suffix
	}
	return base + "/v1" + suffix
}

func (s *Service) anthropicHeaders(apiKey string) map[string]string {
	h := map[string]string{
		"anthropic-version": anthropicAPIVersion,
	}
	if strings.TrimSpace(apiKey) != "" {
		h["x-api-key"] = strings.TrimSpace(apiKey)
	}
	return h
}

func buildAnthropicPayload(cfg providerCallConfig, req contracts.ChatRequest, stream bool) map[string]any {
	var sysParts []string
	if sp := strings.TrimSpace(req.SystemPrompt); sp != "" {
		sysParts = append(sysParts, sp)
	}
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, strings.TrimSpace(m.Content))
			}
			continue
		}
		if role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, map[string]string{
			"role":    role,
			"content": m.Content,
		})
	}
	if len(msgs) == 0 {
		msgs = append(msgs, map[string]string{"role": "user", "content": "Hello"})
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicMax
	}
	body := map[string]any{
		"model":      cfg.ModelID,
		"max_tokens": maxTokens,
		"messages":   msgs,
		"stream":     stream,
	}
	if len(sysParts) > 0 {
		body["system"] = strings.Join(sysParts, "\n\n")
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	return body
}

func (s *Service) anthropicChat(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	body := buildAnthropicPayload(cfg, req, false)
	endpoint := anthropicEndpoint(cfg.Provider.BaseURL, "/messages")

	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.anthropicHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode anthropic response: %v", contracts.ErrUpstreamLLM, err)
	}

	var sb strings.Builder
	for _, block := range parsed.Content {
		if block.Text != "" {
			sb.WriteString(block.Text)
		}
	}
	modelID := cfg.ModelID
	if strings.TrimSpace(parsed.Model) != "" {
		modelID = strings.TrimSpace(parsed.Model)
	}
	return finalizeChatTokens(&contracts.ChatResponse{
		Content:          sb.String(),
		ModelID:          modelID,
		ProviderID:       cfg.Provider.ID,
		PromptTokens:     parsed.Usage.InputTokens,
		CompletionTokens: parsed.Usage.OutputTokens,
		TotalTokens:      parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
	}, req), nil
}

func (s *Service) anthropicChatStream(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	body := buildAnthropicPayload(cfg, req, true)
	headers := s.anthropicHeaders(cfg.APIKey)
	headers["Accept"] = "text/event-stream"

	endpoint := anthropicEndpoint(cfg.Provider.BaseURL, "/messages")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, headers, cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	out := &contracts.ChatResponse{
		ModelID:    cfg.ModelID,
		ProviderID: cfg.Provider.ID,
	}
	var content strings.Builder
	var currentEvent string

	scanner := newLargeScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}

		var ev struct {
			Type    string `json:"type"`
			Message *struct {
				Model string `json:"model"`
				Usage *struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Delta *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Usage *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}

		evType := ev.Type
		if evType == "" {
			evType = currentEvent
		}
		switch evType {
		case "message_start":
			if ev.Message != nil {
				if strings.TrimSpace(ev.Message.Model) != "" {
					out.ModelID = strings.TrimSpace(ev.Message.Model)
				}
				if ev.Message.Usage != nil {
					if ev.Message.Usage.InputTokens > 0 {
						out.PromptTokens = ev.Message.Usage.InputTokens
					}
					if ev.Message.Usage.OutputTokens > 0 {
						out.CompletionTokens = ev.Message.Usage.OutputTokens
					}
				}
			}
		case "content_block_delta":
			if ev.Delta != nil && ev.Delta.Text != "" {
				content.WriteString(ev.Delta.Text)
				if onDelta != nil {
					if err := onDelta(ev.Delta.Text); err != nil {
						out.Content = content.String()
						return finalizeChatTokens(out, req), err
					}
				}
			}
		case "message_delta":
			if ev.Usage != nil {
				if ev.Usage.InputTokens > 0 {
					out.PromptTokens = ev.Usage.InputTokens
				}
				if ev.Usage.OutputTokens > 0 {
					out.CompletionTokens = ev.Usage.OutputTokens
				}
			}
		case "message_stop":
			out.Content = content.String()
			return finalizeChatTokens(out, req), nil
		case "error":
			msg := "anthropic stream error"
			if ev.Error != nil && strings.TrimSpace(ev.Error.Message) != "" {
				msg = strings.TrimSpace(ev.Error.Message)
			}
			return nil, fmt.Errorf("%w: %s", contracts.ErrUpstreamLLM, msg)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: read anthropic stream: %v", contracts.ErrUpstreamLLM, err)
	}

	out.Content = content.String()
	return finalizeChatTokens(out, req), nil
}

func (s *Service) anthropicEmbed(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	// Native Anthropic API does not expose embeddings, but Anthropic-compatible gateways (e.g. LiteLLM) may expose /v1/embeddings.
	endpoint := anthropicEndpoint(cfg.Provider.BaseURL, "/embeddings")
	return s.callOpenAIStyleEmbed(ctx, endpoint, s.anthropicHeaders(cfg.APIKey), cfg, texts)
}

// ==================== 3. Google Gemini Adapter ====================

func geminiEndpoint(baseURL, modelID, action string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultBaseURLForProtocol(model.LLMProtocolGemini)
	}
	m := strings.TrimPrefix(strings.TrimSpace(modelID), "models/")
	escapedModel := url.PathEscape(m)

	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "/v1beta") || strings.HasSuffix(lower, "/v1") {
		return fmt.Sprintf("%s/models/%s:%s", base, escapedModel, action)
	}
	return fmt.Sprintf("%s/v1beta/models/%s:%s", base, escapedModel, action)
}

func (s *Service) geminiHeaders(apiKey string) map[string]string {
	h := map[string]string{}
	if strings.TrimSpace(apiKey) != "" {
		h["x-goog-api-key"] = strings.TrimSpace(apiKey)
	}
	return h
}

func buildGeminiPayload(req contracts.ChatRequest) map[string]any {
	var sysParts []string
	if sp := strings.TrimSpace(req.SystemPrompt); sp != "" {
		sysParts = append(sysParts, sp)
	}
	contents := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, strings.TrimSpace(m.Content))
			}
			continue
		}
		if role == "assistant" || role == "model" {
			role = "model"
		} else {
			role = "user"
		}
		contents = append(contents, map[string]any{
			"role": role,
			"parts": []map[string]string{
				{"text": m.Content},
			},
		})
	}
	if len(contents) == 0 {
		contents = append(contents, map[string]any{
			"role":  "user",
			"parts": []map[string]string{{"text": "Hello"}},
		})
	}

	body := map[string]any{
		"contents": contents,
	}
	if len(sysParts) > 0 {
		body["system_instruction"] = map[string]any{
			"parts": []map[string]string{{"text": strings.Join(sysParts, "\n\n")}},
		}
	}
	genCfg := map[string]any{}
	if req.Temperature > 0 {
		genCfg["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		genCfg["maxOutputTokens"] = req.MaxTokens
	}
	if len(genCfg) > 0 {
		body["generationConfig"] = genCfg
	}
	return body
}

type geminiGenerateResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func extractGeminiText(r geminiGenerateResponse) string {
	if len(r.Candidates) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, p := range r.Candidates[0].Content.Parts {
		sb.WriteString(p.Text)
	}
	return sb.String()
}

func (s *Service) geminiChat(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	endpoint := geminiEndpoint(cfg.Provider.BaseURL, cfg.ModelID, "generateContent")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.geminiHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, buildGeminiPayload(req))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed geminiGenerateResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode gemini response: %v", contracts.ErrUpstreamLLM, err)
	}
	if len(parsed.Candidates) == 0 {
		return nil, fmt.Errorf("%w: gemini returned no candidates", contracts.ErrUpstreamLLM)
	}

	out := &contracts.ChatResponse{
		Content:    extractGeminiText(parsed),
		ModelID:    cfg.ModelID,
		ProviderID: cfg.Provider.ID,
	}
	if parsed.UsageMetadata != nil {
		out.PromptTokens = parsed.UsageMetadata.PromptTokenCount
		out.CompletionTokens = parsed.UsageMetadata.CandidatesTokenCount
		out.TotalTokens = parsed.UsageMetadata.TotalTokenCount
	}
	return finalizeChatTokens(out, req), nil
}

func (s *Service) geminiChatStream(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	endpoint := geminiEndpoint(cfg.Provider.BaseURL, cfg.ModelID, "streamGenerateContent?alt=sse")
	headers := s.geminiHeaders(cfg.APIKey)
	headers["Accept"] = "text/event-stream"

	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, headers, cfg.Provider.CustomHeaders, buildGeminiPayload(req))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	out := &contracts.ChatResponse{
		ModelID:    cfg.ModelID,
		ProviderID: cfg.Provider.ID,
	}
	var content strings.Builder
	scanner := newLargeScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}

		var chunk geminiGenerateResponse
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.UsageMetadata != nil {
			out.PromptTokens = chunk.UsageMetadata.PromptTokenCount
			out.CompletionTokens = chunk.UsageMetadata.CandidatesTokenCount
			out.TotalTokens = chunk.UsageMetadata.TotalTokenCount
		}
		if delta := extractGeminiText(chunk); delta != "" {
			content.WriteString(delta)
			if onDelta != nil {
				if err := onDelta(delta); err != nil {
					out.Content = content.String()
					return finalizeChatTokens(out, req), err
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: read gemini stream: %v", contracts.ErrUpstreamLLM, err)
	}

	out.Content = content.String()
	return finalizeChatTokens(out, req), nil
}

func (s *Service) geminiEmbed(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	endpoint := geminiEndpoint(cfg.Provider.BaseURL, cfg.ModelID, "embedContent")
	fullModel := cfg.ModelID
	if !strings.HasPrefix(fullModel, "models/") {
		fullModel = "models/" + fullModel
	}

	vectors := make([][]float32, 0, len(texts))
	promptTokens := 0
	for _, text := range texts {
		body := map[string]any{
			"model": fullModel,
			"content": map[string]any{
				"parts": []map[string]string{{"text": text}},
			},
		}
		resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.geminiHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, body)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err := parseUpstreamHTTPError(resp)
			_ = resp.Body.Close()
			return nil, err
		}
		var parsed struct {
			Embedding struct {
				Values []float32 `json:"values"`
			} `json:"embedding"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&parsed)
		_ = resp.Body.Close()
		if decErr != nil {
			return nil, fmt.Errorf("%w: decode gemini embedding: %v", contracts.ErrUpstreamLLM, decErr)
		}
		if len(parsed.Embedding.Values) == 0 {
			return nil, fmt.Errorf("%w: gemini returned empty embedding vector", contracts.ErrUpstreamLLM)
		}
		vectors = append(vectors, parsed.Embedding.Values)
		promptTokens += estimateTokens(text)
	}

	return &embedResult{
		Vectors:      vectors,
		ModelID:      cfg.ModelID,
		PromptTokens: promptTokens,
	}, nil
}

// ==================== 4. Ollama Local Adapter ====================

func ollamaEndpoint(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultBaseURLForProtocol(model.LLMProtocolOllama)
	}
	if strings.HasSuffix(base, suffix) {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/api") && strings.HasPrefix(suffix, "/api/") {
		return base + strings.TrimPrefix(suffix, "/api")
	}
	return base + suffix
}

func (s *Service) ollamaHeaders(apiKey string) map[string]string {
	h := map[string]string{}
	if strings.TrimSpace(apiKey) != "" {
		h["Authorization"] = "Bearer " + strings.TrimSpace(apiKey)
	}
	return h
}

func buildOllamaChatPayload(cfg providerCallConfig, req contracts.ChatRequest, stream bool) map[string]any {
	body := map[string]any{
		"model":    cfg.ModelID,
		"messages": buildUnifiedMessages(req),
		"stream":   stream,
	}
	opts := map[string]any{}
	if req.Temperature > 0 {
		opts["temperature"] = req.Temperature
	}
	if req.MaxTokens > 0 {
		opts["num_predict"] = req.MaxTokens
	}
	if len(opts) > 0 {
		body["options"] = opts
	}
	return body
}

type ollamaChatChunk struct {
	Model   string `json:"model"`
	Message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"message"`
	Done            bool   `json:"done"`
	PromptEvalCount int    `json:"prompt_eval_count"`
	EvalCount       int    `json:"eval_count"`
	Error           string `json:"error"`
}

func (s *Service) ollamaChat(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	endpoint := ollamaEndpoint(cfg.Provider.BaseURL, "/api/chat")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.ollamaHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, buildOllamaChatPayload(cfg, req, false))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed ollamaChatChunk
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode ollama response: %v", contracts.ErrUpstreamLLM, err)
	}
	if strings.TrimSpace(parsed.Error) != "" {
		return nil, fmt.Errorf("%w: %s", contracts.ErrUpstreamLLM, parsed.Error)
	}

	modelID := cfg.ModelID
	if strings.TrimSpace(parsed.Model) != "" {
		modelID = strings.TrimSpace(parsed.Model)
	}
	return finalizeChatTokens(&contracts.ChatResponse{
		Content:          parsed.Message.Content,
		ModelID:          modelID,
		ProviderID:       cfg.Provider.ID,
		PromptTokens:     parsed.PromptEvalCount,
		CompletionTokens: parsed.EvalCount,
		TotalTokens:      parsed.PromptEvalCount + parsed.EvalCount,
	}, req), nil
}

func (s *Service) ollamaChatStream(ctx context.Context, cfg providerCallConfig, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	endpoint := ollamaEndpoint(cfg.Provider.BaseURL, "/api/chat")
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.ollamaHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, buildOllamaChatPayload(cfg, req, true))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	out := &contracts.ChatResponse{
		ModelID:    cfg.ModelID,
		ProviderID: cfg.Provider.ID,
	}
	var content strings.Builder
	scanner := newLargeScanner(resp.Body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var chunk ollamaChatChunk
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			continue
		}
		if strings.TrimSpace(chunk.Error) != "" {
			return nil, fmt.Errorf("%w: %s", contracts.ErrUpstreamLLM, chunk.Error)
		}
		if strings.TrimSpace(chunk.Model) != "" {
			out.ModelID = strings.TrimSpace(chunk.Model)
		}
		if chunk.Message.Content != "" {
			content.WriteString(chunk.Message.Content)
			if onDelta != nil {
				if err := onDelta(chunk.Message.Content); err != nil {
					out.Content = content.String()
					return finalizeChatTokens(out, req), err
				}
			}
		}
		if chunk.Done {
			out.PromptTokens = chunk.PromptEvalCount
			out.CompletionTokens = chunk.EvalCount
			out.TotalTokens = chunk.PromptEvalCount + chunk.EvalCount
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: read ollama stream: %v", contracts.ErrUpstreamLLM, err)
	}

	out.Content = content.String()
	return finalizeChatTokens(out, req), nil
}

func (s *Service) ollamaEmbed(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	endpoint := ollamaEndpoint(cfg.Provider.BaseURL, "/api/embed")
	body := map[string]any{
		"model": cfg.ModelID,
		"input": texts,
	}
	resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.ollamaHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return s.ollamaLegacyEmbeddings(ctx, cfg, texts)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseUpstreamHTTPError(resp)
	}

	var parsed struct {
		Model           string      `json:"model"`
		Embeddings      [][]float32 `json:"embeddings"`
		Embedding       []float32   `json:"embedding"`
		PromptEvalCount int         `json:"prompt_eval_count"`
		Error           string      `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: decode ollama embed response: %v", contracts.ErrUpstreamLLM, err)
	}
	if strings.TrimSpace(parsed.Error) != "" {
		return nil, fmt.Errorf("%w: %s", contracts.ErrUpstreamLLM, parsed.Error)
	}

	vectors := parsed.Embeddings
	if len(vectors) == 0 && len(parsed.Embedding) > 0 && len(texts) == 1 {
		vectors = [][]float32{parsed.Embedding}
	}
	if len(vectors) != len(texts) {
		return nil, fmt.Errorf("%w: ollama embeddings count mismatch: expected %d, got %d", contracts.ErrUpstreamLLM, len(texts), len(vectors))
	}

	modelID := cfg.ModelID
	if strings.TrimSpace(parsed.Model) != "" {
		modelID = strings.TrimSpace(parsed.Model)
	}
	promptTokens := parsed.PromptEvalCount
	if promptTokens <= 0 {
		for _, t := range texts {
			promptTokens += estimateTokens(t)
		}
	}
	return &embedResult{
		Vectors:      vectors,
		ModelID:      modelID,
		PromptTokens: promptTokens,
	}, nil
}

func (s *Service) ollamaLegacyEmbeddings(ctx context.Context, cfg providerCallConfig, texts []string) (*embedResult, error) {
	endpoint := ollamaEndpoint(cfg.Provider.BaseURL, "/api/embeddings")
	vectors := make([][]float32, 0, len(texts))
	promptTokens := 0

	for _, text := range texts {
		body := map[string]any{
			"model":  cfg.ModelID,
			"prompt": text,
		}
		resp, err := s.doJSONRequest(ctx, http.MethodPost, endpoint, s.ollamaHeaders(cfg.APIKey), cfg.Provider.CustomHeaders, body)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err := parseUpstreamHTTPError(resp)
			_ = resp.Body.Close()
			return nil, err
		}
		var parsed struct {
			Embedding []float32 `json:"embedding"`
			Error     string    `json:"error"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&parsed)
		_ = resp.Body.Close()
		if decErr != nil {
			return nil, fmt.Errorf("%w: decode legacy ollama embeddings: %v", contracts.ErrUpstreamLLM, decErr)
		}
		if strings.TrimSpace(parsed.Error) != "" {
			return nil, fmt.Errorf("%w: %s", contracts.ErrUpstreamLLM, parsed.Error)
		}
		if len(parsed.Embedding) == 0 {
			return nil, fmt.Errorf("%w: legacy ollama returned empty embedding", contracts.ErrUpstreamLLM)
		}
		vectors = append(vectors, parsed.Embedding)
		promptTokens += estimateTokens(text)
	}

	return &embedResult{
		Vectors:      vectors,
		ModelID:      cfg.ModelID,
		PromptTokens: promptTokens,
	}, nil
}
