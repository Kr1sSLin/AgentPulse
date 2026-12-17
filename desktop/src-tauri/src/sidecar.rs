use chrono::Utc;
use serde::de::{self, Deserializer, MapAccess, Visitor};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fmt;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Emitter};

use crate::autostart;

pub const DAEMON_STATUS_EVENT: &str = "daemon://status";

const AGENT_ANTIGRAVITY: &str = "antigravity";
const AGENT_CLAUDE_CODE: &str = "claude_code";
const AGENT_CODEX: &str = "codex";

/// Five-state sync indicator matching shared/contracts.ts `DesktopSyncState`.
#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum DesktopSyncState {
    Synced,
    Syncing,
    OfflinePending,
    Error,
    Stopped,
}

/// Live runtime status matching shared/contracts.ts `DaemonRuntimeStatus`.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DaemonRuntimeStatus {
    pub running: bool,
    pub watcher_enabled: bool,
    pub sync_state: DesktopSyncState,
    pub pending_outbox: u64,
    pub tracked_files: u64,
    pub server_url: String,
    pub device_name: String,
    pub token_configured: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub last_sync_at: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub last_error: Option<String>,
    pub autostart_enabled: bool,
    pub config_path: String,
    pub binary_path: String,
}

/// Local Git repository metadata matching shared/contracts.ts `LocalGitRepoInfo`
/// and Go `gitmeta.GitInfo`.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LocalGitRepoInfo {
    #[serde(default)]
    pub is_git_repo: bool,
    #[serde(default)]
    pub repo_root: String,
    #[serde(default)]
    pub remote_url: String,
    #[serde(default)]
    pub fingerprint: String,
    #[serde(default)]
    pub repo_name: String,
    #[serde(default)]
    pub branch: String,
    #[serde(default)]
    pub head_commit: String,
    #[serde(default)]
    pub is_dirty: bool,
    #[serde(default)]
    pub touched_files: Vec<String>,
}

/// Local agent adapter config matching shared/contracts.ts `LocalAdapterConfig`.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LocalAdapterConfig {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub watch_paths: Vec<String>,
}

/// Custom redaction regex matching shared/contracts.ts `LocalExtraPattern` and Go's
/// `config.ExtraPattern` (which may appear in config.json as either a string or an object).
#[derive(Debug, Clone, Serialize, PartialEq, Eq)]
pub struct LocalExtraPattern {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    pub pattern: String,
}

impl<'de> Deserialize<'de> for LocalExtraPattern {
    fn deserialize<D>(deserializer: D) -> Result<Self, D::Error>
    where
        D: Deserializer<'de>,
    {
        struct ExtraPatternVisitor;

        impl<'de> Visitor<'de> for ExtraPatternVisitor {
            type Value = LocalExtraPattern;

            fn expecting(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
                formatter.write_str("a regex string or an object with a pattern field")
            }

            fn visit_str<E>(self, v: &str) -> Result<Self::Value, E>
            where
                E: de::Error,
            {
                Ok(LocalExtraPattern {
                    name: None,
                    pattern: v.to_string(),
                })
            }

            fn visit_map<M>(self, mut map: M) -> Result<Self::Value, M::Error>
            where
                M: MapAccess<'de>,
            {
                let mut name: Option<String> = None;
                let mut pattern: Option<String> = None;
                while let Some(key) = map.next_key::<String>()? {
                    match key.as_str() {
                        "name" => {
                            let val: Option<String> = map.next_value()?;
                            name = val.and_then(|s| {
                                let t = s.trim().to_string();
                                if t.is_empty() {
                                    None
                                } else {
                                    Some(t)
                                }
                            });
                        }
                        "pattern" => {
                            pattern = Some(map.next_value::<String>()?);
                        }
                        _ => {
                            let _ = map.next_value::<serde::de::IgnoredAny>()?;
                        }
                    }
                }
                Ok(LocalExtraPattern {
                    name,
                    pattern: pattern.unwrap_or_default(),
                })
            }
        }

        deserializer.deserialize_any(ExtraPatternVisitor)
    }
}

/// Pre-upload redactor settings matching shared/contracts.ts `LocalRedactorConfig`.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LocalRedactorConfig {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub extra_patterns: Vec<LocalExtraPattern>,
    #[serde(default)]
    pub whitelist_patterns: Vec<String>,
}

impl Default for LocalRedactorConfig {
    fn default() -> Self {
        Self {
            enabled: true,
            extra_patterns: Vec::new(),
            whitelist_patterns: Vec::new(),
        }
    }
}

/// Persistent local daemon configuration matching `agent-daemon/internal/config/config.go`
/// and shared/contracts.ts `LocalDaemonConfig`.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct LocalDaemonConfig {
    #[serde(default = "default_server_url")]
    pub server_url: String,
    #[serde(default)]
    pub device_token: String,
    #[serde(default)]
    pub device_name: String,
    #[serde(default)]
    pub db_path: String,
    #[serde(default = "default_poll_interval")]
    pub poll_interval_seconds: u64,
    #[serde(default)]
    pub watch_workspaces: Vec<String>,
    #[serde(default)]
    pub project_bindings: BTreeMap<String, String>,
    #[serde(default)]
    pub adapters: BTreeMap<String, LocalAdapterConfig>,
    #[serde(default)]
    pub redactor: LocalRedactorConfig,
}

fn default_true() -> bool {
    true
}

