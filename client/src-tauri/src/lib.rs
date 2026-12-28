#[macro_use]
mod i18n;
mod launcher;
mod local_files;
mod tool_window;
mod port_forward;
mod viewer_window;
mod product;
pub mod config;
mod device_identity;
pub mod host_manager;
mod host_sessions;
mod virtual_display;
mod local_http;
pub mod local_ipc;
pub mod macos_permissions;
pub mod server_tls;
pub mod system_ops;
pub mod tray;
pub mod updater;

use config::{effective_server_url, load_host_config, edit_host_config, HostConfig};
use host_manager::{HostProcessManager, WinServiceStatus};
use macos_permissions::{
    check_local_sign_status, check_permissions, open_privacy_settings, request_permission,
    setup_local_sign, MacLocalSignStatus, MacPermissions,
};
use system_ops::{
    collect_device_info, open_external_url_os, open_log_dir_os,
    read_recent_log_file, resolve_sidecar_binary, restart_app_os, DeviceInfo,
};
use std::collections::HashMap;
use std::process::Child;
use std::sync::Mutex;
use tauri::{Emitter, Manager, State, WindowEvent};
use tray::{setup_tray, show_main_window};

#[derive(Default)]
struct ViewerProcessMap(Mutex<HashMap<String, Child>>);

#[tauri::command]
fn get_host_config() -> HostConfig {
    load_host_config()
}

#[tauri::command]
fn get_server_tls_state(
    bridge: State<'_, server_tls::InsecureServerBridge>,
) -> server_tls::ServerTlsState {
    bridge.state_for(&load_host_config())
}

#[tauri::command]
async fn test_insecure_server_health(url: String) -> Result<serde_json::Value, String> {
    tauri::async_runtime::spawn_blocking(move || server_tls::check_insecure_server_health(&url))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
fn set_custom_server_url(
    bridge: State<'_, server_tls::InsecureServerBridge>,
    url: Option<String>,
    insecure_tls: Option<bool>,
) -> Result<server_tls::ServerTlsState, String> {
    let clean_custom = url
        .map(|s| s.trim().trim_end_matches('/').to_string())
        .filter(|s| !s.is_empty());
    let cfg = edit_host_config(|current| {
        current.custom_server_url = clean_custom;
        let effective = effective_server_url(current);
        let allow = insecure_tls.unwrap_or(false) && effective.starts_with("https://");
        current.insecure_tls_url = allow.then_some(effective);
    })?;
    Ok(bridge.state_for(&cfg))
}

// The login window and port forwarding manager own separate parts of this file.
fn merge_host_settings(current: &mut HostConfig, mut incoming: HostConfig) {
    std::mem::swap(&mut current.port_forward, &mut incoming.port_forward);
    incoming.port_forward_revision = current.port_forward_revision;
    incoming.custom_server_url = current.custom_server_url.take();
    incoming.insecure_tls_url = current.insecure_tls_url.take();
    *current = incoming;
}

#[tauri::command]
async fn update_host_config(config: HostConfig) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || {
        config::save_with_startup(config.auto_start, || {
            edit_host_config(|current| merge_host_settings(current, config)).map(|_| ())
        })
    }).await.map_err(|e| e.to_string())?
}

#[tauri::command]
async fn sync_auto_start(retry: bool) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || config::sync_auto_start(retry))
        .await.map_err(|e| e.to_string())?
}

#[test]
fn host_settings_preserve_server_and_forwarding() {
    let mut current = HostConfig {
        custom_server_url: Some("https://example.test".into()),
        insecure_tls_url: Some("https://example.test".into()),
        port_forward_revision: 42,
        ..HostConfig::default()
    };
    let mut incoming = HostConfig::default();
    incoming.port_forward.enabled = !current.port_forward.enabled;
    incoming.auto_start = !current.auto_start;
    let mut expected = current.clone();
    expected.auto_start = incoming.auto_start;
    merge_host_settings(&mut current, incoming);
    assert_eq!(current, expected);
}

#[tauri::command]
async fn host_agent_running(app: tauri::AppHandle) -> Result<bool, String> {
    tauri::async_runtime::spawn_blocking(move || app.state::<HostProcessManager>().is_running())
        .await.map_err(|e| e.to_string())?
}

