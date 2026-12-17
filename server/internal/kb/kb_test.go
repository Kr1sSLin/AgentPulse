package kb

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentpulse/server/internal/auth"
	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/model"
	"github.com/agentpulse/server/internal/sse"
	"github.com/agentpulse/server/internal/store"
)

// ==================== Mock LLM Gateway ====================

type mockLLMGateway struct {
	mu           sync.Mutex
	slots        map[string]string // slot -> model_id
	embedFunc    func(texts []string) ([][]float32, string, error)
	chatFunc     func(slot string, req contracts.ChatRequest) (*contracts.ChatResponse, error)
	streamFunc   func(slot string, req contracts.ChatRequest, onDelta func(string) error) (*contracts.ChatResponse, error)
	lastChatSlot string
	lastChatReq  contracts.ChatRequest
}

func newMockLLM() *mockLLMGateway {
	return &mockLLMGateway{
		slots: make(map[string]string),
	}
}

func (m *mockLLMGateway) RegisterRoutes(mux *http.ServeMux, mw *auth.Middleware) {}

func (m *mockLLMGateway) SetSlot(slot, modelID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if modelID == "" {
		delete(m.slots, slot)
	} else {
		m.slots[slot] = modelID
	}
}

func (m *mockLLMGateway) HasSlot(ctx context.Context, slot string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.slots[slot]
	return ok
}

func (m *mockLLMGateway) ResolveSlotModel(ctx context.Context, slot string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mid, ok := m.slots[slot]
	if !ok {
		return "", "", contracts.ErrLLMNotConfigured
	}
	return "mock-provider", mid, nil
}

func (m *mockLLMGateway) Chat(ctx context.Context, slot string, req contracts.ChatRequest) (*contracts.ChatResponse, error) {
	m.mu.Lock()
	m.lastChatSlot = slot
	m.lastChatReq = req
	fn := m.chatFunc
	mid := m.slots[slot]
	m.mu.Unlock()
	if mid == "" {
		return nil, contracts.ErrLLMNotConfigured
	}
	if fn != nil {
		return fn(slot, req)
	}
	return &contracts.ChatResponse{
		Content:          "## 问题背景\n背景\n\n## 根因分析\n根因\n\n## 解决方案\n方案\n\n## 关键代码或变更\n`sqlite.go`",
		ModelID:          mid,
		ProviderID:       "mock-provider",
		PromptTokens:     120,
		CompletionTokens: 60,
		TotalTokens:      180,
	}, nil
}

