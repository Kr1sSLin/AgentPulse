import type { Task, TaskPriority, TaskStatus } from '@shared/contracts';
import { ApiError } from './api';

export interface KanbanColumnDef {
  status: TaskStatus;
  label: string;
  accent: string;
  dotClass: string;
}

export const KANBAN_COLUMNS: KanbanColumnDef[] = [
  { status: 'todo', label: '待办', accent: 'border-slate-400/40', dotClass: 'bg-slate-400' },
  { status: 'in_progress', label: '进行中', accent: 'border-sky-500/40', dotClass: 'bg-sky-500' },
  { status: 'blocked', label: '阻塞', accent: 'border-rose-500/40', dotClass: 'bg-rose-500' },
  { status: 'done', label: '已完成', accent: 'border-emerald-500/40', dotClass: 'bg-emerald-500' },
];

export interface KanbanFilters {
  projectId?: string;
  milestoneId?: string;
  priority?: TaskPriority | '';
  targetDeviceId?: string;
  query?: string;
}

const PRIORITY_WEIGHT: Record<TaskPriority, number> = {
  p0: 0,
  p1: 1,
  p2: 2,
  p3: 3,
};

export function filterKanbanTasks(tasks: Task[], filters: KanbanFilters): Task[] {
  const q = (filters.query ?? '').trim().toLowerCase();
  return tasks.filter((t) => {
    if (filters.projectId && t.project_id !== filters.projectId) return false;
    if (filters.milestoneId && t.milestone_id !== filters.milestoneId) return false;
    if (filters.priority && t.priority !== filters.priority) return false;
    if (filters.targetDeviceId && t.target_device_id !== filters.targetDeviceId) return false;
    if (q) {
      const hay = `${t.title} ${t.description}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });
}

export function groupTasksByStatus(tasks: Task[]): Record<TaskStatus, Task[]> {
  const grouped: Record<TaskStatus, Task[]> = {
    todo: [],
    in_progress: [],
    blocked: [],
    done: [],
  };
  for (const task of tasks) {
    if (grouped[task.status]) {
      grouped[task.status].push(task);
    } else {
      grouped.todo.push(task);
    }
  }
  for (const key of Object.keys(grouped) as TaskStatus[]) {
    grouped[key].sort((a, b) => {
      const pw = (PRIORITY_WEIGHT[a.priority] ?? 9) - (PRIORITY_WEIGHT[b.priority] ?? 9);
      if (pw !== 0) return pw;
      return b.updated_at.localeCompare(a.updated_at);
    });
  }
  return grouped;
}

export function buildTaskMovePayload(
  task: Task,
  targetStatus: TaskStatus,
): { status: TaskStatus; expected_version: number; progress_pct?: number } {
  const payload: { status: TaskStatus; expected_version: number; progress_pct?: number } = {
    status: targetStatus,
    expected_version: task.version,
  };
  if (targetStatus === 'done' && task.progress_pct < 100) {
    payload.progress_pct = 100;
  } else if (targetStatus === 'todo' && task.progress_pct === 100) {
    payload.progress_pct = 0;
  }
  return payload;
}

export function isVersionConflictError(err: unknown): boolean {
  if (err instanceof ApiError) {
    return err.status === 409 && err.code === 'VERSION_CONFLICT';
  }
  if (typeof err === 'object' && err !== null) {
    const e = err as { status?: number; code?: string };
    return e.status === 409 && e.code === 'VERSION_CONFLICT';
  }
  return false;
}
