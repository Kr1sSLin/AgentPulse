package config

import (
	"path/filepath"
	"testing"
)

func TestConfigSaveLoadAndProjectBinding(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	repoPath := filepath.Join(tmp, "my-repo")

	cfg := DefaultConfig()
	cfg.ServerURL = "https://pulse.example.com/"
	cfg.DeviceToken = "ap_dev_secret"
	cfg.DeviceName = "DEV-WIN"
	cfg.DBPath = filepath.Join(tmp, "local.db")
	cfg.ProjectBindings[repoPath] = "01JPROJECT123"
	cfg.Redactor.ExtraPatterns = []ExtraPattern{
		{Pattern: `CUSTOM_[0-9]+`},
		{Name: "CORP", Pattern: `CORP_[A-Z]+`},
	}

	if err := cfg.Save(cfgPath); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.ServerURL != "https://pulse.example.com" {
		t.Fatalf("ServerURL = %q, want trimmed URL", loaded.ServerURL)
	}
	if loaded.DeviceName != "DEV-WIN" {
		t.Fatalf("DeviceName = %q, want DEV-WIN", loaded.DeviceName)
	}
	if len(loaded.Redactor.ExtraPatterns) != 2 {
		t.Fatalf("ExtraPatterns len = %d, want 2", len(loaded.Redactor.ExtraPatterns))
	}
	if got := loaded.ResolveProjectBinding(filepath.Join(repoPath, "subdir", "pkg")); got != "01JPROJECT123" {
		t.Fatalf("ResolveProjectBinding subdir = %q, want 01JPROJECT123", got)
	}
	for _, agent := range []string{AgentAntigravity, AgentClaudeCode, AgentCodex} {
		ac, ok := loaded.Adapters[agent]
		if !ok || !ac.Enabled || len(ac.WatchPaths) == 0 {
			t.Fatalf("expected enabled adapter %s with default watch paths, got %+v", agent, ac)
		}
	}
}
