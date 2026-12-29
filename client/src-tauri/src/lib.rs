#[macro_use]
mod i18n;
mod desktop_access;
mod server_approval;
mod desktop_network;
mod launcher;
mod local_files;
mod tool_window;
mod port_forward;
mod viewer_window;
mod product;
pub mod config;
mod device_identity;
mod pairing;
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

use config::{effective_server_url, load_host_config, HostConfig};
use host_manager::{HostLaunchParams, HostProcessManager, WinServiceStatus};
use macos_permissions::{
    virtual_gamepad_granted, check_permissions, open_privacy_settings, request_permission,
    MacPermissions,
};
use system_ops::{
    collect_device_info, open_external_url_os, open_log_dir_os,
    read_recent_log_file, restart_app_os, DeviceInfo,
};
use tauri::{Manager, State, WindowEvent};
use tray::{setup_tray, show_main_window};

use viewer_window::ViewerProcessMap;

#[tauri::command]
fn get_host_config() -> HostConfig {
    load_host_config()
}

#[tauri::command]
fn get_server_tls_state(
    bridge: State<'_, server_tls::PinnedServerBridge>,
) -> server_tls::ServerTlsState {
    bridge.state_for(&load_host_config())
}

#[tauri::command]
fn saved_server_pin(url: String) -> Option<String> {
    config::server_pin(&load_host_config(), &url)
}

