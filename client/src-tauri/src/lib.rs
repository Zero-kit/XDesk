pub mod config;
pub mod host;
pub mod host_manager;
pub mod macos_permissions;
pub mod smart_mouse;
pub mod updater;

use config::{effective_server_url, load_host_config, save_host_config, HostConfig};
use host::{collect_host_status, HostStatus};
use host_manager::HostProcessManager;
use macos_permissions::{
    check_permissions, open_privacy_settings, request_permission, MacPermissions,
};
use smart_mouse::{sample_os_cursor, CursorSample};
use tauri::{
    menu::{Menu, MenuItem},
    tray::TrayIconBuilder,
    Manager, State, WindowEvent,
};

#[tauri::command]
fn get_server_url() -> String {
    effective_server_url(&load_host_config())
}

#[tauri::command]
fn get_host_config() -> HostConfig {
    load_host_config()
}

#[tauri::command]
fn update_host_config(config: HostConfig) -> Result<(), String> {
    config::apply_auto_start(config.auto_start);
    save_host_config(&config)
}

#[tauri::command]
fn get_host_status() -> HostStatus {
    collect_host_status(effective_server_url(&load_host_config()))
}

#[tauri::command]
fn poll_smart_mouse_cursor() -> (bool, i32, i32) {
    let sample: CursorSample = sample_os_cursor();
    let locked = !sample.cursor_showing || sample.clipped_tiny_rect;
    (locked, sample.x, sample.y)
}

#[tauri::command]
fn start_host_agent(
    app: tauri::AppHandle,
    manager: State<'_, HostProcessManager>,
    token: String,
    device_id: String,
    device_name: String,
    server_url: Option<String>,
) -> Result<bool, String> {
    let mut cfg = load_host_config();
    if !cfg.allow_remote_control {
        manager.stop();
        return Ok(false);
    }
    let server = server_url
        .map(|s| s.trim().trim_end_matches('/').to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| effective_server_url(&cfg));
    if cfg.custom_server_url.as_deref() != Some(server.as_str()) && server != config::baked_server_url() {
        cfg.custom_server_url = Some(server.clone());
        let _ = save_host_config(&cfg);
    }
    let resource_dir = app.path().resource_dir().ok();
    manager.start(
        &server,
        &token,
        &device_id,
        &device_name,
        cfg.lock_on_disconnect,
        cfg.virtual_display,
        &cfg.virtual_display_res,
        cfg.privacy_screen,
        &cfg.encoder,
        resource_dir,
    )
}

#[tauri::command]
fn stop_host_agent(manager: State<'_, HostProcessManager>) {
    manager.stop();
}

#[tauri::command]
fn get_macos_permissions() -> MacPermissions {
    check_permissions()
}

#[tauri::command]
fn request_macos_permission(kind: String) -> MacPermissions {
    request_permission(&kind)
}

#[derive(serde::Serialize)]
struct DeviceInfo {
    hostname: String,
    os: String,
    arch: String,
}

