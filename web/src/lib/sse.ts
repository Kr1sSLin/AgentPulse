import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { buildApiUrl } from './api';

export type SSEConnectionState = 'disconnected' | 'connecting' | 'connected' | 'reconnecting';

const SSE_EVENT_QUERY_MAP: Record<string, string[][]> = {
  'device.created': [['dashboard'], ['devices']],
  'device.revoked': [['dashboard'], ['devices']],
  'device.deleted': [['dashboard'], ['devices']],
  'device.heartbeat': [['dashboard'], ['devices']],
  'project.created': [['dashboard'], ['projects'], ['timeline']],
  'project.updated': [['dashboard'], ['projects'], ['timeline']],
  'project.deleted': [['dashboard'], ['projects'], ['timeline'], ['tasks'], ['milestones']],
  'milestone.created': [['dashboard'], ['milestones'], ['timeline']],
  'milestone.updated': [['dashboard'], ['milestones'], ['timeline']],
  'milestone.deleted': [['dashboard'], ['milestones'], ['timeline']],
  'task.created': [['dashboard'], ['tasks'], ['timeline']],
  'task.updated': [['dashboard'], ['tasks'], ['timeline']],
  'task.deleted': [['dashboard'], ['tasks'], ['timeline']],
  'tasks.synced': [['dashboard'], ['tasks'], ['timeline']],
  'handoff.created': [['dashboard'], ['handoffs'], ['timeline']],
  'handoffs.synced': [['dashboard'], ['handoffs'], ['timeline']],
  'sessions.synced': [['dashboard'], ['sessions'], ['timeline']],
  'notification.created': [['notifications'], ['dashboard']],
  'kb.document.created': [['kb-documents']],
  'kb.document.updated': [['kb-documents'], ['kb-document']],
  'kb.document.deleted': [['kb-documents']],
  'kb.reindex.started': [['kb-reindex']],
  'kb.reindex.completed': [['kb-reindex'], ['kb-documents']],
  'kb.reindex.failed': [['kb-reindex']],
  'kb.updated': [['kb-documents'], ['kb-reindex']],
  'llm.updated': [['llm-providers'], ['llm-slots']],
};

export function useRealtimeEvents(accessToken: string | null, serverBaseUrl: string): SSEConnectionState {
  const queryClient = useQueryClient();
  const [state, setState] = useState<SSEConnectionState>(accessToken ? 'connecting' : 'disconnected');

  useEffect(() => {
    if (!accessToken || typeof EventSource === 'undefined') {
      setState('disconnected');
      return;
    }

    setState('connecting');
    const url = buildApiUrl(`/api/v1/events/stream?token=${encodeURIComponent(accessToken)}`, serverBaseUrl);
    const es = new EventSource(url);

    const pendingKeys = new Map<string, string[]>();
    let flushTimer: ReturnType<typeof setTimeout> | null = null;

    const scheduleInvalidation = (keys: string[][]) => {
      for (const k of keys) {
        pendingKeys.set(k.join(':'), k);
      }
      if (!flushTimer) {
        flushTimer = setTimeout(() => {
          flushTimer = null;
          const batch = Array.from(pendingKeys.values());
          pendingKeys.clear();
          for (const queryKey of batch) {
            void queryClient.invalidateQueries({ queryKey });
          }
        }, 250);
      }
    };

    const onConnected = () => {
      setState('connected');
    };

    es.onopen = () => {
      setState('connected');
    };

    es.onerror = () => {
      setState(es.readyState === EventSource.CLOSED ? 'disconnected' : 'reconnecting');
    };

    es.addEventListener('connected', onConnected);

    const listeners: Array<[string, EventListener]> = [];
    for (const [eventName, queryKeys] of Object.entries(SSE_EVENT_QUERY_MAP)) {
      const handler: EventListener = () => {
        setState('connected');
        scheduleInvalidation(queryKeys);
      };
      es.addEventListener(eventName, handler);
      listeners.push([eventName, handler]);
    }

    // Fallback for unnamed SSE messages containing `{ type: "..." }`
    es.onmessage = (ev) => {
      try {
        const parsed = JSON.parse(ev.data) as { type?: string };
        if (parsed.type && SSE_EVENT_QUERY_MAP[parsed.type]) {
          scheduleInvalidation(SSE_EVENT_QUERY_MAP[parsed.type]);
        }
      } catch {
        // ignore non-json comments
      }
    };

    return () => {
      if (flushTimer) clearTimeout(flushTimer);
      es.removeEventListener('connected', onConnected);
      for (const [eventName, handler] of listeners) {
        es.removeEventListener(eventName, handler);
      }
      es.close();
      setState('disconnected');
    };
  }, [accessToken, serverBaseUrl, queryClient]);

  return state;
}
