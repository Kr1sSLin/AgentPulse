package kb

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/agentpulse/server/internal/contracts"
	"github.com/agentpulse/server/internal/store"
)

const (
	maxWebClipBytes   = 5 * 1024 * 1024 // 5 MiB
	maxPDFStreamBytes = 16 * 1024 * 1024
	webClipTimeout    = 15 * time.Second
)

// ==================== Safe KB Blob Storage Helpers ====================

// SanitizeKBFilename normalizes a filename to be safe on Windows and Linux without path traversal.
func SanitizeKBFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	base := filepath.Base(name)
	if base == "" || base == "." || base == "/" || base == ".." {
		return "document.bin"
	}
	var sb strings.Builder
	for _, r := range base {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			sb.WriteRune(r)
		case r == '.' || r == '-' || r == '_':
			sb.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			sb.WriteRune(r)
		default:
			sb.WriteByte('_')
		}
	}
	out := strings.Trim(sb.String(), "._ ")
	if out == "" || strings.Contains(out, "..") {
		return "document.bin"
	}
	if len(out) > 160 {
		ext := filepath.Ext(out)
		stem := strings.TrimSuffix(out, ext)
		runes := []rune(stem)
		if len(runes) > 120 {
			stem = string(runes[:120])
		}
		out = stem + ext
	}
	return out
}

// WriteKBBlobAtomic writes raw file bytes atomically to <dataDir>/blobs/kb/<docID>/<sanitized>.
func WriteKBBlobAtomic(dataDir, docID, filename string, data []byte) (string, error) {
	safeName := SanitizeKBFilename(filename)
	docDir := filepath.Join(dataDir, "blobs", "kb", docID)
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		return "", fmt.Errorf("create kb blob dir: %w", err)
	}
	fullPath := filepath.Join(docDir, safeName)
	tmpPath := fullPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return "", fmt.Errorf("write temp kb blob: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("commit kb blob: %w", err)
	}
	return filepath.ToSlash(filepath.Join("blobs", "kb", docID, safeName)), nil
}

// RemoveKBBlob removes the persisted raw file and doc directory under <dataDir>/blobs/kb/<docID>.
func RemoveKBBlob(dataDir, docID, relPath string) {
	if dataDir == "" {
		return
	}
	kbRoot := filepath.Clean(filepath.Join(dataDir, "blobs", "kb"))
	if relPath != "" {
		candidate := filepath.Clean(filepath.Join(dataDir, filepath.FromSlash(relPath)))
		if strings.HasPrefix(candidate, kbRoot+string(filepath.Separator)) {
			_ = os.Remove(candidate)
		}
	}
	if docID != "" && !strings.ContainsAny(docID, "/\\.") {
		docDir := filepath.Clean(filepath.Join(kbRoot, docID))
		if strings.HasPrefix(docDir, kbRoot+string(filepath.Separator)) {
			_ = os.RemoveAll(docDir)
		}
	}
}

// ==================== Web URL Fetching ====================

// ValidateWebClipURL validates that rawURL is an http or https URL with a non-empty host.
func ValidateWebClipURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("%w: url is required", store.ErrInvalidArgument)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid url: %v", store.ErrInvalidArgument, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: url scheme must be http or https", store.ErrInvalidArgument)
	}
	if strings.TrimSpace(u.Host) == "" {
		return nil, fmt.Errorf("%w: url host is required", store.ErrInvalidArgument)
	}
	return u, nil
}

// FetchWebPage downloads an HTTP/HTTPS page enforcing a 15s timeout and 5MB body cap.
func FetchWebPage(ctx context.Context, client *http.Client, rawURL string) ([]byte, string, error) {
	u, err := ValidateWebClipURL(rawURL)
	if err != nil {
		return nil, "", err
	}
	if client == nil {
		client = &http.Client{Timeout: webClipTimeout}
	}
	reqCtx, cancel := context.WithTimeout(ctx, webClipTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("%w: build url request: %v", store.ErrInvalidArgument, err)
	}
	req.Header.Set("User-Agent", "AgentPulse-WebClipper/1.0 (+https://agentpulse.local)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: fetch url failed: %v", contracts.ErrUpstreamLLM, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("%w: fetch url returned HTTP %d", contracts.ErrUpstreamLLM, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebClipBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("%w: read url body: %v", contracts.ErrUpstreamLLM, err)
	}
	if len(body) > maxWebClipBytes {
		return nil, "", fmt.Errorf("%w: web page exceeds 5MB size limit", store.ErrInvalidArgument)
	}
	finalURL := u.String()
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return body, finalURL, nil
}

// ==================== Pure-Go PDF Text Extractor ====================

// ExtractPDFText extracts human-readable text from a PDF file using only Go standard library
// packages (supporting /FlateDecode zlib/deflate streams, BT..ET text blocks, Tj/TJ/'/" operators,
// octal escapes, UTF-16BE BOM hex strings, optional ToUnicode CMaps, and readable fallback).
func ExtractPDFText(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: empty pdf file", store.ErrInvalidArgument)
	}
	headerWindow := data
	if len(headerWindow) > 1024 {
		headerWindow = headerWindow[:1024]
	}
	if !bytes.Contains(headerWindow, []byte("%PDF")) {
		return "", fmt.Errorf("%w: invalid pdf header", store.ErrInvalidArgument)
	}

	streams := extractPDFStreams(data)
	cmap := make(map[string]string)

	// First pass: collect any ToUnicode CMap mappings from decompressed streams.
	for _, st := range streams {
		if bytes.Contains(st.content, []byte("beginbfchar")) || bytes.Contains(st.content, []byte("beginbfrange")) {
			parseToUnicodeCMap(st.content, cmap)
		}
	}

	// Second pass: parse BT..ET text operators from each content stream.
	var blocks []string
	for _, st := range streams {
		if st.isImage {
			continue
		}
		if bytes.Contains(st.content, []byte("beginbfchar")) && !bytes.Contains(st.content, []byte("BT")) {
			continue
		}
		if txt := parsePDFContentStream(st.content, cmap); txt != "" {
			blocks = append(blocks, txt)
		}
	}

	// Fallback 1: check uncompressed top-level data directly in case BT..ET wasn't inside a stream.
	if len(blocks) == 0 {
		if txt := parsePDFContentStream(data, cmap); txt != "" {
			blocks = append(blocks, txt)
		}
	}

	// Fallback 2: extract readable printable runs from decompressed streams if no Tj/TJ found.
	if len(blocks) == 0 {
		for _, st := range streams {
			if st.isImage || len(st.content) == 0 {
				continue
			}
			if txt := extractReadableFallback(st.content); txt != "" {
				blocks = append(blocks, txt)
			}
		}
	}

	result := cleanExtractedPDFText(strings.Join(blocks, "\n\n"))
	return result, nil
}

