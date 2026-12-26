use crate::config::{effective_insecure_tls, effective_server_url, HostConfig};
use native_tls::{TlsConnector, TlsStream};
use serde::Serialize;
use serde_json::Value;
use std::io::{self, Read, Write};
use std::net::{Shutdown, TcpListener, TcpStream, ToSocketAddrs};
use std::sync::{Arc, Mutex, RwLock};
use std::thread;
use std::time::{Duration, Instant};

const MAX_HTTP_HEAD_BYTES: usize = 64 * 1024;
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
    let raw = server_url.trim().trim_end_matches('/');
    if raw.is_empty() || raw.chars().any(|c| c.is_whitespace() || c == '\\') {
        return Err("invalid_server_address".into());
    }
    let rest = if raw.len() >= 8 && raw[..8].eq_ignore_ascii_case("https://") {
        &raw[8..]
    } else {
        return Err("https_required".into());
    };
    if rest.contains('?') || rest.contains('#') {
        return Err("invalid_server_address".into());
    }
    let (authority, path_part) = match rest.find('/') {
        Some(idx) => (&rest[..idx], &rest[idx..]),
        None => (rest, ""),
    };
    if authority.is_empty() || authority.contains('@') {
        return Err("invalid_server_address".into());
    }
    let (host, port) = if let Some(after_bracket) = authority.strip_prefix('[') {
        let close = after_bracket
            .find(']')
            .ok_or_else(|| "invalid_server_address".to_string())?;
        let ipv6 = &after_bracket[..close];
        let trailing = &after_bracket[close + 1..];
        if ipv6.is_empty() {
            return Err("invalid_server_address".into());
        }
        let port = if trailing.is_empty() {
            443
        } else if let Some(p) = trailing.strip_prefix(':') {
            p.parse::<u16>()
                .ok()
                .filter(|v| *v > 0)
                .ok_or_else(|| "invalid_server_address".to_string())?
        } else {
            return Err("invalid_server_address".into());
        };
        (ipv6.to_ascii_lowercase(), port)
    } else if let Some((h, p)) = authority.rsplit_once(':') {
        if h.is_empty() || h.contains(':') {
            return Err("invalid_server_address".into());
        }
        let port = p
            .parse::<u16>()
            .ok()
            .filter(|v| *v > 0)
            .ok_or_else(|| "invalid_server_address".to_string())?;
        (h.to_ascii_lowercase(), port)
    } else {
        (authority.to_ascii_lowercase(), 443)
    };
    let host_display = if host.contains(':') {
        format!("[{host}]")
    } else {
        host.clone()
    };
    let host_header = if port == 443 {
        host_display
    } else {
        format!("{host_display}:{port}")
    };
    let base_path = path_part.trim_end_matches('/').to_string();
    let normalized_url = format!("https://{host_header}{base_path}");
    Ok(HttpsOrigin {
        host,
        port,
        host_header,
        base_path,
        normalized_url,
    })
}

fn connect_insecure_tls(origin: &HttpsOrigin) -> Result<TlsStream<TcpStream>, String> {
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
    // Explicitly opted in by the user for this single server origin only.
    let connector = TlsConnector::builder()
        .danger_accept_invalid_certs(true)
        .danger_accept_invalid_hostnames(true)
        .build()
        .map_err(|e| e.to_string())?;
    connector
        .connect(&origin.host, sock)
        .map_err(|e| e.to_string())
}

fn decode_chunked_body(raw: &[u8]) -> Result<Vec<u8>, String> {
    let mut pos = 0;
    let mut out = Vec::new();
    while pos < raw.len() {
        let end = raw[pos..]
            .windows(2)
            .position(|w| w == b"\r\n")
            .ok_or_else(|| "invalid_chunked_response".to_string())?;
        let line = std::str::from_utf8(&raw[pos..pos + end])
            .map_err(|_| "invalid_chunked_response".to_string())?;
        let size_str = line.split(';').next().unwrap_or("").trim();
        let size =
            usize::from_str_radix(size_str, 16).map_err(|_| "invalid_chunked_response".to_string())?;
        pos += end + 2;
        if size == 0 {
            return Ok(out);
        }
        if pos + size + 2 > raw.len() {
            return Err("invalid_chunked_response".into());
        }
        out.extend_from_slice(&raw[pos..pos + size]);
        pos += size + 2;
    }
    Ok(out)
}

pub fn check_insecure_server_health(server_url: &str) -> Result<Value, String> {
    let origin = parse_https_origin(server_url)?;
    let start = Instant::now();
    let mut tls = connect_insecure_tls(&origin)?;
    let req = format!(
        "GET {}/api/health HTTP/1.1\r\nHost: {}\r\nAccept: application/json\r\nConnection: close\r\n\r\n",
        origin.base_path, origin.host_header
    );
    tls.write_all(req.as_bytes()).map_err(|e| e.to_string())?;
    tls.flush().map_err(|e| e.to_string())?;

    let mut raw = Vec::new();
    tls.read_to_end(&mut raw).map_err(|e| e.to_string())?;
    let header_end = raw
        .windows(4)
        .position(|w| w == b"\r\n\r\n")
        .ok_or_else(|| "invalid_health_response".to_string())?;
    let head = std::str::from_utf8(&raw[..header_end])
        .map_err(|_| "invalid_health_response".to_string())?;
    let mut lines = head.split("\r\n");
    let status_line = lines.next().unwrap_or("");
    let status_code = status_line
        .split_whitespace()
        .nth(1)
        .and_then(|s| s.parse::<u16>().ok())
        .ok_or_else(|| "invalid_health_response".to_string())?;
    if !(200..300).contains(&status_code) {
        return Err(format!("health_http_{status_code}"));
    }
    let is_chunked = lines.any(|line| {
        if let Some((name, val)) = line.split_once(':') {
            name.trim().eq_ignore_ascii_case("transfer-encoding")
                && val.to_ascii_lowercase().contains("chunked")
        } else {
            false
        }
    });
    let body_raw = &raw[header_end + 4..];
    let body_owned;
    let body = if is_chunked {
        body_owned = decode_chunked_body(body_raw)?;
        body_owned.as_slice()
    } else {
        body_raw
    };
    let mut value: Value =
        serde_json::from_slice(body).map_err(|_| "invalid_health_response".to_string())?;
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
        obj.insert("rttMs".into(), Value::from(start.elapsed().as_millis() as u64));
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
        let proxy_base_url = self
            .configure(&server_url, insecure_tls)
            .ok()
            .flatten();
        ServerTlsState {
            server_url,
            insecure_tls,
            proxy_base_url,
        }
    }
}

