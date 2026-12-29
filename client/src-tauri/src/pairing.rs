// The signaling service must never see a pairing key. Keep this store
// separate from both account sync and the update-device credential.
use crate::config;
use base64::{engine::general_purpose::URL_SAFE_NO_PAD as BASE64, Engine};
use ring::{hkdf, hmac};
use sha2::{Digest, Sha256};
use std::{
    fs,
    io::{self, Write},
    path::{Path, PathBuf},
    time::{SystemTime, UNIX_EPOCH},
};

const INVALID: &str = "endpoint_pairing_invalid";
fn decode(key: &str) -> Result<[u8; 32], String> {
    let raw = key.strip_prefix("xdp1_").ok_or(INVALID)?;
    let bytes = BASE64.decode(raw).map_err(|_| INVALID)?;
    bytes.try_into().map_err(|_| INVALID.to_owned())
}
fn random<const N: usize>() -> Result<[u8; N], String> {
    let mut b = [0; N];
    getrandom::getrandom(&mut b).map_err(|_| INVALID)?;
    Ok(b)
}
fn encode(raw: &[u8]) -> String {
    format!("xdp1_{}", BASE64.encode(raw))
}
fn read(path: &Path) -> Result<Option<String>, String> {
    match fs::read_to_string(path) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(None),
        Ok(secret) => {
            decode(&secret)?;
            Ok(Some(secret))
        }
        _ => Err(INVALID.into()),
    }
}
fn write(path: &Path, key: &str, replace: bool) -> Result<(), String> {
    decode(key)?;
    let parent = path.parent().ok_or(INVALID)?;
    fs::create_dir_all(parent).map_err(|_| INVALID)?;
    let mut file = tempfile::NamedTempFile::new_in(parent).map_err(|_| INVALID)?;
    file.write_all(key.as_bytes()).map_err(|_| INVALID)?;
    file.as_file().sync_all().map_err(|_| INVALID)?;
    if replace {
        file.persist(path).map_err(|_| INVALID)?;
    } else if let Err(e) = file.persist_noclobber(path) {
        if e.error.kind() != io::ErrorKind::AlreadyExists {
            return Err(INVALID.into());
        }
    }
    Ok(())
}

fn host_path(server: &str, device: &str, scope: &str) -> Result<PathBuf, String> {
    if device.is_empty() || server.is_empty() || config::account_owner(scope, server).is_none() {
        return Err(INVALID.into());
    }
    let mut hash = Sha256::new();
    hash.update(server);
    hash.update([0]);
    hash.update(device);
    hash.update([0]);
    hash.update(scope);
    Ok(config::config_path().with_file_name(format!("host-account-{:x}", hash.finalize())))
}

fn load_or_create(path: &Path) -> Result<String, String> {
    if let Some(k) = read(path)? {
        return Ok(k);
    }
    write(path, &encode(&random::<32>()?), false)?;
    read(path)?.ok_or_else(|| INVALID.to_owned())
}

pub fn host_key(server: &str, device: &str, scope: &str) -> Result<String, String> {
    load_or_create(&host_path(server, device, scope)?)
}

// Keep account-authorized keys isolated from pre-upgrade controller records.
fn controller_path(server: &str, device: &str, scope: &str) -> Result<PathBuf, String> {
    let user = config::account_owner(scope, server).ok_or(INVALID)?;
    if server.is_empty() || device.is_empty() {
        return Err(INVALID.into());
    }
    let account = crate::port_forward::forward_account(server, &user);
    Ok(config::config_path()
        .with_file_name(format!("controller-account-{account}"))
        .join(format!("{:x}", Sha256::digest(device.as_bytes()))))
}

pub fn controller_key(scope: &str, device: &str) -> Result<Option<String>, String> {
    let server = config::effective_server_url(&config::load_host_config());
    read(&controller_path(&server, device, scope)?)
}

// The helper receives this scoped secret, never the host key. The public
// identifier is independent of the server-issued routing code.
fn invitation_key(key: &str, id: &str) -> Result<String, String> {
    let raw = decode(key)?;
    let salt = hkdf::Salt::new(hkdf::HKDF_SHA256, &[]);
    let prk = salt.extract(&raw);
    let mut signing = [0; 32];
    prk.expand(&[b"XDesk endpoint v1/assist"], hkdf::HKDF_SHA256)
        .and_then(|okm| okm.fill(&mut signing))
        .map_err(|_| INVALID)?;
    let mac = hmac::sign(&hmac::Key::new(hmac::HMAC_SHA256, &signing), id.as_bytes());
    Ok(encode(mac.as_ref()))
}
#[derive(serde::Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum EndpointAction {
    Account,
    Invite,
}

#[tauri::command]
pub async fn endpoint_pairing(
    action: EndpointAction,
    account_scope: String,
    device_id: String,
    key: Option<String>,
) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || {
        pairing_action(action, &account_scope, &device_id, key.as_deref())
    })
    .await
    .map_err(|_| INVALID.to_string())?
}

