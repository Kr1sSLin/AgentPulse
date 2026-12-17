package kb

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentpulse/server/internal/model"
)

const (
	defaultMarkdownMaxRunes = 1000
	defaultWindowTarget     = 760
	defaultWindowMax        = 920
	defaultWindowOverlap    = 120 // ~15% overlap
	defaultSessionMaxRunes  = 920
	defaultSessionSplitAt   = 520
	maxToolInlineRunes      = 320
)

// DraftChunk represents an unpersisted text chunk ready for FTS5/embedding indexing.
type DraftChunk struct {
	ChunkIndex  int
	HeadingPath string
	ContentText string
	SourceMeta  map[string]string
}

// ChunkMarkdown splits Markdown content semantically along H1–H3 headings while preserving
// the ancestor heading hierarchy in HeadingPath (e.g. "架构设计 > 检索引擎 > RRF 融合").
// Code fences (``` / ~~~) are tracked so '#' comments inside code blocks are never misparsed as headings.
// Any section exceeding maxRunes is subdivided internally with a paragraph sliding window.
func ChunkMarkdown(md string, maxRunes int) []DraftChunk {
	if maxRunes <= 0 {
		maxRunes = defaultMarkdownMaxRunes
	}
	md = normalizeNewlines(strings.TrimSpace(md))
	if md == "" {
		return nil
	}

	type mdSection struct {
		headingPath string
		lines       []string
	}

	var sections []mdSection
	var h1, h2, h3 string
	currentPath := func() string {
		var parts []string
		if h1 != "" {
			parts = append(parts, h1)
		}
		if h2 != "" {
			parts = append(parts, h2)
		}
		if h3 != "" {
			parts = append(parts, h3)
		}
		return strings.Join(parts, " > ")
	}

	var cur *mdSection
	flushSection := func() {
		if cur == nil {
			return
		}
		body := strings.TrimSpace(strings.Join(cur.lines, "\n"))
		if body != "" || cur.headingPath != "" {
			if body != "" {
				sections = append(sections, mdSection{
					headingPath: cur.headingPath,
					lines:       []string{body},
				})
			}
		}
		cur = nil
	}

	inFence := false
	var fenceChar byte
	fenceLen := 0

	lines := strings.Split(md, "\n")
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)

		// Track fenced code blocks (``` or ~~~).
		if fc, fl := parseFenceLine(trimmed); fl >= 3 {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
			} else if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(trimmed[fl:]) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
			if cur == nil {
				cur = &mdSection{headingPath: currentPath()}
			}
			cur.lines = append(cur.lines, rawLine)
			continue
		}

		if !inFence {
			if level, title := parseATXHeading(rawLine); level >= 1 && level <= 3 {
				flushSection()
				switch level {
				case 1:
					h1 = title
					h2 = ""
					h3 = ""
				case 2:
					h2 = title
					h3 = ""
				case 3:
					h3 = title
				}
				cur = &mdSection{headingPath: currentPath()}
				continue
			}
		}

		if cur == nil {
			cur = &mdSection{headingPath: currentPath()}
		}
		cur.lines = append(cur.lines, rawLine)
	}
	flushSection()

	// If document only contained headings with no body text, still preserve a single chunk.
	if len(sections) == 0 {
		return []DraftChunk{{
			ChunkIndex:  0,
			HeadingPath: currentPath(),
			ContentText: md,
		}}
	}

	var chunks []DraftChunk
	for _, sec := range sections {
		body := strings.TrimSpace(strings.Join(sec.lines, "\n"))
		if body == "" {
			continue
		}
		if len([]rune(body)) <= maxRunes {
			chunks = append(chunks, DraftChunk{
				ChunkIndex:  len(chunks),
				HeadingPath: sec.headingPath,
				ContentText: body,
			})
			continue
		}
		subTarget := maxRunes - 150
		if subTarget < 400 {
			subTarget = maxRunes * 4 / 5
		}
		overlap := subTarget * 15 / 100
		if overlap < 60 {
			overlap = 60
		}
		subChunks := ChunkSlidingWindow(body, subTarget, overlap)
		for _, sc := range subChunks {
			chunks = append(chunks, DraftChunk{
				ChunkIndex:  len(chunks),
				HeadingPath: sec.headingPath,
				ContentText: sc.ContentText,
			})
		}
	}

	return chunks
}

