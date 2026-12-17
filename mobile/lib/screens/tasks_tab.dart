import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/screens/task_detail_sheet.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

/// Read-only grouped task progress view.
/// Tapping a task opens [TaskDetailSheet] for explicit status confirmation.
class TasksTab extends StatefulWidget {
  const TasksTab({
    super.key,
    required this.tasks,
    required this.projects,
    required this.offlineTasks,
    required this.onRefresh,
    required this.onSyncOfflineQueue,
    required this.onSaveTaskChanges,
  });

  final List<Task> tasks;
  final List<Project> projects;
  final List<OfflineQueuedTask> offlineTasks;
  final Future<void> Function() onRefresh;
  final Future<int> Function() onSyncOfflineQueue;
  final SaveTaskChangesCallback onSaveTaskChanges;

  @override
  State<TasksTab> createState() => _TasksTabState();
}

class _TasksTabState extends State<TasksTab> {
  static const List<String> _groupOrder = <String>[
    'blocked',
    'in_progress',
    'todo',
    'done',
  ];

  String? _selectedProjectId;
  String? _selectedStatus;

  Future<void> _openTaskDetail(Task task, Project? project) async {
    final updated = await showTaskDetailSheet(
      context,
      task: task,
      project: project,
      onSave: widget.onSaveTaskChanges,
    );
    if (updated != null && mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            '已更新「${updated.title}」为 ${taskStatusLabel(updated.status)} (${updated.progressPct}%)',
          ),
        ),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final projectMap = <String, Project>{
      for (final p in widget.projects) p.id: p,
    };

    final filtered = widget.tasks.where((task) {
      if (_selectedProjectId != null && task.projectId != _selectedProjectId) {
        return false;
      }
      if (_selectedStatus != null && task.status != _selectedStatus) {
        return false;
      }
      return true;
    }).toList();

    final grouped = <String, List<Task>>{
      for (final status in _groupOrder) status: <Task>[],
    };
    for (final task in filtered) {
      final bucket = grouped[task.status] ?? grouped['todo']!;
      bucket.add(task);
    }

    return RefreshIndicator(
      onRefresh: widget.onRefresh,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 96),
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            decoration: BoxDecoration(
              color: scheme.surfaceContainerHighest.withOpacity(0.55),
              borderRadius: BorderRadius.circular(10),
            ),
            child: Row(
              children: [
                Icon(Icons.shield_outlined, size: 16, color: scheme.primary),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    '防误触只读列表：点击卡片进入详情页确认后再变更状态',
                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                          color: scheme.onSurfaceVariant,
                        ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 10),
          if (widget.projects.isNotEmpty) ...[
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  FilterChip(
                    selected: _selectedProjectId == null,
                    label: const Text('全部项目'),
                    onSelected: (_) => setState(() => _selectedProjectId = null),
                  ),
                  const SizedBox(width: 8),
                  ...widget.projects.map((p) {
                    final color = parseHexColor(p.color, scheme.primary);
                    return Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: FilterChip(
                        selected: _selectedProjectId == p.id,
                        avatar: CircleAvatar(radius: 5, backgroundColor: color),
                        label: Text(p.name),
                        onSelected: (_) => setState(() => _selectedProjectId = p.id),
                      ),
                    );
                  }),
                ],
              ),
            ),
            const SizedBox(height: 8),
          ],
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: Row(
              children: [
                FilterChip(
                  selected: _selectedStatus == null,
                  label: Text('全部 (${widget.tasks.length})'),
                  onSelected: (_) => setState(() => _selectedStatus = null),
                ),
                const SizedBox(width: 8),
                ..._groupOrder.map((status) {
                  final count = widget.tasks.where((t) => t.status == status).length;
                  return Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: FilterChip(
                      selected: _selectedStatus == status,
                      label: Text('${taskStatusLabel(status)} ($count)'),
                      onSelected: (_) => setState(() => _selectedStatus = status),
                    ),
                  );
                }),
              ],
            ),
          ),
          if (widget.offlineTasks.isNotEmpty) ...[
            const SizedBox(height: 14),
            Card(
              color: const Color(0xFFFEF3C7).withOpacity(0.55),
              child: Padding(
                padding: const EdgeInsets.all(12),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        const Icon(Icons.cloud_upload_outlined, size: 18, color: Color(0xFFB45309)),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            '待联网自动补发队列 (${widget.offlineTasks.length})',
                            style: Theme.of(context).textTheme.titleSmall?.copyWith(
                                  fontWeight: FontWeight.w700,
                                  color: const Color(0xFF92400E),
                                ),
                          ),
                        ),
                        TextButton(
                          onPressed: widget.onSyncOfflineQueue,
                          child: const Text('立即重试'),
                        ),
                      ],
                    ),
                    ...widget.offlineTasks.map((qt) {
                      final projName = projectMap[qt.projectId]?.name ?? qt.projectId;
                      return Padding(
                        padding: const EdgeInsets.only(top: 6),
                        child: Row(
                          children: [
                            const Icon(Icons.schedule, size: 15, color: Color(0xFFB45309)),
                            const SizedBox(width: 6),
                            Expanded(
                              child: Text(
                                '${qt.title}  ·  $projName (${priorityLabel(qt.priority)})',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                            ),
                          ],
                        ),
                      );
                    }),
                  ],
                ),
              ),
            ),
          ],
          const SizedBox(height: 14),
          if (filtered.isEmpty)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(24),
                child: Column(
                  children: [
                    Icon(Icons.fact_check_outlined, size: 42, color: scheme.outline),
                    const SizedBox(height: 8),
                    Text(
                      '当前筛选条件下暂无任务，点击右下角快捷按钮可随时录入。',
                      textAlign: TextAlign.center,
                      style: Theme.of(context).textTheme.bodySmall?.copyWith(
                            color: scheme.onSurfaceVariant,
                          ),
                    ),
                  ],
                ),
              ),
            )
          else
            ..._groupOrder.expand((status) {
              final items = grouped[status]!;
              if (items.isEmpty) return const <Widget>[];
              final statusColor = taskStatusColor(status, scheme);
              return <Widget>[
                Padding(
                  padding: const EdgeInsets.only(top: 4, bottom: 8),
                  child: Row(
                    children: [
                      Container(
                        width: 10,
                        height: 10,
                        decoration: BoxDecoration(
                          color: statusColor,
                          shape: BoxShape.circle,
                        ),
                      ),
                      const SizedBox(width: 8),
                      Text(
                        '${taskStatusLabel(status)} (${items.length})',
                        style: Theme.of(context).textTheme.titleSmall?.copyWith(
                              fontWeight: FontWeight.w700,
                              color: statusColor,
                            ),
                      ),
                    ],
                  ),
                ),
                ...items.map((task) {
                  final project = projectMap[task.projectId];
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 10),
                    child: _ReadOnlyTaskCard(
                      task: task,
                      project: project,
                      onTap: () => _openTaskDetail(task, project),
                    ),
                  );
                }),
              ];
            }),
        ],
      ),
    );
  }
}

