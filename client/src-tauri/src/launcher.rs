#[cfg(target_os = "macos")]
mod mac_icon;

use serde_json::{json, Value};
#[cfg(not(windows))]
use std::path::Path;
use std::{fs, path::PathBuf, process::Command};

fn main_window(window: &tauri::WebviewWindow) -> Result<(), String> {
    if window.label() == "main" {
        Ok(())
    } else {
        Err(crate::i18n::text("请从本机设置打开", "Open this from Host settings").into())
    }
}

#[cfg(windows)]
fn powershell(script: &str) -> Command {
    use std::os::windows::process::CommandExt;
    let mut cmd = Command::new("powershell.exe");
    cmd.creation_flags(0x08000000).args(["-STA","-NoProfile","-NonInteractive","-Command"])
        .arg(format!("[Console]::OutputEncoding=[Text.UTF8Encoding]::new(); $ErrorActionPreference='Stop'; {script}"));
    cmd
}

#[tauri::command]
pub async fn choose_launcher(window: tauri::WebviewWindow) -> Result<Option<Value>, String> {
    main_window(&window)?;
    #[cfg(windows)]
    return tauri::async_runtime::spawn_blocking(pick_application)
        .await
        .map_err(|e| e.to_string())?;

    #[cfg(not(windows))]
    {
        use tauri_plugin_dialog::DialogExt;
        let picker = window
            .dialog()
            .file()
            .set_parent(&window)
            .set_title(crate::i18n::text("选择应用", "Choose app"));
        #[cfg(target_os = "macos")]
        let picker = picker.set_directory("/Applications");
        tauri::async_runtime::spawn_blocking(move || {
            let Some(path) = picker.blocking_pick_file() else {
                return Ok(None);
            };
            let path = path.into_path().map_err(|e| e.to_string())?;
            let target = path
                .to_str()
                .ok_or_else(|| crate::i18n::text("应用路径无效", "Invalid app path").to_string())?;
            Ok(Some(application_info(target)))
        })
        .await
        .map_err(|e| e.to_string())?
    }
}

#[cfg(windows)]
fn pick_application() -> Result<Option<Value>, String> {
    // The Windows launcher must receive an unresolved .lnk so it can reject
    // shortcut arguments and non-local targets before resolving the executable.
    let output = powershell(
        r#"
        Add-Type -AssemblyName System.Windows.Forms
        Add-Type -AssemblyName System.Drawing
        $dlg=New-Object System.Windows.Forms.OpenFileDialog
        $dlg.Filter='Applications|*.exe;*.lnk'
        $dlg.DereferenceLinks=$false
        if($dlg.ShowDialog() -ne 'OK'){exit 0}
        $path=$dlg.FileName
        $name=[IO.Path]::GetFileNameWithoutExtension($path)
        if($path.EndsWith('.lnk',[StringComparison]::OrdinalIgnoreCase)){
            $link=(New-Object -ComObject WScript.Shell).CreateShortcut($path)
            if($link.Arguments){throw 'Shortcut arguments unsupported'}
            $path=$link.TargetPath
        }
        if($path -notmatch '^[A-Za-z]:[\\/].+\.exe$'){throw 'Select a local executable'}
        $icon=''
        try {
            $bmp=[Drawing.Icon]::ExtractAssociatedIcon($path).ToBitmap()
            $ms=New-Object IO.MemoryStream
            $bmp.Save($ms,[Drawing.Imaging.ImageFormat]::Png)
            $icon=[Convert]::ToBase64String($ms.ToArray())
        } catch {}
        @{name=$name;target=$path;icon=$icon}|ConvertTo-Json -Compress
        "#,
    )
    .output()
    .map_err(|e| e.to_string())?;
    if !output.status.success() {
        return Err(crate::i18n::text(
            "请选择本地 EXE 或无参数快捷方式",
            "Choose a local EXE or a shortcut without arguments",
        )
        .into());
    }
    if output.stdout.is_empty() {
        return Ok(None);
    }
    serde_json::from_slice(&output.stdout)
        .map(Some)
        .map_err(|e| e.to_string())
}

