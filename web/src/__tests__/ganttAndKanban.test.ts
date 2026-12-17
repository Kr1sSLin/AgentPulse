import { describe, expect, it } from 'vitest';
import type { Task } from '@shared/contracts';
import {
  applyGanttDrag,
  buildGanttWindow,
  computeBarGeometry,
  isItemOverdue,
  shiftAnchorByZoom,
} from '@/lib/gantt';
import {
  buildTaskMovePayload,
  filterKanbanTasks,
  groupTasksByStatus,
  isVersionConflictError,
} from '@/lib/kanban';
import { ApiError } from '@/lib/api';

describe('Gantt date & drag-to-reschedule logic', () => {
  it('builds week, month, and quarter windows with accurate spans', () => {
    const week = buildGanttWindow('week', '2026-12-17', '2026-12-17');
    expect(week.totalDays).toBe(14);
    expect(week.columns).toHaveLength(14);
    // 2026-12-17 is Thursday -> aligned Monday is 2026-12-14
    expect(week.startISO).toBe('2026-12-14');
    expect(week.todayOffsetPct).not.toBeNull();

    const month = buildGanttWindow('month', '2026-12-17', '2026-12-17');
    expect(month.totalDays).toBe(35);
    expect(month.startISO).toBe('2026-12-01');

    const quarter = buildGanttWindow('quarter', '2026-12-17', '2026-12-17');
    expect(quarter.totalDays).toBe(91);
    expect(quarter.columns).toHaveLength(13);
    expect(quarter.startISO).toBe('2026-10-01');
  });

  it('computes bar geometry and clips out-of-range bars cleanly', () => {
    const win = buildGanttWindow('week', '2026-12-17', '2026-12-17'); // 2026-12-14 ~ 2026-12-27
    const inRange = computeBarGeometry('2026-12-14', '2026-12-20', win);
    expect(inRange.visible).toBe(true);
    expect(inRange.leftPct).toBeCloseTo(0, 2);
    expect(inRange.widthPct).toBeCloseTo(50, 2);

    const outOfRange = computeBarGeometry('2026-11-01', '2026-11-05', win);
    expect(outOfRange.visible).toBe(false);
    expect(outOfRange.clippedLeft).toBe(true);
  });

  it('applies horizontal move, resize-start, and resize-end drags with date clamping', () => {
    expect(applyGanttDrag('2026-12-10', '2026-12-15', 3, 'move')).toEqual({
      start_date: '2026-12-13',
      due_date: '2026-12-18',
    });

    // Resize start past due_date clamps to due_date
    expect(applyGanttDrag('2026-12-10', '2026-12-15', 10, 'resize-start')).toEqual({
      start_date: '2026-12-15',
      due_date: '2026-12-15',
    });

    // Resize end before start_date clamps to start_date
    expect(applyGanttDrag('2026-12-10', '2026-12-15', -10, 'resize-end')).toEqual({
      start_date: '2026-12-10',
      due_date: '2026-12-10',
    });

    expect(shiftAnchorByZoom('2026-12-17', 'week', 1)).toBe('2026-12-24');
  });

  it('detects overdue status only for incomplete items past due_date', () => {
    expect(isItemOverdue('2026-12-10', 'active', '2026-12-17')).toBe(true);
    expect(isItemOverdue('2026-12-17', 'in_progress', '2026-12-17')).toBe(false);
    expect(isItemOverdue('2026-12-10', 'done', '2026-12-17')).toBe(false);
    expect(isItemOverdue('2026-12-10', 'completed', '2026-12-17')).toBe(false);
  });
});

describe('Kanban filtering, grouping & optimistic-lock transition logic', () => {
  const sampleTasks: Task[] = [
    {
      id: 't1',
      project_id: 'p1',
      milestone_id: 'm1',
      title: 'Fix SQLite lock',
      description: 'Use single conn pool',
      status: 'todo',
      priority: 'p2',
      progress_pct: 20,
      target_device_id: 'd1',
      start_date: '2026-12-15',
      due_date: '2026-12-20',
      version: 3,
      created_at: '2026-12-15T00:00:00Z',
      updated_at: '2026-12-16T00:00:00Z',
    },
    {
      id: 't2',
      project_id: 'p1',
      milestone_id: 'm1',
      title: 'Critical auth refresh',
      description: 'Handle 401 retry',
      status: 'todo',
      priority: 'p0',
      progress_pct: 50,
      target_device_id: 'd2',
      start_date: '2026-12-15',
      due_date: '2026-12-18',
      version: 5,
      created_at: '2026-12-15T00:00:00Z',
      updated_at: '2026-12-16T01:00:00Z',
    },
    {
      id: 't3',
      project_id: 'p2',
      milestone_id: '',
      title: 'Deploy Caddy reverse proxy',
      description: 'TLS cert setup',
      status: 'done',
      priority: 'p1',
      progress_pct: 100,
      target_device_id: 'd1',
      start_date: '2026-12-10',
      due_date: '2026-12-12',
      version: 2,
      created_at: '2026-12-10T00:00:00Z',
      updated_at: '2026-12-12T00:00:00Z',
    },
  ];

  it('filters by project, priority, target device and keyword', () => {
    expect(filterKanbanTasks(sampleTasks, { projectId: 'p1' })).toHaveLength(2);
    expect(filterKanbanTasks(sampleTasks, { priority: 'p0' }).map((t) => t.id)).toEqual(['t2']);
    expect(filterKanbanTasks(sampleTasks, { targetDeviceId: 'd1', query: 'caddy' }).map((t) => t.id)).toEqual(['t3']);
  });

  it('groups tasks into four columns sorted by priority (P0 first)', () => {
    const grouped = groupTasksByStatus(sampleTasks);
    expect(grouped.todo.map((t) => t.id)).toEqual(['t2', 't1']);
    expect(grouped.in_progress).toHaveLength(0);
    expect(grouped.blocked).toHaveLength(0);
    expect(grouped.done.map((t) => t.id)).toEqual(['t3']);
  });

  it('builds optimistic-lock transition payload with expected_version and progress sync', () => {
    expect(buildTaskMovePayload(sampleTasks[0], 'done')).toEqual({
      status: 'done',
      expected_version: 3,
      progress_pct: 100,
    });
    expect(buildTaskMovePayload(sampleTasks[2], 'todo')).toEqual({
      status: 'todo',
      expected_version: 2,
      progress_pct: 0,
    });
    expect(buildTaskMovePayload(sampleTasks[1], 'blocked')).toEqual({
      status: 'blocked',
      expected_version: 5,
    });
  });

  it('identifies 409 VERSION_CONFLICT errors accurately', () => {
    expect(isVersionConflictError(new ApiError(409, 'VERSION_CONFLICT', 'stale'))).toBe(true);
    expect(isVersionConflictError(new ApiError(409, 'CONFLICT', 'duplicate'))).toBe(false);
    expect(isVersionConflictError(new ApiError(500, 'INTERNAL_ERROR', 'boom'))).toBe(false);
  });
});
