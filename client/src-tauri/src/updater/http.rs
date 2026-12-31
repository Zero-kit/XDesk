use std::fs;
use std::io::Write;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

#[cfg(target_os = "macos")]
use system_configuration::core_foundation::{
    base::CFType, dictionary::CFDictionary, number::CFNumber, string::CFString,
};

const MAX_UPDATE_LOG_BYTES: u64 = 512 * 1024;

fn has_proxy_env() -> bool {
    [
        "HTTPS_PROXY",
        "https_proxy",
        "HTTP_PROXY",
        "http_proxy",
        "ALL_PROXY",
        "all_proxy",
    ]
    .iter()
    .any(|k| {
        std::env::var(k)
            .map(|v| !v.trim().is_empty())
            .unwrap_or(false)
    })
}

#[cfg(target_os = "windows")]
fn detect_system_proxy() -> Option<String> {
    let settings = windows_registry::CURRENT_USER
        .open(r"Software\Microsoft\Windows\CurrentVersion\Internet Settings")
        .ok()?;
    if settings.get_u32("ProxyEnable").ok()? != 1 {
        return None;
    }
    windows_proxy_url(&settings.get_string("ProxyServer").ok()?)
}

#[cfg(any(target_os = "windows", test))]
fn windows_proxy_url(raw: &str) -> Option<String> {
    let raw = raw.trim();
    let (endpoint, default_scheme) = if raw.contains('=') {
        let mut https_ep = None;
        let mut http_ep = None;
        let mut socks_ep = None;
        for part in raw.split(';') {
            let Some((kind, value)) = part.split_once('=') else { continue; };
            let endpoint = value.trim();
            if endpoint.is_empty() {
                continue;
            }
            match kind.trim() {
                "https" => https_ep = Some((endpoint, "http")),
                "http" => http_ep = Some((endpoint, "http")),
                "socks" => socks_ep = Some((endpoint, "socks5")),
                _ => {}
            }
        }
        https_ep.or(http_ep).or(socks_ep)?
    } else {
        (raw, "http")
    };
    if endpoint.is_empty() {
        return None;
    }
    Some(if endpoint.contains("://") {
        endpoint.to_owned()
    } else {
        format!("{default_scheme}://{endpoint}")
    })
}

#[cfg(target_os = "macos")]
fn detect_system_proxy() -> Option<String> {
    let store = system_configuration::dynamic_store::SCDynamicStoreBuilder::new("XDesk").build()?;
    macos_proxy_url(&store.get_proxies()?)
}

#[cfg(target_os = "macos")]
fn macos_proxy_url(settings: &CFDictionary<CFString, CFType>) -> Option<String> {
    let number = |key: &str| {
        settings
            .find(CFString::new(key))?
            .downcast::<CFNumber>()?
            .to_i32()
    };
    [
        ("HTTPSEnable", "HTTPSProxy", "HTTPSPort", "http"),
        ("HTTPEnable", "HTTPProxy", "HTTPPort", "http"),
        ("SOCKSEnable", "SOCKSProxy", "SOCKSPort", "socks5"),
    ]
    .into_iter()
    .filter(|(enabled, _, _, _)| number(enabled) == Some(1))
    .find_map(|(_, host, port, scheme)| {
        let host = settings.find(CFString::new(host))?.downcast::<CFString>()?.to_string();
        let host = host.trim();
        let port = u16::try_from(number(port)?).ok().filter(|&port| port != 0)?;
        if host.is_empty() {
            return None;
        }
        Some(if host.parse::<std::net::Ipv6Addr>().is_ok() {
            format!("{scheme}://[{host}]:{port}")
        } else {
            format!("{scheme}://{host}:{port}")
        })
    })
}

#[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
fn detect_system_proxy() -> Option<String> {
    None
}

pub(super) fn update_log(message: &str) {
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    let state = crate::host_manager::HostProcessManager::state_dir();
    if !state.is_absolute() { return; }
    let mut dirs = fs::DirBuilder::new();
    #[cfg(unix)]
    {
        use std::os::unix::fs::DirBuilderExt;
        dirs.mode(0o700);
    }
    if dirs.recursive(true).create(&state).is_err()
        || !fs::symlink_metadata(&state).is_ok_and(|m| m.is_dir()) {
        return;
    }
    let path = state.join("update.log");
    if fs::symlink_metadata(&path).is_ok_and(|m| !m.is_file()) {
        return;
    }
    let truncate = fs::metadata(&path)
        .map(|m| m.len() > MAX_UPDATE_LOG_BYTES)
        .unwrap_or(false);
    let mut opts = fs::OpenOptions::new();
    opts.create(true).write(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        opts.mode(0o600).custom_flags(rustix::fs::OFlags::NOFOLLOW.bits() as i32);
    }
    if truncate {
        opts.truncate(true);
    } else {
        opts.append(true);
    }
    if let Ok(mut file) = opts.open(path) {
        let _ = writeln!(
            file,
            "[{}] [pid={}] {}",
            now.as_secs(),
            std::process::id(),
            message
        );
    }
}

