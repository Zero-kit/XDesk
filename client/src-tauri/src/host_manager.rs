use serde::Serialize;
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;

#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x08000000;

#[derive(Debug, Clone, Serialize)]
pub struct WinServiceStatus {
    pub supported: bool,
    pub installed: bool,
    pub running: bool,
}

#[derive(Clone, PartialEq, Eq)]
#[allow(dead_code)]
struct HostLaunchParams {
    language: &'static str,
    server_url: String,
    insecure_tls: bool,
    token: String,
    device_id: String,
    device_name: String,
    launchers: String,
    allow_terminal: bool,
    disable_files: bool,
    lock_on_disconnect: bool,
    virtual_display: bool,
    virtual_display_res: String,
    virtual_display_hz: u32,
    privacy_screen: bool,
    encoder: String,
    resource_dir: Option<PathBuf>,
}

#[derive(serde::Deserialize)]
#[serde(rename_all = "camelCase")]
#[cfg_attr(not(any(windows, test)), allow(dead_code))]
pub struct ServiceSession {
    server_url: String,
    device_id: String,
    token: String,
}

#[cfg(any(windows, test))]
impl ServiceSession {
    fn matches(&self, params: &HostLaunchParams) -> bool {
        !self.token.is_empty() && !self.device_id.is_empty()
            && self.server_url == params.server_url
            && self.device_id == params.device_id
            && self.token == params.token
    }
}

#[cfg(windows)]
fn service_command(params: &HostLaunchParams) -> Result<Command, String> {
    let bin = HostProcessManager::resolve_binary(params.resource_dir.clone())
        .ok_or_else(|| crate::i18n::text("未找到 xdesk-host.exe", "xdesk-host.exe not found").to_string())?;
    let mut cmd = Command::new(bin);
    cmd.env("XDESK_LANGUAGE", crate::i18n::locale())
        .env("XDESK_TOKEN", &params.token)
        .env("XDESK_INSECURE_TLS", if params.insecure_tls { "1" } else { "0" })
        .arg("-server").arg(&params.server_url)
        .arg("-id").arg(&params.device_id)
        .arg("-port-forward-settings").arg(crate::config::config_path())
        .creation_flags(CREATE_NO_WINDOW);
    Ok(cmd)
}

#[derive(Default)]
pub struct HostProcessManager {
    child: Mutex<Option<Child>>,
    last_params: Mutex<Option<HostLaunchParams>>,
}

#[cfg(target_os = "macos")]
pub(crate) fn bundled_host(contents: &std::path::Path) -> PathBuf {
    // An approved helper is its own app so macOS can validate its profile.
    let helper = contents.join("Helpers/XDeskHost.app/Contents/MacOS/xdesk-host");
    if helper.is_file() {
        return helper;
    }
    contents.join("Resources/xdesk-host")
}

impl HostProcessManager {
    fn resolve_binary(resource_dir: Option<PathBuf>) -> Option<PathBuf> {
        let name = if cfg!(target_os = "windows") {
            "xdesk-host.exe"
        } else {
            "xdesk-host"
        };

        #[cfg(target_os = "macos")]
        if let Ok(exe) = std::env::current_exe() {
            if let Some(contents) = exe.parent().and_then(std::path::Path::parent) {
                if contents.ends_with("Contents") {
                    let path = bundled_host(contents);
                    if path.is_file() {
                        return Some(path);
                    }
                }
            }
        }
        if let Some(res_dir) = resource_dir {
            let direct = res_dir.join(name);
            if direct.exists() {
                return Some(direct);
            }
        }

        if let Ok(exe) = std::env::current_exe() {
            if let Some(dir) = exe.parent() {
                let candidate = dir.join(name);
                if candidate.exists() {
                    return Some(candidate);
                }
                let res_sub = dir.join("resources").join(name);
                if res_sub.exists() {
                    return Some(res_sub);
                }
                if let Some(contents_dir) = dir.parent() {
                    let mac_res = contents_dir.join("Resources").join(name);
                    if mac_res.exists() {
                        return Some(mac_res);
                    }
                }
            }
        }

        let dev_bin = PathBuf::from("../../bin").join(name);
        if dev_bin.exists() {
            return Some(dev_bin);
        }
        let local_bin = PathBuf::from("./bin").join(name);
        if local_bin.exists() {
            return Some(local_bin);
        }
        None
    }

    pub fn state_dir() -> PathBuf {
        std::env::var_os("APPDATA")
            .or_else(|| std::env::var_os("HOME"))
            .map(PathBuf::from)
            .unwrap_or_else(|| PathBuf::from("."))
            .join(".xdesk")
    }