// ChunkSlidingWindow splits plain text / PDF content along paragraph boundaries using a
// sliding window of targetRunes (~600-900 chars) with ~15% overlap between consecutive chunks.
func ChunkSlidingWindow(text string, targetRunes, overlapRunes int) []DraftChunk {
	if targetRunes <= 0 {
		targetRunes = defaultWindowTarget
	}
	if overlapRunes < 0 {
		overlapRunes = 0
	}
	if overlapRunes == 0 {
		overlapRunes = targetRunes * 15 / 100
		if overlapRunes < 60 {
			overlapRunes = defaultWindowOverlap
		}
	}
	if overlapRunes >= targetRunes/2 {
		overlapRunes = targetRunes / 4
	}
	hardMax := targetRunes + targetRunes/5
	if hardMax < targetRunes+100 {
		hardMax = targetRunes + 100
	}

	text = normalizeNewlines(strings.TrimSpace(text))
	if text == "" {
		return nil
	}

	if len([]rune(text)) <= hardMax {
		return []DraftChunk{{
			ChunkIndex:  0,
			ContentText: text,
		}}
	}

	rawParas := splitParagraphs(text)
	// Break any oversized single paragraph along sentence/rune boundaries.
	var units []string
	for _, p := range rawParas {
		if len([]rune(p)) <= hardMax {
			units = append(units, p)
			continue
		}
		units = append(units, splitOversizedParagraph(p, targetRunes, overlapRunes)...)
	}

	var chunks []DraftChunk
	var buf []string
	bufRunes := 0

	emit := func() {
		if len(buf) == 0 {
			return
		}
		content := strings.TrimSpace(strings.Join(buf, "\n\n"))
		if content == "" {
			return
		}
		chunks = append(chunks, DraftChunk{
			ChunkIndex:  len(chunks),
			ContentText: content,
		})
	}

	for _, u := range units {
		uRunes := len([]rune(u))
		if uRunes == 0 {
			continue
		}
		if bufRunes > 0 && bufRunes+uRunes+2 > targetRunes {
			emit()
			// Carry trailing overlap from the emitted window into the next window.
			tail := tailOverlapText(buf, overlapRunes)
			buf = nil
			bufRunes = 0
			if tail != "" && tail != u {
				buf = append(buf, tail)
				bufRunes = len([]rune(tail))
			}
		}
		buf = append(buf, u)
		bufRunes += uRunes + 2
	}
	emit()

	return chunks
}

