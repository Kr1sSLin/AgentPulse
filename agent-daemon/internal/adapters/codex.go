package adapters

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentpulse/agent-daemon/internal/config"
)

// CodexAdapter incrementally parses Codex CLI rollout-*.jsonl session logs under ~/.codex/sessions/**.
type CodexAdapter struct{}

func NewCodexAdapter() *CodexAdapter {
	return &CodexAdapter{}
}

func (a *CodexAdapter) Name() string {
	return config.AgentCodex
}

func (a *CodexAdapter) DefaultWatchPaths(goos string) []string {
	return config.DefaultAdapterWatchPaths(config.AgentCodex, goos)
}

func (a *CodexAdapter) ScanAndParseDelta(paths []string, cursors CursorStore) ([]SessionDelta, error) {
	files := discoverJSONLFiles(paths, func(name string) bool {
		lower := strings.ToLower(name)
		return strings.HasPrefix(lower, "rollout-") && strings.HasSuffix(lower, ".jsonl")
	})
	deltas := make([]SessionDelta, 0, len(files))

	for _, filePath := range files {
		key := normalizedFileKey(filePath)
		prevOffset, lastSeq, err := getCursorSafe(cursors, key)
		if err != nil {
			continue
		}

		raw, startOffset, newOffset, rotated, err := readIncrementalBytes(filePath, prevOffset)
		if err != nil || len(raw) == 0 {
			continue
		}
		if rotated {
			lastSeq = 0
		}

		delta := parseCodexBytes(filePath, raw, startOffset, newOffset, lastSeq)
		if (delta.ExternalSessionID == "" || delta.LocalPath == "") && startOffset > 0 {
			peekID, peekCwd := peekCodexMeta(filePath)
			if delta.ExternalSessionID == "" && peekID != "" {
				delta.ExternalSessionID = peekID
			}
			if delta.LocalPath == "" && peekCwd != "" {
				delta.LocalPath = peekCwd
			}
		}
		if delta.ExternalSessionID == "" {
			delta.ExternalSessionID = strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath))
		}
		deltas = append(deltas, delta)
	}

	return deltas, nil
}

func peekCodexMeta(filePath string) (sessionID, cwd string) {
	for _, line := range peekHeadLines(filePath, 16*1024) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		if payload, ok := obj["payload"].(map[string]any); ok {
			if sessionID == "" {
				sessionID = stringFromMap(payload, "id", "session_id")
			}
			if cwd == "" {
				cwd = stringFromMap(payload, "cwd", "working_directory")
			}
		}
		if sessionID == "" {
			sessionID = stringFromMap(obj, "id", "session_id")
		}
		if cwd == "" {
			cwd = stringFromMap(obj, "cwd", "working_directory")
		}
		if sessionID != "" && cwd != "" {
			break
		}
	}
	return sessionID, cwd
}