fn default_server_url() -> String {
    "https://takishiinabot.top/agentpulse".to_string()
}

fn default_poll_interval() -> u64 {
    5
}

fn system_hostname() -> String {
    for key in ["COMPUTERNAME", "HOSTNAME"] {
        if let Ok(val) = std::env::var(key) {
            let trimmed = val.trim();
            if !trimmed.is_empty() {
                return trimmed.to_string();
            }
        }
    }
    #[cfg(unix)]
    if let Ok(content) = fs::read_to_string("/etc/hostname") {
        let trimmed = content.trim();
        if !trimmed.is_empty() {
            return trimmed.to_string();
        }
    }
    format!("{}-dev", std::env::consts::OS)
}

pub fn default_config_path() -> PathBuf {
    match dirs::home_dir() {
        Some(home) => home.join(".agentpulse").join("config.json"),
        None => PathBuf::from(".agentpulse").join("config.json"),
    }
}

pub fn default_db_path() -> PathBuf {
    match dirs::home_dir() {
        Some(home) => home.join(".agentpulse").join("local.db"),
        None => PathBuf::from(".agentpulse").join("local.db"),
    }
}

pub fn default_adapter_watch_paths(agent_type: &str) -> Vec<String> {
    let base = dirs::home_dir().unwrap_or_else(|| PathBuf::from("~"));
    match agent_type {
        AGENT_ANTIGRAVITY => vec![base
            .join(".gemini")
            .join("antigravity")
            .join("brain")
            .to_string_lossy()
            .to_string()],
        AGENT_CLAUDE_CODE => vec![base
            .join(".claude")
            .join("projects")
            .to_string_lossy()
            .to_string()],
        AGENT_CODEX => vec![base
            .join(".codex")
            .join("sessions")
            .to_string_lossy()
            .to_string()],
        _ => Vec::new(),
    }
}

pub fn expand_path(raw: &str) -> String {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    if trimmed == "~" || trimmed.starts_with("~/") || trimmed.starts_with(r"~\") {
        if let Some(home) = dirs::home_dir() {
            if trimmed == "~" {
                return home.to_string_lossy().to_string();
            }
            return home.join(&trimmed[2..]).to_string_lossy().to_string();
        }
    }
    trimmed.to_string()
}

impl LocalDaemonConfig {
    pub fn default_for_os() -> Self {
        let mut adapters = BTreeMap::new();
        for agent in [AGENT_ANTIGRAVITY, AGENT_CLAUDE_CODE, AGENT_CODEX] {
            adapters.insert(
                agent.to_string(),
                LocalAdapterConfig {
                    enabled: true,
                    watch_paths: default_adapter_watch_paths(agent),
                },
            );
        }
        Self {
            server_url: default_server_url(),
            device_token: String::new(),
            device_name: system_hostname(),
            db_path: default_db_path().to_string_lossy().to_string(),
            poll_interval_seconds: default_poll_interval(),
            watch_workspaces: Vec::new(),
            project_bindings: BTreeMap::new(),
            adapters,
            redactor: LocalRedactorConfig::default(),
        }
    }

    pub fn normalize(&mut self) {
        self.server_url = self.server_url.trim().trim_end_matches('/').to_string();
        self.device_token = self.device_token.trim().to_string();
        self.device_name = self.device_name.trim().to_string();
        if self.device_name.is_empty() {
            self.device_name = system_hostname();
        }
        if self.db_path.trim().is_empty() {
            self.db_path = default_db_path().to_string_lossy().to_string();
        } else {
            self.db_path = expand_path(&self.db_path);
        }
        if self.poll_interval_seconds == 0 {
            self.poll_interval_seconds = default_poll_interval();
        }
        for agent in [AGENT_ANTIGRAVITY, AGENT_CLAUDE_CODE, AGENT_CODEX] {
            self.adapters
                .entry(agent.to_string())
                .or_insert_with(|| LocalAdapterConfig {
                    enabled: true,
                    watch_paths: default_adapter_watch_paths(agent),
                });
        }
    }
}

pub fn load_local_config(path: &Path) -> Result<LocalDaemonConfig, String> {
    if !path.exists() {
        let mut def = LocalDaemonConfig::default_for_os();
        def.normalize();
        return Ok(def);
    }
    let raw = fs::read_to_string(path)
        .map_err(|e| format!("failed to read config {}: {e}", path.display()))?;
    let mut cfg: LocalDaemonConfig = serde_json::from_str(&raw)
        .map_err(|e| format!("failed to parse config {}: {e}", path.display()))?;
    cfg.normalize();
    Ok(cfg)
}

pub fn save_local_config(
    path: &Path,
    input: &LocalDaemonConfig,
) -> Result<LocalDaemonConfig, String> {
    let mut cfg = input.clone();
    cfg.normalize();

    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("failed to create config dir {}: {e}", parent.display()))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let _ = fs::set_permissions(parent, fs::Permissions::from_mode(0o700));
        }
    }

    let mut json_str = serde_json::to_string_pretty(&cfg)
        .map_err(|e| format!("failed to serialize local daemon config: {e}"))?;
    json_str.push('\n');

    fs::write(path, json_str.as_bytes())
        .map_err(|e| format!("failed to write config {}: {e}", path.display()))?;

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(path, fs::Permissions::from_mode(0o600)).map_err(|e| {
            format!(
                "failed to set 0600 permissions on {}: {e}",
                path.display()
            )
        })?;
    }

    Ok(cfg)
}

