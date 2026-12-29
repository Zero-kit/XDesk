// Native approval protects permission increases and changes to server trust.
use crate::{config::HostConfig, i18n};
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons, MessageDialogKind};

fn changes(old: &HostConfig, new: &HostConfig) -> Vec<&'static str> {
    let mut labels = Vec::new();
    let new_account = new.allow_remote_control
        && (!old.allow_remote_control || old.account_access_scope != new.account_access_scope);
    if new_account {
        labels.push(i18n::text(
            "登录同一账号的设备均可直接控制本机",
            "Any device signed in to this account can control this computer",
        ));
    }
    if (!old.allow_terminal || new_account) && new.allow_terminal {
        labels.push(i18n::text("远程终端", "Remote shell"));
    }
    if (old.disable_files || new_account) && !new.disable_files {
        labels.push(i18n::text("远程文件管理", "Remote file management"));
    }
    if new_account && new.port_forward.enabled {
        labels.push(i18n::text(
            "同账号设备可使用本机已启用的端口转发规则",
            "Devices on this account can use the existing port forwarding rules",
        ));
    }
    if !old.auto_start && new.auto_start {
        labels.push(i18n::text("开机自启", "Start at login"));
    }
    if !new.launchers.is_empty() && (old.launchers != new.launchers || new_account) {
        labels.push(if new_account {
            i18n::text(
                "远程启动已授权的应用",
                "Launch approved applications remotely",
            )
        } else {
            i18n::text(
                "远程应用启动配置变更",
                "Change remote application launchers",
            )
        });
    }
    labels
}

pub(crate) fn confirm(app: &tauri::AppHandle, message: String) -> Result<(), String> {
    use std::sync::Mutex;
    static PROMPT: Mutex<()> = Mutex::new(());
    let _guard = PROMPT.try_lock().map_err(|_| "approval_pending")?;
    if app
        .dialog()
        .message(message)
        .title("XDesk")
        .kind(MessageDialogKind::Warning)
        .buttons(MessageDialogButtons::YesNo)
        .blocking_show()
    {
        Ok(())
    } else {
        Err("permission_denied".into())
    }
}

fn approval_target(new: &HostConfig) -> Result<String, String> {
    if !new.allow_remote_control {
        return Ok(String::new());
    }
    if !new.hosting_role() {
        return Err("host_credential_required".into());
    }
    let server = crate::config::effective_server_url(new);
    let scope = new
        .account_access_scope
        .as_deref()
        .ok_or("host_credential_required")?;
    let user = crate::config::account_owner(scope, &server).ok_or("host_credential_required")?;
    let account = i18n::text("账号 ID", "Account ID");
    Ok(format!("{server}\n{account}  {user}\n\n"))
}

pub fn approve_changes(
    app: &tauri::AppHandle,
    old: &HostConfig,
    new: &HostConfig,
) -> Result<(), String> {
    let target = approval_target(new)?;
    let labels = changes(old, new);
    if labels.is_empty() {
        return Ok(());
    }
    let title = i18n::text(
        "允许 XDesk 对本机进行以下更改吗？",
        "Allow XDesk to make these changes on this computer?",
    );
    confirm(app, format!("{title}\n\n{target}{}", labels.join("\n")))
}

fn trust_change(old: &HostConfig, new: &HostConfig) -> Result<Option<String>, String> {
    let server = crate::config::effective_server_url(new);
    let target = crate::desktop_network::endpoint(&server)?;
    let pin = crate::config::server_pin(new, &server);
    let new_pin = pin != crate::config::server_pin(old, &server);
    let switching_host =
        old.allow_remote_control && crate::config::effective_server_url(old) != server;
    if !new_pin && !switching_host {
        return Ok(None);
    }
    let title = if new_pin {
        i18n::text(
            "核对服务器指纹后允许信任此证书吗？",
            "Trust this certificate after verifying the server fingerprint?",
        )
    } else {
        i18n::text(
            "已开启远程控制。允许更改此电脑连接的服务器吗？",
            "Remote control is enabled. Change the server for this computer?",
        )
    };
    let fingerprint = pin.map(|p| format!("\nSHA-256  {p}")).unwrap_or_default();
    Ok(Some(format!("{title}\n\n{target}{fingerprint}")))
}

