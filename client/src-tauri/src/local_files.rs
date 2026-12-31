// Only navigation accepts an absolute path. Reads, writes and mutations use a
// window-bound grant ID and checked components relative to that directory.
use crate::product::LOCAL_FILE_BLOCK_BYTES as BLOCK;
use base64::{engine::general_purpose::STANDARD, Engine};
use serde::{Deserialize, Serialize};
#[cfg(not(windows))]
use std::process::Command;
use std::{
    collections::HashMap,
    fs::{self, File},
    io::{Read, Seek, SeekFrom, Write},
    path::{Component, Path, PathBuf},
    sync::{
        atomic::{AtomicU64, Ordering},
        Mutex,
    },
};
use tauri::{Manager, WebviewWindow};
use tempfile::NamedTempFile;

type Result<T> = std::result::Result<T, String>;

struct Grant {
    id: u64,
    root: PathBuf,
    pending: HashMap<String, (NamedTempFile, PathBuf)>,
}
#[derive(Default)]
struct WindowGrants {
    browsing: Option<Grant>,
    transfers: HashMap<u64, Grant>,
}

#[derive(Default)]
pub struct LocalFiles(Mutex<HashMap<String, WindowGrants>>);

static NEXT_GRANT: AtomicU64 = AtomicU64::new(1);

impl LocalFiles {
    fn switch_folder(&self, label: &str, next: Option<Grant>) -> Result<()> {
        let mut windows = self.0.lock().map_err(|e| e.to_string())?;
        let grants = windows.entry(label.into()).or_default();
        if grants
            .browsing
            .as_ref()
            .is_some_and(|g| !g.pending.is_empty())
        {
            return Err(denied());
        }
        grants.browsing = next;
        Ok(())
    }

    pub fn revoke(&self, label: &str) {
        if let Ok(mut windows) = self.0.lock() {
            windows.remove(label);
        }
    }

    fn pin(&self, label: &str, id: u64, parts: &[String]) -> Result<u64> {
        let mut windows = self.0.lock().map_err(|e| e.to_string())?;
        let grants = windows.get_mut(label).ok_or_else(denied)?;
        let browsing = grants
            .browsing
            .as_ref()
            .filter(|g| g.id == id)
            .ok_or_else(denied)?;
        let root = browsing.resolve(parts)?;
        if !root.is_dir() {
            return Err(denied());
        }
        let id = NEXT_GRANT.fetch_add(1, Ordering::Relaxed);
        grants.transfers.insert(
            id,
            Grant {
                id,
                root,
                pending: HashMap::new(),
            },
        );
        Ok(id)
    }

    fn unpin(&self, label: &str, id: u64) -> Result<()> {
        let mut windows = self.0.lock().map_err(|e| e.to_string())?;
        if let Some(grants) = windows.get_mut(label) {
            grants.transfers.remove(&id);
        }
        Ok(())
    }

    fn access<T>(
        &self,
        label: &str,
        id: u64,
        action: impl FnOnce(&mut Grant) -> Result<T>,
    ) -> Result<T> {
        let mut windows = self.0.lock().map_err(|e| e.to_string())?;
        let grants = windows.get_mut(label).ok_or_else(denied)?;
        let grant = grants
            .browsing
            .as_mut()
            .filter(|g| g.id == id)
            .or_else(|| grants.transfers.get_mut(&id))
            .ok_or_else(denied)?;
        action(grant)
    }
}

fn denied() -> String {
    crate::i18n::text("请重新选择本机文件夹", "Select the local folder again").into()
}

#[cfg(any(windows, test))]
fn reserved_windows_name(name: &str) -> bool {
    let stem = name.split('.').next().unwrap_or_default().trim_end_matches(' ').to_ascii_uppercase();
    matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL" | "CONIN$" | "CONOUT$")
        || stem.strip_prefix("COM").or_else(|| stem.strip_prefix("LPT"))
            .is_some_and(|digit| matches!(digit, "1" | "2" | "3" | "4" | "5" | "6" | "7" | "8" | "9" | "¹" | "²" | "³"))
}