#[tauri::command]
async fn start_host_agent(
    app: tauri::AppHandle,
    token: String,
    device_id: String,
    device_name: String,
    server_url: Option<String>,
    service_sync: Option<String>,
) -> Result<bool, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let manager = app.state::<HostProcessManager>();
        let mut cfg = load_host_config();
        if !cfg.allow_remote_control {
            manager.stop();
            return Ok(false);
        }
        let server = server_url
            .map(|s| s.trim().trim_end_matches('/').to_string())
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| effective_server_url(&cfg));
        if cfg.custom_server_url.as_deref() != Some(server.as_str())
            && server != config::baked_server_url()
        {
            cfg = edit_host_config(|current| current.custom_server_url = Some(server.clone()))?;
        }
        let insecure_tls = config::effective_insecure_tls(&cfg, &server);
        let resource_dir = app.path().resource_dir().ok();
        manager.start(
            &server,
            insecure_tls,
            &token,
            &device_id,
            &device_name,
            &cfg.launcher_args(),
            cfg.allow_terminal,
            cfg.disable_files,
            cfg.lock_on_disconnect,
            cfg.virtual_display,
            &cfg.virtual_display_res,
            cfg.virtual_display_hz,
            cfg.privacy_screen,
            &cfg.encoder,
            resource_dir,
            service_sync.as_deref(),
        )
    }).await.map_err(|e| e.to_string())?
}

#[tauri::command]
async fn stop_host_agent(app: tauri::AppHandle) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || app.state::<HostProcessManager>().stop())
        .await.map_err(|e| e.to_string())
}

#[tauri::command]
async fn get_windows_service_status() -> Result<WinServiceStatus, String> {
    tauri::async_runtime::spawn_blocking(HostProcessManager::query_windows_service_status)
        .await.map_err(|e| e.to_string())
}

#[tauri::command]
async fn install_windows_service(
    app: tauri::AppHandle,
    config: Option<HostConfig>,
    session: host_manager::ServiceSession,
) -> Result<WinServiceStatus, String> {
    tauri::async_runtime::spawn_blocking(move || app.state::<HostProcessManager>().install_windows_service(config, session))
        .await.map_err(|e| e.to_string())?
}

#[tauri::command]
async fn uninstall_windows_service(app: tauri::AppHandle) -> Result<WinServiceStatus, String> {
    tauri::async_runtime::spawn_blocking(move || app.state::<HostProcessManager>().uninstall_windows_service())
        .await.map_err(|e| e.to_string())?
}

#[tauri::command]
fn get_macos_permissions() -> MacPermissions {
    check_permissions()
}

#[tauri::command]
fn request_macos_permission(kind: String) -> MacPermissions {
    request_permission(&kind)
}

#[tauri::command]
fn open_macos_privacy_settings(kind: String) -> Result<(), String> {
    open_privacy_settings(&kind)
}

#[tauri::command]
async fn get_macos_local_sign_status() -> Result<MacLocalSignStatus, String> {
    tauri::async_runtime::spawn_blocking(check_local_sign_status)
        .await.map_err(|e| e.to_string())
}

#[tauri::command]
async fn setup_macos_local_sign() -> Result<MacLocalSignStatus, String> {
    tauri::async_runtime::spawn_blocking(setup_local_sign)
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn restart_app(app: tauri::AppHandle) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || restart_app_os(&app, &app.state::<HostProcessManager>()))
        .await.map_err(|e| e.to_string())?
}

#[tauri::command]
async fn get_device_info() -> Result<DeviceInfo, String> {
    tauri::async_runtime::spawn_blocking(collect_device_info)
        .await.map_err(|e| e.to_string())
}

