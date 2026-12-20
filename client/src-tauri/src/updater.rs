use serde::Serialize;
use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

const GITHUB_REPO: &str = "Zero-kit/XDesk";

#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x08000000;

#[derive(Serialize)]
pub struct ReleaseAssetInfo {
    pub name: String,
    pub download_url: String,
    pub updated_at: String,
}

#[derive(Serialize)]
pub struct LatestReleaseInfo {
    pub tag_name: String,
    pub release_url: String,
    pub assets: Vec<ReleaseAssetInfo>,
}

#[derive(Clone, Serialize)]
pub struct UpdateProgress {
    pub stage: String,
    pub downloaded: u64,
    pub total: u64,
    pub pct: i32,
}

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

fn curl_binary() -> Command {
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

fn new_curl_command() -> Command {
    let mut cmd = curl_binary();
    #[cfg(target_os = "windows")]
    cmd.arg("--ssl-no-revoke");

    if let Some(proxy) = detect_system_proxy() {
        cmd.args(["-x", &proxy]);
    }
    cmd
}

fn truncate_stderr(bytes: &[u8]) -> String {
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

fn update_log(message: &str) {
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

fn run_curl(stage: &str, cmd: &mut Command) -> std::io::Result<std::process::Output> {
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

// curl 8.8.0 with Schannel can fail with exit 43 when using --write-out.
fn release_tag(headers: &str) -> Option<&str> {
    headers.lines().rev().find_map(|line| {
        let (key, value) = line.split_once(':')?;
        if !key.eq_ignore_ascii_case("location") {
            return None;
        }
        let value = value.trim();
        let path = value.strip_prefix("https://github.com").unwrap_or(value);
        let tag_prefix = format!("/{GITHUB_REPO}/releases/tag/");
        let tag = path
            .strip_prefix(&tag_prefix)?
            .split(['?', '#', '/'])
            .next()?;
        (!tag.is_empty()).then_some(tag)
    })
}

#[test]
fn parses_release_redirect() {
    let headers = "HTTP/2 302\r\nlocation: https://github.com/Zero-kit/XDesk/releases/tag/v1.2.3?x=1\r\nHTTP/2 200";
    assert_eq!(release_tag(headers), Some("v1.2.3"));
    assert_eq!(
        release_tag("Location: /Zero-kit/XDesk/releases/tag/v2"),
        Some("v2")
    );
    assert_eq!(
        release_tag("Location: https://example.org/Zero-kit/XDesk/releases/tag/v2"),
        None
    );
    assert_eq!(release_tag("HTTP/2 200"), None);
}

pub fn check_latest_release() -> Result<LatestReleaseInfo, String> {
    if let Ok(out) = curl_binary().arg("--version").output() {
        let text = String::from_utf8_lossy(&out.stdout);
        update_log(&format!(
            "check client={} {}",
            env!("CARGO_PKG_VERSION"),
            text.lines().next().unwrap_or("curl unknown")
        ));
    }
    let head_out = run_curl(
        "releases/latest",
        new_curl_command().args([
            "-fsSLI",
            "--retry",
            "2",
            "--retry-delay",
            "1",
            "--connect-timeout",
            "10",
            "--max-time",
            "15",
            &format!("https://github.com/{GITHUB_REPO}/releases/latest"),
        ]),
    )
    .map_err(|e| format!("检查更新启动 curl 失败: {e}"))?;

    if !head_out.status.success() {
        let err_detail = truncate_stderr(&head_out.stderr);
        if err_detail.is_empty() {
            return Err(format!(
                "获取最新版本失败 (exit {:?})",
                head_out.status.code()
            ));
        }
        return Err(format!(
            "获取最新版本失败 (exit {:?}): {err_detail}",
            head_out.status.code()
        ));
    }

    let headers = String::from_utf8_lossy(&head_out.stdout);
    let tag_name = release_tag(&headers)
        .ok_or_else(|| {
            update_log("releases/latest missing release redirect");
            "未找到 GitHub Release 版本重定向".to_string()
        })?
        .to_owned();
    let final_url = format!("https://github.com/{GITHUB_REPO}/releases/tag/{tag_name}");

    let assets_url =
        format!("https://github.com/{GITHUB_REPO}/releases/expanded_assets/{tag_name}");
    let html_out = run_curl(
        "expanded_assets",
        new_curl_command().args([
            "-fsSL",
            "--retry",
            "2",
            "--retry-delay",
            "1",
            "--connect-timeout",
            "10",
            "--max-time",
            "15",
            &assets_url,
        ]),
    )
    .map_err(|e| format!("获取安装包列表失败: {e}"))?;

    if !html_out.status.success() {
        let err_detail = truncate_stderr(&html_out.stderr);
        if err_detail.is_empty() {
            return Err(format!(
                "读取安装包列表失败 (exit {:?})",
                html_out.status.code()
            ));
        }
        return Err(format!(
            "读取安装包列表失败 (exit {:?}): {err_detail}",
            html_out.status.code()
        ));
    }

    let html = String::from_utf8_lossy(&html_out.stdout);
    let prefix = format!("/{GITHUB_REPO}/releases/download/");
    let mut assets = Vec::new();
    let mut cursor = 0;

    while let Some(rel_idx) = html[cursor..].find(&prefix) {
        let abs_start = cursor + rel_idx;
        let after_start = &html[abs_start..];
        let end_quote = match after_start.find('"') {
            Some(q) => q,
            None => break,
        };
        let href = &after_start[..end_quote];
        let filename = href.rsplit('/').next().unwrap_or("").trim().to_string();

        let next_href_rel = after_start[end_quote..]
            .find(&prefix)
            .map(|n| end_quote + n)
            .unwrap_or(after_start.len().min(end_quote + 1500));
        let window = &after_start[end_quote..next_href_rel];
        let updated_at = window
            .find("datetime=\"")
            .and_then(|dt_idx| {
                let rest = &window[dt_idx + "datetime=\"".len()..];
                rest.find('"').map(|q| rest[..q].to_string())
            })
            .unwrap_or_default();

        if !filename.is_empty() {
            assets.push(ReleaseAssetInfo {
                name: filename,
                download_url: format!("https://github.com{href}"),
                updated_at,
            });
        }
        cursor = abs_start + end_quote;
    }

    update_log(&format!("check tag={tag_name} assets={}", assets.len()));
    Ok(LatestReleaseInfo {
        tag_name,
        release_url: final_url,
        assets,
    })
}

fn installer_filename(url: &str) -> String {
    let base = url.split('?').next().unwrap_or(url);
    let name = base.rsplit('/').next().unwrap_or("");
    let sanitized: String = name
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '.' || *c == '-' || *c == '_')
        .collect();
    if sanitized.is_empty() {
        #[cfg(target_os = "windows")]
        return "xdesk-update-setup.exe".to_string();
        #[cfg(target_os = "macos")]
        return "xdesk-update.dmg".to_string();
        #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
        return "xdesk-update.bin".to_string();
    }
    format!("xdesk-update-{sanitized}")
}

fn probe_content_length(url: &str) -> u64 {
    let Ok(out) = new_curl_command()
        .args([
            "-fsSLI",
            "--connect-timeout",
            "5",
            "--max-time",
            "8",
            url,
        ])
        .output()
    else {
        return 0;
    };
    if !out.status.success() {
        return 0;
    }
    let text = String::from_utf8_lossy(&out.stdout);
    text.lines()
        .rev()
        .find_map(|line| {
            let (k, v) = line.split_once(':')?;
            if k.trim().eq_ignore_ascii_case("content-length") {
                v.trim().parse::<u64>().ok()
            } else {
                None
            }
        })
        .unwrap_or(0)
}

pub fn download_update_with_progress<F>(url: &str, mut on_progress: F) -> Result<PathBuf, String>
where
    F: FnMut(UpdateProgress),
{
    let clean = url.trim();
    let allowed_prefix = format!("https://github.com/{GITHUB_REPO}/releases/download/");
    if !clean.starts_with(&allowed_prefix) {
        return Err("更新地址必须是官方 GitHub Release HTTPS 链接".to_string());
    }
    let clean_base = clean.split('?').next().unwrap_or(clean);
    let url_file_lower = clean_base
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    if url_file_lower.contains("xdesk-host")
        || url_file_lower.contains("xdesk-server")
        || url_file_lower.contains("xdesk-viewer")
    {
        return Err("更新地址指向非桌面端安装包组件".to_string());
    }

    let dest = std::env::temp_dir().join(installer_filename(clean));
    let _ = fs::remove_file(&dest);

    let total = probe_content_length(clean);
    on_progress(UpdateProgress {
        stage: "downloading".to_string(),
        downloaded: 0,
        total,
        pct: if total > 0 { 0 } else { -1 },
    });

    let start = Instant::now();
    let mut cmd = new_curl_command();
    let mut child = cmd
        .args([
            "-fsSL",
            "--connect-timeout",
            "15",
            "--max-time",
            "240",
            "-o",
        ])
        .arg(&dest)
        .arg(clean)
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::piped())
        .spawn()
        .map_err(|e| format!("下载启动失败: {e}"))?;

    let mut last_bytes = 0u64;
    let status = loop {
        match child.try_wait() {
            Ok(Some(st)) => break st,
            Ok(None) => {
                let cur = fs::metadata(&dest).map(|m| m.len()).unwrap_or(0);
                if cur != last_bytes {
                    last_bytes = cur;
                    let pct = if total > 0 {
                        ((cur.saturating_mul(100)) / total).min(100) as i32
                    } else {
                        -1
                    };
                    on_progress(UpdateProgress {
                        stage: "downloading".to_string(),
                        downloaded: cur,
                        total,
                        pct,
                    });
                }
                std::thread::sleep(std::time::Duration::from_millis(120));
            }
            Err(e) => {
                let _ = child.kill();
                let _ = fs::remove_file(&dest);
                return Err(format!("等待下载进程失败: {e}"));
            }
        }
    };

    let mut stderr_buf = Vec::new();
    if let Some(mut se) = child.stderr.take() {
        let _ = se.read_to_end(&mut stderr_buf);
    }
    update_log(&format!(
        "download elapsed_ms={} exit={:?}",
        start.elapsed().as_millis(),
        status.code()
    ));

    if !status.success() {
        let _ = fs::remove_file(&dest);
        let err_detail = truncate_stderr(&stderr_buf);
        if err_detail.is_empty() {
            return Err(format!("下载失败 (exit {:?})", status.code()));
        }
        return Err(format!("下载失败 (exit {:?}): {err_detail}", status.code()));
    }

    let meta = fs::metadata(&dest).map_err(|e| format!("读取安装包失败: {e}"))?;
    if meta.len() < 100 * 1024 {
        let _ = fs::remove_file(&dest);
        return Err("下载的安装包大小异常，已取消安装".to_string());
    }

    let final_size = meta.len();
    on_progress(UpdateProgress {
        stage: "verifying".to_string(),
        downloaded: final_size,
        total: if total > 0 { total } else { final_size },
        pct: 100,
    });

    let mut header = [0u8; 16];
    let n = fs::File::open(&dest)
        .and_then(|mut f| f.read(&mut header))
        .map_err(|e| format!("校验安装包文件头失败: {e}"))?;
    let head_slice = &header[..n];
    let head_text = String::from_utf8_lossy(head_slice)
        .trim_start()
        .to_ascii_lowercase();
    if head_text.starts_with("<!doctype") || head_text.starts_with("<html") {
        let _ = fs::remove_file(&dest);
        return Err("下载内容为网页而非安装包，已取消安装".to_string());
    }
    #[cfg(target_os = "windows")]
    {
        if url_file_lower.ends_with(".exe") && !(n >= 2 && &head_slice[..2] == b"MZ") {
            let _ = fs::remove_file(&dest);
            return Err("EXE 安装包文件头校验失败，已取消安装".to_string());
        }
        if url_file_lower.ends_with(".msi")
            && !(n >= 4 && head_slice[..4] == [0xD0, 0xCF, 0x11, 0xE0])
        {
            let _ = fs::remove_file(&dest);
            return Err("MSI 安装包文件头校验失败，已取消安装".to_string());
        }
    }

    verify_release_sha256(clean_base, &dest)?;

    on_progress(UpdateProgress {
        stage: "installing".to_string(),
        downloaded: final_size,
        total: if total > 0 { total } else { final_size },
        pct: 100,
    });

    Ok(dest)
}

pub fn download_update(url: &str) -> Result<PathBuf, String> {
    download_update_with_progress(url, |_| {})
}

fn compute_file_sha256(path: &Path) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    let out = Command::new("shasum")
        .args(["-a", "256"])
        .arg(path)
        .output()
        .map_err(|e| format!("调用 shasum 失败: {e}"))?;

    #[cfg(target_os = "linux")]
    let out = Command::new("sha256sum")
        .arg(path)
        .output()
        .map_err(|e| format!("调用 sha256sum 失败: {e}"))?;

    #[cfg(target_os = "windows")]
    let out = {
        let mut c = Command::new("certutil");
        c.creation_flags(CREATE_NO_WINDOW);
        c.args(["-hashfile"]).arg(path).arg("SHA256").output()
            .map_err(|e| format!("调用 certutil 失败: {e}"))?
    };

    if !out.status.success() {
        return Err(format!("计算 SHA-256 失败 (exit {:?})", out.status.code()));
    }
    let stdout = String::from_utf8_lossy(&out.stdout);
    for token in stdout.split_whitespace() {
        let cleaned = token.trim();
        if cleaned.len() == 64 && cleaned.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Ok(cleaned.to_ascii_lowercase());
        }
    }
    Err("未能解析安装包 SHA-256 摘要".to_string())
}

