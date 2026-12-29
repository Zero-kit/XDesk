use crate::host_manager::HostProcessManager;
use crate::updater;
use tauri::{Emitter, Manager};

#[tauri::command]
pub(crate) async fn check_update(preview: Option<bool>) -> Result<updater::LatestReleaseInfo, String> {
    tauri::async_runtime::spawn_blocking(move || updater::check_latest_release(preview.unwrap_or(false)))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
pub(crate) fn update_installer_suffix() -> Option<&'static str> {
    updater::preferred_installer_suffix()
}

#[derive(serde::Deserialize)]
pub(crate) struct RemoteUpdateTask {
    id: String,
    sha256: String,
    server: String,
    token: String,
}

struct InstallerGuard;
static INSTALLING_UPDATE: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

impl Drop for InstallerGuard {
    fn drop(&mut self) {
        INSTALLING_UPDATE.store(false, std::sync::atomic::Ordering::SeqCst);
    }
}

impl RemoteUpdateTask {
    fn report(&self, status: &str) -> Result<(), String> {
        if self.id.len() != 32 || !self.id.bytes().all(|c| c.is_ascii_hexdigit()) {
            return Err("Invalid update task ID".into());
        }
        let pin = crate::config::server_pin(&crate::config::load_host_config(), &self.server);
        let bridge = crate::server_tls::PinnedServerBridge::default();
        let base = bridge.configure(&self.server, pin.as_deref())?;
        let agent = updater::receipt_agent(base.is_some())
            .map_err(|error| receipt_transport_error(status, error))?;
        let response = agent.post(format!("{}/api/update-device/task/{}", base.as_deref().unwrap_or(&self.server).trim_end_matches('/'), self.id))
            .header("Authorization", format!("Bearer {}", self.token))
            .header("Content-Type", "application/json")
            .send(serde_json::json!({ "status": status }).to_string())
            .map_err(|error| match error {
                ureq::Error::StatusCode(code) => format!("Update task receipt returned HTTP {code}"),
                error => receipt_transport_error(status, error.to_string()),
            })?;
        if response.status() != 204 {
            return Err("Unexpected update-task receipt response".into());
        }
        Ok(())
    }
}

fn receipt_transport_error(status: &str, error: String) -> String {
    if status == "downloading" {
        "update_task_server_connection_failed".into()
    } else {
        error
    }
}

#[tauri::command]
pub(crate) async fn install_update(
    app: tauri::AppHandle,
    url: String,
    preview: bool,
    remote_task: Option<RemoteUpdateTask>,
) -> Result<bool, String> {
    if INSTALLING_UPDATE.swap(true, std::sync::atomic::Ordering::SeqCst) {
        return Err("An installer is already running".into());
    }
    let installing = InstallerGuard;
    let app_for_progress = app.clone();
    let (installer, remote_task) = tauri::async_runtime::spawn_blocking(move || {
        let expected = updater::current_update_digest(&url, preview)?;
        if let Some(task) = &remote_task {
            if task.sha256 != expected {
                return Err("The installer digest changed after scheduling".into());
            }
            task.report("downloading")?;
        }
        let mut stage_error = None;
        let mut reported_verifying = false;
        let download = updater::download_update_with_progress(&url, |prog| {
            if prog.stage == "verifying" && !reported_verifying {
                reported_verifying = true;
                if let Some(task) = &remote_task {
                    stage_error = task.report("verifying").err();
                }
            }
            let _ = app_for_progress.emit("xdesk-update-progress", prog);
        });
        let installer = match download {
            Ok(path) => path,
            Err(error) => {
                if let Some(task) = &remote_task { let _ = task.report("failed"); }
                return Err(error);
            }
        };
        let verified = (|| {
            if let Some(error) = stage_error { return Err(error); }
            let fresh_digest = updater::current_update_digest(&url, preview)?;
            Ok::<bool, String>(fresh_digest == expected && updater::compute_file_sha256(installer.path())? == expected)
        })();
        if !matches!(verified, Ok(true)) {
            if let Some(task) = &remote_task { let _ = task.report("failed"); }
            return Err(verified.err().unwrap_or_else(|| crate::i18n::text(
                "清单或安装包已变更，请重新检查更新",
                "The manifest or installer changed. Check for updates again.",
            ).into()));
        }
        if let Some(task) = &remote_task {
            task.report("installing")?;
        }
        Ok((installer, remote_task))
    })
    .await
    .map_err(|e| e.to_string())??;

    let size = std::fs::metadata(installer.path()).map(|info| info.len()).unwrap_or(0);
    let _ = app.emit("xdesk-update-progress", updater::UpdateProgress {
        stage: "installing".into(),
        downloaded: size,
        total: size,
        pct: 100,
    });
    let installer_app = app.clone();
    let restart = tauri::async_runtime::spawn_blocking(move || {
        let current_exe = std::env::current_exe().map_err(|e| e.to_string())?;
        #[cfg(target_os = "linux")]
        let manual = installer.path().extension().is_some_and(|ext| ext == "deb" || ext == "rpm")
            || std::env::var_os("APPIMAGE").is_none();
        #[cfg(not(target_os = "linux"))]
        let manual = false;

        if !manual {
            installer_app.state::<HostProcessManager>().stop();
        }
        if let Err(error) = updater::launch_silent_installer(installer.path(), &current_exe) {
            if let Some(task) = &remote_task { let _ = task.report("failed"); }
            return Err(error);
        }
        installer.keep();
        Ok(!manual)
    }).await.map_err(|e| e.to_string())??;
    if !restart {
        return Ok(true);
    }

    std::thread::spawn(move || {
        let _installing = installing;
        std::thread::sleep(std::time::Duration::from_millis(120));
        app.exit(0);
    });
    Ok(true)
}
