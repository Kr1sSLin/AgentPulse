import type {
  AgentType,
  DeviceStatus,
  HandoffSnapshot,
  HandoffSource,
  KBSourceType,
  MilestoneStatus,
  TaskPriority,
  TaskStatus,
  WebhookEventType,
  WebhookKind,
} from '@shared/contracts';

export function formatRelativeTime(iso?: string): string {
  if (!iso) return '从未';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  const diffSec = Math.floor((Date.now() - date.getTime()) / 1000);
  if (diffSec < 10) return '刚刚';
  if (diffSec < 60) return `${diffSec}秒前`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}分钟前`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}小时前`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return `${diffDay}天前`;
  return date.toLocaleDateString('zh-CN');
}

export function formatDateTime(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  });
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let v = bytes;
  let idx = 0;
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024;
    idx += 1;
  }
  return `${v >= 100 || idx === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[idx]}`;
}

export function formatCompactNumber(n?: number): string {
  if (!n) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(n);
}

export function agentLabel(agent?: AgentType | string): string {
  switch ((agent || '').toLowerCase()) {
    case 'antigravity':
    case 'agy':
      return 'AGY';
    case 'claude_code':
    case 'claude':
      return 'Claude Code';
    case 'codex':
      return 'Codex';
    default:
      return agent || '未知 Agent';
  }
}

export function agentBadgeClasses(agent?: string): string {
  switch ((agent || '').toLowerCase()) {
    case 'antigravity':
    case 'agy':
      return 'bg-sky-500/15 text-sky-600 dark:text-sky-300 border-sky-500/30';
    case 'claude_code':
    case 'claude':
      return 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30';
    case 'codex':
      return 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30';
    default:
      return 'bg-slate-500/15 text-slate-600 dark:text-slate-300 border-slate-500/30';
  }
}

export function deviceStatusLabel(status: DeviceStatus): string {
  switch (status) {
    case 'online':
      return '在线';
    case 'offline':
      return '离线';
    case 'revoked':
      return '已吊销';
    default:
      return status;
  }
}

export function taskStatusLabel(status: TaskStatus): string {
  switch (status) {
    case 'todo':
      return '待办';
    case 'in_progress':
      return '进行中';
    case 'blocked':
      return '阻塞';
    case 'done':
      return '已完成';
    default:
      return status;
  }
}

export function milestoneStatusLabel(status: MilestoneStatus): string {
  switch (status) {
    case 'planned':
      return '计划中';
    case 'active':
      return '进行中';
    case 'completed':
      return '已完成';
    case 'cancelled':
      return '已取消';
    default:
      return status;
  }
}

export function priorityBadgeClasses(priority: TaskPriority): string {
  switch (priority) {
    case 'p0':
      return 'bg-rose-500/15 text-rose-600 dark:text-rose-300 border-rose-500/30';
    case 'p1':
      return 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30';
    case 'p2':
      return 'bg-sky-500/15 text-sky-600 dark:text-sky-300 border-sky-500/30';
    case 'p3':
    default:
      return 'bg-slate-500/15 text-slate-600 dark:text-slate-300 border-slate-500/30';
  }
}

export function handoffSourceLabel(source: HandoffSource | string): string {
  switch (source) {
    case 'mcp':
      return 'MCP 主动上报';
    case 'manual':
      return '手动录入';
    case 'llm_fallback':
      return 'LLM 兜底摘要';
    default:
      return source;
  }
}

export function kbSourceLabel(source: KBSourceType | string): string {
  switch (source) {
    case 'note':
      return '手写笔记';
    case 'markdown':
      return 'Markdown';
    case 'curated':
      return '对话沉淀';
    case 'pdf':
      return 'PDF 文档';
    case 'txt':
      return '纯文本';
    case 'webclip':
      return '网页剪藏';
    default:
      return source;
  }
}

export function webhookKindLabel(kind: WebhookKind): string {
  switch (kind) {
    case 'ntfy':
      return 'ntfy.sh';
    case 'feishu':
      return '飞书机器人';
    case 'dingtalk':
      return '钉钉机器人';
    case 'telegram':
      return 'Telegram Bot';
    case 'generic':
      return 'Generic HMAC';
    default:
      return kind;
  }
}

export const WEBHOOK_EVENT_LABELS: Record<WebhookEventType, string> = {
  milestone_due: '里程碑临期提醒',
  milestone_overdue: '里程碑逾期告警',
  task_blocked: '任务进入阻塞',
  handoff_created: '新建跨设备交接',
  long_session_completed: '长会话完成/兜底摘要',
  sync_error: '设备同步异常',
};

export function handoffToMarkdown(
  h: HandoffSnapshot,
  projectName?: string,
  deviceName?: string,
): string {
  const lines: string[] = [
    `# Handoff 交接快照${projectName ? ` — ${projectName}` : ''}`,
    '',
    `- **时间**: ${h.created_at}`,
    `- **来源**: ${handoffSourceLabel(h.source)}`,
    `- **设备**: ${deviceName || h.device_id || '未知'}`,
    `- **Agent**: ${agentLabel(h.agent_type)}`,
  ];
  if (h.git_branch || h.git_commit) {
    lines.push(`- **Git**: \`${h.git_branch || '-'}\` @ \`${(h.git_commit || '').slice(0, 10) || '-'}\``);
  }
  lines.push('', '## 交接摘要', '', h.summary || '（无摘要）');

  if (h.completed_items?.length) {
    lines.push('', '## 已完成项', '');
    for (const item of h.completed_items) {
      lines.push(`- [x] ${item}`);
    }
  }
  if (h.next_steps?.length) {
    lines.push('', '## 下一步计划', '');
    for (const step of h.next_steps) {
      lines.push(`- [ ] ${step}`);
    }
  }
  if (h.blockers?.length) {
    lines.push('', '## 当前阻塞项', '');
    for (const blocker of h.blockers) {
      lines.push(`- ⚠️ ${blocker}`);
    }
  }
  if (h.touched_files?.length) {
    lines.push('', '## 涉及文件', '');
    for (const file of h.touched_files) {
      lines.push(`- \`${file}\``);
    }
  }
  return lines.join('\n');
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fallback below
  }
  try {
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.style.position = 'fixed';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.focus();
    textarea.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(textarea);
    return ok;
  } catch {
    return false;
  }
}

export function parseFilenameFromDisposition(disposition: string | null, fallback: string): string {
  if (!disposition) return fallback;
  const match = /filename\*=UTF-8''([^;]+)|filename="?([^";]+)"?/i.exec(disposition);
  if (match) {
    const raw = match[1] || match[2];
    if (raw) {
      try {
        return decodeURIComponent(raw);
      } catch {
        return raw;
      }
    }
  }
  return fallback;
}
