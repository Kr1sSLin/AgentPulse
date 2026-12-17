import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/screens/task_detail_sheet.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

class TimelineTab extends StatefulWidget {
  const TimelineTab({
    super.key,
    required this.controller,
  });

  final AppController controller;

  @override
  State<TimelineTab> createState() => _TimelineTabState();
}

class _TimelineTabState extends State<TimelineTab> {
  String? _selectedProjectId;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final timeline = widget.controller.timeline;

    if (timeline == null || timeline.projects.isEmpty) {
      return RefreshIndicator(
        onRefresh: widget.controller.refreshAll,
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.all(24),
          children: [
            const SizedBox(height: 60),
            Icon(Icons.timeline_outlined, size: 52, color: scheme.outline),
            const SizedBox(height: 12),
            Text(
              '暂无里程碑排期数据，下拉刷新或先在 Web 控制台创建里程碑。',
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
            ),
          ],
        ),
      );
    }

    final projects = timeline.projects;
    final visibleProjects = _selectedProjectId == null
        ? projects
        : projects.where((tp) => tp.project.id == _selectedProjectId).toList();

    return RefreshIndicator(
      onRefresh: widget.controller.refreshAll,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 96),
        children: [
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
                ...projects.map((tp) {
                  final color = parseHexColor(tp.project.color, scheme.primary);
                  return Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: FilterChip(
                      selected: _selectedProjectId == tp.project.id,
                      avatar: CircleAvatar(radius: 5, backgroundColor: color),
                      label: Text(tp.project.name),
                      onSelected: (_) {
                        setState(() {
                          _selectedProjectId = tp.project.id;
                        });
                      },
                    ),
                  );
                }),
              ],
            ),
          ),
          const SizedBox(height: 14),
          ...visibleProjects.map(
            (tp) => _TimelineProjectSection(
              timelineProject: tp,
              onInspectTask: (task) async {
                final updated = await showTaskDetailSheet(
                  context,
                  task: task,
                  project: tp.project,
                  onSave: widget.controller.updateTaskStatusAndProgress,
                );
                if (updated != null && context.mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(
                    SnackBar(content: Text('已更新「${updated.title}」进度')),
                  );
                }
              },
            ),
          ),
        ],
      ),
    );
  }
}

class _TimelineProjectSection extends StatelessWidget {
  const _TimelineProjectSection({
    required this.timelineProject,
    required this.onInspectTask,
  });

  final TimelineProject timelineProject;
  final Future<void> Function(Task task) onInspectTask;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final projectColor = parseHexColor(timelineProject.project.color, scheme.primary);

