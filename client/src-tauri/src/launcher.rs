#[cfg(not(windows))]
use std::path::Path;
use serde_json::{json, Value};
use std::{
    fs,
    path::PathBuf,
    process::Command,
};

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
    // The native picker may remain open indefinitely.
    tauri::async_runtime::spawn_blocking(pick_application)
        .await.map_err(|e| e.to_string())?
}

fn pick_application() -> Result<Option<Value>, String> {
    #[cfg(windows)]
    {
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
            return Err(crate::i18n::text("请选择本地 EXE 或无参数快捷方式", "Choose a local EXE or a shortcut without arguments").into());
        }
        if output.stdout.is_empty() {
            return Ok(None);
        }
        return serde_json::from_slice(&output.stdout)
            .map(Some)
            .map_err(|e| e.to_string());
    }
    #[cfg(not(windows))]
    {
        #[cfg(target_os="macos")]
        let out=Command::new("/usr/bin/osascript").args(["-e",&format!(r#"POSIX path of (choose file with prompt "{}" default location (POSIX file "/Applications"))"#, crate::i18n::text("选择应用", "Choose app"))]).output();
        #[cfg(not(target_os = "macos"))]
        let out = Command::new("zenity")
            .arg("--file-selection")
            .output()
            .or_else(|_| Command::new("kdialog").arg("--getopenfilename").output());
        let out = out.map_err(|_| crate::i18n::text("无法打开文件选择器，请输入应用路径", "Could not open file picker. Enter the app path"))?;
        if !out.status.success() {
            return Ok(None);
        }
        let text = String::from_utf8_lossy(&out.stdout);
        let target = text.trim_end().trim_end_matches('/');
        let name = Path::new(target)
            .file_stem()
            .and_then(|v| v.to_str())
            .unwrap_or("");
        #[cfg(target_os="macos")]
        let icon=Command::new("/usr/bin/osascript").args(["-l","JavaScript","-e",r#"
        ObjC.import('AppKit')
function run(argv) {
  const image=$.NSWorkspace.sharedWorkspace.iconForFile(argv[0])
  const scaled=$.NSImage.alloc.initWithSize($.NSMakeSize(32,32))
  scaled.lockFocus
  image.drawInRect($.NSMakeRect(0,0,32,32))
  scaled.unlockFocus
  const rep=$.NSBitmapImageRep.imageRepWithData(scaled.TIFFRepresentation)
  return ObjC.unwrap(rep.representationUsingTypeProperties($.NSBitmapImageFileTypePNG,$.NSDictionary.dictionary).base64EncodedStringWithOptions(0))
}
"#,target]).output().ok().filter(|o|o.status.success() && o.stdout.len()<=65536).map(|o|String::from_utf8_lossy(&o.stdout).trim().to_owned()).unwrap_or_default();
        #[cfg(not(target_os = "macos"))]
        let icon = {
            let mut data = String::new();
            if !name.is_empty() && !name.contains('/') {
                for dir in [
                    "/usr/share/icons/hicolor/48x48/apps",
                    "/usr/share/icons/hicolor/32x32/apps",
                    "/usr/share/pixmaps",
                ] {
                    let png = Path::new(dir).join(format!("{name}.png"));
                    if fs::metadata(&png).is_ok_and(|m| m.is_file() && m.len() <= 48000) {
                        if let Ok(out) = Command::new("base64").arg(&png).output() {
                            data = String::from_utf8_lossy(&out.stdout).lines().collect();
                            break;
                        }
                    }
                }
            }
            data
        };
        Ok(Some(json!({"target":target,"name":name,"icon":icon})))
    }
}

fn values<'a>(text: &'a str, key: &'a str) -> impl Iterator<Item = &'a str> {
    text.lines().filter_map(move |line| {
        let mut fields = line.split('"');
        fields.next()?;
        if !fields.next()?.eq_ignore_ascii_case(key) {
            return None;
        }
        fields.next()?;
        fields.next()
    })
}

fn games(roots: Vec<PathBuf>) -> Vec<Value> {
    let mut dirs = roots.clone();
    for root in roots {
        if let Ok(data) = fs::read_to_string(root.join("steamapps/libraryfolders.vdf")) {
            dirs.extend(values(&data, "path").map(|s| PathBuf::from(s.replace("\\\\", "\\"))));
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
                if let Some(name) = values(&data, "name").next() {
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
        let out = powershell("(Get-ItemProperty HKCU:\\Software\\Valve\\Steam).SteamPath")
            .output()
            .map_err(|e| e.to_string())?;
        if !out.status.success() {
            return Err(crate::i18n::text("未找到 Steam 安装目录", "Steam installation not found").into());
        }
        vec![PathBuf::from(String::from_utf8_lossy(&out.stdout).trim())]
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
            format!(r#""path" "{}""#, other.display()),
        )
        .unwrap();
        for id in ["570", "invalid"] {
            fs::write(
                other.join(format!("steamapps/appmanifest_{id}.acf")),
                r#""name" "My Game""#,
            )
            .unwrap();
        }
        // A second installation of the same ID may have a localized name.
        // The launcher uses the App ID as its identity and must list it once.
        fs::write(
            root.join("steamapps/appmanifest_570.acf"),
            r#""name" "Primary Game""#,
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
        fs::remove_dir_all(root).unwrap();
    }
}