fn child(dir: &Path, name: &str) -> Result<PathBuf> {
    if name.contains(['/', '\\', '\0'])
        || !matches!(
            Path::new(name).components().next(),
            Some(Component::Normal(_))
        )
    {
        return Err(denied());
    }
    #[cfg(windows)]
    if name.contains(':') || name.ends_with(['.', ' ']) || reserved_windows_name(name) {
        return Err(denied());
    }
    Ok(dir.join(name))
}

#[cfg(any(target_os = "macos", target_os = "linux"))]
fn rename_without_replacement(dir: &Path, from: &str, to: &str) -> std::io::Result<()> {
    let dir = File::open(dir)?;
    rustix::fs::renameat_with(&dir, from, &dir, to, rustix::fs::RenameFlags::NOREPLACE)
        .map_err(Into::into)
}

#[cfg(windows)]
fn rename_without_replacement(dir: &Path, from: &str, to: &str) -> std::io::Result<()> {
    use std::os::windows::ffi::OsStrExt;
    use windows::{core::PCWSTR, Win32::Storage::FileSystem::{MoveFileExW, MOVE_FILE_FLAGS}};
    let wide = |name| dir.join(name).as_os_str().encode_wide().chain([0]).collect::<Vec<_>>();
    let source = wide(from);
    let dest = wide(to);
    // No MOVEFILE_REPLACE_EXISTING flag, so the move cannot overwrite an entry.
    unsafe { MoveFileExW(PCWSTR(source.as_ptr()), PCWSTR(dest.as_ptr()), MOVE_FILE_FLAGS(0)) }
        .map_err(|err| std::io::Error::from_raw_os_error(err.code().0 & 0xffff))
}

#[cfg(not(any(windows, target_os = "macos", target_os = "linux")))]
fn rename_without_replacement(_: &Path, _: &str, _: &str) -> std::io::Result<()> {
    Err(std::io::ErrorKind::Unsupported.into())
}

impl Grant {
    fn resolve(&self, parts: &[String]) -> Result<PathBuf> {
        let mut path = self.root.clone();
        for part in parts {
            path = child(&path, part)?;
        }
        let real = path.canonicalize().map_err(|e| e.to_string())?;
        if !real.starts_with(&self.root) {
            return Err(denied());
        }
        Ok(real)
    }

