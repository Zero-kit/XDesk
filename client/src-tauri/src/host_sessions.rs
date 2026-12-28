use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::net::{Ipv4Addr, SocketAddr};
use std::sync::{mpsc, Mutex, OnceLock};
use std::time::Duration;
use tauri::{
    AppHandle, Emitter, Manager, PhysicalPosition, PhysicalSize, WebviewUrl, WebviewWindow,
    WebviewWindowBuilder,
};

const LABEL: &str = "host-sessions";
const VISIBLE_POLL_INTERVAL: Duration = Duration::from_millis(750);
const IDLE_POLL_INTERVAL: Duration = Duration::from_millis(1750);
static SESSION_AGENT: OnceLock<ureq::Agent> = OnceLock::new();

#[derive(Deserialize)]
struct Endpoint {
    addr: SocketAddr,
    token: String,
}

#[derive(Clone, Deserialize, Serialize)]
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

struct BadgeState {
    sessions: Mutex<Vec<Session>>,
    dismissed: Mutex<HashSet<String>>,
    anchor: Mutex<Option<BadgeAnchor>>,
    refresh: mpsc::SyncSender<()>,
}

struct BadgeAnchor {
    position: PhysicalPosition<i32>,
    right: bool,
    bottom: bool,
}

fn anchored_coordinate(
    origin: i32,
    span: u32,
    start: i32,
    before: u32,
    after: u32,
    end: bool,
) -> i32 {
    let value = if end {
        start + before as i32 - after as i32
    } else {
        start
    };
    value.clamp(origin, origin + span.saturating_sub(after) as i32)
}

fn trim_dismissed(sessions: &[Session], dismissed: &mut HashSet<String>) -> bool {
    dismissed.retain(|id| sessions.iter().any(|session| &session.session == id));
    sessions
        .iter()
        .any(|session| !dismissed.contains(&session.session))
}

fn query_sessions() -> Result<Vec<Session>, String> {
    serde_json::from_str(&request("/sessions", None)?).map_err(|error| error.to_string())
}

#[tauri::command]
pub fn list_host_sessions(window: WebviewWindow) -> Result<Vec<Session>, String> {
    require_badge(&window)?;
    Ok(window
        .state::<BadgeState>()
        .sessions
        .lock()
        .unwrap()
        .clone())
}

#[tauri::command]
pub fn host_session_count(window: WebviewWindow) -> Result<usize, String> {
    if window.label() != "main" {
        return Err("main_window_required".into());
    }
    Ok(window.state::<BadgeState>().sessions.lock().unwrap().len())
}

fn disconnect(peer: &str, session: &str) -> Result<(), String> {
    request(
        "/disconnect",
        Some(serde_json::json!({ "peer": peer, "session": session })),
    )
    .map(|_| ())
}

fn refresh(app: &AppHandle) {
    let _ = app.state::<BadgeState>().refresh.try_send(());
}

fn require_badge(window: &WebviewWindow) -> Result<(), String> {
    if window.label() != LABEL {
        return Err("Unexpected session badge window".into());
    }
    Ok(())
}

#[tauri::command]
pub async fn disconnect_host_session(
    window: WebviewWindow,
    peer: String,
    session: String,
) -> Result<(), String> {
    require_badge(&window)?;
    let result = tauri::async_runtime::spawn_blocking(move || disconnect(&peer, &session))
        .await
        .map_err(|error| error.to_string())?;
    refresh(window.app_handle());
    result
}

#[tauri::command]
pub fn dismiss_host_session_badge(window: WebviewWindow) -> Result<(), String> {
    require_badge(&window)?;
    let state = window.state::<BadgeState>();
    let ids: Vec<_> = state
        .sessions
        .lock()
        .unwrap()
        .iter()
        .map(|item| item.session.clone())
        .collect();
    state.dismissed.lock().unwrap().extend(ids);
    refresh(window.app_handle());
    Ok(())
}

fn set_notice(app: &AppHandle, enabled: bool) -> Result<(), String> {
    crate::config::edit_host_config(|config| config.show_host_sessions = enabled)?;
    let _ = app.emit_to("main", "xdesk-host-session-notice", enabled);
    refresh(app);
    Ok(())
}

#[tauri::command]
pub fn disable_host_session_badge(window: WebviewWindow) -> Result<(), String> {
    require_badge(&window)?;
    set_notice(window.app_handle(), false)
}

pub(crate) fn restore_badge(app: &AppHandle) -> Result<(), String> {
    set_notice(app, true)?;
    app.state::<BadgeState>().dismissed.lock().unwrap().clear();
    refresh(app);
    Ok(())
}

pub(crate) async fn disconnect_all(app: AppHandle) -> Result<(), String> {
    let result = tauri::async_runtime::spawn_blocking(|| {
        let sessions = query_sessions()?;
        let mut failures = 0;
        for session in sessions {
            if disconnect(&session.peer, &session.session).is_err() {
                failures += 1;
            }
        }
        if failures == 0 {
            Ok(())
        } else {
            Err(failures.to_string())
        }
    })
    .await
    .map_err(|error| error.to_string())?;
    refresh(&app);
    result
}

