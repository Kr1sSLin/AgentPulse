package adapters

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentpulse/agent-daemon/internal/config"
)

// ClaudeCodeAdapter incrementally parses Claude Code JSONL transcripts under ~/.claude/projects/**.
type ClaudeCodeAdapter struct{}

func NewClaudeCodeAdapter() *ClaudeCodeAdapter {
	return &ClaudeCodeAdapter{}
}

func (a *ClaudeCodeAdapter) Name() string {
	return config.AgentClaudeCode
}

func (a *ClaudeCodeAdapter) DefaultWatchPaths(goos string) []string {
	return config.DefaultAdapterWatchPaths(config.AgentClaudeCode, goos)
}

func (a *ClaudeCodeAdapter) ScanAndParseDelta(paths []string, cursors CursorStore) ([]SessionDelta, error) {
	files := discoverJSONLFiles(paths, func(name string) bool {
		return strings.HasSuffix(strings.ToLower(name), ".jsonl") && !strings.HasPrefix(name, ".")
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

		delta := parseClaudeCodeBytes(filePath, raw, startOffset, newOffset, lastSeq)
		if (delta.ExternalSessionID == "" || delta.LocalPath == "") && startOffset > 0 {
			peekID, peekCwd := peekClaudeCodeMeta(filePath)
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

func discoverJSONLFiles(paths []string, matchName func(name string) bool) []string {
	seen := make(map[string]struct{})
	var result []string

	for _, root := range paths {
		root = config.ExpandPath(root)
		if root == "" {
			continue
		}
		st, err := os.Stat(root)
		if err != nil {
			continue
		}
		if !st.IsDir() {
			if matchName(filepath.Base(root)) {
				key := normalizedFileKey(root)
				if _, ok := seen[key]; !ok {
					seen[key] = struct{}{}
					result = append(result, key)
				}
			}
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if !matchName(d.Name()) {
				return nil
			}
			key := normalizedFileKey(p)
			if _, ok := seen[key]; !ok {
				seen[key] = struct{}{}
				result = append(result, key)
			}
			return nil
		})
	}
	sort.Strings(result)
	return result
}

func peekClaudeCodeMeta(filePath string) (sessionID, cwd string) {
	for _, line := range peekHeadLines(filePath, 16*1024) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		if sessionID == "" {
			sessionID = stringFromMap(obj, "sessionId", "session_id")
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

func parseClaudeCodeBytes(filePath string, raw []byte, startOffset, newOffset int64, lastSeq int) SessionDelta {
	fallbackTS := fileModTimeOrNow(filePath)
	delta := SessionDelta{
		AgentType:  config.AgentClaudeCode,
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
	toolUseNames := make(map[string]string)

	for _, line := range splitNonEmptyLines(raw) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}

		if delta.ExternalSessionID == "" {
			delta.ExternalSessionID = stringFromMap(obj, "sessionId", "session_id")
		}
		if delta.LocalPath == "" {
			delta.LocalPath = stringFromMap(obj, "cwd", "working_directory")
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

		entryType := strings.ToLower(stringFromMap(obj, "type"))
		if entryType == "summary" {
			summaryText := stringFromMap(obj, "summary", "content", "text")
			if summaryText != "" {
				if delta.Title == "" {
					delta.Title = deriveTitle("", summaryText)
				}
				seq++
				delta.Messages = append(delta.Messages, NormalizedMessage{
					ID:          NewULID(),
					Seq:         seq,
					Role:        "system",
					ContentText: summaryText,
					Timestamp:   ts,
				})
			}
			continue
		}

		// Extract role and content from either nested "message" or top-level record.
		var msgRole string
		var rawContent any
		if msgMap, ok := obj["message"].(map[string]any); ok {
			msgRole = normalizeRole(stringFromMap(msgMap, "role"))
			rawContent = msgMap["content"]
		}
		if msgRole == "" {
			msgRole = normalizeRole(stringFromMap(obj, "role", "type"))
		}
		if rawContent == nil {
			rawContent = obj["content"]
		}
		if rawContent == nil {
			rawContent = obj["text"]
		}
		if msgRole == "" || rawContent == nil {
			continue
		}

		msgs := parseClaudeContent(msgRole, rawContent, ts, toolUseNames)
		for _, m := range msgs {
			seq++
			m.Seq = seq
			m.ID = NewULID()
			if m.Role == "user" && delta.Title == "" {
				delta.Title = deriveTitle(delta.Title, m.ContentText)
			}
			delta.Messages = append(delta.Messages, m)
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

func parseClaudeContent(role string, rawContent any, ts time.Time, toolUseNames map[string]string) []NormalizedMessage {
	switch c := rawContent.(type) {
	case string:
		if strings.TrimSpace(c) == "" {
			return nil
		}
		return []NormalizedMessage{{
			Role:        role,
			ContentText: c,
			Timestamp:   ts,
		}}
	case []any:
		var out []NormalizedMessage
		var textBuf []string
		flushText := func() {
			if len(textBuf) == 0 {
				return
			}
			joined := strings.TrimSpace(strings.Join(textBuf, "\n"))
			textBuf = nil
			if joined != "" {
				out = append(out, NormalizedMessage{
					Role:        role,
					ContentText: joined,
					Timestamp:   ts,
				})
			}
		}

		for _, block := range c {
			bm, ok := block.(map[string]any)
			if !ok {
				if s, ok := block.(string); ok && strings.TrimSpace(s) != "" {
					textBuf = append(textBuf, s)
				}
				continue
			}
			bType := strings.ToLower(stringFromMap(bm, "type"))
			switch bType {
			case "text", "input_text", "output_text":
				if txt := stringFromMap(bm, "text"); txt != "" {
					textBuf = append(textBuf, txt)
				}
			case "tool_use":
				flushText()
				name := stringFromMap(bm, "name")
				id := stringFromMap(bm, "id")
				if id != "" && name != "" {
					toolUseNames[id] = name
				}
				inputStr := anyToCompactString(bm["input"])
				preview, summary, collapsed := CollapseToolOutput(name, inputStr)
				if !collapsed && name != "" {
					summary = "call " + name
				}
				out = append(out, NormalizedMessage{
					Role:        "tool",
					ContentText: preview,
					ToolName:    name,
					ToolSummary: summary,
					IsCollapsed: collapsed,
					Timestamp:   ts,
				})
			case "tool_result":
				flushText()
				toolUseID := stringFromMap(bm, "tool_use_id")
				name := toolUseNames[toolUseID]
				if name == "" {
					name = stringFromMap(bm, "name")
				}
				if name == "" {
					name = "tool_result"
				}
				resultStr := anyToCompactString(bm["content"])
				preview, summary, collapsed := CollapseToolOutput(name, resultStr)
				out = append(out, NormalizedMessage{
					Role:        "tool",
					ContentText: preview,
					ToolName:    name,
					ToolSummary: summary,
					IsCollapsed: collapsed,
					Timestamp:   ts,
				})
			case "thinking":
				// Skip internal reasoning blocks to keep normalized conversation readable.
			default:
				if txt := stringFromMap(bm, "text", "content"); txt != "" {
					textBuf = append(textBuf, txt)
				}
			}
		}
		flushText()
		return out
	default:
		s := anyToCompactString(c)
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return []NormalizedMessage{{
			Role:        role,
			ContentText: s,
			Timestamp:   ts,
		}}
	}
}
