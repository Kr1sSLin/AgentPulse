import 'dart:async';

import 'package:flutter/foundation.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/services/api_client.dart';
import 'package:agentpulse_mobile/services/auth_storage.dart';
import 'package:agentpulse_mobile/services/background_sync.dart';
import 'package:agentpulse_mobile/services/local_cache.dart';
import 'package:agentpulse_mobile/services/notification_service.dart';

class QuickCaptureOutcome {
  const QuickCaptureOutcome({
    required this.queuedOffline,
    this.createdTask,
    this.queuedTask,
  });

  final bool queuedOffline;
  final Task? createdTask;
  final OfflineQueuedTask? queuedTask;
}

class AppController extends ChangeNotifier {
  AppController({
    AuthStorage? authStorage,
    LocalCacheStore? cache,
    LocalNotificationDispatcher? notificationService,
    BackgroundSyncService? backgroundSync,
    AgentPulseApiClient? apiClient,
  })  : _authStorage = authStorage ?? SharedPrefsAuthStorage(),
        _cache = cache ?? SqliteLocalCache(),
        _notificationService = notificationService ?? NotificationService(),
        _backgroundSync = backgroundSync ?? BackgroundSyncService(),
        _injectedClient = apiClient;

  final AuthStorage _authStorage;
  final LocalCacheStore _cache;
  final LocalNotificationDispatcher _notificationService;
  final BackgroundSyncService _backgroundSync;
  final AgentPulseApiClient? _injectedClient;

  AgentPulseApiClient? _client;
  AuthCredentials? _credentials;
  String _lastServerUrl = '';

  bool _initializing = true;
  bool _isSyncing = false;
  bool _isOffline = false;
  String? _lastSyncAt;
  String? _errorMessage;

  DashboardOverviewResponse? _overview;
  TimelineResponse? _timeline;
  List<Task> _tasks = const <Task>[];
  List<AgentSession> _sessions = const <AgentSession>[];
  List<NotificationEvent> _notifications = const <NotificationEvent>[];
  List<OfflineQueuedTask> _offlineTasks = const <OfflineQueuedTask>[];
  int _unreadNotificationCount = 0;

  bool get isInitializing => _initializing;
  bool get isAuthenticated => _credentials?.isAuthenticated ?? false;
  bool get isSyncing => _isSyncing;
  bool get isOffline => _isOffline;
  String? get lastSyncAt => _lastSyncAt;
  String? get errorMessage => _errorMessage;
  String get serverUrl => _credentials?.serverUrl ?? _lastServerUrl;
  String get username => _credentials?.username ?? 'admin';

  DashboardOverviewResponse? get overview => _overview;
  TimelineResponse? get timeline => _timeline;
  List<Task> get tasks => _tasks;
  List<AgentSession> get sessions => _sessions;
  List<NotificationEvent> get notifications => _notifications;
  List<OfflineQueuedTask> get offlineTasks => _offlineTasks;
  int get pendingOfflineCount => _offlineTasks.length;
  int get unreadNotificationCount => _unreadNotificationCount;

  List<Project> get availableProjects {
    final byId = <String, Project>{};
    if (_overview != null) {
      for (final card in _overview!.projects) {
        byId[card.project.id] = card.project;
      }
    }
    if (_timeline != null) {
      for (final tp in _timeline!.projects) {
        byId[tp.project.id] = tp.project;
      }
    }
    return byId.values.toList();
  }

  Map<String, Project> get projectMap => {
        for (final p in availableProjects) p.id: p,
      };

  Map<String, Device> get deviceMap => {
        for (final d in _overview?.devices ?? const <Device>[]) d.id: d,
      };

  AgentPulseApiClient _ensureClient(String baseUrl, {String? access, String? refresh}) {
    final injected = _injectedClient;
    if (injected != null) {
      injected.configure(
        baseUrl: baseUrl,
        accessToken: access,
        refreshToken: refresh,
      );
      _client = injected;
      return injected;
    }
    if (_client == null) {
      _client = AgentPulseApiClient(
        baseUrl: baseUrl,
        accessToken: access,
        refreshToken: refresh,
        onTokensUpdated: _persistRotatedTokens,
      );
    } else {
      _client!.configure(
        baseUrl: baseUrl,
        accessToken: access,
        refreshToken: refresh,
      );
    }
    return _client!;
  }

