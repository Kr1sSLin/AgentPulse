import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/screens/auth_screen.dart';
import 'package:agentpulse_mobile/screens/home_shell.dart';
import 'package:agentpulse_mobile/services/background_sync.dart';
import 'package:agentpulse_mobile/services/notification_service.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();

  final notificationService = NotificationService();
  final backgroundSync = BackgroundSyncService();
  try {
    await notificationService.initialize();
    await backgroundSync.initialize();
  } catch (_) {
    // Allow app startup even if platform channels are unavailable in test hosts.
  }

  final controller = AppController(
    notificationService: notificationService,
    backgroundSync: backgroundSync,
  );
  await controller.initialize();

  runApp(AgentPulseApp(controller: controller));
}

class AgentPulseApp extends StatelessWidget {
  const AgentPulseApp({
    super.key,
    required this.controller,
  });

  final AppController controller;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'AgentPulse',
      debugShowCheckedModeBanner: false,
      theme: AppTheme.light(),
      darkTheme: AppTheme.dark(),
      themeMode: ThemeMode.system,
      home: AnimatedBuilder(
        animation: controller,
        builder: (context, _) {
          if (controller.isInitializing) {
            return const Scaffold(
              body: Center(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    CircularProgressIndicator(),
                    SizedBox(height: 12),
                    Text('正在加载本地离线快照...'),
                  ],
                ),
              ),
            );
          }
          if (!controller.isAuthenticated) {
            return AuthScreen(controller: controller);
          }
          return HomeShell(controller: controller);
        },
      ),
    );
  }
}
