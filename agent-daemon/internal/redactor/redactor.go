package redactor

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/agentpulse/agent-daemon/internal/config"
)

type rule struct {
	name        string
	re          *regexp.Regexp
	placeholder string
	// groupIndex indicates which capture group holds the secret value to replace.
	// 0 means replace the entire match.
	groupIndex int
	// validate optionally filters matches (e.g., entropy or placeholder exclusion).
	validate func(secret string) bool
}

// Redactor performs pre-upload secret scanning and semantic placeholder redaction.
type Redactor struct {
	enabled   bool
	rules     []rule
	whitelist []*regexp.Regexp
}

// New constructs a Redactor from config. If cfg is nil, defaults to enabled built-in rules.
func New(cfg *config.RedactorConfig) (*Redactor, error) {
	enabled := true
	if cfg != nil {
		enabled = cfg.Enabled
	}

	r := &Redactor{
		enabled: enabled,
		rules:   defaultRules(),
	}

	if cfg != nil {
		for i, ep := range cfg.ExtraPatterns {
			if strings.TrimSpace(ep.Pattern) == "" {
				continue
			}
			re, err := regexp.Compile(ep.Pattern)
			if err != nil {
				return nil, fmt.Errorf("compile extra redactor pattern #%d (%q): %w", i, ep.Pattern, err)
			}
			name := strings.ToUpper(strings.TrimSpace(ep.Name))
			if name == "" {
				name = "CUSTOM_SECRET"
			}
			r.rules = append(r.rules, rule{
				name:        name,
				re:          re,
				placeholder: fmt.Sprintf("[REDACTED:%s]", name),
				groupIndex:  0,
			})
		}
		for i, wp := range cfg.WhitelistPatterns {
			if strings.TrimSpace(wp) == "" {
				continue
			}
			re, err := regexp.Compile(wp)
			if err != nil {
				return nil, fmt.Errorf("compile whitelist pattern #%d (%q): %w", i, wp, err)
			}
			r.whitelist = append(r.whitelist, re)
		}
	}

	return r, nil
}

// NewDefault returns an enabled Redactor with built-in rules and no whitelist.
func NewDefault() *Redactor {
	r, _ := New(nil)
	return r
}

