use crate::config::{effective_insecure_tls, effective_server_url, HostConfig};
use native_tls::{TlsConnector, TlsStream};
use serde::Serialize;
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::io::{self, Read, Write};
use std::net::{Shutdown, TcpListener, TcpStream, ToSocketAddrs};
use std::sync::{Arc, Mutex, RwLock};
use std::thread;
use std::time::{Duration, Instant};

const MAX_HTTP_HEAD_BYTES: usize = 64 * 1024;
const MAX_HEALTH_BYTES: u64 = 64 * 1024;
const CONNECT_TIMEOUT: Duration = Duration::from_secs(5);
const IO_TIMEOUT: Duration = Duration::from_secs(10);

#[derive(Debug, Clone, Serialize, PartialEq, Eq)]
pub struct ServerTlsState {
    pub server_url: String,
    pub insecure_tls: bool,
    pub proxy_base_url: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct HttpsOrigin {
    pub host: String,
    pub port: u16,
    pub host_header: String,
    pub base_path: String,
    pub normalized_url: String,
}

#[derive(Default)]
struct BridgeInner {
    port: Option<u16>,
    target: Arc<RwLock<Option<HttpsOrigin>>>,
}

#[derive(Default)]
pub struct InsecureServerBridge {
    inner: Mutex<BridgeInner>,
}

pub fn parse_https_origin(server_url: &str) -> Result<HttpsOrigin, String> {
    let raw = server_url.trim();
    let Some((scheme, rest)) = raw.split_once("://") else {
        return Err("invalid_server_address".into());
    };
    if !scheme.eq_ignore_ascii_case("https") {
        return Err("https_required".into());
    }
    let authority = rest.split('/').next().unwrap_or_default();
    if authority.is_empty()
        || authority.contains('@')
        || authority.ends_with(':')
        || raw
            .chars()
            .any(|c| c.is_whitespace() || c.is_control() || c == '\\')
    {
        return Err("invalid_server_address".into());
    }
    let url = tauri::Url::parse(raw).map_err(|_| "invalid_server_address")?;
    let port = url.port().unwrap_or(443);
    if port == 0 || url.query().is_some() || url.fragment().is_some() {
        return Err("invalid_server_address".into());
    }
    let authority_host = url.host_str().ok_or("invalid_server_address")?;
    let host = authority_host.trim_matches(['[', ']']).to_string();
    let host_header = if port == 443 {
        authority_host.to_string()
    } else {
        format!("{authority_host}:{port}")
    };
    let base_path = url.path().trim_end_matches('/').to_string();
    let normalized_url = url.as_str().trim_end_matches('/').to_string();
    Ok(HttpsOrigin {
        host,
        port,
        host_header,
        base_path,
        normalized_url,
    })
}

fn connect_tls_socket(origin: &HttpsOrigin) -> Result<TcpStream, String> {
    let addrs: Vec<_> = (origin.host.as_str(), origin.port)
        .to_socket_addrs()
        .map_err(|e| e.to_string())?
        .collect();
    let mut last_err = String::from("connection_failed");
    let mut connected = None;
    for addr in addrs {
        match TcpStream::connect_timeout(&addr, CONNECT_TIMEOUT) {
            Ok(sock) => {
                connected = Some(sock);
                break;
            }
            Err(e) => last_err = e.to_string(),
        }
    }
    let sock = connected.ok_or(last_err)?;
    let _ = sock.set_nodelay(true);
    let _ = sock.set_read_timeout(Some(IO_TIMEOUT));
    let _ = sock.set_write_timeout(Some(IO_TIMEOUT));
    Ok(sock)
}

fn connect_insecure_tls(origin: &HttpsOrigin) -> Result<TlsStream<TcpStream>, String> {
    let sock = connect_tls_socket(origin)?;
    let connector = TlsConnector::builder()
        .danger_accept_invalid_certs(true)
        .danger_accept_invalid_hostnames(true)
        .build()
        .map_err(|e| e.to_string())?;
    connector
        .connect(&origin.host, sock)
        .map_err(|e| e.to_string())
}

pub fn diagnose_https_certificate(server_url: &str) -> Result<Option<String>, String> {
    let origin = parse_https_origin(server_url)?;
    let connector = TlsConnector::new().map_err(|e| e.to_string())?;
    let socket = connect_tls_socket(&origin)?;
    if connector.connect(&origin.host, socket).is_ok() {
        return Ok(None);
    }

    // Read the presented certificate only. This connection sends no HTTP request
    // or credentials and does not change which certificates the client trusts.
    let stream = connect_insecure_tls(&origin)?;
    let certificate = stream.peer_certificate().map_err(|e| e.to_string())?;
    certificate
        .map(|cert| {
            cert.to_der()
                .map(|der| format!("{:X}", Sha256::digest(der)))
                .map_err(|e| e.to_string())
        })
        .transpose()
}

pub fn check_insecure_server_health(server_url: &str) -> Result<Value, String> {
    use ureq::tls::{TlsConfig, TlsProvider};

    let origin = parse_https_origin(server_url)?;
    // A fresh agent is confined to this explicit opt-in probe. Do not follow
    // redirects, use an environment proxy, or share it with the updater.
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .https_only(true)
        .proxy(None)
        .max_redirects(0)
        .http_status_as_error(false)
        .timeout_global(Some(CONNECT_TIMEOUT))
        .max_response_header_size(MAX_HTTP_HEAD_BYTES)
        .tls_config(
            TlsConfig::builder()
                .provider(TlsProvider::NativeTls)
                .disable_verification(true)
                .build(),
        )
        .build()
        .into();
    let start = Instant::now();
    let response = agent
        .get(format!("{}/api/health", origin.normalized_url))
        .header("Accept", "application/json")
        .call()
        .map_err(|_| "connection_failed")?;
    parse_health_response(response, start)
}

fn parse_health_response(
    response: ureq::http::Response<ureq::Body>,
    start: Instant,
) -> Result<Value, String> {
    if !response.status().is_success() {
        return Err(format!("health_http_{}", response.status().as_u16()));
    }
    let body = response
        .into_body()
        .into_with_config()
        .limit(MAX_HEALTH_BYTES)
        .read_to_vec()
        .map_err(|_| "invalid_health_response")?;
    let mut value: Value = serde_json::from_slice(&body).map_err(|_| "invalid_health_response")?;
    let valid = value.get("status").and_then(Value::as_str) == Some("ok")
        && value
            .get("version")
            .and_then(Value::as_str)
            .is_some_and(|v| !v.trim().is_empty())
        && value.get("initialized").and_then(Value::as_bool).is_some()
        && value
            .get("registration_open")
            .and_then(Value::as_bool)
            .is_some();
    if !valid {
        return Err("invalid_health_response".into());
    }
    if let Some(obj) = value.as_object_mut() {
        obj.insert(
            "rttMs".into(),
            Value::from(start.elapsed().as_millis() as u64),
        );
    }
    Ok(value)
}

impl InsecureServerBridge {
    pub fn configure(&self, server_url: &str, insecure: bool) -> Result<Option<String>, String> {
        let mut inner = self.inner.lock().map_err(|e| e.to_string())?;
        if !insecure {
            if let Ok(mut guard) = inner.target.write() {
                *guard = None;
            }
            return Ok(None);
        }
        let origin = parse_https_origin(server_url)?;
        let port = match inner.port {
            Some(p) => p,
            None => {
                let listener = TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
                let bound_port = listener.local_addr().map_err(|e| e.to_string())?.port();
                let target_ref = Arc::clone(&inner.target);
                thread::spawn(move || {
                    for stream in listener.incoming() {
                        let Ok(client) = stream else { continue };
                        let target_slot = Arc::clone(&target_ref);
                        thread::spawn(move || handle_bridge_connection(client, target_slot));
                    }
                });
                inner.port = Some(bound_port);
                bound_port
            }
        };
        if let Ok(mut guard) = inner.target.write() {
            *guard = Some(origin.clone());
        }
        Ok(Some(format!("http://127.0.0.1:{port}{}", origin.base_path)))
    }

