package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

type testEnv struct {
	st     *store.Store
	box    *auth.SecretBox
	broker *sse.Broker
	svc    *Service
	mux    *http.ServeMux
	token  string
}

func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	masterKey := bytes.Repeat([]byte{0x42}, 32)
	box := auth.NewSecretBox(masterKey)
	broker := sse.NewBroker()
	t.Cleanup(func() { broker.Close() })

	authMgr := auth.NewManager(bytes.Repeat([]byte{0x24}, 32), time.Hour, 24*time.Hour)
	mw := auth.NewMiddleware(authMgr, st)
	token, _, err := authMgr.IssueAccessToken(&model.User{ID: "admin-1", Username: "admin"})
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	svc := NewService(st, box, broker)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux, mw)

	return &testEnv{
		st:     st,
		box:    box,
		broker: broker,
		svc:    svc,
		mux:    mux,
		token:  token,
	}
}

func (e *testEnv) doJSON(t *testing.T, method, path string, body any, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	var rBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rBody = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rBody)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func TestProviderCRUDSecretsAndPatchSemantics(t *testing.T) {
	env := setupTestEnv(t)

	// Unauthenticated request rejected.
	unauth := env.doJSON(t, http.MethodGet, "/api/v1/llm/providers", nil, false)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauth.Code)
	}

	plainKey := "sk-live-super-secret-key-987654"
	createRec := env.doJSON(t, http.MethodPost, "/api/v1/llm/providers", map[string]any{
		"name":           "My OpenAI",
		"protocol":       "openai_compat",
		"base_url":       "http://127.0.0.1:9999/v1/",
		"api_key":        plainKey,
		"default_model":  "gpt-4o-mini",
		"custom_headers": map[string]string{"X-Org": "pulse"},
		"enabled":        true,
	}, true)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create provider status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	if strings.Contains(createRec.Body.String(), plainKey) {
		t.Fatalf("plaintext api key leaked in create response: %s", createRec.Body.String())
	}

	var created struct {
		Provider model.LLMProvider `json:"provider"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create: %v", err)
	}
	p := created.Provider
	if !p.HasAPIKey || p.APIKeyMasked != auth.MaskSecret(plainKey) {
		t.Fatalf("unexpected masked key: has=%v masked=%q", p.HasAPIKey, p.APIKeyMasked)
	}
	if p.BaseURL != "http://127.0.0.1:9999/v1" {
		t.Fatalf("expected trailing slash trimmed, got %q", p.BaseURL)
	}

	// Verify DB stores ciphertext (not plaintext) and decrypts properly.
	var storedEnc string
	if err := env.st.DB().QueryRow(`SELECT api_key_enc FROM llm_providers WHERE id = ?`, p.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("query stored api_key_enc: %v", err)
	}
	if storedEnc == "" || strings.Contains(storedEnc, plainKey) {
		t.Fatalf("expected encrypted api_key_enc, got %q", storedEnc)
	}
	decrypted, err := env.box.Decrypt(storedEnc)
	if err != nil || decrypted != plainKey {
		t.Fatalf("decrypt mismatch: got %q err=%v", decrypted, err)
	}

	// PATCH with omitted api_key preserves existing encrypted key.
	patchKeep := env.doJSON(t, http.MethodPatch, "/api/v1/llm/providers/"+p.ID, map[string]any{
		"name": "My OpenAI Renamed",
	}, true)
	if patchKeep.Code != http.StatusOK {
		t.Fatalf("patch keep status=%d body=%s", patchKeep.Code, patchKeep.Body.String())
	}
	recAfterKeep, err := env.svc.getProviderRecord(context.Background(), p.ID)
	if err != nil {
		t.Fatalf("getProviderRecord: %v", err)
	}
	if recAfterKeep.Provider.Name != "My OpenAI Renamed" || !recAfterKeep.Provider.HasAPIKey {
		t.Fatalf("unexpected provider after patch keep: %+v", recAfterKeep.Provider)
	}
	if dec, _ := env.svc.decryptProviderKey(recAfterKeep); dec != plainKey {
		t.Fatalf("expected preserved key %q, got %q", plainKey, dec)
	}

	// PATCH with new api_key re-encrypts and updates mask.
	newKey := "sk-rotated-brand-new-secret-1234"
	patchRotate := env.doJSON(t, http.MethodPatch, "/api/v1/llm/providers/"+p.ID, map[string]any{
		"api_key": newKey,
	}, true)
	if patchRotate.Code != http.StatusOK {
		t.Fatalf("patch rotate status=%d body=%s", patchRotate.Code, patchRotate.Body.String())
	}
	if strings.Contains(patchRotate.Body.String(), newKey) {
		t.Fatalf("plaintext rotated key leaked in response")
	}
	recAfterRotate, _ := env.svc.getProviderRecord(context.Background(), p.ID)
	if dec, _ := env.svc.decryptProviderKey(recAfterRotate); dec != newKey {
		t.Fatalf("expected rotated key %q, got %q", newKey, dec)
	}
	if recAfterRotate.Provider.APIKeyMasked != auth.MaskSecret(newKey) {
		t.Fatalf("mask not updated: got %q", recAfterRotate.Provider.APIKeyMasked)
	}

	// PATCH with empty string clears api_key.
	patchClear := env.doJSON(t, http.MethodPatch, "/api/v1/llm/providers/"+p.ID, map[string]any{
		"api_key": "",
	}, true)
	if patchClear.Code != http.StatusOK {
		t.Fatalf("patch clear status=%d body=%s", patchClear.Code, patchClear.Body.String())
	}
	recAfterClear, _ := env.svc.getProviderRecord(context.Background(), p.ID)
	if recAfterClear.Provider.HasAPIKey || recAfterClear.Provider.APIKeyMasked != "" || recAfterClear.APIKeyEnc != "" {
		t.Fatalf("expected cleared key, got %+v enc=%q", recAfterClear.Provider, recAfterClear.APIKeyEnc)
	}

	// List & Delete.
	listRec := env.doJSON(t, http.MethodGet, "/api/v1/llm/providers", nil, true)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d", listRec.Code)
	}
	var listed struct {
		Providers []model.LLMProvider `json:"providers"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listed)
	if len(listed.Providers) != 1 || listed.Providers[0].ID != p.ID {
		t.Fatalf("unexpected list result: %+v", listed.Providers)
	}

	delRec := env.doJSON(t, http.MethodDelete, "/api/v1/llm/providers/"+p.ID, nil, true)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	delAgain := env.doJSON(t, http.MethodDelete, "/api/v1/llm/providers/"+p.ID, nil, true)
	if delAgain.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting absent provider, got %d", delAgain.Code)
	}
}

