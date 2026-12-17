import 'package:flutter_local_notifications/flutter_local_notifications.dart';

import 'package:agentpulse_mobile/models/models.dart';

abstract class LocalNotificationDispatcher {
  Future<void> initialize();
  Future<void> showEventNotification(NotificationEvent event);
}

class NotificationService implements LocalNotificationDispatcher {
  NotificationService({FlutterLocalNotificationsPlugin? plugin})
      : _plugin = plugin ?? FlutterLocalNotificationsPlugin();

  static const String channelId = 'agentpulse_alerts';
  static const String channelName = 'AgentPulse 进度与提醒';
  static const String channelDescription =
      '里程碑临期/逾期、任务阻塞、跨设备 Handoff 与长会话完成本地系统提醒';

  final FlutterLocalNotificationsPlugin _plugin;
  bool _initialized = false;

  @override
  Future<void> initialize() async {
    if (_initialized) return;
    const androidSettings = AndroidInitializationSettings('@mipmap/ic_launcher');
    const initSettings = InitializationSettings(android: androidSettings);
    await _plugin.initialize(initSettings);

    final androidImpl = _plugin.resolvePlatformSpecificImplementation<
        AndroidFlutterLocalNotificationsPlugin>();
    if (androidImpl != null) {
      await androidImpl.createNotificationChannel(
        const AndroidNotificationChannel(
          channelId,
          channelName,
          description: channelDescription,
          importance: Importance.high,
        ),
      );
      await androidImpl.requestNotificationsPermission();
    }
    _initialized = true;
  }

  static String prefixForKind(String kind) {
    switch (kind) {
      case 'milestone_overdue':
        return '[里程碑逾期] ';
      case 'milestone_due':
        return '[里程碑临期] ';
      case 'task_blocked':
        return '[任务阻塞] ';
      case 'handoff_created':
        return '[跨设备交接] ';
      case 'long_session_completed':
        return '[长会话完成] ';
      case 'sync_error':
        return '[同步异常] ';
      default:
        return '[AgentPulse] ';
    }
  }

  static int notificationIdFromUlid(String id) {
    var hash = 0x811c9dc5;
    for (final unit in id.codeUnits) {
      hash ^= unit;
      hash = (hash * 0x01000193) & 0x7fffffff;
    }
    return hash == 0 ? 1 : hash;
  }

  @override
  Future<void> showEventNotification(NotificationEvent event) async {
    if (!_initialized) {
      await initialize();
    }
    final title = '${prefixForKind(event.kind)}${event.title}';
    final body = event.body.isNotEmpty ? event.body : '点击打开 AgentPulse 查看最新进展';
    final importance =
        event.severity == 'critical' ? Importance.max : Importance.high;
    final priority =
        event.severity == 'critical' ? Priority.max : Priority.high;

    final androidDetails = AndroidNotificationDetails(
      channelId,
      channelName,
      channelDescription: channelDescription,
      importance: importance,
      priority: priority,
      styleInformation: BigTextStyleInformation(body),
    );
    final details = NotificationDetails(android: androidDetails);
    await _plugin.show(
      notificationIdFromUlid(event.id),
      title,
      body,
      details,
      payload: '${event.entityType}:${event.entityId}',
    );
  }
}

class RecordingNotificationDispatcher implements LocalNotificationDispatcher {
  final List<NotificationEvent> delivered = <NotificationEvent>[];

  @override
  Future<void> initialize() async {}

  @override
  Future<void> showEventNotification(NotificationEvent event) async {
    delivered.add(event);
  }
}
