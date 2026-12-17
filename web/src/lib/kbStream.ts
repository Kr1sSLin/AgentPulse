import type { KBAskRequest, KBCitation } from '@shared/contracts';
import { ApiError, buildApiUrl, parseErrorResponse, refreshAccessToken } from './api';
import { getStoredAuth } from './storage';

export interface KBAskMetaEvent {
  thread_id: string;
  user_message_id: string;
}

export interface KBAskDoneEvent {
  thread_id: string;
  assistant_message_id: string;
  model_id: string;
  prompt_tokens: number;
  completion_tokens: number;
}

export interface KBAskErrorEvent {
  code: string;
  message: string;
}

export interface KBAskCallbacks {
  onMeta?: (meta: KBAskMetaEvent) => void;
  onCitations?: (citations: KBCitation[]) => void;
  onDelta?: (delta: string) => void;
  onDone?: (done: KBAskDoneEvent) => void;
  onError?: (err: KBAskErrorEvent) => void;
}

export interface ParsedSSEFrame {
  event: string;
  data: string;
}

/**
 * Incremental SSE frame parser capable of handling arbitrary chunk splits,
 * LF and CRLF line endings, comments, and multi-line data payloads.
 */
export class SSEFrameParser {
  private buffer = '';

  push(chunk: string): ParsedSSEFrame[] {
    this.buffer += chunk.replace(/\r\n/g, '\n');
    const frames: ParsedSSEFrame[] = [];

    let separatorIdx = this.buffer.indexOf('\n\n');
    while (separatorIdx !== -1) {
      const rawBlock = this.buffer.slice(0, separatorIdx);
      this.buffer = this.buffer.slice(separatorIdx + 2);
      const parsed = this.parseBlock(rawBlock);
      if (parsed) frames.push(parsed);
      separatorIdx = this.buffer.indexOf('\n\n');
    }
    return frames;
  }

  flush(): ParsedSSEFrame[] {
    const tail = this.buffer.trim();
    this.buffer = '';
    if (!tail) return [];
    const parsed = this.parseBlock(tail);
    return parsed ? [parsed] : [];
  }

  private parseBlock(block: string): ParsedSSEFrame | null {
    const lines = block.split('\n');
    let eventName = 'message';
    const dataLines: string[] = [];

    for (const line of lines) {
      if (!line || line.startsWith(':')) continue;
      const colonIdx = line.indexOf(':');
      const field = colonIdx === -1 ? line : line.slice(0, colonIdx);
      let value = colonIdx === -1 ? '' : line.slice(colonIdx + 1);
      if (value.startsWith(' ')) value = value.slice(1);

      if (field === 'event') {
        eventName = value.trim() || 'message';
      } else if (field === 'data') {
        dataLines.push(value);
      }
    }

    if (dataLines.length === 0) return null;
    return {
      event: eventName,
      data: dataLines.join('\n'),
    };
  }
}

export function dispatchKBAskFrame(frame: ParsedSSEFrame, callbacks: KBAskCallbacks): void {
  let payload: Record<string, unknown>;
  try {
    payload = JSON.parse(frame.data) as Record<string, unknown>;
  } catch {
    if (frame.event === 'delta') {
      callbacks.onDelta?.(frame.data);
    }
    return;
  }

  switch (frame.event) {
    case 'meta':
      callbacks.onMeta?.({
        thread_id: String(payload.thread_id ?? ''),
        user_message_id: String(payload.user_message_id ?? ''),
      });
      break;
    case 'citations':
      callbacks.onCitations?.(Array.isArray(payload.citations) ? (payload.citations as KBCitation[]) : []);
      break;
    case 'delta':
      if (typeof payload.delta === 'string') {
        callbacks.onDelta?.(payload.delta);
      }
      break;
    case 'done':
      callbacks.onDone?.({
        thread_id: String(payload.thread_id ?? ''),
        assistant_message_id: String(payload.assistant_message_id ?? ''),
        model_id: String(payload.model_id ?? ''),
        prompt_tokens: Number(payload.prompt_tokens ?? 0),
        completion_tokens: Number(payload.completion_tokens ?? 0),
      });
      break;
    case 'error':
      callbacks.onError?.({
        code: String(payload.code ?? 'UPSTREAM_ERROR'),
        message: String(payload.message ?? '模型流式响应异常'),
      });
      break;
    default:
      break;
  }
}

export async function consumeKBAskStream(
  body: ReadableStream<Uint8Array>,
  callbacks: KBAskCallbacks,
): Promise<void> {
  const reader = body.getReader();
  const decoder = new TextDecoder('utf-8');
  const parser = new SSEFrameParser();

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      if (value) {
        const text = decoder.decode(value, { stream: true });
        for (const frame of parser.push(text)) {
          dispatchKBAskFrame(frame, callbacks);
        }
      }
    }
    const tailText = decoder.decode();
    if (tailText) {
      for (const frame of parser.push(tailText)) {
        dispatchKBAskFrame(frame, callbacks);
      }
    }
    for (const frame of parser.flush()) {
      dispatchKBAskFrame(frame, callbacks);
    }
  } finally {
    reader.releaseLock();
  }
}

export async function streamKBAsk(
  request: KBAskRequest,
  callbacks: KBAskCallbacks,
  signal?: AbortSignal,
): Promise<void> {
  const url = buildApiUrl('/api/v1/kb/ask');
  const doFetch = (token?: string) =>
    fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'text/event-stream',
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      body: JSON.stringify(request),
      signal,
    });

  let resp = await doFetch(getStoredAuth()?.access_token);
  if (resp.status === 401) {
    const nextToken = await refreshAccessToken();
    if (nextToken) {
      resp = await doFetch(nextToken);
    }
  }

  if (!resp.ok) {
    throw await parseErrorResponse(resp);
  }
  if (!resp.body) {
    throw new ApiError(500, 'STREAM_UNAVAILABLE', '当前浏览器不支持 ReadableStream 流式响应');
  }
  await consumeKBAskStream(resp.body, callbacks);
}
