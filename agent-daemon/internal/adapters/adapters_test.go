package adapters

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type memCursorStore struct {
	offsets map[string]int64
	seqs    map[string]int
}

func newMemCursorStore() *memCursorStore {
	return &memCursorStore{
		offsets: make(map[string]int64),
		seqs:    make(map[string]int),
	}
}

func (m *memCursorStore) GetCursor(filePath string) (int64, int, error) {
	return m.offsets[filePath], m.seqs[filePath], nil
}

func (m *memCursorStore) Commit(d SessionDelta) {
	m.offsets[d.FilePath] = d.NewOffset
	m.seqs[d.FilePath] = d.NewLastSeq
}

func TestAntigravityAdapterIncrementalAndArtifacts(t *testing.T) {
	brainDir := t.TempDir()
	convDir := filepath.Join(brainDir, "conv-abc-123")
	logsDir := filepath.Join(convDir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Add sibling markdown artifacts.
	if err := os.WriteFile(filepath.Join(convDir, "implementation_plan.md"), []byte("# Plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(convDir, "walkthrough.md"), []byte("# Done"), 0o644); err != nil {
		t.Fatal(err)
	}

	hugeOutput := strings.Repeat("build log line ok\n", 80) // > 800 chars
	transcriptPath := filepath.Join(logsDir, "transcript.jsonl")
	initial := strings.Join([]string{
		`{"role":"user","content":"Implement Phase 1 daemon","cwd":"/home/kris/agentpulse","timestamp":"2026-12-17T02:00:00Z","unknown_extra_field":{"nested":true}}`,
		`{"role":"assistant","parts":[{"text":"Running tests now"},{"functionCall":{"name":"run_command","args":{"cmd":"go test ./..."}}}],"timestamp":"2026-12-17T02:00:10Z"}`,
		fmt.Sprintf(`{"role":"tool","tool_name":"run_command","tool_output":%q,"timestamp":"2026-12-17T02:00:15Z","truncated_fields":["tool_output"]}`, hugeOutput),
	}, "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := NewAntigravityAdapter()
	cursors := newMemCursorStore()

	// First scan
	deltas, err := adapter.ScanAndParseDelta([]string{brainDir}, cursors)
	if err != nil {
		t.Fatalf("ScanAndParseDelta failed: %v", err)
	}
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	d := deltas[0]
	if d.ExternalSessionID != "conv-abc-123" {
		t.Fatalf("ExternalSessionID = %q, want conv-abc-123", d.ExternalSessionID)
	}
	if d.LocalPath != "/home/kris/agentpulse" {
		t.Fatalf("LocalPath = %q, want /home/kris/agentpulse", d.LocalPath)
	}
	if len(d.ArtifactFiles) != 2 || d.ArtifactFiles[0] != "implementation_plan.md" || d.ArtifactFiles[1] != "walkthrough.md" {
		t.Fatalf("unexpected ArtifactFiles: %v", d.ArtifactFiles)
	}
	if len(d.Messages) != 4 {
		t.Fatalf("expected 4 normalized messages (user + assistant text + functionCall + tool output), got %d", len(d.Messages))
	}
	if !d.Messages[3].IsCollapsed {
		t.Fatalf("expected huge tool output to be collapsed")
	}
	if !strings.Contains(d.Messages[3].ToolSummary, "collapsed") {
		t.Fatalf("expected concise collapsed summary, got %q", d.Messages[3].ToolSummary)
	}
	if len(d.Messages[3].ContentText) >= len(hugeOutput) {
		t.Fatalf("expected truncated preview shorter than raw output")
	}
	for i, m := range d.Messages {
		if m.Seq != i+1 {
			t.Fatalf("msg[%d].Seq = %d, want %d", i, m.Seq, i+1)
		}
	}

	cursors.Commit(d)

	// Re-scan with NO changes -> zero deltas (no duplicates)
	deltas2, err := adapter.ScanAndParseDelta([]string{brainDir}, cursors)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas2) != 0 {
		t.Fatalf("expected 0 deltas on unchanged file, got %d", len(deltas2))
	}

	// Append 1 new line -> incremental resume from byte offset with seq=5
	f, err := os.OpenFile(transcriptPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"role":"assistant","content":"All tests passed!","timestamp":"2026-12-17T02:01:00Z"}` + "\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	deltas3, err := adapter.ScanAndParseDelta([]string{brainDir}, cursors)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas3) != 1 {
		t.Fatalf("expected 1 incremental delta, got %d", len(deltas3))
	}
	d3 := deltas3[0]
	if d3.RawOffset != d.NewOffset {
		t.Fatalf("RawOffset = %d, want %d", d3.RawOffset, d.NewOffset)
	}
	if len(d3.Messages) != 1 {
		t.Fatalf("expected exactly 1 new message, got %d", len(d3.Messages))
	}
	if d3.Messages[0].Seq != 5 {
		t.Fatalf("incremental msg Seq = %d, want 5", d3.Messages[0].Seq)
	}
	if d3.LocalPath != "/home/kris/agentpulse" {
		t.Fatalf("expected LocalPath recovered via head peek, got %q", d3.LocalPath)
	}
}

func TestClaudeCodeAdapterIncrementalAndCollapse(t *testing.T) {
	projectsDir := t.TempDir()
	projSub := filepath.Join(projectsDir, "C--Users-Kris-repo")
	if err := os.MkdirAll(projSub, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(projSub, "sess-cc-99.jsonl")

	longToolResult := strings.Repeat("PASS: TestItem\n", 90) // > 800 chars
	lines := strings.Join([]string{
		`{"type":"summary","summary":"Implement MCP server","sessionId":"sess-cc-99","cwd":"C:/Users/Kris/repo","timestamp":"2026-12-17T03:00:00Z"}`,
		`{"type":"user","sessionId":"sess-cc-99","cwd":"C:/Users/Kris/repo","timestamp":"2026-12-17T03:00:05Z","message":{"role":"user","content":"Add offline cache fallback"}}`,
		`{"type":"assistant","sessionId":"sess-cc-99","cwd":"C:/Users/Kris/repo","timestamp":"2026-12-17T03:00:10Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"internal thought"},{"type":"text","text":"Let me inspect the store."},{"type":"tool_use","id":"tu_1","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		fmt.Sprintf(`{"type":"user","sessionId":"sess-cc-99","cwd":"C:/Users/Kris/repo","timestamp":"2026-12-17T03:00:15Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":%q}]}}`, longToolResult),
	}, "\n") + "\n"
	if err := os.WriteFile(filePath, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := NewClaudeCodeAdapter()
	cursors := newMemCursorStore()

	deltas, err := adapter.ScanAndParseDelta([]string{projectsDir}, cursors)
	if err != nil {
		t.Fatalf("ScanAndParseDelta failed: %v", err)
	}
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	d := deltas[0]
	if d.ExternalSessionID != "sess-cc-99" {
		t.Fatalf("ExternalSessionID = %q, want sess-cc-99", d.ExternalSessionID)
	}
	if d.LocalPath != "C:/Users/Kris/repo" {
		t.Fatalf("LocalPath = %q, want C:/Users/Kris/repo", d.LocalPath)
	}
	if d.Title != "Implement MCP server" {
		t.Fatalf("Title = %q, want Implement MCP server", d.Title)
	}
	// Expected: summary(system), user text, assistant text, tool_use(Bash), tool_result(Bash collapsed) = 5
	if len(d.Messages) != 5 {
		t.Fatalf("expected 5 messages, got %d: %+v", len(d.Messages), d.Messages)
	}
	toolRes := d.Messages[4]
	if toolRes.Role != "tool" || toolRes.ToolName != "Bash" || !toolRes.IsCollapsed {
		t.Fatalf("expected collapsed Bash tool_result, got role=%q tool=%q collapsed=%v", toolRes.Role, toolRes.ToolName, toolRes.IsCollapsed)
	}
	cursors.Commit(d)

	// Append new turn and re-scan
	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"assistant","sessionId":"sess-cc-99","cwd":"C:/Users/Kris/repo","timestamp":"2026-12-17T03:01:00Z","message":{"role":"assistant","content":"Offline fallback is ready."}}` + "\n")
	f.Close()

	deltas2, err := adapter.ScanAndParseDelta([]string{projectsDir}, cursors)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas2) != 1 || len(deltas2[0].Messages) != 1 {
		t.Fatalf("expected 1 incremental delta with 1 message, got %d deltas", len(deltas2))
	}
	if deltas2[0].Messages[0].Seq != 6 {
		t.Fatalf("expected Seq=6, got %d", deltas2[0].Messages[0].Seq)
	}
}

func TestCodexAdapterMalformedLinesCollapseAndIncremental(t *testing.T) {
	sessionsDir := t.TempDir()
	dayDir := filepath.Join(sessionsDir, "2026", "12", "17")
	if err := os.MkdirAll(dayDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(dayDir, "rollout-2026-12-17T04-00-00-abc.jsonl")

	longCmdOut := strings.Repeat("ok github.com/agentpulse/agent-daemon/pkg 0.12s\n", 30) // > 800 chars
	content := strings.Join([]string{
		`{"timestamp":"2026-12-17T04:00:00Z","type":"session_meta","payload":{"id":"codex-sess-42","cwd":"/srv/work/project"}}`,
		`{this is a malformed corrupt json line that must be skipped gracefully`,
		`{"timestamp":"2026-12-17T04:00:05Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Fix SQLite WAL locking"}]}}`,
		`{"timestamp":"2026-12-17T04:00:10Z","type":"response_item","payload":{"type":"function_call","name":"shell","call_id":"call_9","arguments":"{\"command\":\"go test ./...\"}"}}`,
		fmt.Sprintf(`{"timestamp":"2026-12-17T04:00:12Z","type":"response_item","payload":{"type":"function_call_output","call_id":"call_9","output":%q}}`, longCmdOut),
		`{"timestamp":"2026-12-17T04:00:20Z","type":"event_msg","payload":{"type":"agent_message","message":"Fixed busy_timeout and MaxOpenConns(1)."}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := NewCodexAdapter()
	cursors := newMemCursorStore()

	deltas, err := adapter.ScanAndParseDelta([]string{sessionsDir}, cursors)
	if err != nil {
		t.Fatalf("ScanAndParseDelta failed: %v", err)
	}
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	d := deltas[0]
	if d.ExternalSessionID != "codex-sess-42" {
		t.Fatalf("ExternalSessionID = %q, want codex-sess-42", d.ExternalSessionID)
	}
	if d.LocalPath != "/srv/work/project" {
		t.Fatalf("LocalPath = %q, want /srv/work/project", d.LocalPath)
	}
	if len(d.Messages) != 4 {
		t.Fatalf("expected 4 messages (user, function_call, function_call_output, agent_message), got %d", len(d.Messages))
	}
	if !d.Messages[2].IsCollapsed || d.Messages[2].ToolName != "shell" {
		t.Fatalf("expected collapsed shell output, got tool=%q collapsed=%v", d.Messages[2].ToolName, d.Messages[2].IsCollapsed)
	}
	cursors.Commit(d)

	// Append one more message without repeating session_meta -> must keep ExternalSessionID & LocalPath and advance seq to 5.
	f, err := os.OpenFile(filePath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"timestamp":"2026-12-17T04:01:00Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Verified clean."}]}}` + "\n")
	f.Close()

	deltas2, err := adapter.ScanAndParseDelta([]string{sessionsDir}, cursors)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas2) != 1 || len(deltas2[0].Messages) != 1 {
		t.Fatalf("expected 1 incremental delta with 1 message, got %d", len(deltas2))
	}
	d2 := deltas2[0]
	if d2.ExternalSessionID != "codex-sess-42" {
		t.Fatalf("incremental ExternalSessionID = %q, want codex-sess-42", d2.ExternalSessionID)
	}
	if d2.LocalPath != "/srv/work/project" {
		t.Fatalf("incremental LocalPath = %q, want /srv/work/project", d2.LocalPath)
	}
	if d2.Messages[0].Seq != 5 {
		t.Fatalf("incremental Seq = %d, want 5", d2.Messages[0].Seq)
	}
}
