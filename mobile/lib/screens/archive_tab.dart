import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/screens/session_reader_screen.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

class ArchiveTab extends StatefulWidget {
  const ArchiveTab({
    super.key,
    required this.controller,
  });

  final AppController controller;

  @override
  State<ArchiveTab> createState() => _ArchiveTabState();
}

class _ArchiveTabState extends State<ArchiveTab> {
  static const List<({String? value, String label})> _agentFilters = [
    (value: null, label: '全部 Agent'),
    (value: 'antigravity', label: 'AGY'),
    (value: 'claude_code', label: 'Claude Code'),
    (value: 'codex', label: 'Codex'),
  ];

  final TextEditingController _searchController = TextEditingController();
  String? _selectedAgentType;
  bool _searching = false;
  SearchResponse? _searchResult;
  String? _searchError;

  @override
  void dispose() {
    _searchController.dispose();
    super.dispose();
  }

  Future<void> _executeSearch() async {
    final query = _searchController.text.trim();
    if (query.isEmpty) {
      setState(() {
        _searchResult = null;
        _searchError = null;
      });
      return;
    }

    setState(() {
      _searching = true;
      _searchError = null;
    });

    try {
      final resp = await widget.controller.searchArchive(
        query: query,
        agentType: _selectedAgentType,
      );
      if (!mounted) return;
      setState(() {
        _searchResult = resp;
        _searching = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _searching = false;
        _searchError = '跨设备搜索失败: $e';
      });
    }
  }