pub fn approve_server(
    app: &tauri::AppHandle,
    old: &HostConfig,
    new: &HostConfig,
) -> Result<(), String> {
    if let Some(prompt) = trust_change(old, new)? {
        confirm(app, prompt)?;
    }
    Ok(())
}

pub fn confirm_service(app: &tauri::AppHandle) -> Result<(), String> {
    confirm(
        app,
        i18n::text(
            "允许安装 XDesk Windows 服务并使用已保存的权限进行无人值守远程控制吗？",
            "Install the XDesk Windows service for unattended access with the saved permissions?",
        )
        .into(),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn saved_trust_is_reused_and_host_switches_need_approval() {
        let old = HostConfig {
            allow_remote_control: false,
            ..HostConfig::default()
        };
        let mut next = old.clone();
        let url = "https://office.test:9443".to_string();
        crate::config::save_server(&mut next, Some(url.clone()), None).unwrap();
        assert_eq!(trust_change(&old, &next).unwrap(), None);
        let active = HostConfig {
            allow_remote_control: true,
            ..old.clone()
        };
        assert!(trust_change(&active, &next)
            .unwrap()
            .unwrap()
            .contains(&url));
        let pin = "AB".repeat(32);
        crate::config::save_server(&mut next, Some(url), Some(pin.clone())).unwrap();
        assert!(trust_change(&old, &next).unwrap().unwrap().contains(&pin));
        assert_eq!(trust_change(&next, &next).unwrap(), None);
    }

    #[test]
    fn only_privilege_increases_need_native_approval() {
        let old = HostConfig {
            allow_remote_control: false,
            ..HostConfig::default()
        };
        assert!(changes(&old, &old).is_empty());
        assert!(changes(&old, &HostConfig::default()).is_empty());
        let new = HostConfig {
            allow_remote_control: true,
            allow_terminal: true,
            disable_files: false,
            auto_start: true,
            ..old.clone()
        };
        assert_eq!(changes(&old, &new).len(), 4);
        assert!(changes(&new, &old).is_empty());
    }

    #[test]
    fn automatic_access_needs_one_approval_and_never_transfers_silently() {
        let initial = HostConfig::default();
        let first = HostConfig {
            desktop_role: Some(crate::config::DesktopRole::Both),
            allow_remote_control: true,
            custom_server_url: Some("https://desk.test".into()),
            account_access_scope: Some(r#"["https://desk.test","first"]"#.into()),
            ..initial.clone()
        };
        let second = HostConfig {
            account_access_scope: Some(r#"["https://desk.test","second"]"#.into()),
            ..first.clone()
        };
        assert_eq!(changes(&initial, &first).len(), 1);
        assert!(changes(&first, &first).is_empty());
        assert_eq!(changes(&first, &second).len(), 1);
        assert!(approval_target(&first).unwrap().contains("first"));
        for role in [
            None,
            Some(crate::config::DesktopRole::Pending),
            Some(crate::config::DesktopRole::Controller),
        ] {
            let mut invalid = first.clone();
            invalid.desktop_role = role;
            assert!(approval_target(&invalid).is_err());
        }
        let mut invalid = first;
        invalid.account_access_scope = None;
        assert!(approval_target(&invalid).is_err());
        invalid.account_access_scope = Some(r#"["https://other.test","second"]"#.into());
        assert!(approval_target(&invalid).is_err());
        invalid.allow_remote_control = false;
        assert!(approval_target(&invalid).is_ok());
    }

    #[test]
    fn initial_account_approval_includes_existing_privileged_features() {
        let mut old = HostConfig {
            allow_remote_control: true,
            allow_terminal: true,
            disable_files: false,
            launchers: vec![serde_json::json!({"name": "Editor"})],
            ..Default::default()
        };
        old.port_forward.enabled = true;
        let mut new = old.clone();
        new.account_access_scope = Some(r#"["https://desk.test","user"]"#.into());
        assert_eq!(changes(&old, &new).len(), 5);
        assert!(changes(&new, &new).is_empty());
        old.allow_remote_control = false;
        old.account_access_scope
            .clone_from(&new.account_access_scope);
        assert_eq!(changes(&old, &new).len(), 5);
    }
}
