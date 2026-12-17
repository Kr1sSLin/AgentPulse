import 'package:workmanager/workmanager.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/services/api_client.dart';
import 'package:agentpulse_mobile/services/auth_storage.dart';
import 'package:agentpulse_mobile/services/local_cache.dart';
import 'package:agentpulse_mobile/services/notification_service.dart';

const String kBackgroundNotificationTaskUniqueName = 'agentpulse.notifications.periodic';
const String kBackgroundNotificationTaskName = 'agentpulse_poll_notifications';
const String kBackgroundOneOffSyncUniqueName = 'agentpulse.notifications.once';

class BackgroundPollResult {
  const BackgroundPollResult({
    required this.newEventsCount,
    required this.flushedOfflineTasks,
    required this.latestNotificationId,
    required this.unreadCount,
  });

  final int newEventsCount;
  final int flushedOfflineTasks;
  final String latestNotificationId;
  final int unreadCount;
}

@pragma('vm:entry-point')
void callbackDispatcher() {
  Workmanager().executeTask((task, inputData) async {
    try {
      await pollNotificationsAndSync();
      return true;
    } catch (_) {
      return false;
    }
  });
}

Future<BackgroundPollResult> pollNotificationsAndSync({
  AuthStorage? authStorage,
  LocalCacheStore? cache,
  AgentPulseApiClient? apiClient,
  LocalNotificationDispatcher? notificationService,
  bool emitLocalNotifications = true,
}) async {
  final storage = authStorage ?? SharedPrefsAuthStorage();
  final localCache = cache ?? SqliteLocalCache();
  final notifier = notificationService ?? NotificationService();

  final creds = await storage.loadCredentials();
  if (creds == null || !creds.isAuthenticated) {
    return const BackgroundPollResult(
      newEventsCount: 0,
      flushedOfflineTasks: 0,
      latestNotificationId: '',
      unreadCount: 0,
    );
  }

  final ownsClient = apiClient == null;
  final client = apiClient ??
      AgentPulseApiClient(
        baseUrl: creds.serverUrl,
        accessToken: creds.accessToken,
        refreshToken: creds.refreshToken,
        onTokensUpdated: (tokens) async {
          await storage.saveCredentials(
            creds.copyWith(
              accessToken: tokens.accessToken,
              refreshToken: tokens.refreshToken,
              expiresAt: tokens.expiresAt,
              username: tokens.user.username,
            ),
          );
        },
      );

  try {
    if (emitLocalNotifications) {
      await notifier.initialize();
    }

    // 1. Flush any queued offline quick-capture tasks while connected.
    var flushedCount = 0;
    final queuedTasks = await localCache.listOfflineTasks();
    for (final queued in queuedTasks) {
      try {
        await client.createTask(
          projectId: queued.projectId,
          title: queued.title,
          priority: queued.priority,
          description: queued.description,
          note: 'Offline quick capture synced from Android',
        );
        await localCache.removeOfflineTask(queued.localId);
        flushedCount++;
      } catch (e) {
        await localCache.recordOfflineTaskFailure(queued.localId, e.toString());
        if (e is ApiException && e.isNetworkError) {
          break;
        }
      }
    }

    // 2. Incrementally poll unread notifications since last ULID watermark.
    final lastId = await localCache.getLastNotificationId();
    final resp = await client.listNotifications(
      sinceId: lastId.isEmpty ? null : lastId,
      unreadOnly: true,
      limit: 50,
    );

    final sorted = List<NotificationEvent>.from(resp.notifications)
      ..sort((a, b) => a.id.compareTo(b.id));

    var maxSeenId = lastId;
    var notifiedCount = 0;
    for (final ev in sorted) {
      if (lastId.isNotEmpty && ev.id.compareTo(lastId) <= 0) {
        continue;
      }
      if (emitLocalNotifications) {
        await notifier.showEventNotification(ev);
      }
      notifiedCount++;
      if (maxSeenId.isEmpty || ev.id.compareTo(maxSeenId) > 0) {
        maxSeenId = ev.id;
      }
    }

    if (maxSeenId.isNotEmpty && maxSeenId != lastId) {
      await localCache.setLastNotificationId(maxSeenId);
    }

    if (resp.notifications.isNotEmpty) {
      final existing = await localCache.loadNotifications();
      final mergedById = <String, NotificationEvent>{
        for (final item in existing) item.id: item,
        for (final item in resp.notifications) item.id: item,
      };
      final mergedList = mergedById.values.toList()
        ..sort((a, b) => b.id.compareTo(a.id));
      await localCache.saveNotifications(mergedList.take(100).toList());
    }

    return BackgroundPollResult(
      newEventsCount: notifiedCount,
      flushedOfflineTasks: flushedCount,
      latestNotificationId: maxSeenId,
      unreadCount: resp.unreadCount,
    );
  } finally {
    if (ownsClient) {
      client.dispose();
    }
  }
}

class BackgroundSyncService {
  bool _initialized = false;

  Future<void> initialize() async {
    if (_initialized) return;
    await Workmanager().initialize(
      callbackDispatcher,
      isInDebugMode: false,
    );
    _initialized = true;
  }

  Future<void> schedulePeriodicPolling({int intervalMinutes = 15}) async {
    if (!_initialized) {
      await initialize();
    }
    final safeMinutes = intervalMinutes < 15 ? 15 : intervalMinutes;
    await Workmanager().registerPeriodicTask(
      kBackgroundNotificationTaskUniqueName,
      kBackgroundNotificationTaskName,
      frequency: Duration(minutes: safeMinutes),
      existingWorkPolicy: ExistingWorkPolicy.keep,
      constraints: Constraints(
        networkType: NetworkType.connected,
      ),
    );
  }

  Future<void> triggerImmediateBackgroundCheck() async {
    if (!_initialized) {
      await initialize();
    }
    await Workmanager().registerOneOffTask(
      kBackgroundOneOffSyncUniqueName,
      kBackgroundNotificationTaskName,
      constraints: Constraints(
        networkType: NetworkType.connected,
      ),
    );
  }

  Future<void> cancelAll() async {
    await Workmanager().cancelAll();
  }
}
