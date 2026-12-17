package redactor

import (
	"strings"
	"testing"

	"github.com/agentpulse/agent-daemon/internal/config"
)

func TestRedactorBuiltInRules(t *testing.T) {
	r := NewDefault()

	cases := []struct {
		name            string
		input           string
		wantPlaceholder string
		mustNotContain  string
		minCount        int
	}{
		{
			name:            "OpenAI legacy sk key",
			input:           "Using key sk-1234567890abcdefghij1234567890 for test",
			wantPlaceholder: "[REDACTED:OPENAI_KEY]",
			mustNotContain:  "sk-1234567890abcdefghij1234567890",
			minCount:        1,
		},
		{
			name:            "OpenAI project sk-proj key",
			input:           "key=sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
			wantPlaceholder: "[REDACTED:OPENAI_KEY]",
			mustNotContain:  "sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
			minCount:        1,
		},
		{
			name:            "Anthropic key",
			input:           "ANTHROPIC_KEY is sk-ant-api03-abcdef1234567890ABCDEF1234567890",
			wantPlaceholder: "[REDACTED:ANTHROPIC_KEY]",
			mustNotContain:  "sk-ant-api03-abcdef1234567890ABCDEF1234567890",
			minCount:        1,
		},
		{
			name:            "Google API key",
			input:           "google key AIzaSyD-1234567890abcdefghijklmnopqrs",
			wantPlaceholder: "[REDACTED:GOOGLE_API_KEY]",
			mustNotContain:  "AIzaSyD-1234567890abcdefghijklmnopqrs",
			minCount:        1,
		},
		{
			name:            "GitHub ghp token",
			input:           "token: ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890",
			wantPlaceholder: "[REDACTED:GITHUB_TOKEN]",
			mustNotContain:  "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890",
			minCount:        1,
		},
		{
			name:            "GitHub fine-grained pat",
			input:           "pat github_pat_11AAAAAA0123456789_abcdefghijklmnopQRSTUV",
			wantPlaceholder: "[REDACTED:GITHUB_TOKEN]",
			mustNotContain:  "github_pat_11AAAAAA0123456789",
			minCount:        1,
		},
		{
			name:            "AWS Access Key ID",
			input:           "aws_access_key_id = AKIAIOSFODNN7EXAMPLE",
			wantPlaceholder: "[REDACTED:AWS_ACCESS_KEY]",
			mustNotContain:  "AKIAIOSFODNN7EXAMPLE",
			minCount:        1,
		},
		{
			name:            "Stripe live key",
			input:           "stripe: sk_live_51H8abcdef1234567890XYZ",
			wantPlaceholder: "[REDACTED:STRIPE_KEY]",
			mustNotContain:  "sk_live_51H8abcdef1234567890XYZ",
			minCount:        1,
		},
		{
			name:            "Stripe restricted live key",
			input:           "stripe: rk_live_51H8abcdef1234567890XYZ",
			wantPlaceholder: "[REDACTED:STRIPE_KEY]",
			mustNotContain:  "rk_live_51H8abcdef1234567890XYZ",
			minCount:        1,
		},
		{
			name:            "Bearer token",
			input:           "Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjMifQ.sig123456",
			wantPlaceholder: "Bearer [REDACTED:BEARER_TOKEN]",
			mustNotContain:  "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
			minCount:        1,
		},
		{
			name: "PEM private key block",
			input: "cert:\n-----BEGIN RSA PRIVATE KEY-----\n" +
				"MIIEpAIBAAKCAQEA0Z3VS5JJcds3xfn/ygWyF8PbnGy0AHB7\n" +
				"-----END RSA PRIVATE KEY-----\ndone",
			wantPlaceholder: "[REDACTED:PRIVATE_KEY]",
			mustNotContain:  "MIIEpAIBAAKCAQEA",
			minCount:        1,
		},
		{
			name:            "Postgres connection string password",
			input:           "dsn=postgres://admin:S3cr3tPass!@db.internal:5432/agentpulse?sslmode=disable",
			wantPlaceholder: "postgres://admin:[REDACTED:DB_PASSWORD]@db.internal:5432/agentpulse",
			mustNotContain:  "S3cr3tPass!",
			minCount:        1,
		},
		{
			name:            "MongoDB SRV connection string password",
			input:           "mongodb+srv://appuser:MyMongoPwd99@cluster0.example.mongodb.net/prod",
			wantPlaceholder: "mongodb+srv://appuser:[REDACTED:DB_PASSWORD]@cluster0.example.mongodb.net/prod",
			mustNotContain:  "MyMongoPwd99",
			minCount:        1,
		},
		{
			name:            "Redis password without username",
			input:           "redis://:supersecretredis@127.0.0.1:6379/0",
			wantPlaceholder: "redis://:[REDACTED:DB_PASSWORD]@127.0.0.1:6379/0",
			mustNotContain:  "supersecretredis",
			minCount:        1,
		},
		{
			name:            "Dotenv secret assignments",
			input:           "APP_ENV=production\nDB_PASSWORD=hunter2_prod_pw\nJWT_SECRET=my_super_secret_jwt_signing_key\nAPI_KEY=custom_key_value_99\n",
			wantPlaceholder: "DB_PASSWORD=[REDACTED:ENV_SECRET]",
			mustNotContain:  "hunter2_prod_pw",
			minCount:        3,
		},
		{
			name:            "High entropy secret assignment in JSON",
			input:           `{"service":"sync","api_secret":"x9K2mP8qL5vN1wR7zC4tB6yF3jH0"}`,
			wantPlaceholder: `[REDACTED:HIGH_ENTROPY_SECRET]`,
			mustNotContain:  "x9K2mP8qL5vN1wR7zC4tB6yF3jH0",
			minCount:        1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, count := r.Redact(tc.input)
			if count < tc.minCount {
				t.Fatalf("count = %d, want >= %d; output=%q", count, tc.minCount, got)
			}
			if !strings.Contains(got, tc.wantPlaceholder) {
				t.Fatalf("output %q does not contain %q", got, tc.wantPlaceholder)
			}
			if strings.Contains(got, tc.mustNotContain) {
				t.Fatalf("output %q still contains leaked secret %q", got, tc.mustNotContain)
			}
		})
	}
}