fn clean_display_path(path: &Path) -> String {
    let resolved = fs::canonicalize(path).unwrap_or_else(|_| path.to_path_buf());
    let raw = resolved.to_string_lossy().to_string();
    #[cfg(windows)]
    {
        if let Some(stripped) = raw.strip_prefix(r"\\?\") {
            return stripped.to_string();
        }
    }
    raw
}

fn current_target_triple() -> &'static str {
    #[cfg(all(target_os = "windows", target_arch = "x86_64"))]
    {
        "x86_64-pc-windows-msvc"
    }
    #[cfg(all(target_os = "windows", target_arch = "aarch64"))]
    {
        "aarch64-pc-windows-msvc"
    }
    #[cfg(all(target_os = "linux", target_arch = "x86_64"))]
    {
        "x86_64-unknown-linux-gnu"
    }
    #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
    {
        "aarch64-unknown-linux-gnu"
    }
    #[cfg(all(target_os = "macos", target_arch = "aarch64"))]
    {
        "aarch64-apple-darwin"
    }
    #[cfg(all(target_os = "macos", target_arch = "x86_64"))]
    {
        "x86_64-apple-darwin"
    }
    #[cfg(not(any(
        all(target_os = "windows", target_arch = "x86_64"),
        all(target_os = "windows", target_arch = "aarch64"),
        all(target_os = "linux", target_arch = "x86_64"),
        all(target_os = "linux", target_arch = "aarch64"),
        all(target_os = "macos", target_arch = "aarch64"),
        all(target_os = "macos", target_arch = "x86_64")
    )))]
    {
        "unknown"
    }
}

fn go_platform_suffix() -> &'static str {
    #[cfg(all(target_os = "windows", target_arch = "x86_64"))]
    {
        "windows-amd64"
    }
    #[cfg(all(target_os = "windows", target_arch = "aarch64"))]
    {
        "windows-arm64"
    }
    #[cfg(all(target_os = "linux", target_arch = "x86_64"))]
    {
        "linux-amd64"
    }
    #[cfg(all(target_os = "linux", target_arch = "aarch64"))]
    {
        "linux-arm64"
    }
    #[cfg(all(target_os = "macos", target_arch = "aarch64"))]
    {
        "darwin-arm64"
    }
    #[cfg(all(target_os = "macos", target_arch = "x86_64"))]
    {
        "darwin-amd64"
    }
    #[cfg(not(any(
        all(target_os = "windows", target_arch = "x86_64"),
        all(target_os = "windows", target_arch = "aarch64"),
        all(target_os = "linux", target_arch = "x86_64"),
        all(target_os = "linux", target_arch = "aarch64"),
        all(target_os = "macos", target_arch = "aarch64"),
        all(target_os = "macos", target_arch = "x86_64")
    )))]
    {
        "unknown"
    }
}

/// Locate the local `agentpulse` Go Sidecar binary by priority:
/// 1. Tauri executable directory & resource directory (target-triple suffixed or plain name)
/// 2. Repository development build artifacts (`desktop/src-tauri/binaries/` and `bin/`)
/// 3. System `PATH`
pub fn resolve_sidecar_binary(resource_dir: Option<&Path>) -> PathBuf {
    let ext = std::env::consts::EXE_SUFFIX;
    let triple_name = format!("agentpulse-{}{}", current_target_triple(), ext);
    let plain_name = format!("agentpulse{}", ext);
    let go_dev_name = format!("agentpulse-{}{}", go_platform_suffix(), ext);

    let mut candidates: Vec<PathBuf> = Vec::new();

    // Priority 1: Next to Tauri executable and inside Tauri resource_dir
    if let Ok(exe) = std::env::current_exe() {
        if let Some(exe_dir) = exe.parent() {
            candidates.push(exe_dir.join(&triple_name));
            candidates.push(exe_dir.join(&plain_name));
            candidates.push(exe_dir.join("binaries").join(&triple_name));
            candidates.push(exe_dir.join("binaries").join(&plain_name));
        }
    }
    if let Some(res_dir) = resource_dir {
        candidates.push(res_dir.join(&triple_name));
        candidates.push(res_dir.join(&plain_name));
        candidates.push(res_dir.join("binaries").join(&triple_name));
        candidates.push(res_dir.join("binaries").join(&plain_name));
    }

    // Priority 2: Repository bin/ and desktop/src-tauri/binaries/ development builds
    let mut roots: Vec<PathBuf> = Vec::new();
    if let Ok(cwd) = std::env::current_dir() {
        roots.push(cwd);
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            roots.push(dir.to_path_buf());
        }
    }
    for root in roots {
        let mut cursor = Some(root.as_path());
        for _ in 0..5 {
            if let Some(dir) = cursor {
                candidates.push(dir.join("binaries").join(&triple_name));
                candidates.push(
                    dir.join("src-tauri")
                        .join("binaries")
                        .join(&triple_name),
                );
                candidates.push(
                    dir.join("desktop")
                        .join("src-tauri")
                        .join("binaries")
                        .join(&triple_name),
                );
                candidates.push(dir.join("bin").join(&go_dev_name));
                candidates.push(dir.join("bin").join(&plain_name));
                cursor = dir.parent();
            } else {
                break;
            }
        }
    }

    for candidate in candidates {
        if candidate.is_file() {
            return PathBuf::from(clean_display_path(&candidate));
        }
    }

    // Priority 3: PATH environment lookup
    if let Some(path_var) = std::env::var_os("PATH") {
        for dir in std::env::split_paths(&path_var) {
            let candidate = dir.join(&plain_name);
            if candidate.is_file() {
                return PathBuf::from(clean_display_path(&candidate));
            }
        }
    }

    PathBuf::from(plain_name)
}

