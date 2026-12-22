use std::fs;
use std::path::Path;
#[cfg(target_os = "macos")]
use std::path::PathBuf;
use std::process::Command;
#[cfg(target_os = "windows")]
use super::CREATE_NO_WINDOW;
#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

#[cfg(target_os = "windows")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    use std::process::Stdio;

    let install_dir = current_exe.parent().unwrap_or_else(|| Path::new(""));
    let is_msi = installer.extension().is_some_and(|ext| ext.eq_ignore_ascii_case("msi"));

    let install_line = if is_msi {
        r#"start /wait "" msiexec /i "%XDESK_UPDATE_INSTALLER%" /qn /norestart"#
    } else {
        r#"start /wait "" "%XDESK_UPDATE_INSTALLER%" /S"#
    };

    let bat_path = std::env::temp_dir().join("xdesk-apply-update.cmd");
    let log_path = std::env::temp_dir().join("xdesk-update.log");
    // Do NOT pass /T when killing xdesk-client.exe, otherwise cmd.exe kills itself
    // if the parent process is still exiting when the timer expires.
    let script = format!(
        "@echo off\r\n\
setlocal DisableDelayedExpansion\r\n\
chcp 65001 >nul\r\n\
echo [%date% %time%] update started >> \"%XDESK_UPDATE_LOG%\"\r\n\
ping -n 3 127.0.0.1 >nul\r\n\
set \"SVC_WAS_RUNNING=0\"\r\n\
sc query XDeskHostService 2>nul | find /I \"RUNNING\" >nul && set \"SVC_WAS_RUNNING=1\"\r\n\
if \"%SVC_WAS_RUNNING%\"==\"1\" (\r\n\
  sc stop XDeskHostService >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
  ping -n 2 127.0.0.1 >nul\r\n\
)\r\n\
taskkill /F /T /IM xdesk-host.exe >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
taskkill /F /IM xdesk-viewer.exe >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
powershell -NoProfile -NonInteractive -Command \"$d = $env:XDESK_INSTDIR.TrimEnd('\\') + '\\'; Get-Process ffmpeg -ErrorAction SilentlyContinue | Where-Object {{ $_.Path -and $_.Path.StartsWith($d, [System.StringComparison]::OrdinalIgnoreCase) }} | Stop-Process -Force -ErrorAction SilentlyContinue\" >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
taskkill /F /IM xdesk-client.exe >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
ping -n 2 127.0.0.1 >nul\r\n\
{install_line}\r\n\
set \"INSTALL_RC=%ERRORLEVEL%\"\r\n\
echo [%date% %time%] installer exit code=%INSTALL_RC% >> \"%XDESK_UPDATE_LOG%\"\r\n\
if \"%INSTALL_RC%\"==\"0\" (\r\n\
  del /f /q \"%XDESK_UPDATE_INSTALLER%\" >nul 2>&1\r\n\
)\r\n\
if \"%SVC_WAS_RUNNING%\"==\"1\" (\r\n\
  sc start XDeskHostService >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
)\r\n\
start \"\" \"%XDESK_UPDATE_EXE%\"\r\n\
del /f /q \"%~f0\" >nul 2>&1\r\n"
    );
    fs::write(&bat_path, script).map_err(|e| localized_format!("写入更新脚本失败: {e}", "Could not write update script: {e}"))?;

    Command::new("cmd")
        .args(["/D", "/V:OFF", "/S", "/C"])
        .raw_arg(r#"""%XDESK_UPDATE_SCRIPT%"""#)
        .env("XDESK_UPDATE_SCRIPT", &bat_path)
        .env("XDESK_UPDATE_LOG", &log_path)
        .env("XDESK_UPDATE_INSTALLER", installer)
        .env("XDESK_UPDATE_EXE", current_exe)
        .env("XDESK_INSTDIR", install_dir)
        .creation_flags(CREATE_NO_WINDOW)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| localized_format!("启动静默安装失败: {e}", "Could not start silent installation: {e}"))?;
    Ok(())
}

#[cfg(target_os = "macos")]
fn sh_quote(s: &str) -> String {
    format!("'{}'", s.replace('\'', "'\\''"))
}