  void _openSessionReader({
    required String sessionId,
    AgentSession? session,
    int? highlightSeq,
  }) {
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => SessionReaderScreen(
          sessionId: sessionId,
          session: session,
          initialHighlightSeq: highlightSeq,
          loadMessages: widget.controller.loadSessionMessages,
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final projectMap = widget.controller.projectMap;
    final deviceMap = widget.controller.deviceMap;
    final sessionById = <String, AgentSession>{
      for (final s in widget.controller.sessions) s.id: s,
    };

    final filteredSessions = widget.controller.sessions.where((session) {
      if (_selectedAgentType != null && session.agentType != _selectedAgentType) {
        return false;
      }
      return true;
    }).toList();

    final isSearchMode = _searchController.text.trim().isNotEmpty && _searchResult != null;

    return RefreshIndicator(
      onRefresh: widget.controller.refreshAll,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 96),
        children: [
          TextField(
            controller: _searchController,
            textInputAction: TextInputAction.search,
            onSubmitted: (_) => _executeSearch(),
            decoration: InputDecoration(
              hintText: 'FTS5 跨设备全文检索对话与交接...',
              prefixIcon: const Icon(Icons.search),
              suffixIcon: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (_searchController.text.isNotEmpty)
                    IconButton(
                      tooltip: '清除',
                      icon: const Icon(Icons.clear, size: 18),
                      onPressed: () {
                        _searchController.clear();
                        setState(() {
                          _searchResult = null;
                          _searchError = null;
                        });
                      },
                    ),
                  IconButton(
                    tooltip: '搜索',
                    icon: const Icon(Icons.arrow_forward),
                    onPressed: _executeSearch,
                  ),
                ],
              ),
            ),
            onChanged: (value) {
              if (value.trim().isEmpty && _searchResult != null) {
                setState(() {
                  _searchResult = null;
                  _searchError = null;
                });
              } else {
                setState(() {});
              }
            },
          ),
          const SizedBox(height: 10),
          SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: Row(
              children: _agentFilters.map((filter) {
                return Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: FilterChip(
                    selected: _selectedAgentType == filter.value,
                    label: Text(filter.label),
                    onSelected: (_) {
                      setState(() {
                        _selectedAgentType = filter.value;
                      });
                      if (_searchController.text.trim().isNotEmpty) {
                        _executeSearch();
                      }
                    },
                  ),
                );
              }).toList(),
            ),
          ),
          const SizedBox(height: 12),
          if (_searching)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 32),
              child: Center(child: CircularProgressIndicator()),
            )
          else if (_searchError != null)
            Card(
              color: scheme.errorContainer,
              child: Padding(
                padding: const EdgeInsets.all(14),
                child: Text(
                  _searchError!,
                  style: TextStyle(color: scheme.onErrorContainer),
                ),
              ),
            )
          else if (isSearchMode) ...[
            if (_searchResult!.isEmpty)
              Card(
                child: Padding(
                  padding: const EdgeInsets.all(24),
                  child: Text(
                    '未检索到与「${_searchResult!.query}」匹配的对话或交接记录。',
                    textAlign: TextAlign.center,
                    style: Theme.of(context).textTheme.bodySmall?.copyWith(
                          color: scheme.onSurfaceVariant,
                        ),
                  ),
                ),
              )
            else ...[
              if (_searchResult!.sessionHits.isNotEmpty) ...[
                Text(
                  '对话消息命中 (${_searchResult!.sessionHits.length})',
                  style: Theme.of(context).textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
                const SizedBox(height: 8),
                ..._searchResult!.sessionHits.map((hit) {
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: Card(
                      clipBehavior: Clip.antiAlias,
                      child: InkWell(
                        onTap: () => _openSessionReader(
                          sessionId: hit.sessionId,
                          session: sessionById[hit.sessionId],
                          highlightSeq: hit.seq,
                        ),
                        child: Padding(
                          padding: const EdgeInsets.all(12),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Row(
                                children: [
                                  Chip(
                                    label: Text(agentDisplayName(hit.agentType)),
                                    visualDensity: VisualDensity.compact,
                                  ),
                                  const SizedBox(width: 6),
                                  Text(
                                    '第 #${hit.seq} 轮 · ${hit.role}',
                                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                          color: scheme.primary,
                                          fontWeight: FontWeight.w600,
                                        ),
                                  ),
                                  const Spacer(),
                                  Text(
                                    formatDisplayTimestamp(hit.timestamp),
                                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                          color: scheme.onSurfaceVariant,
                                        ),
                                  ),
                                ],
                              ),
                              const SizedBox(height: 6),
                              Text(
                                hit.snippet,
                                maxLines: 3,
                                overflow: TextOverflow.ellipsis,
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  );
                }),
              ],
              if (_searchResult!.handoffHits.isNotEmpty) ...[
                const SizedBox(height: 12),
                Text(
                  '交接摘要命中 (${_searchResult!.handoffHits.length})',
                  style: Theme.of(context).textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
                const SizedBox(height: 8),
                ..._searchResult!.handoffHits.map((hit) {
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: Card(
                      child: ListTile(
                        title: Text(hit.summary),
                        subtitle: Text(hit.snippet, maxLines: 2, overflow: TextOverflow.ellipsis),
                        trailing: Text(
                          agentDisplayName(hit.agentType),
                          style: Theme.of(context).textTheme.labelSmall,
                        ),
                      ),
                    ),
                  );
                }),
              ],
              if (_searchResult!.kbHits.isNotEmpty) ...[
                const SizedBox(height: 12),
                Text(
                  '知识库命中 (${_searchResult!.kbHits.length})',
                  style: Theme.of(context).textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                ),
                const SizedBox(height: 8),
                ..._searchResult!.kbHits.map((hit) {
                  return Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: Card(
                      child: ListTile(
                        title: Text(hit.title),
                        subtitle: Text(
                          '${hit.headingPath != null ? '${hit.headingPath} · ' : ''}${hit.snippet}',
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        ),
                        trailing: Text(
                          hit.sourceType,
                          style: Theme.of(context).textTheme.labelSmall,
                        ),
                      ),
                    ),
                  );
                }),
              ],
            ],
          ] else if (filteredSessions.isEmpty)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(24),
                child: Column(
                  children: [
                    Icon(Icons.forum_outlined, size: 42, color: scheme.outline),
                    const SizedBox(height: 8),
                    Text(
                      '暂无已备份的 Agent 对话记录。',
                      style: Theme.of(context).textTheme.bodySmall?.copyWith(
                            color: scheme.onSurfaceVariant,
                          ),
                    ),
                  ],
                ),
              ),
            )
          else
            ...filteredSessions.map((session) {
              final project = projectMap[session.projectId];
              final device = deviceMap[session.deviceId];
              final projColor = parseHexColor(project?.color, scheme.primary);

              return Padding(
                padding: const EdgeInsets.only(bottom: 10),
                child: Card(
                  clipBehavior: Clip.antiAlias,
                  child: InkWell(
                    onTap: () => _openSessionReader(
                      sessionId: session.id,
                      session: session,
                    ),
                    child: Padding(
                      padding: const EdgeInsets.all(14),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Container(
                                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                                decoration: BoxDecoration(
                                  color: scheme.secondaryContainer,
                                  borderRadius: BorderRadius.circular(8),
                                ),
                                child: Text(
                                  agentDisplayName(session.agentType),
                                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                        color: scheme.onSecondaryContainer,
                                        fontWeight: FontWeight.w700,
                                      ),
                                ),
                              ),
                              const SizedBox(width: 8),
                              if (project != null)
                                Expanded(
                                  child: Row(
                                    children: [
                                      CircleAvatar(radius: 4, backgroundColor: projColor),
                                      const SizedBox(width: 5),
                                      Expanded(
                                        child: Text(
                                          project.name,
                                          maxLines: 1,
                                          overflow: TextOverflow.ellipsis,
                                          style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                                color: scheme.onSurfaceVariant,
                                              ),
                                        ),
                                      ),
                                    ],
                                  ),
                                )
                              else
                                const Spacer(),
                              Text(
                                formatDisplayTimestamp(session.lastActiveAt),
                                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                      color: scheme.onSurfaceVariant,
                                    ),
                              ),
                            ],
                          ),
                          const SizedBox(height: 8),
                          Text(
                            session.title.isNotEmpty
                                ? session.title
                                : session.externalSessionId,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: Theme.of(context).textTheme.titleSmall?.copyWith(
                                  fontWeight: FontWeight.w700,
                                ),
                          ),
                          const SizedBox(height: 8),
                          Row(
                            children: [
                              Icon(Icons.chat_bubble_outline, size: 14, color: scheme.onSurfaceVariant),
                              const SizedBox(width: 4),
                              Text(
                                '${session.messageCount} 轮对话',
                                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                      color: scheme.onSurfaceVariant,
                                    ),
                              ),
                              const SizedBox(width: 12),
                              if (device != null) ...[
                                Icon(osIconData(device.os), size: 14, color: scheme.onSurfaceVariant),
                                const SizedBox(width: 4),
                                Text(
                                  device.name,
                                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                        color: scheme.onSurfaceVariant,
                                      ),
                                ),
                              ],
                              const Spacer(),
                              if (session.redactionCount > 0)
                                Row(
                                  children: [
                                    const Icon(
                                      Icons.verified_user_outlined,
                                      size: 14,
                                      color: Color(0xFF16A34A),
                                    ),
                                    const SizedBox(width: 3),
                                    Text(
                                      '脱敏 ${session.redactionCount}',
                                      style: Theme.of(context).textTheme.labelSmall?.copyWith(
                                            color: const Color(0xFF16A34A),
                                            fontWeight: FontWeight.w600,
                                          ),
                                    ),
                                  ],
                                ),
                            ],
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              );
            }),
        ],
      ),
    );
  }
}
