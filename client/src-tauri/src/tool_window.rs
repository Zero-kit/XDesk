use tauri::Manager;

#[derive(serde::Deserialize, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub(crate) enum ToolMode {
    Files,
    Terminal,
    Workspace,
}

impl ToolMode {
    fn details(self) -> (&'static str, &'static str) {
        match self {
            Self::Files => ("files", crate::i18n::text("文件管理", "File manager")),
            Self::Terminal => ("terminal", crate::i18n::text("远程终端", "Remote terminal")),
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
    device_id: String,
    device_name: String,
    tool_mode: ToolMode,
    new_window: Option<bool>,
) -> Result<bool, String> {
    if tool_mode == ToolMode::Workspace {
        use tauri::Emitter;
        let main = app.get_webview_window("main").ok_or("Main window is unavailable")?;
        main.emit("xdesk-open-workspace", serde_json::json!({"id": device_id, "name": device_name}))
            .map_err(|e| e.to_string())?;
        main.show().map_err(|e| e.to_string())?;
        let _ = main.unminimize();
        main.set_focus().map_err(|e| e.to_string())?;
        return Ok(true);
    }
    let (mode, title_suffix) = tool_mode.details();
    let clean = crate::window_device_id(&device_id);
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
        let _ = win.unminimize();
        let _ = win.eval("window.dispatchEvent(new Event('xdesk:activate-tool'))");
        let _ = win.show();
        let _ = win.set_focus();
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
        tauri::WebviewWindowBuilder::new(&app, &label, tauri::WebviewUrl::App("index.html".into()))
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
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn accept_only_known_tools() {
        for mode in [ToolMode::Files, ToolMode::Terminal, ToolMode::Workspace] {
            let (name, _) = mode.details();
            assert_eq!(
                serde_json::from_value::<ToolMode>(serde_json::json!(name)).unwrap(),
                mode
            );
        }
        assert!(serde_json::from_str::<ToolMode>(r#""unknown""#).is_err());
    }
}
