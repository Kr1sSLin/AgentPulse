import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:http/http.dart' as http;

import 'package:agentpulse_mobile/models/models.dart';

class ApiException implements Exception {
  const ApiException({
    required this.statusCode,
    required this.code,
    required this.message,
    this.isNetworkError = false,
  });

  final int statusCode;
  final String code;
  final String message;
  final bool isNetworkError;

  bool get isUnauthorized => statusCode == 401 || code == 'UNAUTHORIZED';
  bool get isVersionConflict => statusCode == 409 && code == 'VERSION_CONFLICT';

  @override
  String toString() => 'ApiException($statusCode, $code): $message';
}

typedef TokensUpdatedCallback = Future<void> Function(AuthTokensResponse tokens);

class AgentPulseApiClient {
  AgentPulseApiClient({
    required String baseUrl,
    String? accessToken,
    String? refreshToken,
    this.onTokensUpdated,
    http.Client? httpClient,
    this.timeout = const Duration(seconds: 15),
  })  : _baseUrl = normalizeBaseUrl(baseUrl),
        _accessToken = accessToken,
        _refreshToken = refreshToken,
        _http = httpClient ?? http.Client(),
        _ownsClient = httpClient == null;

  String _baseUrl;
  String? _accessToken;
  String? _refreshToken;
  final TokensUpdatedCallback? onTokensUpdated;
  final http.Client _http;
  final bool _ownsClient;
  final Duration timeout;
  Future<bool>? _inFlightRefresh;

  String get baseUrl => _baseUrl;
  String? get accessToken => _accessToken;
  String? get refreshToken => _refreshToken;

  static String normalizeBaseUrl(String raw) {
    var trimmed = raw.trim();
    if (trimmed.isEmpty) return '';
    if (!trimmed.startsWith('http://') && !trimmed.startsWith('https://')) {
      trimmed = 'https://$trimmed';
    }
    while (trimmed.endsWith('/')) {
      trimmed = trimmed.substring(0, trimmed.length - 1);
    }
    return trimmed;
  }

  void configure({
    String? baseUrl,
    String? accessToken,
    String? refreshToken,
  }) {
    if (baseUrl != null) {
      _baseUrl = normalizeBaseUrl(baseUrl);
    }
    if (accessToken != null) {
      _accessToken = accessToken;
    }
    if (refreshToken != null) {
      _refreshToken = refreshToken;
    }
  }

  void clearSession() {
    _accessToken = null;
    _refreshToken = null;
  }

  void dispose() {
    if (_ownsClient) {
      _http.close();
    }
  }

  Uri _buildUri(String path, [Map<String, String?>? query]) {
    if (_baseUrl.isEmpty) {
      throw const ApiException(
        statusCode: 0,
        code: 'INVALID_SERVER_URL',
        message: '未配置服务器地址',
      );
    }
    final filtered = <String, String>{};
    if (query != null) {
      for (final entry in query.entries) {
        final v = entry.value?.trim();
        if (v != null && v.isNotEmpty) {
          filtered[entry.key] = v;
        }
      }
    }
    final base = Uri.parse('$_baseUrl$path');
    return filtered.isEmpty ? base : base.replace(queryParameters: filtered);
  }

