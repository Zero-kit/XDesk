use super::http::{new_curl_command, run_curl, update_log};
use std::fs;
use std::path::Path;
use std::process::Command;
#[cfg(target_os = "windows")]
use super::CREATE_NO_WINDOW;
#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

fn compute_file_sha256(path: &Path) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    let out = Command::new("shasum")
        .args(["-a", "256"])
        .arg(path)
        .output()
        .map_err(|e| localized_format!("调用 shasum 失败: {e}", "Could not run shasum: {e}"))?;

    #[cfg(target_os = "linux")]
    let out = Command::new("sha256sum")
        .arg(path)
        .output()
        .map_err(|e| localized_format!("调用 sha256sum 失败: {e}", "Could not run sha256sum: {e}"))?;

    #[cfg(target_os = "windows")]
    let out = {
        let mut c = Command::new("certutil");
        c.creation_flags(CREATE_NO_WINDOW);
        c.args(["-hashfile"]).arg(path).arg("SHA256").output()
            .map_err(|e| localized_format!("调用 certutil 失败: {e}", "Could not run certutil: {e}"))?
    };

    if !out.status.success() {
        return Err(localized_format!("计算 SHA-256 失败 (exit {:?})", "SHA-256 calculation failed (exit {:?})", out.status.code()));
    }
    let stdout = String::from_utf8_lossy(&out.stdout);
    for token in stdout.split_whitespace() {
        let cleaned = token.trim();
        if cleaned.len() == 64 && cleaned.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Ok(cleaned.to_ascii_lowercase());
        }
    }
    Err(crate::i18n::text("未能解析安装包 SHA-256 摘要", "Could not parse installer SHA-256 digest").to_string())
}

pub(super) fn verify_release_sha256(download_url: &str, dest: &Path) -> Result<(), String> {
    let Some((dir_url, raw_name)) = download_url.rsplit_once('/') else {
        let _ = fs::remove_file(dest);
        return Err(crate::i18n::text("无效的安装包下载地址，无法校验 SHA-256", "Invalid installer URL. Cannot verify SHA-256").to_string());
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
        localized_format!("拉取 SHA-256 校验文件失败，已取消安装: {e}", "Could not fetch SHA-256 checksums. Installation cancelled: {e}")
    })?;
    if !out.status.success() {
        let _ = fs::remove_file(dest);
        update_log(&format!("sha256 fetch failed file={raw_name} exit={:?}", out.status.code()));
        return Err(crate::i18n::text("未获取到安装包 SHA-256 校验文件，已取消安装", "SHA-256 checksums unavailable. Installation cancelled").to_string());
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
        return Err(crate::i18n::text("校验文件中缺少该安装包的 SHA-256 记录，已取消安装", "Installer missing from SHA-256 checksums. Installation cancelled").to_string());
    };
    let actual_hash = compute_file_sha256(dest).inspect_err(|_| {
        let _ = fs::remove_file(dest);
    })?;
    if actual_hash != expected_hash {
        let _ = fs::remove_file(dest);
        update_log(&format!(
            "sha256 mismatch file={raw_name} expected={expected_hash} actual={actual_hash}"
        ));
        return Err(crate::i18n::text("安装包 SHA-256 校验不匹配，已取消安装", "SHA-256 mismatch. Installation cancelled").to_string());
    }
    update_log(&format!("sha256 verified file={raw_name}"));
    Ok(())
}
