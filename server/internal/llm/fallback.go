package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

const (
	fallbackMaxBatchSessions = 5
	fallbackMaxMessagesFetch = 200
	fallbackMaxTranscriptLen = 14000
)

type fallbackCandidate struct {
	ID                string
	ExternalSessionID string
	DeviceID          string
	ProjectID         string
	AgentType         string
	Title             string
	LastActiveAt      string
}

type fallbackSummaryPayload struct {
	Summary        string   `json:"summary"`
	CompletedItems []string `json:"completed_items"`
	NextSteps      []string `json:"next_steps"`
	Blockers       []string `json:"blockers"`
	TouchedFiles   []string `json:"touched_files"`
}

const fallbackSystemPrompt = `You are a concise engineering handoff summarizer for AgentPulse.
Given an AI coding session transcript, return ONLY a valid JSON object with the exact schema:
{
  "summary": "concise summary of what happened in the session",
  "completed_items": ["completed item 1"],
  "next_steps": ["next step 1"],
  "blockers": ["blocker 1 if any"],
  "touched_files": ["relative/path/to/file.go"]
}
Do not wrap the JSON in explanations. Keep arrays empty [] when there are no items.`

// RunFallbackSummaryPass scans silent sessions without handoff snapshots and generates LLM fallback handoffs
// when fallback_summary_enabled is active and the summary model slot is configured.
func (s *Service) RunFallbackSummaryPass(ctx context.Context) (int, error) {
	if s.store == nil {
		return 0, nil
	}
	sysCfg := s.store.GetSystemSettings(ctx)
	if !sysCfg.FallbackSummaryEnabled || !s.HasSlot(ctx, model.LLMSlotSummary) {
		return 0, nil
	}

	thresholdSec := sysCfg.FallbackSilenceThresholdSec
	if thresholdSec <= 0 {
		thresholdSec = 1800
	}
	cutoff := time.Now().UTC().Add(-time.Duration(thresholdSec) * time.Second).Format(time.RFC3339)

	candidates, err := s.listFallbackCandidates(ctx, cutoff, fallbackMaxBatchSessions)
	if err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	generated := 0
	var lastErr error

	for _, cand := range candidates {
		if ctx.Err() != nil {
			return generated, ctx.Err()
		}
		msgs, err := s.store.ListSessionMessages(ctx, cand.ID, 0, fallbackMaxMessagesFetch)
		if err != nil {
			lastErr = err
			continue
		}
		if len(msgs) < 2 {
			continue
		}

		transcript := formatSessionTranscript(cand, msgs, fallbackMaxTranscriptLen)
		resp, err := s.Chat(ctx, model.LLMSlotSummary, contracts.ChatRequest{
			SystemPrompt: fallbackSystemPrompt,
			Messages: []contracts.ChatMessage{
				{
					Role:    "user",
					Content: transcript,
				},
			},
			Temperature: 0.2,
			MaxTokens:   1024,
			Operation:   "fallback_summary",
		})
		if err != nil {
			lastErr = err
			continue
		}

		payload, ok := parseFallbackSummary(resp.Content)
		if !ok {
			continue
		}

		h, created, err := s.store.CreateHandoff(ctx, store.CreateHandoffInput{
			ProjectID:         cand.ProjectID,
			DeviceID:          cand.DeviceID,
			SessionID:         cand.ID,
			SessionExternalID: cand.ExternalSessionID,
			AgentType:         cand.AgentType,
			Source:            model.HandoffSourceLLMFallback,
			Summary:           payload.Summary,
			CompletedItems:    cleanStringSlice(payload.CompletedItems),
			NextSteps:         cleanStringSlice(payload.NextSteps),
			Blockers:          cleanStringSlice(payload.Blockers),
			TouchedFiles:      cleanStringSlice(payload.TouchedFiles),
		})
		if err != nil {
			lastErr = err
			continue
		}
		if created && h != nil {
			generated++
			if s.broker != nil {
				s.broker.Publish("handoff.created", h)
			}
		}
	}

	if generated == 0 && lastErr != nil {
		return 0, lastErr
	}
	return generated, nil
}

