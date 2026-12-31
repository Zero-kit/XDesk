use crate::product;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::PathBuf;

pub fn normalize_server_url(raw: &str) -> String {
    let trimmed = raw.trim();
    if let Ok(url) = tauri::Url::parse(trimmed) {
        if matches!(url.scheme(), "http" | "https") {
            return url.as_str().trim_end_matches('/').to_string();
        }
    }
    trimmed.trim_end_matches('/').to_string()
}

/// Compile-time baked-in self-hosted server URL for zero-config installers.
pub fn baked_server_url() -> String {
    let raw = option_env!("XDESK_SERVER_URL")
        .filter(|s| !s.trim().is_empty())
        .unwrap_or(product::DEFAULT_SERVER_URL);
    normalize_server_url(raw)
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub enum DesktopRole {
    Pending,
    Controller,
    Host,
    Both,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct HostConfig {
    // Missing on earlier installations. A role alone cannot authorize hosting.
    #[serde(default)]
    pub desktop_role: Option<DesktopRole>,
    pub allow_remote_control: bool,
    // Local approval is bound to the [server URL, user ID] used for device identity.
    #[serde(default)]
    pub account_access_scope: Option<String>,
    pub show_host_sessions: bool,
    pub auto_start: bool,
    pub allow_terminal: bool,
    pub port_forward: crate::port_forward::ForwardSettings,
    pub port_forward_revision: u64,
    pub launchers: Vec<serde_json::Value>,
    pub disable_files: bool,
    pub lock_on_disconnect: bool,
    #[serde(default)]
    pub mac_gamepad_mapping: bool,
    pub virtual_display: bool,
    pub virtual_display_res: String,
    pub virtual_display_hz: u32,
    pub privacy_screen: bool,
    pub encoder: String,
    pub input_injection: String,
    pub custom_server_url: Option<String>,
    // Read pre-pinning config files without carrying their bypass forward.
    #[serde(default, skip_serializing)]
    pub insecure_tls_url: Option<String>,
    #[serde(default)]
    pub server_tls_pins: std::collections::BTreeMap<String, String>,
}

impl Default for HostConfig {
    fn default() -> Self {
        Self {
            desktop_role: Some(DesktopRole::Pending),
            allow_remote_control: product::ALLOW_REMOTE_CONTROL,
            account_access_scope: None,
            show_host_sessions: true,
            auto_start: product::AUTO_START,
            allow_terminal: product::ALLOW_TERMINAL,
            port_forward: Default::default(),
            port_forward_revision: 0,
            launchers: Vec::new(),
            disable_files: product::DISABLE_FILES,
            lock_on_disconnect: product::LOCK_ON_DISCONNECT,
            mac_gamepad_mapping: product::MAC_GAMEPAD_MAPPING,
            virtual_display: product::VIRTUAL_DISPLAY,
            virtual_display_res: product::VIRTUAL_DISPLAY_RES.to_string(),
            virtual_display_hz: product::VIRTUAL_DISPLAY_HZ,
            privacy_screen: product::PRIVACY_SCREEN,
            encoder: product::ENCODER.to_string(),
            input_injection: product::INPUT_INJECTION.to_string(),
            custom_server_url: None,
            insecure_tls_url: None,
            server_tls_pins: Default::default(),
        }
    }
}

impl HostConfig {
    pub(crate) fn hosting_role(&self) -> bool {
        matches!(
            self.desktop_role,
            Some(DesktopRole::Host | DesktopRole::Both)
        )
    }

    // Only the account-specific permission can survive an upgrade. Older
    // installations must make a local choice before any host can start.
    fn restore_role(&mut self) {
        if self.desktop_role == Some(DesktopRole::Controller) && !self.allow_remote_control {
            self.account_access_scope = None;
            return;
        }
        if self.hosting_role()
            && self
                .account_access_scope
                .as_deref()
                .is_some_and(|scope| account_owner(scope, &effective_server_url(self)).is_some())
        {
            return;
        }
        self.desktop_role = Some(DesktopRole::Pending);
        self.allow_remote_control = false;
    }
}

pub(crate) fn account_owner(scope: &str, server: &str) -> Option<String> {
    let [origin, user]: [String; 2] = serde_json::from_str(scope).ok()?;
    (origin == server
        && !user.trim().is_empty()
        && !user.contains(char::is_control)
        && serde_json::to_string(&[&origin, &user]).ok()? == scope)
        .then_some(user)
}

pub fn server_pin(cfg: &HostConfig, server_url: &str) -> Option<String> {
    let origin = crate::server_tls::parse_https_origin(server_url).ok()?;
    cfg.server_tls_pins.get(&origin.host_header).cloned()
}

pub fn save_server(
    cfg: &mut HostConfig,
    custom: Option<String>,
    pin: Option<String>,
) -> Result<(), String> {
    let server = custom.clone().unwrap_or_else(baked_server_url);
    if let Some(expected) = server_pin(cfg, &server) {
        if pin.as_ref() != Some(&expected) {
            return Err("certificate_changed".into());
        }
    } else if let Some(pin) = pin {
        let origin = crate::server_tls::parse_https_origin(&server)?;
        crate::server_tls::validate_pin(&pin)?;
        cfg.server_tls_pins.insert(origin.host_header, pin);
    }
    cfg.insecure_tls_url = None;
    cfg.custom_server_url = custom;
    cfg.restore_role();
    Ok(())
}

pub fn effective_server_url(cfg: &HostConfig) -> String {
    if let Some(custom) = &cfg.custom_server_url {
        let trimmed = custom.trim();
        if !trimmed.is_empty() {
            return normalize_server_url(trimmed);
        }
    }
    baked_server_url()
}

pub fn config_path() -> PathBuf {
    let base = std::env::var_os("APPDATA")
        .or_else(|| std::env::var_os("HOME"))
        .map(PathBuf::from)
        .unwrap_or_else(|| PathBuf::from("."));
    base.join(".xdesk").join("host_config.json")
}

pub fn load_host_config() -> HostConfig {
    load_host_config_at(&config_path())
}

fn load_host_config_at(path: &std::path::Path) -> HostConfig {
    match fs::read_to_string(path) {
        Ok(raw) => {
            if let Ok(mut cfg) = serde_json::from_str::<HostConfig>(&raw) {
                cfg.restore_role();
                return cfg;
            }
        }
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => return HostConfig::default(),
        Err(_) => {}
    }
    // A damaged or unreadable file may contain an explicit opt-out.
    let mut config = HostConfig {
        allow_remote_control: false,
        allow_terminal: false,
        disable_files: true,
        auto_start: false,
        ..HostConfig::default()
    };
    config.port_forward.enabled = false;
    config
}

pub fn edit_host_config(edit: impl FnOnce(&mut HostConfig)) -> Result<HostConfig, String> {
    try_edit_host_config(|cfg| {
        edit(cfg);
        Ok(())
    })
}

pub fn try_edit_host_config(
    edit: impl FnOnce(&mut HostConfig) -> Result<(), String>,
) -> Result<HostConfig, String> {
    static WRITE: std::sync::Mutex<()> = std::sync::Mutex::new(());
    let _guard = WRITE.lock().map_err(|e| e.to_string())?;
    let mut config = load_host_config();
    edit(&mut config)?;
    save_host_config(&config)?;
    Ok(config)
}

fn save_host_config(cfg: &HostConfig) -> Result<(), String> {
    let path = config_path();
    let json = serde_json::to_string_pretty(cfg).map_err(|e| e.to_string())?;
    write_atomic(&path, &json)
}

fn write_atomic(path: &std::path::Path, contents: &str) -> Result<(), String> {
    use std::io::Write;
    let parent = path.parent().ok_or("Missing configuration directory")?;
    fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    let mut file = tempfile::NamedTempFile::new_in(parent).map_err(|e| e.to_string())?;
    file.write_all(contents.as_bytes())
        .map_err(|e| e.to_string())?;
    file.persist(path).map_err(|e| e.to_string())?;
    Ok(())
}

pub(crate) fn is_silent_argument(arg: &str) -> bool {
    matches!(
        arg,
        "--autostart" | "--login-autostart" | "--silent" | "--minimized"
    )
}

pub fn is_silent_launch() -> bool {
    std::env::args().skip(1).any(|arg| is_silent_argument(&arg))
}

#[cfg(windows)]
pub(crate) fn allow_windows_startup_launch() -> bool {
    if std::env::args_os().any(|arg| arg == "--autostart") {
        // The old highest-privilege task can remove itself on its next run.
        let _ = sync_auto_start(false);
    } else if !std::env::args_os().any(|arg| arg == "--login-autostart") {
        return true;
    }
    load_host_config().auto_start
}

// Only startup operations share this lock. Other host settings can still
// be read and edited while the OS registers the launch task.
static STARTUP_STATUS: std::sync::Mutex<Option<Result<(), String>>> = std::sync::Mutex::new(None);

pub fn sync_auto_start(retry: bool) -> Result<(), String> {
    let mut status = STARTUP_STATUS.lock().map_err(|e| e.to_string())?;
    if !retry {
        if let Some(previous) = status.as_ref() {
            return previous.clone();
        }
    }
    let result = apply_auto_start(load_host_config().auto_start);
    *status = Some(result.clone());
    result
}

pub fn save_with_startup(
    enabled: bool,
    save: impl FnOnce() -> Result<(), String>,
) -> Result<(), String> {
    let mut status = STARTUP_STATUS.lock().map_err(|e| e.to_string())?;
    save_startup_change(
        &mut status,
        load_host_config().auto_start,
        enabled,
        apply_auto_start,
        save,
    )
}

fn save_startup_change(
    status: &mut Option<Result<(), String>>,
    previous: bool,
    enabled: bool,
    mut apply: impl FnMut(bool) -> Result<(), String>,
    save: impl FnOnce() -> Result<(), String>,
) -> Result<(), String> {
    if previous == enabled {
        return save();
    }
    apply(enabled).map_err(|err| format!("auto_start: {err}"))?;
    if let Err(err) = save() {
        let rollback = apply(previous);
        *status = Some(rollback.clone());
        rollback.map_err(|e| format!("auto_start: {e}"))?;
        return Err(err);
    }
    *status = Some(Ok(()));
    Ok(())
}

#[cfg(any(target_os = "macos", target_os = "linux", test))]
fn install_startup_file(path: &std::path::Path, contents: Option<&str>) -> Result<(), String> {
    if let Some(text) = contents {
        if fs::read_to_string(path).as_deref().ok() == Some(text) {
            return Ok(());
        }
        write_atomic(path, text)
    } else {
        match fs::remove_file(path) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
            result => result.map_err(|e| e.to_string()),
        }
    }
}

#[cfg(target_os = "macos")]
fn apply_auto_start(enabled: bool) -> Result<(), String> {
    let home = std::env::var_os("HOME")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
        .ok_or("Missing HOME")?;
    const APP_IDENTIFIER: &str = "io.xdesk.client";
    let plist_path = home
        .join("Library")
        .join("LaunchAgents")
        .join(format!("{APP_IDENTIFIER}.plist"));
    if !enabled {
        return install_startup_file(&plist_path, None);
    }
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let exe_str = exe.to_string_lossy();
    let escaped = exe_str
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;");
    let plist = format!(
            "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n\
<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n\
<plist version=\"1.0\">\n\
<dict>\n\
  <key>Label</key>\n\
  <string>{APP_IDENTIFIER}</string>\n\
  <key>ProgramArguments</key>\n\
  <array>\n\
    <string>{escaped}</string>\n\
    <string>--autostart</string>\n\
  </array>\n\
  <key>RunAtLoad</key>\n\
  <true/>\n\
</dict>\n\
</plist>\n"
        );
    install_startup_file(&plist_path, Some(&plist))
}

#[cfg(target_os = "windows")]
fn apply_auto_start(enabled: bool) -> Result<(), String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    set_windows_login_startup(
        windows_registry::CURRENT_USER,
        r"Software\Microsoft\Windows\CurrentVersion\Run",
        &exe,
        enabled,
    )?;
    // The Run value is per-user. Only an already elevated instance may
    // retire the old highest-privilege task, just as with the previous script.
    if unsafe { windows::Win32::UI::Shell::IsUserAnAdmin().as_bool() } {
        if let Err(error) = retire_windows_startup_task(&exe) {
            eprintln!("Could not retire the legacy XDesk startup task: {error}");
        }
    }
    Ok(())
}

