package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/agentpulse/agent-daemon/internal/config"
	"github.com/agentpulse/agent-daemon/internal/daemon"
	"github.com/agentpulse/agent-daemon/internal/mcp"
	"github.com/agentpulse/agent-daemon/internal/outbox"
	"github.com/agentpulse/agent-daemon/internal/redactor"
	"github.com/agentpulse/agent-daemon/internal/syncclient"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "init":
		err = runInit(args)
	case "daemon":
		err = runDaemon(args)
	case "mcp":
		err = runMCP(args)
	case "sync":
		err = runSync(args)
	case "status":
		err = runStatus(args)
	case "mcp-config":
		err = runMCPConfig(args)
	case "version", "--version", "-v":
		fmt.Printf("agentpulse %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	case "help", "--help", "-h":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand: %s\n\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `AgentPulse Local Daemon & Unified MCP Server (v%s)

Usage:
  agentpulse <command> [flags]

Commands:
  init        Initialize or update local config JSON with OS default watch paths
  daemon      Run background log collector, redactor, outbox flusher, and catalog sync
  mcp         Run stdio JSON-RPC 2.0 unified MCP server (for Antigravity, Claude Code, Codex)
  sync        Trigger one immediate scan + push + pull cycle
  status      Show local daemon config, outbox queue, tracked files, and cache stats
  mcp-config  Print copy-pasteable MCP config snippets for Antigravity, Claude Code, and Codex
  version     Print binary version

Run "agentpulse <command> -h" for command-specific flags.
`, version)
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	serverURL := fs.String("server", "", "AgentPulse server base URL (e.g. https://pulse.example.com)")
	token := fs.String("token", "", "Device token (ap_dev_...)")
	deviceName := fs.String("device-name", "", "Human-readable device name")
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path")
	dbPath := fs.String("db", "", "Local SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedCfgPath := config.ExpandPath(*cfgPath)
	cfg, existed, err := config.LoadOrDefault(resolvedCfgPath)
	if err != nil {
		return err
	}

	if strings.TrimSpace(*serverURL) != "" {
		cfg.ServerURL = strings.TrimSpace(*serverURL)
	}
	if strings.TrimSpace(*token) != "" {
		cfg.DeviceToken = strings.TrimSpace(*token)
	}
	if strings.TrimSpace(*deviceName) != "" {
		cfg.DeviceName = strings.TrimSpace(*deviceName)
	}
	if strings.TrimSpace(*dbPath) != "" {
		cfg.DBPath = config.ExpandPath(*dbPath)
	}

	if err := cfg.Save(resolvedCfgPath); err != nil {
		return err
	}

	action := "Created"
	if existed {
		action = "Updated"
	}
	fmt.Printf("%s config: %s\n", action, resolvedCfgPath)
	fmt.Printf("  Server URL:  %s\n", cfg.ServerURL)
	fmt.Printf("  Device Name: %s\n", cfg.DeviceName)
	fmt.Printf("  Local DB:    %s\n", cfg.DBPath)
	fmt.Println("  Watch Paths:")
	for _, agent := range []string{config.AgentAntigravity, config.AgentClaudeCode, config.AgentCodex} {
		ac := cfg.Adapters[agent]
		fmt.Printf("    - %-12s enabled=%v paths=%v\n", agent, ac.Enabled, ac.WatchPaths)
	}
	return nil
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path")
	intervalFlag := fs.Duration("interval", 0, "Polling interval (e.g. 5s); defaults to config poll_interval_seconds or 5s")
	once := fs.Bool("once", false, "Run a single scan+push+pull cycle and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, _, err := config.LoadOrDefault(*cfgPath)
	if err != nil {
		return err
	}

	store, err := outbox.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	red, err := redactor.New(&cfg.Redactor)
	if err != nil {
		return err
	}

	client := syncclient.New(cfg.ServerURL, cfg.DeviceToken)
	logger := log.New(os.Stderr, "", log.LstdFlags)
	d := daemon.New(cfg, store, client, red, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *once {
		report, err := d.RunOnce(ctx)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}

	interval := *intervalFlag
	if interval <= 0 {
		interval = time.Duration(cfg.PollIntervalSeconds) * time.Second
		if interval <= 0 {
			interval = 5 * time.Second
		}
	}

	logger.Printf("[agentpulse] daemon started (device=%s server=%s interval=%s db=%s)",
		cfg.DeviceName, cfg.ServerURL, interval, cfg.DBPath)
	err = d.RunLoop(ctx, interval)
	if errors.Is(err, context.Canceled) {
		logger.Printf("[agentpulse] daemon stopped gracefully")
		return nil
	}
	return err
}

func runSync(args []string) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path")
	forceRetry := fs.Bool("force", true, "Immediately retry any backed-off outbox items")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, _, err := config.LoadOrDefault(*cfgPath)
	if err != nil {
		return err
	}

	store, err := outbox.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	if *forceRetry {
		_ = store.ResetOutboxBackoff(time.Now().UTC())
	}

	red, err := redactor.New(&cfg.Redactor)
	if err != nil {
		return err
	}

	client := syncclient.New(cfg.ServerURL, cfg.DeviceToken)
	logger := log.New(os.Stderr, "", log.LstdFlags)
	d := daemon.New(cfg, store, client, red, logger)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	report, err := d.RunOnce(ctx)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, _, err := config.LoadOrDefault(*cfgPath)
	if err != nil {
		return err
	}

	store, err := outbox.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	red, err := redactor.New(&cfg.Redactor)
	if err != nil {
		return err
	}

	client := syncclient.New(cfg.ServerURL, cfg.DeviceToken)
	// Strictly log diagnostics to os.Stderr; os.Stdout is reserved exclusively for JSON-RPC 2.0 messages.
	srv := mcp.New(cfg, store, client, red, os.Stderr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.ServeStdio(ctx, os.Stdin, os.Stdout); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path")
	asJSON := fs.Bool("json", false, "Output status as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedCfgPath := config.ExpandPath(*cfgPath)
	cfg, existed, err := config.LoadOrDefault(resolvedCfgPath)
	if err != nil {
		return err
	}

	store, err := outbox.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()

	stats, err := store.GetStats()
	if err != nil {
		return err
	}

	if *asJSON {
		out := map[string]any{
			"config_path":   resolvedCfgPath,
			"config_exists": existed,
			"server_url":    cfg.ServerURL,
			"device_name":   cfg.DeviceName,
			"token_set":     cfg.DeviceToken != "",
			"db_path":       cfg.DBPath,
			"stats":         stats,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}

	fmt.Printf("AgentPulse Daemon Status (v%s)\n", version)
	fmt.Printf("  Config Path:       %s (exists=%v)\n", resolvedCfgPath, existed)
	fmt.Printf("  Server URL:        %s\n", cfg.ServerURL)
	fmt.Printf("  Device Name:       %s\n", cfg.DeviceName)
	fmt.Printf("  Device Token Set:  %v\n", cfg.DeviceToken != "")
	fmt.Printf("  Local SQLite DB:   %s\n", cfg.DBPath)
	fmt.Printf("  Pending Outbox:    %d\n", stats.PendingOutbox)
	fmt.Printf("  Tracked Log Files: %d\n", stats.TrackedFiles)
	fmt.Printf("  Cached Projects:   %d\n", stats.CachedProjects)
	fmt.Printf("  Cached Milestones: %d\n", stats.CachedMilestones)
	fmt.Printf("  Cached Tasks:      %d\n", stats.CachedTasks)
	fmt.Printf("  Cached Handoffs:   %d\n", stats.CachedHandoffs)
	fmt.Printf("  Cached Sessions:   %d\n", stats.CachedSessions)
	if stats.DeviceID != "" {
		fmt.Printf("  Server Device ID:  %s\n", stats.DeviceID)
	}
	if stats.LastSyncAt != "" {
		fmt.Printf("  Last Sync Push:    %s\n", stats.LastSyncAt)
	}
	if stats.LastPullAt != "" {
		fmt.Printf("  Last Sync Pull:    %s\n", stats.LastPullAt)
	}
	return nil
}

func runMCPConfig(args []string) error {
	fs := flag.NewFlagSet("mcp-config", flag.ContinueOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath(), "Config file path passed to `agentpulse mcp`")
	binOverride := fs.String("binary", "", "Path to agentpulse executable (defaults to current binary)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	binPath := strings.TrimSpace(*binOverride)
	if binPath == "" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				binPath = resolved
			} else {
				binPath = exe
			}
		} else {
			binPath = "agentpulse"
		}
	}
	resolvedCfg := config.ExpandPath(*cfgPath)

	mcpArgs := []string{"mcp", "--config", resolvedCfg}

	jsonEntry := map[string]any{
		"mcpServers": map[string]any{
			"agentpulse": map[string]any{
				"command": binPath,
				"args":    mcpArgs,
			},
		},
	}
	jsonBytes, _ := json.MarshalIndent(jsonEntry, "", "  ")

	// Escape backslashes cleanly for TOML double-quoted strings.
	tomlEscape := func(s string) string {
		return strings.ReplaceAll(s, `\`, `\\`)
	}

	fmt.Println("=== 1. Antigravity (~/.gemini/antigravity/mcp_config.json) ===")
	fmt.Println(string(jsonBytes))
	fmt.Println()
	fmt.Println("=== 2. Claude Code (~/.claude.json or project .mcp.json) ===")
	fmt.Println(string(jsonBytes))
	fmt.Printf("\n# Or register via Claude Code CLI:\nclaude mcp add agentpulse -- \"%s\" mcp --config \"%s\"\n\n", binPath, resolvedCfg)
	fmt.Println("=== 3. Codex CLI (~/.codex/config.toml) ===")
	fmt.Printf("[mcp_servers.agentpulse]\ncommand = \"%s\"\nargs = [\"mcp\", \"--config\", \"%s\"]\n",
		tomlEscape(binPath), tomlEscape(resolvedCfg))

	return nil
}