func (m *mockLLMGateway) ChatStream(ctx context.Context, slot string, req contracts.ChatRequest, onDelta func(delta string) error) (*contracts.ChatResponse, error) {
	m.mu.Lock()
	m.lastChatSlot = slot
	m.lastChatReq = req
	fn := m.streamFunc
	mid := m.slots[slot]
	m.mu.Unlock()
	if mid == "" {
		return nil, contracts.ErrLLMNotConfigured
	}
	if fn != nil {
		return fn(slot, req, onDelta)
	}
	deltas := []string{"根据资料 ", "[1]，", "系统使用 WAL 模式与 RRF 融合检索。"}
	var full strings.Builder
	for _, d := range deltas {
		full.WriteString(d)
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return &contracts.ChatResponse{
		Content:          full.String(),
		ModelID:          mid,
		ProviderID:       "mock-provider",
		PromptTokens:     150,
		CompletionTokens: 42,
		TotalTokens:      192,
	}, nil
}

func (m *mockLLMGateway) Embed(ctx context.Context, texts []string) ([][]float32, string, error) {
	m.mu.Lock()
	fn := m.embedFunc
	mid := m.slots[model.LLMSlotEmbedding]
	m.mu.Unlock()
	if mid == "" {
		return nil, "", contracts.ErrLLMNotConfigured
	}
	if fn != nil {
		return fn(texts)
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, mid, nil
}

func (m *mockLLMGateway) RunFallbackSummaryPass(ctx context.Context) (int, error) {
	return 0, nil
}

// ==================== Test Harness Helpers ====================

type kbTestEnv struct {
	t       *testing.T
	store   *store.Store
	llm     *mockLLMGateway
	broker  *sse.Broker
	service *Service
	mux     *http.ServeMux
}

func newKBTestEnv(t *testing.T) *kbTestEnv {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mockLLM := newMockLLM()
	broker := sse.NewBroker()
	t.Cleanup(func() { broker.Close() })

	svc := NewService(st, mockLLM, broker)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux, nil) // direct handler tests without JWT boilerplate

	return &kbTestEnv{
		t:       t,
		store:   st,
		llm:     mockLLM,
		broker:  broker,
		service: svc,
		mux:     mux,
	}
}

func (e *kbTestEnv) doJSON(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *kbTestEnv) doMultipart(path, fieldName, filename string, content []byte, extraFields map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(fieldName, filename)
	if err != nil {
		e.t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(content); err != nil {
		e.t.Fatalf("write form file: %v", err)
	}
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			e.t.Fatalf("write field %s: %v", k, err)
		}
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func buildTestFlatePDF(t *testing.T, streamContent string) []byte {
	t.Helper()
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write([]byte(streamContent)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	compBytes := compressed.Bytes()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	pdf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	pdf.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	pdf.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n")
	pdf.WriteString(fmt.Sprintf("4 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(compBytes)))
	pdf.Write(compBytes)
	pdf.WriteString("\nendstream\nendobj\n%%EOF\n")
	return pdf.Bytes()
}

type sseFrame struct {
	Event string
	Data  string
}

func parseSSEFrames(raw string) []sseFrame {
	var frames []sseFrame
	sc := bufio.NewScanner(strings.NewReader(raw))
	var cur sseFrame
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if cur.Event != "" || cur.Data != "" {
				frames = append(frames, cur)
				cur = sseFrame{}
			}
			continue
		}
		if strings.HasPrefix(line, "event:") {
			cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			cur.Data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	if cur.Event != "" || cur.Data != "" {
		frames = append(frames, cur)
	}
	return frames
}

// ==================== 1. Markdown H1-H3 & Sliding Window Chunker Tests ====================

func TestChunkMarkdownH1ToH3AndOversized(t *testing.T) {
	longParaA := strings.Repeat("这是关于分布式检索与向量融合的详细工程设计说明段落。", 26)
	longParaB := strings.Repeat("此外还包含 SQLite 单连接池防死锁与内存余弦加速缓存策略。", 26)

	md := fmt.Sprintf(`# 架构设计

总体概览说明。

## 检索引擎

### RRF 融合

使用倒数排名融合算法组合 BM25 与向量相似度。

`+"```go"+`
// # 这不是标题，在代码块内部
func score(r int) float64 { return 1.0 / (60.0 + float64(r)) }
`+"```"+`

### 超长章节细分

%s

%s

## 数据安全

AES-256-GCM 加密落库。
`, longParaA, longParaB)

	chunks := ChunkMarkdown(md, 1000)
	if len(chunks) < 5 {
		t.Fatalf("expected >= 5 chunks (including oversized section split), got %d", len(chunks))
	}

	var foundRRF, foundCodeInRRF, foundSecurity bool
	oversizedCount := 0
	for _, ch := range chunks {
		if strings.Contains(ch.HeadingPath, "这不是标题") {
			t.Fatalf("comment inside fenced code block was misparsed as heading: %q", ch.HeadingPath)
		}
		if ch.HeadingPath == "架构设计 > 检索引擎 > RRF 融合" {
			foundRRF = true
			if strings.Contains(ch.ContentText, "func score(r int)") {
				foundCodeInRRF = true
			}
		}
		if ch.HeadingPath == "架构设计 > 检索引擎 > 超长章节细分" {
			oversizedCount++
		}
		if ch.HeadingPath == "架构设计 > 数据安全" {
			foundSecurity = true
		}
	}

	if !foundRRF || !foundCodeInRRF {
		t.Fatalf("expected RRF heading path with fenced code intact; foundRRF=%v foundCode=%v", foundRRF, foundCodeInRRF)
	}
	if oversizedCount < 2 {
		t.Fatalf("expected oversized section (>1000 runes) to subdivide into >=2 chunks, got %d", oversizedCount)
	}
	if !foundSecurity {
		t.Fatalf("expected H2 reset to produce heading path '架构设计 > 数据安全'")
	}
}

// ==================== 2. Pure-Go PDF Extractor Tests ====================

func TestExtractPDFTextFlateDecodeAndUTF16BE(t *testing.T) {
	// Include FlateDecode stream with:
	// - literal string with escaped parens and octal \101 ('A')
	// - TJ array with kerning adjustments
	// - single-quote (') and double-quote (") text operators
	// - UTF-16BE BOM hex string for "中文检索" (4E2D 6587 68C0 7D22)
	contentStream := `BT
/F1 12 Tf
72 720 Td
(Hello \(AgentPulse\) \101lpine PDF) Tj
0 -18 Td
[(SQLite) -180 (WAL) -160 (Mode)] TJ
(Quoted newline line) '
0 0 (Double quote line) "
0 -18 Td
<FEFF4E2D658768C07D22> Tj
ET`

	pdfBytes := buildTestFlatePDF(t, contentStream)
	extracted, err := ExtractPDFText(pdfBytes)
	if err != nil {
		t.Fatalf("ExtractPDFText failed: %v", err)
	}

	for _, want := range []string{
		"Hello (AgentPulse) Alpine PDF",
		"SQLite WAL Mode",
		"Quoted newline line",
		"Double quote line",
		"中文检索",
	} {
		if !strings.Contains(extracted, want) {
			t.Errorf("extracted PDF text missing %q;\ngot:\n%s", want, extracted)
		}
	}

	if _, err := ExtractPDFText([]byte("not a pdf")); !errors.Is(err, store.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for invalid PDF header, got %v", err)
	}
}

// ==================== 3. Web URL Readability Clipping Tests ====================

func TestWebClipImportReadabilityAndCleanup(t *testing.T) {
	env := newKBTestEnv(t)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html>
<html>
<head>
  <title>AgentPulse Hybrid RAG Architecture</title>
  <style>.hidden { display: none; } body { color: red; }</style>
  <script>window.__TRACKER__ = "NOISE_SCRIPT_VALUE";</script>
</head>
<body>
  <nav><a href="/home">NOISE_NAV_LINK</a></nav>
  <aside>NOISE_SIDEBAR_AD</aside>
  <main>
    <article>
      <h1>Single Container RAG</h1>
      <p>AgentPulse stores embeddings directly inside SQLite blobs.</p>
      <h2>Pipeline Highlights</h2>
      <ul>
        <li>Markdown H1-H3 semantic splitting</li>
        <li>See <a href="/docs/rrf">RRF Guide</a> for details</li>
      </ul>
      <pre><code class="language-go">func Cosine(a, b []float32) float64 { return 1.0 }</code></pre>
    </article>
  </main>
  <noscript>NOISE_NOSCRIPT_WARNING</noscript>
  <footer>NOISE_FOOTER_COPYRIGHT</footer>
</body>
</html>`)
	}))
	defer ts.Close()

	// Reject non-http(s) URL
	badRec := env.doJSON(http.MethodPost, "/api/v1/kb/import/url", map[string]any{
		"url": "file:///etc/passwd",
	})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// URL, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Import valid local httptest URL
	rec := env.doJSON(http.MethodPost, "/api/v1/kb/import/url", map[string]any{
		"url":  ts.URL + "/blog/rag",
		"tags": []string{"rag", "web"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("import url failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Document model.KBDocument `json:"document"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode import url resp: %v", err)
	}

	doc := resp.Document
	if doc.SourceType != model.KBSourceWebClip {
		t.Fatalf("expected source_type=webclip, got %q", doc.SourceType)
	}
	if doc.SourceRef != ts.URL+"/blog/rag" {
		t.Fatalf("unexpected source_ref: %q", doc.SourceRef)
	}
	if doc.Title != "AgentPulse Hybrid RAG Architecture" {
		t.Fatalf("unexpected title: %q", doc.Title)
	}
	for _, noise := range []string{"NOISE_SCRIPT_VALUE", "NOISE_NAV_LINK", "NOISE_SIDEBAR_AD", "NOISE_NOSCRIPT_WARNING", "NOISE_FOOTER_COPYRIGHT", "color: red"} {
		if strings.Contains(doc.ContentMD, noise) {
			t.Errorf("webclip markdown leaked noise %q:\n%s", noise, doc.ContentMD)
		}
	}
	for _, want := range []string{
		"# Single Container RAG",
		"## Pipeline Highlights",
		"- Markdown H1-H3 semantic splitting",
		"[RRF Guide](" + ts.URL + "/docs/rrf)",
		"```go",
		"func Cosine(a, b []float32) float64",
	} {
		if !strings.Contains(doc.ContentMD, want) {
			t.Errorf("webclip markdown missing %q;\ngot:\n%s", want, doc.ContentMD)
		}
	}

	// Verify raw HTML snapshot persisted on disk and deleted upon DELETE /api/v1/kb/documents/{id}
	if doc.RawBlobPath == "" {
		t.Fatalf("expected non-empty raw_blob_path for webclip")
	}
	blobFull := filepath.Join(env.store.DataDir(), filepath.FromSlash(doc.RawBlobPath))
	if _, err := os.Stat(blobFull); err != nil {
		t.Fatalf("expected raw HTML snapshot at %s: %v", blobFull, err)
	}

	delRec := env.doJSON(http.MethodDelete, "/api/v1/kb/documents/"+doc.ID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete webclip failed: %d %s", delRec.Code, delRec.Body.String())
	}
	if _, err := os.Stat(blobFull); !os.IsNotExist(err) {
		t.Fatalf("expected raw blob %s to be deleted, stat err=%v", blobFull, err)
	}
}

// ==================== 4. Documents CRUD & File Upload (.md / .txt / .pdf) ====================

func TestDocumentsCRUDAndFileUploads(t *testing.T) {
	env := newKBTestEnv(t)

	proj, err := env.store.CreateProject(context.Background(), store.CreateProjectInput{
		Name: "AgentPulse Core",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	// 1. Create manual markdown note
	createRec := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id":  proj.ID,
		"title":       "SQLite 并发规范",
		"source_type": "markdown",
		"content_md":  "# 并发铁律\n\n设置 MaxOpenConns(1) 并在循环扫描后立即 Close rows。\n\n## WAL 模式\n\n启用 WAL 与 busy_timeout。",
		"tags":        []string{"go", "SQLite", "go"},
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create doc failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createResp struct {
		Document model.KBDocument `json:"document"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createResp)
	docID := createResp.Document.ID
	if createResp.Document.ChunkCount != 2 {
		t.Fatalf("expected 2 chunks, got %d", createResp.Document.ChunkCount)
	}
	if len(createResp.Document.Tags) != 2 {
		t.Fatalf("expected deduplicated 2 tags, got %v", createResp.Document.Tags)
	}

	// 2. Get detail with chunks
	getRec := env.doJSON(http.MethodGet, "/api/v1/kb/documents/"+docID, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get doc failed: %d %s", getRec.Code, getRec.Body.String())
	}
	var detailResp struct {
		Document model.KBDocument `json:"document"`
		Chunks   []model.KBChunk  `json:"chunks"`
	}
	_ = json.Unmarshal(getRec.Body.Bytes(), &detailResp)
	if len(detailResp.Chunks) != 2 || detailResp.Chunks[1].HeadingPath != "并发铁律 > WAL 模式" {
		t.Fatalf("unexpected chunks: %+v", detailResp.Chunks)
	}

	// 3. Filter list by project_id, source_type, tag (case-insensitive), and q
	listRec := env.doJSON(http.MethodGet, "/api/v1/kb/documents?project_id="+proj.ID+"&source_type=markdown&tag=sqlite&q=MaxOpenConns", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list docs failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Documents []model.KBDocument `json:"documents"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Documents) != 1 || listResp.Documents[0].ID != docID {
		t.Fatalf("expected 1 matching doc, got %+v", listResp.Documents)
	}

	// 4. Patch document and verify re-chunking
	patchRec := env.doJSON(http.MethodPatch, "/api/v1/kb/documents/"+docID, map[string]any{
		"title":      "SQLite 并发规范 v2",
		"content_md": "# 新章节\n\n已更新为单连接池事务模型。",
		"tags":       []string{"sqlite", "backend"},
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch doc failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var patchResp struct {
		Document model.KBDocument `json:"document"`
	}
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patchResp)
	if patchResp.Document.ChunkCount != 1 || patchResp.Document.Title != "SQLite 并发规范 v2" {
		t.Fatalf("unexpected patched doc: %+v", patchResp.Document)
	}

	// 5. Upload .md, .txt, .pdf files
	mdRec := env.doMultipart("/api/v1/kb/import/file", "file", "notes.md",
		[]byte("# Intro\n\nMarkdown upload works.\n\n## Details\n\nSplit cleanly."),
		map[string]string{"project_id": proj.ID, "tags": "docs,md"})
	if mdRec.Code != http.StatusCreated {
		t.Fatalf("upload md failed: %d %s", mdRec.Code, mdRec.Body.String())
	}

	longTxt := strings.Repeat("Paragraph about pure Go indexing and zero external binaries in Alpine containers.\n\n", 20)
	txtRec := env.doMultipart("/api/v1/kb/import/file", "file", "manual.txt", []byte(longTxt),
		map[string]string{"tags": `["txt","guide"]`})
	if txtRec.Code != http.StatusCreated {
		t.Fatalf("upload txt failed: %d %s", txtRec.Code, txtRec.Body.String())
	}
	var txtResp struct {
		Document model.KBDocument `json:"document"`
	}
	_ = json.Unmarshal(txtRec.Body.Bytes(), &txtResp)
	if txtResp.Document.SourceType != model.KBSourceTXT || txtResp.Document.ChunkCount < 2 {
		t.Fatalf("expected txt doc split into >=2 sliding chunks, got %+v", txtResp.Document)
	}

	pdfBytes := buildTestFlatePDF(t, "BT /F1 12 Tf 72 720 Td (Uploaded PDF Handbook Content) Tj ET")
	pdfRec := env.doMultipart("/api/v1/kb/import/file", "file", "handbook.pdf", pdfBytes,
		map[string]string{"project_id": proj.ID, "title": "PDF Handbook"})
	if pdfRec.Code != http.StatusCreated {
		t.Fatalf("upload pdf failed: %d %s", pdfRec.Code, pdfRec.Body.String())
	}
	var pdfResp struct {
		Document model.KBDocument `json:"document"`
	}
	_ = json.Unmarshal(pdfRec.Body.Bytes(), &pdfResp)
	if pdfResp.Document.SourceType != model.KBSourcePDF || !strings.Contains(pdfResp.Document.ContentMD, "Uploaded PDF Handbook Content") {
		t.Fatalf("unexpected pdf import result: %+v", pdfResp.Document)
	}
	pdfBlobPath := filepath.Join(env.store.DataDir(), filepath.FromSlash(pdfResp.Document.RawBlobPath))
	if _, err := os.Stat(pdfBlobPath); err != nil {
		t.Fatalf("expected raw pdf blob on disk: %v", err)
	}

	// Reject unsupported file type
	exeRec := env.doMultipart("/api/v1/kb/import/file", "file", "malware.exe", []byte("MZ"), nil)
	if exeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for .exe upload, got %d", exeRec.Code)
	}

	// Delete PDF doc and verify blob + chunks cleaned up
	delRec := env.doJSON(http.MethodDelete, "/api/v1/kb/documents/"+pdfResp.Document.ID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete pdf doc failed: %d", delRec.Code)
	}
	if _, err := os.Stat(pdfBlobPath); !os.IsNotExist(err) {
		t.Fatalf("expected pdf blob removed on delete, err=%v", err)
	}
	if getAfterDel := env.doJSON(http.MethodGet, "/api/v1/kb/documents/"+pdfResp.Document.ID, nil); getAfterDel.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", getAfterDel.Code)
	}
}

// ==================== 5. Agent Session Auto-Indexing & Noise Condensation ====================

func TestSessionAutoIndexingAndNoiseFiltering(t *testing.T) {
	env := newKBTestEnv(t)
	ctx := context.Background()

	proj, err := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "PulseServer"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	dev, err := env.store.CreateDevice(ctx, "win-dev", "windows", "WIN-PC", "hash-dev-1", "ap_dev_1")
	if err != nil {
		t.Fatalf("create device: %v", err)
	}

	giantNoisyLog := strings.Repeat("NOISE_TERMINAL_DUMP_LINE_99999 compiling verbose output...\n", 80)
	_, inserted, err := env.store.UpsertSessionDelta(ctx, "batch-1", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-sess-1",
		AgentType:         model.AgentClaudeCode,
		ExternalSessionID: "ext-sess-001",
		Title:             "排查 SQLite 死锁问题",
		LocalPath:         "C:/Users/dev/AgentPulse",
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: model.MessageRoleUser, ContentText: "为什么并发查询时 SQLite 报死锁？"},
			{
				Seq:         2,
				Role:        model.MessageRoleTool,
				ToolName:    "run_command",
				ToolSummary: "Ran go test ./internal/store (deadlock detected in rows loop)",
				ContentText: giantNoisyLog,
				IsCollapsed: true,
			},
			{Seq: 3, Role: model.MessageRoleAssistant, ContentText: "根因是 MaxOpenConns(1) 连接池下在 rows.Next() 内嵌套查询，应先扫描切片并立即 rows.Close()。"},
		},
	})
	if err != nil || inserted != 3 {
		t.Fatalf("upsert session delta: inserted=%d err=%v", inserted, err)
	}

	sessions, err := env.store.ListSessions(ctx, store.SessionFilter{ProjectID: proj.ID})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("list sessions: len=%d err=%v", len(sessions), err)
	}
	sess := sessions[0]

	if err := env.service.IndexSession(ctx, sess.ID); err != nil {
		t.Fatalf("IndexSession failed: %v", err)
	}

	chunks, err := env.service.listChunksByOwner(ctx, model.KBOwnerSession, sess.ID)
	if err != nil || len(chunks) == 0 {
		t.Fatalf("expected session chunks, got len=%d err=%v", len(chunks), err)
	}

	joined := ""
	for _, ch := range chunks {
		joined += ch.ContentText + "\n"
		if strings.Contains(ch.ContentText, "NOISE_TERMINAL_DUMP_LINE_99999") {
			t.Fatalf("collapsed verbose tool output leaked into RAG chunk: %s", ch.ContentText)
		}
		if ch.SourceMeta["device_id"] != dev.ID || ch.SourceMeta["agent_type"] != model.AgentClaudeCode {
			t.Fatalf("missing session source_meta: %+v", ch.SourceMeta)
		}
	}
	if !strings.Contains(joined, "[Tool: run_command] Ran go test ./internal/store") {
		t.Fatalf("expected condensed tool summary in chunk, got:\n%s", joined)
	}

	// Verify retrieval populates DeviceID, AgentType, and MessageSeq for direct jump-to-turn citations.
	cits, err := env.service.retrieve(ctx, retrieveOptions{
		Query: "SQLite 死锁 rows.Close",
		Scope: model.KBAskScopeSessionsOnly,
		TopK:  5,
	})
	if err != nil || len(cits) == 0 {
		t.Fatalf("expected session retrieval hit, got len=%d err=%v", len(cits), err)
	}
	if cits[0].OwnerType != model.KBOwnerSession || cits[0].DeviceID != dev.ID || cits[0].AgentType != model.AgentClaudeCode || cits[0].MessageSeq != 1 {
		t.Fatalf("citation missing session jump metadata: %+v", cits[0])
	}

	// Also verify SearchChunks (contracts.KBEngine) returns the hit.
	searchHits, err := env.service.SearchChunks(ctx, "SQLite 死锁", proj.ID, 10)
	if err != nil || len(searchHits) == 0 {
		t.Fatalf("SearchChunks returned no hits: len=%d err=%v", len(searchHits), err)
	}
}

// ==================== 6. Hybrid Search (FTS5 + Float32 Vector RRF + Zero Degradation) ====================

func TestHybridSearchFTS5VectorRRFAndGracefulDegradation(t *testing.T) {
	env := newKBTestEnv(t)
	ctx := context.Background()

	projA, _ := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "Project A"})
	projB, _ := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "Project B"})

	// Phase A: No embedding slot configured -> graceful pure FTS5 retrieval (Chinese + English + symbol fallback)
	rec1 := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id": projA.ID,
		"title":      "多设备同步协议",
		"content_md": "# 同步机制\n\n使用 ULID 幂等合并与 sqlite-vec 混合检索，解决多设备同步冲突。",
		"tags":       []string{"sync", "sqlite"},
	})
	if rec1.Code != http.StatusCreated {
		t.Fatalf("create doc1: %d", rec1.Code)
	}
	var d1 struct{ Document model.KBDocument }
	_ = json.Unmarshal(rec1.Body.Bytes(), &d1)

	rec2 := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id": projA.ID,
		"title":      "并发写锁控制手册",
		"content_md": "# 连接池设计\n\n通过单写入通道避免竞争异常，保证事务一致性。",
		"tags":       []string{"concurrency"},
	})
	if rec2.Code != http.StatusCreated {
		t.Fatalf("create doc2: %d", rec2.Code)
	}
	var d2 struct{ Document model.KBDocument }
	_ = json.Unmarshal(rec2.Body.Bytes(), &d2)

	rec3 := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id": projB.ID,
		"title":      "Special Symbols Note",
		"content_md": "Marker token ===+++=== for fallback LIKE verification.",
		"tags":       []string{"misc"},
	})
	if rec3.Code != http.StatusCreated {
		t.Fatalf("create doc3: %d", rec3.Code)
	}

	// Pure FTS5 Chinese + English compound search without embedding configured
	citsCN, err := env.service.retrieve(ctx, retrieveOptions{Query: "多设备同步 sqlite-vec", TopK: 5})
	if err != nil || len(citsCN) == 0 || citsCN[0].OwnerID != d1.Document.ID {
		t.Fatalf("pure FTS5 Chinese+English search failed: err=%v cits=%+v", err, citsCN)
	}

	// Symbol-only LIKE fallback when BuildFTSQuery returns ""
	citsSym, err := env.service.retrieve(ctx, retrieveOptions{Query: "===+++===", TopK: 5})
	if err != nil || len(citsSym) == 0 || !strings.Contains(citsSym[0].ContentText, "===+++===") {
		t.Fatalf("symbol LIKE fallback failed: err=%v cits=%+v", err, citsSym)
	}

	// Tag & Project filtering
	citsTag, err := env.service.retrieve(ctx, retrieveOptions{
		Query:     "同步",
		ProjectID: projA.ID,
		Tags:      []string{"concurrency"},
		TopK:      5,
	})
	if err != nil || len(citsTag) != 0 {
		t.Fatalf("expected 0 hits when tag excludes doc1, got %+v (err=%v)", citsTag, err)
	}

	// Phase B: Configure Embedding slot & test Float32 Cosine + RRF hybrid fusion
	env.llm.SetSlot(model.LLMSlotEmbedding, "bge-m3-mock")
	env.llm.embedFunc = func(texts []string) ([][]float32, string, error) {
		vecs := make([][]float32, len(texts))
		for i, txt := range texts {
			switch {
			case strings.Contains(txt, "并发写锁") || strings.Contains(txt, "database mutex"):
				vecs[i] = []float32{0, 1, 0, 0} // semantic cluster: concurrency
			case strings.Contains(txt, "多设备同步") || strings.Contains(txt, "hybrid"):
				vecs[i] = []float32{1, 0, 0, 0} // semantic cluster: sync
			default:
				vecs[i] = []float32{0.1, 0.1, 1, 0}
			}
		}
		return vecs, "bge-m3-mock", nil
	}

	// Re-save / create docs with embeddings populated
	recHybrid := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id": projA.ID,
		"title":      "并发写锁与多设备同步融合",
		"content_md": "涵盖 database mutex 与 并发写锁 完整方案。",
		"tags":       []string{"concurrency", "sync"},
	})
	if recHybrid.Code != http.StatusCreated {
		t.Fatalf("create hybrid doc: %d", recHybrid.Code)
	}
	var dHybrid struct{ Document model.KBDocument }
	_ = json.Unmarshal(recHybrid.Body.Bytes(), &dHybrid)

	// Patch doc2 so it also gets embedded with vector [0, 1, 0, 0]
	env.doJSON(http.MethodPatch, "/api/v1/kb/documents/"+d2.Document.ID, map[string]any{
		"content_md": "# 连接池设计\n\n通过单写入通道避免并发写锁竞争异常，保证事务一致性。",
	})

	// Semantic query "database mutex" has zero lexical match with d2 ("并发写锁控制手册"),
	// matches dHybrid in BOTH FTS5 and Vector -> dHybrid must rank #1 via RRF and d2 must also be recalled via Vector!
	citsRRF, err := env.service.retrieve(ctx, retrieveOptions{Query: "database mutex", ProjectID: projA.ID, TopK: 5})
	if err != nil {
		t.Fatalf("hybrid RRF retrieve failed: %v", err)
	}
	if len(citsRRF) < 2 {
		t.Fatalf("expected >=2 RRF hits (both hybrid doc and pure-vector semantic doc), got %d: %+v", len(citsRRF), citsRRF)
	}
	if citsRRF[0].OwnerID != dHybrid.Document.ID {
		t.Fatalf("expected doc matching BOTH FTS5+Vector (%s) to rank #1 via RRF, got %s (score=%f)", dHybrid.Document.ID, citsRRF[0].OwnerID, citsRRF[0].Score)
	}
	foundSemanticOnly := false
	for _, c := range citsRRF {
		if c.OwnerID == d2.Document.ID {
			foundSemanticOnly = true
		}
	}
	if !foundSemanticOnly {
		t.Fatalf("expected vector similarity to recall semantically related doc %s without lexical overlap", d2.Document.ID)
	}

	// Phase C: Cold restart Service against same SQLite DB -> verify lazy vector cache reload from BLOBs
	coldSvc := NewService(env.store, env.llm, env.broker)
	citsCold, err := coldSvc.retrieve(ctx, retrieveOptions{Query: "database mutex", ProjectID: projA.ID, TopK: 5})
	if err != nil || len(citsCold) < 2 {
		t.Fatalf("cold-loaded vector cache failed to recall persisted float32 blobs: err=%v cits=%+v", err, citsCold)
	}

	// Phase D: Upstream embedding failure degrades gracefully to FTS5 without error
	env.llm.embedFunc = func(texts []string) ([][]float32, string, error) {
		return nil, "", errors.New("embedding service unavailable")
	}
	citsDegraded, err := env.service.retrieve(ctx, retrieveOptions{Query: "多设备同步", TopK: 5})
	if err != nil || len(citsDegraded) == 0 {
		t.Fatalf("expected graceful FTS5 fallback when Embed fails, got err=%v cits=%+v", err, citsDegraded)
	}
}

