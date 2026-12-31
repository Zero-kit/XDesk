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
    find_sidecar_binary(
        base_name,
        app.path().resource_dir().ok().as_deref(),
        std::env::current_exe().ok().as_deref(),
    )
}

pub(crate) fn find_sidecar_binary(
    base_name: &str,
    resource_dir: Option<&std::path::Path>,
    executable: Option<&std::path::Path>,
) -> Option<std::path::PathBuf> {
    use std::path::Path;

    let bin_name = if cfg!(target_os = "windows") {
        format!("{base_name}.exe")
    } else {
        base_name.to_owned()
    };
    let exe_dir = executable.and_then(Path::parent);
    let contents = exe_dir.and_then(Path::parent);

    #[cfg(target_os = "macos")]
    if base_name == "xdesk-host" {
        if let Some(contents) = contents.filter(|dir| dir.ends_with("Contents")) {
            let host = crate::host_manager::bundled_host(contents);
            if host.is_file() {
                return Some(host);
            }
        }
    }

    [
        resource_dir.map(|dir| dir.join(&bin_name)),
        exe_dir.map(|dir| dir.join(&bin_name)),
        exe_dir.map(|dir| dir.join("resources").join(&bin_name)),
        contents.map(|dir| dir.join("Resources").join(&bin_name)),
        Some(Path::new("../../bin").join(&bin_name)),
        Some(Path::new("./bin").join(&bin_name)),
    ]
    .into_iter()
    .flatten()
    .find(|path| path.is_file())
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

fn external_target(raw: &str) -> Option<tauri::Url> {
    let url = tauri::Url::parse(raw).ok()?;
    if !url.username().is_empty() || url.password().is_some() || url.query().is_some() {
        return None;
    }
    if let Some(fragment) = url.fragment() {
        let (owner, project) = crate::product::GITHUB_REPO.split_once('/')?;
        let host = format!("{}.github.io", owner.to_ascii_lowercase());
        let (platform, version_ok) = match fragment.split_once("/v") {
            Some((platform, version)) => (platform, semver::Version::parse(version).is_ok()),
            None => (fragment, true),
        };
        return (url.scheme() == "https"
            && url.host_str() == Some(host.as_str())
            && url.port().is_none()
            && url.path() == format!("/{project}/")
            && version_ok
            && matches!(
                platform,
                "download/Windows" | "download/macOS" | "download/Linux"
            ))
        .then_some(url);
    }
    let repo = format!("/{}", crate::product::GITHUB_REPO);
    let release = url.scheme() == "https" && url.host_str() == Some("github.com") && url.port().is_none()
        && (url.path() == repo || url.path().starts_with(&format!("{repo}/releases/")));
    let forward = url.scheme() == "http" && url.host_str() == Some("127.0.0.1")
        && url.port() != Some(0) && url.path() == "/";
    (release || forward).then_some(url)
}

#[test]
fn external_links_are_limited_to_releases_and_local_forwards() {
    let repo = format!("https://github.com/{}", crate::product::GITHUB_REPO);
    assert!(external_target(&repo).is_some());
    assert!(external_target("https://zero-kit.github.io/XDesk/#download/macOS").is_some());
    assert!(external_target("https://zero-kit.github.io/XDesk/#download/Windows/v1.2.3-dev.4").is_some());
    assert!(external_target("https://zero-kit.github.io/XDesk/#download/Linux/v1.2.3/path").is_none());
    assert!(external_target("https://zero-kit.github.io/XDesk/#docs").is_none());
    assert!(external_target("https://zero-kit.github.io/other/#download/Linux").is_none());
    assert!(external_target(&format!("{repo}/releases/latest")).is_some());
    assert!(external_target("http://127.0.0.1:8000").is_some());
    assert!(external_target("http://127.0.0.1:8000/other").is_none());
    assert!(external_target("https://github.com/example/else").is_none());
    assert!(external_target("https://github.com@other.invalid/").is_none());
    assert!(external_target("file:///tmp/test").is_none());
}

pub fn open_external_url_os(url: &str) -> Result<bool, String> {
    let target = external_target(url).ok_or("unsupported URL")?;
    let clean = target.as_str();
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
    if filename == "host.log" && HostProcessManager::query_windows_service_status().is_ok_and(|s| s.running) {
        if let Ok(program_data) = std::env::var("ProgramData") {
            let service_log = std::path::PathBuf::from(&program_data)
                .join("XDesk-Service-Logs")
                .join("service.log");
            match std::fs::File::open(&service_log).and_then(|file| read_log_tail(file, limit)) {
                Ok(content) => return content,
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
    std::fs::File::open(log_path)
        .and_then(|file| read_log_tail(file, limit))
        .unwrap_or_default()
}

const MAX_LOG_TAIL_BYTES: usize = 256 * 1024;
const MAX_SIDECAR_LOG_BYTES: u64 = 5 * 1024 * 1024;

fn open_sidecar_log(path: &std::path::Path) -> std::io::Result<std::fs::File> {
    // Serialize rotation and open so concurrent viewer launches share the new file.
    static ROTATION: std::sync::Mutex<()> = std::sync::Mutex::new(());
    let _guard = ROTATION.lock().unwrap_or_else(|error| error.into_inner());
    if std::fs::metadata(path).is_ok_and(|meta| meta.len() > MAX_SIDECAR_LOG_BYTES) {
        let _ = std::fs::rename(path, path.with_extension("log.old"));
    }
    std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(path)
}

pub(crate) fn sidecar_stdio(filename: &str) -> (std::process::Stdio, std::process::Stdio) {
    use std::process::Stdio;
    let dir = HostProcessManager::state_dir();
    let _ = std::fs::create_dir_all(&dir);
    let Ok(file) = open_sidecar_log(&dir.join(filename)) else {
        return (Stdio::null(), Stdio::null());
    };
    let stderr = file
        .try_clone()
        .map(Stdio::from)
        .unwrap_or_else(|_| Stdio::null());
    (Stdio::from(file), stderr)
}

// Scan backwards in bounded blocks. Keep bytes in natural order so split UTF-8
// and CRLF pairs can be decoded once after locating the first requested line.
fn read_log_tail(
    mut file: impl std::io::Read + std::io::Seek,
    limit: usize,
) -> std::io::Result<String> {
    use std::io::SeekFrom;
    let mut pos = file.seek(SeekFrom::End(0))?;
    let mut remaining = limit;
    let mut block = [0u8; 8192];
    let mut chunks = Vec::new();
    let mut budget = MAX_LOG_TAIL_BYTES;
    while pos > 0 && budget > 0 && remaining > 0 {
        let n = pos.min(block.len().min(budget) as u64) as usize;
        pos -= n as u64;
        budget -= n;
        file.seek(SeekFrom::Start(pos))?;
        file.read_exact(&mut block[..n])?;
        let bytes = &block[..n];
        let mut start = 0;
        for offset in memchr::memrchr_iter(b'\n', bytes) {
            if chunks.is_empty() && offset + 1 == n {
                continue;
            }
            remaining -= 1;
            if remaining == 0 {
                start = offset + 1;
                break;
            }
        }
        chunks.push(bytes[start..].to_vec());
    }
    let bytes = if chunks.len() == 1 {
        chunks.pop().unwrap_or_default()
    } else {
        chunks.reverse();
        chunks.concat()
    };
    let mut text = String::from_utf8(bytes)
        .unwrap_or_else(|err| String::from_utf8_lossy(err.as_bytes()).into_owned());
    if memchr::memchr(b'\r', text.as_bytes()).is_some() {
        text = text.replace("\r\n", "\n");
    }
    if text.ends_with('\n') {
        text.pop();
    }
    if pos > 0 && remaining > 0 {
        text.insert(0, '…');
    }
    Ok(text)
}

#[cfg(test)]
mod log_tests {
    use super::*;
    use std::io::Cursor;

    #[test]
    fn concurrent_sidecars_rotate_once_and_append_to_the_same_log() {
        use std::io::Write;
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("viewer.log");
        let backup = dir.path().join("viewer.log.old");
        let file = std::fs::File::create(&path).unwrap();
        file.set_len(MAX_SIDECAR_LOG_BYTES).unwrap();
        drop(file);
        open_sidecar_log(&path).unwrap().write_all(b"x").unwrap();
        assert!(!backup.exists());
        std::thread::scope(|scope| {
            for _ in 0..8 {
                scope.spawn(|| open_sidecar_log(&path).unwrap().write_all(b"y").unwrap());
            }
        });
        assert_eq!(backup.metadata().unwrap().len(), MAX_SIDECAR_LOG_BYTES + 1);
        assert_eq!(std::fs::read(&path).unwrap(), b"yyyyyyyy");
    }

    #[test]
    fn tail_handles_mixed_line_endings_split_across_blocks_and_invalid_bytes() {
        let data = [b"old\r\n\xffa\r\r\n".as_slice(), &vec![b'b'; 8191]].concat();
        let result = read_log_tail(Cursor::new(data), 2).unwrap();
        assert_eq!(result, format!("�a\r\n{}", "b".repeat(8191)));
    }

    #[test]
    fn tail_matches_lines_for_newlines_and_split_utf8() {
        for data in ["", "\n", "a\nb", "a\r\nb\r\n", "a\n\nb\n", "a\r\n\r\n"] {
            for limit in 1..=4 {
                let lines = data.lines().collect::<Vec<_>>();
                let expected = lines[lines.len().saturating_sub(limit)..].join("\n");
                assert_eq!(read_log_tail(Cursor::new(data), limit).unwrap(), expected);
            }
        }
        let line = format!("€{}", "x".repeat(8190));
        let data = format!("previous\n{line}\n");
        assert_eq!(read_log_tail(Cursor::new(data), 1).unwrap(), line);
    }

    #[test]
    fn diagnostics_bound_unterminated_records_and_keep_the_latest_lines() {
        let mut data = "a".repeat(MAX_LOG_TAIL_BYTES * 2);
        data.push_str("\r\nnewest\r\n");
        assert_eq!(read_log_tail(Cursor::new(&data), 1).unwrap(), "newest");
        let result = read_log_tail(Cursor::new(&data), 2).unwrap();
        assert!(result.starts_with('…') && result.ends_with("\nnewest"));
        assert!(result.len() <= MAX_LOG_TAIL_BYTES + '…'.len_utf8());
    }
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
