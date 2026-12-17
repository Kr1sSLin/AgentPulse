import React, { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  BellRing,
  CheckCircle2,
  DatabaseBackup,
  HardDrive,
  Pencil,
  Plus,
  Save,
  Send,
  Trash2,
  XCircle,
} from 'lucide-react';
import type {
  BackupInfo,
  CleanupResult,
  WebhookEndpoint,
  WebhookEventType,
  WebhookKind,
} from '@shared/contracts';
import {
  createWebhook,
  deleteWebhook,
  getSystemSettings,
  listWebhooks,
  testWebhook,
  triggerBackup,
  triggerCleanup,
  updateSystemSettings,
  updateWebhook,
} from '@/lib/api';
import {
  formatBytes,
  formatDateTime,
  WEBHOOK_EVENT_LABELS,
  webhookKindLabel,
} from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';

const ALL_WEBHOOK_EVENTS: WebhookEventType[] = [
  'milestone_due',
  'milestone_overdue',
  'task_blocked',
  'handoff_created',
  'long_session_completed',
  'sync_error',
];

export const WebhooksSettingsTab: React.FC = () => {
  const queryClient = useQueryClient();
  const { pushToast } = useApp();

  // Webhook Modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<WebhookEndpoint | null>(null);
  const [wName, setWName] = useState('');
  const [wKind, setWKind] = useState<WebhookKind>('ntfy');
  const [wUrl, setWUrl] = useState('');
  const [wSecret, setWSecret] = useState('');
  const [wEvents, setWEvents] = useState<WebhookEventType[]>([
    'milestone_overdue',
    'task_blocked',
    'sync_error',
  ]);
  const [wTopic, setWTopic] = useState('');
  const [wPriority, setWPriority] = useState('default');
  const [wChatId, setWChatId] = useState('');
  const [wEnabled, setWEnabled] = useState(true);
  const [testingId, setTestingId] = useState<string | null>(null);

  // System settings & Admin ops
  const [retentionDays, setRetentionDays] = useState(30);
  const [maxRawMB, setMaxRawMB] = useState(2048);
  const [fallbackEnabled, setFallbackEnabled] = useState(false);
  const [fallbackSec, setFallbackSec] = useState(1800);
  const [lastBackup, setLastBackup] = useState<BackupInfo | null>(null);
  const [lastCleanup, setLastCleanup] = useState<CleanupResult | null>(null);

  const webhooksQuery = useQuery({
    queryKey: ['webhooks'],
    queryFn: listWebhooks,
  });

  const settingsQuery = useQuery({
    queryKey: ['system-settings'],
    queryFn: getSystemSettings,
  });

  useEffect(() => {
    const s = settingsQuery.data;
    if (!s) return;
    setRetentionDays(s.raw_blob_retention_days);
    setMaxRawMB(s.raw_blob_max_mb);
    setFallbackEnabled(s.fallback_summary_enabled);
    setFallbackSec(s.fallback_silence_threshold_sec);
  }, [settingsQuery.data]);

  const saveWebhookMutation = useMutation({
    mutationFn: async () => {
      const extra: Record<string, string> = {};
      if (wKind === 'ntfy') {
        if (wTopic.trim()) extra.topic = wTopic.trim();
        if (wPriority.trim()) extra.priority = wPriority.trim();
      }
      if (wKind === 'telegram' && wChatId.trim()) {
        extra.chat_id = wChatId.trim();
      }
      if (editing) {
        return updateWebhook(editing.id, {
          name: wName.trim(),
          kind: wKind,
          target_url: wUrl.trim(),
          secret: wSecret.trim() ? wSecret.trim() : undefined,
          extra_config: extra,
          events: wEvents,
          enabled: wEnabled,
        });
      }
      return createWebhook({
        name: wName.trim(),
        kind: wKind,
        target_url: wUrl.trim(),
        secret: wSecret.trim() || undefined,
        extra_config: extra,
        events: wEvents,
        enabled: wEnabled,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['webhooks'] });
      pushToast('success', editing ? 'Webhook 已更新' : 'Webhook 已添加');
      setModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '保存 Webhook 失败', err.message),
  });

  const deleteWebhookMutation = useMutation({
    mutationFn: deleteWebhook,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['webhooks'] });
      pushToast('info', 'Webhook 已删除');
    },
    onError: (err: Error) => pushToast('error', '删除失败', err.message),
  });

  const saveSettingsMutation = useMutation({
    mutationFn: () =>
      updateSystemSettings({
        raw_blob_retention_days: Number(retentionDays) || 30,
        raw_blob_max_mb: Number(maxRawMB) || 2048,
        fallback_summary_enabled: fallbackEnabled,
        fallback_silence_threshold_sec: Number(fallbackSec) || 1800,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['system-settings'] });
      pushToast('success', '系统保留与容量策略已保存');
    },
    onError: (err: Error) => pushToast('error', '保存系统设置失败', err.message),
  });

  const backupMutation = useMutation({
    mutationFn: triggerBackup,
    onSuccess: (info) => {
      setLastBackup(info);
      pushToast('success', 'SQLite 在线热备完成', `${info.backup_file} (${formatBytes(info.size_bytes)})`);
    },
    onError: (err: Error) => pushToast('error', '在线热备失败', err.message),
  });

  const cleanupMutation = useMutation({
    mutationFn: () =>
      triggerCleanup({
        retention_days: Number(retentionDays) || 30,
        max_raw_mb: Number(maxRawMB) || 2048,
      }),
    onSuccess: (res) => {
      setLastCleanup(res);
      pushToast('success', '原始归档清理完成', `释放 ${formatBytes(res.freed_bytes)}`);
    },
    onError: (err: Error) => pushToast('error', '归档清理失败', err.message),
  });

  const handleTestWebhook = async (w: WebhookEndpoint) => {
    setTestingId(w.id);
    try {
      const res = await testWebhook(w.id);
      void queryClient.invalidateQueries({ queryKey: ['webhooks'] });
      if (res.ok) {
        pushToast('success', `「${w.name}」测试推送成功`, `HTTP ${res.status_code}`);
      } else {
        pushToast('error', `「${w.name}」测试推送失败`, res.error || `HTTP ${res.status_code}`);
      }
    } catch (err) {
      pushToast('error', '测试推送异常', (err as Error).message);
    } finally {
      setTestingId(null);
    }
  };

  const openCreate = () => {
    setEditing(null);
    setWName('');
    setWKind('ntfy');
    setWUrl('https://ntfy.sh/agentpulse-demo');
    setWSecret('');
    setWEvents(['milestone_due', 'milestone_overdue', 'task_blocked', 'sync_error']);
    setWTopic('');
    setWPriority('default');
    setWChatId('');
    setWEnabled(true);
    setModalOpen(true);
  };

  const openEdit = (w: WebhookEndpoint) => {
    setEditing(w);
    setWName(w.name);
    setWKind(w.kind);
    setWUrl(w.target_url);
    setWSecret('');
    setWEvents(w.events ?? []);
    setWTopic(w.extra_config?.topic ?? '');
    setWPriority(w.extra_config?.priority ?? 'default');
    setWChatId(w.extra_config?.chat_id ?? '');
    setWEnabled(w.enabled);
    setModalOpen(true);
  };

  const toggleEvent = (ev: WebhookEventType) => {
    setWEvents((prev) => (prev.includes(ev) ? prev.filter((x) => x !== ev) : [...prev, ev]));
  };

  const webhooks = webhooksQuery.data ?? [];

  return (
    <div className="space-y-5">
      {/* 1. Multi-Channel Webhooks */}
      <section className="ap-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <BellRing className="h-4 w-4 text-sky-500" />
              <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                多渠道通知 Webhook ({webhooks.length})
              </h3>
            </div>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              支持 ntfy.sh / 飞书 / 钉钉 / Telegram / Generic HMAC-SHA256 签名推送
            </p>
          </div>
          <button type="button" onClick={openCreate} className="ap-btn-primary py-1.5 text-xs">
            <Plus className="h-3.5 w-3.5" />
            新增 Webhook
          </button>
        </div>

        {webhooks.length === 0 ? (
          <div className="ap-card-subtle p-6 text-center text-xs text-slate-400">
            暂未配置任何通知 Webhook 渠道
          </div>
        ) : (
          <div className="space-y-2.5">
            {webhooks.map((w) => (
              <div
                key={w.id}
                className="ap-card-subtle flex flex-wrap items-center justify-between gap-3 p-3.5"
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                      {w.name}
                    </span>
                    <span className="rounded bg-indigo-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-indigo-600 dark:text-indigo-300">
                      {webhookKindLabel(w.kind)}
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${
                        w.enabled
                          ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                          : 'bg-slate-500/15 text-slate-500'
                      }`}
                    >
                      {w.enabled ? '已启用' : '已停用'}
                    </span>
                    {w.has_secret && (
                      <span className="font-mono text-[10px] text-slate-400">
                        Secret: {w.secret_masked}
                      </span>
                    )}
                  </div>
                  <div className="mt-1 truncate font-mono text-[11px] text-slate-500">
                    {w.target_url}
                  </div>
                  <div className="mt-1.5 flex flex-wrap items-center gap-1">
                    {(w.events ?? []).map((ev) => (
                      <span
                        key={ev}
                        className="rounded bg-slate-200/80 px-1.5 py-0.5 text-[10px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                      >
                        {WEBHOOK_EVENT_LABELS[ev] ?? ev}
                      </span>
                    ))}
                  </div>
                  {(w.last_triggered_at || w.last_error) && (
                    <div className="mt-1.5 flex items-center gap-2 text-[10px] text-slate-400">
                      {w.last_error ? (
                        <span className="inline-flex items-center gap-1 text-rose-500">
                          <XCircle className="h-3 w-3" />
                          上次失败 ({w.last_status_code || 'ERR'}): {w.last_error}
                        </span>
                      ) : (
                        <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
                          <CheckCircle2 className="h-3 w-3" />
                          上次推送 HTTP {w.last_status_code} · {formatDateTime(w.last_triggered_at)}
                        </span>
                      )}
                    </div>
                  )}
                </div>

                <div className="flex shrink-0 items-center gap-1.5">
                  <button
                    type="button"
                    disabled={testingId === w.id}
                    onClick={() => void handleTestWebhook(w)}
                    className="ap-btn-secondary px-2.5 py-1 text-xs"
                  >
                    <Send className="h-3 w-3 text-sky-500" />
                    {testingId === w.id ? '推送中...' : '测试推送'}
                  </button>
                  <button
                    type="button"
                    onClick={() => openEdit(w)}
                    className="rounded p-1.5 text-slate-400 hover:bg-slate-200 dark:hover:bg-slate-800"
                    title="编辑"
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      if (window.confirm(`确定删除 Webhook「${w.name}」吗？`)) {
                        deleteWebhookMutation.mutate(w.id);
                      }
                    }}
                    className="rounded p-1.5 text-slate-400 hover:bg-rose-500/15 hover:text-rose-500"
                    title="删除"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 2. Retention Settings, Online Backup & Raw Archive Cleanup */}
      <section className="ap-card p-4">
        <div className="mb-3 flex items-center justify-between">
          <div className="flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              归档保留策略、SQLite 在线热备与空间清理
            </h3>
          </div>
          <button
            type="button"
            disabled={saveSettingsMutation.isPending}
            onClick={() => saveSettingsMutation.mutate()}
            className="ap-btn-primary py-1.5 text-xs"
          >
            <Save className="h-3.5 w-3.5" />
            保存策略
          </button>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              原始对话 Zstd 归档保留天数 (raw_blob_retention_days)
            </label>
            <input
              type="number"
              min={1}
              max={3650}
              value={retentionDays}
              onChange={(e) => setRetentionDays(Number(e.target.value) || 30)}
              className="ap-input font-mono text-xs"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              原始归档卷最大容量上限 MB (raw_blob_max_mb)
            </label>
            <input
              type="number"
              min={64}
              max={102400}
              value={maxRawMB}
              onChange={(e) => setMaxRawMB(Number(e.target.value) || 2048)}
              className="ap-input font-mono text-xs"
            />
          </div>
        </div>

        <div className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-2">
          {/* Online Hot Backup */}
          <div className="ap-card-subtle flex flex-col justify-between gap-3 p-3.5">
            <div>
              <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
                <DatabaseBackup className="h-4 w-4 text-emerald-500" />
                SQLite WAL 在线热备份 (VACUUM INTO)
              </div>
              <p className="mt-1 text-[11px] text-slate-500">
                在不中断服务读写的情况下生成一致性快照文件至 `/data/backups/`
              </p>
              {lastBackup && (
                <div className="mt-2 rounded bg-emerald-500/10 px-2.5 py-1.5 font-mono text-[11px] text-emerald-700 dark:text-emerald-300">
                  {lastBackup.backup_file} · {formatBytes(lastBackup.size_bytes)} ·{' '}
                  {formatDateTime(lastBackup.created_at)}
                </div>
              )}
            </div>
            <button
              type="button"
              disabled={backupMutation.isPending}
              onClick={() => backupMutation.mutate()}
              className="ap-btn-secondary w-fit py-1.5 text-xs"
            >
              <DatabaseBackup className="h-3.5 w-3.5" />
              {backupMutation.isPending ? '正在生成热备...' : '立即执行在线热备'}
            </button>
          </div>

          {/* Raw Blob Cleanup */}
          <div className="ap-card-subtle flex flex-col justify-between gap-3 p-3.5">
            <div>
              <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
                <Trash2 className="h-4 w-4 text-amber-500" />
                过期原始归档清理 (保留脱敏对话索引)
              </div>
              <p className="mt-1 text-[11px] text-slate-500">
                按上方保留天数与容量上限清理过期 `.zst` 原文件，不影响数据库内文本消息与知识库检索
              </p>
              {lastCleanup && (
                <div className="mt-2 rounded bg-sky-500/10 px-2.5 py-1.5 font-mono text-[11px] text-sky-700 dark:text-sky-300">
                  清理 {lastCleanup.deleted_chunks} 块 · 释放 {formatBytes(lastCleanup.freed_bytes)} · 剩余{' '}
                  {formatBytes(lastCleanup.remaining_bytes)}
                </div>
              )}
            </div>
            <button
              type="button"
              disabled={cleanupMutation.isPending}
              onClick={() => {
                if (window.confirm('确定按当前保留策略执行原始归档清理吗？')) {
                  cleanupMutation.mutate();
                }
              }}
              className="ap-btn-secondary w-fit py-1.5 text-xs"
            >
              <Trash2 className="h-3.5 w-3.5" />
              {cleanupMutation.isPending ? '正在清理...' : '立即清理过期归档'}
            </button>
          </div>
        </div>
      </section>

      {/* Create / Edit Webhook Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={editing ? `编辑 Webhook — ${editing.name}` : '新增通知 Webhook'}
        footer={
          <>
            <button type="button" onClick={() => setModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="webhook-form"
              disabled={saveWebhookMutation.isPending}
              className="ap-btn-primary"
            >
              保存 Webhook
            </button>
          </>
        }
      >
        <form
          id="webhook-form"
          onSubmit={(e) => {
            e.preventDefault();
            saveWebhookMutation.mutate();
          }}
          className="space-y-3"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                渠道名称 *
              </label>
              <input
                type="text"
                required
                value={wName}
                onChange={(e) => setWName(e.target.value)}
                placeholder="例如：我的 ntfy 手机提醒"
                className="ap-input"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                渠道类型 *
              </label>
              <select
                value={wKind}
                onChange={(e) => setWKind(e.target.value as WebhookKind)}
                className="ap-select w-full text-xs"
              >
                <option value="ntfy">ntfy.sh</option>
                <option value="feishu">飞书机器人 (Feishu)</option>
                <option value="dingtalk">钉钉机器人 (DingTalk)</option>
                <option value="telegram">Telegram Bot</option>
                <option value="generic">Generic HMAC-SHA256</option>
              </select>
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              目标地址 (target_url) *
            </label>
            <input
              type="url"
              required
              value={wUrl}
              onChange={(e) => setWUrl(e.target.value)}
              className="ap-input font-mono text-xs"
              placeholder="https://ntfy.sh/your-topic 或机器人 Webhook URL"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              加签密钥 / Token {editing ? '（留空保持不变）' : '（可选）'}
            </label>
            <input
              type="password"
              value={wSecret}
              onChange={(e) => setWSecret(e.target.value)}
              placeholder={editing?.has_secret ? editing.secret_masked : 'HMAC Secret / Bot Token'}
              className="ap-input font-mono text-xs"
            />
          </div>

          {wKind === 'ntfy' && (
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  ntfy Topic（可选）
                </label>
                <input
                  type="text"
                  value={wTopic}
                  onChange={(e) => setWTopic(e.target.value)}
                  className="ap-input font-mono text-xs"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  Priority
                </label>
                <select
                  value={wPriority}
                  onChange={(e) => setWPriority(e.target.value)}
                  className="ap-select w-full text-xs"
                >
                  <option value="low">low</option>
                  <option value="default">default</option>
                  <option value="high">high</option>
                  <option value="urgent">urgent</option>
                </select>
              </div>
            </div>
          )}

          {wKind === 'telegram' && (
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                Telegram Chat ID *
              </label>
              <input
                type="text"
                value={wChatId}
                onChange={(e) => setWChatId(e.target.value)}
                placeholder="例如：123456789"
                className="ap-input font-mono text-xs"
              />
            </div>
          )}

          <div>
            <label className="mb-1.5 block text-xs font-medium text-slate-600 dark:text-slate-300">
              订阅触发事件
            </label>
            <div className="grid grid-cols-2 gap-2">
              {ALL_WEBHOOK_EVENTS.map((ev) => (
                <label
                  key={ev}
                  className="flex cursor-pointer items-center gap-2 rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs dark:border-slate-800"
                >
                  <input
                    type="checkbox"
                    checked={wEvents.includes(ev)}
                    onChange={() => toggleEvent(ev)}
                    className="h-3.5 w-3.5 accent-sky-600"
                  />
                  <span>{WEBHOOK_EVENT_LABELS[ev]}</span>
                </label>
              ))}
            </div>
          </div>

          <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300">
            <input
              type="checkbox"
              checked={wEnabled}
              onChange={(e) => setWEnabled(e.target.checked)}
              className="h-4 w-4 accent-sky-600"
            />
            启用此 Webhook
          </label>
        </form>
      </Modal>
    </div>
  );
};