#[tauri::command]
fn align_stream_cursor(window: tauri::WebviewWindow, x: f64, y: f64) -> Result<(), String> {
    if !window.is_focused().unwrap_or(false) {
        return Ok(());
    }
    let scale = window.scale_factor().map_err(|e| e.to_string())?;
    let size = window.inner_size().map_err(|e| e.to_string())?;
    // A zoomed video can extend outside the window. Never warp onto another app.
    if (0.0..size.width as f64).contains(&(x * scale))
        && (0.0..size.height as f64).contains(&(y * scale))
    {
        window
            .set_cursor_position(tauri::LogicalPosition::new(x, y))
            .map_err(|e| e.to_string())?;
    }
    Ok(())
}

#[tauri::command]
async fn open_native_viewer(
    app: tauri::AppHandle,
    ipc: State<'_, local_ipc::LocalIpcState>,
    viewers: State<'_, ViewerProcessMap>,
    device_id: String,
    account_scope: Option<String>,
    device_name: String,
    device_os: String,
    device_resolution: Option<String>,
    device_refresh: Option<i32>,
    token: String,
    server_url: String,
    quality: String,
    fps_cap: u32,
    audio_enabled: bool,
    clipboard_mode: String,
    abr_enabled: Option<bool>,
    video_limit_kbps: Option<u32>,
    cmd_ctrl_swap: Option<bool>,
    chroma_444: Option<bool>,
    codec: Option<String>,
    hdr10: Option<bool>,
    smart_mouse_mode: Option<String>,
    transport_mode: Option<String>,
    theme: Option<String>,
    view_only: Option<bool>,
) -> Result<bool, String> {
    let view_only = view_only.unwrap_or(false);
    let suffix = if view_only { "-view" } else { "" };
    let main_stream = format!("{}{suffix}", primary_stream_label(&device_id));
    let viewer_key = if view_only { format!("view:{device_id}") } else { device_id.clone() };
    if let Some(window) = app.get_webview_window(&main_stream) {
        viewer_window::activate(&window);
        return Ok(true);
    }
    // Deduplicate: if a native viewer for this device is already running, do not spawn a second one.
    let mut map = viewers.0.lock().map_err(|e| e.to_string())?;
    if let Some(child) = map.get_mut(&viewer_key) {
        if child.try_wait().ok().is_some_and(|status| status.is_none()) {
            let pid = child.id();
            drop(map);
            let _ = app.run_on_main_thread(move || viewer_window::focus_native_viewer(pid));
            return Ok(true);
        }
        map.remove(&viewer_key);
    }
    let Some(bin) = resolve_sidecar_binary(&app, "xdesk-viewer") else {
        return Ok(false);
    };
    let log_dir = HostProcessManager::state_dir();
    let _ = std::fs::create_dir_all(&log_dir);
    let log_path = log_dir.join("viewer.log");
    if let Ok(meta) = std::fs::metadata(&log_path) {
        if meta.len() > 5 * 1024 * 1024 {
            let _ = std::fs::rename(&log_path, log_dir.join("viewer.log.old"));
        }
    }
    let (stdout_cfg, stderr_cfg) = match std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(&log_path)
    {
        Ok(file) => {
            let err_cfg = file
                .try_clone()
                .map(std::process::Stdio::from)
                .unwrap_or_else(|_| std::process::Stdio::null());
            (std::process::Stdio::from(file), err_cfg)
        }
        Err(_) => (std::process::Stdio::null(), std::process::Stdio::null()),
    };

    let mut cmd = std::process::Command::new(bin);
    if let Some(limit) = video_limit_kbps.filter(|v| *v > 0) {
        cmd.arg("--video-limit-kbps").arg(limit.to_string());
    }
    cmd.args([
        "--server",
        &server_url,
        "--device-id",
        &device_id,
        "--device-name",
        &device_name,
        "--quality",
        &quality,
        "--fps",
        &fps_cap.to_string(),
    ])
    .env("XDESK_TOKEN", &token)
    .env("XDESK_VIEWER_ACCOUNT_SCOPE", account_scope.as_deref().unwrap_or(""))
    .env("XDESK_DEVICE_OS", &device_os)
    .env(
        "XDESK_DEVICE_RESOLUTION",
        device_resolution.as_deref().filter(|s| s.len() <= 16 && !s.contains('\0')).unwrap_or(""),
    )
    .env("XDESK_DEVICE_REFRESH", device_refresh.unwrap_or_default().to_string())
    .env("XDESK_VIEW_ONLY", if view_only { "1" } else { "0" })
    .env("XDESK_AUDIO", if audio_enabled { "1" } else { "0" })
    .env("XDESK_CLIPBOARD_MODE", match clipboard_mode.as_str() {
        "text_only" => "text_only",
        "text_image" => "text_image",
        _ => "off",
    })
    .env("XDESK_ABR", if abr_enabled.unwrap_or(true) { "1" } else { "0" })
    .env(
        "XDESK_CMD_CTRL_SWAP",
        if cmd_ctrl_swap.unwrap_or(false) { "1" } else { "0" },
    )
    .env(
        "XDESK_CHROMA_444",
        if chroma_444.unwrap_or(false) { "1" } else { "0" },
    )
    .env("XDESK_CODEC", codec.as_deref().unwrap_or("auto"))
    .env("XDESK_HDR10", if hdr10.unwrap_or(false) { "1" } else { "0" })
    .env(
        "XDESK_SMART_MOUSE",
        smart_mouse_mode.as_deref().unwrap_or("auto"),
    )
    .env("XDESK_TRANSPORT", transport_mode.as_deref().unwrap_or("auto"))
    .env("XDESK_LANGUAGE", i18n::locale())
    .env("XDESK_THEME", theme.as_deref().unwrap_or("system"))
    .stdin(std::process::Stdio::null())
    .stdout(stdout_cfg)
    .stderr(stderr_cfg);
    let insecure_tls = config::effective_insecure_tls(&load_host_config(), &server_url);
    cmd.env("XDESK_INSECURE_TLS", if insecure_tls { "1" } else { "0" });
    if !ipc.addr.is_empty() {
        cmd.env("XDESK_TAURI_IPC", format!("http://{}", ipc.addr))
            .env("XDESK_TAURI_IPC_TOKEN", &ipc.token);
    }
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        cmd.creation_flags(0x08000000);
    }
    let child = cmd.spawn().map_err(|e| e.to_string())?;
    map.insert(viewer_key, child);
    Ok(true)
}

