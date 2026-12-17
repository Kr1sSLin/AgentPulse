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

// AntigravityAdapter incrementally parses Antigravity brain transcript.jsonl logs
// and records sibling markdown artifact filenames as session metadata.
type AntigravityAdapter struct{}

func NewAntigravityAdapter() *AntigravityAdapter {
	return &AntigravityAdapter{}
}

func (a *AntigravityAdapter) Name() string {
	return config.AgentAntigravity
}

func (a *AntigravityAdapter) DefaultWatchPaths(goos string) []string {
	return config.DefaultAdapterWatchPaths(config.AgentAntigravity, goos)
}

func (a *AntigravityAdapter) ScanAndParseDelta(paths []string, cursors CursorStore) ([]SessionDelta, error) {
	files := discoverAntigravityTranscripts(paths)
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

		convDir, convID := resolveAntigravityConvDir(filePath)
		artifacts := listAntigravityArtifacts(convDir)

		delta := parseAntigravityBytes(filePath, convID, artifacts, raw, startOffset, newOffset, lastSeq)
		if delta.LocalPath == "" && startOffset > 0 {
			delta.LocalPath = peekAntigravityCwd(filePath)
		}
		deltas = append(deltas, delta)
	}

	return deltas, nil
}

func discoverAntigravityTranscripts(paths []string) []string {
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
			if filepath.Base(root) == "transcript.jsonl" {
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
			if d.Name() != "transcript.jsonl" {
				return nil
			}
			// Prefer standard <conv_id>/.system_generated/logs/transcript.jsonl layout.
			slashed := filepath.ToSlash(p)
			if !strings.HasSuffix(slashed, "/.system_generated/logs/transcript.jsonl") {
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

func resolveAntigravityConvDir(transcriptPath string) (convDir string, convID string) {
	// <brain>/<conv_id>/.system_generated/logs/transcript.jsonl
	logsDir := filepath.Dir(transcriptPath)
	sysGenDir := filepath.Dir(logsDir)
	convDir = filepath.Dir(sysGenDir)
	convID = filepath.Base(convDir)
	if convID == "" || convID == "." || convID == string(filepath.Separator) {
		convID = strings.TrimSuffix(filepath.Base(transcriptPath), filepath.Ext(transcriptPath))
	}
	return convDir, convID
}

func listAntigravityArtifacts(convDir string) []string {
	entries, err := os.ReadDir(convDir)
	if err != nil {
		return nil
	}
	var artifacts []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			artifacts = append(artifacts, e.Name())
		}
	}
	sort.Strings(artifacts)
	return artifacts
}

func peekAntigravityCwd(filePath string) string {
	for _, line := range peekHeadLines(filePath, 16*1024) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		if cwd := extractAntigravityCwd(obj); cwd != "" {
			return cwd
		}
	}
	return ""
}

func extractAntigravityCwd(obj map[string]any) string {
	if cwd := stringFromMap(obj, "cwd", "workspace", "working_dir", "workingDirectory", "project_path", "repo_path"); cwd != "" {
		return cwd
	}
	for _, nestedKey := range []string{"metadata", "context", "session", "payload"} {
		if nested, ok := obj[nestedKey].(map[string]any); ok {
			if cwd := stringFromMap(nested, "cwd", "workspace", "working_dir", "workingDirectory", "project_path"); cwd != "" {
				return cwd
			}
		}
	}
	return ""
}

