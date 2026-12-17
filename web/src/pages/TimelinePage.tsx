import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Calendar,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Flag,
  Pencil,
  Plus,
  Trash2,
} from 'lucide-react';
import type { Milestone, MilestoneStatus, Task, TaskPriority, TaskStatus } from '@shared/contracts';
import {
  createMilestone,
  createTask,
  deleteMilestone,
  deleteTask,
  getTimeline,
  listDevices,
  updateMilestone,
  updateTask,
} from '@/lib/api';
import {
  applyGanttDrag,
  buildGanttWindow,
  computeBarGeometry,
  isItemOverdue,
  normalizeItemDates,
  shiftAnchorByZoom,
  todayISODate,
  type GanttDragMode,
  type GanttZoom,
} from '@/lib/gantt';
import { milestoneStatusLabel, priorityBadgeClasses, taskStatusLabel } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';

interface ActiveDragState {
  entityType: 'milestone' | 'task';
  entityId: string;
  mode: GanttDragMode;
  origStart: string;
  origEnd: string;
  startClientX: number;
  trackWidth: number;
  deltaDays: number;
  taskVersion?: number;
}

export const TimelinePage: React.FC = () => {
  const queryClient = useQueryClient();
  const { routeParams, pushToast } = useApp();

  const [projectFilter, setProjectFilter] = useState(routeParams.projectId ?? '');
  const [zoom, setZoom] = useState<GanttZoom>('month');
  const [anchorISO, setAnchorISO] = useState<string>(() => todayISODate());
  const [collapsedProjects, setCollapsedProjects] = useState<Record<string, boolean>>({});
  const [dragState, setDragState] = useState<ActiveDragState | null>(null);
  const dragRef = useRef<ActiveDragState | null>(null);

  useEffect(() => {
    if (routeParams.projectId !== undefined) {
      setProjectFilter(routeParams.projectId);
    }
  }, [routeParams.projectId]);

  const timelineQuery = useQuery({
    queryKey: ['timeline', projectFilter],
    queryFn: () => getTimeline({ project_id: projectFilter || undefined, limit: 50 }),
  });

  const devicesQuery = useQuery({
    queryKey: ['devices'],
    queryFn: listDevices,
  });

  const ganttWindow = useMemo(() => buildGanttWindow(zoom, anchorISO), [zoom, anchorISO]);

  // Milestone Modal State
  const [msModalOpen, setMsModalOpen] = useState(false);
  const [editingMs, setEditingMs] = useState<Milestone | null>(null);
  const [msProjectId, setMsProjectId] = useState('');
  const [msTitle, setMsTitle] = useState('');
  const [msDesc, setMsDesc] = useState('');
  const [msStatus, setMsStatus] = useState<MilestoneStatus>('active');
  const [msStart, setMsStart] = useState(todayISODate());
  const [msDue, setMsDue] = useState(todayISODate());
  const [msProgress, setMsProgress] = useState(0);

  // Task Modal State
  const [taskModalOpen, setTaskModalOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<Task | null>(null);
  const [tProjectId, setTProjectId] = useState('');
  const [tMilestoneId, setTMilestoneId] = useState('');
  const [tTitle, setTTitle] = useState('');
  const [tDesc, setTDesc] = useState('');
  const [tStatus, setTStatus] = useState<TaskStatus>('todo');
  const [tPriority, setTPriority] = useState<TaskPriority>('p1');
  const [tProgress, setTProgress] = useState(0);
  const [tDeviceId, setTDeviceId] = useState('');
  const [tStart, setTStart] = useState(todayISODate());
  const [tDue, setTDue] = useState(todayISODate());

  const rescheduleMilestoneMutation = useMutation({
    mutationFn: (vars: { id: string; start_date: string; due_date: string }) =>
      updateMilestone(vars.id, { start_date: vars.start_date, due_date: vars.due_date }),
    onSuccess: (m) => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['milestones'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('success', '里程碑排期已更新', `${m.title}: ${m.start_date} ~ ${m.due_date}`);
    },
    onError: (err: Error) => pushToast('error', '调整里程碑排期失败', err.message),
  });

  const rescheduleTaskMutation = useMutation({
    mutationFn: (vars: { id: string; start_date: string; due_date: string }) =>
      updateTask(vars.id, { start_date: vars.start_date, due_date: vars.due_date }),
    onSuccess: (t) => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('success', '任务排期已更新', `${t.title}: ${t.start_date} ~ ${t.due_date}`);
    },
    onError: (err: Error) => pushToast('error', '调整任务排期失败', err.message),
  });

  // Global pointer listeners for interactive Gantt drag-to-reschedule
  useEffect(() => {
    if (!dragState) return;
    dragRef.current = dragState;

    const handlePointerMove = (ev: PointerEvent) => {
      const cur = dragRef.current;
      if (!cur) return;
      const dx = ev.clientX - cur.startClientX;
      const pxPerDay = Math.max(4, cur.trackWidth / ganttWindow.totalDays);
      const deltaDays = Math.round(dx / pxPerDay);
      if (deltaDays !== cur.deltaDays) {
        const updated = { ...cur, deltaDays };
        dragRef.current = updated;
        setDragState(updated);
      }
    };

    const handlePointerUp = () => {
      const cur = dragRef.current;
      dragRef.current = null;
      setDragState(null);
      if (!cur || cur.deltaDays === 0) return;

      const nextDates = applyGanttDrag(cur.origStart, cur.origEnd, cur.deltaDays, cur.mode);
      if (cur.entityType === 'milestone') {
        rescheduleMilestoneMutation.mutate({
          id: cur.entityId,
          start_date: nextDates.start_date,
          due_date: nextDates.due_date,
        });
      } else {
        rescheduleTaskMutation.mutate({
          id: cur.entityId,
          start_date: nextDates.start_date,
          due_date: nextDates.due_date,
        });
      }
    };

    window.addEventListener('pointermove', handlePointerMove);
    window.addEventListener('pointerup', handlePointerUp);
    return () => {
      window.removeEventListener('pointermove', handlePointerMove);
      window.removeEventListener('pointerup', handlePointerUp);
    };
  }, [Boolean(dragState), ganttWindow.totalDays]); // eslint-disable-line react-hooks/exhaustive-deps

  const saveMilestoneMutation = useMutation({
    mutationFn: async () => {
      if (editingMs) {
        return updateMilestone(editingMs.id, {
          title: msTitle.trim(),
          description: msDesc.trim(),
          status: msStatus,
          start_date: msStart,
          due_date: msDue,
          progress_pct: msProgress,
        });
      }
      return createMilestone({
        project_id: msProjectId,
        title: msTitle.trim(),
        description: msDesc.trim(),
        status: msStatus,
        start_date: msStart,
        due_date: msDue,
        progress_pct: msProgress,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['milestones'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('success', editingMs ? '里程碑已更新' : '里程碑已创建');
      setMsModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '保存里程碑失败', err.message),
  });

  const deleteMilestoneMutation = useMutation({
    mutationFn: deleteMilestone,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['milestones'] });
      pushToast('info', '里程碑已删除');
    },
    onError: (err: Error) => pushToast('error', '删除里程碑失败', err.message),
  });

  const saveTaskMutation = useMutation({
    mutationFn: async () => {
      if (editingTask) {
        return updateTask(editingTask.id, {
          milestone_id: tMilestoneId,
          title: tTitle.trim(),
          description: tDesc.trim(),
          status: tStatus,
          priority: tPriority,
          progress_pct: tProgress,
          target_device_id: tDeviceId,
          start_date: tStart,
          due_date: tDue,
        });
      }
      return createTask({
        project_id: tProjectId,
        milestone_id: tMilestoneId || undefined,
        title: tTitle.trim(),
        description: tDesc.trim(),
        status: tStatus,
        priority: tPriority,
        progress_pct: tProgress,
        target_device_id: tDeviceId || undefined,
        start_date: tStart,
        due_date: tDue,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      pushToast('success', editingTask ? '任务已更新' : '任务已创建');
      setTaskModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '保存任务失败', err.message),
  });

  const deleteTaskMutation = useMutation({
    mutationFn: deleteTask,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      pushToast('info', '任务已删除');
    },
    onError: (err: Error) => pushToast('error', '删除任务失败', err.message),
  });

  const timelineProjects = timelineQuery.data?.projects ?? [];

  const allProjects = useMemo(
    () => timelineProjects.map((tp) => tp.project),
    [timelineProjects],
  );

  const milestonesForTaskProject = useMemo(() => {
    const tp = timelineProjects.find((p) => p.project.id === tProjectId);
    return tp ? tp.milestones.map((m) => m.milestone) : [];
  }, [timelineProjects, tProjectId]);

  const openCreateMilestone = (defaultProjectId?: string) => {
    const today = todayISODate();
    setEditingMs(null);
    setMsProjectId(defaultProjectId || projectFilter || allProjects[0]?.id || '');
    setMsTitle('');
    setMsDesc('');
    setMsStatus('active');
    setMsStart(today);
    setMsDue(applyGanttDrag(today, today, 14, 'resize-end').due_date);
    setMsProgress(0);
    setMsModalOpen(true);
  };

  const openEditMilestone = (m: Milestone) => {
    setEditingMs(m);
    setMsProjectId(m.project_id);
    setMsTitle(m.title);
    setMsDesc(m.description);
    setMsStatus(m.status);
    setMsStart(m.start_date || todayISODate());
    setMsDue(m.due_date || todayISODate());
    setMsProgress(m.progress_pct);
    setMsModalOpen(true);
  };

  const openCreateTask = (defaultProjectId?: string, defaultMilestoneId?: string) => {
    const today = todayISODate();
    setEditingTask(null);
    setTProjectId(defaultProjectId || projectFilter || allProjects[0]?.id || '');
    setTMilestoneId(defaultMilestoneId || '');
    setTTitle('');
    setTDesc('');
    setTStatus('todo');
    setTPriority('p1');
    setTProgress(0);
    setTDeviceId('');
    setTStart(today);
    setTDue(applyGanttDrag(today, today, 5, 'resize-end').due_date);
    setTaskModalOpen(true);
  };

  const openEditTask = (t: Task) => {
    setEditingTask(t);
    setTProjectId(t.project_id);
    setTMilestoneId(t.milestone_id || '');
    setTTitle(t.title);
    setTDesc(t.description);
    setTStatus(t.status);
    setTPriority(t.priority);
    setTProgress(t.progress_pct);
    setTDeviceId(t.target_device_id || '');
    setTStart(t.start_date || todayISODate());
    setTDue(t.due_date || todayISODate());
    setTaskModalOpen(true);
  };

  const beginDrag = (
    e: React.PointerEvent,
    entityType: 'milestone' | 'task',
    entityId: string,
    mode: GanttDragMode,
    origStart: string,
    origEnd: string,
  ) => {
    e.stopPropagation();
    const trackEl = (e.currentTarget as HTMLElement).closest('[data-gantt-track]') as HTMLElement | null;
    const trackWidth = trackEl?.getBoundingClientRect().width || 600;
    setDragState({
      entityType,
      entityId,
      mode,
      origStart,
      origEnd,
      startClientX: e.clientX,
      trackWidth,
      deltaDays: 0,
    });
  };

  const renderGanttTrackBar = (opts: {
    entityType: 'milestone' | 'task';
    entityId: string;
    startDate?: string;
    dueDate?: string;
    progressPct: number;
    color: string;
    overdue: boolean;
    label: string;
  }) => {
    const norm = normalizeItemDates(opts.startDate, opts.dueDate);
    const isDraggingThis =
      dragState &&
      dragState.entityType === opts.entityType &&
      dragState.entityId === opts.entityId;

    const effective = isDraggingThis
      ? applyGanttDrag(dragState.origStart, dragState.origEnd, dragState.deltaDays, dragState.mode)
      : { start_date: norm.start, due_date: norm.end };

    const geom = computeBarGeometry(effective.start_date, effective.due_date, ganttWindow);

    return (
      <div data-gantt-track className="relative h-9 flex-1 select-none">
        {/* Background column gridlines */}
        <div className="pointer-events-none absolute inset-0 flex">
          {ganttWindow.columns.map((col) => (
            <div
              key={col.key}
              style={{ width: `${(col.spanDays / ganttWindow.totalDays) * 100}%` }}
              className={`h-full border-r border-slate-200/50 dark:border-slate-800/60 ${
                col.isWeekend ? 'bg-slate-100/50 dark:bg-slate-900/40' : ''
              }`}
            />
          ))}
        </div>

        {/* Today vertical guideline */}
        {ganttWindow.todayOffsetPct !== null && (
          <div
            style={{ left: `${ganttWindow.todayOffsetPct}%` }}
            className="pointer-events-none absolute bottom-0 top-0 z-10 w-px bg-sky-500/80"
          />
        )}

        {geom.visible ? (
          <div
            onPointerDown={(e) =>
              beginDrag(e, opts.entityType, opts.entityId, 'move', norm.start, norm.end)
            }
            style={{
              left: `${geom.leftPct}%`,
              width: `${geom.widthPct}%`,
            }}
            title={`拖拽移动或拖动首尾手柄调期 (${effective.start_date} ~ ${effective.due_date})`}
            className={`group/bar absolute top-1.5 z-20 flex h-6 cursor-grab items-center rounded-md px-2 text-[11px] font-medium text-white shadow-sm active:cursor-grabbing ${
              opts.overdue
                ? 'bg-rose-600/90 ring-1 ring-rose-400'
                : opts.entityType === 'milestone'
                  ? 'bg-indigo-600/90 dark:bg-indigo-500/90'
                  : 'bg-sky-600/85 dark:bg-sky-500/85'
            } ${isDraggingThis ? 'ring-2 ring-amber-400 shadow-lg' : ''}`}
          >
            {/* Progress inner fill */}
            <div
              className="pointer-events-none absolute inset-y-0 left-0 rounded-l-md bg-white/20"
              style={{ width: `${Math.min(100, Math.max(0, opts.progressPct))}%` }}
            />

            {/* Left resize handle */}
            <div
              onPointerDown={(e) =>
                beginDrag(e, opts.entityType, opts.entityId, 'resize-start', norm.start, norm.end)
              }
              title="拖拽调整开始日期"
              className="absolute inset-y-0 left-0 w-2 cursor-ew-resize rounded-l-md hover:bg-white/40"
            />

            <span className="relative z-10 truncate">
              {isDraggingThis
                ? `${effective.start_date} → ${effective.due_date}`
                : `${opts.label} (${opts.progressPct}%)`}
            </span>

            {/* Right resize handle */}
            <div
              onPointerDown={(e) =>
                beginDrag(e, opts.entityType, opts.entityId, 'resize-end', norm.start, norm.end)
              }
              title="拖拽调整截止日期"
              className="absolute inset-y-0 right-0 w-2 cursor-ew-resize rounded-r-md hover:bg-white/40"
            />
          </div>
        ) : (
          <button
            type="button"
            onClick={() => setAnchorISO(effective.start_date)}
            className="absolute left-2 top-2 z-10 rounded bg-slate-200/80 px-2 py-0.5 text-[10px] text-slate-600 hover:bg-sky-500/20 hover:text-sky-600 dark:bg-slate-800 dark:text-slate-400"
          >
            不在当前视图 ({effective.start_date} ~ {effective.due_date}) · 点击定位
          </button>
        )}
      </div>
    );
  };

  return (
    <div className="space-y-4">
      {/* Controls Toolbar */}
      <div className="ap-card flex flex-wrap items-center justify-between gap-3 p-3.5">
        <div className="flex flex-wrap items-center gap-2">
          <select
            value={projectFilter}
            onChange={(e) => setProjectFilter(e.target.value)}
            className="ap-select text-xs"
          >
            <option value="">全部项目</option>
            {allProjects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>

          <div className="inline-flex rounded-lg border border-slate-300 bg-slate-100 p-0.5 dark:border-slate-700 dark:bg-slate-900">
            {(
              [
                ['week', '周视图'],
                ['month', '月视图'],
                ['quarter', '季度视图'],
              ] as [GanttZoom, string][]
            ).map(([z, label]) => (
              <button
                key={z}
                type="button"
                onClick={() => setZoom(z)}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition ${
                  zoom === z
                    ? 'bg-white text-sky-600 shadow-sm dark:bg-slate-800 dark:text-sky-300'
                    : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          <div className="inline-flex items-center gap-1 rounded-lg border border-slate-300 px-1.5 py-0.5 dark:border-slate-700">
            <button
              type="button"
              onClick={() => setAnchorISO((cur) => shiftAnchorByZoom(cur, zoom, -1))}
              className="rounded p-1 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800"
              aria-label="上一时间段"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={() => setAnchorISO(todayISODate())}
              className="rounded px-2 py-0.5 text-xs font-medium text-slate-700 hover:bg-slate-100 dark:text-slate-200 dark:hover:bg-slate-800"
            >
              今天
            </button>
            <button
              type="button"
              onClick={() => setAnchorISO((cur) => shiftAnchorByZoom(cur, zoom, 1))}
              className="rounded p-1 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800"
              aria-label="下一时间段"
            >
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>

          <span className="font-mono text-xs text-slate-500 dark:text-slate-400">
            {ganttWindow.startISO} ~ {ganttWindow.endISO}
          </span>
        </div>

        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => openCreateMilestone()}
            disabled={allProjects.length === 0}
            className="ap-btn-secondary py-1.5 text-xs"
          >
            <Flag className="h-3.5 w-3.5 text-indigo-500" />
            新建里程碑
          </button>
          <button
            type="button"
            onClick={() => openCreateTask()}
            disabled={allProjects.length === 0}
            className="ap-btn-primary py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" />
            新建任务
          </button>
        </div>
      </div>

      {/* Gantt Grid */}
      <div className="ap-card overflow-x-auto">
        <div className="min-w-[920px]">
          {/* Header Row */}
          <div className="flex border-b border-slate-200 bg-slate-50/90 text-xs font-semibold text-slate-600 dark:border-slate-800 dark:bg-slate-900/80 dark:text-slate-300">
            <div className="flex w-72 shrink-0 items-center justify-between border-r border-slate-200 px-3.5 py-2.5 dark:border-slate-800">
              <span>项目 / 里程碑 / 任务</span>
              <span className="text-[10px] font-normal text-slate-400">支持拖拽甘特条调期</span>
            </div>
            <div className="flex flex-1">
              {ganttWindow.columns.map((col) => (
                <div
                  key={col.key}
                  style={{ width: `${(col.spanDays / ganttWindow.totalDays) * 100}%` }}
                  className={`flex flex-col items-center justify-center border-r border-slate-200/70 py-1.5 text-[10px] dark:border-slate-800/70 ${
                    col.isToday
                      ? 'bg-sky-500/15 font-bold text-sky-600 dark:text-sky-300'
                      : col.isWeekend
                        ? 'bg-slate-100/70 text-slate-400 dark:bg-slate-900/60'
                        : ''
                  }`}
                >
                  <span>{col.label}</span>
                  {col.sublabel && <span className="text-[9px] opacity-75">{col.sublabel}</span>}
                </div>
              ))}
            </div>
          </div>

          {timelineQuery.isLoading ? (
            <div className="p-10 text-center text-xs text-slate-500">正在加载时间线与甘特排期...</div>
          ) : timelineProjects.length === 0 ? (
            <div className="p-10 text-center text-sm text-slate-500">
              暂无项目排期数据。请先在总览仪表盘创建项目。
            </div>
          ) : (
            <div className="divide-y divide-slate-200/70 dark:divide-slate-800/70">
              {timelineProjects.map((tp) => {
                const isCollapsed = Boolean(collapsedProjects[tp.project.id]);
                return (
                  <React.Fragment key={tp.project.id}>
                    {/* Project Header Row */}
                    <div className="flex items-center bg-slate-100/70 dark:bg-slate-900/50">
                      <div className="flex w-72 shrink-0 items-center justify-between border-r border-slate-200 px-3 py-2 dark:border-slate-800">
                        <button
                          type="button"
                          onClick={() =>
                            setCollapsedProjects((prev) => ({
                              ...prev,
                              [tp.project.id]: !prev[tp.project.id],
                            }))
                          }
                          className="flex min-w-0 items-center gap-2 text-left"
                        >
                          {isCollapsed ? (
                            <ChevronRight className="h-3.5 w-3.5 text-slate-400" />
                          ) : (
                            <ChevronDown className="h-3.5 w-3.5 text-slate-400" />
                          )}
                          <span
                            className="h-2.5 w-2.5 shrink-0 rounded-full"
                            style={{ backgroundColor: tp.project.color || '#38bdf8' }}
                          />
                          <span className="truncate text-xs font-bold text-slate-900 dark:text-slate-100">
                            {tp.project.name}
                          </span>
                        </button>
                        <div className="flex items-center gap-1">
                          <button
                            type="button"
                            onClick={() => openCreateMilestone(tp.project.id)}
                            title="添加里程碑"
                            className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-indigo-500 dark:hover:bg-slate-800"
                          >
                            <Flag className="h-3 w-3" />
                          </button>
                          <button
                            type="button"
                            onClick={() => openCreateTask(tp.project.id)}
                            title="添加任务"
                            className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-sky-500 dark:hover:bg-slate-800"
                          >
                            <Plus className="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                      <div className="flex flex-1 items-center px-3 text-[11px] text-slate-400">
                        {tp.milestones.length} 个里程碑 ·{' '}
                        {tp.milestones.reduce((acc, m) => acc + m.tasks.length, 0) +
                          tp.unassigned_tasks.length}{' '}
                        个任务
                      </div>
                    </div>

                    {!isCollapsed && (
                      <>
                        {tp.milestones.map((tm) => {
                          const m = tm.milestone;
                          const msOverdue = tm.is_overdue || isItemOverdue(m.due_date, m.status);
                          return (
                            <React.Fragment key={m.id}>
                              {/* Milestone Row */}
                              <div className="group flex items-center hover:bg-slate-50/80 dark:hover:bg-slate-800/30">
                                <div className="flex w-72 shrink-0 items-center justify-between gap-1 border-r border-slate-200 py-1.5 pl-6 pr-2 dark:border-slate-800">
                                  <div className="min-w-0 flex-1">
                                    <div className="flex items-center gap-1.5">
                                      <Flag
                                        className={`h-3.5 w-3.5 shrink-0 ${
                                          msOverdue ? 'text-rose-500' : 'text-indigo-500'
                                        }`}
                                      />
                                      <span className="truncate text-xs font-semibold text-slate-800 dark:text-slate-100">
                                        {m.title}
                                      </span>
                                      {msOverdue && (
                                        <span
                                          title="里程碑已逾期"
                                          className="inline-flex shrink-0 items-center gap-0.5 rounded bg-rose-500/15 px-1 py-0.5 text-[10px] font-semibold text-rose-600 dark:text-rose-400"
                                        >
                                          <AlertTriangle className="h-2.5 w-2.5" />
                                          逾期
                                        </span>
                                      )}
                                    </div>
                                    <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-slate-400">
                                      <span>{milestoneStatusLabel(m.status)}</span>
                                      <span className="font-mono">
                                        {m.start_date || '?'} ~ {m.due_date || '?'}
                                      </span>
                                    </div>
                                  </div>
                                  <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                                    <button
                                      type="button"
                                      onClick={() => openCreateTask(tp.project.id, m.id)}
                                      title="添加子任务"
                                      className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-sky-500 dark:hover:bg-slate-700"
                                    >
                                      <Plus className="h-3 w-3" />
                                    </button>
                                    <button
                                      type="button"
                                      onClick={() => openEditMilestone(m)}
                                      title="编辑里程碑"
                                      className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-slate-700 dark:hover:bg-slate-700"
                                    >
                                      <Pencil className="h-3 w-3" />
                                    </button>
                                    <button
                                      type="button"
                                      onClick={() => {
                                        if (window.confirm(`删除里程碑「${m.title}」？`)) {
                                          deleteMilestoneMutation.mutate(m.id);
                                        }
                                      }}
                                      title="删除里程碑"
                                      className="rounded p-1 text-slate-400 hover:bg-rose-500/15 hover:text-rose-500"
                                    >
                                      <Trash2 className="h-3 w-3" />
                                    </button>
                                  </div>
                                </div>
                                {renderGanttTrackBar({
                                  entityType: 'milestone',
                                  entityId: m.id,
                                  startDate: m.start_date,
                                  dueDate: m.due_date,
                                  progressPct: m.progress_pct,
                                  color: tp.project.color,
                                  overdue: msOverdue,
                                  label: m.title,
                                })}
                              </div>

                              {/* Nested Milestone Tasks */}
                              {tm.tasks.map((task) => {
                                const taskOverdue = isItemOverdue(task.due_date, task.status);
                                return (
                                  <div
                                    key={task.id}
                                    className="group flex items-center hover:bg-slate-50/70 dark:hover:bg-slate-800/20"
                                  >
                                    <div className="flex w-72 shrink-0 items-center justify-between gap-1 border-r border-slate-200 py-1.5 pl-11 pr-2 dark:border-slate-800">
                                      <div className="min-w-0 flex-1">
                                        <div className="flex items-center gap-1.5">
                                          <span
                                            className={`shrink-0 rounded border px-1 py-0.5 font-mono text-[9px] uppercase ${priorityBadgeClasses(task.priority)}`}
                                          >
                                            {task.priority}
                                          </span>
                                          <span className="truncate text-xs text-slate-700 dark:text-slate-200">
                                            {task.title}
                                          </span>
                                        </div>
                                        <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-slate-400">
                                          <span>{taskStatusLabel(task.status)}</span>
                                          {taskOverdue && (
                                            <span className="font-semibold text-rose-500">已逾期</span>
                                          )}
                                        </div>
                                      </div>
                                      <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                                        <button
                                          type="button"
                                          onClick={() => openEditTask(task)}
                                          className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-slate-700 dark:hover:bg-slate-700"
                                          title="编辑任务"
                                        >
                                          <Pencil className="h-3 w-3" />
                                        </button>
                                        <button
                                          type="button"
                                          onClick={() => {
                                            if (window.confirm(`删除任务「${task.title}」？`)) {
                                              deleteTaskMutation.mutate(task.id);
                                            }
                                          }}
                                          className="rounded p-1 text-slate-400 hover:bg-rose-500/15 hover:text-rose-500"
                                          title="删除任务"
                                        >
                                          <Trash2 className="h-3 w-3" />
                                        </button>
                                      </div>
                                    </div>
                                    {renderGanttTrackBar({
                                      entityType: 'task',
                                      entityId: task.id,
                                      startDate: task.start_date,
                                      dueDate: task.due_date,
                                      progressPct: task.progress_pct,
                                      color: tp.project.color,
                                      overdue: taskOverdue,
                                      label: task.title,
                                    })}
                                  </div>
                                );
                              })}
                            </React.Fragment>
                          );
                        })}

                        {/* Unassigned Tasks */}
                        {tp.unassigned_tasks.map((task) => {
                          const taskOverdue = isItemOverdue(task.due_date, task.status);
                          return (
                            <div
                              key={task.id}
                              className="group flex items-center hover:bg-slate-50/70 dark:hover:bg-slate-800/20"
                            >
                              <div className="flex w-72 shrink-0 items-center justify-between gap-1 border-r border-slate-200 py-1.5 pl-6 pr-2 dark:border-slate-800">
                                <div className="min-w-0 flex-1">
                                  <div className="flex items-center gap-1.5">
                                    <Calendar className="h-3 w-3 shrink-0 text-slate-400" />
                                    <span
                                      className={`shrink-0 rounded border px-1 py-0.5 font-mono text-[9px] uppercase ${priorityBadgeClasses(task.priority)}`}
                                    >
                                      {task.priority}
                                    </span>
                                    <span className="truncate text-xs text-slate-700 dark:text-slate-200">
                                      {task.title}
                                    </span>
                                  </div>
                                  <div className="mt-0.5 text-[10px] text-slate-400">
                                    未归属里程碑 · {taskStatusLabel(task.status)}
                                  </div>
                                </div>
                                <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                                  <button
                                    type="button"
                                    onClick={() => openEditTask(task)}
                                    className="rounded p-1 text-slate-400 hover:bg-slate-200 dark:hover:bg-slate-700"
                                  >
                                    <Pencil className="h-3 w-3" />
                                  </button>
                                  <button
                                    type="button"
                                    onClick={() => {
                                      if (window.confirm(`删除任务「${task.title}」？`)) {
                                        deleteTaskMutation.mutate(task.id);
                                      }
                                    }}
                                    className="rounded p-1 text-slate-400 hover:bg-rose-500/15 hover:text-rose-500"
                                  >
                                    <Trash2 className="h-3 w-3" />
                                  </button>
                                </div>
                              </div>
                              {renderGanttTrackBar({
                                entityType: 'task',
                                entityId: task.id,
                                startDate: task.start_date,
                                dueDate: task.due_date,
                                progressPct: task.progress_pct,
                                color: tp.project.color,
                                overdue: taskOverdue,
                                label: task.title,
                              })}
                            </div>
                          );
                        })}
                      </>
                    )}
                  </React.Fragment>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Create / Edit Milestone Modal */}
      <Modal
        open={msModalOpen}
        onClose={() => setMsModalOpen(false)}
        title={editingMs ? '编辑里程碑' : '新建里程碑'}
        footer={
          <>
            <button type="button" onClick={() => setMsModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="milestone-form"
              disabled={saveMilestoneMutation.isPending}
              className="ap-btn-primary"
            >
              保存里程碑
            </button>
          </>
        }
      >
        <form
          id="milestone-form"
          onSubmit={(e) => {
            e.preventDefault();
            saveMilestoneMutation.mutate();
          }}
          className="space-y-3"
        >
          {!editingMs && (
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                所属项目 *
              </label>
              <select
                required
                value={msProjectId}
                onChange={(e) => setMsProjectId(e.target.value)}
                className="ap-select w-full"
              >
                <option value="">请选择项目</option>
                {allProjects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </div>
          )}
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              里程碑标题 *
            </label>
            <input
              type="text"
              required
              value={msTitle}
              onChange={(e) => setMsTitle(e.target.value)}
              className="ap-input"
              placeholder="例如：Phase 3 知识库上线"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              描述
            </label>
            <textarea
              rows={2}
              value={msDesc}
              onChange={(e) => setMsDesc(e.target.value)}
              className="ap-input"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                开始日期
              </label>
              <input
                type="date"
                value={msStart}
                onChange={(e) => setMsStart(e.target.value)}
                className="ap-input"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                截止日期
              </label>
              <input
                type="date"
                value={msDue}
                onChange={(e) => setMsDue(e.target.value)}
                className="ap-input"
              />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                状态
              </label>
              <select
                value={msStatus}
                onChange={(e) => setMsStatus(e.target.value as MilestoneStatus)}
                className="ap-select w-full"
              >
                <option value="planned">计划中</option>
                <option value="active">进行中</option>
                <option value="completed">已完成</option>
                <option value="cancelled">已取消</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                进度 ({msProgress}%)
              </label>
              <input
                type="range"
                min={0}
                max={100}
                value={msProgress}
                onChange={(e) => setMsProgress(Number(e.target.value))}
                className="mt-2 w-full accent-sky-500"
              />
            </div>
          </div>
        </form>
      </Modal>

      {/* Create / Edit Task Modal */}
      <Modal
        open={taskModalOpen}
        onClose={() => setTaskModalOpen(false)}
        title={editingTask ? '编辑任务排期' : '新建排期任务'}
        footer={
          <>
            <button type="button" onClick={() => setTaskModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="timeline-task-form"
              disabled={saveTaskMutation.isPending}
              className="ap-btn-primary"
            >
              保存任务
            </button>
          </>
        }
      >
        <form
          id="timeline-task-form"
          onSubmit={(e) => {
            e.preventDefault();
            saveTaskMutation.mutate();
          }}
          className="space-y-3"
        >
          <div className="grid grid-cols-2 gap-3">
            {!editingTask && (
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  所属项目 *
                </label>
                <select
                  required
                  value={tProjectId}
                  onChange={(e) => {
                    setTProjectId(e.target.value);
                    setTMilestoneId('');
                  }}
                  className="ap-select w-full"
                >
                  <option value="">请选择项目</option>
                  {allProjects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </div>
            )}
            <div className={editingTask ? 'col-span-2' : ''}>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                关联里程碑
              </label>
              <select
                value={tMilestoneId}
                onChange={(e) => setTMilestoneId(e.target.value)}
                className="ap-select w-full"
              >
                <option value="">未归属里程碑</option>
                {milestonesForTaskProject.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.title}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              任务标题 *
            </label>
            <input
              type="text"
              required
              value={tTitle}
              onChange={(e) => setTTitle(e.target.value)}
              className="ap-input"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              说明
            </label>
            <textarea
              rows={2}
              value={tDesc}
              onChange={(e) => setTDesc(e.target.value)}
              className="ap-input"
            />
          </div>

          <div className="grid grid-cols-3 gap-2.5">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                状态
              </label>
              <select
                value={tStatus}
                onChange={(e) => setTStatus(e.target.value as TaskStatus)}
                className="ap-select w-full text-xs"
              >
                <option value="todo">待办</option>
                <option value="in_progress">进行中</option>
                <option value="blocked">阻塞</option>
                <option value="done">已完成</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                优先级
              </label>
              <select
                value={tPriority}
                onChange={(e) => setTPriority(e.target.value as TaskPriority)}
                className="ap-select w-full text-xs"
              >
                <option value="p0">P0 紧急</option>
                <option value="p1">P1 高</option>
                <option value="p2">P2 中</option>
                <option value="p3">P3 低</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                目标设备
              </label>
              <select
                value={tDeviceId}
                onChange={(e) => setTDeviceId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">不限设备</option>
                {(devicesQuery.data ?? []).map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                开始日期
              </label>
              <input
                type="date"
                value={tStart}
                onChange={(e) => setTStart(e.target.value)}
                className="ap-input"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                截止日期
              </label>
              <input
                type="date"
                value={tDue}
                onChange={(e) => setTDue(e.target.value)}
                className="ap-input"
              />
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              完成进度 ({tProgress}%)
            </label>
            <input
              type="range"
              min={0}
              max={100}
              value={tProgress}
              onChange={(e) => setTProgress(Number(e.target.value))}
              className="w-full accent-sky-500"
            />
          </div>
        </form>
      </Modal>
    </div>
  );
};