// Hex preserves the distinction between IDs containing punctuation and
// prevents a device name from colliding with display window suffixes.
fn window_device_id(id: &str) -> String {
    id.as_bytes().iter().map(|b| format!("{b:02x}")).collect()
}

fn primary_stream_label(id: &str) -> String {
    format!("stream-{}", window_device_id(id))
}

#[tauri::command]
async fn open_stream_window(
    app: tauri::AppHandle,
    device_id: String,
    device_name: String,
    display_id: Option<u32>,
    screen_index: Option<usize>,
    extend: Option<bool>,
    secondary: Option<bool>,
    parent_hwnd: Option<usize>,
    dock_token: Option<String>,
    native_dock: Option<bool>,
    view_only: Option<bool>,
) -> Result<bool, String> {
    let suffix = if extend.unwrap_or(false) {
        "-extend".to_string()
    } else {
        display_id.map(|id| format!("-display-{id}")).unwrap_or_default()
    };
    let docking_suffix = if parent_hwnd.is_some() {
        "-native".to_string()
    } else if let Some(id) = dock_token.as_deref() {
        if id.len() <= 64 && id.chars().all(|c| c.is_ascii_alphanumeric() || c == '-') {
            format!("-dock-{id}")
        } else {
            return Err("Invalid display docking identifier".into());
        }
    } else {
        String::new()
    };
    let view_only = view_only.unwrap_or(extend.unwrap_or(false));
    let view_suffix = if view_only && suffix.is_empty() { "-view" } else { "" };
    let label = format!("{}{suffix}{docking_suffix}{view_suffix}", primary_stream_label(&device_id));
    if suffix.is_empty() && docking_suffix.is_empty() && !secondary.unwrap_or(false) {
        let viewer_key = if view_only { format!("view:{device_id}") } else { device_id.clone() };
        if let Some(pid) = viewer_window::running_viewer_pid(&app, &viewer_key) {
            let _ = app.run_on_main_thread(move || viewer_window::focus_native_viewer(pid));
            return Ok(true);
        }
    }
    let monitor = screen_index.and_then(|i| app.available_monitors().ok()?.into_iter().nth(i));
    let place = |win: &tauri::WebviewWindow| {
        if let Some(m) = &monitor {
            let _ = win.unmaximize();
            let _ = win.set_position(*m.position());
            let _ = win.maximize();
        }
    };
    if let Some(win) = app.get_webview_window(&label) {
        place(&win);
        viewer_window::activate(&win);
        return Ok(true);
    }
    let init_js = format!(
        "window.__XDESK_STREAM_OPTIONS__ = {}; window.__XDESK_STREAM_DEVICE_ID__ = {};",
        serde_json::json!({"display":display_id,"extend":extend,"secondary":secondary,"parentHwnd":parent_hwnd,"dockToken":dock_token,"nativeDock":native_dock,"viewOnly":view_only}),
        serde_json::to_string(&device_id).unwrap_or_else(|_| "\"\"".to_string())
    );
    let builder = tauri::WebviewWindowBuilder::new(&app, &label, tauri::WebviewUrl::App("index.html".into()))
        .title(format!("XDesk — {}", device_name))
        .inner_size(1280.0, 800.0)
        .min_inner_size(800.0, 500.0)
        .resizable(true)
        .disable_drag_drop_handler()
        .initialization_script(&init_js);
    #[cfg(target_os = "windows")]
    let builder = builder.decorations(false);
    let win = builder.build().map_err(|e| e.to_string())?;
    #[cfg(windows)]
    if let (Some(hwnd), Some(display)) = (parent_hwnd, display_id) {
        let owner_app = app.clone();
        let owner_device = device_id.clone();
        win.on_window_event(move |event| {
            if matches!(event, WindowEvent::Destroyed) {
                let viewers = owner_app.state::<ViewerProcessMap>();
                let _ = post_native_display(&viewers, &owner_device, display, hwnd, false, false);
            }
        });
    }
    place(&win);
    viewer_window::activate(&win);
    Ok(true)
}

