import React from 'react';
import { describe, expect, it, vi, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import type { KBCitation } from '@shared/contracts';
import {
  consumeKBAskStream,
  SSEFrameParser,
  streamKBAsk,
  type KBAskDoneEvent,
  type KBAskErrorEvent,
  type KBAskMetaEvent,
} from '@/lib/kbStream';
import { ApiError } from '@/lib/api';
import { MarkdownRenderer, splitCitationTokens } from '@/components/MarkdownRenderer';

function makeStream(chunks: string[]): ReadableStream<Uint8Array> {
  const encoder = new TextEncoder();
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const c of chunks) {
        controller.enqueue(encoder.encode(c));
      }
      controller.close();
    },
  });
}

describe('KB Ask SSE stream parsing', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('parses chunked SSE frames including meta, citations, delta, done and comments', async () => {
    const sampleCitations: KBCitation[] = [
      {
        index: 1,
        chunk_id: 'chk_1',
        owner_type: 'kb_doc',
        owner_id: 'doc_1',
        title: 'SQLite WAL 实践指南',
        source_type: 'markdown',
        snippet: '设置 db.SetMaxOpenConns(1) 避免写锁冲突',
        content_text: '完整片段：设置 db.SetMaxOpenConns(1) 避免写锁冲突。',
        score: 0.94,
      },
      {
        index: 2,
        chunk_id: 'chk_2',
        owner_type: 'agent_session',
        owner_id: 'sess_42',
        title: '排查 FTS5 分词会话',
        source_type: 'agent_session',
        agent_type: 'claude_code',
        message_seq: 17,
        snippet: '中文检索需要预处理分词列',
        content_text: '完整对话片段：中文检索需要预处理分词列。',
        score: 0.88,
      },
    ];

    // Intentionally split across arbitrary UTF-8/line boundaries with CRLF & LF
    const stream = makeStream([
      ': ping\r\n\r\n',
      'event: meta\r\ndata: {"thread_id":"thr_1","user_m',
      'essage_id":"msg_u1"}\r\n\r\n',
      `event: citations\ndata: ${JSON.stringify({ citations: sampleCitations })}\n\n`,
      'event: delta\ndata: {"delta":"推荐使用单连接池 [1] "}\n\n',
      'event: delta\ndata: {"delta":"并在中文检索时分词 [2]。"}\n\n',
      'event: done\ndata: {"thread_id":"thr_1","assistant_message_id":"msg_a1","model_id":"gpt-4o-mini","prompt_tokens":120,"completion_tokens":45}\n\n',
    ]);

    let meta: KBAskMetaEvent | null = null;
    let receivedCitations: KBCitation[] = [];
    let fullText = '';
    let done: KBAskDoneEvent | null = null;
    let errEv: KBAskErrorEvent | null = null;

    await consumeKBAskStream(stream, {
      onMeta: (m) => {
        meta = m;
      },
      onCitations: (c) => {
        receivedCitations = c;
      },
      onDelta: (d) => {
        fullText += d;
      },
      onDone: (d) => {
        done = d;
      },
      onError: (e) => {
        errEv = e;
      },
    });

    expect(meta).toEqual({ thread_id: 'thr_1', user_message_id: 'msg_u1' });
    expect(receivedCitations).toHaveLength(2);
    expect(receivedCitations[1].message_seq).toBe(17);
    expect(fullText).toBe('推荐使用单连接池 [1] 并在中文检索时分词 [2]。');
    expect(done).toEqual({
      thread_id: 'thr_1',
      assistant_message_id: 'msg_a1',
      model_id: 'gpt-4o-mini',
      prompt_tokens: 120,
      completion_tokens: 45,
    });
    expect(errEv).toBeNull();
  });

  it('dispatches SSE error event and flushes trailing frame without trailing blank line', async () => {
    const parser = new SSEFrameParser();
    expect(parser.push('event: error\ndata: {"code":"UPSTREAM_ERROR","message":"timeout"}')).toEqual([]);
    const flushed = parser.flush();
    expect(flushed).toHaveLength(1);
    expect(flushed[0].event).toBe('error');

    const stream = makeStream([
      'event: error\ndata: {"code":"UPSTREAM_ERROR","message":"upstream 502"}\n\n',
    ]);
    const onError = vi.fn();
    await consumeKBAskStream(stream, { onError });
    expect(onError).toHaveBeenCalledWith({ code: 'UPSTREAM_ERROR', message: 'upstream 502' });
  });

  it('throws ApiError with LLM_NOT_CONFIGURED when /api/v1/kb/ask returns 400', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: { code: 'LLM_NOT_CONFIGURED', message: 'qa slot not configured' },
        }),
        { status: 400, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await expect(streamKBAsk({ query: 'hello' }, {})).rejects.toMatchObject({
      name: 'ApiError',
      status: 400,
      code: 'LLM_NOT_CONFIGURED',
    } satisfies Partial<ApiError>);
  });
});

describe('MarkdownRenderer inline [1][2] citation badges', () => {
  it('splits citation tokens cleanly from plain text', () => {
    expect(splitCitationTokens('采用 SQLite WAL [1] 与 RRF 融合 [2]，表现稳定。')).toEqual([
      { type: 'text', value: '采用 SQLite WAL ' },
      { type: 'citation', index: 1 },
      { type: 'text', value: ' 与 RRF 融合 ' },
      { type: 'citation', index: 2 },
      { type: 'text', value: '，表现稳定。' },
    ]);
  });

  it('renders clickable [1] and [2] citation buttons and triggers onCitationClick', () => {
    const citations: KBCitation[] = [
      {
        index: 1,
        chunk_id: 'c1',
        owner_type: 'kb_doc',
        owner_id: 'd1',
        title: '架构设计文档',
        source_type: 'markdown',
        snippet: '...',
        content_text: '...',
        score: 0.9,
      },
      {
        index: 2,
        chunk_id: 'c2',
        owner_type: 'agent_session',
        owner_id: 's1',
        title: 'Claude Code 排查记录',
        source_type: 'agent_session',
        message_seq: 9,
        snippet: '...',
        content_text: '...',
        score: 0.85,
      },
    ];

    const onCitationClick = vi.fn();
    render(
      <MarkdownRenderer
        content={'## 排查结论\n\n建议使用单连接池 [1]，并参考历史会话修复分词 [2]。\n\n```go\ndb.SetMaxOpenConns(1)\n```'}
        citations={citations}
        activeCitationIndex={1}
        onCitationClick={onCitationClick}
      />,
    );

    const btn1 = screen.getByRole('button', { name: '[1]' });
    const btn2 = screen.getByRole('button', { name: '[2]' });

    expect(btn1).toHaveAttribute('data-citation-index', '1');
    expect(btn1).toHaveAttribute('title', '[1] 架构设计文档');
    expect(btn2).toHaveAttribute('data-citation-index', '2');
    expect(btn2).toHaveAttribute('title', '[2] Claude Code 排查记录');

    fireEvent.click(btn1);
    fireEvent.click(btn2);
    expect(onCitationClick).toHaveBeenNthCalledWith(1, 1);
    expect(onCitationClick).toHaveBeenNthCalledWith(2, 2);
  });
});
