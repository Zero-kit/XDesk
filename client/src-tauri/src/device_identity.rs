use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs;
use std::io::{self, Write};
use std::path::Path;

#[derive(Deserialize, Serialize)]
pub struct LocalDeviceIdentity {
    pub id: String,
    pub credential: String,
}

fn valid_id(id: &str) -> bool {
    !id.is_empty()
        && id.len() <= 128
        && id
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_'))
}

fn valid_credential(credential: &str) -> bool {
    credential.len() == 64 && credential.bytes().all(|byte| byte.is_ascii_hexdigit())
}

fn random_hex<const N: usize>() -> io::Result<String> {
    let mut bytes = [0; N];
    getrandom::getrandom(&mut bytes).map_err(|error| io::Error::other(error.to_string()))?;
    Ok(bytes.iter().map(|byte| format!("{byte:02x}")).collect())
}

fn read_identity(path: &Path) -> io::Result<LocalDeviceIdentity> {
    let identity: LocalDeviceIdentity = serde_json::from_slice(&fs::read(path)?)?;
    if !valid_id(&identity.id) || !valid_credential(&identity.credential) {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "Invalid local device identity",
        ));
    }
    Ok(identity)
}

fn load_or_create(path: &Path, replace: bool) -> io::Result<LocalDeviceIdentity> {
    match read_identity(path) {
        Ok(identity) if !replace => return Ok(identity),
        Ok(_) => {}
        Err(error) if error.kind() == io::ErrorKind::NotFound => {}
        Err(error) => return Err(error),
    }
    let identity = LocalDeviceIdentity {
        id: format!("dev_{}", random_hex::<16>()?),
        credential: random_hex::<32>()?,
    };
    let directory = path
        .parent()
        .ok_or_else(|| io::Error::other("Missing device identity directory"))?;
    fs::create_dir_all(directory)?;
    let mut temporary = tempfile::NamedTempFile::new_in(directory)?;
    serde_json::to_writer(temporary.as_file_mut(), &identity)?;
    temporary.flush()?;
    temporary.as_file().sync_all()?;
    if replace {
        temporary.persist(path).map_err(|error| error.error)?;
        return Ok(identity);
    }
    match temporary.persist_noclobber(path) {
        Ok(_) => Ok(identity),
        Err(error) if error.error.kind() == io::ErrorKind::AlreadyExists => read_identity(path),
        Err(error) => Err(error.error),
    }
}

#[tauri::command]
pub fn local_device_identity(
    account_scope: String,
    replace_conflicting: bool,
) -> Result<LocalDeviceIdentity, String> {
    let path = crate::config::config_path();
    load_account_identity(&path, &account_scope, replace_conflicting)
        .map_err(|error| error.to_string())
}

fn load_account_identity(
    path: &Path,
    scope: &str,
    replace: bool,
) -> io::Result<LocalDeviceIdentity> {
    if scope.is_empty() {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            "Account scope required",
        ));
    }
    let digest = Sha256::digest(scope.as_bytes());
    let scoped = path.with_file_name(format!("local_device_identity-{digest:x}.json"));
    load_or_create(&scoped, replace)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_enrolled_identity_after_webview_storage_is_cleared() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("identity.json");
        let created = load_or_create(&path, false).unwrap();
        let reloaded = load_or_create(&path, false).unwrap();
        assert_eq!(reloaded.id, created.id);
        assert_eq!(reloaded.credential, created.credential);
    }

    #[test]
    fn damaged_identity_is_preserved_for_recovery() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("identity.json");
        fs::write(&path, "{").unwrap();
        assert!(load_or_create(&path, false).is_err());
        assert_eq!(fs::read_to_string(&path).unwrap(), "{");
    }

    #[test]
    fn replacing_a_conflicting_identity_preserves_the_original_and_isolates_the_account() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("local_device_identity.json");
        let first = load_account_identity(&path, "first", false).unwrap();
        let second = load_account_identity(&path, "second", false).unwrap();
        let replacement = load_account_identity(&path, "second", true).unwrap();
        assert_ne!(first.id, second.id);
        assert_ne!(first.credential, second.credential);
        assert_ne!(second.id, replacement.id);
        assert_eq!(
            load_account_identity(&path, "first", false).unwrap().id,
            first.id
        );
        assert_eq!(
            load_account_identity(&path, "second", false).unwrap().id,
            replacement.id
        );
    }
}
