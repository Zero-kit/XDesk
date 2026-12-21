use std::fs;
use std::io::Write;
use std::process::Command;
use std::time::{Instant, SystemTime, UNIX_EPOCH};
#[cfg(target_os = "windows")]
use super::CREATE_NO_WINDOW;
#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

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
fn reg_query_value(subkey: &str, value_name: &str) -> Option<String> {
    let mut cmd = Command::new("reg");
    cmd.creation_flags(CREATE_NO_WINDOW);
    let out = cmd
        .args(["query", subkey, "/v", value_name])
        .output()
        .ok()?;
    if !out.status.success() {
        return None;
    }
    let text = String::from_utf8_lossy(&out.stdout);
    for line in text.lines() {
        let trimmed = line.trim();
        if trimmed.starts_with(value_name) {
            let parts: Vec<&str> = trimmed.split_whitespace().collect();
            if parts.len() >= 3 {
                return Some(parts[2..].join(" "));
            }
        }
    }
    None
}

#[cfg(target_os = "windows")]
fn detect_system_proxy() -> Option<String> {
    if has_proxy_env() {
        return None;
    }
    let subkey = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings";
    let enabled = reg_query_value(subkey, "ProxyEnable")?;
    if enabled != "0x1" && enabled != "1" {
        return None;
    }
    let raw = reg_query_value(subkey, "ProxyServer")?.trim().to_string();
    if raw.is_empty() {
        return None;
    }
    let chosen = if raw.contains('=') {
        let mut https_ep = None;
        let mut http_ep = None;
        let mut socks_ep = None;
        for part in raw.split(';') {
            let p = part.trim();
            if let Some(v) = p.strip_prefix("https=") {
                https_ep = Some(v.trim().to_string());
            } else if let Some(v) = p.strip_prefix("http=") {
                http_ep = Some(v.trim().to_string());
            } else if let Some(v) = p.strip_prefix("socks=") {
                socks_ep = Some(format!("socks5h://{}", v.trim()));
            }
        }
        https_ep.or(http_ep).or(socks_ep)?
    } else {
        raw
    };
    if chosen.contains("://") {
        Some(chosen)
    } else {
        Some(format!("http://{chosen}"))
    }
}

#[cfg(target_os = "macos")]
fn detect_system_proxy() -> Option<String> {
    if has_proxy_env() {
        return None;
    }
    let out = Command::new("scutil").arg("--proxy").output().ok()?;
    if !out.status.success() {
        return None;
    }
    let text = String::from_utf8_lossy(&out.stdout);
    let mut map = std::collections::HashMap::new();
    for line in text.lines() {
        let trimmed = line.trim();
        if let Some((k, v)) = trimmed.split_once(':') {
            map.insert(k.trim().to_string(), v.trim().to_string());
        }
    }
    if map.get("HTTPSEnable").map(|v| v == "1").unwrap_or(false) {
        if let (Some(h), Some(p)) = (map.get("HTTPSProxy"), map.get("HTTPSPort")) {
            if !h.is_empty() && !p.is_empty() {
                return Some(format!("http://{h}:{p}"));
            }
        }
    }
    if map.get("HTTPEnable").map(|v| v == "1").unwrap_or(false) {
        if let (Some(h), Some(p)) = (map.get("HTTPProxy"), map.get("HTTPPort")) {
            if !h.is_empty() && !p.is_empty() {
                return Some(format!("http://{h}:{p}"));
            }
        }
    }
    if map.get("SOCKSEnable").map(|v| v == "1").unwrap_or(false) {
        if let (Some(h), Some(p)) = (map.get("SOCKSProxy"), map.get("SOCKSPort")) {
            if !h.is_empty() && !p.is_empty() {
                return Some(format!("socks5h://{h}:{p}"));
            }
        }
    }
    None
}

#[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
fn detect_system_proxy() -> Option<String> {
    None
}

pub(super) fn curl_binary() -> Command {
    #[cfg(target_os = "windows")]
    let cmd = {
        let mut c = Command::new("curl.exe");
        c.creation_flags(CREATE_NO_WINDOW);

        c
    };
    #[cfg(not(target_os = "windows"))]
    let cmd = Command::new("curl");
    cmd
}

pub(super) fn new_curl_command() -> Command {
    let mut cmd = curl_binary();
    #[cfg(target_os = "windows")]
    cmd.arg("--ssl-no-revoke");

    if let Some(proxy) = detect_system_proxy() {
        cmd.args(["-x", &proxy]);
    }
    cmd
}

pub(super) fn truncate_stderr(bytes: &[u8]) -> String {
    let text = String::from_utf8_lossy(bytes);
    let compact: String = text
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty())
        .collect::<Vec<_>>()
        .join(" ");
    let mut out = compact.chars().take(180).collect::<String>();
    if compact.chars().count() > 180 {
        out.push_str("...");
    }
    out
}

pub(super) fn update_log(message: &str) {
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default();
    if let Ok(mut file) = fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(std::env::temp_dir().join("xdesk-update.log"))
    {
        let _ = writeln!(
            file,
            "[{}] [pid={}] {}",
            now.as_secs(),
            std::process::id(),
            message
        );
    }
}

pub(super) fn run_curl(stage: &str, cmd: &mut Command) -> std::io::Result<std::process::Output> {
    let proxy = if cmd.get_args().any(|a| a == "-x") {
        "system"
    } else if has_proxy_env() {
        "env"
    } else {
        "default"
    };
    let start = Instant::now();
    let result = cmd.output();
    // Avoid logging raw arguments or stderr, which can contain proxy credentials.
    let status = match &result {
        Ok(out) => {
            let code = out.status.code().unwrap_or(-1);
            let reason = match code {
                0 => "ok",
                5 => "proxy DNS",
                6 => "DNS",
                7 => "connect",
                22 => "HTTP error",
                28 => "timeout",
                35 => "TLS handshake",
                43 => "bad argument",
                60 => "certificate",
                _ => "curl error",
            };
            let mut detail = format!("exit={code} {reason}");
            if stage == "releases/latest" {
                for line in String::from_utf8_lossy(&out.stdout).lines() {
                    if line.starts_with("HTTP/") {
                        if let Some(status) = line
                            .split_whitespace()
                            .nth(1)
                            .and_then(|v| v.parse::<u16>().ok())
                        {
                            detail.push_str(&format!(" http={status}"));
                        }
                    }
                }
            }
            detail
        }
        Err(err) => format!("spawn error={err}"),
    };
    update_log(&format!(
        "{stage} proxy={proxy} elapsed_ms={} {status}",
        start.elapsed().as_millis()
    ));
    result
}
