package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/agentpulse/agent-daemon/internal/adapters"
	"github.com/agentpulse/agent-daemon/internal/config"
	"github.com/agentpulse/agent-daemon/internal/gitmeta"
	"github.com/agentpulse/agent-daemon/internal/outbox"
	"github.com/agentpulse/agent-daemon/internal/redactor"
	"github.com/agentpulse/agent-daemon/internal/syncclient"
	"github.com/klauspost/compress/zstd"
)

// CycleReport summarizes the result of a single daemon scan+push+pull cycle.
type CycleReport struct {
	ScannedDeltas  int    `json:"scanned_deltas"`
	Redactions     int    `json:"redactions"`
	EnqueuedEvents int    `json:"enqueued_events"`
	FlushedEvents  int    `json:"flushed_events"`
	PushError      string `json:"push_error,omitempty"`
	PullError      string `json:"pull_error,omitempty"`
	PulledProjects int    `json:"pulled_projects"`
	PulledTasks    int    `json:"pulled_tasks"`
}

// Daemon coordinates adapter scanning, pre-upload redaction, zstd compression,
// SQLite outbox queuing, exponential backoff retries, and catalog sync pull.
type Daemon struct {
	cfg      *config.Config
	store    *outbox.Store
	client   *syncclient.Client
	redactor *redactor.Redactor
	adapters []adapters.AgentAdapter
	logger   *log.Logger
	nowFunc  func() time.Time
}

// New creates a Daemon configured with all three Agent adapters.
func New(cfg *config.Config, store *outbox.Store, client *syncclient.Client, red *redactor.Redactor, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	if red == nil {
		red = redactor.NewDefault()
	}
	return &Daemon{
		cfg:      cfg,
		store:    store,
		client:   client,
		redactor: red,
		adapters: []adapters.AgentAdapter{
			adapters.NewAntigravityAdapter(),
			adapters.NewClaudeCodeAdapter(),
			adapters.NewCodexAdapter(),
		},
		logger:  logger,
		nowFunc: func() time.Time { return time.Now().UTC() },
	}
}

// SetNowFunc overrides time source (primarily for deterministic testing).
func (d *Daemon) SetNowFunc(fn func() time.Time) {
	if fn != nil {
		d.nowFunc = fn
	}
}

// RunLoop executes RunOnce immediately and then periodically every interval until ctx is cancelled.
func (d *Daemon) RunLoop(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = time.Duration(d.cfg.PollIntervalSeconds) * time.Second
		if interval <= 0 {
			interval = 5 * time.Second
		}
	}

	if report, err := d.RunOnce(ctx); err != nil {
		d.logger.Printf("[daemon] initial cycle error: %v", err)
	} else {
		d.logReport(report)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			report, err := d.RunOnce(ctx)
			if err != nil {
				d.logger.Printf("[daemon] cycle error: %v", err)
				continue
			}
			d.logReport(report)
		}
	}
}

func (d *Daemon) logReport(r *CycleReport) {
	if r == nil {
		return
	}
	if r.ScannedDeltas > 0 || r.FlushedEvents > 0 || r.PushError != "" || r.PullError != "" {
		d.logger.Printf("[daemon] scanned=%d redactions=%d enqueued=%d flushed=%d pulled_projects=%d pulled_tasks=%d push_err=%q pull_err=%q",
			r.ScannedDeltas, r.Redactions, r.EnqueuedEvents, r.FlushedEvents, r.PulledProjects, r.PulledTasks, r.PushError, r.PullError)
	}
}