// ==================== 7. Promote (Manual Template + LLM Distill + Fallback) ====================

func TestPromoteSessionAndHandoff(t *testing.T) {
	env := newKBTestEnv(t)
	ctx := context.Background()

	proj, _ := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "PromoProj"})
	dev, _ := env.store.CreateDevice(ctx, "linux-box", "linux", "ubuntu", "hash-dev-2", "ap_dev_2")
	handoff, _, err := env.store.CreateHandoff(ctx, store.CreateHandoffInput{
		ProjectID:      proj.ID,
		DeviceID:       dev.ID,
		AgentType:      model.AgentCodex,
		Source:         model.HandoffSourceMCP,
		Summary:        "完成 RRF 检索与知识库接口落地",
		CompletedItems: []string{"实现 Markdown H1-H3 切分", "实现纯 Go PDF 解析"},
		NextSteps:      []string{"补充前端集成联调"},
		Blockers:       []string{"暂无阻塞"},
		GitBranch:      "feat/kb-rag",
		GitCommit:      "abc1234",
		TouchedFiles:   []string{"server/internal/kb/service.go", "server/internal/kb/parsers.go"},
	})
	if err != nil {
		t.Fatalf("create handoff: %v", err)
	}

	_, _, err = env.store.UpsertSessionDelta(ctx, "b-promo", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-promo-1",
		AgentType:         model.AgentAntigravity,
		ExternalSessionID: "ext-promo-1",
		Title:             "排查跨域 SSE 断流",
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: model.MessageRoleUser, ContentText: "Nginx 代理下 SSE 为什么缓冲不实时推送？"},
			{Seq: 2, Role: model.MessageRoleAssistant, ContentText: "需要设置响应头 X-Accel-Buffering: no 并在每帧后 Flush()。"},
		},
	})
	if err != nil {
		t.Fatalf("upsert session: %v", err)
	}
	sessions, _ := env.store.ListSessions(ctx, store.SessionFilter{ProjectID: proj.ID})
	sessID := sessions[0].ID

	// 1. Neither session_id nor handoff_id -> 400
	badRec := env.doJSON(http.MethodPost, "/api/v1/kb/promote", map[string]any{"title": "Missing ref"})
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when both session_id and handoff_id empty, got %d", badRec.Code)
	}

	// 2. Manual template promote from handoff (use_llm_distill=false, empty content_md)
	manualRec := env.doJSON(http.MethodPost, "/api/v1/kb/promote", map[string]any{
		"handoff_id":      handoff.ID,
		"tags":            []string{"handoff", "rag"},
		"use_llm_distill": false,
	})
	if manualRec.Code != http.StatusCreated {
		t.Fatalf("manual promote failed: %d %s", manualRec.Code, manualRec.Body.String())
	}
	var manualResp struct{ Document model.KBDocument }
	_ = json.Unmarshal(manualRec.Body.Bytes(), &manualResp)
	if manualResp.Document.SourceType != model.KBSourceCurated || manualResp.Document.SourceRef != "handoff:"+handoff.ID {
		t.Fatalf("unexpected curated handoff doc: %+v", manualResp.Document)
	}
	for _, want := range []string{"完成 RRF 检索与知识库接口落地", "实现纯 Go PDF 解析", "server/internal/kb/service.go"} {
		if !strings.Contains(manualResp.Document.ContentMD, want) {
			t.Errorf("manual template missing %q:\n%s", want, manualResp.Document.ContentMD)
		}
	}

	// 3. LLM distill without any slot configured and empty content_md -> 400 LLM_NOT_CONFIGURED
	noLLMRec := env.doJSON(http.MethodPost, "/api/v1/kb/promote", map[string]any{
		"session_id":      sessID,
		"use_llm_distill": true,
	})
	if noLLMRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 LLM_NOT_CONFIGURED, got %d: %s", noLLMRec.Code, noLLMRec.Body.String())
	}
	var errEnv model.ErrorEnvelope
	_ = json.Unmarshal(noLLMRec.Body.Bytes(), &errEnv)
	if errEnv.Error.Code != "LLM_NOT_CONFIGURED" {
		t.Fatalf("expected error code LLM_NOT_CONFIGURED, got %q", errEnv.Error.Code)
	}

	// 4. LLM distill fallback to qa slot when summary slot is not configured
	env.llm.SetSlot(model.LLMSlotQA, "qa-fallback-model")
	qaDistillRec := env.doJSON(http.MethodPost, "/api/v1/kb/promote", map[string]any{
		"session_id":      sessID,
		"use_llm_distill": true,
	})
	if qaDistillRec.Code != http.StatusCreated {
		t.Fatalf("qa-fallback distill failed: %d %s", qaDistillRec.Code, qaDistillRec.Body.String())
	}
	if env.llm.lastChatSlot != model.LLMSlotQA {
		t.Fatalf("expected fallback to qa slot, got %q", env.llm.lastChatSlot)
	}

	// 5. LLM distill prefers summary slot when configured
	env.llm.SetSlot(model.LLMSlotSummary, "summary-fast-model")
	sumDistillRec := env.doJSON(http.MethodPost, "/api/v1/kb/promote", map[string]any{
		"session_id":      sessID,
		"title":           "SSE 代理断流沉淀",
		"tags":            []string{"sse", "nginx"},
		"use_llm_distill": true,
	})
	if sumDistillRec.Code != http.StatusCreated {
		t.Fatalf("summary distill failed: %d %s", sumDistillRec.Code, sumDistillRec.Body.String())
	}
	if env.llm.lastChatSlot != model.LLMSlotSummary {
		t.Fatalf("expected summary slot preference, got %q", env.llm.lastChatSlot)
	}
	var sumResp struct{ Document model.KBDocument }
	_ = json.Unmarshal(sumDistillRec.Body.Bytes(), &sumResp)
	if sumResp.Document.SourceRef != "session:"+sessID || !strings.Contains(sumResp.Document.ContentMD, "## 根因分析") {
		t.Fatalf("unexpected distilled doc: %+v", sumResp.Document)
	}
}