#[tauri::command]
fn return_native_display(
    window: tauri::WebviewWindow,
    viewers: State<'_, ViewerProcessMap>,
    device_id: String,
    display_id: u32,
    parent_hwnd: usize,
    require_drop: bool,
) -> Result<bool, String> {
    #[cfg(windows)]
    {
        let label = format!("stream-{}-display-{display_id}-native", window_device_id(&device_id));
        if window.label() != label || parent_hwnd == 0 {
            return Ok(false);
        }
        post_native_display(&viewers, &device_id, display_id, parent_hwnd, require_drop, true)
    }
    #[cfg(not(windows))]
    {
        let _ = (window, viewers, device_id, display_id, parent_hwnd, require_drop);
        Ok(false)
    }
}

#[cfg(windows)]
fn post_native_display(
    viewers: &ViewerProcessMap,
    device_id: &str,
    display_id: u32,
    parent_hwnd: usize,
    require_drop: bool,
    activate: bool,
) -> Result<bool, String> {
    use windows::Win32::Foundation::{HWND, LPARAM, POINT, WPARAM};
    use windows::Win32::UI::WindowsAndMessaging::{
        GetAncestor, GetCursorPos, GetWindowThreadProcessId, PostMessageW, WindowFromPoint, GA_ROOT,
    };
        let viewers = viewers.0.lock().map_err(|e| e.to_string())?;
        let hwnd = HWND(parent_hwnd as *mut _);
        unsafe {
            let mut pid = 0;
            if GetWindowThreadProcessId(hwnd, Some(&mut pid)) == 0 ||
                ![device_id.to_owned(), format!("view:{device_id}")].iter()
                    .any(|key| viewers.get(key).is_some_and(|viewer| viewer.id() == pid)) {
                return Ok(false);
            }
            if require_drop {
                let mut cursor = POINT::default();
                GetCursorPos(&mut cursor).map_err(|e| e.to_string())?;
                if GetAncestor(WindowFromPoint(cursor), GA_ROOT) != hwnd { return Ok(false); }
            }
            // Viewer WM_APP messages restore or unhide without selecting.
            let message = if activate { 0x8005 } else { 0x8007 };
            PostMessageW(hwnd, message, WPARAM(display_id as usize), LPARAM(0)).map_err(|e| e.to_string())?;
        }
        Ok(true)
}