#[cfg(target_os = "windows")]
fn set_windows_login_startup(
    root: &windows_registry::Key,
    path: &str,
    exe: &std::path::Path,
    enabled: bool,
) -> Result<(), String> {
    use std::os::windows::ffi::OsStrExt;
    use windows::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND};

    if enabled {
        let command: Vec<u8> = "\""
            .encode_utf16()
            .chain(exe.as_os_str().encode_wide())
            .chain("\" --login-autostart\0".encode_utf16())
            .flat_map(u16::to_le_bytes)
            .collect();
        root.create(path)
            .and_then(|key| key.set_bytes("XDesk", windows_registry::Type::String, &command))
            .map_err(|e| e.to_string())
    } else {
        let result = root
            .options()
            .write()
            .open(path)
            .and_then(|key| key.remove_value("XDesk"));
        match result {
            Err(e)
                if [ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND]
                    .into_iter()
                    .any(|code| e.code().0 == code.to_hresult().0) =>
            {
                Ok(())
            }
            result => result.map_err(|e| e.to_string()),
        }
    }
}

#[cfg(target_os = "windows")]
fn retire_windows_startup_task(exe: &std::path::Path) -> Result<(), String> {
    use std::os::windows::process::CommandExt;
    let root = std::env::var_os("SystemRoot").ok_or("Windows system directory missing")?;
    let result = std::process::Command::new(
        PathBuf::from(root).join(r"System32\WindowsPowerShell\v1.0\powershell.exe"),
    )
    .args([
        "-NoProfile",
        "-NonInteractive",
        "-Command",
        include_str!("windows_autostart.ps1"),
    ])
    .env("XDESK_STARTUP_EXE", exe)
    .creation_flags(0x08000000)
    .output()
    .map_err(|e| e.to_string())?;
    if result.status.success() {
        Ok(())
    } else {
        Err(String::from_utf8_lossy(&result.stderr).trim().to_string())
    }
}

