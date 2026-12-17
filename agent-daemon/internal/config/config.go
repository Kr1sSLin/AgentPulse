package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	AgentAntigravity = "antigravity"
	AgentClaudeCode  = "claude_code"
	AgentCodex       = "codex"
)

// AdapterConfig configures an individual local Agent log adapter.
type AdapterConfig struct {
	Enabled    bool     `json:"enabled"`
	WatchPaths []string `json:"watch_paths"`
}

// ExtraPattern allows custom redaction regexes specified either as a plain string
// or as an object {"name": "CUSTOM", "pattern": "..."}.
type ExtraPattern struct {
	Name    string `json:"name,omitempty"`
	Pattern string `json:"pattern"`
}

func (e *ExtraPattern) UnmarshalJSON(data []byte) error {
	var plain string
	if err := json.Unmarshal(data, &plain); err == nil {
		e.Pattern = plain
		return nil
	}
	type alias ExtraPattern
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*e = ExtraPattern(obj)
	return nil
}

func (e ExtraPattern) MarshalJSON() ([]byte, error) {
	if e.Name == "" {
		return json.Marshal(e.Pattern)
	}
	type alias ExtraPattern
	return json.Marshal(alias(e))
}

// RedactorConfig configures the pre-upload secret redaction engine.
type RedactorConfig struct {
	Enabled           bool           `json:"enabled"`
	ExtraPatterns     []ExtraPattern `json:"extra_patterns"`
	WhitelistPatterns []string       `json:"whitelist_patterns"`
}

// Config is the persistent local daemon and MCP server configuration.
type Config struct {
	ServerURL           string                   `json:"server_url"`
	DeviceToken         string                   `json:"device_token"`
	DeviceName          string                   `json:"device_name"`
	DBPath              string                   `json:"db_path"`
	PollIntervalSeconds int                      `json:"poll_interval_seconds"`
	WatchWorkspaces     []string                 `json:"watch_workspaces"`
	ProjectBindings     map[string]string        `json:"project_bindings"`
	Adapters            map[string]AdapterConfig `json:"adapters"`
	Redactor            RedactorConfig           `json:"redactor"`
}

// DefaultConfigPath returns ~/.agentpulse/config.json.
func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".agentpulse", "config.json")
	}
	return filepath.Join(home, ".agentpulse", "config.json")
}

// DefaultDBPath returns ~/.agentpulse/local.db.
func DefaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".agentpulse", "local.db")
	}
	return filepath.Join(home, ".agentpulse", "local.db")
}

