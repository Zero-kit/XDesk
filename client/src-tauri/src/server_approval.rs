// The main window may request a server change but cannot approve one. Only
// this native child can answer, and its contents come from the proposed config.
use crate::i18n;
use std::sync::{
    atomic::{AtomicU64, Ordering},
    mpsc, Mutex,
};
use std::time::Duration;
use tauri::{Manager, WebviewUrl, WebviewWindow, WebviewWindowBuilder, WindowEvent};

#[derive(Debug, PartialEq, serde::Serialize)]
pub(crate) struct ServerChange {
    pub server: String,
    pub fingerprint: Option<String>,
}

struct Pending {
    label: String,
    answer: mpsc::Sender<bool>,
}

static PENDING: Mutex<Option<Pending>> = Mutex::new(None);

fn resolve(pending: &mut Option<Pending>, label: &str, approve: bool) -> bool {
    if pending.as_ref().is_none_or(|p| p.label != label) {
        return false;
    }
    pending
        .take()
        .is_some_and(|p| p.answer.send(approve).is_ok())
}

#[tauri::command]
pub(crate) fn answer_server_approval(window: WebviewWindow, approve: bool) -> Result<(), String> {
    // Tauri supplies the caller, never take a window name or target from JS.
    let mut pending = PENDING.lock().map_err(|_| "permission_denied")?;
    if !resolve(&mut pending, window.label(), approve) {
        return Err("permission_denied".into());
    }
    Ok(())
}

fn local_document(url: &tauri::Url) -> bool {
    let local = matches!(
        (url.scheme(), url.host_str(), url.port()),
        ("tauri", Some("localhost"), None) | ("http" | "https", Some("tauri.localhost"), None)
    ) || (tauri::is_dev()
        && url.scheme() == "http"
        && url.host_str() == Some("localhost")
        && url.port() == Some(5173));
    local
        && matches!(url.path(), "/" | "/index.html")
        && url.query().is_none()
        && url.fragment().is_none()
        && url.username().is_empty()
        && url.password().is_none()
}

// Called from the blocking worker under the global desktop approval guard.
pub(crate) fn confirm(app: &tauri::AppHandle, change: ServerChange) -> Result<(), String> {
    static NEXT: AtomicU64 = AtomicU64::new(1);
    let label = format!("server-approval-{}", NEXT.fetch_add(1, Ordering::Relaxed));
    let main = app
        .get_webview_window("main")
        .ok_or("approval_unavailable")?;
    let script = format!(
        "Object.defineProperty(window,'__XDESK_SERVER_APPROVAL__',{{value:Object.freeze({})}});",
        serde_json::to_string(&change).map_err(|_| "approval_unavailable")?
    );
    let builder = WebviewWindowBuilder::new(app, &label, WebviewUrl::App("index.html".into()))
        .parent(&main)
        .map_err(|_| "approval_unavailable")?
        .title(i18n::text(
            "XDesk · 服务器确认",
            "XDesk · Server confirmation",
        ))
        .inner_size(
            460.,
            if change.fingerprint.is_some() {
                318.
            } else {
                238.
            },
        )
        .min_inner_size(340., 224.)
        .center()
        .minimizable(false)
        .maximizable(false)
        .skip_taskbar(true)
        .visible(false)
        .disable_drag_drop_handler()
        .on_navigation(local_document)
        .on_new_window(|_, _| tauri::webview::NewWindowResponse::Deny)
        .initialization_script(script);
    let (answer, receive) = mpsc::channel();
    *PENDING.lock().map_err(|_| "approval_unavailable")? = Some(Pending {
        label: label.clone(),
        answer,
    });
    let result = (|| {
        let dialog = builder.build().map_err(|_| "approval_unavailable")?;
        let window_label = label.clone();
        dialog.on_window_event(move |event| {
            if matches!(
                event,
                WindowEvent::Destroyed | WindowEvent::CloseRequested { .. }
            ) {
                if let Ok(mut pending) = PENDING.lock() {
                    resolve(&mut pending, &window_label, false);
                }
            }
        });
        // On macOS, disabling the parent opens a translucent AppKit sheet
        // above its child windows, which intercepts the approval dialog's input.
        // The pending approval and the editor's busy state already prevent
        // submitting another server change while the dialog is open.
        #[cfg(not(target_os = "macos"))]
        let disabled = main.set_enabled(false).is_ok();
        let shown = dialog.show().and_then(|_| dialog.set_focus());
        let decision = if shown.is_err() {
            Err("approval_unavailable")
        } else {
            receive
                .recv_timeout(Duration::from_secs(180))
                .map_err(|_| "approval_timeout")
        };
        #[cfg(not(target_os = "macos"))]
        if disabled {
            let _ = main.set_enabled(true);
        }
        let _ = dialog.destroy();
        let _ = main.set_focus();
        match decision? {
            true => Ok(()),
            false => Err("permission_denied"),
        }
    })();
    *PENDING.lock().map_err(|_| "approval_unavailable")? = None;
    result.map_err(str::to_owned)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_current_native_child_can_answer_once() {
        let (answer, receive) = mpsc::channel();
        let mut pending = Some(Pending {
            label: "server-approval-2".into(),
            answer,
        });
        for label in ["main", "stream-1", "server-approval-1"] {
            assert!(!resolve(&mut pending, label, true));
        }
        assert!(receive.try_recv().is_err());
        assert!(resolve(&mut pending, "server-approval-2", false));
        assert!(!resolve(&mut pending, "server-approval-2", true));
        assert_eq!(receive.recv(), Ok(false));
    }

    #[test]
    fn restrict_navigation_to_the_bundled_page() {
        let allowed = |url: &str| local_document(&tauri::Url::parse(url).unwrap());
        assert!(allowed("tauri://localhost/"));
        assert!(allowed("http://tauri.localhost/index.html"));
        assert!(!allowed("https://desk.test/index.html"));
        assert!(!allowed("https://tauri.localhost/other"));
        assert!(!allowed("tauri://localhost/?host-sessions=1"));
    }
}
