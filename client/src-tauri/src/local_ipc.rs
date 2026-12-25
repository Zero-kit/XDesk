use serde::Deserialize;
use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::Mutex;
use tauri::{AppHandle, Emitter, Manager};

pub struct LocalIpcState {
    pub addr: String,
    pub token: String,
    viewer_theme: Mutex<Option<ViewerTheme>>,
}

#[derive(Clone, Copy, Deserialize, serde::Serialize)]
#[serde(rename_all = "lowercase")]
pub enum ViewerTheme {
    System,
    Light,
    Dark,
}

#[tauri::command]
pub fn set_viewer_theme(
    state: tauri::State<'_, LocalIpcState>,
    theme: ViewerTheme,
) -> Result<(), String> {
    *state.viewer_theme.lock().map_err(|err| err.to_string())? = Some(theme);
    Ok(())
}

fn generate_token() -> String {
    let mut bytes = [0u8; 32];
    getrandom::getrandom(&mut bytes).expect("OS CSPRNG unavailable");
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

pub fn start_local_ipc(app: AppHandle) -> LocalIpcState {
    let token = generate_token();
    let listener = match TcpListener::bind("127.0.0.1:0") {
        Ok(l) => l,
        Err(_) => {
            return LocalIpcState {
                addr: String::new(),
                token,
                viewer_theme: Mutex::new(None),
            };
        }
    };
    let addr = listener
        .local_addr()
        .map(|a| a.to_string())
        .unwrap_or_default();
    let expected_token = token.clone();

    std::thread::spawn(move || {
        for stream in listener.incoming().flatten() {
            let app_clone = app.clone();
            let tok_clone = expected_token.clone();
            std::thread::spawn(move || {
                handle_connection(stream, &app_clone, &tok_clone);
            });
        }
    });

    LocalIpcState {
        addr,
        token,
        viewer_theme: Mutex::new(None),
    }
}

fn write_response(stream: &mut TcpStream, status: &str, body: &str) {
    let resp = format!(
        "HTTP/1.1 {}\r\nContent-Type: application/json; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        status,
        body.len(),
        body
    );
    let _ = stream.write_all(resp.as_bytes());
    let _ = stream.flush();
}

fn read_http_request(stream: &mut TcpStream) -> Option<(String, String, String, Vec<u8>)> {
    let _ = stream.set_read_timeout(Some(std::time::Duration::from_secs(3)));
    let mut buf = Vec::with_capacity(2048);
    let mut tmp = [0u8; 1024];
    let header_end;
    loop {
        let n = stream.read(&mut tmp).ok()?;
        if n == 0 {
            return None;
        }
        buf.extend_from_slice(&tmp[..n]);
        if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
            header_end = pos + 4;
            break;
        }
        if buf.len() > 32 * 1024 {
            return None;
        }
    }

    let header_str = String::from_utf8_lossy(&buf[..header_end]);
    let mut lines = header_str.lines();
    let req_line = lines.next()?;
    let mut parts = req_line.split_whitespace();
    let method = parts.next()?.to_string();
    let path = parts.next()?.to_string();

    let mut content_len: usize = 0;
    let mut token_hdr = String::new();
    for line in lines {
        if let Some((k, v)) = line.split_once(':') {
            let kl = k.trim().to_ascii_lowercase();
            let val = v.trim();
            if kl == "content-length" {
                content_len = val.parse().unwrap_or(0);
            } else if kl == "x-xdesk-ipc-token" {
                token_hdr = val.to_string();
            }
        }
    }
    if content_len > 64 * 1024 {
        return None;
    }

    let mut body = buf[header_end..].to_vec();
    while body.len() < content_len {
        let n = stream.read(&mut tmp).ok()?;
        if n == 0 {
            break;
        }
        body.extend_from_slice(&tmp[..n]);
    }
    body.truncate(content_len);
    Some((method, path, token_hdr, body))
}