#[cfg(target_os = "linux")]
fn apply_auto_start(enabled: bool) -> Result<(), String> {
    let base = std::env::var_os("XDG_CONFIG_HOME")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
        .or_else(|| {
            std::env::var_os("HOME")
                .map(PathBuf::from)
                .filter(|p| p.is_absolute())
                .map(|h| h.join(".config"))
        })
        .ok_or("Missing XDG_CONFIG_HOME and HOME")?;
    let path = base.join("autostart").join("xdesk.desktop");
    if !enabled {
        return install_startup_file(&path, None);
    }
    // current_exe points inside the transient mount for AppImage packages.
    let exe = match std::env::var_os("APPIMAGE")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
    {
        Some(path) => path,
        None => std::env::current_exe().map_err(|e| e.to_string())?,
    };
    let exec = exe.to_str().ok_or("Invalid executable path")?;
    if exec.contains(['\n', '\r']) {
        return Err("Invalid executable path".into());
    }
    let escaped = exec
        .replace('\\', r"\\\\")
        .replace('"', "\\\\\"")
        .replace('$', r"\\$")
        .replace('`', r"\\`")
        .replace('%', "%%");
    let desktop = format!(
        "[Desktop Entry]\nType=Application\nName=XDesk\nExec=\"{escaped}\" --autostart\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
    );
    install_startup_file(&path, Some(&desktop))
}

