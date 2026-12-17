import React, { useMemo, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  CheckCircle2,
  FileCode2,
  FolderGit2,
  FolderOpen,
  FolderSearch,
  GitBranch,
  Globe,
  Loader2,
  RefreshCw,
  Sparkles,
} from 'lucide-react';
import type { Device, LocalGitRepoInfo, Project } from '@shared/contracts';
import { createProject, createProjectBinding } from '@/lib/api';
import { desktopBridge } from '@/lib/desktopBridge';
import {
  normalizeWorkspacePathKey,
  parseGitConfigText,
  parseGitRepoInput,
} from '@/lib/gitRepo';
import { useApp } from '@/context/AppContext';
import { Modal } from './Modal';

const REPO_COLORS = [
  '#38bdf8',
  '#818cf8',
  '#34d399',
  '#fbbf24',
  '#fb7185',
  '#a78bfa',
  '#2dd4bf',
  '#f97316',
];

interface DiscoveredRepoItem {
  info: LocalGitRepoInfo;
  selected: boolean;
  customName: string;
  existingProject?: Project;
}

interface ImportGitRepoModalProps {
  open: boolean;
  onClose: () => void;
  existingProjects: Project[];
  devices: Device[];
}

export const ImportGitRepoModal: React.FC<ImportGitRepoModalProps> = ({
  open,
  onClose,
  existingProjects,
  devices,
}) => {
  const queryClient = useQueryClient();
  const { pushToast } = useApp();
  const isDesktop = desktopBridge.isDesktop();

  const [tab, setTab] = useState<'local' | 'url'>(isDesktop ? 'local' : 'url');

  // Local folder scan / single inspect state (Desktop mode)
  const [localPathInput, setLocalPathInput] = useState('');
  const [busyDetect, setBusyDetect] = useState(false);
  const [detectError, setDetectError] = useState<string | null>(null);
  const [discovered, setDiscovered] = useState<DiscoveredRepoItem[]>([]);
  const [addToWatchWorkspaces, setAddToWatchWorkspaces] = useState(true);
  const [bindToDevice, setBindToDevice] = useState(true);
  const [selectedDeviceId, setSelectedDeviceId] = useState<string>(() => devices[0]?.id ?? '');

  // Remote URL / .git/config state (Web & Desktop)
  const [repoUrlInput, setRepoUrlInput] = useState('');
  const [urlProjectName, setUrlProjectName] = useState('');
  const [urlProjectDesc, setUrlProjectDesc] = useState('');
  const [urlColor, setUrlColor] = useState(REPO_COLORS[0]);
  const [gitConfigNotice, setGitConfigNotice] = useState<string | null>(null);
  const gitConfigFileRef = useRef<HTMLInputElement | null>(null);

  const projectByFP = useMemo(() => {
    const m = new Map<string, Project>();
    for (const p of existingProjects) {
      if (p.git_fingerprint) {
        m.set(p.git_fingerprint.toLowerCase(), p);
      }
    }
    return m;
  }, [existingProjects]);

  const parsedUrl = useMemo(() => parseGitRepoInput(repoUrlInput), [repoUrlInput]);
  const existingUrlProject = parsedUrl.fingerprint
    ? projectByFP.get(parsedUrl.fingerprint.toLowerCase())
    : undefined;

  const effectiveDeviceId = useMemo(() => {
    if (selectedDeviceId && devices.some((d) => d.id === selectedDeviceId)) {
      return selectedDeviceId;
    }
    return devices[0]?.id ?? '';
  }, [selectedDeviceId, devices]);

  const mergeDiscoveredRepos = (repos: LocalGitRepoInfo[]) => {
    setDiscovered((prev) => {
      const byRoot = new Map<string, DiscoveredRepoItem>();
      for (const item of prev) {
        byRoot.set(normalizeWorkspacePathKey(item.info.repo_root), item);
      }
      for (const r of repos) {
        if (!r.is_git_repo) continue;
        const key = normalizeWorkspacePathKey(r.repo_root);
        const existing = r.fingerprint ? projectByFP.get(r.fingerprint.toLowerCase()) : undefined;
        if (!byRoot.has(key)) {
          byRoot.set(key, {
            info: r,
            selected: !existing,
            customName: existing?.name || r.repo_name || 'Untitled Repo',
            existingProject: existing,
          });
        }
      }
      return Array.from(byRoot.values());
    });
  };

  const handleInspectSinglePath = async (targetPath: string) => {
    const p = targetPath.trim();
    if (!p) return;
    setBusyDetect(true);
    setDetectError(null);
    try {
      const info = await desktopBridge.inspectGitRepo(p);
      if (!info.is_git_repo) {
        setDetectError(`目录「${p}」不是 Git 仓库。如果想扫描其子目录中的多个仓库，请点击「扫描子目录」。`);
        return;
      }
      mergeDiscoveredRepos([info]);
      setLocalPathInput(info.repo_root);
    } catch (err) {
      setDetectError((err as Error).message);
    } finally {
      setBusyDetect(false);
    }
  };

  const handleScanDirectory = async (targetPath: string) => {
    const p = targetPath.trim();
    if (!p) return;
    setBusyDetect(true);
    setDetectError(null);
    try {
      const repos = await desktopBridge.scanGitRepos(p, 2);
      if (repos.length === 0) {
        setDetectError(`在「${p}」下未发现 Git 仓库（扫描深度 2 层）。`);
        return;
      }
      mergeDiscoveredRepos(repos);
      pushToast('success', `已自动识别 ${repos.length} 个本地 Git 仓库`);
    } catch (err) {
      setDetectError((err as Error).message);
    } finally {
      setBusyDetect(false);
    }
  };

  const handlePickSingleRepo = async () => {
    setDetectError(null);
    try {
      const res = await desktopBridge.pickDirectory('选择本地 Git 仓库文件夹');
      if (!res.path) return;
      setLocalPathInput(res.path);
      await handleInspectSinglePath(res.path);
    } catch (err) {
      setDetectError((err as Error).message);
    }
  };

  const handlePickScanFolder = async () => {
    setDetectError(null);
    try {
      const res = await desktopBridge.pickDirectory('选择代码根目录（将自动扫描下属 Git 仓库）');
      if (!res.path) return;
      setLocalPathInput(res.path);
      await handleScanDirectory(res.path);
    } catch (err) {
      setDetectError((err as Error).message);
    }
  };

  const handleGitConfigFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      const parsed = parseGitConfigText(text);
      if (!parsed || !parsed.parsed.fingerprint) {
        pushToast(
          'error',
          '未能从该文件中提取远程 Git 地址',
          '请确认选择的是仓库 .git/config 文件且已配置 [remote "..."] url',
        );
        return;
      }
      setRepoUrlInput(parsed.remoteUrl);
      if (!urlProjectName.trim() && parsed.parsed.repoName) {
        setUrlProjectName(parsed.parsed.repoName);
      }
      setGitConfigNotice(`已从本地配置 [${parsed.remoteName}] 提取远程地址并自动生成指纹`);
      pushToast('success', '已自动识别 Git 仓库指纹', parsed.parsed.fingerprint);
    } catch (err) {
      pushToast('error', '读取 .git/config 失败', (err as Error).message);
    }
  };

  const selectedLocalItems = discovered.filter((d) => d.selected);

  const importLocalMutation = useMutation({
    mutationFn: async () => {
      if (selectedLocalItems.length === 0) {
        throw new Error('请至少勾选一个要导入的 Git 仓库');
      }

      let createdCount = 0;
      let boundCount = 0;
      const watchPathsToAdd: string[] = [];

      for (let idx = 0; idx < selectedLocalItems.length; idx += 1) {
        const item = selectedLocalItems[idx];
        const fp = item.info.fingerprint;
        let project = item.existingProject ?? (fp ? projectByFP.get(fp.toLowerCase()) : undefined);

        if (!project) {
          const name = item.customName.trim() || item.info.repo_name || 'Untitled Project';
          const color = REPO_COLORS[(existingProjects.length + idx) % REPO_COLORS.length];
          project = await createProject({
            name,
            git_fingerprint: fp,
            status: 'active',
            color,
          });
          createdCount += 1;
        }

        if (bindToDevice && effectiveDeviceId && item.info.repo_root) {
          await createProjectBinding(project.id, {
            device_id: effectiveDeviceId,
            local_path: item.info.repo_root,
            git_fingerprint: fp,
          });
          boundCount += 1;
        }

        if (addToWatchWorkspaces && item.info.repo_root) {
          watchPathsToAdd.push(item.info.repo_root);
        }
      }

      let addedWatchCount = 0;
      if (isDesktop && addToWatchWorkspaces && watchPathsToAdd.length > 0) {
        try {
          const cfg = await desktopBridge.loadLocalConfig();
          const existingKeys = new Set(
            (cfg.watch_workspaces ?? []).map(normalizeWorkspacePathKey),
          );
          const nextWatch = [...(cfg.watch_workspaces ?? [])];
          for (const wp of watchPathsToAdd) {
            const key = normalizeWorkspacePathKey(wp);
            if (!existingKeys.has(key)) {
              existingKeys.add(key);
              nextWatch.push(wp);
              addedWatchCount += 1;
            }
          }
          if (addedWatchCount > 0) {
            await desktopBridge.saveLocalConfig(
              { ...cfg, watch_workspaces: nextWatch },
              true,
            );
          }
        } catch {
          // Saving local daemon watch_workspaces is best-effort; project import already succeeded.
        }
      }

      return { createdCount, boundCount, addedWatchCount };
    },
    onSuccess: ({ createdCount, boundCount, addedWatchCount }) => {
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['projects'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      void queryClient.invalidateQueries({ queryKey: ['desktop-local-config'] });
      void queryClient.invalidateQueries({ queryKey: ['desktop-daemon-status'] });
      const parts: string[] = [];
      if (createdCount > 0) parts.push(`新建 ${createdCount} 个项目`);
      if (boundCount > 0) parts.push(`绑定 ${boundCount} 个本机目录`);
      if (addedWatchCount > 0) parts.push(`加入 ${addedWatchCount} 个监听目录`);
      pushToast('success', 'Git 仓库导入完成', parts.join(' · ') || '已更新');
      setDiscovered([]);
      setLocalPathInput('');
      onClose();
    },
    onError: (err: Error) => pushToast('error', '导入 Git 仓库失败', err.message),
  });

  const importUrlMutation = useMutation({
    mutationFn: async () => {
      if (!parsedUrl.fingerprint) {
        throw new Error('请输入有效的 Git 仓库地址（HTTPS / SSH / 网页链接）');
      }
      if (existingUrlProject) {
        throw new Error(`指纹 ${parsedUrl.fingerprint} 已关联到项目「${existingUrlProject.name}」`);
      }
      const name = urlProjectName.trim() || parsedUrl.repoName;
      if (!name) {
        throw new Error('请填写项目名称');
      }
      return createProject({
        name,
        description: urlProjectDesc.trim(),
        git_fingerprint: parsedUrl.fingerprint,
        status: 'active',
        color: urlColor,
      });
    },
    onSuccess: (proj) => {
      void queryClient.invalidateQueries({ queryKey: ['dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['projects'] });
      void queryClient.invalidateQueries({ queryKey: ['timeline'] });
      pushToast('success', `已添加 Git 仓库「${proj.name}」`, `自动识别指纹：${proj.git_fingerprint}`);
      setRepoUrlInput('');
      setUrlProjectName('');
      setUrlProjectDesc('');
      setGitConfigNotice(null);
      onClose();
    },
    onError: (err: Error) => pushToast('error', '添加 Git 仓库失败', err.message),
  });

  const activeFooter =
    tab === 'local' && isDesktop ? (
      <>
        <button type="button" onClick={onClose} className="ap-btn-secondary">
          取消
        </button>
        <button
          type="button"
          disabled={selectedLocalItems.length === 0 || importLocalMutation.isPending}
          onClick={() => importLocalMutation.mutate()}
          className="ap-btn-primary"
        >
          {importLocalMutation.isPending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              正在导入...
            </>
          ) : (
            <>
              <FolderGit2 className="h-3.5 w-3.5" />
              一键导入所选仓库 ({selectedLocalItems.length})
            </>
          )}
        </button>
      </>
    ) : (
      <>
        <button type="button" onClick={onClose} className="ap-btn-secondary">
          取消
        </button>
        <button
          type="submit"
          form="import-git-url-form"
          disabled={!parsedUrl.fingerprint || Boolean(existingUrlProject) || importUrlMutation.isPending}
          className="ap-btn-primary"
        >
          {importUrlMutation.isPending ? '正在创建...' : '添加为项目'}
        </button>
      </>
    );

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="添加 Git 仓库（自动识别指纹）"
      subtitle="选择本机仓库目录或粘贴任意 Git 链接，系统自动提取跨设备统一指纹与项目名称"
      maxWidthClass="max-w-2xl"
      footer={activeFooter}
    >
      <div className="space-y-4">
        {/* Mode Switcher */}
        <div className="inline-flex rounded-lg border border-slate-200 bg-slate-100 p-0.5 text-xs dark:border-slate-700 dark:bg-slate-900">
          {isDesktop && (
            <button
              type="button"
              onClick={() => setTab('local')}
              className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 font-medium transition ${
                tab === 'local'
                  ? 'bg-white text-sky-600 shadow-sm dark:bg-slate-800 dark:text-sky-300'
                  : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
              }`}
            >
              <FolderOpen className="h-3.5 w-3.5" />
              本地仓库目录 / 批量扫描
            </button>
          )}
          <button
            type="button"
            onClick={() => setTab('url')}
            className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 font-medium transition ${
              tab === 'url' || !isDesktop
                ? 'bg-white text-sky-600 shadow-sm dark:bg-slate-800 dark:text-sky-300'
                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400'
            }`}
          >
            <Globe className="h-3.5 w-3.5" />
            粘贴 Git 仓库链接 / .git/config
          </button>
        </div>

        {/* Desktop Local Git Repo Picker & Scanner */}
        {tab === 'local' && isDesktop ? (
          <div className="space-y-3.5">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <button
                type="button"
                disabled={busyDetect}
                onClick={() => void handlePickSingleRepo()}
                className="flex items-center gap-3 rounded-xl border border-sky-500/35 bg-sky-500/5 p-3 text-left transition hover:border-sky-500/70 hover:bg-sky-500/10"
              >
                <FolderGit2 className="h-5 w-5 shrink-0 text-sky-500" />
                <div>
                  <div className="text-xs font-semibold text-slate-900 dark:text-white">
                    选择单个本地 Git 仓库
                  </div>
                  <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                    自动读取 remote 或无远程时的根提交指纹
                  </div>
                </div>
              </button>
              <button
                type="button"
                disabled={busyDetect}
                onClick={() => void handlePickScanFolder()}
                className="flex items-center gap-3 rounded-xl border border-indigo-500/35 bg-indigo-500/5 p-3 text-left transition hover:border-indigo-500/70 hover:bg-indigo-500/10"
              >
                <FolderSearch className="h-5 w-5 shrink-0 text-indigo-500" />
                <div>
                  <div className="text-xs font-semibold text-slate-900 dark:text-white">
                    扫描代码目录批量发现
                  </div>
                  <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                    例如选择 E:\Projects，一次性识别所有仓库
                  </div>
                </div>
              </button>
            </div>

            <div className="flex gap-2">
              <input
                type="text"
                value={localPathInput}
                onChange={(e) => setLocalPathInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    void handleInspectSinglePath(localPathInput);
                  }
                }}
                placeholder="也可直接粘贴本机路径，如 E:\Projects\AgentPulse 或 /home/dev/projects"
                className="ap-input py-1.5 font-mono text-xs"
              />
              <button
                type="button"
                disabled={busyDetect || !localPathInput.trim()}
                onClick={() => void handleInspectSinglePath(localPathInput)}
                className="ap-btn-secondary shrink-0 py-1.5 text-xs"
              >
                {busyDetect ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : '识别'}
              </button>
              <button
                type="button"
                disabled={busyDetect || !localPathInput.trim()}
                onClick={() => void handleScanDirectory(localPathInput)}
                className="ap-btn-secondary shrink-0 py-1.5 text-xs"
              >
                扫描子目录
              </button>
            </div>

            {detectError && (
              <div className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-600 dark:text-rose-400">
                {detectError}
              </div>
            )}

            {discovered.length > 0 && (
              <div className="space-y-2.5">
                <div className="flex items-center justify-between text-xs">
                  <span className="font-semibold text-slate-700 dark:text-slate-200">
                    已识别的本地 Git 仓库 ({discovered.length})
                  </span>
                  <div className="flex items-center gap-3 text-[11px]">
                    <button
                      type="button"
                      onClick={() =>
                        setDiscovered((prev) => prev.map((x) => ({ ...x, selected: true })))
                      }
                      className="text-sky-600 hover:underline dark:text-sky-400"
                    >
                      全选
                    </button>
                    <button
                      type="button"
                      onClick={() => setDiscovered([])}
                      className="text-slate-400 hover:underline"
                    >
                      清空列表
                    </button>
                  </div>
                </div>

                <div className="max-h-64 space-y-2 overflow-y-auto pr-1">
                  {discovered.map((item, idx) => (
                    <div
                      key={item.info.repo_root}
                      className={`rounded-lg border p-3 transition ${
                        item.selected
                          ? 'border-sky-500/50 bg-sky-500/5'
                          : 'border-slate-200 dark:border-slate-800'
                      }`}
                    >
                      <div className="flex items-start gap-2.5">
                        <input
                          type="checkbox"
                          checked={item.selected}
                          onChange={(e) => {
                            const checked = e.target.checked;
                            setDiscovered((prev) =>
                              prev.map((x, i) => (i === idx ? { ...x, selected: checked } : x)),
                            );
                          }}
                          className="mt-1 h-4 w-4 accent-sky-600"
                        />
                        <div className="min-w-0 flex-1 space-y-1.5">
                          <div className="flex flex-wrap items-center gap-2">
                            <input
                              type="text"
                              value={item.customName}
                              disabled={Boolean(item.existingProject)}
                              onChange={(e) => {
                                const val = e.target.value;
                                setDiscovered((prev) =>
                                  prev.map((x, i) => (i === idx ? { ...x, customName: val } : x)),
                                );
                              }}
                              className="ap-input w-48 py-1 text-xs font-semibold"
                              aria-label="仓库项目名称"
                            />
                            {item.existingProject ? (
                              <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
                                <CheckCircle2 className="h-3 w-3" />
                                已关联项目「{item.existingProject.name}」
                              </span>
                            ) : (
                              <span className="rounded-full bg-sky-500/15 px-2 py-0.5 text-[10px] font-medium text-sky-600 dark:text-sky-300">
                                将新建项目
                              </span>
                            )}
                            {item.info.branch && (
                              <span className="inline-flex items-center gap-1 rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[10px] text-slate-600 dark:bg-slate-800 dark:text-slate-300">
                                <GitBranch className="h-2.5 w-2.5" />
                                {item.info.branch}
                                {item.info.head_commit ? ` @ ${item.info.head_commit}` : ''}
                              </span>
                            )}
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                            <span className="text-slate-400">自动识别指纹：</span>
                            {item.info.fingerprint ? (
                              <code className="rounded bg-slate-900/5 px-1.5 py-0.5 font-mono text-sky-700 dark:bg-slate-800 dark:text-sky-300">
                                {item.info.fingerprint}
                              </code>
                            ) : (
                              <span className="text-amber-600 dark:text-amber-400">
                                暂无 remote 且尚未提交（将按本机路径绑定）
                              </span>
                            )}
                            {item.info.fingerprint.startsWith('root:') && (
                              <span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] text-amber-700 dark:text-amber-300">
                                无远程·根提交指纹
                              </span>
                            )}
                          </div>

                          <div className="truncate font-mono text-[10px] text-slate-400">
                            {item.info.repo_root}
                            {item.info.remote_url ? ` · ${item.info.remote_url}` : ''}
                          </div>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>

                {/* Post-import automation options */}
                <div className="ap-card-subtle space-y-2 p-3 text-xs">
                  <label className="flex items-center gap-2 text-slate-700 dark:text-slate-200">
                    <input
                      type="checkbox"
                      checked={addToWatchWorkspaces}
                      onChange={(e) => setAddToWatchWorkspaces(e.target.checked)}
                      className="h-4 w-4 accent-sky-600"
                    />
                    同时加入本机 Sidecar 监听目录 (watch_workspaces)，自动上报分支与活跃状态
                  </label>
                  {devices.length > 0 && (
                    <div className="flex flex-wrap items-center gap-2">
                      <label className="flex items-center gap-2 text-slate-700 dark:text-slate-200">
                        <input
                          type="checkbox"
                          checked={bindToDevice}
                          onChange={(e) => setBindToDevice(e.target.checked)}
                          className="h-4 w-4 accent-sky-600"
                        />
                        自动写入设备目录绑定：
                      </label>
                      <select
                        value={effectiveDeviceId}
                        disabled={!bindToDevice}
                        onChange={(e) => setSelectedDeviceId(e.target.value)}
                        className="ap-select py-1 text-xs"
                      >
                        {devices.map((d) => (
                          <option key={d.id} value={d.id}>
                            {d.name} ({d.os})
                          </option>
                        ))}
                      </select>
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>
        ) : (
          /* Remote URL & .git/config Parser Form (Browser + Desktop) */
          <form
            id="import-git-url-form"
            onSubmit={(e) => {
              e.preventDefault();
              importUrlMutation.mutate();
            }}
            className="space-y-3.5"
          >
            <div>
              <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
                <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                  Git 仓库地址 *
                </label>
                <div className="flex items-center gap-2">
                  <input
                    ref={gitConfigFileRef}
                    type="file"
                    className="hidden"
                    onChange={(e) => void handleGitConfigFileChange(e)}
                  />
                  <button
                    type="button"
                    onClick={() => gitConfigFileRef.current?.click()}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-sky-600 hover:underline dark:text-sky-400"
                  >
                    <FileCode2 className="h-3.5 w-3.5" />
                    读取本地 .git/config 自动提取
                  </button>
                </div>
              </div>
              <input
                type="text"
                required
                value={repoUrlInput}
                onChange={(e) => {
                  const val = e.target.value;
                  setRepoUrlInput(val);
                  setGitConfigNotice(null);
                  const next = parseGitRepoInput(val);
                  if (next.repoName && (!urlProjectName.trim() || urlProjectName === parsedUrl.repoName)) {
                    setUrlProjectName(next.repoName);
                  }
                }}
                className="ap-input font-mono text-xs"
                placeholder="粘贴 https://github.com/user/repo、git@github.com:user/repo.git 或 git clone ..."
              />
              {gitConfigNotice && (
                <p className="mt-1 text-[11px] text-emerald-600 dark:text-emerald-400">
                  {gitConfigNotice}
                </p>
              )}
            </div>

            {parsedUrl.fingerprint && (
              <div
                className={`rounded-lg border p-3 text-xs ${
                  existingUrlProject
                    ? 'border-amber-500/40 bg-amber-500/10 text-amber-800 dark:text-amber-200'
                    : 'border-emerald-500/35 bg-emerald-500/10 text-emerald-800 dark:text-emerald-200'
                }`}
              >
                <div className="flex flex-wrap items-center gap-2">
                  <Sparkles className="h-3.5 w-3.5 shrink-0" />
                  <span className="font-medium">已自动识别指纹：</span>
                  <code className="rounded bg-slate-900/10 px-1.5 py-0.5 font-mono text-[11px] dark:bg-slate-950/60">
                    {parsedUrl.fingerprint}
                  </code>
                </div>
                {existingUrlProject && (
                  <p className="mt-1 text-[11px]">
                    该仓库指纹已关联到现有项目「{existingUrlProject.name}」，无需重复创建。
                  </p>
                )}
              </div>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  项目名称 *
                </label>
                <input
                  type="text"
                  required
                  value={urlProjectName}
                  onChange={(e) => setUrlProjectName(e.target.value)}
                  className="ap-input"
                  placeholder="输入仓库链接后将自动识别"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                  标识色
                </label>
                <div className="flex flex-wrap items-center gap-2 pt-1.5">
                  {REPO_COLORS.map((c) => (
                    <button
                      key={c}
                      type="button"
                      onClick={() => setUrlColor(c)}
                      className={`h-6 w-6 rounded-full border-2 transition ${
                        urlColor === c ? 'scale-110 border-white ring-2 ring-sky-500' : 'border-transparent'
                      }`}
                      style={{ backgroundColor: c }}
                      aria-label={`选择颜色 ${c}`}
                    />
                  ))}
                </div>
              </div>
            </div>

            <div>
              <label className="mb-1 block text-xs font-medium text-slate-600 dark:text-slate-300">
                项目描述（可选）
              </label>
              <textarea
                rows={2}
                value={urlProjectDesc}
                onChange={(e) => setUrlProjectDesc(e.target.value)}
                className="ap-input"
                placeholder="简述项目用途或技术栈..."
              />
            </div>

            {!isDesktop && (
              <div className="ap-card-subtle flex items-start gap-2 p-2.5 text-[11px] text-slate-500 dark:text-slate-400">
                <RefreshCw className="mt-0.5 h-3.5 w-3.5 shrink-0 text-sky-500" />
                <span>
                  如果是未配置远程地址的纯本地仓库，可在 Tauri 桌面端直接选择文件夹识别，或在本地终端执行{' '}
                  <code className="rounded bg-slate-200/70 px-1 py-0.5 font-mono text-slate-700 dark:bg-slate-800 dark:text-slate-200">
                    agentpulse repo add .
                  </code>{' '}
                  自动同步。
                </span>
              </div>
            )}
          </form>
        )}
      </div>
    </Modal>
  );
};
