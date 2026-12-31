pub(crate) mod commands;
mod http;
pub(crate) fn receipt_agent(local_bridge: bool) -> Result<ureq::Agent, String> { http::receipt_agent(local_bridge) }
mod install;
mod verify;

use self::http::{get_response, get_text, update_log};
pub use self::install::launch_silent_installer;
use self::verify::verify_release_signature;
pub(crate) use self::verify::{compute_file_sha256, installed_build_id};
use serde::{Deserialize, Serialize};
use std::fs;
use std::io::{Read, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use crate::product::GITHUB_REPO;

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x08000000;

#[derive(Serialize)]
pub struct ReleaseAssetInfo {
    pub name: String,
    pub download_url: String,
    pub updated_at: String,
    pub size: Option<u64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub build_id: Option<String>,
    pub digest: Option<String>,
}

#[derive(Serialize)]
pub struct LatestReleaseInfo {
    pub tag_name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub current_build_id: Option<&'static str>,
    pub is_rebuild: bool,
    pub release_url: String,
    pub notes: Option<String>,
    pub important: bool,
    pub important_reason: Option<String>,
    pub installer_suffix: Option<&'static str>,
    pub arch: &'static str,
    pub assets: Vec<ReleaseAssetInfo>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub manifest: Option<String>,
}

#[derive(Clone, Serialize)]
pub struct UpdateProgress {
    pub stage: String,
    pub downloaded: u64,
    pub total: u64,
    pub pct: i32,
}

#[derive(Deserialize)]
struct GitHubAsset {
    name: String,
    browser_download_url: String,
    updated_at: Option<String>,
    size: Option<u64>,
    state: Option<String>,
    digest: Option<String>,
}

#[derive(Deserialize)]
struct GitHubRelease {
    tag_name: String,
    #[serde(default)]
    draft: bool,
    html_url: Option<String>,
    notes: Option<String>,
    #[serde(default)]
    important: bool,
    important_reason: Option<String>,
    #[serde(default)]
    assets: Vec<GitHubAsset>,
}

fn release_info(rel: GitHubRelease) -> LatestReleaseInfo {
    let release_url = rel
        .html_url
        .filter(|u| !u.is_empty())
        .unwrap_or_else(|| format!("https://github.com/{GITHUB_REPO}/releases/tag/{}", rel.tag_name));
    let assets = rel
        .assets
        .into_iter()
        .filter(|a| a.state.as_deref().is_none_or(|s| s == "uploaded"))
        .map(|a| ReleaseAssetInfo {
            name: a.name,
            download_url: a.browser_download_url,
            updated_at: a.updated_at.unwrap_or_default(),
            size: a.size,
            build_id: None,
            digest: a.digest,
        })
        .collect();
    LatestReleaseInfo {
        tag_name: rel.tag_name,
        current_build_id: installed_build_id(),
        is_rebuild: false,
        release_url,
        notes: rel.notes,
        important: rel.important,
        important_reason: rel.important_reason,
        installer_suffix: preferred_installer_suffix(),
        arch: std::env::consts::ARCH,
        assets,
        manifest: None,
    }
}

#[cfg(target_os = "linux")]
pub fn preferred_installer_suffix() -> Option<&'static str> {
    if std::env::var_os("APPIMAGE").is_some() {
        return Some(".AppImage");
    }
    let release = fs::read_to_string("/etc/os-release").unwrap_or_default();
    let distro = release
        .lines()
        .filter_map(|line| line.strip_prefix("ID=").or_else(|| line.strip_prefix("ID_LIKE=")))
        .flat_map(|value| value.trim_matches(['"', '\'']).split_whitespace());
    for id in distro {
        match id {
            "debian" | "ubuntu" => return Some(".deb"),
            "fedora" | "rhel" | "suse" | "opensuse" | "centos" => return Some(".rpm"),
            _ => {}
        }
    }
    None
}

#[cfg(not(target_os = "linux"))]
pub fn preferred_installer_suffix() -> Option<&'static str> {
    None
}

