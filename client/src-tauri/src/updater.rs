use serde::Serialize;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x08000000;

#[derive(Serialize)]
pub struct ReleaseAssetInfo {
    pub name: String,
    pub download_url: String,
    pub updated_at: String,
}

#[derive(Serialize)]
pub struct LatestReleaseInfo {
    pub tag_name: String,
    pub release_url: String,
    pub assets: Vec<ReleaseAssetInfo>,
}

fn new_curl_command() -> Command {
    #[cfg(target_os = "windows")]
    {
        let mut c = Command::new("curl.exe");
        c.creation_flags(CREATE_NO_WINDOW);
        c
    }
    #[cfg(not(target_os = "windows"))]
    {
        Command::new("curl")
    }
}

pub fn check_latest_release() -> Result<LatestReleaseInfo, String> {
    let null_dev = if cfg!(target_os = "windows") {
        "NUL"
    } else {
        "/dev/null"
    };
    let head_out = new_curl_command()
        .args([
            "-fsSLI",
            "--connect-timeout",
            "10",
            "--max-time",
            "15",
            "-o",
            null_dev,
            "-w",
            "%{url_effective}",
            "https://github.com/Zero-kit/XDesk/releases/latest",
        ])
        .output()
        .map_err(|e| format!("检查更新启动 curl 失败: {e}"))?;

    if !head_out.status.success() {
        return Err(format!("获取最新版本失败 (exit {:?})", head_out.status.code()));
    }

    let final_url = String::from_utf8_lossy(&head_out.stdout).trim().to_string();
    let tag_part = final_url
        .split("/releases/tag/")
        .nth(1)
        .ok_or_else(|| "仓库尚无正式 Release".to_string())?;
    let tag_name = tag_part
        .split(['?', '#', '/'])
        .next()
        .unwrap_or("")
        .trim()
        .to_string();
    if tag_name.is_empty() {
        return Err("无法解析最新版本号".to_string());
    }

    let assets_url = format!(
        "https://github.com/Zero-kit/XDesk/releases/expanded_assets/{tag_name}"
    );
    let html_out = new_curl_command()
        .args([
            "-fsSL",
            "--connect-timeout",
            "10",
            "--max-time",
            "15",
            &assets_url,
        ])
        .output()
        .map_err(|e| format!("获取安装包列表失败: {e}"))?;

    if !html_out.status.success() {
        return Err(format!(
            "读取安装包列表失败 (exit {:?})",
            html_out.status.code()
        ));
    }

    let html = String::from_utf8_lossy(&html_out.stdout);
    let prefix = "/Zero-kit/XDesk/releases/download/";
    let mut assets = Vec::new();
    let mut cursor = 0;

    while let Some(rel_idx) = html[cursor..].find(prefix) {
        let abs_start = cursor + rel_idx;
        let after_start = &html[abs_start..];
        let end_quote = match after_start.find('"') {
            Some(q) => q,
            None => break,
        };
        let href = &after_start[..end_quote];
        let filename = href.rsplit('/').next().unwrap_or("").trim().to_string();

        let next_href_rel = after_start[end_quote..]
            .find(prefix)
            .map(|n| end_quote + n)
            .unwrap_or(after_start.len().min(end_quote + 1500));
        let window = &after_start[end_quote..next_href_rel];
        let updated_at = window
            .find("datetime=\"")
            .and_then(|dt_idx| {
                let rest = &window[dt_idx + "datetime=\"".len()..];
                rest.find('"').map(|q| rest[..q].to_string())
            })
            .unwrap_or_default();

        if !filename.is_empty() {
            assets.push(ReleaseAssetInfo {
                name: filename,
                download_url: format!("https://github.com{href}"),
                updated_at,
            });
        }
        cursor = abs_start + end_quote;
    }

    Ok(LatestReleaseInfo {
        tag_name,
        release_url: final_url,
        assets,
    })
}

fn installer_filename(url: &str) -> String {
    let base = url.split('?').next().unwrap_or(url);
    let name = base.rsplit('/').next().unwrap_or("");
    let sanitized: String = name
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '.' || *c == '-' || *c == '_')
        .collect();
    if sanitized.is_empty() {
        #[cfg(target_os = "windows")]
        return "xdesk-update-setup.exe".to_string();
        #[cfg(target_os = "macos")]
        return "xdesk-update.dmg".to_string();
        #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
        return "xdesk-update.bin".to_string();
    }
    format!("xdesk-update-{sanitized}")
}