func parseCodexBytes(filePath string, raw []byte, startOffset, newOffset int64, lastSeq int) SessionDelta {
	fallbackTS := fileModTimeOrNow(filePath)
	delta := SessionDelta{
		AgentType:  config.AgentCodex,
		FilePath:   normalizedFileKey(filePath),
		Filename:   filepath.Base(filePath),
		RawOffset:  startOffset,
		RawBytes:   raw,
		NewOffset:  newOffset,
		NewLastSeq: lastSeq,
		Messages:   []NormalizedMessage{},
	}

	seq := lastSeq
	var startedAt, lastActiveAt time.Time
	callIDToName := make(map[string]string)

	// Codex CLI may emit both response_item(message) and event_msg(user_message/agent_message)
	// for the same turn; deduplicate identical adjacent turns within 2 seconds.
	appendDeduped := func(m NormalizedMessage) {
		if n := len(delta.Messages); n > 0 {
			prev := delta.Messages[n-1]
			if prev.Role == m.Role && prev.Role != "tool" && prev.ContentText == m.ContentText {
				diff := m.Timestamp.Sub(prev.Timestamp)
				if diff < 0 {
					diff = -diff
				}
				if diff <= 2*time.Second {
					return
				}
			}
		}
		seq++
		m.Seq = seq
		m.ID = NewULID()
		if m.Role == "user" && delta.Title == "" {
			delta.Title = deriveTitle(delta.Title, m.ContentText)
		}
		delta.Messages = append(delta.Messages, m)
	}

	for _, line := range splitNonEmptyLines(raw) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			// Skip malformed lines gracefully.
			continue
		}

		ts := extractRecordTimestamp(obj)
		if ts.IsZero() {
			ts = fallbackTS
		}
		if startedAt.IsZero() || ts.Before(startedAt) {
			startedAt = ts
		}
		if lastActiveAt.IsZero() || ts.After(lastActiveAt) {
			lastActiveAt = ts
		}

		topType := strings.ToLower(stringFromMap(obj, "type"))
		payload, _ := obj["payload"].(map[string]any)

		switch topType {
		case "session_meta", "turn_context":
			src := obj
			if payload != nil {
				src = payload
			}
			if delta.ExternalSessionID == "" {
				delta.ExternalSessionID = stringFromMap(src, "id", "session_id")
			}
			if delta.LocalPath == "" {
				delta.LocalPath = stringFromMap(src, "cwd", "working_directory")
			}
			continue

		case "response_item":
			if payload == nil {
				continue
			}
			if delta.LocalPath == "" {
				delta.LocalPath = stringFromMap(payload, "cwd")
			}
			for _, m := range parseCodexItem(payload, ts, callIDToName) {
				appendDeduped(m)
			}

		case "event_msg":
			if payload == nil {
				continue
			}
			evType := strings.ToLower(stringFromMap(payload, "type"))
			switch evType {
			case "user_message":
				txt := stringFromMap(payload, "message", "text", "content")
				if txt != "" {
					appendDeduped(NormalizedMessage{
						Role:        "user",
						ContentText: txt,
						Timestamp:   ts,
					})
				}
			case "agent_message":
				txt := stringFromMap(payload, "message", "text", "content")
				if txt != "" {
					appendDeduped(NormalizedMessage{
						Role:        "assistant",
						ContentText: txt,
						Timestamp:   ts,
					})
				}
			case "exec_command_end":
				cmd := stringFromMap(payload, "command", "call_id")
				outStr := stringFromMap(payload, "formatted_output", "aggregated_output", "stdout", "output")
				if outStr != "" {
					preview, summary, collapsed := CollapseToolOutput("shell", outStr)
					if cmd != "" && !collapsed {
						summary = "shell: " + firstNonEmptyLine(cmd, 100)
					}
					appendDeduped(NormalizedMessage{
						Role:        "tool",
						ContentText: preview,
						ToolName:    "shell",
						ToolSummary: summary,
						IsCollapsed: collapsed,
						Timestamp:   ts,
					})
				}
			}

		case "message", "function_call", "function_call_output", "custom_tool_call", "custom_tool_call_output":
			if delta.LocalPath == "" {
				delta.LocalPath = stringFromMap(obj, "cwd")
			}
			for _, m := range parseCodexItem(obj, ts, callIDToName) {
				appendDeduped(m)
			}

		default:
			// Early rollout headers sometimes omit "type" and only carry id/cwd/timestamp.
			if delta.ExternalSessionID == "" {
				delta.ExternalSessionID = stringFromMap(obj, "id", "session_id")
			}
			if delta.LocalPath == "" {
				delta.LocalPath = stringFromMap(obj, "cwd", "working_directory")
			}
		}
	}

	if startedAt.IsZero() {
		startedAt = fallbackTS
	}
	if lastActiveAt.IsZero() {
		lastActiveAt = startedAt
	}
	delta.StartedAt = startedAt
	delta.LastActiveAt = lastActiveAt
	delta.NewLastSeq = seq
	return delta
}

func parseCodexItem(item map[string]any, ts time.Time, callIDToName map[string]string) []NormalizedMessage {
	itemType := strings.ToLower(stringFromMap(item, "type"))
	switch itemType {
	case "message":
		role := normalizeRole(stringFromMap(item, "role"))
		if role == "" {
			role = "assistant"
		}
		text := anyToCompactString(item["content"])
		if strings.TrimSpace(text) == "" {
			text = stringFromMap(item, "text")
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []NormalizedMessage{{
			Role:        role,
			ContentText: text,
			Timestamp:   ts,
		}}

	case "function_call", "custom_tool_call":
		name := stringFromMap(item, "name")
		callID := stringFromMap(item, "call_id", "id")
		if callID != "" && name != "" {
			callIDToName[callID] = name
		}
		args := anyToCompactString(item["arguments"])
		if args == "" {
			args = anyToCompactString(item["input"])
		}
		preview, summary, collapsed := CollapseToolOutput(name, args)
		if !collapsed && name != "" {
			summary = "call " + name
		}
		return []NormalizedMessage{{
			Role:        "tool",
			ContentText: preview,
			ToolName:    name,
			ToolSummary: summary,
			IsCollapsed: collapsed,
			Timestamp:   ts,
		}}

	case "function_call_output", "custom_tool_call_output":
		callID := stringFromMap(item, "call_id")
		name := callIDToName[callID]
		if name == "" {
			name = stringFromMap(item, "name")
		}
		if name == "" {
			name = "tool"
		}
		output := anyToCompactString(item["output"])
		preview, summary, collapsed := CollapseToolOutput(name, output)
		return []NormalizedMessage{{
			Role:        "tool",
			ContentText: preview,
			ToolName:    name,
			ToolSummary: summary,
			IsCollapsed: collapsed,
			Timestamp:   ts,
		}}
	}
	return nil
}
