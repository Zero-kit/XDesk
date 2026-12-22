use crate::host_manager::HostProcessManager;
#[cfg(not(target_os = "macos"))]
use tauri::tray::{MouseButton, MouseButtonState, TrayIconEvent};
use tauri::{
    menu::{Menu, MenuItem},
    tray::TrayIconBuilder,
    Manager,
};

pub fn show_main_window(app: &tauri::AppHandle) {
    #[cfg(target_os = "macos")]
    let _ = app.set_activation_policy(tauri::ActivationPolicy::Regular);
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

#[cfg(target_os = "macos")]
pub(crate) fn sync_activation_policy(app: &tauri::AppHandle, closing: Option<&str>) {
    let has_windows = app.webview_windows().values().any(|window| {
        Some(window.label()) != closing
            && (window.is_visible().unwrap_or(true) || window.is_minimized().unwrap_or(false))
    });
    let _ = app.set_activation_policy(if has_windows {
        tauri::ActivationPolicy::Regular
    } else {
        tauri::ActivationPolicy::Accessory
    });
}

pub fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let show_item = MenuItem::with_id(
        app,
        "show",
        crate::i18n::text("显示 XDesk", "Show XDesk"),
        true,
        None::<&str>,
    )?;
    let quit_item = MenuItem::with_id(
        app,
        "quit",
        crate::i18n::text("退出 XDesk", "Quit XDesk"),
        true,
        None::<&str>,
    )?;
    let menu = Menu::with_items(app, &[&show_item, &quit_item])?;

    let mut tray = TrayIconBuilder::with_id("xdesk")
        .menu(&menu)
        .tooltip(crate::i18n::text(
            "XDesk — 低延迟远程桌面与被控服务",
            "XDesk — Low-latency remote desktop and host",
        ));
    #[cfg(not(target_os = "macos"))]
    {
        tray = tray
            .show_menu_on_left_click(false)
            .on_tray_icon_event(|tray, event| {
                if let TrayIconEvent::Click {
                    button: MouseButton::Left,
                    button_state: MouseButtonState::Up,
                    ..
                } = event
                {
                    show_main_window(tray.app_handle());
                }
            });
    }
    if let Some(icon) = app.default_window_icon() {
        tray = tray.icon(icon.clone());
    }
    tray.on_menu_event(|app, event| match event.id.as_ref() {
        "show" => {
            show_main_window(app);
        }
        "quit" => {
            app.state::<HostProcessManager>().stop();
            app.exit(0);
        }
        _ => {}
    })
    .build(app)?;
    app.manage(TrayItems {
        show: show_item,
        quit: quit_item,
    });
    Ok(())
}

struct TrayItems {
    show: MenuItem<tauri::Wry>,
    quit: MenuItem<tauri::Wry>,
}

#[tauri::command]
pub fn set_language(window: tauri::WebviewWindow, language: String) -> Result<(), String> {
    if window.label() != "main" {
        return Err("main_window_required".into());
    }
    crate::i18n::set_locale(&language)?;
    let items = window.state::<TrayItems>();
    items
        .show
        .set_text(crate::i18n::text("显示 XDesk", "Show XDesk"))
        .map_err(|e| e.to_string())?;
    items
        .quit
        .set_text(crate::i18n::text("退出 XDesk", "Quit XDesk"))
        .map_err(|e| e.to_string())?;
    if let Some(tray) = window.app_handle().tray_by_id("xdesk") {
        let _ = tray.set_tooltip(Some(crate::i18n::text(
            "XDesk — 低延迟远程桌面与被控服务",
            "XDesk — Low-latency remote desktop and host",
        )));
    }
    Ok(())
}
