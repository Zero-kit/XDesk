// Native approval protects permission increases and changes to server trust.
use crate::{config::HostConfig, i18n};
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons, MessageDialogKind};

fn changes(old: &HostConfig, new: &HostConfig) -> Vec<&'static str> {
    let mut labels = Vec::new();
    if !old.allow_remote_control && new.allow_remote_control {
        labels.push(i18n::text(
            "同账号远程控制",
            "Remote control by this account",
        ));
    }
    if !old.allow_terminal && new.allow_terminal {
        labels.push(i18n::text("远程终端", "Remote shell"));
    }
    if old.disable_files && !new.disable_files {
        labels.push(i18n::text("远程文件管理", "Remote file management"));
    }
    if !old.auto_start && new.auto_start {
        labels.push(i18n::text("开机自启", "Start at login"));
    }
    if !new.launchers.is_empty() && old.launchers != new.launchers {
        labels.push(i18n::text(
            "远程应用启动配置变更",
            "Change remote application launchers",
        ));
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

pub fn approve_changes(
    app: &tauri::AppHandle,
    old: &HostConfig,
    new: &HostConfig,
) -> Result<(), String> {
    let labels = changes(old, new);
    if labels.is_empty() {
        return Ok(());
    }
    let title = i18n::text(
        "允许 XDesk 对本机进行以下更改吗？",
        "Allow XDesk to make these changes on this computer?",
    );
    confirm(app, format!("{title}\n\n{}", labels.join("\n")))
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
        let active = HostConfig::default();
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
        assert_eq!(changes(&old, &HostConfig::default()).len(), 1);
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
}
