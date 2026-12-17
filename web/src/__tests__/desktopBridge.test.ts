import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  TAURI_COMMANDS,
  type DaemonRuntimeStatus,
  type LocalDaemonConfig,
  type MCPSnippets,
} from '@shared/contracts';
import { desktopBridge, DesktopUnavailableError } from '@/lib/desktopBridge';

describe('desktopBridge dual-mode behavior (Browser vs Tauri v2)', () => {
  afterEach(() => {
    delete window.__TAURI_INTERNALS__;
    vi.restoreAllMocks();
  });

  it('handles browser mode cleanly without __TAURI_INTERNALS__', async () => {
    delete window.__TAURI_INTERNALS__;

    expect(desktopBridge.isDesktop()).toBe(false);
    await expect(desktopBridge.tryGetDaemonStatus()).resolves.toBeNull();
    await expect(desktopBridge.getDaemonStatus()).rejects.toBeInstanceOf(DesktopUnavailableError);
    await expect(desktopBridge.controlDaemon('sync_now')).rejects.toBeInstanceOf(
      DesktopUnavailableError,
    );
    await expect(desktopBridge.setAutostart(true)).rejects.toBeInstanceOf(DesktopUnavailableError);

    const snippets = await desktopBridge.getMCPSnippets(
      '/opt/agentpulse/bin/agentpulse',
      '/home/dev/.agentpulse/config.json',
    );
    expect(snippets.binary_path).toBe('/opt/agentpulse/bin/agentpulse');
    expect(snippets.antigravity_json).toContain('/opt/agentpulse/bin/agentpulse');
    expect(snippets.claude_code_cli).toContain('claude mcp add agentpulse');
    expect(snippets.codex_toml).toContain('[mcp_servers.agentpulse]');
  });

  it('invokes all 6 frozen TAURI_COMMANDS when window.__TAURI_INTERNALS__ is present', async () => {
    const mockStatus: DaemonRuntimeStatus = {
      running: true,
      watcher_enabled: true,
      sync_state: 'synced',
      pending_outbox: 0,
      tracked_files: 12,
      server_url: 'https://pulse.local',
      device_name: 'win-workstation',
      token_configured: true,
      last_sync_at: '2026-12-17T05:00:00Z',
      autostart_enabled: true,
      config_path: 'C:\\Users\\dev\\.agentpulse\\config.json',
      binary_path: 'C:\\Program Files\\AgentPulse\\agentpulse.exe',
    };

    const mockConfig: LocalDaemonConfig = {
      server_url: 'https://pulse.local',
      device_token: 'ap_dev_abcdef',
      device_name: 'win-workstation',
      db_path: 'C:\\Users\\dev\\.agentpulse\\local.db',
      poll_interval_seconds: 15,
      watch_workspaces: ['C:\\Projects\\AgentPulse'],
      project_bindings: {},
      adapters: {
        antigravity: { enabled: true, watch_paths: ['C:\\Users\\dev\\.gemini\\antigravity\\brain'] },
        claude_code: { enabled: true, watch_paths: ['C:\\Users\\dev\\.claude\\projects'] },
        codex: { enabled: true, watch_paths: ['C:\\Users\\dev\\.codex\\sessions'] },
      },
      redactor: {
        enabled: true,
        extra_patterns: [],
        whitelist_patterns: [],
      },
    };

    const mockSnippets: MCPSnippets = {
      binary_path: mockStatus.binary_path,
      config_path: mockStatus.config_path,
      antigravity_json: '{"mcpServers":{}}',
      claude_code_json: '{"mcpServers":{}}',
      claude_code_cli: 'claude mcp add agentpulse',
      codex_toml: '[mcp_servers.agentpulse]',
    };

    const invokeMock = vi.fn(async (cmd: string) => {
      switch (cmd) {
        case TAURI_COMMANDS.GET_DAEMON_STATUS:
          return mockStatus;
        case TAURI_COMMANDS.LOAD_LOCAL_CONFIG:
          return mockConfig;
        case TAURI_COMMANDS.SAVE_LOCAL_CONFIG:
          return { ...mockStatus, sync_state: 'syncing' as const };
        case TAURI_COMMANDS.CONTROL_DAEMON:
          return { ...mockStatus, pending_outbox: 0 };
        case TAURI_COMMANDS.GET_MCP_SNIPPETS:
          return mockSnippets;
        case TAURI_COMMANDS.SET_AUTOSTART:
          return { enabled: false };
        default:
          throw new Error(`Unexpected command: ${cmd}`);
      }
    });

    window.__TAURI_INTERNALS__ = { invoke: invokeMock as Window['__TAURI_INTERNALS__'] extends infer T ? T extends { invoke: infer I } ? I : never : never };

    expect(desktopBridge.isDesktop()).toBe(true);

    const status = await desktopBridge.getDaemonStatus();
    expect(status.running).toBe(true);
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.GET_DAEMON_STATUS, {});

    const cfg = await desktopBridge.loadLocalConfig();
    expect(cfg.device_name).toBe('win-workstation');
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.LOAD_LOCAL_CONFIG, {});

    const afterSave = await desktopBridge.saveLocalConfig(cfg, true);
    expect(afterSave.sync_state).toBe('syncing');
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.SAVE_LOCAL_CONFIG, {
      config: cfg,
      restartDaemon: true,
    });

    await desktopBridge.controlDaemon('sync_now');
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.CONTROL_DAEMON, {
      action: 'sync_now',
    });

    const snippets = await desktopBridge.getMCPSnippets();
    expect(snippets.binary_path).toBe(mockStatus.binary_path);
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.GET_MCP_SNIPPETS, {});

    const autostart = await desktopBridge.setAutostart(false);
    expect(autostart).toEqual({ enabled: false });
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.SET_AUTOSTART, { enabled: false });
  });
});
