use crate::config::{config_path, load_host_config, try_edit_host_config, HostConfig};
use crate::system_ops::resolve_sidecar_binary;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{mpsc, Arc, Mutex};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, WebviewWindow};

#[derive(Clone, Debug, PartialEq, Eq, Deserialize, Serialize)]
#[serde(default)]
pub struct ForwardSettings {
    pub enabled: bool,
    pub addresses: String,
    pub cidrs: String,
    pub ports: String,
}

impl Default for ForwardSettings {
    fn default() -> Self {
        Self { enabled: false, addresses: "lan".into(), cidrs: String::new(), ports: String::new() }
    }
}

#[derive(Deserialize)]
struct AppliedSettings {
    port_forward_revision: u64,
    port_forward: ForwardSettings,
    allow_remote_control: bool,
    #[serde(default)]
    error: String,
}

#[derive(Default)]
pub(crate) struct ForwardProcess(Mutex<Option<Process>>);

struct Process {
    child: Child,
    pipe: Arc<Pipe>,
    account: String,
    token: String,
}

type Reply = Result<Value, String>;
type Pending = Arc<Mutex<Option<HashMap<u64, mpsc::Sender<Reply>>>>>;
const MAX_REPLY_LINE: u64 = 2 * 1024 * 1024;

fn read_replies(mut output: impl BufRead, pending: &Pending) {
    use std::io::Read;
    let mut line = Vec::new();
    loop {
        line.clear();
        match (&mut output).take(MAX_REPLY_LINE).read_until(b'\n', &mut line) {
            Ok(0) | Err(_) => break,
            Ok(n) if n as u64 == MAX_REPLY_LINE && line.last() != Some(&b'\n') => {
                if output.skip_until(b'\n').is_err() {
                    break;
                }
                continue;
            }
            Ok(_) => {}
        }
        let Ok(reply) = serde_json::from_slice::<Value>(&line) else { continue };
        let Some(id) = reply.get("request_id").and_then(Value::as_u64) else { continue };
        if let Some(sender) = pending
            .lock()
            .ok()
            .and_then(|mut requests| requests.as_mut()?.remove(&id))
        {
            let output = match reply.get("error").and_then(Value::as_str) {
                Some(error) => Err(error.to_owned()),
                None => Ok(reply.get("value").cloned().unwrap_or(Value::Null)),
            };
            let _ = sender.send(output);
        }
    }
    if let Ok(mut requests) = pending.lock() {
        requests.take();
    }
}

struct Pipe {
    input: Mutex<ChildStdin>,
    pending: Pending,
    next: AtomicU64,
}

impl Pipe {
    fn new(input: ChildStdin, output: ChildStdout) -> Self {
        let pending: Pending = Arc::new(Mutex::new(Some(HashMap::new())));
        let reader_pending = Arc::clone(&pending);
        std::thread::spawn(move || read_replies(BufReader::new(output), &reader_pending));
        Self {
            input: Mutex::new(input),
            pending,
            next: AtomicU64::new(1),
        }
    }

    fn request(&self, mut command: Value, timeout: Duration) -> Reply {
        let id = self.next.fetch_add(1, Ordering::Relaxed);
        command["request_id"] = json!(id);
        let mut bytes = serde_json::to_vec(&command).map_err(|e| e.to_string())?;
        bytes.push(b'\n');
        let (sender, receiver) = mpsc::channel();
        self.pending
            .lock()
            .map_err(|e| e.to_string())?
            .as_mut()
            .ok_or("port_forward_helper_missing")?
            .insert(id, sender);
        let result = (|| {
            self.input
                .lock()
                .map_err(|e| e.to_string())?
                .write_all(&bytes)
                .map_err(|e| e.to_string())?;
            receiver
                .recv_timeout(timeout)
                .map_err(|_| "port_forward_helper_missing".to_owned())?
        })();
        if let Ok(mut requests) = self.pending.lock() {
            if let Some(requests) = requests.as_mut() {
                requests.remove(&id);
            }
        }
        result
    }
}

