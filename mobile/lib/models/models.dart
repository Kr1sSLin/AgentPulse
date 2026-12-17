// Strongly-typed Dart domain models matching shared/contracts.ts and shared/api_contracts.md.
// All wire JSON keys strictly use snake_case.

String _asString(dynamic value, [String fallback = '']) {
  if (value == null) return fallback;
  return value.toString();
}

String? _asOptString(dynamic value) {
  if (value == null) return null;
  final s = value.toString();
  return s.isEmpty ? null : s;
}

int _asInt(dynamic value, [int fallback = 0]) {
  if (value == null) return fallback;
  if (value is int) return value;
  if (value is num) return value.toInt();
  return int.tryParse(value.toString()) ?? fallback;
}

double _asDouble(dynamic value, [double fallback = 0.0]) {
  if (value == null) return fallback;
  if (value is double) return value;
  if (value is num) return value.toDouble();
  return double.tryParse(value.toString()) ?? fallback;
}

bool _asBool(dynamic value, [bool fallback = false]) {
  if (value == null) return fallback;
  if (value is bool) return value;
  if (value is num) return value != 0;
  final lower = value.toString().toLowerCase();
  if (lower == 'true' || lower == '1') return true;
  if (lower == 'false' || lower == '0') return false;
  return fallback;
}

List<String> _asStringList(dynamic value) {
  if (value is! List<dynamic>) return const <String>[];
  return value.where((item) => item != null).map((item) => item.toString()).toList();
}

List<T> _asObjectList<T>(dynamic value, T Function(Map<String, dynamic>) fromJson) {
  if (value is! List<dynamic>) return <T>[];
  final result = <T>[];
  for (final item in value) {
    if (item is Map<String, dynamic>) {
      result.add(fromJson(item));
    } else if (item is Map<dynamic, dynamic>) {
      result.add(fromJson(Map<String, dynamic>.from(item)));
    }
  }
  return result;
}

Map<String, dynamic> _asMap(dynamic value) {
  if (value is Map<String, dynamic>) return value;
  if (value is Map<dynamic, dynamic>) return Map<String, dynamic>.from(value);
  return const <String, dynamic>{};
}

class HealthStatus {
  const HealthStatus({
    required this.status,
    required this.serverTime,
  });

  final String status;
  final String serverTime;

  bool get isOk => status.toLowerCase() == 'ok';

  factory HealthStatus.fromJson(Map<String, dynamic> json) {
    return HealthStatus(
      status: _asString(json['status']),
      serverTime: _asString(json['server_time']),
    );
  }

  Map<String, dynamic> toJson() => {
        'status': status,
        'server_time': serverTime,
      };
}

