import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/screens/task_detail_sheet.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

class OverviewTab extends StatelessWidget {
  const OverviewTab({
    super.key,
    required this.controller,
  });

  final AppController controller;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final overview = controller.overview;

    if (overview == null) {
      return RefreshIndicator(
        onRefresh: controller.refreshAll,
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.all(24),
          children: [
            const SizedBox(height: 60),
            Icon(Icons.cloud_sync_outlined, size: 52, color: scheme.outline),
            const SizedBox(height: 12),
            Text(
              controller.isSyncing ? '正在拉取多设备开发动态...' : '暂无本地总览缓存，下拉即可同步',
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
            ),
          ],
        ),
      );
    }

    final projectMap = controller.projectMap;
    final deviceMap = controller.deviceMap;
    final activities = controller.timeline?.activities ?? const <TimelineItem>[];

    return RefreshIndicator(
      onRefresh: controller.refreshAll,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 96),
        children: [
          _SectionTitle(
            title: '多设备实时状态',
            trailing: '${overview.summary.onlineDevices}/${overview.summary.totalDevices} 在线',
          ),
          const SizedBox(height: 8),
          if (overview.devices.isEmpty)
            const _EmptyHintCard(message: '暂未绑定开发设备，请在桌面端或 Web 控制台注册设备。')
          else
            SizedBox(
              height: 124,
              child: ListView.separated(
                scrollDirection: Axis.horizontal,
                itemCount: overview.devices.length,
                separatorBuilder: (_, __) => const SizedBox(width: 10),
                itemBuilder: (context, index) {
                  return _DeviceStatusCard(device: overview.devices[index]);
                },
              ),
            ),
          const SizedBox(height: 16),
          _SummaryMetricsRow(summary: overview.summary),
          if (!overview.blockers.isEmpty) ...[
            const SizedBox(height: 18),
            _BlockersAlertSection(
              blockers: overview.blockers,
              projectMap: projectMap,
              onInspectTask: (task) async {
                final updated = await showTaskDetailSheet(
                  context,
                  task: task,
                  project: projectMap[task.projectId],
                  onSave: controller.updateTaskStatusAndProgress,
                );
                if (updated != null && context.mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(
                    SnackBar(content: Text('已更新「${updated.title}」状态')),
                  );
                }
              },
            ),
          ],
          if (overview.projects.isNotEmpty) ...[
            const SizedBox(height: 18),
            _SectionTitle(
              title: '项目进展',
              trailing: '${overview.projects.length} 个项目',
            ),
            const SizedBox(height: 8),
            ...overview.projects.map(
              (card) => Padding(
                padding: const EdgeInsets.only(bottom: 10),
                child: _ProjectProgressTile(card: card),
              ),
            ),
          ],
          const SizedBox(height: 14),
          _SectionTitle(
            title: '跨设备交接卡片 (Handoffs)',
            trailing: '${overview.recentHandoffs.length} 条',
          ),
          const SizedBox(height: 8),
          if (overview.recentHandoffs.isEmpty)
            const _EmptyHintCard(message: '暂无跨设备 Handoff 交接记录。')
          else
            ...overview.recentHandoffs.map(
              (handoff) => Padding(
                padding: const EdgeInsets.only(bottom: 10),
                child: _HandoffExpandableCard(
                  handoff: handoff,
                  project: projectMap[handoff.projectId],
                  device: deviceMap[handoff.deviceId],
                ),
              ),
            ),
          if (activities.isNotEmpty) ...[
            const SizedBox(height: 14),
            _SectionTitle(
              title: '最近开发活动流',
              trailing: '${activities.length} 条',
            ),
            const SizedBox(height: 8),
            ...activities.take(8).map(
                  (item) => Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: _ActivityFeedRow(
                      item: item,
                      project: projectMap[item.projectId],
                      device: deviceMap[item.deviceId],
                    ),
                  ),
                ),
          ],
        ],
      ),
    );
  }
}