func TestSlotsAndSystemSettingsSync(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	// Seed custom retention settings to verify PUT /api/v1/llm/slots preserves them.
	if _, err := env.st.UpdateSystemSettings(ctx, model.SystemSettings{
		RawBlobRetentionDays:        45,
		RawBlobMaxMB:                1024,
		FallbackSummaryEnabled:      false,
		FallbackSilenceThresholdSec: 1800,
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	// Initial GET returns all 3 slots unbound.
	getInit := env.doJSON(t, http.MethodGet, "/api/v1/llm/slots", nil, true)
	if getInit.Code != http.StatusOK {
		t.Fatalf("get slots status=%d", getInit.Code)
	}
	var initCfg model.LLMSlotsConfig
	_ = json.Unmarshal(getInit.Body.Bytes(), &initCfg)
	if len(initCfg.Slots) != 3 || initCfg.FallbackSummaryEnabled || initCfg.FallbackSilenceThresholdSec != 1800 {
		t.Fatalf("unexpected initial slots config: %+v", initCfg)
	}

	prov, err := env.svc.createProvider(ctx, createProviderInput{
		Name:         "Local Provider",
		Protocol:     model.LLMProtocolOllama,
		BaseURL:      "http://127.0.0.1:11434",
		DefaultModel: "qwen2.5:7b",
	})
	if err != nil {
		t.Fatalf("createProvider: %v", err)
	}

	// Bind qa & summary slots and enable fallback summary.
	putRec := env.doJSON(t, http.MethodPut, "/api/v1/llm/slots", map[string]any{
		"slots": []map[string]any{
			{"slot": "qa", "provider_id": prov.ID, "model_id": "qwen2.5:14b"},
			{"slot": "summary", "provider_id": prov.ID}, // should inherit default_model
		},
		"fallback_summary_enabled":       true,
		"fallback_silence_threshold_sec": 900,
	}, true)
	if putRec.Code != http.StatusOK {
		t.Fatalf("put slots status=%d body=%s", putRec.Code, putRec.Body.String())
	}

	if !env.svc.HasSlot(ctx, model.LLMSlotQA) || !env.svc.HasSlot(ctx, model.LLMSlotSummary) || env.svc.HasSlot(ctx, model.LLMSlotEmbedding) {
		t.Fatalf("unexpected HasSlot states")
	}
	pid, mid, err := env.svc.ResolveSlotModel(ctx, model.LLMSlotSummary)
	if err != nil || pid != prov.ID || mid != "qwen2.5:7b" {
		t.Fatalf("ResolveSlotModel summary: pid=%q mid=%q err=%v", pid, mid, err)
	}

	// Check SystemSettings preserved retention fields while updating fallback fields.
	sysCfg := env.st.GetSystemSettings(ctx)
	if sysCfg.RawBlobRetentionDays != 45 || sysCfg.RawBlobMaxMB != 1024 || !sysCfg.FallbackSummaryEnabled || sysCfg.FallbackSilenceThresholdSec != 900 {
		t.Fatalf("unexpected system settings after PUT slots: %+v", sysCfg)
	}

	// Disabling provider makes HasSlot false and Chat return ErrLLMNotConfigured.
	disabled := false
	if _, err := env.svc.updateProvider(ctx, prov.ID, updateProviderInput{Enabled: &disabled}); err != nil {
		t.Fatalf("disable provider: %v", err)
	}
	if env.svc.HasSlot(ctx, model.LLMSlotQA) {
		t.Fatalf("expected HasSlot false when bound provider is disabled")
	}
	if _, err := env.svc.Chat(ctx, model.LLMSlotQA, contracts.ChatRequest{Messages: []contracts.ChatMessage{{Role: "user", Content: "hi"}}}); !errors.Is(err, contracts.ErrLLMNotConfigured) {
		t.Fatalf("expected ErrLLMNotConfigured, got %v", err)
	}

	// Re-enable and then unbind qa slot via empty provider_id.
	enabled := true
	_, _ = env.svc.updateProvider(ctx, prov.ID, updateProviderInput{Enabled: &enabled})
	unbindRec := env.doJSON(t, http.MethodPut, "/api/v1/llm/slots", map[string]any{
		"slots": []map[string]any{
			{"slot": "qa", "provider_id": ""},
		},
	}, true)
	if unbindRec.Code != http.StatusOK {
		t.Fatalf("unbind status=%d body=%s", unbindRec.Code, unbindRec.Body.String())
	}
	if env.svc.HasSlot(ctx, model.LLMSlotQA) {
		t.Fatalf("expected qa slot unbound")
	}
	if !env.svc.HasSlot(ctx, model.LLMSlotSummary) {
		t.Fatalf("expected summary slot still bound")
	}
}

func TestOpenAICompatAdapterChatStreamEmbedAndTest(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	var authHeaderSeen, customHeaderSeen string
	var chatCalls, embedCalls int32

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaderSeen = r.Header.Get("Authorization")
		customHeaderSeen = r.Header.Get("X-Pulse-Tenant")

		switch r.URL.Path {
		case "/v1/chat/completions":
			atomic.AddInt32(&chatCalls, 1)
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if stream, _ := req["stream"].(bool); stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fl, _ := w.(http.Flusher)
				chunks := []string{
					`data: {"model":"gpt-4o-mini","choices":[{"delta":{"content":"Hello "}}]}`,
					`data: {"model":"gpt-4o-mini","choices":[{"delta":{"content":"AgentPulse!"}}]}`,
					`data: [DONE]`,
				}
				for _, c := range chunks {
					fmt.Fprintln(w, c)
					fmt.Fprintln(w)
					if fl != nil {
						fl.Flush()
					}
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": "OK from OpenAI"}},
				},
				"usage": map[string]any{
					"prompt_tokens":     14,
					"completion_tokens": 6,
					"total_tokens":      20,
				},
			})

		case "/v1/embeddings":
			atomic.AddInt32(&embedCalls, 1)
			var embReq struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&embReq)
			w.Header().Set("Content-Type", "application/json")
			if len(embReq.Input) == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"model": "text-embedding-3-small",
					"data": []map[string]any{
						{"index": 0, "embedding": []float32{0.1, 0.2, 0.3}},
					},
					"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4},
				})
				return
			}
			// Intentionally return indices out of order to verify sorting.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "text-embedding-3-small",
				"data": []map[string]any{
					{"index": 1, "embedding": []float32{0.3, 0.4, 0.5}},
					{"index": 0, "embedding": []float32{0.1, 0.2, 0.3}},
				},
				"usage": map[string]any{
					"prompt_tokens": 9,
					"total_tokens":  9,
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	// Test BaseURL WITHOUT /v1 suffix -> auto-normalized to /v1/chat/completions & /v1/embeddings.
	provNoV1, err := env.svc.createProvider(ctx, createProviderInput{
		Name:          "OpenAI NoV1",
		Protocol:      model.LLMProtocolOpenAICompat,
		BaseURL:       mock.URL,
		APIKey:        "sk-openai-test-key",
		DefaultModel:  "gpt-4o-mini",
		CustomHeaders: map[string]string{"X-Pulse-Tenant": "lab-1"},
	})
	if err != nil {
		t.Fatalf("createProvider no v1: %v", err)
	}
	// Test BaseURL WITH /v1 suffix too.
	provWithV1, err := env.svc.createProvider(ctx, createProviderInput{
		Name:         "OpenAI WithV1",
		Protocol:     model.LLMProtocolOpenAICompat,
		BaseURL:      mock.URL + "/v1",
		APIKey:       "sk-openai-test-key",
		DefaultModel: "text-embedding-3-small",
	})
	if err != nil {
		t.Fatalf("createProvider with v1: %v", err)
	}

	_, err = env.svc.updateSlotsConfig(ctx, []slotBindingInput{
		{Slot: model.LLMSlotQA, ProviderID: provNoV1.ID, ModelID: "gpt-4o-mini"},
		{Slot: model.LLMSlotEmbedding, ProviderID: provWithV1.ID, ModelID: "text-embedding-3-small"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("bind slots: %v", err)
	}

	// 1. Non-stream Chat.
	chatResp, err := env.svc.Chat(ctx, model.LLMSlotQA, contracts.ChatRequest{
		SystemPrompt: "Be brief.",
		Messages:     []contracts.ChatMessage{{Role: "user", Content: "Say OK"}},
		Operation:    "qa",
	})
	if err != nil {
		t.Fatalf("Chat error: %v", err)
	}
	if chatResp.Content != "OK from OpenAI" || chatResp.PromptTokens != 14 || chatResp.CompletionTokens != 6 {
		t.Fatalf("unexpected chat response: %+v", chatResp)
	}
	if authHeaderSeen != "Bearer sk-openai-test-key" || customHeaderSeen != "lab-1" {
		t.Fatalf("headers mismatch: auth=%q custom=%q", authHeaderSeen, customHeaderSeen)
	}

	// 2. Stream Chat (no usage returned -> fallback char/4 estimation).
	var deltas []string
	streamResp, err := env.svc.ChatStream(ctx, model.LLMSlotQA, contracts.ChatRequest{
		Messages: []contracts.ChatMessage{{Role: "user", Content: "Stream a greeting to AgentPulse"}},
	}, func(delta string) error {
		deltas = append(deltas, delta)
		return nil
	})
	if err != nil {
		t.Fatalf("ChatStream error: %v", err)
	}
	if streamResp.Content != "Hello AgentPulse!" || len(deltas) != 2 {
		t.Fatalf("unexpected stream output: content=%q deltas=%v", streamResp.Content, deltas)
	}
	if streamResp.PromptTokens <= 0 || streamResp.CompletionTokens <= 0 || streamResp.TotalTokens != streamResp.PromptTokens+streamResp.CompletionTokens {
		t.Fatalf("expected estimated tokens fallback, got %+v", streamResp)
	}

	// 3. Embeddings (ordered by index) + slot dimension auto-update.
	vecs, embModel, err := env.svc.Embed(ctx, []string{"first doc", "second doc"})
	if err != nil {
		t.Fatalf("Embed error: %v", err)
	}
	if embModel != "text-embedding-3-small" || len(vecs) != 2 || vecs[0][0] != 0.1 || vecs[1][0] != 0.3 {
		t.Fatalf("unexpected embed result: model=%q vecs=%v", embModel, vecs)
	}
	slotsCfg, _ := env.svc.getSlotsConfig(ctx)
	for _, sl := range slotsCfg.Slots {
		if sl.Slot == model.LLMSlotEmbedding && sl.Dimensions != 3 {
			t.Fatalf("expected embedding slot dimensions updated to 3, got %d", sl.Dimensions)
		}
	}

	// 4. Connectivity test endpoint (chat default + embedding mode).
	testChat := env.doJSON(t, http.MethodPost, "/api/v1/llm/providers/"+provNoV1.ID+"/test", nil, true)
	if testChat.Code != http.StatusOK {
		t.Fatalf("test chat status=%d body=%s", testChat.Code, testChat.Body.String())
	}
	var testChatResp model.LLMProviderTestResponse
	_ = json.Unmarshal(testChat.Body.Bytes(), &testChatResp)
	if !testChatResp.OK || testChatResp.Reply != "OK from OpenAI" {
		t.Fatalf("unexpected test chat resp: %+v", testChatResp)
	}

	testEmb := env.doJSON(t, http.MethodPost, "/api/v1/llm/providers/"+provWithV1.ID+"/test", map[string]any{
		"mode": "embedding",
	}, true)
	if testEmb.Code != http.StatusOK {
		t.Fatalf("test embed status=%d body=%s", testEmb.Code, testEmb.Body.String())
	}
	var testEmbResp model.LLMProviderTestResponse
	_ = json.Unmarshal(testEmb.Body.Bytes(), &testEmbResp)
	if !testEmbResp.OK || testEmbResp.Dimensions != 3 {
		t.Fatalf("expected test embed ok with dimensions=3, got %+v", testEmbResp)
	}
	// Verify usage endpoint aggregates all recorded calls!
	usageRec := env.doJSON(t, http.MethodGet, "/api/v1/llm/usage?days=30", nil, true)
	if usageRec.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", usageRec.Code, usageRec.Body.String())
	}
	var usage model.LLMUsageSummary
	_ = json.Unmarshal(usageRec.Body.Bytes(), &usage)
	if usage.TotalCalls < 4 || usage.TotalTokens <= 0 || len(usage.ByDay) == 0 || len(usage.ByModel) == 0 {
		t.Fatalf("unexpected usage summary: %+v", usage)
	}
	if atomic.LoadInt32(&chatCalls) < 3 || atomic.LoadInt32(&embedCalls) < 1 {
		t.Fatalf("unexpected call counts chat=%d embed=%d", chatCalls, embedCalls)
	}
}

func TestAnthropicAdapterChatStreamAndHeaders(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	var seenKey, seenVersion, seenCustom, seenSystem string

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.NotFound(w, r)
			return
		}
		seenKey = r.Header.Get("x-api-key")
		seenVersion = r.Header.Get("anthropic-version")
		seenCustom = r.Header.Get("X-Anthropic-Beta")

		var req struct {
			Model  string `json:"model"`
			System string `json:"system"`
			Stream bool   `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenSystem = req.System

		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			lines := []string{
				"event: message_start",
				`data: {"type":"message_start","message":{"model":"claude-3-5-sonnet-20241022","usage":{"input_tokens":31,"output_tokens":1}}}`,
				"",
				"event: content_block_delta",
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Claude "}}`,
				"",
				"event: content_block_delta",
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"streams!"}}`,
				"",
				"event: message_delta",
				`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":17}}`,
				"",
				"event: message_stop",
				`data: {"type":"message_stop"}`,
				"",
			}
			for _, l := range lines {
				fmt.Fprintln(w, l)
			}
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "claude-3-5-sonnet-20241022",
			"content": []map[string]any{
				{"type": "text", "text": "Hello from Claude"},
			},
			"usage": map[string]any{
				"input_tokens":  22,
				"output_tokens": 9,
			},
		})
	}))
	defer mock.Close()

	// BaseURL includes /v1 to test deduplication -> /v1/messages (not /v1/v1/messages).
	prov, err := env.svc.createProvider(ctx, createProviderInput{
		Name:          "Anthropic Mock",
		Protocol:      model.LLMProtocolAnthropic,
		BaseURL:       mock.URL + "/v1",
		APIKey:        "sk-ant-secret-9999",
		DefaultModel:  "claude-3-5-sonnet-20241022",
		CustomHeaders: map[string]string{"X-Anthropic-Beta": "prompt-caching"},
	})
	if err != nil {
		t.Fatalf("createProvider: %v", err)
	}
	_, err = env.svc.updateSlotsConfig(ctx, []slotBindingInput{
		{Slot: model.LLMSlotQA, ProviderID: prov.ID},
		{Slot: model.LLMSlotEmbedding, ProviderID: prov.ID},
	}, nil, nil)
	if err != nil {
		t.Fatalf("bind slots: %v", err)
	}

	resp, err := env.svc.Chat(ctx, model.LLMSlotQA, contracts.ChatRequest{
		SystemPrompt: "System prompt here",
		Messages:     []contracts.ChatMessage{{Role: "user", Content: "Hi Claude"}},
	})
	if err != nil {
		t.Fatalf("anthropic Chat: %v", err)
	}
	if resp.Content != "Hello from Claude" || resp.PromptTokens != 22 || resp.CompletionTokens != 9 {
		t.Fatalf("unexpected anthropic chat resp: %+v", resp)
	}
	if seenKey != "sk-ant-secret-9999" || seenVersion != "2023-06-01" || seenCustom != "prompt-caching" || seenSystem != "System prompt here" {
		t.Fatalf("headers/system mismatch: key=%q ver=%q custom=%q sys=%q", seenKey, seenVersion, seenCustom, seenSystem)
	}

	var gotDeltas []string
	sResp, err := env.svc.ChatStream(ctx, model.LLMSlotQA, contracts.ChatRequest{
		Messages: []contracts.ChatMessage{{Role: "user", Content: "Stream please"}},
	}, func(d string) error {
		gotDeltas = append(gotDeltas, d)
		return nil
	})
	if err != nil {
		t.Fatalf("anthropic ChatStream: %v", err)
	}
	if sResp.Content != "Claude streams!" || len(gotDeltas) != 2 || sResp.PromptTokens != 31 || sResp.CompletionTokens != 17 {
		t.Fatalf("unexpected anthropic stream resp: %+v deltas=%v", sResp, gotDeltas)
	}

	// Calling Embed against an Anthropic server without /v1/embeddings returns wrapped ErrUpstreamLLM.
	if _, _, err := env.svc.Embed(ctx, []string{"test"}); !errors.Is(err, contracts.ErrUpstreamLLM) {
		t.Fatalf("expected ErrUpstreamLLM on 404 anthropic embed, got %v", err)
	}
}

