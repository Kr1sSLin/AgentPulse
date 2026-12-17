package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentpulse/server/internal/api"
	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
	"github.com/klauspost/compress/zstd"
)

type testEnv struct {
	t      *testing.T
	store  *store.Store
	broker *sse.Broker
	srv    *httptest.Server
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	secret := bytes.Repeat([]byte("k"), 32)
	authMgr := auth.NewManager(secret, time.Hour, 24*time.Hour)
	broker := sse.NewBroker()
	apiSrv := api.NewServer(st, authMgr, broker)
	ts := httptest.NewServer(apiSrv.Handler())

	t.Cleanup(func() {
		ts.Close()
		broker.Close()
		_ = st.Close()
	})
	return &testEnv{t: t, store: st, broker: broker, srv: ts}
}

func (e *testEnv) doJSON(method, path, token string, body any) *http.Response {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, r)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("do %s %s: %v", method, path, err)
	}
	return resp
}

func decodeMap(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode json (%s): %v", string(raw), err)
	}
	return m
}

func compressZstdBase64(t *testing.T, s string) string {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	defer enc.Close()
	out := enc.EncodeAll([]byte(s), nil)
	return base64.StdEncoding.EncodeToString(out)
}

func TestAuthAndDeviceTokenLifecycle(t *testing.T) {
	env := newTestEnv(t)

	// 1. Healthz & uninitialized status
	resp := env.doJSON("GET", "/healthz", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("GET", "/api/v1/auth/status", "", nil)
	m := decodeMap(t, resp)
	if m["initialized"] != false {
		t.Fatalf("expected initialized=false, got %v", m["initialized"])
	}

	// 2. Setup initial admin
	resp = env.doJSON("POST", "/api/v1/auth/setup", "", map[string]string{
		"username": "admin",
		"password": "super-secret-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup expected 201, got %d", resp.StatusCode)
	}
	setupData := decodeMap(t, resp)
	accessTok := setupData["access_token"].(string)
	refreshTok := setupData["refresh_token"].(string)

	// Duplicate setup must return 409
	resp = env.doJSON("POST", "/api/v1/auth/setup", "", map[string]string{
		"username": "admin2",
		"password": "another-password",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate setup expected 409, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 3. Login with wrong password -> 401; right password -> 200
	resp = env.doJSON("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "admin",
		"password": "wrong",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login expected 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("POST", "/api/v1/auth/login", "", map[string]string{
		"username": "admin",
		"password": "super-secret-password",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 4. Refresh rotation (old token rejected after rotation)
	resp = env.doJSON("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refreshTok})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh expected 200, got %d", resp.StatusCode)
	}
	rot := decodeMap(t, resp)
	newRefresh := rot["refresh_token"].(string)

	resp = env.doJSON("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refreshTok})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused refresh expected 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Logout revokes newRefresh
	resp = env.doJSON("POST", "/api/v1/auth/logout", "", map[string]string{"refresh_token": newRefresh})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": newRefresh})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked refresh expected 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 5. Create device token & test scoping + revocation
	resp = env.doJSON("POST", "/api/v1/devices", accessTok, map[string]string{
		"name": "Linux-Dev", "os": "linux", "hostname": "linux-box",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create device expected 201, got %d", resp.StatusCode)
	}
	devData := decodeMap(t, resp)
	devToken := devData["token"].(string)
	devID := devData["device"].(map[string]any)["id"].(string)

	if !strings.HasPrefix(devToken, "ap_dev_") {
		t.Fatalf("expected ap_dev_ prefix, got %s", devToken)
	}

	// Device token forbidden on admin-only endpoint
	resp = env.doJSON("GET", "/api/v1/devices", devToken, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("device token on /devices expected 403, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Device token allowed on sync/pull
	resp = env.doJSON("GET", "/api/v1/sync/pull", devToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("device token on /sync/pull expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Revoke device -> token immediately unauthorized
	resp = env.doJSON("POST", "/api/v1/devices/"+devID+"/revoke", accessTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("GET", "/api/v1/sync/pull", devToken, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked device token expected 401, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestSyncIdempotencyCrossDeviceFTS5BlobsAndBackup(t *testing.T) {
	env := newTestEnv(t)

	// Setup admin + two devices (Linux & Windows)
	resp := env.doJSON("POST", "/api/v1/auth/setup", "", map[string]string{
		"username": "admin", "password": "secret-password",
	})
	accessTok := decodeMap(t, resp)["access_token"].(string)

	createDev := func(name, osName string) (string, string) {
		r := env.doJSON("POST", "/api/v1/devices", accessTok, map[string]string{"name": name, "os": osName})
		d := decodeMap(t, r)
		return d["device"].(map[string]any)["id"].(string), d["token"].(string)
	}
	linuxDevID, linuxTok := createDev("Linux-WS", "linux")
	_, winTok := createDev("Win-PC", "windows")

	chunk1Raw := `{"role":"user","content":"解决多设备同步与 CORS 跨域问题"}` + "\n"
	chunk2Raw := `{"role":"assistant","content":"已使用 sqlite-vec 和 FTS5 优化检索"}` + "\n"

	taskTitle := "实现多设备同步"
	taskStatus := "in_progress"
	taskPriority := "p1"
	taskProg := 50

	linuxBatch := model.SyncPushRequest{
		BatchID: "01JTESTBATCH00000000000001",
		DeviceMeta: &model.SyncDeviceMeta{
			OS:                          "linux",
			Hostname:                    "linux-ws",
			ActiveProjectGitFingerprint: "git@github.com:Kris/AgentPulse.git",
			ActiveLocalPath:             "/home/kris/code/agentpulse",
			ActiveBranch:                "feat/sync",
			ActiveCommit:                "1a2b3c4",
			GitDirty:                    true,
			ActiveAgent:                 "claude_code",
			SentAt:                      time.Now().UTC().Format(time.RFC3339),
		},
		ProjectHints: []model.SyncProjectHint{{
			LocalPath:      "/home/kris/code/agentpulse",
			Name:           "AgentPulse",
			GitFingerprint: "git@github.com:Kris/AgentPulse.git",
		}},
		TaskMutations: []model.SyncTaskMutation{{
			EventID:               "01JEVT00000000000000000001",
			Op:                    "create",
			TaskID:                "01JTASK0000000000000000001",
			ProjectGitFingerprint: "git@github.com:Kris/AgentPulse.git",
			LocalPath:             "/home/kris/code/agentpulse",
			Title:                 &taskTitle,
			Status:                &taskStatus,
			Priority:              &taskPriority,
			ProgressPct:           &taskProg,
			ClientUpdatedAt:       time.Now().UTC().Format(time.RFC3339),
		}},
		SessionDeltas: []model.SyncSessionDelta{{
			EventID:               "01JEVT00000000000000000002",
			AgentType:             "claude_code",
			ExternalSessionID:     "cc-sess-1",
			ProjectGitFingerprint: "git@github.com:Kris/AgentPulse.git",
			LocalPath:             "/home/kris/code/agentpulse",
			Title:                 "修复 CORS 和多设备同步",
			StartedAt:             "2026-12-17T01:00:00Z",
			LastActiveAt:          "2026-12-17T01:10:00Z",
			RedactionCount:        2,
			Messages: []model.SyncSessionMessage{
				{ID: "01JMSG00000000000000000001", Seq: 1, Role: "user", ContentText: "解决多设备同步与 CORS 跨域问题", Timestamp: "2026-12-17T01:01:00Z"},
				{ID: "01JMSG00000000000000000002", Seq: 2, Role: "assistant", ContentText: "已使用 sqlite-vec 和 FTS5 优化检索", Timestamp: "2026-12-17T01:02:00Z"},
			},
			RawChunk: &model.SyncRawChunk{
				Filename:     "cc-sess-1.jsonl",
				Offset:       0,
				RawSizeBytes: int64(len(chunk1Raw)),
				Encoding:     "zstd+base64",
				Data:         compressZstdBase64(t, chunk1Raw),
			},
		}},
		Handoffs: []model.SyncHandoffInput{{
			ID:                    "01JHOF00000000000000000001",
			ProjectGitFingerprint: "git@github.com:Kris/AgentPulse.git",
			LocalPath:             "/home/kris/code/agentpulse",
			SessionExternalID:     "cc-sess-1",
			AgentType:             "claude_code",
			Source:                "mcp",
			Summary:               "已完成多设备同步后端与 CORS 配置，下一步切到 Windows 联调",
			CompletedItems:        []string{"SQLite WAL", "FTS5 中文分词"},
			NextSteps:             []string{"Windows 联调测试"},
			Blockers:              []string{"待确认外网反代域名"},
			GitBranch:             "feat/sync",
			GitCommit:             "1a2b3c4",
			TouchedFiles:          []string{"server/internal/store/sqlite.go"},
		}},
	}

	// First push
	resp = env.doJSON("POST", "/api/v1/sync/push", linuxTok, linuxBatch)
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("first push failed %d: %s", resp.StatusCode, string(raw))
	}
	var push1 model.SyncPushResponse
	_ = json.NewDecoder(resp.Body).Decode(&push1)
	_ = resp.Body.Close()

	if push1.DeviceID != linuxDevID {
		t.Fatalf("expected device_id %s, got %s", linuxDevID, push1.DeviceID)
	}
	if push1.Processed.TaskMutations != 1 || push1.Processed.Handoffs != 1 || push1.Processed.Messages != 2 {
		t.Fatalf("unexpected first push processed counts: %+v", push1.Processed)
	}
	linuxProjID := push1.ResolvedProjects["github.com/kris/agentpulse"]
	if linuxProjID == "" {
		t.Fatalf("expected resolved github.com/kris/agentpulse, got %+v", push1.ResolvedProjects)
	}

	// Idempotent replay of exact same batch -> zero duplicates!
	resp = env.doJSON("POST", "/api/v1/sync/push", linuxTok, linuxBatch)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("replay push failed: %d", resp.StatusCode)
	}
	var pushReplay model.SyncPushResponse
	_ = json.NewDecoder(resp.Body).Decode(&pushReplay)
	_ = resp.Body.Close()
	if pushReplay.Processed.TaskMutations != 0 || pushReplay.Processed.Handoffs != 0 || pushReplay.Processed.Messages != 0 {
		t.Fatalf("replay should be idempotent with 0 processed, got %+v", pushReplay.Processed)
	}

	// Push second raw chunk at offset len(chunk1Raw)
	chunk2Batch := model.SyncPushRequest{
		BatchID: "01JTESTBATCH00000000000002",
		SessionDeltas: []model.SyncSessionDelta{{
			EventID:               "01JEVT00000000000000000003",
			AgentType:             "claude_code",
			ExternalSessionID:     "cc-sess-1",
			ProjectGitFingerprint: "https://github.com/kris/agentpulse.git",
			LocalPath:             "/home/kris/code/agentpulse",
			LastActiveAt:          "2026-12-17T01:15:00Z",
			RawChunk: &model.SyncRawChunk{
				Filename:     "cc-sess-1.jsonl",
				Offset:       int64(len(chunk1Raw)),
				RawSizeBytes: int64(len(chunk2Raw)),
				Encoding:     "zstd+base64",
				Data:         compressZstdBase64(t, chunk2Raw),
			},
		}},
	}
	resp = env.doJSON("POST", "/api/v1/sync/push", linuxTok, chunk2Batch)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk2 push failed: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Windows device pushes HTTPS form of same repo -> MUST match exact same project_id!
	winBatch := model.SyncPushRequest{
		BatchID: "01JTESTBATCH00000000000003",
		DeviceMeta: &model.SyncDeviceMeta{
			OS:                          "windows",
			Hostname:                    "WIN-PC",
			ActiveProjectGitFingerprint: "https://github.com/kris/agentpulse.git",
			ActiveLocalPath:             `C:\Users\Kris\Desktop\agentpulse`,
			ActiveBranch:                "feat/sync",
			ActiveAgent:                 "antigravity",
		},
	}
	resp = env.doJSON("POST", "/api/v1/sync/push", winTok, winBatch)
	var winPush model.SyncPushResponse
	_ = json.NewDecoder(resp.Body).Decode(&winPush)
	_ = resp.Body.Close()

	if winPush.ResolvedProjects["github.com/kris/agentpulse"] != linuxProjID {
		t.Fatalf("cross-device auto-match failed: linux=%s win=%s", linuxProjID, winPush.ResolvedProjects["github.com/kris/agentpulse"])
	}

	// Verify 2 bindings exist for the project
	resp = env.doJSON("GET", "/api/v1/projects/"+linuxProjID+"/bindings", accessTok, nil)
	bindings := decodeMap(t, resp)["bindings"].([]any)
	if len(bindings) != 2 {
		t.Fatalf("expected 2 cross-OS bindings, got %d", len(bindings))
	}

	// Verify FTS5 Chinese & English search
	for _, query := range []string{"多设备同步", "CORS", "sqlite-vec"} {
		resp = env.doJSON("GET", "/api/v1/search?q="+query, winTok, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("search %q failed: %d", query, resp.StatusCode)
		}
		var sr model.SearchResponse
		_ = json.NewDecoder(resp.Body).Decode(&sr)
		_ = resp.Body.Close()
		if len(sr.SessionHits) == 0 {
			t.Fatalf("expected session_hits for query %q, got 0", query)
		}
		if query == "多设备同步" && len(sr.HandoffHits) == 0 {
			t.Fatalf("expected handoff_hits for query %q, got 0", query)
		}
	}

	// Verify raw blob download (format=raw and format=zst)
	resp = env.doJSON("GET", "/api/v1/sessions", accessTok, nil)
	sessions := decodeMap(t, resp)["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}
	sessID := sessions[0].(map[string]any)["id"].(string)

	resp = env.doJSON("GET", "/api/v1/sessions/"+sessID+"/raw?format=raw", accessTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw download expected 200, got %d", resp.StatusCode)
	}
	rawBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(rawBytes) != chunk1Raw+chunk2Raw {
		t.Fatalf("raw reassembly mismatch:\ngot:  %q\nwant: %q", string(rawBytes), chunk1Raw+chunk2Raw)
	}

	resp = env.doJSON("GET", "/api/v1/sessions/"+sessID+"/raw?format=zst", accessTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("zst download expected 200, got %d", resp.StatusCode)
	}
	zstBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	zr, err := zstd.NewReader(bytes.NewReader(zstBytes))
	if err != nil {
		t.Fatalf("zstd reader on downloaded frames: %v", err)
	}
	decomp, err := io.ReadAll(zr)
	zr.Close()
	if err != nil || string(decomp) != chunk1Raw+chunk2Raw {
		t.Fatalf("zst frames decode mismatch: err=%v got=%q", err, string(decomp))
	}

	// Verify optimistic task version conflict on REST PATCH
	resp = env.doJSON("PATCH", "/api/v1/tasks/01JTASK0000000000000000001", accessTok, map[string]any{
		"status": "blocked", "expected_version": 99,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale expected_version expected 409, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("PATCH", "/api/v1/tasks/01JTASK0000000000000000001", accessTok, map[string]any{
		"status": "blocked", "progress_pct": 60, "expected_version": 1, "note": "waiting on domain",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid task patch expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Create overdue milestone -> verify notification & timeline & dashboard & mcp brief & sync pull
	resp = env.doJSON("POST", "/api/v1/milestones", accessTok, map[string]any{
		"project_id": linuxProjID,
		"title":      "Phase 1 MVP",
		"status":     "active",
		"start_date": "2026-12-01",
		"due_date":   "2026-12-10",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create milestone expected 201, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// MCP Brief from Windows device using git_fingerprint
	resp = env.doJSON("GET", "/api/v1/mcp/brief?git_fingerprint=https://github.com/kris/agentpulse.git", winTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mcp brief expected 200, got %d", resp.StatusCode)
	}
	var brief model.MCPBriefResponse
	_ = json.NewDecoder(resp.Body).Decode(&brief)
	_ = resp.Body.Close()
	if brief.Project == nil || brief.Project.ID != linuxProjID {
		t.Fatalf("mcp brief project mismatch: %+v", brief.Project)
	}
	if len(brief.RecentHandoffs) != 1 || len(brief.ActiveMilestones) != 1 || len(brief.Tasks) != 1 {
		t.Fatalf("mcp brief expected 1 handoff/milestone/task, got %d/%d/%d",
			len(brief.RecentHandoffs), len(brief.ActiveMilestones), len(brief.Tasks))
	}

	// Dashboard Overview
	resp = env.doJSON("GET", "/api/v1/dashboard/overview", accessTok, nil)
	var dash model.DashboardOverviewResponse
	_ = json.NewDecoder(resp.Body).Decode(&dash)
	_ = resp.Body.Close()
	if dash.Summary.TotalProjects != 1 || dash.Summary.OnlineDevices != 2 || dash.Summary.BlockedTasks != 1 {
		t.Fatalf("unexpected dashboard summary: %+v", dash.Summary)
	}
	if len(dash.ActivityHeatmap) != 30 {
		t.Fatalf("expected 30 heatmap days, got %d", len(dash.ActivityHeatmap))
	}

	// Timeline
	resp = env.doJSON("GET", "/api/v1/timeline", accessTok, nil)
	var tl model.TimelineResponse
	_ = json.NewDecoder(resp.Body).Decode(&tl)
	_ = resp.Body.Close()
	if len(tl.Projects) != 1 || len(tl.Projects[0].Milestones) != 1 || !tl.Projects[0].Milestones[0].IsOverdue {
		t.Fatalf("expected 1 overdue milestone in timeline: %+v", tl.Projects)
	}

	// Notifications (handoff_created + milestone_overdue)
	resp = env.doJSON("GET", "/api/v1/notifications?unread_only=true", accessTok, nil)
	notifData := decodeMap(t, resp)
	notifs := notifData["notifications"].([]any)
	if len(notifs) < 2 {
		t.Fatalf("expected at least 2 notifications (handoff + overdue milestone), got %d", len(notifs))
	}
	resp = env.doJSON("POST", "/api/v1/notifications/read", accessTok, map[string]any{"mark_all": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark notifications read failed: %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// SSE stream receives initial connected event and live published event
	sseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, "GET", env.srv.URL+"/api/v1/events/stream?token="+accessTok, nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE stream connect failed: err=%v resp=%v", err, sseResp)
	}
	scanner := bufio.NewScanner(sseResp.Body)
	gotConnected := false
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "event: connected") {
			gotConnected = true
			break
		}
	}
	_ = sseResp.Body.Close()
	if !gotConnected {
		t.Fatalf("expected initial 'event: connected' SSE frame")
	}

	// Online hot backup (VACUUM INTO)
	resp = env.doJSON("POST", "/api/v1/admin/backup", accessTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("backup expected 200, got %d", resp.StatusCode)
	}
	var bInfo model.BackupInfo
	_ = json.NewDecoder(resp.Body).Decode(&bInfo)
	_ = resp.Body.Close()
	if bInfo.SizeBytes <= 0 {
		t.Fatalf("expected non-empty backup, got %+v", bInfo)
	}
	if _, err := os.Stat(filepath.FromSlash(bInfo.Path)); err != nil {
		t.Fatalf("backup file not found on disk: %v", err)
	}
}