    fn pid_file_path() -> PathBuf {
        Self::state_dir().join("host.pid")
    }

    #[cfg(not(target_os = "macos"))]
    fn is_xdesk_host_pid(pid: u32) -> bool {
        #[cfg(unix)]
        {
            if let Ok(out) = Command::new("ps")
                .args(["-p", &pid.to_string(), "-o", "comm="])
                .output()
            {
                let comm = String::from_utf8_lossy(&out.stdout).to_lowercase();
                return comm.contains("xdesk-host");
            }
            false
        }
        #[cfg(target_os = "windows")]
        {
            if let Ok(out) = Command::new("tasklist")
                .args(["/FI", &format!("PID eq {}", pid), "/FO", "CSV", "/NH"])
                .creation_flags(CREATE_NO_WINDOW)
                .output()
            {
                let text = String::from_utf8_lossy(&out.stdout).to_lowercase();
                return text.contains("xdesk-host");
            }
            false
        }
    }

    #[cfg(not(target_os = "macos"))]
    fn kill_stale_pid() {
        let pid_path = Self::pid_file_path();
        if let Ok(raw) = std::fs::read_to_string(&pid_path) {
            if let Ok(pid) = raw.trim().parse::<u32>() {
                if Self::is_xdesk_host_pid(pid) {
                    #[cfg(unix)]
                    {
                        let _ = Command::new("kill").arg("-TERM").arg(pid.to_string()).status();
                    }
                    #[cfg(target_os = "windows")]
                    {
                        let _ = Command::new("taskkill")
                            .args(["/F", "/PID", &pid.to_string()])
                            .creation_flags(CREATE_NO_WINDOW)
                            .status();
                    }
                }
            }
            let _ = std::fs::remove_file(&pid_path);
        }
    }

    pub fn query_windows_service_status() -> WinServiceStatus {
        #[cfg(target_os = "windows")]
        {
            let out = Command::new("sc")
                .args(["query", "XDeskHostService"])
                .creation_flags(CREATE_NO_WINDOW)
                .output();
            match out {
                Ok(o) if o.status.success() => {
                    let text = String::from_utf8_lossy(&o.stdout).to_ascii_uppercase();
                    let running = text.contains("RUNNING") || text.lines().any(|line| {
                        line.split_once(':').and_then(|(_,value)|value.split_whitespace().next()) == Some("4")
                    });
                    WinServiceStatus {
                        supported: true,
                        installed: true,
                        running,
                    }
                }
                _ => WinServiceStatus {
                    supported: true,
                    installed: false,
                    running: false,
                },
            }
        }
        #[cfg(not(target_os = "windows"))]
        {
            WinServiceStatus {
                supported: false,
                installed: false,
                running: false,
            }
        }
    }

    pub fn install_windows_service(&self, _config: Option<crate::config::HostConfig>, _session: ServiceSession) -> Result<WinServiceStatus, String> {
        #[cfg(not(target_os = "windows"))]
        {
            Err(crate::i18n::text("仅 Windows 支持系统服务模式", "Service mode requires Windows").to_string())
        }
        #[cfg(target_os = "windows")]
        {
            let mut child = self.child.lock().map_err(|e| e.to_string())?;
            let saved = crate::config::load_host_config();
            let mut params = self
                .last_params
                .lock()
                .ok()
                .and_then(|g| g.clone())
                .filter(|params| saved.allow_remote_control && _session.matches(params)
                    && crate::config::effective_server_url(&saved) == params.server_url)
                .ok_or_else(|| crate::i18n::text("请先登录并开启「允许同账号控制本设备」后再安装系统服务", "Sign in and allow remote control from this account before installing the service").to_string())?;
            if let Some(cfg) = _config {
                params.allow_terminal = cfg.allow_terminal;
                params.disable_files = cfg.disable_files;
                params.launchers = cfg.launcher_args();
                params.lock_on_disconnect = cfg.lock_on_disconnect;
                params.privacy_screen = cfg.privacy_screen;
                params.virtual_display = cfg.virtual_display;
                params.virtual_display_res = cfg.virtual_display_res.clone();
                params.virtual_display_hz = cfg.virtual_display_hz;
            }
            params.insecure_tls = crate::config::effective_insecure_tls(&saved, &params.server_url);
            let mut cmd = service_command(&params)?;
            Self::stop_locked(&mut child)?;
            Self::kill_stale_pid();
            cmd.arg("-service-install").arg("-name").arg(&params.device_name);
            cmd.arg("-launchers").arg(&params.launchers);
            if params.allow_terminal {
                cmd.arg("-allow-terminal");
            }
            if params.disable_files {
                cmd.arg("-disable-files");
            }
            if params.lock_on_disconnect {
                cmd.arg("-lock-on-disconnect");
            }
            crate::virtual_display::configure(&mut cmd, params.virtual_display, &params.virtual_display_res, params.virtual_display_hz);
            if params.privacy_screen {
                cmd.arg("-privacy-screen");
            }
            let out = cmd.output().map_err(|e| localized_format!("启动服务安装失败: {e}", "Could not start service installation: {e}"))?;
            if !out.status.success() {
                let err = String::from_utf8_lossy(&out.stderr).trim().to_string();
                let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
                let detail = if !err.is_empty() { err } else { stdout };
                return Err(if detail.is_empty() {
                    crate::i18n::text("安装 Windows 服务失败（请以管理员权限运行 XDesk）", "Could not install Windows service. Run XDesk as administrator").to_string()
                } else {
                    detail
                });
            }
            *self.last_params.lock().map_err(|e| e.to_string())? = Some(params);
            Ok(Self::query_windows_service_status())
        }
    }

