package outbox

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/agentpulse/agent-daemon/internal/syncclient"
)

func TestStoreOutboxPersistenceBackoffAndCache(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "local.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// Enqueue with cursor atomically.
	payload := syncclient.SessionDeltaPayload{
		EventID:           NewULID(),
		AgentType:         "claude_code",
		ExternalSessionID: "sess-1",
		ProjectID:         "proj-1",
		Title:             "Fix CORS issue",
		LastActiveAt:      "2026-12-17T02:30:00Z",
		Messages: []syncclient.SessionMessagePayload{
			{
				ID:          NewULID(),
				Seq:         1,
				Role:        "user",
				ContentText: "We need to fix CORS headers on the sync API",
				Timestamp:   "2026-12-17T02:30:00Z",
			},
		},
	}

	evID, err := st.EnqueueWithCursor(payload.EventID, KindSessionDelta, payload, "/tmp/sess-1.jsonl", 512, 1)
	if err != nil {
		t.Fatalf("EnqueueWithCursor failed: %v", err)
	}
	if err := st.CacheSessionDelta(payload); err != nil {
		t.Fatalf("CacheSessionDelta failed: %v", err)
	}

	// Re-open database to verify disk persistence!
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dbPath)
	if err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	defer st.Close()

	off, seq, err := st.GetCursor("/tmp/sess-1.jsonl")
	if err != nil || off != 512 || seq != 1 {
		t.Fatalf("cursor = (%d, %d, %v), want (512, 1, nil)", off, seq, err)
	}

	now := time.Now().UTC().Add(time.Second)
	due, err := st.ListDueOutbox(now, 10)
	if err != nil {
		t.Fatalf("ListDueOutbox failed: %v", err)
	}
	if len(due) != 1 || due[0].ID != evID {
		t.Fatalf("expected 1 due event %s, got %+v", evID, due)
	}

	// Simulate failure -> exponential backoff schedules future next_retry_at.
	failTime := time.Now().UTC()
	if err := st.MarkOutboxFailure([]string{evID}, "connection refused", failTime); err != nil {
		t.Fatalf("MarkOutboxFailure failed: %v", err)
	}
	dueAfterFail, err := st.ListDueOutbox(failTime.Add(2*time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueAfterFail) != 0 {
		t.Fatalf("expected 0 due events during backoff window, got %d", len(dueAfterFail))
	}
	// After 6s (first backoff is 5s), it should be due again.
	dueAfterWait, err := st.ListDueOutbox(failTime.Add(6*time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueAfterWait) != 1 || dueAfterWait[0].RetryCount != 1 {
		t.Fatalf("expected event due after 6s with retry_count=1, got %+v", dueAfterWait)
	}

	// Delete outbox item after simulated delivery.
	if err := st.DeleteOutbox([]string{evID}); err != nil {
		t.Fatal(err)
	}
	stats, err := st.GetStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.PendingOutbox != 0 || stats.TrackedFiles != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	// ApplyPull + offline brief & search test.
	err = st.ApplyPull(&syncclient.PullResponse{
		ServerTime: "2026-12-17T03:00:00Z",
		Projects: []syncclient.Project{
			{ID: "proj-1", Name: "AgentPulse", GitFingerprint: "github.com/user/agentpulse"},
		},
		Milestones: []syncclient.Milestone{
			{ID: "ms-1", ProjectID: "proj-1", Title: "Phase 1", Status: "active"},
		},
		Tasks: []syncclient.Task{
			{ID: "task-1", ProjectID: "proj-1", MilestoneID: "ms-1", Title: "Build daemon", Status: "in_progress", Priority: "p1", ProgressPct: 60},
		},
		Handoffs: []syncclient.Handoff{
			{ID: "ho-1", ProjectID: "proj-1", AgentType: "claude_code", Summary: "Fixed CORS middleware", CreatedAt: "2026-12-17T02:45:00Z"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyPull failed: %v", err)
	}

	brief, err := st.GetOfflineBrief("", "github.com/user/agentpulse", "")
	if err != nil {
		t.Fatalf("GetOfflineBrief failed: %v", err)
	}
	if brief.Project == nil || brief.Project.ID != "proj-1" {
		t.Fatalf("expected resolved project proj-1, got %+v", brief.Project)
	}
	if len(brief.Tasks) != 1 || len(brief.ActiveMilestones) != 1 || len(brief.RecentHandoffs) != 1 {
		t.Fatalf("unexpected brief counts: %+v", brief)
	}

	searchRes, err := st.SearchOffline("CORS", "proj-1", "", 10)
	if err != nil {
		t.Fatalf("SearchOffline failed: %v", err)
	}
	if len(searchRes.SessionHits) != 1 || len(searchRes.HandoffHits) != 1 {
		t.Fatalf("expected 1 session hit and 1 handoff hit, got sessions=%d handoffs=%d", len(searchRes.SessionHits), len(searchRes.HandoffHits))
	}
}