class _ReadOnlyTaskCard extends StatelessWidget {
  const _ReadOnlyTaskCard({
    required this.task,
    this.project,
    required this.onTap,
  });

  final Task task;
  final Project? project;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final projColor = parseHexColor(project?.color, scheme.primary);
    final statusColor = taskStatusColor(task.status, scheme);
    final prioColor = priorityColor(task.priority, scheme);

    return Card(
      key: Key('task_card_${task.id}'),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Container(
                    width: 4,
                    height: 16,
                    decoration: BoxDecoration(
                      color: projColor,
                      borderRadius: BorderRadius.circular(3),
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      project?.name ?? '未分类项目',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: Theme.of(context).textTheme.labelSmall?.copyWith(
                            color: scheme.onSurfaceVariant,
                            fontWeight: FontWeight.w600,
                          ),
                    ),
                  ),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                    decoration: BoxDecoration(
                      color: prioColor.withOpacity(0.14),
                      borderRadius: BorderRadius.circular(8),
                    ),
                    child: Text(
                      priorityLabel(task.priority),
                      style: TextStyle(
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        color: prioColor,
                      ),
                    ),
                  ),
                  const SizedBox(width: 4),
                  Icon(Icons.chevron_right, size: 18, color: scheme.outline),
                ],
              ),
              const SizedBox(height: 8),
              Text(
                task.title,
                style: Theme.of(context).textTheme.titleSmall?.copyWith(
                      fontWeight: FontWeight.w700,
                    ),
              ),
              if (task.description.isNotEmpty) ...[
                const SizedBox(height: 4),
                Text(
                  task.description,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.bodySmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
              ],
              const SizedBox(height: 10),
              Row(
                children: [
                  Expanded(
                    child: ClipRRect(
                      borderRadius: BorderRadius.circular(4),
                      child: LinearProgressIndicator(
                        value: (task.progressPct.clamp(0, 100)) / 100.0,
                        color: statusColor,
                        minHeight: 5,
                      ),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Text(
                    '${task.progressPct}%',
                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                          fontWeight: FontWeight.w700,
                          color: statusColor,
                        ),
                  ),
                ],
              ),
              if (task.dueDate.isNotEmpty) ...[
                const SizedBox(height: 6),
                Row(
                  children: [
                    Icon(Icons.event_outlined, size: 13, color: scheme.onSurfaceVariant),
                    const SizedBox(width: 4),
                    Text(
                      '截止 ${task.dueDate}',
                      style: Theme.of(context).textTheme.labelSmall?.copyWith(
                            color: scheme.onSurfaceVariant,
                          ),
                    ),
                    const Spacer(),
                    Text(
                      'v${task.version}',
                      style: Theme.of(context).textTheme.labelSmall?.copyWith(
                            color: scheme.outline,
                          ),
                    ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
