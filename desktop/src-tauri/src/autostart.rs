use std::path::Path;

#[cfg(target_os = "windows")]
const RUN_SUBKEY: &str = r"Software\Microsoft\Windows\CurrentVersion\Run";
#[cfg(target_os = "windows")]
const APP_VALUE_NAME: &str = "AgentPulse";

#[cfg(target_os = "linux")]
const LINUX_DESKTOP_FILENAME: &str = "agentpulse.desktop";

fn clean_exe_path(path: &Path) -> String {
    let raw = path.to_string_lossy().to_string();
    #[cfg(windows)]
    {
        if let Some(stripped) = raw.strip_prefix(r"\\?\") {
            return stripped.to_string();
        }
    }
    raw
}

#[cfg(target_os = "windows")]
pub fn is_enabled() -> bool {
    use winreg::enums::{HKEY_CURRENT_USER, KEY_READ};
    use winreg::RegKey;

    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let Ok(key) = hkcu.open_subkey_with_flags(RUN_SUBKEY, KEY_READ) else {
        return false;
    };
    match key.get_value::<String, _>(APP_VALUE_NAME) {
        Ok(val) => !val.trim().is_empty(),
        Err(_) => false,
    }
}

#[cfg(target_os = "windows")]
pub fn set_enabled(enabled: bool) -> Result<bool, String> {
    use std::io::ErrorKind;
    use winreg::enums::HKEY_CURRENT_USER;
    use winreg::RegKey;

    let hkcu = RegKey::predef(HKEY_CURRENT_USER);
    let (key, _) = hkcu
        .create_subkey(RUN_SUBKEY)
        .map_err(|e| format!("failed to open Windows Run registry key: {e}"))?;

    if enabled {
        let exe = std::env::current_exe()
            .map_err(|e| format!("failed to resolve desktop executable path: {e}"))?;
        let launch_cmd = format!("\"{}\" --minimized", clean_exe_path(&exe));
        key.set_value(APP_VALUE_NAME, &launch_cmd)
            .map_err(|e| format!("failed to write Windows autostart registry entry: {e}"))?;
        Ok(true)
    } else {
        match key.delete_value(APP_VALUE_NAME) {
            Ok(()) => Ok(false),
            Err(e) if e.kind() == ErrorKind::NotFound => Ok(false),
            Err(e) => Err(format!(
                "failed to remove Windows autostart registry entry: {e}"
            )),
        }
    }
}

#[cfg(target_os = "linux")]
fn linux_autostart_entry_path() -> Result<std::path::PathBuf, String> {
    if let Ok(xdg_cfg) = std::env::var("XDG_CONFIG_HOME") {
        let trimmed = xdg_cfg.trim();
        if !trimmed.is_empty() {
            return Ok(std::path::PathBuf::from(trimmed)
                .join("autostart")
                .join(LINUX_DESKTOP_FILENAME));
        }
    }
    let home = dirs::home_dir()
        .ok_or_else(|| "unable to determine user home directory for XDG autostart".to_string())?;
    Ok(home
        .join(".config")
        .join("autostart")
        .join(LINUX_DESKTOP_FILENAME))
}

#[cfg(target_os = "linux")]
fn render_linux_desktop_entry(exe_path: &str) -> String {
    let escaped = exe_path.replace('\\', "\\\\").replace('"', "\\\"");
    format!(
        "[Desktop Entry]\n\
         Type=Application\n\
         Version=1.0\n\
         Name=AgentPulse\n\
         Comment=Multi-Device Agent Control Plane & Local Sync Daemon\n\
         Exec=\"{escaped}\" --minimized\n\
         Terminal=false\n\
         StartupNotify=false\n\
         X-GNOME-Autostart-enabled=true\n"
    )
}

#[cfg(target_os = "linux")]
pub fn is_enabled() -> bool {
    let Ok(entry_path) = linux_autostart_entry_path() else {
        return false;
    };
    let Ok(content) = std::fs::read_to_string(entry_path) else {
        return false;
    };
    let disabled = content.lines().any(|line| {
        let l = line.trim();
        l.eq_ignore_ascii_case("Hidden=true")
            || l.eq_ignore_ascii_case("X-GNOME-Autostart-enabled=false")
    });
    !disabled
}

#[cfg(target_os = "linux")]
pub fn set_enabled(enabled: bool) -> Result<bool, String> {
    use std::io::ErrorKind;

    let entry_path = linux_autostart_entry_path()?;
    if enabled {
        if let Some(parent) = entry_path.parent() {
            std::fs::create_dir_all(parent)
                .map_err(|e| format!("failed to create autostart directory: {e}"))?;
        }
        let exe = std::env::current_exe()
            .map_err(|e| format!("failed to resolve desktop executable path: {e}"))?;
        let content = render_linux_desktop_entry(&clean_exe_path(&exe));
        std::fs::write(&entry_path, content)
            .map_err(|e| format!("failed to write {}: {e}", entry_path.display()))?;
        Ok(true)
    } else {
        match std::fs::remove_file(&entry_path) {
            Ok(()) => Ok(false),
            Err(e) if e.kind() == ErrorKind::NotFound => Ok(false),
            Err(e) => Err(format!("failed to remove {}: {e}", entry_path.display())),
        }
    }
}

#[cfg(not(any(target_os = "windows", target_os = "linux")))]
pub fn is_enabled() -> bool {
    false
}

#[cfg(not(any(target_os = "windows", target_os = "linux")))]
pub fn set_enabled(enabled: bool) -> Result<bool, String> {
    if !enabled {
        return Ok(false);
    }
    Err("Autostart is supported on Windows (HKCU Run) and Linux (XDG autostart)".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn clean_exe_path_preserves_standard_paths() {
        let p = Path::new("/usr/local/bin/agentpulse-desktop");
        assert_eq!(clean_exe_path(p), "/usr/local/bin/agentpulse-desktop");
    }
}