#[tauri::command]
async fn close_current_window(window: tauri::WebviewWindow) {
    if window.label().starts_with("tool-terminal-") || window.label().starts_with("tool-files-") {
        // The tool UI already approved closure. Avoid requesting it twice.
        let _ = window.destroy();
    } else {
        let _ = window.close();
    }
}

#[tauri::command]
async fn window_minimize(window: tauri::WebviewWindow) {
    let _ = window.minimize();
}

#[tauri::command]
async fn window_toggle_maximize(window: tauri::WebviewWindow) {
    if window.is_maximized().unwrap_or(false) {
        let _ = window.unmaximize();
    } else {
        let _ = window.maximize();
    }
}

#[tauri::command]
async fn window_close(window: tauri::WebviewWindow) {
    let _ = window.close();
}

#[tauri::command]
async fn check_update(preview: Option<bool>) -> Result<updater::LatestReleaseInfo, String> {
    tauri::async_runtime::spawn_blocking(move || updater::check_latest_release(preview.unwrap_or(false)))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
fn update_installer_suffix() -> Option<&'static str> {
    updater::preferred_installer_suffix()
}

#[derive(serde::Deserialize)]
struct RemoteUpdateTask {
    id: String,
    sha256: String,
    server: String,
    token: String,
}

struct InstallerGuard;
static INSTALLING_UPDATE: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

impl Drop for InstallerGuard {
    fn drop(&mut self) {
        INSTALLING_UPDATE.store(false, std::sync::atomic::Ordering::SeqCst);
    }
}

impl RemoteUpdateTask {
    fn report(&self, status: &str) -> Result<(), String> {
        if self.id.len() != 32 || !self.id.bytes().all(|c| c.is_ascii_hexdigit()) {
            return Err("Invalid update task ID".into());
        }
        let agent = updater::receipt_agent()?;
        let response = agent.post(format!("{}/api/update-device/task/{}", self.server.trim_end_matches('/'), self.id))
            .header("Authorization", format!("Bearer {}", self.token))
            .header("Content-Type", "application/json")
            .send(serde_json::json!({ "status": status }).to_string())
            .map_err(|e| e.to_string())?;
        if response.status() != 204 {
            return Err("Unexpected update-task receipt response".into());
        }
        Ok(())
    }
}

