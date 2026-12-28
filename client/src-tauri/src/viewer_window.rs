use crate::config::{self, load_host_config};
use crate::host_manager::HostProcessManager;
use crate::{local_ipc, system_ops::resolve_sidecar_binary, ViewerProcessMap};
use tauri::{Manager, State};

#[tauri::command]
pub(crate) fn can_prompt_important_update(window: tauri::WebviewWindow) -> bool {
    let app = window.app_handle();
    if window.label() != "main" || !window.is_visible().unwrap_or(false) ||
        !window.is_focused().unwrap_or(false) ||
        app.webview_windows().keys().any(|label| label.starts_with("stream-")) {
        return false;
    }
    let viewers = app.state::<crate::ViewerProcessMap>();
    let Ok(mut viewers) = viewers.0.lock() else { return false; };
    viewers.values_mut().all(|viewer| matches!(viewer.try_wait(), Ok(Some(_))))
}

pub(crate) fn running_viewer_pid(app: &tauri::AppHandle, device: &str) -> Option<u32> {
    let viewers = app.state::<crate::ViewerProcessMap>();
    let mut viewers = viewers.0.lock().ok()?;
    let viewer = viewers.get_mut(device)?;
    viewer
        .try_wait()
        .ok()
        .filter(|status| status.is_none())
        .map(|_| viewer.id())
}

pub(crate) fn matches_viewer_pid(app: &tauri::AppHandle, device: &str, pid: u32) -> bool {
    running_viewer_pid(app, device) == Some(pid)
        || running_viewer_pid(app, &format!("view:{device}")) == Some(pid)
}

#[cfg(target_os = "macos")]
pub(crate) fn focus_native_viewer(pid: u32) {
    use objc2_app_kit::{NSApplicationActivationOptions, NSRunningApplication};
    if NSRunningApplication::currentApplication().isActive() {
        if let Some(viewer) =
            NSRunningApplication::runningApplicationWithProcessIdentifier(pid as i32)
        {
            let _ = viewer.activateWithOptions(NSApplicationActivationOptions::empty());
        }
    }
}

#[cfg(windows)]
pub(crate) fn focus_native_viewer(pid: u32) {
    use windows::Win32::Foundation::{BOOL, HWND, LPARAM};
    use windows::Win32::UI::WindowsAndMessaging::{
        EnumWindows, GetClassNameW, GetForegroundWindow, GetWindowThreadProcessId, IsIconic,
        SetForegroundWindow, ShowWindow, SW_RESTORE,
    };

    unsafe extern "system" fn find_viewer(hwnd: HWND, state: LPARAM) -> BOOL {
        let target = &mut *(state.0 as *mut (u32, HWND));
        let mut pid = 0;
        GetWindowThreadProcessId(hwnd, Some(&mut pid));
        if pid == target.0 {
            let mut name = [0u16; 64];
            let len = GetClassNameW(hwnd, &mut name);
            if len > 0
                && String::from_utf16_lossy(&name[..len as usize]) == "XDeskNativeViewerWindow"
            {
                target.1 = hwnd;
                return BOOL(0);
            }
        }
        BOOL(1)
    }

    unsafe {
        let mut foreground_pid = 0;
        GetWindowThreadProcessId(GetForegroundWindow(), Some(&mut foreground_pid));
        if foreground_pid != 0 && foreground_pid != std::process::id() {
            return;
        }
        let mut target = (pid, HWND::default());
        let _ = EnumWindows(
            Some(find_viewer),
            LPARAM((&mut target as *mut (u32, HWND)) as isize),
        );
        if !target.1.is_invalid() {
            if IsIconic(target.1).as_bool() {
                let _ = ShowWindow(target.1, SW_RESTORE);
            }
            let _ = SetForegroundWindow(target.1);
        }
    }
}

#[cfg(not(any(target_os = "macos", windows)))]
pub(crate) fn focus_native_viewer(_pid: u32) {}

pub(crate) fn activate(window: &tauri::WebviewWindow) {
    let _ = window.unminimize();
    let _ = window.show();
    #[cfg(target_os = "macos")]
    crate::tray::sync_activation_policy(window.app_handle(), None);
    let _ = window.set_focus();
}

#[derive(serde::Deserialize)]
#[serde(rename_all = "camelCase")]
pub(crate) struct NativeViewerRequest {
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
}

#[tauri::command]
pub(crate) async fn open_native_viewer(
    app: tauri::AppHandle,
    ipc: State<'_, local_ipc::LocalIpcState>,
    viewers: State<'_, ViewerProcessMap>,
    request: NativeViewerRequest,
) -> Result<bool, String> {
    let NativeViewerRequest {
        device_id,
        account_scope,
        device_name,
        device_os,
        device_resolution,
        device_refresh,
        token,
        server_url,
        quality,
        fps_cap,
        audio_enabled,
        clipboard_mode,
        abr_enabled,
        video_limit_kbps,
        cmd_ctrl_swap,
        chroma_444,
        codec,
        hdr10,
        smart_mouse_mode,
        transport_mode,
        theme,
        view_only,
    } = request;
    let view_only = view_only.unwrap_or(false);
    let suffix = if view_only { "-view" } else { "" };
    let main_stream = format!("{}{suffix}", primary_stream_label(&device_id));
    let viewer_key = if view_only { format!("view:{device_id}") } else { device_id.clone() };
    if let Some(window) = app.get_webview_window(&main_stream) {
        activate(&window);
        return Ok(true);
    }
    // Deduplicate: if a native viewer for this device is already running, do not spawn a second one.
    let mut map = viewers.0.lock().map_err(|e| e.to_string())?;
    if let Some(child) = map.get_mut(&viewer_key) {
        if child.try_wait().ok().is_some_and(|status| status.is_none()) {
            let pid = child.id();
            drop(map);
            let _ = app.run_on_main_thread(move || focus_native_viewer(pid));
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
    .env("XDESK_LANGUAGE", crate::i18n::locale())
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
pub(crate) fn window_device_id(id: &str) -> String {
    id.as_bytes().iter().map(|b| format!("{b:02x}")).collect()
}

fn primary_stream_label(id: &str) -> String {
    format!("stream-{}", window_device_id(id))
}

#[tauri::command]
pub(crate) async fn open_stream_window(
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
        if let Some(pid) = running_viewer_pid(&app, &viewer_key) {
            let _ = app.run_on_main_thread(move || focus_native_viewer(pid));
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
        activate(&win);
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
            if matches!(event, tauri::WindowEvent::Destroyed) {
                let viewers = owner_app.state::<ViewerProcessMap>();
                let _ = post_native_display(&viewers, &owner_device, display, hwnd, false, false);
            }
        });
    }
    place(&win);
    activate(&win);
    Ok(true)
}

#[tauri::command]
pub(crate) fn return_native_display(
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
