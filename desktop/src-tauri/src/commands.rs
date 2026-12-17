use serde::{Deserialize, Serialize};
use std::sync::Arc;
use tauri::{AppHandle, State};

use crate::mcp_snippets::{build_mcp_snippets, MCPSnippets};
use crate::sidecar::{DaemonRuntimeStatus, LocalDaemonConfig, SidecarManager};

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct AutostartResult {
    pub enabled: bool,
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
