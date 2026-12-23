use super::http::{get_text, update_log};
use sha2::{Digest, Sha256};
use std::fs;
use std::io;
use std::path::Path;

pub(crate) fn compute_file_sha256(path: &Path) -> Result<String, String> {
    let mut file = fs::File::open(path)
        .map_err(|e| localized_format!("打开安装包失败: {e}", "Could not open installer: {e}"))?;
    let mut hasher = Sha256::new();
    io::copy(&mut file, &mut hasher)
        .map_err(|e| localized_format!("计算 SHA-256 失败: {e}", "SHA-256 calculation failed: {e}"))?;
    Ok(hasher.finalize().iter().map(|b| format!("{b:02x}")).collect())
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
    let body = get_text("checksums", &sums_url, 8, 15).map_err(|e| {
        let _ = fs::remove_file(dest);
        update_log(&format!("sha256 fetch failed file={raw_name}"));
        localized_format!("拉取 SHA-256 校验文件失败，已取消安装: {e}", "Could not fetch SHA-256 checksums. Installation cancelled: {e}")
    })?;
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;

    #[test]
    fn compute_file_sha256_matches_known_digest() {
        let mut tmp = tempfile::NamedTempFile::new().unwrap();
        tmp.write_all(b"xdesk").unwrap();
        let digest = compute_file_sha256(tmp.path()).unwrap();
        assert_eq!(
            digest,
            "af9600f85fd2643ea0b083015aa75f922cb97362c9279c57ed996b93407d223f"
        );
    }
}