#[test]
fn parses_update_manifest_json() {
    let raw = r#"{
      "schema": 1,
      "releases": [{
        "tag_name": "v1.2.3",
        "html_url": "https://github.com/example/XDesk/releases/tag/v1.2.3",
        "assets": [
            {"name": "XDesk.dmg", "browser_download_url": "https://github.com/example/XDesk/releases/download/v1.2.3/XDesk.dmg", "updated_at": "2026-12-22T00:00:00Z", "state": "uploaded"},
            {"name": "partial.dmg", "browser_download_url": "https://github.com/example/XDesk/releases/download/v1.2.3/partial.dmg", "state": "starter"}
        ]
      }]
    }"#;
    let info = select_manifest_release(raw, false).unwrap();
    assert_eq!(info.tag_name, "v1.2.3");
    assert_eq!(info.assets.len(), 1);
    assert_eq!(info.assets[0].name, "XDesk.dmg");
    assert_eq!(info.assets[0].updated_at, "2026-12-22T00:00:00Z");
}

fn select_manifest_release(body: &str, preview: bool) -> Result<LatestReleaseInfo, String> {
    #[derive(Deserialize)]
    struct Manifest {
        schema: u32,
        releases: Vec<GitHubRelease>,
    }
    let manifest: Manifest = serde_json::from_str(body).map_err(|err| err.to_string())?;
    if manifest.schema != 1 {
        return Err(localized_format!("更新清单版本不受支持", "Unsupported update manifest version"));
    }
    let releases = manifest.releases;
    releases
        .into_iter()
        .filter(|release| !release.draft)
        .filter_map(|release| {
            let version = semver::Version::parse(release.tag_name.strip_prefix('v')?).ok()?;
            if !preview && !version.pre.is_empty() {
                return None;
            }
            Some((version, release))
        })
        .max_by(|(left, _), (right, _)| left.cmp_precedence(right))
        .map(|(_, release)| release_info(release))
        .ok_or_else(|| localized_format!("找不到可用的发布版本", "No published release found"))
}

#[test]
fn preview_channel_selects_by_version_and_excludes_drafts() {
    let body = r#"{"schema":1,"releases":[
        {"tag_name":"v0.7.0-rc.2"},
        {"tag_name":"nightly"},
        {"tag_name":"v0.7.0-rc.10","important":true,"important_reason":"Example"},
        {"tag_name":"v1.0.0","draft":true},
        {"tag_name":"v0.6.9"}
    ]}"#;
    let preview = select_manifest_release(body, true).unwrap();
    assert_eq!(preview.tag_name, "v0.7.0-rc.10");
    assert!(preview.important);
    assert_eq!(preview.important_reason.as_deref(), Some("Example"));
    let stable = select_manifest_release(body, false).unwrap();
    assert_eq!(stable.tag_name, "v0.6.9");
    assert!(!stable.important);
    assert_eq!(
        select_manifest_release(r#"{"schema":1,"releases":[{"tag_name":"v0.7.0-rc.10"},{"tag_name":"v0.7.0"}]}"#, true).unwrap().tag_name,
        "v0.7.0"
    );
}

fn check_rebuild(
    info: &mut LatestReleaseInfo,
    platform: &str,
    read_checksum: impl FnOnce(&str) -> Option<String>,
) {
    if info.tag_name.strip_prefix('v') != Some(env!("CARGO_PKG_VERSION"))
        || info.current_build_id.is_none()
    {
        return;
    }
    let legacy_name = format!("SHA256SUMS-{platform}.txt");
    let sorted_name = format!("90-{legacy_name}");
    let name = if info.assets.iter().any(|asset| asset.name == sorted_name) {
        sorted_name
    } else {
        legacy_name
    };
    let url = format!(
        "https://github.com/{GITHUB_REPO}/releases/download/{}/{name}",
        info.tag_name
    );
    let mut candidates = info.assets.iter_mut().filter(|asset| asset.name == name);
    let Some(asset) = candidates.next() else { return };
    if candidates.next().is_some() || asset.download_url != url {
        return;
    }
    // This header only announces availability. Installation independently
    // rechecks the build number bound to the signed package digest.
    let Some(text) = read_checksum(&url) else {
        return;
    };
    let Some(id) = text
        .lines()
        .next()
        .and_then(|line| line.strip_prefix("# XDesk build: "))
    else {
        return;
    };
    let Some(order) = verify::build_order(id) else {
        return;
    };
    asset.build_id = Some(id.to_owned());
    info.is_rebuild = verify::is_newer_build(info.current_build_id, order);
}