fn handle_connection(mut stream: TcpStream, app: &AppHandle, expected_token: &str) {
    let Some((method, path, token_hdr, body)) = read_http_request(&mut stream) else {
        return;
    };
    if expected_token.is_empty() || token_hdr != expected_token {
        write_response(
            &mut stream,
            "401 Unauthorized",
            r#"{"ok":false,"error":"unauthorized"}"#,
        );
        return;
    }
    if method != "POST" {
        write_response(
            &mut stream,
            "405 Method Not Allowed",
            r#"{"ok":false,"error":"method"}"#,
        );
        return;
    }

    match path.as_str() {
        "/viewer-preferences" => {
            #[derive(Clone, Deserialize, serde::Serialize)]
            struct ViewerPreferences {
                id: String,
                scope: Option<String>,
                stream: serde_json::Map<String, serde_json::Value>,
            }
            let status = match serde_json::from_slice::<ViewerPreferences>(&body) {
                Ok(prefs) if !prefs.id.is_empty() => match app.emit("xdesk-viewer-preferences", prefs) {
                    Ok(()) => "200 OK",
                    Err(_) => "500 Internal Server Error",
                },
                _ => "400 Bad Request",
            };
            write_response(&mut stream, status, "{}");
        }
        "/viewer-theme" => {
            let theme = app
                .state::<LocalIpcState>()
                .viewer_theme
                .lock()
                .ok()
                .and_then(|theme| *theme);
            match theme.and_then(|theme| serde_json::to_string(&theme).ok()) {
                Some(body) => write_response(&mut stream, "200 OK", &body),
                None => write_response(&mut stream, "204 No Content", ""),
            }
        }
        "/open-display" => {
            #[derive(Deserialize)]
            struct DisplayWindow {
                id: String,
                name: String,
                display_id: u32,
                parent_hwnd: Option<usize>,
                dock_token: Option<String>,
            }
            let Ok(req) = serde_json::from_slice::<DisplayWindow>(&body) else {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            };
            if req.id.is_empty() {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            }
            match tauri::async_runtime::block_on(crate::open_stream_window(
                app.clone(), req.id, req.name, Some(req.display_id), None, None, Some(true), req.parent_hwnd, req.dock_token, Some(true), None,
            )) {
                Ok(_) => write_response(&mut stream, "200 OK", "{}"),
                Err(_) => write_response(&mut stream, "500 Internal Server Error", "{}"),
            }
        }
        "/display-window-open" => {
            #[derive(Deserialize)]
            struct DockedDisplay { id: String, display_id: u32, dock_token: String }
            let Ok(req) = serde_json::from_slice::<DockedDisplay>(&body) else {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            };
            let label = format!("stream-{}-display-{}-dock-{}", crate::window_device_id(&req.id), req.display_id, req.dock_token);
            let status = if app.get_webview_window(&label).is_some() { "200 OK" } else { "404 Not Found" };
            write_response(&mut stream, status, "{}");
        }
        "/open-tool" => {
            #[derive(Deserialize)]
            struct Tool {
                id: String,
                name: String,
                mode: crate::tool_window::ToolMode,
                pid: Option<u32>,
            }
            let Ok(req) = serde_json::from_slice::<Tool>(&body) else {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            };
            if req.id.is_empty() {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            }
            match crate::tool_window::open_native_tool(app, req.id, req.name, req.mode, req.pid) {
                Ok(_) => write_response(&mut stream, "200 OK", "{}"),
                Err(_) => write_response(&mut stream, "500 Internal Server Error", "{}"),
            }
        }

        _ => {
            write_response(
                &mut stream,
                "404 Not Found",
                r#"{"ok":false,"error":"not_found"}"#,
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::generate_token;

    #[test]
    fn generate_token_returns_unique_hex_tokens() {
        let a = generate_token();
        let b = generate_token();
        assert_eq!(a.len(), 64);
        assert!(a.bytes().all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase()));
        assert_ne!(a, b);
    }
}