  Future<Map<String, dynamic>> _requestJson(
    String method,
    String path, {
    Map<String, String?>? query,
    Map<String, dynamic>? body,
    bool requiresAuth = true,
    bool allowRefreshRetry = true,
  }) async {
    final uri = _buildUri(path, query);
    final headers = <String, String>{
      'Accept': 'application/json',
      if (body != null) 'Content-Type': 'application/json; charset=utf-8',
      if (requiresAuth && (_accessToken ?? '').isNotEmpty)
        'Authorization': 'Bearer $_accessToken',
    };

    http.Response response;
    try {
      final request = http.Request(method, uri)..headers.addAll(headers);
      if (body != null) {
        request.body = jsonEncode(body);
      }
      final streamed = await _http.send(request).timeout(timeout);
      response = await http.Response.fromStream(streamed).timeout(timeout);
    } on SocketException catch (e) {
      throw ApiException(
        statusCode: 0,
        code: 'NETWORK_ERROR',
        message: '网络连接不可用: ${e.message}',
        isNetworkError: true,
      );
    } on TimeoutException {
      throw const ApiException(
        statusCode: 0,
        code: 'TIMEOUT',
        message: '服务器连接超时，请检查网络或自托管地址',
        isNetworkError: true,
      );
    } on http.ClientException catch (e) {
      throw ApiException(
        statusCode: 0,
        code: 'NETWORK_ERROR',
        message: '请求失败: ${e.message}',
        isNetworkError: true,
      );
    }

    if (response.statusCode == 401 &&
        requiresAuth &&
        allowRefreshRetry &&
        (_refreshToken ?? '').isNotEmpty) {
      final refreshed = await _tryRefreshTokens();
      if (refreshed) {
        return _requestJson(
          method,
          path,
          query: query,
          body: body,
          requiresAuth: requiresAuth,
          allowRefreshRetry: false,
        );
      }
    }

    final decoded = _decodeBody(response.body);
    if (response.statusCode >= 200 && response.statusCode < 300) {
      return decoded;
    }

    final errObj = decoded['error'];
    if (errObj is Map<dynamic, dynamic>) {
      throw ApiException(
        statusCode: response.statusCode,
        code: (errObj['code'] ?? 'HTTP_${response.statusCode}').toString(),
        message: (errObj['message'] ?? '服务器返回错误 (${response.statusCode})').toString(),
      );
    }

    throw ApiException(
      statusCode: response.statusCode,
      code: 'HTTP_${response.statusCode}',
      message: '请求失败 (${response.statusCode})',
    );
  }

  Map<String, dynamic> _decodeBody(String rawBody) {
    final trimmed = rawBody.trim();
    if (trimmed.isEmpty) {
      return <String, dynamic>{};
    }
    try {
      final parsed = jsonDecode(trimmed);
      if (parsed is Map<String, dynamic>) {
        return parsed;
      }
      if (parsed is Map<dynamic, dynamic>) {
        return Map<String, dynamic>.from(parsed);
      }
      return <String, dynamic>{'data': parsed};
    } catch (_) {
      return <String, dynamic>{};
    }
  }

  Future<bool> _tryRefreshTokens() async {
    if (_inFlightRefresh != null) {
      return _inFlightRefresh!;
    }
    final completer = Completer<bool>();
    _inFlightRefresh = completer.future;
    try {
      await refreshTokens();
      completer.complete(true);
      return true;
    } catch (_) {
      completer.complete(false);
      return false;
    } finally {
      _inFlightRefresh = null;
    }
  }

  // ==================== Health & Auth ====================

  Future<HealthStatus> checkHealth() async {
    final json = await _requestJson('GET', '/healthz', requiresAuth: false);
    return HealthStatus.fromJson(json);
  }

  Future<bool> getAuthStatus() async {
    final json = await _requestJson('GET', '/api/v1/auth/status', requiresAuth: false);
    return json['initialized'] == true;
  }

  Future<AuthTokensResponse> setupAdmin({
    required String username,
    required String password,
  }) async {
    final json = await _requestJson(
      'POST',
      '/api/v1/auth/setup',
      requiresAuth: false,
      body: {
        'username': username.trim().isEmpty ? 'admin' : username.trim(),
        'password': password,
      },
    );
    final tokens = AuthTokensResponse.fromJson(json);
    _accessToken = tokens.accessToken;
    _refreshToken = tokens.refreshToken;
    if (onTokensUpdated != null) {
      await onTokensUpdated!(tokens);
    }
    return tokens;
  }