  Future<void> _persistRotatedTokens(AuthTokensResponse tokens) async {
    final current = _credentials;
    if (current == null) return;
    _credentials = current.copyWith(
      accessToken: tokens.accessToken,
      refreshToken: tokens.refreshToken,
      expiresAt: tokens.expiresAt,
      username: tokens.user.username,
    );
    await _authStorage.saveCredentials(_credentials!);
  }

  Future<void> initialize() async {
    _initializing = true;
    notifyListeners();

    _lastServerUrl = await _authStorage.loadLastServerUrl();
    _credentials = await _authStorage.loadCredentials();

    // Hydrate local SQLite cache immediately for instant offline-first startup.
    await _hydrateFromLocalCache();

    _initializing = false;
    notifyListeners();

    if (isAuthenticated) {
      _ensureClient(
        _credentials!.serverUrl,
        access: _credentials!.accessToken,
        refresh: _credentials!.refreshToken,
      );
      try {
        await _notificationService.initialize();
        final interval = await _authStorage.loadPollIntervalMinutes();
        await _backgroundSync.schedulePeriodicPolling(intervalMinutes: interval);
      } catch (_) {
        // Non-fatal in headless test or restricted environments.
      }
      // Refresh in background without blocking instant startup rendering.
      await refreshAll();
    }
  }

  Future<void> _hydrateFromLocalCache() async {
    _overview = await _cache.loadOverview();
    _timeline = await _cache.loadTimeline();
    _tasks = await _cache.loadTasks();
    _sessions = await _cache.loadSessions();
    _notifications = await _cache.loadNotifications();
    _offlineTasks = await _cache.listOfflineTasks();
    _lastSyncAt = await _cache.getLastSyncAt();
    _unreadNotificationCount = _overview?.summary.unreadNotifications ??
        _notifications.where((n) => !n.isRead).length;
  }

  Future<({HealthStatus health, bool initialized})> probeServer(String rawUrl) async {
    final normalized = AgentPulseApiClient.normalizeBaseUrl(rawUrl);
    final probeClient = _injectedClient ?? AgentPulseApiClient(baseUrl: normalized);
    if (_injectedClient != null) {
      probeClient.configure(baseUrl: normalized);
    }
    try {
      final health = await probeClient.checkHealth();
      final initialized = await probeClient.getAuthStatus();
      await _authStorage.saveLastServerUrl(normalized);
      _lastServerUrl = normalized;
      return (health: health, initialized: initialized);
    } finally {
      if (_injectedClient == null) {
        probeClient.dispose();
      }
    }
  }

  Future<void> signIn({
    required String serverUrl,
    required String username,
    required String password,
    bool isSetup = false,
  }) async {
    final normalized = AgentPulseApiClient.normalizeBaseUrl(serverUrl);
    final client = _ensureClient(normalized);
    final tokens = isSetup
        ? await client.setupAdmin(username: username, password: password)
        : await client.login(username: username, password: password);

    _credentials = AuthCredentials(
      serverUrl: normalized,
      accessToken: tokens.accessToken,
      refreshToken: tokens.refreshToken,
      expiresAt: tokens.expiresAt,
      username: tokens.user.username,
    );
    _lastServerUrl = normalized;
    await _authStorage.saveCredentials(_credentials!);
    _errorMessage = null;
    notifyListeners();

    try {
      await _notificationService.initialize();
      final interval = await _authStorage.loadPollIntervalMinutes();
      await _backgroundSync.schedulePeriodicPolling(intervalMinutes: interval);
    } catch (_) {
      // Non-fatal in test harness.
    }

    await refreshAll();
  }