type pdfStream struct {
	dict    string
	content []byte
	isImage bool
}

func extractPDFStreams(data []byte) []pdfStream {
	var out []pdfStream
	pos := 0
	n := len(data)

	for pos < n {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		sPos := pos + idx
		// Ensure "stream" is a standalone keyword (not "endstream" or part of a name).
		if sPos > 0 && isPDFNameOrWordByte(data[sPos-1]) {
			pos = sPos + 6
			continue
		}
		after := sPos + 6
		// Per PDF spec, "stream" must be followed by \r\n or \n (allow optional spaces before EOL).
		for after < n && data[after] == ' ' {
			after++
		}
		if after >= n {
			break
		}
		if data[after] == '\r' && after+1 < n && data[after+1] == '\n' {
			after += 2
		} else if data[after] == '\n' {
			after++
		} else if data[after] == '\r' {
			after++
		} else {
			pos = sPos + 6
			continue
		}

		endIdx := bytes.Index(data[after:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		rawStream := data[after : after+endIdx]
		// Trim optional EOL immediately preceding endstream.
		if bytes.HasSuffix(rawStream, []byte("\r\n")) {
			rawStream = rawStream[:len(rawStream)-2]
		} else if bytes.HasSuffix(rawStream, []byte("\n")) || bytes.HasSuffix(rawStream, []byte("\r")) {
			rawStream = rawStream[:len(rawStream)-1]
		}

		dictBytes := findPrecedingPDFDict(data, sPos)
		dictStr := string(dictBytes)
		isImg := strings.Contains(dictStr, "/Subtype /Image") || strings.Contains(dictStr, "/Subtype/Image")

		decoded := decodePDFStream(rawStream, dictStr)
		if len(decoded) > 0 {
			out = append(out, pdfStream{
				dict:    dictStr,
				content: decoded,
				isImage: isImg,
			})
		}

		pos = after + endIdx + len("endstream")
	}
	return out
}

func findPrecedingPDFDict(data []byte, streamPos int) []byte {
	start := streamPos - 2048
	if start < 0 {
		start = 0
	}
	window := data[start:streamPos]
	endDict := bytes.LastIndex(window, []byte(">>"))
	if endDict < 0 {
		return nil
	}
	depth := 0
	for i := endDict; i >= 1; i-- {
		if window[i] == '>' && window[i-1] == '>' {
			depth++
			i--
			continue
		}
		if window[i] == '<' && window[i-1] == '<' {
			depth--
			if depth == 0 {
				return window[i-1 : endDict+2]
			}
			i--
		}
	}
	return window[:endDict+2]
}

func pdfDictHasName(dict, name string) bool {
	if name == "" {
		return false
	}
	pos := 0
	for {
		idx := strings.Index(dict[pos:], name)
		if idx < 0 {
			return false
		}
		end := pos + idx + len(name)
		if end >= len(dict) || !isPDFNameOrWordByte(dict[end]) {
			return true
		}
		pos = pos + idx + len(name)
	}
}

func decodePDFStream(raw []byte, dict string) []byte {
	cur := raw
	if pdfDictHasName(dict, "/ASCIIHexDecode") || pdfDictHasName(dict, "/AHx") {
		if dec, ok := decodeASCIIHex(cur); ok {
			cur = dec
		}
	}
	if pdfDictHasName(dict, "/FlateDecode") || pdfDictHasName(dict, "/Fl") {
		if dec, err := inflateZlibOrRaw(cur); err == nil {
			return dec
		}
		// Some PDFs have leading whitespace/newlines before zlib header; retry trimmed.
		if trimmed := bytes.TrimSpace(cur); len(trimmed) < len(cur) {
			if dec, err := inflateZlibOrRaw(trimmed); err == nil {
				return dec
			}
		}
		return nil
	}
	// Skip unsupported binary image compression filters like DCTDecode (JPEG) or JPXDecode.
	if pdfDictHasName(dict, "/DCTDecode") || pdfDictHasName(dict, "/JPXDecode") || pdfDictHasName(dict, "/JBIG2Decode") {
		return nil
	}
	return cur
}

func inflateZlibOrRaw(data []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err == nil {
		out, readErr := io.ReadAll(io.LimitReader(zr, maxPDFStreamBytes))
		_ = zr.Close()
		if readErr == nil || len(out) > 0 {
			return out, nil
		}
	}
	fr := flate.NewReader(bytes.NewReader(data))
	out, readErr := io.ReadAll(io.LimitReader(fr, maxPDFStreamBytes))
	_ = fr.Close()
	if readErr != nil && len(out) == 0 {
		return nil, readErr
	}
	return out, nil
}

func decodeASCIIHex(data []byte) ([]byte, bool) {
	var cleaned []byte
	for _, b := range data {
		if b == '>' {
			break
		}
		if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') {
			cleaned = append(cleaned, b)
		}
	}
	if len(cleaned) == 0 {
		return nil, false
	}
	if len(cleaned)%2 == 1 {
		cleaned = append(cleaned, '0')
	}
	out := make([]byte, len(cleaned)/2)
	if _, err := hex.Decode(out, cleaned); err != nil {
		return nil, false
	}
	return out, true
}

func parseToUnicodeCMap(content []byte, cmap map[string]string) {
	s := string(content)
	// Parse beginbfchar ... endbfchar
	for idx := strings.Index(s, "beginbfchar"); idx >= 0; {
		rest := s[idx+len("beginbfchar"):]
		end := strings.Index(rest, "endbfchar")
		if end < 0 {
			break
		}
		section := rest[:end]
		hexs := extractHexTokens(section)
		for i := 0; i+1 < len(hexs); i += 2 {
			src := strings.ToUpper(hexs[i])
			dst := decodeHexUnicode(hexs[i+1])
			if src != "" && dst != "" {
				cmap[src] = dst
			}
		}
		s = rest[end+len("endbfchar"):]
		idx = strings.Index(s, "beginbfchar")
	}

	// Parse beginbfrange ... endbfrange
	s = string(content)
	for idx := strings.Index(s, "beginbfrange"); idx >= 0; {
		rest := s[idx+len("beginbfrange"):]
		end := strings.Index(rest, "endbfrange")
		if end < 0 {
			break
		}
		lines := strings.Split(rest[:end], "\n")
		for _, line := range lines {
			if strings.Contains(line, "[") {
				continue
			}
			hexs := extractHexTokens(line)
			if len(hexs) != 3 {
				continue
			}
			startCode, err1 := strconv.ParseUint(hexs[0], 16, 32)
			endCode, err2 := strconv.ParseUint(hexs[1], 16, 32)
			dstStart, err3 := strconv.ParseUint(hexs[2], 16, 32)
			if err1 != nil || err2 != nil || err3 != nil || endCode < startCode || endCode-startCode > 512 {
				continue
			}
			width := len(hexs[0])
			for c := startCode; c <= endCode; c++ {
				key := fmt.Sprintf("%0*X", width, c)
				r := rune(dstStart + (c - startCode))
				if utf8.ValidRune(r) && r != 0 {
					cmap[key] = string(r)
				}
			}
		}
		s = rest[end+len("endbfrange"):]
		idx = strings.Index(s, "beginbfrange")
	}
}

func extractHexTokens(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			j := i + 1
			for j < len(s) && s[j] != '>' {
				j++
			}
			if j < len(s) {
				tok := strings.TrimSpace(s[i+1 : j])
				if tok != "" {
					out = append(out, tok)
				}
				i = j
			}
		}
	}
	return out
}

