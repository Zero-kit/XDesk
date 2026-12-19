use serde::{Deserialize, Serialize};
use std::fs;
use std::path::PathBuf;

/// Compile-time baked-in self-hosted server URL for zero-config installers.
pub fn baked_server_url() -> String {
    option_env!("XDESK_SERVER_URL")
        .filter(|s| !s.trim().is_empty())
        .unwrap_or("http://localhost:8080")
        .trim_end_matches('/')
        .to_string()
}

fn default_virtual_res() -> String {
    "2560x1440".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct HostConfig {
    pub allow_remote_control: bool,
    pub auto_start: bool,
    pub lock_on_disconnect: bool,
    pub virtual_display: bool,
    #[serde(default = "default_virtual_res")]
    pub virtual_display_res: String,
    pub privacy_screen: bool,
    pub encoder: String,
    pub input_injection: String,
    #[serde(default)]
    pub custom_server_url: Option<String>,
}

impl Default for HostConfig {
    fn default() -> Self {
        Self {
            allow_remote_control: true,
            auto_start: true,
            lock_on_disconnect: false,
            virtual_display: true,
            virtual_display_res: default_virtual_res(),
            privacy_screen: false,
            encoder: "auto".to_string(),
            input_injection: "sendinput".to_string(),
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
    if let Ok(raw) = fs::read_to_string(path) {
        if let Ok(cfg) = serde_json::from_str::<HostConfig>(&raw) {
            return cfg;
        }
    }
    HostConfig::default()
}

pub fn save_host_config(cfg: &HostConfig) -> Result<(), String> {
    let path = config_path();
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| e.to_string())?;
    }
    let json = serde_json::to_string_pretty(cfg).map_err(|e| e.to_string())?;
    fs::write(path, json).map_err(|e| e.to_string())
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
