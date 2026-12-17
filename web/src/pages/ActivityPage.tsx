import React, { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  BookPlus,
  Check,
  CheckCircle2,
  Clock,
  Copy,
  FileCode2,
  GitBranch,
  GitCommit,
  Laptop,
  ListTodo,
  MessageSquareText,
  Plus,
  Sparkles,
} from 'lucide-react';
import type { AgentType, HandoffSnapshot } from '@shared/contracts';
import {
  createHandoff,
  getTimeline,
  listDevices,
  listHandoffs,
  listProjects,
} from '@/lib/api';
import {
  agentBadgeClasses,
  agentLabel,
  copyToClipboard,
  formatDateTime,
  formatRelativeTime,
  handoffSourceLabel,
  handoffToMarkdown,
} from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';
import { PromoteToKBModal, type PromoteTarget } from '@/components/PromoteToKBModal';

function splitLines(raw: string): string[] {
  return raw
    .split('\n')
    .map((s) => s.trim())
    .filter(Boolean);
}

export const ActivityPage: React.FC = () => {
  const queryClient = useQueryClient();
  const { routeParams, navigateTo, pushToast } = useApp();

  const [projectId, setProjectId] = useState(routeParams.projectId ?? '');
  const [deviceId, setDeviceId] = useState('');
  const [agentType, setAgentType] = useState('');
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [promoteTarget, setPromoteTarget] = useState<PromoteTarget | null>(null);

  // Manual Handoff modal
  const [modalOpen, setModalOpen] = useState(false);
  const [hProjectId, setHProjectId] = useState('');
  const [hDeviceId, setHDeviceId] = useState('');
  const [hAgentType, setHAgentType] = useState<AgentType>('antigravity');
  const [hSummary, setHSummary] = useState('');
  const [hCompleted, setHCompleted] = useState('');
  const [hNextSteps, setHNextSteps] = useState('');
  const [hBlockers, setHBlockers] = useState('');
  const [hBranch, setHBranch] = useState('');
  const [hCommit, setHCommit] = useState('');
  const [hFiles, setHFiles] = useState('');

  useEffect(() => {
    if (routeParams.projectId !== undefined) {
      setProjectId(routeParams.projectId);
    }
  }, [routeParams.projectId]);

  const projectsQuery = useQuery({ queryKey: ['projects'], queryFn: () => listProjects() });
  const devicesQuery = useQuery({ queryKey: ['devices'], queryFn: listDevices });
  const handoffsQuery = useQuery({
    queryKey: ['handoffs', { projectId, deviceId, agentType }],
    queryFn: () =>
      listHandoffs({
        project_id: projectId || undefined,
        device_id: deviceId || undefined,
        agent_type: agentType || undefined,
        limit: 50,
      }),
  });
  const timelineQuery = useQuery({
    queryKey: ['timeline', 'activities', projectId],
    queryFn: () => getTimeline({ project_id: projectId || undefined, limit: 60 }),
  });

  const createMutation = useMutation({
    mutationFn: () =>
      createHandoff({
        project_id: hProjectId,
        device_id: hDeviceId || undefined,
        agent_type: hAgentType,
        source: 'manual',
        summary: hSummary.trim(),
        completed_items: splitLines(hCompleted),
        next_steps: splitLines(hNextSteps),
        blockers: splitLines(hBlockers),
        git_branch: hBranch.trim(),
        git_commit: hCommit.trim(),
        touched_files: splitLines(hFiles),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['handoffs'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('success', '跨设备交接卡片已发布');
      setModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '创建交接失败', err.message),
  });

  const projects = projectsQuery.data ?? [];
  const devices = devicesQuery.data ?? [];
  const handoffs = handoffsQuery.data ?? [];
  const activities = (timelineQuery.data?.activities ?? []).filter((a) => {
    if (deviceId && a.device_id !== deviceId) return false;
    if (agentType && a.agent_type !== agentType) return false;
    return true;
  });

  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);
  const deviceMap = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices]);

  const openCreateModal = () => {
    setHProjectId(projectId || projects[0]?.id || '');
    setHDeviceId(deviceId || devices[0]?.id || '');
    setHAgentType('antigravity');
    setHSummary('');
    setHCompleted('');
    setHNextSteps('');
    setHBlockers('');
    setHBranch('');
    setHCommit('');
    setHFiles('');
    setModalOpen(true);
  };

  const handleCopyMarkdown = async (h: HandoffSnapshot) => {
    const md = handoffToMarkdown(
      h,
      projectMap.get(h.project_id)?.name,
      deviceMap.get(h.device_id)?.name,
    );
    if (await copyToClipboard(md)) {
      setCopiedId(h.id);
      pushToast('success', '已复制交接 Markdown');
      setTimeout(() => setCopiedId((cur) => (cur === h.id ? null : cur)), 2000);
    }
  };

  const handlePromoteHandoff = (h: HandoffSnapshot) => {
    const projName = projectMap.get(h.project_id)?.name;
    const devName = deviceMap.get(h.device_id)?.name;
    setPromoteTarget({
      handoffId: h.id,
      projectId: h.project_id,
      defaultTitle: `${projName ? `[${projName}] ` : ''}${h.summary.slice(0, 48)}`,
      defaultContentMd: handoffToMarkdown(h, projName, devName),
      defaultTags: ['handoff', h.agent_type, h.git_branch].filter(Boolean),
    });
  };

  const sourceBadgeClass = (source: string) => {
    if (source === 'mcp') return 'bg-sky-500/15 text-sky-600 dark:text-sky-300 border-sky-500/30';
    if (source === 'llm_fallback')
      return 'bg-purple-500/15 text-purple-600 dark:text-purple-300 border-purple-500/30';
    return 'bg-slate-500/15 text-slate-600 dark:text-slate-300 border-slate-500/30';
  };

  return (
    <div className="space-y-4">
      {/* Filter Toolbar */}
      <div className="ap-card flex flex-wrap items-center justify-between gap-2.5 p-3.5">
        <div className="flex flex-wrap items-center gap-2">
          <select
            value={projectId}
            onChange={(e) => setProjectId(e.target.value)}
            className="ap-select text-xs"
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
            className="ap-select text-xs"
          >
            <option value="">全部设备</option>
            {devices.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name} ({d.os})
              </option>
            ))}
          </select>

          <select
            value={agentType}
            onChange={(e) => setAgentType(e.target.value)}
            className="ap-select text-xs"
          >
            <option value="">全部 Agent</option>
            <option value="antigravity">Antigravity (AGY)</option>
            <option value="claude_code">Claude Code</option>
            <option value="codex">Codex CLI</option>
          </select>
        </div>

        <button
          type="button"
          onClick={openCreateModal}
          disabled={projects.length === 0}
          className="ap-btn-primary py-1.5 text-xs"
        >
          <Plus className="h-3.5 w-3.5" />
          手动新建 Handoff
        </button>
      </div>

      {/* Main Split Grid */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-12">
        {/* Left: Cross-Device Handoff Snapshots */}
        <section className="space-y-3 xl:col-span-8">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              跨设备 Handoff 交接卡片 ({handoffs.length})
            </h2>
            <span className="text-[11px] text-slate-400">
              换机继续开发时可复制 Markdown 或经由 MCP 自动注入上下文
            </span>
          </div>

          {handoffsQuery.isLoading ? (
            <div className="ap-card p-8 text-center text-xs text-slate-500">正在加载交接记录...</div>
          ) : handoffs.length === 0 ? (
            <div className="ap-card p-8 text-center text-sm text-slate-500">
              暂无跨设备 Handoff 卡片。可通过本地 MCP `create_handoff` 上报，或点击右上角手动创建。
            </div>
          ) : (
            <div className="space-y-3">
              {handoffs.map((h) => {
                const proj = projectMap.get(h.project_id);
                const dev = deviceMap.get(h.device_id);
                return (
                  <article key={h.id} className="ap-card p-4">
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span
                          className={`inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] font-medium ${sourceBadgeClass(h.source)}`}
                        >
                          {h.source === 'llm_fallback' && <Sparkles className="h-3 w-3" />}
                          {handoffSourceLabel(h.source)}
                        </span>
                        <span
                          className={`rounded border px-2 py-0.5 font-mono text-[11px] font-medium ${agentBadgeClasses(h.agent_type)}`}
                        >
                          {agentLabel(h.agent_type)}
                        </span>
                        {proj && (
                          <span className="inline-flex items-center gap-1.5 rounded bg-slate-100 px-2 py-0.5 text-[11px] font-semibold text-slate-700 dark:bg-slate-800 dark:text-slate-200">
                            <span
                              className="h-2 w-2 rounded-full"
                              style={{ backgroundColor: proj.color || '#38bdf8' }}
                            />
                            {proj.name}
                          </span>
                        )}
                        {dev && (
                          <span className="inline-flex items-center gap-1 rounded bg-slate-100 px-2 py-0.5 text-[11px] text-slate-500 dark:bg-slate-800 dark:text-slate-400">
                            <Laptop className="h-3 w-3" />
                            {dev.name}
                          </span>
                        )}
                      </div>

                      <div className="flex items-center gap-1.5">
                        <span
                          title={formatDateTime(h.created_at)}
                          className="text-[11px] text-slate-400"
                        >
                          {formatRelativeTime(h.created_at)}
                        </span>
                        <button
                          type="button"
                          onClick={() => void handleCopyMarkdown(h)}
                          className="ap-btn-secondary px-2 py-1 text-[11px]"
                        >
                          {copiedId === h.id ? (
                            <Check className="h-3 w-3 text-emerald-500" />
                          ) : (
                            <Copy className="h-3 w-3" />
                          )}
                          <span>{copiedId === h.id ? '已复制' : '复制 MD'}</span>
                        </button>
                        <button
                          type="button"
                          onClick={() => handlePromoteHandoff(h)}
                          className="inline-flex items-center gap-1 rounded-lg border border-sky-500/30 bg-sky-500/10 px-2 py-1 text-[11px] font-medium text-sky-600 transition hover:bg-sky-500/20 dark:text-sky-300"
                        >
                          <BookPlus className="h-3 w-3" />
                          <span>沉淀为知识</span>
                        </button>
                      </div>
                    </div>

                    {/* Git Metadata */}
                    {(h.git_branch || h.git_commit || h.session_id) && (
                      <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] font-mono text-slate-500 dark:text-slate-400">
                        {h.git_branch && (
                          <span className="inline-flex items-center gap-1">
                            <GitBranch className="h-3 w-3 text-sky-500" />
                            {h.git_branch}
                          </span>
                        )}
                        {h.git_commit && (
                          <span className="inline-flex items-center gap-1">
                            <GitCommit className="h-3 w-3 text-slate-400" />
                            {h.git_commit.slice(0, 10)}
                          </span>
                        )}
                        {h.session_id && (
                          <button
                            type="button"
                            onClick={() => navigateTo('archive', { sessionId: h.session_id })}
                            className="inline-flex items-center gap-1 font-sans text-sky-600 hover:underline dark:text-sky-400"
                          >
                            <MessageSquareText className="h-3 w-3" />
                            查看关联原始对话
                          </button>
                        )}
                      </div>
                    )}

                    {/* Summary */}
                    <p className="mt-3 text-sm leading-relaxed text-slate-800 dark:text-slate-100">
                      {h.summary}
                    </p>

                    {/* Details Grid */}
                    <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2">
                      {h.completed_items?.length > 0 && (
                        <div className="ap-card-subtle p-2.5">
                          <div className="mb-1.5 flex items-center gap-1 text-[11px] font-semibold text-emerald-600 dark:text-emerald-400">
                            <CheckCircle2 className="h-3.5 w-3.5" />
                            已完成项 ({h.completed_items.length})
                          </div>
                          <ul className="space-y-1 text-xs text-slate-700 dark:text-slate-300">
                            {h.completed_items.map((item, idx) => (
                              <li key={idx} className="flex items-start gap-1.5">
                                <span className="mt-1 h-1.5 w-1.5 shrink-0 rounded-full bg-emerald-500" />
                                <span>{item}</span>
                              </li>
                            ))}
                          </ul>
                        </div>
                      )}

                      {h.next_steps?.length > 0 && (
                        <div className="ap-card-subtle p-2.5">
                          <div className="mb-1.5 flex items-center gap-1 text-[11px] font-semibold text-sky-600 dark:text-sky-400">
                            <ListTodo className="h-3.5 w-3.5" />
                            下一步计划 ({h.next_steps.length})
                          </div>
                          <ul className="space-y-1 text-xs text-slate-700 dark:text-slate-300">
                            {h.next_steps.map((step, idx) => (
                              <li key={idx} className="flex items-start gap-1.5">
                                <span className="mt-1 h-1.5 w-1.5 shrink-0 rounded-full bg-sky-500" />
                                <span>{step}</span>
                              </li>
                            ))}
                          </ul>
                        </div>
                      )}
                    </div>

                    {h.blockers?.length > 0 && (
                      <div className="mt-3 rounded-lg border border-rose-500/30 bg-rose-500/5 p-2.5">
                        <div className="mb-1 flex items-center gap-1 text-[11px] font-semibold text-rose-600 dark:text-rose-400">
                          <AlertTriangle className="h-3.5 w-3.5" />
                          阻塞项 ({h.blockers.length})
                        </div>
                        <ul className="space-y-1 text-xs text-rose-700 dark:text-rose-300">
                          {h.blockers.map((b, idx) => (
                            <li key={idx}>• {b}</li>
                          ))}
                        </ul>
                      </div>
                    )}

                    {h.touched_files?.length > 0 && (
                      <div className="mt-3 flex flex-wrap items-center gap-1.5">
                        <FileCode2 className="h-3.5 w-3.5 text-slate-400" />
                        {h.touched_files.map((f, idx) => (
                          <span
                            key={idx}
                            className="rounded bg-slate-100 px-2 py-0.5 font-mono text-[11px] text-slate-600 dark:bg-slate-800 dark:text-slate-300"
                          >
                            {f}
                          </span>
                        ))}
                      </div>
                    )}
                  </article>
                );
              })}
            </div>
          )}
        </section>

        {/* Right: Unified Development Activity Stream */}
        <section className="space-y-3 xl:col-span-4">
          <div className="flex items-center justify-between">
            <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              多设备开发活动时间流
            </h2>
            <Clock className="h-4 w-4 text-slate-400" />
          </div>

          <div className="ap-card p-3.5">
            {timelineQuery.isLoading ? (
              <div className="p-6 text-center text-xs text-slate-500">正在加载活动流...</div>
            ) : activities.length === 0 ? (
              <div className="p-6 text-center text-xs text-slate-400">暂无开发活动事件</div>
            ) : (
              <ol className="relative space-y-4 border-l border-slate-200 pl-4 dark:border-slate-800">
                {activities.map((item) => {
                  const dotColor =
                    item.kind === 'handoff'
                      ? 'bg-indigo-500'
                      : item.kind === 'session'
                        ? 'bg-emerald-500'
                        : 'bg-sky-500';
                  return (
                    <li key={`${item.kind}-${item.id}`} className="relative">
                      <span
                        className={`absolute -left-[21px] top-1.5 h-2.5 w-2.5 rounded-full ring-4 ring-white dark:ring-[#0f1624] ${dotColor}`}
                      />
                      <div className="flex items-center justify-between gap-2 text-[11px] text-slate-400">
                        <span className="font-mono uppercase">{item.kind}</span>
                        <span>{formatRelativeTime(item.timestamp)}</span>
                      </div>
                      <div className="mt-0.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
                        {item.title}
                      </div>
                      {item.summary && (
                        <p className="mt-0.5 line-clamp-3 text-xs text-slate-500 dark:text-slate-400">
                          {item.summary}
                        </p>
                      )}
                      <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] text-slate-400">
                        {projectMap.get(item.project_id) && (
                          <span>{projectMap.get(item.project_id)!.name}</span>
                        )}
                        {deviceMap.get(item.device_id) && (
                          <span>· {deviceMap.get(item.device_id)!.name}</span>
                        )}
                        {item.agent_type && <span>· {agentLabel(item.agent_type)}</span>}
                      </div>
                    </li>
                  );
                })}
              </ol>
            )}
          </div>
        </section>
      </div>

      {/* Manual Handoff Creation Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title="手动新建跨设备 Handoff 交接"
        subtitle="记录当前阶段成果、后续步骤与阻塞项，供其他开发机或 Agent 接续"
        maxWidthClass="max-w-2xl"
        footer={
          <>
            <button type="button" onClick={() => setModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="manual-handoff-form"
              disabled={createMutation.isPending}
              className="ap-btn-primary"
            >
              {createMutation.isPending ? '发布中...' : '发布交接卡片'}
            </button>
          </>
        }
      >
        <form
          id="manual-handoff-form"
          onSubmit={(e) => {
            e.preventDefault();
            createMutation.mutate();
          }}
          className="space-y-3"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                所属项目 *
              </label>
              <select
                required
                value={hProjectId}
                onChange={(e) => setHProjectId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">请选择项目</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                来源设备
              </label>
              <select
                value={hDeviceId}
                onChange={(e) => setHDeviceId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">默认 / 未指定</option>
                {devices.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                关联 Agent
              </label>
              <select
                value={hAgentType}
                onChange={(e) => setHAgentType(e.target.value as AgentType)}
                className="ap-select w-full text-xs"
              >
                <option value="antigravity">Antigravity (AGY)</option>
                <option value="claude_code">Claude Code</option>
                <option value="codex">Codex CLI</option>
              </select>
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              交接摘要 *
            </label>
            <textarea
              required
              rows={2}
              value={hSummary}
              onChange={(e) => setHSummary(e.target.value)}
              className="ap-input"
              placeholder="概括本次开发进展与当前所处上下文..."
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                已完成项（每行一条）
              </label>
              <textarea
                rows={3}
                value={hCompleted}
                onChange={(e) => setHCompleted(e.target.value)}
                className="ap-input text-xs"
                placeholder="完成后端 SSE 接口&#10;通过单元测试"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                下一步计划（每行一条）
              </label>
              <textarea
                rows={3}
                value={hNextSteps}
                onChange={(e) => setHNextSteps(e.target.value)}
                className="ap-input text-xs"
                placeholder="在 Linux 上验证构建脚本&#10;完善文档"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                阻塞项（每行一条，可选）
              </label>
              <textarea
                rows={2}
                value={hBlockers}
                onChange={(e) => setHBlockers(e.target.value)}
                className="ap-input text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                涉及文件（每行一个路径，可选）
              </label>
              <textarea
                rows={2}
                value={hFiles}
                onChange={(e) => setHFiles(e.target.value)}
                className="ap-input font-mono text-xs"
                placeholder="server/internal/kb/rag.go"
              />
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                Git 分支
              </label>
              <input
                type="text"
                value={hBranch}
                onChange={(e) => setHBranch(e.target.value)}
                className="ap-input font-mono text-xs"
                placeholder="main"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                Git Commit
              </label>
              <input
                type="text"
                value={hCommit}
                onChange={(e) => setHCommit(e.target.value)}
                className="ap-input font-mono text-xs"
                placeholder="a1b2c3d"
              />
            </div>
          </div>
        </form>
      </Modal>

      {/* Promote to Knowledge Base Modal */}
      <PromoteToKBModal
        target={promoteTarget}
        projects={projects}
        onClose={() => setPromoteTarget(null)}
      />
    </div>
  );
};