#[cfg(target_os = "macos")]
fn resolve_macos_app_bundle(current_exe: &Path) -> PathBuf {
    for anc in current_exe.ancestors() {
        if anc.extension().and_then(|e| e.to_str()) == Some("app") {
            return anc.to_path_buf();
        }
    }
    PathBuf::from("/Applications/XDesk.app")
}

#[cfg(target_os = "macos")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    let target_app = resolve_macos_app_bundle(current_exe);
    let dmg_q = sh_quote(&installer.to_string_lossy());
    let app_q = sh_quote(&target_app.to_string_lossy());
    let pid = std::process::id();
    let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");

    let script = format!(
        "#!/usr/bin/env bash\n\
set -u\n\
for _ in $(seq 1 20); do\n\
  kill -0 {pid} 2>/dev/null || break\n\
  sleep 0.25\n\
done\n\
DMG={dmg_q}\n\
TARGET_APP={app_q}\n\
NEW_APP=\"${{TARGET_APP}}.new\"\n\
BAK_APP=\"${{TARGET_APP}}.bak\"\n\
MNT=$(mktemp -d /tmp/xdesk-mnt.XXXXXX)\n\
if hdiutil attach -nobrowse -quiet -mountpoint \"$MNT\" \"$DMG\"; then\n\
  SRC_APP=$(find \"$MNT\" -maxdepth 2 -name '*.app' -print -quit)\n\
  if [ -n \"$SRC_APP\" ]; then\n\
    rm -rf \"$NEW_APP\" \"$BAK_APP\"\n\
    if ditto \"$SRC_APP\" \"$NEW_APP\"; then\n\
      xattr -dr com.apple.quarantine \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      if security find-identity -v -p codesigning 2>/dev/null | grep -q \"XDesk Local Sign\"; then\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-host\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-viewer\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      fi\n\
      if [ -e \"$TARGET_APP\" ]; then\n\
        mv \"$TARGET_APP\" \"$BAK_APP\" || true\n\
      fi\n\
      if mv \"$NEW_APP\" \"$TARGET_APP\"; then\n\
        rm -rf \"$BAK_APP\"\n\
      else\n\
        if [ -e \"$BAK_APP\" ] && [ ! -e \"$TARGET_APP\" ]; then\n\
          mv \"$BAK_APP\" \"$TARGET_APP\" || true\n\
        fi\n\
        rm -rf \"$NEW_APP\"\n\
      fi\n\
    else\n\
      rm -rf \"$NEW_APP\"\n\
    fi\n\
  fi\n\
  hdiutil detach \"$MNT\" -quiet || hdiutil detach \"$MNT\" -force -quiet || true\n\
fi\n\
rmdir \"$MNT\" 2>/dev/null || true\n\
rm -f \"$DMG\"\n\
open \"$TARGET_APP\"\n\
rm -f \"$0\"\n"
    );

    fs::write(&sh_path, script).map_err(|e| localized_format!("写入更新脚本失败: {e}", "Could not write update script: {e}"))?;
    Command::new("bash")
        .arg(&sh_path)
        .spawn()
        .map_err(|e| localized_format!("启动更新脚本失败: {e}", "Could not launch update script: {e}"))?;
    Ok(())
}

#[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
pub fn launch_silent_installer(installer: &Path, _current_exe: &Path) -> Result<(), String> {
    if let Ok(appimage) = std::env::var("APPIMAGE") {
        let inst_str = installer.to_string_lossy().to_string();
        if inst_str.ends_with(".AppImage") {
            let inst_q = format!("'{}'", inst_str.replace('\'', "'\\''"));
            let app_q = format!("'{}'", appimage.replace('\'', "'\\''"));
            let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");
            let script = format!(
                "#!/usr/bin/env sh\n\
set -u\n\
sleep 2\n\
chmod +x {inst_q} && mv -f {inst_q} {app_q} && {app_q} &\n\
rm -f \"$0\"\n"
            );
            fs::write(&sh_path, script).map_err(|e| localized_format!("写入更新脚本失败: {e}", "Could not write update script: {e}"))?;
            Command::new("sh")
                .arg(&sh_path)
                .spawn()
                .map_err(|e| localized_format!("启动更新脚本失败: {e}", "Could not launch update script: {e}"))?;
            return Ok(());
        }
    }
    Command::new("xdg-open")
        .arg(installer)
        .spawn()
        .map_err(|e| localized_format!("打开安装包失败: {e}", "Could not open installer: {e}"))?;
    Ok(())
}
