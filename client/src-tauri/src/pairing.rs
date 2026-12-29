// The signaling service must never see a pairing key. Keep this store
// separate from both account sync and the update-device credential.
use crate::{config, desktop_access, host_manager::HostProcessManager, i18n};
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

fn host_path(server: &str, device: &str) -> Result<PathBuf, String> {
    if server.is_empty() || device.is_empty() {
        return Err(INVALID.into());
    }
    let mut hash = Sha256::new();
    hash.update(server.trim_end_matches('/'));
    hash.update([0]);
    hash.update(device);
    Ok(config::config_path().with_file_name(format!("host-pairing-{:x}", hash.finalize())))
}
fn load_or_create(path: &Path, replace: bool) -> Result<String, String> {
    if !replace {
        if let Some(k) = read(path)? {
            return Ok(k);
        }
    }
    write(path, &encode(&random::<32>()?), replace)?;
    read(path)?.ok_or_else(|| INVALID.to_owned())
}
pub fn host_key(server: &str, device: &str) -> Result<String, String> {
    load_or_create(&host_path(server, device)?, false)
}

fn controller_path(scope: &str, device: &str) -> Result<PathBuf, String> {
    let [server, user]: [String; 2] = serde_json::from_str(scope).map_err(|_| INVALID)?;
    if user.is_empty()
        || device.is_empty()
        || server.trim_end_matches('/')
            != config::effective_server_url(&config::load_host_config()).trim_end_matches('/')
    {
        return Err(INVALID.into());
    }
    let account = crate::port_forward::forward_account(&server, &user);
    Ok(config::config_path()
        .with_file_name(format!("port-forward-{account}.json.pairs"))
        .join(format!("{:x}", Sha256::digest(device.as_bytes()))))
}
pub fn controller_key(scope: &str, device: &str) -> Result<Option<String>, String> {
    read(&controller_path(scope, device)?)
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
#[tauri::command]
pub async fn endpoint_pairing(
    app: tauri::AppHandle,
    action: String,
    account_scope: String,
    device_id: String,
    key: Option<String>,
) -> Result<String, String> {
    tauri::async_runtime::spawn_blocking(move || {
        pairing_action(app, action, account_scope, device_id, key)
    })
    .await
    .map_err(|_| INVALID.to_string())?
}
fn pairing_action(
    app: tauri::AppHandle,
    action: String,
    account_scope: String,
    device_id: String,
    key: Option<String>,
) -> Result<String, String> {
    let path = controller_path(&account_scope, &device_id)?;
    match action.as_str() {
        "import" => {
            write(&path, &key.ok_or(INVALID)?, true)?;
            Ok(String::new())
        }
        "forget" => {
            match fs::remove_file(path) {
                Ok(()) => (),
                Err(e) if e.kind() == io::ErrorKind::NotFound => (),
                _ => return Err(INVALID.into()),
            }
            Ok(String::new())
        }
        "show" | "rotate" | "invite" => {
            let identity = crate::device_identity::local_device_identity(account_scope, false)?;
            if identity.id != device_id {
                return Err(INVALID.into());
            }
            let server = config::effective_server_url(&config::load_host_config());
            if action == "invite" {
                let until = SystemTime::now()
                    .duration_since(UNIX_EPOCH)
                    .map_err(|_| INVALID)?
                    .as_secs()
                    + 300;
                let id = format!("assist_{until}-{:032x}", u128::from_be_bytes(random()?));
                let secret = invitation_key(&host_key(&server, &device_id)?, &id)?;
                return Ok(format!("{id}.{secret}"));
            }
            let rotate = action == "rotate";
            let question = if rotate {
                i18n::text(
                    "更换本机配对密钥？所有控制端都需要重新配对。",
                    "Replace this host’s pairing key? All controllers will need to pair again.",
                )
            } else {
                i18n::text("显示本机配对密钥？只通过可信渠道交给自己的控制端。","Reveal this host’s pairing key? Share it only with your own controllers over a trusted channel.")
            };
            desktop_access::confirm(&app, question.into())?;
            if rotate
                && (config::load_host_config().allow_remote_control
                    || HostProcessManager::query_windows_service_status().installed)
            {
                return Err("endpoint_stop_first".into());
            }
            load_or_create(&host_path(&server, &device_id)?, rotate)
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
        let first = load_or_create(&path, false).unwrap();
        assert_eq!(first, load_or_create(&path, false).unwrap());
        assert_ne!(first, load_or_create(&path, true).unwrap());
        assert!(write(&path, "xdh1.invalid", true).is_err());
        fs::write(&path, "broken").unwrap();
        assert!(load_or_create(&path, false).is_err());
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(fs::metadata(&path).unwrap().permissions().mode() & 0o077, 0);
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
