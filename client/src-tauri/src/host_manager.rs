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
pub(crate) struct HostLaunchParams {
    pub(crate) endpoint_key: String,
    pub(crate) account_access_scope: String,
    pub(crate) language: &'static str,
    pub(crate) server_url: String,
    pub(crate) server_pin: Option<String>,
    pub(crate) token: String,
    pub(crate) device_id: String,
    pub(crate) device_name: String,
    pub(crate) launchers: String,
    pub(crate) allow_terminal: bool,
    pub(crate) disable_files: bool,
    pub(crate) lock_on_disconnect: bool,
    pub(crate) virtual_display: bool,
    pub(crate) virtual_display_res: String,
    pub(crate) virtual_display_hz: u32,
    pub(crate) privacy_screen: bool,
    pub(crate) encoder: String,
    pub(crate) resource_dir: Option<PathBuf>,
}

impl HostLaunchParams {
    // Recheck after acquiring the launch lock, including when an uninstalled
    // service would otherwise restart a sidecar with its cached permissions.
    fn check_access(&self, saved: &crate::config::HostConfig) -> Result<(), String> {
        let scope = crate::device_identity::approved_account_scope(
            saved,
            &self.server_url,
            &self.device_id,
            &self.token,
        )?;
        if self.account_access_scope != scope {
            return Err("settings_changed".into());
        }
        Ok(())
    }

    fn apply_host_options(&self, cmd: &mut Command) {
        cmd.arg("--account-access");
        if self.allow_terminal {
            cmd.arg("-allow-terminal");
        }
        if self.disable_files {
            cmd.arg("-disable-files");
        }
        if self.lock_on_disconnect {
            cmd.arg("-lock-on-disconnect");
        }
        crate::virtual_display::configure(
            cmd,
            self.virtual_display,
            &self.virtual_display_res,
            self.virtual_display_hz,
        );
        if self.privacy_screen {
            cmd.arg("-privacy-screen");
        }
    }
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
        .env_remove("XDESK_TOKEN")
        .env_remove("XDESK_USERNAME")
        .env_remove("XDESK_PASSWORD")
        .env_remove("XDESK_OTP")
        .env("XDESK_ENDPOINT_KEY", &params.endpoint_key)
        .env("XDESK_HOST_CREDENTIAL", &params.token)
        .env("XDESK_SERVER_CERT_SHA256", params.server_pin.as_deref().unwrap_or_default())
        .arg("-server").arg(&params.server_url)
        .arg("-id").arg(&params.device_id)
        .arg("-port-forward-settings").arg(crate::config::config_path())
        .creation_flags(CREATE_NO_WINDOW);
    Ok(cmd)
}

#[cfg(windows)]
fn sync_service(params: &HostLaunchParams, mode: &str) -> Result<(), String> {
    use std::time::{Duration, Instant};
    let mut cmd = service_command(params)?;
    let mut process = cmd
        .args(["--account-access", "-service-sync", mode])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn().map_err(|e| e.to_string())?;
    let deadline = Instant::now() + Duration::from_secs(15);
    loop {
        match process.try_wait() {
            Ok(Some(status)) => return if status.success() { Ok(()) } else { Err("service_sync_failed".into()) },
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(25)),
            _ => break,
        }
    }
    if process.kill().is_ok() || matches!(process.try_wait(), Ok(Some(_))) {
        let _ = process.wait();
    }
    Err("service_sync_failed".into())
}