#[test]
fn retried_platform_jobs_compare_only_their_native_build() {
    let tag = concat!("v", env!("CARGO_PKG_VERSION"));
    let platforms = ["windows", "macos", "linux"];
    let assets: Vec<_> = platforms.iter().map(|os| {
        let name = format!("SHA256SUMS-{os}.txt");
        serde_json::json!({
            "name": name,
            "browser_download_url": format!("https://github.com/{GITHUB_REPO}/releases/download/{tag}/{name}"),
        })
    }).collect();
    let manifest = serde_json::json!({
        "schema": 1,
        "releases": [{ "tag_name": tag, "is_rebuild": true, "current_build_id": "1-1", "assets": assets }],
    }).to_string();
    for os in platforms {
        let name = format!("SHA256SUMS-{os}.txt");
        for (installed, available, newer) in [
            (Some("52528238397-4"), Some("52528238397-4"), false),
            (Some("52528238397-4"), Some("52528238397-2"), false),
            (Some("52528238397-4"), Some("52528238397-10"), true),
            (Some("99-12"), Some("100-1"), true),
            (Some("100-1"), Some("99-12"), false),
            (None, Some("100-1"), false),
            (Some("100-1"), None, false),
            (Some("100-1"), Some("100-02"), false),
        ] {
            let mut info = select_manifest_release(&manifest, true).unwrap();
            assert_eq!(info.current_build_id, installed_build_id());
            assert!(!info.is_rebuild);
            info.current_build_id = installed;
            check_rebuild(&mut info, os, |url| {
                assert!(url.ends_with(&name));
                available.map(|id| format!("# XDesk build: {id}\r\n"))
            });
            assert_eq!(
                info.is_rebuild, newer,
                "{os} {installed:?} -> {available:?}"
            );
            assert!(info
                .assets
                .iter()
                .all(|a| a.build_id.is_none() || a.name == name));
            if newer {
                assert_eq!(
                    info.assets.iter().find_map(|a| a.build_id.as_deref()),
                    available
                );
            }
        }
    }
}

#[test]
fn sorted_checksum_manifest_supersedes_legacy_for_rebuild_detection() {
    let tag = concat!("v", env!("CARGO_PKG_VERSION"));
    let assets: Vec<_> = ["SHA256SUMS-macos.txt", "90-SHA256SUMS-macos.txt"]
        .iter()
        .map(|name| serde_json::json!({
            "name": name,
            "browser_download_url": format!("https://github.com/{GITHUB_REPO}/releases/download/{tag}/{name}"),
        }))
        .collect();
    let manifest = serde_json::json!({
        "schema": 1,
        "releases": [{ "tag_name": tag, "assets": assets }],
    });
    let mut info = select_manifest_release(&manifest.to_string(), true).unwrap();
    info.current_build_id = Some("1-1");
    check_rebuild(&mut info, "macos", |url| {
        assert!(url.ends_with("/90-SHA256SUMS-macos.txt"));
        Some("# XDesk build: 2-1\n".to_owned())
    });
    assert!(info.is_rebuild);
}

pub fn check_latest_release(preview: bool) -> Result<LatestReleaseInfo, String> {
    update_log(&format!("check client={}", env!("CARGO_PKG_VERSION")));
    let (owner, repo) = GITHUB_REPO.split_once('/').expect("validated repository");
    let channel = if preview { "preview" } else { "stable" };
    let base = format!("https://{}.github.io/{repo}", owner.to_ascii_lowercase());
    let body = get_text("update manifest", &format!("{base}/manifest-v2-{channel}.json"), 10, 15)
        .or_else(|_| get_text("legacy update manifest", &format!("{base}/manifest-{channel}.json"), 10, 15))?;
    let mut info = select_manifest_release(&body, preview)?;
    info.manifest = Some(body);

    check_rebuild(&mut info, std::env::consts::OS, |url| {
        get_text("desktop build identity", url, 4, 8).ok()
    });

    update_log(&format!(
        "check tag={} assets={}",
        info.tag_name,
        info.assets.len()
    ));
    Ok(info)
}

fn is_desktop_installer(name: &str, os: &str) -> bool {
    let prefix = match os {
        "windows" => "01-",
        "macos" => "02-",
        "linux" => "03-",
        _ => return false,
    };
    let lowercase = name.strip_prefix(prefix).unwrap_or(name).to_ascii_lowercase();
    let mut parts = lowercase.split(['-', '_', '.']);
    if parts.next() != Some("xdesk")
        || matches!(parts.next(), Some("host" | "server" | "viewer" | "android"))
    {
        return false;
    }
    let suffixes: &[&str] = match os {
        "windows" => &["-setup.exe", ".msi"],
        "macos" => &[".dmg"],
        "linux" => &[".appimage", ".deb", ".rpm"],
        _ => return false,
    };
    suffixes.iter().any(|suffix| lowercase.ends_with(suffix))
}