  Future<AuthTokensResponse> login({
    required String username,
    required String password,
  }) async {
    final json = await _requestJson(
      'POST',
      '/api/v1/auth/login',
      requiresAuth: false,
      body: {
        'username': username.trim(),
        'password': password,
      },
    );
    final tokens = AuthTokensResponse.fromJson(json);
    _accessToken = tokens.accessToken;
    _refreshToken = tokens.refreshToken;
    if (onTokensUpdated != null) {
      await onTokensUpdated!(tokens);
    }
    return tokens;
  }

  Future<AuthTokensResponse> refreshTokens() async {
    final currentRefresh = _refreshToken ?? '';
    if (currentRefresh.isEmpty) {
      throw const ApiException(
        statusCode: 401,
        code: 'UNAUTHORIZED',
        message: '缺少 Refresh Token，请重新登录',
      );
    }
    final json = await _requestJson(
      'POST',
      '/api/v1/auth/refresh',
      requiresAuth: false,
      allowRefreshRetry: false,
      body: {'refresh_token': currentRefresh},
    );
    final tokens = AuthTokensResponse.fromJson(json);
    _accessToken = tokens.accessToken;
    _refreshToken = tokens.refreshToken;
    if (onTokensUpdated != null) {
      await onTokensUpdated!(tokens);
    }
    return tokens;
  }

  Future<void> logout() async {
    final currentRefresh = _refreshToken ?? '';
    if (currentRefresh.isNotEmpty) {
      try {
        await _requestJson(
          'POST',
          '/api/v1/auth/logout',
          requiresAuth: false,
          allowRefreshRetry: false,
          body: {'refresh_token': currentRefresh},
        );
      } catch (_) {
        // Ignore network errors while clearing local session.
      }
    }
    clearSession();
  }

  // ==================== Overview & Timeline ====================

  Future<DashboardOverviewResponse> getDashboardOverview() async {
    final json = await _requestJson('GET', '/api/v1/dashboard/overview');
    return DashboardOverviewResponse.fromJson(json);
  }

  Future<TimelineResponse> getTimeline({
    String? projectId,
    int limit = 50,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/timeline',
      query: {
        'project_id': projectId,
        'limit': limit.toString(),
      },
    );
    return TimelineResponse.fromJson(json);
  }

  // ==================== Projects & Tasks ====================

