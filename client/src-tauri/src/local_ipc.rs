use serde::Deserialize;
use std::collections::hash_map::RandomState;
use std::hash::{BuildHasher, Hasher};
use std::io::{Read, Write};
use std::net::{TcpListener, TcpStream};
use std::time::{SystemTime, UNIX_EPOCH};
use tauri::{AppHandle, Manager, WebviewUrl, WebviewWindowBuilder};

pub struct LocalIpcState {
    pub addr: String,
    pub token: String,
}

#[derive(Deserialize)]
struct OpenFileManagerReq {
    url: String,
    title: Option<String>,
}

fn generate_token() -> String {
    let mut bytes = [0u8; 32];
    #[cfg(unix)]
    {
        if let Ok(mut f) = std::fs::File::open("/dev/urandom") {
            if f.read_exact(&mut bytes).is_ok() {
                return bytes.iter().map(|b| format!("{:02x}", b)).collect();
            }
        }
    }
    // Each RandomState::new() seeds from the OS CSPRNG (BCryptGenRandom on Windows, getrandom on Unix).
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let pid = std::process::id();
    for (i, chunk) in bytes.chunks_exact_mut(8).enumerate() {
        let mut h = RandomState::new().build_hasher();
        h.write_u128(nanos);
        h.write_u32(pid);
        h.write_usize(i);
        chunk.copy_from_slice(&h.finish().to_ne_bytes());
    }
    bytes.iter().map(|b| format!("{:02x}", b)).collect()
}

pub fn start_local_ipc(app: AppHandle) -> LocalIpcState {
    let token = generate_token();
    let listener = match TcpListener::bind("127.0.0.1:0") {
        Ok(l) => l,
        Err(_) => {
            return LocalIpcState {
                addr: String::new(),
                token,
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

    LocalIpcState { addr, token }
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
        "/open-tool" => {
            #[derive(Deserialize)]
            struct Tool { id: String, name: String, mode: String }
            let Ok(req) = serde_json::from_slice::<Tool>(&body) else {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            };
            if req.id.is_empty() || !matches!(req.mode.as_str(), "files"|"terminal"|"workspace") {
                write_response(&mut stream, "400 Bad Request", "{}");
                return;
            }
            match tauri::async_runtime::block_on(crate::open_tool_window(app.clone(),req.id,req.name,req.mode)) {
                Ok(_) => write_response(&mut stream,"200 OK","{}"),
                Err(_) => write_response(&mut stream,"500 Internal Server Error","{}"),
            }
        }
        "/open-file-manager" => {
            let Ok(req) = serde_json::from_slice::<OpenFileManagerReq>(&body) else {
                write_response(
                    &mut stream,
                    "400 Bad Request",
                    r#"{"ok":false,"error":"invalid_json"}"#,
                );
                return;
            };
            let target_url = if cfg!(target_os = "windows") && !req.url.contains("frameless=") {
                if req.url.contains('?') {
                    format!("{}&frameless=1", req.url)
                } else {
                    format!("{}?frameless=1", req.url)
                }
            } else {
                req.url
            };
            let Ok(parsed) = tauri::Url::parse(&target_url) else {
                write_response(
                    &mut stream,
                    "400 Bad Request",
                    r#"{"ok":false,"error":"bad_url"}"#,
                );
                return;
            };
            if parsed.scheme() != "http" || parsed.host_str() != Some("127.0.0.1") {
                write_response(
                    &mut stream,
                    "400 Bad Request",
                    r#"{"ok":false,"error":"invalid_url"}"#,
                );
                return;
            }
            let title = req
                .title
                .filter(|t| !t.trim().is_empty())
                .unwrap_or_else(|| crate::i18n::text("XDesk 文件传输", "XDesk File Transfer").to_string());

            if let Some(win) = app.get_webview_window("file-manager") {
                let _ = win.set_title(&title);
                if win
                    .url()
                    .map(|u| u.as_str() != parsed.as_str())
                    .unwrap_or(true)
                {
                    let _ = win.navigate(parsed);
                }
                let _ = win.unminimize();
                let _ = win.show();
                let _ = win.set_focus();
                write_response(&mut stream, "200 OK", r#"{"ok":true}"#);
                return;
            }

            let builder =
                WebviewWindowBuilder::new(app, "file-manager", WebviewUrl::External(parsed))
                    .title(title)
                    .inner_size(980.0, 660.0)
                    .min_inner_size(760.0, 480.0)
                    .resizable(true)
                    .center();
            #[cfg(target_os = "windows")]
            let builder = builder.decorations(false);

            match builder.build() {
                Ok(_) => write_response(&mut stream, "200 OK", r#"{"ok":true}"#),
                Err(e) => {
                    let msg =
                        serde_json::json!({ "ok": false, "error": e.to_string() }).to_string();
                    write_response(&mut stream, "500 Internal Server Error", &msg);
                }
            }
        }
        "/window/drag" => {
            if let Some(win) = app.get_webview_window("file-manager") {
                let _ = win.start_dragging();
            }
            write_response(&mut stream, "200 OK", r#"{"ok":true}"#);
        }
        "/window/minimize" => {
            if let Some(win) = app.get_webview_window("file-manager") {
                let _ = win.minimize();
            }
            write_response(&mut stream, "200 OK", r#"{"ok":true}"#);
        }
        "/window/maximize" => {
            if let Some(win) = app.get_webview_window("file-manager") {
                if win.is_maximized().unwrap_or(false) {
                    let _ = win.unmaximize();
                } else {
                    let _ = win.maximize();
                }
            }
            write_response(&mut stream, "200 OK", r#"{"ok":true}"#);
        }
        "/window/close" => {
            if let Some(win) = app.get_webview_window("file-manager") {
                let _ = win.close();
            }
            write_response(&mut stream, "200 OK", r#"{"ok":true}"#);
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