fn verify_release_sha256(download_url: &str, dest: &Path) -> Result<(), String> {
    let Some((dir_url, raw_name)) = download_url.rsplit_once('/') else {
        let _ = fs::remove_file(dest);
        return Err("无效的安装包下载地址，无法校验 SHA-256".to_string());
    };
    let target_os = if cfg!(target_os = "windows") {
        "windows"
    } else if cfg!(target_os = "macos") {
        "macos"
    } else {
        "linux"
    };
    let sums_url = format!("{dir_url}/SHA256SUMS-{target_os}.txt");
    let out = run_curl(
        "checksums",
        new_curl_command().args([
            "-fsSL",
            "--connect-timeout",
            "8",
            "--max-time",
            "15",
            &sums_url,
        ]),
    )
    .map_err(|e| {
        let _ = fs::remove_file(dest);
        format!("拉取 SHA-256 校验文件失败，已取消安装: {e}")
    })?;
    if !out.status.success() {
        let _ = fs::remove_file(dest);
        update_log(&format!("sha256 fetch failed file={raw_name} exit={:?}", out.status.code()));
        return Err("未获取到安装包 SHA-256 校验文件，已取消安装".to_string());
    }
    let body = String::from_utf8_lossy(&out.stdout);
    let expected = body.lines().find_map(|line| {
        let mut parts = line.split_whitespace();
        let hash = parts.next()?;
        let name = parts.next()?.trim_start_matches('*');
        if hash.len() == 64 && name.eq_ignore_ascii_case(raw_name) {
            Some(hash.to_ascii_lowercase())
        } else {
            None
        }
    });
    let Some(expected_hash) = expected else {
        let _ = fs::remove_file(dest);
        update_log(&format!("sha256 entry missing file={raw_name}"));
        return Err("校验文件中缺少该安装包的 SHA-256 记录，已取消安装".to_string());
    };
    let actual_hash = compute_file_sha256(dest).inspect_err(|_| {
        let _ = fs::remove_file(dest);
    })?;
    if actual_hash != expected_hash {
        let _ = fs::remove_file(dest);
        update_log(&format!(
            "sha256 mismatch file={raw_name} expected={expected_hash} actual={actual_hash}"
        ));
        return Err("安装包 SHA-256 校验不匹配，已取消安装".to_string());
    }
    update_log(&format!("sha256 verified file={raw_name}"));
    Ok(())
}

