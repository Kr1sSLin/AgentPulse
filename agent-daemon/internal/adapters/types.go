package adapters

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
)

const (
	// MaxUncollapsedToolOutputChars is the threshold above which tool outputs
	// are collapsed with a concise summary and truncated preview.
	MaxUncollapsedToolOutputChars = 800
	collapsedPreviewChars         = 400
)

// CursorStore provides previously recorded file byte offsets and message sequence numbers.
type CursorStore interface {
	GetCursor(filePath string) (byteOffset int64, lastSeq int, err error)
}

// NormalizedMessage represents a unified agent conversation message matching sync_protocol.md.
type NormalizedMessage struct {
	ID          string    `json:"id"`
	Seq         int       `json:"seq"`
	Role        string    `json:"role"`
	ContentText string    `json:"content_text"`
	ToolName    string    `json:"tool_name"`
	ToolSummary string    `json:"tool_summary"`
	IsCollapsed bool      `json:"is_collapsed"`
	Timestamp   time.Time `json:"timestamp"`
}

// SessionDelta is an incremental slice of a local agent conversation log.
type SessionDelta struct {
	AgentType         string              `json:"agent_type"`
	ExternalSessionID string              `json:"external_session_id"`
	FilePath          string              `json:"file_path"`
	Filename          string              `json:"filename"`
	LocalPath         string              `json:"local_path"`
	Title             string              `json:"title"`
	ArtifactFiles     []string            `json:"artifact_files,omitempty"`
	StartedAt         time.Time           `json:"started_at"`
	LastActiveAt      time.Time           `json:"last_active_at"`
	Messages          []NormalizedMessage `json:"messages"`
	RawOffset         int64               `json:"raw_offset"`
	RawBytes          []byte              `json:"-"`
	NewOffset         int64               `json:"new_offset"`
	NewLastSeq        int                 `json:"new_last_seq"`
}

// AgentAdapter scans local log paths for a specific AI coding agent and emits incremental deltas.
type AgentAdapter interface {
	Name() string
	DefaultWatchPaths(goos string) []string
	ScanAndParseDelta(paths []string, cursors CursorStore) ([]SessionDelta, error)
}

var (
	ulidMu      sync.Mutex
	ulidEntropy = ulid.Monotonic(rand.Reader, 0)
)

// NewULID generates a strictly monotonic ULID string.
func NewULID() string {
	ulidMu.Lock()
	defer ulidMu.Unlock()
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), ulidEntropy).String()
}

// CollapseToolOutput truncates and marks verbose tool outputs (>800 chars) as collapsed
// while generating a concise human-readable ToolSummary.
func CollapseToolOutput(toolName, content string) (preview string, summary string, isCollapsed bool) {
	trimmed := strings.TrimSpace(content)
	label := strings.TrimSpace(toolName)
	if label == "" {
		label = "tool"
	}

	runeCount := utf8.RuneCountInString(content)
	if runeCount > MaxUncollapsedToolOutputChars {
		lineCount := strings.Count(content, "\n") + 1
		previewRunes := truncateRunes(content, collapsedPreviewChars)
		omitted := runeCount - utf8.RuneCountInString(previewRunes)
		preview = strings.TrimRight(previewRunes, " \t\r\n") + fmt.Sprintf("\n... [truncated, %d chars omitted]", omitted)
		summary = fmt.Sprintf("%s output (%d chars, %d lines, collapsed)", label, runeCount, lineCount)
		return preview, summary, true
	}

	firstLine := firstNonEmptyLine(trimmed, 120)
	if firstLine != "" {
		summary = fmt.Sprintf("%s: %s", label, firstLine)
	} else {
		summary = label
	}
	return content, summary, false
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func firstNonEmptyLine(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			line = strings.Join(strings.Fields(line), " ")
			if utf8.RuneCountInString(line) > maxRunes {
				return truncateRunes(line, maxRunes-3) + "..."
			}
			return line
		}
	}
	return ""
}

func deriveTitle(existing, candidate string) string {
	if strings.TrimSpace(existing) != "" {
		return existing
	}
	return firstNonEmptyLine(candidate, 120)
}

