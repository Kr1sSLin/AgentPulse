package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentpulse/agent-daemon/internal/config"
	"github.com/agentpulse/agent-daemon/internal/outbox"
	"github.com/agentpulse/agent-daemon/internal/redactor"
	"github.com/agentpulse/agent-daemon/internal/syncclient"
)

func runStdioSession(t *testing.T, srv *Server, requests []map[string]any) ([]rpcResponse, string) {
	t.Helper()
	var inBuf bytes.Buffer
	for _, req := range requests {
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		inBuf.Write(b)
		inBuf.WriteByte('\n')
	}

	var outBuf bytes.Buffer
	if err := srv.ServeStdio(context.Background(), &inBuf, &outBuf); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}

	var resps []rpcResponse
	for _, line := range strings.Split(strings.TrimSpace(outBuf.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r rpcResponse
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("stdout contained invalid JSON-RPC line %q: %v", line, err)
		}
		resps = append(resps, r)
	}
	return resps, outBuf.String()
}

func extractToolPayload(t *testing.T, resp rpcResponse) map[string]any {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	var callRes toolCallResult
	if err := json.Unmarshal(raw, &callRes); err != nil {
		t.Fatalf("unmarshal toolCallResult: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("tool returned IsError=true: %+v", callRes.Content)
	}
	if len(callRes.Content) == 0 {
		t.Fatalf("tool returned empty content")
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(callRes.Content[0].Text), &payload); err != nil {
		t.Fatalf("tool text content is not valid JSON: %v\ntext=%s", err, callRes.Content[0].Text)
	}
	return payload
}

func TestMCPServerOnlineAllSixTools(t *testing.T) {
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/mcp/brief":
			_ = json.NewEncoder(w).Encode(syncclient.BriefResponse{
				Project: &syncclient.Project{ID: "proj-1", Name: "AgentPulse", GitFingerprint: "github.com/user/agentpulse"},
				ActiveMilestones: []syncclient.Milestone{
					{ID: "ms-1", ProjectID: "proj-1", Title: "Phase 1", Status: "active"},
				},
				Tasks: []syncclient.Task{
					{ID: "task-1", ProjectID: "proj-1", Title: "Build MCP", Status: "in_progress", Priority: "p1", ProgressPct: 50},
				},
				RecentHandoffs: []syncclient.Handoff{
					{ID: "ho-1", ProjectID: "proj-1", Summary: "Initial daemon ready", CreatedAt: "2026-12-17T01:00:00Z"},
				},
				ActiveDevices: []syncclient.Device{
					{ID: "dev-1", Name: "WIN-DEV", Online: true},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []syncclient.Task{
					{ID: "task-1", ProjectID: "proj-1", Title: "Build MCP", Status: "in_progress", Priority: "p1", ProgressPct: 50},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tasks":
			var req syncclient.CreateTaskRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(syncclient.Task{
				ID:        req.ID,
				ProjectID: "proj-1",
				Title:     req.Title,
				Status:    "todo",
				Priority:  req.Priority,
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/tasks/task-1":
			var req syncclient.UpdateTaskRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			pct := 0
			if req.ProgressPct != nil {
				pct = *req.ProgressPct
			}
			_ = json.NewEncoder(w).Encode(syncclient.Task{
				ID:          "task-1",
				ProjectID:   "proj-1",
				Title:       "Build MCP",
				Status:      req.Status,
				ProgressPct: pct,
				Note:        req.Note,
				Version:     2,
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/handoffs":
			var req syncclient.CreateHandoffRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(syncclient.Handoff{
				ID:             req.ID,
				ProjectID:      "proj-1",
				Source:         req.Source,
				Summary:        req.Summary,
				CompletedItems: req.CompletedItems,
				NextSteps:      req.NextSteps,
				Blockers:       req.Blockers,
				TouchedFiles:   req.TouchedFiles,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/search":
			_ = json.NewEncoder(w).Encode(syncclient.SearchResponse{
				Query: r.URL.Query().Get("q"),
				SessionHits: []syncclient.SessionHit{
					{SessionID: "s1", MessageID: "m1", Seq: 1, AgentType: "antigravity", Role: "assistant", Snippet: "MCP server wired"},
				},
				HandoffHits: []syncclient.HandoffHit{
					{ID: "ho-1", Summary: "Initial daemon ready"},
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer httpSrv.Close()

	store, err := outbox.Open(filepath.Join(t.TempDir(), "local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var errBuf bytes.Buffer
	cfg := config.DefaultConfig()
	cfg.DeviceName = "WIN-TEST"
	client := syncclient.New(httpSrv.URL, "ap_dev_test")
	mcpSrv := New(cfg, store, client, redactor.NewDefault(), &errBuf)

	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2024-11-05"}},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 2, "method": "ping"},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/list"},
		{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]any{"name": "get_project_brief", "arguments": map[string]any{"project_id": "proj-1"}}},
		{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": "list_tasks", "arguments": map[string]any{"project_id": "proj-1", "status": "in_progress"}}},
		{"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": map[string]any{"name": "create_task", "arguments": map[string]any{"project_id": "proj-1", "title": "Write CLI", "priority": "p1"}}},
		{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": "update_task_progress", "arguments": map[string]any{"task_id": "task-1", "status": "done", "progress_pct": 100, "note": "All tests pass"}}},
		{"jsonrpc": "2.0", "id": 8, "method": "tools/call", "params": map[string]any{"name": "create_handoff", "arguments": map[string]any{"project_id": "proj-1", "summary": "Completed MCP server", "completed_items": []string{"6 tools"}, "next_steps": []string{"CLI"}}}},
		{"jsonrpc": "2.0", "id": 9, "method": "tools/call", "params": map[string]any{"name": "search_history", "arguments": map[string]any{"query": "MCP", "project_id": "proj-1"}}},
	}

	// Notification produces NO response -> expect 9 responses for 10 messages!
	resps, _ := runStdioSession(t, mcpSrv, reqs)
	if len(resps) != 9 {
		t.Fatalf("expected 9 JSON-RPC responses, got %d", len(resps))
	}

	// Verify tools/list returned all 6 tools.
	listRaw, _ := json.Marshal(resps[2].Result)
	var listRes struct {
		Tools []toolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(listRaw, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Tools) != 6 {
		t.Fatalf("expected 6 MCP tools, got %d", len(listRes.Tools))
	}

	// Verify every tool call ran online cleanly.
	for i := 3; i < 9; i++ {
		payload := extractToolPayload(t, resps[i])
		if payload["mode"] != "online" {
			t.Fatalf("response index %d mode = %v, want online", i, payload["mode"])
		}
	}
}

func TestMCPServerOfflineFallbackCacheAndOutbox(t *testing.T) {
	// Point client at an immediately closed server to force offline fallback.
	deadSrv := httptest.NewServer(http.NotFoundHandler())
	deadURL := deadSrv.URL
	deadSrv.Close()

	store, err := outbox.Open(filepath.Join(t.TempDir(), "local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Seed local SQLite cache as if a previous sync pull ran before going offline.
	if err := store.ApplyPull(&syncclient.PullResponse{
		ServerTime: "2026-12-17T01:00:00Z",
		Projects: []syncclient.Project{
			{ID: "proj-offline", Name: "OfflineProj", GitFingerprint: "github.com/user/offline"},
		},
		Milestones: []syncclient.Milestone{
			{ID: "ms-off", ProjectID: "proj-offline", Title: "Offline Milestone", Status: "active"},
		},
		Tasks: []syncclient.Task{
			{ID: "task-existing", ProjectID: "proj-offline", Title: "Cached Task", Status: "todo", Priority: "p2", Version: 1},
		},
		Handoffs: []syncclient.Handoff{
			{ID: "ho-existing", ProjectID: "proj-offline", AgentType: "codex", Summary: "Cached SQLite handoff note", CreatedAt: "2026-12-17T00:50:00Z"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var errBuf bytes.Buffer
	cfg := config.DefaultConfig()
	cfg.DeviceName = "OFFLINE-LAPTOP"
	client := syncclient.New(deadURL, "ap_dev_offline")
	mcpSrv := New(cfg, store, client, redactor.NewDefault(), &errBuf)

	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "get_project_brief", "arguments": map[string]any{"project_id": "proj-offline"}}},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "create_task", "arguments": map[string]any{"project_id": "proj-offline", "title": "Offline Created Task", "priority": "p0"}}},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": map[string]any{"name": "update_task_progress", "arguments": map[string]any{"task_id": "task-existing", "status": "in_progress", "progress_pct": 75, "note": "Working on plane"}}},
		{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]any{"name": "create_handoff", "arguments": map[string]any{"project_id": "proj-offline", "summary": "Plane mode SQLite handoff", "next_steps": []string{"Sync on landing"}}}},
		{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": "list_tasks", "arguments": map[string]any{"project_id": "proj-offline"}}},
		{"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": map[string]any{"name": "search_history", "arguments": map[string]any{"query": "SQLite", "project_id": "proj-offline"}}},
	}

	resps, _ := runStdioSession(t, mcpSrv, reqs)
	if len(resps) != 6 {
		t.Fatalf("expected 6 responses, got %d", len(resps))
	}

	// 1. Brief served from offline_cache
	pBrief := extractToolPayload(t, resps[0])
	if pBrief["mode"] != "offline_cache" {
		t.Fatalf("brief mode = %v, want offline_cache", pBrief["mode"])
	}

	// 2, 3, 4. Writes queued offline!
	for _, idx := range []int{1, 2, 3} {
		p := extractToolPayload(t, resps[idx])
		if p["mode"] != "offline_queued" || p["queued_offline"] != true {
			t.Fatalf("write[%d] expected offline_queued, got %+v", idx, p)
		}
	}

	// 5. list_tasks immediately reflects BOTH cached task AND offline-created task (count == 2)!
	pList := extractToolPayload(t, resps[4])
	if pList["mode"] != "offline_cache" {
		t.Fatalf("list_tasks mode = %v, want offline_cache", pList["mode"])
	}
	if int(pList["count"].(float64)) != 2 {
		t.Fatalf("expected 2 cached tasks (1 seeded + 1 offline created), got %v", pList["count"])
	}

	// 6. search_history finds both the seeded handoff AND the newly queued offline handoff!
	pSearch := extractToolPayload(t, resps[5])
	if pSearch["mode"] != "offline_cache" {
		t.Fatalf("search_history mode = %v, want offline_cache", pSearch["mode"])
	}
	resObj := pSearch["results"].(map[string]any)
	handoffHits := resObj["handoff_hits"].([]any)
	if len(handoffHits) != 2 {
		t.Fatalf("expected 2 offline handoff search hits, got %d", len(handoffHits))
	}

	// Verify 3 offline write mutations are persisted in outbox_events!
	stats, err := store.GetStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.PendingOutbox != 3 {
		t.Fatalf("expected 3 pending outbox events (create_task + update_task + create_handoff), got %d", stats.PendingOutbox)
	}
	// Verify diagnostic logs went to stderr buffer (never stdout).
	if errBuf.Len() == 0 {
		t.Fatalf("expected fallback diagnostic logs in stderr buffer")
	}
}