    return Padding(
      padding: const EdgeInsets.only(bottom: 20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 4,
                height: 20,
                decoration: BoxDecoration(
                  color: projectColor,
                  borderRadius: BorderRadius.circular(4),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  timelineProject.project.name,
                  style: Theme.of(context).textTheme.titleMedium?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
              ),
              Text(
                '${timelineProject.milestones.length} 个里程碑',
                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                      color: scheme.onSurfaceVariant,
                    ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          if (timelineProject.milestones.isEmpty)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(14),
                child: Text(
                  '该项目暂未设定里程碑。',
                  style: Theme.of(context).textTheme.bodySmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
              ),
            )
          else
            ...List<Widget>.generate(timelineProject.milestones.length, (index) {
              final tm = timelineProject.milestones[index];
              final isLast = index == timelineProject.milestones.length - 1;
              return _VerticalMilestoneNode(
                timelineMilestone: tm,
                projectColor: projectColor,
                isLast: isLast,
                onInspectTask: onInspectTask,
              );
            }),
          if (timelineProject.unassignedTasks.isNotEmpty) ...[
            const SizedBox(height: 8),
            Card(
              child: ExpansionTile(
                title: Text(
                  '未归属里程碑任务 (${timelineProject.unassignedTasks.length})',
                  style: Theme.of(context).textTheme.titleSmall,
                ),
                children: timelineProject.unassignedTasks.map((task) {
                  return ListTile(
                    dense: true,
                    title: Text(task.title),
                    subtitle: Text(
                      '${taskStatusLabel(task.status)} · ${priorityLabel(task.priority)} · ${task.progressPct}%',
                    ),
                    trailing: const Icon(Icons.chevron_right, size: 18),
                    onTap: () => onInspectTask(task),
                  );
                }).toList(),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _VerticalMilestoneNode extends StatelessWidget {
  const _VerticalMilestoneNode({
    required this.timelineMilestone,
    required this.projectColor,
    required this.isLast,
    required this.onInspectTask,
  });

  final TimelineMilestone timelineMilestone;
  final Color projectColor;
  final bool isLast;
  final Future<void> Function(Task task) onInspectTask;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final ms = timelineMilestone.milestone;
    final isOverdue = timelineMilestone.isOverdue;
    final isDueSoon = !isOverdue && ms.isDueSoon();
    final isDone = ms.status == 'completed';

    final nodeColor = isOverdue
        ? scheme.error
        : isDone
            ? const Color(0xFF16A34A)
            : projectColor;

    final doneCount = timelineMilestone.tasks.where((t) => t.status == 'done').length;

    return IntrinsicHeight(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SizedBox(
            width: 26,
            child: Column(
              children: [
                const SizedBox(height: 14),
                Container(
                  width: 14,
                  height: 14,
                  decoration: BoxDecoration(
                    color: nodeColor,
                    shape: BoxShape.circle,
                    border: Border.all(color: scheme.surface, width: 2),
                  ),
                ),
                if (!isLast)
                  Expanded(
                    child: Container(
                      width: 2,
                      margin: const EdgeInsets.symmetric(vertical: 2),
                      color: scheme.outlineVariant,
                    ),
                  ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Padding(
              padding: const EdgeInsets.only(bottom: 12),
              child: Card(
                child: Padding(
                  padding: const EdgeInsets.all(14),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(
                            child: Text(
                              ms.title,
                              style: Theme.of(context).textTheme.titleSmall?.copyWith(
                                    fontWeight: FontWeight.w700,
                                  ),
                            ),
                          ),
                          const SizedBox(width: 8),
                          if (isOverdue)
                            _UrgencyBadge(
                              label: '已逾期',
                              background: scheme.errorContainer,
                              foreground: scheme.onErrorContainer,
                            )
                          else if (isDueSoon)
                            _UrgencyBadge(
                              label: '临期',
                              background: const Color(0xFFFEF3C7),
                              foreground: const Color(0xFF92400E),
                            )
                          else
                            _UrgencyBadge(
                              label: milestoneStatusLabel(ms.status),
                              background: scheme.secondaryContainer,
                              foreground: scheme.onSecondaryContainer,
                            ),
                        ],
                      ),
                      const SizedBox(height: 6),
                      Row(
                        children: [
                          Icon(Icons.date_range_outlined, size: 14, color: scheme.onSurfaceVariant),
                          const SizedBox(width: 4),
                          Text(
                            '${ms.startDate.isEmpty ? '待定' : ms.startDate}  →  ${ms.dueDate.isEmpty ? '待定' : ms.dueDate}',
                            style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                  color: isOverdue ? scheme.error : scheme.onSurfaceVariant,
                                  fontWeight: isOverdue ? FontWeight.w700 : FontWeight.w500,
                                ),
                          ),
                          const Spacer(),
                          Text(
                            '${ms.progressPct}%',
                            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                                  color: nodeColor,
                                  fontWeight: FontWeight.w700,
                                ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 8),
                      ClipRRect(
                        borderRadius: BorderRadius.circular(5),
                        child: LinearProgressIndicator(
                          value: (ms.progressPct.clamp(0, 100)) / 100.0,
                          color: nodeColor,
                          minHeight: 6,
                        ),
                      ),
                      if (timelineMilestone.tasks.isNotEmpty) ...[
                        const SizedBox(height: 10),
                        Text(
                          '子任务摘要 ($doneCount/${timelineMilestone.tasks.length} 已完成)',
                          style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                color: scheme.onSurfaceVariant,
                                fontWeight: FontWeight.w600,
                              ),
                        ),
                        const SizedBox(height: 6),
                        ...timelineMilestone.tasks.take(4).map((task) {
                          final statusColor = taskStatusColor(task.status, scheme);
                          return InkWell(
                            borderRadius: BorderRadius.circular(8),
                            onTap: () => onInspectTask(task),
                            child: Padding(
                              padding: const EdgeInsets.symmetric(vertical: 4),
                              child: Row(
                                children: [
                                  Container(
                                    width: 7,
                                    height: 7,
                                    decoration: BoxDecoration(
                                      color: statusColor,
                                      shape: BoxShape.circle,
                                    ),
                                  ),
                                  const SizedBox(width: 8),
                                  Expanded(
                                    child: Text(
                                      task.title,
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: Theme.of(context).textTheme.bodySmall,
                                    ),
                                  ),
                                  const SizedBox(width: 6),
                                  Text(
                                    '${task.progressPct}%',
                                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                          color: scheme.onSurfaceVariant,
                                        ),
                                  ),
                                ],
                              ),
                            ),
                          );
                        }),
                      ],
                    ],
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _UrgencyBadge extends StatelessWidget {
  const _UrgencyBadge({
    required this.label,
    required this.background,
    required this.foreground,
  });

  final String label;
  final Color background;
  final Color foreground;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: background,
        borderRadius: BorderRadius.circular(10),
      ),
      child: Text(
        label,
        style: Theme.of(context).textTheme.labelSmall?.copyWith(
              color: foreground,
              fontWeight: FontWeight.w700,
            ),
      ),
    );
  }
}
