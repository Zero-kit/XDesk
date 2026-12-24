use crate::product;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::PathBuf;

/// Compile-time baked-in self-hosted server URL for zero-config installers.
pub fn baked_server_url() -> String {
    option_env!("XDESK_SERVER_URL")
        .filter(|s| !s.trim().is_empty())
        .unwrap_or(product::DEFAULT_SERVER_URL)
        .trim_end_matches('/')
        .to_string()
}

fn default_allow_terminal() -> bool {
    product::ALLOW_TERMINAL
}

fn default_show_host_sessions() -> bool { true }

fn default_virtual_hz() -> u32 { product::VIRTUAL_DISPLAY_HZ }

fn default_virtual_res() -> String {
    product::VIRTUAL_DISPLAY_RES.to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct HostConfig {
    pub allow_remote_control: bool,
    #[serde(default = "default_show_host_sessions")]
    pub show_host_sessions: bool,
    pub auto_start: bool,
    #[serde(default = "default_allow_terminal")]
    pub allow_terminal: bool,
    #[serde(default)]
    pub port_forward: crate::port_forward::ForwardSettings,
    #[serde(default)]
    pub port_forward_revision: u64,
    #[serde(default)]
    pub launchers: Vec<serde_json::Value>,
    #[serde(default)]
    pub disable_files: bool,
    pub lock_on_disconnect: bool,
    pub virtual_display: bool,
    #[serde(default = "default_virtual_res")]
    pub virtual_display_res: String,
    #[serde(default = "default_virtual_hz")]
    pub virtual_display_hz: u32,
    pub privacy_screen: bool,
    pub encoder: String,
    pub input_injection: String,
    #[serde(default)]
    pub custom_server_url: Option<String>,
}

impl Default for HostConfig {
    fn default() -> Self {
        Self {
            allow_remote_control: product::ALLOW_REMOTE_CONTROL,
            show_host_sessions: true,
            auto_start: product::AUTO_START,
            allow_terminal: default_allow_terminal(),
            port_forward: Default::default(),
            port_forward_revision: 0,
            launchers: Vec::new(),
            disable_files: product::DISABLE_FILES,
            lock_on_disconnect: product::LOCK_ON_DISCONNECT,
            virtual_display: product::VIRTUAL_DISPLAY,
            virtual_display_res: default_virtual_res(),
            virtual_display_hz: default_virtual_hz(),
            privacy_screen: product::PRIVACY_SCREEN,
            encoder: product::ENCODER.to_string(),
            input_injection: product::INPUT_INJECTION.to_string(),
            custom_server_url: None,
        }
    }
}

pub fn effective_server_url(cfg: &HostConfig) -> String {
    if let Some(custom) = &cfg.custom_server_url {
        let trimmed = custom.trim().trim_end_matches('/');
        if !trimmed.is_empty() {
            return trimmed.to_string();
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
    let path = config_path();
    match fs::read_to_string(path) {
        Ok(raw) => {
            if let Ok(cfg) = serde_json::from_str::<HostConfig>(&raw) {
                return cfg;
            }
        }
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => return HostConfig::default(),
        Err(_) => {}
    }
    // A damaged or unreadable file may contain an explicit opt-out.
    let mut config = HostConfig { allow_terminal: false, ..HostConfig::default() };
    config.port_forward.enabled = false;
    config
}

pub fn edit_host_config(edit: impl FnOnce(&mut HostConfig)) -> Result<HostConfig, String> {
    static WRITE: std::sync::Mutex<()> = std::sync::Mutex::new(());
    let _guard = WRITE.lock().map_err(|e| e.to_string())?;
    let mut config = load_host_config();
    edit(&mut config);
    save_host_config(&config)?;
    Ok(config)
}

fn save_host_config(cfg: &HostConfig) -> Result<(), String> {
    let path = config_path();
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let json = serde_json::to_string_pretty(cfg).map_err(|e| e.to_string())?;
    use std::io::Write;
    let parent = path.parent().ok_or("Missing configuration directory")?;
    let mut file = tempfile::NamedTempFile::new_in(parent).map_err(|e| e.to_string())?;
    file.write_all(json.as_bytes()).map_err(|e| e.to_string())?;
    file.persist(path).map_err(|e| e.to_string())?;
    Ok(())
}

pub fn is_silent_launch() -> bool {
    std::env::args()
        .skip(1)
        .any(|a| a == "--autostart" || a == "--silent" || a == "--minimized")
}

pub fn apply_auto_start(enabled: bool) {
    #[cfg(target_os = "macos")]
    {
        let Some(home) = std::env::var_os("HOME").map(PathBuf::from) else {
            return;
        };
        const APP_IDENTIFIER: &str = "io.xdesk.client";
        let plist_dir = home.join("Library").join("LaunchAgents");
        let plist_path = plist_dir.join(format!("{APP_IDENTIFIER}.plist"));
        if !enabled {
            let _ = fs::remove_file(plist_path);
            return;
        }
        let Ok(exe) = std::env::current_exe() else {
            return;
        };
        let _ = fs::create_dir_all(&plist_dir);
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
        let _ = fs::write(plist_path, plist);
    }

    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        use std::process::Command;
        const CREATE_NO_WINDOW: u32 = 0x08000000;
        const RUN_KEY: &str = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";
        const TASK_NAME: &str = "XDesk";

        // Remove legacy HKCU Run entry since requireAdministrator binaries are blocked there.
        let _ = Command::new("reg")
            .args(["delete", RUN_KEY, "/v", TASK_NAME, "/f"])
            .creation_flags(CREATE_NO_WINDOW)
            .status();

        if enabled {
            if let Ok(exe) = std::env::current_exe() {
                let tr = format!("\"{}\" --autostart", exe.to_string_lossy());
                let _ = Command::new("schtasks")
                    .args([
                        "/Create",
                        "/TN",
                        TASK_NAME,
                        "/SC",
                        "ONLOGON",
                        "/RL",
                        "HIGHEST",
                        "/TR",
                        &tr,
                        "/F",
                    ])
                    .creation_flags(CREATE_NO_WINDOW)
                    .status();
            }
        } else {
            let _ = Command::new("schtasks")
                .args(["/Delete", "/TN", TASK_NAME, "/F"])
                .creation_flags(CREATE_NO_WINDOW)
                .status();
        }
    }

    #[cfg(target_os = "linux")]
    {
        let config_home = std::env::var_os("XDG_CONFIG_HOME")
            .map(PathBuf::from)
            .or_else(|| std::env::var_os("HOME").map(|h| PathBuf::from(h).join(".config")));
        let Some(base) = config_home else {
            return;
        };
        let dir = base.join("autostart");
        let path = dir.join("xdesk.desktop");
        if !enabled {
            let _ = fs::remove_file(path);
            return;
        }
        let Ok(exe) = std::env::current_exe() else {
            return;
        };
        let _ = fs::create_dir_all(&dir);
        let desktop = format!(
            "[Desktop Entry]\n\
Type=Application\n\
Name=XDesk\n\
Exec=\"{}\" --autostart\n\
Terminal=false\n\
X-GNOME-Autostart-enabled=true\n",
            exe.to_string_lossy()
        );
        let _ = fs::write(path, desktop);
    }
}

impl HostConfig {
    pub fn launcher_args(&self) -> String {
        let mut items = self.launchers.clone();
        for item in &mut items {
            if let Some(obj) = item.as_object_mut() { obj.remove("icon"); }
        }
        serde_json::Value::Array(items).to_string()
    }
}

#[cfg(test)]
mod host_config_tests {
    use super::HostConfig;

    #[test]
    fn legacy_refresh_rate() {
        let mut saved = serde_json::to_value(HostConfig::default()).unwrap();
        saved.as_object_mut().unwrap().remove("virtual_display_hz");
        assert_eq!(serde_json::from_value::<HostConfig>(saved).unwrap().virtual_display_hz, crate::product::VIRTUAL_DISPLAY_HZ);
    }

    #[test]
    fn terminal_defaults_on_and_respects_saved_choice() {
        let defaults = HostConfig::default();
        assert!(defaults.allow_terminal);
        let mut saved = serde_json::to_value(defaults).unwrap();
        saved.as_object_mut().unwrap().remove("allow_terminal");
        assert!(serde_json::from_value::<HostConfig>(saved.clone()).unwrap().allow_terminal);
        saved["allow_terminal"] = false.into();
        assert!(!serde_json::from_value::<HostConfig>(saved).unwrap().allow_terminal);
    }
}
