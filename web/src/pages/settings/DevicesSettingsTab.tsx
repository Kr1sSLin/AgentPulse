import React, { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Ban,
  Check,
  CheckCircle2,
  Copy,
  KeyRound,
  Laptop,
  Plus,
  Server,
  Terminal,
  Trash2,
} from 'lucide-react';
import {
  checkHealth,
  createDevice,
  deleteDevice,
  listDevices,
  revokeDevice,
} from '@/lib/api';
import { desktopBridge } from '@/lib/desktopBridge';
import { copyToClipboard, deviceStatusLabel, formatRelativeTime } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';
import { DesktopSidecarPanel } from './DesktopSidecarPanel';

export const DevicesSettingsTab: React.FC = () => {
  const queryClient = useQueryClient();
  const { serverBaseUrl, updateServerBaseUrl, pushToast } = useApp();

  const [baseUrlInput, setBaseUrlInput] = useState(serverBaseUrl);
  const [healthResult, setHealthResult] = useState<string | null>(null);

  // Create device modal & newly issued token banner
  const [createOpen, setCreateOpen] = useState(false);
  const [devName, setDevName] = useState('');
  const [devOS, setDevOS] = useState('linux');
  const [devHost, setDevHost] = useState('');
  const [issuedToken, setIssuedToken] = useState<{ deviceName: string; token: string } | null>(null);
  const [injectedSidecarToken, setInjectedSidecarToken] = useState<string | null>(null);

  // MCP config generator
  const [mcpTab, setMcpTab] = useState<'antigravity' | 'claude_code' | 'codex'>('antigravity');
  const [browserBinPath, setBrowserBinPath] = useState('/usr/local/bin/agentpulse');
  const [browserCfgPath, setBrowserCfgPath] = useState('~/.agentpulse/config.json');
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const isDesktop = desktopBridge.isDesktop();

  const devicesQuery = useQuery({
    queryKey: ['devices'],
    queryFn: listDevices,
  });

  const mcpQuery = useQuery({
    queryKey: ['mcp-snippets', isDesktop, browserBinPath, browserCfgPath],
    queryFn: () => desktopBridge.getMCPSnippets(browserBinPath, browserCfgPath),
  });

  const createDeviceMutation = useMutation({
    mutationFn: () =>
      createDevice({
        name: devName.trim(),
        os: devOS,
        hostname: devHost.trim() || devName.trim(),
      }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['devices'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      setIssuedToken({ deviceName: res.device.name, token: res.token });
      setCreateOpen(false);
      setDevName('');
      setDevHost('');
      pushToast('success', '设备已注册', '请立即复制一次性明文 Device Token');
    },
    onError: (err: Error) => pushToast('error', '注册设备失败', err.message),
  });

  const revokeMutation = useMutation({
    mutationFn: revokeDevice,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['devices'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('info', '设备令牌已吊销');
    },
    onError: (err: Error) => pushToast('error', '吊销失败', err.message),
  });

  const deleteMutation = useMutation({
    mutationFn: deleteDevice,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['devices'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('info', '设备已删除');
    },
    onError: (err: Error) => pushToast('error', '删除失败', err.message),
  });

  const handleSaveServerUrl = async () => {
    setHealthResult(null);
    updateServerBaseUrl(baseUrlInput);
    try {
      const h = await checkHealth(baseUrlInput);
      setHealthResult(`连接成功：${h.status} (${h.server_time})`);
      pushToast('success', '服务端地址已更新并验证连通');
    } catch (err) {
      pushToast('error', '连接验证失败', (err as Error).message);
    }
  };

  const handleCopy = async (key: string, text: string) => {
    if (await copyToClipboard(text)) {
      setCopiedKey(key);
      pushToast('success', '已复制到剪贴板');
      setTimeout(() => setCopiedKey((c) => (c === key ? null : c)), 1800);
    }
  };

  const snippets = mcpQuery.data;

  return (
    <div className="space-y-5">
      {/* Tauri v2 Desktop Local Sidecar Panel (auto-shown in Desktop mode) */}
      {isDesktop && (
        <DesktopSidecarPanel
          injectedToken={injectedSidecarToken}
          onTokenConsumed={() => setInjectedSidecarToken(null)}
        />
      )}

      {/* Server Base URL Card */}
      <section className="ap-card p-4">
        <div className="mb-2.5 flex items-center gap-2">
          <Server className="h-4 w-4 text-sky-500" />
          <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
            中控服务端连接地址 (Server Base URL)
          </h3>
        </div>
        <div className="flex flex-wrap gap-2">
          <input
            type="url"
            value={baseUrlInput}
            onChange={(e) => setBaseUrlInput(e.target.value)}
            placeholder="同源部署留空，远程 VPS 请填 https://pulse.example.com"
            className="ap-input max-w-lg font-mono text-xs"
          />
          <button type="button" onClick={() => void handleSaveServerUrl()} className="ap-btn-secondary text-xs">
            保存并探测 /healthz
          </button>
        </div>
        {healthResult && (
          <p className="mt-1.5 flex items-center gap-1 text-xs text-emerald-600 dark:text-emerald-400">
            <CheckCircle2 className="h-3.5 w-3.5" />
            {healthResult}
          </p>
        )}
      </section>

      {/* One-time Issued Device Token Highlight Box */}
      {issuedToken && (
        <div className="rounded-xl border-2 border-emerald-500/60 bg-emerald-500/10 p-4">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-emerald-500" />
              <span className="text-sm font-bold text-emerald-800 dark:text-emerald-200">
                设备「{issuedToken.deviceName}」明文令牌（仅此一次展示，请立即保存）
              </span>
            </div>
            <button
              type="button"
              onClick={() => setIssuedToken(null)}
              className="text-xs text-slate-500 hover:underline"
            >
              我已保存，关闭提示
            </button>
          </div>
          <div className="mt-2.5 flex flex-wrap items-center gap-2">
            <code className="flex-1 break-all rounded-lg border border-emerald-500/30 bg-slate-950 px-3 py-2 font-mono text-xs text-emerald-300">
              {issuedToken.token}
            </code>
            <button
              type="button"
              onClick={() => void handleCopy('issued-token', issuedToken.token)}
              className="ap-btn-primary py-2 text-xs"
            >
              {copiedKey === 'issued-token' ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
              复制 Token
            </button>
            {isDesktop && (
              <button
                type="button"
                onClick={() => {
                  setInjectedSidecarToken(issuedToken.token);
                  pushToast('success', '已自动填入本机 Sidecar 配置向导');
                }}
                className="ap-btn-secondary py-2 text-xs"
              >
                填入本机 Sidecar
              </button>
            )}
          </div>
        </div>
      )}

      {/* Device Registry */}
      <section className="ap-card p-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Laptop className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              已注册开发设备与 Device Token ({devicesQuery.data?.length ?? 0})
            </h3>
          </div>
          <button type="button" onClick={() => setCreateOpen(true)} className="ap-btn-primary py-1.5 text-xs">
            <Plus className="h-3.5 w-3.5" />
            注册新设备
          </button>
        </div>

        {(devicesQuery.data?.length ?? 0) === 0 ? (
          <p className="py-6 text-center text-xs text-slate-400">暂无注册设备</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="min-w-full divide-y divide-slate-200 text-xs dark:divide-slate-800">
              <thead>
                <tr className="text-left text-[11px] text-slate-400">
                  <th className="py-2 pr-3 font-medium">设备名 / OS</th>
                  <th className="py-2 pr-3 font-medium">状态</th>
                  <th className="py-2 pr-3 font-medium">Token 前缀</th>
                  <th className="py-2 pr-3 font-medium">当前分支 / Agent</th>
                  <th className="py-2 pr-3 font-medium">最后心跳</th>
                  <th className="py-2 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200/60 dark:divide-slate-800/60">
                {devicesQuery.data!.map((d) => (
                  <tr key={d.id}>
                    <td className="py-2.5 pr-3">
                      <div className="font-semibold text-slate-800 dark:text-slate-100">{d.name}</div>
                      <div className="font-mono text-[10px] text-slate-400">
                        {d.os} · {d.hostname}
                      </div>
                    </td>
                    <td className="py-2.5 pr-3">
                      <span
                        className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${
                          d.status === 'online'
                            ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                            : d.status === 'revoked'
                              ? 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                              : 'bg-slate-500/15 text-slate-500'
                        }`}
                      >
                        {deviceStatusLabel(d.status)}
                      </span>
                    </td>
                    <td className="py-2.5 pr-3 font-mono text-[11px] text-slate-500">
                      {d.token_prefix}***
                    </td>
                    <td className="py-2.5 pr-3 font-mono text-[11px] text-slate-500">
                      {d.active_branch || '—'} {d.active_agent ? `· ${d.active_agent}` : ''}
                    </td>
                    <td className="py-2.5 pr-3 text-slate-400">{formatRelativeTime(d.last_seen_at)}</td>
                    <td className="py-2.5 text-right">
                      <div className="inline-flex items-center gap-1">
                        {d.status !== 'revoked' && (
                          <button
                            type="button"
                            onClick={() => {
                              if (window.confirm(`确定吊销设备「${d.name}」的同步令牌吗？`)) {
                                revokeMutation.mutate(d.id);
                              }
                            }}
                            title="吊销 Token"
                            className="rounded p-1.5 text-amber-500 hover:bg-amber-500/10"
                          >
                            <Ban className="h-3.5 w-3.5" />
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => {
                            if (window.confirm(`确定永久删除设备「${d.name}」吗？`)) {
                              deleteMutation.mutate(d.id);
                            }
                          }}
                          title="删除设备"
                          className="rounded p-1.5 text-rose-500 hover:bg-rose-500/10"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* One-Click MCP Config Generator (Antigravity / Claude Code / Codex) */}
      <section className="ap-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Terminal className="h-4 w-4 text-sky-500" />
              <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                三大 Agent 统一 MCP Server 一键配置生成
              </h3>
            </div>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              {isDesktop
                ? '已自动读取 Tauri 桌面端解析出的本机真实二进制与配置文件绝对路径'
                : '配置本地 agentpulse 二进制与配置文件路径，一键复制粘贴至对应 Agent'}
            </p>
          </div>
          <div className="inline-flex rounded-lg border border-slate-300 bg-slate-100 p-0.5 text-xs dark:border-slate-700 dark:bg-slate-900">
            {(
              [
                ['antigravity', 'Antigravity (AGY)'],
                ['claude_code', 'Claude Code'],
                ['codex', 'Codex CLI'],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                type="button"
                onClick={() => setMcpTab(k)}
                className={`rounded-md px-2.5 py-1 font-medium transition ${
                  mcpTab === k
                    ? 'bg-white text-sky-600 shadow-sm dark:bg-slate-800 dark:text-sky-300'
                    : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {!isDesktop && (
          <div className="mb-3 grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[11px] text-slate-500">
                本地 agentpulse 二进制路径
              </label>
              <input
                type="text"
                value={browserBinPath}
                onChange={(e) => setBrowserBinPath(e.target.value)}
                className="ap-input py-1.5 font-mono text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-[11px] text-slate-500">
                本地 config.json 路径
              </label>
              <input
                type="text"
                value={browserCfgPath}
                onChange={(e) => setBrowserCfgPath(e.target.value)}
                className="ap-input py-1.5 font-mono text-xs"
              />
            </div>
          </div>
        )}

        {snippets && (
          <div className="space-y-3">
            {mcpTab === 'antigravity' && (
              <div className="rounded-lg border border-slate-800 bg-[#0b1120] p-3">
                <div className="mb-2 flex items-center justify-between text-[11px] text-slate-400">
                  <span className="font-mono">Antigravity mcp_config.json</span>
                  <button
                    type="button"
                    onClick={() => void handleCopy('agy', snippets.antigravity_json)}
                    className="inline-flex items-center gap-1 rounded bg-slate-800 px-2 py-1 text-slate-200 hover:bg-slate-700"
                  >
                    {copiedKey === 'agy' ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                    复制 JSON
                  </button>
                </div>
                <pre className="overflow-x-auto font-mono text-xs text-sky-300">
                  {snippets.antigravity_json}
                </pre>
              </div>
            )}

            {mcpTab === 'claude_code' && (
              <>
                <div className="rounded-lg border border-slate-800 bg-[#0b1120] p-3">
                  <div className="mb-2 flex items-center justify-between text-[11px] text-slate-400">
                    <span className="font-mono">Claude Code 一键 CLI 命令</span>
                    <button
                      type="button"
                      onClick={() => void handleCopy('cc-cli', snippets.claude_code_cli)}
                      className="inline-flex items-center gap-1 rounded bg-slate-800 px-2 py-1 text-slate-200 hover:bg-slate-700"
                    >
                      {copiedKey === 'cc-cli' ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                      复制命令
                    </button>
                  </div>
                  <pre className="overflow-x-auto font-mono text-xs text-emerald-300">
                    {snippets.claude_code_cli}
                  </pre>
                </div>
                <div className="rounded-lg border border-slate-800 bg-[#0b1120] p-3">
                  <div className="mb-2 flex items-center justify-between text-[11px] text-slate-400">
                    <span className="font-mono">Claude Code .mcp.json</span>
                    <button
                      type="button"
                      onClick={() => void handleCopy('cc-json', snippets.claude_code_json)}
                      className="inline-flex items-center gap-1 rounded bg-slate-800 px-2 py-1 text-slate-200 hover:bg-slate-700"
                    >
                      {copiedKey === 'cc-json' ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                      复制 JSON
                    </button>
                  </div>
                  <pre className="overflow-x-auto font-mono text-xs text-sky-300">
                    {snippets.claude_code_json}
                  </pre>
                </div>
              </>
            )}

            {mcpTab === 'codex' && (
              <div className="rounded-lg border border-slate-800 bg-[#0b1120] p-3">
                <div className="mb-2 flex items-center justify-between text-[11px] text-slate-400">
                  <span className="font-mono">~/.codex/config.toml</span>
                  <button
                    type="button"
                    onClick={() => void handleCopy('codex', snippets.codex_toml)}
                    className="inline-flex items-center gap-1 rounded bg-slate-800 px-2 py-1 text-slate-200 hover:bg-slate-700"
                  >
                    {copiedKey === 'codex' ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
                    复制 TOML
                  </button>
                </div>
                <pre className="overflow-x-auto font-mono text-xs text-amber-300">
                  {snippets.codex_toml}
                </pre>
              </div>
            )}
          </div>
        )}
      </section>

      {/* Register Device Modal */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title="注册新开发机"
        subtitle="生成唯一的 ap_dev_ 设备令牌，用于本地 Daemon 增量同步与 MCP Server 鉴权"
        footer={
          <>
            <button type="button" onClick={() => setCreateOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="register-device-form"
              disabled={createDeviceMutation.isPending}
              className="ap-btn-primary"
            >
              创建并颁发 Token
            </button>
          </>
        }
      >
        <form
          id="register-device-form"
          onSubmit={(e) => {
            e.preventDefault();
            createDeviceMutation.mutate();
          }}
          className="space-y-3"
        >
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              设备名称 *
            </label>
            <input
              type="text"
              required
              value={devName}
              onChange={(e) => setDevName(e.target.value)}
              placeholder="例如：Win-Workstation 或 Ubuntu-Laptop"
              className="ap-input"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                操作系统
              </label>
              <select
                value={devOS}
                onChange={(e) => setDevOS(e.target.value)}
                className="ap-select w-full"
              >
                <option value="linux">Linux</option>
                <option value="windows">Windows</option>
                <option value="darwin">macOS</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                Hostname（可选）
              </label>
              <input
                type="text"
                value={devHost}
                onChange={(e) => setDevHost(e.target.value)}
                placeholder="dev-box-01"
                className="ap-input font-mono text-xs"
              />
            </div>
          </div>
        </form>
      </Modal>
    </div>
  );
};