#[tauri::command]
async fn install_update(
    app: tauri::AppHandle,
    url: String,
    preview: bool,
    remote_task: Option<RemoteUpdateTask>,
) -> Result<bool, String> {
    if INSTALLING_UPDATE.swap(true, std::sync::atomic::Ordering::SeqCst) {
        return Err("An installer is already running".into());
    }
    let installing = InstallerGuard;
    let app_for_progress = app.clone();
    let (installer, remote_task) = tauri::async_runtime::spawn_blocking(move || {
        let expected = updater::current_update_digest(&url, preview)?;
        if let Some(task) = &remote_task {
            if task.sha256 != expected {
                return Err("The installer digest changed after scheduling".into());
            }
            task.report("downloading")?;
        }
        let mut stage_error = None;
        let mut reported_verifying = false;
        let download = updater::download_update_with_progress(&url, |prog| {
            if prog.stage == "verifying" && !reported_verifying {
                reported_verifying = true;
                if let Some(task) = &remote_task {
                    stage_error = task.report("verifying").err();
                }
            }
            let _ = app_for_progress.emit("xdesk-update-progress", prog);
        });
        let installer = match download {
            Ok(path) => path,
            Err(error) => {
                if let Some(task) = &remote_task { let _ = task.report("failed"); }
                return Err(error);
            }
        };
        let verified = (|| {
            if let Some(error) = stage_error { return Err(error); }
            let fresh_digest = updater::current_update_digest(&url, preview)?;
            Ok::<bool, String>(fresh_digest == expected && updater::compute_file_sha256(installer.path())? == expected)
        })();
        if !matches!(verified, Ok(true)) {
            if let Some(task) = &remote_task { let _ = task.report("failed"); }
            return Err(verified.err().unwrap_or_else(|| crate::i18n::text(
                "清单或安装包已变更，请重新检查更新",
                "The manifest or installer changed. Check for updates again.",
            ).into()));
        }
        if let Some(task) = &remote_task {
            task.report("installing")?;
        }
        Ok((installer, remote_task))
    })
    .await
    .map_err(|e| e.to_string())??;

    let size = std::fs::metadata(installer.path()).map(|info| info.len()).unwrap_or(0);
    let _ = app.emit("xdesk-update-progress", updater::UpdateProgress {
        stage: "installing".into(),
        downloaded: size,
        total: size,
        pct: 100,
    });
    let installer_app = app.clone();
    let restart = tauri::async_runtime::spawn_blocking(move || {
        let current_exe = std::env::current_exe().map_err(|e| e.to_string())?;
        #[cfg(target_os = "linux")]
        let manual = installer.path().extension().is_some_and(|ext| ext == "deb" || ext == "rpm")
            || std::env::var_os("APPIMAGE").is_none();
        #[cfg(not(target_os = "linux"))]
        let manual = false;

        if !manual {
            installer_app.state::<HostProcessManager>().stop();
        }
        if let Err(error) = updater::launch_silent_installer(installer.path(), &current_exe) {
            if let Some(task) = &remote_task { let _ = task.report("failed"); }
            return Err(error);
        }
        installer.keep();
        Ok(!manual)
    }).await.map_err(|e| e.to_string())??;
    if !restart {
        return Ok(true);
    }

    std::thread::spawn(move || {
        let _installing = installing;
        std::thread::sleep(std::time::Duration::from_millis(120));
        app.exit(0);
    });
    Ok(true)
}

#[tauri::command]
async fn open_external_url(url: String) -> Result<bool, String> {
    tauri::async_runtime::spawn_blocking(move || open_external_url_os(&url))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn open_log_dir() -> Result<String, String> {
    open_log_dir_os()
}

#[tauri::command]
async fn probe_hardware_encoders(_app: tauri::AppHandle) -> Option<Vec<&'static str>> {
    #[cfg(target_os = "windows")]
    return tauri::async_runtime::spawn_blocking(move || system_ops::probe_windows_encoders(&_app))
        .await.ok().flatten();
    #[cfg(not(target_os = "windows"))]
    None
}

#[tauri::command]
fn reset_native_stream_hint() -> Result<(), String> {
    let marker = HostProcessManager::state_dir().join("native-stream-hint-seen");
    match std::fs::remove_file(marker) {
        Ok(()) => Ok(()),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(error) => Err(error.to_string()),
    }
}

#[tauri::command]
async fn read_recent_host_log(max_lines: Option<usize>) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || read_recent_log_file("host.log", max_lines))
        .await.map_err(|e| e.to_string())
}

