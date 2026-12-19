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

#[derive(Clone)]
#[allow(dead_code)]
struct HostLaunchParams {
    server_url: String,
    token: String,
    device_id: String,
    device_name: String,
    lock_on_disconnect: bool,
    virtual_display: bool,
    virtual_display_res: String,
    privacy_screen: bool,
    encoder: String,
    resource_dir: Option<PathBuf>,
}

#[derive(Default)]
pub struct HostProcessManager {
    child: Mutex<Option<Child>>,
    last_params: Mutex<Option<HostLaunchParams>>,
}

impl HostProcessManager {
    fn resolve_binary(resource_dir: Option<PathBuf>) -> Option<PathBuf> {
        let name = if cfg!(target_os = "windows") {
            "xdesk-host.exe"
        } else {
            "xdesk-host"
        };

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
                    let running = text.contains("RUNNING");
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

    pub fn install_windows_service(&self) -> Result<WinServiceStatus, String> {
        #[cfg(not(target_os = "windows"))]
        {
            Err("仅 Windows 支持系统服务模式".to_string())
        }
        #[cfg(target_os = "windows")]
        {
            let params = self
                .last_params
                .lock()
                .ok()
                .and_then(|g| g.clone())
                .ok_or_else(|| "请先登录并开启「允许同账号控制本设备」后再安装系统服务".to_string())?;
            let bin = Self::resolve_binary(params.resource_dir.clone())
                .ok_or_else(|| "未找到 xdesk-host.exe".to_string())?;

            self.stop();
            Self::kill_stale_pid();

            let mut cmd = Command::new(bin);
            cmd.arg("-service-install")
                .arg("-server")
                .arg(&params.server_url)
                .arg("-token")
                .arg(&params.token)
                .arg("-id")
                .arg(&params.device_id)
                .arg("-name")
                .arg(&params.device_name)
                .creation_flags(CREATE_NO_WINDOW);
            if params.lock_on_disconnect {
                cmd.arg("-lock-on-disconnect");
            }
            if params.privacy_screen {
                cmd.arg("-privacy-screen");
            }
            let out = cmd.output().map_err(|e| format!("启动服务安装失败: {e}"))?;
            if !out.status.success() {
                let err = String::from_utf8_lossy(&out.stderr).trim().to_string();
                let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
                let detail = if !err.is_empty() { err } else { stdout };
                return Err(if detail.is_empty() {
                    "安装 Windows 服务失败（请以管理员权限运行 XDesk）".to_string()
                } else {
                    detail
                });
            }
            Ok(Self::query_windows_service_status())
        }
    }

    pub fn uninstall_windows_service(&self) -> Result<WinServiceStatus, String> {
        #[cfg(not(target_os = "windows"))]
        {
            Err("仅 Windows 支持系统服务模式".to_string())
        }
        #[cfg(target_os = "windows")]
        {
            let res_dir = self
                .last_params
                .lock()
                .ok()
                .and_then(|g| g.as_ref().and_then(|p| p.resource_dir.clone()));
            let bin = Self::resolve_binary(res_dir)
                .ok_or_else(|| "未找到 xdesk-host.exe".to_string())?;
            let out = Command::new(bin)
                .arg("-service-uninstall")
                .creation_flags(CREATE_NO_WINDOW)
                .output()
                .map_err(|e| format!("卸载服务失败: {e}"))?;
            if !out.status.success() {
                let err = String::from_utf8_lossy(&out.stderr).trim().to_string();
                return Err(if err.is_empty() {
                    "卸载 Windows 服务失败（请以管理员权限运行 XDesk）".to_string()
                } else {
                    err
                });
            }
            let status = Self::query_windows_service_status();
            if let Some(params) = self.last_params.lock().ok().and_then(|g| g.clone()) {
                let _ = self.start(
                    &params.server_url,
                    &params.token,
                    &params.device_id,
                    &params.device_name,
                    params.lock_on_disconnect,
                    params.virtual_display,
                    &params.virtual_display_res,
                    params.privacy_screen,
                    &params.encoder,
                    params.resource_dir,
                );
            }
            Ok(status)
        }
    }

    #[allow(clippy::too_many_arguments)]
    pub fn start(
        &self,
        server_url: &str,
        token: &str,
        device_id: &str,
        device_name: &str,
        lock_on_disconnect: bool,
        virtual_display: bool,
        virtual_display_res: &str,
        privacy_screen: bool,
        encoder: &str,
        resource_dir: Option<PathBuf>,
    ) -> Result<bool, String> {
        if let Ok(mut guard) = self.last_params.lock() {
            *guard = Some(HostLaunchParams {
                server_url: server_url.to_string(),
                token: token.to_string(),
                device_id: device_id.to_string(),
                device_name: device_name.to_string(),
                lock_on_disconnect,
                virtual_display,
                virtual_display_res: virtual_display_res.to_string(),
                privacy_screen,
                encoder: encoder.to_string(),
                resource_dir: resource_dir.clone(),
            });
        }
        #[cfg(target_os = "windows")]
        if Self::query_windows_service_status().running {
            self.stop();
            return Ok(true);
        }
        self.stop();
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
            .env("XDESK_PARENT_PIPE", "1")
            .stdin(Stdio::piped())
            .env("XDESK_TOKEN", token)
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

        if lock_on_disconnect {
            cmd.arg("-lock-on-disconnect");
        }
        if virtual_display {
            cmd.arg("-virtual-display");
            if !virtual_display_res.trim().is_empty() {
                cmd.arg("-virtual-res").arg(virtual_display_res.trim());
            }
        }
        if privacy_screen {
            cmd.arg("-privacy-screen");
        }

        let child = cmd.spawn().map_err(|e| e.to_string())?;
        let _ = std::fs::write(Self::pid_file_path(), child.id().to_string());
        if let Ok(mut guard) = self.child.lock() {
            *guard = Some(child);
        }
        Ok(true)
    }

    pub fn stop(&self) {
        if let Ok(mut guard) = self.child.lock() {
            if let Some(mut child) = guard.take() {
                // Let the host restore the local audio state before forcing termination.
                drop(child.stdin.take());
                for _ in 0..100 {
                    if matches!(child.try_wait(), Ok(Some(_))) {
                        let _ = std::fs::remove_file(Self::pid_file_path());
                        return;
                    }
                    std::thread::sleep(std::time::Duration::from_millis(25));
                }
                #[cfg(target_os = "windows")]
                {
                    let mut tk = Command::new("taskkill");
                    tk.creation_flags(CREATE_NO_WINDOW);
                    let _ = tk.args(["/F", "/T", "/PID", &child.id().to_string()]).status();
                }
                let _ = child.kill();
                let _ = child.wait();
            }
        }
        let _ = std::fs::remove_file(Self::pid_file_path());
    }
}