func (s *Service) listFallbackCandidates(ctx context.Context, cutoff string, limit int) ([]fallbackCandidate, error) {
	rows, err := s.store.DB().QueryContext(ctx, `
		SELECT s.id, s.external_session_id, s.device_id, s.project_id, s.agent_type, s.title, s.last_active_at
		FROM agent_sessions s
		WHERE s.last_active_at <= ?
		  AND s.message_count >= 2
		  AND s.project_id IS NOT NULL AND s.project_id != ''
		  AND NOT EXISTS (
		      SELECT 1 FROM handoff_snapshots h
		      WHERE h.session_id = s.id
		         OR (h.device_id = s.device_id
		             AND h.session_external_id != ''
		             AND h.session_external_id = s.external_session_id)
		  )
		ORDER BY s.last_active_at ASC, s.id ASC
		LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, fmt.Errorf("query fallback summary candidates: %w", err)
	}

	candidates := []fallbackCandidate{}
	for rows.Next() {
		var c fallbackCandidate
		if scanErr := rows.Scan(
			&c.ID, &c.ExternalSessionID, &c.DeviceID, &c.ProjectID,
			&c.AgentType, &c.Title, &c.LastActiveAt,
		); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		candidates = append(candidates, c)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	return candidates, nil
}

func formatSessionTranscript(cand fallbackCandidate, msgs []model.SessionMessage, maxChars int) string {
	var sb strings.Builder
	sb.WriteString("Session Metadata:\n")
	if cand.Title != "" {
		sb.WriteString("Title: ")
		sb.WriteString(cand.Title)
		sb.WriteByte('\n')
	}
	sb.WriteString("Agent: ")
	sb.WriteString(cand.AgentType)
	sb.WriteString("\nLast Active: ")
	sb.WriteString(cand.LastActiveAt)
	sb.WriteString("\n\nTranscript:\n")

	for _, m := range msgs {
		var line strings.Builder
		fmt.Fprintf(&line, "[#%d %s] ", m.Seq, m.Role)
		if strings.TrimSpace(m.ContentText) != "" {
			line.WriteString(strings.TrimSpace(m.ContentText))
		}
		if m.ToolName != "" || m.ToolSummary != "" {
			if strings.TrimSpace(m.ContentText) != "" {
				line.WriteString(" | ")
			}
			line.WriteString("tool=")
			line.WriteString(strings.TrimSpace(m.ToolName + " " + m.ToolSummary))
		}
		line.WriteByte('\n')

		if sb.Len()+line.Len() > maxChars {
			sb.WriteString("...(transcript truncated)...\n")
			break
		}
		sb.WriteString(line.String())
	}
	return sb.String()
}

func parseFallbackSummary(raw string) (fallbackSummaryPayload, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallbackSummaryPayload{}, false
	}

	candidates := []string{trimmed}
	if unfenced := stripMarkdownCodeFence(trimmed); unfenced != "" && unfenced != trimmed {
		candidates = append(candidates, unfenced)
	}
	if extracted := extractJSONObject(trimmed); extracted != "" {
		candidates = append(candidates, extracted)
	}

	for _, cand := range candidates {
		var p fallbackSummaryPayload
		if err := json.Unmarshal([]byte(cand), &p); err == nil {
			p.Summary = strings.TrimSpace(p.Summary)
			if p.Summary != "" {
				return p, true
			}
		}
	}

	// Graceful degradation: treat plain text output directly as summary.
	return fallbackSummaryPayload{
		Summary:        trimmed,
		CompletedItems: []string{},
		NextSteps:      []string{},
		Blockers:       []string{},
		TouchedFiles:   []string{},
	}, true
}

func stripMarkdownCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	idx := strings.IndexByte(s, '\n')
	if idx < 0 {
		return s
	}
	body := s[idx+1:]
	if end := strings.LastIndex(body, "```"); end >= 0 {
		body = body[:end]
	}
	return strings.TrimSpace(body)
}

func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return strings.TrimSpace(s[start : end+1])
	}
	return ""
}

func cleanStringSlice(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