class _SectionTitle extends StatelessWidget {
  const _SectionTitle({required this.title, this.trailing});

  final String title;
  final String? trailing;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Row(
      children: [
        Text(
          title,
          style: Theme.of(context).textTheme.titleMedium?.copyWith(
                fontWeight: FontWeight.w700,
              ),
        ),
        const Spacer(),
        if (trailing != null)
          Text(
            trailing!,
            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
          ),
      ],
    );
  }
}

class _EmptyHintCard extends StatelessWidget {
  const _EmptyHintCard({required this.message});

  final String message;

  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Text(
          message,
          style: Theme.of(context).textTheme.bodySmall?.copyWith(
                color: Theme.of(context).colorScheme.onSurfaceVariant,
              ),
        ),
      ),
    );
  }
}

class _DeviceStatusCard extends StatelessWidget {
  const _DeviceStatusCard({required this.device});

  final Device device;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final onlineColor = device.isOnline ? const Color(0xFF16A34A) : scheme.outline;

    return SizedBox(
      width: 224,
      child: Card(
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Icon(osIconData(device.os), size: 18, color: scheme.primary),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      device.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: Theme.of(context).textTheme.titleSmall?.copyWith(
                            fontWeight: FontWeight.w700,
                          ),
                    ),
                  ),
                  Container(
                    width: 9,
                    height: 9,
                    decoration: BoxDecoration(
                      color: onlineColor,
                      shape: BoxShape.circle,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Icon(Icons.call_split, size: 14, color: scheme.onSurfaceVariant),
                  const SizedBox(width: 4),
                  Expanded(
                    child: Text(
                      device.activeBranch ?? '无活跃分支',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                  ),
                  if (device.gitDirty)
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                      decoration: BoxDecoration(
                        color: const Color(0xFFD97706).withOpacity(0.18),
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: const Text(
                        'dirty',
                        style: TextStyle(
                          fontSize: 10,
                          fontWeight: FontWeight.w700,
                          color: Color(0xFFB45309),
                        ),
                      ),
                    ),
                ],
              ),
              const Spacer(),
              Row(
                children: [
                  if ((device.activeAgent ?? '').isNotEmpty)
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                      decoration: BoxDecoration(
                        color: scheme.secondaryContainer,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        agentDisplayName(device.activeAgent),
                        style: Theme.of(context).textTheme.labelSmall?.copyWith(
                              color: scheme.onSecondaryContainer,
                              fontWeight: FontWeight.w600,
                            ),
                      ),
                    ),
                  const Spacer(),
                  Text(
                    formatDisplayTimestamp(device.lastSeenAt),
                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                          color: scheme.onSurfaceVariant,
                        ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _SummaryMetricsRow extends StatelessWidget {
  const _SummaryMetricsRow({required this.summary});

  final DashboardSummary summary;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Row(
      children: [
        Expanded(
          child: _MetricTile(
            label: '活跃项目',
            value: '${summary.totalProjects}',
            accent: scheme.primary,
          ),
        ),
        const SizedBox(width: 8),
        Expanded(
          child: _MetricTile(
            label: '未完成任务',
            value: '${summary.openTasks}',
            accent: scheme.tertiary,
          ),
        ),
        const SizedBox(width: 8),
        Expanded(
          child: _MetricTile(
            label: '全局阻塞',
            value: '${summary.blockedTasks}',
            accent: summary.blockedTasks > 0 ? scheme.error : const Color(0xFF16A34A),
          ),
        ),
      ],
    );
  }
}

class _MetricTile extends StatelessWidget {
  const _MetricTile({
    required this.label,
    required this.value,
    required this.accent,
  });

  final String label;
  final String value;
  final Color accent;

  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              value,
              style: Theme.of(context).textTheme.titleLarge?.copyWith(
                    fontWeight: FontWeight.w800,
                    color: accent,
                  ),
            ),
            const SizedBox(height: 2),
            Text(
              label,
              style: Theme.of(context).textTheme.labelSmall?.copyWith(
                    color: Theme.of(context).colorScheme.onSurfaceVariant,
                  ),
            ),
          ],
        ),
      ),
    );
  }
}

