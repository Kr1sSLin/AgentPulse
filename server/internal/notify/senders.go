package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/model"
)

const (
	webhookUserAgent        = "AgentPulse-Webhook/1.0"
	maxWebhookResponseBytes = 4096
)

func (s *Service) deliverWebhook(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	switch ep.Kind {
	case model.WebhookKindNtfy:
		return s.sendNtfy(ctx, ep, secret, ev)
	case model.WebhookKindFeishu:
		return s.sendFeishu(ctx, ep, secret, ev)
	case model.WebhookKindDingTalk:
		return s.sendDingTalk(ctx, ep, secret, ev)
	case model.WebhookKindTelegram:
		return s.sendTelegram(ctx, ep, secret, ev)
	case model.WebhookKindGeneric:
		return s.sendGeneric(ctx, ep, secret, ev)
	default:
		return 0, fmt.Errorf("unsupported webhook kind %q", ep.Kind)
	}
}

func (s *Service) sendNtfy(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(ep.TargetURL), "/")
	if topic := strings.Trim(strings.TrimSpace(ep.ExtraConfig["topic"]), "/"); topic != "" {
		if !strings.HasSuffix(endpoint, "/"+topic) {
			endpoint = endpoint + "/" + topic
		}
	}

	bodyText := strings.TrimSpace(ev.Body)
	if bodyText == "" {
		bodyText = strings.TrimSpace(ev.Title)
	}
	if bodyText == "" {
		bodyText = "AgentPulse notification"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(bodyText))
	if err != nil {
		return 0, fmt.Errorf("build ntfy request: %w", err)
	}
	req.Header.Set("User-Agent", webhookUserAgent)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Title", sanitizeHeaderValue(firstNonEmpty(ev.Title, "AgentPulse")))
	req.Header.Set("Priority", resolveNtfyPriority(ev.Severity, ep.ExtraConfig["priority"]))
	req.Header.Set("Tags", resolveNtfyTags(ev.Severity, ep.ExtraConfig["tags"]))
	if strings.TrimSpace(secret) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(secret))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxWebhookResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, formatHTTPError("ntfy", resp.StatusCode, raw)
	}
	return resp.StatusCode, nil
}

func (s *Service) sendFeishu(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	payload := map[string]any{
		"msg_type": "text",
		"content": map[string]string{
			"text": formatPlainNotification(ev),
		},
	}
	if strings.TrimSpace(secret) != "" {
		ts := strconv.FormatInt(s.nowFunc().UTC().Unix(), 10)
		payload["timestamp"] = ts
		payload["sign"] = computeFeishuSign(ts, strings.TrimSpace(secret))
	}

	status, raw, err := s.postJSON(ctx, ep.TargetURL, payload, nil)
	if err != nil {
		return status, err
	}
	var respObj struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if json.Unmarshal(raw, &respObj) == nil && respObj.Code != 0 {
		return status, fmt.Errorf("feishu error code %d: %s", respObj.Code, strings.TrimSpace(respObj.Msg))
	}
	return status, nil
}

func (s *Service) sendDingTalk(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	endpoint := strings.TrimSpace(ep.TargetURL)
	if strings.TrimSpace(secret) != "" {
		u, err := url.Parse(endpoint)
		if err != nil {
			return 0, fmt.Errorf("parse dingtalk url: %w", err)
		}
		ts := strconv.FormatInt(s.nowFunc().UTC().UnixMilli(), 10)
		sign := computeDingTalkSign(ts, strings.TrimSpace(secret))
		q := u.Query()
		q.Set("timestamp", ts)
		q.Set("sign", sign)
		u.RawQuery = q.Encode()
		endpoint = u.String()
	}

	title := firstNonEmpty(ev.Title, "AgentPulse Notification")
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  formatMarkdownNotification(ev),
		},
	}

	status, raw, err := s.postJSON(ctx, endpoint, payload, nil)
	if err != nil {
		return status, err
	}
	var respObj struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if json.Unmarshal(raw, &respObj) == nil && respObj.ErrCode != 0 {
		return status, fmt.Errorf("dingtalk error code %d: %s", respObj.ErrCode, strings.TrimSpace(respObj.ErrMsg))
	}
	return status, nil
}

func (s *Service) sendTelegram(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	chatID := strings.TrimSpace(ep.ExtraConfig["chat_id"])
	if chatID == "" {
		return 0, errors.New("telegram extra_config.chat_id is required")
	}

	endpoint, err := resolveTelegramEndpoint(ep.TargetURL, strings.TrimSpace(secret))
	if err != nil {
		return 0, err
	}

	payload := map[string]any{
		"chat_id": chatID,
		"text":    formatPlainNotification(ev),
	}
	status, raw, err := s.postJSON(ctx, endpoint, payload, nil)
	if err != nil {
		return status, err
	}
	var respObj struct {
		OK          *bool  `json:"ok"`
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &respObj) == nil && respObj.OK != nil && !*respObj.OK {
		return status, fmt.Errorf("telegram error: %s", strings.TrimSpace(respObj.Description))
	}
	return status, nil
}