#[cfg(windows)]
fn configure_background_command(cmd: &mut Command) {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    cmd.creation_flags(CREATE_NO_WINDOW);
}

#[cfg(not(windows))]
fn configure_background_command(_cmd: &mut Command) {}

#[derive(Debug, Deserialize)]
struct CliStatusOutput {
    #[serde(default)]
    server_url: String,
    #[serde(default)]
    device_name: String,
    #[serde(default)]
    token_set: bool,
    #[serde(default)]
    stats: CliStatusStats,
}

#[derive(Debug, Default, Deserialize)]
struct CliStatusStats {
    #[serde(default)]
    pending_outbox: u64,
    #[serde(default)]
    tracked_files: u64,
    #[serde(default)]
    last_sync_at: String,
    #[serde(default)]
    last_pull_at: String,
}

#[derive(Debug, Default, Deserialize)]
struct CliCycleReport {
    #[serde(default)]
    push_error: String,
    #[serde(default)]
    pull_error: String,
}

struct SidecarInner {
    child: Option<Child>,
    started_at: Option<Instant>,
    desired_running: bool,
    syncing_now: bool,
    consecutive_failures: u32,
    next_restart_at: Option<Instant>,
    config_path: PathBuf,
    binary_path: PathBuf,
    resource_dir: Option<PathBuf>,
    status: DaemonRuntimeStatus,
}

/// Manages the Go `agentpulse` Sidecar child process, periodic `status --json` polling,
/// exponential backoff restarts, and `daemon://status` event broadcasting.
pub struct SidecarManager {
    inner: Mutex<SidecarInner>,
    shutdown_flag: AtomicBool,
}

impl SidecarManager {
    pub fn new(resource_dir: Option<PathBuf>) -> Arc<Self> {
        let config_path = default_config_path();
        let binary_path = resolve_sidecar_binary(resource_dir.as_deref());
        let cfg = load_local_config(&config_path)
            .unwrap_or_else(|_| LocalDaemonConfig::default_for_os());
        let autostart_enabled = autostart::is_enabled();

        let status = DaemonRuntimeStatus {
            running: false,
            watcher_enabled: true,
            sync_state: DesktopSyncState::Stopped,
            pending_outbox: 0,
            tracked_files: 0,
            server_url: cfg.server_url.clone(),
            device_name: cfg.device_name.clone(),
            token_configured: !cfg.device_token.trim().is_empty(),
            last_sync_at: None,
            last_error: None,
            autostart_enabled,
            config_path: config_path.to_string_lossy().to_string(),
            binary_path: binary_path.to_string_lossy().to_string(),
        };

        Arc::new(Self {
            inner: Mutex::new(SidecarInner {
                child: None,
                started_at: None,
                desired_running: true,
                syncing_now: false,
                consecutive_failures: 0,
                next_restart_at: None,
                config_path,
                binary_path,
                resource_dir,
                status,
            }),
            shutdown_flag: AtomicBool::new(false),
        })
    }

    pub fn config_path(&self) -> PathBuf {
        let guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        guard.config_path.clone()
    }

    pub fn current_paths(&self) -> (String, String) {
        let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        if !guard.binary_path.is_file() {
            guard.binary_path = resolve_sidecar_binary(guard.resource_dir.as_deref());
            guard.status.binary_path = guard.binary_path.to_string_lossy().to_string();
        }
        (
            guard.status.binary_path.clone(),
            guard.status.config_path.clone(),
        )
    }

    pub fn is_running(&self) -> bool {
        let guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        guard.status.running
    }

    pub fn snapshot(&self) -> DaemonRuntimeStatus {
        let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        guard.status.autostart_enabled = autostart::is_enabled();
        recompute_sync_state(&mut guard);
        guard.status.clone()
    }

    pub fn load_config(&self) -> Result<LocalDaemonConfig, String> {
        let cfg_path = self.config_path();
        load_local_config(&cfg_path)
    }

    pub fn save_config(
        &self,
        app: &AppHandle,
        config: &LocalDaemonConfig,
        restart_daemon: Option<bool>,
    ) -> Result<DaemonRuntimeStatus, String> {
        let cfg_path = self.config_path();
        let saved = save_local_config(&cfg_path, config)?;

        let was_running = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.status.server_url = saved.server_url.clone();
            guard.status.device_name = saved.device_name.clone();
            guard.status.token_configured = !saved.device_token.trim().is_empty();
            guard.status.running
        };

        let should_restart = match restart_daemon {
            Some(true) => true,
            Some(false) => false,
            None => was_running,
        };

