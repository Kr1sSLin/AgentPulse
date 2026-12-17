export type GanttZoom = 'week' | 'month' | 'quarter';
export type GanttDragMode = 'move' | 'resize-start' | 'resize-end';

const MS_PER_DAY = 86_400_000;

export function todayISODate(now = new Date()): string {
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

export function parseISODate(dateStr?: string): Date | null {
  if (!dateStr) return null;
  const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(dateStr.trim());
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]) - 1;
  const day = Number(match[3]);
  const dt = new Date(Date.UTC(year, month, day));
  if (Number.isNaN(dt.getTime())) return null;
  return dt;
}

export function formatISODate(date: Date): string {
  const y = date.getUTCFullYear();
  const m = String(date.getUTCMonth() + 1).padStart(2, '0');
  const d = String(date.getUTCDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

export function addDaysISO(dateStr: string, deltaDays: number): string {
  const parsed = parseISODate(dateStr) ?? parseISODate(todayISODate())!;
  return formatISODate(new Date(parsed.getTime() + Math.round(deltaDays) * MS_PER_DAY));
}

export function diffDaysISO(startStr: string, endStr: string): number {
  const a = parseISODate(startStr);
  const b = parseISODate(endStr);
  if (!a || !b) return 0;
  return Math.round((b.getTime() - a.getTime()) / MS_PER_DAY);
}

export interface GanttColumn {
  key: string;
  label: string;
  sublabel?: string;
  startOffsetDays: number;
  spanDays: number;
  isWeekend?: boolean;
  isToday?: boolean;
}

export interface GanttWindow {
  zoom: GanttZoom;
  startISO: string;
  endISO: string;
  totalDays: number;
  columns: GanttColumn[];
  todayOffsetPct: number | null;
}

export function buildGanttWindow(
  zoom: GanttZoom,
  anchorISO: string,
  todayISO = todayISODate(),
): GanttWindow {
  const anchor = parseISODate(anchorISO) ?? parseISODate(todayISO)!;
  let totalDays = 14;
  let startDate = new Date(anchor.getTime());

  if (zoom === 'week') {
    totalDays = 14;
    // Align to Monday of anchor week
    const dow = (anchor.getUTCDay() + 6) % 7;
    startDate = new Date(anchor.getTime() - dow * MS_PER_DAY);
  } else if (zoom === 'month') {
    totalDays = 35;
    startDate = new Date(Date.UTC(anchor.getUTCFullYear(), anchor.getUTCMonth(), 1));
  } else {
    totalDays = 91;
    const qMonth = Math.floor(anchor.getUTCMonth() / 3) * 3;
    startDate = new Date(Date.UTC(anchor.getUTCFullYear(), qMonth, 1));
  }

  const startISO = formatISODate(startDate);
  const endISO = addDaysISO(startISO, totalDays - 1);
  const columns: GanttColumn[] = [];

  if (zoom === 'week') {
    const weekdays = ['日', '一', '二', '三', '四', '五', '六'];
    for (let i = 0; i < totalDays; i += 1) {
      const cur = new Date(startDate.getTime() + i * MS_PER_DAY);
      const curISO = formatISODate(cur);
      const dow = cur.getUTCDay();
      columns.push({
        key: curISO,
        label: `${cur.getUTCMonth() + 1}/${cur.getUTCDate()}`,
        sublabel: `周${weekdays[dow]}`,
        startOffsetDays: i,
        spanDays: 1,
        isWeekend: dow === 0 || dow === 6,
        isToday: curISO === todayISO,
      });
    }
  } else if (zoom === 'month') {
    for (let i = 0; i < totalDays; i += 1) {
      const cur = new Date(startDate.getTime() + i * MS_PER_DAY);
      const curISO = formatISODate(cur);
      const dow = cur.getUTCDay();
      columns.push({
        key: curISO,
        label: cur.getUTCDate() === 1 ? `${cur.getUTCMonth() + 1}月` : String(cur.getUTCDate()),
        startOffsetDays: i,
        spanDays: 1,
        isWeekend: dow === 0 || dow === 6,
        isToday: curISO === todayISO,
      });
    }
  } else {
    // Quarter: 13 weekly columns
    for (let w = 0; w < 13; w += 1) {
      const offset = w * 7;
      const cur = new Date(startDate.getTime() + offset * MS_PER_DAY);
      const curISO = formatISODate(cur);
      const todayDiff = diffDaysISO(curISO, todayISO);
      columns.push({
        key: curISO,
        label: `${cur.getUTCMonth() + 1}/${cur.getUTCDate()}`,
        sublabel: `W${w + 1}`,
        startOffsetDays: offset,
        spanDays: 7,
        isToday: todayDiff >= 0 && todayDiff < 7,
      });
    }
  }

  const todayDiff = diffDaysISO(startISO, todayISO);
  const todayOffsetPct =
    todayDiff >= 0 && todayDiff < totalDays ? ((todayDiff + 0.5) / totalDays) * 100 : null;

  return {
    zoom,
    startISO,
    endISO,
    totalDays,
    columns,
    todayOffsetPct,
  };
}

export function normalizeItemDates(
  startDate?: string,
  dueDate?: string,
  fallbackToday = todayISODate(),
): { start: string; end: string; hasExplicitDates: boolean } {
  const s = parseISODate(startDate) ? startDate!.slice(0, 10) : '';
  const e = parseISODate(dueDate) ? dueDate!.slice(0, 10) : '';
  if (s && e) {
    return diffDaysISO(s, e) >= 0
      ? { start: s, end: e, hasExplicitDates: true }
      : { start: e, end: s, hasExplicitDates: true };
  }
  if (s) {
    return { start: s, end: addDaysISO(s, 3), hasExplicitDates: true };
  }
  if (e) {
    return { start: addDaysISO(e, -3), end: e, hasExplicitDates: true };
  }
  return { start: fallbackToday, end: addDaysISO(fallbackToday, 4), hasExplicitDates: false };
}

export interface GanttBarGeometry {
  visible: boolean;
  leftPct: number;
  widthPct: number;
  clippedLeft: boolean;
  clippedRight: boolean;
}

export function computeBarGeometry(
  startISO: string,
  endISO: string,
  window: GanttWindow,
): GanttBarGeometry {
  const startOffset = diffDaysISO(window.startISO, startISO);
  const endOffset = diffDaysISO(window.startISO, endISO); // inclusive

  if (endOffset < 0 || startOffset >= window.totalDays) {
    return {
      visible: false,
      leftPct: 0,
      widthPct: 0,
      clippedLeft: endOffset < 0,
      clippedRight: startOffset >= window.totalDays,
    };
  }

  const clampedStart = Math.max(0, startOffset);
  const clampedEndExclusive = Math.min(window.totalDays, endOffset + 1);
  const span = Math.max(1, clampedEndExclusive - clampedStart);

  return {
    visible: true,
    leftPct: (clampedStart / window.totalDays) * 100,
    widthPct: Math.max((span / window.totalDays) * 100, 100 / window.totalDays),
    clippedLeft: startOffset < 0,
    clippedRight: endOffset >= window.totalDays,
  };
}

export function applyGanttDrag(
  startISO: string,
  endISO: string,
  deltaDays: number,
  mode: GanttDragMode,
): { start_date: string; due_date: string } {
  const rounded = Math.round(deltaDays);
  if (rounded === 0) {
    return { start_date: startISO, due_date: endISO };
  }
  if (mode === 'move') {
    return {
      start_date: addDaysISO(startISO, rounded),
      due_date: addDaysISO(endISO, rounded),
    };
  }
  if (mode === 'resize-start') {
    const candidate = addDaysISO(startISO, rounded);
    return {
      start_date: diffDaysISO(candidate, endISO) < 0 ? endISO : candidate,
      due_date: endISO,
    };
  }
  // resize-end
  const candidate = addDaysISO(endISO, rounded);
  return {
    start_date: startISO,
    due_date: diffDaysISO(startISO, candidate) < 0 ? startISO : candidate,
  };
}

export function isItemOverdue(
  dueDate?: string,
  status?: string,
  todayISO = todayISODate(),
): boolean {
  if (!dueDate) return false;
  if (status === 'done' || status === 'completed' || status === 'cancelled') return false;
  const parsed = parseISODate(dueDate);
  if (!parsed) return false;
  return diffDaysISO(formatISODate(parsed), todayISO) > 0;
}

export function shiftAnchorByZoom(anchorISO: string, zoom: GanttZoom, direction: -1 | 1): string {
  const days = zoom === 'week' ? 7 : zoom === 'month' ? 30 : 90;
  return addDaysISO(anchorISO, direction * days);
}