// RunOnce performs one complete scan -> redact -> compress -> enqueue -> push -> pull cycle.
func (d *Daemon) RunOnce(ctx context.Context) (*CycleReport, error) {
	now := d.nowFunc().UTC()
	report := &CycleReport{}

	gitCache := make(map[string]*gitmeta.GitInfo)
	inspectGit := func(dir string) *gitmeta.GitInfo {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return nil
		}
		clean := filepath.Clean(dir)
		if info, ok := gitCache[clean]; ok {
			return info
		}
		info, _ := gitmeta.InspectDir(clean)
		gitCache[clean] = info
		return info
	}

	hintByPath := make(map[string]syncclient.ProjectHint)
	addHint := func(localPath string, info *gitmeta.GitInfo) {
		if strings.TrimSpace(localPath) == "" {
			return
		}
		normPath := filepath.ToSlash(filepath.Clean(localPath))
		if _, exists := hintByPath[normPath]; exists {
			return
		}
		hint := syncclient.ProjectHint{
			LocalPath: normPath,
			Name:      filepath.Base(filepath.Clean(localPath)),
		}
		if info != nil {
			if info.Fingerprint != "" {
				hint.GitFingerprint = info.Fingerprint
			}
			if info.RepoName != "" {
				hint.Name = info.RepoName
			}
		}
		hintByPath[normPath] = hint
	}

	var latestActiveTime time.Time
	var activeAgent string
	var activeLocalPath string

	// 1. Scan all enabled adapters, redact BEFORE compressing/enqueuing, and persist atomically with cursors.
	for _, adapter := range d.adapters {
		ac, exists := d.cfg.Adapters[adapter.Name()]
		if exists && !ac.Enabled {
			continue
		}
		watchPaths := ac.WatchPaths
		if len(watchPaths) == 0 {
			watchPaths = adapter.DefaultWatchPaths(runtime.GOOS)
		}

		deltas, err := adapter.ScanAndParseDelta(watchPaths, d.store)
		if err != nil {
			d.logger.Printf("[daemon] adapter %s scan error: %v", adapter.Name(), err)
			continue
		}

		for _, delta := range deltas {
			report.ScannedDeltas++

			payload, redCount, err := d.buildRedactedSessionPayload(delta, inspectGit)
			if err != nil {
				d.logger.Printf("[daemon] build session payload for %s failed: %v", delta.FilePath, err)
				continue
			}
			report.Redactions += redCount

			if delta.LocalPath != "" {
				addHint(delta.LocalPath, inspectGit(delta.LocalPath))
			}
			if delta.LastActiveAt.After(latestActiveTime) {
				latestActiveTime = delta.LastActiveAt
				activeAgent = delta.AgentType
				if delta.LocalPath != "" {
					activeLocalPath = delta.LocalPath
				}
			}

			if _, err := d.store.EnqueueWithCursorAt(
				payload.EventID,
				outbox.KindSessionDelta,
				payload,
				delta.FilePath,
				delta.NewOffset,
				delta.NewLastSeq,
				now,
			); err != nil {
				d.logger.Printf("[daemon] enqueue session delta failed: %v", err)
				continue
			}
			report.EnqueuedEvents++

			// Cache locally redacted messages for offline MCP search_history.
			if err := d.store.CacheSessionDelta(payload); err != nil {
				d.logger.Printf("[daemon] cache session delta warning: %v", err)
			}
		}
	}

	// 2. Inspect configured watch_workspaces for active Git metadata and project hints.
	for _, ws := range d.cfg.WatchWorkspaces {
		wsPath := config.ExpandPath(ws)
		if wsPath == "" {
			continue
		}
		info := inspectGit(wsPath)
		addHint(wsPath, info)
		if activeLocalPath == "" {
			activeLocalPath = wsPath
		}
	}

	hints := make([]syncclient.ProjectHint, 0, len(hintByPath))
	for _, h := range hintByPath {
		hints = append(hints, h)
	}

	deviceMeta := d.buildDeviceMeta(now, activeLocalPath, activeAgent, inspectGit)

	// 3. Flush due outbox events + device heartbeat to POST /api/v1/sync/push.
	if d.client != nil && d.client.Configured() {
		if err := d.flushOutbox(ctx, now, deviceMeta, hints, report); err != nil {
			report.PushError = err.Error()
		}

		// 4. Pull latest state into local SQLite read cache.
		if err := d.pullUpdates(ctx, report); err != nil {
			report.PullError = err.Error()
		}
	}

	return report, nil
}