        if should_restart {
            self.restart(app)
        } else {
            Ok(self.refresh_status(app))
        }
    }

    pub fn set_autostart_enabled(
        &self,
        app: &AppHandle,
        enabled: bool,
    ) -> Result<bool, String> {
        let actual = autostart::set_enabled(enabled)?;
        let status = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.status.autostart_enabled = actual;
            recompute_sync_state(&mut guard);
            guard.status.clone()
        };
        emit_and_refresh_tray(app, &status);
        Ok(actual)
    }

    pub fn start(&self, app: &AppHandle) -> Result<DaemonRuntimeStatus, String> {
        {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.desired_running = true;
            guard.status.watcher_enabled = true;
            guard.consecutive_failures = 0;
            guard.next_restart_at = None;
            if guard.child.is_none() {
                if let Err(err) = spawn_child_locked(&mut guard) {
                    guard.status.running = false;
                    guard.status.last_error = Some(err.clone());
                    recompute_sync_state(&mut guard);
                    let snap = guard.status.clone();
                    drop(guard);
                    emit_and_refresh_tray(app, &snap);
                    return Err(err);
                }
            }
            recompute_sync_state(&mut guard);
        }
        Ok(self.refresh_status(app))
    }

    pub fn stop(&self, app: &AppHandle) -> Result<DaemonRuntimeStatus, String> {
        let status = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.desired_running = false;
            guard.status.watcher_enabled = false;
            guard.next_restart_at = None;
            guard.consecutive_failures = 0;
            kill_child_locked(&mut guard);
            guard.status.running = false;
            guard.status.last_error = None;
            recompute_sync_state(&mut guard);
            guard.status.clone()
        };
        emit_and_refresh_tray(app, &status);
        Ok(status)
    }

    pub fn restart(&self, app: &AppHandle) -> Result<DaemonRuntimeStatus, String> {
        {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            kill_child_locked(&mut guard);
            guard.desired_running = true;
            guard.status.watcher_enabled = true;
            guard.consecutive_failures = 0;
            guard.next_restart_at = None;
            if let Err(err) = spawn_child_locked(&mut guard) {
                guard.status.running = false;
                guard.status.last_error = Some(err.clone());
                recompute_sync_state(&mut guard);
                let snap = guard.status.clone();
                drop(guard);
                emit_and_refresh_tray(app, &snap);
                return Err(err);
            }
            recompute_sync_state(&mut guard);
        }
        Ok(self.refresh_status(app))
    }

    /// Execute `agentpulse sync --force --config <cfg>` and broadcast live syncing -> final state.
    pub fn sync_now(&self, app: &AppHandle) -> Result<DaemonRuntimeStatus, String> {
        let (binary_path, config_path, syncing_snap) = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            if !guard.binary_path.is_file() {
                guard.binary_path = resolve_sidecar_binary(guard.resource_dir.as_deref());
                guard.status.binary_path = guard.binary_path.to_string_lossy().to_string();
            }
            guard.syncing_now = true;
            recompute_sync_state(&mut guard);
            (
                guard.binary_path.clone(),
                guard.config_path.clone(),
                guard.status.clone(),
            )
        };
        emit_and_refresh_tray(app, &syncing_snap);

        let mut cmd = Command::new(&binary_path);
        cmd.arg("sync")
            .arg("--force")
            .arg("--config")
            .arg(&config_path)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        configure_background_command(&mut cmd);

        let sync_result = cmd.output();

        {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.syncing_now = false;
            match sync_result {
                Ok(output) if output.status.success() => {
                    let stdout_str = String::from_utf8_lossy(&output.stdout);
                    if let Ok(report) = serde_json::from_str::<CliCycleReport>(&stdout_str) {
                        let mut errs = Vec::new();
                        if !report.push_error.trim().is_empty() {
                            errs.push(format!("push: {}", report.push_error.trim()));
                        }
                        if !report.pull_error.trim().is_empty() {
                            errs.push(format!("pull: {}", report.pull_error.trim()));
                        }
                        if errs.is_empty() {
                            guard.status.last_error = None;
                            guard.status.last_sync_at = Some(Utc::now().to_rfc3339());
                        } else {
                            guard.status.last_error = Some(errs.join("; "));
                        }
                    } else {
                        guard.status.last_error = None;
                        guard.status.last_sync_at = Some(Utc::now().to_rfc3339());
                    }
                }
                Ok(output) => {
                    let stderr_str = String::from_utf8_lossy(&output.stderr).trim().to_string();
                    let msg = if stderr_str.is_empty() {
                        format!("agentpulse sync exited with {}", output.status)
                    } else {
                        stderr_str
                    };
                    guard.status.last_error = Some(msg);
                }
                Err(e) => {
                    guard.status.last_error = Some(format!(
                        "failed to invoke {} sync --force: {e}",
                        binary_path.display()
                    ));
                }
            }
            recompute_sync_state(&mut guard);
        }

        Ok(self.refresh_status(app))
    }

    /// Inspect a single local directory using `agentpulse repo inspect --json <path>`.
    pub fn inspect_git_repo(&self, path: &str) -> Result<LocalGitRepoInfo, String> {
        let trimmed = path.trim();
        if trimmed.is_empty() {
            return Err("directory path is required".to_string());
        }
        let binary_path = self.resolve_current_binary();
        let mut cmd = Command::new(&binary_path);
        cmd.arg("repo")
            .arg("inspect")
            .arg("--json")
            .arg("--")
            .arg(trimmed)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        configure_background_command(&mut cmd);

        let output = cmd.output().map_err(|e| {
            format!(
                "failed to run {} repo inspect: {e}",
                binary_path.display()
            )
        })?;
        if !output.status.success() {
            let stderr_str = String::from_utf8_lossy(&output.stderr).trim().to_string();
            return Err(if stderr_str.is_empty() {
                format!("agentpulse repo inspect exited with {}", output.status)
            } else {
                stderr_str
            });
        }
        let stdout_str = String::from_utf8_lossy(&output.stdout);
        serde_json::from_str::<LocalGitRepoInfo>(&stdout_str)
            .map_err(|e| format!("failed to parse repo inspect JSON: {e}"))
    }

    /// Scan a local directory tree for Git repositories using `agentpulse repo scan --json`.
    pub fn scan_git_repos(
        &self,
        root_path: &str,
        max_depth: Option<u32>,
    ) -> Result<Vec<LocalGitRepoInfo>, String> {
        let trimmed = root_path.trim();
        if trimmed.is_empty() {
            return Err("root directory path is required".to_string());
        }
        let depth = max_depth.unwrap_or(2).clamp(1, 5);
        let binary_path = self.resolve_current_binary();
        let mut cmd = Command::new(&binary_path);
        cmd.arg("repo")
            .arg("scan")
            .arg("--json")
            .arg("--depth")
            .arg(depth.to_string())
            .arg("--")
            .arg(trimmed)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        configure_background_command(&mut cmd);

        let output = cmd.output().map_err(|e| {
            format!(
                "failed to run {} repo scan: {e}",
                binary_path.display()
            )
        })?;
        if !output.status.success() {
            let stderr_str = String::from_utf8_lossy(&output.stderr).trim().to_string();
            return Err(if stderr_str.is_empty() {
                format!("agentpulse repo scan exited with {}", output.status)
            } else {
                stderr_str
            });
        }
        let stdout_str = String::from_utf8_lossy(&output.stdout);
        serde_json::from_str::<Vec<LocalGitRepoInfo>>(&stdout_str)
            .map_err(|e| format!("failed to parse repo scan JSON: {e}"))
    }

    fn resolve_current_binary(&self) -> PathBuf {
        let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        if !guard.binary_path.is_file() {
            guard.binary_path = resolve_sidecar_binary(guard.resource_dir.as_deref());
            guard.status.binary_path = guard.binary_path.to_string_lossy().to_string();
        }
        guard.binary_path.clone()
    }

    /// Query `agentpulse status --json --config <cfg>` and publish updated runtime status.
    pub fn refresh_status(&self, app: &AppHandle) -> DaemonRuntimeStatus {
        let (binary_path, config_path) = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            check_child_health_locked(&mut guard);
            if !guard.binary_path.is_file() {
                guard.binary_path = resolve_sidecar_binary(guard.resource_dir.as_deref());
                guard.status.binary_path = guard.binary_path.to_string_lossy().to_string();
            }
            (guard.binary_path.clone(), guard.config_path.clone())
        };

        let mut cmd = Command::new(&binary_path);
        cmd.arg("status")
            .arg("--json")
            .arg("--config")
            .arg(&config_path)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        configure_background_command(&mut cmd);

        let cli_output = cmd.output();
        let autostart_enabled = autostart::is_enabled();

        let status = {
            let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
            guard.status.autostart_enabled = autostart_enabled;
            match cli_output {
                Ok(out) if out.status.success() => {
                    let stdout_str = String::from_utf8_lossy(&out.stdout);
                    if let Ok(parsed) = serde_json::from_str::<CliStatusOutput>(&stdout_str) {
                        guard.status.server_url = parsed.server_url;
                        guard.status.device_name = parsed.device_name;
                        guard.status.token_configured = parsed.token_set;
                        guard.status.pending_outbox = parsed.stats.pending_outbox;
                        guard.status.tracked_files = parsed.stats.tracked_files;
                        let latest_sync = if !parsed.stats.last_sync_at.trim().is_empty() {
                            Some(parsed.stats.last_sync_at)
                        } else if !parsed.stats.last_pull_at.trim().is_empty() {
                            Some(parsed.stats.last_pull_at)
                        } else {
                            None
                        };
                        if latest_sync.is_some() {
                            guard.status.last_sync_at = latest_sync;
                        }
                    }
                }
                Ok(out) => {
                    if guard.desired_running && guard.status.last_error.is_none() {
                        let stderr_str = String::from_utf8_lossy(&out.stderr).trim().to_string();
                        if !stderr_str.is_empty() {
                            guard.status.last_error = Some(stderr_str);
                        }
                    }
                }
                Err(e) => {
                    if guard.desired_running && !binary_path.is_file() {
                        guard.status.last_error = Some(format!(
                            "Sidecar binary not found at {}: {e}",
                            binary_path.display()
                        ));
                    }
                }
            }
            recompute_sync_state(&mut guard);
            guard.status.clone()
        };

        emit_and_refresh_tray(app, &status);
        status
    }

    /// Start background supervisor loop: launches the Go Sidecar, restarts with exponential
    /// backoff on unexpected exit, and polls `agentpulse status --json` every 5 seconds.
    pub fn start_supervisor(self: &Arc<Self>, app: AppHandle) {
        let manager = Arc::clone(self);
        thread::Builder::new()
            .name("agentpulse-sidecar-supervisor".to_string())
            .spawn(move || {
                // Initial launch attempt
                {
                    let mut guard = manager.inner.lock().unwrap_or_else(|e| e.into_inner());
                    if guard.desired_running && guard.child.is_none() {
                        if let Err(err) = spawn_child_locked(&mut guard) {
                            guard.consecutive_failures = guard.consecutive_failures.saturating_add(1);
                            let backoff_secs = compute_backoff_secs(guard.consecutive_failures);
                            guard.next_restart_at =
                                Some(Instant::now() + Duration::from_secs(backoff_secs));
                            guard.status.last_error = Some(err);
                            recompute_sync_state(&mut guard);
                        }
                    }
                }
                let _ = manager.refresh_status(&app);

                let mut last_poll = Instant::now();
                while !manager.shutdown_flag.load(Ordering::SeqCst) {
                    thread::sleep(Duration::from_secs(1));
                    if manager.shutdown_flag.load(Ordering::SeqCst) {
                        break;
                    }

                    let mut needs_broadcast = false;
                    let mut broadcast_snap: Option<DaemonRuntimeStatus> = None;

                    {
                        let mut guard = manager.inner.lock().unwrap_or_else(|e| e.into_inner());
                        let state_changed = check_child_health_locked(&mut guard);
                        if state_changed {
                            needs_broadcast = true;
                        }

                        // Reset backoff after child has remained healthy for >= 30s
                        if guard.child.is_some() {
                            if let Some(started) = guard.started_at {
                                if started.elapsed() >= Duration::from_secs(30)
                                    && guard.consecutive_failures > 0
                                {
                                    guard.consecutive_failures = 0;
                                }
                            }
                        }

                        // Attempt backoff restart if desired
                        if guard.desired_running && guard.child.is_none() {
                            let ready = guard
                                .next_restart_at
                                .map(|t| Instant::now() >= t)
                                .unwrap_or(true);
                            if ready {
                                match spawn_child_locked(&mut guard) {
                                    Ok(()) => {
                                        guard.next_restart_at = None;
                                        needs_broadcast = true;
                                    }
                                    Err(err) => {
                                        guard.consecutive_failures =
                                            guard.consecutive_failures.saturating_add(1);
                                        let backoff_secs =
                                            compute_backoff_secs(guard.consecutive_failures);
                                        guard.next_restart_at = Some(
                                            Instant::now() + Duration::from_secs(backoff_secs),
                                        );
                                        guard.status.last_error = Some(err);
                                        needs_broadcast = true;
                                    }
                                }
                            }
                        }

                        if needs_broadcast {
                            recompute_sync_state(&mut guard);
                            broadcast_snap = Some(guard.status.clone());
                        }
                    }

                    if let Some(snap) = broadcast_snap {
                        emit_and_refresh_tray(&app, &snap);
                    }

                    if last_poll.elapsed() >= Duration::from_secs(5) {
                        last_poll = Instant::now();
                        let _ = manager.refresh_status(&app);
                    }
                }
            })
            .ok();
    }

    /// Gracefully stop the supervisor thread and terminate the Go Sidecar child process.
    pub fn shutdown(&self) {
        self.shutdown_flag.store(true, Ordering::SeqCst);
        let mut guard = self.inner.lock().unwrap_or_else(|e| e.into_inner());
        guard.desired_running = false;
        guard.status.watcher_enabled = false;
        kill_child_locked(&mut guard);
        guard.status.running = false;
        guard.status.sync_state = DesktopSyncState::Stopped;
    }
}

