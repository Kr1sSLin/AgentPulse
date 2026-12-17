import React, { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { FileText, Sparkles } from 'lucide-react';
import { listProjects } from '@/lib/api';
import { useApp } from '@/context/AppContext';
import { AskAIPanel } from './kb/AskAIPanel';
import { DocumentsPanel } from './kb/DocumentsPanel';

export const KnowledgeBasePage: React.FC = () => {
  const { routeParams } = useApp();
  const [activeTab, setActiveTab] = useState<'ask' | 'docs'>(routeParams.kbTab ?? 'ask');
  const [focusedDocId, setFocusedDocId] = useState<string | undefined>(routeParams.kbDocId);

  useEffect(() => {
    if (routeParams.kbTab) setActiveTab(routeParams.kbTab);
    if (routeParams.kbDocId) {
      setFocusedDocId(routeParams.kbDocId);
      setActiveTab('docs');
    }
  }, [routeParams.kbTab, routeParams.kbDocId]);

  const projectsQuery = useQuery({ queryKey: ['projects'], queryFn: () => listProjects() });
  const projects = projectsQuery.data ?? [];

  const handleOpenDocumentFromCitation = (docId: string) => {
    setFocusedDocId(docId);
    setActiveTab('docs');
  };

  return (
    <div className="flex h-[calc(100vh-5.5rem)] flex-col gap-3.5">
      <div className="flex items-center justify-between">
        <div className="inline-flex rounded-xl border border-slate-200 bg-white p-1 shadow-sm dark:border-slate-800 dark:bg-[#0f1624]">
          <button
            type="button"
            onClick={() => setActiveTab('ask')}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold transition ${
              activeTab === 'ask'
                ? 'bg-sky-600 text-white shadow-sm'
                : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
            }`}
          >
            <Sparkles className="h-3.5 w-3.5" />
            AI 问答与溯源 (Ask AI)
          </button>
          <button
            type="button"
            onClick={() => setActiveTab('docs')}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold transition ${
              activeTab === 'docs'
                ? 'bg-sky-600 text-white shadow-sm'
                : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
            }`}
          >
            <FileText className="h-3.5 w-3.5" />
            知识文档管理 (Documents)
          </button>
        </div>
      </div>

      {activeTab === 'ask' ? (
        <AskAIPanel projects={projects} onOpenDocument={handleOpenDocumentFromCitation} />
      ) : (
        <DocumentsPanel projects={projects} initialDocId={focusedDocId} />
      )}
    </div>
  );
};