// ==================== 8. Async Reindex ====================

func TestAsyncReindex(t *testing.T) {
	env := newKBTestEnv(t)
	ctx := context.Background()

	// Create a doc & a session while embedding is NOT configured
	proj, _ := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "ReindexProj"})
	dev, _ := env.store.CreateDevice(ctx, "dev-r", "linux", "host-r", "hash-r", "ap_dev_r")
	env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"project_id": proj.ID,
		"title":      "Reindex Target Doc",
		"content_md": "# Overview\n\nContent waiting to be embedded during reindex.",
	})
	_, _, _ = env.store.UpsertSessionDelta(ctx, "b-r", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-r-1",
		AgentType:         model.AgentCodex,
		ExternalSessionID: "ext-r-1",
		Title:             "Reindex Session",
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: model.MessageRoleUser, ContentText: "Rebuild embeddings please"},
			{Seq: 2, Role: model.MessageRoleAssistant, ContentText: "Rebuilding vector cache now."},
		},
	})

	if env.service.vecCache.Count() != 0 {
		t.Fatalf("expected 0 cached vectors before embedding configured, got %d", env.service.vecCache.Count())
	}

	// Configure embedding slot and trigger async reindex
	env.llm.SetSlot(model.LLMSlotEmbedding, "bge-m3-reindex")
	env.llm.embedFunc = func(texts []string) ([][]float32, string, error) {
		vecs := make([][]float32, len(texts))
		for i := range texts {
			vecs[i] = []float32{0.6, 0.8, 0, 0}
		}
		return vecs, "bge-m3-reindex", nil
	}

	startRec := env.doJSON(http.MethodPost, "/api/v1/kb/reindex", nil)
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for POST /api/v1/kb/reindex, got %d: %s", startRec.Code, startRec.Body.String())
	}

	// Poll GET /api/v1/kb/reindex until completed
	var finalStatus model.KBReindexStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pollRec := env.doJSON(http.MethodGet, "/api/v1/kb/reindex", nil)
		if pollRec.Code != http.StatusOK {
			t.Fatalf("GET reindex failed: %d", pollRec.Code)
		}
		_ = json.Unmarshal(pollRec.Body.Bytes(), &finalStatus)
		if !finalStatus.Running && finalStatus.Status != "idle" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if finalStatus.Status != "completed" || finalStatus.Running {
		t.Fatalf("reindex did not complete cleanly: %+v", finalStatus)
	}
	if finalStatus.ProcessedDocs != 1 || finalStatus.ProcessedSessions != 1 {
		t.Fatalf("unexpected reindex counts: %+v", finalStatus)
	}
	if finalStatus.EmbeddedChunks < 2 || finalStatus.EmbeddingModel != "bge-m3-reindex" {
		t.Fatalf("expected >=2 embedded chunks with model bge-m3-reindex, got %+v", finalStatus)
	}
	if env.service.vecCache.Count() < 2 {
		t.Fatalf("expected vector cache populated after reindex, got %d", env.service.vecCache.Count())
	}
}

