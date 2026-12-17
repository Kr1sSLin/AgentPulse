import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

Future<void> showNotificationsSheet(
  BuildContext context, {
  required AppController controller,
}) {
  return showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    showDragHandle: true,
    builder: (_) => _NotificationsSheet(controller: controller),
  );
}

class _NotificationsSheet extends StatefulWidget {
  const _NotificationsSheet({required this.controller});

  final AppController controller;

  @override
  State<_NotificationsSheet> createState() => _NotificationsSheetState();
}

class _NotificationsSheetState extends State<_NotificationsSheet> {
  bool _polling = false;
  bool _marking = false;

  Future<void> _handlePollNow() async {
    setState(() => _polling = true);
    try {
      final result = await widget.controller.pollNotificationsNow();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            result.newEventsCount > 0
                ? '拉取到 ${result.newEventsCount} 条新通知事件'
                : '已是最新通知，暂无新增事件',
          ),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('拉取通知失败: $e')),
      );
    } finally {
      if (mounted) {
        setState(() => _polling = false);
      }
    }
  }

  Future<void> _handleMarkAllRead() async {
    setState(() => _marking = true);
    try {
      await widget.controller.markNotificationsRead(markAll: true);
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('标记已读失败: $e')),
      );
    } finally {
      if (mounted) {
        setState(() => _marking = false);
      }
    }
  }

  Color _severityColor(String severity, ColorScheme scheme) {
    switch (severity) {
      case 'critical':
        return scheme.error;
      case 'warning':
        return const Color(0xFFD97706);
      default:
        return scheme.primary;
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;

    return AnimatedBuilder(
      animation: widget.controller,
      builder: (context, _) {
        final List<NotificationEvent> items = widget.controller.notifications;
        final unreadCount = widget.controller.unreadNotificationCount;

        return DraggableScrollableSheet(
          expand: false,
          initialChildSize: 0.7,
          maxChildSize: 0.92,
          minChildSize: 0.4,
          builder: (context, scrollController) {
            return Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      const Icon(Icons.notifications_outlined),
                      const SizedBox(width: 8),
                      Text(
                        '通知中心 ($unreadCount 未读)',
                        style: Theme.of(context).textTheme.titleMedium?.copyWith(
                              fontWeight: FontWeight.w700,
                            ),
                      ),
                      const Spacer(),
                      IconButton(
                        tooltip: '手动拉取增量通知',
                        onPressed: _polling ? null : _handlePollNow,
                        icon: _polling
                            ? const SizedBox(
                                width: 18,
                                height: 18,
                                child: CircularProgressIndicator(strokeWidth: 2),
                              )
                            : const Icon(Icons.sync),
                      ),
                      TextButton(
                        onPressed: (_marking || unreadCount == 0) ? null : _handleMarkAllRead,
                        child: const Text('全部已读'),
                      ),
                    ],
                  ),
                  const Divider(height: 16),
                  Expanded(
                    child: items.isEmpty
                        ? Center(
                            child: Column(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Icon(
                                  Icons.notifications_none,
                                  size: 44,
                                  color: scheme.outline,
                                ),
                                const SizedBox(height: 8),
                                Text(
                                  '暂无通知事件',
                                  style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                                        color: scheme.onSurfaceVariant,
                                      ),
                                ),
                              ],
                            ),
                          )
                        : ListView.separated(
                            controller: scrollController,
                            itemCount: items.length,
                            separatorBuilder: (_, __) => const SizedBox(height: 8),
                            itemBuilder: (context, index) {
                              final ev = items[index];
                              final accent = _severityColor(ev.severity, scheme);
                              return Card(
                                color: ev.isRead
                                    ? null
                                    : scheme.primaryContainer.withOpacity(0.18),
                                child: Padding(
                                  padding: const EdgeInsets.all(12),
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Row(
                                        children: [
                                          Container(
                                            width: 8,
                                            height: 8,
                                            decoration: BoxDecoration(
                                              color: ev.isRead ? scheme.outlineVariant : accent,
                                              shape: BoxShape.circle,
                                            ),
                                          ),
                                          const SizedBox(width: 8),
                                          Expanded(
                                            child: Text(
                                              ev.title,
                                              style: Theme.of(context)
                                                  .textTheme
                                                  .titleSmall
                                                  ?.copyWith(fontWeight: FontWeight.w600),
                                            ),
                                          ),
                                          Text(
                                            formatDisplayTimestamp(ev.createdAt),
                                            style: Theme.of(context)
                                                .textTheme
                                                .labelSmall
                                                ?.copyWith(color: scheme.onSurfaceVariant),
                                          ),
                                        ],
                                      ),
                                      if (ev.body.isNotEmpty) ...[
                                        const SizedBox(height: 6),
                                        Text(
                                          ev.body,
                                          style: Theme.of(context).textTheme.bodySmall,
                                        ),
                                      ],
                                    ],
                                  ),
                                ),
                              );
                            },
                          ),
                  ),
                ],
              ),
            );
          },
        );
      },
    );
  }
}