  Future<List<Project>> listProjects({String? status}) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/projects',
      query: {'status': status},
    );
    final raw = json['projects'];
    if (raw is! List<dynamic>) return const <Project>[];
    return raw
        .whereType<Map<dynamic, dynamic>>()
        .map((e) => Project.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<List<Task>> listTasks({
    String? projectId,
    String? milestoneId,
    String? status,
    String? priority,
    String? targetDeviceId,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/tasks',
      query: {
        'project_id': projectId,
        'milestone_id': milestoneId,
        'status': status,
        'priority': priority,
        'target_device_id': targetDeviceId,
      },
    );
    final raw = json['tasks'];
    if (raw is! List<dynamic>) return const <Task>[];
    return raw
        .whereType<Map<dynamic, dynamic>>()
        .map((e) => Task.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<Task> createTask({
    required String projectId,
    required String title,
    String priority = 'p2',
    String status = 'todo',
    String description = '',
    String? milestoneId,
    String? startDate,
    String? dueDate,
    String? note,
  }) async {
    final json = await _requestJson(
      'POST',
      '/api/v1/tasks',
      body: {
        'project_id': projectId,
        if (milestoneId != null && milestoneId.isNotEmpty) 'milestone_id': milestoneId,
        'title': title.trim(),
        'description': description.trim(),
        'status': status,
        'priority': priority,
        if (startDate != null && startDate.isNotEmpty) 'start_date': startDate,
        if (dueDate != null && dueDate.isNotEmpty) 'due_date': dueDate,
        if (note != null && note.isNotEmpty) 'note': note,
      },
    );
    return Task.fromJson(Map<String, dynamic>.from(json['task'] as Map<dynamic, dynamic>));
  }

  Future<Task> updateTask({
    required String taskId,
    String? status,
    int? progressPct,
    String? priority,
    String? title,
    String? description,
    String? note,
    int? expectedVersion,
  }) async {
    final payload = <String, dynamic>{
      if (status != null) 'status': status,
      if (progressPct != null) 'progress_pct': progressPct,
      if (priority != null) 'priority': priority,
      if (title != null) 'title': title,
      if (description != null) 'description': description,
      if (note != null && note.trim().isNotEmpty) 'note': note.trim(),
      if (expectedVersion != null) 'expected_version': expectedVersion,
    };
    final json = await _requestJson(
      'PATCH',
      '/api/v1/tasks/$taskId',
      body: payload,
    );
    return Task.fromJson(Map<String, dynamic>.from(json['task'] as Map<dynamic, dynamic>));
  }

  // ==================== Handoffs, Sessions & Search ====================

  Future<List<HandoffSnapshot>> listHandoffs({
    String? projectId,
    String? deviceId,
    String? agentType,
    int limit = 20,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/handoffs',
      query: {
        'project_id': projectId,
        'device_id': deviceId,
        'agent_type': agentType,
        'limit': limit.toString(),
      },
    );
    final raw = json['handoffs'];
    if (raw is! List<dynamic>) return const <HandoffSnapshot>[];
    return raw
        .whereType<Map<dynamic, dynamic>>()
        .map((e) => HandoffSnapshot.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<List<AgentSession>> listSessions({
    String? projectId,
    String? deviceId,
    String? agentType,
    int limit = 50,
    int offset = 0,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/sessions',
      query: {
        'project_id': projectId,
        'device_id': deviceId,
        'agent_type': agentType,
        'limit': limit.toString(),
        'offset': offset.toString(),
      },
    );
    final raw = json['sessions'];
    if (raw is! List<dynamic>) return const <AgentSession>[];
    return raw
        .whereType<Map<dynamic, dynamic>>()
        .map((e) => AgentSession.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<AgentSession> getSession(String sessionId) async {
    final json = await _requestJson('GET', '/api/v1/sessions/$sessionId');
    return AgentSession.fromJson(
      Map<String, dynamic>.from(json['session'] as Map<dynamic, dynamic>),
    );
  }

  Future<List<SessionMessage>> listSessionMessages(
    String sessionId, {
    int afterSeq = 0,
    int limit = 200,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/sessions/$sessionId/messages',
      query: {
        'after_seq': afterSeq.toString(),
        'limit': limit.toString(),
      },
    );
    final raw = json['messages'];
    if (raw is! List<dynamic>) return const <SessionMessage>[];
    return raw
        .whereType<Map<dynamic, dynamic>>()
        .map((e) => SessionMessage.fromJson(Map<String, dynamic>.from(e)))
        .toList();
  }

  Future<SearchResponse> search({
    required String query,
    String? projectId,
    String? agentType,
    String? deviceId,
    int limit = 20,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/search',
      query: {
        'q': query,
        'project_id': projectId,
        'agent_type': agentType,
        'device_id': deviceId,
        'limit': limit.toString(),
      },
    );
    return SearchResponse.fromJson(json);
  }

  // ==================== Notifications ====================

  Future<NotificationsResponse> listNotifications({
    String? sinceId,
    bool unreadOnly = false,
    int limit = 50,
  }) async {
    final json = await _requestJson(
      'GET',
      '/api/v1/notifications',
      query: {
        'since_id': sinceId,
        'unread_only': unreadOnly ? 'true' : 'false',
        'limit': limit.toString(),
      },
    );
    return NotificationsResponse.fromJson(json);
  }

  Future<int> markNotificationsRead({
    List<String>? ids,
    bool markAll = false,
  }) async {
    final json = await _requestJson(
      'POST',
      '/api/v1/notifications/read',
      body: {
        'ids': ids ?? const <String>[],
        'mark_all': markAll,
      },
    );
    final updated = json['updated'];
    if (updated is int) return updated;
    return int.tryParse(updated?.toString() ?? '') ?? 0;
  }
}