func (d *Daemon) buildRedactedSessionPayload(delta adapters.SessionDelta, inspectGit func(string) *gitmeta.GitInfo) (syncclient.SessionDeltaPayload, int, error) {
	redTitle, titleCount := d.redactor.Redact(delta.Title)

	msgRedactions := 0
	msgs := make([]syncclient.SessionMessagePayload, 0, len(delta.Messages))
	for _, m := range delta.Messages {
		redContent, c1 := d.redactor.Redact(m.ContentText)
		redSummary, c2 := d.redactor.Redact(m.ToolSummary)
		msgRedactions += c1 + c2

		ts := m.Timestamp
		if ts.IsZero() {
			ts = d.nowFunc().UTC()
		}
		msgs = append(msgs, syncclient.SessionMessagePayload{
			ID:          m.ID,
			Seq:         m.Seq,
			Role:        m.Role,
			ContentText: redContent,
			ToolName:    m.ToolName,
			ToolSummary: redSummary,
			IsCollapsed: m.IsCollapsed,
			Timestamp:   ts.UTC().Format(time.RFC3339),
		})
	}

	// Strictly redact raw bytes BEFORE compressing!
	var rawChunk *syncclient.RawChunkPayload
	rawRedactions := 0
	if len(delta.RawBytes) > 0 {
		redRaw, rc := d.redactor.RedactBytes(delta.RawBytes)
		rawRedactions = rc

		compressed, err := compressZstd(redRaw)
		if err != nil {
			return syncclient.SessionDeltaPayload{}, 0, fmt.Errorf("zstd compress raw chunk: %w", err)
		}
		rawChunk = &syncclient.RawChunkPayload{
			Filename:     delta.Filename,
			Offset:       delta.RawOffset,
			RawSizeBytes: len(redRaw),
			Encoding:     "zstd+base64",
			Data:         base64.StdEncoding.EncodeToString(compressed),
		}
	}

	// Avoid double-counting secrets that appeared in both raw JSONL and parsed messages.
	totalRedactions := rawRedactions
	if msgRedactions+titleCount > totalRedactions {
		totalRedactions = msgRedactions + titleCount
	}

	projectID := d.cfg.ResolveProjectBinding(delta.LocalPath)
	gitFP := ""
	if delta.LocalPath != "" {
		if info := inspectGit(delta.LocalPath); info != nil {
			gitFP = info.Fingerprint
		}
	}
	if projectID == "" && d.store != nil {
		if cached, err := d.store.FindCachedProject("", gitFP, delta.LocalPath); err == nil && cached != nil {
			projectID = cached.ID
		}
	}

	startedAt := delta.StartedAt
	if startedAt.IsZero() {
		startedAt = d.nowFunc().UTC()
	}
	lastActiveAt := delta.LastActiveAt
	if lastActiveAt.IsZero() {
		lastActiveAt = startedAt
	}

	localPathSlash := ""
	if delta.LocalPath != "" {
		localPathSlash = filepath.ToSlash(filepath.Clean(delta.LocalPath))
	}

	payload := syncclient.SessionDeltaPayload{
		EventID:               outbox.NewULID(),
		AgentType:             delta.AgentType,
		ExternalSessionID:     delta.ExternalSessionID,
		ProjectID:             projectID,
		ProjectGitFingerprint: gitFP,
		LocalPath:             localPathSlash,
		Title:                 redTitle,
		StartedAt:             startedAt.UTC().Format(time.RFC3339),
		LastActiveAt:          lastActiveAt.UTC().Format(time.RFC3339),
		RedactionCount:        totalRedactions,
		Messages:              msgs,
		RawChunk:              rawChunk,
	}
	return payload, totalRedactions, nil
}

func (d *Daemon) buildDeviceMeta(now time.Time, activeLocalPath, activeAgent string, inspectGit func(string) *gitmeta.GitInfo) *syncclient.DeviceMeta {
	hostname := d.cfg.DeviceName
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	meta := &syncclient.DeviceMeta{
		OS:          runtime.GOOS,
		Hostname:    hostname,
		ActiveAgent: activeAgent,
		SentAt:      now.UTC().Format(time.RFC3339),
	}
	if activeLocalPath != "" {
		meta.ActiveLocalPath = filepath.ToSlash(filepath.Clean(activeLocalPath))
		if info := inspectGit(activeLocalPath); info != nil {
			meta.ActiveProjectGitFingerprint = info.Fingerprint
			meta.ActiveBranch = info.Branch
			meta.ActiveCommit = info.HeadCommit
			meta.GitDirty = info.IsDirty
		}
	}
	return meta
}

