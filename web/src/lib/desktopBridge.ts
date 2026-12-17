import {
  TAURI_COMMANDS,
  type DaemonRuntimeStatus,
  type DesktopDaemonAction,
  type LocalDaemonConfig,
  type LocalGitRepoInfo,
  type MCPSnippets,
  type PickDirectoryResult,
} from '@shared/contracts';

export interface TauriInternalsLike {
  invoke: <T = unknown>(cmd: string, args?: Record<string, unknown>) => Promise<T>;
}

declare global {
  interface Window {
    __TAURI_INTERNALS__?: TauriInternalsLike;
  }
}

export class DesktopUnavailableError extends Error {
  constructor(command: string) {
    super(`Tauri 桌面运行时不可用，无法调用命令 ${command}`);
    this.name = 'DesktopUnavailableError';
  }
}

export function isTauriDesktop(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.__TAURI_INTERNALS__ !== 'undefined' &&
    typeof window.__TAURI_INTERNALS__?.invoke === 'function'
  );
}

async function invokeDesktop<T>(command: string, args: Record<string, unknown> = {}): Promise<T> {
  if (!isTauriDesktop()) {
    throw new DesktopUnavailableError(command);
  }
  return window.__TAURI_INTERNALS__!.invoke<T>(command, args);
}

export function generateBrowserMCPSnippets(
  binaryPath = '/usr/local/bin/agentpulse',
  configPath = '~/.agentpulse/config.json',
): MCPSnippets {
  const escapedBin = binaryPath.replace(/\\/g, '\\\\');
  const escapedCfg = configPath.replace(/\\/g, '\\\\');

  const antigravityJson = JSON.stringify(
    {
      mcpServers: {
        agentpulse: {
          command: binaryPath,
          args: ['mcp', '--config', configPath],
        },
      },
    },
    null,
    2,
  );

  const claudeCodeJson = JSON.stringify(
    {
      mcpServers: {
        agentpulse: {
          type: 'stdio',
          command: binaryPath,
          args: ['mcp', '--config', configPath],
        },
      },
    },
    null,
    2,
  );

  const claudeCodeCli = `claude mcp add agentpulse -- "${binaryPath}" mcp --config "${configPath}"`;

  const codexToml = [
    '[mcp_servers.agentpulse]',
    `command = "${escapedBin}"`,
    `args = ["mcp", "--config", "${escapedCfg}"]`,
  ].join('\n');

  return {
    binary_path: binaryPath,
    config_path: configPath,
    antigravity_json: antigravityJson,
    claude_code_json: claudeCodeJson,
    claude_code_cli: claudeCodeCli,
    codex_toml: codexToml,
  };
}

export const desktopBridge = {
  isDesktop: isTauriDesktop,

  async getDaemonStatus(): Promise<DaemonRuntimeStatus> {
    return invokeDesktop<DaemonRuntimeStatus>(TAURI_COMMANDS.GET_DAEMON_STATUS, {});
  },

  async tryGetDaemonStatus(): Promise<DaemonRuntimeStatus | null> {
    if (!isTauriDesktop()) return null;
    return this.getDaemonStatus();
  },

  async loadLocalConfig(): Promise<LocalDaemonConfig> {
    return invokeDesktop<LocalDaemonConfig>(TAURI_COMMANDS.LOAD_LOCAL_CONFIG, {});
  },

  async saveLocalConfig(
    config: LocalDaemonConfig,
    restartDaemon = true,
  ): Promise<DaemonRuntimeStatus> {
    return invokeDesktop<DaemonRuntimeStatus>(TAURI_COMMANDS.SAVE_LOCAL_CONFIG, {
      config,
      restartDaemon,
    });
  },

  async controlDaemon(action: DesktopDaemonAction): Promise<DaemonRuntimeStatus> {
    return invokeDesktop<DaemonRuntimeStatus>(TAURI_COMMANDS.CONTROL_DAEMON, { action });
  },

  async getMCPSnippets(fallbackBinary?: string, fallbackConfig?: string): Promise<MCPSnippets> {
    if (!isTauriDesktop()) {
      return generateBrowserMCPSnippets(fallbackBinary, fallbackConfig);
    }
    return invokeDesktop<MCPSnippets>(TAURI_COMMANDS.GET_MCP_SNIPPETS, {});
  },

  async setAutostart(enabled: boolean): Promise<{ enabled: boolean }> {
    return invokeDesktop<{ enabled: boolean }>(TAURI_COMMANDS.SET_AUTOSTART, { enabled });
  },

  async pickDirectory(title?: string): Promise<PickDirectoryResult> {
    return invokeDesktop<PickDirectoryResult>(
      TAURI_COMMANDS.PICK_DIRECTORY,
      title ? { title } : {},
    );
  },

  async inspectGitRepo(path: string): Promise<LocalGitRepoInfo> {
    return invokeDesktop<LocalGitRepoInfo>(TAURI_COMMANDS.INSPECT_GIT_REPO, { path });
  },

  async scanGitRepos(rootPath: string, maxDepth = 2): Promise<LocalGitRepoInfo[]> {
    return invokeDesktop<LocalGitRepoInfo[]>(TAURI_COMMANDS.SCAN_GIT_REPOS, {
      rootPath,
      maxDepth,
    });
  },
};