pub fn download_update(url: &str) -> Result<PathBuf, String> {
    let clean = url.trim();
    if !clean.starts_with("https://") && !clean.starts_with("http://") {
        return Err("不支持的更新地址".to_string());
    }

    let dest = std::env::temp_dir().join(installer_filename(clean));
    let _ = fs::remove_file(&dest);

    let mut cmd = new_curl_command();

    let status = cmd
        .args([
            "-fsSL",
            "--connect-timeout",
            "15",
            "--max-time",
            "240",
            "-o",
        ])
        .arg(&dest)
        .arg(clean)
        .status()
        .map_err(|e| format!("下载启动失败: {e}"))?;

    if !status.success() {
        let _ = fs::remove_file(&dest);
        return Err(format!("下载失败 (exit {:?})", status.code()));
    }

    let meta = fs::metadata(&dest).map_err(|e| format!("读取安装包失败: {e}"))?;
    if meta.len() < 100 * 1024 {
        let _ = fs::remove_file(&dest);
        return Err("下载的安装包大小异常，已取消安装".to_string());
    }

    Ok(dest)
}

#[cfg(target_os = "windows")]
pub fn launch_silent_installer(installer: &Path, current_exe: &Path) -> Result<(), String> {
    let inst_str = installer.to_string_lossy();
    let exe_str = current_exe.to_string_lossy();
    let is_msi = inst_str.to_ascii_lowercase().ends_with(".msi");

    let install_line = if is_msi {
        format!("msiexec /i \"{inst_str}\" /qn /norestart")
    } else {
        format!("\"{inst_str}\" /S")
    };

    let bat_path = std::env::temp_dir().join("xdesk-apply-update.cmd");
    let script = format!(
        "@echo off\r\nping -n 3 127.0.0.1 >nul\r\n{install_line}\r\nstart \"\" \"{exe_str}\"\r\ndel /f /q \"{inst_str}\" >nul 2>&1\r\ndel /f /q \"%~f0\" >nul 2>&1\r\n"
    );
    fs::write(&bat_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;

    Command::new("cmd")
        .args(["/C", &bat_path.to_string_lossy()])
        .creation_flags(CREATE_NO_WINDOW)
        .spawn()
        .map_err(|e| format!("启动静默安装失败: {e}"))?;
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
    let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");

    let script = format!(
        "#!/usr/bin/env bash\n\
set -u\n\
sleep 2\n\
DMG={dmg_q}\n\
TARGET_APP={app_q}\n\
MNT=$(mktemp -d /tmp/xdesk-mnt.XXXXXX)\n\
if hdiutil attach -nobrowse -quiet -mountpoint \"$MNT\" \"$DMG\"; then\n\
  SRC_APP=$(find \"$MNT\" -maxdepth 2 -name '*.app' -print -quit)\n\
  if [ -n \"$SRC_APP\" ]; then\n\
    rm -rf \"$TARGET_APP\"\n\
    ditto \"$SRC_APP\" \"$TARGET_APP\"\n\
  fi\n\
  hdiutil detach \"$MNT\" -quiet || hdiutil detach \"$MNT\" -force -quiet || true\n\
fi\n\
rmdir \"$MNT\" 2>/dev/null || true\n\
rm -f \"$DMG\"\n\
open \"$TARGET_APP\"\n\
rm -f \"$0\"\n"
    );

    fs::write(&sh_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;
    Command::new("sh")
        .arg(&sh_path)
        .spawn()
        .map_err(|e| format!("启动更新脚本失败: {e}"))?;
    Ok(())
}

#[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
pub fn launch_silent_installer(installer: &Path, _current_exe: &Path) -> Result<(), String> {
    if let Ok(appimage) = std::env::var("APPIMAGE") {
        let inst_str = installer.to_string_lossy().to_string();
        if inst_str.ends_with(".AppImage") {
            let sh_path = std::env::temp_dir().join("xdesk-apply-update.sh");
            let script = format!(
                "#!/usr/bin/env sh\nsleep 2\nchmod +x '{}'\nmv -f '{}' '{}'\n'{}' &\nrm -f \"$0\"\n",
                inst_str.replace('\'', "'\\''"),
                inst_str.replace('\'', "'\\''"),
                appimage.replace('\'', "'\\''"),
                appimage.replace('\'', "'\\''")
            );
            fs::write(&sh_path, script).map_err(|e| format!("写入更新脚本失败: {e}"))?;
            Command::new("sh")
                .arg(&sh_path)
                .spawn()
                .map_err(|e| format!("启动更新脚本失败: {e}"))?;
            return Ok(());
        }
    }
    Command::new("xdg-open")
        .arg(installer)
        .spawn()
        .map_err(|e| format!("打开安装包失败: {e}"))?;
    Ok(())
}
