use super::http::{get_response, update_log};
use base64::{engine::general_purpose::STANDARD, Engine};
use ring::signature::{UnparsedPublicKey, ED25519};
use sha2::{Digest, Sha256};
use std::fs;
use std::io;
use std::io::Read;
use std::path::Path;

pub(crate) fn compute_file_sha256(path: &Path) -> Result<String, String> {
    let mut file = fs::File::open(path)
        .map_err(|e| localized_format!("打开安装包失败: {e}", "Could not open installer: {e}"))?;
    let mut hasher = Sha256::new();
    io::copy(&mut file, &mut hasher).map_err(|e| {
        localized_format!("计算 SHA-256 失败: {e}", "SHA-256 calculation failed: {e}")
    })?;
    Ok(hasher
        .finalize()
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect())
}

pub(super) fn build_order(value: &str) -> Option<(u64, u64)> {
    let (run, attempt) = value.split_once('-')?;
    if [run, attempt]
        .iter()
        .any(|part| part.starts_with('0') || !part.bytes().all(|b| b.is_ascii_digit()))
    {
        return None;
    }
    Some((run.parse().ok()?, attempt.parse().ok()?))
}

// A retried platform job can reuse an older web bundle. Only this executable
// was built with the same run and attempt as its signed installer.
pub(crate) fn installed_build_id() -> Option<&'static str> {
    option_env!("XDESK_UPDATE_BUILD_ID").filter(|id| build_order(id).is_some())
}

pub(super) fn is_newer_build(installed: Option<&str>, candidate: (u64, u64)) -> bool {
    installed
        .and_then(build_order)
        .is_some_and(|id| candidate > id)
}

// Check both the catalog entry before download and the signed tag afterwards.
// A build number only breaks a tie for the exact same release tag.
pub(super) fn permits_update(current: &str, tag: &str, newer_build: bool) -> bool {
    let Some(version) = tag.strip_prefix('v') else {
        return false;
    };
    if version == current {
        return newer_build;
    }
    matches!(
        (semver::Version::parse(version), semver::Version::parse(current)),
        (Ok(release), Ok(installed)) if release.cmp_precedence(&installed).is_gt()
    )
}

fn authenticated_build(
    public_key: &str,
    tag: &str,
    name: &str,
    digest: &str,
    sidecar: &str,
) -> Option<(u64, u64)> {
    let (build, signature) = sidecar.split_once('\n')?;
    let id = build_order(build)?;
    if public_key.len() != 44 || signature.len() != 88 {
        return None;
    }
    let key = STANDARD.decode(public_key).ok()?;
    let sig = STANDARD.decode(signature).ok()?;
    let message = format!("XDesk-Update-v1\n{tag}\n{name}\n{build}\n{digest}\n");
    UnparsedPublicKey::new(&ED25519, key)
        .verify(message.as_bytes(), &sig)
        .ok()?;
    Some(id)
}

pub(super) fn verify_release_signature(download_url: &str, dest: &Path) -> Result<(), String> {
    let invalid = || {
        crate::i18n::text(
            "更新签名或受信公钥缺失或无效，已取消安装",
            "The update signature or trusted key is missing or invalid. Installation cancelled",
        )
        .to_string()
    };
    // The root of trust comes only from the installed executable, never
    // from the release, its metadata, or a runtime environment variable.
    let key = option_env!("XDESK_UPDATE_PUBLIC_KEY")
        .filter(|s| !s.is_empty())
        .ok_or_else(invalid)?;
    let prefix = format!(
        "https://github.com/{}/releases/download/",
        crate::product::GITHUB_REPO
    );
    let (tag, name) = download_url
        .strip_prefix(&prefix)
        .and_then(|path| path.split_once('/'))
        .ok_or_else(invalid)?;
    if !name
        .bytes()
        .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
    {
        return Err(invalid());
    }
    let signature_url = if ["01-", "02-", "03-"].iter().any(|prefix| name.starts_with(*prefix)) {
        format!("{prefix}{tag}/91-{name}.ed25519")
    } else {
        format!("{download_url}.ed25519")
    };
    let response = get_response("signature", &signature_url, 8, 15)?;
    let mut sidecar = String::new();
    response
        .into_body()
        .into_reader()
        .take(160)
        .read_to_string(&mut sidecar)
        .map_err(|_| invalid())?;
    let digest = compute_file_sha256(dest)?;
    let build = authenticated_build(key, tag, name, &digest, &sidecar).ok_or_else(invalid)?;
    let newer_build = is_newer_build(installed_build_id(), build);
    if !permits_update(env!("CARGO_PKG_VERSION"), tag, newer_build) {
        return Err(crate::i18n::text(
            "版本或构建号未提升，已取消安装",
            "The version or build is not newer. Installation cancelled",
        )
        .to_string());
    }
    update_log("Ed25519 update signature verified");
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Write;

    #[test]
    fn build_ids_require_two_canonical_positive_integers() {
        for invalid in [
            "",
            "42",
            "0-1",
            "1-0",
            "01-1",
            "1-02",
            "1-",
            "-1",
            "1-2-3",
            "1-+2",
            "1-2 ",
            "1-18446744073709551616",
            "18446744073709551616-1",
        ] {
            assert_eq!(build_order(invalid), None, "{invalid:?}");
            assert!(!is_newer_build(Some(invalid), (42, 2)));
        }
        assert!(!is_newer_build(None, (42, 2)));
        assert!(is_newer_build(
            Some("9007199254740992-9"),
            (9007199254740993, 1)
        ));
    }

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

    #[test]
    fn go_signed_update_binds_tag_build_filename_and_digest() {
        // Signed once by the Go Ed25519 implementation using an ephemeral test key.
        let key = "bYq3zaZup7+Y3rxdky/YAfDVQLVXuSq30RdUh8zrA14=";
        let digest = "af9600f85fd2643ea0b083015aa75f922cb97362c9279c57ed996b93407d223f";
        let signature = "123-2\nqpaBKDGDQGJQGISEwMdMADbRY5rd3apx731TBHmRsw8wjgVUTATbXfZ1YXSEuZGnfliD03rvDFgOyb1eazTFDQ==";
        let name = "XDesk_1.2.3_x64-setup.exe";
        let tag = "v1.2.3";
        let signed = authenticated_build(key, tag, name, digest, signature).unwrap();
        assert_eq!(signed, (123, 2));
        let allowed =
            |version, installed| permits_update(version, tag, is_newer_build(installed, signed));
        assert!(allowed("1.2.3", Some("123-1")));
        assert!(!allowed("1.2.3", Some("123-2")));
        assert!(!allowed("1.2.3", Some("123-10")));
        assert!(!allowed("1.2.3", None));
        assert!(!allowed("1.2.4", Some("122-1")));
        assert!(!allowed("1.2.3+other", Some("122-1")));
        assert!(allowed("1.2.3-rc.1", Some("124-1")));
        assert!(allowed("1.2.2", None));
        assert_eq!(authenticated_build("", tag, name, digest, signature), None);
        assert_eq!(authenticated_build(key, tag, name, digest, ""), None);
        assert_eq!(
            authenticated_build(key, "v1.2.4", name, digest, signature),
            None
        );
        assert_eq!(
            authenticated_build(key, tag, "XDesk.msi", digest, signature),
            None
        );
        assert_eq!(
            authenticated_build(key, tag, name, &"0".repeat(64), signature),
            None
        );
        assert_eq!(
            authenticated_build(key, tag, name, digest, &signature.replace("123-2", "124-1")),
            None
        );
    }
}