fn compute_backoff_secs(failures: u32) -> u64 {
    let shift = failures.min(6);
    (1u64 << shift).clamp(2, 60)
}

fn spawn_child_locked(guard: &mut SidecarInner) -> Result<(), String> {
    if !guard.binary_path.is_file() {
        guard.binary_path = resolve_sidecar_binary(guard.resource_dir.as_deref());
        guard.status.binary_path = guard.binary_path.to_string_lossy().to_string();
    }

    let mut cmd = Command::new(&guard.binary_path);
    cmd.arg("daemon")
        .arg("--config")
        .arg(&guard.config_path)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    configure_background_command(&mut cmd);

    let child = cmd.spawn().map_err(|e| {
        format!(
            "failed to launch Go sidecar {}: {e}",
            guard.binary_path.display()
        )
    })?;

    guard.child = Some(child);
    guard.started_at = Some(Instant::now());
    guard.status.running = true;
    guard.status.last_error = None;
    Ok(())
}

fn kill_child_locked(guard: &mut SidecarInner) {
    if let Some(mut child) = guard.child.take() {
        let _ = child.kill();
        let _ = child.wait();
    }
    guard.started_at = None;
}

fn check_child_health_locked(guard: &mut SidecarInner) -> bool {
    let Some(child) = guard.child.as_mut() else {
        let prev = guard.status.running;
        guard.status.running = false;
        return prev;
    };

    match child.try_wait() {
        Ok(Some(exit_status)) => {
            guard.child = None;
            guard.started_at = None;
            guard.status.running = false;
            if guard.desired_running {
                guard.consecutive_failures = guard.consecutive_failures.saturating_add(1);
                let backoff_secs = compute_backoff_secs(guard.consecutive_failures);
                guard.next_restart_at = Some(Instant::now() + Duration::from_secs(backoff_secs));
                guard.status.last_error = Some(format!(
                    "Sidecar exited unexpectedly ({exit_status}); retrying in {backoff_secs}s"
                ));
            }
            true
        }
        Ok(None) => {
            let changed = !guard.status.running;
            guard.status.running = true;
            changed
        }
        Err(e) => {
            guard.child = None;
            guard.started_at = None;
            guard.status.running = false;
            guard.status.last_error = Some(format!("failed to inspect sidecar process: {e}"));
            true
        }
    }
}

