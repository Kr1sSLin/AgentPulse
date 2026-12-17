import React, { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Activity,
  BarChart3,
  CheckCircle2,
  Cpu,
  Database,
  Layers,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Sparkles,
  Trash2,
  XCircle,
} from 'lucide-react';
import type {
  LLMProtocol,
  LLMProvider,
  LLMProviderTestResponse,
  LLMSlotName,
} from '@shared/contracts';
import {
  createLLMProvider,
  deleteLLMProvider,
  getKBReindexStatus,
  getLLMSlots,
  getLLMUsage,
  listLLMProviders,
  testLLMProvider,
  triggerKBReindex,
  updateLLMProvider,
  updateLLMSlots,
} from '@/lib/api';
import { formatCompactNumber } from '@/lib/format';
import { useApp } from '@/context/AppContext';
import { Modal } from '@/components/Modal';

const PROTOCOL_DEFAULTS: Record<LLMProtocol, { label: string; baseUrl: string; model: string }> = {
  openai_compat: {
    label: 'OpenAI 兼容 (DeepSeek/OpenRouter/vLLM)',
    baseUrl: 'https://api.openai.com/v1',
    model: 'gpt-4o-mini',
  },
  anthropic: {
    label: 'Anthropic 原生 (/v1/messages)',
    baseUrl: 'https://api.anthropic.com',
    model: 'claude-3-5-sonnet-latest',
  },
  gemini: {
    label: 'Google Gemini 原生',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta',
    model: 'gemini-2.0-flash',
  },
  ollama: {
    label: 'Ollama 本地 / 局域网（免 Key）',
    baseUrl: 'http://127.0.0.1:11434',
    model: 'qwen2.5:14b',
  },
};

function parseHeadersText(raw: string): Record<string, string> {
  const result: Record<string, string> = {};
  for (const line of raw.split('\n')) {
    const idx = line.indexOf(':');
    if (idx > 0) {
      const k = line.slice(0, idx).trim();
      const v = line.slice(idx + 1).trim();
      if (k) result[k] = v;
    }
  }
  return result;
}

function formatHeadersText(headers?: Record<string, string>): string {
  if (!headers) return '';
  return Object.entries(headers)
    .map(([k, v]) => `${k}: ${v}`)
    .join('\n');
}