// ==================== 9. Multi-Turn Q&A & SSE Citation Streaming ====================

func TestAskSSEStreamingMultiTurnAndThreads(t *testing.T) {
	env := newKBTestEnv(t)

	// Seed a knowledge document
	docRec := env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"title":      "部署与备份手册",
		"content_md": "# 备份策略\n\nAgentPulse 使用 SQLite WAL 与 VACUUM INTO 实现在线热备份。",
		"tags":       []string{"ops"},
	})
	if docRec.Code != http.StatusCreated {
		t.Fatalf("seed doc failed: %d", docRec.Code)
	}

	// 1. Ask without QA slot configured -> HTTP 400 LLM_NOT_CONFIGURED
	unconfRec := env.doJSON(http.MethodPost, "/api/v1/kb/ask", map[string]any{
		"query": "如何进行在线热备份？",
	})
	if unconfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when QA slot unconfigured, got %d: %s", unconfRec.Code, unconfRec.Body.String())
	}
	var errEnv model.ErrorEnvelope
	_ = json.Unmarshal(unconfRec.Body.Bytes(), &errEnv)
	if errEnv.Error.Code != "LLM_NOT_CONFIGURED" {
		t.Fatalf("expected LLM_NOT_CONFIGURED, got %q", errEnv.Error.Code)
	}

	// 2. Configure QA slot and perform Turn 1 SSE Ask
	env.llm.SetSlot(model.LLMSlotQA, "gpt-4o-mini-mock")
	turn1Rec := env.doJSON(http.MethodPost, "/api/v1/kb/ask", map[string]any{
		"query": "如何进行在线热备份？",
		"scope": "all",
		"top_k": 5,
	})
	if turn1Rec.Code != http.StatusOK {
		t.Fatalf("turn1 ask failed: %d %s", turn1Rec.Code, turn1Rec.Body.String())
	}
	if ct := turn1Rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream Content-Type, got %q", ct)
	}

	frames := parseSSEFrames(turn1Rec.Body.String())
	if len(frames) < 4 {
		t.Fatalf("expected >=4 SSE frames (meta, citations, delta..., done), got %d:\n%s", len(frames), turn1Rec.Body.String())
	}
	if frames[0].Event != "meta" {
		t.Fatalf("expected first frame 'meta', got %q", frames[0].Event)
	}
	if frames[1].Event != "citations" {
		t.Fatalf("expected second frame 'citations', got %q", frames[1].Event)
	}
	if frames[len(frames)-1].Event != "done" {
		t.Fatalf("expected last frame 'done', got %q", frames[len(frames)-1].Event)
	}

	var metaPayload struct {
		ThreadID      string `json:"thread_id"`
		UserMessageID string `json:"user_message_id"`
	}
	if err := json.Unmarshal([]byte(frames[0].Data), &metaPayload); err != nil || metaPayload.ThreadID == "" || metaPayload.UserMessageID == "" {
		t.Fatalf("invalid meta payload: %s", frames[0].Data)
	}

	var citPayload struct {
		Citations []model.KBCitation `json:"citations"`
	}
	if err := json.Unmarshal([]byte(frames[1].Data), &citPayload); err != nil || len(citPayload.Citations) == 0 {
		t.Fatalf("expected non-empty citations frame, got: %s", frames[1].Data)
	}
	if citPayload.Citations[0].Index != 1 || citPayload.Citations[0].Title != "部署与备份手册" {
		t.Fatalf("unexpected first citation: %+v", citPayload.Citations[0])
	}

	var deltaText strings.Builder
	for _, f := range frames[2 : len(frames)-1] {
		if f.Event != "delta" {
			t.Fatalf("expected delta frame, got %q", f.Event)
		}
		var dp struct {
			Delta string `json:"delta"`
		}
		_ = json.Unmarshal([]byte(f.Data), &dp)
		deltaText.WriteString(dp.Delta)
	}
	if !strings.Contains(deltaText.String(), "[1]") {
		t.Fatalf("expected streamed answer containing [1], got %q", deltaText.String())
	}

	var donePayload struct {
		ThreadID           string `json:"thread_id"`
		AssistantMessageID string `json:"assistant_message_id"`
		ModelID            string `json:"model_id"`
		PromptTokens       int    `json:"prompt_tokens"`
		CompletionTokens   int    `json:"completion_tokens"`
	}
	_ = json.Unmarshal([]byte(frames[len(frames)-1].Data), &donePayload)
	if donePayload.ThreadID != metaPayload.ThreadID || donePayload.AssistantMessageID == "" || donePayload.ModelID != "gpt-4o-mini-mock" || donePayload.PromptTokens != 150 {
		t.Fatalf("unexpected done payload: %+v", donePayload)
	}

	// 3. Turn 2 multi-turn follow-up on the same thread_id -> verify Turn 1 history is sent to LLM
	turn2Rec := env.doJSON(http.MethodPost, "/api/v1/kb/ask", map[string]any{
		"thread_id": metaPayload.ThreadID,
		"query":     "它的存储目录在哪里？",
	})
	if turn2Rec.Code != http.StatusOK {
		t.Fatalf("turn2 ask failed: %d", turn2Rec.Code)
	}
	if len(env.llm.lastChatReq.Messages) != 3 { // 2 history turns (user+assistant) + 1 current turn
		t.Fatalf("expected 3 messages passed to LLM (2 history + current), got %d: %+v", len(env.llm.lastChatReq.Messages), env.llm.lastChatReq.Messages)
	}
	if env.llm.lastChatReq.Messages[0].Role != "user" || env.llm.lastChatReq.Messages[1].Role != "assistant" {
		t.Fatalf("unexpected history roles: %+v", env.llm.lastChatReq.Messages)
	}

	// 4. Verify Threads & Messages persistence endpoints
	threadsRec := env.doJSON(http.MethodGet, "/api/v1/kb/threads", nil)
	if threadsRec.Code != http.StatusOK {
		t.Fatalf("list threads failed: %d", threadsRec.Code)
	}
	var threadsResp struct {
		Threads []model.KBQAThread `json:"threads"`
	}
	_ = json.Unmarshal(threadsRec.Body.Bytes(), &threadsResp)
	if len(threadsResp.Threads) != 1 || threadsResp.Threads[0].ID != metaPayload.ThreadID {
		t.Fatalf("unexpected threads list: %+v", threadsResp.Threads)
	}

	msgsRec := env.doJSON(http.MethodGet, "/api/v1/kb/threads/"+metaPayload.ThreadID+"/messages", nil)
	if msgsRec.Code != http.StatusOK {
		t.Fatalf("get thread messages failed: %d", msgsRec.Code)
	}
	var msgsResp struct {
		Thread   model.KBQAThread    `json:"thread"`
		Messages []model.KBQAMessage `json:"messages"`
	}
	_ = json.Unmarshal(msgsRec.Body.Bytes(), &msgsResp)
	if len(msgsResp.Messages) != 4 {
		t.Fatalf("expected 4 persisted QA messages (2 turns), got %d", len(msgsResp.Messages))
	}
	if len(msgsResp.Messages[1].Citations) == 0 || msgsResp.Messages[1].ModelID != "gpt-4o-mini-mock" {
		t.Fatalf("expected assistant message to persist citations & model_id: %+v", msgsResp.Messages[1])
	}

	// 5. Verify mid-stream LLM error emits `event: error`
	env.llm.streamFunc = func(slot string, req contracts.ChatRequest, onDelta func(string) error) (*contracts.ChatResponse, error) {
		return nil, fmt.Errorf("%w: rate limited", contracts.ErrUpstreamLLM)
	}
	errStreamRec := env.doJSON(http.MethodPost, "/api/v1/kb/ask", map[string]any{
		"thread_id": metaPayload.ThreadID,
		"query":     "触发错误测试",
	})
	if errStreamRec.Code != http.StatusOK {
		t.Fatalf("expected 200 SSE stream before mid-stream error, got %d", errStreamRec.Code)
	}
	errFrames := parseSSEFrames(errStreamRec.Body.String())
	if len(errFrames) == 0 || errFrames[len(errFrames)-1].Event != "error" {
		t.Fatalf("expected terminal 'error' SSE frame, got: %+v", errFrames)
	}

	// 6. Delete thread and verify 404 afterwards
	delThreadRec := env.doJSON(http.MethodDelete, "/api/v1/kb/threads/"+metaPayload.ThreadID, nil)
	if delThreadRec.Code != http.StatusOK {
		t.Fatalf("delete thread failed: %d", delThreadRec.Code)
	}
	if checkRec := env.doJSON(http.MethodGet, "/api/v1/kb/threads/"+metaPayload.ThreadID+"/messages", nil); checkRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after thread deletion, got %d", checkRec.Code)
	}
}