// ChunkSessionMessages converts backed-up agent session messages into RAG-ready sliding windows
// capturing "user prompt - key assistant response - concise tool/file summary".
// Collapsed or verbose raw tool command logs are automatically condensed to avoid terminal noise.
func ChunkSessionMessages(sess *model.AgentSession, msgs []model.SessionMessage) []DraftChunk {
	if sess == nil || len(msgs) == 0 {
		return nil
	}

	sessTitle := strings.TrimSpace(sess.Title)
	if sessTitle == "" {
		sessTitle = sess.ExternalSessionID
	}
	if sessTitle == "" {
		sessTitle = sess.ID
	}

	type turnItem struct {
		seq    int
		role   string
		text   string
		runes  int
		isUser bool
	}

	var items []turnItem
	for _, m := range msgs {
		formatted := formatSessionMessageForRAG(m)
		if formatted == "" {
			continue
		}
		// If a single user/assistant message is very long, split it into safe segments while preserving seq.
		rLen := len([]rune(formatted))
		if rLen > defaultSessionMaxRunes {
			prefix := roleLabel(m.Role) + ": "
			body := strings.TrimPrefix(formatted, prefix)
			parts := ChunkSlidingWindow(body, defaultSessionMaxRunes-len([]rune(prefix))-20, 100)
			for _, part := range parts {
				seg := prefix + part.ContentText
				items = append(items, turnItem{
					seq:    m.Seq,
					role:   m.Role,
					text:   seg,
					runes:  len([]rune(seg)),
					isUser: m.Role == model.MessageRoleUser,
				})
			}
			continue
		}
		items = append(items, turnItem{
			seq:    m.Seq,
			role:   m.Role,
			text:   formatted,
			runes:  rLen,
			isUser: m.Role == model.MessageRoleUser,
		})
	}

	if len(items) == 0 {
		return nil
	}

	var chunks []DraftChunk
	var window []turnItem
	windowRunes := 0

	flushWindow := func() {
		if len(window) == 0 {
			return
		}
		var sb strings.Builder
		firstSeq := window[0].seq
		keySeq := firstSeq
		hasUserSeq := false
		lastSeq := window[len(window)-1].seq

		for i, it := range window {
			if i > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString(it.text)
			if it.isUser && !hasUserSeq {
				keySeq = it.seq
				hasUserSeq = true
			}
		}

		turnRange := fmt.Sprintf("Turn #%d", firstSeq)
		if lastSeq != firstSeq {
			turnRange = fmt.Sprintf("Turn #%d–#%d", firstSeq, lastSeq)
		}
		heading := fmt.Sprintf("%s (%s) · %s", sessTitle, sess.AgentType, turnRange)

		meta := map[string]string{
			"device_id":           sess.DeviceID,
			"agent_type":          sess.AgentType,
			"title":               sessTitle,
			"message_seq":         strconv.Itoa(keySeq),
			"start_seq":           strconv.Itoa(firstSeq),
			"end_seq":             strconv.Itoa(lastSeq),
			"external_session_id": sess.ExternalSessionID,
		}
		if sess.LocalPath != "" {
			meta["local_path"] = sess.LocalPath
		}

		chunks = append(chunks, DraftChunk{
			ChunkIndex:  len(chunks),
			HeadingPath: heading,
			ContentText: strings.TrimSpace(sb.String()),
			SourceMeta:  meta,
		})
	}

	for _, it := range items {
		// Prefer splitting right before a new user turn once current window is already substantial.
		shouldSplit := false
		if windowRunes > 0 && windowRunes+it.runes+2 > defaultSessionMaxRunes {
			shouldSplit = true
		} else if it.isUser && windowRunes >= defaultSessionSplitAt {
			shouldSplit = true
		}

		if shouldSplit {
			flushWindow()
			// Keep small trailing context (last non-user item if compact) only when splitting mid-turn,
			// not when cleanly starting a brand-new user question.
			if !it.isUser && len(window) > 0 {
				last := window[len(window)-1]
				if last.runes <= 240 && last.seq != it.seq {
					window = []turnItem{last}
					windowRunes = last.runes
				} else {
					window = nil
					windowRunes = 0
				}
			} else {
				window = nil
				windowRunes = 0
			}
		}

		window = append(window, it)
		windowRunes += it.runes + 2
	}
	flushWindow()

	return chunks
}