impl Process {
    fn spawn(
        app: &AppHandle,
        account: String,
        server: &str,
        token: String,
    ) -> Result<Self, String> {
        let binary =
            resolve_sidecar_binary(app, "xdesk-host").ok_or("port_forward_helper_missing")?;
        let rules = config_path().with_file_name(format!("port-forward-{account}.json"));
        let mut command = Command::new(binary);
        let server_pin = crate::config::server_pin(&load_host_config(), server);
        command
            .arg("-port-forward-controller")
            .arg(rules)
            .arg("-server")
            .arg(server)
            .env("XDESK_TOKEN", &token)
            .env("XDESK_SERVER_CERT_SHA256", server_pin.unwrap_or_default())
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::null());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x08000000);
        }
        let mut child = command.spawn().map_err(|e| e.to_string())?;
        let input = child.stdin.take().ok_or("port_forward_helper_missing")?;
        let output = child.stdout.take().ok_or("port_forward_helper_missing")?;
        Ok(Self {
            child,
            pipe: Arc::new(Pipe::new(input, output)),
            account,
            token,
        })
    }

    fn stop(mut self, reason: &str) {
        let stopped = self.pipe.request(
            json!({"action": "stop", "reason": reason}),
            Duration::from_secs(2),
        );
        let deadline = Instant::now() + Duration::from_secs(1);
        if stopped.is_ok() {
            while Instant::now() < deadline {
                if !matches!(self.child.try_wait(), Ok(None)) {
                    return;
                }
                std::thread::sleep(Duration::from_millis(20));
            }
        }
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl ForwardProcess {
    pub(crate) fn stop(&self, reason: &str) {
        if let Ok(mut current) = self.0.lock() {
            if let Some(process) = current.take() {
                process.stop(reason);
            }
        }
    }
}

pub(crate) fn forward_account(server: &str, user_id: &str) -> String {
    let mut digest = Sha256::new();
    digest.update(server.trim().trim_end_matches('/').as_bytes());
    digest.update([0]);
    digest.update(user_id.as_bytes());
    format!("{:x}", digest.finalize())
}

fn require_main(window: &WebviewWindow) -> Result<(), String> {
    if window.label() == "main" {
        Ok(())
    } else {
        Err("port_forward_invalid_window".to_owned())
    }
}

#[tauri::command]
pub(crate) async fn start_port_forward(
    app: AppHandle,
    window: WebviewWindow,
    server: String,
    user_id: String,
    token: String,
) -> Result<(), String> {
    require_main(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let server = server.trim().trim_end_matches('/');
        let account = forward_account(server, &user_id);
        let state = app.state::<ForwardProcess>();
        let mut current = state.0.lock().map_err(|e| e.to_string())?;
        if let Some(process) = current.as_mut() {
            if process.account == account
                && process.token == token
                && process
                    .child
                    .try_wait()
                    .map_err(|e| e.to_string())?
                    .is_none()
            {
                return Ok(());
            }
        }
        if let Some(process) = current.take() {
            process.stop("account_changed");
        }
        *current = Some(Process::spawn(&app, account, server, token)?);
        Ok(())
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
pub(crate) async fn stop_port_forward(app: AppHandle, window: WebviewWindow) -> Result<(), String> {
    require_main(&window)?;
    tauri::async_runtime::spawn_blocking(move || app.state::<ForwardProcess>().stop("logout"))
        .await
        .map_err(|e| e.to_string())
}

#[tauri::command]
pub(crate) async fn port_forward_request(
    app: AppHandle,
    window: WebviewWindow,
    command: Value,
    account_scope: String,
) -> Result<Value, String> {
    let action = command.get("action").and_then(Value::as_str).unwrap_or("");
    let can_read_or_stop = window.label() == "main" && matches!(action, "status" | "disable" | "reconcile");
    let can_manage = window.label().starts_with("tool-port_forward-")
        && matches!(
            action,
            "status" | "random" | "reconcile" | "configure_runtime" | "enable" | "disable"
        );
    if !can_read_or_stop && !can_manage {
        return Err("port_forward_invalid_window".to_owned());
    }
    let command = if can_read_or_stop && action == "disable" {
        let id = command.get("id").and_then(Value::as_str).filter(|id| !id.is_empty())
            .ok_or_else(|| "port_forward_invalid_rule".to_owned())?;
        serde_json::json!({ "action": "disable", "id": id })
    } else {
        command
    };
    let [server, user]: [String; 2] = serde_json::from_str(&account_scope)
        .map_err(|_| "port_forward_helper_missing".to_owned())?;
    let account = forward_account(&server, &user);
    tauri::async_runtime::spawn_blocking(move || {
        controller_pipe(&app, &account)?.request(command, Duration::from_secs(32))
    })
    .await
    .map_err(|e| e.to_string())?
}

fn controller_pipe(app: &AppHandle, account: &str) -> Result<Arc<Pipe>, String> {
    let state = app.state::<ForwardProcess>();
    let current = state.0.lock().map_err(|e| e.to_string())?;
    current
        .as_ref()
        .filter(|process| process.account == account)
        .map(|process| process.pipe.clone())
        .ok_or_else(|| "port_forward_helper_missing".to_owned())
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
enum PolicyState {
    Applied,
    Pending,
    Inactive,
    Failed,
}

#[derive(Serialize)]
pub(crate) struct PolicyUpdate {
    config: HostConfig,
    state: PolicyState,
}

fn confirmed_state(
    config: &HostConfig,
    running: Result<bool, String>,
    ack: Option<AppliedSettings>,
) -> PolicyState {
    if !config.allow_remote_control || matches!(running, Ok(false)) {
        return PolicyState::Inactive;
    }
    if running.is_err() {
        return PolicyState::Pending;
    }
    match ack {
        Some(applied)
            if applied.port_forward_revision == config.port_forward_revision
                && applied.port_forward == config.port_forward
                && applied.allow_remote_control == config.allow_remote_control =>
        {
            if applied.error.is_empty() {
                PolicyState::Applied
            } else {
                PolicyState::Failed
            }
        }
        _ => PolicyState::Pending,
    }
}

fn policy_state(app: &AppHandle, config: &HostConfig) -> PolicyState {
    let mut ack = config_path().into_os_string();
    ack.push(".port-forward-applied");
    let applied = std::fs::read(ack)
        .ok()
        .and_then(|raw| serde_json::from_slice(&raw).ok());
    let running = app
        .state::<crate::host_manager::HostProcessManager>()
        .is_running();
    confirmed_state(config, running, applied)
}

fn validate_policy(
    settings: &ForwardSettings,
    resolve_binary: impl FnOnce() -> Option<std::path::PathBuf>,
) -> Result<(), String> {
    if !settings.enabled {
        return Ok(());
    }
    let binary = resolve_binary().ok_or("port_forward_helper_missing")?;
    let mut command = Command::new(binary);
    command
        .arg("-port-forward-validate")
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x08000000);
    }
    let mut child = command.spawn().map_err(|e| e.to_string())?;
    let sent = child
        .stdin
        .take()
        .ok_or("port_forward_helper_missing")
        .and_then(|input| {
            serde_json::to_writer(input, settings).map_err(|_| "port_forward_policy_invalid")
        });
    let status = child.wait().map_err(|e| e.to_string())?;
    if sent.is_ok() && status.success() {
        Ok(())
    } else {
        Err("port_forward_policy_invalid".to_owned())
    }
}

#[tauri::command]
pub(crate) async fn get_port_forward_policy_status(
    app: AppHandle,
    window: WebviewWindow,
) -> Result<PolicyUpdate, String> {
    require_main(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let config = load_host_config();
        PolicyUpdate {
            state: policy_state(&app, &config),
            config,
        }
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
pub(crate) async fn apply_port_forward_settings(
    app: AppHandle,
    window: WebviewWindow,
    settings: ForwardSettings,
) -> Result<PolicyUpdate, String> {
    require_main(&window)?;
    tauri::async_runtime::spawn_blocking(move || {
        let before = load_host_config();
        validate_policy(&settings, || resolve_sidecar_binary(&app, "xdesk-host"))?;
        let config = try_edit_host_config(|config| {
            // A login change during validation must not revive an old policy.
            if config.account_access_scope != before.account_access_scope
                || config.custom_server_url != before.custom_server_url
            {
                return Err("settings_changed".into());
            }
            config.port_forward = settings;
            config.port_forward_revision = config.port_forward_revision.wrapping_add(1);
            Ok(())
        })?;
        // Return the persisted configuration on every post-write outcome.
        // The UI can distinguish the configured switch from an acknowledged policy.
        let deadline = Instant::now() + Duration::from_secs(4);
        let mut state = policy_state(&app, &config);
        while state == PolicyState::Pending && Instant::now() < deadline {
            std::thread::sleep(Duration::from_millis(100));
            state = policy_state(&app, &config);
        }
        let latest = load_host_config();
        if latest != config {
            state = policy_state(&app, &latest);
        }
        Ok(PolicyUpdate {
            config: latest,
            state,
        })
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn stdout_noise_does_not_end_the_reply_stream() {
        let (send, recv) = mpsc::channel();
        let pending: Pending = Arc::new(Mutex::new(Some(HashMap::from([(7, send)]))));
        let mut output = b"helper started\n\xff\n{\"event\":\"ready\"}\n".to_vec();
        output.extend(std::iter::repeat_n(b'x', MAX_REPLY_LINE as usize + 10));
        output.extend_from_slice(b"\n{\"request_id\":7,\"value\":true}\n");
        read_replies(std::io::Cursor::new(output), &pending);
        assert_eq!(recv.recv().unwrap().unwrap(), json!(true));
        assert!(pending.lock().unwrap().is_none());
    }

    #[test]
    fn disabling_policy_does_not_require_a_helper_or_valid_allowlist() {
        let settings = ForwardSettings {
            enabled: false,
            ports: "invalid".to_owned(),
            ..ForwardSettings::default()
        };
        assert!(validate_policy(&settings, || panic!("disable looked up the helper")).is_ok());
    }

    #[test]
    fn new_policy_defaults_to_lan_and_respects_saved_choices() {
        let new: ForwardSettings = serde_json::from_str("{}").unwrap();
        assert!(!new.enabled);
        assert_eq!(new.addresses, "lan");
        let saved: ForwardSettings = serde_json::from_str(r#"{"enabled":false,"addresses":"loopback"}"#).unwrap();
        assert!(!saved.enabled);
        assert_eq!(saved.addresses, "loopback");
    }

    #[test]
    fn only_matching_policy_acknowledgement_marks_saved_settings_applied() {
        let config = HostConfig {
            allow_remote_control: true,
            port_forward_revision: 4,
            port_forward: ForwardSettings {
                enabled: true,
                ..Default::default()
            },
            ..Default::default()
        };
        let ack = |revision, error: &str| AppliedSettings {
            port_forward_revision: revision,
            port_forward: config.port_forward.clone(),
            allow_remote_control: true,
            error: error.to_owned(),
        };
        assert_eq!(
            confirmed_state(&config, Ok(true), None),
            PolicyState::Pending
        );
        assert_eq!(
            confirmed_state(&config, Ok(true), Some(ack(3, ""))),
            PolicyState::Pending
        );
        assert_eq!(
            confirmed_state(&config, Ok(true), Some(ack(4, "invalid"))),
            PolicyState::Failed
        );
        assert_eq!(
            confirmed_state(&config, Ok(true), Some(ack(4, ""))),
            PolicyState::Applied
        );
        assert_eq!(
            confirmed_state(&config, Ok(false), Some(ack(4, ""))),
            PolicyState::Inactive
        );
    }
}
