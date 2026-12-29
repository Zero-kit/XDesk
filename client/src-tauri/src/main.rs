#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

#[cfg(windows)]
fn windows_installer_action() -> Option<i32> {
    use std::os::windows::process::CommandExt;
    use std::path::PathBuf;
    use std::process::Command;

    let mut args = std::env::args_os().skip(1);
    let action = args.next()?;
    let action = action.to_str()?;
    let result = match action {
        "--uninstall-windows-components" | "--prepare-msi-update" | "--restore-msi-service" => {
            (|| {
                let root = std::env::var_os("SystemRoot")?;
                let mut powershell = Command::new(
                    PathBuf::from(root).join(r"System32\WindowsPowerShell\v1.0\powershell.exe"),
                );
                powershell.args(["-NoProfile", "-NonInteractive", "-Command"]);
                if action == "--uninstall-windows-components" {
                    powershell
                        .arg(include_str!("uninstall_windows.ps1"))
                        .env("XDESK_UNINSTALL_EXE", std::env::current_exe().ok()?)
                        .env("XDESK_UNINSTALL_PID", std::process::id().to_string());
                } else {
                    let install_dir = args.next()?;
                    let product_code = args.next()?;
                    let script = if action == "--restore-msi-service" {
                        "& ([scriptblock]::Create($env:XDESK_UPDATE_PREPARE)) -Msi -Restore"
                    } else {
                        "& ([scriptblock]::Create($env:XDESK_UPDATE_PREPARE)) -Msi"
                    };
                    powershell
                        .arg(script)
                        .env(
                            "XDESK_UPDATE_PREPARE",
                            include_str!("prepare_windows_update.ps1"),
                        )
                        .env("XDESK_INSTDIR", install_dir)
                        .env("XDESK_MSI_PRODUCT", product_code);
                }
                powershell.creation_flags(0x08000000).status().ok()?.code()
            })()
        }
        _ => return None,
    };
    Some(result.unwrap_or(1))
}

fn main() {
    #[cfg(windows)]
    if let Some(code) = windows_installer_action() {
        std::process::exit(code);
    }
    xdesk_client_lib::run();
}
