import React, { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Bell, CheckCheck, Info, ShieldAlert, X } from 'lucide-react';
import type { NotificationEvent } from '@shared/contracts';
import { listNotifications, markNotificationsRead } from '@/lib/api';
import { formatRelativeTime } from '@/lib/format';
import { useApp } from '@/context/AppContext';

interface NotificationDrawerProps {
  open: boolean;
  onClose: () => void;
}

export const NotificationDrawer: React.FC<NotificationDrawerProps> = ({ open, onClose }) => {
  const [unreadOnly, setUnreadOnly] = useState(false);
  const queryClient = useQueryClient();
  const { navigateTo, pushToast } = useApp();

  const { data, isLoading } = useQuery({
    queryKey: ['notifications', { unreadOnly }],
    queryFn: () => listNotifications({ unread_only: unreadOnly, limit: 80 }),
    enabled: open,
  });

  const markReadMutation = useMutation({
    mutationFn: markNotificationsRead,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['notifications'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
    },
    onError: (err: Error) => {
      pushToast('error', '标记已读失败', err.message);
    },
  });

  if (!open) return null;

  const notifications = data?.notifications ?? [];
  const unreadCount = data?.unread_count ?? 0;

  const handleClickItem = (ev: NotificationEvent) => {
    if (!ev.is_read) {
      markReadMutation.mutate({ ids: [ev.id], mark_all: false });
    }
    if (ev.entity_type === 'task') {
      navigateTo('kanban', { projectId: ev.project_id || undefined });
      onClose();
    } else if (ev.entity_type === 'milestone') {
      navigateTo('timeline', { projectId: ev.project_id || undefined });
      onClose();
    } else if (ev.entity_type === 'handoff') {
      navigateTo('activity', { projectId: ev.project_id || undefined });
      onClose();
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex justify-end bg-slate-950/50 backdrop-blur-sm"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="flex h-full w-full max-w-md flex-col border-l border-slate-200 bg-white shadow-2xl dark:border-slate-800 dark:bg-[#0f1624]">
        <div className="flex items-center justify-between border-b border-slate-200 px-4 py-3.5 dark:border-slate-800">
          <div className="flex items-center gap-2">
            <Bell className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              通知中心
            </h3>
            {unreadCount > 0 && (
              <span className="rounded-full bg-rose-500/15 px-2 py-0.5 text-[11px] font-semibold text-rose-600 dark:text-rose-400">
                {unreadCount} 未读
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => markReadMutation.mutate({ mark_all: true })}
              disabled={unreadCount === 0 || markReadMutation.isPending}
              className="inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-sky-600 transition hover:bg-sky-500/10 disabled:opacity-40 dark:text-sky-400"
            >
              <CheckCheck className="h-3.5 w-3.5" />
              全部已读
            </button>
            <button
              type="button"
              onClick={onClose}
              className="rounded-md p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
              aria-label="关闭通知抽屉"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        <div className="flex items-center gap-2 border-b border-slate-200 px-4 py-2 text-xs dark:border-slate-800">
          <button
            type="button"
            onClick={() => setUnreadOnly(false)}
            className={`rounded-md px-2.5 py-1 font-medium transition ${
              !unreadOnly
                ? 'bg-sky-500/15 text-sky-600 dark:text-sky-300'
                : 'text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            全部通知
          </button>
          <button
            type="button"
            onClick={() => setUnreadOnly(true)}
            className={`rounded-md px-2.5 py-1 font-medium transition ${
              unreadOnly
                ? 'bg-sky-500/15 text-sky-600 dark:text-sky-300'
                : 'text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            仅看未读
          </button>
        </div>

        <div className="flex-1 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
          {isLoading ? (
            <div className="p-8 text-center text-xs text-slate-500">正在加载通知...</div>
          ) : notifications.length === 0 ? (
            <div className="p-10 text-center">
              <Bell className="mx-auto h-8 w-8 text-slate-300 dark:text-slate-700" />
              <p className="mt-2 text-sm text-slate-500 dark:text-slate-400">
                {unreadOnly ? '暂无未读通知' : '暂无系统通知'}
              </p>
            </div>
          ) : (
            notifications.map((ev) => {
              const Icon =
                ev.severity === 'critical'
                  ? ShieldAlert
                  : ev.severity === 'warning'
                    ? AlertTriangle
                    : Info;
              const iconColor =
                ev.severity === 'critical'
                  ? 'text-rose-500'
                  : ev.severity === 'warning'
                    ? 'text-amber-500'
                    : 'text-sky-500';
              return (
                <button
                  key={ev.id}
                  type="button"
                  onClick={() => handleClickItem(ev)}
                  className={`flex w-full items-start gap-3 px-4 py-3 text-left transition hover:bg-slate-50 dark:hover:bg-slate-800/50 ${
                    !ev.is_read ? 'bg-sky-500/5' : ''
                  }`}
                >
                  <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${iconColor}`} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-2">
                      <span
                        className={`truncate text-xs font-semibold ${
                          ev.is_read
                            ? 'text-slate-600 dark:text-slate-400'
                            : 'text-slate-900 dark:text-slate-100'
                        }`}
                      >
                        {ev.title}
                      </span>
                      <span className="shrink-0 text-[11px] text-slate-400">
                        {formatRelativeTime(ev.created_at)}
                      </span>
                    </div>
                    {ev.body && (
                      <p className="mt-0.5 line-clamp-2 text-xs text-slate-500 dark:text-slate-400">
                        {ev.body}
                      </p>
                    )}
                    <div className="mt-1 flex items-center gap-2 text-[10px] text-slate-400">
                      <span className="rounded bg-slate-100 px-1.5 py-0.5 font-mono dark:bg-slate-800">
                        {ev.kind}
                      </span>
                      {!ev.is_read && <span className="h-1.5 w-1.5 rounded-full bg-sky-500" />}
                    </div>
                  </div>
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
};