fn build_agent(connect_secs: u64, read_secs: u64) -> Result<(ureq::Agent, &'static str), String> {
    build_http_agent(connect_secs, read_secs, false, false)
}

pub(super) fn receipt_agent(local_bridge: bool) -> Result<ureq::Agent, String> {
    build_http_agent(5, 8, true, local_bridge).map(|(agent, _)| agent)
}

fn build_http_agent(
    connect_secs: u64,
    read_secs: u64,
    receipt: bool,
    local_bridge: bool,
) -> Result<(ureq::Agent, &'static str), String> {
    use ureq::tls::{RootCerts, TlsConfig, TlsProvider};

    let tls_config = TlsConfig::builder()
        .provider(TlsProvider::NativeTls)
        .root_certs(RootCerts::PlatformVerifier)
        .build();

    let mut builder = ureq::Agent::config_builder()
        .timeout_connect(Some(Duration::from_secs(connect_secs)))
        .timeout_per_read(Some(Duration::from_secs(read_secs)))
        .user_agent(format!("XDesk-Desktop/{}", env!("CARGO_PKG_VERSION")))
        .tls_config(tls_config);
    if receipt {
        builder = builder.max_redirects(0).timeout_global(Some(Duration::from_secs(read_secs)));
    }
    let proxy_label = if local_bridge {
        builder = builder.proxy(None);
        "pinned"
    } else if has_proxy_env() {
        "env"
    } else if let Some(proxy_url) = detect_system_proxy() {
        let proxy = ureq::Proxy::new(&proxy_url).map_err(|_| {
            crate::i18n::text("系统代理地址无效", "Invalid system proxy address").to_string()
        })?;
        builder = builder.proxy(Some(proxy));
        "system"
    } else {
        "default"
    };
    Ok((builder.build().into(), proxy_label))
}

pub(super) fn get_response(
    stage: &str,
    url: &str,
    connect_secs: u64,
    read_secs: u64,
) -> Result<ureq::http::Response<ureq::Body>, String> {
    let (agent, proxy) = build_agent(connect_secs, read_secs)?;
    let start = Instant::now();
    let mut req = agent.get(url);
    if url.starts_with("https://api.github.com/") {
        req = req.header("Accept", "application/vnd.github+json");
    }
    match req.call() {
        Ok(resp) => {
            update_log(&format!(
                "{stage} proxy={proxy} elapsed_ms={} http={}",
                start.elapsed().as_millis(),
                resp.status()
            ));
            Ok(resp)
        }
        Err(ureq::Error::StatusCode(code)) => {
            update_log(&format!(
                "{stage} proxy={proxy} elapsed_ms={} http={code}",
                start.elapsed().as_millis()
            ));
            Err(localized_format!(
                "请求失败 (HTTP {code})",
                "Request failed (HTTP {code})"
            ))
        }
        Err(t) => {
            update_log(&format!(
                "{stage} proxy={proxy} elapsed_ms={} transport error",
                start.elapsed().as_millis()
            ));
            Err(localized_format!(
                "网络请求失败: {t}",
                "Network request failed: {t}"
            ))
        }
    }
}