class User {
  const User({
    required this.id,
    required this.username,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String username;
  final String createdAt;
  final String updatedAt;

  factory User.fromJson(Map<String, dynamic> json) {
    return User(
      id: _asString(json['id']),
      username: _asString(json['username']),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'username': username,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class AuthTokensResponse {
  const AuthTokensResponse({
    required this.accessToken,
    required this.refreshToken,
    required this.expiresAt,
    required this.user,
  });

  final String accessToken;
  final String refreshToken;
  final String expiresAt;
  final User user;

  factory AuthTokensResponse.fromJson(Map<String, dynamic> json) {
    return AuthTokensResponse(
      accessToken: _asString(json['access_token']),
      refreshToken: _asString(json['refresh_token']),
      expiresAt: _asString(json['expires_at']),
      user: User.fromJson(_asMap(json['user'])),
    );
  }

  Map<String, dynamic> toJson() => {
        'access_token': accessToken,
        'refresh_token': refreshToken,
        'expires_at': expiresAt,
        'user': user.toJson(),
      };
}

class Device {
  const Device({
    required this.id,
    required this.name,
    required this.os,
    required this.hostname,
    required this.tokenPrefix,
    required this.status,
    this.activeProjectId,
    this.activeProjectGitFingerprint,
    this.activeLocalPath,
    this.activeBranch,
    this.activeCommit,
    required this.gitDirty,
    this.activeAgent,
    this.lastSeenAt,
    this.revokedAt,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String name;
  final String os;
  final String hostname;
  final String tokenPrefix;
  final String status;
  final String? activeProjectId;
  final String? activeProjectGitFingerprint;
  final String? activeLocalPath;
  final String? activeBranch;
  final String? activeCommit;
  final bool gitDirty;
  final String? activeAgent;
  final String? lastSeenAt;
  final String? revokedAt;
  final String createdAt;
  final String updatedAt;

  bool get isOnline => status == 'online';

  factory Device.fromJson(Map<String, dynamic> json) {
    return Device(
      id: _asString(json['id']),
      name: _asString(json['name']),
      os: _asString(json['os']),
      hostname: _asString(json['hostname']),
      tokenPrefix: _asString(json['token_prefix']),
      status: _asString(json['status'], 'offline'),
      activeProjectId: _asOptString(json['active_project_id']),
      activeProjectGitFingerprint: _asOptString(json['active_project_git_fingerprint']),
      activeLocalPath: _asOptString(json['active_local_path']),
      activeBranch: _asOptString(json['active_branch']),
      activeCommit: _asOptString(json['active_commit']),
      gitDirty: _asBool(json['git_dirty']),
      activeAgent: _asOptString(json['active_agent']),
      lastSeenAt: _asOptString(json['last_seen_at']),
      revokedAt: _asOptString(json['revoked_at']),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'os': os,
        'hostname': hostname,
        'token_prefix': tokenPrefix,
        'status': status,
        if (activeProjectId != null) 'active_project_id': activeProjectId,
        if (activeProjectGitFingerprint != null)
          'active_project_git_fingerprint': activeProjectGitFingerprint,
        if (activeLocalPath != null) 'active_local_path': activeLocalPath,
        if (activeBranch != null) 'active_branch': activeBranch,
        if (activeCommit != null) 'active_commit': activeCommit,
        'git_dirty': gitDirty,
        if (activeAgent != null) 'active_agent': activeAgent,
        if (lastSeenAt != null) 'last_seen_at': lastSeenAt,
        if (revokedAt != null) 'revoked_at': revokedAt,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class Project {
  const Project({
    required this.id,
    required this.name,
    required this.description,
    required this.gitFingerprint,
    required this.status,
    required this.color,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String name;
  final String description;
  final String gitFingerprint;
  final String status;
  final String color;
  final String createdAt;
  final String updatedAt;

  factory Project.fromJson(Map<String, dynamic> json) {
    return Project(
      id: _asString(json['id']),
      name: _asString(json['name']),
      description: _asString(json['description']),
      gitFingerprint: _asString(json['git_fingerprint']),
      status: _asString(json['status'], 'active'),
      color: _asString(json['color'], '#4F46E5'),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'name': name,
        'description': description,
        'git_fingerprint': gitFingerprint,
        'status': status,
        'color': color,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class ProjectProgressCard {
  const ProjectProgressCard({
    required this.project,
    required this.totalTasks,
    required this.doneTasks,
    required this.inProgressTasks,
    required this.blockedTasks,
    required this.todoTasks,
    required this.progressPct,
    required this.activeMilestones,
    required this.sessionCount,
    required this.handoffCount,
    this.lastActivityAt,
  });

  final Project project;
  final int totalTasks;
  final int doneTasks;
  final int inProgressTasks;
  final int blockedTasks;
  final int todoTasks;
  final int progressPct;
  final int activeMilestones;
  final int sessionCount;
  final int handoffCount;
  final String? lastActivityAt;

  factory ProjectProgressCard.fromJson(Map<String, dynamic> json) {
    return ProjectProgressCard(
      project: Project.fromJson(_asMap(json['project'])),
      totalTasks: _asInt(json['total_tasks']),
      doneTasks: _asInt(json['done_tasks']),
      inProgressTasks: _asInt(json['in_progress_tasks']),
      blockedTasks: _asInt(json['blocked_tasks']),
      todoTasks: _asInt(json['todo_tasks']),
      progressPct: _asInt(json['progress_pct']),
      activeMilestones: _asInt(json['active_milestones']),
      sessionCount: _asInt(json['session_count']),
      handoffCount: _asInt(json['handoff_count']),
      lastActivityAt: _asOptString(json['last_activity_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'project': project.toJson(),
        'total_tasks': totalTasks,
        'done_tasks': doneTasks,
        'in_progress_tasks': inProgressTasks,
        'blocked_tasks': blockedTasks,
        'todo_tasks': todoTasks,
        'progress_pct': progressPct,
        'active_milestones': activeMilestones,
        'session_count': sessionCount,
        'handoff_count': handoffCount,
        if (lastActivityAt != null) 'last_activity_at': lastActivityAt,
      };
}

class Milestone {
  const Milestone({
    required this.id,
    required this.projectId,
    required this.title,
    required this.description,
    required this.status,
    required this.startDate,
    required this.dueDate,
    required this.progressPct,
    required this.sortOrder,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String projectId;
  final String title;
  final String description;
  final String status;
  final String startDate;
  final String dueDate;
  final int progressPct;
  final int sortOrder;
  final String createdAt;
  final String updatedAt;

  bool isDueSoon({DateTime? now}) {
    if (status == 'completed' || status == 'cancelled' || dueDate.isEmpty) {
      return false;
    }
    final parsed = DateTime.tryParse(dueDate);
    if (parsed == null) return false;
    final ref = now ?? DateTime.now();
    final today = DateTime(ref.year, ref.month, ref.day);
    final dueDay = DateTime(parsed.year, parsed.month, parsed.day);
    final diffDays = dueDay.difference(today).inDays;
    return diffDays >= 0 && diffDays <= 3;
  }

  factory Milestone.fromJson(Map<String, dynamic> json) {
    return Milestone(
      id: _asString(json['id']),
      projectId: _asString(json['project_id']),
      title: _asString(json['title']),
      description: _asString(json['description']),
      status: _asString(json['status'], 'planned'),
      startDate: _asString(json['start_date']),
      dueDate: _asString(json['due_date']),
      progressPct: _asInt(json['progress_pct']),
      sortOrder: _asInt(json['sort_order']),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'project_id': projectId,
        'title': title,
        'description': description,
        'status': status,
        'start_date': startDate,
        'due_date': dueDate,
        'progress_pct': progressPct,
        'sort_order': sortOrder,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class Task {
  const Task({
    required this.id,
    required this.projectId,
    required this.milestoneId,
    required this.title,
    required this.description,
    required this.status,
    required this.priority,
    required this.progressPct,
    required this.targetDeviceId,
    required this.startDate,
    required this.dueDate,
    required this.version,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String projectId;
  final String milestoneId;
  final String title;
  final String description;
  final String status;
  final String priority;
  final int progressPct;
  final String targetDeviceId;
  final String startDate;
  final String dueDate;
  final int version;
  final String createdAt;
  final String updatedAt;

  Task copyWith({
    String? milestoneId,
    String? title,
    String? description,
    String? status,
    String? priority,
    int? progressPct,
    String? targetDeviceId,
    String? startDate,
    String? dueDate,
    int? version,
    String? updatedAt,
  }) {
    return Task(
      id: id,
      projectId: projectId,
      milestoneId: milestoneId ?? this.milestoneId,
      title: title ?? this.title,
      description: description ?? this.description,
      status: status ?? this.status,
      priority: priority ?? this.priority,
      progressPct: progressPct ?? this.progressPct,
      targetDeviceId: targetDeviceId ?? this.targetDeviceId,
      startDate: startDate ?? this.startDate,
      dueDate: dueDate ?? this.dueDate,
      version: version ?? this.version,
      createdAt: createdAt,
      updatedAt: updatedAt ?? this.updatedAt,
    );
  }

  factory Task.fromJson(Map<String, dynamic> json) {
    return Task(
      id: _asString(json['id']),
      projectId: _asString(json['project_id']),
      milestoneId: _asString(json['milestone_id']),
      title: _asString(json['title']),
      description: _asString(json['description']),
      status: _asString(json['status'], 'todo'),
      priority: _asString(json['priority'], 'p2'),
      progressPct: _asInt(json['progress_pct']),
      targetDeviceId: _asString(json['target_device_id']),
      startDate: _asString(json['start_date']),
      dueDate: _asString(json['due_date']),
      version: _asInt(json['version'], 1),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'project_id': projectId,
        'milestone_id': milestoneId,
        'title': title,
        'description': description,
        'status': status,
        'priority': priority,
        'progress_pct': progressPct,
        'target_device_id': targetDeviceId,
        'start_date': startDate,
        'due_date': dueDate,
        'version': version,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class TimelineMilestone {
  const TimelineMilestone({
    required this.milestone,
    required this.isOverdue,
    required this.tasks,
  });

  final Milestone milestone;
  final bool isOverdue;
  final List<Task> tasks;

  factory TimelineMilestone.fromJson(Map<String, dynamic> json) {
    return TimelineMilestone(
      milestone: Milestone.fromJson(_asMap(json['milestone'])),
      isOverdue: _asBool(json['is_overdue']),
      tasks: _asObjectList(json['tasks'], Task.fromJson),
    );
  }

  Map<String, dynamic> toJson() => {
        'milestone': milestone.toJson(),
        'is_overdue': isOverdue,
        'tasks': tasks.map((t) => t.toJson()).toList(),
      };
}

class TimelineProject {
  const TimelineProject({
    required this.project,
    required this.milestones,
    required this.unassignedTasks,
  });

  final Project project;
  final List<TimelineMilestone> milestones;
  final List<Task> unassignedTasks;

  factory TimelineProject.fromJson(Map<String, dynamic> json) {
    return TimelineProject(
      project: Project.fromJson(_asMap(json['project'])),
      milestones: _asObjectList(json['milestones'], TimelineMilestone.fromJson),
      unassignedTasks: _asObjectList(json['unassigned_tasks'], Task.fromJson),
    );
  }

  Map<String, dynamic> toJson() => {
        'project': project.toJson(),
        'milestones': milestones.map((m) => m.toJson()).toList(),
        'unassigned_tasks': unassignedTasks.map((t) => t.toJson()).toList(),
      };
}

class TimelineItem {
  const TimelineItem({
    required this.id,
    required this.kind,
    required this.projectId,
    required this.deviceId,
    this.agentType,
    required this.title,
    required this.summary,
    required this.timestamp,
  });

  final String id;
  final String kind;
  final String projectId;
  final String deviceId;
  final String? agentType;
  final String title;
  final String summary;
  final String timestamp;

  factory TimelineItem.fromJson(Map<String, dynamic> json) {
    return TimelineItem(
      id: _asString(json['id']),
      kind: _asString(json['kind']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      agentType: _asOptString(json['agent_type']),
      title: _asString(json['title']),
      summary: _asString(json['summary']),
      timestamp: _asString(json['timestamp']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'kind': kind,
        'project_id': projectId,
        'device_id': deviceId,
        if (agentType != null) 'agent_type': agentType,
        'title': title,
        'summary': summary,
        'timestamp': timestamp,
      };
}

class TimelineResponse {
  const TimelineResponse({
    required this.serverTime,
    required this.projects,
    required this.activities,
  });

  final String serverTime;
  final List<TimelineProject> projects;
  final List<TimelineItem> activities;

  factory TimelineResponse.fromJson(Map<String, dynamic> json) {
    return TimelineResponse(
      serverTime: _asString(json['server_time']),
      projects: _asObjectList(json['projects'], TimelineProject.fromJson),
      activities: _asObjectList(json['activities'], TimelineItem.fromJson),
    );
  }

  Map<String, dynamic> toJson() => {
        'server_time': serverTime,
        'projects': projects.map((p) => p.toJson()).toList(),
        'activities': activities.map((a) => a.toJson()).toList(),
      };
}

class HandoffSnapshot {
  const HandoffSnapshot({
    required this.id,
    required this.projectId,
    required this.deviceId,
    required this.sessionId,
    required this.sessionExternalId,
    required this.agentType,
    required this.source,
    required this.summary,
    required this.completedItems,
    required this.nextSteps,
    required this.blockers,
    required this.gitBranch,
    required this.gitCommit,
    required this.touchedFiles,
    required this.createdAt,
  });

  final String id;
  final String projectId;
  final String deviceId;
  final String sessionId;
  final String sessionExternalId;
  final String agentType;
  final String source;
  final String summary;
  final List<String> completedItems;
  final List<String> nextSteps;
  final List<String> blockers;
  final String gitBranch;
  final String gitCommit;
  final List<String> touchedFiles;
  final String createdAt;

  factory HandoffSnapshot.fromJson(Map<String, dynamic> json) {
    return HandoffSnapshot(
      id: _asString(json['id']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      sessionId: _asString(json['session_id']),
      sessionExternalId: _asString(json['session_external_id']),
      agentType: _asString(json['agent_type']),
      source: _asString(json['source'], 'mcp'),
      summary: _asString(json['summary']),
      completedItems: _asStringList(json['completed_items']),
      nextSteps: _asStringList(json['next_steps']),
      blockers: _asStringList(json['blockers']),
      gitBranch: _asString(json['git_branch']),
      gitCommit: _asString(json['git_commit']),
      touchedFiles: _asStringList(json['touched_files']),
      createdAt: _asString(json['created_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'project_id': projectId,
        'device_id': deviceId,
        'session_id': sessionId,
        'session_external_id': sessionExternalId,
        'agent_type': agentType,
        'source': source,
        'summary': summary,
        'completed_items': completedItems,
        'next_steps': nextSteps,
        'blockers': blockers,
        'git_branch': gitBranch,
        'git_commit': gitCommit,
        'touched_files': touchedFiles,
        'created_at': createdAt,
      };
}

class HandoffBlocker {
  const HandoffBlocker({
    required this.handoffId,
    required this.projectId,
    required this.deviceId,
    required this.agentType,
    required this.blocker,
    required this.createdAt,
  });

  final String handoffId;
  final String projectId;
  final String deviceId;
  final String agentType;
  final String blocker;
  final String createdAt;

  factory HandoffBlocker.fromJson(Map<String, dynamic> json) {
    return HandoffBlocker(
      handoffId: _asString(json['handoff_id']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      agentType: _asString(json['agent_type']),
      blocker: _asString(json['blocker']),
      createdAt: _asString(json['created_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'handoff_id': handoffId,
        'project_id': projectId,
        'device_id': deviceId,
        'agent_type': agentType,
        'blocker': blocker,
        'created_at': createdAt,
      };
}

class DashboardBlockers {
  const DashboardBlockers({
    required this.blockedTasks,
    required this.handoffBlockers,
  });

  final List<Task> blockedTasks;
  final List<HandoffBlocker> handoffBlockers;

  bool get isEmpty => blockedTasks.isEmpty && handoffBlockers.isEmpty;

  factory DashboardBlockers.fromJson(Map<String, dynamic> json) {
    return DashboardBlockers(
      blockedTasks: _asObjectList(json['blocked_tasks'], Task.fromJson),
      handoffBlockers: _asObjectList(json['handoff_blockers'], HandoffBlocker.fromJson),
    );
  }

  Map<String, dynamic> toJson() => {
        'blocked_tasks': blockedTasks.map((t) => t.toJson()).toList(),
        'handoff_blockers': handoffBlockers.map((b) => b.toJson()).toList(),
      };
}

class ActivityDay {
  const ActivityDay({
    required this.date,
    required this.count,
    required this.sessions,
    required this.handoffs,
    required this.taskEvents,
  });

  final String date;
  final int count;
  final int sessions;
  final int handoffs;
  final int taskEvents;

  factory ActivityDay.fromJson(Map<String, dynamic> json) {
    return ActivityDay(
      date: _asString(json['date']),
      count: _asInt(json['count']),
      sessions: _asInt(json['sessions']),
      handoffs: _asInt(json['handoffs']),
      taskEvents: _asInt(json['task_events']),
    );
  }

  Map<String, dynamic> toJson() => {
        'date': date,
        'count': count,
        'sessions': sessions,
        'handoffs': handoffs,
        'task_events': taskEvents,
      };
}

class DashboardSummary {
  const DashboardSummary({
    required this.totalProjects,
    required this.onlineDevices,
    required this.totalDevices,
    required this.openTasks,
    required this.blockedTasks,
    required this.unreadNotifications,
  });

  final int totalProjects;
  final int onlineDevices;
  final int totalDevices;
  final int openTasks;
  final int blockedTasks;
  final int unreadNotifications;

  factory DashboardSummary.fromJson(Map<String, dynamic> json) {
    return DashboardSummary(
      totalProjects: _asInt(json['total_projects']),
      onlineDevices: _asInt(json['online_devices']),
      totalDevices: _asInt(json['total_devices']),
      openTasks: _asInt(json['open_tasks']),
      blockedTasks: _asInt(json['blocked_tasks']),
      unreadNotifications: _asInt(json['unread_notifications']),
    );
  }

  Map<String, dynamic> toJson() => {
        'total_projects': totalProjects,
        'online_devices': onlineDevices,
        'total_devices': totalDevices,
        'open_tasks': openTasks,
        'blocked_tasks': blockedTasks,
        'unread_notifications': unreadNotifications,
      };
}

class DashboardOverviewResponse {
  const DashboardOverviewResponse({
    required this.serverTime,
    required this.devices,
    required this.projects,
    required this.blockers,
    required this.activityHeatmap,
    required this.recentHandoffs,
    required this.summary,
  });

  final String serverTime;
  final List<Device> devices;
  final List<ProjectProgressCard> projects;
  final DashboardBlockers blockers;
  final List<ActivityDay> activityHeatmap;
  final List<HandoffSnapshot> recentHandoffs;
  final DashboardSummary summary;

  factory DashboardOverviewResponse.fromJson(Map<String, dynamic> json) {
    return DashboardOverviewResponse(
      serverTime: _asString(json['server_time']),
      devices: _asObjectList(json['devices'], Device.fromJson),
      projects: _asObjectList(json['projects'], ProjectProgressCard.fromJson),
      blockers: DashboardBlockers.fromJson(_asMap(json['blockers'])),
      activityHeatmap: _asObjectList(json['activity_heatmap'], ActivityDay.fromJson),
      recentHandoffs: _asObjectList(json['recent_handoffs'], HandoffSnapshot.fromJson),
      summary: DashboardSummary.fromJson(_asMap(json['summary'])),
    );
  }

  Map<String, dynamic> toJson() => {
        'server_time': serverTime,
        'devices': devices.map((d) => d.toJson()).toList(),
        'projects': projects.map((p) => p.toJson()).toList(),
        'blockers': blockers.toJson(),
        'activity_heatmap': activityHeatmap.map((a) => a.toJson()).toList(),
        'recent_handoffs': recentHandoffs.map((h) => h.toJson()).toList(),
        'summary': summary.toJson(),
      };
}

class AgentSession {
  const AgentSession({
    required this.id,
    required this.externalSessionId,
    required this.deviceId,
    required this.projectId,
    required this.agentType,
    required this.localPath,
    required this.title,
    required this.rawBlobPath,
    required this.rawSizeBytes,
    required this.compressedSizeBytes,
    required this.messageCount,
    required this.redactionCount,
    required this.startedAt,
    required this.lastActiveAt,
    required this.createdAt,
    required this.updatedAt,
  });

  final String id;
  final String externalSessionId;
  final String deviceId;
  final String projectId;
  final String agentType;
  final String localPath;
  final String title;
  final String rawBlobPath;
  final int rawSizeBytes;
  final int compressedSizeBytes;
  final int messageCount;
  final int redactionCount;
  final String startedAt;
  final String lastActiveAt;
  final String createdAt;
  final String updatedAt;

  factory AgentSession.fromJson(Map<String, dynamic> json) {
    return AgentSession(
      id: _asString(json['id']),
      externalSessionId: _asString(json['external_session_id']),
      deviceId: _asString(json['device_id']),
      projectId: _asString(json['project_id']),
      agentType: _asString(json['agent_type']),
      localPath: _asString(json['local_path']),
      title: _asString(json['title']),
      rawBlobPath: _asString(json['raw_blob_path']),
      rawSizeBytes: _asInt(json['raw_size_bytes']),
      compressedSizeBytes: _asInt(json['compressed_size_bytes']),
      messageCount: _asInt(json['message_count']),
      redactionCount: _asInt(json['redaction_count']),
      startedAt: _asString(json['started_at']),
      lastActiveAt: _asString(json['last_active_at']),
      createdAt: _asString(json['created_at']),
      updatedAt: _asString(json['updated_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'external_session_id': externalSessionId,
        'device_id': deviceId,
        'project_id': projectId,
        'agent_type': agentType,
        'local_path': localPath,
        'title': title,
        'raw_blob_path': rawBlobPath,
        'raw_size_bytes': rawSizeBytes,
        'compressed_size_bytes': compressedSizeBytes,
        'message_count': messageCount,
        'redaction_count': redactionCount,
        'started_at': startedAt,
        'last_active_at': lastActiveAt,
        'created_at': createdAt,
        'updated_at': updatedAt,
      };
}

class SessionMessage {
  const SessionMessage({
    required this.id,
    required this.sessionId,
    required this.seq,
    required this.role,
    required this.contentText,
    required this.toolName,
    required this.toolSummary,
    required this.isCollapsed,
    required this.timestamp,
  });

  final String id;
  final String sessionId;
  final int seq;
  final String role;
  final String contentText;
  final String toolName;
  final String toolSummary;
  final bool isCollapsed;
  final String timestamp;

  bool get shouldDefaultCollapse =>
      role == 'tool' || isCollapsed || (toolName.isNotEmpty && contentText.length > 260);

  factory SessionMessage.fromJson(Map<String, dynamic> json) {
    return SessionMessage(
      id: _asString(json['id']),
      sessionId: _asString(json['session_id']),
      seq: _asInt(json['seq']),
      role: _asString(json['role'], 'assistant'),
      contentText: _asString(json['content_text']),
      toolName: _asString(json['tool_name']),
      toolSummary: _asString(json['tool_summary']),
      isCollapsed: _asBool(json['is_collapsed']),
      timestamp: _asString(json['timestamp']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'session_id': sessionId,
        'seq': seq,
        'role': role,
        'content_text': contentText,
        'tool_name': toolName,
        'tool_summary': toolSummary,
        'is_collapsed': isCollapsed,
        'timestamp': timestamp,
      };
}

class NotificationEvent {
  const NotificationEvent({
    required this.id,
    required this.kind,
    required this.severity,
    required this.title,
    required this.body,
    required this.projectId,
    required this.deviceId,
    required this.entityType,
    required this.entityId,
    required this.isRead,
    this.readAt,
    required this.createdAt,
  });

  final String id;
  final String kind;
  final String severity;
  final String title;
  final String body;
  final String projectId;
  final String deviceId;
  final String entityType;
  final String entityId;
  final bool isRead;
  final String? readAt;
  final String createdAt;

  factory NotificationEvent.fromJson(Map<String, dynamic> json) {
    return NotificationEvent(
      id: _asString(json['id']),
      kind: _asString(json['kind']),
      severity: _asString(json['severity'], 'info'),
      title: _asString(json['title']),
      body: _asString(json['body']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      entityType: _asString(json['entity_type']),
      entityId: _asString(json['entity_id']),
      isRead: _asBool(json['is_read']),
      readAt: _asOptString(json['read_at']),
      createdAt: _asString(json['created_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'id': id,
        'kind': kind,
        'severity': severity,
        'title': title,
        'body': body,
        'project_id': projectId,
        'device_id': deviceId,
        'entity_type': entityType,
        'entity_id': entityId,
        'is_read': isRead,
        if (readAt != null) 'read_at': readAt,
        'created_at': createdAt,
      };
}

class NotificationsResponse {
  const NotificationsResponse({
    required this.notifications,
    required this.unreadCount,
  });

  final List<NotificationEvent> notifications;
  final int unreadCount;

  factory NotificationsResponse.fromJson(Map<String, dynamic> json) {
    return NotificationsResponse(
      notifications: _asObjectList(json['notifications'], NotificationEvent.fromJson),
      unreadCount: _asInt(json['unread_count']),
    );
  }

  Map<String, dynamic> toJson() => {
        'notifications': notifications.map((n) => n.toJson()).toList(),
        'unread_count': unreadCount,
      };
}

class SessionSearchHit {
  const SessionSearchHit({
    required this.sessionId,
    required this.messageId,
    required this.seq,
    required this.projectId,
    required this.deviceId,
    required this.agentType,
    required this.role,
    required this.snippet,
    required this.timestamp,
  });

  final String sessionId;
  final String messageId;
  final int seq;
  final String projectId;
  final String deviceId;
  final String agentType;
  final String role;
  final String snippet;
  final String timestamp;

  factory SessionSearchHit.fromJson(Map<String, dynamic> json) {
    return SessionSearchHit(
      sessionId: _asString(json['session_id']),
      messageId: _asString(json['message_id']),
      seq: _asInt(json['seq']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      agentType: _asString(json['agent_type']),
      role: _asString(json['role']),
      snippet: _asString(json['snippet']),
      timestamp: _asString(json['timestamp']),
    );
  }

  Map<String, dynamic> toJson() => {
        'session_id': sessionId,
        'message_id': messageId,
        'seq': seq,
        'project_id': projectId,
        'device_id': deviceId,
        'agent_type': agentType,
        'role': role,
        'snippet': snippet,
        'timestamp': timestamp,
      };
}

class HandoffSearchHit {
  const HandoffSearchHit({
    required this.handoffId,
    required this.projectId,
    required this.deviceId,
    required this.agentType,
    required this.source,
    required this.summary,
    required this.snippet,
    required this.createdAt,
  });

  final String handoffId;
  final String projectId;
  final String deviceId;
  final String agentType;
  final String source;
  final String summary;
  final String snippet;
  final String createdAt;

  factory HandoffSearchHit.fromJson(Map<String, dynamic> json) {
    return HandoffSearchHit(
      handoffId: _asString(json['handoff_id']),
      projectId: _asString(json['project_id']),
      deviceId: _asString(json['device_id']),
      agentType: _asString(json['agent_type']),
      source: _asString(json['source']),
      summary: _asString(json['summary']),
      snippet: _asString(json['snippet']),
      createdAt: _asString(json['created_at']),
    );
  }

  Map<String, dynamic> toJson() => {
        'handoff_id': handoffId,
        'project_id': projectId,
        'device_id': deviceId,
        'agent_type': agentType,
        'source': source,
        'summary': summary,
        'snippet': snippet,
        'created_at': createdAt,
      };
}

class KBSearchHit {
  const KBSearchHit({
    required this.chunkId,
    required this.ownerType,
    required this.ownerId,
    this.projectId,
    required this.title,
    required this.sourceType,
    this.headingPath,
    required this.snippet,
    required this.score,
  });

  final String chunkId;
  final String ownerType;
  final String ownerId;
  final String? projectId;
  final String title;
  final String sourceType;
  final String? headingPath;
  final String snippet;
  final double score;

  factory KBSearchHit.fromJson(Map<String, dynamic> json) {
    return KBSearchHit(
      chunkId: _asString(json['chunk_id']),
      ownerType: _asString(json['owner_type']),
      ownerId: _asString(json['owner_id']),
      projectId: _asOptString(json['project_id']),
      title: _asString(json['title']),
      sourceType: _asString(json['source_type']),
      headingPath: _asOptString(json['heading_path']),
      snippet: _asString(json['snippet']),
      score: _asDouble(json['score']),
    );
  }

  Map<String, dynamic> toJson() => {
        'chunk_id': chunkId,
        'owner_type': ownerType,
        'owner_id': ownerId,
        if (projectId != null) 'project_id': projectId,
        'title': title,
        'source_type': sourceType,
        if (headingPath != null) 'heading_path': headingPath,
        'snippet': snippet,
        'score': score,
      };
}

class SearchResponse {
  const SearchResponse({
    required this.query,
    required this.sessionHits,
    required this.handoffHits,
    required this.kbHits,
  });

  final String query;
  final List<SessionSearchHit> sessionHits;
  final List<HandoffSearchHit> handoffHits;
  final List<KBSearchHit> kbHits;

  bool get isEmpty => sessionHits.isEmpty && handoffHits.isEmpty && kbHits.isEmpty;

  factory SearchResponse.fromJson(Map<String, dynamic> json) {
    return SearchResponse(
      query: _asString(json['query']),
      sessionHits: _asObjectList(json['session_hits'], SessionSearchHit.fromJson),
      handoffHits: _asObjectList(json['handoff_hits'], HandoffSearchHit.fromJson),
      kbHits: _asObjectList(json['kb_hits'], KBSearchHit.fromJson),
    );
  }

  Map<String, dynamic> toJson() => {
        'query': query,
        'session_hits': sessionHits.map((h) => h.toJson()).toList(),
        'handoff_hits': handoffHits.map((h) => h.toJson()).toList(),
        'kb_hits': kbHits.map((h) => h.toJson()).toList(),
      };
}

class OfflineQueuedTask {
  const OfflineQueuedTask({
    required this.localId,
    required this.projectId,
    required this.title,
    required this.priority,
    required this.description,
    required this.createdAt,
    this.retryCount = 0,
    this.lastError = '',
  });

  final String localId;
  final String projectId;
  final String title;
  final String priority;
  final String description;
  final String createdAt;
  final int retryCount;
  final String lastError;

  OfflineQueuedTask copyWith({
    int? retryCount,
    String? lastError,
  }) {
    return OfflineQueuedTask(
      localId: localId,
      projectId: projectId,
      title: title,
      priority: priority,
      description: description,
      createdAt: createdAt,
      retryCount: retryCount ?? this.retryCount,
      lastError: lastError ?? this.lastError,
    );
  }

  factory OfflineQueuedTask.fromMap(Map<String, dynamic> map) {
    return OfflineQueuedTask(
      localId: _asString(map['local_id']),
      projectId: _asString(map['project_id']),
      title: _asString(map['title']),
      priority: _asString(map['priority'], 'p2'),
      description: _asString(map['description']),
      createdAt: _asString(map['created_at']),
      retryCount: _asInt(map['retry_count']),
      lastError: _asString(map['last_error']),
    );
  }

  Map<String, dynamic> toMap() => {
        'local_id': localId,
        'project_id': projectId,
        'title': title,
        'priority': priority,
        'description': description,
        'created_at': createdAt,
        'retry_count': retryCount,
        'last_error': lastError,
      };
}
