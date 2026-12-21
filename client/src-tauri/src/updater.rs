mod http;
mod install;
mod verify;

use self::http::{curl_binary, new_curl_command, run_curl, truncate_stderr, update_log};
pub use self::install::launch_silent_installer;
use self::verify::verify_release_sha256;
use serde::Serialize;
use std::fs;
use std::io::Read;
use std::path::PathBuf;
use std::time::Instant;

use crate::product::GITHUB_REPO;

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
    let headers = format!("HTTP/2 302\r\nlocation: https://github.com/{GITHUB_REPO}/releases/tag/v1.2.3?x=1\r\nHTTP/2 200");
    assert_eq!(release_tag(&headers), Some("v1.2.3"));
    assert_eq!(
        release_tag(&format!("Location: /{GITHUB_REPO}/releases/tag/v2")),
        Some("v2")
    );
    assert_eq!(
        release_tag(&format!("Location: https://example.org/{GITHUB_REPO}/releases/tag/v2")),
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
    .map_err(|e| localized_format!("检查更新启动 curl 失败: {e}", "Could not start curl to check for updates: {e}"))?;

    if !head_out.status.success() {
        let err_detail = truncate_stderr(&head_out.stderr);
        if err_detail.is_empty() {
            return Err(localized_format!("获取最新版本失败 (exit {:?})", "Could not get latest version (exit {:?})",
                head_out.status.code()
            ));
        }
        return Err(localized_format!("获取最新版本失败 (exit {:?}): {err_detail}", "Could not get latest version (exit {:?}): {err_detail}",
            head_out.status.code()
        ));
    }

    let headers = String::from_utf8_lossy(&head_out.stdout);
    let tag_name = release_tag(&headers)
        .ok_or_else(|| {
            update_log("releases/latest missing release redirect");
            crate::i18n::text("未找到 GitHub Release 版本重定向", "GitHub Release redirect not found").to_string()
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
    .map_err(|e| localized_format!("获取安装包列表失败: {e}", "Could not get installer list: {e}"))?;

    if !html_out.status.success() {
        let err_detail = truncate_stderr(&html_out.stderr);
        if err_detail.is_empty() {
            return Err(localized_format!("读取安装包列表失败 (exit {:?})", "Could not read installer list (exit {:?})",
                html_out.status.code()
            ));
        }
        return Err(localized_format!("读取安装包列表失败 (exit {:?}): {err_detail}", "Could not read installer list (exit {:?}): {err_detail}",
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
        return Err(crate::i18n::text("更新地址必须是官方 GitHub Release HTTPS 链接", "Updates require an official GitHub Release HTTPS URL").to_string());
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
        return Err(crate::i18n::text("更新地址指向非桌面端安装包组件", "Update URL points to a component instead of the desktop installer").to_string());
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
        .map_err(|e| localized_format!("下载启动失败: {e}", "Could not start download: {e}"))?;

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
                return Err(localized_format!("等待下载进程失败: {e}", "Could not wait for download process: {e}"));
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
            return Err(localized_format!("下载失败 (exit {:?})", "Download failed (exit {:?})", status.code()));
        }
        return Err(localized_format!("下载失败 (exit {:?}): {err_detail}", "Download failed (exit {:?}): {err_detail}", status.code()));
    }

    let meta = fs::metadata(&dest).map_err(|e| localized_format!("读取安装包失败: {e}", "Could not read installer: {e}"))?;
    if meta.len() < 100 * 1024 {
        let _ = fs::remove_file(&dest);
        return Err(crate::i18n::text("下载的安装包大小异常，已取消安装", "Unexpected installer size. Installation cancelled").to_string());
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
        .map_err(|e| localized_format!("校验安装包文件头失败: {e}", "Could not verify installer header: {e}"))?;
    let head_slice = &header[..n];
    let head_text = String::from_utf8_lossy(head_slice)
        .trim_start()
        .to_ascii_lowercase();
    if head_text.starts_with("<!doctype") || head_text.starts_with("<html") {
        let _ = fs::remove_file(&dest);
        return Err(crate::i18n::text("下载内容为网页而非安装包，已取消安装", "Downloaded a web page instead of an installer. Installation cancelled").to_string());
    }
    #[cfg(target_os = "windows")]
    {
        if url_file_lower.ends_with(".exe") && !(n >= 2 && &head_slice[..2] == b"MZ") {
            let _ = fs::remove_file(&dest);
            return Err(crate::i18n::text("EXE 安装包文件头校验失败，已取消安装", "Invalid EXE header. Installation cancelled").to_string());
        }
        if url_file_lower.ends_with(".msi")
            && !(n >= 4 && head_slice[..4] == [0xD0, 0xCF, 0x11, 0xE0])
        {
            let _ = fs::remove_file(&dest);
            return Err(crate::i18n::text("MSI 安装包文件头校验失败，已取消安装", "Invalid MSI header. Installation cancelled").to_string());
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