#[cfg(target_os = "windows")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    use std::process::Stdio;

    let inst_str = installer.to_string_lossy();
    let exe_str = current_exe.to_string_lossy();
    let is_msi = inst_str.to_ascii_lowercase().ends_with(".msi");

    let install_line = if is_msi {
        format!("start /wait \"\" msiexec /i \"{inst_str}\" /qn /norestart")
    } else {
        format!("start /wait \"\" \"{inst_str}\" /S")
    };

    let bat_path = std::env::temp_dir().join("xdesk-apply-update.cmd");
    let log_path = std::env::temp_dir().join("xdesk-update.log");
    let log_str = log_path.to_string_lossy();
    // Do NOT pass /T when killing xdesk-client.exe, otherwise cmd.exe kills itself
    // if the parent process is still exiting when the timer expires.
    let script = format!(
        "@echo off\r\n\
chcp 65001 >nul\r\n\
echo [%date% %time%] update started >> \"{log_str}\"\r\n\
ping -n 3 127.0.0.1 >nul\r\n\
set \"SVC_WAS_RUNNING=0\"\r\n\
sc query XDeskHostService 2>nul | find /I \"RUNNING\" >nul && set \"SVC_WAS_RUNNING=1\"\r\n\
if \"%SVC_WAS_RUNNING%\"==\"1\" (\r\n\
  sc stop XDeskHostService >> \"{log_str}\" 2>&1\r\n\
  ping -n 2 127.0.0.1 >nul\r\n\
)\r\n\
taskkill /F /T /IM xdesk-host.exe >> \"{log_str}\" 2>&1\r\n\
taskkill /F /IM xdesk-viewer.exe >> \"{log_str}\" 2>&1\r\n\
taskkill /F /IM ffmpeg.exe >> \"{log_str}\" 2>&1\r\n\
taskkill /F /IM xdesk-client.exe >> \"{log_str}\" 2>&1\r\n\
ping -n 2 127.0.0.1 >nul\r\n\
{install_line}\r\n\
set \"INSTALL_RC=%ERRORLEVEL%\"\r\n\
echo [%date% %time%] installer exit code=%INSTALL_RC% >> \"{log_str}\"\r\n\
if \"%INSTALL_RC%\"==\"0\" (\r\n\
  del /f /q \"{inst_str}\" >nul 2>&1\r\n\
)\r\n\
if \"%SVC_WAS_RUNNING%\"==\"1\" (\r\n\
  sc start XDeskHostService >> \"{log_str}\" 2>&1\r\n\
)\r\n\
start \"\" \"{exe_str}\"\r\n\
del /f /q \"%~f0\" >nul 2>&1\r\n"
    );
    fs::write(&bat_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;

    Command::new("cmd")
        .args(["/C", &bat_path.to_string_lossy()])
        .creation_flags(CREATE_NO_WINDOW)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| format!("启动静默安装失败: {e}"))?;
    Ok(())
}

