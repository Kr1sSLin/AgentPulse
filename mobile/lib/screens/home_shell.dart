import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/screens/archive_tab.dart';
import 'package:agentpulse_mobile/screens/overview_tab.dart';
import 'package:agentpulse_mobile/screens/tasks_tab.dart';
import 'package:agentpulse_mobile/screens/timeline_tab.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';
import 'package:agentpulse_mobile/widgets/notifications_sheet.dart';
import 'package:agentpulse_mobile/widgets/quick_capture_fab.dart';

class HomeShell extends StatefulWidget {
  const HomeShell({
    super.key,
    required this.controller,
  });

  final AppController controller;

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  static const List<String> _tabTitles = <String>[
    '总览 & 动态',
    '时间线 & 里程碑',
    '任务进度',
    '对话档案',
  ];

  int _selectedIndex = 0;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;

    return AnimatedBuilder(
      animation: widget.controller,
      builder: (context, _) {
        final ctrl = widget.controller;
        final unread = ctrl.unreadNotificationCount;
        final showBanner = ctrl.isOffline || ctrl.pendingOfflineCount > 0;

        return Scaffold(
          appBar: AppBar(
            title: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  _tabTitles[_selectedIndex],
                  style: Theme.of(context).textTheme.titleMedium?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
                Text(
                  ctrl.isOffline
                      ? '离线缓存模式 · 上次同步 ${formatDisplayTimestamp(ctrl.lastSyncAt)}'
                      : '已连接 · 同步于 ${formatDisplayTimestamp(ctrl.lastSyncAt)}',
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                        color: ctrl.isOffline ? scheme.error : scheme.onSurfaceVariant,
                      ),
                ),
              ],
            ),
            actions: [
              IconButton(
                tooltip: '通知中心',
                onPressed: () => showNotificationsSheet(context, controller: ctrl),
                icon: Badge.count(
                  count: unread,
                  isLabelVisible: unread > 0,
                  child: const Icon(Icons.notifications_outlined),
                ),
              ),
              IconButton(
                tooltip: '立即同步',
                onPressed: ctrl.isSyncing ? null : ctrl.refreshAll,
                icon: ctrl.isSyncing
                    ? const SizedBox(
                        width: 18,
                        height: 18,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.sync),
              ),
              PopupMenuButton<String>(
                onSelected: (action) async {
                  if (action == 'poll_notifications') {
                    final result = await ctrl.pollNotificationsNow();
                    if (!context.mounted) return;
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(
                        content: Text(
                          '后台通知轮询完成：新增 ${result.newEventsCount} 条，补发离线任务 ${result.flushedOfflineTasks} 条',
                        ),
                      ),
                    );
                  } else if (action == 'sign_out') {
                    await ctrl.signOut();
                  }
                },
                itemBuilder: (context) => [
                  PopupMenuItem<String>(
                    enabled: false,
                    child: Text(
                      '${ctrl.username} · ${ctrl.serverUrl}',
                      style: Theme.of(context).textTheme.labelSmall,
                    ),
                  ),
                  const PopupMenuDivider(),
                  const PopupMenuItem<String>(
                    value: 'poll_notifications',
                    child: ListTile(
                      dense: true,
                      contentPadding: EdgeInsets.zero,
                      leading: Icon(Icons.notifications_active_outlined, size: 18),
                      title: Text('立即拉取增量通知'),
                    ),
                  ),
                  const PopupMenuItem<String>(
                    value: 'sign_out',
                    child: ListTile(
                      dense: true,
                      contentPadding: EdgeInsets.zero,
                      leading: Icon(Icons.logout, size: 18),
                      title: Text('退出登录'),
                    ),
                  ),
                ],
              ),
            ],
          ),
          body: Column(
            children: [
              if (showBanner)
                Material(
                  color: ctrl.isOffline
                      ? scheme.errorContainer
                      : const Color(0xFFFEF3C7),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
                    child: Row(
                      children: [
                        Icon(
                          ctrl.isOffline ? Icons.cloud_off : Icons.cloud_upload_outlined,
                          size: 18,
                          color: ctrl.isOffline
                              ? scheme.onErrorContainer
                              : const Color(0xFF92400E),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            ctrl.isOffline
                                ? '离线秒开缓存中${ctrl.pendingOfflineCount > 0 ? ' · ${ctrl.pendingOfflineCount} 条待补发待办' : ''}'
                                : '有 ${ctrl.pendingOfflineCount} 条离线新建待办等待同步',
                            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                                  color: ctrl.isOffline
                                      ? scheme.onErrorContainer
                                      : const Color(0xFF92400E),
                                ),
                          ),
                        ),
                        TextButton(
                          onPressed: ctrl.isSyncing ? null : ctrl.refreshAll,
                          child: const Text('重试同步'),
                        ),
                      ],
                    ),
                  ),
                ),
              Expanded(
                child: IndexedStack(
                  index: _selectedIndex,
                  children: [
                    OverviewTab(controller: ctrl),
                    TimelineTab(controller: ctrl),
                    TasksTab(
                      tasks: ctrl.tasks,
                      projects: ctrl.availableProjects,
                      offlineTasks: ctrl.offlineTasks,
                      onRefresh: ctrl.refreshAll,
                      onSyncOfflineQueue: ctrl.flushOfflineQueue,
                      onSaveTaskChanges: ctrl.updateTaskStatusAndProgress,
                    ),
                    ArchiveTab(controller: ctrl),
                  ],
                ),
              ),
            ],
          ),
          floatingActionButton: QuickCaptureFab(
            projects: ctrl.availableProjects,
            isOffline: ctrl.isOffline,
            onSubmit: ctrl.createQuickTask,
          ),
          bottomNavigationBar: NavigationBar(
            selectedIndex: _selectedIndex,
            onDestinationSelected: (index) {
              setState(() {
                _selectedIndex = index;
              });
            },
            destinations: const [
              NavigationDestination(
                icon: Icon(Icons.dashboard_outlined),
                selectedIcon: Icon(Icons.dashboard),
                label: '总览',
              ),
              NavigationDestination(
                icon: Icon(Icons.timeline_outlined),
                selectedIcon: Icon(Icons.timeline),
                label: '时间线',
              ),
              NavigationDestination(
                icon: Icon(Icons.checklist_outlined),
                selectedIcon: Icon(Icons.checklist),
                label: '任务',
              ),
              NavigationDestination(
                icon: Icon(Icons.forum_outlined),
                selectedIcon: Icon(Icons.forum),
                label: '档案',
              ),
            ],
          ),
        );
      },
    );
  }
}
