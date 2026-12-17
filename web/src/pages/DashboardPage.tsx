import React, { useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertOctagon,
  ArrowRight,
  CheckCircle2,
  FileCode2,
  FolderGit2,
  FolderKanban,
  FolderOpen,
  GitBranch,
  HardDrive,
  Laptop,
  Link2,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Sparkles,
  Trash2,
} from 'lucide-react';
import type { ActivityDay, Device, Project, ProjectStatus } from '@shared/contracts';
import {
  createProject,
  createProjectBinding,
  deleteProject,
  deleteProjectBinding,
  getDashboardOverview,
  listProjectBindings,
  updateProject,
} from '@/lib/api';
import { desktopBridge } from '@/lib/desktopBridge';
import {
  agentBadgeClasses,
  agentLabel,
  deviceStatusLabel,
  formatRelativeTime,
  priorityBadgeClasses,
} from '@/lib/format';
import { parseGitConfigText, parseGitRepoInput } from '@/lib/gitRepo';
import { useApp } from '@/context/AppContext';
import { ImportGitRepoModal } from '@/components/ImportGitRepoModal';
import { Modal } from '@/components/Modal';

const PROJECT_COLORS = [
  '#38bdf8',
  '#818cf8',
  '#34d399',
  '#fbbf24',
  '#fb7185',
  '#a78bfa',
  '#2dd4bf',
  '#f97316',
];

function buildHeatmapCells(days: ActivityDay[]): ActivityDay[] {
  const map = new Map<string, ActivityDay>();
  for (const d of days) {
    map.set(d.date.slice(0, 10), d);
  }
  const result: ActivityDay[] = [];
  const today = new Date();
  // 84 days = 12 weeks
  for (let i = 83; i >= 0; i -= 1) {
    const dt = new Date(today.getTime() - i * 86_400_000);
    const iso = dt.toISOString().slice(0, 10);
    result.push(
      map.get(iso) ?? {
        date: iso,
        count: 0,
        sessions: 0,
        handoffs: 0,
        task_events: 0,
      },
    );
  }
  return result;
}

function heatmapCellColor(count: number): string {
  if (count <= 0) return 'bg-slate-200/75 dark:bg-slate-800/80';
  if (count <= 2) return 'bg-sky-300/70 dark:bg-sky-900';
  if (count <= 5) return 'bg-sky-400 dark:bg-sky-700';
  if (count <= 10) return 'bg-sky-500 dark:bg-sky-500';
  return 'bg-indigo-600 dark:bg-sky-400';
}