#[cfg(target_os = "macos")]
fn sh_quote(s: &str) -> String {
    format!("'{}'", s.replace('\'', "'\\''"))
}

#[cfg(target_os = "macos")]
fn resolve_macos_app_bundle(current_exe: &Path) -> PathBuf {
    for anc in current_exe.ancestors() {
        if anc.extension().and_then(|e| e.to_str()) == Some("app") {
            return anc.to_path_buf();
        }
    }
    PathBuf::from("/Applications/XDesk.app")
}

#[cfg(target_os = "macos")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    let target_app = resolve_macos_app_bundle(current_exe);
    let dmg_q = sh_quote(&installer.to_string_lossy());
    let app_q = sh_quote(&target_app.to_string_lossy());
    let pid = std::process::id();
    let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");

    let script = format!(
        "#!/usr/bin/env bash\n\
set -u\n\
for _ in $(seq 1 20); do\n\
  kill -0 {pid} 2>/dev/null || break\n\
  sleep 0.25\n\
done\n\
DMG={dmg_q}\n\
TARGET_APP={app_q}\n\
NEW_APP=\"${{TARGET_APP}}.new\"\n\
BAK_APP=\"${{TARGET_APP}}.bak\"\n\
MNT=$(mktemp -d /tmp/xdesk-mnt.XXXXXX)\n\
if hdiutil attach -nobrowse -quiet -mountpoint \"$MNT\" \"$DMG\"; then\n\
  SRC_APP=$(find \"$MNT\" -maxdepth 2 -name '*.app' -print -quit)\n\
  if [ -n \"$SRC_APP\" ]; then\n\
    rm -rf \"$NEW_APP\" \"$BAK_APP\"\n\
    if ditto \"$SRC_APP\" \"$NEW_APP\"; then\n\
      xattr -dr com.apple.quarantine \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      if security find-identity -v -p codesigning 2>/dev/null | grep -q \"XDesk Local Sign\"; then\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-host\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-viewer\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      fi\n\
      if [ -e \"$TARGET_APP\" ]; then\n\
        mv \"$TARGET_APP\" \"$BAK_APP\" || true\n\
      fi\n\
      if mv \"$NEW_APP\" \"$TARGET_APP\"; then\n\
        rm -rf \"$BAK_APP\"\n\
      else\n\
        if [ -e \"$BAK_APP\" ] && [ ! -e \"$TARGET_APP\" ]; then\n\
          mv \"$BAK_APP\" \"$TARGET_APP\" || true\n\
        fi\n\
        rm -rf \"$NEW_APP\"\n\
      fi\n\
    else\n\
      rm -rf \"$NEW_APP\"\n\
    fi\n\
  fi\n\
  hdiutil detach \"$MNT\" -quiet || hdiutil detach \"$MNT\" -force -quiet || true\n\
fi\n\
rmdir \"$MNT\" 2>/dev/null || true\n\
rm -f \"$DMG\"\n\
open \"$TARGET_APP\"\n\
rm -f \"$0\"\n"
    );

    fs::write(&sh_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;
    Command::new("bash")
        .arg(&sh_path)
        .spawn()
        .map_err(|e| format!("启动更新脚本失败: {e}"))?;
    Ok(())
}

#[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
pub fn launch_silent_installer(installer: &Path, _current_exe: &Path) -> Result<(), String> {
    if let Ok(appimage) = std::env::var("APPIMAGE") {
        let inst_str = installer.to_string_lossy().to_string();
        if inst_str.ends_with(".AppImage") {
            let inst_q = format!("'{}'", inst_str.replace('\'', "'\\''"));
            let app_q = format!("'{}'", appimage.replace('\'', "'\\''"));
            let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");
            let script = format!(
                "#!/usr/bin/env sh\n\
set -u\n\
sleep 2\n\
chmod +x {inst_q} && mv -f {inst_q} {app_q} && {app_q} &\n\
rm -f \"$0\"\n"
            );
            fs::write(&sh_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;
            Command::new("sh")
                .arg(&sh_path)
                .spawn()
                .map_err(|e| format!("启动更新脚本失败: {e}"))?;
            return Ok(());
        }
    }
    Command::new("xdg-open")
        .arg(installer)
        .spawn()
        .map_err(|e| format!("打开安装包失败: {e}"))?;
    Ok(())
}
