use std::collections::HashMap;
use std::sync::Mutex;
use tauri::Manager;

use crate::viewer_window::{activate, focus_native_viewer, matches_viewer_pid, running_viewer_pid};

#[derive(Default)]
pub(crate) struct ToolOpeners(Mutex<HashMap<String, ToolOpener>>);

#[derive(Clone, PartialEq, Eq)]
pub(crate) enum ToolOpener {
    StreamWindow(String),
    NativeViewer { device_id: String, pid: u32 },
}

fn remember_opener(app: &tauri::AppHandle, label: &str, opener: Option<ToolOpener>) {
    if let Ok(mut openers) = app.state::<ToolOpeners>().0.lock() {
        if let Some(opener) = opener {
            openers.insert(label.to_owned(), opener);
        } else {
            openers.remove(label);
        }
    }
}

fn take_opener(app: &tauri::AppHandle, label: &str) -> Option<ToolOpener> {
    app.state::<ToolOpeners>()
        .0
        .lock()
        .ok()
        .and_then(|mut openers| openers.remove(label))
}

pub(crate) fn return_to_opener(app: &tauri::AppHandle, label: &str) {
    let Some(opener) = take_opener(app, label) else {
        return;
    };
    let owner = app.clone();
    let closing_label = label.to_owned();
    let _ = app.run_on_main_thread(move || {
        if owner.webview_windows().values().any(|window| {
            window.label() != "main"
                && window.label() != closing_label
                && window.is_focused().unwrap_or(false)
                && owner
                    .state::<ToolOpeners>()
                    .0
                    .lock()
                    .ok()
                    .and_then(|openers| openers.get(window.label()).cloned())
                    .as_ref()
                    != Some(&opener)
        }) {
            return;
        }
        focus_opener(&owner, opener);
    });
}

fn focus_opener(app: &tauri::AppHandle, opener: ToolOpener) {
    match opener {
        ToolOpener::StreamWindow(label) => {
            if let Some(window) = app.get_webview_window(&label) {
                activate(&window);
            }
        }
        ToolOpener::NativeViewer { device_id, pid } => {
            // A viewer reopened for this device is a different window.
            if matches_viewer_pid(app, &device_id, pid) {
                focus_native_viewer(pid);
            }
        }
    }
}

pub(crate) fn dismiss_workspace_before_hiding(app: &tauri::AppHandle) {
    use tauri::Emitter;
    let Some(main) = app.get_webview_window("main") else {
        return;
    };
    let _ = main.emit("xdesk-close-workspace", ());
    // Give focus back while the main window still owns activation rights.
    if let Some(opener) = take_opener(app, "main") {
        focus_opener(app, opener);
    }
}

#[tauri::command]
pub(crate) fn return_from_workspace(window: tauri::WebviewWindow) {
    if window.label() == "main" {
        return_to_opener(window.app_handle(), "main");
    }
}

#[derive(serde::Deserialize, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub(crate) enum ToolMode {
    Files,
    Terminal,
    #[serde(rename = "port_forward")]
    PortForward,
    Workspace,
}

impl ToolMode {
    fn details(self) -> (&'static str, &'static str) {
        match self {
            Self::Files => ("files", crate::i18n::text("文件管理", "File manager")),
            Self::Terminal => ("terminal", crate::i18n::text("远程终端", "Remote terminal")),
            Self::PortForward => ("port_forward", crate::i18n::text("端口转发", "Port forwarding")),
            Self::Workspace => (
                "workspace",
                crate::i18n::text("多屏与启动器", "Displays & launcher"),
            ),
        }
    }
}

#[tauri::command]
pub(crate) async fn open_tool_window(
    app: tauri::AppHandle,
    window: tauri::WebviewWindow,
    device_id: String,
    device_name: String,
    tool_mode: ToolMode,
    new_window: Option<bool>,
) -> Result<bool, String> {
    let opener = window
        .label()
        .starts_with("stream-")
        .then(|| ToolOpener::StreamWindow(window.label().to_owned()))
        .or_else(|| {
            app.state::<ToolOpeners>()
                .0
                .lock()
                .ok()
                .and_then(|openers| openers.get(window.label()).cloned())
        });
    open_tool(&app, device_id, device_name, tool_mode, new_window, opener)
}

