use crate::host_manager::HostProcessManager;
use tauri::Manager;

#[derive(serde::Serialize)]
pub struct DeviceInfo {
    pub hostname: String,
    pub os: String,
    pub arch: String,
}

pub fn collect_device_info() -> DeviceInfo {
    let os = match std::env::consts::OS {
        "macos" => "macOS",
        "windows" => "Windows",
        other => other,
    }
    .to_string();
    let arch = std::env::consts::ARCH.to_string();

    #[cfg(target_os = "macos")]
    let hostname = std::process::Command::new("scutil")
        .args(["--get", "ComputerName"])
        .output()
        .ok()
        .and_then(|o| {
            if o.status.success() {
                let s = String::from_utf8_lossy(&o.stdout).trim().to_string();
                if !s.is_empty() {
                    return Some(s);
                }
            }
            None
        })
        .or_else(|| {
            std::process::Command::new("hostname")
                .output()
                .ok()
                .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
                .filter(|s| !s.is_empty())
        })
        .unwrap_or_else(|| "Mac".to_string());

    #[cfg(not(target_os = "macos"))]
    let hostname = std::env::var("COMPUTERNAME")
        .or_else(|_| std::env::var("HOSTNAME"))
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .or_else(|| {
            let mut cmd = std::process::Command::new("hostname");
            #[cfg(target_os = "windows")]
            {
                use std::os::windows::process::CommandExt;
                cmd.creation_flags(0x08000000);
            }
            cmd.output()
                .ok()
                .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
                .filter(|s| !s.is_empty())
        })
        .unwrap_or_else(|| "Desktop".to_string());

    DeviceInfo { hostname, os, arch }
}

pub fn resolve_sidecar_binary(app: &tauri::AppHandle, base_name: &str) -> Option<std::path::PathBuf> {
    let bin_name = if cfg!(target_os = "windows") {
        format!("{}.exe", base_name)
    } else {
        base_name.to_string()
    };
    if let Ok(res_dir) = app.path().resource_dir() {
        let p = res_dir.join(&bin_name);
        if p.exists() {
            return Some(p);
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            let p1 = dir.join(&bin_name);
            if p1.exists() {
                return Some(p1);
            }
            let p2 = dir.join("resources").join(&bin_name);
            if p2.exists() {
                return Some(p2);
            }
            if let Some(contents_dir) = dir.parent() {
                let p3 = contents_dir.join("Resources").join(&bin_name);
                if p3.exists() {
                    return Some(p3);
                }
            }
        }
    }
    let dev_bin = std::path::PathBuf::from("../../bin").join(&bin_name);
    if dev_bin.exists() {
        return Some(dev_bin);
    }
    let local_bin = std::path::PathBuf::from("./bin").join(&bin_name);
    if local_bin.exists() {
        return Some(local_bin);
    }
    None
}

#[cfg(target_os = "windows")]
pub fn probe_windows_encoders(app: &tauri::AppHandle) -> Option<Vec<&'static str>> {
    use std::os::windows::process::CommandExt;
    use std::process::{Command, Stdio};
    use std::time::{Duration, Instant};

    let ffmpeg = resolve_sidecar_binary(app, "ffmpeg")?;
    let mut available = Vec::new();
    for (encoder, name) in [("h264_nvenc", "NVENC"), ("h264_amf", "AMF"), ("h264_qsv", "QSV")] {
        let mut child = Command::new(&ffmpeg)
            .args(["-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=size=320x240", "-frames:v", "1",
                "-pix_fmt", "nv12", "-c:v", encoder, "-f", "null", "-"])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .creation_flags(0x08000000) // CREATE_NO_WINDOW
            .spawn().ok()?;
        let deadline = Instant::now() + Duration::from_secs(4);
        loop {
            match child.try_wait() {
                Ok(Some(status)) => {
                    if status.success() {
                        available.push(name);
                    }
                    break;
                }
                Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(50)),
                _ => {
                    let _ = child.kill();
                    let _ = child.wait();
                    break;
                }
            }
        }
    }
    Some(available)
}

