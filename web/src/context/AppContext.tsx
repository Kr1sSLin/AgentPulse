import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import {
  applyTheme,
  getServerBaseUrl,
  getStoredAuth,
  getStoredTheme,
  inferSubpathPrefix,
  setServerBaseUrl,
  subscribeAuthChange,
  type StoredAuthSession,
  type ThemeMode,
} from '@/lib/storage';
import { logout as apiLogout } from '@/lib/api';

export type PageId =
  | 'dashboard'
  | 'timeline'
  | 'kanban'
  | 'activity'
  | 'archive'
  | 'kb'
  | 'settings';

export interface RouteParams {
  projectId?: string;
  sessionId?: string;
  highlightSeq?: number;
  searchQuery?: string;
  kbTab?: 'ask' | 'docs';
  kbDocId?: string;
  settingsTab?: 'devices' | 'llm' | 'webhooks';
}

export interface ToastItem {
  id: string;
  kind: 'success' | 'error' | 'info';
  title: string;
  description?: string;
}

const VALID_PAGES: PageId[] = [
  'dashboard',
  'timeline',
  'kanban',
  'activity',
  'archive',
  'kb',
  'settings',
];

function parseInitialRoute(): { page: PageId; params: RouteParams } {
  if (typeof window === 'undefined') {
    return { page: 'dashboard', params: {} };
  }
  const prefix = inferSubpathPrefix();
  const relPath = prefix && window.location.pathname.startsWith(prefix)
    ? window.location.pathname.slice(prefix.length)
    : window.location.pathname;
  const seg = relPath.replace(/^\/+|\/+$/g, '').split('/')[0] as PageId;
  const page: PageId = VALID_PAGES.includes(seg) ? seg : 'dashboard';
  const sp = new URLSearchParams(window.location.search);
  const params: RouteParams = {};
  if (sp.get('project')) params.projectId = sp.get('project') || undefined;
  if (sp.get('session')) params.sessionId = sp.get('session') || undefined;
  if (sp.get('seq')) {
    const n = Number(sp.get('seq'));
    if (!Number.isNaN(n) && n > 0) params.highlightSeq = n;
  }
  if (sp.get('q')) params.searchQuery = sp.get('q') || undefined;
  const kbTab = sp.get('tab');
  if (page === 'kb' && (kbTab === 'ask' || kbTab === 'docs')) params.kbTab = kbTab;
  if (page === 'kb' && sp.get('doc')) params.kbDocId = sp.get('doc') || undefined;
  if (page === 'settings' && (kbTab === 'devices' || kbTab === 'llm' || kbTab === 'webhooks')) {
    params.settingsTab = kbTab;
  }
  return { page, params };
}

function buildRouteUrl(page: PageId, params: RouteParams): string {
  const sp = new URLSearchParams();
  if (params.projectId) sp.set('project', params.projectId);
  if (params.sessionId) sp.set('session', params.sessionId);
  if (params.highlightSeq) sp.set('seq', String(params.highlightSeq));
  if (params.searchQuery) sp.set('q', params.searchQuery);
  if (page === 'kb' && params.kbTab) sp.set('tab', params.kbTab);
  if (page === 'kb' && params.kbDocId) sp.set('doc', params.kbDocId);
  if (page === 'settings' && params.settingsTab) sp.set('tab', params.settingsTab);
  const qs = sp.toString();
  const prefix = inferSubpathPrefix();
  return `${prefix}/${page}${qs ? `?${qs}` : ''}`;
}

interface AppContextValue {
  auth: StoredAuthSession | null;
  serverBaseUrl: string;
  updateServerBaseUrl: (url: string) => void;
  logout: () => Promise<void>;
  theme: ThemeMode;
  toggleTheme: () => void;
  activePage: PageId;
  routeParams: RouteParams;
  navigateTo: (page: PageId, params?: RouteParams) => void;
  clearRouteParams: () => void;
  toasts: ToastItem[];
  pushToast: (kind: ToastItem['kind'], title: string, description?: string) => void;
  dismissToast: (id: string) => void;
}

const AppContext = createContext<AppContextValue | null>(null);

export const AppProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [auth, setAuth] = useState<StoredAuthSession | null>(() => getStoredAuth());
  const [serverBaseUrl, setBaseUrlState] = useState<string>(() => getServerBaseUrl());
  const [theme, setTheme] = useState<ThemeMode>(() => getStoredTheme());
  const initialRoute = useMemo(() => parseInitialRoute(), []);
  const [activePage, setActivePage] = useState<PageId>(initialRoute.page);
  const [routeParams, setRouteParams] = useState<RouteParams>(initialRoute.params);
  const [toasts, setToasts] = useState<ToastItem[]>([]);

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  useEffect(() => {
    return subscribeAuthChange((next) => setAuth(next));
  }, []);

  useEffect(() => {
    const onPopState = () => {
      const parsed = parseInitialRoute();
      setActivePage(parsed.page);
      setRouteParams(parsed.params);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  const updateServerBaseUrl = useCallback((url: string) => {
    const normalized = setServerBaseUrl(url);
    setBaseUrlState(normalized);
  }, []);

  const toggleTheme = useCallback(() => {
    setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'));
  }, []);

  const navigateTo = useCallback((page: PageId, params: RouteParams = {}) => {
    setActivePage(page);
    setRouteParams(params);
    try {
      const nextUrl = buildRouteUrl(page, params);
      if (window.location.pathname + window.location.search !== nextUrl) {
        window.history.pushState(null, '', nextUrl);
      }
    } catch {
      // ignore in restricted environments
    }
  }, []);

  const clearRouteParams = useCallback(() => {
    setRouteParams({});
  }, []);

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id));
  }, []);

  const pushToast = useCallback(
    (kind: ToastItem['kind'], title: string, description?: string) => {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      setToasts((prev) => [...prev.slice(-4), { id, kind, title, description }]);
      setTimeout(() => {
        setToasts((prev) => prev.filter((t) => t.id !== id));
      }, 4500);
    },
    [],
  );

  const logout = useCallback(async () => {
    await apiLogout();
    pushToast('info', '已安全退出登录');
  }, [pushToast]);

  const value = useMemo<AppContextValue>(
    () => ({
      auth,
      serverBaseUrl,
      updateServerBaseUrl,
      logout,
      theme,
      toggleTheme,
      activePage,
      routeParams,
      navigateTo,
      clearRouteParams,
      toasts,
      pushToast,
      dismissToast,
    }),
    [
      auth,
      serverBaseUrl,
      updateServerBaseUrl,
      logout,
      theme,
      toggleTheme,
      activePage,
      routeParams,
      navigateTo,
      clearRouteParams,
      toasts,
      pushToast,
      dismissToast,
    ],
  );

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
};

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp must be used inside AppProvider');
  return ctx;
}
