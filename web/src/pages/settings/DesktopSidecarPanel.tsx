import React, { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Cpu,
  FolderPlus,
  Play,
  Power,
  RefreshCw,
  RotateCw,
  Save,
  Shield,
  Sliders,
  Square,
  Zap,
} from 'lucide-react';
import type { DesktopDaemonAction, LocalDaemonConfig } from '@shared/contracts';
import { desktopBridge } from '@/lib/desktopBridge';
import { formatRelativeTime } from '@/lib/format';
import { normalizeWorkspacePathKey } from '@/lib/gitRepo';
import { useApp } from '@/context/AppContext';

interface DesktopSidecarPanelProps {
  injectedToken?: string | null;
  onTokenConsumed?: () => void;
}

const SYNC_STATE_STYLE: Record<string, { label: string; cls: string }> = {
  synced: { label: '已同步 (synced)', cls: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400' },
  syncing: { label: '同步中 (syncing)', cls: 'bg-sky-500/15 text-sky-600 dark:text-sky-300' },
  offline_pending: { label: '离线缓冲 (offline_pending)', cls: 'bg-amber-500/15 text-amber-700 dark:text-amber-300' },
  error: { label: '同步异常 (error)', cls: 'bg-rose-500/15 text-rose-600 dark:text-rose-400' },
  stopped: { label: '已停止 (stopped)', cls: 'bg-slate-500/15 text-slate-600 dark:text-slate-400' },
};

function linesToArray(raw: string): string[] {
  return raw
    .split('\n')
    .map((s) => s.trim())
    .filter(Boolean);
}

export const DesktopSidecarPanel: React.FC<DesktopSidecarPanelProps> = ({
  injectedToken,
  onTokenConsumed,
}) => {
  const queryClient = useQueryClient();
  const { pushToast, serverBaseUrl } = useApp();

  const [configOpen, setConfigOpen] = useState(false);
  const [draft, setDraft] = useState<LocalDaemonConfig | null>(null);
  const [restartAfterSave, setRestartAfterSave] = useState(true);
  const [workspacesText, setWorkspacesText] = useState('');
  const [extraPatternsText, setExtraPatternsText] = useState('');
  const [whitelistText, setWhitelistText] = useState('');

  const statusQuery = useQuery({
    queryKey: ['desktop-daemon-status'],
    queryFn: () => desktopBridge.getDaemonStatus(),
    refetchInterval: 8_000,
  });

  const configQuery = useQuery({
    queryKey: ['desktop-local-config'],
    queryFn: () => desktopBridge.loadLocalConfig(),
  });

  useEffect(() => {
    if (!configQuery.data) return;
    const cfg = configQuery.data;
    setDraft(cfg);
    setWorkspacesText((cfg.watch_workspaces ?? []).join('\n'));
    setExtraPatternsText(
      (cfg.redactor?.extra_patterns ?? [])
        .map((p) => (p.name ? `${p.name}=${p.pattern}` : p.pattern))
        .join('\n'),
    );
    setWhitelistText((cfg.redactor?.whitelist_patterns ?? []).join('\n'));
    if (!cfg.device_token) {
      setConfigOpen(true);
    }
  }, [configQuery.data]);

  useEffect(() => {
    if (injectedToken && draft) {
      setDraft((prev) =>
        prev
          ? {
              ...prev,
              device_token: injectedToken,
              server_url: prev.server_url || serverBaseUrl || window.location.origin,
            }
          : prev,
      );
      setConfigOpen(true);
      onTokenConsumed?.();
    }
  }, [injectedToken, draft, serverBaseUrl, onTokenConsumed]);

  const controlMutation = useMutation({
    mutationFn: (action: DesktopDaemonAction) => desktopBridge.controlDaemon(action),
    onSuccess: (nextStatus, action) => {
      queryClient.setQueryData(['desktop-daemon-status'], nextStatus);
      pushToast('success', `Sidecar 指令 ${action} 已执行`, `当前状态：${nextStatus.sync_state}`);
    },
    onError: (err: Error) => pushToast('error', '控制 Sidecar 失败', err.message),
  });

  const autostartMutation = useMutation({
    mutationFn: (enabled: boolean) => desktopBridge.setAutostart(enabled),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['desktop-daemon-status'] });
      pushToast('success', res.enabled ? '已开启系统开机自启' : '已关闭系统开机自启');
    },
    onError: (err: Error) => pushToast('error', '切换开机自启失败', err.message),
  });

  const saveConfigMutation = useMutation({
    mutationFn: async () => {
      if (!draft) throw new Error('配置尚未加载');
      const extraPatterns = linesToArray(extraPatternsText).map((line) => {
        const eqIdx = line.indexOf('=');
        if (eqIdx > 0) {
          return { name: line.slice(0, eqIdx).trim(), pattern: line.slice(eqIdx + 1).trim() };
        }
        return { pattern: line };
      });
      const nextCfg: LocalDaemonConfig = {
        ...draft,
        watch_workspaces: linesToArray(workspacesText),
        redactor: {
          ...draft.redactor,
          extra_patterns: extraPatterns,
          whitelist_patterns: linesToArray(whitelistText),
        },
      };
      return desktopBridge.saveLocalConfig(nextCfg, restartAfterSave);
    },
    onSuccess: (nextStatus) => {
      queryClient.setQueryData(['desktop-daemon-status'], nextStatus);
      void queryClient.invalidateQueries({ queryKey: ['desktop-local-config'] });
      void queryClient.invalidateQueries({ queryKey: ['mcp-snippets'] });
      pushToast('success', '本机守护进程配置已保存', restartAfterSave ? 'Sidecar 已热重启' : undefined);
    },
    onError: (err: Error) => pushToast('error', '保存本机配置失败', err.message),
  });

  const status = statusQuery.data;
  const syncBadge = SYNC_STATE_STYLE[status?.sync_state ?? 'stopped'] ?? SYNC_STATE_STYLE.stopped;

  const updateAdapter = (agentKey: string, patch: { enabled?: boolean; watch_paths?: string[] }) => {
    setDraft((prev) => {
      if (!prev) return prev;
      const cur = prev.adapters?.[agentKey] ?? { enabled: true, watch_paths: [] };
      return {
        ...prev,
        adapters: {
          ...prev.adapters,
          [agentKey]: { ...cur, ...patch },
        },
      };
    });
  };

  const handleAddWorkspaceFolder = async () => {
    try {
      const picked = await desktopBridge.pickDirectory('选择要监听的本地 Git 仓库或工作目录');
      if (!picked.path) return;
      const existing = linesToArray(workspacesText);
      const existingKeys = new Set(existing.map(normalizeWorkspacePathKey));
      if (existingKeys.has(normalizeWorkspacePathKey(picked.path))) {
        pushToast('info', '该目录已在监听列表中', picked.path);
        return;
      }
      setWorkspacesText([...existing, picked.path].join('\n'));
      pushToast('success', '已添加监听目录', '请点击下方「保存本机配置」生效');
    } catch (err) {
      pushToast('error', '选择本地目录失败', (err as Error).message);
    }
  };

  return (
    <section className="ap-card border-sky-500/35 p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-2">
            <Cpu className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-bold text-slate-900 dark:text-white">
              Tauri 桌面端 · 本地 Go Sidecar 守护进程控制台
            </h3>
            <span className={`rounded-full px-2 py-0.5 text-[11px] font-semibold ${syncBadge.cls}`}>
              {syncBadge.label}
            </span>
          </div>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            自动托管本机 Agent 日志监听、本地脱敏、离线 Outbox 补传与 MCP 路径生成
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            disabled={controlMutation.isPending}
            onClick={() => controlMutation.mutate('sync_now')}
            className="ap-btn-primary py-1.5 px-2.5 text-xs"
          >
            <Zap className="h-3.5 w-3.5" />
            立即同步
          </button>
          <button
            type="button"
            disabled={controlMutation.isPending || status?.running}
            onClick={() => controlMutation.mutate('start')}
            className="ap-btn-secondary py-1.5 px-2.5 text-xs"
          >
            <Play className="h-3.5 w-3.5 text-emerald-500" />
            启动
          </button>
          <button
            type="button"
            disabled={controlMutation.isPending}
            onClick={() => controlMutation.mutate('restart')}
            className="ap-btn-secondary py-1.5 px-2.5 text-xs"
          >
            <RotateCw className="h-3.5 w-3.5" />
            重启
          </button>
          <button
            type="button"
            disabled={controlMutation.isPending || !status?.running}
            onClick={() => controlMutation.mutate('stop')}
            className="ap-btn-danger py-1.5 px-2.5 text-xs"
          >
            <Square className="h-3.5 w-3.5" />
            停止
          </button>
        </div>
      </div>

      {/* Status Metrics Grid */}
      {status && (
        <div className="mt-3.5 grid grid-cols-2 gap-2.5 sm:grid-cols-4">
          <div className="ap-card-subtle p-2.5">
            <div className="text-[10px] text-slate-400">运行态 / 监听</div>
            <div className="mt-0.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
              {status.running ? '运行中' : '已停止'} · {status.tracked_files} 个会话文件
            </div>
          </div>
          <div className="ap-card-subtle p-2.5">
            <div className="text-[10px] text-slate-400">离线待补传 Outbox</div>
            <div className="mt-0.5 font-mono text-xs font-semibold text-slate-800 dark:text-slate-100">
              {status.pending_outbox} 条 · Token {status.token_configured ? '已配置' : '未配置'}
            </div>
          </div>
          <div className="ap-card-subtle p-2.5">
            <div className="text-[10px] text-slate-400">上次成功同步</div>
            <div className="mt-0.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
              {formatRelativeTime(status.last_sync_at)}
            </div>
          </div>
          <div className="ap-card-subtle flex items-center justify-between p-2.5">
            <div>
              <div className="text-[10px] text-slate-400">系统开机自启</div>
              <div className="mt-0.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
                {status.autostart_enabled ? '已启用' : '未启用'}
              </div>
            </div>
            <button
              type="button"
              disabled={autostartMutation.isPending}
              onClick={() => autostartMutation.mutate(!status.autostart_enabled)}
              className={`inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] font-semibold transition ${
                status.autostart_enabled
                  ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                  : 'bg-slate-200 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
              }`}
            >
              <Power className="h-3 w-3" />
              {status.autostart_enabled ? '关闭' : '开启'}
            </button>
          </div>
        </div>
      )}

      {status?.last_error && (
        <div className="mt-2.5 rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 font-mono text-[11px] text-rose-600 dark:text-rose-400">
          最近错误：{status.last_error}
        </div>
      )}

      {status && (
        <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400">
          <div className="flex flex-wrap gap-3 font-mono">
            <span>配置：{status.config_path}</span>
            <span>二进制：{status.binary_path}</span>
          </div>
          <button
            type="button"
            onClick={() => setConfigOpen((v) => !v)}
            className="inline-flex items-center gap-1 font-sans font-semibold text-sky-600 hover:underline dark:text-sky-400"
          >
            <Sliders className="h-3.5 w-3.5" />
            {configOpen ? '收起本机配置向导' : '展开本机监听路径与脱敏向导'}
          </button>
        </div>
      )}

      {/* Local Daemon Config & First-Run Wizard */}
      {configOpen && draft && (
        <div className="mt-4 space-y-4 border-t border-slate-200 pt-4 dark:border-slate-800">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                中控服务端地址 (server_url)
              </label>
              <input
                type="url"
                value={draft.server_url}
                onChange={(e) => setDraft({ ...draft, server_url: e.target.value })}
                className="ap-input font-mono text-xs"
                placeholder="https://pulse.example.com"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                设备令牌 (device_token: ap_dev_...)
              </label>
              <input
                type="password"
                value={draft.device_token}
                onChange={(e) => setDraft({ ...draft, device_token: e.target.value })}
                className="ap-input font-mono text-xs"
                placeholder="在下方注册设备后一键填入"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                本机设备名 (device_name)
              </label>
              <input
                type="text"
                value={draft.device_name}
                onChange={(e) => setDraft({ ...draft, device_name: e.target.value })}
                className="ap-input text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                轮询同步间隔（秒）
              </label>
              <input
                type="number"
                min={5}
                max={3600}
                value={draft.poll_interval_seconds}
                onChange={(e) =>
                  setDraft({ ...draft, poll_interval_seconds: Number(e.target.value) || 15 })
                }
                className="ap-input text-xs"
              />
            </div>
          </div>

          <div>
            <div className="mb-1 flex items-center justify-between gap-2">
              <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                本机监听工作目录（watch_workspaces，每行一个路径）
              </label>
              <button
                type="button"
                onClick={() => void handleAddWorkspaceFolder()}
                className="inline-flex items-center gap-1 text-[11px] font-medium text-sky-600 hover:underline dark:text-sky-400"
              >
                <FolderPlus className="h-3.5 w-3.5" />
                选择文件夹添加
              </button>
            </div>
            <textarea
              rows={2}
              value={workspacesText}
              onChange={(e) => setWorkspacesText(e.target.value)}
              className="ap-input font-mono text-xs"
            />
          </div>

          {/* 3 Agent Adapter Paths */}
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            {(['antigravity', 'claude_code', 'codex'] as const).map((key) => {
              const ad = draft.adapters?.[key] ?? { enabled: true, watch_paths: [] };
              return (
                <div key={key} className="ap-card-subtle p-3">
                  <label className="mb-2 flex items-center justify-between text-xs font-semibold text-slate-800 dark:text-slate-100">
                    <span className="font-mono">{key}</span>
                    <input
                      type="checkbox"
                      checked={ad.enabled}
                      onChange={(e) => updateAdapter(key, { enabled: e.target.checked })}
                      className="h-4 w-4 accent-sky-600"
                    />
                  </label>
                  <textarea
                    rows={3}
                    value={(ad.watch_paths ?? []).join('\n')}
                    onChange={(e) => updateAdapter(key, { watch_paths: linesToArray(e.target.value) })}
                    placeholder="每行一个监听路径"
                    className="ap-input font-mono text-[11px]"
                  />
                </div>
              );
            })}
          </div>

          {/* Local Pre-Upload Redactor */}
          <div className="ap-card-subtle space-y-2.5 p-3">
            <label className="flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-slate-100">
              <Shield className="h-3.5 w-3.5 text-emerald-500" />
              <span>上传前本地自动脱敏器 (Pre-Upload Redactor)</span>
              <input
                type="checkbox"
                checked={draft.redactor?.enabled ?? true}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    redactor: { ...draft.redactor, enabled: e.target.checked },
                  })
                }
                className="ml-auto h-4 w-4 accent-emerald-600"
              />
            </label>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-[11px] text-slate-500">
                  自定义敏感正则（每行一条，支持 名称=正则）
                </label>
                <textarea
                  rows={3}
                  value={extraPatternsText}
                  onChange={(e) => setExtraPatternsText(e.target.value)}
                  placeholder="INTERNAL_TOKEN=tok_[a-zA-Z0-9]{24,}"
                  className="ap-input font-mono text-[11px]"
                />
              </div>
              <div>
                <label className="mb-1 block text-[11px] text-slate-500">
                  脱敏白名单正则（每行一条，命中则保留原文）
                </label>
                <textarea
                  rows={3}
                  value={whitelistText}
                  onChange={(e) => setWhitelistText(e.target.value)}
                  placeholder="example_dummy_key_.*"
                  className="ap-input font-mono text-[11px]"
                />
              </div>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300">
              <input
                type="checkbox"
                checked={restartAfterSave}
                onChange={(e) => setRestartAfterSave(e.target.checked)}
                className="h-4 w-4 accent-sky-600"
              />
              保存后立即热重启 Sidecar 守护进程
            </label>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => configQuery.refetch()}
                className="ap-btn-secondary py-1.5 text-xs"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                重新读取
              </button>
              <button
                type="button"
                disabled={saveConfigMutation.isPending}
                onClick={() => saveConfigMutation.mutate()}
                className="ap-btn-primary py-1.5 text-xs"
              >
                <Save className="h-3.5 w-3.5" />
                {saveConfigMutation.isPending ? '保存中...' : '保存本机配置'}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  );
};
