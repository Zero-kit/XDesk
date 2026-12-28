use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Command;
#[cfg(target_os = "windows")]
use super::CREATE_NO_WINDOW;
#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

fn store_script(installer: &Path, suffix: &str, contents: &str) -> Result<PathBuf, String> {
    let directory = installer.parent().ok_or_else(|| "Missing installer directory".to_string())?;
    let mut script = tempfile::Builder::new().prefix("apply-").suffix(suffix).tempfile_in(directory)
        .map_err(|e| localized_format!("创建更新脚本失败: {e}", "Could not create update script: {e}"))?;
    script.write_all(contents.as_bytes())
        .map_err(|e| localized_format!("写入更新脚本失败: {e}", "Could not write update script: {e}"))?;
    let (_, path) = script.keep()
        .map_err(|e| localized_format!("保留更新脚本失败: {e}", "Could not retain update script: {e}"))?;
    Ok(path)
}

#[cfg(target_os = "windows")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    use std::process::Stdio;

    let install_dir = current_exe.parent().unwrap_or_else(|| Path::new(""));
    let is_msi = installer.extension().is_some_and(|ext| ext.eq_ignore_ascii_case("msi"));

    let install_line = if is_msi {
        r#"powershell -NoProfile -NonInteractive -Command "try { $quote = [char]34; $argsLine = '/i ' + $quote + $env:XDESK_UPDATE_INSTALLER + $quote + ' /qn /norestart'; $p = Start-Process -FilePath ((Get-Item ($env:SystemRoot + '\System32\msiexec.exe')).FullName) -ArgumentList $argsLine -Verb RunAs -Wait -PassThru -ErrorAction Stop; exit $p.ExitCode } catch { Write-Error $_; exit 1 }" >> "%XDESK_UPDATE_LOG%" 2>&1"#
    } else {
        r#"start /wait "" "%XDESK_UPDATE_INSTALLER%" /S /UPDATE"#
    };

    let log_path = installer.with_file_name("xdesk-update.log");
    let script = format!(
        "@echo off\r\n\
setlocal DisableDelayedExpansion\r\n\
chcp 65001 >nul\r\n\
echo [%date% %time%] update started >> \"%XDESK_UPDATE_LOG%\"\r\n\
ping -n 3 127.0.0.1 >nul\r\n\
powershell -NoProfile -NonInteractive -Command \"& ([scriptblock]::Create($env:XDESK_UPDATE_PREPARE))\" >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
set \"PREP_RC=%ERRORLEVEL%\"\r\n\
echo [%date% %time%] preparation exit code=%PREP_RC% >> \"%XDESK_UPDATE_LOG%\"\r\n\
if not \"%PREP_RC%\"==\"0\" if not \"%PREP_RC%\"==\"10\" goto relaunch\r\n\
ping -n 2 127.0.0.1 >nul\r\n\
{install_line}\r\n\
set \"INSTALL_RC=%ERRORLEVEL%\"\r\n\
echo [%date% %time%] installer exit code=%INSTALL_RC% >> \"%XDESK_UPDATE_LOG%\"\r\n\
if \"%INSTALL_RC%\"==\"0\" (\r\n\
  del /f /q \"%XDESK_UPDATE_INSTALLER%\" >nul 2>&1\r\n\
)\r\n\
if not \"%PREP_RC%\"==\"10\" goto relaunch\r\n\
powershell -NoProfile -NonInteractive -Command \"& ([scriptblock]::Create($env:XDESK_UPDATE_PREPARE)) -Restore\" >> \"%XDESK_UPDATE_LOG%\" 2>&1\r\n\
echo [%date% %time%] service restore exit code=%ERRORLEVEL% >> \"%XDESK_UPDATE_LOG%\"\r\n\
:relaunch\r\n\
start \"\" \"%XDESK_UPDATE_EXE%\"\r\n\
del /f /q \"%~f0\" >nul 2>&1\r\n"
    );
    let bat_path = store_script(installer, ".cmd", &script)?;

    Command::new("cmd")
        .args(["/D", "/V:OFF", "/S", "/C"])
        .raw_arg(r#"""%XDESK_UPDATE_SCRIPT%"""#)
        .env("XDESK_UPDATE_SCRIPT", &bat_path)
        .env("XDESK_UPDATE_LOG", &log_path)
        .env("XDESK_UPDATE_INSTALLER", installer)
        .env("XDESK_UPDATE_EXE", current_exe)
        .env("XDESK_INSTDIR", install_dir)
        .env("XDESK_UPDATE_PREPARE", include_str!("../prepare_windows_update.ps1"))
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
    let bundles = current_exe.ancestors().filter(|path| path.extension().is_some_and(|extension| extension == "app"));
    bundles.clone().find(|path| path.file_name().is_some_and(|name| name.eq_ignore_ascii_case("XDesk.app")))
        .or_else(|| bundles.last())
        .map(Path::to_path_buf)
        .unwrap_or_else(|| PathBuf::from("/Applications/XDesk.app"))
}

