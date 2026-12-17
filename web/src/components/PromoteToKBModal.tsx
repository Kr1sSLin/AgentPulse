import React, { useEffect, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Sparkles, BookPlus } from 'lucide-react';
import type { Project } from '@shared/contracts';
import { promoteToKB } from '@/lib/api';
import { useApp } from '@/context/AppContext';
import { Modal } from './Modal';

export interface PromoteTarget {
  sessionId?: string;
  handoffId?: string;
  projectId?: string;
  defaultTitle: string;
  defaultContentMd: string;
  defaultTags?: string[];
}

interface PromoteToKBModalProps {
  target: PromoteTarget | null;
  projects: Project[];
  onClose: () => void;
}

export const PromoteToKBModal: React.FC<PromoteToKBModalProps> = ({
  target,
  projects,
  onClose,
}) => {
  const queryClient = useQueryClient();
  const { pushToast, navigateTo } = useApp();

  const [title, setTitle] = useState('');
  const [projectId, setProjectId] = useState('');
  const [tagsText, setTagsText] = useState('');
  const [useLLMDistill, setUseLLMDistill] = useState(false);
  const [contentMd, setContentMd] = useState('');

  useEffect(() => {
    if (!target) return;
    setTitle(target.defaultTitle);
    setProjectId(target.projectId ?? '');
    setTagsText((target.defaultTags ?? []).join(', '));
    setUseLLMDistill(false);
    setContentMd(target.defaultContentMd);
  }, [target]);

  const mutation = useMutation({
    mutationFn: promoteToKB,
    onSuccess: (doc) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-documents'] });
      pushToast('success', '已沉淀至个人知识库', `文档「${doc.title}」已切分入库`);
      onClose();
      navigateTo('kb', { kbTab: 'docs', kbDocId: doc.id });
    },
    onError: (err: Error) => {
      pushToast('error', '沉淀失败', err.message);
    },
  });

  if (!target) return null;

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const tags = tagsText
      .split(/[,，]/)
      .map((t) => t.trim())
      .filter(Boolean);
    mutation.mutate({
      session_id: target.sessionId,
      handoff_id: target.handoffId,
      project_id: projectId || undefined,
      title: title.trim() || target.defaultTitle,
      content_md: useLLMDistill ? undefined : contentMd,
      tags,
      use_llm_distill: useLLMDistill,
    });
  };

  return (
    <Modal
      open={Boolean(target)}
      onClose={onClose}
      title="沉淀为个人知识库文档"
      subtitle={
        target.sessionId
          ? `来源：Agent 对话会话 (${target.sessionId})`
          : `来源：跨设备交接卡片 (${target.handoffId})`
      }
      maxWidthClass="max-w-2xl"
      footer={
        <>
          <button type="button" onClick={onClose} className="ap-btn-secondary">
            取消
          </button>
          <button
            type="submit"
            form="promote-kb-form"
            disabled={mutation.isPending}
            className="ap-btn-primary"
          >
            {useLLMDistill ? <Sparkles className="h-4 w-4" /> : <BookPlus className="h-4 w-4" />}
            <span>{mutation.isPending ? '正在提炼入库...' : useLLMDistill ? 'AI 一键提炼并入库' : '保存至知识库'}</span>
          </button>
        </>
      }
    >
      <form id="promote-kb-form" onSubmit={handleSubmit} className="space-y-4">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              知识标题
            </label>
            <input
              type="text"
              required
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              className="ap-input"
              placeholder="例如：SQLite WAL 单连接池防死锁排查总结"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              归属项目（可选）
            </label>
            <select
              value={projectId}
              onChange={(e) => setProjectId(e.target.value)}
              className="ap-select w-full"
            >
              <option value="">全局知识（不限项目）</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div>
          <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
            标签（逗号分隔）
          </label>
          <input
            type="text"
            value={tagsText}
            onChange={(e) => setTagsText(e.target.value)}
            className="ap-input"
            placeholder="例如：go, sqlite, troubleshooting"
          />
        </div>

        <label className="flex cursor-pointer items-start gap-3 rounded-lg border border-sky-500/30 bg-sky-500/5 p-3">
          <input
            type="checkbox"
            checked={useLLMDistill}
            onChange={(e) => setUseLLMDistill(e.target.checked)}
            className="mt-0.5 h-4 w-4 rounded border-slate-400 accent-sky-600"
          />
          <div>
            <div className="flex items-center gap-1.5 text-sm font-medium text-slate-900 dark:text-slate-100">
              <Sparkles className="h-4 w-4 text-sky-500" />
              启用自接入 LLM 一键结构化提炼（use_llm_distill）
            </div>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              由服务端配置的 Summary 模型自动提炼「问题背景 / 根因 / 解决方案 / 关键代码 / 标签」；若未配置模型请取消勾选并手动编辑下方正文。
            </p>
          </div>
        </label>

        {!useLLMDistill && (
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              Markdown 知识正文（可自由删改）
            </label>
            <textarea
              rows={10}
              value={contentMd}
              onChange={(e) => setContentMd(e.target.value)}
              className="ap-input font-mono text-xs leading-relaxed"
              placeholder="# 问题背景..."
            />
          </div>
        )}
      </form>
    </Modal>
  );
};