#[cfg(not(windows))]
fn application_info(target: &str) -> Value {
    let name = Path::new(target)
        .file_stem()
        .and_then(|v| v.to_str())
        .unwrap_or("");
    #[cfg(target_os = "macos")]
    let icon = mac_icon::png(target).unwrap_or_default();
    #[cfg(not(target_os = "macos"))]
    let icon = {
        use base64::{engine::general_purpose::STANDARD, Engine};
        use std::io::Read;
        let mut data = String::new();
        if !name.is_empty() && !name.contains('/') {
            for dir in [
                "/usr/share/icons/hicolor/48x48/apps",
                "/usr/share/icons/hicolor/32x32/apps",
                "/usr/share/pixmaps",
            ] {
                let png = Path::new(dir).join(format!("{name}.png"));
                const MAX_ICON_BYTES: u64 = 48_000;
                if fs::metadata(&png).is_ok_and(|m| m.is_file() && m.len() <= MAX_ICON_BYTES) {
                    let mut bytes = Vec::new();
                    if fs::File::open(&png)
                        .and_then(|f| f.take(MAX_ICON_BYTES + 1).read_to_end(&mut bytes))
                        .is_ok_and(|size| size as u64 <= MAX_ICON_BYTES)
                    {
                        data = STANDARD.encode(bytes);
                        break;
                    }
                }
            }
        }
        data
    };
    json!({"target":target,"name":name,"icon":icon})
}

fn parse_steam_vdf(text: &str) -> Option<keyvalues_parser::PartialVdf<'_>> {
    let text = text.trim_start_matches('\u{feff}');
    keyvalues_parser::parse(text)
        .or_else(|_| keyvalues_parser::Parser::new().literal_special_chars(true).parse(text))
        .ok()
}

fn steam_field<'a>(object: &'a keyvalues_parser::Obj<'_>, key: &str) -> Option<&'a str> {
    object
        .iter()
        .find(|(name, _)| name.eq_ignore_ascii_case(key))?
        .1
        .iter()
        .find_map(keyvalues_parser::Value::get_str)
}

fn steam_library_paths(text: &str) -> Vec<PathBuf> {
    let Some(doc) = parse_steam_vdf(text).filter(|doc| doc.key.eq_ignore_ascii_case("libraryfolders")) else {
        return Vec::new();
    };
    let Some(folders) = doc.value.get_obj() else {
        return Vec::new();
    };
    let mut libraries: Vec<_> = folders.iter().filter_map(|(key, values)| {
        let index = key.parse::<u32>().ok()?;
        let path = values.iter().find_map(|value| {
            value.get_str().or_else(|| steam_field(value.get_obj()?, "path"))
        })?;
        let path = PathBuf::from(path);
        path.is_absolute().then_some((index, path))
    }).collect();
    libraries.sort_by_key(|(index, _)| *index);
    libraries.into_iter().map(|(_, path)| path).collect()
}

fn games(roots: Vec<PathBuf>) -> Vec<Value> {
    let mut dirs = roots.clone();
    for root in roots {
        if let Ok(data) = fs::read_to_string(root.join("steamapps/libraryfolders.vdf")) {
            dirs.extend(steam_library_paths(&data));
        }
    }
    // libraryfolders.vdf usually includes the primary root too. Linux
    // installations may also expose the same library via several symlinks.
    let mut visited = std::collections::HashSet::new();
    let mut app_ids = std::collections::HashSet::new();
    let mut found = std::collections::BTreeMap::new();
    for root in dirs {
        let dir = root.join("steamapps");
        if !visited.insert(fs::canonicalize(&dir).unwrap_or_else(|_| dir.clone())) {
            continue;
        }
        for entry in fs::read_dir(dir)
            .into_iter()
            .flatten()
            .flatten()
        {
            let path = entry.path();
            let Some(id) = path
                .file_name()
                .and_then(|n| n.to_str())
                .and_then(|n| n.strip_prefix("appmanifest_"))
                .and_then(|n| n.strip_suffix(".acf"))
            else {
                continue;
            };
            if id.parse::<u32>().unwrap_or_default() == 0 || app_ids.contains(id) {
                continue;
            }
            if let Ok(data) = fs::read_to_string(&path) {
                if let Some(doc) = parse_steam_vdf(&data).filter(|doc| doc.key.eq_ignore_ascii_case("AppState")) {
                    let Some(name) = doc.value.get_obj().and_then(|object| steam_field(object, "name")) else {
                        continue;
                    };
                    app_ids.insert(id.to_owned());
                    found.insert(
                        (name.to_owned(), id.to_owned()),
                        json!({"name":name,"target":id,"kind":"steam"}),
                    );
                }
            }
        }
    }
    found.into_values().collect()
}

