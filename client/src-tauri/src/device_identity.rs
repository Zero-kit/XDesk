use serde::{Deserialize, Serialize};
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

fn load_or_create(
    path: &Path,
    legacy_id: &str,
    legacy_credential: &str,
) -> io::Result<LocalDeviceIdentity> {
    match read_identity(path) {
        Ok(identity) => return Ok(identity),
        Err(error) if error.kind() == io::ErrorKind::NotFound => {}
        Err(error) => return Err(error),
    }
    let previous_id = valid_id(legacy_id);
    let identity = LocalDeviceIdentity {
        id: if previous_id {
            legacy_id.to_owned()
        } else {
            format!("dev_{}", random_hex::<16>()?)
        },
        credential: if previous_id && valid_credential(legacy_credential) {
            legacy_credential.to_owned()
        } else {
            random_hex::<32>()?
        },
    };
    let directory = path
        .parent()
        .ok_or_else(|| io::Error::other("Missing device identity directory"))?;
    fs::create_dir_all(directory)?;
    let mut temporary = tempfile::NamedTempFile::new_in(directory)?;
    serde_json::to_writer(temporary.as_file_mut(), &identity)?;
    temporary.flush()?;
    temporary.as_file().sync_all()?;
    match temporary.persist_noclobber(path) {
        Ok(_) => Ok(identity),
        Err(error) if error.error.kind() == io::ErrorKind::AlreadyExists => read_identity(path),
        Err(error) => Err(error.error),
    }
}

#[tauri::command]
pub fn local_device_identity(
    legacy_id: String,
    legacy_credential: String,
) -> Result<LocalDeviceIdentity, String> {
    let path = crate::config::config_path().with_file_name("local_device_identity.json");
    load_or_create(&path, &legacy_id, &legacy_credential).map_err(|error| error.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_enrolled_identity_after_webview_storage_is_cleared() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("identity.json");
        let credential = "ab".repeat(32);
        let migrated = load_or_create(&path, "dev_old", &credential).unwrap();
        assert_eq!(migrated.id, "dev_old");
        assert_eq!(migrated.credential, credential);

        let reloaded = load_or_create(&path, "", "").unwrap();
        assert_eq!(reloaded.id, migrated.id);
        assert_eq!(reloaded.credential, migrated.credential);
    }

    #[test]
    fn damaged_identity_is_preserved_for_recovery() {
        let directory = tempfile::tempdir().unwrap();
        let path = directory.path().join("identity.json");
        fs::write(&path, "{").unwrap();
        assert!(load_or_create(&path, "", "").is_err());
        assert_eq!(fs::read_to_string(&path).unwrap(), "{");
    }
}