export const LLMSettingsTab: React.FC = () => {
  const queryClient = useQueryClient();
  const { pushToast } = useApp();

  // Provider Modal state
  const [modalOpen, setModalOpen] = useState(false);
  const [editingProvider, setEditingProvider] = useState<LLMProvider | null>(null);
  const [pName, setPName] = useState('');
  const [pProtocol, setPProtocol] = useState<LLMProtocol>('openai_compat');
  const [pBaseUrl, setPBaseUrl] = useState(PROTOCOL_DEFAULTS.openai_compat.baseUrl);
  const [pApiKey, setPApiKey] = useState('');
  const [pClearKey, setPClearKey] = useState(false);
  const [pDefaultModel, setPDefaultModel] = useState(PROTOCOL_DEFAULTS.openai_compat.model);
  const [pHeadersText, setPHeadersText] = useState('');
  const [pEnabled, setPEnabled] = useState(true);

  // Per-provider test results
  const [testResults, setTestResults] = useState<Record<string, LLMProviderTestResponse>>({});
  const [testingId, setTestingId] = useState<string | null>(null);

  // Slots draft state
  const [slotMap, setSlotMap] = useState<
    Record<LLMSlotName, { provider_id: string; model_id: string; dimensions: number }>
  >({
    qa: { provider_id: '', model_id: '', dimensions: 0 },
    summary: { provider_id: '', model_id: '', dimensions: 0 },
    embedding: { provider_id: '', model_id: '', dimensions: 0 },
  });
  const [fallbackEnabled, setFallbackEnabled] = useState(false);
  const [fallbackThreshold, setFallbackThreshold] = useState(1800);

  // Usage days window
  const [usageDays, setUsageDays] = useState(30);

  const providersQuery = useQuery({
    queryKey: ['llm-providers'],
    queryFn: listLLMProviders,
  });

  const slotsQuery = useQuery({
    queryKey: ['llm-slots'],
    queryFn: getLLMSlots,
  });

  const reindexQuery = useQuery({
    queryKey: ['kb-reindex'],
    queryFn: getKBReindexStatus,
    refetchInterval: (query) => (query.state.data?.running ? 1500 : false),
  });

  const usageQuery = useQuery({
    queryKey: ['llm-usage', usageDays],
    queryFn: () => getLLMUsage(usageDays),
  });

  useEffect(() => {
    const cfg = slotsQuery.data;
    if (!cfg) return;
    const next: Record<LLMSlotName, { provider_id: string; model_id: string; dimensions: number }> = {
      qa: { provider_id: '', model_id: '', dimensions: 0 },
      summary: { provider_id: '', model_id: '', dimensions: 0 },
      embedding: { provider_id: '', model_id: '', dimensions: 0 },
    };
    for (const s of cfg.slots ?? []) {
      if (s.slot === 'qa' || s.slot === 'summary' || s.slot === 'embedding') {
        next[s.slot] = {
          provider_id: s.provider_id ?? '',
          model_id: s.model_id ?? '',
          dimensions: s.dimensions ?? 0,
        };
      }
    }
    setSlotMap(next);
    setFallbackEnabled(Boolean(cfg.fallback_summary_enabled));
    setFallbackThreshold(cfg.fallback_silence_threshold_sec || 1800);
  }, [slotsQuery.data]);

  const saveProviderMutation = useMutation({
    mutationFn: async () => {
      const headers = parseHeadersText(pHeadersText);
      if (editingProvider) {
        const body: Parameters<typeof updateLLMProvider>[1] = {
          name: pName.trim(),
          protocol: pProtocol,
          base_url: pBaseUrl.trim(),
          default_model: pDefaultModel.trim(),
          custom_headers: headers,
          enabled: pEnabled,
        };
        if (pClearKey) {
          body.api_key = '';
        } else if (pApiKey.trim()) {
          body.api_key = pApiKey.trim();
        }
        return updateLLMProvider(editingProvider.id, body);
      }
      return createLLMProvider({
        name: pName.trim(),
        protocol: pProtocol,
        base_url: pBaseUrl.trim(),
        api_key: pApiKey.trim() || undefined,
        default_model: pDefaultModel.trim(),
        custom_headers: headers,
        enabled: pEnabled,
      });
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['llm-providers'] });
      pushToast('success', editingProvider ? '模型供应商已更新' : '模型供应商已添加');
      setModalOpen(false);
    },
    onError: (err: Error) => pushToast('error', '保存供应商失败', err.message),
  });

  const deleteProviderMutation = useMutation({
    mutationFn: deleteLLMProvider,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['llm-providers'] });
      void queryClient.invalidateQueries({ queryKey: ['llm-slots'] });
      pushToast('info', '模型供应商已删除');
    },
    onError: (err: Error) => pushToast('error', '删除供应商失败', err.message),
  });

  const saveSlotsMutation = useMutation({
    mutationFn: () =>
      updateLLMSlots({
        slots: (['qa', 'summary', 'embedding'] as LLMSlotName[]).map((slot) => ({
          slot,
          provider_id: slotMap[slot].provider_id,
          model_id: slotMap[slot].model_id.trim(),
          dimensions: slot === 'embedding' ? Number(slotMap[slot].dimensions) || 0 : 0,
        })),
        fallback_summary_enabled: fallbackEnabled,
        fallback_silence_threshold_sec: Number(fallbackThreshold) || 1800,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['llm-slots'] });
      pushToast('success', '模型槽位绑定已保存');
    },
    onError: (err: Error) => pushToast('error', '保存槽位配置失败', err.message),
  });

  const reindexMutation = useMutation({
    mutationFn: triggerKBReindex,
    onSuccess: (status) => {
      queryClient.setQueryData(['kb-reindex'], status);
      pushToast('info', '已触发知识库全量 FTS5 + 向量索引重建');
    },
    onError: (err: Error) => pushToast('error', '触发索引重建失败', err.message),
  });

  const handleTestProvider = async (provider: LLMProvider, mode: 'chat' | 'embedding') => {
    setTestingId(`${provider.id}:${mode}`);
    try {
      const res = await testLLMProvider(provider.id, {
        model_id: provider.default_model || undefined,
        mode,
      });
      setTestResults((prev) => ({ ...prev, [provider.id]: res }));
      if (res.ok) {
        pushToast('success', `${provider.name} 连通测试通过`, `延迟 ${res.latency_ms}ms`);
      } else {
        pushToast('error', `${provider.name} 连通测试失败`, res.error || '未知错误');
      }
    } catch (err) {
      pushToast('error', '测试请求异常', (err as Error).message);
    } finally {
      setTestingId(null);
    }
  };

  const openCreateProvider = () => {
    setEditingProvider(null);
    setPName('');
    setPProtocol('openai_compat');
    setPBaseUrl(PROTOCOL_DEFAULTS.openai_compat.baseUrl);
    setPApiKey('');
    setPClearKey(false);
    setPDefaultModel(PROTOCOL_DEFAULTS.openai_compat.model);
    setPHeadersText('');
    setPEnabled(true);
    setModalOpen(true);
  };

  const openEditProvider = (p: LLMProvider) => {
    setEditingProvider(p);
    setPName(p.name);
    setPProtocol(p.protocol);
    setPBaseUrl(p.base_url);
    setPApiKey('');
    setPClearKey(false);
    setPDefaultModel(p.default_model);
    setPHeadersText(formatHeadersText(p.custom_headers));
    setPEnabled(p.enabled);
    setModalOpen(true);
  };

  const providers = providersQuery.data ?? [];
  const enabledProviders = providers.filter((p) => p.enabled);
  const reindex = reindexQuery.data;
  const usage = usageQuery.data;

  const docProgressPct =
    reindex && reindex.total_docs > 0
      ? Math.round((reindex.processed_docs / reindex.total_docs) * 100)
      : 0;
  const sessionProgressPct =
    reindex && reindex.total_sessions > 0
      ? Math.round((reindex.processed_sessions / reindex.total_sessions) * 100)
      : 0;
  const chunkProgressPct =
    reindex && reindex.total_chunks > 0
      ? Math.round((reindex.embedded_chunks / reindex.total_chunks) * 100)
      : 0;

  const maxDayTokens = Math.max(1, ...(usage?.by_day ?? []).map((b) => b.total_tokens));

  return (
    <div className="space-y-5">
      {/* 1. BYOK Providers Registry */}
      <section className="ap-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Cpu className="h-4 w-4 text-sky-500" />
              <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                BYOK 多模型供应商接入中心 ({providers.length})
              </h3>
            </div>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              API Key 在服务端使用 AES-256-GCM 加密存储，列表仅展示脱敏掩码
            </p>
          </div>
          <button type="button" onClick={openCreateProvider} className="ap-btn-primary py-1.5 text-xs">
            <Plus className="h-3.5 w-3.5" />
            添加供应商
          </button>
        </div>

        {providers.length === 0 ? (
          <div className="ap-card-subtle p-6 text-center text-xs text-slate-400">
            暂未配置任何 LLM 供应商。支持 OpenAI 兼容、Anthropic、Gemini 与本地 Ollama。
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
            {providers.map((p) => {
              const testRes = testResults[p.id];
              return (
                <div key={p.id} className="ap-card-subtle flex flex-col justify-between gap-2.5 p-3.5">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-sm font-semibold text-slate-900 dark:text-slate-100">
                          {p.name}
                        </span>
                        <span className="rounded bg-sky-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-sky-600 dark:text-sky-300">
                          {p.protocol}
                        </span>
                        {!p.enabled && (
                          <span className="rounded bg-slate-500/20 px-1.5 py-0.5 text-[10px] text-slate-500">
                            已禁用
                          </span>
                        )}
                      </div>
                      <div className="mt-1 truncate font-mono text-[11px] text-slate-500">
                        {p.base_url}
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-2 text-[11px] text-slate-400">
                        <span>默认模型：{p.default_model || '—'}</span>
                        <span>·</span>
                        <span className="font-mono">
                          Key：{p.has_api_key ? p.api_key_masked || '已加密' : '未配置（免密）'}
                        </span>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-1">
                      <button
                        type="button"
                        onClick={() => openEditProvider(p)}
                        className="rounded p-1.5 text-slate-400 hover:bg-slate-200 hover:text-slate-700 dark:hover:bg-slate-800"
                        title="编辑"
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          if (window.confirm(`确定删除供应商「${p.name}」吗？`)) {
                            deleteProviderMutation.mutate(p.id);
                          }
                        }}
                        className="rounded p-1.5 text-slate-400 hover:bg-rose-500/15 hover:text-rose-500"
                        title="删除"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-200/70 pt-2.5 dark:border-slate-800">
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        disabled={testingId !== null}
                        onClick={() => void handleTestProvider(p, 'chat')}
                        className="ap-btn-secondary px-2 py-1 text-[11px]"
                      >
                        <Activity className="h-3 w-3 text-sky-500" />
                        {testingId === `${p.id}:chat` ? '测试中...' : '测试对话'}
                      </button>
                      <button
                        type="button"
                        disabled={testingId !== null}
                        onClick={() => void handleTestProvider(p, 'embedding')}
                        className="ap-btn-secondary px-2 py-1 text-[11px]"
                      >
                        <Layers className="h-3 w-3 text-indigo-500" />
                        {testingId === `${p.id}:embedding` ? '测试中...' : '测试向量'}
                      </button>
                    </div>

                    {testRes && (
                      <div
                        className={`flex items-center gap-1 text-[11px] font-medium ${
                          testRes.ok
                            ? 'text-emerald-600 dark:text-emerald-400'
                            : 'text-rose-600 dark:text-rose-400'
                        }`}
                      >
                        {testRes.ok ? (
                          <>
                            <CheckCircle2 className="h-3.5 w-3.5" />
                            <span>
                              OK · {testRes.latency_ms}ms
                              {testRes.dimensions ? ` · ${testRes.dimensions}d` : ''}
                            </span>
                          </>
                        ) : (
                          <>
                            <XCircle className="h-3.5 w-3.5" />
                            <span className="max-w-[180px] truncate" title={testRes.error}>
                              {testRes.error || '失败'}
                            </span>
                          </>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* 2. Model Slots Binding & Optional Fallback Summary */}
      <section className="ap-card p-4">
        <div className="mb-3 flex items-center justify-between">
          <div className="flex items-center gap-2">
            <Sparkles className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              场景模型槽位分配 (qa / summary / embedding)
            </h3>
          </div>
          <button
            type="button"
            disabled={saveSlotsMutation.isPending}
            onClick={() => saveSlotsMutation.mutate()}
            className="ap-btn-primary py-1.5 text-xs"
          >
            <Save className="h-3.5 w-3.5" />
            {saveSlotsMutation.isPending ? '保存中...' : '保存槽位配置'}
          </button>
        </div>

        <div className="grid grid-cols-1 gap-3 lg:grid-cols-3">
          {(
            [
              ['qa', 'QA 主力问答槽位 (必填用于 Ask AI)', '知识库问答与多轮追问主力模型'],
              ['summary', 'Summary 提炼/兜底槽位 (可选)', '对话一键沉淀提炼与可选静默兜底摘要'],
              ['embedding', 'Embedding 向量检索槽位 (可选)', '开启 FTS5 + 向量 RRF 混合检索（留空自动纯 FTS5 降级）'],
            ] as [LLMSlotName, string, string][]
          ).map(([slotKey, label, desc]) => {
            const cur = slotMap[slotKey];
            return (
              <div key={slotKey} className="ap-card-subtle space-y-2.5 p-3">
                <div>
                  <div className="text-xs font-semibold text-slate-800 dark:text-slate-100">
                    {label}
                  </div>
                  <div className="mt-0.5 text-[11px] text-slate-400">{desc}</div>
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-slate-500">选择供应商</label>
                  <select
                    value={cur.provider_id}
                    onChange={(e) => {
                      const pid = e.target.value;
                      const found = providers.find((x) => x.id === pid);
                      setSlotMap((prev) => ({
                        ...prev,
                        [slotKey]: {
                          ...prev[slotKey],
                          provider_id: pid,
                          model_id: pid ? prev[slotKey].model_id || found?.default_model || '' : '',
                        },
                      }));
                    }}
                    className="ap-select w-full text-xs"
                  >
                    <option value="">不绑定（解绑槽位）</option>
                    {enabledProviders.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name} ({p.protocol})
                      </option>
                    ))}
                  </select>
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-slate-500">Model ID</label>
                  <input
                    type="text"
                    value={cur.model_id}
                    onChange={(e) =>
                      setSlotMap((prev) => ({
                        ...prev,
                        [slotKey]: { ...prev[slotKey], model_id: e.target.value },
                      }))
                    }
                    placeholder={slotKey === 'embedding' ? '例如：bge-m3 / text-embedding-3-small' : '例如：gpt-4o-mini'}
                    className="ap-input py-1.5 font-mono text-xs"
                  />
                </div>
                {slotKey === 'embedding' && (
                  <div>
                    <label className="mb-1 block text-[11px] text-slate-500">
                      向量维度（可选，0 为自动识别）
                    </label>
                    <input
                      type="number"
                      min={0}
                      value={cur.dimensions}
                      onChange={(e) =>
                        setSlotMap((prev) => ({
                          ...prev,
                          embedding: { ...prev.embedding, dimensions: Number(e.target.value) || 0 },
                        }))
                      }
                      className="ap-input py-1.5 font-mono text-xs"
                    />
                  </div>
                )}
              </div>
            );
          })}
        </div>

        {/* Optional Fallback Summary Toggle */}
        <div className="mt-3.5 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 bg-slate-50/70 p-3 dark:border-slate-800 dark:bg-slate-900/60">
          <label className="flex cursor-pointer items-center gap-2.5 text-xs">
            <input
              type="checkbox"
              checked={fallbackEnabled}
              onChange={(e) => setFallbackEnabled(e.target.checked)}
              className="h-4 w-4 accent-sky-600"
            />
            <div>
              <span className="font-semibold text-slate-800 dark:text-slate-100">
                启用会话静默 LLM 兜底摘要（默认关闭）
              </span>
              <p className="text-[11px] text-slate-500">
                当会话静默超过阈值且未收到 MCP Handoff 时，自动调用 Summary 槽位生成 `llm_fallback` 交接卡片
              </p>
            </div>
          </label>
          <div className="flex items-center gap-2 text-xs">
            <span className="text-slate-500">静默阈值（秒）</span>
            <input
              type="number"
              min={60}
              max={86400}
              value={fallbackThreshold}
              onChange={(e) => setFallbackThreshold(Number(e.target.value) || 1800)}
              className="ap-input w-24 py-1 font-mono text-xs"
            />
          </div>
        </div>
      </section>

      {/* 3. KB Vector & FTS5 Reindex Panel */}
      <section className="ap-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="flex items-center gap-2">
              <Database className="h-4 w-4 text-indigo-500" />
              <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                知识库 FTS5 与向量索引重建
              </h3>
              {reindex && (
                <span
                  className={`rounded-full px-2 py-0.5 font-mono text-[10px] font-semibold ${
                    reindex.running
                      ? 'bg-sky-500/15 text-sky-600 dark:text-sky-300'
                      : reindex.status === 'failed'
                        ? 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                        : 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                  }`}
                >
                  {reindex.status}
                </span>
              )}
            </div>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
              绑定或更换 Embedding 模型后，点击此处全量重建/补齐所有知识文档与 Agent 对话的向量嵌入
            </p>
          </div>
          <button
            type="button"
            disabled={reindex?.running || reindexMutation.isPending}
            onClick={() => reindexMutation.mutate()}
            className="ap-btn-secondary py-1.5 text-xs"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${reindex?.running ? 'animate-spin text-sky-500' : ''}`} />
            {reindex?.running ? '索引重建中...' : '一键重建索引'}
          </button>
        </div>

        {reindex && (
          <div className="mt-3.5 grid grid-cols-1 gap-3 sm:grid-cols-3">
            <div className="ap-card-subtle p-3">
              <div className="flex justify-between text-[11px]">
                <span className="text-slate-500">知识文档</span>
                <span className="font-mono font-semibold">
                  {reindex.processed_docs} / {reindex.total_docs}
                </span>
              </div>
              <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                <div className="h-full bg-sky-500 transition-all" style={{ width: `${docProgressPct}%` }} />
              </div>
            </div>
            <div className="ap-card-subtle p-3">
              <div className="flex justify-between text-[11px]">
                <span className="text-slate-500">Agent 对话语料</span>
                <span className="font-mono font-semibold">
                  {reindex.processed_sessions} / {reindex.total_sessions}
                </span>
              </div>
              <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                <div className="h-full bg-indigo-500 transition-all" style={{ width: `${sessionProgressPct}%` }} />
              </div>
            </div>
            <div className="ap-card-subtle p-3">
              <div className="flex justify-between text-[11px]">
                <span className="text-slate-500">
                  已嵌入分块 {reindex.embedding_model ? `(${reindex.embedding_model})` : ''}
                </span>
                <span className="font-mono font-semibold">
                  {reindex.embedded_chunks} / {reindex.total_chunks}
                </span>
              </div>
              <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
                <div className="h-full bg-emerald-500 transition-all" style={{ width: `${chunkProgressPct}%` }} />
              </div>
            </div>
          </div>
        )}
        {reindex?.last_error && (
          <p className="mt-2 font-mono text-[11px] text-rose-500">错误：{reindex.last_error}</p>
        )}
      </section>

      {/* 4. Token Usage Analytics */}
      <section className="ap-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <BarChart3 className="h-4 w-4 text-sky-500" />
            <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
              Token 用量统计（每日 / 每模型）
            </h3>
          </div>
          <div className="inline-flex rounded-lg border border-slate-300 p-0.5 text-xs dark:border-slate-700">
            {[7, 30, 90].map((d) => (
              <button
                key={d}
                type="button"
                onClick={() => setUsageDays(d)}
                className={`rounded px-2.5 py-0.5 font-medium ${
                  usageDays === d
                    ? 'bg-sky-600 text-white'
                    : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
                }`}
              >
                近 {d} 天
              </button>
            ))}
          </div>
        </div>

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div className="ap-card-subtle p-3">
            <div className="text-[11px] text-slate-400">总调用次数</div>
            <div className="mt-1 font-mono text-lg font-bold text-slate-900 dark:text-white">
              {formatCompactNumber(usage?.total_calls)}
            </div>
          </div>
          <div className="ap-card-subtle p-3">
            <div className="text-[11px] text-slate-400">Prompt Tokens</div>
            <div className="mt-1 font-mono text-lg font-bold text-sky-600 dark:text-sky-400">
              {formatCompactNumber(usage?.prompt_tokens)}
            </div>
          </div>
          <div className="ap-card-subtle p-3">
            <div className="text-[11px] text-slate-400">Completion Tokens</div>
            <div className="mt-1 font-mono text-lg font-bold text-indigo-600 dark:text-indigo-400">
              {formatCompactNumber(usage?.completion_tokens)}
            </div>
          </div>
          <div className="ap-card-subtle p-3">
            <div className="text-[11px] text-slate-400">总计 Tokens</div>
            <div className="mt-1 font-mono text-lg font-bold text-emerald-600 dark:text-emerald-400">
              {formatCompactNumber(usage?.total_tokens)}
            </div>
          </div>
        </div>

        {/* Daily bar chart */}
        {(usage?.by_day?.length ?? 0) > 0 && (
          <div className="mt-4">
            <div className="mb-1.5 text-[11px] font-medium text-slate-500">每日 Token 消耗趋势</div>
            <div className="flex h-28 items-end gap-1 rounded-lg border border-slate-200 bg-slate-50/70 p-2.5 dark:border-slate-800 dark:bg-slate-900/50">
              {usage!.by_day.map((bucket) => {
                const heightPct = Math.max(4, Math.round((bucket.total_tokens / maxDayTokens) * 100));
                return (
                  <div
                    key={bucket.date}
                    title={`${bucket.date}: ${bucket.total_tokens} tokens (${bucket.calls} 次调用)`}
                    className="group relative flex h-full flex-1 flex-col justify-end"
                  >
                    <div
                      style={{ height: `${heightPct}%` }}
                      className="w-full rounded-t bg-sky-500/80 transition group-hover:bg-sky-400"
                    />
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Per-model table */}
        {(usage?.by_model?.length ?? 0) > 0 && (
          <div className="mt-4 overflow-x-auto">
            <table className="min-w-full divide-y divide-slate-200 text-xs dark:divide-slate-800">
              <thead>
                <tr className="text-left text-[11px] text-slate-400">
                  <th className="py-1.5 pr-3">供应商</th>
                  <th className="py-1.5 pr-3">槽位</th>
                  <th className="py-1.5 pr-3">Model ID</th>
                  <th className="py-1.5 pr-3 text-right">调用</th>
                  <th className="py-1.5 pr-3 text-right">Prompt</th>
                  <th className="py-1.5 pr-3 text-right">Completion</th>
                  <th className="py-1.5 text-right">Total</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200/60 font-mono dark:divide-slate-800/60">
                {usage!.by_model.map((row, idx) => (
                  <tr key={`${row.provider_id}-${row.slot}-${row.model_id}-${idx}`}>
                    <td className="py-2 pr-3 font-sans font-medium">{row.provider_name || row.provider_id}</td>
                    <td className="py-2 pr-3">{row.slot}</td>
                    <td className="py-2 pr-3">{row.model_id}</td>
                    <td className="py-2 pr-3 text-right">{row.calls}</td>
                    <td className="py-2 pr-3 text-right">{formatCompactNumber(row.prompt_tokens)}</td>
                    <td className="py-2 pr-3 text-right">{formatCompactNumber(row.completion_tokens)}</td>
                    <td className="py-2 text-right font-semibold">{formatCompactNumber(row.total_tokens)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Create / Edit Provider Modal */}
      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={editingProvider ? `编辑供应商 — ${editingProvider.name}` : '新增 LLM 供应商'}
        footer={
          <>
            <button type="button" onClick={() => setModalOpen(false)} className="ap-btn-secondary">
              取消
            </button>
            <button
              type="submit"
              form="llm-provider-form"
              disabled={saveProviderMutation.isPending}
              className="ap-btn-primary"
            >
              保存供应商
            </button>
          </>
        }
      >
        <form
          id="llm-provider-form"
          onSubmit={(e) => {
            e.preventDefault();
            saveProviderMutation.mutate();
          }}
          className="space-y-3"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                供应商名称 *
              </label>
              <input
                type="text"
                required
                value={pName}
                onChange={(e) => setPName(e.target.value)}
                placeholder="例如：DeepSeek / Local Ollama"
                className="ap-input"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                协议类型 *
              </label>
              <select
                value={pProtocol}
                onChange={(e) => {
                  const next = e.target.value as LLMProtocol;
                  setPProtocol(next);
                  if (!editingProvider) {
                    setPBaseUrl(PROTOCOL_DEFAULTS[next].baseUrl);
                    setPDefaultModel(PROTOCOL_DEFAULTS[next].model);
                  }
                }}
                className="ap-select w-full text-xs"
              >
                {(Object.entries(PROTOCOL_DEFAULTS) as [LLMProtocol, { label: string }][]).map(
                  ([k, v]) => (
                    <option key={k} value={k}>
                      {v.label}
                    </option>
                  ),
                )}
              </select>
            </div>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              Base URL *
            </label>
            <input
              type="url"
              required
              value={pBaseUrl}
              onChange={(e) => setPBaseUrl(e.target.value)}
              className="ap-input font-mono text-xs"
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                默认模型 ID
              </label>
              <input
                type="text"
                value={pDefaultModel}
                onChange={(e) => setPDefaultModel(e.target.value)}
                className="ap-input font-mono text-xs"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                API Key {editingProvider ? '（留空保留原加密密钥）' : pProtocol === 'ollama' ? '（Ollama 可留空）' : ''}
              </label>
              <input
                type="password"
                disabled={pClearKey}
                value={pApiKey}
                onChange={(e) => setPApiKey(e.target.value)}
                placeholder={editingProvider?.has_api_key ? editingProvider.api_key_masked : 'sk-...'}
                className="ap-input font-mono text-xs"
              />
            </div>
          </div>

          {editingProvider?.has_api_key && (
            <label className="flex items-center gap-2 text-xs text-rose-500">
              <input
                type="checkbox"
                checked={pClearKey}
                onChange={(e) => setPClearKey(e.target.checked)}
                className="h-3.5 w-3.5 accent-rose-600"
              />
              清空已保存的加密 API Key
            </label>
          )}

          <div>
            <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
              自定义 HTTP Headers（每行一条 Key: Value，可选）
            </label>
            <textarea
              rows={2}
              value={pHeadersText}
              onChange={(e) => setPHeadersText(e.target.value)}
              placeholder="HTTP-Referer: https://pulse.example.com"
              className="ap-input font-mono text-xs"
            />
          </div>

          <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300">
            <input
              type="checkbox"
              checked={pEnabled}
              onChange={(e) => setPEnabled(e.target.checked)}
              className="h-4 w-4 accent-sky-600"
            />
            启用此供应商
          </label>
        </form>
      </Modal>
    </div>
  );
};