#[tauri::command]
fn get_device_info() -> DeviceInfo {
    let os = match std::env::consts::OS {
        "macos" => "macOS",
        "windows" => "Windows",
        other => other,
    }
    .to_string();
    let arch = std::env::consts::ARCH.to_string();

    #[cfg(target_os = "macos")]
    let hostname = std::process::Command::new("scutil")
        .args(["--get", "ComputerName"])
        .output()
        .ok()
        .and_then(|o| {
            if o.status.success() {
                let s = String::from_utf8_lossy(&o.stdout).trim().to_string();
                if !s.is_empty() {
                    return Some(s);
                }
            }
            None
        })
        .or_else(|| {
            std::process::Command::new("hostname")
                .output()
                .ok()
                .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
                .filter(|s| !s.is_empty())
        })
        .unwrap_or_else(|| "Mac".to_string());

    #[cfg(not(target_os = "macos"))]
    let hostname = std::env::var("COMPUTERNAME")
        .or_else(|_| std::env::var("HOSTNAME"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .or_else(|| {
            let mut cmd = std::process::Command::new("hostname");
            #[cfg(target_os = "windows")]
            {
                use std::os::windows::process::CommandExt;
                cmd.creation_flags(0x08000000);
            }
            cmd.output()
                .ok()
                .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
                .filter(|s| !s.is_empty())
        })
        .unwrap_or_else(|| "Desktop".to_string());

    DeviceInfo { hostname, os, arch }
}

#[tauri::command]
fn open_macos_privacy_settings(kind: String) -> Result<(), String> {
    open_privacy_settings(&kind)
}

#[tauri::command]
fn set_native_cursor_lock(
    window: tauri::WebviewWindow,
    locked: bool,
    align_x: Option<i32>,
    align_y: Option<i32>,
) -> Result<(), String> {
    let _ = window.set_cursor_grab(locked);
    let _ = window.set_cursor_visible(!locked);
    if !locked {
        if let (Some(x), Some(y)) = (align_x, align_y) {
            align_os_cursor(x, y);
        }
    }
    Ok(())
}

fn resolve_sidecar_binary(app: &tauri::AppHandle, base_name: &str) -> Option<std::path::PathBuf> {
    let bin_name = if cfg!(target_os = "windows") {
        format!("{}.exe", base_name)
    } else {
        base_name.to_string()
    };
    if let Ok(res_dir) = app.path().resource_dir() {
        let p = res_dir.join(&bin_name);
        if p.exists() {
            return Some(p);
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            let p1 = dir.join(&bin_name);
            if p1.exists() {
                return Some(p1);
            }
            let p2 = dir.join("resources").join(&bin_name);
            if p2.exists() {
                return Some(p2);
            }
            if let Some(contents_dir) = dir.parent() {
                let p3 = contents_dir.join("Resources").join(&bin_name);
                if p3.exists() {
                    return Some(p3);
                }
            }
        }
    }
    let dev_bin = std::path::PathBuf::from("../../bin").join(&bin_name);
    if dev_bin.exists() {
        return Some(dev_bin);
    }
    let local_bin = std::path::PathBuf::from("./bin").join(&bin_name);
    if local_bin.exists() {
        return Some(local_bin);
    }
    None
}

#[tauri::command]
async fn open_native_viewer(
    app: tauri::AppHandle,
    device_id: String,
    device_name: String,
    token: String,
    server_url: String,
    quality: String,
    fps_cap: u32,
    audio_enabled: bool,
    clipboard_enabled: bool,
    abr_enabled: Option<bool>,
    cmd_ctrl_swap: Option<bool>,
    transport_mode: Option<String>,
) -> Result<bool, String> {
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
    .env("XDESK_AUDIO", if audio_enabled { "1" } else { "0" })
    .env("XDESK_CLIPBOARD", if clipboard_enabled { "1" } else { "0" })
    .env("XDESK_ABR", if abr_enabled.unwrap_or(true) { "1" } else { "0" })
    .env("XDESK_CMD_CTRL_SWAP", if cmd_ctrl_swap.unwrap_or(false) { "1" } else { "0" })
    .env("XDESK_TRANSPORT", transport_mode.as_deref().unwrap_or("auto"))
    .stdin(std::process::Stdio::null())
    .stdout(stdout_cfg)
    .stderr(stderr_cfg);
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        cmd.creation_flags(0x08000000);
    }
    cmd.spawn().map_err(|e| e.to_string())?;
    Ok(true)
}

#[tauri::command]
async fn open_stream_window(
    app: tauri::AppHandle,
    device_id: String,
    device_name: String,
) -> Result<bool, String> {
    let clean: String = device_id
        .chars()
        .map(|c| if c.is_ascii_alphanumeric() { c } else { '_' })
        .collect();
    let label = format!("stream-{}", clean);
    if let Some(win) = app.get_webview_window(&label) {
        let _ = win.show();
        let _ = win.set_focus();
        return Ok(true);
    }
    let init_js = format!(
        "window.__XDESK_STREAM_DEVICE_ID__ = {};",
        serde_json::to_string(&device_id).unwrap_or_else(|_| "\"\"".to_string())
    );
    tauri::WebviewWindowBuilder::new(&app, &label, tauri::WebviewUrl::App("index.html".into()))
        .title(format!("XDesk — {}", device_name))
        .inner_size(1280.0, 800.0)
        .min_inner_size(800.0, 500.0)
        .resizable(true)
        .initialization_script(&init_js)
        .build()
        .map_err(|e| e.to_string())?;
    Ok(true)
}

#[tauri::command]
async fn close_current_window(window: tauri::WebviewWindow) {
    let _ = window.close();
}

#[tauri::command]
async fn check_update() -> Result<updater::LatestReleaseInfo, String> {
    tauri::async_runtime::spawn_blocking(updater::check_latest_release)
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn install_update(
    app: tauri::AppHandle,
    manager: State<'_, HostProcessManager>,
    url: String,
) -> Result<bool, String> {
    let installer = tauri::async_runtime::spawn_blocking(move || updater::download_update(&url))
        .await
        .map_err(|e| e.to_string())??;

    let current_exe = std::env::current_exe().map_err(|e| e.to_string())?;
    manager.stop();
    updater::launch_silent_installer(&installer, &current_exe)?;

    std::thread::spawn(move || {
        std::thread::sleep(std::time::Duration::from_millis(120));
        app.exit(0);
    });
    Ok(true)
}

#[tauri::command]
async fn open_external_url(url: String) -> Result<bool, String> {
    let clean = url.trim();
    if !clean.starts_with("https://") && !clean.starts_with("http://") {
        return Err("unsupported URL scheme".to_string());
    }
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(clean)
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(true);
    }
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        std::process::Command::new("cmd")
            .args(["/C", "start", "", clean])
            .creation_flags(0x08000000)
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(true);
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        std::process::Command::new("xdg-open")
            .arg(clean)
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(true);
    }
}