#[tauri::command]
async fn test_pinned_server_health(url: String, certificate_sha256: String) -> Result<serde_json::Value, String> {
    tauri::async_runtime::spawn_blocking(move || server_tls::check_pinned_server_health(&url, &certificate_sha256))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn diagnose_https_certificate(url: String) -> Result<Option<String>, String> {
    tauri::async_runtime::spawn_blocking(move || server_tls::diagnose_https_certificate(&url))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn set_custom_server_url(
    app: tauri::AppHandle,
    url: Option<String>,
    certificate_sha256: Option<String>,
) -> Result<server_tls::ServerTlsState, String> {
    tauri::async_runtime::spawn_blocking(move || {
        let custom = url.as_deref().map(str::trim)
            .filter(|s| !s.is_empty()).map(config::normalize_server_url);
        let before = load_host_config();
        let mut next = before.clone();
        config::save_server(&mut next, custom, certificate_sha256)?;
        desktop_access::approve_server(&app, &before, &next)?;
        let cfg = config::try_edit_host_config(|current| {
            if *current != before {
                return Err("settings_changed".into());
            }
            *current = next;
            Ok(())
        })?;
        if effective_server_url(&before) != effective_server_url(&cfg) {
            app.state::<HostProcessManager>().stop();
        }
        Ok(app.state::<server_tls::PinnedServerBridge>().state_for(&cfg))
    }).await.map_err(|e| e.to_string())?
}

// The login window and port forwarding manager own separate parts of this file.
fn merge_host_settings(current: &mut HostConfig, mut incoming: HostConfig) {
    incoming.port_forward_revision = current.port_forward_revision;
    // The forwarding allowlist belongs to the previously approved host. A
    // different login must opt in again, even if its draft copied old rules.
    if current.account_access_scope.is_some()
        && incoming.account_access_scope != current.account_access_scope
    {
        incoming.port_forward = Default::default();
        incoming.port_forward_revision = current.port_forward_revision.wrapping_add(1);
    } else {
        std::mem::swap(&mut current.port_forward, &mut incoming.port_forward);
    }
    incoming.custom_server_url = current.custom_server_url.take();
    incoming.insecure_tls_url = None;
    incoming.server_tls_pins = std::mem::take(&mut current.server_tls_pins);
    *current = incoming;
}

#[tauri::command]
async fn update_host_config(app: tauri::AppHandle, config: HostConfig) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || {
        let before = load_host_config();
        let mut next = before.clone();
        merge_host_settings(&mut next, config);
        // Confirm the effective saved permissions, including forwarding rules
        // that are managed separately from the WebView's settings draft.
        desktop_access::approve_changes(&app, &before, &next)?;
        let stop_previous = before.allow_remote_control
            && (!next.allow_remote_control
                || before.account_access_scope != next.account_access_scope);
        config::save_with_startup(next.auto_start, || {
            config::try_edit_host_config(|current| {
                if *current != before {
                    return Err("settings_changed".into());
                }
                *current = next;
                Ok(())
            }).map(|_| ())
        })?;
        // Do not depend on a follow-up network request to retire an old key.
        if stop_previous {
            app.state::<HostProcessManager>().stop();
        }
        Ok(())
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
        server_tls_pins: [("example.test".into(), "A1".repeat(32))].into(),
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

#[test]
fn switching_accounts_forgets_the_previous_forwarding_allowlist() {
    let mut old = HostConfig {
        account_access_scope: Some(r#"["https://desk.test","first"]"#.into()),
        allow_remote_control: true,
        port_forward_revision: 7,
        ..Default::default()
    };
    old.port_forward.enabled = true;
    old.port_forward.ports = "22".into();
    let mut controller = old.clone();
    let mut next = old.clone();
    next.account_access_scope = None;
    next.allow_remote_control = false;
    merge_host_settings(&mut controller, next);
    assert_eq!(controller.port_forward, Default::default());
    let mut legacy = old.clone();
    legacy.account_access_scope = None;
    let mut next = old.clone();
    next.port_forward = Default::default();
    merge_host_settings(&mut legacy, next.clone());
    assert_eq!(legacy, old);
    merge_host_settings(&mut old, next);
    assert!(old.port_forward.enabled);
    assert_eq!(old.port_forward_revision, 7);
    let mut next = old.clone();
    next.account_access_scope = Some(r#"["https://desk.test","second"]"#.into());
    merge_host_settings(&mut old, next);
    assert_eq!(old.port_forward, Default::default());
    assert_eq!(old.port_forward_revision, 8);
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
        let cfg = load_host_config();
        if !cfg.allow_remote_control {
            manager.stop();
            return Ok(false);
        }
        let server = server_url
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .map(|s| config::normalize_server_url(&s))
            .unwrap_or_else(|| effective_server_url(&cfg));
        if server != effective_server_url(&cfg) || !token.starts_with("xdh1.") {
            return Err("host_credential_required".into());
        }
        let scope = device_identity::approved_account_scope(&cfg, &server, &device_id, &token)?;
        let server_pin = config::server_pin(&cfg, &server);
        let resource_dir = app.path().resource_dir().ok();
        manager.start(
            HostLaunchParams {
                endpoint_key: pairing::host_key(&server, &device_id, scope)?,
                account_access_scope: scope.to_owned(),
                language: crate::i18n::locale(),
                launchers: cfg.launcher_args(),
                server_url: server,
                server_pin,
                token,
                device_id,
                device_name,
                allow_terminal: cfg.allow_terminal,
                disable_files: cfg.disable_files,
                lock_on_disconnect: cfg.lock_on_disconnect,
                virtual_display: cfg.virtual_display,
                virtual_display_res: cfg.virtual_display_res,
                virtual_display_hz: cfg.virtual_display_hz,
                privacy_screen: cfg.privacy_screen,
                encoder: cfg.encoder,
                resource_dir,
            },
            service_sync.as_deref(),
        )
    })
    .await
    .map_err(|e| e.to_string())?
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
    session: host_manager::ServiceSession,
) -> Result<WinServiceStatus, String> {
    tauri::async_runtime::spawn_blocking(move || {
        desktop_access::confirm_service(&app)?;
        app.state::<HostProcessManager>().install_windows_service(session)
    })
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
async fn get_macos_virtual_gamepad() -> Result<bool, String> {
    tauri::async_runtime::spawn_blocking(virtual_gamepad_granted)
        .await.map_err(|e| e.to_string())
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
    #[cfg(windows)]
    if !config::allow_windows_startup_launch() {
        return;
    }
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
                .any(|arg| config::is_silent_argument(arg));
            if !silent {
                show_main_window(app);
            }
        }))
        .manage(local_files::LocalFiles::default())
        .manage(HostProcessManager::default())
        .manage(ViewerProcessMap::default())
        .manage(tool_window::ToolOpeners::default())
        .manage(port_forward::ForwardProcess::default())
        .manage(server_tls::PinnedServerBridge::default())
        .setup(|app| {
            app.handle().plugin(tauri_plugin_dialog::init())?;
            tauri::WebviewWindowBuilder::from_config(app, &app.config().app.windows[0])?
                .on_web_resource_request(desktop_network::policy(app.handle().clone()))
                .initialization_script(format!(
                    "window.__XDESK_SCOPED_NETWORK__ = true; window.__XDESK_NATIVE_BUILD_ID__ = {};",
                    serde_json::to_string(&updater::installed_build_id())?
                ))
                .build()?;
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
            pairing::endpoint_pairing,
            pairing::controller_pairing,
            local_files::local_browse,
            local_files::choose_local_folder, local_files::local_entries, local_files::local_read,
            local_files::local_pin, local_files::local_unpin,
            local_files::local_action, local_files::local_begin, local_files::local_append, local_files::local_finish,
            launcher::choose_launcher, launcher::steam_games, launcher::test_launcher,
            update_host_config,
            sync_auto_start,
            set_custom_server_url,
            server_approval::answer_server_approval,
            get_server_tls_state,
            desktop_network::test_server_health, test_pinned_server_health, saved_server_pin,
            diagnose_https_certificate,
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
            get_macos_virtual_gamepad,
            restart_app,
            get_device_info,
            viewer_window::open_native_viewer,
            reset_native_stream_hint,
            probe_hardware_encoders,
            viewer_window::open_stream_window,
            viewer_window::return_native_display,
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
            updater::commands::check_update,
            viewer_window::can_prompt_important_update,
            updater::commands::update_installer_suffix,
            updater::commands::install_update,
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
                viewer_window::stop_viewers(&app.state::<ViewerProcessMap>());
            }
            #[cfg(target_os = "macos")]
            tauri::RunEvent::Reopen { .. } => {
                show_main_window(app);
            }
            _ => {}
        });
}