    pub fn uninstall_windows_service(&self) -> Result<WinServiceStatus, String> {
        #[cfg(not(target_os = "windows"))]
        {
            Err(crate::i18n::text("仅 Windows 支持系统服务模式", "Service mode requires Windows").to_string())
        }
        #[cfg(target_os = "windows")]
        {
            let res_dir = self
                .last_params
                .lock()
                .ok()
                .and_then(|g| g.as_ref().and_then(|p| p.resource_dir.clone()));
            let bin = Self::resolve_binary(res_dir)
                .ok_or_else(|| crate::i18n::text("未找到 xdesk-host.exe", "xdesk-host.exe not found").to_string())?;
            let out = Command::new(bin)
                .env("XDESK_LANGUAGE", crate::i18n::locale())
                .arg("-service-uninstall")
                .creation_flags(CREATE_NO_WINDOW)
                .output()
                .map_err(|e| localized_format!("卸载服务失败: {e}", "Could not remove service: {e}"))?;
            if !out.status.success() {
                let err = String::from_utf8_lossy(&out.stderr).trim().to_string();
                return Err(if err.is_empty() {
                    crate::i18n::text("卸载 Windows 服务失败（请以管理员权限运行 XDesk）", "Could not remove Windows service. Run XDesk as administrator").to_string()
                } else {
                    err
                });
            }
            let status = Self::query_windows_service_status();
            let restore = self.last_params.lock().ok().and_then(|g| g.clone());
            if let Some(params) = restore {
                let _ = self.start(
                    &params.server_url,
                    params.insecure_tls,
                    &params.token,
                    &params.device_id,
                    &params.device_name,
                    &params.launchers,
                    params.allow_terminal,
                    params.disable_files,
                    params.lock_on_disconnect,
                    params.virtual_display,
                    &params.virtual_display_res,
                    params.virtual_display_hz,
                    params.privacy_screen,
                    &params.encoder,
                    params.resource_dir,
                    None,
                );
            }
            Ok(status)
        }
    }

