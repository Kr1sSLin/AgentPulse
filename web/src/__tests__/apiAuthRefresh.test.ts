import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiRequest } from '@/lib/api';
import { clearStoredAuth, getStoredAuth, setStoredAuth } from '@/lib/storage';

describe('API client 401 automatic refresh & retry', () => {
  beforeEach(() => {
    clearStoredAuth();
    setStoredAuth({
      access_token: 'expired-access-token',
      refresh_token: 'valid-refresh-token',
      expires_at: '2026-12-17T04:00:00Z',
      user: {
        id: 'u1',
        username: 'admin',
        created_at: '2026-12-17T00:00:00Z',
        updated_at: '2026-12-17T00:00:00Z',
      },
    });
  });

  afterEach(() => {
    clearStoredAuth();
    vi.restoreAllMocks();
  });

  it('refreshes JWT on 401 and retries original request seamlessly', async () => {
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      // 1. Initial call returns 401
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ error: { code: 'UNAUTHORIZED', message: 'token expired' } }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      // 2. Refresh call returns rotated tokens
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            access_token: 'fresh-access-token',
            refresh_token: 'rotated-refresh-token',
            expires_at: '2026-12-17T06:00:00Z',
            user: {
              id: 'u1',
              username: 'admin',
              created_at: '2026-12-17T00:00:00Z',
              updated_at: '2026-12-17T00:00:00Z',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      // 3. Retried original call succeeds with new Authorization header
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ projects: [{ id: 'p1', name: 'AgentPulse' }] }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );

    const data = await apiRequest<{ projects: Array<{ id: string; name: string }> }>('/api/v1/projects');
    expect(data.projects).toHaveLength(1);
    expect(getStoredAuth()?.access_token).toBe('fresh-access-token');
    expect(getStoredAuth()?.refresh_token).toBe('rotated-refresh-token');

    expect(fetchMock).toHaveBeenCalledTimes(3);
    const retryHeaders = fetchMock.mock.calls[2][1]?.headers as Headers;
    expect(retryHeaders.get('Authorization')).toBe('Bearer fresh-access-token');
  });
});
