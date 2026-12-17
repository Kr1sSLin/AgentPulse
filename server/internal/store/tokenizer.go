package store

import (
	"strings"
	"unicode"
)

const maxIndexRunes = 65536

// isCJK reports whether r is a CJK ideograph or Kana/Hangul syllable that benefits from bigram segmentation.
func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isWordRune(r rune) bool {
	return !isCJK(r) && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// splitCamelCase extracts subwords from CamelCase / PascalCase / alphanumeric boundaries.
func splitCamelCase(token string) []string {
	runes := []rune(token)
	if len(runes) < 2 {
		return nil
	}
	var parts []string
	start := 0
	for i := 1; i < len(runes); i++ {
		prev := runes[i-1]
		curr := runes[i]
		var next rune
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		split := false
		if unicode.IsLower(prev) && unicode.IsUpper(curr) {
			split = true
		} else if unicode.IsUpper(prev) && unicode.IsUpper(curr) && next != 0 && unicode.IsLower(next) {
			split = true
		} else if unicode.IsLetter(prev) && unicode.IsDigit(curr) {
			split = true
		} else if unicode.IsDigit(prev) && unicode.IsLetter(curr) {
			split = true
		}
		if split {
			parts = append(parts, strings.ToLower(string(runes[start:i])))
			start = i
		}
	}
	if start == 0 {
		return nil
	}
	parts = append(parts, strings.ToLower(string(runes[start:])))
	return parts
}

// TokenizeForIndex produces a space-separated token stream optimized for SQLite FTS5 unicode61:
// - CJK runs emit every unigram AND every overlapping bigram (e.g. "多设备同步" -> "多 设 备 同 步 多设 设备 备同 同步").
// - ASCII/Latin/digit runs are lowercased, split on punctuation (-, _, ., /, :) and also split on CamelCase.
// - Compound hyphenated/underscored identifiers (e.g. "sqlite-vec") emit both parts ("sqlite", "vec") and joined ("sqlitevec").
func TokenizeForIndex(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > maxIndexRunes {
		runes = runes[:maxIndexRunes]
	}

	var tokens []string
	n := len(runes)
	i := 0
	for i < n {
		r := runes[i]
		if isCJK(r) {
			j := i
			for j < n && isCJK(runes[j]) {
				j++
			}
			cjkRun := runes[i:j]
			for k := 0; k < len(cjkRun); k++ {
				tokens = append(tokens, string(cjkRun[k]))
			}
			for k := 0; k+1 < len(cjkRun); k++ {
				tokens = append(tokens, string(cjkRun[k:k+2]))
			}
			i = j
			continue
		}

		if isWordRune(r) {
			// Scan a compound identifier group separated by '-', '_', or '.'
			var groupParts []string
			for i < n && isWordRune(runes[i]) {
				j := i
				for j < n && isWordRune(runes[j]) {
					j++
				}
				rawWord := string(runes[i:j])
				lowerWord := strings.ToLower(rawWord)
				tokens = append(tokens, lowerWord)
				groupParts = append(groupParts, lowerWord)

				for _, part := range splitCamelCase(rawWord) {
					if part != "" && part != lowerWord {
						tokens = append(tokens, part)
					}
				}

				i = j
				// Continue compound group if next char is '-', '_', or '.' followed by a word rune
				if i+1 < n && (runes[i] == '-' || runes[i] == '_' || runes[i] == '.') && isWordRune(runes[i+1]) {
					i++
					continue
				}
				break
			}
			if len(groupParts) > 1 {
				joined := strings.Join(groupParts, "")
				if len(joined) <= 64 {
					tokens = append(tokens, joined)
				}
			}
			continue
		}
		i++
	}

	return strings.Join(tokens, " ")
}

// BuildFTSQuery converts a user query string into a safe FTS5 MATCH expression matching TokenizeForIndex.
// Every token is quoted to prevent FTS5 operator injection (AND/OR/NOT/NEAR/punctuation).
func BuildFTSQuery(query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return ""
	}
	runes := []rune(query)
	var terms []string
	seen := make(map[string]struct{})
	addTerm := func(expr string) {
		if _, ok := seen[expr]; ok {
			return
		}
		seen[expr] = struct{}{}
		terms = append(terms, expr)
	}

	n := len(runes)
	i := 0
	for i < n {
		r := runes[i]
		if isCJK(r) {
			j := i
			for j < n && isCJK(runes[j]) {
				j++
			}
			cjkRun := runes[i:j]
			if len(cjkRun) == 1 {
				addTerm(`"` + string(cjkRun[0]) + `"`)
			} else {
				for k := 0; k+1 < len(cjkRun); k++ {
					addTerm(`"` + string(cjkRun[k:k+2]) + `"`)
				}
			}
			i = j
			continue
		}
		if isWordRune(r) {
			j := i
			for j < n && isWordRune(runes[j]) {
				j++
			}
			word := strings.ToLower(string(runes[i:j]))
			if len([]rune(word)) >= 2 {
				addTerm(`"` + word + `"*`)
			} else {
				addTerm(`"` + word + `"`)
			}
			i = j
			continue
		}
		i++
	}

	if len(terms) == 0 {
		return ""
	}
	return strings.Join(terms, " AND ")
}

// BuildSnippet extracts a concise human-readable excerpt centered around the first query match.
func BuildSnippet(text, query string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 180
	}
	clean := strings.Join(strings.Fields(text), " ")
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}

	lowerClean := strings.ToLower(clean)
	needles := extractHighlightNeedles(query)
	matchByteIdx := -1
	for _, needle := range needles {
		if idx := strings.Index(lowerClean, needle); idx >= 0 {
			if matchByteIdx == -1 || idx < matchByteIdx {
				matchByteIdx = idx
			}
		}
	}

	matchRuneIdx := 0
	if matchByteIdx > 0 {
		matchRuneIdx = len([]rune(lowerClean[:matchByteIdx]))
	}

	start := matchRuneIdx - maxRunes/3
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		start = end - maxRunes
		if start < 0 {
			start = 0
		}
	}

	var sb strings.Builder
	if start > 0 {
		sb.WriteString("...")
	}
	sb.WriteString(string(runes[start:end]))
	if end < len(runes) {
		sb.WriteString("...")
	}
	return sb.String()
}

func extractHighlightNeedles(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	needles := []string{q}
	for _, f := range strings.Fields(q) {
		if f != q {
			needles = append(needles, f)
		}
	}
	return needles
}
