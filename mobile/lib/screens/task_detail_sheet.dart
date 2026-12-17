import 'package:flutter/material.dart';

import 'package:agentpulse_mobile/models/models.dart';
import 'package:agentpulse_mobile/services/api_client.dart';
import 'package:agentpulse_mobile/theme/app_theme.dart';

typedef SaveTaskChangesCallback = Future<Task> Function({
  required Task task,
  required String status,
  required int progressPct,
  String? note,
});

Future<Task?> showTaskDetailSheet(
  BuildContext context, {
  required Task task,
  Project? project,
  required SaveTaskChangesCallback onSave,
}) {
  return showModalBottomSheet<Task>(
    context: context,
    isScrollControlled: true,
    useSafeArea: true,
    showDragHandle: true,
    builder: (ctx) => TaskDetailSheet(
      task: task,
      project: project,
      onSave: onSave,
    ),
  );
}

class TaskDetailSheet extends StatefulWidget {
  const TaskDetailSheet({
    super.key,
    required this.task,
    this.project,
    required this.onSave,
  });

  final Task task;
  final Project? project;
  final SaveTaskChangesCallback onSave;

  @override
  State<TaskDetailSheet> createState() => _TaskDetailSheetState();
}

class _TaskDetailSheetState extends State<TaskDetailSheet> {
  static const List<String> _statuses = <String>[
    'todo',
    'in_progress',
    'blocked',
    'done',
  ];

  late String _selectedStatus;
  late int _progressPct;
  final TextEditingController _noteController = TextEditingController();
  bool _saving = false;
  String? _errorMessage;

  @override
  void initState() {
    super.initState();
    _selectedStatus = widget.task.status;
    _progressPct = widget.task.progressPct.clamp(0, 100);
  }

  @override
  void dispose() {
    _noteController.dispose();
    super.dispose();
  }

  bool get _hasChanges =>
      _selectedStatus != widget.task.status ||
      _progressPct != widget.task.progressPct ||
      _noteController.text.trim().isNotEmpty;