func decodeHexUnicode(hexStr string) string {
	b, ok := decodeASCIIHex([]byte(hexStr))
	if !ok || len(b) == 0 {
		return ""
	}
	if len(b)%2 == 0 {
		u16 := make([]uint16, len(b)/2)
		for i := 0; i < len(u16); i++ {
			u16[i] = binary.BigEndian.Uint16(b[i*2 : i*2+2])
		}
		return string(utf16.Decode(u16))
	}
	return string(b)
}

type pdfTokenKind int

const (
	pdfTokWord pdfTokenKind = iota
	pdfTokString
	pdfTokHex
	pdfTokArray
)

type pdfToken struct {
	kind  pdfTokenKind
	text  string // decoded string for pdfTokString/pdfTokHex, keyword/number for pdfTokWord
	items []pdfToken
}

func parsePDFContentStream(stream []byte, cmap map[string]string) string {
	tokens := tokenizePDFStream(stream, cmap)
	if len(tokens) == 0 {
		return ""
	}

	var sb strings.Builder
	var operands []pdfToken
	inText := false
	hasTmY := false
	lastTmY := 0.0

	appendNewline := func() {
		if sb.Len() == 0 {
			return
		}
		cur := sb.String()
		if !strings.HasSuffix(cur, "\n") {
			sb.WriteByte('\n')
		}
	}

	appendSpaceIfNeeded := func() {
		if sb.Len() == 0 {
			return
		}
		cur := sb.String()
		last, _ := utf8.DecodeLastRuneInString(cur)
		if !unicode.IsSpace(last) {
			sb.WriteByte(' ')
		}
	}

	for _, tok := range tokens {
		if tok.kind != pdfTokWord {
			operands = append(operands, tok)
			continue
		}

		// Numbers are operands, not operators.
		if isPDFNumber(tok.text) {
			operands = append(operands, tok)
			continue
		}

		op := tok.text
		switch op {
		case "BT":
			inText = true
			hasTmY = false
		case "ET":
			if inText {
				appendNewline()
			}
			inText = false
			hasTmY = false
		case "T*":
			if inText {
				appendNewline()
			}
		case "Td", "TD":
			if inText && len(operands) >= 2 {
				tx, _ := strconv.ParseFloat(operands[len(operands)-2].text, 64)
				ty, _ := strconv.ParseFloat(operands[len(operands)-1].text, 64)
				if math.Abs(ty) > 1.0 {
					appendNewline()
				} else if math.Abs(tx) > 2.0 {
					appendSpaceIfNeeded()
				}
			}
		case "Tm":
			if inText && len(operands) >= 6 {
				ty, err := strconv.ParseFloat(operands[len(operands)-1].text, 64)
				if err == nil {
					if hasTmY && math.Abs(ty-lastTmY) > 1.0 {
						appendNewline()
					} else if hasTmY {
						appendSpaceIfNeeded()
					}
					lastTmY = ty
					hasTmY = true
				}
			}
		case "Tj":
			if len(operands) >= 1 {
				last := operands[len(operands)-1]
				if last.kind == pdfTokString || last.kind == pdfTokHex {
					sb.WriteString(last.text)
				}
			}
		case "'":
			if len(operands) >= 1 {
				last := operands[len(operands)-1]
				if last.kind == pdfTokString || last.kind == pdfTokHex {
					appendNewline()
					sb.WriteString(last.text)
				}
			}
		case `"`:
			if len(operands) >= 1 {
				last := operands[len(operands)-1]
				if last.kind == pdfTokString || last.kind == pdfTokHex {
					appendNewline()
					sb.WriteString(last.text)
				}
			}
		case "TJ":
			if len(operands) >= 1 {
				arr := operands[len(operands)-1]
				if arr.kind == pdfTokArray {
					for _, el := range arr.items {
						switch el.kind {
						case pdfTokString, pdfTokHex:
							sb.WriteString(el.text)
						case pdfTokWord:
							if adj, err := strconv.ParseFloat(el.text, 64); err == nil && adj < -120 {
								appendSpaceIfNeeded()
							}
						}
					}
				}
			}
		}

		// Every operator clears the operand stack.
		operands = operands[:0]
	}

	return strings.TrimSpace(sb.String())
}