fn pairing_action(
    action: EndpointAction,
    account_scope: &str,
    device_id: &str,
    key: Option<&str>,
) -> Result<String, String> {
    let cfg = config::load_host_config();
    let server = config::effective_server_url(&cfg);
    match (action, key) {
        (EndpointAction::Account, Some(value)) => {
            let path = controller_path(&server, device_id, account_scope)?;
            write(&path, value, true)?;
            Ok(String::new())
        }
        (EndpointAction::Invite, None) => {
            if !cfg.allow_remote_control
                || !cfg.hosting_role()
                || cfg.account_access_scope.as_deref() != Some(account_scope)
                || !crate::device_identity::owns_local_device(
                    &config::config_path(),
                    account_scope,
                    device_id,
                )
            {
                return Err(INVALID.into());
            }
            let until = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map_err(|_| INVALID)?
                .as_secs()
                + 300;
            let id = format!("assist_{until}-{:032x}", u128::from_be_bytes(random()?));
            let secret = invitation_key(&host_key(&server, device_id, account_scope)?, &id)?;
            Ok(format!("{id}.{secret}"))
        }
        _ => Err(INVALID.into()),
    }
}

// Device ids are encoded without separators in native window labels.
// A child window may only request the key for its own device.
fn allows_controller_key(label: &str, id: &str) -> bool {
    if id.is_empty() {
        return false;
    }
    if label == "main" {
        return true;
    }
    let device = crate::viewer_window::window_device_id(id);
    [
        "stream-",
        "tool-files-",
        "tool-terminal-",
        "tool-workspace-",
    ]
    .iter()
    .any(|prefix| {
        label
            .strip_prefix(prefix)
            .and_then(|suffix| suffix.split('-').next())
            == Some(device.as_str())
    })
}

#[tauri::command]
pub fn controller_pairing(
    window: tauri::WebviewWindow,
    account_scope: String,
    device_id: String,
) -> Result<Option<String>, String> {
    if !allows_controller_key(window.label(), &device_id) {
        return Err(INVALID.into());
    }
    controller_key(&account_scope, &device_id)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn paired_windows() {
        for label in [
            "main",
            "stream-6162-view",
            "tool-terminal-6162-2",
            "tool-workspace-6162",
            "tool-files-6162",
        ] {
            assert!(allows_controller_key(label, "ab"));
        }
        for label in [
            "stream-616263",
            "tool-files-61",
            "tool-port_forward-6162",
            "host-sessions",
        ] {
            assert!(!allows_controller_key(label, "ab"));
        }
    }
    #[test]
    fn independent_pairing_keys() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("local");
        let first = load_or_create(&path).unwrap();
        assert_eq!(first, load_or_create(&path).unwrap());

        assert!(write(&path, "xdh1.invalid", true).is_err());
        fs::write(&path, "broken").unwrap();
        assert!(load_or_create(&path).is_err());
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(fs::metadata(&path).unwrap().permissions().mode() & 0o077, 0);
        }
    }
    #[test]
    fn host_and_controller_keys_require_the_correct_account() {
        let server = "https://desk.test";
        let alice = r#"["https://desk.test","alice"]"#;
        let bob = r#"["https://desk.test","bob"]"#;
        for path in [host_path, controller_path] {
            let first = path(server, "dev", alice);
            let second = path(server, "dev", bob);
            assert_ne!(first.unwrap(), second.unwrap());
            assert!(path(server, "dev", "").is_err());
            assert!(path("https://other.test", "dev", alice).is_err());
        }
        let host = host_path(server, "dev", alice).unwrap();
        assert!(host
            .file_name()
            .unwrap()
            .to_str()
            .unwrap()
            .starts_with("host-account-"));
        let controller = controller_path(server, "dev", alice).unwrap();
        let account = crate::port_forward::forward_account(server, "alice");
        assert_eq!(
            controller
                .parent()
                .unwrap()
                .file_name()
                .unwrap()
                .to_str()
                .unwrap(),
            format!("controller-account-{account}")
        );
    }

    #[test]
    fn only_account_and_invite_are_available() {
        for action in ["account", "invite"] {
            assert!(serde_json::from_value::<EndpointAction>(action.into()).is_ok());
        }
        for action in ["show", "import", "rotate", "forget"] {
            assert!(serde_json::from_value::<EndpointAction>(action.into()).is_err());
        }
    }

    #[test]
    fn scoped_invite() {
        let key = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
        let id = "assist_1800000000-0123456789abcdef0123456789abcdef";
        assert_eq!(
            invitation_key(key, id).unwrap(),
            "xdp1_vQlb0utwcQDskpx8Upa5w_CAr8S189X-XAyTLnD2H9Y"
        );
    }
}