// DefaultAdapterWatchPaths returns OS-appropriate default watch paths for a given agent type.
func DefaultAdapterWatchPaths(agentType, goos string) []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "~"
	}
	join := filepath.Join
	if goos == "windows" {
		join = func(elem ...string) string {
			return strings.ReplaceAll(filepath.Join(elem...), "/", `\`)
		}
	}
	switch agentType {
	case AgentAntigravity:
		return []string{join(home, ".gemini", "antigravity", "brain")}
	case AgentClaudeCode:
		return []string{join(home, ".claude", "projects")}
	case AgentCodex:
		return []string{join(home, ".codex", "sessions")}
	default:
		return nil
	}
}

// DefaultConfig builds a Config populated with sensible defaults for the current OS.
func DefaultConfig() *Config {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = runtime.GOOS + "-dev"
	}
	return &Config{
		ServerURL:           "http://localhost:8080",
		DeviceToken:         "",
		DeviceName:          hostname,
		DBPath:              DefaultDBPath(),
		PollIntervalSeconds: 5,
		WatchWorkspaces:     []string{},
		ProjectBindings:     map[string]string{},
		Adapters: map[string]AdapterConfig{
			AgentAntigravity: {
				Enabled:    true,
				WatchPaths: DefaultAdapterWatchPaths(AgentAntigravity, runtime.GOOS),
			},
			AgentClaudeCode: {
				Enabled:    true,
				WatchPaths: DefaultAdapterWatchPaths(AgentClaudeCode, runtime.GOOS),
			},
			AgentCodex: {
				Enabled:    true,
				WatchPaths: DefaultAdapterWatchPaths(AgentCodex, runtime.GOOS),
			},
		},
		Redactor: RedactorConfig{
			Enabled:           true,
			ExtraPatterns:     []ExtraPattern{},
			WhitelistPatterns: []string{},
		},
	}
}

// Load reads and parses a Config JSON file, filling missing defaults gracefully.
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	path = ExpandPath(path)

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	cfg := DefaultConfig()
	// Reset adapters map before unmarshaling only if present in file; merge missing keys afterwards.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("decode config %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

// LoadOrDefault loads config from path, returning DefaultConfig if the file does not exist.
func LoadOrDefault(path string) (*Config, bool, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	path = ExpandPath(path)
	cfg, err := Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def := DefaultConfig()
			def.Normalize()
			return def, false, nil
		}
		return nil, false, err
	}
	return cfg, true, nil
}

// Save writes the configuration to path with restrictive permissions (0600 on Unix).
func (c *Config) Save(path string) error {
	if path == "" {
		path = DefaultConfigPath()
	}
	path = ExpandPath(path)
	c.Normalize()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// Normalize ensures defaults are populated and maps/slices are non-nil.
func (c *Config) Normalize() {
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	c.DeviceToken = strings.TrimSpace(c.DeviceToken)
	c.DeviceName = strings.TrimSpace(c.DeviceName)
	if c.DeviceName == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			c.DeviceName = h
		} else {
			c.DeviceName = runtime.GOOS + "-dev"
		}
	}
	if strings.TrimSpace(c.DBPath) == "" {
		c.DBPath = DefaultDBPath()
	} else {
		c.DBPath = ExpandPath(c.DBPath)
	}
	if c.PollIntervalSeconds <= 0 {
		c.PollIntervalSeconds = 5
	}
	if c.WatchWorkspaces == nil {
		c.WatchWorkspaces = []string{}
	}
	if c.ProjectBindings == nil {
		c.ProjectBindings = map[string]string{}
	}
	if c.Adapters == nil {
		c.Adapters = map[string]AdapterConfig{}
	}
	for _, agent := range []string{AgentAntigravity, AgentClaudeCode, AgentCodex} {
		if _, ok := c.Adapters[agent]; !ok {
			c.Adapters[agent] = AdapterConfig{
				Enabled:    true,
				WatchPaths: DefaultAdapterWatchPaths(agent, runtime.GOOS),
			}
		}
	}
	if c.Redactor.ExtraPatterns == nil {
		c.Redactor.ExtraPatterns = []ExtraPattern{}
	}
	if c.Redactor.WhitelistPatterns == nil {
		c.Redactor.WhitelistPatterns = []string{}
	}
}

// ResolveProjectBinding looks up a manually configured local_path -> project_id binding.
func (c *Config) ResolveProjectBinding(localPath string) string {
	if c == nil || len(c.ProjectBindings) == 0 || strings.TrimSpace(localPath) == "" {
		return ""
	}
	target := normalizeComparablePath(localPath)
	bestLen := -1
	bestID := ""
	for k, projectID := range c.ProjectBindings {
		if strings.TrimSpace(projectID) == "" {
			continue
		}
		normKey := normalizeComparablePath(ExpandPath(k))
		if normKey == "" {
			continue
		}
		if target == normKey {
			return projectID
		}
		// Match subdirectories of a bound workspace path (longest prefix wins).
		if strings.HasPrefix(target, normKey+"/") && len(normKey) > bestLen {
			bestLen = len(normKey)
			bestID = projectID
		}
	}
	return bestID
}

// ExpandPath expands leading "~/" or "~\" and environment variables in a filesystem path.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	return filepath.Clean(p)
}

func normalizeComparablePath(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	cleaned := filepath.Clean(p)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	slashed := filepath.ToSlash(cleaned)
	slashed = strings.TrimRight(slashed, "/")
	if runtime.GOOS == "windows" {
		slashed = strings.ToLower(slashed)
	}
	return slashed
}
