package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/store"
)

type notifyTestEnv struct {
	st    *store.Store
	box   *auth.SecretBox
	svc   *Service
	mux   *http.ServeMux
	token string
}

func setupNotifyEnv(t *testing.T) *notifyTestEnv {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	box := auth.NewSecretBox(bytes.Repeat([]byte{0x77}, 32))
	authMgr := auth.NewManager(bytes.Repeat([]byte{0x33}, 32), time.Hour, 24*time.Hour)
	mw := auth.NewMiddleware(authMgr, st)
	token, _, err := authMgr.IssueAccessToken(&model.User{ID: "admin-1", Username: "admin"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	svc := NewService(st, box)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux, mw)

	return &notifyTestEnv{
		st:    st,
		box:   box,
		svc:   svc,
		mux:   mux,
		token: token,
	}
}

func (e *notifyTestEnv) doJSON(t *testing.T, method, path string, body any, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	var rBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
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

func TestWebhookCRUDSecretsAndValidation(t *testing.T) {
	env := setupNotifyEnv(t)

	// Unauthenticated rejected.
	if rec := env.doJSON(t, http.MethodGet, "/api/v1/webhooks", nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}

	// Invalid kind rejected.
	badKind := env.doJSON(t, http.MethodPost, "/api/v1/webhooks", map[string]any{
		"name":       "Bad",
		"kind":       "pagerduty",
		"target_url": "http://127.0.0.1:9999/hook",
	}, true)
	if badKind.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid kind, got %d", badKind.Code)
	}

	// Invalid event rejected.
	badEvent := env.doJSON(t, http.MethodPost, "/api/v1/webhooks", map[string]any{
		"name":       "Bad Event",
		"kind":       "generic",
		"target_url": "http://127.0.0.1:9999/hook",
		"events":     []string{"unknown_event"},
	}, true)
	if badEvent.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid event, got %d", badEvent.Code)
	}

	// Valid create with secret encryption + masking.
	secretPlain := "whsec_very_secret_hmac_token_2026"
	createRec := env.doJSON(t, http.MethodPost, "/api/v1/webhooks", map[string]any{
		"name":         "Ops Hook",
		"kind":         "generic",
		"target_url":   "http://127.0.0.1:9999/generic",
		"secret":       secretPlain,
		"extra_config": map[string]string{"priority": "high"},
		"events":       []string{"task_blocked", "handoff_created"},
		"enabled":      true,
	}, true)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create webhook status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	if strings.Contains(createRec.Body.String(), secretPlain) {
		t.Fatalf("plaintext webhook secret leaked in response")
	}

	var created struct {
		Webhook model.WebhookEndpoint `json:"webhook"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	wh := created.Webhook
	if !wh.HasSecret || wh.SecretMasked != auth.MaskSecret(secretPlain) {
		t.Fatalf("unexpected secret mask: has=%v masked=%q", wh.HasSecret, wh.SecretMasked)
	}

	// Confirm DB ciphertext.
	var storedEnc string
	if err := env.st.DB().QueryRow(`SELECT secret_enc FROM webhooks WHERE id = ?`, wh.ID).Scan(&storedEnc); err != nil {
		t.Fatalf("query secret_enc: %v", err)
	}
	if storedEnc == "" || strings.Contains(storedEnc, secretPlain) {
		t.Fatalf("expected encrypted secret_enc, got %q", storedEnc)
	}
	if dec, err := env.box.Decrypt(storedEnc); err != nil || dec != secretPlain {
		t.Fatalf("decrypt secret failed: %q err=%v", dec, err)
	}

	// PATCH omitting secret preserves it.
	patchKeep := env.doJSON(t, http.MethodPatch, "/api/v1/webhooks/"+wh.ID, map[string]any{
		"name": "Ops Hook v2",
	}, true)
	if patchKeep.Code != http.StatusOK {
		t.Fatalf("patch keep status=%d body=%s", patchKeep.Code, patchKeep.Body.String())
	}
	recKeep, _ := env.svc.getWebhookRecord(context.Background(), wh.ID)
	if dec, _ := env.svc.decryptWebhookSecret(recKeep); dec != secretPlain {
		t.Fatalf("expected preserved secret, got %q", dec)
	}

	// PATCH clearing secret with "".
	patchClear := env.doJSON(t, http.MethodPatch, "/api/v1/webhooks/"+wh.ID, map[string]any{
		"secret": "",
	}, true)
	if patchClear.Code != http.StatusOK {
		t.Fatalf("patch clear status=%d", patchClear.Code)
	}
	recCleared, _ := env.svc.getWebhookRecord(context.Background(), wh.ID)
	if recCleared.Endpoint.HasSecret || recCleared.Endpoint.SecretMasked != "" || recCleared.SecretEnc != "" {
		t.Fatalf("expected cleared secret, got %+v", recCleared.Endpoint)
	}

	// List & Delete.
	listRec := env.doJSON(t, http.MethodGet, "/api/v1/webhooks", nil, true)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status=%d", listRec.Code)
	}
	delRec := env.doJSON(t, http.MethodDelete, "/api/v1/webhooks/"+wh.ID, nil, true)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete status=%d", delRec.Code)
	}
	if delAgain := env.doJSON(t, http.MethodDelete, "/api/v1/webhooks/"+wh.ID, nil, true); delAgain.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing webhook, got %d", delAgain.Code)
	}
}

func TestAllFiveWebhookSendersAndSignatures(t *testing.T) {
	env := setupNotifyEnv(t)
	ctx := context.Background()

	fixedTime := time.Date(2026, 12, 17, 5, 0, 0, 0, time.UTC)
	env.svc.nowFunc = func() time.Time { return fixedTime }

	var mu sync.Mutex
	captured := map[string]struct {
		Path    string
		Query   string
		Headers http.Header
		Body    []byte
	}{}

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured[r.URL.Path] = struct {
			Path    string
			Query   string
			Headers http.Header
			Body    []byte
		}{
			Path:    r.URL.Path,
			Query:   r.URL.RawQuery,
			Headers: r.Header.Clone(),
			Body:    body,
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"code":0,"errcode":0}`))
	}))
	defer receiver.Close()

	ev := model.NotificationEvent{
		ID:        "notif-001",
		Kind:      model.EventMilestoneOverdue,
		Severity:  "critical",
		Title:     "Milestone M1 Overdue",
		Body:      "M1 passed due date with 80% progress.",
		ProjectID: "proj-1",
		CreatedAt: fixedTime.Format(time.RFC3339),
	}

	// 1. ntfy
	ntfySecret := "ntfy-bearer-token-abc"
	ntfyEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:        "Ntfy Channel",
		Kind:        model.WebhookKindNtfy,
		TargetURL:   receiver.URL + "/ntfy",
		Secret:      ntfySecret,
		ExtraConfig: map[string]string{"topic": "alerts"},
	})
	if err != nil {
		t.Fatalf("create ntfy: %v", err)
	}

	// 2. feishu
	feishuSecret := "feishu-signing-secret-xyz"
	feishuEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "Feishu Bot",
		Kind:      model.WebhookKindFeishu,
		TargetURL: receiver.URL + "/feishu",
		Secret:    feishuSecret,
	})
	if err != nil {
		t.Fatalf("create feishu: %v", err)
	}

	// 3. dingtalk
	dingSecret := "SECdingtalksecret987"
	dingEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "DingTalk Bot",
		Kind:      model.WebhookKindDingTalk,
		TargetURL: receiver.URL + "/dingtalk?access_token=tok123",
		Secret:    dingSecret,
	})
	if err != nil {
		t.Fatalf("create dingtalk: %v", err)
	}

	// 4a. telegram base domain (uses /bot<secret>/sendMessage)
	tgSecret := "123456:ABCDEF-bot-token"
	tgBaseEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:        "Telegram Base",
		Kind:        model.WebhookKindTelegram,
		TargetURL:   receiver.URL,
		Secret:      tgSecret,
		ExtraConfig: map[string]string{"chat_id": "-100999888"},
	})
	if err != nil {
		t.Fatalf("create telegram base: %v", err)
	}

	// 4b. telegram custom full test URL
	tgCustomEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:        "Telegram Custom",
		Kind:        model.WebhookKindTelegram,
		TargetURL:   receiver.URL + "/tg-custom",
		ExtraConfig: map[string]string{"chat_id": "424242"},
	})
	if err != nil {
		t.Fatalf("create telegram custom: %v", err)
	}

	// 5. generic HMAC
	genericSecret := "generic-hmac-secret-777"
	genericEp, err := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "Generic HMAC",
		Kind:      model.WebhookKindGeneric,
		TargetURL: receiver.URL + "/generic",
		Secret:    genericSecret,
	})
	if err != nil {
		t.Fatalf("create generic: %v", err)
	}

	// Dispatch event to all 6 webhooks.
	env.svc.NotifyEvent(ctx, ev)

	mu.Lock()
	defer mu.Unlock()

	// Verify ntfy
	ntfyReq, ok := captured["/ntfy/alerts"]
	if !ok {
		t.Fatalf("ntfy request not received at /ntfy/alerts; got paths: %v", captured)
	}
	if ntfyReq.Headers.Get("Authorization") != "Bearer "+ntfySecret {
		t.Fatalf("ntfy auth mismatch: %q", ntfyReq.Headers.Get("Authorization"))
	}
	if ntfyReq.Headers.Get("Title") != ev.Title || ntfyReq.Headers.Get("Priority") != "urgent" || ntfyReq.Headers.Get("Tags") == "" {
		t.Fatalf("ntfy headers unexpected: Title=%q Priority=%q Tags=%q",
			ntfyReq.Headers.Get("Title"), ntfyReq.Headers.Get("Priority"), ntfyReq.Headers.Get("Tags"))
	}
	if string(ntfyReq.Body) != ev.Body {
		t.Fatalf("ntfy body mismatch: %q", string(ntfyReq.Body))
	}

	// Verify feishu signature: base64(hmac_sha256(key=timestamp+"\n"+secret, msg=""))
	feishuReq, ok := captured["/feishu"]
	if !ok {
		t.Fatalf("feishu request not received")
	}
	var feishuBody struct {
		Timestamp string `json:"timestamp"`
		Sign      string `json:"sign"`
		MsgType   string `json:"msg_type"`
		Content   struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(feishuReq.Body, &feishuBody); err != nil {
		t.Fatalf("unmarshal feishu: %v", err)
	}
	expectedFeishuMac := hmac.New(sha256.New, []byte(feishuBody.Timestamp+"\n"+feishuSecret))
	expectedFeishuSign := base64.StdEncoding.EncodeToString(expectedFeishuMac.Sum(nil))
	if feishuBody.MsgType != "text" || feishuBody.Sign != expectedFeishuSign || !strings.Contains(feishuBody.Content.Text, ev.Title) {
		t.Fatalf("feishu payload/sign mismatch: got=%+v expectedSign=%q", feishuBody, expectedFeishuSign)
	}

	// Verify dingtalk signature: base64(hmac_sha256(key=secret, msg=timestamp+"\n"+secret))
	dingReq, ok := captured["/dingtalk"]
	if !ok {
		t.Fatalf("dingtalk request not received")
	}
	parsedReq, _ := http.NewRequest(http.MethodPost, "http://example.local/dingtalk?"+dingReq.Query, nil)
	q := parsedReq.URL.Query()
	tsMs := q.Get("timestamp")
	gotDingSign := q.Get("sign")
	expectedDingMac := hmac.New(sha256.New, []byte(dingSecret))
	_, _ = expectedDingMac.Write([]byte(tsMs + "\n" + dingSecret))
	expectedDingSign := base64.StdEncoding.EncodeToString(expectedDingMac.Sum(nil))
	if q.Get("access_token") != "tok123" || gotDingSign != expectedDingSign {
		t.Fatalf("dingtalk query/sign mismatch: query=%q gotSign=%q expected=%q", dingReq.Query, gotDingSign, expectedDingSign)
	}
	var dingBody struct {
		MsgType  string            `json:"msgtype"`
		Markdown map[string]string `json:"markdown"`
	}
	_ = json.Unmarshal(dingReq.Body, &dingBody)
	if dingBody.MsgType != "markdown" || dingBody.Markdown["title"] != ev.Title || !strings.Contains(dingBody.Markdown["text"], ev.Body) {
		t.Fatalf("dingtalk markdown mismatch: %+v", dingBody)
	}

	// Verify telegram base (/bot<secret>/sendMessage)
	tgBasePath := "/bot" + tgSecret + "/sendMessage"
	tgBaseReq, ok := captured[tgBasePath]
	if !ok {
		t.Fatalf("telegram base request not received at %s", tgBasePath)
	}
	var tgBaseBody map[string]string
	_ = json.Unmarshal(tgBaseReq.Body, &tgBaseBody)
	if tgBaseBody["chat_id"] != "-100999888" || !strings.Contains(tgBaseBody["text"], ev.Title) {
		t.Fatalf("telegram base body mismatch: %+v", tgBaseBody)
	}

	// Verify telegram custom URL
	tgCustomReq, ok := captured["/tg-custom"]
	if !ok {
		t.Fatalf("telegram custom request not received")
	}
	var tgCustomBody map[string]string
	_ = json.Unmarshal(tgCustomReq.Body, &tgCustomBody)
	if tgCustomBody["chat_id"] != "424242" {
		t.Fatalf("telegram custom chat_id mismatch: %+v", tgCustomBody)
	}

	// Verify generic HMAC signature: sha256=<hex(hmac_sha256(secret, body))>
	genReq, ok := captured["/generic"]
	if !ok {
		t.Fatalf("generic request not received")
	}
	expectedGenMac := hmac.New(sha256.New, []byte(genericSecret))
	_, _ = expectedGenMac.Write(genReq.Body)
	expectedGenSig := "sha256=" + hex.EncodeToString(expectedGenMac.Sum(nil))
	if genReq.Headers.Get("X-AgentPulse-Signature") != expectedGenSig {
		t.Fatalf("generic signature mismatch: got=%q expected=%q", genReq.Headers.Get("X-AgentPulse-Signature"), expectedGenSig)
	}
	var decodedEv model.NotificationEvent
	if err := json.Unmarshal(genReq.Body, &decodedEv); err != nil || decodedEv.ID != ev.ID || decodedEv.Kind != ev.Kind {
		t.Fatalf("generic body decode mismatch: %+v err=%v", decodedEv, err)
	}

	// Verify DB delivery metadata updated for all webhooks.
	for _, id := range []string{ntfyEp.ID, feishuEp.ID, dingEp.ID, tgBaseEp.ID, tgCustomEp.ID, genericEp.ID} {
		rec, err := env.svc.getWebhookRecord(ctx, id)
		if err != nil {
			t.Fatalf("getWebhookRecord %s: %v", id, err)
		}
		if rec.Endpoint.LastTriggeredAt == "" || rec.Endpoint.LastStatusCode != 200 || rec.Endpoint.LastError != "" {
			t.Fatalf("unexpected delivery metadata for %s: %+v", rec.Endpoint.Name, rec.Endpoint)
		}
	}
}