func TestVectorCodecSlidingOverlapReindexGuardAndStoreHooks(t *testing.T) {
	// 1. Float32 Little-Endian roundtrip and cosine math
	orig := []float32{0.5, -0.25, 1.0, 0.75}
	encoded := EncodeVector(orig)
	if len(encoded) != len(orig)*4 {
		t.Fatalf("expected %d bytes, got %d", len(orig)*4, len(encoded))
	}
	decoded := DecodeVector(encoded)
	for i := range orig {
		if decoded[i] != orig[i] {
			t.Fatalf("vector roundtrip mismatch at %d: %v != %v", i, decoded[i], orig[i])
		}
	}
	n := VectorNorm(orig)
	if sim := CosineSimilarity(orig, n, orig, n); sim < 0.9999 {
		t.Fatalf("expected identical vector cosine ~1.0, got %f", sim)
	}

	// 2. Sliding window ~15% overlap verification
	var paras []string
	for i := 1; i <= 16; i++ {
		paras = append(paras, fmt.Sprintf("Paragraph-%02d: %s", i, strings.Repeat("alpha beta gamma delta ", 6)))
	}
	winChunks := ChunkSlidingWindow(strings.Join(paras, "\n\n"), 700, 110)
	if len(winChunks) < 3 {
		t.Fatalf("expected >=3 sliding window chunks, got %d", len(winChunks))
	}
	tailWords := strings.Fields(winChunks[0].ContentText)
	anchor := strings.Join(tailWords[len(tailWords)-4:], " ")
	if !strings.Contains(winChunks[1].ContentText, anchor) {
		t.Fatalf("expected ~15%% overlap anchor %q in next chunk:\nchunk1=%s", anchor, winChunks[1].ContentText)
	}

	// 3. Reindex concurrency guard (prevent starting two concurrent reindex jobs)
	env := newKBTestEnv(t)
	ctx := context.Background()
	env.doJSON(http.MethodPost, "/api/v1/kb/documents", map[string]any{
		"title":      "Guard Doc",
		"content_md": "Blocking embed test document.",
	})
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var embedCalls int
	var mu sync.Mutex
	env.llm.SetSlot(model.LLMSlotEmbedding, "slow-embed")
	env.llm.embedFunc = func(texts []string) ([][]float32, string, error) {
		mu.Lock()
		embedCalls++
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		out := make([][]float32, len(texts))
		for i := range texts {
			out[i] = []float32{1, 0, 0, 0}
		}
		return out, "slow-embed", nil
	}

	r1 := env.doJSON(http.MethodPost, "/api/v1/kb/reindex", nil)
	if r1.Code != http.StatusAccepted {
		t.Fatalf("first reindex expected 202, got %d", r1.Code)
	}
	<-started
	r2 := env.doJSON(http.MethodPost, "/api/v1/kb/reindex", nil)
	if r2.Code != http.StatusAccepted {
		t.Fatalf("second concurrent reindex expected 202, got %d", r2.Code)
	}
	close(gate)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stRec := env.doJSON(http.MethodGet, "/api/v1/kb/reindex", nil)
		var st model.KBReindexStatus
		_ = json.Unmarshal(stRec.Body.Bytes(), &st)
		if !st.Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if embedCalls != 1 {
		mu.Unlock()
		t.Fatalf("expected exactly 1 reindex embed run despite duplicate POST, got %d", embedCalls)
	}
	mu.Unlock()

	// 4. End-to-end Store hook wiring (SetSessionIngestHook + SetKBSearchHook)
	env.llm.SetSlot(model.LLMSlotEmbedding, "") // disable embedding for fast hook test
	env.store.SetSessionIngestHook(func(sessionID string) {
		_ = env.service.IndexSession(context.Background(), sessionID)
	})
	env.store.SetKBSearchHook(func(ctx context.Context, query, projectID string, limit int) ([]model.KBSearchHit, error) {
		return env.service.SearchChunks(ctx, query, projectID, limit)
	})

	proj, _ := env.store.CreateProject(ctx, store.CreateProjectInput{Name: "HookProj"})
	dev, _ := env.store.CreateDevice(ctx, "hook-dev", "windows", "WIN", "hash-hook", "ap_dev_h")
	_, _, err := env.store.UpsertSessionDelta(ctx, "b-hook", dev.ID, proj.ID, model.SyncSessionDelta{
		EventID:           "ev-hook-1",
		AgentType:         model.AgentAntigravity,
		ExternalSessionID: "ext-hook-1",
		Title:             "Hook Session",
		Messages: []model.SyncSessionMessage{
			{Seq: 1, Role: model.MessageRoleUser, ContentText: "Configure caddy reverse proxy TLS"},
			{Seq: 2, Role: model.MessageRoleAssistant, ContentText: "Updated Caddyfile with automatic HTTPS."},
		},
	})
	if err != nil {
		t.Fatalf("upsert hook session: %v", err)
	}
	globalResp, err := env.store.Search(ctx, store.SearchFilter{Query: "Caddyfile HTTPS", ProjectID: proj.ID, Limit: 10})
	if err != nil {
		t.Fatalf("global store.Search failed: %v", err)
	}
	if len(globalResp.KBHits) == 0 {
		t.Fatalf("expected global store.Search to include KBHits via KBSearchHook, got 0")
	}

	// 5. Verify QA history window caps at 6 prior messages (+1 current = 7)
	env.llm.SetSlot(model.LLMSlotQA, "qa-cap-test")
	var threadID string
	for turn := 1; turn <= 5; turn++ {
		rec := env.doJSON(http.MethodPost, "/api/v1/kb/ask", map[string]any{
			"thread_id": threadID,
			"query":     fmt.Sprintf("第 %d 轮问题关于 Caddyfile", turn),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("turn %d failed: %d", turn, rec.Code)
		}
		if threadID == "" {
			fs := parseSSEFrames(rec.Body.String())
			var meta struct {
				ThreadID string `json:"thread_id"`
			}
			_ = json.Unmarshal([]byte(fs[0].Data), &meta)
			threadID = meta.ThreadID
		}
	}
	if len(env.llm.lastChatReq.Messages) != 7 { // 6 recent history messages + 1 current turn
		t.Fatalf("expected 6 history + 1 current = 7 messages on turn 5, got %d", len(env.llm.lastChatReq.Messages))
	}
}
