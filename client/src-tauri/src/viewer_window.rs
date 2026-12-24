use tauri::Manager;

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
