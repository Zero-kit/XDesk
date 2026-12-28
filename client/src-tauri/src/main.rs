#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    #[cfg(windows)]
    if std::env::args_os().nth(1).as_deref() == Some(std::ffi::OsStr::new("--uninstall-windows-components")) {
        use std::os::windows::process::CommandExt;
        let result = (|| {
            let root = std::env::var_os("SystemRoot")?;
            let exe = std::env::current_exe().ok()?;
            std::process::Command::new(std::path::PathBuf::from(root)
                .join(r"System32\WindowsPowerShell\v1.0\powershell.exe"))
                .args(["-NoProfile", "-NonInteractive", "-Command", include_str!("uninstall_windows.ps1")])
                .env("XDESK_UNINSTALL_EXE", exe)
                .env("XDESK_UNINSTALL_PID", std::process::id().to_string())
                .creation_flags(0x08000000)
                .status().ok()?.code()
        })();
        std::process::exit(result.unwrap_or(1));
    }
    xdesk_client_lib::run();
}