func (s *Service) sendGeneric(ctx context.Context, ep model.WebhookEndpoint, secret string, ev model.NotificationEvent) (int, error) {
	bodyBytes, err := json.Marshal(ev)
	if err != nil {
		return 0, fmt.Errorf("marshal notification event: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(ep.TargetURL), bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, fmt.Errorf("build generic webhook request: %w", err)
	}
	req.Header.Set("User-Agent", webhookUserAgent)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if ev.Kind != "" {
		req.Header.Set("X-AgentPulse-Event", sanitizeHeaderValue(ev.Kind))
	}
	if strings.TrimSpace(secret) != "" {
		req.Header.Set("X-AgentPulse-Signature", computeGenericSignature(strings.TrimSpace(secret), bodyBytes))
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxWebhookResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, formatHTTPError("generic", resp.StatusCode, raw)
	}
	return resp.StatusCode, nil
}

func (s *Service) postJSON(ctx context.Context, endpoint string, payload any, headers map[string]string) (int, []byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, fmt.Errorf("marshal webhook payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("User-Agent", webhookUserAgent)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	for k, v := range headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxWebhookResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, raw, formatHTTPError("webhook", resp.StatusCode, raw)
	}
	return resp.StatusCode, raw, nil
}

// ==================== Signature & Formatting Helpers ====================

// computeFeishuSign implements Feishu bot signing: base64(hmac_sha256(key=timestamp+"\n"+secret, msg="")).
func computeFeishuSign(timestamp, secret string) string {
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// computeDingTalkSign implements DingTalk bot signing: base64(hmac_sha256(key=secret, msg=timestamp+"\n"+secret)).
func computeDingTalkSign(timestampMs, secret string) string {
	stringToSign := timestampMs + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// computeGenericSignature computes "sha256=<hex(hmac_sha256(secret, body))>".
func computeGenericSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func resolveTelegramEndpoint(targetURL, secret string) (string, error) {
	trimmed := strings.TrimSpace(targetURL)
	if trimmed == "" {
		if secret == "" {
			return "", errors.New("telegram bot token (secret) is required when target_url is empty")
		}
		return "https://api.telegram.org/bot" + secret + "/sendMessage", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid telegram target_url: %w", err)
	}
	if u.Path == "" || u.Path == "/" {
		if secret == "" {
			return "", errors.New("telegram bot token (secret) is required for base telegram domain")
		}
		return strings.TrimRight(trimmed, "/") + "/bot" + secret + "/sendMessage", nil
	}
	// Custom full endpoint URL (e.g. local test server or pre-composed sendMessage URL).
	return trimmed, nil
}

func resolveNtfyPriority(severity, override string) string {
	if p := strings.TrimSpace(override); p != "" {
		return sanitizeHeaderValue(p)
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return "urgent"
	case "warning":
		return "high"
	default:
		return "default"
	}
}

func resolveNtfyTags(severity, override string) string {
	if t := strings.TrimSpace(override); t != "" {
		return sanitizeHeaderValue(t)
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return "rotating_light,agentpulse"
	case "warning":
		return "warning,agentpulse"
	default:
		return "bell,agentpulse"
	}
}

func formatPlainNotification(ev model.NotificationEvent) string {
	sev := strings.ToUpper(firstNonEmpty(ev.Severity, "info"))
	title := firstNonEmpty(ev.Title, "AgentPulse Notification")
	var sb strings.Builder
	fmt.Fprintf(&sb, "[AgentPulse][%s] %s", sev, title)
	if body := strings.TrimSpace(ev.Body); body != "" {
		sb.WriteByte('\n')
		sb.WriteString(body)
	}
	if ev.Kind != "" {
		fmt.Fprintf(&sb, "\nEvent: %s", ev.Kind)
	}
	if ev.CreatedAt != "" {
		fmt.Fprintf(&sb, " | Time: %s", ev.CreatedAt)
	}
	return sb.String()
}

func formatMarkdownNotification(ev model.NotificationEvent) string {
	sev := strings.ToUpper(firstNonEmpty(ev.Severity, "info"))
	title := firstNonEmpty(ev.Title, "AgentPulse Notification")
	var sb strings.Builder
	fmt.Fprintf(&sb, "### [%s] %s\n\n", sev, title)
	if body := strings.TrimSpace(ev.Body); body != "" {
		sb.WriteString(body)
		sb.WriteString("\n\n")
	}
	if ev.Kind != "" {
		fmt.Fprintf(&sb, "- **Event**: `%s`\n", ev.Kind)
	}
	if ev.CreatedAt != "" {
		fmt.Fprintf(&sb, "- **Time**: %s\n", ev.CreatedAt)
	} else {
		fmt.Fprintf(&sb, "- **Time**: %s\n", time.Now().UTC().Format(time.RFC3339))
	}
	return sb.String()
}

func sanitizeHeaderValue(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.TrimSpace(v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func formatHTTPError(channel string, statusCode int, body []byte) error {
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 256 {
		snippet = snippet[:256]
	}
	if snippet == "" {
		return fmt.Errorf("%s webhook returned HTTP %d", channel, statusCode)
	}
	return fmt.Errorf("%s webhook returned HTTP %d: %s", channel, statusCode, snippet)
}