export const DashboardPage: React.FC = () => {
  const queryClient = useQueryClient();
  const { navigateTo, pushToast } = useApp();

  const overviewQuery = useQuery({
    queryKey: ['dashboard'],
    queryFn: getDashboardOverview,
    refetchInterval: 30_000,
  });

  // Project create/edit modal
  const [importGitModalOpen, setImportGitModalOpen] = useState(false);
  const [projectModalOpen, setProjectModalOpen] = useState(false);
  const [editingProject, setEditingProject] = useState<Project | null>(null);
  const [projName, setProjName] = useState('');
  const [projDesc, setProjDesc] = useState('');
  const [projGitFP, setProjGitFP] = useState('');
  const [projStatus, setProjStatus] = useState<ProjectStatus>('active');
  const [projColor, setProjColor] = useState(PROJECT_COLORS[0]);
  const [projPickingLocal, setProjPickingLocal] = useState(false);
  const projGitConfigInputRef = useRef<HTMLInputElement | null>(null);

  // Project bindings modal
  const [bindingProject, setBindingProject] = useState<Project | null>(null);
  const [bindDeviceId, setBindDeviceId] = useState('');
  const [bindLocalPath, setBindLocalPath] = useState('');
  const [bindGitFP, setBindGitFP] = useState('');
  const [bindPickingLocal, setBindPickingLocal] = useState(false);

  const isDesktop = desktopBridge.isDesktop();
  const parsedProjGit = useMemo(() => parseGitRepoInput(projGitFP), [projGitFP]);
  const parsedBindGit = useMemo(() => parseGitRepoInput(bindGitFP), [bindGitFP]);

  const bindingsQuery = useQuery({
    queryKey: ['project-bindings', bindingProject?.id],
    queryFn: () => listProjectBindings(bindingProject!.id),
    enabled: Boolean(bindingProject),
  });

  const saveProjectMutation = useMutation({
    mutationFn: async () => {
      const normalizedFP = parsedProjGit.fingerprint || projGitFP.trim();
      if (editingProject) {
        return updateProject(editingProject.id, {
          name: projName.trim(),
          description: projDesc.trim(),
          git_fingerprint: normalizedFP,
          status: projStatus,
          color: projColor,
        });
      }
      return createProject({
        name: projName.trim(),
        description: projDesc.trim(),
        git_fingerprint: normalizedFP,
        status: projStatus,
        color: projColor,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['projects'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('success', editingProject ? '项目已更新' : '项目已创建');
      setProjectModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '保存项目失败', err.message),
  });

  const deleteProjectMutation = useMutation({
    mutationFn: deleteProject,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['projects'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('info', '项目已删除');
    },
    onError: (err: Error) => pushToast('error', '删除项目失败', err.message),
  });

  const addBindingMutation = useMutation({
    mutationFn: () =>
      createProjectBinding(bindingProject!.id, {
        device_id: bindDeviceId,
        local_path: bindLocalPath.trim(),
        git_fingerprint: parsedBindGit.fingerprint || bindGitFP.trim(),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['project-bindings', bindingProject?.id] });
      setBindLocalPath('');
      setBindGitFP('');
      pushToast('success', '目录映射已添加');
    },
    onError: (err: Error) => pushToast('error', '添加映射失败', err.message),
  });

  const removeBindingMutation = useMutation({
    mutationFn: (bindingId: string) => deleteProjectBinding(bindingProject!.id, bindingId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['project-bindings', bindingProject?.id] });
      pushToast('info', '目录映射已移除');
    },
    onError: (err: Error) => pushToast('error', '删除映射失败', err.message),
  });

  const overview = overviewQuery.data;
  const devices = overview?.devices ?? [];
  const projectCards = overview?.projects ?? [];

  const projectMap = useMemo(() => {
    const m = new Map<string, Project>();
    for (const card of projectCards) m.set(card.project.id, card.project);
    return m;
  }, [projectCards]);

  const deviceMap = useMemo(() => {
    const m = new Map<string, Device>();
    for (const d of devices) m.set(d.id, d);
    return m;
  }, [devices]);

  const heatmapCells = useMemo(
    () => buildHeatmapCells(overview?.activity_heatmap ?? []),
    [overview?.activity_heatmap],
  );

  const openCreateProject = () => {
    setEditingProject(null);
    setProjName('');
    setProjDesc('');
    setProjGitFP('');
    setProjStatus('active');
    setProjColor(PROJECT_COLORS[projectCards.length % PROJECT_COLORS.length]);
    setProjectModalOpen(true);
  };

  const openEditProject = (p: Project) => {
    setEditingProject(p);
    setProjName(p.name);
    setProjDesc(p.description);
    setProjGitFP(p.git_fingerprint);
    setProjStatus(p.status);
    setProjColor(p.color || PROJECT_COLORS[0]);
    setProjectModalOpen(true);
  };

  const openBindingsModal = (p: Project) => {
    setBindingProject(p);
    setBindDeviceId(devices[0]?.id ?? '');
    setBindLocalPath('');
    setBindGitFP(p.git_fingerprint || '');
  };

  const handlePickLocalRepoForProject = async () => {
    setProjPickingLocal(true);
    try {
      const picked = await desktopBridge.pickDirectory('选择本地 Git 仓库目录');
      if (!picked.path) return;
      const info = await desktopBridge.inspectGitRepo(picked.path);
      if (!info.is_git_repo) {
        pushToast('error', '所选目录不是 Git 仓库', picked.path);
        return;
      }
      if (info.fingerprint) {
        setProjGitFP(info.fingerprint);
        pushToast('success', '已自动识别 Git 指纹', info.fingerprint);
      } else {
        pushToast(
          'info',
          '仓库尚未配置远程地址且无提交记录',
          '请先执行一次 git commit 或配置 remote 后再识别指纹',
        );
      }
      if (!projName.trim() && info.repo_name) {
        setProjName(info.repo_name);
      }
    } catch (err) {
      pushToast('error', '识别本地 Git 仓库失败', (err as Error).message);
    } finally {
      setProjPickingLocal(false);
    }
  };

  const handleProjectGitConfigFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      const parsed = parseGitConfigText(text);
      if (!parsed || !parsed.parsed.fingerprint) {
        pushToast('error', '未能提取 Git 远程地址', '请确认选择的是仓库的 .git/config 文件');
        return;
      }
      setProjGitFP(parsed.remoteUrl);
      if (!projName.trim() && parsed.parsed.repoName) {
        setProjName(parsed.parsed.repoName);
      }
      pushToast('success', '已自动提取 Git 仓库指纹', parsed.parsed.fingerprint);
    } catch (err) {
      pushToast('error', '读取 .git/config 失败', (err as Error).message);
    }
  };

  const handlePickLocalDirForBinding = async () => {
    setBindPickingLocal(true);
    try {
      const picked = await desktopBridge.pickDirectory('选择要绑定的本地工作目录');
      if (!picked.path) return;
      setBindLocalPath(picked.path);
      try {
        const info = await desktopBridge.inspectGitRepo(picked.path);
        if (info.is_git_repo && info.fingerprint) {
          setBindGitFP(info.fingerprint);
          pushToast('success', '已自动识别该目录的 Git 指纹', info.fingerprint);
        }
      } catch {
        // Non-git directory binding is valid without fingerprint.
      }
    } catch (err) {
      pushToast('error', '选择本地目录失败', (err as Error).message);
    } finally {
      setBindPickingLocal(false);
    }
  };

  const resolveDeviceProjectName = (dev: Device) => {
    if (dev.active_project_id && projectMap.has(dev.active_project_id)) {
      return projectMap.get(dev.active_project_id)!.name;
    }
    if (dev.active_project_git_fingerprint) {
      const matched = projectCards.find(
        (c) => c.project.git_fingerprint === dev.active_project_git_fingerprint,
      );
      if (matched) return matched.project.name;
      return dev.active_project_git_fingerprint;
    }
    return dev.active_local_path || '空闲';
  };

  if (overviewQuery.isLoading) {
    return (
      <div className="flex h-64 items-center justify-center text-sm text-slate-500">
        正在加载多设备总览数据...
      </div>
    );
  }

  if (overviewQuery.isError) {
    return (
      <div className="ap-card p-6 text-center">
        <p className="text-sm text-rose-500">
          加载总览失败：{(overviewQuery.error as Error).message}
        </p>
        <button
          type="button"
          onClick={() => overviewQuery.refetch()}
          className="ap-btn-secondary mt-3"
        >
          <RefreshCw className="h-4 w-4" />
          重新加载
        </button>
      </div>
    );
  }

  const summary = overview?.summary;
  const blockedTasks = overview?.blockers?.blocked_tasks ?? [];
  const handoffBlockers = overview?.blockers?.handoff_blockers ?? [];
  const recentHandoffs = overview?.recent_handoffs ?? [];

  return (
    <div className="space-y-5">
      {/* Multi-device Live Status Strip */}
      <section className="ap-card p-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Laptop className="h-4 w-4 text-sky-500" />
            <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              多设备实时状态条
            </h2>
            <span className="rounded-full bg-slate-100 px-2 py-0.5 text-[11px] font-mono text-slate-500 dark:bg-slate-800 dark:text-slate-400">
              {summary?.online_devices ?? 0} / {summary?.total_devices ?? devices.length} 在线
            </span>
          </div>
          <button
            type="button"
            onClick={() => navigateTo('settings', { settingsTab: 'devices' })}
            className="text-xs font-medium text-sky-600 hover:underline dark:text-sky-400"
          >
            管理设备与 Token
          </button>
        </div>

        {devices.length === 0 ? (
          <div className="ap-card-subtle flex flex-wrap items-center justify-between gap-3 p-4 text-xs text-slate-500">
            <span>尚未接入任何开发机。请前往「设置中心」创建设备并获取 ap_dev_ Token。</span>
            <button
              type="button"
              onClick={() => navigateTo('settings', { settingsTab: 'devices' })}
              className="ap-btn-primary py-1.5 text-xs"
            >
              立即注册设备
            </button>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
            {devices.map((dev) => {
              const statusDot =
                dev.status === 'online'
                  ? 'bg-emerald-500 animate-pulse'
                  : dev.status === 'revoked'
                    ? 'bg-rose-500'
                    : 'bg-slate-400';
              const statusBadge =
                dev.status === 'online'
                  ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                  : dev.status === 'revoked'
                    ? 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                    : 'bg-slate-500/15 text-slate-600 dark:text-slate-400';
              return (
                <div
                  key={dev.id}
                  className="ap-card-subtle flex flex-col justify-between gap-2 p-3"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className={`h-2 w-2 shrink-0 rounded-full ${statusDot}`} />
                        <span className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
                          {dev.name}
                        </span>
                        <span className="rounded bg-slate-200/80 px-1.5 py-0.5 font-mono text-[10px] uppercase text-slate-600 dark:bg-slate-800 dark:text-slate-400">
                          {dev.os || 'OS'}
                        </span>
                      </div>
                      <div className="mt-1 truncate text-xs text-slate-500 dark:text-slate-400">
                        项目：<span className="font-medium text-slate-700 dark:text-slate-200">{resolveDeviceProjectName(dev)}</span>
                      </div>
                    </div>
                    <span className={`shrink-0 rounded-full px-2 py-0.5 text-[11px] font-medium ${statusBadge}`}>
                      {deviceStatusLabel(dev.status)}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                    {dev.active_branch && (
                      <span className="inline-flex items-center gap-1 rounded border border-slate-200 bg-white px-1.5 py-0.5 font-mono text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300">
                        <GitBranch className="h-3 w-3 text-sky-500" />
                        {dev.active_branch}
                        {dev.active_commit ? ` @ ${dev.active_commit.slice(0, 7)}` : ''}
                      </span>
                    )}
                    {dev.git_dirty && (
                      <span className="rounded border border-amber-500/40 bg-amber-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-amber-700 dark:text-amber-300">
                        dirty
                      </span>
                    )}
                    {dev.active_agent && (
                      <span
                        className={`rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold ${agentBadgeClasses(dev.active_agent)}`}
                      >
                        {agentLabel(dev.active_agent)}
                      </span>
                    )}
                    <span className="ml-auto text-[10px] text-slate-400">
                      心跳 {formatRelativeTime(dev.last_seen_at)}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Core KPI Stat Cards */}
      <section className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
        <div className="ap-card p-3.5">
          <div className="text-[11px] font-medium text-slate-500 dark:text-slate-400">托管项目总数</div>
          <div className="mt-1.5 flex items-baseline justify-between">
            <span className="text-2xl font-bold font-mono text-slate-900 dark:text-white">
              {summary?.total_projects ?? projectCards.length}
            </span>
            <FolderGit2 className="h-4 w-4 text-sky-500" />
          </div>
        </div>
        <div className="ap-card p-3.5">
          <div className="text-[11px] font-medium text-slate-500 dark:text-slate-400">在线开发机</div>
          <div className="mt-1.5 flex items-baseline justify-between">
            <span className="text-2xl font-bold font-mono text-emerald-600 dark:text-emerald-400">
              {summary?.online_devices ?? 0}
              <span className="text-sm font-normal text-slate-400">/{summary?.total_devices ?? 0}</span>
            </span>
            <HardDrive className="h-4 w-4 text-emerald-500" />
          </div>
        </div>
        <div className="ap-card p-3.5">
          <div className="text-[11px] font-medium text-slate-500 dark:text-slate-400">进行中/待办任务</div>
          <div className="mt-1.5 flex items-baseline justify-between">
            <span className="text-2xl font-bold font-mono text-slate-900 dark:text-white">
              {summary?.open_tasks ?? 0}
            </span>
            <FolderKanban className="h-4 w-4 text-indigo-500" />
          </div>
        </div>
        <div className="ap-card p-3.5">
          <div className="text-[11px] font-medium text-slate-500 dark:text-slate-400">当前阻塞任务</div>
          <div className="mt-1.5 flex items-baseline justify-between">
            <span
              className={`text-2xl font-bold font-mono ${
                (summary?.blocked_tasks ?? 0) > 0
                  ? 'text-rose-600 dark:text-rose-400'
                  : 'text-slate-900 dark:text-white'
              }`}
            >
              {summary?.blocked_tasks ?? 0}
            </span>
            <AlertOctagon className="h-4 w-4 text-rose-500" />
          </div>
        </div>
        <div className="ap-card col-span-2 p-3.5 sm:col-span-1">
          <div className="text-[11px] font-medium text-slate-500 dark:text-slate-400">未读系统事件</div>
          <div className="mt-1.5 flex items-baseline justify-between">
            <span className="text-2xl font-bold font-mono text-amber-600 dark:text-amber-400">
              {summary?.unread_notifications ?? 0}
            </span>
            <CheckCircle2 className="h-4 w-4 text-amber-500" />
          </div>
        </div>
      </section>

      {/* Projects Section */}
      <section className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              多项目进度总览
            </h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              跨设备按 Git 指纹自动归集，非 Git 目录可点击「目录映射」手动绑定
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => setImportGitModalOpen(true)}
              className="ap-btn-primary py-1.5 text-xs"
            >
              <FolderGit2 className="h-3.5 w-3.5" />
              添加 Git 仓库
            </button>
            <button type="button" onClick={openCreateProject} className="ap-btn-secondary py-1.5 text-xs">
              <Plus className="h-3.5 w-3.5" />
              手动新建项目
            </button>
          </div>
        </div>

        {projectCards.length === 0 ? (
          <div className="ap-card p-8 text-center">
            <p className="text-sm text-slate-500">
              暂无项目。直接添加 Git 仓库即可自动识别指纹，或启动本地 Daemon 自动归集。
            </p>
            <div className="mt-3 flex flex-wrap items-center justify-center gap-2">
              <button
                type="button"
                onClick={() => setImportGitModalOpen(true)}
                className="ap-btn-primary text-xs"
              >
                <FolderGit2 className="h-3.5 w-3.5" />
                添加 Git 仓库（自动识别）
              </button>
              <button type="button" onClick={openCreateProject} className="ap-btn-secondary text-xs">
                <Plus className="h-3.5 w-3.5" />
                手动新建项目
              </button>
            </div>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2 xl:grid-cols-3">
            {projectCards.map((card) => {
              const p = card.project;
              return (
                <div key={p.id} className="ap-card flex flex-col justify-between p-4 transition hover:border-sky-500/40">
                  <div>
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span
                            className="h-2.5 w-2.5 shrink-0 rounded-full"
                            style={{ backgroundColor: p.color || '#38bdf8' }}
                          />
                          <h3 className="truncate text-sm font-semibold text-slate-900 dark:text-white">
                            {p.name}
                          </h3>
                          <span className="rounded bg-slate-100 px-1.5 py-0.5 text-[10px] uppercase text-slate-500 dark:bg-slate-800 dark:text-slate-400">
                            {p.status}
                          </span>
                        </div>
                        {p.git_fingerprint && (
                          <p className="mt-1 truncate font-mono text-[11px] text-slate-400">
                            {p.git_fingerprint}
                          </p>
                        )}
                      </div>
                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          onClick={() => openBindingsModal(p)}
                          title="非 Git 目录绑定 (device_path -> project_id)"
                          className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-sky-500 dark:hover:bg-slate-800"
                        >
                          <Link2 className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => openEditProject(p)}
                          title="编辑项目"
                          className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            if (window.confirm(`确定删除项目「${p.name}」吗？其下里程碑与任务也会被清理。`)) {
                              deleteProjectMutation.mutate(p.id);
                            }
                          }}
                          title="删除项目"
                          className="rounded p-1 text-slate-400 hover:bg-rose-500/10 hover:text-rose-500"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>

                    {p.description && (
                      <p className="mt-2 line-clamp-2 text-xs text-slate-500 dark:text-slate-400">
                        {p.description}
                      </p>
                    )}

                    {/* Progress bar */}
                    <div className="mt-3">
                      <div className="mb-1 flex items-center justify-between text-xs">
                        <span className="text-slate-500 dark:text-slate-400">
                          任务进度 ({card.done_tasks}/{card.total_tasks})
                        </span>
                        <span className="font-mono font-semibold text-slate-800 dark:text-slate-200">
                          {card.progress_pct}%
                        </span>
                      </div>
                      <div className="h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                        <div
                          className="h-full rounded-full transition-all"
                          style={{
                            width: `${Math.min(100, Math.max(0, card.progress_pct))}%`,
                            backgroundColor: p.color || '#38bdf8',
                          }}
                        />
                      </div>
                    </div>

                    <div className="mt-3 grid grid-cols-4 gap-1.5 text-center text-[11px]">
                      <div className="rounded bg-slate-100/80 py-1 dark:bg-slate-800/70">
                        <div className="font-mono font-semibold text-slate-700 dark:text-slate-200">
                          {card.todo_tasks}
                        </div>
                        <div className="text-[10px] text-slate-400">待办</div>
                      </div>
                      <div className="rounded bg-sky-500/10 py-1">
                        <div className="font-mono font-semibold text-sky-600 dark:text-sky-300">
                          {card.in_progress_tasks}
                        </div>
                        <div className="text-[10px] text-slate-400">进行中</div>
                      </div>
                      <div className="rounded bg-rose-500/10 py-1">
                        <div className="font-mono font-semibold text-rose-600 dark:text-rose-300">
                          {card.blocked_tasks}
                        </div>
                        <div className="text-[10px] text-slate-400">阻塞</div>
                      </div>
                      <div className="rounded bg-emerald-500/10 py-1">
                        <div className="font-mono font-semibold text-emerald-600 dark:text-emerald-300">
                          {card.done_tasks}
                        </div>
                        <div className="text-[10px] text-slate-400">完成</div>
                      </div>
                    </div>
                  </div>

                  <div className="mt-3 flex items-center justify-between border-t border-slate-200/70 pt-2.5 text-[11px] text-slate-400 dark:border-slate-800">
                    <span>
                      里程碑 {card.active_milestones} · 对话 {card.session_count} · 交接 {card.handoff_count}
                    </span>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() => navigateTo('timeline', { projectId: p.id })}
                        className="font-medium text-sky-600 hover:underline dark:text-sky-400"
                      >
                        甘特
                      </button>
                      <button
                        type="button"
                        onClick={() => navigateTo('kanban', { projectId: p.id })}
                        className="font-medium text-sky-600 hover:underline dark:text-sky-400"
                      >
                        看板
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Heatmap & Blockers Grid */}
      <section className="grid grid-cols-1 gap-4 xl:grid-cols-5">
        {/* Activity Heatmap */}
        <div className="ap-card p-4 xl:col-span-3">
          <div className="mb-3 flex items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                开发活跃热力图（近 12 周）
              </h2>
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                聚合跨设备会话采集、交接快照与任务推进事件
              </p>
            </div>
            <div className="flex items-center gap-1 text-[10px] text-slate-400">
              <span>少</span>
              {[0, 1, 4, 8, 12].map((lvl) => (
                <span key={lvl} className={`h-2.5 w-2.5 rounded-sm ${heatmapCellColor(lvl)}`} />
              ))}
              <span>多</span>
            </div>
          </div>
          <div className="overflow-x-auto pb-1">
            <div className="grid grid-flow-col grid-rows-7 gap-1.5 min-w-[460px]">
              {heatmapCells.map((cell) => (
                <div
                  key={cell.date}
                  title={`${cell.date} · 总活跃 ${cell.count}（会话 ${cell.sessions} / 交接 ${cell.handoffs} / 任务 ${cell.task_events}）`}
                  className={`h-3.5 w-3.5 rounded-sm transition-transform hover:scale-125 ${heatmapCellColor(cell.count)}`}
                />
              ))}
            </div>
          </div>

          {/* Recent handoffs mini-feed */}
          {recentHandoffs.length > 0 && (
            <div className="mt-4 border-t border-slate-200 pt-3 dark:border-slate-800">
              <div className="mb-2 flex items-center justify-between">
                <span className="text-xs font-semibold text-slate-700 dark:text-slate-300">
                  最近跨设备交接
                </span>
                <button
                  type="button"
                  onClick={() => navigateTo('activity')}
                  className="inline-flex items-center gap-1 text-xs text-sky-600 hover:underline dark:text-sky-400"
                >
                  查看全部 <ArrowRight className="h-3 w-3" />
                </button>
              </div>
              <div className="space-y-1.5">
                {recentHandoffs.slice(0, 3).map((h) => (
                  <div
                    key={h.id}
                    className="flex items-center justify-between gap-2 rounded-lg bg-slate-50 px-2.5 py-1.5 text-xs dark:bg-slate-900/70"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        className={`shrink-0 rounded border px-1.5 py-0.5 font-mono text-[10px] ${agentBadgeClasses(h.agent_type)}`}
                      >
                        {agentLabel(h.agent_type)}
                      </span>
                      <span className="truncate text-slate-700 dark:text-slate-200">{h.summary}</span>
                    </div>
                    <span className="shrink-0 text-[11px] text-slate-400">
                      {formatRelativeTime(h.created_at)}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>

        {/* Global Blockers Panel */}
        <div className="ap-card p-4 xl:col-span-2">
          <div className="mb-3 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <AlertOctagon className="h-4 w-4 text-rose-500" />
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                全局阻塞项面板
              </h2>
            </div>
            <span className="rounded-full bg-rose-500/15 px-2 py-0.5 font-mono text-[11px] font-semibold text-rose-600 dark:text-rose-400">
              {blockedTasks.length + handoffBlockers.length}
            </span>
          </div>

          {blockedTasks.length === 0 && handoffBlockers.length === 0 ? (
            <div className="ap-card-subtle p-6 text-center text-xs text-slate-500">
              <CheckCircle2 className="mx-auto mb-1.5 h-6 w-6 text-emerald-500" />
              当前无全局阻塞项，所有项目推进顺畅！
            </div>
          ) : (
            <div className="space-y-3 max-h-[340px] overflow-y-auto pr-1">
              {blockedTasks.length > 0 && (
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-slate-400">
                    阻塞任务 ({blockedTasks.length})
                  </div>
                  <div className="space-y-2">
                    {blockedTasks.map((task) => (
                      <button
                        key={task.id}
                        type="button"
                        onClick={() => navigateTo('kanban', { projectId: task.project_id })}
                        className="w-full rounded-lg border border-rose-500/25 bg-rose-500/5 p-2.5 text-left transition hover:border-rose-500/50"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-xs font-semibold text-slate-900 dark:text-slate-100">
                            {task.title}
                          </span>
                          <span
                            className={`shrink-0 rounded border px-1.5 py-0.5 font-mono text-[10px] uppercase ${priorityBadgeClasses(task.priority)}`}
                          >
                            {task.priority}
                          </span>
                        </div>
                        <div className="mt-1 flex items-center justify-between text-[11px] text-slate-500">
                          <span>{projectMap.get(task.project_id)?.name ?? task.project_id}</span>
                          {task.due_date && <span className="font-mono">截止 {task.due_date}</span>}
                        </div>
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {handoffBlockers.length > 0 && (
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-slate-400">
                    交接阻塞项 ({handoffBlockers.length})
                  </div>
                  <div className="space-y-2">
                    {handoffBlockers.map((hb, idx) => (
                      <button
                        key={`${hb.handoff_id}-${idx}`}
                        type="button"
                        onClick={() => navigateTo('activity', { projectId: hb.project_id })}
                        className="w-full rounded-lg border border-amber-500/25 bg-amber-500/5 p-2.5 text-left transition hover:border-amber-500/50"
                      >
                        <p className="text-xs font-medium text-slate-800 dark:text-slate-200">
                          {hb.blocker}
                        </p>
                        <div className="mt-1 flex items-center gap-2 text-[10px] text-slate-500">
                          <span>{projectMap.get(hb.project_id)?.name ?? hb.project_id}</span>
                          <span>·</span>
                          <span>{deviceMap.get(hb.device_id)?.name ?? hb.device_id}</span>
                          <span className="ml-auto">{formatRelativeTime(hb.created_at)}</span>
                        </div>
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      </section>

      {/* Create / Edit Project Modal */}
      <Modal
        open={projectModalOpen}
        onClose={() => setProjectModalOpen(false)}
        title={editingProject ? '编辑项目' : '新建项目'}
        footer={
          <>
            <button
              type="button"
              onClick={() => setProjectModalOpen(false)}
              className="ap-btn-secondary"
            >
              取消
            </button>
            <button
              type="submit"
              form="project-form"
              disabled={saveProjectMutation.isPending}
              className="ap-btn-primary"
            >
              {saveProjectMutation.isPending ? '保存中...' : '保存项目'}
            </button>
          </>
        }
      >
        <form
          id="project-form"
          onSubmit={(e) => {
            e.preventDefault();
            saveProjectMutation.mutate();
          }}
          className="space-y-3.5"
        >
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              项目名称 *
            </label>
            <input
              type="text"
              required
              value={projName}
              onChange={(e) => setProjName(e.target.value)}
              className="ap-input"
              placeholder="例如：AgentPulse"
            />
          </div>
          <div>
            <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
              <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                Git 仓库地址 / 指纹（可选，自动识别）
              </label>
              <div className="flex items-center gap-2.5">
                {isDesktop && (
                  <button
                    type="button"
                    disabled={projPickingLocal}
                    onClick={() => void handlePickLocalRepoForProject()}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-sky-600 hover:underline dark:text-sky-400"
                  >
                    {projPickingLocal ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <FolderOpen className="h-3 w-3" />
                    )}
                    选择本地仓库
                  </button>
                )}
                <input
                  ref={projGitConfigInputRef}
                  type="file"
                  className="hidden"
                  onChange={(e) => void handleProjectGitConfigFile(e)}
                />
                <button
                  type="button"
                  onClick={() => projGitConfigInputRef.current?.click()}
                  className="inline-flex items-center gap-1 text-[11px] font-medium text-slate-500 hover:text-sky-600 hover:underline dark:text-slate-400 dark:hover:text-sky-400"
                >
                  <FileCode2 className="h-3 w-3" />
                  读取 .git/config
                </button>
              </div>
            </div>
            <input
              type="text"
              value={projGitFP}
              onChange={(e) => {
                const val = e.target.value;
                setProjGitFP(val);
                const next = parseGitRepoInput(val);
                if (!editingProject && next.repoName && (!projName.trim() || projName === parsedProjGit.repoName)) {
                  setProjName(next.repoName);
                }
              }}
              className="ap-input font-mono text-xs"
              placeholder="粘贴 https://github.com/owner/repo、git@github.com:owner/repo.git 或 git clone ..."
            />
            {parsedProjGit.fingerprint && (
              <div className="mt-1.5 flex flex-wrap items-center gap-1.5 rounded-md bg-emerald-500/10 px-2.5 py-1 text-[11px] text-emerald-700 dark:text-emerald-300">
                <Sparkles className="h-3 w-3 shrink-0" />
                <span>已自动识别指纹：</span>
                <code className="font-mono font-semibold">{parsedProjGit.fingerprint}</code>
              </div>
            )}
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              项目描述
            </label>
            <textarea
              rows={3}
              value={projDesc}
              onChange={(e) => setProjDesc(e.target.value)}
              className="ap-input"
              placeholder="简述目标、技术栈与关键模块..."
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                状态
              </label>
              <select
                value={projStatus}
                onChange={(e) => setProjStatus(e.target.value as ProjectStatus)}
                className="ap-select w-full"
              >
                <option value="active">活跃 (active)</option>
                <option value="paused">暂停 (paused)</option>
                <option value="archived">已归档 (archived)</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                标识色
              </label>
              <div className="flex flex-wrap items-center gap-2 pt-1.5">
                {PROJECT_COLORS.map((c) => (
                  <button
                    key={c}
                    type="button"
                    onClick={() => setProjColor(c)}
                    className={`h-6 w-6 rounded-full border-2 transition ${
                      projColor === c ? 'scale-110 border-white ring-2 ring-sky-500' : 'border-transparent'
                    }`}
                    style={{ backgroundColor: c }}
                    aria-label={`选择颜色 ${c}`}
                  />
                ))}
              </div>
            </div>
          </div>
        </form>
      </Modal>

      {/* Non-Git Directory Bindings Modal */}
      <Modal
        open={Boolean(bindingProject)}
        onClose={() => setBindingProject(null)}
        title={`目录映射管理 — ${bindingProject?.name ?? ''}`}
        subtitle="将各设备上的非 Git 本地工作目录绑定到此项目，实现跨 OS 识别"
        maxWidthClass="max-w-2xl"
      >
        <div className="space-y-4">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              if (!bindLocalPath.trim()) return;
              addBindingMutation.mutate();
            }}
            className="ap-card-subtle space-y-3 p-3.5"
          >
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-[11px] font-medium text-slate-500">所属设备</label>
                <select
                  required
                  value={bindDeviceId}
                  onChange={(e) => setBindDeviceId(e.target.value)}
                  className="ap-select w-full text-xs"
                >
                  <option value="">请选择设备</option>
                  {devices.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name} ({d.os})
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="mb-1 block text-[11px] font-medium text-slate-500">
                  可选 Git 仓库地址 / 指纹覆盖
                </label>
                <input
                  type="text"
                  value={bindGitFP}
                  onChange={(e) => setBindGitFP(e.target.value)}
                  placeholder="留空用于纯非 Git 目录，或粘贴仓库链接"
                  className="ap-input py-1.5 font-mono text-xs"
                />
                {parsedBindGit.normalizedFromUrl && (
                  <div className="mt-1 font-mono text-[10px] text-emerald-600 dark:text-emerald-400">
                    识别指纹：{parsedBindGit.fingerprint}
                  </div>
                )}
              </div>
            </div>
            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-500">
                本地绝对路径 (local_path) *
              </label>
              <div className="flex gap-2">
                <input
                  type="text"
                  required
                  value={bindLocalPath}
                  onChange={(e) => setBindLocalPath(e.target.value)}
                  placeholder="例如：C:\Projects\my-notes 或 /home/dev/workspace/proto"
                  className="ap-input py-1.5 font-mono text-xs"
                />
                {isDesktop && (
                  <button
                    type="button"
                    disabled={bindPickingLocal}
                    onClick={() => void handlePickLocalDirForBinding()}
                    className="ap-btn-secondary shrink-0 py-1.5 text-xs"
                  >
                    {bindPickingLocal ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <FolderOpen className="h-3.5 w-3.5" />
                    )}
                    选择目录
                  </button>
                )}
                <button
                  type="submit"
                  disabled={addBindingMutation.isPending || !bindDeviceId}
                  className="ap-btn-primary shrink-0 py-1.5 text-xs"
                >
                  <Plus className="h-3.5 w-3.5" />
                  绑定
                </button>
              </div>
            </div>
          </form>

          <div className="space-y-2">
            <h4 className="text-xs font-semibold text-slate-600 dark:text-slate-300">
              已配置目录绑定 ({bindingsQuery.data?.length ?? 0})
            </h4>
            {bindingsQuery.isLoading ? (
              <p className="text-xs text-slate-400">正在加载映射列表...</p>
            ) : (bindingsQuery.data?.length ?? 0) === 0 ? (
              <p className="rounded-lg border border-dashed border-slate-300 p-4 text-center text-xs text-slate-400 dark:border-slate-700">
                暂无手动目录映射
              </p>
            ) : (
              bindingsQuery.data!.map((b) => (
                <div
                  key={b.id}
                  className="flex items-center justify-between gap-2 rounded-lg border border-slate-200 px-3 py-2 text-xs dark:border-slate-800"
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <span className="rounded bg-sky-500/10 px-1.5 py-0.5 text-[11px] font-medium text-sky-600 dark:text-sky-300">
                        {deviceMap.get(b.device_id)?.name ?? b.device_id}
                      </span>
                      <span className="truncate font-mono text-slate-800 dark:text-slate-200">
                        {b.local_path}
                      </span>
                    </div>
                    {b.git_fingerprint && (
                      <div className="mt-0.5 font-mono text-[10px] text-slate-400">
                        指纹：{b.git_fingerprint}
                      </div>
                    )}
                  </div>
                  <button
                    type="button"
                    onClick={() => removeBindingMutation.mutate(b.id)}
                    className="rounded p-1 text-slate-400 hover:bg-rose-500/10 hover:text-rose-500"
                    title="移除映射"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              ))
            )}
          </div>
        </div>
      </Modal>

      <ImportGitRepoModal
        open={importGitModalOpen}
        onClose={() => setImportGitModalOpen(false)}
        existingProjects={projectCards.map((c) => c.project)}
        devices={devices}
      />
    </div>
  );
};