    #[allow(clippy::too_many_arguments)]
    pub fn start(
        &self,
        server_url: &str,
        insecure_tls: bool,
        token: &str,
        device_id: &str,
        device_name: &str,
        launchers: &str,
        allow_terminal: bool,
        disable_files: bool,
        lock_on_disconnect: bool,
        virtual_display: bool,
        virtual_display_res: &str,
        virtual_display_hz: u32,
        privacy_screen: bool,
        encoder: &str,
        resource_dir: Option<PathBuf>,
        _service_sync: Option<&str>,
    ) -> Result<bool, String> {
        // Keep the whole check / stop / spawn / publish transaction atomic.
        let mut child = self.child.lock().map_err(|e| e.to_string())?;
        let params = HostLaunchParams {
            language: crate::i18n::locale(),
            server_url: server_url.to_string(),
            insecure_tls,
            token: token.to_string(),
            device_id: device_id.to_string(),
            device_name: device_name.to_string(),
            launchers: launchers.to_owned(),
            allow_terminal,
            disable_files,
            lock_on_disconnect,
            virtual_display,
            virtual_display_res: virtual_display_res.to_string(),
            virtual_display_hz,
            privacy_screen,
            encoder: encoder.to_string(),
            resource_dir: resource_dir.clone(),
        };
        let mut last = self.last_params.lock().map_err(|e| e.to_string())?;
        let unchanged = last.as_ref() == Some(&params);
        let _current = last.insert(params);
        #[cfg(target_os = "windows")]
        {
            if Self::query_windows_service_status().running {
                Self::stop_locked(&mut child)?;
                // Only a completed device registration requests reconciliation.
                // Normal settings changes and process polling never restart SCM.
                if let Some(mode) = _service_sync {
                    let result = service_command(_current)?
                        .args(["-service-sync", mode])
                        .output().map_err(|e| e.to_string())?;
                    if !result.status.success() {
                        return Err("service_sync_failed".to_string());
                    }
                }
                return Ok(true);
            }
        }
        drop(last);
        if unchanged {
            if let Some(current) = child.as_mut() {
                if current.try_wait().map_err(|e| e.to_string())?.is_none() {
                    return Ok(true);
                }
            }
        }
        Self::stop_locked(&mut child)?;
        // macOS hosts coordinate with a kernel lock. A stale PID alone does
        // not identify the owner, especially across application restarts.
        #[cfg(not(target_os = "macos"))]
        Self::kill_stale_pid();

        let bin = match Self::resolve_binary(resource_dir) {
            Some(p) => p,
            None => return Ok(false),
        };

        let log_dir = Self::state_dir();
        let _ = std::fs::create_dir_all(&log_dir);
        let log_path = log_dir.join("host.log");
        if let Ok(meta) = std::fs::metadata(&log_path) {
            if meta.len() > 5 * 1024 * 1024 {
                let _ = std::fs::rename(&log_path, log_dir.join("host.log.old"));
            }
        }
        let log_file = std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(&log_path)
            .ok();
        let (stdout_cfg, stderr_cfg) = match log_file {
            Some(file) => {
                let err_cfg = file
                    .try_clone()
                    .map(Stdio::from)
                    .unwrap_or_else(|_| Stdio::null());
                (Stdio::from(file), err_cfg)
            }
            None => (Stdio::null(), Stdio::null()),
        };

        let mut cmd = Command::new(bin);
        cmd.arg("-server")
            .arg(server_url)
            .arg("-id")
            .arg(device_id)
            .arg("-name")
            .arg(device_name)
            .arg("-ppid")
            .arg(std::process::id().to_string())
            .env("XDESK_LANGUAGE", crate::i18n::locale())
            .env("XDESK_PARENT_PIPE", "1")
            .stdin(Stdio::piped())
            .env("XDESK_TOKEN", token)
            .env("XDESK_INSECURE_TLS", if insecure_tls { "1" } else { "0" })
            .env("XDESK_ENCODER", encoder)
            .stdout(stdout_cfg)
            .stderr(stderr_cfg);

        #[cfg(target_os = "windows")]
        {
            cmd.creation_flags(CREATE_NO_WINDOW);
            if encoder == "native" {
                cmd.env("XDESK_NATIVE_ONLY", "1");
            }
        }

        cmd.arg("-port-forward-settings").arg(crate::config::config_path());
        cmd.env("XDESK_LAUNCHERS", launchers);
        if allow_terminal {
            cmd.arg("-allow-terminal");
        }
        if disable_files {
            cmd.arg("-disable-files");
        }
        if lock_on_disconnect {
            cmd.arg("-lock-on-disconnect");
        }
        crate::virtual_display::configure(&mut cmd, virtual_display, virtual_display_res, virtual_display_hz);
        if privacy_screen {
            cmd.arg("-privacy-screen");
        }

        let started = cmd.spawn().map_err(|e| e.to_string())?;
        let _ = std::fs::write(Self::pid_file_path(), started.id().to_string());
        *child = Some(started);
        Ok(true)
    }

    pub fn is_running(&self) -> Result<bool, String> {
        let mut guard = self.child.lock().map_err(|e| e.to_string())?;
        if let Some(child) = guard.as_mut() {
            if child.try_wait().map_err(|e| e.to_string())?.is_none() {
                return Ok(true);
            }
            *guard = None;
        }
        drop(guard);
        Ok(Self::query_windows_service_status().running)
    }

    pub fn stop(&self) {
        if let Ok(mut child) = self.child.lock() {
            if let Ok(mut params) = self.last_params.lock() {
                *params = None;
            }
            if let Err(err) = Self::stop_locked(&mut child) {
                eprintln!("[host] stop: {err}");
            }
        }
    }

