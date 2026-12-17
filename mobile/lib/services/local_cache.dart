import 'dart:convert';

import 'package:path/path.dart' as p;
import 'package:sqflite/sqflite.dart';

import 'package:agentpulse_mobile/models/models.dart';

abstract class LocalCacheStore {
  Future<void> saveOverview(DashboardOverviewResponse overview);
  Future<DashboardOverviewResponse?> loadOverview();

  Future<void> saveTimeline(TimelineResponse timeline);
  Future<TimelineResponse?> loadTimeline();

  Future<void> saveTasks(List<Task> tasks);
  Future<List<Task>> loadTasks();

  Future<void> saveSessions(List<AgentSession> sessions);
  Future<List<AgentSession>> loadSessions();

  Future<void> saveSessionMessages(String sessionId, List<SessionMessage> messages);
  Future<List<SessionMessage>> loadSessionMessages(String sessionId);

  Future<void> saveNotifications(List<NotificationEvent> notifications);
  Future<List<NotificationEvent>> loadNotifications();

  Future<String> getLastNotificationId();
  Future<void> setLastNotificationId(String notificationId);

  Future<String?> getLastSyncAt();
  Future<void> setLastSyncAt(String isoTimestamp);

  Future<void> enqueueOfflineTask(OfflineQueuedTask task);
  Future<List<OfflineQueuedTask>> listOfflineTasks();
  Future<void> removeOfflineTask(String localId);
  Future<void> recordOfflineTaskFailure(String localId, String errorMessage);

  Future<void> clearAll();
}

class SqliteLocalCache implements LocalCacheStore {
  SqliteLocalCache({this.dbName = 'agentpulse_mobile_cache.db'});

  final String dbName;
  Database? _db;

  static const _kOverview = 'overview';
  static const _kTimeline = 'timeline';
  static const _kTasks = 'tasks';
  static const _kSessions = 'sessions';
  static const _kNotifications = 'notifications';
  static const _kLastNotificationId = 'last_notification_id';
  static const _kLastSyncAt = 'last_sync_at';

  Future<Database> _open() async {
    if (_db != null) return _db!;
    final databasesPath = await getDatabasesPath();
    final dbPath = p.join(databasesPath, dbName);
    _db = await openDatabase(
      dbPath,
      version: 1,
      onCreate: (db, version) async {
        await db.execute('''
          CREATE TABLE kv_cache (
            cache_key TEXT PRIMARY KEY,
            payload_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          )
        ''');
        await db.execute('''
          CREATE TABLE sync_meta (
            meta_key TEXT PRIMARY KEY,
            meta_value TEXT NOT NULL
          )
        ''');
        await db.execute('''
          CREATE TABLE offline_task_queue (
            local_id TEXT PRIMARY KEY,
            project_id TEXT NOT NULL,
            title TEXT NOT NULL,
            priority TEXT NOT NULL,
            description TEXT NOT NULL,
            created_at TEXT NOT NULL,
            retry_count INTEGER NOT NULL DEFAULT 0,
            last_error TEXT NOT NULL DEFAULT ''
          )
        ''');
      },
    );
    return _db!;
  }

  Future<void> _putJson(String key, Object value) async {
    final db = await _open();
    await db.insert(
      'kv_cache',
      {
        'cache_key': key,
        'payload_json': jsonEncode(value),
        'updated_at': DateTime.now().toUtc().toIso8601String(),
      },
      conflictAlgorithm: ConflictAlgorithm.replace,
    );
  }

  Future<dynamic> _getJson(String key) async {
    final db = await _open();
    final rows = await db.query(
      'kv_cache',
      columns: ['payload_json'],
      where: 'cache_key = ?',
      whereArgs: [key],
      limit: 1,
    );
    if (rows.isEmpty) return null;
    final raw = rows.first['payload_json']?.toString();
    if (raw == null || raw.isEmpty) return null;
    return jsonDecode(raw);
  }

  @override
  Future<void> saveOverview(DashboardOverviewResponse overview) =>
      _putJson(_kOverview, overview.toJson());

  @override
  Future<DashboardOverviewResponse?> loadOverview() async {
    final decoded = await _getJson(_kOverview);
    if (decoded is Map<dynamic, dynamic>) {
      return DashboardOverviewResponse.fromJson(Map<String, dynamic>.from(decoded));
    }
    return null;
  }

  @override
  Future<void> saveTimeline(TimelineResponse timeline) =>
      _putJson(_kTimeline, timeline.toJson());