  Future<void> signOut() async {
    await _client?.logout();
    await _authStorage.clearTokens();
    await _cache.clearAll();
    try {
      await _backgroundSync.cancelAll();
    } catch (_) {
      // Ignore in test environment.
    }
    _credentials = null;
    _overview = null;
    _timeline = null;
    _tasks = const <Task>[];
    _sessions = const <AgentSession>[];
    _notifications = const <NotificationEvent>[];
    _offlineTasks = const <OfflineQueuedTask>[];
    _unreadNotificationCount = 0;
    _isOffline = false;
    _lastSyncAt = null;
    _errorMessage = null;
    notifyListeners();
  }

  Future<void> refreshAll() async {
    final client = _client;
    if (client == null || !isAuthenticated) return;
    if (_isSyncing) return;

    _isSyncing = true;
    _errorMessage = null;
    notifyListeners();

    try {
      await flushOfflineQueue(refreshAfter: false);

      final overview = await client.getDashboardOverview();
      final timeline = await client.getTimeline(limit: 60);
      final tasks = await client.listTasks();
      final sessions = await client.listSessions(limit: 50);
      final notifResp = await client.listNotifications(limit: 50);

      _overview = overview;
      _timeline = timeline;
      _tasks = tasks;
      _sessions = sessions;
      _notifications = notifResp.notifications;
      _unreadNotificationCount = notifResp.unreadCount;
      _isOffline = false;

      final nowIso = DateTime.now().toUtc().toIso8601String();
      _lastSyncAt = nowIso;

      await _cache.saveOverview(overview);
      await _cache.saveTimeline(timeline);
      await _cache.saveTasks(tasks);
      await _cache.saveSessions(sessions);
      await _cache.saveNotifications(notifResp.notifications);
      await _cache.setLastSyncAt(nowIso);

      if (notifResp.notifications.isNotEmpty) {
        final maxId = notifResp.notifications
            .map((e) => e.id)
            .reduce((a, b) => a.compareTo(b) >= 0 ? a : b);
        await _cache.setLastNotificationId(maxId);
      }
    } on ApiException catch (e) {
      if (e.isNetworkError) {
        _isOffline = true;
        _errorMessage = '当前处于离线模式，正在展示本地缓存快照';
      } else if (e.isUnauthorized) {
        _errorMessage = '登录凭证已失效，请重新登录';
      } else {
        _errorMessage = e.message;
      }
    } catch (e) {
      _isOffline = true;
      _errorMessage = '同步失败，已保留本地缓存: $e';
    } finally {
      _offlineTasks = await _cache.listOfflineTasks();
      _isSyncing = false;
      notifyListeners();
    }
  }

  Future<int> flushOfflineQueue({bool refreshAfter = true}) async {
    final client = _client;
    if (client == null || !isAuthenticated) return 0;

    final pending = await _cache.listOfflineTasks();
    if (pending.isEmpty) return 0;

    var flushed = 0;
    for (final item in pending) {
      try {
        await client.createTask(
          projectId: item.projectId,
          title: item.title,
          priority: item.priority,
          description: item.description,
          note: 'Offline quick capture synced from Android',
        );
        await _cache.removeOfflineTask(item.localId);
        flushed++;
      } on ApiException catch (e) {
        await _cache.recordOfflineTaskFailure(item.localId, e.message);
        if (e.isNetworkError) {
          _isOffline = true;
          break;
        }
      } catch (e) {
        await _cache.recordOfflineTaskFailure(item.localId, e.toString());
        break;
      }
    }

    _offlineTasks = await _cache.listOfflineTasks();
    notifyListeners();

    if (flushed > 0 && refreshAfter) {
      await refreshAll();
    }
    return flushed;
  }

