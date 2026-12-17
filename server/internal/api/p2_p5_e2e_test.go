package api_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentpulse/server/internal/api"
	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

func buildMinimalFlatePDF(text string) []byte {
	var streamBuf bytes.Buffer
	zw := zlib.NewWriter(&streamBuf)
	_, _ = fmt.Fprintf(zw, "BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
	_ = zw.Close()
	compressed := streamBuf.Bytes()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	fmt.Fprintf(&pdf, "1 0 obj << /Length %d /Filter /FlateDecode >>\nstream\n", len(compressed))
	pdf.Write(compressed)
	pdf.WriteString("\nendstream\nendobj\n%%EOF\n")
	return pdf.Bytes()
}

func TestPhase2To5EndToEndIntegration(t *testing.T) {
	// 1. Local mock BYOK OpenAI-compatible LLM + Embedding server
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			var req struct {
				Input any    `json:"input"`
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var texts []string
			switch v := req.Input.(type) {
			case string:
				texts = []string{v}
			case []any:
				for _, item := range v {
					if s, ok := item.(string); ok {
						texts = append(texts, s)
					}
				}
			}
			data := make([]map[string]any, 0, len(texts))
			for i, txt := range texts {
				lower := strings.ToLower(txt)
				vec := []float32{0.1, 0.1, 0.1, 0.1}
				if strings.Contains(lower, "sqlite") || strings.Contains(lower, "wal") {
					vec = []float32{0.95, 0.05, 0.0, 0.0}
				} else if strings.Contains(lower, "tauri") || strings.Contains(lower, "sidecar") {
					vec = []float32{0.05, 0.95, 0.0, 0.0}
				}
				data = append(data, map[string]any{
					"index":     i,
					"embedding": vec,
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": req.Model,
				"data":  data,
				"usage": map[string]any{"prompt_tokens": 12, "total_tokens": 12},
			})

		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req struct {
				Model    string `json:"model"`
				Stream   bool   `json:"stream"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			promptCombined := ""
			for _, m := range req.Messages {
				promptCombined += m.Content + "\n"
			}

			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fl, _ := w.(http.Flusher)
				chunks := []string{
					"SQLite 开启 WAL 模式可支持单容器高并发读写 [1]",
					"，并通过 Tauri Sidecar 完成本地脱敏同步 [2]。",
				}
				for _, ch := range chunks {
					frame, _ := json.Marshal(map[string]any{
						"model": req.Model,
						"choices": []map[string]any{
							{"delta": map[string]any{"content": ch}},
						},
					})
					_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
					if fl != nil {
						fl.Flush()
					}
				}
				_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
				if fl != nil {
					fl.Flush()
				}
				return
			}

			reply := "OK"
			if strings.Contains(promptCombined, "completed_items") {
				reply = `{"summary":"Fallback summary of idle SQLite debug session","completed_items":["Verified WAL mode"],"next_steps":["Deploy container"],"blockers":[],"touched_files":["server/internal/store/sqlite.go"]}`
			} else if strings.Contains(promptCombined, "根因") || strings.Contains(promptCombined, "沉淀") || strings.Contains(promptCombined, "Distill") || len(promptCombined) > 120 {
				reply = "## 问题背景\n跨设备 SQLite WAL 锁排查。\n\n## 解决方案\n配置 `MaxOpenConns(1)` 与 `busy_timeout=5000`。"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": req.Model,
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": reply}},
				},
				"usage": map[string]any{"prompt_tokens": 30, "completion_tokens": 20, "total_tokens": 50},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer llmSrv.Close()

	// 2. Local mock Web article server for KB URL clipper
	articleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>Tauri Sidecar Architecture</title><script>evil()</script></head><body><nav>Menu</nav><article><h1>Tauri Sidecar Guide</h1><p>Tauri v2 manages the Go agentpulse daemon sidecar in the system tray.</p></article></body></html>`)
	}))
	defer articleSrv.Close()

	// 3. Local mock Webhook receiver verifying HMAC-SHA256 signature
	const webhookSecret = "whsec_e2e_test_secret_987654"
	var whMu sync.Mutex
	var receivedWebhooks []model.NotificationEvent
	var validSignatures int
	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sig := r.Header.Get("X-AgentPulse-Signature")
		mac := hmac.New(sha256.New, []byte(webhookSecret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))

		var ev model.NotificationEvent
		_ = json.Unmarshal(body, &ev)

		whMu.Lock()
		receivedWebhooks = append(receivedWebhooks, ev)
		if sig == expected {
			validSignatures++
		}
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"received":true}`))
	}))
	defer webhookSrv.Close()

	// Boot full wired AgentPulse Server
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	jwtKey := bytes.Repeat([]byte("j"), 32)
	masterKey := bytes.Repeat([]byte("m"), 32)
	authMgr := auth.NewManager(jwtKey, time.Hour, 24*time.Hour)
	broker := sse.NewBroker()
	apiSrv := api.NewServer(st, authMgr, broker, api.WithMasterKey(masterKey))
	ts := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(func() {
		ts.Close()
		broker.Close()
		_ = st.Close()
	})
	env := &testEnv{t: t, store: st, broker: broker, srv: ts}

	// Verify Phase 2 Embedded Web SPA root & client-route fallback
	for _, spaPath := range []string{"/", "/kanban", "/kb"} {
		resp, err := http.Get(ts.URL + spaPath)
		if err != nil {
			t.Fatalf("GET %s: %v", spaPath, err)
		}
		htmlBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), `id="root"`) {
			t.Fatalf("SPA route %s expected 200 HTML with id=root, got status=%d", spaPath, resp.StatusCode)
		}
	}

	// Admin Setup + Project + Device creation
	resp := env.doJSON("POST", "/api/v1/auth/setup", "", map[string]string{
		"username": "admin",
		"password": "admin-password-123",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status=%d", resp.StatusCode)
	}
	adminToken := decodeMap(t, resp)["access_token"].(string)

	resp = env.doJSON("POST", "/api/v1/projects", adminToken, map[string]string{
		"name":            "AgentPulse",
		"git_fingerprint": "github.com/kr1sslin/agentpulse",
	})
	projID := decodeMap(t, resp)["project"].(map[string]any)["id"].(string)

	resp = env.doJSON("POST", "/api/v1/devices", adminToken, map[string]string{
		"name":     "Win-Workstation",
		"os":       "windows",
		"hostname": "KRISS-PC",
	})
	devMap := decodeMap(t, resp)
	devToken := devMap["token"].(string)

	// Phase 3: Register BYOK LLM Provider + verify encrypted key masking + test + bind slots
	const rawAPIKey = "sk-test-secret-key-1234567890"
	resp = env.doJSON("POST", "/api/v1/llm/providers", adminToken, map[string]any{
		"name":          "LocalMockOpenAI",
		"protocol":      "openai_compat",
		"base_url":      llmSrv.URL + "/v1",
		"api_key":       rawAPIKey,
		"default_model": "gpt-4o-mini-mock",
		"enabled":       true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create provider expected 201, got %d", resp.StatusCode)
	}
	provObj := decodeMap(t, resp)["provider"].(map[string]any)
	provID := provObj["id"].(string)
	if provObj["api_key_masked"] == rawAPIKey || provObj["has_api_key"] != true {
		t.Fatalf("provider API key was not properly masked: %+v", provObj)
	}

	resp = env.doJSON("POST", "/api/v1/llm/providers/"+provID+"/test", adminToken, map[string]any{"mode": "chat"})
	if decodeMap(t, resp)["ok"] != true {
		t.Fatalf("expected provider connectivity test ok=true")
	}

	resp = env.doJSON("PUT", "/api/v1/llm/slots", adminToken, map[string]any{
		"slots": []map[string]any{
			{"slot": "qa", "provider_id": provID, "model_id": "gpt-4o-mini-mock"},
			{"slot": "summary", "provider_id": provID, "model_id": "gpt-4o-mini-mock"},
			{"slot": "embedding", "provider_id": provID, "model_id": "text-embedding-mock", "dimensions": 4},
		},
		"fallback_summary_enabled":       true,
		"fallback_silence_threshold_sec": 60,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/v1/llm/slots status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Phase 3: 4 Knowledge Base Ingestion Pipelines
	// (1) Manual Markdown Note with H1/H2 headings
	resp = env.doJSON("POST", "/api/v1/kb/documents", adminToken, map[string]any{
		"project_id":  projID,
		"title":       "SQLite WAL 并发铁律",
		"source_type": "note",
		"content_md":  "# 存储架构\n## SQLite WAL 模式\n单容器 SQLite 开启 WAL 与 FTS5 全文检索，设置 MaxOpenConns(1) 避免写锁冲突。",
		"tags":        []string{"sqlite", "architecture"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create kb doc status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// (2) URL WebClip import
	resp = env.doJSON("POST", "/api/v1/kb/import/url", adminToken, map[string]any{
		"url":        articleSrv.URL + "/tauri-guide",
		"project_id": projID,
		"tags":       []string{"tauri"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("import url status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// (3) Multipart PDF upload
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	_ = mpWriter.WriteField("project_id", projID)
	_ = mpWriter.WriteField("title", "PDF Spec Extract")
	fw, _ := mpWriter.CreateFormFile("file", "spec.pdf")
	_, _ = fw.Write(buildMinimalFlatePDF("SQLite RRF Vector Hybrid Search Design"))
	_ = mpWriter.Close()

	mpReq, _ := http.NewRequest("POST", ts.URL+"/api/v1/kb/import/file", &mpBuf)
	mpReq.Header.Set("Authorization", "Bearer "+adminToken)
	mpReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	mpResp, err := http.DefaultClient.Do(mpReq)
	if err != nil || mpResp.StatusCode != http.StatusCreated {
		t.Fatalf("import pdf err=%v status=%d", err, mpResp.StatusCode)
	}
	_ = mpResp.Body.Close()

	// (4) Agent Session Sync -> Auto-RAG Indexing + LLM Fallback Summary + One-Click Promote
	oldTime := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	resp = env.doJSON("POST", "/api/v1/sync/push", devToken, model.SyncPushRequest{
		BatchID: "batch-e2e-01",
		SessionDeltas: []model.SyncSessionDelta{
			{
				EventID:               "ev-sess-e2e-1",
				AgentType:             model.AgentAntigravity,
				ExternalSessionID:     "conv-e2e-001",
				ProjectGitFingerprint: "github.com/kr1sslin/agentpulse",
				Title:                 "排查 SQLite WAL 与 Tauri Sidecar 联调",
				StartedAt:             oldTime,
				LastActiveAt:          oldTime,
				Messages: []model.SyncSessionMessage{
					{ID: "m1", Seq: 1, Role: "user", ContentText: "为什么 SQLite WAL 需要单连接池？", Timestamp: oldTime},
					{ID: "m2", Seq: 2, Role: "assistant", ContentText: "为防止 modernc.org/sqlite 并发事务触发 SQLITE_BUSY，应在 rows.Close() 后再执行写操作。", Timestamp: oldTime},
				},
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sync/push status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("GET", "/api/v1/sessions", adminToken, nil)
	sessions := decodeMap(t, resp)["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("expected 1 synced session, got %d", len(sessions))
	}
	sessionID := sessions[0].(map[string]any)["id"].(string)

	// One-click Promote Session with use_llm_distill=true
	resp = env.doJSON("POST", "/api/v1/kb/promote", adminToken, map[string]any{
		"session_id":      sessionID,
		"project_id":      projID,
		"use_llm_distill": true,
		"tags":            []string{"curated"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("kb/promote status=%d", resp.StatusCode)
	}
	promotedDoc := decodeMap(t, resp)["document"].(map[string]any)
	if promotedDoc["source_type"] != "curated" {
		t.Fatalf("expected source_type=curated, got %v", promotedDoc["source_type"])
	}

	// Verify global /api/v1/search includes kb_hits alongside session_hits
	resp = env.doJSON("GET", "/api/v1/search?q=SQLite", adminToken, nil)
	searchData := decodeMap(t, resp)
	if len(searchData["kb_hits"].([]any)) == 0 || len(searchData["session_hits"].([]any)) == 0 {
		t.Fatalf("expected both kb_hits and session_hits for SQLite query: %+v", searchData)
	}

	// Streaming SSE POST /api/v1/kb/ask
	resp = env.doJSON("POST", "/api/v1/kb/ask", adminToken, map[string]any{
		"query":      "SQLite WAL 与 Tauri Sidecar 如何配合？",
		"scope":      "all",
		"project_id": projID,
		"top_k":      5,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("kb/ask expected 200 SSE, got %d", resp.StatusCode)
	}
	sseRaw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	sseText := string(sseRaw)
	for _, marker := range []string{"event: meta", "event: citations", "event: delta", "event: done", "[1]"} {
		if !strings.Contains(sseText, marker) {
			t.Fatalf("SSE /api/v1/kb/ask stream missing %q:\n%s", marker, sseText)
		}
	}

	// Run optional LLM Fallback Summary pass on idle session without handoff
	generated, err := apiSrv.LLM().RunFallbackSummaryPass(context.Background())
	if err != nil || generated != 1 {
		t.Fatalf("RunFallbackSummaryPass expected generated=1 err=nil, got generated=%d err=%v", generated, err)
	}

	// Verify LLM Usage metrics recorded calls
	resp = env.doJSON("GET", "/api/v1/llm/usage?days=7", adminToken, nil)
	usageMap := decodeMap(t, resp)
	if int(usageMap["total_calls"].(float64)) < 3 {
		t.Fatalf("expected >= 3 recorded LLM usage calls, got %+v", usageMap)
	}

	// Phase 5: Register signed Generic Webhook, test push, and trigger real task_blocked event
	resp = env.doJSON("POST", "/api/v1/webhooks", adminToken, map[string]any{
		"name":       "OpsWebhook",
		"kind":       "generic",
		"target_url": webhookSrv.URL + "/hook",
		"secret":     webhookSecret,
		"events":     []string{"task_blocked"},
		"enabled":    true,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create webhook status=%d", resp.StatusCode)
	}
	whID := decodeMap(t, resp)["webhook"].(map[string]any)["id"].(string)

	resp = env.doJSON("POST", "/api/v1/webhooks/"+whID+"/test", adminToken, nil)
	if decodeMap(t, resp)["ok"] != true {
		t.Fatalf("expected webhook test push ok=true")
	}

	// Create a blocked task -> triggers InsertNotification("task_blocked") -> async Webhook delivery
	resp = env.doJSON("POST", "/api/v1/tasks", adminToken, map[string]any{
		"project_id": projID,
		"title":      "Fix production reverse proxy",
		"status":     "blocked",
		"priority":   "p0",
		"note":       "Waiting on DNS record",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create blocked task status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Wait briefly for async NotifyEvent goroutine to deliver signed webhook
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		whMu.Lock()
		cnt := len(receivedWebhooks)
		sigs := validSignatures
		whMu.Unlock()
		if cnt >= 2 && sigs >= 2 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	whMu.Lock()
	gotCount := len(receivedWebhooks)
	gotValidSigs := validSignatures
	whMu.Unlock()
	if gotCount < 2 || gotValidSigs < 2 {
		t.Fatalf("expected >= 2 HMAC-verified webhook deliveries (test + task_blocked), got count=%d validSigs=%d", gotCount, gotValidSigs)
	}

	// Verify System Settings & Admin Cleanup endpoints
	resp = env.doJSON("GET", "/api/v1/settings", adminToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/settings status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	resp = env.doJSON("POST", "/api/v1/admin/cleanup", adminToken, map[string]any{"retention_days": 30, "max_raw_mb": 1024})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/admin/cleanup status=%d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}
