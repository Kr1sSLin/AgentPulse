use serde::{Deserialize, Serialize};
use std::sync::Arc;
use tauri::{AppHandle, State};

use crate::mcp_snippets::{build_mcp_snippets, MCPSnippets};
use crate::sidecar::{
    pick_local_directory, DaemonRuntimeStatus, LocalDaemonConfig, LocalGitRepoInfo, SidecarManager,
};

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AutostartResult {
    pub enabled: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct PickDirectoryResult {
    pub path: Option<String>,
}

#[tauri::command]
pub async fn desktop_get_daemon_status(
    app: AppHandle,
    sidecar: State<'_, Arc<SidecarManager>>,
) -> Result<DaemonRuntimeStatus, String> {
    let manager = Arc::clone(sidecar.inner());
    tauri::async_runtime::spawn_blocking(move || manager.refresh_status(&app))
        .await
        .map_err(|e| format!("failed to poll daemon status: {e}"))
}

#[tauri::command]
pub fn desktop_load_local_config(
    sidecar: State<'_, Arc<SidecarManager>>,
) -> Result<LocalDaemonConfig, String> {
    sidecar.load_config()
}

#[tauri::command]
pub async fn desktop_save_local_config(
    app: AppHandle,
    sidecar: State<'_, Arc<SidecarManager>>,
    config: LocalDaemonConfig,
    restart_daemon: Option<bool>,
) -> Result<DaemonRuntimeStatus, String> {
    let manager = Arc::clone(sidecar.inner());
    tauri::async_runtime::spawn_blocking(move || {
        manager.save_config(&app, &config, restart_daemon)
    })
    .await
    .map_err(|e| format!("failed to save local daemon config: {e}"))?
}

#[tauri::command]
pub async fn desktop_control_daemon(
    app: AppHandle,
    sidecar: State<'_, Arc<SidecarManager>>,
    action: String,
) -> Result<DaemonRuntimeStatus, String> {
    let manager = Arc::clone(sidecar.inner());
    tauri::async_runtime::spawn_blocking(move || match action.trim() {
        "start" => manager.start(&app),
        "stop" => manager.stop(&app),
        "restart" => manager.restart(&app),
        "sync_now" => manager.sync_now(&app),
        other => Err(format!(
            "unsupported daemon control action '{other}': expected start, stop, restart, or sync_now"
        )),
    })
    .await
    .map_err(|e| format!("failed to control daemon: {e}"))?
}

#[tauri::command]
pub fn desktop_get_mcp_snippets(
    sidecar: State<'_, Arc<SidecarManager>>,
) -> Result<MCPSnippets, String> {
    let (binary_path, config_path) = sidecar.current_paths();
    Ok(build_mcp_snippets(&binary_path, &config_path))
}

#[tauri::command]
pub fn desktop_set_autostart(
    app: AppHandle,
    sidecar: State<'_, Arc<SidecarManager>>,
    enabled: bool,
) -> Result<AutostartResult, String> {
    let actual = sidecar.set_autostart_enabled(&app, enabled)?;
    Ok(AutostartResult { enabled: actual })
}

#[tauri::command]
pub async fn desktop_pick_directory(
    title: Option<String>,
) -> Result<PickDirectoryResult, String> {
    let path = tauri::async_runtime::spawn_blocking(move || {
        pick_local_directory(title.as_deref())
    })
    .await
    .map_err(|e| format!("failed to run directory picker: {e}"))??;
    Ok(PickDirectoryResult { path })
}

#[tauri::command]
pub async fn desktop_inspect_git_repo(
    sidecar: State<'_, Arc<SidecarManager>>,
    path: String,
) -> Result<LocalGitRepoInfo, String> {
    let manager = Arc::clone(sidecar.inner());
    tauri::async_runtime::spawn_blocking(move || manager.inspect_git_repo(&path))
        .await
        .map_err(|e| format!("failed to inspect git repo: {e}"))?
}

#[tauri::command]
pub async fn desktop_scan_git_repos(
    sidecar: State<'_, Arc<SidecarManager>>,
    root_path: String,
    max_depth: Option<u32>,
) -> Result<Vec<LocalGitRepoInfo>, String> {
    let manager = Arc::clone(sidecar.inner());
    tauri::async_runtime::spawn_blocking(move || manager.scan_git_repos(&root_path, max_depth))
        .await
        .map_err(|e| format!("failed to scan git repos: {e}"))?
}