    pub fn state_for(&self, cfg: &HostConfig) -> ServerTlsState {
        let server_url = effective_server_url(cfg);
        let insecure_tls = effective_insecure_tls(cfg, &server_url);
        let proxy_base_url = self.configure(&server_url, insecure_tls).ok().flatten();
        ServerTlsState {
            server_url,
            insecure_tls,
            proxy_base_url,
        }
    }
}

fn rewrite_http_head(head: &ureq_proto::http::Request<()>, target_host: &str) -> (Vec<u8>, bool) {
    use ureq_proto::http::header::{CONNECTION, HOST, UPGRADE};
    let headers = head.headers();
    let websocket = headers
        .get(UPGRADE)
        .is_some_and(|v| v.as_bytes().eq_ignore_ascii_case(b"websocket"));
    let mut out = format!(
        "{} {} HTTP/1.1\r\nHost: {target_host}\r\n",
        head.method(),
        head.uri()
    )
    .into_bytes();
    for (name, value) in headers {
        if name == HOST || name == CONNECTION {
            continue;
        }
        out.extend_from_slice(name.as_str().as_bytes());
        out.extend_from_slice(b": ");
        out.extend_from_slice(value.as_bytes());
        out.extend_from_slice(b"\r\n");
    }
    out.extend_from_slice(if websocket {
        b"Connection: Upgrade\r\n\r\n"
    } else {
        b"Connection: close\r\n\r\n"
    });
    (out, websocket)
}

fn write_bad_gateway(client: &mut TcpStream) {
    let _ = client
        .write_all(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n");
    let _ = client.flush();
}

fn handle_bridge_connection(mut client: TcpStream, target_slot: Arc<RwLock<Option<HttpsOrigin>>>) {
    let origin = match target_slot.read() {
        Ok(g) => g.clone(),
        Err(_) => None,
    };
    let Some(origin) = origin else {
        write_bad_gateway(&mut client);
        return;
    };
    let _ = client.set_nodelay(true);
    let _ = client.set_read_timeout(Some(IO_TIMEOUT));
    let _ = client.set_write_timeout(Some(IO_TIMEOUT));

    let Some(request) = crate::local_http::LocalRequest::read(&mut client, MAX_HTTP_HEAD_BYTES)
    else {
        write_bad_gateway(&mut client);
        return;
    };
    let (rewritten, is_ws) = rewrite_http_head(&request.head, &origin.host_header);
    if !is_ws && request.prefix.len() > request.content_len {
        write_bad_gateway(&mut client);
        return;
    }

    let mut upstream = match connect_insecure_tls(&origin) {
        Ok(s) => s,
        Err(_) => {
            write_bad_gateway(&mut client);
            return;
        }
    };

    if upstream.write_all(&rewritten).is_err() || upstream.write_all(&request.prefix).is_err() {
        return;
    }
    if !is_ws {
        let remaining = (request.content_len - request.prefix.len()) as u64;
        if !matches!(io::copy(&mut (&mut client).take(remaining), &mut upstream), Ok(n) if n == remaining)
        {
            return;
        }
        let _ = upstream.flush();
        let _ = io::copy(&mut upstream, &mut client);
        let _ = client.flush();
        return;
    }

    let _ = upstream.flush();
    let _ = client.set_nonblocking(true);
    let _ = upstream.get_ref().set_nonblocking(true);
    let _ = client.set_read_timeout(None);
    let _ = client.set_write_timeout(None);
    let _ = upstream.get_ref().set_read_timeout(None);
    let _ = upstream.get_ref().set_write_timeout(None);

    let mut c2u = [0u8; 16 * 1024];
    let mut u2c = [0u8; 16 * 1024];
    let mut c2u_buf: Vec<u8> = Vec::new();
    let mut u2c_buf: Vec<u8> = Vec::new();
    let mut client_eof = false;
    let mut upstream_eof = false;

    loop {
        let mut progressed = false;

        if !client_eof && c2u_buf.is_empty() {
            match client.read(&mut c2u) {
                Ok(0) => client_eof = true,
                Ok(n) => {
                    c2u_buf.extend_from_slice(&c2u[..n]);
                    progressed = true;
                }
                Err(e) if e.kind() == io::ErrorKind::WouldBlock => {}
                Err(_) => break,
            }
        }
        if !c2u_buf.is_empty() {
            match upstream.write(&c2u_buf) {
                Ok(0) => break,
                Ok(n) => {
                    c2u_buf.drain(..n);
                    progressed = true;
                }
                Err(e) if e.kind() == io::ErrorKind::WouldBlock => {}
                Err(_) => break,
            }
        }

        if !upstream_eof && u2c_buf.is_empty() {
            match upstream.read(&mut u2c) {
                Ok(0) => upstream_eof = true,
                Ok(n) => {
                    u2c_buf.extend_from_slice(&u2c[..n]);
                    progressed = true;
                }
                Err(e) if e.kind() == io::ErrorKind::WouldBlock => {}
                Err(_) => break,
            }
        }
        if !u2c_buf.is_empty() {
            match client.write(&u2c_buf) {
                Ok(0) => break,
                Ok(n) => {
                    u2c_buf.drain(..n);
                    progressed = true;
                }
                Err(e) if e.kind() == io::ErrorKind::WouldBlock => {}
                Err(_) => break,
            }
        }

        if (client_eof && c2u_buf.is_empty()) || (upstream_eof && u2c_buf.is_empty()) {
            break;
        }
        if !progressed {
            thread::sleep(Duration::from_millis(2));
        }
    }
    let _ = client.shutdown(Shutdown::Both);
    let _ = upstream.get_ref().shutdown(Shutdown::Both);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_https_origins_including_ipv6_and_base_path() {
        let o1 = parse_https_origin("https://DESK.HOME:8443/base/").unwrap();
        assert_eq!(o1.host, "desk.home");
        assert_eq!(o1.port, 8443);
        assert_eq!(o1.host_header, "desk.home:8443");
        assert_eq!(o1.base_path, "/base");
        assert_eq!(o1.normalized_url, "https://desk.home:8443/base");

        let o2 = parse_https_origin("https://[FD00::1]").unwrap();
        assert_eq!(o2.host, "fd00::1");
        assert_eq!(o2.port, 443);
        assert_eq!(o2.host_header, "[fd00::1]");

        for bad in [
            "https://host:0",
            "https://@host",
            "https://host:",
            "https://[xyz]",
            "☃☃☃",
            "https://host/#fragment",
        ] {
            assert!(parse_https_origin(bad).is_err(), "accepted {bad}");
        }
        assert!(parse_https_origin("http://desk.home").is_err());
        assert!(parse_https_origin("https://user@desk.home").is_err());
        assert!(parse_https_origin("https://desk.home?x=1").is_err());
    }

    #[test]
    fn rewrites_http_and_websocket_heads() {
        let http = "POST /api/auth/login HTTP/1.1\r\nHost: 127.0.0.1:50000\r\nConnection: keep-alive\r\nContent-Length: 12";
        fn rewrite(input: &str) -> (String, bool, usize) {
            let request = format!("{input}\r\n\r\n");
            let parsed =
                crate::local_http::LocalRequest::read(&mut request.as_bytes(), 4096).unwrap();
            let (result, is_ws) = rewrite_http_head(&parsed.head, "desk.home:8443");
            (
                String::from_utf8(result).unwrap(),
                is_ws,
                parsed.content_len,
            )
        }
        let (rewritten, is_ws, len) = rewrite(http);
        assert!(!is_ws);
        assert_eq!(len, 12);
        assert!(rewritten.starts_with("POST /api/auth/login HTTP/1.1"));
        assert!(!rewritten.contains("127.0.0.1"));
        assert!(rewritten.contains("Host: desk.home:8443\r\n"));
        assert!(rewritten.contains("Connection: close\r\n"));
        assert!(!rewritten.contains("keep-alive"));

        let ws = "GET /ws?ticket=abc HTTP/1.1\r\nHost: 127.0.0.1:50000\r\nConnection: Upgrade\r\nUpgrade: websocket";
        let (rewritten_ws, is_ws2, _) = rewrite(ws);
        assert!(is_ws2);
        assert!(rewritten_ws.starts_with("GET /ws?ticket=abc HTTP/1.1"));
        assert!(rewritten_ws.contains("Host: desk.home:8443\r\n"));
        assert!(rewritten_ws.contains("Connection: Upgrade\r\n"));
        assert!(rewritten_ws.contains("upgrade: websocket\r\n"));
    }

    #[test]
    fn health_response_is_bounded_and_validated() {
        fn parse(code: u16, body: &[u8]) -> Result<Value, String> {
            let response = ureq::http::Response::builder()
                .status(code)
                .body(ureq::Body::builder().data(body))
                .unwrap();
            parse_health_response(response, Instant::now())
        }
        let valid =
            br#"{"status":"ok","version":"test","initialized":true,"registration_open":false}"#;
        assert!(parse(200, valid).unwrap()["rttMs"].is_number());
        assert_eq!(parse(302, valid).unwrap_err(), "health_http_302");
        assert_eq!(parse(503, valid).unwrap_err(), "health_http_503");
        assert_eq!(parse(200, b"{}").unwrap_err(), "invalid_health_response");
        let mut oversized = valid.to_vec();
        oversized.resize(MAX_HEALTH_BYTES as usize + 1, b' ');
        assert_eq!(
            parse(200, &oversized).unwrap_err(),
            "invalid_health_response"
        );
    }
}
