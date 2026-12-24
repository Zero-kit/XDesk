use serde::{Deserialize, Serialize};
use std::net::{Ipv4Addr, SocketAddr};
use std::sync::OnceLock;
use std::time::Duration;
use tauri::{AppHandle, Manager, WebviewUrl, WebviewWindowBuilder};

const LABEL: &str = "host-sessions";
const VISIBLE_POLL_INTERVAL: Duration = Duration::from_millis(750);
const IDLE_POLL_INTERVAL: Duration = Duration::from_millis(1750);
static SESSION_AGENT: OnceLock<ureq::Agent> = OnceLock::new();

#[derive(Deserialize)]
struct Endpoint {
    addr: SocketAddr,
    token: String,
}

#[derive(Deserialize, Serialize)]
pub struct Session {
    peer: String,
    session: String,
    source: String,
}

fn request(path: &str, body: Option<serde_json::Value>) -> Result<String, String> {
    let descriptor = crate::config::config_path().with_file_name("host-sessions.json");
    let endpoint: Endpoint =
        serde_json::from_slice(&std::fs::read(descriptor).map_err(|e| e.to_string())?)
            .map_err(|e| e.to_string())?;
    if endpoint.addr.ip() != Ipv4Addr::LOCALHOST
        || endpoint.token.len() != 64
        || !endpoint.token.bytes().all(|c| c.is_ascii_hexdigit())
    {
        return Err("Invalid local host session endpoint".into());
    }
    let agent = SESSION_AGENT.get_or_init(|| {
        ureq::Agent::config_builder()
            .proxy(None)
            .max_redirects(0)
            .timeout_global(Some(Duration::from_millis(750)))
            .build()
            .into()
    });
    let url = format!("http://{}{path}", endpoint.addr);
    let bearer = format!("Bearer {}", endpoint.token);
    let mut reply = if let Some(body) = body {
        agent
            .post(url)
            .header("Authorization", bearer)
            .header("Content-Type", "application/json")
            .send(body.to_string())
    } else {
        agent.get(url).header("Authorization", bearer).call()
    }
    .map_err(|e| e.to_string())?;
    reply
        .body_mut()
        .with_config()
        .limit(64 * 1024)
        .read_to_string()
        .map_err(|e| e.to_string())
}

fn active_sessions() -> Vec<Session> {
    request("/sessions", None)
        .ok()
        .and_then(|body| serde_json::from_str(&body).ok())
        .unwrap_or_default()
}

#[tauri::command]
pub async fn list_host_sessions() -> Vec<Session> {
    tauri::async_runtime::spawn_blocking(active_sessions)
        .await
        .unwrap_or_default()
}

#[tauri::command]
pub async fn disconnect_host_session(peer: String, session: String) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || {
        request(
            "/disconnect",
            Some(serde_json::json!({ "peer": peer, "session": session })),
        )
        .map(|_| ())
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
pub fn resize_host_session_badge(
    window: tauri::WebviewWindow,
    collapsed: bool,
) -> Result<(), String> {
    if window.label() != LABEL {
        return Err("Unexpected session badge window".into());
    }
    window
        .set_size(tauri::LogicalSize::new(
            344.0,
            if collapsed { 44.0 } else { 154.0 },
        ))
        .map_err(|error| error.to_string())
}

pub fn start(app: AppHandle) {
    std::thread::spawn(move || {
        let mut visible = false;
        loop {
            let config = crate::config::load_host_config();
            let show = config.show_host_sessions
                && config.allow_remote_control
                && !active_sessions().is_empty();
            if show != visible {
                let handle = app.clone();
                let (result, receive) = std::sync::mpsc::channel();
                let scheduled = app.run_on_main_thread(move || {
                    let changed = if show {
                        show_badge(&handle)
                    } else {
                        if let Some(window) = handle.get_webview_window(LABEL) {
                            let _ = window.destroy();
                        }
                        true
                    };
                    let _ = result.send(changed);
                });
                if scheduled.is_err() {
                    return;
                }
                if receive
                    .recv_timeout(Duration::from_secs(3))
                    .unwrap_or(false)
                {
                    visible = show;
                }
            }
            std::thread::sleep(if visible {
                VISIBLE_POLL_INTERVAL
            } else {
                IDLE_POLL_INTERVAL
            });
        }
    });
}

fn show_badge(app: &AppHandle) -> bool {
    if app.get_webview_window(LABEL).is_some() {
        return true;
    }
    let mut builder = WebviewWindowBuilder::new(
        app,
        LABEL,
        WebviewUrl::App("index.html?host-sessions=1".into()),
    )
    .title("XDesk")
    .inner_size(344.0, 154.0)
    .decorations(false)
    .always_on_top(true)
    .skip_taskbar(true)
    .focusable(false)
    .focused(false)
    .resizable(false)
    .accept_first_mouse(true);
    if let Ok(Some(monitor)) = app.primary_monitor() {
        let scale = monitor.scale_factor();
        let area = monitor.work_area();
        builder = builder.position(
            (area.position.x as f64 + area.size.width as f64) / scale - 364.0,
            area.position.y as f64 / scale + 16.0,
        );
    }
    builder.build().is_ok()
}
