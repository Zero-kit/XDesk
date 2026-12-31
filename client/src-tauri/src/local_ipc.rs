use http_body_util::{BodyExt, Full, Limited};
use hyper::body::{Bytes, Incoming};
use hyper::header::{CONTENT_LENGTH, CONTENT_TYPE, TRANSFER_ENCODING};
use hyper::server::conn::http1;
use hyper::service::service_fn;
use hyper::{Method, Request, Response, StatusCode};
use hyper_util::rt::{TokioIo, TokioTimer};
use serde::Deserialize;
use std::convert::Infallible;
use std::net::TcpListener;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tauri::{AppHandle, Emitter, Manager};
use tokio::sync::Semaphore;
use tokio::time::{timeout_at, Instant};

const IPC_CONNECTION_LIMIT: usize = 32;
const IPC_TIMEOUT: Duration = Duration::from_secs(3);
const IPC_MAX_HEADER: usize = 32 * 1024;
const IPC_MAX_BODY: usize = 64 * 1024;

type IpcResponse = Response<Full<Bytes>>;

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
    let listener = TcpListener::bind("127.0.0.1:0").and_then(|listener| {
        listener.set_nonblocking(true)?;
        Ok(listener)
    });
    let addr = listener
        .as_ref()
        .ok()
        .and_then(|listener| listener.local_addr().ok())
        .map(|addr| addr.to_string())
        .unwrap_or_default();

    if let Ok(listener) = listener {
        tauri::async_runtime::spawn(serve(listener, app, token.clone()));
    }
    LocalIpcState {
        addr,
        token,
        viewer_theme: Mutex::new(None),
    }
}

async fn serve(listener: TcpListener, app: AppHandle, token: String) {
    let Ok(listener) = tokio::net::TcpListener::from_std(listener) else {
        return;
    };
    let slots = Arc::new(Semaphore::new(IPC_CONNECTION_LIMIT));
    let token: Arc<str> = token.into();
    while let Ok((stream, _)) = listener.accept().await {
        let Ok(slot) = Arc::clone(&slots).try_acquire_owned() else {
            continue;
        };
        let app = app.clone();
        let expected_token = Arc::clone(&token);
        let deadline = Instant::now() + IPC_TIMEOUT;
        tokio::spawn(async move {
            let _slot = slot;
            let service = service_fn(move |request| {
                let app = app.clone();
                let expected_token = Arc::clone(&expected_token);
                async move {
                    let response = match read_request(request, &expected_token, deadline).await {
                        Ok((path, body)) => dispatch(&app, &path, &body).await,
                        Err(response) => response,
                    };
                    Ok::<_, Infallible>(response)
                }
            });
            let _ = http_server()
                .serve_connection(TokioIo::new(stream), service)
                .await;
        });
    }
}

fn http_server() -> http1::Builder {
    let mut builder = http1::Builder::new();
    builder
        .keep_alive(false)
        .timer(TokioTimer::new())
        .header_read_timeout(IPC_TIMEOUT)
        .max_buf_size(IPC_MAX_HEADER)
        .max_headers(128);
    builder
}

fn response(status: StatusCode, body: impl Into<Bytes>) -> IpcResponse {
    let mut response = Response::new(Full::new(body.into()));
    *response.status_mut() = status;
    response.headers_mut().insert(
        CONTENT_TYPE,
        hyper::header::HeaderValue::from_static("application/json; charset=utf-8"),
    );
    response
}

async fn read_request(
    request: Request<Incoming>,
    expected_token: &str,
    deadline: Instant,
) -> Result<(String, Bytes), IpcResponse> {
    let (parts, body) = request.into_parts();
    if parts.uri.scheme().is_some()
        || parts.uri.authority().is_some()
        || !parts.uri.path().starts_with('/')
        || parts.headers.contains_key(TRANSFER_ENCODING)
        || parts.headers.get_all(CONTENT_LENGTH).iter().count() > 1
    {
        return Err(response(StatusCode::BAD_REQUEST, "{}"));
    }
    let token = parts.headers.get("x-xdesk-ipc-token");
    if expected_token.is_empty()
        || token.map(|value| value.as_bytes()) != Some(expected_token.as_bytes())
    {
        return Err(response(
            StatusCode::UNAUTHORIZED,
            r#"{"ok":false,"error":"unauthorized"}"#,
        ));
    }
    if parts.method != Method::POST {
        return Err(response(
            StatusCode::METHOD_NOT_ALLOWED,
            r#"{"ok":false,"error":"method"}"#,
        ));
    }
    if let Some(length) = parts.headers.get(CONTENT_LENGTH) {
        let length = length
            .to_str()
            .ok()
            .and_then(|value| value.parse::<usize>().ok());
        match length {
            Some(length) if length <= IPC_MAX_BODY => {}
            Some(_) => return Err(response(StatusCode::PAYLOAD_TOO_LARGE, "{}")),
            None => return Err(response(StatusCode::BAD_REQUEST, "{}")),
        }
    }
    let body = match timeout_at(deadline, Limited::new(body, IPC_MAX_BODY).collect()).await {
        Ok(Ok(body)) => body.to_bytes(),
        Ok(Err(_)) => return Err(response(StatusCode::BAD_REQUEST, "{}")),
        Err(_) => return Err(response(StatusCode::REQUEST_TIMEOUT, "{}")),
    };
    Ok((parts.uri.to_string(), body))
}

