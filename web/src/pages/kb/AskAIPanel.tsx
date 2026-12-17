import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertCircle,
  BookOpen,
  Bot,
  ExternalLink,
  FileText,
  MessageSquarePlus,
  MessageSquareText,
  Send,
  Settings,
  Sparkles,
  Square,
  Trash2,
  User,
} from 'lucide-react';
import type { KBAskScope, KBCitation, KBQAMessage, Project } from '@shared/contracts';
import {
  ApiError,
  deleteKBThread,
  getKBThreadMessages,
  listKBThreads,
} from '@/lib/api';
import { streamKBAsk } from '@/lib/kbStream';
import { agentLabel, formatRelativeTime, kbSourceLabel } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';

interface AskAIPanelProps {
  projects: Project[];
  onOpenDocument: (docId: string) => void;
}

export const AskAIPanel: React.FC<AskAIPanelProps> = ({ projects, onOpenDocument }) => {
  const queryClient = useQueryClient();
  const { navigateTo, pushToast } = useApp();

  const [selectedThreadId, setSelectedThreadId] = useState<string | null>(null);
  const [scope, setScope] = useState<KBAskScope>('all');
  const [projectId, setProjectId] = useState('');
  const [tagsInput, setTagsInput] = useState('');
  const [question, setQuestion] = useState('');

  // Live messages state (synced with fetched thread messages + optimistic streaming turns)
  const [messages, setMessages] = useState<KBQAMessage[]>([]);
  const [isStreaming, setIsStreaming] = useState(false);
  const [llmNotConfigured, setLlmNotConfigured] = useState(false);
  const [streamError, setStreamError] = useState<string | null>(null);

  // Active citations panel state
  const [activeCitations, setActiveCitations] = useState<KBCitation[]>([]);
  const [focusedCitationIdx, setFocusedCitationIdx] = useState<number | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const bottomRef = useRef<HTMLDivElement | null>(null);
  const citationRefs = useRef<Record<number, HTMLDivElement | null>>({});

  const threadsQuery = useQuery({
    queryKey: ['kb-threads', projectId],
    queryFn: () => listKBThreads({ project_id: projectId || undefined, limit: 50 }),
  });

  const threadMessagesQuery = useQuery({
    queryKey: ['kb-thread-messages', selectedThreadId],
    queryFn: () => getKBThreadMessages(selectedThreadId!),
    enabled: Boolean(selectedThreadId) && !isStreaming,
  });

  const deleteThreadMutation = useMutation({
    mutationFn: deleteKBThread,
    onSuccess: (_, deletedId) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-threads'] });
      if (selectedThreadId === deletedId) {
        setSelectedThreadId(null);
        setMessages([]);
        setActiveCitations([]);
        setFocusedCitationIdx(null);
      }
      pushToast('info', '问答线程已删除');
    },
    onError: (err: Error) => pushToast('error', '删除线程失败', err.message),
  });

  // Sync loaded thread messages when switching thread
  useEffect(() => {
    if (!selectedThreadId) return;
    if (threadMessagesQuery.data && !isStreaming) {
      const loaded = threadMessagesQuery.data.messages ?? [];
      setMessages(loaded);
      const lastWithCitations = [...loaded]
        .reverse()
        .find((m) => m.role === 'assistant' && m.citations?.length > 0);
      setActiveCitations(lastWithCitations?.citations ?? []);
      setFocusedCitationIdx(null);
      if (threadMessagesQuery.data.thread?.scope) {
        setScope(threadMessagesQuery.data.thread.scope);
      }
    }
  }, [selectedThreadId, threadMessagesQuery.data, isStreaming]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [messages.length, isStreaming]);

  const handleStartNewThread = () => {
    if (isStreaming) abortRef.current?.abort();
    setSelectedThreadId(null);
    setMessages([]);
    setActiveCitations([]);
    setFocusedCitationIdx(null);
    setStreamError(null);
    setLlmNotConfigured(false);
  };

  const handleCitationBadgeClick = (index: number, turnCitations: KBCitation[]) => {
    if (turnCitations.length > 0) {
      setActiveCitations(turnCitations);
    }
    setFocusedCitationIdx(index);
    setTimeout(() => {
      citationRefs.current[index]?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }, 30);
  };

  const handleAsk = async (e: React.FormEvent) => {
    e.preventDefault();
    const q = question.trim();
    if (!q || isStreaming) return;

    setLlmNotConfigured(false);
    setStreamError(null);
    setQuestion('');
    setIsStreaming(true);

    const tempUserId = `local-user-${Date.now()}`;
    const tempAssistantId = `local-asst-${Date.now()}`;
    const nowISO = new Date().toISOString();

    const userMsg: KBQAMessage = {
      id: tempUserId,
      thread_id: selectedThreadId ?? '',
      role: 'user',
      content_md: q,
      citations: [],
      created_at: nowISO,
    };
    const asstMsg: KBQAMessage = {
      id: tempAssistantId,
      thread_id: selectedThreadId ?? '',
      role: 'assistant',
      content_md: '',
      citations: [],
      created_at: nowISO,
    };

    setMessages((prev) => [...prev, userMsg, asstMsg]);
    setFocusedCitationIdx(null);

    const tags = tagsInput
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean);

    const controller = new AbortController();
    abortRef.current = controller;
    let resolvedThreadId = selectedThreadId ?? '';

    try {
      await streamKBAsk(
        {
          query: q,
          thread_id: selectedThreadId || undefined,
          scope,
          project_id: projectId || undefined,
          tags: tags.length ? tags : undefined,
          top_k: 8,
        },
        {
          onMeta: (meta) => {
            if (meta.thread_id) {
              resolvedThreadId = meta.thread_id;
              setSelectedThreadId(meta.thread_id);
            }
            setMessages((prev) =>
              prev.map((m) =>
                m.id === tempUserId
                  ? {
                      ...m,
                      id: meta.user_message_id || m.id,
                      thread_id: meta.thread_id || m.thread_id,
                    }
                  : m.id === tempAssistantId
                    ? { ...m, thread_id: meta.thread_id || m.thread_id }
                    : m,
              ),
            );
          },
          onCitations: (citations) => {
            setActiveCitations(citations);
            setMessages((prev) =>
              prev.map((m) => (m.id === tempAssistantId ? { ...m, citations } : m)),
            );
          },
          onDelta: (delta) => {
            setMessages((prev) =>
              prev.map((m) =>
                m.id === tempAssistantId ? { ...m, content_md: m.content_md + delta } : m,
              ),
            );
          },
          onDone: (done) => {
            if (done.thread_id) {
              resolvedThreadId = done.thread_id;
              setSelectedThreadId(done.thread_id);
            }
            setMessages((prev) =>
              prev.map((m) =>
                m.id === tempAssistantId
                  ? {
                      ...m,
                      id: done.assistant_message_id || m.id,
                      model_id: done.model_id,
                      prompt_tokens: done.prompt_tokens,
                      completion_tokens: done.completion_tokens,
                    }
                  : m,
              ),
            );
          },
          onError: (errEv) => {
            setStreamError(`${errEv.code}: ${errEv.message}`);
          },
        },
        controller.signal,
      );

      void queryClient.invalidateQueries({ queryKey: ['kb-threads'] });
      if (resolvedThreadId) {
        void queryClient.invalidateQueries({ queryKey: ['kb-thread-messages', resolvedThreadId] });
      }
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        pushToast('info', '已停止生成');
      } else if (err instanceof ApiError && err.code === 'LLM_NOT_CONFIGURED') {
        setLlmNotConfigured(true);
        setMessages((prev) => prev.filter((m) => m.id !== tempAssistantId));
      } else {
        setStreamError((err as Error).message);
      }
    } finally {
      abortRef.current = null;
      setIsStreaming(false);
    }
  };

  const threads = threadsQuery.data ?? [];
  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);

  return (
    <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 lg:grid-cols-12">
      {/* Left Column: History Threads */}
      <aside className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-3">
        <div className="flex items-center justify-between border-b border-slate-200 px-3 py-2.5 dark:border-slate-800">
          <span className="text-xs font-semibold text-slate-800 dark:text-slate-100">
            历史问答线程 ({threads.length})
          </span>
          <button
            type="button"
            onClick={handleStartNewThread}
            className="inline-flex items-center gap-1 rounded-md bg-sky-500/15 px-2 py-1 text-[11px] font-semibold text-sky-600 transition hover:bg-sky-500/25 dark:text-sky-300"
          >
            <MessageSquarePlus className="h-3.5 w-3.5" />
            新对话
          </button>
        </div>

        <div className="flex-1 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
          {threadsQuery.isLoading ? (
            <div className="p-6 text-center text-xs text-slate-400">正在加载线程...</div>
          ) : threads.length === 0 ? (
            <div className="p-6 text-center text-xs text-slate-400">
              暂无历史问答，直接在中间向您的知识库与 Agent 历史对话提问吧
            </div>
          ) : (
            threads.map((t) => {
              const isSelected = selectedThreadId === t.id;
              return (
                <div
                  key={t.id}
                  className={`group flex items-center justify-between gap-1 px-3 py-2.5 transition hover:bg-slate-50 dark:hover:bg-slate-800/50 ${
                    isSelected ? 'border-l-2 border-l-sky-500 bg-sky-500/10' : ''
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => setSelectedThreadId(t.id)}
                    className="min-w-0 flex-1 text-left"
                  >
                    <div className="truncate text-xs font-medium text-slate-800 dark:text-slate-100">
                      {t.title || '未命名问答'}
                    </div>
                    <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-slate-400">
                      <span className="font-mono">{t.scope}</span>
                      <span>·</span>
                      <span>{formatRelativeTime(t.updated_at)}</span>
                    </div>
                  </button>
                  <button
                    type="button"
                    onClick={() => deleteThreadMutation.mutate(t.id)}
                    className="rounded p-1 text-slate-400 opacity-0 transition hover:bg-rose-500/15 hover:text-rose-500 group-hover:opacity-100"
                    title="删除线程"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              );
            })
          )}
        </div>
      </aside>

      {/* Center Column: Scope Bar + Streaming Chat */}
      <section className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-6">
        {/* Retrieval Scope Filter Header */}
        <div className="flex flex-wrap items-center gap-2 border-b border-slate-200 bg-slate-50/80 px-3.5 py-2.5 dark:border-slate-800 dark:bg-slate-900/60">
          <div className="inline-flex rounded-lg border border-slate-300 bg-white p-0.5 text-[11px] dark:border-slate-700 dark:bg-slate-900">
            {(
              [
                ['all', '全库检索'],
                ['kb_only', '仅知识笔记'],
                ['sessions_only', '仅 Agent 对话'],
              ] as [KBAskScope, string][]
            ).map(([s, label]) => (
              <button
                key={s}
                type="button"
                onClick={() => setScope(s)}
                className={`rounded-md px-2 py-1 font-medium transition ${
                  scope === s
                    ? 'bg-sky-600 text-white'
                    : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          <select
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
            className="ap-select py-1 text-xs"
          >
            <option value="">全部项目</option>
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>

          <input
            type="text"
            value={tagsInput}
            onChange={(e) => setTagsInput(e.target.value)}
            placeholder="标签过滤 (如 go,sqlite)"
            className="ap-input w-36 py-1 text-xs"
          />
        </div>

        {/* Messages Viewport */}
        <div className="flex-1 overflow-y-auto p-4 space-y-4">
          {llmNotConfigured && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 text-xs text-amber-800 dark:text-amber-200">
              <div className="flex items-start gap-2.5">
                <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
                <div className="flex-1">
                  <div className="font-semibold">尚未配置知识库问答模型（qa 槽位）</div>
                  <p className="mt-1 opacity-90">
                    AgentPulse 采用 BYOK 自接入模式。请先前往「设置中心 → 模型接入中心」添加 OpenAI 兼容 / Anthropic / Gemini / Ollama 供应商，并绑定 `qa` 槽位。
                  </p>
                  <button
                    type="button"
                    onClick={() => navigateTo('settings', { settingsTab: 'llm' })}
                    className="ap-btn-primary mt-2.5 py-1.5 text-xs"
                  >
                    <Settings className="h-3.5 w-3.5" />
                    前往配置模型槽位
                  </button>
                </div>
              </div>
            </div>
          )}

          {streamError && (
            <div className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-600 dark:text-rose-400">
              问答流式异常：{streamError}
            </div>
          )}

          {messages.length === 0 ? (
            <div className="flex h-full flex-col items-center justify-center py-12 text-center">
              <div className="flex h-12 w-12 items-center justify-center rounded-2xl bg-sky-500/15 text-sky-500">
                <Sparkles className="h-6 w-6" />
              </div>
              <h3 className="mt-3 text-sm font-semibold text-slate-900 dark:text-slate-100">
                个人知识库与跨设备 Agent 对话混合问答
              </h3>
              <p className="mt-1 max-w-md text-xs text-slate-500 dark:text-slate-400">
                支持 SQLite FTS5 + 内置向量 RRF 混合检索。回答中的所有 `[1]`、`[2]` 均可点击溯源到原始 Markdown/PDF 片段或具体 Agent 对话轮次。
              </p>
              <div className="mt-4 flex flex-wrap justify-center gap-2">
                {[
                  '总结我最近在不同设备上排查 SQLite 锁的问题与解决方案',
                  '查找所有关于部署 Caddy 与 Docker 的历史笔记',
                  '最近一次 Handoff 留下了哪些待处理项？',
                ].map((prompt) => (
                  <button
                    key={prompt}
                    type="button"
                    onClick={() => setQuestion(prompt)}
                    className="rounded-lg border border-slate-200 bg-slate-50 px-3 py-1.5 text-xs text-slate-600 transition hover:border-sky-500/50 hover:text-sky-600 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-300"
                  >
                    {prompt}
                  </button>
                ))}
              </div>
            </div>
          ) : (
            messages.map((msg) => {
              const isUser = msg.role === 'user';
              return (
                <div
                  key={msg.id}
                  className={`flex items-start gap-2.5 ${isUser ? 'flex-row-reverse' : ''}`}
                >
                  <div
                    className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-lg ${
                      isUser
                        ? 'bg-sky-600 text-white'
                        : 'bg-indigo-500/15 text-indigo-600 dark:text-indigo-300'
                    }`}
                  >
                    {isUser ? <User className="h-4 w-4" /> : <Bot className="h-4 w-4" />}
                  </div>

                  <div
                    className={`min-w-0 max-w-[88%] rounded-xl border px-3.5 py-2.5 ${
                      isUser
                        ? 'border-sky-500/30 bg-sky-600 text-white'
                        : 'border-slate-200 bg-slate-50/70 dark:border-slate-800 dark:bg-slate-900/70'
                    }`}
                  >
                    {isUser ? (
                      <p className="whitespace-pre-wrap text-sm leading-relaxed">{msg.content_md}</p>
                    ) : (
                      <>
                        {msg.content_md ? (
                          <MarkdownRenderer
                            content={msg.content_md}
                            citations={msg.citations}
                            activeCitationIndex={focusedCitationIdx}
                            onCitationClick={(idx) =>
                              handleCitationBadgeClick(idx, msg.citations ?? [])
                            }
                          />
                        ) : (
                          <div className="flex items-center gap-2 py-1 text-xs text-slate-400">
                            <span className="h-2 w-2 animate-ping rounded-full bg-sky-500" />
                            <span>正在检索语料并流式生成回答...</span>
                          </div>
                        )}

                        {(msg.citations?.length > 0 || msg.model_id) && (
                          <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200/70 pt-2 text-[10px] text-slate-400 dark:border-slate-800">
                            <div className="flex flex-wrap items-center gap-1">
                              {msg.citations?.length > 0 && (
                                <button
                                  type="button"
                                  onClick={() => {
                                    setActiveCitations(msg.citations);
                                    setFocusedCitationIdx(msg.citations[0]?.index ?? null);
                                  }}
                                  className="rounded bg-sky-500/10 px-1.5 py-0.5 font-medium text-sky-600 hover:bg-sky-500/20 dark:text-sky-300"
                                >
                                  共 {msg.citations.length} 条引用溯源
                                </button>
                              )}
                            </div>
                            {msg.model_id && (
                              <span className="font-mono">
                                {msg.model_id}
                                {msg.prompt_tokens || msg.completion_tokens
                                  ? ` · ${msg.prompt_tokens ?? 0}↑ / ${msg.completion_tokens ?? 0}↓`
                                  : ''}
                              </span>
                            )}
                          </div>
                        )}
                      </>
                    )}
                  </div>
                </div>
              );
            })
          )}
          <div ref={bottomRef} />
        </div>

        {/* Input Composer */}
        <form
          onSubmit={handleAsk}
          className="border-t border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-[#0f1624]"
        >
          <div className="flex items-end gap-2">
            <textarea
              rows={2}
              value={question}
              onChange={(e) => setQuestion(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault();
                  void handleAsk(e);
                }
              }}
              placeholder="输入问题，按 Enter 发送（Shift+Enter 换行）..."
              className="ap-input flex-1 resize-none text-xs leading-relaxed"
            />
            {isStreaming ? (
              <button
                type="button"
                onClick={() => abortRef.current?.abort()}
                className="ap-btn-danger h-10 shrink-0 px-3"
              >
                <Square className="h-3.5 w-3.5" />
                停止
              </button>
            ) : (
              <button
                type="submit"
                disabled={!question.trim()}
                className="ap-btn-primary h-10 shrink-0 px-3.5"
              >
                <Send className="h-3.5 w-3.5" />
                提问
              </button>
            )}
          </div>
        </form>
      </section>

      {/* Right Column: Citation Traceability Cards */}
      <aside className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-3">
        <div className="flex items-center justify-between border-b border-slate-200 px-3 py-2.5 dark:border-slate-800">
          <div className="flex items-center gap-1.5">
            <BookOpen className="h-3.5 w-3.5 text-sky-500" />
            <span className="text-xs font-semibold text-slate-800 dark:text-slate-100">
              引用溯源卡片 ({activeCitations.length})
            </span>
          </div>
          {focusedCitationIdx && (
            <span className="rounded bg-sky-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-sky-600 dark:text-sky-300">
              已聚焦 [{focusedCitationIdx}]
            </span>
          )}
        </div>

        <div className="flex-1 overflow-y-auto p-3 space-y-2.5">
          {activeCitations.length === 0 ? (
            <div className="p-6 text-center text-xs text-slate-400">
              点击回答中的 <span className="font-mono text-sky-500">[1]</span>、
              <span className="font-mono text-sky-500">[2]</span> 角标，即可在此展开原文片段或直达原 Agent 对话轮次。
            </div>
          ) : (
            activeCitations.map((c) => {
              const isFocused = focusedCitationIdx === c.index;
              const isSession = c.owner_type === 'agent_session';
              return (
                <div
                  key={`${c.chunk_id}-${c.index}`}
                  ref={(el) => {
                    citationRefs.current[c.index] = el;
                  }}
                  onClick={() => setFocusedCitationIdx(c.index)}
                  className={`cursor-pointer rounded-xl border p-3 transition ${
                    isFocused
                      ? 'border-sky-500 bg-sky-500/10 ring-1 ring-sky-500/30'
                      : 'border-slate-200 bg-slate-50/70 hover:border-sky-500/40 dark:border-slate-800 dark:bg-slate-900/60'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span className="flex h-5 min-w-[20px] shrink-0 items-center justify-center rounded bg-sky-600 px-1 font-mono text-[10px] font-bold text-white">
                        {c.index}
                      </span>
                      <span className="truncate text-xs font-semibold text-slate-900 dark:text-slate-100">
                        {c.title}
                      </span>
                    </div>
                    <span className="shrink-0 font-mono text-[10px] text-slate-400">
                      {c.score ? c.score.toFixed(2) : ''}
                    </span>
                  </div>

                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[10px]">
                    <span className="inline-flex items-center gap-1 rounded bg-slate-200/80 px-1.5 py-0.5 text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                      {isSession ? (
                        <MessageSquareText className="h-2.5 w-2.5 text-emerald-500" />
                      ) : (
                        <FileText className="h-2.5 w-2.5 text-sky-500" />
                      )}
                      {isSession ? `Agent 对话 · ${agentLabel(c.agent_type)}` : kbSourceLabel(c.source_type)}
                    </span>
                    {c.project_id && projectMap.get(c.project_id) && (
                      <span className="rounded bg-slate-200/70 px-1.5 py-0.5 text-slate-500 dark:bg-slate-800">
                        {projectMap.get(c.project_id)!.name}
                      </span>
                    )}
                    {c.heading_path && (
                      <span className="truncate font-mono text-slate-400">{c.heading_path}</span>
                    )}
                  </div>

                  <p
                    className={`mt-2 whitespace-pre-wrap text-[11px] leading-relaxed text-slate-600 dark:text-slate-300 ${
                      isFocused ? '' : 'line-clamp-4'
                    }`}
                  >
                    {isFocused ? c.content_text || c.snippet : c.snippet || c.content_text}
                  </p>

                  <div className="mt-2.5 flex items-center justify-end border-t border-slate-200/60 pt-2 dark:border-slate-800">
                    {isSession ? (
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          navigateTo('archive', {
                            sessionId: c.owner_id,
                            highlightSeq: c.message_seq || 1,
                          });
                        }}
                        className="inline-flex items-center gap-1 text-[11px] font-semibold text-sky-600 hover:underline dark:text-sky-400"
                      >
                        <ExternalLink className="h-3 w-3" />
                        定位到原对话轮次 #{c.message_seq || 1}
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          onOpenDocument(c.owner_id);
                        }}
                        className="inline-flex items-center gap-1 text-[11px] font-semibold text-sky-600 hover:underline dark:text-sky-400"
                      >
                        <ExternalLink className="h-3 w-3" />
                        打开源知识文档
                      </button>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>
      </aside>
    </div>
  );
};