pub(super) fn get_text(
    stage: &str,
    url: &str,
    connect_secs: u64,
    read_secs: u64,
) -> Result<String, String> {
    let resp = get_response(stage, url, connect_secs, read_secs)?;
    resp.into_body().read_to_string().map_err(|e| {
        localized_format!("读取响应内容失败: {e}", "Could not read response body: {e}")
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read};
    use std::net::TcpListener;

    #[test]
    fn explicit_https_proxy_is_supported() {
        let secure = windows_proxy_url("http=plain.example:8080;https=https://secure.example:443").unwrap();
        assert_eq!(secure, "https://secure.example:443");
        assert_eq!(ureq::Proxy::new(&secure).unwrap().protocol(), ureq::ProxyProtocol::Https);
        assert_eq!(windows_proxy_url("https=plain.example:8080").as_deref(), Some("http://plain.example:8080"));
        assert_eq!(windows_proxy_url("socks=socks5://local.example:1080").as_deref(), Some("socks5://local.example:1080"));
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn macos_system_proxy_preserves_https_http_and_socks_priority() {
        use system_configuration::core_foundation::base::TCFType;

        let settings = |https_enabled, http_port| {
            CFDictionary::from_CFType_pairs(&[
                (CFString::new("HTTPSEnable"), CFNumber::from(https_enabled).as_CFType()),
                (CFString::new("HTTPSProxy"), CFString::new("secure.example").as_CFType()),
                (CFString::new("HTTPSPort"), CFNumber::from(8443).as_CFType()),
                (CFString::new("HTTPEnable"), CFNumber::from(1).as_CFType()),
                (CFString::new("HTTPProxy"), CFString::new("plain.example").as_CFType()),
                (CFString::new("HTTPPort"), CFNumber::from(http_port).as_CFType()),
                (CFString::new("SOCKSEnable"), CFNumber::from(1).as_CFType()),
                (CFString::new("SOCKSProxy"), CFString::new("::1").as_CFType()),
                (CFString::new("SOCKSPort"), CFNumber::from(1080).as_CFType()),
            ])
        };
        assert_eq!(macos_proxy_url(&settings(1, 8080)).as_deref(), Some("http://secure.example:8443"));
        assert_eq!(macos_proxy_url(&settings(0, 8080)).as_deref(), Some("http://plain.example:8080"));
        assert_eq!(macos_proxy_url(&settings(0, 0)).as_deref(), Some("socks5://[::1]:1080"));
    }

    #[test]
    fn updater_uses_the_environment_proxy() {
        const WORKER: &str = "XDESK_UPDATE_PROXY_TEST_WORKER";
        if let Ok(scheme) = std::env::var(WORKER) {
            let (agent, label) = build_agent(2, 2).unwrap();
            assert_eq!(label, "env");
            let result = agent.get("http://127.0.0.1:1/update").call();
            if scheme == "https" {
                assert!(result.is_err(), "the probe does not provide a trusted TLS peer");
            } else {
                assert_eq!(result.unwrap().into_body().read_to_string().unwrap(), "proxied");
            }
            return;
        }

        for scheme in ["http", "https"] {
            probe_environment_proxy(WORKER, scheme);
        }
    }

    fn probe_environment_proxy(worker: &str, scheme: &str) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let address = listener.local_addr().unwrap();
        listener.set_nonblocking(true).unwrap();
        let mut child = std::process::Command::new(std::env::current_exe().unwrap())
            .args(["--exact", "updater::http::tests::updater_uses_the_environment_proxy"])
            .env(worker, scheme)
            .env_remove("ALL_PROXY")
            .env_remove("all_proxy")
            .env_remove("NO_PROXY")
            .env_remove("no_proxy")
            .env("HTTPS_PROXY", format!("{scheme}://{address}"))
            .spawn()
            .unwrap();
        let end = Instant::now() + Duration::from_secs(5);
        let mut connection = loop {
            match listener.accept() {
                Ok((connection, _)) => break connection,
                Err(e) if e.kind() == std::io::ErrorKind::WouldBlock && Instant::now() < end => {
                    if let Some(status) = child.try_wait().unwrap() {
                        panic!("proxy test subprocess exited before connecting: {status}");
                    }
                    std::thread::sleep(Duration::from_millis(10));
                }
                Err(e) => {
                    let _ = child.kill();
                    let _ = child.wait();
                    panic!("proxy test did not receive a connection: {e}");
                }
            }
        };
        connection.set_nonblocking(false).unwrap();
        connection.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
        if scheme == "https" {
            let mut record_type = [0];
            connection.read_exact(&mut record_type).unwrap();
            assert_eq!(record_type, [0x16], "expected a TLS handshake before writing CONNECT");
            drop(connection);
            assert!(child.wait().unwrap().success());
            return;
        }
        let mut reader = BufReader::new(connection.try_clone().unwrap());
        let mut read_request = |prefix: &str| {
            let mut line = String::new();
            reader.read_line(&mut line).unwrap();
            assert!(line.starts_with(prefix), "unexpected request: {line}");
            loop {
                line.clear();
                if reader.read_line(&mut line).unwrap() == 0 || line == "\r\n" {
                    break;
                }
            }
        };
        read_request("CONNECT 127.0.0.1:1 ");
        connection.write_all(b"HTTP/1.1 200 Connection Established\r\n\r\n").unwrap();
        read_request("GET /update ");
        connection.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\nproxied").unwrap();
        assert!(child.wait().unwrap().success());
    }

    #[test]
    fn receipt_agent_builds_with_and_without_local_bridge() {
        assert!(receipt_agent(false).is_ok());
        assert!(receipt_agent(true).is_ok());
        assert!(build_agent(5, 8).is_ok());
    }
}