func formatSessionMessageForRAG(m model.SessionMessage) string {
	content := strings.TrimSpace(normalizeNewlines(m.ContentText))
	toolName := strings.TrimSpace(m.ToolName)
	toolSummary := strings.TrimSpace(m.ToolSummary)

	if m.Role == model.MessageRoleTool {
		// Automatically condense collapsed or verbose command logs to avoid flooding RAG vectors with noise.
		if m.IsCollapsed || len([]rune(content)) > maxToolInlineRunes {
			if toolName != "" && toolSummary != "" {
				return fmt.Sprintf("[Tool: %s] %s", toolName, toolSummary)
			}
			if toolSummary != "" {
				return fmt.Sprintf("[Tool] %s", toolSummary)
			}
			if toolName != "" {
				preview := truncateRunes(collapseWhitespace(content), 160)
				if preview != "" {
					return fmt.Sprintf("[Tool: %s] %s", toolName, preview)
				}
				return fmt.Sprintf("[Tool: %s]", toolName)
			}
			return ""
		}
		if toolName != "" && toolSummary != "" && content != "" && content != toolSummary {
			return fmt.Sprintf("[Tool: %s] %s — %s", toolName, toolSummary, content)
		}
		if toolName != "" && toolSummary != "" {
			return fmt.Sprintf("[Tool: %s] %s", toolName, toolSummary)
		}
		if toolName != "" && content != "" {
			return fmt.Sprintf("[Tool: %s] %s", toolName, content)
		}
		if toolSummary != "" {
			return fmt.Sprintf("[Tool] %s", toolSummary)
		}
		if content != "" {
			return fmt.Sprintf("[Tool] %s", content)
		}
		return ""
	}

	// Non-tool roles (user / assistant / system)
	if content == "" && toolName == "" && toolSummary == "" {
		return ""
	}
	var parts []string
	if content != "" {
		parts = append(parts, content)
	}
	if toolName != "" || toolSummary != "" {
		if toolName != "" && toolSummary != "" {
			parts = append(parts, fmt.Sprintf("[Tool: %s] %s", toolName, toolSummary))
		} else if toolName != "" {
			parts = append(parts, fmt.Sprintf("[Tool: %s]", toolName))
		} else {
			parts = append(parts, fmt.Sprintf("[Tool] %s", toolSummary))
		}
	}
	return roleLabel(m.Role) + ": " + strings.Join(parts, "\n")
}

func roleLabel(role string) string {
	switch role {
	case model.MessageRoleUser:
		return "User"
	case model.MessageRoleAssistant:
		return "Assistant"
	case model.MessageRoleTool:
		return "Tool"
	case model.MessageRoleSystem:
		return "System"
	default:
		if role == "" {
			return "Message"
		}
		return strings.ToUpper(role[:1]) + role[1:]
	}
}

// BuildPromoteTemplate generates a structured Markdown document from a handoff snapshot
// and/or session transcript when LLM distillation is disabled and content_md is omitted.
func BuildPromoteTemplate(title string, handoff *model.HandoffSnapshot, sess *model.AgentSession, msgs []model.SessionMessage) string {
	var sb strings.Builder
	if strings.TrimSpace(title) != "" {
		sb.WriteString("# ")
		sb.WriteString(strings.TrimSpace(title))
		sb.WriteString("\n\n")
	}

	sb.WriteString("## 问题背景\n\n")
	if handoff != nil {
		sb.WriteString(strings.TrimSpace(handoff.Summary))
		sb.WriteString("\n\n")
		var meta []string
		if handoff.AgentType != "" {
			meta = append(meta, fmt.Sprintf("- **Agent**: `%s`", handoff.AgentType))
		}
		if handoff.GitBranch != "" {
			branchInfo := handoff.GitBranch
			if handoff.GitCommit != "" {
				branchInfo += " (" + handoff.GitCommit + ")"
			}
			meta = append(meta, fmt.Sprintf("- **Git**: `%s`", branchInfo))
		}
		if handoff.Source != "" {
			meta = append(meta, fmt.Sprintf("- **来源**: `%s`", handoff.Source))
		}
		if len(meta) > 0 {
			sb.WriteString(strings.Join(meta, "\n"))
			sb.WriteString("\n\n")
		}
	} else if sess != nil {
		desc := strings.TrimSpace(sess.Title)
		if desc == "" {
			desc = sess.ExternalSessionID
		}
		sb.WriteString(fmt.Sprintf("整理自 Agent 会话 **%s** (`%s`)。\n\n", desc, sess.AgentType))
		if sess.LocalPath != "" {
			sb.WriteString(fmt.Sprintf("- **工作目录**: `%s`\n", sess.LocalPath))
		}
		sb.WriteString(fmt.Sprintf("- **消息轮次**: %d\n\n", sess.MessageCount))
	}

	if handoff != nil {
		if len(handoff.CompletedItems) > 0 {
			sb.WriteString("## 解决方案与已完成项\n\n")
			for _, item := range handoff.CompletedItems {
				if t := strings.TrimSpace(item); t != "" {
					sb.WriteString("- " + t + "\n")
				}
			}
			sb.WriteString("\n")
		}
		if len(handoff.Blockers) > 0 {
			sb.WriteString("## 根因与阻塞项\n\n")
			for _, item := range handoff.Blockers {
				if t := strings.TrimSpace(item); t != "" {
					sb.WriteString("- " + t + "\n")
				}
			}
			sb.WriteString("\n")
		}
		if len(handoff.NextSteps) > 0 {
			sb.WriteString("## 后续计划\n\n")
			for _, item := range handoff.NextSteps {
				if t := strings.TrimSpace(item); t != "" {
					sb.WriteString("- " + t + "\n")
				}
			}
			sb.WriteString("\n")
		}
		if len(handoff.TouchedFiles) > 0 {
			sb.WriteString("## 关键代码或变更文件\n\n")
			for _, f := range handoff.TouchedFiles {
				if t := strings.TrimSpace(f); t != "" {
					sb.WriteString("- `" + t + "`\n")
				}
			}
			sb.WriteString("\n")
		}
	}

	if len(msgs) > 0 {
		sb.WriteString("## 关键对话摘录\n\n")
		written := 0
		for _, m := range msgs {
			formatted := formatSessionMessageForRAG(m)
			if formatted == "" {
				continue
			}
			if written >= 30 {
				sb.WriteString("\n*（更多历史轮次已省略，请通过原会话查看完整记录）*\n")
				break
			}
			sb.WriteString(fmt.Sprintf("### Turn #%d (%s)\n\n%s\n\n", m.Seq, roleLabel(m.Role), strings.TrimPrefix(formatted, roleLabel(m.Role)+": ")))
			written++
		}
	}

	return strings.TrimSpace(sb.String())
}