pub(crate) fn open_native_tool(
    app: &tauri::AppHandle,
    device_id: String,
    device_name: String,
    tool_mode: ToolMode,
    origin_pid: Option<u32>,
) -> Result<bool, String> {
    let opener = if cfg!(any(target_os = "macos", windows)) {
        origin_pid.filter(|&pid| matches_viewer_pid(app, &device_id, pid)).or_else(|| running_viewer_pid(app, &device_id)).map(|pid| ToolOpener::NativeViewer {
            device_id: device_id.clone(),
            pid,
        })
    } else {
        None
    };
    open_tool(app, device_id, device_name, tool_mode, None, opener)
}

fn open_tool(
    app: &tauri::AppHandle,
    device_id: String,
    device_name: String,
    tool_mode: ToolMode,
    new_window: Option<bool>,
    opener: Option<ToolOpener>,
) -> Result<bool, String> {
    if tool_mode == ToolMode::Workspace {
        use tauri::Emitter;
        let main = app
            .get_webview_window("main")
            .ok_or("Main window is unavailable")?;
        let return_to_stream = opener.is_some();
        remember_opener(app, "main", opener);
        main.emit(
            "xdesk-open-workspace",
            serde_json::json!({"id": device_id, "name": device_name, "returnToStream": return_to_stream}),
        )
        .map_err(|e| e.to_string())?;
        activate(&main);
        return Ok(true);
    }
    let (mode, title_suffix) = tool_mode.details();
    let clean = crate::viewer_window::window_device_id(&device_id);
    let base = format!("tool-{mode}-{clean}");
    let extra = tool_mode == ToolMode::Terminal && new_window.unwrap_or(false);
    let existing = if extra {
        None
    } else {
        app.get_webview_window(&base).or_else(|| {
            if tool_mode != ToolMode::Terminal {
                return None;
            }
            let prefix = format!("{base}-");
            app.webview_windows()
                .into_iter()
                .find(|(label, _)| label.starts_with(&prefix))
                .map(|(_, win)| win)
        })
    };
    if let Some(win) = existing {
        remember_opener(app, win.label(), opener);
        let _ = win.eval("window.dispatchEvent(new Event('xdesk:activate-tool'))");
        activate(&win);
        return Ok(true);
    }
    let label = if extra {
        use std::sync::atomic::{AtomicU64, Ordering};
        static NEXT: AtomicU64 = AtomicU64::new(1);
        format!("{base}-{}", NEXT.fetch_add(1, Ordering::Relaxed))
    } else {
        base
    };
    let init_js = format!(
        "window.__XDESK_TOOL_DEVICE_ID__ = {}; window.__XDESK_TOOL_MODE__ = {};",
        serde_json::json!(device_id),
        serde_json::json!(mode)
    );
    let builder =
        tauri::WebviewWindowBuilder::new(app, &label, tauri::WebviewUrl::App("index.html".into()))
            .on_web_resource_request(crate::desktop_network::policy(app.clone()))
            .title(format!("XDesk {} — {}", title_suffix, device_name))
            .inner_size(960.0, 640.0)
            .min_inner_size(640.0, 420.0)
            .resizable(true)
            .disable_drag_drop_handler()
            .initialization_script(&init_js);
    #[cfg(target_os = "macos")]
    let builder = builder
        .title_bar_style(tauri::TitleBarStyle::Overlay)
        .hidden_title(true)
        // Align the native buttons with ToolFrame's 48px header.
        .traffic_light_position(tauri::LogicalPosition::new(10.0, 26.0));
    #[cfg(target_os = "windows")]
    let builder = builder.decorations(false);
    builder.build().map_err(|e| e.to_string())?;
    #[cfg(target_os = "macos")]
    crate::tray::sync_activation_policy(app, None);
    remember_opener(app, &label, opener);
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn accept_only_known_tools() {
        for mode in [ToolMode::Files, ToolMode::Terminal, ToolMode::PortForward, ToolMode::Workspace] {
            let (name, _) = mode.details();
            assert_eq!(
                serde_json::from_value::<ToolMode>(serde_json::json!(name)).unwrap(),
                mode
            );
        }
        assert!(serde_json::from_str::<ToolMode>(r#""unknown""#).is_err());
    }
}