func TestGeminiAdapterChatStreamAndEmbed(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	var seenKey string
	var seenPaths []string

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenKey = r.Header.Get("x-goog-api-key")
		seenPaths = append(seenPaths, r.URL.RequestURI())

		switch r.URL.RequestURI() {
		case "/v1beta/models/gemini-2.0-flash:generateContent":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"candidates": []map[string]any{
					{"content": map[string]any{"parts": []map[string]string{{"text": "Gemini ready"}}}},
				},
				"usageMetadata": map[string]any{
					"promptTokenCount":     11,
					"candidatesTokenCount": 5,
					"totalTokenCount":      16,
				},
			})

		case "/v1beta/models/gemini-2.0-flash:streamGenerateContent?alt=sse":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"Gem"}]}}]}`)
			fmt.Fprintln(w)
			fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"ini!"}]}}],"usageMetadata":{"promptTokenCount":8,"candidatesTokenCount":4,"totalTokenCount":12}}`)
			fmt.Fprintln(w)

		case "/v1beta/models/text-embedding-004:embedContent":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embedding": map[string]any{
					"values": []float32{0.5, 0.25, 0.75, 0.1},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	prov, err := env.svc.createProvider(ctx, createProviderInput{
		Name:         "Gemini Mock",
		Protocol:     model.LLMProtocolGemini,
		BaseURL:      mock.URL,
		APIKey:       "AIza-test-gemini-key",
		DefaultModel: "gemini-2.0-flash",
	})
	if err != nil {
		t.Fatalf("createProvider: %v", err)
	}
	_, err = env.svc.updateSlotsConfig(ctx, []slotBindingInput{
		{Slot: model.LLMSlotQA, ProviderID: prov.ID, ModelID: "gemini-2.0-flash"},
		{Slot: model.LLMSlotEmbedding, ProviderID: prov.ID, ModelID: "text-embedding-004"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("bind slots: %v", err)
	}

	resp, err := env.svc.Chat(ctx, model.LLMSlotQA, contracts.ChatRequest{
		SystemPrompt: "Be helpful",
		Messages:     []contracts.ChatMessage{{Role: "user", Content: "Ping"}},
	})
	if err != nil || resp.Content != "Gemini ready" || resp.TotalTokens != 16 || seenKey != "AIza-test-gemini-key" {
		t.Fatalf("unexpected gemini chat: resp=%+v key=%q err=%v", resp, seenKey, err)
	}

	var streamed strings.Builder
	sResp, err := env.svc.ChatStream(ctx, model.LLMSlotQA, contracts.ChatRequest{
		Messages: []contracts.ChatMessage{{Role: "user", Content: "Stream"}},
	}, func(d string) error {
		streamed.WriteString(d)
		return nil
	})
	if err != nil || streamed.String() != "Gemini!" || sResp.TotalTokens != 12 {
		t.Fatalf("unexpected gemini stream: streamed=%q resp=%+v err=%v", streamed.String(), sResp, err)
	}

	vecs, embModel, err := env.svc.Embed(ctx, []string{"doc a", "doc b"})
	if err != nil || embModel != "text-embedding-004" || len(vecs) != 2 || len(vecs[0]) != 4 {
		t.Fatalf("unexpected gemini embed: model=%q vecs=%v err=%v", embModel, vecs, err)
	}

	// Verify connectivity test in embedding mode reports dimensions=4.
	testEmb := env.doJSON(t, http.MethodPost, "/api/v1/llm/providers/"+prov.ID+"/test", map[string]any{
		"model_id": "text-embedding-004",
		"mode":     "embedding",
	}, true)
	var testResp model.LLMProviderTestResponse
	_ = json.Unmarshal(testEmb.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.Dimensions != 4 {
		t.Fatalf("expected gemini test embed ok with dimensions=4, got %+v", testResp)
	}
}

func TestOllamaAdapterChatStreamAndLegacyEmbedFallback(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	var forceLegacyEmbed atomic.Bool
	var legacyCalls int32

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat":
			var req struct {
				Stream bool `json:"stream"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Stream {
				w.Header().Set("Content-Type", "application/x-ndjson")
				fmt.Fprintln(w, `{"model":"llama3.2","message":{"role":"assistant","content":"Local "},"done":false}`)
				fmt.Fprintln(w, `{"model":"llama3.2","message":{"role":"assistant","content":"Ollama"},"done":false}`)
				fmt.Fprintln(w, `{"model":"llama3.2","message":{"role":"assistant","content":""},"done":true,"prompt_eval_count":10,"eval_count":7}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":             "llama3.2",
				"message":           map[string]string{"role": "assistant", "content": "Ollama sync reply"},
				"done":              true,
				"prompt_eval_count": 9,
				"eval_count":        5,
			})

		case "/api/embed":
			if forceLegacyEmbed.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":             "bge-m3",
				"embeddings":        [][]float32{{0.1, 0.2}, {0.3, 0.4}},
				"prompt_eval_count": 12,
			})

		case "/api/embeddings":
			atomic.AddInt32(&legacyCalls, 1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"embedding": []float32{0.9, 0.8, 0.7},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	prov, err := env.svc.createProvider(ctx, createProviderInput{
		Name:         "Local Ollama",
		Protocol:     model.LLMProtocolOllama,
		BaseURL:      mock.URL,
		DefaultModel: "llama3.2",
	})
	if err != nil {
		t.Fatalf("createProvider: %v", err)
	}
	_, err = env.svc.updateSlotsConfig(ctx, []slotBindingInput{
		{Slot: model.LLMSlotQA, ProviderID: prov.ID, ModelID: "llama3.2"},
		{Slot: model.LLMSlotEmbedding, ProviderID: prov.ID, ModelID: "bge-m3"},
	}, nil, nil)
	if err != nil {
		t.Fatalf("bind slots: %v", err)
	}

	resp, err := env.svc.Chat(ctx, model.LLMSlotQA, contracts.ChatRequest{
		Messages: []contracts.ChatMessage{{Role: "user", Content: "Hi local"}},
	})
	if err != nil || resp.Content != "Ollama sync reply" || resp.PromptTokens != 9 || resp.CompletionTokens != 5 {
		t.Fatalf("ollama chat failed: resp=%+v err=%v", resp, err)
	}

	var deltas []string
	sResp, err := env.svc.ChatStream(ctx, model.LLMSlotQA, contracts.ChatRequest{
		Messages: []contracts.ChatMessage{{Role: "user", Content: "Stream"}},
	}, func(d string) error {
		deltas = append(deltas, d)
		return nil
	})
	if err != nil || sResp.Content != "Local Ollama" || len(deltas) != 2 || sResp.TotalTokens != 17 {
		t.Fatalf("ollama stream failed: resp=%+v deltas=%v err=%v", sResp, deltas, err)
	}

	// Modern /api/embed.
	vecs, _, err := env.svc.Embed(ctx, []string{"one", "two"})
	if err != nil || len(vecs) != 2 || len(vecs[0]) != 2 {
		t.Fatalf("ollama /api/embed failed: vecs=%v err=%v", vecs, err)
	}

	// Legacy fallback when /api/embed returns 404.
	forceLegacyEmbed.Store(true)
	legacyVecs, _, err := env.svc.Embed(ctx, []string{"alpha", "beta"})
	if err != nil || len(legacyVecs) != 2 || len(legacyVecs[0]) != 3 || atomic.LoadInt32(&legacyCalls) != 2 {
		t.Fatalf("ollama legacy fallback failed: vecs=%v calls=%d err=%v", legacyVecs, legacyCalls, err)
	}
}