#[tauri::command]
async fn open_log_dir() -> Result<String, String> {
    let dir = HostProcessManager::state_dir();
    let _ = std::fs::create_dir_all(&dir);
    let path_str = dir.to_string_lossy().to_string();
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(&dir)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        std::process::Command::new("explorer")
            .arg(&dir)
            .creation_flags(0x08000000)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        std::process::Command::new("xdg-open")
            .arg(&dir)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    Ok(path_str)
}

#[tauri::command]
fn read_recent_host_log(max_lines: Option<usize>) -> String {
    let limit = max_lines.unwrap_or(60).clamp(1, 200);
    let log_path = HostProcessManager::state_dir().join("host.log");
    let Ok(content) = std::fs::read_to_string(&log_path) else {
        return String::new();
    };
    let lines: Vec<&str> = content.lines().collect();
    let start = lines.len().saturating_sub(limit);
    lines[start..].join("\n")
}

#[cfg(target_os = "windows")]
fn align_os_cursor(x: i32, y: i32) {
    use windows::Win32::UI::WindowsAndMessaging::SetCursorPos;
    unsafe {
        let _ = SetCursorPos(x, y);
    }
}

#[cfg(not(target_os = "windows"))]
fn align_os_cursor(_x: i32, _y: i32) {}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .manage(HostProcessManager::default())
        .setup(|app| {
            config::apply_auto_start(load_host_config().auto_start);

            let show_item = MenuItem::with_id(app, "show", "显示 XDesk", true, None::<&str>)?;
            let quit_item = MenuItem::with_id(app, "quit", "退出 XDesk", true, None::<&str>)?;
            let menu = Menu::with_items(app, &[&show_item, &quit_item])?;

            let mut tray = TrayIconBuilder::new()
                .menu(&menu)
                .tooltip("XDesk — 低延迟远程桌面与被控服务");
            if let Some(icon) = app.default_window_icon() {
                tray = tray.icon(icon.clone());
            }
            tray.on_menu_event(|app, event| match event.id.as_ref() {
                    "show" => {
                        #[cfg(target_os = "macos")]
                        let _ = app.set_activation_policy(tauri::ActivationPolicy::Regular);
                        if let Some(win) = app.get_webview_window("main") {
                            let _ = win.show();
                            let _ = win.set_focus();
                        }
                    }
                    "quit" => {
                        app.state::<HostProcessManager>().stop();
                        app.exit(0);
                    }
                    _ => {}
                })
                .build(app)?;

            Ok(())
        })
        .on_window_event(|window, event| {
            // Hide main WebView window to tray on close; secondary stream windows close cleanly.
            if window.label() == "main" {
                if let WindowEvent::CloseRequested { api, .. } = event {
                    let _ = window.hide();
                    #[cfg(target_os = "macos")]
                    let _ = window
                        .app_handle()
                        .set_activation_policy(tauri::ActivationPolicy::Accessory);
                    api.prevent_close();
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            get_server_url,
            get_host_config,
            update_host_config,
            get_host_status,
            poll_smart_mouse_cursor,
            start_host_agent,
            stop_host_agent,
            set_native_cursor_lock,
            get_macos_permissions,
            request_macos_permission,
            open_macos_privacy_settings,
            get_device_info,
            open_native_viewer,
            open_stream_window,
            close_current_window,
            check_update,
            install_update,
            open_external_url,
            open_log_dir,
            read_recent_host_log
        ])
        .build(tauri::generate_context!())
        .expect("error while building XDesk client")
        .run(|app, event| match event {
            tauri::RunEvent::Exit => {
                app.state::<HostProcessManager>().stop();
            }
            #[cfg(target_os = "macos")]
            tauri::RunEvent::Reopen { .. } => {
                let _ = app.set_activation_policy(tauri::ActivationPolicy::Regular);
                if let Some(win) = app.get_webview_window("main") {
                    let _ = win.show();
                    let _ = win.set_focus();
                }
            }
            _ => {}
        });
}
