import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Bold,
  Code,
  Columns2,
  Eye,
  FilePlus2,
  FileText,
  Globe,
  Heading2,
  Layers,
  List,
  PenLine,
  Save,
  Search,
  Trash2,
  Upload,
} from 'lucide-react';
import type { KBSourceType, Project } from '@shared/contracts';
import {
  createKBDocument,
  deleteKBDocument,
  getKBDocument,
  importKBFile,
  importKBUrl,
  listKBDocuments,
  updateKBDocument,
} from '@/lib/api';
import { formatRelativeTime, kbSourceLabel } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { MarkdownRenderer } from '@/components/MarkdownRenderer';
import { Modal } from '@/components/Modal';

interface DocumentsPanelProps {
  projects: Project[];
  initialDocId?: string;
}

export const DocumentsPanel: React.FC<DocumentsPanelProps> = ({ projects, initialDocId }) => {
  const queryClient = useQueryClient();
  const { pushToast } = useApp();

  // Filters
  const [filterProjectId, setFilterProjectId] = useState('');
  const [filterSource, setFilterSource] = useState<KBSourceType | ''>('');
  const [filterTag, setFilterTag] = useState('');
  const [filterQ, setFilterQ] = useState('');

  // Selected doc or new note state
  const [selectedDocId, setSelectedDocId] = useState<string | null>(initialDocId ?? null);
  const [isNewMode, setIsNewMode] = useState(false);
  const [editorMode, setEditorMode] = useState<'split' | 'edit' | 'preview' | 'chunks'>('split');

  // Editor fields
  const [title, setTitle] = useState('');
  const [docProjectId, setDocProjectId] = useState('');
  const [tagsText, setTagsText] = useState('');
  const [contentMd, setContentMd] = useState('');

  // Upload file modal
  const [uploadModalOpen, setUploadModalOpen] = useState(false);
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploadTitle, setUploadTitle] = useState('');
  const [uploadProjectId, setUploadProjectId] = useState('');
  const [uploadTags, setUploadTags] = useState('');
  const [isDragOver, setIsDragOver] = useState(false);

  // Web clip modal
  const [clipModalOpen, setClipModalOpen] = useState(false);
  const [clipUrl, setClipUrl] = useState('');
  const [clipTitle, setClipTitle] = useState('');
  const [clipProjectId, setClipProjectId] = useState('');
  const [clipTags, setClipTags] = useState('');

  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    if (initialDocId) {
      setSelectedDocId(initialDocId);
      setIsNewMode(false);
    }
  }, [initialDocId]);

  const docsQuery = useQuery({
    queryKey: ['kb-documents', { filterProjectId, filterSource, filterTag, filterQ }],
    queryFn: () =>
      listKBDocuments({
        project_id: filterProjectId || undefined,
        source_type: filterSource || undefined,
        tag: filterTag.trim() || undefined,
        q: filterQ.trim() || undefined,
        limit: 100,
      }),
  });

  const docDetailQuery = useQuery({
    queryKey: ['kb-document', selectedDocId],
    queryFn: () => getKBDocument(selectedDocId!),
    enabled: Boolean(selectedDocId) && !isNewMode,
  });

  useEffect(() => {
    if (isNewMode) return;
    const doc = docDetailQuery.data?.document;
    if (doc) {
      setTitle(doc.title);
      setDocProjectId(doc.project_id ?? '');
      setTagsText((doc.tags ?? []).join(', '));
      setContentMd(doc.content_md);
    }
  }, [docDetailQuery.data?.document, isNewMode]);

  const saveMutation = useMutation({
    mutationFn: async () => {
      const tags = tagsText
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean);
      if (isNewMode || !selectedDocId) {
        return createKBDocument({
          title: title.trim() || '未命名笔记',
          project_id: docProjectId || undefined,
          source_type: 'note',
          content_md: contentMd,
          tags,
        });
      }
      return updateKBDocument(selectedDocId, {
        title: title.trim(),
        project_id: docProjectId,
        content_md: contentMd,
        tags,
      });
    },
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-documents'] });
      void queryClient.invalidateQueries({ queryKey: ['kb-document', saved.id] });
      setIsNewMode(false);
      setSelectedDocId(saved.id);
      pushToast('success', '知识文档已保存并重建分块索引', `${saved.title} (${saved.chunk_count} 分块)`);
    },
    onError: (err: Error) => pushToast('error', '保存文档失败', err.message),
  });

  const deleteMutation = useMutation({
    mutationFn: deleteKBDocument,
    onSuccess: (_, id) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-documents'] });
      if (selectedDocId === id) {
        setSelectedDocId(null);
        setTitle('');
        setContentMd('');
      }
      pushToast('info', '知识文档已删除');
    },
    onError: (err: Error) => pushToast('error', '删除文档失败', err.message),
  });

  const uploadMutation = useMutation({
    mutationFn: async () => {
      if (!uploadFile) throw new Error('请选择要上传的文件');
      const tags = uploadTags
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean);
      return importKBFile({
        file: uploadFile,
        project_id: uploadProjectId || undefined,
        title: uploadTitle.trim() || undefined,
        tags,
      });
    },
    onSuccess: (doc) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-documents'] });
      setUploadModalOpen(false);
      setUploadFile(null);
      setUploadTitle('');
      setUploadTags('');
      setIsNewMode(false);
      setSelectedDocId(doc.id);
      pushToast('success', '文件导入成功', `「${doc.title}」已提取文本并切分为 ${doc.chunk_count} 个检索块`);
    },
    onError: (err: Error) => pushToast('error', '导入文件失败', err.message),
  });

  const clipMutation = useMutation({
    mutationFn: async () => {
      const tags = clipTags
        .split(/[,，]/)
        .map((s) => s.trim())
        .filter(Boolean);
      return importKBUrl({
        url: clipUrl.trim(),
        project_id: clipProjectId || undefined,
        title: clipTitle.trim() || undefined,
        tags,
      });
    },
    onSuccess: (doc) => {
      void queryClient.invalidateQueries({ queryKey: ['kb-documents'] });
      setClipModalOpen(false);
      setClipUrl('');
      setClipTitle('');
      setClipTags('');
      setIsNewMode(false);
      setSelectedDocId(doc.id);
      pushToast('success', '网页剪藏完成', `已清洗抓取「${doc.title}」`);
    },
    onError: (err: Error) => pushToast('error', '网页剪藏失败', err.message),
  });

  const startNewNote = () => {
    setIsNewMode(true);
    setSelectedDocId(null);
    setTitle('');
    setDocProjectId(filterProjectId || '');
    setTagsText('');
    setContentMd('# 标题\n\n## 背景\n\n## 关键要点\n\n- ');
    setEditorMode('split');
  };

  const insertSnippet = (before: string, after = '') => {
    const el = textareaRef.current;
    if (!el) {
      setContentMd((prev) => prev + before + after);
      return;
    }
    const start = el.selectionStart;
    const end = el.selectionEnd;
    const selected = contentMd.slice(start, end);
    const next = contentMd.slice(0, start) + before + selected + after + contentMd.slice(end);
    setContentMd(next);
    setTimeout(() => {
      el.focus();
      el.setSelectionRange(start + before.length, start + before.length + selected.length);
    }, 0);
  };

  const docs = docsQuery.data ?? [];
  const chunks = docDetailQuery.data?.chunks ?? [];
  const projectMap = useMemo(() => new Map(projects.map((p) => [p.id, p])), [projects]);

  return (
    <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 lg:grid-cols-12">
      {/* Left Sidebar: Document List & Import Actions */}
      <aside className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-4">
        <div className="space-y-2 border-b border-slate-200 p-3 dark:border-slate-800">
          <div className="flex flex-wrap items-center gap-1.5">
            <button type="button" onClick={startNewNote} className="ap-btn-primary flex-1 py-1.5 text-xs">
              <FilePlus2 className="h-3.5 w-3.5" />
              新建笔记
            </button>
            <button
              type="button"
              onClick={() => setUploadModalOpen(true)}
              className="ap-btn-secondary py-1.5 px-2.5 text-xs"
              title="上传 .md / .txt / .pdf"
            >
              <Upload className="h-3.5 w-3.5" />
              上传
            </button>
            <button
              type="button"
              onClick={() => setClipModalOpen(true)}
              className="ap-btn-secondary py-1.5 px-2.5 text-xs"
              title="粘贴 URL 网页剪藏"
            >
              <Globe className="h-3.5 w-3.5" />
              剪藏
            </button>
          </div>

          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
            <input
              type="search"
              value={filterQ}
              onChange={(e) => setFilterQ(e.target.value)}
              placeholder="搜索文档标题或内容..."
              className="ap-input py-1.5 pl-8 text-xs"
            />
          </div>

          <div className="grid grid-cols-3 gap-1.5">
            <select
              value={filterProjectId}
              onChange={(e) => setFilterProjectId(e.target.value)}
              className="ap-select py-1 text-[11px]"
            >
              <option value="">全部项目</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <select
              value={filterSource}
              onChange={(e) => setFilterSource(e.target.value as KBSourceType | '')}
              className="ap-select py-1 text-[11px]"
            >
              <option value="">全部来源</option>
              <option value="note">手写笔记</option>
              <option value="markdown">Markdown</option>
              <option value="curated">对话沉淀</option>
              <option value="pdf">PDF</option>
              <option value="txt">TXT</option>
              <option value="webclip">网页剪藏</option>
            </select>
            <input
              type="text"
              value={filterTag}
              onChange={(e) => setFilterTag(e.target.value)}
              placeholder="按标签筛选"
              className="ap-input py-1 text-[11px]"
            />
          </div>
        </div>

        <div className="flex-1 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
          {docsQuery.isLoading ? (
            <div className="p-6 text-center text-xs text-slate-400">正在加载知识文档...</div>
          ) : docs.length === 0 ? (
            <div className="p-8 text-center text-xs text-slate-400">
              暂无匹配的知识库文档。可新建 Markdown 笔记、上传 PDF/MD/TXT 或剪藏网页。
            </div>
          ) : (
            docs.map((doc) => {
              const isSelected = !isNewMode && selectedDocId === doc.id;
              return (
                <div
                  key={doc.id}
                  className={`group flex items-start justify-between gap-2 px-3.5 py-3 transition hover:bg-slate-50 dark:hover:bg-slate-800/50 ${
                    isSelected ? 'border-l-2 border-l-sky-500 bg-sky-500/10' : ''
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => {
                      setIsNewMode(false);
                      setSelectedDocId(doc.id);
                    }}
                    className="min-w-0 flex-1 text-left"
                  >
                    <div className="flex items-center gap-1.5">
                      <span className="rounded bg-slate-200/80 px-1.5 py-0.5 text-[10px] font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                        {kbSourceLabel(doc.source_type)}
                      </span>
                      <span className="font-mono text-[10px] text-slate-400">
                        {doc.chunk_count} 块
                      </span>
                      <span className="ml-auto text-[10px] text-slate-400">
                        {formatRelativeTime(doc.updated_at)}
                      </span>
                    </div>
                    <div className="mt-1 truncate text-xs font-semibold text-slate-900 dark:text-slate-100">
                      {doc.title}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-1">
                      {doc.project_id && projectMap.get(doc.project_id) && (
                        <span className="rounded bg-indigo-500/10 px-1.5 py-0.5 text-[10px] text-indigo-600 dark:text-indigo-300">
                          {projectMap.get(doc.project_id)!.name}
                        </span>
                      )}
                      {(doc.tags ?? []).slice(0, 4).map((tag) => (
                        <span
                          key={tag}
                          className="rounded bg-sky-500/10 px-1.5 py-0.5 font-mono text-[10px] text-sky-600 dark:text-sky-300"
                        >
                          #{tag}
                        </span>
                      ))}
                    </div>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      if (window.confirm(`确定删除知识文档「${doc.title}」吗？`)) {
                        deleteMutation.mutate(doc.id);
                      }
                    }}
                    className="rounded p-1 text-slate-400 opacity-0 transition hover:bg-rose-500/15 hover:text-rose-500 group-hover:opacity-100"
                    title="删除文档"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              );
            })
          )}
        </div>
      </aside>

      {/* Right Main Pane: Split-Pane Markdown Editor & Chunks Inspector */}
      <section className="ap-card flex min-h-0 flex-col overflow-hidden lg:col-span-8">
        {!isNewMode && !selectedDocId ? (
          <div className="flex flex-1 flex-col items-center justify-center p-10 text-center text-slate-400">
            <FileText className="h-10 w-10 opacity-40" />
            <p className="mt-2 text-sm">选择左侧知识文档进行双栏 Markdown 编辑，或点击「新建笔记」</p>
            <div className="mt-4 flex gap-2">
              <button type="button" onClick={startNewNote} className="ap-btn-primary text-xs">
                <FilePlus2 className="h-3.5 w-3.5" />
                新建 Markdown 笔记
              </button>
              <button
                type="button"
                onClick={() => setUploadModalOpen(true)}
                className="ap-btn-secondary text-xs"
              >
                <Upload className="h-3.5 w-3.5" />
                上传 PDF / MD / TXT
              </button>
            </div>
          </div>
        ) : (
          <>
            {/* Metadata & Save Bar */}
            <div className="space-y-2.5 border-b border-slate-200 bg-slate-50/70 p-3 dark:border-slate-800 dark:bg-slate-900/50">
              <div className="flex flex-wrap items-center gap-2">
                <input
                  type="text"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="输入文档标题..."
                  className="ap-input min-w-[200px] flex-1 py-1.5 text-sm font-semibold"
                />
                <select
                  value={docProjectId}
                  onChange={(e) => setDocProjectId(e.target.value)}
                  className="ap-select py-1.5 text-xs"
                >
                  <option value="">全局知识</option>
                  {projects.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
                <input
                  type="text"
                  value={tagsText}
                  onChange={(e) => setTagsText(e.target.value)}
                  placeholder="标签（逗号分隔）"
                  className="ap-input w-40 py-1.5 text-xs"
                />
                <button
                  type="button"
                  disabled={saveMutation.isPending}
                  onClick={() => saveMutation.mutate()}
                  className="ap-btn-primary py-1.5 text-xs"
                >
                  <Save className="h-3.5 w-3.5" />
                  {saveMutation.isPending ? '保存中...' : '保存并索引'}
                </button>
              </div>

              {/* Formatting & View Mode Bar */}
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    onClick={() => insertSnippet('## ')}
                    title="插入标题"
                    className="rounded p-1.5 text-slate-500 hover:bg-slate-200 dark:hover:bg-slate-800"
                  >
                    <Heading2 className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => insertSnippet('**', '**')}
                    title="加粗"
                    className="rounded p-1.5 text-slate-500 hover:bg-slate-200 dark:hover:bg-slate-800"
                  >
                    <Bold className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => insertSnippet('```\n', '\n```')}
                    title="代码块"
                    className="rounded p-1.5 text-slate-500 hover:bg-slate-200 dark:hover:bg-slate-800"
                  >
                    <Code className="h-3.5 w-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => insertSnippet('- ')}
                    title="列表"
                    className="rounded p-1.5 text-slate-500 hover:bg-slate-200 dark:hover:bg-slate-800"
                  >
                    <List className="h-3.5 w-3.5" />
                  </button>
                  {docDetailQuery.data?.document?.source_ref && (
                    <span className="ml-2 truncate font-mono text-[10px] text-slate-400">
                      来源：{docDetailQuery.data.document.source_ref}
                    </span>
                  )}
                </div>

                <div className="inline-flex rounded-lg border border-slate-300 bg-white p-0.5 text-[11px] dark:border-slate-700 dark:bg-slate-900">
                  {(
                    [
                      ['split', '双栏', Columns2],
                      ['edit', '编辑', PenLine],
                      ['preview', '预览', Eye],
                      ['chunks', `分块 (${chunks.length})`, Layers],
                    ] as const
                  ).map(([mode, label, Icon]) => (
                    <button
                      key={mode}
                      type="button"
                      onClick={() => setEditorMode(mode)}
                      className={`inline-flex items-center gap-1 rounded px-2 py-1 font-medium transition ${
                        editorMode === mode
                          ? 'bg-sky-600 text-white'
                          : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
                      }`}
                    >
                      <Icon className="h-3 w-3" />
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            </div>

            {/* Editor / Preview / Chunks Body */}
            <div className="min-h-0 flex-1 overflow-hidden">
              {editorMode === 'chunks' ? (
                <div className="h-full overflow-y-auto p-4 space-y-2.5">
                  {chunks.length === 0 ? (
                    <p className="text-center text-xs text-slate-400">暂无检索分块（保存文档后自动切分生成）</p>
                  ) : (
                    chunks.map((ch) => (
                      <div key={ch.id} className="ap-card-subtle p-3">
                        <div className="mb-1.5 flex items-center justify-between text-[11px]">
                          <span className="font-mono font-semibold text-sky-600 dark:text-sky-400">
                            Chunk #{ch.chunk_index} {ch.heading_path ? `· ${ch.heading_path}` : ''}
                          </span>
                          <span className="font-mono text-[10px] text-slate-400">
                            {ch.embedding_model ? `Vector: ${ch.embedding_model}` : 'FTS5 Only'}
                          </span>
                        </div>
                        <p className="whitespace-pre-wrap font-mono text-xs leading-relaxed text-slate-700 dark:text-slate-300">
                          {ch.content_text}
                        </p>
                      </div>
                    ))
                  )}
                </div>
              ) : (
                <div
                  className={`grid h-full ${
                    editorMode === 'split' ? 'grid-cols-1 md:grid-cols-2' : 'grid-cols-1'
                  }`}
                >
                  {(editorMode === 'split' || editorMode === 'edit') && (
                    <textarea
                      ref={textareaRef}
                      value={contentMd}
                      onChange={(e) => setContentMd(e.target.value)}
                      placeholder="在此编写 Markdown 笔记..."
                      className="h-full w-full resize-none border-0 border-r border-slate-200 bg-transparent p-4 font-mono text-xs leading-relaxed text-slate-800 focus:outline-none dark:border-slate-800 dark:text-slate-100"
                    />
                  )}
                  {(editorMode === 'split' || editorMode === 'preview') && (
                    <div className="h-full overflow-y-auto p-4">
                      <MarkdownRenderer content={contentMd || '*（暂无正文内容）*'} />
                    </div>
                  )}
                </div>
              )}
            </div>
          </>
        )}
      </section>

      {/* File Upload Modal (.md / .txt / .pdf) */}
      <Modal
        open={uploadModalOpen}
        onClose={() => setUploadModalOpen(false)}
        title="上传文件导入知识库"
        subtitle="支持 .md / .markdown / .txt / .log / .pdf（服务端纯 Go 解析正文并切分入库）"
        footer={
          <>
            <button type="button" onClick={() => setUploadModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="button"
              disabled={!uploadFile || uploadMutation.isPending}
              onClick={() => uploadMutation.mutate()}
              className="ap-btn-primary"
            >
              <Upload className="h-3.5 w-3.5" />
              {uploadMutation.isPending ? '正在解析导入...' : '开始导入'}
            </button>
          </>
        }
      >
        <div className="space-y-3.5">
          <div
            onDragOver={(e) => {
              e.preventDefault();
              setIsDragOver(true);
            }}
            onDragLeave={() => setIsDragOver(false)}
            onDrop={(e) => {
              e.preventDefault();
              setIsDragOver(false);
              const f = e.dataTransfer.files?.[0];
              if (f) setUploadFile(f);
            }}
            className={`flex flex-col items-center justify-center rounded-xl border-2 border-dashed p-6 text-center transition ${
              isDragOver
                ? 'border-sky-500 bg-sky-500/10'
                : 'border-slate-300 bg-slate-50/70 dark:border-slate-700 dark:bg-slate-900/50'
            }`}
          >
            <Upload className="h-7 w-7 text-sky-500" />
            <p className="mt-2 text-xs font-medium text-slate-700 dark:text-slate-200">
              {uploadFile ? `已选择：${uploadFile.name}` : '拖拽文件至此，或点击选择本地文件'}
            </p>
            <p className="mt-0.5 text-[11px] text-slate-400">.md · .markdown · .txt · .log · .pdf</p>
            <label className="ap-btn-secondary mt-3 cursor-pointer py-1 text-xs">
              选择文件
              <input
                type="file"
                accept=".md,.markdown,.txt,.log,.pdf"
                className="hidden"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) setUploadFile(f);
                }}
              />
            </label>
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                自定义标题（可选，默认取文件名）
              </label>
              <input
                type="text"
                value={uploadTitle}
                onChange={(e) => setUploadTitle(e.target.value)}
                className="ap-input text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                归属项目（可选）
              </label>
              <select
                value={uploadProjectId}
                onChange={(e) => setUploadProjectId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">全局知识</option>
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
              value={uploadTags}
              onChange={(e) => setUploadTags(e.target.value)}
              className="ap-input text-xs"
              placeholder="例如：architecture, pdf"
            />
          </div>
        </div>
      </Modal>

      {/* Web Clip Import Modal */}
      <Modal
        open={clipModalOpen}
        onClose={() => setClipModalOpen(false)}
        title="网页剪藏入库"
        subtitle="服务端自动抓取网页正文、去噪清洗并转换为 Markdown 切分索引"
        footer={
          <>
            <button type="button" onClick={() => setClipModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="webclip-form"
              disabled={clipMutation.isPending}
              className="ap-btn-primary"
            >
              <Globe className="h-3.5 w-3.5" />
              {clipMutation.isPending ? '正在抓取清洗...' : '剪藏入库'}
            </button>
          </>
        }
      >
        <form
          id="webclip-form"
          onSubmit={(e) => {
            e.preventDefault();
            clipMutation.mutate();
          }}
          className="space-y-3"
        >
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              目标网页 URL *
            </label>
            <input
              type="url"
              required
              value={clipUrl}
              onChange={(e) => setClipUrl(e.target.value)}
              placeholder="https://example.com/blog/sqlite-wal-tuning"
              className="ap-input font-mono text-xs"
            />
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                自定义标题（可选）
              </label>
              <input
                type="text"
                value={clipTitle}
                onChange={(e) => setClipTitle(e.target.value)}
                className="ap-input text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                归属项目（可选）
              </label>
              <select
                value={clipProjectId}
                onChange={(e) => setClipProjectId(e.target.value)}
                className="ap-select w-full text-xs"
              >
                <option value="">全局知识</option>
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
              value={clipTags}
              onChange={(e) => setClipTags(e.target.value)}
              className="ap-input text-xs"
              placeholder="webclip, docs"
            />
          </div>
        </form>
      </Modal>
    </div>
  );
};
