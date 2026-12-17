import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  TAURI_COMMANDS,
  type DaemonRuntimeStatus,
  type LocalDaemonConfig,
  type LocalGitRepoInfo,
  type MCPSnippets,
} from '@shared/contracts';
import { desktopBridge, DesktopUnavailableError } from '@/lib/desktopBridge';
import {
  normalizeWorkspacePathKey,
  parseGitConfigText,
  parseGitRepoInput,
} from '@/lib/gitRepo';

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
    await expect(desktopBridge.pickDirectory()).rejects.toBeInstanceOf(DesktopUnavailableError);
    await expect(desktopBridge.inspectGitRepo('/tmp/repo')).rejects.toBeInstanceOf(
      DesktopUnavailableError,
    );
    await expect(desktopBridge.scanGitRepos('/tmp')).rejects.toBeInstanceOf(
      DesktopUnavailableError,
    );

    const snippets = await desktopBridge.getMCPSnippets(
      '/opt/agentpulse/bin/agentpulse',
      '/home/dev/.agentpulse/config.json',
    );
    expect(snippets.binary_path).toBe('/opt/agentpulse/bin/agentpulse');
    expect(snippets.antigravity_json).toContain('/opt/agentpulse/bin/agentpulse');
    expect(snippets.claude_code_cli).toContain('claude mcp add agentpulse');
    expect(snippets.codex_toml).toContain('[mcp_servers.agentpulse]');
  });

  it('invokes all 9 frozen TAURI_COMMANDS when window.__TAURI_INTERNALS__ is present', async () => {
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

    const mockGitInfo: LocalGitRepoInfo = {
      is_git_repo: true,
      repo_root: 'C:\\Projects\\AgentPulse',
      remote_url: 'git@github.com:KrisDev/AgentPulse.git',
      fingerprint: 'github.com/krisdev/agentpulse',
      repo_name: 'AgentPulse',
      branch: 'main',
      head_commit: 'abc1234',
      is_dirty: false,
      touched_files: [],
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
        case TAURI_COMMANDS.PICK_DIRECTORY:
          return { path: 'C:\\Projects\\AgentPulse' };
        case TAURI_COMMANDS.INSPECT_GIT_REPO:
          return mockGitInfo;
        case TAURI_COMMANDS.SCAN_GIT_REPOS:
          return [mockGitInfo];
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

    const picked = await desktopBridge.pickDirectory('选择目录');
    expect(picked.path).toBe('C:\\Projects\\AgentPulse');
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.PICK_DIRECTORY, { title: '选择目录' });

    const inspected = await desktopBridge.inspectGitRepo('C:\\Projects\\AgentPulse');
    expect(inspected.fingerprint).toBe('github.com/krisdev/agentpulse');
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.INSPECT_GIT_REPO, {
      path: 'C:\\Projects\\AgentPulse',
    });

    const scanned = await desktopBridge.scanGitRepos('C:\\Projects', 2);
    expect(scanned).toHaveLength(1);
    expect(invokeMock).toHaveBeenCalledWith(TAURI_COMMANDS.SCAN_GIT_REPOS, {
      rootPath: 'C:\\Projects',
      maxDepth: 2,
    });
  });
});

describe('gitRepo URL and .git/config auto-recognition', () => {
  it('normalizes HTTPS, SSH, web browser URLs, git clone commands, and root hashes', () => {
    expect(parseGitRepoInput('git@github.com:KrisDev/AgentPulse.git')).toMatchObject({
      fingerprint: 'github.com/krisdev/agentpulse',
      repoName: 'AgentPulse',
      normalizedFromUrl: true,
    });
    expect(
      parseGitRepoInput('https://github.com/KrisDev/AgentPulse/tree/main?tab=readme#top'),
    ).toMatchObject({
      fingerprint: 'github.com/krisdev/agentpulse',
      repoName: 'AgentPulse',
      normalizedFromUrl: true,
    });
    expect(
      parseGitRepoInput('https://gitlab.com/Org/SubGroup/CoreApp/-/merge_requests/9'),
    ).toMatchObject({
      fingerprint: 'gitlab.com/org/subgroup/coreapp',
      repoName: 'CoreApp',
    });
    expect(
      parseGitRepoInput('git clone --depth 1 -b dev ssh://git@gitlab.local:2222/Team/Tool.git dir'),
    ).toMatchObject({
      fingerprint: 'gitlab.local/team/tool',
      repoName: 'Tool',
    });
    expect(parseGitRepoInput('root:ABCDEF123456')).toMatchObject({
      fingerprint: 'root:abcdef123456',
      isRootHash: true,
    });
  });

  it('extracts preferred origin remote from local .git/config text', () => {
    const sampleConfig = `
[core]
\trepositoryformatversion = 0
[remote "upstream"]
\turl = https://github.com/Upstream/Demo.git
[remote "origin"]
\turl = git@github.com:KrisDev/AgentPulse.git # primary
\tfetch = +refs/heads/*:refs/remotes/origin/*
`;
    const result = parseGitConfigText(sampleConfig);
    expect(result).not.toBeNull();
    expect(result?.remoteName).toBe('origin');
    expect(result?.parsed.fingerprint).toBe('github.com/krisdev/agentpulse');
    expect(result?.parsed.repoName).toBe('AgentPulse');
  });

  it('normalizes workspace path keys across slashes and Windows drive casing', () => {
    expect(normalizeWorkspacePathKey('E:\\Projects\\AgentPulse\\')).toBe(
      normalizeWorkspacePathKey('e:/projects/agentpulse'),
    );
    expect(normalizeWorkspacePathKey('/home/dev/repo/')).toBe('/home/dev/repo');
  });
});
