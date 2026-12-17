import React, { useEffect, useState } from 'react';
import { BellRing, Cpu, Laptop } from 'lucide-react';
import { useApp } from '@/context/AppContext';
import { DevicesSettingsTab } from './settings/DevicesSettingsTab';
import { LLMSettingsTab } from './settings/LLMSettingsTab';
import { WebhooksSettingsTab } from './settings/WebhooksSettingsTab';

export const SettingsPage: React.FC = () => {
  const { routeParams } = useApp();
  const [tab, setTab] = useState<'devices' | 'llm' | 'webhooks'>(
    routeParams.settingsTab ?? 'devices',
  );

  useEffect(() => {
    if (routeParams.settingsTab) {
      setTab(routeParams.settingsTab);
    }
  }, [routeParams.settingsTab]);

  return (
    <div className="space-y-4">
      <div className="inline-flex flex-wrap rounded-xl border border-slate-200 bg-white p-1 shadow-sm dark:border-slate-800 dark:bg-[#0f1624]">
        <button
          type="button"
          onClick={() => setTab('devices')}
          className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold transition ${
            tab === 'devices'
              ? 'bg-sky-600 text-white shadow-sm'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <Laptop className="h-3.5 w-3.5" />
          设备、Sidecar 与 MCP
        </button>
        <button
          type="button"
          onClick={() => setTab('llm')}
          className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold transition ${
            tab === 'llm'
              ? 'bg-sky-600 text-white shadow-sm'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <Cpu className="h-3.5 w-3.5" />
          模型接入中心 (LLM Hub)
        </button>
        <button
          type="button"
          onClick={() => setTab('webhooks')}
          className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold transition ${
            tab === 'webhooks'
              ? 'bg-sky-600 text-white shadow-sm'
              : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-slate-200'
          }`}
        >
          <BellRing className="h-3.5 w-3.5" />
          通知 Webhook 与运维备份
        </button>
      </div>

      {tab === 'devices' && <DevicesSettingsTab />}
      {tab === 'llm' && <LLMSettingsTab />}
      {tab === 'webhooks' && <WebhooksSettingsTab />}
    </div>
  );
};
