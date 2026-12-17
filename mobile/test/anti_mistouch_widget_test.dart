import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/screens/tasks_tab.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';
import 'package:agentpulse_mobile/widgets/quick_capture_fab.dart';

void main() {
  const sampleProject = Project(
    id: 'proj_01',
    name: 'AgentPulse',
    description: 'Cross-device dev orchestrator',
    gitFingerprint: 'github.com/user/agentpulse',
    status: 'active',
    color: '#4F46E5',
    createdAt: '2026-12-01T00:00:00Z',
    updatedAt: '2026-12-17T00:00:00Z',
  );

  const sampleTasks = <Task>[
    Task(
      id: 'task_1',
      projectId: 'proj_01',
      milestoneId: 'ms_1',
      title: 'Audit Android manifest for no-FCM compliance',
      description: 'Ensure WorkManager polling works cleanly',
      status: 'in_progress',
      priority: 'p1',
      progressPct: 50,
      targetDeviceId: 'dev_01',
      startDate: '2026-12-15',
      dueDate: '2026-12-18',
      version: 2,
      createdAt: '2026-12-15T00:00:00Z',
      updatedAt: '2026-12-17T00:00:00Z',
    ),
    Task(
      id: 'task_2',
      projectId: 'proj_01',
      milestoneId: 'ms_1',
      title: 'Fix SQLite lock contention',
      description: 'Blocked waiting for trace',
      status: 'blocked',
      priority: 'p0',
      progressPct: 20,
      targetDeviceId: 'dev_01',
      startDate: '2026-12-14',
      dueDate: '2026-12-17',
      version: 1,
      createdAt: '2026-12-14T00:00:00Z',
      updatedAt: '2026-12-17T00:00:00Z',
    ),
  ];

  testWidgets('TasksTab enforces anti-mistouch read-only list without Checkbox/Switch/Dismissible',
      (WidgetTester tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: TasksTab(
            tasks: sampleTasks,
            projects: const <Project>[sampleProject],
            offlineTasks: const <OfflineQueuedTask>[],
            onRefresh: () async {},
            onSyncOfflineQueue: () async => 0,
            onSaveTaskChanges: ({
              required Task task,
              required String status,
              required int progressPct,
              String? note,
            }) async =>
                task,
          ),
        ),
      ),
    );

    expect(find.text('Audit Android manifest for no-FCM compliance'), findsOneWidget);
    expect(find.text('Fix SQLite lock contention'), findsOneWidget);

    // Strictly verify zero accidental-toggle or swipe-delete widgets in primary task list.
    expect(find.byType(Checkbox), findsNothing);
    expect(find.byType(CheckboxListTile), findsNothing);
    expect(find.byType(Switch), findsNothing);
    expect(find.byType(SwitchListTile), findsNothing);
    expect(find.byType(Dismissible), findsNothing);
  });

  testWidgets('TaskDetailSheet requires explicit confirmation before saving status transition',
      (WidgetTester tester) async {
    String? savedStatus;
    int? savedProgress;
    int? savedVersion;

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: TasksTab(
            tasks: sampleTasks,
            projects: const <Project>[sampleProject],
            offlineTasks: const <OfflineQueuedTask>[],
            onRefresh: () async {},
            onSyncOfflineQueue: () async => 0,
            onSaveTaskChanges: ({
              required Task task,
              required String status,
              required int progressPct,
              String? note,
            }) async {
              savedStatus = status;
              savedProgress = progressPct;
              savedVersion = task.version;
              return task.copyWith(
                status: status,
                progressPct: progressPct,
                version: task.version + 1,
              );
            },
          ),
        ),
      ),
    );

    // Tap read-only card to open TaskDetailSheet.
    await tester.tap(find.byKey(const Key('task_card_task_1')));
    await tester.pumpAndSettle();

    // Select 'done' status inside detail sheet.
    await tester.tap(find.byKey(const Key('task_detail_status_done')));
    await tester.pumpAndSettle();

    // Tapping save opens confirmation dialog rather than mutating immediately.
    await tester.tap(find.byKey(const Key('task_detail_save_btn')));
    await tester.pumpAndSettle();
    expect(savedStatus, isNull);
    expect(find.text('确认保存任务状态变更'), findsOneWidget);

    // Confirm mutation in AlertDialog.
    await tester.tap(find.byKey(const Key('task_detail_confirm_dialog_btn')));
    await tester.pumpAndSettle();

    expect(savedStatus, 'done');
    expect(savedProgress, 100);
    expect(savedVersion, 2);
  });

  testWidgets('QuickCaptureFab captures priority and title with offline queue feedback',
      (WidgetTester tester) async {
    String? capturedProjectId;
    String? capturedTitle;
    String? capturedPriority;

    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.light(),
        home: Scaffold(
          body: const SizedBox.shrink(),
          floatingActionButton: QuickCaptureFab(
            projects: const <Project>[sampleProject],
            isOffline: true,
            onSubmit: ({
              required String projectId,
              required String title,
              required String priority,
              String description = '',
            }) async {
              capturedProjectId = projectId;
              capturedTitle = title;
              capturedPriority = priority;
              return QuickCaptureOutcome(
                queuedOffline: true,
                queuedTask: OfflineQueuedTask(
                  localId: 'local_99',
                  projectId: projectId,
                  title: title,
                  priority: priority,
                  description: description,
                  createdAt: '2026-12-17T05:00:00Z',
                ),
              );
            },
          ),
        ),
      ),
    );

    await tester.tap(find.byKey(const Key('quick_capture_fab')));
    await tester.pumpAndSettle();

    await tester.enterText(
      find.byKey(const Key('quick_capture_title_input')),
      'Add unit test for timeline urgency badge',
    );
    await tester.tap(find.byKey(const Key('quick_capture_priority_p1')));
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const Key('quick_capture_save_btn')));
    await tester.pumpAndSettle();

    expect(capturedProjectId, 'proj_01');
    expect(capturedTitle, 'Add unit test for timeline urgency badge');
    expect(capturedPriority, 'p1');
    expect(find.textContaining('已离线暂存'), findsOneWidget);
  });
}