#[tauri::command]
async fn read_recent_viewer_log(max_lines: Option<usize>) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || read_recent_log_file("viewer.log", max_lines))
        .await.map_err(|e| e.to_string())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    #[cfg(target_os = "windows")]
    unsafe {
        use windows::{core::w, Win32::UI::Shell::SetCurrentProcessExplicitAppUserModelID};
        let _ = SetCurrentProcessExplicitAppUserModelID(w!("io.xdesk.client"));
    }
    tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, args, _cwd| {
            let silent = args
                .iter()
                .skip(1)
                .any(|a| a == "--autostart" || a == "--silent" || a == "--minimized");
            if !silent {
                show_main_window(app);
            }
        }))
        .manage(local_files::LocalFiles::default())
        .manage(HostProcessManager::default())
        .manage(ViewerProcessMap::default())
        .manage(tool_window::ToolOpeners::default())
        .manage(port_forward::ForwardProcess::default())
        .manage(server_tls::InsecureServerBridge::default())
        .setup(|app| {
            #[cfg(windows)]
            app.handle().plugin(tauri_plugin_dialog::init())?;
            tauri::async_runtime::spawn_blocking(|| {
                if let Err(error) = config::sync_auto_start(false) {
                    eprintln!("XDesk startup registration: {error}");
                }
            });
            let ipc = local_ipc::start_local_ipc(app.handle().clone());
            app.manage(ipc);
            #[cfg(target_os = "windows")]
            if let Some(win) = app.get_webview_window("main") {
                let _ = win.set_decorations(false);
            }
            setup_tray(app)?;
            host_sessions::start(app.handle().clone());
            if config::is_silent_launch() {
                #[cfg(target_os = "macos")]
                let _ = app.set_activation_policy(tauri::ActivationPolicy::Accessory);
            } else {
                show_main_window(app.handle());
            }
            Ok(())
        })
        .on_window_event(|window, event| {
            if matches!(event, WindowEvent::Destroyed) {
                window.state::<local_files::LocalFiles>().revoke(window.label());
                tool_window::return_to_opener(window.app_handle(), window.label());
                #[cfg(target_os = "macos")]
                tray::sync_activation_policy(window.app_handle(), Some(window.label()));
            }
            // Hide main WebView window to tray on close; secondary stream windows close cleanly.
            if window.label() == "main" {
                if let WindowEvent::CloseRequested { api, .. } = event {
                    api.prevent_close();
                    tool_window::dismiss_workspace_before_hiding(window.app_handle());
                    let _ = window.hide();
                    #[cfg(target_os = "macos")]
                    tray::sync_activation_policy(window.app_handle(), Some("main"));
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            tray::set_language,
            local_ipc::set_viewer_theme,
            virtual_display::virtual_driver_status, virtual_display::install_virtual_driver,
            virtual_display::can_remove_virtual_driver, virtual_display::remove_virtual_driver, virtual_display::linux_outputs,
            get_host_config,
            host_sessions::list_host_sessions, host_sessions::disconnect_host_session, host_sessions::resize_host_session_badge,
            host_sessions::dismiss_host_session_badge, host_sessions::disable_host_session_badge,
            host_sessions::host_session_count,
            device_identity::local_device_identity,
            local_files::local_browse,
            local_files::choose_local_folder, local_files::local_entries, local_files::local_read,
            local_files::local_pin, local_files::local_unpin,
            local_files::local_action, local_files::local_begin, local_files::local_append, local_files::local_finish,
            launcher::choose_launcher, launcher::steam_games, launcher::test_launcher,
            update_host_config,
            sync_auto_start,
            set_custom_server_url,
            get_server_tls_state,
            test_insecure_server_health,
            start_host_agent,
            host_agent_running,
            stop_host_agent,
            get_windows_service_status,
            install_windows_service,
            uninstall_windows_service,
            align_stream_cursor,
            get_macos_permissions,
            request_macos_permission,
            open_macos_privacy_settings,
            get_macos_local_sign_status,
            setup_macos_local_sign,
            restart_app,
            get_device_info,
            open_native_viewer,
            reset_native_stream_hint,
            probe_hardware_encoders,
            open_stream_window,
            return_native_display,
            tool_window::open_tool_window,
            port_forward::start_port_forward,
            port_forward::stop_port_forward,
            port_forward::port_forward_request,
            port_forward::apply_port_forward_settings,
            port_forward::get_port_forward_policy_status,
            tool_window::return_from_workspace,
            close_current_window,
            window_minimize,
            window_toggle_maximize,
            window_close,
            check_update,
            viewer_window::can_prompt_important_update,
            update_installer_suffix,
            install_update,
            open_external_url,
            open_log_dir,
            read_recent_host_log,
            read_recent_viewer_log
        ])
        .build(tauri::generate_context!())
        .expect("error while building XDesk client")
        .run(|app, event| match event {
            tauri::RunEvent::Exit => {
                app.state::<port_forward::ForwardProcess>().stop("client_exit");
                app.state::<HostProcessManager>().stop();
                if let Ok(mut map) = app.state::<ViewerProcessMap>().0.lock() {
                    for (_, mut child) in map.drain() {
                        let _ = child.kill();
                    }
                }
            }
            #[cfg(target_os = "macos")]
            tauri::RunEvent::Reopen { .. } => {
                show_main_window(app);
            }
            _ => {}
        });
}