fn rewrite_http_head(raw_head: &str, target_host_header: &str) -> (String, bool, usize) {
    let mut lines = raw_head.split("\r\n");
    let request_line = lines.next().unwrap_or("");
    let mut is_websocket = false;
    let mut content_length = 0usize;
    let mut out_headers = Vec::new();
    for line in lines {
        if line.is_empty() {
            continue;
        }
        let Some((name, val)) = line.split_once(':') else {
            continue;
        };
        let lower_name = name.trim().to_ascii_lowercase();
        let trim_val = val.trim();
        if lower_name == "host" {
            continue;
        }
        if lower_name == "upgrade" && trim_val.eq_ignore_ascii_case("websocket") {
            is_websocket = true;
        }
        if lower_name == "content-length" {
            content_length = trim_val.parse::<usize>().unwrap_or(0);
        }
        out_headers.push((lower_name, line));
    }

    let mut result = String::with_capacity(raw_head.len() + 64);
    result.push_str(request_line);
    result.push_str("\r\nHost: ");
    result.push_str(target_host_header);
    result.push_str("\r\n");
    for (lower_name, line) in out_headers {
        if !is_websocket && lower_name == "connection" {
            continue;
        }
        result.push_str(line);
        result.push_str("\r\n");
    }
    if !is_websocket {
        result.push_str("Connection: close\r\n");
    }
    result.push_str("\r\n");
    (result, is_websocket, content_length)
}

fn write_bad_gateway(client: &mut TcpStream) {
    let _ = client.write_all(
        b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
    );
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

    let mut buf = Vec::with_capacity(2048);
    let mut temp = [0u8; 4096];
    let head_end = loop {
        if let Some(pos) = buf.windows(4).position(|w| w == b"\r\n\r\n") {
            break pos;
        }
        if buf.len() >= MAX_HTTP_HEAD_BYTES {
            write_bad_gateway(&mut client);
            return;
        }
        match client.read(&mut temp) {
            Ok(0) => return,
            Ok(n) => buf.extend_from_slice(&temp[..n]),
            Err(_) => return,
        }
    };
    let Ok(raw_head) = std::str::from_utf8(&buf[..head_end]) else {
        write_bad_gateway(&mut client);
        return;
    };
    let (rewritten, is_ws, content_length) = rewrite_http_head(raw_head, &origin.host_header);
    let trailing = &buf[head_end + 4..];

    let mut upstream = match connect_insecure_tls(&origin) {
        Ok(s) => s,
        Err(_) => {
            write_bad_gateway(&mut client);
            return;
        }
    };

    if upstream.write_all(rewritten.as_bytes()).is_err()
        || (!trailing.is_empty() && upstream.write_all(trailing).is_err())
    {
        return;
    }

    if !is_ws {
        let mut remaining = content_length.saturating_sub(trailing.len());
        while remaining > 0 {
            let want = remaining.min(temp.len());
            match client.read(&mut temp[..want]) {
                Ok(0) => break,
                Ok(n) => {
                    if upstream.write_all(&temp[..n]).is_err() {
                        return;
                    }
                    remaining -= n;
                }
                Err(_) => return,
            }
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

        assert!(parse_https_origin("http://desk.home").is_err());
        assert!(parse_https_origin("https://user@desk.home").is_err());
        assert!(parse_https_origin("https://desk.home?x=1").is_err());
    }

    #[test]
    fn rewrites_http_and_websocket_heads() {
        let http = "POST /api/auth/login HTTP/1.1\r\nHost: 127.0.0.1:50000\r\nConnection: keep-alive\r\nContent-Length: 12";
        let (rewritten, is_ws, len) = rewrite_http_head(http, "desk.home:8443");
        assert!(!is_ws);
        assert_eq!(len, 12);
        assert!(rewritten.contains("Host: desk.home:8443\r\n"));
        assert!(rewritten.contains("Connection: close\r\n"));
        assert!(!rewritten.contains("keep-alive"));

        let ws = "GET /ws?ticket=abc HTTP/1.1\r\nHost: 127.0.0.1:50000\r\nConnection: Upgrade\r\nUpgrade: websocket";
        let (rewritten_ws, is_ws2, _) = rewrite_http_head(ws, "desk.home:8443");
        assert!(is_ws2);
        assert!(rewritten_ws.contains("Host: desk.home:8443\r\n"));
        assert!(rewritten_ws.contains("Connection: Upgrade\r\n"));
        assert!(rewritten_ws.contains("Upgrade: websocket\r\n"));
    }

    #[test]
    fn decodes_chunked_body() {
        let raw = b"4\r\n{\"a\"\r\n4\r\n:12}\r\n0\r\n\r\n";
        assert_eq!(decode_chunked_body(raw).unwrap(), br#"{"a":12}"#);
    }
}
