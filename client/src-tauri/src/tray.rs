use crate::host_manager::HostProcessManager;
use std::sync::atomic::{AtomicUsize, Ordering};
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
    let badge = MenuItem::with_id(
        app,
        "host-badge",
        crate::i18n::text("显示控制中浮窗", "Show remote session badge"),
        true,
        None::<&str>,
    )?;
    let disconnect = MenuItem::with_id(
        app,
        "disconnect-hosts",
        crate::i18n::text("断开所有远控会话", "Disconnect all remote sessions"),
        false,
        None::<&str>,
    )?;
    let menu = Menu::with_items(app, &[&show_item, &badge, &disconnect, &quit_item])?;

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
        "host-badge" => {
            if crate::host_sessions::restore_badge(app).is_err() {
                let _ = app.state::<TrayItems>().badge.set_text(crate::i18n::text(
                    "浮窗设置保存失败 · 点击重试",
                    "Could not save badge setting · Retry",
                ));
            }
        }
        "disconnect-hosts" => {
            let app = app.clone();
            tauri::async_runtime::spawn(async move {
                let items = app.state::<TrayItems>();
                if crate::host_sessions::disconnect_all(app.clone())
                    .await
                    .is_err()
                {
                    let _ = items.disconnect.set_text(crate::i18n::text(
                        "未能断开全部会话 · 点击重试",
                        "Could not disconnect all sessions · Retry",
                    ));
                }
            });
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
        badge,
        disconnect,
        session_count: AtomicUsize::new(0),
    });
    Ok(())
}

struct TrayItems {
    show: MenuItem<tauri::Wry>,
    quit: MenuItem<tauri::Wry>,
    badge: MenuItem<tauri::Wry>,
    disconnect: MenuItem<tauri::Wry>,
    session_count: AtomicUsize,
}

fn render_host_sessions(app: &tauri::AppHandle, items: &TrayItems, count: usize) {
    let status = if count > 0 {
        format!(
            "{} ({count})",
            crate::i18n::text("正在被控制", "Remote sessions active")
        )
    } else {
        crate::i18n::text(
            "低延迟远程桌面与被控服务",
            "Low-latency remote desktop and host",
        )
        .to_owned()
    };
    let _ = items.badge.set_text(if count > 0 {
        format!(
            "{} · {status}",
            crate::i18n::text("显示控制中浮窗", "Show remote session badge")
        )
    } else {
        crate::i18n::text("显示控制中浮窗", "Show remote session badge").to_owned()
    });
    let _ = items.disconnect.set_text(crate::i18n::text(
        "断开所有远控会话",
        "Disconnect all remote sessions",
    ));
    let _ = items.disconnect.set_enabled(count > 0);
    if let Some(tray) = app.tray_by_id("xdesk") {
        let _ = tray.set_tooltip(Some(format!("XDesk · {status}")));
    }
}

pub(crate) fn update_host_sessions(app: &tauri::AppHandle, count: usize) {
    let items = app.state::<TrayItems>();
    if items.session_count.swap(count, Ordering::Relaxed) != count {
        render_host_sessions(app, &items, count);
    }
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
    render_host_sessions(
        window.app_handle(),
        &items,
        items.session_count.load(Ordering::Relaxed),
    );
    Ok(())
}