  @override
  Future<TimelineResponse?> loadTimeline() async {
    final decoded = await _getJson(_kTimeline);
    if (decoded is Map<dynamic, dynamic>) {
      return TimelineResponse.fromJson(Map<String, dynamic>.from(decoded));
    }
    return null;
  }

  @override
  Future<void> saveTasks(List<Task> tasks) =>
      _putJson(_kTasks, tasks.map((t) => t.toJson()).toList());

  @override
  Future<List<Task>> loadTasks() async {
    final decoded = await _getJson(_kTasks);
    if (decoded is List<dynamic>) {
      return decoded
          .whereType<Map<dynamic, dynamic>>()
          .map((e) => Task.fromJson(Map<String, dynamic>.from(e)))
          .toList();
    }
    return const <Task>[];
  }

  @override
  Future<void> saveSessions(List<AgentSession> sessions) =>
      _putJson(_kSessions, sessions.map((s) => s.toJson()).toList());

  @override
  Future<List<AgentSession>> loadSessions() async {
    final decoded = await _getJson(_kSessions);
    if (decoded is List<dynamic>) {
      return decoded
          .whereType<Map<dynamic, dynamic>>()
          .map((e) => AgentSession.fromJson(Map<String, dynamic>.from(e)))
          .toList();
    }
    return const <AgentSession>[];
  }

  @override
  Future<void> saveSessionMessages(String sessionId, List<SessionMessage> messages) =>
      _putJson('session_messages_$sessionId', messages.map((m) => m.toJson()).toList());

  @override
  Future<List<SessionMessage>> loadSessionMessages(String sessionId) async {
    final decoded = await _getJson('session_messages_$sessionId');
    if (decoded is List<dynamic>) {
      return decoded
          .whereType<Map<dynamic, dynamic>>()
          .map((e) => SessionMessage.fromJson(Map<String, dynamic>.from(e)))
          .toList();
    }
    return const <SessionMessage>[];
  }

  @override
  Future<void> saveNotifications(List<NotificationEvent> notifications) =>
      _putJson(_kNotifications, notifications.map((n) => n.toJson()).toList());

  @override
  Future<List<NotificationEvent>> loadNotifications() async {
    final decoded = await _getJson(_kNotifications);
    if (decoded is List<dynamic>) {
      return decoded
          .whereType<Map<dynamic, dynamic>>()
          .map((e) => NotificationEvent.fromJson(Map<String, dynamic>.from(e)))
          .toList();
    }
    return const <NotificationEvent>[];
  }

  Future<String?> _getMeta(String key) async {
    final db = await _open();
    final rows = await db.query(
      'sync_meta',
      columns: ['meta_value'],
      where: 'meta_key = ?',
      whereArgs: [key],
      limit: 1,
    );
    if (rows.isEmpty) return null;
    return rows.first['meta_value']?.toString();
  }

  Future<void> _setMeta(String key, String value) async {
    final db = await _open();
    await db.insert(
      'sync_meta',
      {'meta_key': key, 'meta_value': value},
      conflictAlgorithm: ConflictAlgorithm.replace,
    );
  }

  @override
  Future<String> getLastNotificationId() async {
    return (await _getMeta(_kLastNotificationId)) ?? '';
  }

  @override
  Future<void> setLastNotificationId(String notificationId) async {
    final trimmed = notificationId.trim();
    if (trimmed.isEmpty) return;
    final current = await getLastNotificationId();
    // ULIDs are lexicographically monotonic; never move the watermark backwards.
    if (current.isEmpty || trimmed.compareTo(current) > 0) {
      await _setMeta(_kLastNotificationId, trimmed);
    }
  }

  @override
  Future<String?> getLastSyncAt() => _getMeta(_kLastSyncAt);

  @override
  Future<void> setLastSyncAt(String isoTimestamp) =>
      _setMeta(_kLastSyncAt, isoTimestamp);

  @override
  Future<void> enqueueOfflineTask(OfflineQueuedTask task) async {
    final db = await _open();
    await db.insert(
      'offline_task_queue',
      task.toMap(),
      conflictAlgorithm: ConflictAlgorithm.replace,
    );
  }

  @override
  Future<List<OfflineQueuedTask>> listOfflineTasks() async {
    final db = await _open();
    final rows = await db.query(
      'offline_task_queue',
      orderBy: 'created_at ASC',
    );
    return rows.map((r) => OfflineQueuedTask.fromMap(Map<String, dynamic>.from(r))).toList();
  }

  @override
  Future<void> removeOfflineTask(String localId) async {
    final db = await _open();
    await db.delete(
      'offline_task_queue',
      where: 'local_id = ?',
      whereArgs: [localId],
    );
  }