  Future<void> _confirmAndSave() async {
    final oldLabel = taskStatusLabel(widget.task.status);
    final newLabel = taskStatusLabel(_selectedStatus);

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) {
        return AlertDialog(
          title: const Text('确认保存任务状态变更'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('任务：${widget.task.title}'),
              const SizedBox(height: 8),
              Text('状态：$oldLabel → $newLabel'),
              Text('进度：${widget.task.progressPct}% → $_progressPct%'),
              Text('乐观锁版本：v${widget.task.version}'),
            ],
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(dialogContext).pop(false),
              child: const Text('取消'),
            ),
            FilledButton(
              key: const Key('task_detail_confirm_dialog_btn'),
              onPressed: () => Navigator.of(dialogContext).pop(true),
              child: const Text('确认保存'),
            ),
          ],
        );
      },
    );

    if (confirmed != true || !mounted) return;

    setState(() {
      _saving = true;
      _errorMessage = null;
    });

    try {
      final updated = await widget.onSave(
        task: widget.task,
        status: _selectedStatus,
        progressPct: _progressPct,
        note: _noteController.text.trim(),
      );
      if (!mounted) return;
      Navigator.of(context).pop(updated);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _errorMessage = e.isVersionConflict
            ? '检测到跨设备并发修改冲突 (VERSION_CONFLICT)，列表已自动刷新，请重新打开确认最新状态。'
            : e.message;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _errorMessage = '保存状态变更失败: $e';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final bottomInset = MediaQuery.of(context).viewInsets.bottom;
    final projectColor = parseHexColor(widget.project?.color, scheme.primary);
    final prioColor = priorityColor(widget.task.priority, scheme);

    return SingleChildScrollView(
      padding: EdgeInsets.fromLTRB(20, 4, 20, bottomInset + 24),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Wrap(
            spacing: 8,
            runSpacing: 6,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (widget.project != null)
                Chip(
                  avatar: CircleAvatar(radius: 5, backgroundColor: projectColor),
                  label: Text(widget.project!.name),
                  visualDensity: VisualDensity.compact,
                ),
              Chip(
                label: Text(
                  priorityLabel(widget.task.priority),
                  style: TextStyle(color: prioColor, fontWeight: FontWeight.w700),
                ),
                visualDensity: VisualDensity.compact,
              ),
              Chip(
                label: Text('v${widget.task.version}'),
                visualDensity: VisualDensity.compact,
              ),
            ],
          ),
          const SizedBox(height: 10),
          Text(
            widget.task.title,
            style: Theme.of(context).textTheme.titleLarge?.copyWith(
                  fontWeight: FontWeight.w700,
                ),
          ),
          if (widget.task.description.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              widget.task.description,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
            ),
          ],
          if (widget.task.startDate.isNotEmpty || widget.task.dueDate.isNotEmpty) ...[
            const SizedBox(height: 10),
            Row(
              children: [
                Icon(Icons.calendar_today_outlined, size: 15, color: scheme.onSurfaceVariant),
                const SizedBox(width: 6),
                Text(
                  '${widget.task.startDate.isEmpty ? '未设开始' : widget.task.startDate}  →  ${widget.task.dueDate.isEmpty ? '未设截止' : widget.task.dueDate}',
                  style: Theme.of(context).textTheme.bodySmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                ),
              ],
            ),
          ],
          const Divider(height: 28),
          Text(
            '显式状态切换（防误触）',
            style: Theme.of(context).textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w700,
                ),
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: _statuses.map((status) {
              final selected = _selectedStatus == status;
              final statusColor = taskStatusColor(status, scheme);
              return ChoiceChip(
                key: Key('task_detail_status_$status'),
                selected: selected,
                label: Text(
                  taskStatusLabel(status),
                  style: TextStyle(
                    fontWeight: FontWeight.w600,
                    color: selected ? scheme.onPrimaryContainer : statusColor,
                  ),
                ),
                onSelected: (_) {
                  setState(() {
                    _selectedStatus = status;
                    if (status == 'done' && _progressPct < 100) {
                      _progressPct = 100;
                    } else if (status == 'todo' && _progressPct == 100) {
                      _progressPct = 0;
                    }
                  });
                },
              );
            }).toList(),
          ),
          const SizedBox(height: 16),
          Row(
            children: [
              Text(
                '完成进度',
                style: Theme.of(context).textTheme.titleSmall?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
              ),
              const Spacer(),
              Text(
                '$_progressPct%',
                style: Theme.of(context).textTheme.titleSmall?.copyWith(
                      color: scheme.primary,
                      fontWeight: FontWeight.w700,
                    ),
              ),
            ],
          ),
          Slider(
            key: const Key('task_detail_progress_slider'),
            value: _progressPct.toDouble(),
            min: 0,
            max: 100,
            divisions: 20,
            label: '$_progressPct%',
            onChanged: (value) {
              setState(() {
                _progressPct = value.round();
              });
            },
          ),
          const SizedBox(height: 8),
          TextField(
            controller: _noteController,
            onChanged: (_) => setState(() {}),
            decoration: const InputDecoration(
              labelText: '变更说明（可选）',
              hintText: '例如：已在移动端确认阻塞已解除',
            ),
          ),
          if (_errorMessage != null) ...[
            const SizedBox(height: 12),
            Container(
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: scheme.errorContainer,
                borderRadius: BorderRadius.circular(10),
              ),
              child: Text(
                _errorMessage!,
                style: Theme.of(context).textTheme.bodySmall?.copyWith(
                      color: scheme.onErrorContainer,
                    ),
              ),
            ),
          ],
          const SizedBox(height: 18),
          FilledButton.icon(
            key: const Key('task_detail_save_btn'),
            onPressed: (_saving || !_hasChanges) ? null : _confirmAndSave,
            icon: _saving
                ? const SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: Colors.white,
                    ),
                  )
                : const Icon(Icons.verified_outlined),
            label: const Text('保存状态变更'),
          ),
        ],
      ),
    );
  }
}