pub fn open_external_url_os(url: &str) -> Result<bool, String> {
    let clean = url.trim();
    if clean.chars().any(char::is_control)
        || (!clean.starts_with("https://") && !clean.starts_with("http://"))
    {
        return Err("unsupported URL scheme".to_string());
    }
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(clean)
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(true);
    }
    #[cfg(target_os = "windows")]
    {
        use windows::core::{w, PCWSTR};
        use windows::Win32::Foundation::HWND;
        use windows::Win32::System::Com::{CoInitializeEx, CoUninitialize, COINIT_APARTMENTTHREADED, COINIT_DISABLE_OLE1DDE};
        use windows::Win32::UI::{Shell::ShellExecuteW, WindowsAndMessaging::SW_SHOWNORMAL};

        let url: Vec<u16> = clean.encode_utf16().chain(std::iter::once(0)).collect();
        // Shell extensions may require an STA. A fresh thread has no previous COM mode.
        return std::thread::Builder::new()
            .name("xdesk-open-url".into())
            .spawn(move || {
                let result = unsafe {
                    CoInitializeEx(None, COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE)
                        .ok()
                        .map_err(|e| e.to_string())?;
                    let result = ShellExecuteW(
                        HWND::default(),
                        w!("open"),
                        PCWSTR(url.as_ptr()),
                        PCWSTR::null(),
                        PCWSTR::null(),
                        SW_SHOWNORMAL,
                    );
                    CoUninitialize();
                    result
                };
                let status = result.0 as isize;
                if status > 32 {
                    Ok(true)
                } else {
                    Err(format!("Could not open URL (ShellExecuteW: {status})"))
                }
            })
            .map_err(|error| error.to_string())?
            .join()
            .map_err(|_| "URL opener thread stopped unexpectedly".to_owned())?;
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        std::process::Command::new("xdg-open")
            .arg(clean)
            .spawn()
            .map_err(|e| e.to_string())?;
        return Ok(true);
    }
}

pub fn open_log_dir_os() -> Result<String, String> {
    let dir = HostProcessManager::state_dir();
    let _ = std::fs::create_dir_all(&dir);
    let path_str = dir.to_string_lossy().to_string();
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg(&dir)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        std::process::Command::new("explorer")
            .arg(&dir)
            .creation_flags(0x08000000)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        std::process::Command::new("xdg-open")
            .arg(&dir)
            .spawn()
            .map_err(|e| e.to_string())?;
    }
    Ok(path_str)
}

pub fn read_recent_log_file(filename: &str, max_lines: Option<usize>) -> String {
    let limit = max_lines.unwrap_or(60).clamp(1, 200);
    let state_dir = HostProcessManager::state_dir();
    let log_path = state_dir.join(filename);
    #[cfg(target_os = "windows")]
    if filename == "host.log" && HostProcessManager::query_windows_service_status().running {
        if let Ok(program_data) = std::env::var("ProgramData") {
            let service_log = std::path::PathBuf::from(&program_data)
                .join("XDesk-Service-Logs")
                .join("service.log");
            match std::fs::read_to_string(&service_log) {
                Ok(content) => return tail_log_lines(&content, limit),
                Err(error) if error.kind() == std::io::ErrorKind::PermissionDenied => {
                    return format!(
                        "Windows service log requires administrator access. {}",
                        service_log.display()
                    );
                }
                Err(_) => return String::new(),
            }
        }
        return String::new();
    }
    let Ok(content) = std::fs::read_to_string(&log_path) else {
        return String::new();
    };
    tail_log_lines(&content, limit)
}

fn tail_log_lines(content: &str, limit: usize) -> String {
    let lines: Vec<&str> = content.lines().collect();
    let start = lines.len().saturating_sub(limit);
    lines[start..].join("\n")
}

pub fn restart_app_os(app: &tauri::AppHandle, manager: &HostProcessManager) -> Result<(), String> {
    manager.stop();
    #[cfg(target_os = "macos")]
    {
        if let Ok(exe) = std::env::current_exe() {
            for anc in exe.ancestors() {
                if anc.extension().and_then(|e| e.to_str()) == Some("app") {
                    let _ = std::process::Command::new("bash")
                        .args(["-c", "sleep 0.35; open -n \"$1\"", "_"])
                        .arg(anc)
                        .spawn();
                    app.exit(0);
                    return Ok(());
                }
            }
        }
    }
    app.restart();
}

#[cfg(target_os = "windows")]
pub fn align_os_cursor(x: i32, y: i32) {
    use windows::Win32::UI::WindowsAndMessaging::SetCursorPos;
    unsafe {
        let _ = SetCursorPos(x, y);
    }
}

#[cfg(not(target_os = "windows"))]
pub fn align_os_cursor(_x: i32, _y: i32) {}
