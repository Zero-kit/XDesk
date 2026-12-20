pub mod config;
pub mod host_manager;
pub mod local_ipc;
pub mod macos_permissions;
pub mod system_ops;
pub mod tray;
pub mod updater;

use config::{effective_server_url, load_host_config, save_host_config, HostConfig};
use host_manager::{HostProcessManager, WinServiceStatus};
use macos_permissions::{
    check_local_sign_status, check_permissions, open_privacy_settings, request_permission,
    setup_local_sign, MacLocalSignStatus, MacPermissions,
};
use system_ops::{
    align_os_cursor, collect_device_info, open_external_url_os, open_log_dir_os,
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
fn update_host_config(config: HostConfig) -> Result<(), String> {
    config::apply_auto_start(config.auto_start);
    save_host_config(&config)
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
    if cfg.custom_server_url.as_deref() != Some(server.as_str())
        && server != config::baked_server_url()
    {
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
fn get_windows_service_status() -> WinServiceStatus {
    HostProcessManager::query_windows_service_status()
}

#[tauri::command]
fn install_windows_service(
    manager: State<'_, HostProcessManager>,
) -> Result<WinServiceStatus, String> {
    manager.install_windows_service()
}

#[tauri::command]
fn uninstall_windows_service(
    manager: State<'_, HostProcessManager>,
) -> Result<WinServiceStatus, String> {
    manager.uninstall_windows_service()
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
fn get_macos_local_sign_status() -> MacLocalSignStatus {
    check_local_sign_status()
}

#[tauri::command]
async fn setup_macos_local_sign() -> Result<MacLocalSignStatus, String> {
    tauri::async_runtime::spawn_blocking(setup_local_sign)
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
fn restart_app(
    app: tauri::AppHandle,
    manager: State<'_, HostProcessManager>,
) -> Result<(), String> {
    restart_app_os(&app, &manager)
}

#[tauri::command]
fn get_device_info() -> DeviceInfo {
    collect_device_info()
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

#[tauri::command]
async fn open_native_viewer(
    app: tauri::AppHandle,
    ipc: State<'_, local_ipc::LocalIpcState>,
    viewers: State<'_, ViewerProcessMap>,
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
    chroma_444: Option<bool>,
    codec: Option<String>,
    smart_mouse_mode: Option<String>,
    transport_mode: Option<String>,
    theme: Option<String>,
) -> Result<bool, String> {
    // Deduplicate: if a native viewer for this device is already running, do not spawn a second one.
    if let Ok(mut map) = viewers.0.lock() {
        if let Some(child) = map.get_mut(&device_id) {
            match child.try_wait() {
                Ok(None) => return Ok(true),
                _ => {
                    map.remove(&device_id);
                }
            }
        }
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
    .env(
        "XDESK_CMD_CTRL_SWAP",
        if cmd_ctrl_swap.unwrap_or(false) { "1" } else { "0" },
    )
    .env(
        "XDESK_CHROMA_444",
        if chroma_444.unwrap_or(false) { "1" } else { "0" },
    )
    .env("XDESK_CODEC", codec.as_deref().unwrap_or("auto"))
    .env(
        "XDESK_SMART_MOUSE",
        smart_mouse_mode.as_deref().unwrap_or("auto"),
    )
    .env("XDESK_TRANSPORT", transport_mode.as_deref().unwrap_or("auto"))
    .env("XDESK_THEME", theme.as_deref().unwrap_or("system"))
    .stdin(std::process::Stdio::null())
    .stdout(stdout_cfg)
    .stderr(stderr_cfg);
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
    if let Ok(mut map) = viewers.0.lock() {
        map.insert(device_id, child);
    }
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
    let builder = tauri::WebviewWindowBuilder::new(&app, &label, tauri::WebviewUrl::App("index.html".into()))
        .title(format!("XDesk — {}", device_name))
        .inner_size(1280.0, 800.0)
        .min_inner_size(800.0, 500.0)
        .resizable(true)
        .initialization_script(&init_js);
    #[cfg(target_os = "windows")]
    let builder = builder.decorations(false);
    builder.build().map_err(|e| e.to_string())?;
    Ok(true)
}

#[tauri::command]
async fn close_current_window(window: tauri::WebviewWindow) {
    let _ = window.close();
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
    let app_for_progress = app.clone();
    let installer = tauri::async_runtime::spawn_blocking(move || {
        updater::download_update_with_progress(&url, |prog| {
            let _ = app_for_progress.emit("xdesk-update-progress", prog);
        })
    })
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
    open_external_url_os(&url)
}

#[tauri::command]
async fn open_log_dir() -> Result<String, String> {
    open_log_dir_os()
}

#[tauri::command]
fn read_recent_host_log(max_lines: Option<usize>) -> String {
    read_recent_log_file("host.log", max_lines)
}

#[tauri::command]
fn read_recent_viewer_log(max_lines: Option<usize>) -> String {
    read_recent_log_file("viewer.log", max_lines)
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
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
        .manage(HostProcessManager::default())
        .manage(ViewerProcessMap::default())
        .setup(|app| {
            config::apply_auto_start(load_host_config().auto_start);
            let ipc = local_ipc::start_local_ipc(app.handle().clone());
            app.manage(ipc);
            #[cfg(target_os = "windows")]
            if let Some(win) = app.get_webview_window("main") {
                let _ = win.set_decorations(false);
            }
            setup_tray(app)?;
            if config::is_silent_launch() {
                #[cfg(target_os = "macos")]
                let _ = app.set_activation_policy(tauri::ActivationPolicy::Accessory);
            } else {
                show_main_window(app.handle());
            }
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
            get_host_config,
            update_host_config,
            start_host_agent,
            stop_host_agent,
            get_windows_service_status,
            install_windows_service,
            uninstall_windows_service,
            set_native_cursor_lock,
            get_macos_permissions,
            request_macos_permission,
            open_macos_privacy_settings,
            get_macos_local_sign_status,
            setup_macos_local_sign,
            restart_app,
            get_device_info,
            open_native_viewer,
            open_stream_window,
            close_current_window,
            window_minimize,
            window_toggle_maximize,
            window_close,
            check_update,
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