#[cfg(not(any(target_os = "linux", target_os = "windows", target_os = "macos")))]
fn apply_auto_start(_enabled: bool) -> Result<(), String> {
    Err("Unsupported operating system".into())
}

impl HostConfig {
    pub fn launcher_args(&self) -> String {
        let mut items = self.launchers.clone();
        for item in &mut items {
            if let Some(obj) = item.as_object_mut() {
                obj.remove("icon");
            }
        }
        serde_json::Value::Array(items).to_string()
    }
}

#[cfg(test)]
mod host_config_tests {
    use super::HostConfig;

    #[cfg(windows)]
    #[test]
    fn windows_login_startup_registration_is_idempotent() {
        use windows_registry::CURRENT_USER;

        struct TestKey(String);
        impl Drop for TestKey {
            fn drop(&mut self) {
                let _ = CURRENT_USER.remove_tree(&self.0);
            }
        }
        let key = TestKey(format!(r"Software\XDeskStartupTest-{}", std::process::id()));
        let exe = std::path::Path::new(r"C:\XDesk Install\xdesk-client.exe");
        super::set_windows_login_startup(CURRENT_USER, &key.0, exe, false).unwrap();
        let scratch = CURRENT_USER.create(&key.0).unwrap();
        scratch.set_string("Unrelated", "leave me").unwrap();
        super::set_windows_login_startup(CURRENT_USER, &key.0, exe, true).unwrap();
        assert_eq!(
            scratch.get_string("XDesk").unwrap(),
            format!("\"{}\" --login-autostart", exe.display())
        );
        super::set_windows_login_startup(CURRENT_USER, &key.0, exe, false).unwrap();
        super::set_windows_login_startup(CURRENT_USER, &key.0, exe, false).unwrap();
        assert!(scratch.get_string("XDesk").is_err());
        assert_eq!(scratch.get_string("Unrelated").unwrap(), "leave me");
    }

