package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentpulse/agent-daemon/internal/config"
	"github.com/agentpulse/agent-daemon/internal/outbox"
	"github.com/agentpulse/agent-daemon/internal/redactor"
	"github.com/agentpulse/agent-daemon/internal/syncclient"
	"github.com/klauspost/compress/zstd"
)

func TestDaemonOfflineBackoffRecoveryRedactionAndZstd(t *testing.T) {
	tmp := t.TempDir()
	claudeDir := filepath.Join(tmp, "claude_projects", "projA")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	secretKey := "sk-proj-SecretKeyValue1234567890ABCDEFGHIJ"
	transcript := filepath.Join(claudeDir, "sess-secret.jsonl")
	line := `{"type":"user","sessionId":"sess-secret","cwd":"` + filepath.ToSlash(tmp) + `","timestamp":"2026-12-17T05:00:00Z","message":{"role":"user","content":"My OpenAI key is ` + secretKey + ` please test"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	// Mock server that fails initially (503) and then recovers (200).
	var failServer atomic.Bool
	failServer.Store(true)

	var mu sync.Mutex
	var receivedPush *syncclient.PushRequest
	var authHeader string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeader = r.Header.Get("Authorization")
		mu.Unlock()

		if failServer.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAVAILABLE","message":"server down"}}`))
			return
		}

		switch r.URL.Path {
		case "/api/v1/sync/push":
			var req syncclient.PushRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			if len(req.SessionDeltas) > 0 {
				reqCopy := req
				receivedPush = &reqCopy
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(syncclient.PushResponse{
				AcceptedBatchID: req.BatchID,
				ServerTime:      "2026-12-17T05:01:00Z",
				DeviceID:        "dev-01",
				ResolvedProjects: map[string]string{
					"github.com/user/demo": "proj-01",
				},
				Processed: syncclient.PushProcessed{
					Sessions: len(req.SessionDeltas),
				},
			})
		case "/api/v1/sync/pull":
			_ = json.NewEncoder(w).Encode(syncclient.PullResponse{
				ServerTime: "2026-12-17T05:01:05Z",
				Projects: []syncclient.Project{
					{ID: "proj-01", Name: "Demo", GitFingerprint: "github.com/user/demo"},
				},
				Tasks: []syncclient.Task{
					{ID: "task-01", ProjectID: "proj-01", Title: "Ship Phase 1", Status: "in_progress", Priority: "p1"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dbPath := filepath.Join(tmp, "local.db")
	store, err := outbox.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	cfg := config.DefaultConfig()
	cfg.ServerURL = srv.URL
	cfg.DeviceToken = "ap_dev_testtoken123"
	cfg.DeviceName = "TEST-BOX"
	cfg.DBPath = dbPath
	cfg.Adapters = map[string]config.AdapterConfig{
		config.AgentAntigravity: {Enabled: false},
		config.AgentClaudeCode:  {Enabled: true, WatchPaths: []string{filepath.Join(tmp, "claude_projects")}},
		config.AgentCodex:       {Enabled: false},
	}

	client := syncclient.New(cfg.ServerURL, cfg.DeviceToken)
	d := New(cfg, store, client, redactor.NewDefault(), nil)

	baseTime := time.Date(2026, 12, 17, 5, 0, 10, 0, time.UTC)
	d.SetNowFunc(func() time.Time { return baseTime })

	// Cycle 1: Server is DOWN -> delta scanned, redacted, queued in SQLite, push fails & schedules backoff.
	rep1, err := d.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce cycle 1 error: %v", err)
	}
	if rep1.ScannedDeltas != 1 || rep1.EnqueuedEvents != 1 || rep1.Redactions < 1 {
		t.Fatalf("unexpected cycle 1 report: %+v", rep1)
	}
	if rep1.PushError == "" {
		t.Fatalf("expected PushError while server is down")
	}
	stats1, _ := store.GetStats()
	if stats1.PendingOutbox != 1 {
		t.Fatalf("expected 1 pending outbox event after failed push, got %d", stats1.PendingOutbox)
	}

	// Cycle 2: Server recovers, but we are still inside 5s backoff window (+2s) -> outbox NOT flushed yet.
	failServer.Store(false)
	d.SetNowFunc(func() time.Time { return baseTime.Add(2 * time.Second) })
	rep2, err := d.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce cycle 2 error: %v", err)
	}
	if rep2.FlushedEvents != 0 {
		t.Fatalf("expected 0 flushed events during backoff window, got %d", rep2.FlushedEvents)
	}

	// Cycle 3: After backoff expires (+10s) -> outbox flushed, zstd+redacted payload verified, pull updates cache!
	d.SetNowFunc(func() time.Time { return baseTime.Add(10 * time.Second) })
	rep3, err := d.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce cycle 3 error: %v", err)
	}
	if rep3.FlushedEvents != 1 || rep3.PushError != "" || rep3.PullError != "" {
		t.Fatalf("unexpected cycle 3 report: %+v", rep3)
	}
	if rep3.PulledProjects != 1 || rep3.PulledTasks != 1 {
		t.Fatalf("expected pulled 1 project and 1 task, got %+v", rep3)
	}

	stats3, _ := store.GetStats()
	if stats3.PendingOutbox != 0 {
		t.Fatalf("expected 0 pending outbox events after flush, got %d", stats3.PendingOutbox)
	}
	if stats3.CachedProjects != 1 || stats3.CachedTasks != 1 {
		t.Fatalf("expected cached projects/tasks populated from pull, got %+v", stats3)
	}

	mu.Lock()
	gotAuth := authHeader
	gotPush := receivedPush
	mu.Unlock()

	if gotAuth != "Bearer ap_dev_testtoken123" {
		t.Fatalf("Authorization header = %q, want Bearer ap_dev_testtoken123", gotAuth)
	}
	if gotPush == nil || len(gotPush.SessionDeltas) != 1 {
		t.Fatalf("server did not receive session delta: %+v", gotPush)
	}

	sd := gotPush.SessionDeltas[0]
	if sd.RedactionCount < 1 {
		t.Fatalf("expected RedactionCount >= 1, got %d", sd.RedactionCount)
	}
	if len(sd.Messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(sd.Messages))
	}
	if strings.Contains(sd.Messages[0].ContentText, secretKey) {
		t.Fatalf("normalized message leaked secret: %q", sd.Messages[0].ContentText)
	}
	if !strings.Contains(sd.Messages[0].ContentText, "[REDACTED:OPENAI_KEY]") {
		t.Fatalf("normalized message missing redaction placeholder: %q", sd.Messages[0].ContentText)
	}

	// Verify raw_chunk is zstd+base64 encoded AND redacted BEFORE compression!
	if sd.RawChunk == nil || sd.RawChunk.Encoding != "zstd+base64" {
		t.Fatalf("unexpected RawChunk: %+v", sd.RawChunk)
	}
	compressedBytes, err := base64.StdEncoding.DecodeString(sd.RawChunk.Data)
	if err != nil {
		t.Fatalf("base64 decode raw_chunk failed: %v", err)
	}
	dec, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	decompressed, err := dec.DecodeAll(compressedBytes, nil)
	if err != nil {
		t.Fatalf("zstd decompress raw_chunk failed: %v", err)
	}
	rawText := string(decompressed)
	if strings.Contains(rawText, secretKey) {
		t.Fatalf("decompressed raw_chunk leaked secret: %q", rawText)
	}
	if !strings.Contains(rawText, "[REDACTED:OPENAI_KEY]") {
		t.Fatalf("decompressed raw_chunk missing redaction placeholder: %q", rawText)
	}
	if sd.RawChunk.RawSizeBytes != len(decompressed) {
		t.Fatalf("RawSizeBytes = %d, want %d", sd.RawChunk.RawSizeBytes, len(decompressed))
	}
}
