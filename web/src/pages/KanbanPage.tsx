import React, { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Calendar,
  Flag,
  GripVertical,
  Laptop,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from 'lucide-react';
import type { Task, TaskPriority, TaskStatus } from '@shared/contracts';
import {
  createTask,
  deleteTask,
  listDevices,
  listMilestones,
  listProjects,
  listTasks,
  updateTask,
} from '@/lib/api';
import {
  buildTaskMovePayload,
  filterKanbanTasks,
  groupTasksByStatus,
  isVersionConflictError,
  KANBAN_COLUMNS,
} from '@/lib/kanban';
import { isItemOverdue, todayISODate } from '@/lib/gantt';
import { priorityBadgeClasses } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';

export const KanbanPage: React.FC = () => {
  const queryClient = useQueryClient();
  const { routeParams, pushToast } = useApp();

  const [projectId, setProjectId] = useState(routeParams.projectId ?? '');
  const [milestoneId, setMilestoneId] = useState('');
  const [priority, setPriority] = useState<TaskPriority | ''>('');
  const [targetDeviceId, setTargetDeviceId] = useState('');
  const [searchQuery, setSearchQuery] = useState('');

  const [draggingTaskId, setDraggingTaskId] = useState<string | null>(null);
  const [dragOverStatus, setDragOverStatus] = useState<TaskStatus | null>(null);
  const [conflictBanner, setConflictBanner] = useState<{ taskTitle: string; message: string } | null>(null);

  useEffect(() => {
    if (routeParams.projectId !== undefined) {
      setProjectId(routeParams.projectId);
      setMilestoneId('');
    }
  }, [routeParams.projectId]);

  const projectsQuery = useQuery({ queryKey: ['projects'], queryFn: () => listProjects() });
  const devicesQuery = useQuery({ queryKey: ['devices'], queryFn: listDevices });
  const milestonesQuery = useQuery({
    queryKey: ['milestones', projectId],
    queryFn: () => listMilestones({ project_id: projectId || undefined }),
  });
  const tasksQuery = useQuery({
    queryKey: ['tasks', { projectId, milestoneId, priority, targetDeviceId }],
    queryFn: () =>
      listTasks({
        project_id: projectId || undefined,
        milestone_id: milestoneId || undefined,
        priority: priority || undefined,
        target_device_id: targetDeviceId || undefined,
      }),
  });

  // Task Modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editingTask, setEditingTask] = useState<Task | null>(null);
  const [formProjectId, setFormProjectId] = useState('');
  const [formMilestoneId, setFormMilestoneId] = useState('');
  const [formTitle, setFormTitle] = useState('');
  const [formDesc, setFormDesc] = useState('');
  const [formStatus, setFormStatus] = useState<TaskStatus>('todo');
  const [formPriority, setFormPriority] = useState<TaskPriority>('p1');
  const [formProgress, setFormProgress] = useState(0);
  const [formDeviceId, setFormDeviceId] = useState('');
  const [formStartDate, setFormStartDate] = useState('');
  const [formDueDate, setFormDueDate] = useState('');
  const [formNote, setFormNote] = useState('');

  const moveMutation = useMutation({
    mutationFn: ({ task, targetStatus }: { task: Task; targetStatus: TaskStatus }) =>
      updateTask(task.id, buildTaskMovePayload(task, targetStatus)),
    onSuccess: (updated) => {
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('success', '任务状态已更新', `「${updated.title}」已移至新列 (v${updated.version})`);
    },
    onError: (err: Error, vars) => {
      if (isVersionConflictError(err)) {
        setConflictBanner({
          taskTitle: vars.task.title,
          message:
            '检测到版本冲突（409 VERSION_CONFLICT）：该任务已被本地 MCP Agent 或其他设备抢先更新。系统已为您自动拉取最新状态，请确认后再操作。',
        });
        void queryClient.invalidateQueries({ queryKey: ['tasks'] });
        void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      } else {
        pushToast('error', '移动任务失败', err.message);
      }
    },
  });

  const saveTaskMutation = useMutation({
    mutationFn: async () => {
      if (editingTask) {
        return updateTask(editingTask.id, {
          milestone_id: formMilestoneId,
          title: formTitle.trim(),
          description: formDesc.trim(),
          status: formStatus,
          priority: formPriority,
          progress_pct: formProgress,
          target_device_id: formDeviceId,
          start_date: formStartDate,
          due_date: formDueDate,
          note: formNote.trim() || undefined,
          expected_version: editingTask.version,
        });
      }
      return createTask({
        project_id: formProjectId,
        milestone_id: formMilestoneId || undefined,
        title: formTitle.trim(),
        description: formDesc.trim(),
        status: formStatus,
        priority: formPriority,
        progress_pct: formProgress,
        target_device_id: formDeviceId || undefined,
        start_date: formStartDate || undefined,
        due_date: formDueDate || undefined,
        note: formNote.trim() || undefined,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('success', editingTask ? '任务已更新' : '任务已创建');
      setModalOpen(false);
    },
    onError: (err: Error) => {
      if (isVersionConflictError(err) && editingTask) {
        setConflictBanner({
          taskTitle: editingTask.title,
          message: '保存时检测到版本冲突（409 VERSION_CONFLICT），已刷新最新任务版本，请重新打开编辑。',
        });
        void queryClient.invalidateQueries({ queryKey: ['tasks'] });
        setModalOpen(false);
      } else {
        pushToast('error', '保存任务失败', err.message);
      }
    },
  });

  const deleteTaskMutation = useMutation({
    mutationFn: deleteTask,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['tasks'] });
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('info', '任务已删除');
    },
    onError: (err: Error) => pushToast('error', '删除任务失败', err.message),
  });

  const projects = projectsQuery.data ?? [];
  const devices = devicesQuery.data ?? [];
  const milestones = milestonesQuery.data ?? [];

  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);
  const milestoneMap = useMemo(() => new Map(milestones.map((m) => [m.id, m])), [milestones]);
  const deviceMap = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices]);

  const filteredTasks = useMemo(
    () =>
      filterKanbanTasks(tasksQuery.data ?? [], {
        projectId,
        milestoneId,
        priority,
        targetDeviceId,
        query: searchQuery,
      }),
    [tasksQuery.data, projectId, milestoneId, priority, targetDeviceId, searchQuery],
  );

  const grouped = useMemo(() => groupTasksByStatus(filteredTasks), [filteredTasks]);

  const formMilestones = useMemo(
    () => milestones.filter((m) => !formProjectId || m.project_id === formProjectId),
    [milestones, formProjectId],
  );

  const openCreateModal = (defaultStatus: TaskStatus = 'todo') => {
    setEditingTask(null);
    setFormProjectId(projectId || projects[0]?.id || '');
    setFormMilestoneId(milestoneId || '');
    setFormTitle('');
    setFormDesc('');
    setFormStatus(defaultStatus);
    setFormPriority('p1');
    setFormProgress(defaultStatus === 'done' ? 100 : 0);
    setFormDeviceId(targetDeviceId || '');
    setFormStartDate(todayISODate());
    setFormDueDate('');
    setFormNote('');
    setModalOpen(true);
  };

  const openEditModal = (task: Task) => {
    setEditingTask(task);
    setFormProjectId(task.project_id);
    setFormMilestoneId(task.milestone_id || '');
    setFormTitle(task.title);
    setFormDesc(task.description);
    setFormStatus(task.status);
    setFormPriority(task.priority);
    setFormProgress(task.progress_pct);
    setFormDeviceId(task.target_device_id || '');
    setFormStartDate(task.start_date || '');
    setFormDueDate(task.due_date || '');
    setFormNote('');
    setModalOpen(true);
  };

  const handleDropOnColumn = (e: React.DragEvent, targetStatus: TaskStatus) => {
    e.preventDefault();
    const taskId = e.dataTransfer.getData('text/plain') || draggingTaskId;
    setDraggingTaskId(null);
    setDragOverStatus(null);
    if (!taskId) return;
    const task = (tasksQuery.data ?? []).find((t) => t.id === taskId);
    if (!task || task.status === targetStatus) return;
    moveMutation.mutate({ task, targetStatus });
  };

  return (
    <div className="space-y-4">
      {/* Conflict Alert Banner */}
      {conflictBanner && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-3 text-xs text-amber-800 dark:text-amber-200">
          <div className="flex items-start gap-2.5">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
            <div>
              <div className="font-semibold">并发编辑冲突：{conflictBanner.taskTitle}</div>
              <p className="mt-0.5 opacity-90">{conflictBanner.message}</p>
            </div>
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => {
                void tasksQuery.refetch();
                setConflictBanner(null);
              }}
              className="ap-btn-secondary py-1 text-xs"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              刷新并关闭
            </button>
          </div>
        </div>
      )}

      {/* Filter Bar */}
      <div className="ap-card flex flex-wrap items-center justify-between gap-2.5 p-3.5">
        <div className="flex flex-wrap items-center gap-2">
          <select
            value={projectId}
            onChange={(e) => {
              setProjectId(e.target.value);
              setMilestoneId('');
            }}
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
            value={milestoneId}
            onChange={(e) => setMilestoneId(e.target.value)}
            className="ap-select text-xs"
          >
            <option value="">全部里程碑</option>
            {milestones.map((m) => (
              <option key={m.id} value={m.id}>
                {m.title}
              </option>
            ))}
          </select>

          <select
            value={priority}
            onChange={(e) => setPriority(e.target.value as TaskPriority | '')}
            className="ap-select text-xs"
          >
            <option value="">全部优先级</option>
            <option value="p0">P0 紧急</option>
            <option value="p1">P1 高</option>
            <option value="p2">P2 中</option>
            <option value="p3">P3 低</option>
          </select>

          <select
            value={targetDeviceId}
            onChange={(e) => setTargetDeviceId(e.target.value)}
            className="ap-select text-xs"
          >
            <option value="">全部目标设备</option>
            {devices.map((d) => (
              <option key={d.id} value={d.id}>
                {d.name}
              </option>
            ))}
          </select>

          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
            <input
              type="search"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder="过滤任务关键词..."
              className="ap-input w-44 py-1.5 pl-8 text-xs"
            />
          </div>
        </div>

        <button
          type="button"
          onClick={() => openCreateModal('todo')}
          disabled={projects.length === 0}
          className="ap-btn-primary py-1.5 text-xs"
        >
          <Plus className="h-3.5 w-3.5" />
          新建任务
        </button>
      </div>

      {/* 4-Column Kanban Grid */}
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
        {KANBAN_COLUMNS.map((col) => {
          const items = grouped[col.status];
          const isDropTarget = dragOverStatus === col.status;
          return (
            <div
              key={col.status}
              onDragOver={(e) => {
                e.preventDefault();
                if (dragOverStatus !== col.status) setDragOverStatus(col.status);
              }}
              onDragLeave={() => {
                if (dragOverStatus === col.status) setDragOverStatus(null);
              }}
              onDrop={(e) => handleDropOnColumn(e, col.status)}
              className={`flex min-h-[460px] flex-col rounded-xl border p-3 transition ${
                isDropTarget
                  ? 'border-sky-500 bg-sky-500/5 ring-2 ring-sky-500/20'
                  : 'border-slate-200/90 bg-slate-100/60 dark:border-slate-800/90 dark:bg-[#0c121e]'
              }`}
            >
              <div className="mb-3 flex items-center justify-between">
                <div className="flex items-center gap-2">
                  <span className={`h-2.5 w-2.5 rounded-full ${col.dotClass}`} />
                  <h3 className="text-xs font-bold uppercase tracking-wide text-slate-800 dark:text-slate-100">
                    {col.label}
                  </h3>
                  <span className="rounded-full bg-slate-200/90 px-2 py-0.5 font-mono text-[11px] font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                    {items.length}
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => openCreateModal(col.status)}
                  disabled={projects.length === 0}
                  title={`在「${col.label}」中新建任务`}
                  className="rounded p-1 text-slate-400 hover:bg-slate-200 hover:text-slate-700 dark:hover:bg-slate-800 dark:hover:text-slate-200"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
              </div>

              <div className="flex-1 space-y-2.5">
                {items.length === 0 ? (
                  <div className="rounded-lg border border-dashed border-slate-300/80 p-6 text-center text-[11px] text-slate-400 dark:border-slate-800">
                    拖拽任务卡片至此列
                  </div>
                ) : (
                  items.map((task) => {
                    const proj = projectMap.get(task.project_id);
                    const ms = milestoneMap.get(task.milestone_id);
                    const dev = deviceMap.get(task.target_device_id);
                    const overdue = isItemOverdue(task.due_date, task.status);

                    return (
                      <div
                        key={task.id}
                        draggable
                        onDragStart={(e) => {
                          setDraggingTaskId(task.id);
                          e.dataTransfer.setData('text/plain', task.id);
                          e.dataTransfer.effectAllowed = 'move';
                        }}
                        onDragEnd={() => {
                          setDraggingTaskId(null);
                          setDragOverStatus(null);
                        }}
                        className={`group rounded-lg border border-slate-200 bg-white p-3 shadow-sm transition hover:border-sky-500/50 dark:border-slate-800 dark:bg-[#11192a] ${
                          draggingTaskId === task.id ? 'opacity-50 ring-2 ring-sky-500' : ''
                        }`}
                      >
                        <div className="flex items-start justify-between gap-2">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <GripVertical className="h-3.5 w-3.5 cursor-grab text-slate-400" />
                            <span
                              className={`rounded border px-1.5 py-0.5 font-mono text-[10px] font-semibold uppercase ${priorityBadgeClasses(task.priority)}`}
                            >
                              {task.priority}
                            </span>
                            {proj && (
                              <span className="inline-flex items-center gap-1 rounded bg-slate-100 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                <span
                                  className="h-1.5 w-1.5 rounded-full"
                                  style={{ backgroundColor: proj.color || '#38bdf8' }}
                                />
                                {proj.name}
                              </span>
                            )}
                          </div>
                          <div className="flex items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                            <button
                              type="button"
                              onClick={() => openEditModal(task)}
                              className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700 dark:hover:bg-slate-800"
                              title="编辑任务"
                            >
                              <Pencil className="h-3 w-3" />
                            </button>
                            <button
                              type="button"
                              onClick={() => {
                                if (window.confirm(`确定删除任务「${task.title}」吗？`)) {
                                  deleteTaskMutation.mutate(task.id);
                                }
                              }}
                              className="rounded p-1 text-slate-400 hover:bg-rose-500/10 hover:text-rose-500"
                              title="删除任务"
                            >
                              <Trash2 className="h-3 w-3" />
                            </button>
                          </div>
                        </div>

                        <h4 className="mt-2 text-xs font-semibold leading-snug text-slate-900 dark:text-slate-100">
                          {task.title}
                        </h4>

                        {task.description && (
                          <p className="mt-1 line-clamp-2 text-[11px] text-slate-500 dark:text-slate-400">
                            {task.description}
                          </p>
                        )}

                        {/* Progress bar */}
                        <div className="mt-2.5 flex items-center gap-2">
                          <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                            <div
                              className="h-full rounded-full bg-sky-500"
                              style={{ width: `${Math.min(100, Math.max(0, task.progress_pct))}%` }}
                            />
                          </div>
                          <span className="font-mono text-[10px] text-slate-400">
                            {task.progress_pct}%
                          </span>
                        </div>

                        <div className="mt-2.5 flex flex-wrap items-center gap-1.5 text-[10px] text-slate-500 dark:text-slate-400">
                          {ms && (
                            <span className="inline-flex items-center gap-0.5 rounded bg-indigo-500/10 px-1.5 py-0.5 text-indigo-600 dark:text-indigo-300">
                              <Flag className="h-2.5 w-2.5" />
                              {ms.title}
                            </span>
                          )}
                          {dev && (
                            <span className="inline-flex items-center gap-0.5 rounded bg-slate-100 px-1.5 py-0.5 dark:bg-slate-800">
                              <Laptop className="h-2.5 w-2.5" />
                              {dev.name}
                            </span>
                          )}
                          {task.due_date && (
                            <span
                              className={`inline-flex items-center gap-0.5 rounded px-1.5 py-0.5 font-mono ${
                                overdue
                                  ? 'bg-rose-500/15 font-semibold text-rose-600 dark:text-rose-400'
                                  : 'bg-slate-100 dark:bg-slate-800'
                              }`}
                            >
                              <Calendar className="h-2.5 w-2.5" />
                              {task.due_date}
                            </span>
                          )}
                          <span className="ml-auto font-mono text-[10px] text-slate-400">
                            v{task.version}
                          </span>
                        </div>

                        {/* Quick accessible status switcher */}
                        <div className="mt-2 flex items-center justify-end gap-1 border-t border-slate-100 pt-2 dark:border-slate-800/80">
                          {KANBAN_COLUMNS.filter((c) => c.status !== task.status).map((c) => (
                            <button
                              key={c.status}
                              type="button"
                              onClick={() => moveMutation.mutate({ task, targetStatus: c.status })}
                              className="rounded px-1.5 py-0.5 text-[10px] text-slate-400 transition hover:bg-slate-100 hover:text-sky-600 dark:hover:bg-slate-800 dark:hover:text-sky-300"
                            >
                              → {c.label}
                            </button>
                          ))}
                        </div>
                      </div>
                    );
                  })
                )}
              </div>
            </div>
          );
        })}
      </div>

      {/* Create / Edit Task Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={editingTask ? `编辑任务 (v${editingTask.version})` : '新建任务'}
        footer={
          <>
            <button type="button" onClick={() => setModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="kanban-task-form"
              disabled={saveTaskMutation.isPending}
              className="ap-btn-primary"
            >
              {saveTaskMutation.isPending ? '保存中...' : '保存任务'}
            </button>
          </>
        }
      >
        <form
          id="kanban-task-form"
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
                  value={formProjectId}
                  onChange={(e) => {
                    setFormProjectId(e.target.value);
                    setFormMilestoneId('');
                  }}
                  className="ap-select w-full"
                >
                  <option value="">请选择项目</option>
                  {projects.map((p) => (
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
                value={formMilestoneId}
                onChange={(e) => setFormMilestoneId(e.target.value)}
                className="ap-select w-full"
              >
                <option value="">无关联里程碑</option>
                {formMilestones.map((m) => (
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
              value={formTitle}
              onChange={(e) => setFormTitle(e.target.value)}
              className="ap-input"
              placeholder="例如：接入 SSE 实时事件流"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              任务详情
            </label>
            <textarea
              rows={3}
              value={formDesc}
              onChange={(e) => setFormDesc(e.target.value)}
              className="ap-input"
            />
          </div>

          <div className="grid grid-cols-3 gap-2.5">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                状态
              </label>
              <select
                value={formStatus}
                onChange={(e) => setFormStatus(e.target.value as TaskStatus)}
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
                value={formPriority}
                onChange={(e) => setFormPriority(e.target.value as TaskPriority)}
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
                value={formDeviceId}
                onChange={(e) => setFormDeviceId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">不限设备</option>
                {devices.map((d) => (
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
                value={formStartDate}
                onChange={(e) => setFormStartDate(e.target.value)}
                className="ap-input"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                截止日期
              </label>
              <input
                type="date"
                value={formDueDate}
                onChange={(e) => setFormDueDate(e.target.value)}
                className="ap-input"
              />
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              进度 ({formProgress}%)
            </label>
            <input
              type="range"
              min={0}
              max={100}
              value={formProgress}
              onChange={(e) => setFormProgress(Number(e.target.value))}
              className="w-full accent-sky-500"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              进度备注（可选，记录至活动事件流）
            </label>
            <input
              type="text"
              value={formNote}
              onChange={(e) => setFormNote(e.target.value)}
              className="ap-input"
              placeholder="例如：已在 Linux 开发机验证完成"
            />
          </div>
        </form>
      </Modal>
    </div>
  );
};
