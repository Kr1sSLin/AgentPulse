import React, { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity,
  CheckCircle2,
  KeyRound,
  RefreshCw,
  Server,
  ShieldCheck,
  UserPlus,
  AlertCircle,
} from 'lucide-react';
import { checkHealth, getAuthStatus, login, setupAdmin } from '@/lib/api';
import { desktopBridge } from '@/lib/desktopBridge';
import { useApp } from '@/context/AppContext';

export const AuthScreen: React.FC = () => {
  const { serverBaseUrl, updateServerBaseUrl, pushToast } = useApp();
  const queryClient = useQueryClient();

  const [baseUrlDraft, setBaseUrlDraft] = useState(serverBaseUrl);
  const [showServerConfig, setShowServerConfig] = useState(desktopBridge.isDesktop() || Boolean(serverBaseUrl));
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [healthMsg, setHealthMsg] = useState<string | null>(null);

  // In Tauri Desktop, if serverBaseUrl is empty, try to suggest from local daemon config
  useEffect(() => {
    if (!desktopBridge.isDesktop() || serverBaseUrl) return;
    desktopBridge
      .loadLocalConfig()
      .then((cfg) => {
        if (cfg.server_url) {
          setBaseUrlDraft(cfg.server_url);
          updateServerBaseUrl(cfg.server_url);
        }
      })
      .catch(() => {
        // ignore if config doesn't exist yet
      });
  }, [serverBaseUrl, updateServerBaseUrl]);

  const authStatusQuery = useQuery({
    queryKey: ['auth-status', serverBaseUrl],
    queryFn: () => getAuthStatus(serverBaseUrl),
    retry: false,
  });

  const isSetupMode = authStatusQuery.data?.initialized === false;

  const handleApplyServerUrl = async () => {
    setHealthMsg(null);
    setFormError(null);
    updateServerBaseUrl(baseUrlDraft);
    try {
      const h = await checkHealth(baseUrlDraft);
      setHealthMsg(`已连接服务端 (${h.status} · ${h.server_time})`);
      await queryClient.invalidateQueries({ queryKey: ['auth-status'] });
    } catch (err) {
      setFormError(`无法连接服务端：${(err as Error).message}`);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError(null);
    if (isSetupMode) {
      if (password.length < 6) {
        setFormError('管理员密码长度至少为 6 位');
        return;
      }
      if (password !== confirmPassword) {
        setFormError('两次输入的密码不一致');
        return;
      }
    }

    setSubmitting(true);
    try {
      if (isSetupMode) {
        await setupAdmin(username.trim() || 'admin', password);
        pushToast('success', '管理员账户初始化完成', '欢迎进入 AgentPulse 控制台');
      } else {
        await login(username.trim(), password);
        pushToast('success', '登录成功', '实时事件流已建立');
      }
      void queryClient.invalidateQueries();
    } catch (err) {
      setFormError((err as Error).message);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="flex min-h-screen items-center justify-center bg-slate-50 px-4 py-10 dark:bg-[#090d16]">
      <div className="w-full max-w-md space-y-5">
        <div className="text-center">
          <div className="mx-auto inline-flex h-12 w-12 items-center justify-center rounded-2xl bg-gradient-to-br from-sky-500 to-indigo-600 text-white shadow-lg shadow-sky-500/20">
            <Activity className="h-6 w-6" />
          </div>
          <h1 className="mt-3 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
            AgentPulse
          </h1>
          <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            多设备 Agent 开发协同 · 可视化调度 · 对话档案与个人知识库
          </p>
        </div>

        <div className="ap-card p-6">
          <div className="mb-4 flex items-center justify-between">
            <div className="flex items-center gap-2">
              {isSetupMode ? (
                <UserPlus className="h-4 w-4 text-emerald-500" />
              ) : (
                <ShieldCheck className="h-4 w-4 text-sky-500" />
              )}
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                {authStatusQuery.isLoading
                  ? '正在检测服务端状态...'
                  : isSetupMode
                    ? '首次引导：创建管理员账号'
                    : '登录自托管中控台'}
              </h2>
            </div>
            <button
              type="button"
              onClick={() => setShowServerConfig((v) => !v)}
              className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
            >
              <Server className="h-3.5 w-3.5" />
              <span>服务端地址</span>
            </button>
          </div>

          {showServerConfig && (
            <div className="mb-4 rounded-lg border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-900/70">
              <label className="mb-1 block text-[11px] font-medium text-slate-500 dark:text-slate-400">
                Server Base URL（同源部署留空，桌面端可填远端 VPS 地址）
              </label>
              <div className="flex gap-2">
                <input
                  type="url"
                  value={baseUrlDraft}
                  onChange={(e) => setBaseUrlDraft(e.target.value)}
                  placeholder="留空默认同源，例如 https://pulse.example.com"
                  className="ap-input py-1.5 text-xs font-mono"
                />
                <button
                  type="button"
                  onClick={handleApplyServerUrl}
                  className="ap-btn-secondary shrink-0 px-2.5 py-1.5 text-xs"
                >
                  测试连接
                </button>
              </div>
              {healthMsg && (
                <p className="mt-1.5 flex items-center gap-1 text-[11px] text-emerald-600 dark:text-emerald-400">
                  <CheckCircle2 className="h-3.5 w-3.5" />
                  {healthMsg}
                </p>
              )}
            </div>
          )}

          {authStatusQuery.isError && (
            <div className="mb-4 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300">
              <div className="flex items-start justify-between gap-2">
                <span>
                  无法获取服务端初始化状态：{(authStatusQuery.error as Error).message}
                </span>
                <button
                  type="button"
                  onClick={() => authStatusQuery.refetch()}
                  className="inline-flex shrink-0 items-center gap-1 font-medium underline"
                >
                  <RefreshCw className="h-3 w-3" />
                  重试
                </button>
              </div>
            </div>
          )}

          {isSetupMode && (
            <div className="mb-4 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-700 dark:text-emerald-300">
              检测到当前实例尚未初始化。请设置个人单用户管理员账号与密码（Argon2id 安全加密存储）。
            </div>
          )}

          <form onSubmit={handleSubmit} className="space-y-3.5">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                管理员用户名
              </label>
              <input
                type="text"
                required
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                className="ap-input"
                placeholder="admin"
              />
            </div>

            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                密码
              </label>
              <input
                type="password"
                required
                autoComplete={isSetupMode ? 'new-password' : 'current-password'}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="ap-input"
                placeholder={isSetupMode ? '至少 6 位字符' : '请输入密码'}
              />
            </div>

            {isSetupMode && (
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  确认密码
                </label>
                <input
                  type="password"
                  required
                  autoComplete="new-password"
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  className="ap-input"
                  placeholder="再次输入密码"
                />
              </div>
            )}

            {formError && (
              <div className="flex items-start gap-2 rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-600 dark:text-rose-400">
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>{formError}</span>
              </div>
            )}

            <button
              type="submit"
              disabled={submitting || authStatusQuery.isLoading}
              className="ap-btn-primary w-full py-2.5"
            >
              <KeyRound className="h-4 w-4" />
              <span>
                {submitting
                  ? '正在验证...'
                  : isSetupMode
                    ? '创建管理员并进入控制台'
                    : '登录控制台'}
              </span>
            </button>
          </form>
        </div>

        <p className="text-center text-[11px] text-slate-400">
          {desktopBridge.isDesktop()
            ? 'Tauri v2 桌面运行时 · 支持连接本机或远端自托管实例'
            : '单容器自托管控制台 · SQLite WAL + FTS5 + 内置向量 RRF'}
        </p>
      </div>
    </div>
  );
};