  @override
  Future<void> recordOfflineTaskFailure(String localId, String errorMessage) async {
    final db = await _open();
    await db.rawUpdate(
      'UPDATE offline_task_queue SET retry_count = retry_count + 1, last_error = ? WHERE local_id = ?',
      [errorMessage, localId],
    );
  }

  @override
  Future<void> clearAll() async {
    final db = await _open();
    await db.delete('kv_cache');
    await db.delete('sync_meta');
    await db.delete('offline_task_queue');
  }
}

class InMemoryLocalCache implements LocalCacheStore {
  DashboardOverviewResponse? _overview;
  TimelineResponse? _timeline;
  List<Task> _tasks = const <Task>[];
  List<AgentSession> _sessions = const <AgentSession>[];
  final Map<String, List<SessionMessage>> _sessionMessages = <String, List<SessionMessage>>{};
  List<NotificationEvent> _notifications = const <NotificationEvent>[];
  String _lastNotificationId = '';
  String? _lastSyncAt;
  final List<OfflineQueuedTask> _offlineQueue = <OfflineQueuedTask>[];

  @override
  Future<void> saveOverview(DashboardOverviewResponse overview) async {
    _overview = overview;
  }

  @override
  Future<DashboardOverviewResponse?> loadOverview() async => _overview;

  @override
  Future<void> saveTimeline(TimelineResponse timeline) async {
    _timeline = timeline;
  }

  @override
  Future<TimelineResponse?> loadTimeline() async => _timeline;

  @override
  Future<void> saveTasks(List<Task> tasks) async {
    _tasks = List<Task>.from(tasks);
  }

  @override
  Future<List<Task>> loadTasks() async => List<Task>.from(_tasks);

  @override
  Future<void> saveSessions(List<AgentSession> sessions) async {
    _sessions = List<AgentSession>.from(sessions);
  }

  @override
  Future<List<AgentSession>> loadSessions() async => List<AgentSession>.from(_sessions);

  @override
  Future<void> saveSessionMessages(String sessionId, List<SessionMessage> messages) async {
    _sessionMessages[sessionId] = List<SessionMessage>.from(messages);
  }

  @override
  Future<List<SessionMessage>> loadSessionMessages(String sessionId) async {
    return List<SessionMessage>.from(_sessionMessages[sessionId] ?? const <SessionMessage>[]);
  }

  @override
  Future<void> saveNotifications(List<NotificationEvent> notifications) async {
    _notifications = List<NotificationEvent>.from(notifications);
  }

  @override
  Future<List<NotificationEvent>> loadNotifications() async =>
      List<NotificationEvent>.from(_notifications);

  @override
  Future<String> getLastNotificationId() async => _lastNotificationId;

  @override
  Future<void> setLastNotificationId(String notificationId) async {
    final trimmed = notificationId.trim();
    if (trimmed.isEmpty) return;
    if (_lastNotificationId.isEmpty || trimmed.compareTo(_lastNotificationId) > 0) {
      _lastNotificationId = trimmed;
    }
  }

  @override
  Future<String?> getLastSyncAt() async => _lastSyncAt;

  @override
  Future<void> setLastSyncAt(String isoTimestamp) async {
    _lastSyncAt = isoTimestamp;
  }

  @override
  Future<void> enqueueOfflineTask(OfflineQueuedTask task) async {
    _offlineQueue.removeWhere((item) => item.localId == task.localId);
    _offlineQueue.add(task);
  }

  @override
  Future<List<OfflineQueuedTask>> listOfflineTasks() async =>
      List<OfflineQueuedTask>.from(_offlineQueue);

  @override
  Future<void> removeOfflineTask(String localId) async {
    _offlineQueue.removeWhere((item) => item.localId == localId);
  }

  @override
  Future<void> recordOfflineTaskFailure(String localId, String errorMessage) async {
    final idx = _offlineQueue.indexWhere((item) => item.localId == localId);
    if (idx >= 0) {
      final current = _offlineQueue[idx];
      _offlineQueue[idx] = current.copyWith(
        retryCount: current.retryCount + 1,
        lastError: errorMessage,
      );
    }
  }

  @override
  Future<void> clearAll() async {
    _overview = null;
    _timeline = null;
    _tasks = const <Task>[];
    _sessions = const <AgentSession>[];
    _sessionMessages.clear();
    _notifications = const <NotificationEvent>[];
    _lastNotificationId = '';
    _lastSyncAt = null;
    _offlineQueue.clear();
  }
}