func tokenizePDFStream(b []byte, cmap map[string]string) []pdfToken {
	var tokens []pdfToken
	i := 0
	n := len(b)

	var parseArray func() pdfToken
	parseArray = func() pdfToken {
		var items []pdfToken
		for i < n {
			skipPDFWhitespaceAndComments(b, &i)
			if i >= n {
				break
			}
			if b[i] == ']' {
				i++
				break
			}
			tok, ok := nextPDFToken(b, &i, cmap, parseArray)
			if ok {
				items = append(items, tok)
			}
		}
		return pdfToken{kind: pdfTokArray, items: items}
	}

	for i < n {
		skipPDFWhitespaceAndComments(b, &i)
		if i >= n {
			break
		}
		tok, ok := nextPDFToken(b, &i, cmap, parseArray)
		if ok {
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

func skipPDFWhitespaceAndComments(b []byte, idx *int) {
	n := len(b)
	for *idx < n {
		c := b[*idx]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0 {
			*idx++
			continue
		}
		if c == '%' {
			for *idx < n && b[*idx] != '\n' && b[*idx] != '\r' {
				*idx++
			}
			continue
		}
		break
	}
}

func nextPDFToken(b []byte, idx *int, cmap map[string]string, parseArray func() pdfToken) (pdfToken, bool) {
	n := len(b)
	if *idx >= n {
		return pdfToken{}, false
	}
	c := b[*idx]
	switch c {
	case '(':
		*idx++
		raw := readPDFLiteralString(b, idx)
		return pdfToken{kind: pdfTokString, text: decodePDFRawBytes(raw)}, true
	case '<':
		if *idx+1 < n && b[*idx+1] == '<' {
			// Skip dictionary delimiters << >>
			*idx += 2
			return pdfToken{}, false
		}
		*idx++
		rawHex := readPDFHexString(b, idx)
		return pdfToken{kind: pdfTokHex, text: decodePDFHexString(rawHex, cmap)}, true
	case '>':
		if *idx+1 < n && b[*idx+1] == '>' {
			*idx += 2
			return pdfToken{}, false
		}
		*idx++
		return pdfToken{}, false
	case '[':
		*idx++
		return parseArray(), true
	case ']':
		*idx++
		return pdfToken{}, false
	case '\'', '"':
		*idx++
		return pdfToken{kind: pdfTokWord, text: string(c)}, true
	case '/':
		// PDF name token (e.g. /F1)
		start := *idx
		*idx++
		for *idx < n && !isPDFDelimiterOrWS(b[*idx]) {
			*idx++
		}
		return pdfToken{kind: pdfTokWord, text: string(b[start:*idx])}, true
	default:
		start := *idx
		for *idx < n && !isPDFDelimiterOrWS(b[*idx]) {
			*idx++
		}
		if *idx == start {
			*idx++
			return pdfToken{}, false
		}
		return pdfToken{kind: pdfTokWord, text: string(b[start:*idx])}, true
	}
}

func readPDFLiteralString(b []byte, idx *int) []byte {
	var out []byte
	depth := 1
	n := len(b)
	for *idx < n && depth > 0 {
		c := b[*idx]
		*idx++
		if c == '\\' {
			if *idx >= n {
				break
			}
			esc := b[*idx]
			*idx++
			switch esc {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '\\', '(', ')':
				out = append(out, esc)
			case '\r':
				if *idx < n && b[*idx] == '\n' {
					*idx++
				}
			case '\n':
				// Line continuation: ignored
			default:
				if esc >= '0' && esc <= '7' {
					val := int(esc - '0')
					for k := 0; k < 2 && *idx < n; k++ {
						d := b[*idx]
						if d >= '0' && d <= '7' {
							val = val*8 + int(d-'0')
							*idx++
						} else {
							break
						}
					}
					out = append(out, byte(val&0xFF))
				} else {
					out = append(out, esc)
				}
			}
			continue
		}
		if c == '(' {
			depth++
			out = append(out, c)
			continue
		}
		if c == ')' {
			depth--
			if depth > 0 {
				out = append(out, c)
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

func readPDFHexString(b []byte, idx *int) string {
	var out []byte
	n := len(b)
	for *idx < n {
		c := b[*idx]
		*idx++
		if c == '>' {
			break
		}
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			out = append(out, c)
		}
	}
	return string(out)
}

func decodePDFHexString(hexStr string, cmap map[string]string) string {
	if hexStr == "" {
		return ""
	}
	if len(hexStr)%2 == 1 {
		hexStr += "0"
	}
	raw, err := hex.DecodeString(hexStr)
	if err != nil || len(raw) == 0 {
		return ""
	}
	// UTF-16BE BOM: FE FF
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		return decodeUTF16BE(raw[2:])
	}
	// UTF-16LE BOM: FF FE
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		return decodeUTF16LE(raw[2:])
	}
	// Optional ToUnicode CMap lookup (2-byte CID or 1-byte glyph codes)
	if len(cmap) > 0 {
		upper := strings.ToUpper(hexStr)
		if len(upper)%4 == 0 {
			var sb strings.Builder
			matched := 0
			for i := 0; i < len(upper); i += 4 {
				if v, ok := cmap[upper[i:i+4]]; ok {
					sb.WriteString(v)
					matched++
				}
			}
			if matched > 0 {
				return sb.String()
			}
		}
		if len(upper)%2 == 0 {
			var sb strings.Builder
			matched := 0
			for i := 0; i < len(upper); i += 2 {
				if v, ok := cmap[upper[i:i+2]]; ok {
					sb.WriteString(v)
					matched++
				}
			}
			if matched > 0 {
				return sb.String()
			}
		}
	}
	return decodePDFRawBytes(raw)
}

func decodePDFRawBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		return decodeUTF16BE(raw[2:])
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	// Latin-1 / PDFDocEncoding fallback
	runes := make([]rune, 0, len(raw))
	for _, b := range raw {
		runes = append(runes, rune(b))
	}
	return string(runes)
}

func decodeUTF16BE(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	u16 := make([]uint16, len(b)/2)
	for i := 0; i < len(u16); i++ {
		u16[i] = binary.BigEndian.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func decodeUTF16LE(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	u16 := make([]uint16, len(b)/2)
	for i := 0; i < len(u16); i++ {
		u16[i] = binary.LittleEndian.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

func isPDFNameOrWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isPDFDelimiterOrWS(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '\f', 0, '(', ')', '<', '>', '[', ']', '{', '}', '/', '%', '\'', '"':
		return true
	}
	return false
}

func isPDFNumber(s string) bool {
	if s == "" {
		return false
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func extractReadableFallback(b []byte) string {
	if !utf8.Valid(b) {
		return ""
	}
	var sb strings.Builder
	var run []rune
	flushRun := func() {
		text := strings.TrimSpace(string(run))
		if len([]rune(text)) >= 12 {
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(text)
		}
		run = run[:0]
	}
	for _, r := range string(b) {
		if unicode.IsPrint(r) || r == '\t' {
			run = append(run, r)
		} else {
			flushRun()
		}
	}
	flushRun()
	return sb.String()
}

func cleanExtractedPDFText(s string) string {
	s = normalizeNewlines(s)
	var lines []string
	blankCount := 0
	for _, line := range strings.Split(s, "\n") {
		var cleaned strings.Builder
		for _, r := range line {
			if r == '\t' || unicode.IsPrint(r) {
				cleaned.WriteRune(r)
			}
		}
		t := strings.TrimSpace(cleaned.String())
		if t == "" {
			blankCount++
			if blankCount <= 1 && len(lines) > 0 {
				lines = append(lines, "")
			}
			continue
		}
		blankCount = 0
		lines = append(lines, t)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// ==================== Pure-Go HTML Readability & Markdown Converter ====================

// ExtractWebClip removes boilerplate noise (<script>, <style>, <nav>, <footer>, <aside>, <noscript>),
// prioritizes <article> or <main>, and converts headings, paragraphs, lists, code blocks, and links to Markdown.
func ExtractWebClip(rawHTML []byte, pageURL string) (title string, markdown string, err error) {
	if len(rawHTML) == 0 {
		return "", "", fmt.Errorf("%w: empty html content", store.ErrInvalidArgument)
	}
	root := parseHTMLDocument(string(rawHTML))
	title = extractHTMLTitle(root)

	pruneNoiseNodes(root)
	contentRoot := selectMainContentNode(root)

	var base *url.URL
	if pageURL != "" {
		base, _ = url.Parse(pageURL)
	}

	var sb strings.Builder
	renderNodeToMarkdown(contentRoot, &sb, base, mdRenderCtx{})
	md := cleanupRenderedMarkdown(sb.String())

	if md == "" {
		// Last-resort plain text extraction from remaining body.
		md = cleanupRenderedMarkdown(collectPlainText(contentRoot))
	}
	return strings.TrimSpace(title), md, nil
}

type htmlNode struct {
	isText   bool
	tag      string // lowercase tag name, or "" for document root
	text     string
	attrs    map[string]string
	children []*htmlNode
	parent   *htmlNode
}

var htmlVoidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

var htmlRawTextTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "textarea": true, "title": true,
}

var htmlNoiseTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "nav": true,
	"footer": true, "aside": true, "svg": true, "iframe": true,
	"form": true, "button": true, "select": true, "input": true,
	"canvas": true, "template": true, "object": true, "embed": true,
}

func parseHTMLDocument(src string) *htmlNode {
	root := &htmlNode{tag: ""}
	stack := []*htmlNode{root}

	curParent := func() *htmlNode {
		return stack[len(stack)-1]
	}

	i := 0
	n := len(src)
	for i < n {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			appendTextNode(curParent(), src[i:])
			break
		}
		if lt > 0 {
			appendTextNode(curParent(), src[i:i+lt])
		}
		i += lt

		// Comment: <!-- ... -->
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		// CDATA or DOCTYPE / declaration: <!...> or <?...>
		if i+1 < n && (src[i+1] == '!' || src[i+1] == '?') {
			end := strings.IndexByte(src[i+2:], '>')
			if end < 0 {
				break
			}
			i += 2 + end + 1
			continue
		}

		// Closing tag: </tag>
		if i+1 < n && src[i+1] == '/' {
			gt := strings.IndexByte(src[i+2:], '>')
			if gt < 0 {
				break
			}
			closeTag := strings.ToLower(strings.TrimSpace(src[i+2 : i+2+gt]))
			i += 2 + gt + 1
			// Pop stack down to matching tag (if present in stack).
			for k := len(stack) - 1; k >= 1; k-- {
				if stack[k].tag == closeTag {
					stack = stack[:k]
					break
				}
			}
			continue
		}

		// Opening tag: <tag attr="val" ...>
		tagName, attrs, selfClosing, nextIdx, ok := parseHTMLOpenTag(src, i)
		if !ok {
			appendTextNode(curParent(), "<")
			i++
			continue
		}
		i = nextIdx

		// Auto-close unclosed <p> when another block starts, or unclosed <li> before sibling <li>.
		if tagName == "li" && curParent().tag == "li" {
			stack = stack[:len(stack)-1]
		} else if isHTMLBlockTag(tagName) && curParent().tag == "p" {
			stack = stack[:len(stack)-1]
		}

		node := &htmlNode{
			tag:    tagName,
			attrs:  attrs,
			parent: curParent(),
		}
		curParent().children = append(curParent().children, node)

		if htmlRawTextTags[tagName] && !selfClosing {
			closeMarker := "</" + tagName
			lowerRest := strings.ToLower(src[i:])
			endPos := strings.Index(lowerRest, closeMarker)
			if endPos < 0 {
				appendTextNode(node, src[i:])
				break
			}
			appendTextNode(node, src[i:i+endPos])
			afterClose := i + endPos + len(closeMarker)
			gt := strings.IndexByte(src[afterClose:], '>')
			if gt < 0 {
				break
			}
			i = afterClose + gt + 1
			continue
		}

		if !selfClosing && !htmlVoidTags[tagName] {
			stack = append(stack, node)
		}
	}

	return root
}

func appendTextNode(parent *htmlNode, text string) {
	if text == "" {
		return
	}
	parent.children = append(parent.children, &htmlNode{
		isText: true,
		text:   text,
		parent: parent,
	})
}

func parseHTMLOpenTag(src string, start int) (tag string, attrs map[string]string, selfClosing bool, nextIdx int, ok bool) {
	n := len(src)
	i := start + 1
	if i >= n || !isASCIIAlpha(src[i]) {
		return "", nil, false, start + 1, false
	}
	nameStart := i
	for i < n && (isASCIIAlphaNum(src[i]) || src[i] == '-' || src[i] == ':') {
		i++
	}
	tag = strings.ToLower(src[nameStart:i])
	attrs = make(map[string]string)

	for i < n {
		for i < n && isHTMLSpace(src[i]) {
			i++
		}
		if i >= n {
			return tag, attrs, selfClosing, n, true
		}
		if src[i] == '>' {
			return tag, attrs, selfClosing, i + 1, true
		}
		if src[i] == '/' {
			if i+1 < n && src[i+1] == '>' {
				return tag, attrs, true, i + 2, true
			}
			i++
			continue
		}
		// Attribute name
		aStart := i
		for i < n && !isHTMLSpace(src[i]) && src[i] != '=' && src[i] != '>' && src[i] != '/' {
			i++
		}
		if i == aStart {
			i++
			continue
		}
		attrName := strings.ToLower(src[aStart:i])
		for i < n && isHTMLSpace(src[i]) {
			i++
		}
		attrVal := ""
		if i < n && src[i] == '=' {
			i++
			for i < n && isHTMLSpace(src[i]) {
				i++
			}
			if i < n && (src[i] == '"' || src[i] == '\'') {
				q := src[i]
				i++
				vStart := i
				for i < n && src[i] != q {
					i++
				}
				attrVal = html.UnescapeString(src[vStart:i])
				if i < n && src[i] == q {
					i++
				}
			} else {
				vStart := i
				for i < n && !isHTMLSpace(src[i]) && src[i] != '>' {
					i++
				}
				attrVal = html.UnescapeString(src[vStart:i])
			}
		}
		attrs[attrName] = attrVal
	}
	return tag, attrs, selfClosing, n, true
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlphaNum(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9')
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f'
}

func isHTMLBlockTag(tag string) bool {
	switch tag {
	case "div", "p", "section", "article", "main", "header", "footer", "aside", "nav",
		"h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "pre", "blockquote", "table", "hr":
		return true
	}
	return false
}

func extractHTMLTitle(root *htmlNode) string {
	var titleText, ogTitle, h1Text string
	var walk func(*htmlNode)
	walk = func(n *htmlNode) {
		if n == nil || n.isText {
			return
		}
		switch n.tag {
		case "title":
			if titleText == "" {
				titleText = collapseWhitespace(html.UnescapeString(collectPlainText(n)))
			}
		case "meta":
			if ogTitle == "" && (strings.EqualFold(n.attrs["property"], "og:title") || strings.EqualFold(n.attrs["name"], "title")) {
				ogTitle = collapseWhitespace(n.attrs["content"])
			}
		case "h1":
			if h1Text == "" {
				h1Text = collapseWhitespace(html.UnescapeString(collectPlainText(n)))
			}
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(root)
	if titleText != "" {
		return titleText
	}
	if ogTitle != "" {
		return ogTitle
	}
	return h1Text
}

func pruneNoiseNodes(n *htmlNode) {
	if n == nil || n.isText {
		return
	}
	kept := n.children[:0]
	for _, ch := range n.children {
		if shouldDropNode(ch) {
			continue
		}
		pruneNoiseNodes(ch)
		kept = append(kept, ch)
	}
	n.children = kept
}

func shouldDropNode(n *htmlNode) bool {
	if n == nil || n.isText {
		return false
	}
	if htmlNoiseTags[n.tag] || n.tag == "head" {
		return true
	}
	if _, hasHidden := n.attrs["hidden"]; hasHidden {
		return true
	}
	if strings.EqualFold(n.attrs["aria-hidden"], "true") {
		return true
	}
	role := strings.ToLower(strings.TrimSpace(n.attrs["role"]))
	if role == "navigation" || role == "banner" || role == "contentinfo" || role == "complementary" {
		return true
	}
	return false
}

func selectMainContentNode(root *htmlNode) *htmlNode {
	var articles []*htmlNode
	var mains []*htmlNode
	var body *htmlNode

	var walk func(*htmlNode)
	walk = func(n *htmlNode) {
		if n == nil || n.isText {
			return
		}
		switch n.tag {
		case "article":
			articles = append(articles, n)
		case "main":
			mains = append(mains, n)
		case "body":
			if body == nil {
				body = n
			}
		default:
			if strings.EqualFold(n.attrs["role"], "main") {
				mains = append(mains, n)
			}
		}
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(root)

	if best := pickBestNode(articles); best != nil && len([]rune(collectPlainText(best))) >= 40 {
		return best
	}
	if best := pickBestNode(mains); best != nil && len([]rune(collectPlainText(best))) >= 20 {
		return best
	}
	if best := pickBestNode(articles); best != nil {
		return best
	}
	if best := pickBestNode(mains); best != nil {
		return best
	}
	if body != nil {
		return body
	}
	return root
}

func pickBestNode(nodes []*htmlNode) *htmlNode {
	var best *htmlNode
	bestScore := -1
	for _, n := range nodes {
		score := len([]rune(collapseWhitespace(collectPlainText(n))))
		if score > bestScore {
			bestScore = score
			best = n
		}
	}
	return best
}

func collectPlainText(n *htmlNode) string {
	if n == nil {
		return ""
	}
	if n.isText {
		return html.UnescapeString(n.text)
	}
	var sb strings.Builder
	for _, ch := range n.children {
		sb.WriteString(collectPlainText(ch))
		if !ch.isText && isHTMLBlockTag(ch.tag) {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

type mdRenderCtx struct {
	inPre      bool
	listDepth  int
	ordered    bool
	itemNumber int
}

func renderNodeToMarkdown(n *htmlNode, sb *strings.Builder, baseURL *url.URL, ctx mdRenderCtx) {
	if n == nil {
		return
	}
	if n.isText {
		txt := html.UnescapeString(n.text)
		if ctx.inPre {
			sb.WriteString(normalizeNewlines(txt))
			return
		}
		collapsed := collapseInlineSpaces(txt)
		if collapsed == "" {
			return
		}
		if collapsed == " " {
			if sb.Len() == 0 {
				return
			}
			cur := sb.String()
			last := cur[len(cur)-1]
			if last == ' ' || last == '\n' || last == '\t' {
				return
			}
		}
		sb.WriteString(collapsed)
		return
	}

	switch n.tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(n.tag[1] - '0')
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		heading := collapseWhitespace(inner.String())
		if heading != "" {
			ensureBlankLine(sb)
			sb.WriteString(strings.Repeat("#", level))
			sb.WriteByte(' ')
			sb.WriteString(heading)
			sb.WriteString("\n\n")
		}
	case "p":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		para := strings.TrimSpace(inner.String())
		if para != "" {
			ensureBlankLine(sb)
			sb.WriteString(para)
			sb.WriteString("\n\n")
		}
	case "br":
		sb.WriteByte('\n')
	case "hr":
		ensureBlankLine(sb)
		sb.WriteString("---\n\n")
	case "pre":
		lang := extractCodeLanguage(n)
		codeText := strings.Trim(normalizeNewlines(collectRawText(n)), "\n")
		if strings.TrimSpace(codeText) != "" {
			ensureBlankLine(sb)
			sb.WriteString("```")
			sb.WriteString(lang)
			sb.WriteByte('\n')
			sb.WriteString(codeText)
			sb.WriteString("\n```\n\n")
		}
	case "code":
		if ctx.inPre {
			for _, ch := range n.children {
				renderNodeToMarkdown(ch, sb, baseURL, ctx)
			}
			return
		}
		codeText := strings.TrimSpace(collectRawText(n))
		if codeText != "" {
			sb.WriteByte('`')
			sb.WriteString(strings.ReplaceAll(codeText, "`", "'"))
			sb.WriteByte('`')
		}
	case "strong", "b":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		t := strings.TrimSpace(inner.String())
		if t != "" {
			sb.WriteString("**" + t + "**")
		}
	case "em", "i":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		t := strings.TrimSpace(inner.String())
		if t != "" {
			sb.WriteString("*" + t + "*")
		}
	case "a":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		label := collapseWhitespace(inner.String())
		href := strings.TrimSpace(n.attrs["href"])
		resolved := resolveLink(baseURL, href)
		switch {
		case label != "" && resolved != "":
			sb.WriteString(fmt.Sprintf("[%s](%s)", label, resolved))
		case label != "":
			sb.WriteString(label)
		case resolved != "":
			sb.WriteString(resolved)
		}
	case "ul", "ol":
		ensureNewline(sb)
		nextCtx := ctx
		nextCtx.listDepth++
		nextCtx.ordered = n.tag == "ol"
		idx := 0
		for _, ch := range n.children {
			if ch.tag == "li" {
				idx++
				nextCtx.itemNumber = idx
			}
			renderNodeToMarkdown(ch, sb, baseURL, nextCtx)
		}
		ensureBlankLine(sb)
	case "li":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		body := strings.TrimSpace(inner.String())
		if body != "" {
			ensureNewline(sb)
			indent := strings.Repeat("  ", max(0, ctx.listDepth-1))
			bullet := "- "
			if ctx.ordered {
				bullet = fmt.Sprintf("%d. ", max(1, ctx.itemNumber))
			}
			sb.WriteString(indent)
			sb.WriteString(bullet)
			sb.WriteString(strings.ReplaceAll(body, "\n", "\n"+indent+"  "))
			sb.WriteByte('\n')
		}
	case "blockquote":
		var inner strings.Builder
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, &inner, baseURL, ctx)
		}
		quote := strings.TrimSpace(inner.String())
		if quote != "" {
			ensureBlankLine(sb)
			for _, line := range strings.Split(quote, "\n") {
				sb.WriteString("> ")
				sb.WriteString(strings.TrimSpace(line))
				sb.WriteByte('\n')
			}
			sb.WriteByte('\n')
		}
	case "tr":
		var cells []string
		for _, ch := range n.children {
			if ch.tag == "td" || ch.tag == "th" {
				var cell strings.Builder
				for _, c := range ch.children {
					renderNodeToMarkdown(c, &cell, baseURL, ctx)
				}
				cells = append(cells, collapseWhitespace(cell.String()))
			}
		}
		if len(cells) > 0 {
			ensureNewline(sb)
			sb.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		}
	case "div", "section", "article", "main", "header", "body", "table", "thead", "tbody":
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, sb, baseURL, ctx)
		}
		ensureNewline(sb)
	default:
		for _, ch := range n.children {
			renderNodeToMarkdown(ch, sb, baseURL, ctx)
		}
	}
}

func collectRawText(n *htmlNode) string {
	if n == nil {
		return ""
	}
	if n.isText {
		return html.UnescapeString(n.text)
	}
	if n.tag == "br" {
		return "\n"
	}
	var sb strings.Builder
	for _, ch := range n.children {
		sb.WriteString(collectRawText(ch))
	}
	return sb.String()
}

func extractCodeLanguage(pre *htmlNode) string {
	checkClass := func(cls string) string {
		for _, field := range strings.Fields(cls) {
			lower := strings.ToLower(field)
			if strings.HasPrefix(lower, "language-") {
				return strings.TrimPrefix(lower, "language-")
			}
			if strings.HasPrefix(lower, "lang-") {
				return strings.TrimPrefix(lower, "lang-")
			}
		}
		return ""
	}
	if lang := checkClass(pre.attrs["class"]); lang != "" {
		return lang
	}
	for _, ch := range pre.children {
		if !ch.isText && ch.tag == "code" {
			if lang := checkClass(ch.attrs["class"]); lang != "" {
				return lang
			}
		}
	}
	return ""
}

func resolveLink(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return ""
	}
	lower := strings.ToLower(href)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return ""
	}
	ref, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if base != nil {
		return base.ResolveReference(ref).String()
	}
	return ref.String()
}

func collapseInlineSpaces(s string) string {
	var sb strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				sb.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		sb.WriteRune(r)
	}
	return sb.String()
}

func ensureNewline(sb *strings.Builder) {
	if sb.Len() == 0 {
		return
	}
	cur := sb.String()
	if !strings.HasSuffix(cur, "\n") {
		sb.WriteByte('\n')
	}
}

func ensureBlankLine(sb *strings.Builder) {
	if sb.Len() == 0 {
		return
	}
	cur := sb.String()
	if strings.HasSuffix(cur, "\n\n") {
		return
	}
	if strings.HasSuffix(cur, "\n") {
		sb.WriteByte('\n')
		return
	}
	sb.WriteString("\n\n")
}

func cleanupRenderedMarkdown(md string) string {
	md = normalizeNewlines(md)
	var out []string
	inFence := false
	blankRun := 0
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			blankRun = 0
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		if trimmed == "" {
			blankRun++
			if blankRun <= 1 && len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