async fn dispatch(app: &AppHandle, path: &str, body: &[u8]) -> IpcResponse {
    match path {
        "/viewer-preferences" => {
            #[derive(Clone, Deserialize, serde::Serialize)]
            struct ViewerPreferences {
                id: String,
                scope: Option<String>,
                stream: serde_json::Map<String, serde_json::Value>,
            }
            let status = match serde_json::from_slice::<ViewerPreferences>(body) {
                Ok(prefs) if !prefs.id.is_empty() => {
                    match app.emit("xdesk-viewer-preferences", prefs) {
                        Ok(()) => StatusCode::OK,
                        Err(_) => StatusCode::INTERNAL_SERVER_ERROR,
                    }
                }
                _ => StatusCode::BAD_REQUEST,
            };
            response(status, "{}")
        }
        "/viewer-theme" => {
            let theme = app
                .state::<LocalIpcState>()
                .viewer_theme
                .lock()
                .ok()
                .and_then(|theme| *theme);
            match theme.and_then(|theme| serde_json::to_string(&theme).ok()) {
                Some(body) => response(StatusCode::OK, body),
                None => response(StatusCode::NO_CONTENT, ""),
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
            let Ok(req) = serde_json::from_slice::<DisplayWindow>(body) else {
                return response(StatusCode::BAD_REQUEST, "{}");
            };
            if req.id.is_empty() {
                return response(StatusCode::BAD_REQUEST, "{}");
            }
            match crate::viewer_window::open_stream_window(
                app.clone(),
                req.id,
                req.name,
                Some(req.display_id),
                None,
                None,
                Some(true),
                req.parent_hwnd,
                req.dock_token,
                Some(true),
                None,
            )
            .await
            {
                Ok(_) => response(StatusCode::OK, "{}"),
                Err(_) => response(StatusCode::INTERNAL_SERVER_ERROR, "{}"),
            }
        }
        "/display-window-open" => {
            #[derive(Deserialize)]
            struct DockedDisplay {
                id: String,
                display_id: u32,
                dock_token: String,
            }
            let Ok(req) = serde_json::from_slice::<DockedDisplay>(body) else {
                return response(StatusCode::BAD_REQUEST, "{}");
            };
            let label = format!(
                "stream-{}-display-{}-dock-{}",
                crate::viewer_window::window_device_id(&req.id),
                req.display_id,
                req.dock_token
            );
            let status = if app.get_webview_window(&label).is_some() {
                StatusCode::OK
            } else {
                StatusCode::NOT_FOUND
            };
            response(status, "{}")
        }
        "/open-tool" => {
            #[derive(Deserialize)]
            struct Tool {
                id: String,
                name: String,
                mode: crate::tool_window::ToolMode,
                pid: Option<u32>,
            }
            let Ok(req) = serde_json::from_slice::<Tool>(body) else {
                return response(StatusCode::BAD_REQUEST, "{}");
            };
            if req.id.is_empty() {
                return response(StatusCode::BAD_REQUEST, "{}");
            }
            match crate::tool_window::open_native_tool(app, req.id, req.name, req.mode, req.pid) {
                Ok(_) => response(StatusCode::OK, "{}"),
                Err(_) => response(StatusCode::INTERNAL_SERVER_ERROR, "{}"),
            }
        }

        _ => response(StatusCode::NOT_FOUND, r#"{"ok":false,"error":"not_found"}"#),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpStream;

    async fn exchange(wire: &str) -> String {
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        let server = tokio::spawn(async move {
            let (stream, _) = listener.accept().await.unwrap();
            let deadline = Instant::now() + IPC_TIMEOUT;
            let service = service_fn(move |request| async move {
                let result = match read_request(request, "fixture", deadline).await {
                    Ok((path, body)) => {
                        assert_eq!(path, "/open-tool");
                        assert_eq!(body, "{}");
                        response(StatusCode::OK, "{}")
                    }
                    Err(response) => response,
                };
                Ok::<_, Infallible>(result)
            });
            let _ = http_server()
                .serve_connection(TokioIo::new(stream), service)
                .await;
        });
        let mut client = TcpStream::connect(addr).await.unwrap();
        client.write_all(wire.as_bytes()).await.unwrap();
        client.shutdown().await.unwrap();
        let mut reply = String::new();
        client.read_to_string(&mut reply).await.unwrap();
        server.await.unwrap();
        reply
    }

    #[tokio::test]
    async fn ipc_accepts_only_complete_bounded_payloads() {
        let header =
            "POST /open-tool HTTP/1.1\r\nHost: localhost\r\nX-XDesk-IPC-Token: fixture\r\n";
        let valid = format!("{header}Content-Length: 2\r\n\r\n{{}}");
        assert!(exchange(&valid).await.starts_with("HTTP/1.1 200"));
        let invalid = [
            format!("{header}Content-Length: 3\r\n\r\n{{}}"),
            format!("{header}Content-Length: 65537\r\n\r\n"),
            format!("{header}Content-Length: 2\r\nContent-Length: 4\r\n\r\n{{}}"),
            format!("{header}Transfer-Encoding: chunked\r\n\r\n2\r\n{{}}\r\n0\r\n\r\n"),
        ];
        for wire in invalid {
            let reply = exchange(&wire).await;
            assert!(!reply.starts_with("HTTP/1.1 200"), "{reply}");
        }
        let unauthorized = valid.replace("fixture", "wrong");
        assert!(exchange(&unauthorized).await.starts_with("HTTP/1.1 401"));
        let bad_method = valid.replacen("POST", "GET", 1);
        assert!(exchange(&bad_method).await.starts_with("HTTP/1.1 405"));
    }

    #[test]
    fn generate_token_returns_unique_hex_tokens() {
        let a = generate_token();
        let b = generate_token();
        assert_eq!(a.len(), 64);
        assert!(a
            .bytes()
            .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase()));
        assert_ne!(a, b);
    }
}