func TestNotifyEventFilteringFailureIsolationAndTestEndpoint(t *testing.T) {
	env := setupNotifyEnv(t)
	ctx := context.Background()

	var mu sync.Mutex
	hits := map[string]int{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	// W1: subscribed only to task_blocked.
	w1, _ := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "Blocked Only",
		Kind:      model.WebhookKindGeneric,
		TargetURL: srv.URL + "/blocked",
		Events:    []string{model.EventTaskBlocked},
	})
	// W2: subscribed to all events (empty slice).
	w2, _ := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "All Events",
		Kind:      model.WebhookKindGeneric,
		TargetURL: srv.URL + "/all",
		Events:    []string{},
	})
	// W3: disabled.
	disabled := false
	_, _ = env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "Disabled",
		Kind:      model.WebhookKindGeneric,
		TargetURL: srv.URL + "/disabled",
		Enabled:   &disabled,
	})
	// W4: failing endpoint.
	w4, _ := env.svc.createWebhook(ctx, createWebhookInput{
		Name:      "Failing",
		Kind:      model.WebhookKindGeneric,
		TargetURL: srv.URL + "/fail",
	})

	// Fire handoff_created -> W2 and W4 receive it; W1 (filtered) and W3 (disabled) do not.
	env.svc.NotifyEvent(ctx, model.NotificationEvent{
		ID:       "ev-1",
		Kind:     model.EventHandoffCreated,
		Severity: "info",
		Title:    "Handoff ready",
	})

	// Fire task_blocked -> W1, W2, W4 receive it; W3 still does not.
	env.svc.NotifyEvent(ctx, model.NotificationEvent{
		ID:       "ev-2",
		Kind:     model.EventTaskBlocked,
		Severity: "warning",
		Title:    "Task blocked",
	})

	mu.Lock()
	if hits["/blocked"] != 1 || hits["/all"] != 2 || hits["/disabled"] != 0 || hits["/fail"] != 2 {
		mu.Unlock()
		t.Fatalf("unexpected hit counts: %+v", hits)
	}
	mu.Unlock()

	// Verify failing webhook recorded status 502 and error message without blocking W1/W2.
	recFail, _ := env.svc.getWebhookRecord(ctx, w4.ID)
	if recFail.Endpoint.LastStatusCode != http.StatusBadGateway || !strings.Contains(recFail.Endpoint.LastError, "upstream down") {
		t.Fatalf("unexpected failing webhook metadata: %+v", recFail.Endpoint)
	}
	recOk, _ := env.svc.getWebhookRecord(ctx, w1.ID)
	if recOk.Endpoint.LastStatusCode != http.StatusOK || recOk.Endpoint.LastError != "" {
		t.Fatalf("unexpected ok webhook metadata: %+v", recOk.Endpoint)
	}

	// Test HTTP endpoint POST /api/v1/webhooks/{id}/test (success & failure & 404).
	testOkRec := env.doJSON(t, http.MethodPost, "/api/v1/webhooks/"+w2.ID+"/test", nil, true)
	if testOkRec.Code != http.StatusOK {
		t.Fatalf("test ok status=%d body=%s", testOkRec.Code, testOkRec.Body.String())
	}
	var okResp model.WebhookTestResponse
	_ = json.Unmarshal(testOkRec.Body.Bytes(), &okResp)
	if !okResp.OK || okResp.StatusCode != http.StatusOK || okResp.Error != "" {
		t.Fatalf("unexpected test ok response: %+v", okResp)
	}

	testFailRec := env.doJSON(t, http.MethodPost, "/api/v1/webhooks/"+w4.ID+"/test", nil, true)
	if testFailRec.Code != http.StatusOK {
		t.Fatalf("test fail status=%d body=%s", testFailRec.Code, testFailRec.Body.String())
	}
	var failResp model.WebhookTestResponse
	_ = json.Unmarshal(testFailRec.Body.Bytes(), &failResp)
	if failResp.OK || failResp.StatusCode != http.StatusBadGateway || !strings.Contains(failResp.Error, "upstream down") {
		t.Fatalf("unexpected test fail response: %+v", failResp)
	}

	test404 := env.doJSON(t, http.MethodPost, "/api/v1/webhooks/nonexistent/test", nil, true)
	if test404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown webhook test, got %d", test404.Code)
	}
}

