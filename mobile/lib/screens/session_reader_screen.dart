import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

class SessionReaderScreen extends StatefulWidget {
  const SessionReaderScreen({
    super.key,
    required this.sessionId,
    required this.loadMessages,
    this.session,
    this.initialHighlightSeq,
  });

  final String sessionId;
  final Future<List<SessionMessage>> Function(String sessionId) loadMessages;
  final AgentSession? session;
  final int? initialHighlightSeq;

  @override
  State<SessionReaderScreen> createState() => _SessionReaderScreenState();
}

class _SessionReaderScreenState extends State<SessionReaderScreen> {
  final Set<String> _expandedToolMessageIds = <String>{};
  final GlobalKey _highlightedKey = GlobalKey();

  List<SessionMessage> _messages = const <SessionMessage>[];
  bool _loading = true;
  String? _errorText;
  bool _didAutoScroll = false;

  @override
  void initState() {
    super.initState();
    _fetchMessages();
  }

  Future<void> _fetchMessages() async {
    setState(() {
      _loading = true;
      _errorText = null;
    });
    try {
      final list = await widget.loadMessages(widget.sessionId);
      if (!mounted) return;
      setState(() {
        _messages = list;
        _loading = false;
        // Automatically expand the highlighted search hit even if it's a tool message.
        if (widget.initialHighlightSeq != null) {
          for (final msg in list) {
            if (msg.seq == widget.initialHighlightSeq) {
              _expandedToolMessageIds.add(msg.id);
            }
          }
        }
      });
      _scheduleJumpToHighlight();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _errorText = '加载对话记录失败: $e';
      });
    }
  }

  void _scheduleJumpToHighlight() {
    if (widget.initialHighlightSeq == null || _didAutoScroll) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final ctx = _highlightedKey.currentContext;
      if (ctx != null) {
        _didAutoScroll = true;
        Scrollable.ensureVisible(
          ctx,
          duration: const Duration(milliseconds: 350),
          curve: Curves.easeOutCubic,
          alignment: 0.15,
        );
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final title = (widget.session?.title ?? '').isNotEmpty
        ? widget.session!.title
        : 'Agent 对话档案';

    return Scaffold(
      appBar: AppBar(
        title: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: Theme.of(context).textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w700,
                  ),
            ),
            if (widget.session != null)
              Text(
                '${agentDisplayName(widget.session!.agentType)} · ${widget.session!.messageCount} 轮 · 已脱敏 ${widget.session!.redactionCount} 处',
                style: Theme.of(context).textTheme.labelSmall?.copyWith(
                      color: scheme.onSurfaceVariant,
                    ),
              ),
          ],
        ),
        actions: [
          IconButton(
            tooltip: '刷新消息',
            onPressed: _loading ? null : _fetchMessages,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _errorText != null
              ? Center(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(Icons.error_outline, size: 40, color: scheme.error),
                        const SizedBox(height: 8),
                        Text(_errorText!, textAlign: TextAlign.center),
                        const SizedBox(height: 12),
                        FilledButton(
                          onPressed: _fetchMessages,
                          child: const Text('重试'),
                        ),
                      ],
                    ),
                  ),
                )
              : _messages.isEmpty
                  ? const Center(child: Text('该会话暂无可展示的脱敏消息记录。'))
                  : SingleChildScrollView(
                      padding: const EdgeInsets.fromLTRB(16, 12, 16, 36),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          if (widget.initialHighlightSeq != null)
                            Padding(
                              padding: const EdgeInsets.only(bottom: 12),
                              child: Container(
                                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                                decoration: BoxDecoration(
                                  color: scheme.tertiaryContainer,
                                  borderRadius: BorderRadius.circular(10),
                                ),
                                child: Row(
                                  children: [
                                    Icon(Icons.my_location, size: 16, color: scheme.onTertiaryContainer),
                                    const SizedBox(width: 8),
                                    Text(
                                      '已定位到搜索命中的第 #${widget.initialHighlightSeq} 轮消息',
                                      style: Theme.of(context).textTheme.labelMedium?.copyWith(
                                            color: scheme.onTertiaryContainer,
                                            fontWeight: FontWeight.w600,
                                          ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ..._messages.map((msg) {
                            final isHighlighted = widget.initialHighlightSeq != null &&
                                msg.seq == widget.initialHighlightSeq;
                            final isCollapsible = msg.shouldDefaultCollapse;
                            final isExpanded = !isCollapsible ||
                                _expandedToolMessageIds.contains(msg.id);

                            return Padding(
                              key: isHighlighted ? _highlightedKey : ValueKey<String>(msg.id),
                              padding: const EdgeInsets.only(bottom: 10),
                              child: _SessionMessageCard(
                                message: msg,
                                isHighlighted: isHighlighted,
                                isCollapsible: isCollapsible,
                                isExpanded: isExpanded,
                                onToggleExpand: () {
                                  setState(() {
                                    if (_expandedToolMessageIds.contains(msg.id)) {
                                      _expandedToolMessageIds.remove(msg.id);
                                    } else {
                                      _expandedToolMessageIds.add(msg.id);
                                    }
                                  });
                                },
                              ),
                            );
                          }),
                        ],
                      ),
                    ),
    );
  }
}

class _SessionMessageCard extends StatelessWidget {
  const _SessionMessageCard({
    required this.message,
    required this.isHighlighted,
    required this.isCollapsible,
    required this.isExpanded,
    required this.onToggleExpand,
  });

  final SessionMessage message;
  final bool isHighlighted;
  final bool isCollapsible;
  final bool isExpanded;
  final VoidCallback onToggleExpand;

  String _roleLabel(String role) {
    switch (role) {
      case 'user':
        return 'User';
      case 'assistant':
        return 'Assistant';
      case 'tool':
        return message.toolName.isNotEmpty ? 'Tool · ${message.toolName}' : 'Tool Output';
      case 'system':
      default:
        return 'System';
    }
  }

  Color _roleColor(String role, ColorScheme scheme) {
    switch (role) {
      case 'user':
        return scheme.primary;
      case 'assistant':
        return const Color(0xFF0D9488);
      case 'tool':
        return const Color(0xFFD97706);
      default:
        return scheme.outline;
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final roleColor = _roleColor(message.role, scheme);
    final bgColor = message.role == 'user'
        ? scheme.primaryContainer.withOpacity(0.28)
        : message.role == 'tool'
            ? scheme.surfaceContainerHighest.withOpacity(0.5)
            : scheme.surface;

    return Card(
      color: bgColor,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(14),
        side: BorderSide(
          color: isHighlighted ? scheme.tertiary : scheme.outlineVariant.withOpacity(0.6),
          width: isHighlighted ? 2 : 1,
        ),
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
                    color: roleColor.withOpacity(0.15),
                    borderRadius: BorderRadius.circular(8),
                  ),
                  child: Text(
                    _roleLabel(message.role),
                    style: Theme.of(context).textTheme.labelSmall?.copyWith(
                          color: roleColor,
                          fontWeight: FontWeight.w700,
                        ),
                  ),
                ),
                const SizedBox(width: 8),
                Text(
                  '#${message.seq}',
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
                const Spacer(),
                Text(
                  formatDisplayTimestamp(message.timestamp),
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
              ],
            ),
            const SizedBox(height: 10),
            if (isCollapsible && !isExpanded) ...[
              Text(
                message.toolSummary.isNotEmpty
                    ? message.toolSummary
                    : '工具调用输出已默认折叠（共 ${message.contentText.length} 字符）',
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: Theme.of(context).textTheme.bodySmall?.copyWith(
                      color: scheme.onSurfaceVariant,
                    ),
              ),
              const SizedBox(height: 6),
              TextButton.icon(
                onPressed: onToggleExpand,
                icon: const Icon(Icons.unfold_more, size: 16),
                label: const Text('展开工具输出'),
              ),
            ] else ...[
              SelectableText(
                message.contentText.isNotEmpty ? message.contentText : message.toolSummary,
                style: message.role == 'tool'
                    ? Theme.of(context).textTheme.bodySmall?.copyWith(
                          fontFamily: 'monospace',
                          height: 1.45,
                        )
                    : Theme.of(context).textTheme.bodyMedium?.copyWith(height: 1.5),
              ),
              if (isCollapsible) ...[
                const SizedBox(height: 6),
                TextButton.icon(
                  onPressed: onToggleExpand,
                  icon: const Icon(Icons.unfold_less, size: 16),
                  label: const Text('收起工具输出'),
                ),
              ],
            ],
          ],
        ),
      ),
    );
  }
}