#[tauri::command]
pub fn resize_host_session_badge(
    window: WebviewWindow,
    collapsed: bool,
    has_error: Option<bool>,
) -> Result<(), String> {
    require_badge(&window)?;
    let state = window.state::<BadgeState>();
    let count = state.sessions.lock().unwrap().len();
    let monitor = window
        .current_monitor()
        .map_err(|error| error.to_string())?
        .or_else(|| window.primary_monitor().ok().flatten())
        .ok_or("Missing badge monitor")?;
    let area = monitor.work_area();
    let scale = monitor.scale_factor();
    let position = window.outer_position().map_err(|error| error.to_string())?;
    let old = window.outer_size().map_err(|error| error.to_string())?;
    let (width, height) = if collapsed {
        (132, 32)
    } else {
        (
            272,
            88 + 28 * count.clamp(1, 3) + if has_error == Some(true) { 28 } else { 0 },
        )
    };
    let width = ((width as f64 * scale).round() as u32).min(area.size.width);
    let height = ((height as f64 * scale).round() as u32).min(area.size.height);
    let mut previous = state.anchor.lock().unwrap();
    let (right, bottom) = previous
        .as_ref()
        .filter(|anchor| anchor.position == position)
        .map(|anchor| (anchor.right, anchor.bottom))
        .unwrap_or((
            position.x + old.width as i32 / 2 >= area.position.x + area.size.width as i32 / 2,
            position.y + old.height as i32 / 2 >= area.position.y + area.size.height as i32 / 2,
        ));
    let x = anchored_coordinate(
        area.position.x,
        area.size.width,
        position.x,
        old.width,
        width,
        right,
    );
    let y = anchored_coordinate(
        area.position.y,
        area.size.height,
        position.y,
        old.height,
        height,
        bottom,
    );
    let position = PhysicalPosition::new(x, y);
    window
        .set_size(PhysicalSize::new(width, height))
        .map_err(|error| error.to_string())?;
    window
        .set_position(position)
        .map_err(|error| error.to_string())?;
    *previous = Some(BadgeAnchor {
        position,
        right,
        bottom,
    });
    Ok(())
}

pub fn start(app: AppHandle) {
    let (sender, receiver) = mpsc::sync_channel(1);
    app.manage(BadgeState {
        sessions: Mutex::new(Vec::new()),
        dismissed: Mutex::new(HashSet::new()),
        anchor: Mutex::new(None),
        refresh: sender,
    });
    std::thread::spawn(move || loop {
        let descriptor = crate::config::config_path().with_file_name("host-sessions.json");
        let snapshot = if !descriptor.exists() {
            Ok(Vec::new())
        } else {
            query_sessions()
        };
        let state = app.state::<BadgeState>();
        if let Ok(sessions) = snapshot {
            *state.sessions.lock().unwrap() = sessions;
        }
        let handle = app.clone();
        if app
            .run_on_main_thread(move || {
                let state = handle.state::<BadgeState>();
                let (count, unseen) = {
                    let sessions = state.sessions.lock().unwrap();
                    let mut dismissed = state.dismissed.lock().unwrap();
                    (sessions.len(), trim_dismissed(&sessions, &mut dismissed))
                };
                crate::tray::update_host_sessions(&handle, count);
                let show = crate::config::load_host_config().show_host_sessions && unseen;
                if show {
                    show_badge(&handle);
                } else if let Some(window) = handle.get_webview_window(LABEL) {
                    let _ = window.destroy();
                }
            })
            .is_err()
        {
            break;
        }
        let interval = if state.sessions.lock().unwrap().is_empty() {
            IDLE_POLL_INTERVAL
        } else {
            VISIBLE_POLL_INTERVAL
        };
        if let Err(mpsc::RecvTimeoutError::Disconnected) = receiver.recv_timeout(interval) {
            break;
        }
    });
}

fn show_badge(app: &AppHandle) {
    if app.get_webview_window(LABEL).is_some() {
        return;
    }
    *app.state::<BadgeState>().anchor.lock().unwrap() = None;
    let mut builder = WebviewWindowBuilder::new(
        app,
        LABEL,
        WebviewUrl::App("index.html?host-sessions=1".into()),
    )
    .title("XDesk")
    .inner_size(132.0, 32.0)
    .decorations(false)
    .transparent(true)
    .shadow(false)
    .always_on_top(true)
    .skip_taskbar(true)
    .focusable(false)
    .focused(false)
    .resizable(false)
    .accept_first_mouse(true);
    #[cfg(target_os = "macos")]
    {
        builder = builder.visible_on_all_workspaces(true);
    }
    if let Ok(Some(monitor)) = app.primary_monitor() {
        let scale = monitor.scale_factor();
        let area = monitor.work_area();
        builder = builder.position(
            (area.position.x as f64 + area.size.width as f64) / scale - 148.0,
            (area.position.y as f64 + area.size.height as f64) / scale - 48.0,
        );
    }
    let _ = builder.build();
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn badge_keeps_the_far_edge_on_a_monitor_with_negative_coordinates() {
        let expanded = anchored_coordinate(-1920, 1920, -148, 132, 272, true);
        assert_eq!(expanded, -288);
        assert_eq!(
            anchored_coordinate(-1920, 1920, expanded, 272, 132, true),
            -148
        );
        assert_eq!(
            anchored_coordinate(-1920, 1920, -1936, 132, 272, false),
            -1920
        );
    }

    #[test]
    fn dismissed_sessions_do_not_suppress_new_connections() {
        let session = |id: &str| Session {
            peer: String::new(),
            session: id.to_owned(),
            source: String::new(),
        };
        let mut dismissed = HashSet::from(["old".to_owned()]);
        assert!(!trim_dismissed(&[session("old")], &mut dismissed));
        assert!(trim_dismissed(
            &[session("old"), session("new")],
            &mut dismissed
        ));
        assert!(!trim_dismissed(&[], &mut dismissed));
        assert!(dismissed.is_empty());
    }
}