func TestNtfyPriorityAndTelegramEndpointHelpers(t *testing.T) {
	if got := resolveNtfyPriority("critical", ""); got != "urgent" {
		t.Fatalf("critical priority=%q", got)
	}
	if got := resolveNtfyPriority("warning", ""); got != "high" {
		t.Fatalf("warning priority=%q", got)
	}
	if got := resolveNtfyPriority("info", ""); got != "default" {
		t.Fatalf("info priority=%q", got)
	}
	if got := resolveNtfyPriority("info", "max"); got != "max" {
		t.Fatalf("override priority=%q", got)
	}

	ep1, err := resolveTelegramEndpoint("", "123:XYZ")
	if err != nil || ep1 != "https://api.telegram.org/bot123:XYZ/sendMessage" {
		t.Fatalf("empty url telegram endpoint=%q err=%v", ep1, err)
	}
	ep2, err := resolveTelegramEndpoint("https://api.telegram.org/", "123:XYZ")
	if err != nil || ep2 != "https://api.telegram.org/bot123:XYZ/sendMessage" {
		t.Fatalf("base domain telegram endpoint=%q err=%v", ep2, err)
	}
	ep3, err := resolveTelegramEndpoint("http://127.0.0.1:8088/custom/tg", "")
	if err != nil || ep3 != "http://127.0.0.1:8088/custom/tg" {
		t.Fatalf("custom url telegram endpoint=%q err=%v", ep3, err)
	}
}
