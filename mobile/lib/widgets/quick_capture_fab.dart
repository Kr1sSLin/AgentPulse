import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/state/app_controller.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

typedef QuickCaptureSubmit = Future<QuickCaptureOutcome> Function({
  required String projectId,
  required String title,
  required String priority,
  String description,
});

class QuickCaptureFab extends StatelessWidget {
  const QuickCaptureFab({
    super.key,
    required this.projects,
    required this.onSubmit,
    this.isOffline = false,
  });

  final List<Project> projects;
  final QuickCaptureSubmit onSubmit;
  final bool isOffline;

  Future<void> _openSheet(BuildContext context) async {
    final outcome = await showModalBottomSheet<QuickCaptureOutcome>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      showDragHandle: true,
      builder: (ctx) => QuickCaptureSheet(
        projects: projects,
        onSubmit: onSubmit,
        isOffline: isOffline,
      ),
    );
    if (outcome == null || !context.mounted) return;
    final msg = outcome.queuedOffline
        ? '网络暂不可用，已离线暂存至本地队列，恢复联网后自动同步'
        : '已保存待办：${outcome.createdTask?.title ?? ''}';
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(msg)),
    );
  }

  @override
  Widget build(BuildContext context) {
    return FloatingActionButton.extended(
      key: const Key('quick_capture_fab'),
      onPressed: () => _openSheet(context),
      icon: const Icon(Icons.bolt),
      label: const Text('快捷录入'),
    );
  }
}

class QuickCaptureSheet extends StatefulWidget {
  const QuickCaptureSheet({
    super.key,
    required this.projects,
    required this.onSubmit,
    this.isOffline = false,
  });

  final List<Project> projects;
  final QuickCaptureSubmit onSubmit;
  final bool isOffline;

  @override
  State<QuickCaptureSheet> createState() => _QuickCaptureSheetState();
}

class _QuickCaptureSheetState extends State<QuickCaptureSheet> {
  static const List<String> _priorities = <String>['p0', 'p1', 'p2', 'p3'];

  final TextEditingController _titleController = TextEditingController();
  final TextEditingController _descController = TextEditingController();

  late String _selectedProjectId;
  String _selectedPriority = 'p2';
  bool _showDescription = false;
  bool _saving = false;
  String? _errorText;

  @override
  void initState() {
    super.initState();
    _selectedProjectId =
        widget.projects.isNotEmpty ? widget.projects.first.id : '';
  }

  @override
  void dispose() {
    _titleController.dispose();
    _descController.dispose();
    super.dispose();
  }

  Future<void> _handleSave() async {
    final title = _titleController.text.trim();
    if (title.isEmpty) {
      setState(() {
        _errorText = '请输入待办或灵感标题';
      });
      return;
    }
    if (_selectedProjectId.isEmpty) {
      setState(() {
        _errorText = '请先在服务端创建至少一个项目';
      });
      return;
    }

    setState(() {
      _saving = true;
      _errorText = null;
    });

    try {
      final outcome = await widget.onSubmit(
        projectId: _selectedProjectId,
        title: title,
        priority: _selectedPriority,
        description: _descController.text.trim(),
      );
      if (!mounted) return;
      Navigator.of(context).pop(outcome);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _errorText = '保存失败: $e';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final bottomInset = MediaQuery.of(context).viewInsets.bottom;

    return Padding(
      padding: EdgeInsets.fromLTRB(20, 4, 20, bottomInset + 20),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(Icons.bolt, color: scheme.primary),
              const SizedBox(width: 8),
              Text(
                '3 秒快捷录入待办',
                style: Theme.of(context).textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w700,
                    ),
              ),
              const Spacer(),
              if (widget.isOffline)
                Chip(
                  avatar: Icon(Icons.cloud_off, size: 14, color: scheme.error),
                  label: const Text('离线队列'),
                  visualDensity: VisualDensity.compact,
                ),
            ],
          ),
          const SizedBox(height: 12),
          TextField(
            key: const Key('quick_capture_title_input'),
            controller: _titleController,
            autofocus: true,
            textInputAction: TextInputAction.done,
            onSubmitted: (_) => _handleSave(),
            decoration: const InputDecoration(
              hintText: '记录灵感、Bug 或下一步任务...',
              labelText: '任务标题',
            ),
          ),
          const SizedBox(height: 14),
          Text(
            '归属项目',
            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
          ),
          const SizedBox(height: 6),
          if (widget.projects.isEmpty)
            Text(
              '暂无缓存项目，联网同步后即可选择项目',
              style: Theme.of(context).textTheme.bodySmall?.copyWith(
                    color: scheme.error,
                  ),
            )
          else
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: widget.projects.map((project) {
                  final selected = project.id == _selectedProjectId;
                  final dotColor = parseHexColor(project.color, scheme.primary);
                  return Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: ChoiceChip(
                      selected: selected,
                      avatar: CircleAvatar(
                        radius: 5,
                        backgroundColor: dotColor,
                      ),
                      label: Text(project.name),
                      onSelected: (_) {
                        setState(() {
                          _selectedProjectId = project.id;
                        });
                      },
                    ),
                  );
                }).toList(),
              ),
            ),
          const SizedBox(height: 12),
          Text(
            '优先级',
            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 8,
            children: _priorities.map((prio) {
              final selected = _selectedPriority == prio;
              final pColor = priorityColor(prio, scheme);
              return ChoiceChip(
                key: Key('quick_capture_priority_$prio'),
                selected: selected,
                label: Text(
                  priorityLabel(prio),
                  style: TextStyle(
                    fontWeight: FontWeight.w600,
                    color: selected ? scheme.onPrimaryContainer : pColor,
                  ),
                ),
                onSelected: (_) {
                  setState(() {
                    _selectedPriority = prio;
                  });
                },
              );
            }).toList(),
          ),
          if (_showDescription) ...[
            const SizedBox(height: 12),
            TextField(
              controller: _descController,
              maxLines: 2,
              decoration: const InputDecoration(
                labelText: '补充说明（可选）',
                hintText: '上下文、相关分支或验收提示...',
              ),
            ),
          ],
          if (_errorText != null) ...[
            const SizedBox(height: 10),
            Text(
              _errorText!,
              style: Theme.of(context).textTheme.bodySmall?.copyWith(
                    color: scheme.error,
                  ),
            ),
          ],
          const SizedBox(height: 14),
          Row(
            children: [
              TextButton.icon(
                onPressed: () {
                  setState(() {
                    _showDescription = !_showDescription;
                  });
                },
                icon: Icon(_showDescription ? Icons.expand_less : Icons.notes),
                label: Text(_showDescription ? '收起备注' : '添加备注'),
              ),
              const Spacer(),
              FilledButton.icon(
                key: const Key('quick_capture_save_btn'),
                onPressed: _saving ? null : _handleSave,
                icon: _saving
                    ? const SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(
                          strokeWidth: 2,
                          color: Colors.white,
                        ),
                      )
                    : const Icon(Icons.check),
                label: Text(widget.isOffline ? '离线暂存' : '一键保存'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