#[test]
fn accepts_only_platform_installers() {
    for name in ["XDesk_1.2.3_x64-setup.exe", "XDesk_1.2.3_x64_en-US.msi"] {
        assert!(is_desktop_installer(name, "windows"));
    }
    for name in ["XDesk_1.2.3.exe", "XDesk-server-setup.exe", "other.msi", "XDesk.dmg"] {
        assert!(!is_desktop_installer(name, "windows"));
    }
    assert!(is_desktop_installer("XDesk_aarch64.dmg", "macos"));
    assert!(is_desktop_installer("xdesk_1.2.3_amd64.deb", "linux"));
    assert!(is_desktop_installer("XDesk-1.2.3-1.x86_64.rpm", "linux"));
    assert!(is_desktop_installer("XDesk_amd64.AppImage", "linux"));
    assert!(is_desktop_installer("02-XDesk_aarch64.dmg", "macos"));
    assert!(!is_desktop_installer("03-XDesk_aarch64.dmg", "macos"));
    assert!(!is_desktop_installer("91-02-XDesk_aarch64.dmg.ed25519", "macos"));
}

fn installer_matches_arch(name: &str, arch: &str, default_arch: &str) -> bool {
    let normalized = name.to_ascii_lowercase().replace("x86_64", "amd64");
    for token in normalized.split(['-', '_', '.']) {
        match token {
            "amd64" | "x64" => return arch == "x86_64",
            "arm64" | "aarch64" => return arch == "aarch64",
            "x86" | "i386" | "i686" => return arch == "x86",
            "arm" | "armhf" => return arch == "arm",
            "riscv64" => return arch == "riscv64",
            "universal" => return matches!(arch, "x86_64" | "aarch64"),
            _ => {}
        }
    }
    arch == default_arch
}

