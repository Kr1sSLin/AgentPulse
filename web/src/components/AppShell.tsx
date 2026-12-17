import React, { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  Activity,
  Bell,
  BookOpenCheck,
  CalendarRange,
  Cpu,
  GitBranch,
  KanbanSquare,
  LayoutDashboard,
  LogOut,
  Menu,
  MessageSquareText,
  Moon,
  Radio,
  Search,
  Settings,
  Sun,
  X,
} from 'lucide-react';
import { listNotifications } from '@/lib/api';
import { desktopBridge } from '@/lib/desktopBridge';
import { useRealtimeEvents } from '@/lib/sse';
import { useApp, type PageId } from '@/context/AppContext';
import { NotificationDrawer } from './NotificationDrawer';

interface NavItem {
  id: PageId;
  label: string;
  shortDesc: string;
  icon: React.ComponentType<{ className?: string }>;
}

const NAV_ITEMS: NavItem[] = [
  { id: 'dashboard', label: '项目总览', shortDesc: '设备态与热力图', icon: LayoutDashboard },
  { id: 'timeline', label: '里程碑甘特', shortDesc: '拖拽调期与排期', icon: CalendarRange },
  { id: 'kanban', label: '任务看板', shortDesc: '四列拖拽与冲突校验', icon: KanbanSquare },
  { id: 'activity', label: '活动与交接', shortDesc: '跨设备 Handoff 流', icon: GitBranch },
  { id: 'archive', label: '对话档案库', shortDesc: '三家 Agent 检索与下载', icon: MessageSquareText },
  { id: 'kb', label: '知识库 & AI', shortDesc: 'RAG 问答溯源与笔记', icon: BookOpenCheck },
  { id: 'settings', label: '设置中心', shortDesc: '设备 / LLM / Webhook', icon: Settings },
];

