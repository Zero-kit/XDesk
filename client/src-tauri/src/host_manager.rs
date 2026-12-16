use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;

#[derive(Default)]
pub struct HostProcessManager {
    child: Mutex<Option<Child>>,
}

impl HostProcessManager {
    fn resolve_binary() -> Option<PathBuf> {
        let name = if cfg!(target_os = "windows") {
            "xdesk-host.exe"
        } else {
            "xdesk-host"
        };

        if let Ok(exe) = std::env::current_exe() {
            if let Some(dir) = exe.parent() {
                let candidate = dir.join(name);
                if candidate.exists() {
                    return Some(candidate);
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

    fn state_dir() -> PathBuf {
        std::env::var_os("APPDATA")
            .or_else(|| std::env::var_os("HOME"))
            .map(PathBuf::from)
            .unwrap_or_else(|| PathBuf::from("."))
            .join(".xdesk")
    }

    fn pid_file_path() -> PathBuf {
        Self::state_dir().join("host.pid")
    }

    fn kill_stale_pid() {
        let pid_path = Self::pid_file_path();
        if let Ok(raw) = std::fs::read_to_string(&pid_path) {
            if let Ok(pid) = raw.trim().parse::<u32>() {
                #[cfg(unix)]
                {
                    let _ = Command::new("kill").arg("-TERM").arg(pid.to_string()).status();
                }
            }
            let _ = std::fs::remove_file(&pid_path);
        }
    }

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
    ) -> Result<bool, String> {
        self.stop();
        Self::kill_stale_pid();

        let bin = match Self::resolve_binary() {
            Some(p) => p,
            None => return Ok(false),
        };

        let log_dir = Self::state_dir();
        let _ = std::fs::create_dir_all(&log_dir);
        let log_file = std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(log_dir.join("host.log"))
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
            .arg("-token")
            .arg(token)
            .arg("-id")
            .arg(device_id)
            .arg("-name")
            .arg(device_name)
            .arg("-ppid")
            .arg(std::process::id().to_string())
            .stdout(stdout_cfg)
            .stderr(stderr_cfg);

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
                let _ = child.kill();
                let _ = child.wait();
            }
        }
        let _ = std::fs::remove_file(Self::pid_file_path());
    }
}