// BuildDistillSourceText assembles a clean, noise-reduced source transcript for LLM distillation.
func BuildDistillSourceText(handoff *model.HandoffSnapshot, sess *model.AgentSession, msgs []model.SessionMessage, draftMD string) string {
	var sb strings.Builder
	if handoff != nil {
		sb.WriteString("=== Handoff Snapshot ===\n")
		sb.WriteString("Summary: " + handoff.Summary + "\n")
		if handoff.AgentType != "" {
			sb.WriteString("Agent: " + handoff.AgentType + "\n")
		}
		if handoff.GitBranch != "" {
			sb.WriteString("Git Branch: " + handoff.GitBranch + " " + handoff.GitCommit + "\n")
		}
		if len(handoff.CompletedItems) > 0 {
			sb.WriteString("Completed:\n- " + strings.Join(handoff.CompletedItems, "\n- ") + "\n")
		}
		if len(handoff.Blockers) > 0 {
			sb.WriteString("Blockers:\n- " + strings.Join(handoff.Blockers, "\n- ") + "\n")
		}
		if len(handoff.NextSteps) > 0 {
			sb.WriteString("Next Steps:\n- " + strings.Join(handoff.NextSteps, "\n- ") + "\n")
		}
		if len(handoff.TouchedFiles) > 0 {
			sb.WriteString("Touched Files: " + strings.Join(handoff.TouchedFiles, ", ") + "\n")
		}
		sb.WriteString("\n")
	}

	if sess != nil {
		sb.WriteString("=== Agent Session ===\n")
		sb.WriteString(fmt.Sprintf("Title: %s\nAgent: %s\nPath: %s\n\n", sess.Title, sess.AgentType, sess.LocalPath))
	}

	if len(msgs) > 0 {
		sb.WriteString("=== Conversation Excerpt ===\n")
		budget := 10000
		for _, m := range msgs {
			formatted := formatSessionMessageForRAG(m)
			if formatted == "" {
				continue
			}
			line := fmt.Sprintf("[Turn #%d] %s\n\n", m.Seq, formatted)
			if len([]rune(line)) > budget {
				sb.WriteString(truncateRunes(line, budget))
				break
			}
			sb.WriteString(line)
			budget -= len([]rune(line))
		}
	}

	if strings.TrimSpace(draftMD) != "" {
		sb.WriteString("\n=== User Notes ===\n")
		sb.WriteString(strings.TrimSpace(draftMD))
		sb.WriteString("\n")
	}

	return strings.TrimSpace(sb.String())
}

