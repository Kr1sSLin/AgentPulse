package store

import (
	"strings"
	"testing"
)

func TestTokenizeForIndexAndBuildFTSQuery(t *testing.T) {
	tokens := TokenizeForIndex("解决多设备同步与 sqlite-vec 和 CamelCaseAuth 问题")
	for _, want := range []string{"多设", "设备", "同步", "sqlite", "vec", "sqlitevec", "camel", "case", "auth"} {
		if !strings.Contains(tokens, want) {
			t.Errorf("expected token %q in %q", want, tokens)
		}
	}

	// Verify FTS5 operator injection safety
	q := BuildFTSQuery(`"多设备" OR NOT * (CORS)`)
	if strings.Contains(q, " OR ") || strings.Contains(q, " NOT ") {
		t.Errorf("FTS query should quote user terms and never allow raw OR/NOT injection, got %q", q)
	}
	if !strings.Contains(q, `"多设"`) || !strings.Contains(q, `"cors"*`) {
		t.Errorf("expected CJK bigram and prefix latin token in %q", q)
	}

	// Verify snippet centers around match
	longText := strings.Repeat("前缀无关内容 ", 30) + "这里修复了关键的 CORS 跨域头配置" + strings.Repeat(" 后缀无关内容", 30)
	snip := BuildSnippet(longText, "CORS", 60)
	if !strings.Contains(snip, "CORS") {
		t.Errorf("expected snippet to contain CORS, got %q", snip)
	}
}
