import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  BookPlus,
  Bot,
  ChevronDown,
  ChevronRight,
  Download,
  FileArchive,
  FolderOpen,
  Laptop,
  MessageSquareText,
  Search,
  ShieldCheck,
  Terminal,
  User,
  Wrench,
  X,
} from 'lucide-react';
import type { SessionMessage } from '@shared/contracts';
import {
  downloadSessionRaw,
  getSession,
  listDevices,
  listProjects,
  listSessionMessages,
  listSessions,
  searchAll,
} from '@/lib/api';
import {
  agentBadgeClasses,
  agentLabel,
  formatBytes,
  formatDateTime,
  formatRelativeTime,
} from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { PromoteToKBModal, type PromoteTarget } from '@/components/PromoteToKBModal';

export const ArchivePage: React.FC = () => {
  const { routeParams, navigateTo, pushToast } = useApp();

  const [projectId, setProjectId] = useState(routeParams.projectId ?? '');
  const [deviceId, setDeviceId] = useState('');
  const [agentType, setAgentType] = useState('');
  const [searchInput, setSearchInput] = useState(routeParams.searchQuery ?? '');
  const [activeQuery, setActiveQuery] = useState(routeParams.searchQuery ?? '');

  const [selectedSessionId, setSelectedSessionId] = useState<string | null>(
    routeParams.sessionId ?? null,
  );
  const [highlightSeq, setHighlightSeq] = useState<number | null>(
    routeParams.highlightSeq ?? null,
  );
  const [messageLimit, setMessageLimit] = useState(300);
  const [expandedTools, setExpandedTools] = useState<Record<string, boolean>>({});
  const [selectedRawFile, setSelectedRawFile] = useState<string>('');
  const [downloadingFormat, setDownloadingFormat] = useState<'raw' | 'zst' | null>(null);
  const [promoteTarget, setPromoteTarget] = useState<PromoteTarget | null>(null);

  const msgRefs = useRef<Record<number, HTMLDivElement | null>>({});

  useEffect(() => {
    if (routeParams.sessionId) {
      setSelectedSessionId(routeParams.sessionId);
    }
    if (routeParams.highlightSeq) {
      setHighlightSeq(routeParams.highlightSeq);
      if (routeParams.highlightSeq > messageLimit) {
        setMessageLimit(routeParams.highlightSeq + 100);
      }
    }
    if (routeParams.searchQuery !== undefined) {
      setSearchInput(routeParams.searchQuery);
      setActiveQuery(routeParams.searchQuery);
    }
  }, [routeParams.sessionId, routeParams.highlightSeq, routeParams.searchQuery]); // eslint-disable-line react-hooks/exhaustive-deps

  const projectsQuery = useQuery({ queryKey: ['projects'], queryFn: () => listProjects() });
  const devicesQuery = useQuery({ queryKey: ['devices'], queryFn: listDevices });

  const sessionsQuery = useQuery({
    queryKey: ['sessions', { projectId, deviceId, agentType }],
    queryFn: () =>
      listSessions({
        project_id: projectId || undefined,
        device_id: deviceId || undefined,
        agent_type: agentType || undefined,
        limit: 80,
      }),
  });

  const searchQuery = useQuery({
    queryKey: ['search', { q: activeQuery, projectId, deviceId, agentType }],
    queryFn: () =>
      searchAll({
        q: activeQuery,
        project_id: projectId || undefined,
        device_id: deviceId || undefined,
        agent_type: agentType || undefined,
        limit: 40,
      }),
    enabled: activeQuery.trim().length > 0,
  });

  const sessionDetailQuery = useQuery({
    queryKey: ['session', selectedSessionId],
    queryFn: () => getSession(selectedSessionId!),
    enabled: Boolean(selectedSessionId),
  });

  const sessionMessagesQuery = useQuery({
    queryKey: ['session-messages', selectedSessionId, messageLimit],
    queryFn: () => listSessionMessages(selectedSessionId!, { after_seq: 0, limit: messageLimit }),
    enabled: Boolean(selectedSessionId),
  });

  // Auto-select first session if none selected and sessions loaded
  useEffect(() => {
    if (!selectedSessionId && sessionsQuery.data && sessionsQuery.data.length > 0 && !activeQuery) {
      setSelectedSessionId(sessionsQuery.data[0].id);
    }
  }, [selectedSessionId, sessionsQuery.data, activeQuery]);

  // Reset raw file selection when session changes
  useEffect(() => {
    const rawFiles = sessionDetailQuery.data?.raw_files ?? [];
    setSelectedRawFile(rawFiles[0] ?? '');
  }, [sessionDetailQuery.data?.session?.id, sessionDetailQuery.data?.raw_files]);

  // Scroll to highlighted message turn once messages are rendered
  useEffect(() => {
    if (!highlightSeq || !sessionMessagesQuery.data?.length) return;
    const el = msgRefs.current[highlightSeq];
    if (el) {
      setTimeout(() => {
        el.scrollIntoView({ behavior: 'smooth', block: 'center' });
      }, 60);
    }
  }, [highlightSeq, sessionMessagesQuery.data, selectedSessionId]);

  const projects = projectsQuery.data ?? [];
  const devices = devicesQuery.data ?? [];
  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);
  const deviceMap = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices]);

  const activeSession = sessionDetailQuery.data?.session;
  const rawFiles = sessionDetailQuery.data?.raw_files ?? [];
  const messages = sessionMessagesQuery.data ?? [];

  const handleSearchSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setActiveQuery(searchInput.trim());
  };

  const handleOpenSearchHit = (sessionId: string, seq: number) => {
    setSelectedSessionId(sessionId);
    setHighlightSeq(seq);
    if (seq > messageLimit) {
      setMessageLimit(seq + 100);
    }
  };

  const handleDownload = async (format: 'raw' | 'zst') => {
    if (!selectedSessionId) return;
    setDownloadingFormat(format);
    try {
      await downloadSessionRaw(selectedSessionId, format, selectedRawFile || undefined);
      pushToast('success', `已开始下载 ${format === 'zst' ? '.zst 压缩归档' : '.jsonl 原始日志'}`);
    } catch (err) {
      pushToast('error', '下载归档失败', (err as Error).message);
    } finally {
      setDownloadingFormat(null);
    }
  };

  const handlePromoteSession = () => {
    if (!activeSession) return;
    const excerpt = messages
      .filter((m) => m.role === 'user' || m.role === 'assistant')
      .slice(0, 14)
      .map(
        (m) =>
          `### ${m.role === 'user' ? '用户提问' : 'Agent 回复'} (#${m.seq})\n\n${m.content_text.slice(0, 800)}`,
      )
      .join('\n\n');
    setPromoteTarget({
      sessionId: activeSession.id,
      projectId: activeSession.project_id,
      defaultTitle: activeSession.title || `Agent 对话沉淀 (${agentLabel(activeSession.agent_type)})`,
      defaultContentMd: `# ${activeSession.title || 'Agent 排障与开发复盘'}\n\n${excerpt}`,
      defaultTags: ['session', activeSession.agent_type],
    });
  };

  const shouldCollapseMessage = (msg: SessionMessage): boolean => {
    if (msg.seq === highlightSeq) return false;
    if (expandedTools[msg.id] !== undefined) return !expandedTools[msg.id];
    if (msg.is_collapsed) return true;
    if (msg.role === 'tool' && msg.content_text.length > 220) return true;
    return false;
  };

  const toggleMessageCollapse = (msg: SessionMessage) => {
    const currentlyCollapsed = shouldCollapseMessage(msg);
    setExpandedTools((prev) => ({ ...prev, [msg.id]: currentlyCollapsed }));
  };

  return (
    <div className="flex h-[calc(100vh-5.5rem)] flex-col gap-3.5">
      {/* Multi-dim Filters + FTS5 Full-Text Search Bar */}
      <div className="ap-card flex flex-wrap items-center gap-2.5 p-3">
        <form onSubmit={handleSearchSubmit} className="relative flex min-w-[240px] flex-1 items-center gap-2">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
          <input
            type="search"
            value={searchInput}
            onChange={(e) => setSearchInput(e.target.value)}
            placeholder="FTS5 全文检索 Agent 对话、报错堆栈、命令与 Handoff..."
            className="ap-input py-1.5 pl-9 pr-8 text-xs"
          />
          {activeQuery && (
            <button
              type="button"
              onClick={() => {
                setSearchInput('');
                setActiveQuery('');
              }}
              className="absolute right-16 rounded p-0.5 text-slate-400 hover:text-slate-700"
              aria-label="清除搜索"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <button type="submit" className="ap-btn-primary shrink-0 py-1.5 text-xs">
            检索
          </button>
        </form>

        <select
          value={projectId}
          onChange={(e) => setProjectId(e.target.value)}
          className="ap-select py-1.5 text-xs"
        >
          <option value="">全部项目</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>

        <select
          value={deviceId}
          onChange={(e) => setDeviceId(e.target.value)}
          className="ap-select py-1.5 text-xs"
        >
          <option value="">全部设备</option>
          {devices.map((d) => (
            <option key={d.id} value={d.id}>
              {d.name}
            </option>
          ))}
        </select>

        <select
          value={agentType}
          onChange={(e) => setAgentType(e.target.value)}
          className="ap-select py-1.5 text-xs"
        >
          <option value="">全部 Agent</option>
          <option value="antigravity">Antigravity (AGY)</option>
          <option value="claude_code">Claude Code</option>
          <option value="codex">Codex CLI</option>
        </select>
      </div>

      {/* Main Master-Detail Split */}
      <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 lg:grid-cols-12">
        {/* Left List: Search Hits OR Sessions */}
        <aside className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-4">
          {activeQuery ? (
            <>
              <div className="flex items-center justify-between border-b border-slate-200 px-3.5 py-2.5 text-xs dark:border-slate-800">
                <span className="font-semibold text-slate-800 dark:text-slate-100">
                  全文检索结果：「{activeQuery}」
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setSearchInput('');
                    setActiveQuery('');
                  }}
                  className="text-sky-600 hover:underline dark:text-sky-400"
                >
                  返回会话列表
                </button>
              </div>
              <div className="flex-1 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
                {searchQuery.isLoading ? (
                  <div className="p-6 text-center text-xs text-slate-400">FTS5 正在检索...</div>
                ) : (searchQuery.data?.session_hits.length ?? 0) === 0 &&
                  (searchQuery.data?.handoff_hits.length ?? 0) === 0 &&
                  (searchQuery.data?.kb_hits?.length ?? 0) === 0 ? (
                  <div className="p-8 text-center text-xs text-slate-400">
                    未找到与「{activeQuery}」匹配的对话或记录
                  </div>
                ) : (
                  <>
                    {(searchQuery.data?.session_hits ?? []).map((hit) => {
                      const isSelected =
                        selectedSessionId === hit.session_id && highlightSeq === hit.seq;
                      return (
                        <button
                          key={`${hit.session_id}-${hit.message_id}`}
                          type="button"
                          onClick={() => handleOpenSearchHit(hit.session_id, hit.seq)}
                          className={`block w-full px-3.5 py-2.5 text-left transition hover:bg-slate-50 dark:hover:bg-slate-800/50 ${
                            isSelected ? 'bg-sky-500/10' : ''
                          }`}
                        >
                          <div className="flex items-center justify-between gap-2 text-[10px]">
                            <div className="flex items-center gap-1.5">
                              <span
                                className={`rounded border px-1.5 py-0.5 font-mono ${agentBadgeClasses(hit.agent_type)}`}
                              >
                                {agentLabel(hit.agent_type)}
                              </span>
                              <span className="rounded bg-sky-500/15 px-1.5 py-0.5 font-mono font-semibold text-sky-600 dark:text-sky-300">
                                轮次 #{hit.seq}
                              </span>
                              <span className="text-slate-400">{hit.role}</span>
                            </div>
                            <span className="text-slate-400">{formatRelativeTime(hit.timestamp)}</span>
                          </div>
                          <p className="mt-1.5 line-clamp-3 text-xs leading-relaxed text-slate-700 dark:text-slate-200">
                            {hit.snippet}
                          </p>
                          <div className="mt-1 text-[10px] text-slate-400">
                            {projectMap.get(hit.project_id)?.name ?? hit.project_id} ·{' '}
                            {deviceMap.get(hit.device_id)?.name ?? hit.device_id}
                          </div>
                        </button>
                      );
                    })}

                    {(searchQuery.data?.kb_hits ?? []).length > 0 && (
                      <div className="bg-slate-50/80 px-3.5 py-2 dark:bg-slate-900/50">
                        <div className="mb-1 text-[10px] font-semibold uppercase text-slate-400">
                          知识库命中 ({searchQuery.data!.kb_hits!.length})
                        </div>
                        {searchQuery.data!.kb_hits!.map((kh) => (
                          <button
                            key={kh.chunk_id}
                            type="button"
                            onClick={() =>
                              navigateTo('kb', { kbTab: 'docs', kbDocId: kh.owner_id })
                            }
                            className="mt-1 block w-full rounded bg-white p-2 text-left text-xs hover:bg-sky-500/5 dark:bg-slate-900"
                          >
                            <div className="font-semibold text-sky-600 dark:text-sky-400">
                              {kh.title}
                            </div>
                            <p className="mt-0.5 line-clamp-2 text-[11px] text-slate-500">
                              {kh.snippet}
                            </p>
                          </button>
                        ))}
                      </div>
                    )}
                  </>
                )}
              </div>
            </>
          ) : (
            <>
              <div className="flex items-center justify-between border-b border-slate-200 px-3.5 py-2.5 text-xs dark:border-slate-800">
                <span className="font-semibold text-slate-800 dark:text-slate-100">
                  已备份 Agent 会话 ({sessionsQuery.data?.length ?? 0})
                </span>
                <span className="text-[10px] text-slate-400">按活跃时间倒序</span>
              </div>
              <div className="flex-1 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
                {sessionsQuery.isLoading ? (
                  <div className="p-6 text-center text-xs text-slate-400">正在加载会话档案...</div>
                ) : (sessionsQuery.data?.length ?? 0) === 0 ? (
                  <div className="p-8 text-center text-xs text-slate-400">
                    暂无已同步的 Agent 对话记录
                  </div>
                ) : (
                  sessionsQuery.data!.map((s) => {
                    const isSelected = selectedSessionId === s.id;
                    return (
                      <button
                        key={s.id}
                        type="button"
                        onClick={() => {
                          setSelectedSessionId(s.id);
                          setHighlightSeq(null);
                        }}
                        className={`block w-full px-3.5 py-3 text-left transition hover:bg-slate-50 dark:hover:bg-slate-800/50 ${
                          isSelected ? 'border-l-2 border-l-sky-500 bg-sky-500/10' : ''
                        }`}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span
                            className={`rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold ${agentBadgeClasses(s.agent_type)}`}
                          >
                            {agentLabel(s.agent_type)}
                          </span>
                          <span className="text-[10px] text-slate-400">
                            {formatRelativeTime(s.last_active_at)}
                          </span>
                        </div>
                        <div className="mt-1.5 truncate text-xs font-semibold text-slate-900 dark:text-slate-100">
                          {s.title || s.external_session_id}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] text-slate-500 dark:text-slate-400">
                          <span>{projectMap.get(s.project_id)?.name ?? '未绑定项目'}</span>
                          <span>·</span>
                          <span>{deviceMap.get(s.device_id)?.name ?? s.device_id}</span>
                          <span>·</span>
                          <span className="font-mono">{s.message_count} 条</span>
                          {s.redaction_count > 0 && (
                            <span className="inline-flex items-center gap-0.5 rounded bg-emerald-500/15 px-1 text-emerald-600 dark:text-emerald-400">
                              <ShieldCheck className="h-2.5 w-2.5" />
                              脱敏 {s.redaction_count}
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })
                )}
              </div>
            </>
          )}
        </aside>

        {/* Right Detail: Unified Readable Conversation Reader */}
        <section className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-8">
          {!selectedSessionId ? (
            <div className="flex flex-1 flex-col items-center justify-center p-10 text-center text-slate-400">
              <MessageSquareText className="h-10 w-10 opacity-40" />
              <p className="mt-2 text-sm">请从左侧选择一条 Agent 对话或检索命中项</p>
            </div>
          ) : sessionDetailQuery.isLoading ? (
            <div className="flex flex-1 items-center justify-center text-xs text-slate-400">
              正在读取会话详情与消息流...
            </div>
          ) : !activeSession ? (
            <div className="flex flex-1 items-center justify-center text-xs text-rose-500">
              未找到对应会话记录
            </div>
          ) : (
            <>
              {/* Session Reader Header */}
              <div className="border-b border-slate-200 bg-slate-50/70 px-4 py-3 dark:border-slate-800 dark:bg-slate-900/50">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span
                        className={`rounded border px-2 py-0.5 font-mono text-[11px] font-semibold ${agentBadgeClasses(activeSession.agent_type)}`}
                      >
                        {agentLabel(activeSession.agent_type)}
                      </span>
                      <h2 className="truncate text-sm font-bold text-slate-900 dark:text-white">
                        {activeSession.title || activeSession.external_session_id}
                      </h2>
                      <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/30 bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
                        <ShieldCheck className="h-3 w-3" />
                        已脱敏 {activeSession.redaction_count} 处
                      </span>
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-slate-500 dark:text-slate-400">
                      <span className="inline-flex items-center gap-1">
                        <Laptop className="h-3 w-3" />
                        {deviceMap.get(activeSession.device_id)?.name ?? activeSession.device_id}
                      </span>
                      {activeSession.local_path && (
                        <span className="inline-flex items-center gap-1 font-mono text-[10px]">
                          <FolderOpen className="h-3 w-3" />
                          {activeSession.local_path}
                        </span>
                      )}
                      <span>
                        原始 {formatBytes(activeSession.raw_size_bytes)} / 压缩{' '}
                        {formatBytes(activeSession.compressed_size_bytes)}
                      </span>
                      <span>更新于 {formatDateTime(activeSession.last_active_at)}</span>
                    </div>
                  </div>

                  {/* Download Raw & Promote Actions */}
                  <div className="flex flex-wrap items-center gap-1.5">
                    {rawFiles.length > 1 && (
                      <select
                        value={selectedRawFile}
                        onChange={(e) => setSelectedRawFile(e.target.value)}
                        className="ap-select py-1 text-[11px] font-mono"
                      >
                        {rawFiles.map((f) => (
                          <option key={f} value={f}>
                            {f}
                          </option>
                        ))}
                      </select>
                    )}
                    <button
                      type="button"
                      disabled={downloadingFormat !== null}
                      onClick={() => void handleDownload('zst')}
                      className="ap-btn-secondary px-2.5 py-1 text-xs"
                      title="下载 Zstd 压缩原始归档"
                    >
                      <FileArchive className="h-3.5 w-3.5" />
                      {downloadingFormat === 'zst' ? '下载中...' : '.zst'}
                    </button>
                    <button
                      type="button"
                      disabled={downloadingFormat !== null}
                      onClick={() => void handleDownload('raw')}
                      className="ap-btn-secondary px-2.5 py-1 text-xs"
                      title="下载解压后的原始 JSONL 文件"
                    >
                      <Download className="h-3.5 w-3.5" />
                      {downloadingFormat === 'raw' ? '下载中...' : '.jsonl'}
                    </button>
                    <button
                      type="button"
                      onClick={handlePromoteSession}
                      className="ap-btn-primary px-2.5 py-1 text-xs"
                    >
                      <BookPlus className="h-3.5 w-3.5" />
                      沉淀为知识
                    </button>
                  </div>
                </div>
              </div>

              {/* Conversation Messages Stream */}
              <div className="flex-1 overflow-y-auto p-4 space-y-3">
                {sessionMessagesQuery.isLoading ? (
                  <div className="p-8 text-center text-xs text-slate-400">正在加载对话轮次...</div>
                ) : messages.length === 0 ? (
                  <div className="p-8 text-center text-xs text-slate-400">
                    该会话暂无可展示的归一化消息（仍可点击上方按钮下载原始归档文件）。
                  </div>
                ) : (
                  <>
                    {messages.map((msg) => {
                      const isHighlighted = highlightSeq === msg.seq;
                      const collapsed = shouldCollapseMessage(msg);
                      const isTool = msg.role === 'tool';
                      const isSystem = msg.role === 'system';
                      const isUser = msg.role === 'user';

                      const roleBadge = isUser
                        ? { label: 'User', icon: User, cls: 'bg-sky-500/15 text-sky-600 dark:text-sky-300' }
                        : isTool
                          ? { label: msg.tool_name || 'Tool', icon: Wrench, cls: 'bg-amber-500/15 text-amber-700 dark:text-amber-300' }
                          : isSystem
                            ? { label: 'System', icon: Terminal, cls: 'bg-slate-500/15 text-slate-600 dark:text-slate-300' }
                            : { label: 'Assistant', icon: Bot, cls: 'bg-indigo-500/15 text-indigo-600 dark:text-indigo-300' };

                      const RoleIcon = roleBadge.icon;

                      return (
                        <div
                          key={msg.id}
                          ref={(el) => {
                            msgRefs.current[msg.seq] = el;
                          }}
                          className={`rounded-xl border p-3 transition ${
                            isHighlighted
                              ? 'ap-highlight-turn border-sky-500 bg-sky-500/10 ring-1 ring-sky-500/40'
                              : isUser
                                ? 'border-sky-500/20 bg-sky-500/5'
                                : isTool
                                  ? 'border-slate-200/80 bg-slate-50/90 dark:border-slate-800 dark:bg-slate-900/70'
                                  : 'border-slate-200 bg-white dark:border-slate-800 dark:bg-[#11192a]'
                          }`}
                        >
                          <div className="mb-1.5 flex items-center justify-between gap-2">
                            <div className="flex items-center gap-2">
                              <span
                                className={`inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-[11px] font-semibold ${roleBadge.cls}`}
                              >
                                <RoleIcon className="h-3 w-3" />
                                {roleBadge.label}
                              </span>
                              <span className="font-mono text-[11px] text-slate-400">
                                #{msg.seq}
                              </span>
                              {isHighlighted && (
                                <span className="rounded bg-sky-500 px-1.5 py-0.5 text-[10px] font-semibold text-white">
                                  定位命中
                                </span>
                              )}
                            </div>
                            <span className="text-[10px] text-slate-400">
                              {formatDateTime(msg.timestamp)}
                            </span>
                          </div>

                          {isTool || msg.is_collapsed ? (
                            <div>
                              <button
                                type="button"
                                onClick={() => toggleMessageCollapse(msg)}
                                className="flex w-full items-center justify-between gap-2 rounded-lg bg-slate-200/60 px-2.5 py-1.5 text-left text-xs text-slate-700 transition hover:bg-slate-200 dark:bg-slate-800/80 dark:text-slate-300 dark:hover:bg-slate-800"
                              >
                                <span className="flex min-w-0 items-center gap-1.5 truncate font-mono text-[11px]">
                                  {collapsed ? (
                                    <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                                  ) : (
                                    <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-400" />
                                  )}
                                  <span className="truncate">
                                    {msg.tool_summary ||
                                      `${msg.tool_name || '工具输出'} (${msg.content_text.length} 字符)`}
                                  </span>
                                </span>
                                <span className="shrink-0 text-[10px] text-sky-600 dark:text-sky-400">
                                  {collapsed ? '点击展开' : '收起'}
                                </span>
                              </button>
                              {!collapsed && (
                                <pre className="mt-2 max-h-96 overflow-auto rounded-lg bg-[#0b1120] p-3 font-mono text-xs leading-relaxed text-slate-200 whitespace-pre-wrap break-words">
                                  {msg.content_text}
                                </pre>
                              )}
                            </div>
                          ) : (
                            <MarkdownRenderer content={msg.content_text} />
                          )}
                        </div>
                      );
                    })}

                    {activeSession.message_count > messages.length && (
                      <div className="pt-2 text-center">
                        <button
                          type="button"
                          onClick={() => setMessageLimit((n) => n + 300)}
                          className="ap-btn-secondary text-xs"
                        >
                          加载更多轮次（已加载 {messages.length} / {activeSession.message_count}）
                        </button>
                      </div>
                    )}
                  </>
                )}
              </div>
            </>
          )}
        </section>
      </div>

      <PromoteToKBModal
        target={promoteTarget}
        projects={projects}
        onClose={() => setPromoteTarget(null)}
      />
    </div>
  );
};
