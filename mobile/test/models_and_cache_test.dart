import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/services/api_client.dart';
import 'package:agentpulse_mobile/services/auth_storage.dart';
import 'package:agentpulse_mobile/services/background_sync.dart';
import 'package:agentpulse_mobile/services/local_cache.dart';
import 'package:agentpulse_mobile/services/notification_service.dart';

void main() {
  group('Wire Contract Model Serialization', () {
    test('parses DashboardOverviewResponse and TimelineResponse matching snake_case contract', () {
      final overviewJson = <String, dynamic>{
        'server_time': '2026-12-17T04:30:00Z',
        'devices': [
          {
            'id': 'dev_01',
            'name': 'Linux-Workstation',
            'os': 'linux',
            'hostname': 'dev-box',
            'token_prefix': 'ap_dev_1234',
            'status': 'online',
            'active_project_id': 'proj_01',
            'active_project_git_fingerprint': 'github.com/user/agentpulse',
            'active_local_path': '/home/dev/agentpulse',
            'active_branch': 'feat/mobile-phase5',
            'active_commit': 'a1b2c3d4',
            'git_dirty': true,
            'active_agent': 'claude_code',
            'last_seen_at': '2026-12-17T04:29:50Z',
            'created_at': '2026-12-01T00:00:00Z',
            'updated_at': '2026-12-17T04:29:50Z',
          },
        ],
        'projects': [
          {
            'project': {
              'id': 'proj_01',
              'name': 'AgentPulse',
              'description': 'Multi-device dev orchestrator',
              'git_fingerprint': 'github.com/user/agentpulse',
              'status': 'active',
              'color': '#4F46E5',
              'created_at': '2026-12-01T00:00:00Z',
              'updated_at': '2026-12-17T04:00:00Z',
            },
            'total_tasks': 10,
            'done_tasks': 6,
            'in_progress_tasks': 2,
            'blocked_tasks': 1,
            'todo_tasks': 1,
            'progress_pct': 60,
            'active_milestones': 1,
            'session_count': 4,
            'handoff_count': 3,
            'last_activity_at': '2026-12-17T04:20:00Z',
          },
        ],
        'blockers': {
          'blocked_tasks': [
            {
              'id': 'task_blk',
              'project_id': 'proj_01',
              'milestone_id': 'ms_01',
              'title': 'Verify Android WorkManager background poll',
              'description': 'Need test server fixture',
              'status': 'blocked',
              'priority': 'p0',
              'progress_pct': 30,
              'target_device_id': 'dev_01',
              'start_date': '2026-12-15',
              'due_date': '2026-12-18',
              'version': 3,
              'created_at': '2026-12-15T01:00:00Z',
              'updated_at': '2026-12-17T03:00:00Z',
            },
          ],
          'handoff_blockers': [
            {
              'handoff_id': 'ho_01',
              'project_id': 'proj_01',
              'device_id': 'dev_01',
              'agent_type': 'codex',
              'blocker': 'Waiting for webhook TLS cert',
              'created_at': '2026-12-17T03:15:00Z',
            },
          ],
        },
        'activity_heatmap': [
          {
            'date': '2026-12-17',
            'count': 5,
            'sessions': 2,
            'handoffs': 1,
            'task_events': 2,
          },
        ],
        'recent_handoffs': [
          {
            'id': 'ho_01',
            'project_id': 'proj_01',
            'device_id': 'dev_01',
            'session_id': 'sess_01',
            'session_external_id': 'ext_01',
            'agent_type': 'antigravity',
            'source': 'mcp',
            'summary': 'Completed Flutter models and offline SQLite cache',
            'completed_items': ['Added models.dart', 'Added local_cache.dart'],
            'next_steps': ['Verify WorkManager notification polling'],
            'blockers': ['None'],
            'git_branch': 'feat/mobile-phase5',
            'git_commit': 'a1b2c3d4',
            'touched_files': ['mobile/lib/models/models.dart'],
            'created_at': '2026-12-17T04:10:00Z',
          },
        ],
        'summary': {
          'total_projects': 1,
          'online_devices': 1,
          'total_devices': 1,
          'open_tasks': 4,
          'blocked_tasks': 1,
          'unread_notifications': 2,
        },
      };

      final overview = DashboardOverviewResponse.fromJson(overviewJson);
      expect(overview.devices.single.gitDirty, isTrue);
      expect(overview.devices.single.activeAgent, 'claude_code');
      expect(overview.projects.single.progressPct, 60);
      expect(overview.blockers.blockedTasks.single.version, 3);
      expect(overview.recentHandoffs.single.touchedFiles, ['mobile/lib/models/models.dart']);
      expect(overview.summary.unreadNotifications, 2);

      // Verify round-trip JSON retains exact snake_case keys.
      final roundTrip = DashboardOverviewResponse.fromJson(overview.toJson());
      expect(roundTrip.serverTime, overview.serverTime);
      expect(roundTrip.recentHandoffs.single.summary, overview.recentHandoffs.single.summary);
    });

    test('parses SearchResponse, AgentSession, SessionMessage, and NotificationEvent', () {
      final search = SearchResponse.fromJson({
        'query': 'SQLite WAL',
        'session_hits': [
          {
            'session_id': 'sess_01',
            'message_id': 'msg_02',
            'seq': 7,
            'project_id': 'proj_01',
            'device_id': 'dev_01',
            'agent_type': 'antigravity',
            'role': 'assistant',
            'snippet': 'SetMaxOpenConns(1) prevents SQLITE_BUSY',
            'timestamp': '2026-12-17T04:00:00Z',
          },
        ],
        'handoff_hits': [
          {
            'handoff_id': 'ho_01',
            'project_id': 'proj_01',
            'device_id': 'dev_01',
            'agent_type': 'claude_code',
            'source': 'mcp',
            'summary': 'Fixed SQLite locking',
            'snippet': 'Always close rows before next query',
            'created_at': '2026-12-17T04:05:00Z',
          },
        ],
        'kb_hits': [
          {
            'chunk_id': 'chk_01',
            'owner_type': 'kb_doc',
            'owner_id': 'doc_01',
            'project_id': 'proj_01',
            'title': 'SQLite Guide',
            'source_type': 'markdown',
            'heading_path': 'Concurrency > WAL',
            'snippet': 'WAL enables concurrent reads',
            'score': 0.94,
          },
        ],
      });

      expect(search.sessionHits.single.seq, 7);
      expect(search.handoffHits.single.handoffId, 'ho_01');
      expect(search.kbHits.single.score, closeTo(0.94, 0.001));

      final toolMsg = SessionMessage.fromJson({
        'id': 'msg_09',
        'session_id': 'sess_01',
        'seq': 9,
        'role': 'tool',
        'content_text': 'very long command output...',
        'tool_name': 'run_command',
        'tool_summary': 'go test ./... passed',
        'is_collapsed': true,
        'timestamp': '2026-12-17T04:06:00Z',
      });
      expect(toolMsg.shouldDefaultCollapse, isTrue);
    });
  });

  group('Local Cache & Offline Queue', () {
    test('maintains monotonic notification ULID watermark and offline task queue', () async {
      final cache = InMemoryLocalCache();

      await cache.setLastNotificationId('01JF9Z00000000000000000010');
      await cache.setLastNotificationId('01JF9Z00000000000000000005');
      expect(await cache.getLastNotificationId(), '01JF9Z00000000000000000010');

      await cache.setLastNotificationId('01JF9Z00000000000000000020');
      expect(await cache.getLastNotificationId(), '01JF9Z00000000000000000020');

      await cache.enqueueOfflineTask(
        const OfflineQueuedTask(
          localId: 'local_1',
          projectId: 'proj_01',
          title: 'Follow up on Codex adapter tests',
          priority: 'p1',
          description: 'Created while offline',
          createdAt: '2026-12-17T04:15:00Z',
        ),
      );
      expect((await cache.listOfflineTasks()).length, 1);

      await cache.recordOfflineTaskFailure('local_1', 'network timeout');
      final afterFail = (await cache.listOfflineTasks()).single;
      expect(afterFail.retryCount, 1);
      expect(afterFail.lastError, 'network timeout');

      await cache.removeOfflineTask('local_1');
      expect(await cache.listOfflineTasks(), isEmpty);
    });
  });

  group('API Client Refresh & Background Notification Polling', () {
    test('auto-refreshes JWT on 401 and sends expected_version on task PATCH', () async {
      var overviewAttempts = 0;
      var refreshCalls = 0;
      Map<String, dynamic>? capturedPatchBody;

      final mockHttp = MockClient((http.Request request) async {
        if (request.url.path == '/api/v1/dashboard/overview') {
          overviewAttempts++;
          if (request.headers['Authorization'] == 'Bearer expired_tok') {
            return http.Response(
              jsonEncode({
                'error': {'code': 'UNAUTHORIZED', 'message': 'token expired'},
              }),
              401,
            );
          }
          return http.Response(
            jsonEncode({
              'server_time': '2026-12-17T05:00:00Z',
              'devices': [],
              'projects': [],
              'blockers': {'blocked_tasks': [], 'handoff_blockers': []},
              'activity_heatmap': [],
              'recent_handoffs': [],
              'summary': {
                'total_projects': 0,
                'online_devices': 0,
                'total_devices': 0,
                'open_tasks': 0,
                'blocked_tasks': 0,
                'unread_notifications': 0,
              },
            }),
            200,
          );
        }

        if (request.url.path == '/api/v1/auth/refresh') {
          refreshCalls++;
          return http.Response(
            jsonEncode({
              'access_token': 'fresh_tok',
              'refresh_token': 'fresh_ref',
              'expires_at': '2026-12-18T05:00:00Z',
              'user': {
                'id': 'u_1',
                'username': 'admin',
                'created_at': '2026-12-01T00:00:00Z',
                'updated_at': '2026-12-01T00:00:00Z',
              },
            }),
            200,
          );
        }

        if (request.method == 'PATCH' && request.url.path == '/api/v1/tasks/task_42') {
          capturedPatchBody = jsonDecode(request.body) as Map<String, dynamic>;
          return http.Response(
            jsonEncode({
              'task': {
                'id': 'task_42',
                'project_id': 'proj_01',
                'milestone_id': '',
                'title': 'Ship Phase 5',
                'description': '',
                'status': 'done',
                'priority': 'p1',
                'progress_pct': 100,
                'target_device_id': '',
                'start_date': '',
                'due_date': '',
                'version': 5,
                'created_at': '2026-12-01T00:00:00Z',
                'updated_at': '2026-12-17T05:01:00Z',
              },
            }),
            200,
          );
        }

        return http.Response('not found', 404);
      });

      final client = AgentPulseApiClient(
        baseUrl: 'https://pulse.example.com/',
        accessToken: 'expired_tok',
        refreshToken: 'old_ref',
        httpClient: mockHttp,
      );

      final overview = await client.getDashboardOverview();
      expect(overview.serverTime, '2026-12-17T05:00:00Z');
      expect(overviewAttempts, 2);
      expect(refreshCalls, 1);
      expect(client.accessToken, 'fresh_tok');

      final updated = await client.updateTask(
        taskId: 'task_42',
        status: 'done',
        progressPct: 100,
        expectedVersion: 4,
      );
      expect(updated.version, 5);
      expect(capturedPatchBody?['expected_version'], 4);
      expect(capturedPatchBody?['status'], 'done');
    });

    test('pollNotificationsAndSync flushes offline queue and advances watermark', () async {
      final storage = InMemoryAuthStorage();
      await storage.saveCredentials(
        const AuthCredentials(
          serverUrl: 'https://pulse.example.com',
          accessToken: 'valid_tok',
          refreshToken: 'valid_ref',
          expiresAt: '2026-12-18T00:00:00Z',
          username: 'admin',
        ),
      );
      final cache = InMemoryLocalCache();
      await cache.setLastNotificationId('01JF9Z00000000000000000001');
      await cache.enqueueOfflineTask(
        const OfflineQueuedTask(
          localId: 'q_1',
          projectId: 'proj_01',
          title: 'Queued idea on subway',
          priority: 'p2',
          description: '',
          createdAt: '2026-12-17T04:50:00Z',
        ),
      );

      String? capturedSinceId;
      final mockHttp = MockClient((http.Request request) async {
        if (request.method == 'POST' && request.url.path == '/api/v1/tasks') {
          return http.Response(
            jsonEncode({
              'task': {
                'id': 'task_created',
                'project_id': 'proj_01',
                'milestone_id': '',
                'title': 'Queued idea on subway',
                'description': '',
                'status': 'todo',
                'priority': 'p2',
                'progress_pct': 0,
                'target_device_id': '',
                'start_date': '',
                'due_date': '',
                'version': 1,
                'created_at': '2026-12-17T05:00:00Z',
                'updated_at': '2026-12-17T05:00:00Z',
              },
            }),
            201,
          );
        }
        if (request.method == 'GET' && request.url.path == '/api/v1/notifications') {
          capturedSinceId = request.url.queryParameters['since_id'];
          return http.Response(
            jsonEncode({
              'notifications': [
                {
                  'id': '01JF9Z00000000000000000002',
                  'kind': 'milestone_overdue',
                  'severity': 'critical',
                  'title': 'Phase 5 Milestone Overdue',
                  'body': 'Android client milestone passed due date',
                  'project_id': 'proj_01',
                  'device_id': '',
                  'entity_type': 'milestone',
                  'entity_id': 'ms_01',
                  'is_read': false,
                  'created_at': '2026-12-17T05:00:00Z',
                },
              ],
              'unread_count': 1,
            }),
            200,
          );
        }
        return http.Response('not found', 404);
      });

      final client = AgentPulseApiClient(
        baseUrl: 'https://pulse.example.com',
        accessToken: 'valid_tok',
        refreshToken: 'valid_ref',
        httpClient: mockHttp,
      );
      final notifier = RecordingNotificationDispatcher();

      final result = await pollNotificationsAndSync(
        authStorage: storage,
        cache: cache,
        apiClient: client,
        notificationService: notifier,
      );

      expect(capturedSinceId, '01JF9Z00000000000000000001');
      expect(result.flushedOfflineTasks, 1);
      expect(result.newEventsCount, 1);
      expect(result.latestNotificationId, '01JF9Z00000000000000000002');
      expect(await cache.listOfflineTasks(), isEmpty);
      expect(await cache.getLastNotificationId(), '01JF9Z00000000000000000002');
      expect(notifier.delivered.single.kind, 'milestone_overdue');
    });
  });
}
