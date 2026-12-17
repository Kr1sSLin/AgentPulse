use std::sync::Arc;
use std::thread;
use tauri::menu::{CheckMenuItem, Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, Wry};

use crate::sidecar::{DaemonRuntimeStatus, DesktopSyncState, SidecarManager};

pub const TRAY_ID: &str = "agentpulse-tray";

const MENU_STATUS_ID: &str = "tray_status";
const MENU_OPEN_ID: &str = "tray_open";
const MENU_SYNC_NOW_ID: &str = "tray_sync_now";
const MENU_TOGGLE_WATCHER_ID: &str = "tray_toggle_watcher";
const MENU_AUTOSTART_ID: &str = "tray_autostart";
const MENU_QUIT_ID: &str = "tray_quit";

pub struct TrayMenuState {
    status_item: MenuItem<Wry>,
    toggle_item: MenuItem<Wry>,
    autostart_item: CheckMenuItem<Wry>,
}

pub fn format_status_label(status: &DaemonRuntimeStatus) -> String {
    match status.sync_state {
        DesktopSyncState::Synced => "状态：正常（已同步）".to_string(),
        DesktopSyncState::Syncing => "状态：同步中...".to_string(),
        DesktopSyncState::OfflinePending => {
            format!("状态：离线待补传 {} 条", status.pending_outbox)
        }
        DesktopSyncState::Error => "状态：同步异常".to_string(),
        DesktopSyncState::Stopped => "状态：已暂停监听".to_string(),
    }
}

pub fn format_tray_tooltip(status: &DaemonRuntimeStatus) -> String {
    match status.sync_state {
        DesktopSyncState::Synced => {
            format!("AgentPulse — 正常（已监听 {} 个日志）", status.tracked_files)
        }
        DesktopSyncState::Syncing => "AgentPulse — 正在立即同步...".to_string(),
        DesktopSyncState::OfflinePending => {
            format!("AgentPulse — 离线待补传 {} 条", status.pending_outbox)
        }
        DesktopSyncState::Error => {
            if let Some(ref err) = status.last_error {
                format!("AgentPulse — 异常：{err}")
            } else {
                "AgentPulse — 同步异常".to_string()
            }
        }
        DesktopSyncState::Stopped => "AgentPulse — 已暂停本地监听".to_string(),
    }
}

pub fn show_main_window(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.unminimize();
        let _ = window.show();
        let _ = window.set_focus();
    }
}

pub fn setup_tray(app: &AppHandle, sidecar: Arc<SidecarManager>) -> tauri::Result<()> {
    let initial = sidecar.snapshot();

    let status_item = MenuItem::with_id(
        app,
        MENU_STATUS_ID,
        format_status_label(&initial),
        false,
        None::<&str>,
    )?;
    let sep_top = PredefinedMenuItem::separator(app)?;
    let open_item = MenuItem::with_id(
        app,
        MENU_OPEN_ID,
        "打开 AgentPulse 控制台",
        true,
        None::<&str>,
    )?;
    let sync_item = MenuItem::with_id(
        app,
        MENU_SYNC_NOW_ID,
        "立即同步 (Sync Now)",
        true,
        None::<&str>,
    )?;
    let toggle_label = if initial.watcher_enabled {
        "暂停本地监听"
    } else {
        "恢复本地监听"
    };
    let toggle_item =
        MenuItem::with_id(app, MENU_TOGGLE_WATCHER_ID, toggle_label, true, None::<&str>)?;
    let autostart_item = CheckMenuItem::with_id(
        app,
        MENU_AUTOSTART_ID,
        "开机自启",
        true,
        initial.autostart_enabled,
        None::<&str>,
    )?;
    let sep_bottom = PredefinedMenuItem::separator(app)?;
    let quit_item = MenuItem::with_id(
        app,
        MENU_QUIT_ID,
        "退出 AgentPulse",
        true,
        None::<&str>,
    )?;

    let menu = Menu::with_items(
        app,
        &[
            &status_item,
            &sep_top,
            &open_item,
            &sync_item,
            &toggle_item,
            &autostart_item,
            &sep_bottom,
            &quit_item,
        ],
    )?;

    app.manage(TrayMenuState {
        status_item,
        toggle_item,
        autostart_item,
    });

    let mut builder = TrayIconBuilder::with_id(TRAY_ID)
        .menu(&menu)
        .tooltip(format_tray_tooltip(&initial))
        .show_menu_on_left_click(false)
        .on_menu_event(|app_handle, event| {
            handle_tray_menu_event(app_handle, event.id().as_ref());
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                show_main_window(tray.app_handle());
            }
        });

    if let Some(icon) = app.default_window_icon() {
        builder = builder.icon(icon.to_owned());
    }

    builder.build(app)?;
    Ok(())
}

pub fn refresh_tray(app: &AppHandle, status: &DaemonRuntimeStatus) {
    if let Some(state) = app.try_state::<TrayMenuState>() {
        let _ = state.status_item.set_text(format_status_label(status));
        let toggle_text = if status.watcher_enabled {
            "暂停本地监听"
        } else {
            "恢复本地监听"
        };
        let _ = state.toggle_item.set_text(toggle_text);
        let _ = state.autostart_item.set_checked(status.autostart_enabled);
    }

    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        let _ = tray.set_tooltip(Some(format_tray_tooltip(status)));
    }
}

fn handle_tray_menu_event(app: &AppHandle, item_id: &str) {
    match item_id {
        MENU_OPEN_ID => {
            show_main_window(app);
        }
        MENU_SYNC_NOW_ID => {
            if let Some(sidecar) = app.try_state::<Arc<SidecarManager>>() {
                let manager = Arc::clone(sidecar.inner());
                let handle = app.clone();
                thread::spawn(move || {
                    let _ = manager.sync_now(&handle);
                });
            }
        }
        MENU_TOGGLE_WATCHER_ID => {
            if let Some(sidecar) = app.try_state::<Arc<SidecarManager>>() {
                let manager = Arc::clone(sidecar.inner());
                let handle = app.clone();
                thread::spawn(move || {
                    let snap = manager.snapshot();
                    if snap.watcher_enabled {
                        let _ = manager.stop(&handle);
                    } else {
                        let _ = manager.start(&handle);
                    }
                });
            }
        }
        MENU_AUTOSTART_ID => {
            if let Some(sidecar) = app.try_state::<Arc<SidecarManager>>() {
                let manager = Arc::clone(sidecar.inner());
                let handle = app.clone();
                thread::spawn(move || {
                    let next_enabled = !manager.snapshot().autostart_enabled;
                    if manager.set_autostart_enabled(&handle, next_enabled).is_err() {
                        refresh_tray(&handle, &manager.snapshot());
                    }
                });
            }
        }
        MENU_QUIT_ID => {
            if let Some(sidecar) = app.try_state::<Arc<SidecarManager>>() {
                sidecar.shutdown();
            }
            app.exit(0);
        }
        _ => {}
    }
}