#[derive(Default)]
pub struct HostProcessManager {
    child: Mutex<Option<Child>>,
    last_params: Mutex<Option<HostLaunchParams>>,
    #[cfg(windows)]
    service_change: Mutex<()>,
    #[cfg(windows)]
    stop_generation: std::sync::atomic::AtomicU64,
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
    #[cfg(windows)]
    fn begin_service_change(&self) -> Result<std::sync::MutexGuard<'_, ()>, String> {
        self.service_change.try_lock().map_err(|_| {
            crate::i18n::text("正在处理另一项 Windows 服务操作", "Another Windows service operation is in progress").into()
        })
    }

    fn resolve_binary(resource_dir: Option<PathBuf>) -> Option<PathBuf> {
        crate::system_ops::find_sidecar_binary(
            "xdesk-host",
            resource_dir.as_deref(),
            std::env::current_exe().ok().as_deref(),
        )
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

    pub fn install_windows_service(&self, _session: ServiceSession) -> Result<WinServiceStatus, String> {
        #[cfg(not(target_os = "windows"))]
        {
            Err(crate::i18n::text("仅 Windows 支持系统服务模式", "Service mode requires Windows").to_string())
        }
        #[cfg(target_os = "windows")]
        {
            let _service = self.begin_service_change()?;
            let mut child = self.child.lock().map_err(|e| e.to_string())?;
            let saved = crate::config::load_host_config();
            let mut params = self
                .last_params
                .lock()
                .ok()
                .and_then(|g| g.clone())
                .filter(|params| _session.matches(params))
                .ok_or_else(|| crate::i18n::text("请先登录并开启「允许同账号控制本设备」后再安装系统服务", "Sign in and allow remote control from this account before installing the service").to_string())?;
            params.check_access(&saved)?;
            // Only locally approved, persisted settings may reach the service.
            {
                let cfg = &saved;
                params.allow_terminal = cfg.allow_terminal;
                params.disable_files = cfg.disable_files;
                params.launchers = cfg.launcher_args();
                params.lock_on_disconnect = cfg.lock_on_disconnect;
                params.privacy_screen = cfg.privacy_screen;
                params.virtual_display = cfg.virtual_display;
                params.virtual_display_res = cfg.virtual_display_res.clone();
                params.virtual_display_hz = cfg.virtual_display_hz;
            }
            params.server_pin = crate::config::server_pin(&saved, &params.server_url);
            let mut cmd = service_command(&params)?;
            Self::stop_locked(&mut child)?;
            Self::kill_stale_pid();
            drop(child);
            cmd.arg("-service-install").arg("-name").arg(&params.device_name);
            cmd.arg("-launchers").arg(&params.launchers);
            params.apply_host_options(&mut cmd);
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
            let mut last = self.last_params.lock().map_err(|e| e.to_string())?;
            if last.as_ref().is_some_and(|current| _session.matches(current)) {
                *last = Some(params);
            }
            drop(last);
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
            let service = self.begin_service_change()?;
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
            drop(service);
            if let Some(params) = restore {
                let _ = self.start(params, None);
            }
            Ok(status)
        }
    }

    pub(crate) fn start(
        &self,
        params: HostLaunchParams,
        _service_sync: Option<&str>,
    ) -> Result<bool, String> {
        if !params.token.starts_with("xdh1.") || params.device_id.is_empty() {
            return Err("host_credential_required".into());
        }
        #[cfg(windows)]
        let _service = self.begin_service_change()?;
        #[cfg(windows)]
        let generation = self.stop_generation.load(std::sync::atomic::Ordering::Relaxed);
        #[cfg(windows)]
        let service_running = Self::query_windows_service_status().running;
        // Keep the whole check / stop / spawn / publish transaction atomic.
        let mut child = self.child.lock().map_err(|e| e.to_string())?;
        params.check_access(&crate::config::load_host_config())?;
        #[cfg(windows)]
        if generation != self.stop_generation.load(std::sync::atomic::Ordering::Relaxed) {
            return Ok(false);
        }
        let mut last = self.last_params.lock().map_err(|e| e.to_string())?;
        let unchanged = last.as_ref() == Some(&params);
        *last = Some(params.clone());
        #[cfg(target_os = "windows")]
        {
            if service_running {
                Self::stop_locked(&mut child)?;
                // SCM reconciliation does not own the child or launch-parameter locks.
                drop(last);
                drop(child);
                // Registration and explicit access changes can reconcile SCM.
                // Process polling never restarts the service.
                if let Some(mode) = _service_sync {
                    sync_service(&params, mode)?;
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

        let bin = match Self::resolve_binary(params.resource_dir.clone()) {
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
            .arg(&params.server_url)
            .arg("-id")
            .arg(&params.device_id)
            .arg("-name")
            .arg(&params.device_name)
            .arg("-ppid")
            .arg(std::process::id().to_string())
            .env("XDESK_LANGUAGE", crate::i18n::locale())
            .env("XDESK_PARENT_PIPE", "1")
            .stdin(Stdio::piped())
            .env_remove("XDESK_TOKEN")
            .env_remove("XDESK_USERNAME")
            .env_remove("XDESK_PASSWORD")
            .env_remove("XDESK_OTP")
            .env("XDESK_ENDPOINT_KEY", &params.endpoint_key)
            .env("XDESK_HOST_CREDENTIAL", &params.token)
            .env("XDESK_SERVER_CERT_SHA256", params.server_pin.as_deref().unwrap_or_default())
            .env("XDESK_ENCODER", &params.encoder)
            .stdout(stdout_cfg)
            .stderr(stderr_cfg);

        #[cfg(target_os = "windows")]
        {
            cmd.creation_flags(CREATE_NO_WINDOW);
            if params.encoder == "native" {
                cmd.env("XDESK_NATIVE_ONLY", "1");
            }
        }

        cmd.arg("-port-forward-settings").arg(crate::config::config_path());
        cmd.env("XDESK_LAUNCHERS", &params.launchers);
        params.apply_host_options(&mut cmd);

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
            #[cfg(windows)]
            self.stop_generation.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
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
        use base64::{engine::general_purpose::URL_SAFE_NO_PAD, Engine};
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
        let account = r#"["local","alice"]"#.to_owned();
        let identity =
            crate::device_identity::local_device_identity(account.clone(), false).unwrap();
        let grant =
            serde_json::json!({"sub":"alice","device":identity.id,"grant":"hostgrant_test"});
        let token = format!(
            "xdh1.{}.signature",
            URL_SAFE_NO_PAD.encode(grant.to_string())
        );
        crate::config::edit_host_config(|cfg| {
            cfg.allow_remote_control = true;
            cfg.custom_server_url = Some("local".into());
        })
        .unwrap();
        let host = dir.join("xdesk-host");
        fs::write(
            &host,
            r#"#!/bin/sh
event=start
for arg do
    if [ "$arg" = "--account-access" ]; then event=automatic; fi
done
echo "$event" >> "$HOME/.xdesk/events"
read line
echo stop >> "$HOME/.xdesk/events"
"#,
        )
        .unwrap();
        fs::set_permissions(&host, fs::Permissions::from_mode(0o700)).unwrap();
        let manager = HostProcessManager::default();
        let params = HostLaunchParams {
            account_access_scope: account.clone(),
            language: crate::i18n::locale(),
            server_url: "local".into(),
            server_pin: None,
            endpoint_key: "fixture".into(),
            token: token.clone(),
            device_id: identity.id.clone(),
            device_name: "host".into(),
            launchers: "[]".into(),
            allow_terminal: false,
            disable_files: false,
            lock_on_disconnect: false,
            virtual_display: true,
            virtual_display_res: "1920x1080".into(),
            virtual_display_hz: 60,
            privacy_screen: false,
            encoder: "auto".into(),
            resource_dir: Some(dir.clone()),
        };

        // A saved pre-upgrade permission cannot launch a sidecar.
        assert!(manager.start(params.clone(), None).is_err());
        assert!(!dir.join("events").exists());
        crate::config::edit_host_config(|cfg| {
            cfg.allow_remote_control = true;
            cfg.desktop_role = Some(crate::config::DesktopRole::Both);
            cfg.account_access_scope = Some(account);
        })
        .unwrap();
        let start = |hz| {
            manager
                .start(
                    HostLaunchParams {
                        virtual_display_hz: hz,
                        ..params.clone()
                    },
                    None,
                )
                .unwrap()
        };
        thread::scope(|scope| {
            for _ in 0..8 {
                scope.spawn(|| assert!(start(60)));
            }
        });
        assert!(start(120));
        let session = ServiceSession {
            server_url: "local".into(),
            token,
            device_id: identity.id,
        };
        let saved = manager.last_params.lock().unwrap().clone().unwrap();
        assert!(session.matches(&saved));
        assert!(!ServiceSession {
            token: "old".into(),
            ..session
        }
        .matches(&saved));

        crate::config::edit_host_config(|cfg| cfg.account_access_scope = None).unwrap();
        assert!(manager.start(saved, None).is_err());
        manager.stop();
        assert!(manager.last_params.lock().unwrap().is_none());
        assert_eq!(
            fs::read_to_string(dir.join("events")).unwrap(),
            "automatic\nstop\nautomatic\nstop\n"
        );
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
    let contents = bundle.path().join("Contents");
    let executable = contents.join("MacOS/xdesk-client");
    let resources = contents.join("Resources");
    let resolve = || {
        crate::system_ops::find_sidecar_binary("xdesk-host", Some(&resources), Some(&executable))
    };
    let plain = resources.join("xdesk-host");
    std::fs::create_dir_all(plain.parent().unwrap()).unwrap();
    std::fs::write(&plain, b"").unwrap();
    assert_eq!(resolve().as_ref(), Some(&plain));
    let nested = contents.join("Helpers/XDeskHost.app/Contents/MacOS/xdesk-host");
    std::fs::create_dir_all(nested.parent().unwrap()).unwrap();
    std::fs::write(&nested, b"").unwrap();
    assert_eq!(resolve().as_ref(), Some(&nested));
    std::fs::remove_file(plain).unwrap();
    assert_eq!(resolve(), Some(nested));
}