fn recompute_sync_state(guard: &mut SidecarInner) {
    guard.status.sync_state = if guard.syncing_now {
        DesktopSyncState::Syncing
    } else if !guard.desired_running {
        DesktopSyncState::Stopped
    } else if !guard.status.running {
        if guard.status.last_error.is_some() {
            DesktopSyncState::Error
        } else {
            DesktopSyncState::Stopped
        }
    } else if guard.status.pending_outbox > 0 {
        DesktopSyncState::OfflinePending
    } else if guard.status.last_error.is_some() {
        DesktopSyncState::Error
    } else {
        DesktopSyncState::Synced
    };
}

fn emit_and_refresh_tray(app: &AppHandle, status: &DaemonRuntimeStatus) {
    let _ = app.emit(DAEMON_STATUS_EVENT, status);
    crate::tray::refresh_tray(app, status);
}

/// Open an OS-native folder selection dialog without extra native crate dependencies.
/// Returns `Ok(None)` when the user cancels the dialog.
pub fn pick_local_directory(title: Option<&str>) -> Result<Option<String>, String> {
    let prompt = title
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or("选择本地 Git 仓库目录");

    #[cfg(target_os = "windows")]
    {
        let escaped_title = prompt.replace('\'', "''");
        let ps_script = format!(
            concat!(
                "[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false); ",
                "Add-Type -AssemblyName System.Windows.Forms; ",
                "$dlg = New-Object System.Windows.Forms.FolderBrowserDialog; ",
                "$dlg.Description = '{title}'; ",
                "$dlg.ShowNewFolderButton = $false; ",
                "if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {{ ",
                "[Console]::Write($dlg.SelectedPath) }}"
            ),
            title = escaped_title
        );
        let mut cmd = Command::new("powershell");
        cmd.args([
            "-NoProfile",
            "-NonInteractive",
            "-STA",
            "-Command",
            &ps_script,
        ])
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
        configure_background_command(&mut cmd);

        let output = cmd
            .output()
            .map_err(|e| format!("failed to launch folder picker: {e}"))?;
        if !output.status.success() {
            let err = String::from_utf8_lossy(&output.stderr).trim().to_string();
            return Err(if err.is_empty() {
                "folder picker failed".to_string()
            } else {
                err
            });
        }
        let selected = String::from_utf8_lossy(&output.stdout).trim().to_string();
        if selected.is_empty() {
            return Ok(None);
        }
        return Ok(Some(selected));
    }

    #[cfg(target_os = "macos")]
    {
        let escaped = prompt.replace('\\', "\\\\").replace('"', "\\\"");
        let script = format!("POSIX path of (choose folder with prompt \"{escaped}\")");
        let output = Command::new("osascript")
            .args(["-e", &script])
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .output()
            .map_err(|e| format!("failed to launch osascript folder picker: {e}"))?;
        if !output.status.success() {
            let stderr_str = String::from_utf8_lossy(&output.stderr);
            if stderr_str.contains("-128") {
                return Ok(None);
            }
            return Err(stderr_str.trim().to_string());
        }
        let selected = String::from_utf8_lossy(&output.stdout).trim().to_string();
        if selected.is_empty() {
            return Ok(None);
        }
        return Ok(Some(selected));
    }

    #[cfg(target_os = "linux")]
    {
        if let Ok(output) = Command::new("zenity")
            .args(["--file-selection", "--directory", "--title", prompt])
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .output()
        {
            if output.status.success() {
                let selected = String::from_utf8_lossy(&output.stdout).trim().to_string();
                return Ok(if selected.is_empty() {
                    None
                } else {
                    Some(selected)
                });
            }
            // Exit code 1 means user cancelled zenity dialog.
            if output.status.code() == Some(1) {
                return Ok(None);
            }
        }
        if let Ok(output) = Command::new("kdialog")
            .args(["--getexistingdirectory", ".", "--title", prompt])
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .output()
        {
            if output.status.success() {
                let selected = String::from_utf8_lossy(&output.stdout).trim().to_string();
                return Ok(if selected.is_empty() {
                    None
                } else {
                    Some(selected)
                });
            }
            if output.status.code() == Some(1) {
                return Ok(None);
            }
        }
        return Err(
            "未检测到 zenity 或 kdialog 文件夹选择对话框，请在输入框中直接粘贴本地路径"
                .to_string(),
        );
    }

    #[cfg(not(any(target_os = "windows", target_os = "macos", target_os = "linux")))]
    {
        let _ = prompt;
        Err("当前操作系统不支持原生文件夹选择器，请直接粘贴本地路径".to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn extra_pattern_deserializes_string_and_object_forms() {
        let json = r#"["secret_[0-9]+", {"name": "CORP_KEY", "pattern": "ck_[a-z]{16}"}]"#;
        let parsed: Vec<LocalExtraPattern> = serde_json::from_str(json).unwrap();
        assert_eq!(parsed.len(), 2);
        assert_eq!(parsed[0].name, None);
        assert_eq!(parsed[0].pattern, "secret_[0-9]+");
        assert_eq!(parsed[1].name.as_deref(), Some("CORP_KEY"));
        assert_eq!(parsed[1].pattern, "ck_[a-z]{16}");
    }

    #[test]
    fn backoff_is_exponential_and_capped() {
        assert_eq!(compute_backoff_secs(1), 2);
        assert_eq!(compute_backoff_secs(2), 4);
        assert_eq!(compute_backoff_secs(3), 8);
        assert_eq!(compute_backoff_secs(4), 16);
        assert_eq!(compute_backoff_secs(5), 32);
        assert_eq!(compute_backoff_secs(6), 60);
        assert_eq!(compute_backoff_secs(10), 60);
    }
}