func TestRedactorWhitelistAndExtraPatterns(t *testing.T) {
	r, err := New(&config.RedactorConfig{
		Enabled: true,
		ExtraPatterns: []config.ExtraPattern{
			{Name: "INTERNAL_KEY", Pattern: `\bINTKEY_[0-9A-F]{12}\b`},
		},
		WhitelistPatterns: []string{
			`AKIAIOSFODNN7EXAMPLE`,
			`sk-allowed-dummy-00000000000000000000`,
		},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	input := "whitelisted=AKIAIOSFODNN7EXAMPLE dummy=sk-allowed-dummy-00000000000000000000 real=INTKEY_ABCDEF123456"
	got, count := r.Redact(input)
	if count != 1 {
		t.Fatalf("expected 1 redaction, got %d; output=%q", count, got)
	}
	if !strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("whitelisted AWS example key should remain untouched: %q", got)
	}
	if !strings.Contains(got, "sk-allowed-dummy-00000000000000000000") {
		t.Fatalf("whitelisted dummy OpenAI key should remain untouched: %q", got)
	}
	if !strings.Contains(got, "[REDACTED:INTERNAL_KEY]") || strings.Contains(got, "INTKEY_ABCDEF123456") {
		t.Fatalf("extra pattern was not redacted properly: %q", got)
	}
}

func TestRedactorLeavesNormalCodeUntouched(t *testing.T) {
	r := NewDefault()
	normalCode := `package main

import (
	"fmt"
	"net/http"
)

// Normal comments, URLs without passwords, and identifiers should never be redacted.
func main() {
	url := "https://github.com/agentpulse/agent-daemon"
	commit := "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"
	maxRetries := 5
	fmt.Println(url, commit, maxRetries, http.StatusOK)
}
`
	got, count := r.Redact(normalCode)
	if count != 0 {
		t.Fatalf("expected 0 redactions on normal code, got %d; diff output:\n%s", count, got)
	}
	if got != normalCode {
		t.Fatalf("normal code was altered unexpectedly")
	}
}

func TestRedactorDisabled(t *testing.T) {
	r, err := New(&config.RedactorConfig{Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	input := "sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	got, count := r.Redact(input)
	if count != 0 || got != input {
		t.Fatalf("disabled redactor should not modify input: got=%q count=%d", got, count)
	}
}
