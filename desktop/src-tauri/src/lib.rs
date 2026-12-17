pub mod autostart;
pub mod commands;
pub mod mcp_snippets;
pub mod sidecar;
pub mod tray;

use std::sync::Arc;
use tauri::{Manager, RunEvent, WindowEvent};

use crate::sidecar::SidecarManager;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let start_minimized = std::env::args().any(|arg| arg == "--minimized");

    let app = tauri::Builder::default()
        .setup(move |app| {
            let resource_dir = app.path().resource_dir().ok();
            let sidecar = SidecarManager::new(resource_dir);
            app.manage(Arc::clone(&sidecar));

            tray::setup_tray(app.handle(), Arc::clone(&sidecar))?;
            sidecar.start_supervisor(app.handle().clone());

            if start_minimized {
                if let Some(window) = app.get_webview_window("main") {
                    let _ = window.hide();
                }
            }

            Ok(())
        })
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                // Keep AgentPulse running in the system tray so local daemon sync continues.
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .invoke_handler(tauri::generate_handler![
            commands::desktop_get_daemon_status,
            commands::desktop_load_local_config,
            commands::desktop_save_local_config,
            commands::desktop_control_daemon,
            commands::desktop_get_mcp_snippets,
            commands::desktop_set_autostart,
            commands::desktop_pick_directory,
            commands::desktop_inspect_git_repo,
            commands::desktop_scan_git_repos,
        ])
        .build(tauri::generate_context!())
        .expect("error while building AgentPulse desktop application");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            if let Some(sidecar) = app_handle.try_state::<Arc<SidecarManager>>() {
                sidecar.shutdown();
            }
        }
    });
}