func defaultRules() []rule {
	return []rule{
		// 1. PEM private key blocks (handles both literal newlines and JSON-escaped \n).
		{
			name:        "PRIVATE_KEY",
			re:          regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
			placeholder: "[REDACTED:PRIVATE_KEY]",
			groupIndex:  0,
		},
		// 2. Anthropic keys (must run before generic OpenAI sk- rule).
		{
			name:        "ANTHROPIC_KEY",
			re:          regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}\b`),
			placeholder: "[REDACTED:ANTHROPIC_KEY]",
			groupIndex:  0,
		},
		// 3. Stripe keys (must run before generic OpenAI sk- rule).
		{
			name:        "STRIPE_KEY",
			re:          regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}\b`),
			placeholder: "[REDACTED:STRIPE_KEY]",
			groupIndex:  0,
		},
		// 4. OpenAI keys (sk-..., sk-proj-..., sk-svcacct-..., sk-admin-...).
		{
			name:        "OPENAI_KEY",
			re:          regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}\b`),
			placeholder: "[REDACTED:OPENAI_KEY]",
			groupIndex:  0,
		},
		// 5. Google API keys.
		{
			name:        "GOOGLE_API_KEY",
			re:          regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}\b`),
			placeholder: "[REDACTED:GOOGLE_API_KEY]",
			groupIndex:  0,
		},
		// 6. GitHub personal / OAuth / fine-grained tokens.
		{
			name:        "GITHUB_TOKEN",
			re:          regexp.MustCompile(`\b(?:(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
			placeholder: "[REDACTED:GITHUB_TOKEN]",
			groupIndex:  0,
		},
		// 7. AWS Access Key IDs.
		{
			name:        "AWS_ACCESS_KEY",
			re:          regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
			placeholder: "[REDACTED:AWS_ACCESS_KEY]",
			groupIndex:  0,
		},
		// 8. Database connection strings with embedded password.
		{
			name:        "DB_PASSWORD",
			re:          regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis)://[^:\s/@"'\\]*:([^@\s"'\\]+)@`),
			placeholder: "[REDACTED:DB_PASSWORD]",
			groupIndex:  1,
			validate:    isLikelySecretValue,
		},
		// 9. Bearer tokens (Authorization: Bearer <token>).
		{
			name:        "BEARER_TOKEN",
			re:          regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=-]{16,})`),
			placeholder: "[REDACTED:BEARER_TOKEN]",
			groupIndex:  1,
			validate:    isLikelySecretValue,
		},
		// 10. .env-style sensitive variable assignments (multiline + JSON-escaped \n lines).
		{
			name:        "ENV_SECRET",
			re:          regexp.MustCompile(`(?im)(?:^|\\n)[ \t]*(?:export[ \t]+)?[A-Za-z0-9_]*(?:API_KEY|SECRET_KEY|SECRET|ACCESS_KEY|AUTH_TOKEN|ACCESS_TOKEN|REFRESH_TOKEN|TOKEN|PASSWORD|PASSWD|DB_PASS|PRIVATE_KEY)[A-Za-z0-9_]*[ \t]*=[ \t]*["']?([^"'\r\n\s#\\]{4,})["']?`),
			placeholder: "[REDACTED:ENV_SECRET]",
			groupIndex:  1,
			validate:    isLikelyEnvSecret,
		},
		// 11. High-entropy heuristic for suspicious secret assignments (JSON/YAML/code/env).
		{
			name:        "HIGH_ENTROPY_SECRET",
			re:          regexp.MustCompile(`(?i)(?:api[_-]?key|secret|token|password|passwd|credential|auth[_-]?key|access[_-]?key|private[_-]?key)["']?\s*[:=]\s*["']?([A-Za-z0-9_/+=-]{16,})["']?`),
			placeholder: "[REDACTED:HIGH_ENTROPY_SECRET]",
			groupIndex:  1,
			validate:    isHighEntropySecret,
		},
	}
}

// Redact scans input and replaces sensitive secrets with semantic placeholders.
// Returns the redacted text and the total number of replacements made.
func (r *Redactor) Redact(input string) (string, int) {
	if r == nil || !r.enabled || input == "" {
		return input, 0
	}

	out := input
	total := 0
	for _, rl := range r.rules {
		var count int
		out, count = r.applyRule(out, rl)
		total += count
	}
	return out, total
}

// RedactBytes is a convenience wrapper around Redact for raw byte slices.
func (r *Redactor) RedactBytes(input []byte) ([]byte, int) {
	if r == nil || !r.enabled || len(input) == 0 {
		return input, 0
	}
	out, count := r.Redact(string(input))
	if count == 0 {
		return input, 0
	}
	return []byte(out), count
}

func (r *Redactor) applyRule(s string, rl rule) (string, int) {
	matches := rl.re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s, 0
	}

	var b strings.Builder
	b.Grow(len(s))
	lastIdx := 0
	count := 0

	for _, loc := range matches {
		fullStart, fullEnd := loc[0], loc[1]
		valStart, valEnd := fullStart, fullEnd
		if rl.groupIndex > 0 {
			gIdx := rl.groupIndex * 2
			if gIdx+1 >= len(loc) || loc[gIdx] < 0 || loc[gIdx+1] < 0 {
				continue
			}
			valStart, valEnd = loc[gIdx], loc[gIdx+1]
		}

		fullText := s[fullStart:fullEnd]
		secretVal := s[valStart:valEnd]

		// Never re-redact already redacted placeholders.
		if strings.Contains(secretVal, "[REDACTED:") {
			continue
		}
		if rl.validate != nil && !rl.validate(secretVal) {
			continue
		}
		if r.isWhitelisted(secretVal) || r.isWhitelisted(fullText) {
			continue
		}

		b.WriteString(s[lastIdx:valStart])
		b.WriteString(rl.placeholder)
		lastIdx = valEnd
		count++
	}

	if count == 0 {
		return s, 0
	}
	b.WriteString(s[lastIdx:])
	return b.String(), count
}

func (r *Redactor) isWhitelisted(s string) bool {
	for _, re := range r.whitelist {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func isLikelySecretValue(val string) bool {
	if val == "" || strings.Contains(val, "[REDACTED:") {
		return false
	}
	// Skip variable references like $DB_PASS or ${DB_PASS}.
	if strings.HasPrefix(val, "$") || strings.HasPrefix(val, "{{") || strings.HasPrefix(val, "<") {
		return false
	}
	return true
}

func isLikelyEnvSecret(val string) bool {
	if !isLikelySecretValue(val) {
		return false
	}
	lower := strings.ToLower(val)
	benign := []string{
		"true", "false", "null", "none", "empty",
		"changeme", "example", "your_api_key", "your-api-key",
		"placeholder", "replace_me", "xxx", "xxxx",
	}
	for _, b := range benign {
		if lower == b {
			return false
		}
	}
	return true
}

func isHighEntropySecret(val string) bool {
	if !isLikelyEnvSecret(val) {
		return false
	}
	if len(val) < 16 {
		return false
	}
	// Avoid flagging obvious paths or URLs.
	if strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://") || strings.Contains(val, "://") {
		return false
	}
	// Require at least two character classes to avoid flagging long lowercase English words or underscores.
	var hasLower, hasUpper, hasDigit, hasSymbol bool
	for _, ch := range val {
		switch {
		case ch >= 'a' && ch <= 'z':
			hasLower = true
		case ch >= 'A' && ch <= 'Z':
			hasUpper = true
		case ch >= '0' && ch <= '9':
			hasDigit = true
		default:
			hasSymbol = true
		}
	}
	classes := 0
	if hasLower {
		classes++
	}
	if hasUpper {
		classes++
	}
	if hasDigit {
		classes++
	}
	if hasSymbol {
		classes++
	}
	if classes < 2 {
		return false
	}
	return ShannonEntropy(val) >= 3.5
}

// ShannonEntropy computes Shannon entropy in bits per character.
func ShannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	freq := make(map[rune]int)
	total := 0
	for _, r := range s {
		freq[r]++
		total++
	}
	var entropy float64
	fTotal := float64(total)
	for _, c := range freq {
		p := float64(c) / fTotal
		entropy -= p * math.Log2(p)
	}
	return entropy
}