export const AppShell: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const { auth, serverBaseUrl, logout, theme, toggleTheme, activePage, navigateTo } = useApp();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [quickQuery, setQuickQuery] = useState('');

  const sseState = useRealtimeEvents(auth?.access_token ?? null, serverBaseUrl);

  const notifSummary = useQuery({
    queryKey: ['notifications', 'badge'],
    queryFn: () => listNotifications({ unread_only: true, limit: 1 }),
    refetchInterval: 60_000,
  });

  const desktopStatusQuery = useQuery({
    queryKey: ['desktop-daemon-status'],
    queryFn: () => desktopBridge.tryGetDaemonStatus(),
    enabled: desktopBridge.isDesktop(),
    refetchInterval: 15_000,
  });

  const unreadCount = notifSummary.data?.unread_count ?? 0;
  const activeNav = NAV_ITEMS.find((n) => n.id === activePage) ?? NAV_ITEMS[0];

  const handleQuickSearch = (e: React.FormEvent) => {
    e.preventDefault();
    if (!quickQuery.trim()) return;
    navigateTo('archive', { searchQuery: quickQuery.trim() });
    setQuickQuery('');
  };

  const sseBadge =
    sseState === 'connected'
      ? { dot: 'bg-emerald-500', text: 'SSE 实时在线' }
      : sseState === 'connecting' || sseState === 'reconnecting'
        ? { dot: 'bg-amber-500 animate-pulse', text: 'SSE 重连中' }
        : { dot: 'bg-slate-400', text: 'SSE 未连接' };

  const sidebarContent = (
    <div className="flex h-full flex-col">
      <div className="flex items-center justify-between border-b border-slate-200 px-4 py-3.5 dark:border-slate-800">
        <button
          type="button"
          onClick={() => {
            navigateTo('dashboard');
            setMobileNavOpen(false);
          }}
          className="flex items-center gap-2.5 text-left"
        >
          <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-gradient-to-br from-sky-500 to-indigo-600 text-white shadow shadow-sky-500/20">
            <Activity className="h-4 w-4" />
          </div>
          <div>
            <div className="text-sm font-bold tracking-tight text-slate-900 dark:text-white">
              AgentPulse
            </div>
            <div className="text-[10px] font-mono text-slate-400">
              MULTI-DEVICE DEV HUB
            </div>
          </div>
        </button>
        <button
          type="button"
          onClick={() => setMobileNavOpen(false)}
          className="rounded-md p-1 text-slate-400 lg:hidden"
          aria-label="关闭侧边栏"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      <nav className="flex-1 space-y-1 overflow-y-auto px-2.5 py-3">
        {NAV_ITEMS.map((item) => {
          const Icon = item.icon;
          const isActive = item.id === activePage;
          return (
            <button
              key={item.id}
              type="button"
              onClick={() => {
                navigateTo(item.id);
                setMobileNavOpen(false);
              }}
              className={`group flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left transition ${
                isActive
                  ? 'bg-sky-500/15 text-sky-600 dark:bg-sky-500/15 dark:text-sky-300'
                  : 'text-slate-600 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-800/70 dark:hover:text-slate-100'
              }`}
            >
              <Icon
                className={`h-4 w-4 shrink-0 ${
                  isActive
                    ? 'text-sky-500 dark:text-sky-400'
                    : 'text-slate-400 group-hover:text-slate-600 dark:group-hover:text-slate-200'
                }`}
              />
              <div className="min-w-0 flex-1">
                <div className="truncate text-xs font-semibold">{item.label}</div>
                <div className="truncate text-[10px] text-slate-400 dark:text-slate-500">
                  {item.shortDesc}
                </div>
              </div>
            </button>
          );
        })}
      </nav>

      {desktopBridge.isDesktop() && (
        <div className="mx-2.5 mb-2 rounded-lg border border-sky-500/25 bg-sky-500/5 p-2.5">
          <button
            type="button"
            onClick={() => navigateTo('settings', { settingsTab: 'devices' })}
            className="flex w-full items-center gap-2 text-left"
          >
            <Cpu className="h-4 w-4 shrink-0 text-sky-500" />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5 text-[11px] font-semibold text-slate-800 dark:text-slate-200">
                <span>本地 Sidecar</span>
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    desktopStatusQuery.data?.running ? 'bg-emerald-500' : 'bg-amber-500'
                  }`}
                />
              </div>
              <div className="truncate text-[10px] text-slate-500 dark:text-slate-400">
                {desktopStatusQuery.data
                  ? `${desktopStatusQuery.data.sync_state} · 待传 ${desktopStatusQuery.data.pending_outbox}`
                  : '点击配置守护进程'}
              </div>
            </div>
          </button>
        </div>
      )}

      <div className="border-t border-slate-200 px-3 py-3 dark:border-slate-800">
        <div className="flex items-center justify-between gap-2">
          <div className="min-w-0">
            <div className="truncate text-xs font-semibold text-slate-800 dark:text-slate-200">
              {auth?.user?.username || 'admin'}
            </div>
            <div className="truncate font-mono text-[10px] text-slate-400">
              {serverBaseUrl || '同源自托管实例'}
            </div>
          </div>
          <button
            type="button"
            onClick={() => void logout()}
            title="退出登录"
            className="rounded-lg p-1.5 text-slate-400 transition hover:bg-rose-500/10 hover:text-rose-500"
          >
            <LogOut className="h-4 w-4" />
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <div className="flex h-screen overflow-hidden bg-slate-50 dark:bg-[#090d16]">
      {/* Desktop Sidebar */}
      <aside className="hidden w-56 shrink-0 border-r border-slate-200 bg-white dark:border-slate-800 dark:bg-[#0d1320] lg:block">
        {sidebarContent}
      </aside>

      {/* Mobile Drawer */}
      {mobileNavOpen && (
        <div
          className="fixed inset-0 z-50 flex bg-slate-950/60 lg:hidden"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setMobileNavOpen(false);
          }}
        >
          <aside className="w-64 bg-white shadow-2xl dark:bg-[#0d1320]">{sidebarContent}</aside>
        </div>
      )}

      {/* Main Content Area */}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <header className="flex h-14 shrink-0 items-center justify-between gap-3 border-b border-slate-200 bg-white/90 px-4 py-2 backdrop-blur dark:border-slate-800 dark:bg-[#0d1320]/90">
          <div className="flex items-center gap-2.5 min-w-0">
            <button
              type="button"
              onClick={() => setMobileNavOpen(true)}
              className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800 lg:hidden"
              aria-label="打开菜单"
            >
              <Menu className="h-4 w-4" />
            </button>
            <h1 className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
              {activeNav.label}
            </h1>
            <span className="hidden items-center gap-1.5 rounded-full border border-slate-200 bg-slate-100/80 px-2.5 py-0.5 text-[11px] text-slate-600 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400 sm:inline-flex">
              <Radio className="h-3 w-3 text-sky-500" />
              <span className={`h-1.5 w-1.5 rounded-full ${sseBadge.dot}`} />
              <span>{sseBadge.text}</span>
            </span>
          </div>

          <div className="flex items-center gap-2">
            <form onSubmit={handleQuickSearch} className="relative hidden md:block">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
              <input
                type="search"
                value={quickQuery}
                onChange={(e) => setQuickQuery(e.target.value)}
                placeholder="全文检索对话 / 交接 / 知识..."
                className="w-56 rounded-lg border border-slate-200 bg-slate-50 py-1.5 pl-8 pr-3 text-xs text-slate-800 placeholder:text-slate-400 focus:w-72 focus:border-sky-500 focus:bg-white focus:outline-none transition-all dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
              />
            </form>

            <button
              type="button"
              onClick={toggleTheme}
              title={theme === 'dark' ? '切换浅色模式' : '切换深色模式'}
              className="rounded-lg p-2 text-slate-500 transition hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
            >
              {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
            </button>

            <button
              type="button"
              onClick={() => setDrawerOpen(true)}
              title="通知中心"
              className="relative rounded-lg p-2 text-slate-500 transition hover:bg-slate-100 hover:text-slate-800 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-100"
            >
              <Bell className="h-4 w-4" />
              {unreadCount > 0 && (
                <span className="absolute -right-0.5 -top-0.5 flex h-4 min-w-[16px] items-center justify-center rounded-full bg-rose-500 px-1 text-[10px] font-bold text-white">
                  {unreadCount > 99 ? '99+' : unreadCount}
                </span>
              )}
            </button>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto p-4 lg:p-5">{children}</main>
      </div>

      <NotificationDrawer open={drawerOpen} onClose={() => setDrawerOpen(false)} />
    </div>
  );
};
