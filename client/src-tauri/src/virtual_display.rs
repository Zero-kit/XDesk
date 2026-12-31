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

// Match values rather than localized PnPUtil labels. x64 and ARM64 packages
// have different revision numbers within the same 26.12.3 release.
#[cfg(any(windows, test))]
fn staged_vdd(output: &[u8]) -> &'static str {
    let text = String::from_utf8_lossy(output).replace(['\0', '\r'], "");
    let mut status = "missing";
    for package in text.split("\n\n") {
        if !package.lines().any(|line| {
            line.rsplit([':', '：']).next().unwrap_or("").trim().eq_ignore_ascii_case("mttvdd.inf")
        }) {
            continue;
        }
        if package.split_whitespace().any(|word| {
            word.strip_prefix("26.12.3.").is_some_and(|revision| revision.parse::<u32>().is_ok())
        }) {
            return "ready";
        }
        status = "other";
    }
    status
}

#[tauri::command]
pub async fn virtual_driver_status() -> Result<&'static str, ()> {
    #[cfg(windows)]
    return tauri::async_runtime::spawn_blocking(|| {
        use std::os::windows::process::CommandExt;
        let tool = std::path::PathBuf::from(std::env::var_os("SystemRoot").ok_or(())?)
            .join(r"System32\pnputil.exe");
        let result = Command::new(tool)
            .arg("/enum-drivers")
            .creation_flags(0x08000000)
            .output()
            .map_err(|_| ())?;
        if !result.status.success() || result.stdout.is_empty() {
            return Err(());
        }
        Ok(staged_vdd(&result.stdout))
    })
    .await
    .map_err(|_| ())?;
    #[cfg(not(windows))]
    Err(())
}

#[tauri::command]
pub async fn install_virtual_driver() -> Result<(), String> {
    #[cfg(windows)]
    return tauri::async_runtime::spawn_blocking(|| {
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
    })
    .await
    .map_err(|err| err.to_string())?;
    #[cfg(not(windows))]
    Err("Windows".into())
}

#[tauri::command]
pub async fn can_remove_virtual_driver() -> bool {
    #[cfg(windows)]
    return tauri::async_runtime::spawn_blocking(|| {
        use windows_registry::{Type, LOCAL_MACHINE};
        let Ok(key) = LOCAL_MACHINE.open(r"SOFTWARE\XDesk\VirtualDisplayPackages") else {
            return false;
        };
        key.values().is_ok_and(|mut values| {
            values.any(|(name, value)| {
                name.starts_with("oem")
                    && name.ends_with(".inf")
                    && value.ty() == Type::String
                    && String::try_from(value).is_ok_and(|marker| {
                        marker.split_once('/').is_some_and(|(digest, ticks)| {
                            digest.len() == 64
                                && digest.bytes().all(|b| b.is_ascii_hexdigit())
                                && ticks.parse::<u64>().is_ok()
                        })
                    })
            })
        })
    })
    .await
    .unwrap_or(false);
    #[cfg(not(windows))]
    false
}

#[tauri::command]
pub async fn remove_virtual_driver() -> Result<(), String> {
    #[cfg(windows)]
    return tauri::async_runtime::spawn_blocking(|| {
        use std::os::windows::process::CommandExt;
        let root = std::env::var_os("SystemRoot").ok_or("driver_remove_failed")?;
        // The Windows desktop executable already requests administrator rights.
        let status = Command::new(
            std::path::PathBuf::from(root).join(r"System32\WindowsPowerShell\v1.0\powershell.exe"),
        )
        .args([
            "-NoProfile",
            "-NonInteractive",
            "-Command",
            include_str!("remove_vdd.ps1"),
        ])
        .creation_flags(0x08000000)
        .status()
        .map_err(|_| "driver_remove_failed")?;
        match status.code() {
            Some(0) => Ok(()),
            Some(20) => Err("driver_unmanaged".into()),
            Some(21) => Err("driver_in_use".into()),
            _ => Err("driver_remove_failed".into()),
        }
    })
    .await
    .map_err(|_| "driver_remove_failed".to_string())?;
    #[cfg(not(windows))]
    Err("driver_remove_failed".into())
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
    return tauri::async_runtime::spawn_blocking(|| {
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
    })
    .await
    .ok()
    .flatten();
    #[cfg(not(target_os = "linux"))]
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn detects_staged_vdd_across_languages_and_versions() {
        // Chinese Windows console output (CP936) need not be valid UTF-8.
        let current = b"\xd4\xad\xca\xbc\xc3\xfb\xb3\xc6: MttVDD.inf\r\n\xc7\xfd\xb6\xaf\xb3\xcc\xd0\xf2\xb0\xe6\xb1\xbe: 12/03/2026 26.12.3.103\r\n";
        assert_eq!(staged_vdd(current), "ready");
        let wide: Vec<u8> = "Original Name: mttvdd.inf\r\nVersion: 26.12.3.105"
            .encode_utf16().flat_map(u16::to_le_bytes).collect();
        assert_eq!(staged_vdd(&wide), "ready");
        assert_eq!(staged_vdd(b"Original Name: NotMttVDD.inf"), "missing");
        assert_eq!(staged_vdd(b"Name: MttVDD.inf\nVersion: 1.2.3.4\n\nName: other.inf\nVersion: 26.12.3.103"), "other");
    }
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