func parseAntigravityBytes(filePath, convID string, artifacts []string, raw []byte, startOffset, newOffset int64, lastSeq int) SessionDelta {
	fallbackTS := fileModTimeOrNow(filePath)
	delta := SessionDelta{
		AgentType:         config.AgentAntigravity,
		ExternalSessionID: convID,
		FilePath:          normalizedFileKey(filePath),
		Filename:          filepath.Base(filePath),
		ArtifactFiles:     artifacts,
		RawOffset:         startOffset,
		RawBytes:          raw,
		NewOffset:         newOffset,
		NewLastSeq:        lastSeq,
		Messages:          []NormalizedMessage{},
	}

	seq := lastSeq
	var startedAt, lastActiveAt time.Time

	for _, line := range splitNonEmptyLines(raw) {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			// Skip malformed lines tolerantly.
			continue
		}

		if delta.LocalPath == "" {
			delta.LocalPath = extractAntigravityCwd(obj)
		}
		if delta.Title == "" {
			if t := stringFromMap(obj, "title", "conversation_title", "summary"); t != "" {
				delta.Title = deriveTitle("", t)
			}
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

		msgs := extractAntigravityMessages(obj, ts)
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

	if delta.Title == "" && len(artifacts) > 0 {
		delta.Title = "Antigravity: " + strings.Join(artifacts, ", ")
	}
	return delta
}

func extractRecordTimestamp(obj map[string]any) time.Time {
	for _, k := range []string{"timestamp", "created_at", "createdAt", "time", "ts"} {
		if v, ok := obj[k]; ok {
			if ts := parseTimestamp(v); !ts.IsZero() {
				return ts
			}
		}
	}
	if nested, ok := obj["metadata"].(map[string]any); ok {
		for _, k := range []string{"timestamp", "created_at", "createdAt"} {
			if v, ok := nested[k]; ok {
				if ts := parseTimestamp(v); !ts.IsZero() {
					return ts
				}
			}
		}
	}
	return time.Time{}
}

func extractAntigravityMessages(obj map[string]any, ts time.Time) []NormalizedMessage {
	var out []NormalizedMessage

	// Unwrap nested "message" object if top-level is an envelope.
	msgObj := obj
	if inner, ok := obj["message"].(map[string]any); ok {
		msgObj = inner
	}

	rawRole := stringFromMap(msgObj, "role", "author", "sender", "type", "kind")
	if rawRole == "" {
		rawRole = stringFromMap(obj, "role", "author", "sender", "type", "kind", "event_type")
	}
	role := normalizeRole(rawRole)

	// Explicit tool result / tool call record.
	toolName := stringFromMap(msgObj, "tool_name", "toolName", "name", "function_name")
	if toolName == "" {
		toolName = stringFromMap(obj, "tool_name", "toolName", "function_name")
	}

	// Check for Gemini/AGY-style "parts" array.
	if parts, ok := msgObj["parts"].([]any); ok && len(parts) > 0 {
		var textParts []string
		for _, p := range parts {
			pm, ok := p.(map[string]any)
			if !ok {
				if s, ok := p.(string); ok && strings.TrimSpace(s) != "" {
					textParts = append(textParts, s)
				}
				continue
			}
			if txt := stringFromMap(pm, "text"); txt != "" {
				textParts = append(textParts, txt)
			}
			if fc, ok := pm["functionCall"].(map[string]any); ok {
				fn := stringFromMap(fc, "name")
				args := anyToCompactString(fc["args"])
				preview, summary, collapsed := CollapseToolOutput(fn, args)
				out = append(out, NormalizedMessage{
					Role:        "tool",
					ContentText: preview,
					ToolName:    fn,
					ToolSummary: summary,
					IsCollapsed: collapsed,
					Timestamp:   ts,
				})
			}
			if fr, ok := pm["functionResponse"].(map[string]any); ok {
				fn := stringFromMap(fr, "name")
				resp := anyToCompactString(fr["response"])
				preview, summary, collapsed := CollapseToolOutput(fn, resp)
				out = append(out, NormalizedMessage{
					Role:        "tool",
					ContentText: preview,
					ToolName:    fn,
					ToolSummary: summary,
					IsCollapsed: collapsed,
					Timestamp:   ts,
				})
			}
		}
		if len(textParts) > 0 {
			r := role
			if r == "" {
				r = "assistant"
			}
			out = append([]NormalizedMessage{{
				Role:        r,
				ContentText: strings.Join(textParts, "\n"),
				Timestamp:   ts,
			}}, out...)
		}
	}

	// Handle direct content/text/output/result if parts didn't already capture it.
	if len(out) == 0 {
		if role == "tool" || toolName != "" && (msgObj["output"] != nil || msgObj["result"] != nil || msgObj["tool_output"] != nil || obj["output"] != nil || obj["result"] != nil || obj["tool_output"] != nil) {
			var content string
			for _, k := range []string{"tool_output", "output", "result", "content", "text", "error", "arguments", "args"} {
				if v, ok := msgObj[k]; ok && v != nil {
					content = anyToCompactString(v)
					break
				}
				if v, ok := obj[k]; ok && v != nil {
					content = anyToCompactString(v)
					break
				}
			}
			if strings.TrimSpace(content) != "" || toolName != "" {
				preview, summary, collapsed := CollapseToolOutput(toolName, content)
				out = append(out, NormalizedMessage{
					Role:        "tool",
					ContentText: preview,
					ToolName:    toolName,
					ToolSummary: summary,
					IsCollapsed: collapsed,
					Timestamp:   ts,
				})
			}
		} else {
			var content string
			for _, k := range []string{"content", "text", "body", "message"} {
				if v, ok := msgObj[k]; ok && v != nil {
					if _, isMap := v.(map[string]any); isMap && k == "message" {
						continue
					}
					content = anyToCompactString(v)
					if strings.TrimSpace(content) != "" {
						break
					}
				}
			}
			if strings.TrimSpace(content) != "" {
				r := role
				if r == "" {
					r = "assistant"
				}
				out = append(out, NormalizedMessage{
					Role:        r,
					ContentText: content,
					Timestamp:   ts,
				})
			}
		}
	}

	// Also emit any explicit tool_calls array attached to an assistant turn.
	if tcRaw, ok := msgObj["tool_calls"].([]any); ok {
		for _, tc := range tcRaw {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			fn := stringFromMap(tcm, "name", "tool_name")
			args := tcm["arguments"]
			if args == nil {
				args = tcm["args"]
			}
			if args == nil {
				args = tcm["input"]
			}
			if fnObj, ok := tcm["function"].(map[string]any); ok {
				if fn == "" {
					fn = stringFromMap(fnObj, "name")
				}
				if args == nil {
					args = fnObj["arguments"]
				}
			}
			content := anyToCompactString(args)
			preview, summary, collapsed := CollapseToolOutput(fn, content)
			out = append(out, NormalizedMessage{
				Role:        "tool",
				ContentText: preview,
				ToolName:    fn,
				ToolSummary: summary,
				IsCollapsed: collapsed,
				Timestamp:   ts,
			})
		}
	}

	return out
}
