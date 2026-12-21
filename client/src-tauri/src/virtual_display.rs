use std::process::Command;

pub fn configure(cmd: &mut Command, enabled: bool, resolution: &str, hz: u32) {
    if enabled {
        cmd.arg("-auto-virtual-display");
    }
    if !resolution.trim().is_empty() {
        cmd.arg("-virtual-res").arg(resolution.trim());
    }
    let hz = if matches!(hz, 60 | 120) { hz } else { crate::product::VIRTUAL_DISPLAY_HZ };
    cmd.arg("-virtual-hz").arg(hz.to_string());
}

#[tauri::command]
pub async fn install_virtual_driver() -> Result<(), String> {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        let exe = std::path::PathBuf::from(std::env::var_os("SystemRoot").ok_or("SystemRoot")?)
            .join(r"System32\WindowsPowerShell\v1.0\powershell.exe");
        let status = Command::new(exe)
            .creation_flags(0x08000000)
            .args([
                "-NoProfile",
                "-NonInteractive",
                "-Command",
                include_str!("install_vdd.ps1"),
            ])
            .status()
            .map_err(|e| e.to_string())?;
        if status.success() {
            return Ok(());
        }
        return Err(format!("VDD {:?}", status.code()));
    }
    #[cfg(not(windows))]
    Err("Windows".into())
}

#[cfg(any(target_os = "linux", test))]
fn active_virtual(line: &str) -> Option<&str> {
    let mut words = line.split_whitespace();
    let name = words.next()?;
    let upper = name.to_ascii_uppercase();
    if words.next()? != "connected"
        || !["VIRTUAL", "DUMMY", "HEADLESS", "VKMS"]
            .iter()
            .any(|p| upper.starts_with(p))
    {
        return None;
    }
    words
        .any(|w| w.contains('x') && (w.contains('+') || w.contains('-')))
        .then_some(name)
}

#[tauri::command]
pub async fn linux_outputs() -> Option<serde_json::Value> {
    #[cfg(target_os = "linux")]
    {
        use std::{env, fs};
        let desktop = env::var("XDG_CURRENT_DESKTOP")
            .unwrap_or_default()
            .to_lowercase();
        let wayland = env::var_os("WAYLAND_DISPLAY").is_some()
            || env::var("XDG_SESSION_TYPE").as_deref() == Ok("wayland");
        let kind = if !wayland {
            "x11"
        } else if desktop.contains("kde") {
            "kde"
        } else if desktop.contains("gnome") {
            "gnome"
        } else if ["sway", "hyprland", "wayfire", "river"]
            .iter()
            .any(|s| desktop.contains(s))
        {
            "wlroots"
        } else {
            "wayland"
        };
        let mut outputs = std::collections::BTreeSet::new();
        let mut probed = false;
        if env::var_os("DISPLAY").is_some() {
            if let Ok(result) = Command::new("xrandr").arg("--current").output() {
                if result.status.success() {
                    probed = true;
                    for name in String::from_utf8_lossy(&result.stdout)
                        .lines()
                        .filter_map(active_virtual)
                    {
                        outputs.insert(name.to_owned());
                    }
                }
            }
        }
        if let Ok(entries) = fs::read_dir("/sys/class/drm") {
            for item in entries.flatten() {
                let path = item.path();
                let name = item.file_name().to_string_lossy().into_owned();
                if let Ok(status) = fs::read_to_string(path.join("status")) {
                    probed = true;
                    if name.to_lowercase().contains("-virtual-")
                        && status.trim() == "connected"
                        && fs::read_to_string(path.join("enabled"))
                            .unwrap_or_default()
                            .trim()
                            == "enabled"
                    {
                        outputs.insert(name);
                    }
                }
            }
        }
        return Some(serde_json::json!({"kind":kind,"outputs":outputs,"probed":probed}));
    }
    #[cfg(not(target_os = "linux"))]
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn output_detection() {
        assert_eq!(
            active_virtual("Virtual-1 connected primary 1920x1080+0+0"),
            Some("Virtual-1")
        );
        assert_eq!(active_virtual("Virtual-2 connected (normal)"), None);
        assert_eq!(active_virtual("DP-2 connected 1920x1080+0+0"), None);
    }
    #[test]
    fn refresh_uses_configured_default() {
        let mut cmd = Command::new("host");
        configure(&mut cmd, true, crate::product::VIRTUAL_DISPLAY_RES, 0);
        assert_eq!(cmd.get_args().last().unwrap().to_str().unwrap(), crate::product::VIRTUAL_DISPLAY_HZ.to_string());
    }
}
