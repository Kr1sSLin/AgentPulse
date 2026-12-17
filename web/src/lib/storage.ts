import type { AuthTokensResponse, User } from '@shared/contracts';

const AUTH_STORAGE_KEY = 'agentpulse.auth.v1';
const BASE_URL_STORAGE_KEY = 'agentpulse.server_base_url.v1';
const THEME_STORAGE_KEY = 'agentpulse.theme.v1';

export interface StoredAuthSession {
  access_token: string;
  refresh_token: string;
  expires_at: string;
  user: User;
}

const memoryStorage = new Map<string, string>();

function storageGet(key: string): string | null {
  try {
    if (typeof window !== 'undefined' && typeof window.localStorage?.getItem === 'function') {
      return window.localStorage.getItem(key);
    }
  } catch {
    // fallback to memoryStorage
  }
  return memoryStorage.get(key) ?? null;
}

function storageSet(key: string, value: string): void {
  try {
    if (typeof window !== 'undefined' && typeof window.localStorage?.setItem === 'function') {
      window.localStorage.setItem(key, value);
      return;
    }
  } catch {
    // fallback to memoryStorage
  }
  memoryStorage.set(key, value);
}

function storageRemove(key: string): void {
  try {
    if (typeof window !== 'undefined' && typeof window.localStorage?.removeItem === 'function') {
      window.localStorage.removeItem(key);
    }
  } catch {
    // fallback to memoryStorage
  }
  memoryStorage.delete(key);
}

type AuthListener = (session: StoredAuthSession | null) => void;
const authListeners = new Set<AuthListener>();

export function subscribeAuthChange(listener: AuthListener): () => void {
  authListeners.add(listener);
  return () => {
    authListeners.delete(listener);
  };
}

function notifyAuthListeners(session: StoredAuthSession | null) {
  for (const listener of authListeners) {
    listener(session);
  }
}

export function getStoredAuth(): StoredAuthSession | null {
  try {
    const raw = storageGet(AUTH_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as StoredAuthSession;
    if (!parsed?.access_token || !parsed?.refresh_token) return null;
    return parsed;
  } catch {
    return null;
  }
}

export function setStoredAuth(resp: AuthTokensResponse): StoredAuthSession {
  const session: StoredAuthSession = {
    access_token: resp.access_token,
    refresh_token: resp.refresh_token,
    expires_at: resp.expires_at,
    user: resp.user,
  };
  storageSet(AUTH_STORAGE_KEY, JSON.stringify(session));
  notifyAuthListeners(session);
  return session;
}

export function clearStoredAuth(): void {
  storageRemove(AUTH_STORAGE_KEY);
  notifyAuthListeners(null);
}

export function normalizeBaseUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  return trimmed.replace(/\/+$/, '');
}

export function inferSubpathPrefix(): string {
  if (typeof window === 'undefined' || !window.location?.pathname) return '';
  const proto = window.location.protocol;
  if (proto !== 'http:' && proto !== 'https:') return '';
  const m = window.location.pathname.match(/^\/(agentpulse)(?:\/|$)/i);
  return m ? `/${m[1]}` : '';
}

export function getServerBaseUrl(): string {
  const raw = storageGet(BASE_URL_STORAGE_KEY);
  if (raw) return normalizeBaseUrl(raw);
  return inferSubpathPrefix();
}

export function setServerBaseUrl(url: string): string {
  const normalized = normalizeBaseUrl(url);
  if (normalized) {
    storageSet(BASE_URL_STORAGE_KEY, normalized);
  } else {
    storageRemove(BASE_URL_STORAGE_KEY);
  }
  return normalized;
}

export type ThemeMode = 'dark' | 'light';

export function getStoredTheme(): ThemeMode {
  const saved = storageGet(THEME_STORAGE_KEY);
  if (saved === 'light' || saved === 'dark') return saved;
  return 'dark';
}

export function applyTheme(mode: ThemeMode): void {
  storageSet(THEME_STORAGE_KEY, mode);
  if (typeof document !== 'undefined') {
    document.documentElement.classList.toggle('dark', mode === 'dark');
  }
}