    fn stop_locked(slot: &mut Option<Child>) -> Result<(), String> {
        let Some(child) = slot.as_mut() else { return Ok(()) };
        let pid = child.id();
        drop(child.stdin.take());
        // Allow native screen streams to drain before escalating.
        let attempts = if cfg!(target_os = "macos") { 160 } else { 100 };
        for _ in 0..attempts {
            if child.try_wait().map_err(|e| e.to_string())?.is_some() {
                break;
            }
            std::thread::sleep(std::time::Duration::from_millis(25));
        }
        if child.try_wait().map_err(|e| e.to_string())?.is_none() {
            // The privacy recovery worker must survive an escalation so it
            // can restore local output after the host's pipe closes.
            if let Err(error) = child.kill() {
                if child.try_wait().map_err(|e| e.to_string())?.is_none() {
                    return Err(error.to_string());
                }
            }
            child.wait().map_err(|e| e.to_string())?;
        }
        *slot = None;
        let path = Self::pid_file_path();
        if std::fs::read_to_string(&path).ok().and_then(|s| s.trim().parse().ok()) == Some(pid) {
            let _ = std::fs::remove_file(path);
        }
        Ok(())
    }
}

#[cfg(all(test, unix))]
mod runtime_status_tests {
    use super::*;

    #[test]
    fn concurrent_host_starts() {
        use std::os::unix::fs::PermissionsExt;
        use std::{env, fs, thread};
        if env::var_os("XDESK_TEST_HOST_MANAGER").is_none() {
            // Keep HOME and PID files isolated from the installed desktop.
            let dir = env::temp_dir().join(format!("xdesk-test-host-{}", std::process::id()));
            fs::create_dir(&dir).unwrap();
            let status = Command::new(env::current_exe().unwrap())
                .args(["--exact", "host_manager::runtime_status_tests::concurrent_host_starts"])
                .env("XDESK_TEST_HOST_MANAGER", "1")
                .env("HOME", &dir)
                .env_remove("APPDATA")
                .status().unwrap();
            fs::remove_dir_all(dir).unwrap();
            assert!(status.success());
            return;
        }
        let dir = HostProcessManager::state_dir();
        fs::create_dir(&dir).unwrap();
        let host = dir.join("xdesk-host");
        fs::write(&host, "#!/bin/sh\necho start >> \"$HOME/.xdesk/events\"\nread line\necho stop >> \"$HOME/.xdesk/events\"\n").unwrap();
        fs::set_permissions(&host, fs::Permissions::from_mode(0o700)).unwrap();
        let manager = HostProcessManager::default();
        let start = |hz| manager.start("local", false, "test", "id", "host", "[]", false, false,
            false, true, "1920x1080", hz, false, "auto", Some(dir.clone()), None).unwrap();
        thread::scope(|scope| {
            for _ in 0..8 {
                scope.spawn(|| assert!(start(60)));
            }
        });
        assert!(start(120));
        let session = ServiceSession { server_url: "local".into(), token: "test".into(), device_id: "id".into() };
        {
            let cached = manager.last_params.lock().unwrap();
            let current = cached.as_ref().unwrap();
            assert!(session.matches(current));
            assert!(!ServiceSession { token: "old".into(), ..session }.matches(current));
        }
        manager.stop();
        assert!(manager.last_params.lock().unwrap().is_none());
        assert_eq!(fs::read_to_string(dir.join("events")).unwrap(), "start\nstop\nstart\nstop\n");
        assert!(!HostProcessManager::pid_file_path().exists());
    }

    #[test]
    fn runtime_status_tracks_process_exit() {
        let manager = HostProcessManager::default();
        assert!(!manager.is_running().unwrap());
        let child = Command::new("/bin/sh")
            .args(["-c", "read line"])
            .stdin(Stdio::piped())
            .spawn()
            .unwrap();
        *manager.child.lock().unwrap() = Some(child);
        assert!(manager.is_running().unwrap());
        {
            let mut guard = manager.child.lock().unwrap();
            let child = guard.as_mut().unwrap();
            drop(child.stdin.take());
            child.wait().unwrap();
        }
        assert!(!manager.is_running().unwrap());
    }
}

#[cfg(all(test, target_os = "macos"))]
#[test]
fn bundled_host_prefers_the_signed_helper() {
    let bundle = tempfile::tempdir().unwrap();
    let contents = bundle.path();
    let plain = contents.join("Resources/xdesk-host");
    std::fs::create_dir_all(plain.parent().unwrap()).unwrap();
    std::fs::write(&plain, b"").unwrap();
    assert_eq!(bundled_host(contents), plain);
    let nested = contents.join("Helpers/XDeskHost.app/Contents/MacOS/xdesk-host");
    std::fs::create_dir_all(nested.parent().unwrap()).unwrap();
    std::fs::write(&nested, b"").unwrap();
    assert_eq!(bundled_host(contents), nested);
}
