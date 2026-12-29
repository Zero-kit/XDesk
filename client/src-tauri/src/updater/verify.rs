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

fn build_order(value: &str) -> Option<(u64, u64)> {
    let (run, attempt) = value.split_once('-')?;
    if [run, attempt]
        .iter()
        .any(|part| part.starts_with('0') || !part.bytes().all(|b| b.is_ascii_digit()))
    {
        return None;
    }
    Some((run.parse().ok()?, attempt.parse().ok()?))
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
    let response = get_response("signature", &format!("{download_url}.ed25519"), 8, 15)?;
    let mut sidecar = String::new();
    response
        .into_body()
        .into_reader()
        .take(160)
        .read_to_string(&mut sidecar)
        .map_err(|_| invalid())?;
    let digest = compute_file_sha256(dest)?;
    let build = authenticated_build(key, tag, name, &digest, &sidecar).ok_or_else(invalid)?;
    if tag.strip_prefix('v') == Some(env!("CARGO_PKG_VERSION")) {
        let installed = option_env!("XDESK_UPDATE_BUILD_ID")
            .and_then(build_order)
            .ok_or_else(invalid)?;
        if build <= installed {
            return Err(crate::i18n::text(
                "该版本的构建号未提升，已取消安装",
                "The rebuild is not newer. Installation cancelled",
            )
            .to_string());
        }
    }
    update_log("Ed25519 update signature verified");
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

    #[test]
    fn go_signed_update_binds_tag_build_filename_and_digest() {
        // Signed once by the Go Ed25519 implementation using an ephemeral test key.
        let key = "bYq3zaZup7+Y3rxdky/YAfDVQLVXuSq30RdUh8zrA14=";
        let digest = "af9600f85fd2643ea0b083015aa75f922cb97362c9279c57ed996b93407d223f";
        let signature = "123-2\nqpaBKDGDQGJQGISEwMdMADbRY5rd3apx731TBHmRsw8wjgVUTATbXfZ1YXSEuZGnfliD03rvDFgOyb1eazTFDQ==";
        let name = "XDesk_1.2.3_x64-setup.exe";
        let tag = "v1.2.3";
        assert_eq!(
            authenticated_build(key, tag, name, digest, signature),
            Some((123, 2))
        );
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