func TestRunFallbackSummaryPass(t *testing.T) {
	env := setupTestEnv(t)
	ctx := context.Background()

	// Create project and device.
	proj, err := env.st.CreateProject(ctx, store.CreateProjectInput{Name: "AgentPulse"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	dev, err := env.st.CreateDevice(ctx, "Workstation", "windows", "dev-host", "hash-dev-1", "ap_dev_1")
	if err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}

	oldTime := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	recentTime := time.Now().UTC().Format(time.RFC3339)

	// Session A: eligible, LLM returns fenced JSON.
	_, _, err = env.st.UpsertSessionDelta(ctx, "b1", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-a",
		AgentType:         model.AgentCodex,
		ExternalSessionID: "ext-session-a",
		Title:             "Refactor SQLite store",
		StartedAt:         oldTime,
		LastActiveAt:      oldTime,
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: "user", ContentText: "Please fix WAL deadlock in sqlite.go"},
			{Seq: 2, Role: "assistant", ContentText: "Closed rows before nested queries in store.go", ToolName: "edit_file", ToolSummary: "store.go"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertSessionDelta A: %v", err)
	}

	// Session B: eligible, LLM returns plain text (graceful degradation).
	_, _, err = env.st.UpsertSessionDelta(ctx, "b2", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-b",
		AgentType:         model.AgentClaudeCode,
		ExternalSessionID: "ext-session-b",
		Title:             "Plain text fallback session",
		StartedAt:         oldTime,
		LastActiveAt:      oldTime,
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: "user", ContentText: "Explain webhook HMAC signing"},
			{Seq: 2, Role: "assistant", ContentText: "Implemented Feishu and DingTalk signing"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertSessionDelta B: %v", err)
	}

	// Session C: too recent -> NOT eligible.
	_, _, err = env.st.UpsertSessionDelta(ctx, "b3", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-c",
		AgentType:         model.AgentAntigravity,
		ExternalSessionID: "ext-session-c",
		Title:             "Still active",
		StartedAt:         recentTime,
		LastActiveAt:      recentTime,
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: "user", ContentText: "Working now"},
			{Seq: 2, Role: "assistant", ContentText: "In progress"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertSessionDelta C: %v", err)
	}

	// Session D: only 1 message -> NOT eligible.
	_, _, err = env.st.UpsertSessionDelta(ctx, "b4", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-d",
		AgentType:         model.AgentCodex,
		ExternalSessionID: "ext-session-d",
		Title:             "Too short",
		StartedAt:         oldTime,
		LastActiveAt:      oldTime,
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: "user", ContentText: "Just one message"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertSessionDelta D: %v", err)
	}

	// Session E: already has a handoff matching device_id + session_external_id -> NOT eligible.
	_, _, err = env.st.UpsertSessionDelta(ctx, "b5", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-e",
		AgentType:         model.AgentCodex,
		ExternalSessionID: "ext-session-e",
		Title:             "Already handed off",
		StartedAt:         oldTime,
		LastActiveAt:      oldTime,
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: "user", ContentText: "Build UI"},
			{Seq: 2, Role: "assistant", ContentText: "Done UI"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertSessionDelta E: %v", err)
	}
	if _, _, err := env.st.CreateHandoff(ctx, store.CreateHandoffInput{
		ProjectID:         proj.ID,
		DeviceID:          dev.ID,
		SessionExternalID: "ext-session-e",
		AgentType:         model.AgentCodex,
		Source:            model.HandoffSourceMCP,
		Summary:           "Existing MCP handoff",
	}); err != nil {
		t.Fatalf("CreateHandoff E: %v", err)
	}

	// Mock LLM server returning JSON for session A and plain text for session B.
	var callNum int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&callNum, 1)
		reply := "Plain text summary for fallback session B"
		if n == 1 {
			reply = "```json\n{\"summary\":\"Fixed SQLite deadlock\",\"completed_items\":[\"Closed rows before writes\"],\"next_steps\":[\"Run full tests\"],\"blockers\":[],\"touched_files\":[\"server/internal/llm/store.go\"]}\n```"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "summary-model",
			"choices": []map[string]any{
				{"message": map[string]string{"role": "assistant", "content": reply}},
			},
			"usage": map[string]any{"prompt_tokens": 50, "completion_tokens": 25, "total_tokens": 75},
		})
	}))
	defer mockLLM.Close()

	prov, err := env.svc.createProvider(ctx, createProviderInput{
		Name:         "Summary Provider",
		Protocol:     model.LLMProtocolOpenAICompat,
		BaseURL:      mockLLM.URL,
		DefaultModel: "summary-model",
	})
	if err != nil {
		t.Fatalf("createProvider: %v", err)
	}

	// Disabled initially -> generates 0.
	disabledFlag := false
	_, _ = env.svc.updateSlotsConfig(ctx, []slotBindingInput{
		{Slot: model.LLMSlotSummary, ProviderID: prov.ID},
	}, &disabledFlag, nil)
	gen, err := env.svc.RunFallbackSummaryPass(ctx)
	if err != nil || gen != 0 {
		t.Fatalf("expected 0 when disabled, got gen=%d err=%v", gen, err)
	}

	// Subscribe to SSE broker to verify handoff.created broadcasts.
	evCh, unsub := env.broker.Subscribe(16)
	defer unsub()

	// Enable fallback summary with 600s threshold.
	enabledFlag := true
	threshold := 600
	_, err = env.svc.updateSlotsConfig(ctx, nil, &enabledFlag, &threshold)
	if err != nil {
		t.Fatalf("enable fallback: %v", err)
	}

	gen, err = env.svc.RunFallbackSummaryPass(ctx)
	if err != nil {
		t.Fatalf("RunFallbackSummaryPass error: %v", err)
	}
	if gen != 2 {
		t.Fatalf("expected 2 fallback handoffs generated (A and B), got %d", gen)
	}

	// Verify SSE events emitted.
	sseCount := 0
	for range 2 {
		select {
		case ev := <-evCh:
			if ev.Type != "handoff.created" {
				t.Fatalf("expected handoff.created event, got %q", ev.Type)
			}
			sseCount++
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for handoff.created SSE event")
		}
	}
	if sseCount != 2 {
		t.Fatalf("expected 2 SSE broadcasts, got %d", sseCount)
	}

	// Verify stored handoffs.
	handoffs, err := env.st.ListHandoffs(ctx, store.HandoffFilter{ProjectID: proj.ID, Limit: 20})
	if err != nil {
		t.Fatalf("ListHandoffs: %v", err)
	}
	var foundA, foundB bool
	for _, h := range handoffs {
		if h.SessionExternalID == "ext-session-a" {
			foundA = true
			if h.Source != model.HandoffSourceLLMFallback || h.Summary != "Fixed SQLite deadlock" || len(h.CompletedItems) != 1 || len(h.TouchedFiles) != 1 {
				t.Fatalf("unexpected fallback handoff A: %+v", h)
			}
		}
		if h.SessionExternalID == "ext-session-b" {
			foundB = true
			if h.Source != model.HandoffSourceLLMFallback || h.Summary != "Plain text summary for fallback session B" {
				t.Fatalf("unexpected fallback handoff B: %+v", h)
			}
		}
	}
	if !foundA || !foundB {
		t.Fatalf("missing fallback handoffs: foundA=%v foundB=%v", foundA, foundB)
	}

	// Second pass is idempotent -> generates 0.
	gen2, err := env.svc.RunFallbackSummaryPass(ctx)
	if err != nil || gen2 != 0 {
		t.Fatalf("expected 0 on second pass, got gen=%d err=%v", gen2, err)
	}

	// Seed 7 more eligible silent sessions to confirm single pass caps at 5.
	for i := 1; i <= 7; i++ {
		_, _, err = env.st.UpsertSessionDelta(ctx, fmt.Sprintf("cap-%d", i), dev.ID, proj.ID, model.SyncSessionDelta{
			EventID:           fmt.Sprintf("ev-cap-%d", i),
			AgentType:         model.AgentCodex,
			ExternalSessionID: fmt.Sprintf("ext-cap-%d", i),
			Title:             fmt.Sprintf("Silent session %d", i),
			StartedAt:         oldTime,
			LastActiveAt:      oldTime,
			Messages: []model.SyncSessionMessage{
				{Seq: 1, Role: "user", ContentText: "Task step 1"},
				{Seq: 2, Role: "assistant", ContentText: "Completed step 1"},
			},
		})
		if err != nil {
			t.Fatalf("seed cap session %d: %v", i, err)
		}
	}
	genBatch1, err := env.svc.RunFallbackSummaryPass(ctx)
	if err != nil || genBatch1 != 5 {
		t.Fatalf("expected batch cap of 5, got gen=%d err=%v", genBatch1, err)
	}
	genBatch2, err := env.svc.RunFallbackSummaryPass(ctx)
	if err != nil || genBatch2 != 2 {
		t.Fatalf("expected remaining 2 on next pass, got gen=%d err=%v", genBatch2, err)
	}
}