#[cfg(target_os = "macos")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    let target_app = resolve_macos_app_bundle(current_exe);
    let dmg_q = sh_quote(&installer.to_string_lossy());
    let app_q = sh_quote(&target_app.to_string_lossy());
    let pid = std::process::id();

    let script = format!(
        "#!/usr/bin/env bash\n\
set -u\n\
for _ in $(seq 1 20); do\n\
  kill -0 {pid} 2>/dev/null || break\n\
  sleep 0.25\n\
done\n\
if kill -0 {pid} 2>/dev/null; then exit 1; fi\n\
DMG={dmg_q}\n\
TARGET_APP={app_q}\n\
STAGE=$(mktemp -d \"${{TARGET_APP%/*}}/.xdesk-update.XXXXXX\") || exit 1\n\
NEW_APP=\"$STAGE/XDesk.app\"\n\
BAK_APP=\"$STAGE/previous.app\"\n\
MNT=$(mktemp -d /tmp/xdesk-mnt.XXXXXX) || exit 1\n\
if hdiutil attach -nobrowse -quiet -mountpoint \"$MNT\" \"$DMG\"; then\n\
  SRC_APP=$(find \"$MNT\" -maxdepth 2 -type d -name 'XDesk.app' -print -quit)\n\
  if [ -n \"$SRC_APP\" ]; then\n\
    if ditto \"$SRC_APP\" \"$NEW_APP\"; then\n\
      xattr -dr com.apple.quarantine \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      if [ ! -d \"$NEW_APP/Contents/Helpers/XDeskHost.app\" ] && security find-identity -v -p codesigning 2>/dev/null | grep -q \"XDesk Local Sign\"; then\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-host\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP/Contents/Resources/xdesk-viewer\" >/dev/null 2>&1 || true\n\
        codesign --force --sign \"XDesk Local Sign\" \"$NEW_APP\" >/dev/null 2>&1 || true\n\
      fi\n\
      if [ -e \"$TARGET_APP\" ] && ! mv \"$TARGET_APP\" \"$BAK_APP\"; then\n\
        rm -rf \"$NEW_APP\"\n\
      elif mv \"$NEW_APP\" \"$TARGET_APP\"; then\n\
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
rmdir \"$STAGE\" 2>/dev/null || true\n\
rm -f \"$DMG\"\n\
open \"$TARGET_APP\"\n\
rm -f \"$0\"\n\
rmdir \"$(dirname \"$DMG\")\" 2>/dev/null || true\n"
    );

    let sh_path = store_script(installer, ".sh", &script)?;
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
            let script = r#"#!/usr/bin/env sh
set -eu
installer=$1
app=$2
pid=$3
staged=$(mktemp -- "$(dirname -- "$app")/.xdesk-appimage.XXXXXX")
trap 'rm -f -- "$staged"' EXIT
cp -- "$installer" "$staged"
chmod +x -- "$staged"
for attempt in $(seq 1 80); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.25
done
if kill -0 "$pid" 2>/dev/null; then exit 1; fi
mv -fT -- "$staged" "$app"
rm -f -- "$installer" "$0"
rmdir -- "$(dirname -- "$installer")" 2>/dev/null || true
exec "$app"
"#;
            let sh_path = store_script(installer, ".sh", script)?;
            Command::new("sh")
                .arg(&sh_path)
                .arg(installer)
                .arg(appimage)
                .arg(std::process::id().to_string())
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

#[cfg(all(test, target_os = "macos"))]
#[test]
fn nested_helper_updates_the_containing_xdesk_bundle() {
    let exe = Path::new("/Applications/XDesk.app/Contents/Helpers/Helper.app/Contents/MacOS/Helper");
    assert_eq!(resolve_macos_app_bundle(exe), Path::new("/Applications/XDesk.app"));
}