class _BlockersAlertSection extends StatelessWidget {
  const _BlockersAlertSection({
    required this.blockers,
    required this.projectMap,
    required this.onInspectTask,
  });

  final DashboardBlockers blockers;
  final Map<String, Project> projectMap;
  final Future<void> Function(Task task) onInspectTask;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final total = blockers.blockedTasks.length + blockers.handoffBlockers.length;

    return Card(
      color: scheme.errorContainer.withOpacity(0.45),
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(Icons.warning_amber_rounded, color: scheme.error),
                const SizedBox(width: 8),
                Text(
                  '全局阻塞提醒 ($total)',
                  style: Theme.of(context).textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w700,
                        color: scheme.error,
                      ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            ...blockers.blockedTasks.map((task) {
              final projName = projectMap[task.projectId]?.name ?? '未知项目';
              return ListTile(
                dense: true,
                contentPadding: EdgeInsets.zero,
                leading: Icon(Icons.block, size: 18, color: scheme.error),
                title: Text(
                  task.title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
                subtitle: Text('$projName · ${priorityLabel(task.priority)}'),
                trailing: const Icon(Icons.chevron_right, size: 18),
                onTap: () => onInspectTask(task),
              );
            }),
            ...blockers.handoffBlockers.map((hb) {
              final projName = projectMap[hb.projectId]?.name ?? '未知项目';
              return Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Icon(Icons.report_problem_outlined, size: 16, color: scheme.error),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        '[$projName · ${agentDisplayName(hb.agentType)}] ${hb.blocker}',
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
    );
  }
}

class _ProjectProgressTile extends StatelessWidget {
  const _ProjectProgressTile({required this.card});

  final ProjectProgressCard card;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final accent = parseHexColor(card.project.color, scheme.primary);

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Container(
                  width: 10,
                  height: 10,
                  decoration: BoxDecoration(color: accent, shape: BoxShape.circle),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    card.project.name,
                    style: Theme.of(context).textTheme.titleSmall?.copyWith(
                          fontWeight: FontWeight.w700,
                        ),
                  ),
                ),
                Text(
                  '${card.progressPct}%',
                  style: Theme.of(context).textTheme.labelLarge?.copyWith(
                        color: accent,
                        fontWeight: FontWeight.w700,
                      ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            ClipRRect(
              borderRadius: BorderRadius.circular(6),
              child: LinearProgressIndicator(
                value: (card.progressPct.clamp(0, 100)) / 100.0,
                color: accent,
                minHeight: 7,
              ),
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 12,
              runSpacing: 4,
              children: [
                Text(
                  '完成 ${card.doneTasks}/${card.totalTasks}',
                  style: Theme.of(context).textTheme.labelSmall,
                ),
                Text(
                  '进行中 ${card.inProgressTasks}',
                  style: Theme.of(context).textTheme.labelSmall,
                ),
                if (card.blockedTasks > 0)
                  Text(
                    '阻塞 ${card.blockedTasks}',
                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                          color: scheme.error,
                          fontWeight: FontWeight.w700,
                        ),
                  ),
                Text(
                  '会话 ${card.sessionCount}',
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _HandoffExpandableCard extends StatelessWidget {
  const _HandoffExpandableCard({
    required this.handoff,
    this.project,
    this.device,
  });

  final HandoffSnapshot handoff;
  final Project? project;
  final Device? device;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final projectColor = parseHexColor(project?.color, scheme.primary);

    return Card(
      clipBehavior: Clip.antiAlias,
      child: ExpansionTile(
        tilePadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 4),
        childrenPadding: const EdgeInsets.fromLTRB(14, 0, 14, 14),
        leading: CircleAvatar(
          radius: 16,
          backgroundColor: projectColor.withOpacity(0.16),
          child: Icon(Icons.swap_horiz, size: 18, color: projectColor),
        ),
        title: Text(
          handoff.summary.isNotEmpty ? handoff.summary : '跨设备交接摘要',
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: Theme.of(context).textTheme.titleSmall?.copyWith(
                fontWeight: FontWeight.w600,
              ),
        ),
        subtitle: Padding(
          padding: const EdgeInsets.only(top: 4),
          child: Text(
            '${project?.name ?? '项目'} · ${device?.name ?? handoff.deviceId} · ${agentDisplayName(handoff.agentType)} · ${formatDisplayTimestamp(handoff.createdAt)}',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: Theme.of(context).textTheme.labelSmall?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
          ),
        ),
        children: [
          if (handoff.gitBranch.isNotEmpty) ...[
            Align(
              alignment: Alignment.centerLeft,
              child: Text(
                '分支：${handoff.gitBranch}${handoff.gitCommit.isNotEmpty ? ' (${handoff.gitCommit.length > 8 ? handoff.gitCommit.substring(0, 8) : handoff.gitCommit})' : ''}',
                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                      color: scheme.primary,
                      fontWeight: FontWeight.w600,
                    ),
              ),
            ),
            const SizedBox(height: 8),
          ],
          if (handoff.completedItems.isNotEmpty)
            _BulletGroup(
              title: '已完成项',
              icon: Icons.check_circle_outline,
              color: const Color(0xFF16A34A),
              items: handoff.completedItems,
            ),
          if (handoff.nextSteps.isNotEmpty)
            _BulletGroup(
              title: '下一步计划',
              icon: Icons.arrow_forward_outlined,
              color: scheme.primary,
              items: handoff.nextSteps,
            ),
          if (handoff.blockers.isNotEmpty)
            _BulletGroup(
              title: '阻塞项',
              icon: Icons.error_outline,
              color: scheme.error,
              items: handoff.blockers,
            ),
          if (handoff.touchedFiles.isNotEmpty)
            _BulletGroup(
              title: '涉及文件 (${handoff.touchedFiles.length})',
              icon: Icons.description_outlined,
              color: scheme.secondary,
              items: handoff.touchedFiles,
            ),
        ],
      ),
    );
  }
}

class _BulletGroup extends StatelessWidget {
  const _BulletGroup({
    required this.title,
    required this.icon,
    required this.color,
    required this.items,
  });

  final String title;
  final IconData icon;
  final Color color;
  final List<String> items;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, size: 15, color: color),
              const SizedBox(width: 6),
              Text(
                title,
                style: Theme.of(context).textTheme.labelMedium?.copyWith(
                      fontWeight: FontWeight.w700,
                      color: color,
                    ),
              ),
            ],
          ),
          const SizedBox(height: 4),
          ...items.map(
            (text) => Padding(
              padding: const EdgeInsets.only(left: 21, bottom: 3),
              child: Text(
                '• $text',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _ActivityFeedRow extends StatelessWidget {
  const _ActivityFeedRow({
    required this.item,
    this.project,
    this.device,
  });

  final TimelineItem item;
  final Project? project;
  final Device? device;

  IconData _iconForKind(String kind) {
    switch (kind) {
      case 'handoff':
        return Icons.swap_horiz;
      case 'session':
        return Icons.forum_outlined;
      case 'task_event':
        return Icons.task_alt;
      default:
        return Icons.bolt;
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Card(
      child: ListTile(
        dense: true,
        leading: Icon(_iconForKind(item.kind), size: 20, color: scheme.primary),
        title: Text(
          item.title,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
        subtitle: Text(
          '${project?.name ?? ''} ${device?.name ?? ''} · ${item.summary}'.trim(),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
        ),
        trailing: Text(
          formatDisplayTimestamp(item.timestamp),
          style: Theme.of(context).textTheme.labelSmall?.copyWith(
                color: scheme.onSurfaceVariant,
              ),
        ),
      ),
    );
  }
}