// ==================== Internal Helpers ====================

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func parseFenceLine(trimmed string) (byte, int) {
	if len(trimmed) < 3 {
		return 0, 0
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	count := 0
	for count < len(trimmed) && trimmed[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0
	}
	return ch, count
}

func parseATXHeading(line string) (int, string) {
	// Allow up to 3 leading spaces per CommonMark
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	rest := line[i:]
	if !strings.HasPrefix(rest, "#") {
		return 0, ""
	}
	level := 0
	for level < len(rest) && rest[level] == '#' {
		level++
	}
	if level < 1 || level > 6 {
		return 0, ""
	}
	if level < len(rest) && rest[level] != ' ' && rest[level] != '\t' {
		return 0, ""
	}
	title := strings.TrimSpace(rest[level:])
	// Trim optional closing hashes (e.g. "## Title ##")
	title = strings.TrimRight(title, " \t")
	if strings.HasSuffix(title, "#") {
		trimmedHashes := strings.TrimRight(title, "#")
		if trimmedHashes == "" || strings.HasSuffix(trimmedHashes, " ") || strings.HasSuffix(trimmedHashes, "\t") {
			title = strings.TrimSpace(trimmedHashes)
		}
	}
	if title == "" {
		return 0, ""
	}
	return level, title
}

func splitParagraphs(text string) []string {
	lines := strings.Split(text, "\n")
	var paras []string
	var cur []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				paras = append(paras, strings.TrimSpace(strings.Join(cur, "\n")))
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		paras = append(paras, strings.TrimSpace(strings.Join(cur, "\n")))
	}
	return paras
}

func splitOversizedParagraph(p string, targetRunes, overlapRunes int) []string {
	runes := []rune(p)
	n := len(runes)
	if n <= targetRunes {
		return []string{p}
	}
	step := targetRunes - overlapRunes
	if step <= 0 {
		step = targetRunes / 2
	}
	if step < 1 {
		step = 1
	}

	var out []string
	start := 0
	for start < n {
		end := start + targetRunes
		if end >= n {
			seg := strings.TrimSpace(string(runes[start:n]))
			if seg != "" {
				out = append(out, seg)
			}
			break
		}
		// Try to snap cut position to a sentence or whitespace boundary near end.
		cut := findNiceBreak(runes, start+targetRunes/2, end)
		seg := strings.TrimSpace(string(runes[start:cut]))
		if seg != "" {
			out = append(out, seg)
		}
		nextStart := cut - overlapRunes
		if nextStart <= start {
			nextStart = start + step
		}
		start = nextStart
	}
	return out
}

func findNiceBreak(runes []rune, minPos, maxPos int) int {
	if maxPos > len(runes) {
		maxPos = len(runes)
	}
	// Prefer sentence punctuation (Chinese/English) or newline.
	for i := maxPos; i > minPos; i-- {
		r := runes[i-1]
		if r == '\n' || r == '。' || r == '！' || r == '？' || r == ';' || r == '；' {
			return i
		}
		if (r == '.' || r == '!' || r == '?') && (i == len(runes) || unicode.IsSpace(runes[i])) {
			return i
		}
	}
	// Fallback to space boundary.
	for i := maxPos; i > minPos; i-- {
		if unicode.IsSpace(runes[i-1]) {
			return i
		}
	}
	return maxPos
}

func tailOverlapText(paras []string, overlapRunes int) string {
	if overlapRunes <= 0 || len(paras) == 0 {
		return ""
	}
	joined := strings.TrimSpace(strings.Join(paras, "\n\n"))
	runes := []rune(joined)
	if len(runes) <= overlapRunes {
		return joined
	}
	start := len(runes) - overlapRunes
	// Advance to next word/line boundary if reasonable so we don't chop mid-ASCII word.
	limit := start + 24
	if limit > len(runes) {
		limit = len(runes)
	}
	for i := start; i < limit; i++ {
		if unicode.IsSpace(runes[i]) {
			start = i + 1
			break
		}
	}
	if start >= len(runes) {
		return ""
	}
	return strings.TrimSpace(string(runes[start:]))
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "..."
}
