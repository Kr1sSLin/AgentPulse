# AgentPulse Android App (`mobile/`)

Flutter (Material 3) companion client for self-hosted **AgentPulse** servers.

## Design Principles (PRD 6.2)

- **Read-First & Anti-Mistouch**: The primary task list is strictly read-only—no swipe-to-delete, no inline checkboxes, and no accidental one-tap state toggles. Status and progress updates require opening `TaskDetailSheet` and confirming via an explicit dialog with optimistic version locking (`expected_version`).
- **3-Second Quick Capture FAB**: Tap the floating action button from any tab to capture an idea or task with auto-focused title input, project chips, and `P0`–`P3` priority chips. If offline, tasks are queued in local SQLite (`offline_task_queue`) and flushed automatically when connectivity returns.
- **Instant Offline-First Launch**: Overview, Timeline, Tasks, Sessions, and Notifications are cached in local SQLite (`sqflite`) so the app renders immediately on weak or offline networks.
- **FCM-Free Native Notifications**: Uses Android `WorkManager` periodic background tasks (default every 15 minutes) to poll `GET /api/v1/notifications?since_id=<ulid>&unread_only=true` and raises native system alerts via `flutter_local_notifications`—with zero dependency on Google Play Services or Firebase Cloud Messaging.

## Architecture

```text
mobile/
├── pubspec.yaml
├── analysis_options.yaml
├── android/
│   ├── settings.gradle
│   ├── build.gradle
│   ├── gradle.properties
│   └── app/
│       ├── build.gradle
│       └── src/main/
│           ├── AndroidManifest.xml
│           └── kotlin/com/agentpulse/mobile/MainActivity.kt
├── lib/
│   ├── main.dart
│   ├── models/models.dart
│   ├── services/
│   │   ├── auth_storage.dart
│   │   ├── api_client.dart
│   │   ├── local_cache.dart
│   │   ├── notification_service.dart
│   │   └── background_sync.dart
│   ├── state/app_controller.dart
│   ├── theme/app_theme.dart
│   ├── screens/
│   │   ├── auth_screen.dart
│   │   ├── home_shell.dart
│   │   ├── overview_tab.dart
│   │   ├── timeline_tab.dart
│   │   ├── tasks_tab.dart
│   │   ├── task_detail_sheet.dart
│   │   ├── archive_tab.dart
│   │   └── session_reader_screen.dart
│   └── widgets/
│       ├── quick_capture_fab.dart
│       └── notifications_sheet.dart
└── test/
    ├── models_and_cache_test.dart
    └── anti_mistouch_widget_test.dart
```

## Build & Verification

On a machine with Flutter SDK (`>=3.22.0`) and Android SDK installed:

```bash
cd mobile
flutter pub get
flutter analyze
flutter test
flutter build apk --release
```

On any host with Node.js (CI / cross-platform contract verification):

```bash
node scripts/verify-mobile.mjs
```
