mod http_bridge;

use crate::config::{effective_server_url, server_pin, HostConfig};
use http_bridge::{serve_bridge, BridgeTarget};
use native_tls::{TlsConnector, TlsStream};
use serde::Serialize;
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::io;
use std::net::{TcpListener, TcpStream, ToSocketAddrs};
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tokio::sync::watch;

const MAX_HTTP_HEAD_BYTES: usize = 64 * 1024;
const MAX_HEALTH_BYTES: u64 = 64 * 1024;
const CONNECT_TIMEOUT: Duration = Duration::from_secs(5);
const IO_TIMEOUT: Duration = Duration::from_secs(10);

#[derive(Debug, Clone, Serialize, PartialEq, Eq)]
pub struct ServerTlsState {
    pub server_url: String,
    pub certificate_sha256: Option<String>,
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

struct BridgeInner {
    port: Option<u16>,
    target: watch::Sender<Option<BridgeTarget>>,
}

impl Default for BridgeInner {
    fn default() -> Self {
        Self {
            port: None,
            target: watch::channel(None).0,
        }
    }
}

#[derive(Default)]
pub struct PinnedServerBridge {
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

fn inspect_tls_leaf(origin: &HttpsOrigin) -> Result<TlsStream<TcpStream>, String> {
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
    if connector.connect(&origin.host, socket).is_ok()
        && server_pin(&crate::config::load_host_config(), server_url).is_none()
    {
        return Ok(None);
    }

    // Read the presented certificate only. This connection sends no HTTP request
    // or credentials and does not change which certificates the client trusts.
    let stream = inspect_tls_leaf(&origin)?;
    let certificate = stream.peer_certificate().map_err(|e| e.to_string())?;
    certificate
        .map(|cert| {
            cert.to_der()
                .map(|der| format!("{:X}", Sha256::digest(der)))
                .map_err(|e| e.to_string())
        })
        .transpose()
}

pub(crate) fn validate_pin(pin: &str) -> Result<(), String> {
    if pin.len() == 64 && pin.bytes().all(|b| b.is_ascii_hexdigit()) {
        Ok(())
    } else {
        Err("invalid_certificate_sha256".into())
    }
}

fn verify_leaf(der: &[u8], fingerprint: &str) -> io::Result<()> {
    let actual = format!("{:X}", Sha256::digest(der));
    if !actual.eq_ignore_ascii_case(fingerprint) {
        return Err(io::Error::new(
            io::ErrorKind::PermissionDenied,
            "certificate_changed",
        ));
    }
    Ok(())
}

pub fn check_pinned_server_health(server_url: &str, fingerprint: &str) -> Result<Value, String> {
    if server_pin(&crate::config::load_host_config(), server_url).is_some_and(|p| p != fingerprint)
    {
        return Err("certificate_changed".into());
    }
    // A short-lived bridge shares the HTTP/WS pin check without disturbing
    // the current login or sending a capability to a system proxy.
    let bridge = PinnedServerBridge::default();
    let base = bridge
        .configure(server_url, Some(fingerprint))?
        .ok_or("missing_pin")?;
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .proxy(None)
        .max_redirects(0)
        .http_status_as_error(false)
        .timeout_global(Some(CONNECT_TIMEOUT))
        .max_response_header_size(MAX_HTTP_HEAD_BYTES)
        .build()
        .into();
    let start = Instant::now();
    let response = agent
        .get(format!("{base}/api/health"))
        .header("Accept", "application/json")
        .call()
        .map_err(|_| "connection_failed")?;
    if response.status().as_u16() == 502 {
        return Err("connection_failed".into());
    }
    parse_health_response(response, start)
}

pub(crate) fn parse_health_response(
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
        && value.get("initialized").is_none_or(Value::is_boolean)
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

impl PinnedServerBridge {
    pub fn configure(
        &self,
        server_url: &str,
        fingerprint: Option<&str>,
    ) -> Result<Option<String>, String> {
        let mut inner = self.inner.lock().map_err(|e| e.to_string())?;
        let Some(fingerprint) = fingerprint else {
            inner
                .target
                .send_if_modified(|target| target.take().is_some());
            return Ok(None);
        };
        validate_pin(fingerprint)?;
        let origin = parse_https_origin(server_url)?;
        let existing = inner
            .target
            .borrow()
            .as_ref()
            .filter(|target| target.origin == origin && target.fingerprint == fingerprint)
            .cloned();
        let target = match existing {
            Some(target) => target,
            None => {
                let mut key = [0u8; 32];
                getrandom::getrandom(&mut key).map_err(|error| error.to_string())?;
                let key: String = key.iter().map(|byte| format!("{byte:02x}")).collect();
                BridgeTarget::new(origin, fingerprint.to_owned(), format!("/_xdesk_tls/{key}"))?
            }
        };
        let port = match inner.port {
            Some(port) => port,
            None => {
                let listener = TcpListener::bind("127.0.0.1:0").map_err(|err| err.to_string())?;
                listener
                    .set_nonblocking(true)
                    .map_err(|err| err.to_string())?;
                let port = listener.local_addr().map_err(|err| err.to_string())?.port();
                tauri::async_runtime::spawn(serve_bridge(listener, inner.target.subscribe()));
                inner.port = Some(port);
                port
            }
        };
        let base = format!(
            "http://127.0.0.1:{port}{}{}",
            target.prefix, target.origin.base_path
        );
        inner.target.send_if_modified(|current| {
            if current
                .as_ref()
                .is_some_and(|old| old.prefix == target.prefix)
            {
                return false;
            }
            *current = Some(target);
            true
        });
        Ok(Some(base))
    }

    pub fn state_for(&self, cfg: &HostConfig) -> ServerTlsState {
        let server_url = effective_server_url(cfg);
        let certificate_sha256 = server_pin(cfg, &server_url);
        let proxy_base_url = self
            .configure(&server_url, certificate_sha256.as_deref())
            .ok()
            .flatten();
        ServerTlsState {
            server_url,
            certificate_sha256,
            proxy_base_url,
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    use tokio::net::TcpStream as AsyncStream;
    use tokio::time::timeout;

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
    fn pin_must_match_the_complete_leaf() {
        let der = b"test certificate bytes";
        let digest = format!("{:x}", Sha256::digest(der));
        assert!(verify_leaf(der, &digest).is_ok());
        assert!(verify_leaf(b"other certificate", &digest).is_err());
        assert!(verify_leaf(der, &digest[1..]).is_err());
        assert!(validate_pin(&"z".repeat(64)).is_err());
        assert!(validate_pin(&digest).is_ok());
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
        let private = br#"{"status":"ok","version":"test","registration_open":false}"#;
        assert!(parse(200, private).unwrap().get("initialized").is_none());
        let malformed =
            br#"{"status":"ok","version":"test","registration_open":false,"initialized":"false"}"#;
        assert_eq!(
            parse(200, malformed).unwrap_err(),
            "invalid_health_response"
        );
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

    #[tokio::test]
    async fn bridge_rejects_missing_wrong_and_retired_capabilities() {
        async fn request(base: &tauri::Url, path: &str) -> String {
            let mut sock = AsyncStream::connect(("127.0.0.1", base.port().unwrap()))
                .await
                .unwrap();
            sock.write_all(format!("GET {path} HTTP/1.1\r\nHost: localhost\r\n\r\n").as_bytes())
                .await
                .unwrap();
            let mut reply = String::new();
            timeout(Duration::from_secs(2), sock.read_to_string(&mut reply))
                .await
                .unwrap()
                .unwrap();
            reply
        }

        let bridge = PinnedServerBridge::default();
        let first = bridge
            .configure("https://localhost:1/base", Some(&"12".repeat(32)))
            .unwrap()
            .unwrap();
        assert_eq!(
            bridge
                .configure("https://localhost:1/base", Some(&"12".repeat(32)))
                .unwrap()
                .as_deref(),
            Some(first.as_str())
        );
        let old = tauri::Url::parse(&first).unwrap();
        for path in [
            "/base/api/health",
            "/_xdesk_tls/wrong/base/ws?ticket=fixture",
        ] {
            assert!(request(&old, path).await.starts_with("HTTP/1.1 404"));
        }
        bridge.configure("https://localhost:1/base", None).unwrap();
        let new = tauri::Url::parse(
            &bridge
                .configure("https://localhost:1/base", Some(&"12".repeat(32)))
                .unwrap()
                .unwrap(),
        )
        .unwrap();
        assert_ne!(old.path(), new.path());
        assert!(request(&new, &format!("{}/api/health", old.path()))
            .await
            .starts_with("HTTP/1.1 404"));
        assert!(request(&new, &format!("{}/api/health", new.path()))
            .await
            .starts_with("HTTP/1.1 502"));
    }
}