// readIncrementalBytes reads newly appended bytes from filePath starting at prevOffset.
// If the file was truncated/rotated (size < prevOffset), it resets to 0 and sets rotated=true.
// If the trailing bytes look like an incomplete in-progress JSONL write (no newline and invalid JSON),
// it stops at the last complete newline boundary so nothing is skipped or corrupted.
func readIncrementalBytes(filePath string, prevOffset int64) (raw []byte, startOffset int64, newOffset int64, rotated bool, err error) {
	st, err := os.Stat(filePath)
	if err != nil {
		return nil, prevOffset, prevOffset, false, err
	}
	size := st.Size()
	startOffset = prevOffset
	if size < prevOffset {
		startOffset = 0
		rotated = true
	}
	if size == startOffset {
		return nil, startOffset, startOffset, rotated, nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return nil, startOffset, startOffset, rotated, err
	}
	defer f.Close()

	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return nil, startOffset, startOffset, rotated, err
		}
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return nil, startOffset, startOffset, rotated, err
	}
	if len(buf) == 0 {
		return nil, startOffset, startOffset, rotated, nil
	}

	// Guard against partially flushed trailing JSONL line.
	if buf[len(buf)-1] != '\n' {
		lastNL := bytes.LastIndexByte(buf, '\n')
		var tail []byte
		if lastNL >= 0 {
			tail = bytes.TrimSpace(buf[lastNL+1:])
		} else {
			tail = bytes.TrimSpace(buf)
		}
		if len(tail) > 0 && !json.Valid(tail) {
			if lastNL < 0 {
				return nil, startOffset, startOffset, rotated, nil
			}
			buf = buf[:lastNL+1]
		}
	}

	return buf, startOffset, startOffset + int64(len(buf)), rotated, nil
}

// peekHeadLines reads up to maxBytes from the start of a file to recover session metadata
// (such as session_id or cwd) during incremental delta scans.
func peekHeadLines(filePath string, maxBytes int64) [][]byte {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil || len(data) == 0 {
		return nil
	}
	rawLines := bytes.Split(data, []byte("\n"))
	lines := make([][]byte, 0, len(rawLines))
	for _, l := range rawLines {
		l = bytes.TrimSpace(l)
		if len(l) > 0 {
			lines = append(lines, l)
		}
	}
	return lines
}

func splitNonEmptyLines(raw []byte) [][]byte {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	parts := bytes.Split(raw, []byte("\n"))
	lines := make([][]byte, 0, len(parts))
	for _, p := range parts {
		trimmed := bytes.TrimSpace(p)
		if len(trimmed) > 0 {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func normalizeRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "user", "human", "user_message":
		return "user"
	case "assistant", "model", "agent", "assistant_message", "agent_message":
		return "assistant"
	case "tool", "tool_use", "tool_call", "tool_result", "tool_response", "function", "function_call", "function_call_output":
		return "tool"
	case "system", "developer", "summary":
		return "system"
	default:
		return ""
	}
}

func parseTimestamp(v any) time.Time {
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return time.Time{}
		}
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05.999999",
			"2006-01-02 15:04:05",
		} {
			if parsed, err := time.Parse(layout, s); err == nil {
				return parsed.UTC()
			}
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return unixFloatToTime(f)
		}
	case float64:
		return unixFloatToTime(t)
	case int64:
		return unixFloatToTime(float64(t))
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return unixFloatToTime(f)
		}
	}
	return time.Time{}
}

func unixFloatToTime(v float64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	// Heuristic: values > 1e12 are milliseconds, > 1e15 are microseconds.
	switch {
	case v > 1e15:
		return time.UnixMicro(int64(v)).UTC()
	case v > 1e12:
		return time.UnixMilli(int64(v)).UTC()
	default:
		sec := int64(v)
		nsec := int64((v - float64(sec)) * 1e9)
		return time.Unix(sec, nsec).UTC()
	}
}

func stringFromMap(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func anyToCompactString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			if s := extractTextBlock(item); s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
		b, _ := json.Marshal(x)
		return string(b)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func extractTextBlock(item any) string {
	switch x := item.(type) {
	case string:
		return x
	case map[string]any:
		if s := stringFromMap(x, "text", "content", "output_text", "input_text"); s != "" {
			return s
		}
	}
	return ""
}

func fileModTimeOrNow(filePath string) time.Time {
	if st, err := os.Stat(filePath); err == nil {
		return st.ModTime().UTC()
	}
	return time.Now().UTC()
}

func normalizedFileKey(filePath string) string {
	abs, err := filepath.Abs(filePath)
	if err == nil {
		filePath = abs
	}
	return filepath.Clean(filePath)
}

func getCursorSafe(cursors CursorStore, filePath string) (int64, int, error) {
	if cursors == nil {
		return 0, 0, nil
	}
	return cursors.GetCursor(filePath)
}
