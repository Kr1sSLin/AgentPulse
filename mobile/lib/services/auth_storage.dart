import 'package:shared_preferences/shared_preferences.dart';

class AuthCredentials {
  const AuthCredentials({
    required this.serverUrl,
    required this.accessToken,
    required this.refreshToken,
    required this.expiresAt,
    required this.username,
  });

  final String serverUrl;
  final String accessToken;
  final String refreshToken;
  final String expiresAt;
  final String username;

  bool get isAuthenticated =>
      serverUrl.isNotEmpty && accessToken.isNotEmpty && refreshToken.isNotEmpty;

  AuthCredentials copyWith({
    String? serverUrl,
    String? accessToken,
    String? refreshToken,
    String? expiresAt,
    String? username,
  }) {
    return AuthCredentials(
      serverUrl: serverUrl ?? this.serverUrl,
      accessToken: accessToken ?? this.accessToken,
      refreshToken: refreshToken ?? this.refreshToken,
      expiresAt: expiresAt ?? this.expiresAt,
      username: username ?? this.username,
    );
  }
}

abstract class AuthStorage {
  Future<AuthCredentials?> loadCredentials();
  Future<void> saveCredentials(AuthCredentials credentials);
  Future<void> clearTokens();
  Future<String> loadLastServerUrl();
  Future<void> saveLastServerUrl(String serverUrl);
  Future<int> loadPollIntervalMinutes();
  Future<void> savePollIntervalMinutes(int minutes);
}

class SharedPrefsAuthStorage implements AuthStorage {
  static const _kServerUrl = 'agentpulse.server_url';
  static const _kAccessToken = 'agentpulse.access_token';
  static const _kRefreshToken = 'agentpulse.refresh_token';
  static const _kExpiresAt = 'agentpulse.expires_at';
  static const _kUsername = 'agentpulse.username';
  static const _kPollIntervalMinutes = 'agentpulse.poll_interval_minutes';

  @override
  Future<AuthCredentials?> loadCredentials() async {
    final prefs = await SharedPreferences.getInstance();
    final serverUrl = (prefs.getString(_kServerUrl) ?? '').trim();
    final accessToken = (prefs.getString(_kAccessToken) ?? '').trim();
    final refreshToken = (prefs.getString(_kRefreshToken) ?? '').trim();
    if (serverUrl.isEmpty || accessToken.isEmpty || refreshToken.isEmpty) {
      return null;
    }
    return AuthCredentials(
      serverUrl: serverUrl,
      accessToken: accessToken,
      refreshToken: refreshToken,
      expiresAt: prefs.getString(_kExpiresAt) ?? '',
      username: prefs.getString(_kUsername) ?? 'admin',
    );
  }

  @override
  Future<void> saveCredentials(AuthCredentials credentials) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_kServerUrl, credentials.serverUrl);
    await prefs.setString(_kAccessToken, credentials.accessToken);
    await prefs.setString(_kRefreshToken, credentials.refreshToken);
    await prefs.setString(_kExpiresAt, credentials.expiresAt);
    await prefs.setString(_kUsername, credentials.username);
  }

  @override
  Future<void> clearTokens() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.remove(_kAccessToken);
    await prefs.remove(_kRefreshToken);
    await prefs.remove(_kExpiresAt);
    await prefs.remove(_kUsername);
  }

  @override
  Future<String> loadLastServerUrl() async {
    final prefs = await SharedPreferences.getInstance();
    return (prefs.getString(_kServerUrl) ?? '').trim();
  }

  @override
  Future<void> saveLastServerUrl(String serverUrl) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_kServerUrl, serverUrl.trim());
  }

  @override
  Future<int> loadPollIntervalMinutes() async {
    final prefs = await SharedPreferences.getInstance();
    final raw = prefs.getInt(_kPollIntervalMinutes) ?? 15;
    return raw < 15 ? 15 : raw;
  }

  @override
  Future<void> savePollIntervalMinutes(int minutes) async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setInt(_kPollIntervalMinutes, minutes < 15 ? 15 : minutes);
  }
}

class InMemoryAuthStorage implements AuthStorage {
  AuthCredentials? _credentials;
  String _lastServerUrl = '';
  int _pollIntervalMinutes = 15;

  @override
  Future<AuthCredentials?> loadCredentials() async => _credentials;

  @override
  Future<void> saveCredentials(AuthCredentials credentials) async {
    _credentials = credentials;
    _lastServerUrl = credentials.serverUrl;
  }

  @override
  Future<void> clearTokens() async {
    _credentials = null;
  }

  @override
  Future<String> loadLastServerUrl() async => _lastServerUrl;

  @override
  Future<void> saveLastServerUrl(String serverUrl) async {
    _lastServerUrl = serverUrl.trim();
  }

  @override
  Future<int> loadPollIntervalMinutes() async => _pollIntervalMinutes;

  @override
  Future<void> savePollIntervalMinutes(int minutes) async {
    _pollIntervalMinutes = minutes < 15 ? 15 : minutes;
  }
}