  Future<QuickCaptureOutcome> createQuickTask({
    required String projectId,
    required String title,
    required String priority,
    String description = '',
  }) async {
    final trimmedTitle = title.trim();
    if (trimmedTitle.isEmpty) {
      throw const ApiException(
        statusCode: 400,
        code: 'INVALID_ARGUMENT',
        message: '任务标题不能为空',
      );
    }
    final client = _client;
    if (client != null && isAuthenticated) {
      try {
        final created = await client.createTask(
          projectId: projectId,
          title: trimmedTitle,
          priority: priority,
          description: description,
          status: 'todo',
        );
        _tasks = <Task>[created, ..._tasks];
        await _cache.saveTasks(_tasks);
        _isOffline = false;
        notifyListeners();
        return QuickCaptureOutcome(
          queuedOffline: false,
          createdTask: created,
        );
      } on ApiException catch (e) {
        if (!e.isNetworkError) {
          rethrow;
        }
        _isOffline = true;
      } catch (_) {
        _isOffline = true;
      }
    }

    final queued = OfflineQueuedTask(
      localId: 'local_${DateTime.now().microsecondsSinceEpoch}',
      projectId: projectId,
      title: trimmedTitle,
      priority: priority,
      description: description.trim(),
      createdAt: DateTime.now().toUtc().toIso8601String(),
    );
    await _cache.enqueueOfflineTask(queued);
    _offlineTasks = await _cache.listOfflineTasks();
    notifyListeners();
    return QuickCaptureOutcome(
      queuedOffline: true,
      queuedTask: queued,
    );
  }

  Future<Task> updateTaskStatusAndProgress({
    required Task task,
    required String status,
    required int progressPct,
    String? note,
  }) async {
    final client = _client;
    if (client == null || !isAuthenticated) {
      throw const ApiException(
        statusCode: 401,
        code: 'UNAUTHORIZED',
        message: '请先登录自托管服务器',
      );
    }

    try {
      final updated = await client.updateTask(
        taskId: task.id,
        status: status,
        progressPct: progressPct,
        note: note,
        expectedVersion: task.version,
      );
      _tasks = _tasks.map((t) => t.id == updated.id ? updated : t).toList();
      await _cache.saveTasks(_tasks);
      _isOffline = false;
      notifyListeners();
      // Refresh overview/timeline counts asynchronously in background.
      unawaited(refreshAll());
      return updated;
    } on ApiException catch (e) {
      if (e.isVersionConflict) {
        await refreshAll();
      }
      rethrow;
    }
  }

  Future<SearchResponse> searchArchive({
    required String query,
    String? projectId,
    String? agentType,
  }) async {
    final client = _client;
    if (client == null || !isAuthenticated) {
      return SearchResponse(
        query: query,
        sessionHits: const <SessionSearchHit>[],
        handoffHits: const <HandoffSearchHit>[],
        kbHits: const <KBSearchHit>[],
      );
    }
    return client.search(
      query: query,
      projectId: projectId,
      agentType: agentType,
      limit: 30,
    );
  }

  Future<List<SessionMessage>> loadSessionMessages(String sessionId) async {
    final client = _client;
    if (client != null && isAuthenticated) {
      try {
        final remote = await client.listSessionMessages(sessionId, limit: 500);
        await _cache.saveSessionMessages(sessionId, remote);
        return remote;
      } on ApiException catch (e) {
        if (!e.isNetworkError) rethrow;
        _isOffline = true;
        notifyListeners();
      } catch (_) {
        _isOffline = true;
        notifyListeners();
      }
    }
    return _cache.loadSessionMessages(sessionId);
  }

  Future<BackgroundPollResult> pollNotificationsNow() async {
    final result = await pollNotificationsAndSync(
      authStorage: _authStorage,
      cache: _cache,
      apiClient: _client,
      notificationService: _notificationService,
      emitLocalNotifications: true,
    );
    _notifications = await _cache.loadNotifications();
    _offlineTasks = await _cache.listOfflineTasks();
    _unreadNotificationCount = result.unreadCount;
    notifyListeners();
    return result;
  }

  Future<void> markNotificationsRead({
    List<String>? ids,
    bool markAll = false,
  }) async {
    final client = _client;
    if (client == null || !isAuthenticated) return;
    await client.markNotificationsRead(ids: ids, markAll: markAll);
    final resp = await client.listNotifications(limit: 50);
    _notifications = resp.notifications;
    _unreadNotificationCount = resp.unreadCount;
    await _cache.saveNotifications(_notifications);
    notifyListeners();
  }

  @override
  void dispose() {
    if (_injectedClient == null) {
      _client?.dispose();
    }
    super.dispose();
  }
}
