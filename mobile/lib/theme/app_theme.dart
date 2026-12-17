import 'package:flutter/material.dart';
import 'package:intl/intl.dart';

class AppTheme {
  static const Color seedColor = Color(0xFF4F46E5);

  static ThemeData light() {
    final scheme = ColorScheme.fromSeed(
      seedColor: seedColor,
      brightness: Brightness.light,
    );
    return ThemeData(
      useMaterial3: true,
      colorScheme: scheme,
      scaffoldBackgroundColor: scheme.surface,
      cardTheme: CardThemeData(
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(14),
          side: BorderSide(color: scheme.outlineVariant.withOpacity(0.6)),
        ),
        margin: EdgeInsets.zero,
      ),
      appBarTheme: AppBarTheme(
        centerTitle: false,
        elevation: 0,
        scrolledUnderElevation: 1,
        backgroundColor: scheme.surface,
        foregroundColor: scheme.onSurface,
      ),
      navigationBarTheme: NavigationBarThemeData(
        indicatorColor: scheme.primaryContainer,
        labelBehavior: NavigationDestinationLabelBehavior.alwaysShow,
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: scheme.surfaceContainerHighest.withOpacity(0.45),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(12),
          borderSide: BorderSide(color: scheme.outlineVariant),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(12),
          borderSide: BorderSide(color: scheme.outlineVariant),
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      ),
    );
  }

  static ThemeData dark() {
    final scheme = ColorScheme.fromSeed(
      seedColor: seedColor,
      brightness: Brightness.dark,
    );
    return ThemeData(
      useMaterial3: true,
      colorScheme: scheme,
      scaffoldBackgroundColor: scheme.surface,
      cardTheme: CardThemeData(
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(14),
          side: BorderSide(color: scheme.outlineVariant.withOpacity(0.45)),
        ),
        margin: EdgeInsets.zero,
      ),
      appBarTheme: AppBarTheme(
        centerTitle: false,
        elevation: 0,
        scrolledUnderElevation: 1,
        backgroundColor: scheme.surface,
        foregroundColor: scheme.onSurface,
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: scheme.surfaceContainerHighest.withOpacity(0.35),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(12),
          borderSide: BorderSide(color: scheme.outlineVariant),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(12),
          borderSide: BorderSide(color: scheme.outlineVariant),
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      ),
    );
  }
}

Color parseHexColor(String? rawHex, [Color fallback = AppTheme.seedColor]) {
  if (rawHex == null || rawHex.trim().isEmpty) return fallback;
  var cleaned = rawHex.trim().replaceFirst('#', '');
  if (cleaned.length == 6) {
    cleaned = 'FF$cleaned';
  }
  final parsed = int.tryParse(cleaned, radix: 16);
  if (parsed == null) return fallback;
  return Color(parsed);
}

String taskStatusLabel(String status) {
  switch (status) {
    case 'blocked':
      return '阻塞';
    case 'in_progress':
      return '进行中';
    case 'done':
      return '已完成';
    case 'todo':
    default:
      return '待办';
  }
}

Color taskStatusColor(String status, ColorScheme scheme) {
  switch (status) {
    case 'blocked':
      return scheme.error;
    case 'in_progress':
      return scheme.primary;
    case 'done':
      return const Color(0xFF16A34A);
    case 'todo':
    default:
      return scheme.outline;
  }
}

String milestoneStatusLabel(String status) {
  switch (status) {
    case 'active':
      return '进行中';
    case 'completed':
      return '已完成';
    case 'cancelled':
      return '已取消';
    case 'planned':
    default:
      return '规划中';
  }
}

String priorityLabel(String priority) {
  return priority.toUpperCase();
}

Color priorityColor(String priority, ColorScheme scheme) {
  switch (priority.toLowerCase()) {
    case 'p0':
      return const Color(0xFFDC2626);
    case 'p1':
      return const Color(0xFFD97706);
    case 'p2':
      return scheme.primary;
    case 'p3':
    default:
      return scheme.outline;
  }
}

String agentDisplayName(String? agentType) {
  switch ((agentType ?? '').toLowerCase()) {
    case 'antigravity':
      return 'AGY';
    case 'claude_code':
      return 'Claude Code';
    case 'codex':
      return 'Codex';
    default:
      return (agentType == null || agentType.isEmpty) ? 'Agent' : agentType;
  }
}

IconData osIconData(String os) {
  final lower = os.toLowerCase();
  if (lower.contains('win')) {
    return Icons.desktop_windows_outlined;
  }
  if (lower.contains('mac') || lower.contains('darwin')) {
    return Icons.laptop_mac;
  }
  if (lower.contains('linux')) {
    return Icons.terminal;
  }
  return Icons.devices_other;
}

String formatDisplayTimestamp(String? iso) {
  if (iso == null || iso.trim().isEmpty) return '--';
  final parsed = DateTime.tryParse(iso);
  if (parsed == null) return iso;
  final local = parsed.toLocal();
  final now = DateTime.now();
  final diff = now.difference(local);
  if (diff.inSeconds >= 0 && diff.inMinutes < 1) {
    return '刚刚';
  }
  if (diff.inMinutes >= 1 && diff.inMinutes < 60) {
    return '${diff.inMinutes} 分钟前';
  }
  if (diff.inHours >= 1 && diff.inHours < 24 && local.day == now.day) {
    return DateFormat('HH:mm').format(local);
  }
  return DateFormat('MM-dd HH:mm').format(local);
}