func (d *Daemon) flushOutbox(ctx context.Context, now time.Time, meta *syncclient.DeviceMeta, hints []syncclient.ProjectHint, report *CycleReport) error {
	due, err := d.store.ListDueOutbox(now, 50)
	if err != nil {
		return fmt.Errorf("list due outbox: %w", err)
	}

	req := &syncclient.PushRequest{
		BatchID:      outbox.NewULID(),
		DeviceMeta:   meta,
		ProjectHints: hints,
	}

	eventIDs := make([]string, 0, len(due))
	for _, ev := range due {
		switch ev.Kind {
		case outbox.KindSessionDelta:
			var sd syncclient.SessionDeltaPayload
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &sd); err != nil {
				d.logger.Printf("[daemon] drop corrupt outbox event %s: %v", ev.ID, err)
				_ = d.store.DeleteOutbox([]string{ev.ID})
				continue
			}
			req.SessionDeltas = append(req.SessionDeltas, sd)
			eventIDs = append(eventIDs, ev.ID)

		case outbox.KindTaskMutation:
			var tm syncclient.TaskMutation
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &tm); err != nil {
				d.logger.Printf("[daemon] drop corrupt outbox event %s: %v", ev.ID, err)
				_ = d.store.DeleteOutbox([]string{ev.ID})
				continue
			}
			req.TaskMutations = append(req.TaskMutations, tm)
			eventIDs = append(eventIDs, ev.ID)

		case outbox.KindHandoff:
			var ho syncclient.HandoffPayload
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &ho); err != nil {
				d.logger.Printf("[daemon] drop corrupt outbox event %s: %v", ev.ID, err)
				_ = d.store.DeleteOutbox([]string{ev.ID})
				continue
			}
			req.Handoffs = append(req.Handoffs, ho)
			eventIDs = append(eventIDs, ev.ID)

		case outbox.KindProjectHint:
			var ph syncclient.ProjectHint
			if err := json.Unmarshal([]byte(ev.PayloadJSON), &ph); err == nil {
				req.ProjectHints = append(req.ProjectHints, ph)
				eventIDs = append(eventIDs, ev.ID)
			}
		}
	}

	resp, err := d.client.Push(ctx, req)
	if err != nil {
		if len(eventIDs) > 0 {
			_ = d.store.MarkOutboxFailure(eventIDs, err.Error(), now)
		}
		return err
	}

	if len(eventIDs) > 0 {
		if delErr := d.store.DeleteOutbox(eventIDs); delErr != nil {
			return fmt.Errorf("delete flushed outbox events: %w", delErr)
		}
		report.FlushedEvents = len(eventIDs)
	}

	_ = d.store.SetKV("last_sync_at", now.UTC().Format(time.RFC3339))
	if resp.DeviceID != "" {
		_ = d.store.SetKV("device_id", resp.DeviceID)
	}
	for fp, pid := range resp.ResolvedProjects {
		if fp != "" && pid != "" {
			_ = d.store.UpsertCachedProject(syncclient.Project{
				ID:             pid,
				GitFingerprint: fp,
				UpdatedAt:      resp.ServerTime,
			})
		}
	}
	return nil
}

func (d *Daemon) pullUpdates(ctx context.Context, report *CycleReport) error {
	since, _ := d.store.GetKV("last_pull_at")
	resp, err := d.client.Pull(ctx, since)
	if err != nil {
		return err
	}
	if err := d.store.ApplyPull(resp); err != nil {
		return err
	}
	report.PulledProjects = len(resp.Projects)
	report.PulledTasks = len(resp.Tasks)
	return nil
}

func compressZstd(data []byte) ([]byte, error) {
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		return nil, err
	}
	defer enc.Close()
	return enc.EncodeAll(data, make([]byte, 0, len(data))), nil
}