pub fn current_update_digest(url: &str, preview: bool) -> Result<String, String> {
    let release = check_latest_release(preview)?;
    if verify::permits_update(env!("CARGO_PKG_VERSION"), &release.tag_name, release.is_rebuild) {
        if let Some(digest) = release.assets.iter()
            .find(|asset| {
                let default_arch = if cfg!(target_os = "macos") { "aarch64" } else { "x86_64" };
                asset.download_url == url
                    && url == format!("https://github.com/{GITHUB_REPO}/releases/download/{}/{}", release.tag_name, asset.name)
                    && is_desktop_installer(&asset.name, std::env::consts::OS)
                    && installer_matches_arch(&asset.name, release.arch, default_arch)
            })
            .and_then(|asset| asset.digest.as_deref())
            .and_then(|digest| digest.strip_prefix("sha256:"))
            .filter(|digest| digest.len() == 64 && digest.bytes().all(|byte| byte.is_ascii_hexdigit()))
        {
            return Ok(digest.to_ascii_lowercase());
        }
    }
    Err(localized_format!("当前清单未提供该安装包", "The current manifest does not contain this installer"))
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

pub struct DownloadedInstaller {
    directory: tempfile::TempDir,
    path: PathBuf,
}

impl DownloadedInstaller {
    pub fn path(&self) -> &Path {
        &self.path
    }

    pub fn keep(self) {
        let _ = self.directory.keep();
    }
}

pub fn download_update_with_progress<F>(url: &str, mut on_progress: F) -> Result<DownloadedInstaller, String>
where
    F: FnMut(UpdateProgress),
{
    let clean = url.trim();
    let allowed_prefix = format!("https://github.com/{GITHUB_REPO}/releases/download/");
    if !clean.starts_with(&allowed_prefix) {
        return Err(crate::i18n::text("更新地址必须是官方 GitHub Release HTTPS 链接", "Updates require an official GitHub Release HTTPS URL").to_string());
    }
    let clean_base = clean.split('?').next().unwrap_or(clean);
    let url_file_lower = clean_base
        .rsplit('/')
        .next()
        .unwrap_or("")
        .to_ascii_lowercase();
    if !is_desktop_installer(&url_file_lower, std::env::consts::OS) {
        return Err(crate::i18n::text("更新地址指向非桌面端安装包组件", "Update URL points to a component instead of the desktop installer").to_string());
    }

    let directory = tempfile::Builder::new().prefix("xdesk-update-").tempdir().map_err(|e| {
        localized_format!("创建私有更新目录失败: {e}", "Could not create a private update directory: {e}")
    })?;
    let dest = directory.path().join(installer_filename(clean));

    let start = Instant::now();
    let resp = get_response("download", clean, 15, 240)?;
    let total = resp
        .headers()
        .get("content-length")
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.trim().parse::<u64>().ok())
        .unwrap_or(0);

    on_progress(UpdateProgress {
        stage: "downloading".to_string(),
        downloaded: 0,
        total,
        pct: if total > 0 { 0 } else { -1 },
    });

    let mut file = fs::File::create_new(&dest).map_err(|e| {
        localized_format!("创建临时安装包失败: {e}", "Could not create installer file: {e}")
    })?;
    let mut reader = resp.into_body().into_reader();
    let mut buf = [0u8; 32 * 1024];
    let mut downloaded = 0u64;
    let mut last_emit = Instant::now();

    loop {
        let n = reader.read(&mut buf).map_err(|e| {
            let _ = fs::remove_file(&dest);
            localized_format!("下载失败: {e}", "Download failed: {e}")
        })?;
        if n == 0 {
            break;
        }
        if let Err(e) = file.write_all(&buf[..n]) {
            let _ = fs::remove_file(&dest);
            return Err(localized_format!(
                "写入安装包失败: {e}",
                "Could not write installer file: {e}"
            ));
        }
        downloaded += n as u64;
        if last_emit.elapsed() >= Duration::from_millis(100) {
            last_emit = Instant::now();
            let pct = if total > 0 {
                ((downloaded.saturating_mul(100)) / total).min(100) as i32
            } else {
                -1
            };
            on_progress(UpdateProgress {
                stage: "downloading".to_string(),
                downloaded,
                total,
                pct,
            });
        }
    }
    if let Err(e) = file.flush() {
        let _ = fs::remove_file(&dest);
        return Err(localized_format!(
            "写入安装包失败: {e}",
            "Could not flush installer file: {e}"
        ));
    }
    drop(file);

    update_log(&format!(
        "download elapsed_ms={} bytes={downloaded}",
        start.elapsed().as_millis()
    ));

    if downloaded < 100 * 1024 {
        let _ = fs::remove_file(&dest);
        return Err(crate::i18n::text("下载的安装包大小异常，已取消安装", "Unexpected installer size. Installation cancelled").to_string());
    }

    on_progress(UpdateProgress {
        stage: "verifying".to_string(),
        downloaded,
        total: if total > 0 { total } else { downloaded },
        pct: 100,
    });

    let mut header = [0u8; 16];
    let n = fs::File::open(&dest)
        .and_then(|mut f| f.read(&mut header))
        .map_err(|e| localized_format!("校验安装包文件头失败: {e}", "Could not verify installer header: {e}"))?;
    let head_slice = &header[..n];
    let head_text = String::from_utf8_lossy(head_slice)
        .trim_start()
        .to_ascii_lowercase();
    if head_text.starts_with("<!doctype") || head_text.starts_with("<html") {
        let _ = fs::remove_file(&dest);
        return Err(crate::i18n::text("下载内容为网页而非安装包，已取消安装", "Downloaded a web page instead of an installer. Installation cancelled").to_string());
    }
    #[cfg(target_os = "windows")]
    {
        if url_file_lower.ends_with(".exe") && !(n >= 2 && &head_slice[..2] == b"MZ") {
            let _ = fs::remove_file(&dest);
            return Err(crate::i18n::text("EXE 安装包文件头校验失败，已取消安装", "Invalid EXE header. Installation cancelled").to_string());
        }
        if url_file_lower.ends_with(".msi")
            && !(n >= 4 && head_slice[..4] == [0xD0, 0xCF, 0x11, 0xE0])
        {
            let _ = fs::remove_file(&dest);
            return Err(crate::i18n::text("MSI 安装包文件头校验失败，已取消安装", "Invalid MSI header. Installation cancelled").to_string());
        }
    }

    verify_release_signature(clean, &dest)?;

    Ok(DownloadedInstaller { directory, path: dest })
}

#[test]
fn shared_version_ordering() {
    for line in include_str!("../../../config/testdata/semver.tsv").lines() {
        let mut fields = line.split('\t');
        let a = semver::Version::parse(fields.next().unwrap());
        let b = semver::Version::parse(fields.next().unwrap()).unwrap();
        match fields.next().unwrap() {
            "invalid" => assert!(a.is_err(), "{line}"),
            expected => assert_eq!(a.unwrap().cmp_precedence(&b) as i8, expected.parse::<i8>().unwrap(), "{line}"),
        }
    }
}