#[tauri::command]
pub async fn steam_games(window: tauri::WebviewWindow) -> Result<Vec<Value>, String> {
    main_window(&window)?;
    tauri::async_runtime::spawn_blocking(scan_steam)
        .await.map_err(|e| e.to_string())?
}

fn scan_steam() -> Result<Vec<Value>, String> {
    #[cfg(windows)]
    let roots = {
        let path = windows_registry::CURRENT_USER
            .open(r"Software\Valve\Steam")
            .and_then(|key| key.get_string("SteamPath"))
            .map_err(|_| {
                crate::i18n::text("未找到 Steam 安装目录", "Steam installation not found")
                    .to_string()
            })?;
        vec![PathBuf::from(path.trim())]
    };
    #[cfg(not(windows))]
    let roots = {
        let home = PathBuf::from(std::env::var_os("HOME").ok_or(crate::i18n::text("未找到用户目录", "Home directory not found"))?);
        [
            "Library/Application Support/Steam",
            ".local/share/Steam",
            ".steam/steam",
            ".var/app/com.valvesoftware.Steam/data/Steam",
        ]
        .iter()
        .map(|dir| home.join(dir))
        .collect()
    };
    Ok(games(roots))
}

#[tauri::command]
pub async fn test_launcher(window: tauri::WebviewWindow, index: usize) -> Result<(), String> {
    main_window(&window)?;
    let cfg = crate::config::load_host_config();
    let item = cfg.launchers.get(index).ok_or(crate::i18n::text("请先保存配置", "Save settings first"))?;
    let bin =
        crate::system_ops::resolve_sidecar_binary(window.app_handle(), "xdesk-host").ok_or(crate::i18n::text("未找到 Host", "Host not found"))?;
    let launchers = json!([item]).to_string();
    let status = tauri::async_runtime::spawn_blocking(move || {
        let mut command = Command::new(bin);
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x08000000);
        }
        command.arg("-test-launcher").env("XDESK_LAUNCHERS", launchers).status()
    }).await.map_err(|e| e.to_string())?.map_err(|e| e.to_string())?;
    if status.success() {
        Ok(())
    } else {
        Err(crate::i18n::text("启动失败，请检查路径或登录状态", "Launch failed. Check the path and sign-in status").into())
    }
}
use tauri::Manager;

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn scan_secondary_library_and_filter_bad_ids() {
        let root = std::env::temp_dir().join(format!("xdesk-steam-{}", std::process::id()));
        let other = root.join("Game Library");
        fs::create_dir_all(root.join("steamapps")).unwrap();
        fs::create_dir_all(other.join("steamapps")).unwrap();
        fs::write(
            root.join("steamapps/libraryfolders.vdf"),
            format!(r#""libraryfolders" {{ "0" {{ "path" "{}" }} }}"#, other.display()),
        )
        .unwrap();
        for id in ["570", "invalid"] {
            fs::write(
                other.join(format!("steamapps/appmanifest_{id}.acf")),
                r#""AppState" { "name" "My Game" "UserConfig" { "name" "Not an app name" } }"#,
            )
            .unwrap();
        }
        // A second installation of the same ID may have a localized name.
        // The launcher uses the App ID as its identity and must list it once.
        fs::write(
            root.join("steamapps/appmanifest_570.acf"),
            r#""AppState" { "name" "Primary Game" }"#,
        )
        .unwrap();
        assert_eq!(
            games(vec![root.clone(), root.clone()]),
            vec![json!({"name":"Primary Game","target":"570","kind":"steam"})]
        );
        fs::remove_file(root.join("steamapps/appmanifest_570.acf")).unwrap();
        assert_eq!(
            games(vec![root.clone()]),
            vec![json!({"name":"My Game","target":"570","kind":"steam"})]
        );
        fs::write(
            root.join("steamapps/libraryfolders.vdf"),
            format!(r#""LibraryFolders" {{ "1" "{}" }}"#, other.display()),
        )
        .unwrap();
        fs::write(
            other.join("steamapps/appmanifest_570.acf"),
            r#""AppState" { "name" "My \"Quoted\" Game" }"#,
        )
        .unwrap();
        assert_eq!(
            games(vec![root.clone()]),
            vec![json!({"name":"My \"Quoted\" Game","target":"570","kind":"steam"})]
        );
        fs::remove_dir_all(root).unwrap();
    }
}