    #[test]
    fn failed_startup_registration_never_commits_settings() {
        let mut status = Some(Ok(()));
        let result = super::save_startup_change(
            &mut status,
            false,
            true,
            |_| Err("denied".into()),
            || panic!("must not commit"),
        );
        assert_eq!(result.unwrap_err(), "auto_start: denied");
        assert_eq!(status, Some(Ok(())));
    }

    #[test]
    fn startup_registration_rolls_back_on_write_failure() {
        let mut status = None;
        let mut changes = vec![];
        let result = super::save_startup_change(
            &mut status,
            true,
            false,
            |next| {
                changes.push(next);
                Ok(())
            },
            || Err("disk full".into()),
        );
        assert_eq!(result.unwrap_err(), "disk full");
        assert_eq!(changes, vec![false, true]);
        assert_eq!(status, Some(Ok(())));
        super::save_startup_change(
            &mut status,
            true,
            true,
            |_| panic!("unchanged settings must not register again"),
            || Ok(()),
        )
        .unwrap();
    }

    #[test]
    fn startup_file_failures_are_visible_and_removal_is_idempotent() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("test-startup");
        super::install_startup_file(&path, None).unwrap();
        super::install_startup_file(&path, Some("first")).unwrap();
        super::install_startup_file(&path, Some("second")).unwrap();
        assert_eq!(std::fs::read_to_string(&path).unwrap(), "second");
        assert!(super::install_startup_file(&path.join("child"), Some("fail")).is_err());
        assert!(super::install_startup_file(dir.path(), None).is_err());
        super::install_startup_file(&path, None).unwrap();
        assert!(!path.exists());
    }

    #[test]
    fn new_desktops_wait_for_an_explicit_role() {
        let dir = tempfile::tempdir().unwrap();
        let defaults = super::load_host_config_at(&dir.path().join("host_config.json"));
        assert_eq!(defaults.desktop_role, Some(super::DesktopRole::Pending));
        assert!(!defaults.allow_remote_control && defaults.show_host_sessions);
        assert!(defaults.account_access_scope.is_none());
        assert!(!defaults.allow_terminal);
        assert!(defaults.disable_files && !defaults.port_forward.enabled);
        assert!(!defaults.auto_start && !defaults.virtual_display);
    }

    #[test]
    fn saved_account_and_controller_choices_survive_reload() {
        use super::DesktopRole::*;
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("host_config.json");
        for (role, allowed) in [
            (Host, true),
            (Both, true),
            (Host, false),
            (Controller, false),
        ] {
            let saved = HostConfig {
                account_access_scope: (role != Controller)
                    .then(|| r#"["https://desktop.test","one"]"#.into()),
                custom_server_url: Some("https://desktop.test".into()),
                desktop_role: Some(role),
                allow_remote_control: allowed,
                ..HostConfig::default()
            };
            std::fs::write(&path, serde_json::to_vec(&saved).unwrap()).unwrap();
            assert_eq!(super::load_host_config_at(&path), saved);
        }
    }

    #[test]
    fn upgrading_an_unbound_host_requires_a_new_choice() {
        use super::DesktopRole::*;
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("host_config.json");
        let mut saved = serde_json::to_value(HostConfig {
            custom_server_url: Some("https://desktop.test".into()),
            ..HostConfig::default()
        })
        .unwrap();
        saved.as_object_mut().unwrap().remove("desktop_role");
        saved
            .as_object_mut()
            .unwrap()
            .remove("account_access_scope");
        for role in [
            None,
            Some(Host),
            Some(Both),
            Some(Pending),
            Some(Controller),
        ] {
            if let Some(r) = &role {
                saved["desktop_role"] = serde_json::to_value(r).unwrap();
            }
            for allowed in [true, false] {
                if !allowed && role == Some(Controller) {
                    continue;
                }
                saved["allow_remote_control"] = allowed.into();
                std::fs::write(&path, saved.to_string()).unwrap();
                let loaded = super::load_host_config_at(&path);
                assert_eq!(loaded.desktop_role, Some(Pending));
                assert!(!loaded.allow_remote_control);
                assert!(loaded.account_access_scope.is_none());
                assert_eq!(super::effective_server_url(&loaded), "https://desktop.test");
            }
        }
    }

    #[test]
    fn invalid_or_changed_account_binding_pauses_hosting() {
        use super::DesktopRole::*;
        let mut config = HostConfig {
            custom_server_url: Some("https://desktop.test".into()),
            account_access_scope: Some(r#"["https://desktop.test","alice"]"#.into()),
            desktop_role: Some(Both),
            allow_remote_control: true,
            ..Default::default()
        };
        config.restore_role();
        assert_eq!(config.desktop_role, Some(Both));
        assert!(config.allow_remote_control);
        let mut no_role = config.clone();
        no_role.desktop_role = None;
        no_role.restore_role();
        assert_eq!(no_role.desktop_role, Some(Pending));
        assert!(!no_role.allow_remote_control);
        for scope in [
            "",
            "null",
            r#"["https://desktop.test",""]"#,
            r#"["https://other.test","alice"]"#,
        ] {
            let mut candidate = config.clone();
            candidate.account_access_scope = Some(scope.into());
            candidate.restore_role();
            assert!(!candidate.allow_remote_control);
            assert_eq!(candidate.desktop_role, Some(Pending));
        }
        super::save_server(&mut config, Some("https://other.test".into()), None).unwrap();
        assert!(!config.allow_remote_control);
        assert_eq!(config.desktop_role, Some(Pending));
    }

    #[test]
    fn incomplete_or_unknown_host_settings_do_not_enable_access() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("host_config.json");
        let mut saved = serde_json::to_value(HostConfig::default()).unwrap();
        saved["obsolete"] = true.into();
        std::fs::write(&path, saved.to_string()).unwrap();
        assert!(!super::load_host_config_at(&path).allow_remote_control);
        saved.as_object_mut().unwrap().remove("obsolete");
        for key in [
            "allow_remote_control",
            "allow_terminal",
            "virtual_display_hz",
        ] {
            let mut partial = saved.clone();
            partial.as_object_mut().unwrap().remove(key);
            std::fs::write(&path, partial.to_string()).unwrap();
            let loaded = super::load_host_config_at(&path);
            assert!(!loaded.allow_remote_control && !loaded.allow_terminal && loaded.disable_files);
            assert!(!loaded.auto_start && !loaded.port_forward.enabled);
        }
    }

    #[test]
    fn pins_are_scoped_to_https_host_and_port_and_never_replaced_implicitly() {
        let mut cfg = HostConfig {
            insecure_tls_url: Some("https://desk.home/App".into()),
            ..HostConfig::default()
        };
        let address = "https://desk.home/App";
        assert_eq!(
            super::normalize_server_url("  HTTPS://DESK.HOME:443/App/  "),
            address
        );
        assert_eq!(super::server_pin(&cfg, address), None);
        let pin = "3A".repeat(32);
        let set = |cfg: &mut HostConfig, val: Option<String>| {
            super::save_server(cfg, Some(address.into()), val)
        };
        assert!(set(&mut cfg, Some("bad".into())).is_err());
        set(&mut cfg, Some(pin.clone())).unwrap();
        let ipv6 = "https://[FD00:0000::1]:8443/";
        super::save_server(&mut cfg, Some(ipv6.into()), Some("5B".repeat(32))).unwrap();
        let mut cfg: HostConfig =
            serde_json::from_str(&serde_json::to_string(&cfg).unwrap()).unwrap();
        assert_eq!(
            super::server_pin(&cfg, "HTTPS://DESK.HOME:443/app"),
            Some(pin.clone())
        );
        assert_eq!(super::server_pin(&cfg, "http://desk.home/App"), None);
        assert_eq!(super::server_pin(&cfg, "https://desk.home:8443/App"), None);
        assert_eq!(
            super::server_pin(&cfg, "https://[fd00::1]:8443"),
            Some("5B".repeat(32))
        );
        assert!(set(&mut cfg, Some("41".repeat(32))).is_err());
        assert!(set(&mut cfg, None).is_err());
        assert_eq!(super::server_pin(&cfg, address), Some(pin));
    }
}