    fn action(
        &self,
        parts: &[String],
        action: &str,
        name: &str,
        new_name: Option<&str>,
    ) -> Result<()> {
        let dir = self.resolve(parts)?;
        let path = child(&dir, name)?;
        if action == "mkdir" {
            return fs::create_dir(path).map_err(|e| e.to_string());
        }
        let info = path.symlink_metadata().map_err(|e| e.to_string())?;
        if (!info.is_file() && !info.is_dir())
            || !path
                .canonicalize()
                .map_err(|e| e.to_string())?
                .starts_with(&self.root)
        {
            return Err(denied());
        }
        match action {
            "delete" if info.is_dir() => fs::remove_dir_all(path),
            "delete" => fs::remove_file(path),
            "rename" => {
                let new_name = new_name.ok_or_else(denied)?;
                child(&dir, new_name)?;
                let result = rename_without_replacement(&dir, name, new_name);
                if result.as_ref().is_err_and(|error| error.kind() == std::io::ErrorKind::AlreadyExists) {
                    return Err(crate::i18n::text("名称已存在", "Name already exists").into());
                }
                result
            }
            "reveal" => {
                #[cfg(target_os = "macos")]
                let result = Command::new("open").arg("-R").arg(path).spawn();
                #[cfg(windows)]
                let result = {
                    use std::os::windows::process::CommandExt;
                    let path = path.to_string_lossy();
                    let path = if let Some(unc) = path.strip_prefix(r"\\?\UNC\") {
                        format!(r"\\{unc}")
                    } else {
                        path.strip_prefix(r"\\?\").unwrap_or(&path).to_string()
                    };
                    std::process::Command::new("explorer.exe")
                        .raw_arg(format!(r#"/select,"{path}""#))
                        .spawn()
                };
                #[cfg(not(any(windows, target_os = "macos")))]
                let result = Command::new("xdg-open").arg(dir).spawn();
                let mut child = result.map_err(|e| e.to_string())?;
                std::thread::spawn(move || {
                    let _ = child.wait();
                });
                Ok(())
            }
            _ => return Err(denied()),
        }
        .map_err(|e| e.to_string())
    }

    fn begin(&mut self, parts: &[String], name: &str) -> Result<String> {
        let dir = self.resolve(parts)?;
        let target = child(&dir, name)?;
        let temp = NamedTempFile::new_in(dir).map_err(|e| e.to_string())?;
        let key = temp
            .path()
            .file_name()
            .unwrap()
            .to_string_lossy()
            .into_owned();
        self.pending.insert(key.clone(), (temp, target));
        Ok(key)
    }

    fn append(&mut self, key: &str, offset: Option<u64>, bytes: &[u8]) -> Result<()> {
        let file = &mut self.pending.get_mut(key).ok_or_else(denied)?.0;
        if let Some(offset) = offset {
            let current = file.stream_position().map_err(|e| e.to_string())?;
            if offset != current {
                // Tauri can retry via postMessage after a failed response.
                return if offset.checked_add(bytes.len() as u64) == Some(current) {
                    Ok(())
                } else {
                    Err(denied())
                };
            }
        }
        file.write_all(bytes).map_err(|e| e.to_string())
    }

    fn finish(&mut self, key: &str, commit: bool) -> Result<()> {
        let (mut temp, target) = self.pending.remove(key).ok_or_else(denied)?;
        if !commit {
            return Ok(());
        }
        temp.flush().map_err(|e| e.to_string())?;
        let stem = target.file_stem().unwrap().to_string_lossy();
        let ext = target
            .extension()
            .map(|s| format!(".{}", s.to_string_lossy()))
            .unwrap_or_default();
        for index in 0..10000 {
            let path = if index == 0 {
                target.clone()
            } else {
                target.with_file_name(format!("{stem} ({index}){ext}"))
            };
            match temp.persist_noclobber(path) {
                Ok(_) => return Ok(()),
                Err(e) if e.error.kind() == std::io::ErrorKind::AlreadyExists => temp = e.file,
                Err(e) => return Err(e.error.to_string()),
            }
        }
        Err(crate::i18n::text("同名文件过多", "Too many files with the same name").into())
    }
}

async fn file_io<T: Send + 'static>(
    window: WebviewWindow,
    operation: impl FnOnce(&WebviewWindow, &LocalFiles) -> Result<T> + Send + 'static,
) -> Result<T> {
    tauri::async_runtime::spawn_blocking(move || {
        let state = window.state::<LocalFiles>();
        operation(&window, &state)
    })
    .await
    .map_err(|error| error.to_string())?
}

#[tauri::command]
pub async fn choose_local_folder(window: WebviewWindow) -> Result<Option<FolderInfo>> {
    let label = window.label();
    if !file_window(label) {
        return Err(denied());
    }
    use tauri_plugin_dialog::DialogExt;
    let dialog = window.dialog().file().set_parent(&window);
    let Some(path) = tauri::async_runtime::spawn_blocking(move || dialog.blocking_pick_folder())
        .await
        .map_err(|e| e.to_string())?
    else {
        return Ok(None);
    };
    let selected = path.into_path().map_err(|e| e.to_string())?;

    file_io(window, move |window, state| {
        grant_folder(state, window.label(), selected).map(Some)
    })
    .await
}

fn file_window(label: &str) -> bool {
    label.starts_with("tool-files-") || label == "main"
}

#[derive(Serialize)]
pub struct FolderInfo {
    id: u64,
    path: String,
    parent: String,
    entries: Vec<Entry>,
}

fn display_path(path: &Path) -> String {
    let display = path.display().to_string();
    #[cfg(windows)]
    let display = if let Some(share) = display.strip_prefix(r"\\?\UNC\") {
        format!(r"\\{share}")
    } else {
        display.strip_prefix(r"\\?\").unwrap_or(&display).to_owned()
    };
    display
}

fn grant_folder(state: &LocalFiles, label: &str, selected: PathBuf) -> Result<FolderInfo> {
    if !file_window(label) || !selected.is_absolute() {
        return Err(denied());
    }
    let root = selected.canonicalize().map_err(|e| e.to_string())?;
    let entries = read_entries(&root)?;
    let path = display_path(&root);
    let parent = root.parent().map(display_path).unwrap_or_else(|| {
        if cfg!(windows) {
            "/".into()
        } else {
            String::new()
        }
    });
    let id = NEXT_GRANT.fetch_add(1, Ordering::Relaxed);
    state.switch_folder(
        label,
        Some(Grant {
            id,
            root,
            pending: HashMap::new(),
        }),
    )?;
    Ok(FolderInfo {
        id,
        path,
        parent,
        entries,
    })
}

#[cfg(windows)]
fn drive_list() -> FolderInfo {
    #[link(name = "kernel32")]
    extern "system" {
        fn GetLogicalDrives() -> u32;
    }
    // No drive is opened until the user selects one.
    let mask = unsafe { GetLogicalDrives() };
    let entries = (b'A'..=b'Z')
        .filter(|letter| mask & (1 << (*letter - b'A')) != 0)
        .map(|letter| Entry {
            name: format!("{}:\\", letter as char),
            is_dir: true,
            size: 0,
        })
        .collect();
    FolderInfo {
        id: 0,
        path: "/".into(),
        parent: String::new(),
        entries,
    }
}

#[tauri::command]
pub async fn local_browse(window: WebviewWindow, target: String) -> Result<FolderInfo> {
    file_io(window, move |window, state| {
        let label = window.label();
        if !file_window(label) {
            return Err(denied());
        }
        let paths = window.path();
        let selected = match target.as_str() {
            "home" => paths.home_dir(),
            "downloads" => paths.download_dir(),
            "desktop" => paths.desktop_dir(),
            "documents" => paths.document_dir(),
            #[cfg(windows)]
            "/" => {
                state.switch_folder(label, None)?;
                return Ok(drive_list());
            }
            _ => {
                #[cfg(windows)]
                if !matches!(Path::new(&target).components().next(), Some(Component::Prefix(p)) if matches!(p.kind(), std::path::Prefix::Disk(_))) {
                    return Err(denied());
                }
                Ok(PathBuf::from(target))
            }
        }.map_err(|e| e.to_string())?;
        grant_folder(state, label, selected)
    }).await
}

#[derive(Serialize)]
pub struct Entry {
    name: String,
    is_dir: bool,
    size: u64,
}

#[tauri::command]
pub async fn local_action(
    window: WebviewWindow,
    id: u64,
    parts: Vec<String>,
    action: String,
    name: String,
    new_name: Option<String>,
) -> Result<()> {
    file_io(window, move |window, state| {
        state.access(window.label(), id, |g| {
            g.action(&parts, &action, &name, new_name.as_deref())
        })
    })
    .await
}

#[tauri::command]
pub async fn local_entries(
    window: WebviewWindow,
    id: u64,
    parts: Vec<String>,
) -> Result<Vec<Entry>> {
    file_io(window, move |window, state| {
        let dir = state.access(window.label(), id, |g| g.resolve(&parts))?;
        read_entries(&dir)
    })
    .await
}

fn read_entries(dir: &Path) -> Result<Vec<Entry>> {
    let items = fs::read_dir(dir).map_err(|e| e.to_string())?;
    Ok(items
        .filter_map(|item| {
            let item = item.ok()?;
            let name = item.file_name().into_string().ok()?;
            let info = item.path().symlink_metadata().ok()?;
            #[cfg(target_os = "windows")]
            {
                use std::os::windows::fs::MetadataExt;
                const FILE_ATTRIBUTE_REPARSE_POINT: u32 = 0x400;
                if info.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 {
                    return None;
                }
            }
            if !info.is_dir() && !info.is_file() {
                return None;
            }
            Some(Entry {
                name,
                is_dir: info.is_dir(),
                size: info.len(),
            })
        })
        .collect())
}

#[tauri::command]
pub async fn local_pin(window: WebviewWindow, id: u64, parts: Vec<String>) -> Result<u64> {
    file_io(window, move |window, state| {
        state.pin(window.label(), id, &parts)
    })
    .await
}

#[tauri::command]
pub async fn local_unpin(window: WebviewWindow, id: u64) -> Result<()> {
    file_io(window, move |window, state| state.unpin(window.label(), id)).await
}

#[tauri::command]
pub async fn local_read(
    window: WebviewWindow,
    id: u64,
    parts: Vec<String>,
    offset: u64,
) -> Result<tauri::ipc::Response> {
    file_io(window, move |window, state| {
        let path = state.access(window.label(), id, |g| g.resolve(&parts))?;
        if !path.is_file() {
            return Err(denied());
        }
        let mut f = File::open(path).map_err(|e| e.to_string())?;
        f.seek(SeekFrom::Start(offset)).map_err(|e| e.to_string())?;
        let mut data = Vec::with_capacity(BLOCK);
        f.take(BLOCK as u64)
            .read_to_end(&mut data)
            .map_err(|e| e.to_string())?;
        Ok(tauri::ipc::Response::new(data))
    })
    .await
}

#[tauri::command]
pub async fn local_begin(
    window: WebviewWindow,
    id: u64,
    parts: Vec<String>,
    name: String,
) -> Result<String> {
    file_io(window, move |window, state| {
        state.access(window.label(), id, |g| g.begin(&parts, &name))
    })
    .await
}
#[derive(Deserialize)]
struct AppendPayload<'a> {
    id: u64,
    #[serde(borrow)]
    key: &'a str,
    data: &'a str,
    offset: Option<u64>,
}

#[tauri::command]
pub async fn local_append(window: WebviewWindow, request: tauri::ipc::Request<'_>) -> Result<bool> {
    use tauri::ipc::InvokeBody;
    let (id, key, offset, bytes) = match request.body() {
        InvokeBody::Raw(bytes) => {
            if bytes.len() > BLOCK {
                return Err(denied());
            }
            let header = |name| {
                request
                    .headers()
                    .get(name)
                    .and_then(|v| v.to_str().ok())
                    .ok_or_else(denied)
            };
            let id = header("x-xdesk-file-grant")?
                .parse()
                .map_err(|_| denied())?;
            let key = header("x-xdesk-file-key")?.to_owned();
            let offset = header("x-xdesk-file-offset")?
                .parse()
                .map_err(|_| denied())?;
            (id, key, Some(offset), bytes.clone())
        }
        InvokeBody::Json(value) if value.is_array() => {
            // The WebView's postMessage fallback cannot deliver a raw body.
            return Ok(false);
        }
        InvokeBody::Json(value) => {
            let payload = AppendPayload::deserialize(value).map_err(|_| denied())?;
            if payload.data.len() > BLOCK.div_ceil(3) * 4 {
                return Err(denied());
            }
            let bytes = STANDARD.decode(payload.data).map_err(|e| e.to_string())?;
            (payload.id, payload.key.to_owned(), payload.offset, bytes)
        }
    };
    if bytes.len() > BLOCK {
        return Err(denied());
    }
    file_io(window, move |window, state| {
        state.access(window.label(), id, |g| g.append(&key, offset, &bytes))
    })
    .await?;
    Ok(true)
}
#[tauri::command]
pub async fn local_finish(window: WebviewWindow, id: u64, key: String, commit: bool) -> Result<()> {
    file_io(window, move |window, state| {
        state.access(window.label(), id, |g| g.finish(&key, commit))
    })
    .await
}

#[cfg(test)]
mod tests {
    use super::*;

    fn grant(dir: &Path) -> Grant {
        Grant {
            root: dir.canonicalize().unwrap(),
            id: 42,
            pending: HashMap::new(),
        }
    }

    #[test]
    fn navigation_replaces_only_the_current_idle_grant() {
        let dir = tempfile::tempdir().unwrap();
        let child = dir.path().join("Downloads");
        fs::create_dir(&child).unwrap();
        let state = LocalFiles::default();
        let label = "tool-files-test";
        assert!(grant_folder(&state, "tool-terminal-test", child.clone()).is_err());
        assert!(grant_folder(&state, label, "../relative".into()).is_err());
        let info = grant_folder(&state, label, child).unwrap();
        assert_eq!(
            info.parent,
            display_path(&dir.path().canonicalize().unwrap())
        );
        assert!(state.access("main", info.id, |g| g.resolve(&[])).is_err());
        let key = state
            .access(label, info.id, |g| g.begin(&[], "pending"))
            .unwrap();
        assert!(state.switch_folder(label, None).is_err());
        assert!(grant_folder(&state, label, info.parent.clone().into()).is_err());
        state
            .access(label, info.id, |g| g.finish(&key, false))
            .unwrap();
        let parent = grant_folder(&state, label, info.parent.into()).unwrap();
        assert_eq!(parent.entries[0].name, "Downloads");
        assert!(state.access(label, info.id, |g| g.resolve(&[])).is_err());
        assert_eq!(
            state.access(label, parent.id, |g| g.resolve(&[])).unwrap(),
            dir.path().canonicalize().unwrap()
        );
    }

    #[test]
    fn transfers_keep_their_directory_after_navigation() {
        let dir = tempfile::tempdir().unwrap();
        let next = tempfile::tempdir().unwrap();
        let state = LocalFiles::default();
        let label = "tool-files-test";
        let first = grant_folder(&state, label, dir.path().into()).unwrap();
        let pinned = state.pin(label, first.id, &[]).unwrap();
        let key = state
            .access(label, pinned, |g| g.begin(&[], "saved"))
            .unwrap();
        grant_folder(&state, label, next.path().into()).unwrap();
        assert!(state.access(label, first.id, |g| g.resolve(&[])).is_err());
        assert!(state.access("other", pinned, |g| g.resolve(&[])).is_err());
        state
            .access(label, pinned, |g| g.finish(&key, true))
            .unwrap();
        assert!(dir.path().join("saved").exists());
        assert!(!next.path().join("saved").exists());
        state.unpin(label, pinned).unwrap();
        assert!(state.access(label, pinned, |g| g.resolve(&[])).is_err());
    }

    #[test]
    fn actions_require_granted_children() {
        let dir = tempfile::tempdir().unwrap();
        let g = grant(dir.path());
        g.action(&[], "mkdir", "folder", None).unwrap();
        assert!(g.action(&[], "delete", "..", None).is_err());
        assert!(g
            .action(&[], "rename", "folder", Some("../escape"))
            .is_err());
        g.action(&[], "rename", "folder", Some("moved")).unwrap();
        g.action(&[], "delete", "moved", None).unwrap();
        assert!(!dir.path().join("moved").exists());
    }

    #[test]
    fn rejects_reserved_windows_device_names() {
        for name in ["CON", "con.txt", "PRN", "AUX.tar.gz", "NUL", "COM9", "lpt1.old", "COM¹.log", "LPT²", "CON .txt", "CONOUT$"] {
            assert!(reserved_windows_name(name), "{name}");
        }
        for name in ["CONTRACT.txt", "COM10", "LPT0", "receipt.NUL"] {
            assert!(!reserved_windows_name(name), "{name}");
        }
    }

    #[test]
    fn concurrent_renames_do_not_replace_the_first_result() {
        let dir = tempfile::tempdir().unwrap();
        fs::write(dir.path().join("a"), "a").unwrap();
        fs::write(dir.path().join("b"), "b").unwrap();
        let barrier = std::sync::Barrier::new(2);
        std::thread::scope(|scope| {
            let run = |name| {
                barrier.wait();
                rename_without_replacement(dir.path(), name, "dest")
            };
            let first = scope.spawn(move || run("a"));
            let second = scope.spawn(move || run("b"));
            let first = first.join().unwrap();
            let second = second.join().unwrap();
            let (winner, loser, error) = match (first, second) {
                (Ok(()), Err(e)) => ("a", "b", e),
                (Err(e), Ok(())) => ("b", "a", e),
                other => panic!("expected exactly one winner: {other:?}"),
            };
            assert_eq!(error.kind(), std::io::ErrorKind::AlreadyExists);
            assert_eq!(fs::read_to_string(dir.path().join("dest")).unwrap(), winner);
            assert_eq!(fs::read_to_string(dir.path().join(loser)).unwrap(), loser);
        });
    }

    #[test]
    fn writes_are_scoped_and_never_overwrite() {
        let dir = tempfile::tempdir().unwrap();
        let mut g = grant(dir.path());
        let sub = dir.path().join("Café");
        fs::create_dir(&sub).unwrap();
        let parts = ["Café".into()];
        for invalid in [
            "..",
            ".",
            "",
            "/absolute",
            "../a",
            "nested/file",
            r"..\outside",
        ] {
            assert!(g.begin(&parts, invalid).is_err());
        }
        assert!(g.resolve(&["..".into()]).is_err());
        fs::write(sub.join("one.txt"), "original").unwrap();
        let key = g.begin(&parts, "one.txt").unwrap();
        g.append(&key, Some(0), b"co").unwrap();
        g.append(&key, Some(0), b"co").unwrap();
        assert!(g.append(&key, Some(3), b"y").is_err());
        g.append(&key, Some(2), b"py").unwrap();
        g.finish(&key, true).unwrap();
        assert_eq!(fs::read(sub.join("one.txt")).unwrap(), b"original");
        assert_eq!(fs::read(sub.join("one (1).txt")).unwrap(), b"copy");
        let key = g.begin(&parts, "cancel.txt").unwrap();
        g.finish(&key, false).unwrap();
        assert_eq!(fs::read_dir(sub).unwrap().count(), 2);
    }

    #[test]
    fn closing_window_drops_partial_files_and_invalidates_access() {
        let dir = tempfile::tempdir().unwrap();
        let files = LocalFiles::default();
        files.switch_folder("a", Some(grant(dir.path()))).unwrap();
        assert!(files.access("b", 42, |g| g.resolve(&[])).is_err());
        assert!(files.access("a", 41, |g| g.resolve(&[])).is_err());
        files
            .access("a", 42, |g| g.begin(&[], "cancel.txt"))
            .unwrap();
        files.revoke("a");
        assert!(files.access("a", 42, |g| g.resolve(&[])).is_err());
        assert_eq!(fs::read_dir(dir.path()).unwrap().count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn cannot_follow_a_link_outside_the_selected_folder() {
        let dir = tempfile::tempdir().unwrap();
        let outside = tempfile::tempdir().unwrap();
        std::os::unix::fs::symlink(outside.path(), dir.path().join("outside")).unwrap();
        assert!(grant(dir.path()).resolve(&["outside".into()]).is_err());
    }
}
