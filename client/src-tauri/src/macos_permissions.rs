use serde::Serialize;

#[derive(Debug, Clone, Serialize)]
pub struct MacPermissions {
    pub supported: bool,
    pub screen_recording: bool,
    pub accessibility: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct MacLocalSignStatus {
    pub supported: bool,
    pub has_cert: bool,
    pub app_signed: bool,
    pub can_sign_app: bool,
    pub virtual_gamepad: bool,
    pub app_path: String,
}

#[cfg(target_os = "macos")]
mod mac {
    use super::{MacLocalSignStatus, MacPermissions};
    use std::ffi::c_void;
    use std::fs;
    use std::path::{Path, PathBuf};
    use std::process::Command;

    const LOCAL_SIGN_IDENTITY: &str = "XDesk Local Sign";

    #[link(name = "CoreGraphics", kind = "framework")]
    extern "C" {
        fn CGPreflightScreenCaptureAccess() -> bool;
        fn CGRequestScreenCaptureAccess() -> bool;
    }

    #[link(name = "ApplicationServices", kind = "framework")]
    extern "C" {
        static kAXTrustedCheckOptionPrompt: *const c_void;
        fn AXIsProcessTrusted() -> bool;
        fn AXIsProcessTrustedWithOptions(options: *const c_void) -> bool;
    }

    #[link(name = "CoreFoundation", kind = "framework")]
    extern "C" {
        static kCFBooleanTrue: *const c_void;
        static kCFTypeDictionaryKeyCallBacks: c_void;
        static kCFTypeDictionaryValueCallBacks: c_void;
        fn CFDictionaryCreate(
            allocator: *const c_void,
            keys: *const *const c_void,
            values: *const *const c_void,
            num_values: isize,
            key_callbacks: *const c_void,
            value_callbacks: *const c_void,
        ) -> *const c_void;
        fn CFRelease(cf: *const c_void);
    }

    pub fn check_permissions() -> MacPermissions {
        unsafe {
            MacPermissions {
                supported: true,
                screen_recording: CGPreflightScreenCaptureAccess(),
                accessibility: AXIsProcessTrusted(),
            }
        }
    }

    pub fn request_permission(kind: &str) -> MacPermissions {
        unsafe {
            if kind == "screen" || kind == "both" {
                let _ = CGRequestScreenCaptureAccess();
            }
            if kind == "accessibility" || kind == "both" {
                let keys = [kAXTrustedCheckOptionPrompt];
                let values = [kCFBooleanTrue];
                let dict = CFDictionaryCreate(
                    std::ptr::null(),
                    keys.as_ptr(),
                    values.as_ptr(),
                    1,
                    &kCFTypeDictionaryKeyCallBacks as *const c_void,
                    &kCFTypeDictionaryValueCallBacks as *const c_void,
                );
                if !dict.is_null() {
                    let _ = AXIsProcessTrustedWithOptions(dict);
                    CFRelease(dict);
                } else {
                    let _ = AXIsProcessTrusted();
                }
            }
        }
        check_permissions()
    }

    pub fn open_privacy_settings(kind: &str) -> Result<(), String> {
        let url = match kind {
            "screen" => "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
            _ => "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
        };
        Command::new("open")
            .arg(url)
            .spawn()
            .map_err(|e| e.to_string())?;
        Ok(())
    }

    fn current_app_bundle() -> Option<PathBuf> {
        let exe = std::env::current_exe().ok()?;
        for anc in exe.ancestors() {
            if anc.extension().and_then(|e| e.to_str()) == Some("app") {
                return Some(anc.to_path_buf());
            }
        }
        None
    }

    fn has_valid_local_sign_cert() -> bool {
        let Ok(out) = Command::new("security")
            .args(["find-identity", "-v", "-p", "codesigning"])
            .output()
        else {
            return false;
        };
        if !out.status.success() {
            return false;
        }
        String::from_utf8_lossy(&out.stdout).contains(LOCAL_SIGN_IDENTITY)
    }

    fn is_bundle_signed_with_local_cert(app_path: &Path) -> bool {
        let Ok(out) = Command::new("codesign")
            .args(["-dvv"])
            .arg(app_path)
            .output()
        else {
            return false;
        };
        if !out.status.success() {
            return false;
        }
        let stderr = String::from_utf8_lossy(&out.stderr);
        let stdout = String::from_utf8_lossy(&out.stdout);
        let expected = format!("Authority={LOCAL_SIGN_IDENTITY}");
        stderr.contains(&expected) || stdout.contains(&expected)
    }

    pub fn check_local_sign_status() -> MacLocalSignStatus {
        let has_cert = has_valid_local_sign_cert();
        let app_bundle = current_app_bundle();
        // Entitlements apply to the process opening IOKit. Probe the bundled
        // host once on this background task, never during a stream or render.
        static VIRTUAL_GAMEPAD: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
        let virtual_gamepad = *VIRTUAL_GAMEPAD.get_or_init(|| {
            let Some(bundle) = app_bundle.as_deref() else { return false };
            let host = crate::host_manager::bundled_host(&bundle.join("Contents"));
            Command::new(host).arg("-gamepad-capability").output()
                .is_ok_and(|out| out.status.success() && out.stdout == b"granted\n")
        });
        let can_sign_app = app_bundle.as_deref().is_some_and(|bundle|
            !bundle.join("Contents/Helpers/XDeskHost.app").exists() && !virtual_gamepad);
        let app_signed = app_bundle
            .as_deref()
            .map(is_bundle_signed_with_local_cert)
            .unwrap_or(false);
        let app_path = app_bundle
            .map(|p| p.to_string_lossy().to_string())
            .unwrap_or_default();
        MacLocalSignStatus {
            supported: true,
            has_cert,
            app_signed,
            can_sign_app,
            virtual_gamepad,
            app_path,
        }
    }

    fn login_keychain_path() -> Result<PathBuf, String> {
        let home = std::env::var("HOME").map_err(|_| crate::i18n::text("无法获取用户主目录", "Cannot locate home directory").to_string())?;
        let db = PathBuf::from(&home).join("Library/Keychains/login.keychain-db");
        if db.exists() {
            return Ok(db);
        }
        let legacy = PathBuf::from(&home).join("Library/Keychains/login.keychain");
        if legacy.exists() {
            return Ok(legacy);
        }
        Ok(db)
    }

    fn run_checked(cmd: &mut Command, action: &str) -> Result<(), String> {
        let out = cmd
            .output()
            .map_err(|e| localized_format!("{action} 启动失败: {e}", "Could not start {action}: {e}"))?;
        if out.status.success() {
            return Ok(());
        }
        let err = String::from_utf8_lossy(&out.stderr).trim().to_string();
        let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
        let detail = if !err.is_empty() { err } else { stdout };
        if detail.is_empty() {
            Err(localized_format!("{action} 失败 (exit {:?})", "{action} failed (exit {:?})", out.status.code()))
        } else {
            Err(localized_format!("{action} 失败: {detail}", "{action} failed: {detail}"))
        }
    }

    fn ensure_local_sign_cert() -> Result<(), String> {
        if has_valid_local_sign_cert() {
            return Ok(());
        }
        let keychain = login_keychain_path()?;

        // Remove any previous untrusted duplicate certificate with the same CN so codesign never fails with ambiguity.
        let _ = Command::new("security")
            .args(["delete-certificate", "-c", LOCAL_SIGN_IDENTITY])
            .arg(&keychain)
            .output();

        let tmp_dir = std::env::temp_dir().join(format!("xdesk-local-sign-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp_dir);
        fs::create_dir_all(&tmp_dir).map_err(|e| localized_format!("创建临时证书目录失败: {e}", "Could not create temporary certificate directory: {e}"))?;

        let result = (|| -> Result<(), String> {
            let cnf_path = tmp_dir.join("openssl.cnf");
            let key_path = tmp_dir.join("key.pem");
            let cert_path = tmp_dir.join("cert.pem");
            let p12_path = tmp_dir.join("cert.p12");

            let openssl_cnf = format!(
                "[ req ]\n\
default_bits       = 2048\n\
distinguished_name = req_dn\n\
prompt             = no\n\
x509_extensions    = v3_codesign\n\
\n\
[ req_dn ]\n\
CN = {LOCAL_SIGN_IDENTITY}\n\
O  = XDesk Local\n\
\n\
[ v3_codesign ]\n\
basicConstraints = critical, CA:false\n\
keyUsage         = critical, digitalSignature\n\
extendedKeyUsage = critical, codeSigning\n"
            );
            fs::write(&cnf_path, openssl_cnf)
                .map_err(|e| localized_format!("写入 OpenSSL 配置失败: {e}", "Could not write OpenSSL configuration: {e}"))?;

            // Prefer macOS built-in LibreSSL (/usr/bin/openssl) so PKCS#12 is directly accepted by `security import`.
            let openssl_bin = if Path::new("/usr/bin/openssl").exists() {
                "/usr/bin/openssl"
            } else {
                "openssl"
            };

            run_checked(
                Command::new(openssl_bin)
                    .args([
                        "req",
                        "-x509",
                        "-newkey",
                        "rsa:2048",
                        "-nodes",
                        "-days",
                        "3650",
                        "-keyout",
                    ])
                    .arg(&key_path)
                    .arg("-out")
                    .arg(&cert_path)
                    .arg("-config")
                    .arg(&cnf_path),
                crate::i18n::text("生成本机自签证书", "Generate local certificate"),
            )?;

            run_checked(
                Command::new(openssl_bin)
                    .args(["pkcs12", "-export", "-passout", "pass:xdesk-local-sign", "-out"])
                    .arg(&p12_path)
                    .arg("-inkey")
                    .arg(&key_path)
                    .arg("-in")
                    .arg(&cert_path),
                crate::i18n::text("打包本机证书", "Package local certificate"),
            )?;

            run_checked(
                Command::new("security")
                    .arg("import")
                    .arg(&p12_path)
                    .arg("-k")
                    .arg(&keychain)
                    .args([
                        "-P",
                        "xdesk-local-sign",
                        "-T",
                        "/usr/bin/codesign",
                        "-T",
                        "/usr/bin/security",
                    ]),
                crate::i18n::text("导入证书到登录钥匙串", "Import certificate into login keychain"),
            )?;

            run_checked(
                Command::new("security")
                    .args(["add-trusted-cert", "-r", "trustRoot", "-p", "codeSign", "-k"])
                    .arg(&keychain)
                    .arg(&cert_path),
                crate::i18n::text("信任代码签名证书（若取消了密码/触控 ID 验证请重试）", "Trust signing certificate (retry if password or Touch ID verification was cancelled)"),
            )?;

            Ok(())
        })();

        let _ = fs::remove_dir_all(&tmp_dir);
        result
    }

    fn codesign_path(path: &Path) -> Result<(), String> {
        run_checked(
            Command::new("codesign")
                .args(["--force", "--sign", LOCAL_SIGN_IDENTITY])
                .arg(path),
            &localized_format!("签名 {}", "Sign {}", path.file_name().and_then(|n| n.to_str()).unwrap_or(crate::i18n::text("应用", "app"))),
        )
    }

    pub fn setup_local_sign() -> Result<MacLocalSignStatus, String> {
        let Some(app_bundle) = current_app_bundle() else {
            return Err(crate::i18n::text("当前为开发模式运行，请安装正式版 XDesk.app 后再执行固定本地签名", "Development mode. Install the release version of XDesk.app before configuring local signing").to_string());
        };

        if !check_local_sign_status().can_sign_app {
            return Err(crate::i18n::text("本地重签会移除虚拟手柄授权", "Local signing would invalidate the virtual gamepad entitlement").to_string());
        }
        ensure_local_sign_cert()?;

        let resources = app_bundle.join("Contents/Resources");
        for bin in ["xdesk-host", "xdesk-viewer"] {
            let p = resources.join(bin);
            if p.exists() {
                codesign_path(&p)?;
            }
        }
        codesign_path(&app_bundle)?;

        Ok(check_local_sign_status())
    }
}

#[cfg(not(target_os = "macos"))]
mod mac {
    use super::{MacLocalSignStatus, MacPermissions};

    pub fn check_permissions() -> MacPermissions {
        MacPermissions {
            supported: false,
            screen_recording: true,
            accessibility: true,
        }
    }

    pub fn request_permission(_kind: &str) -> MacPermissions {
        check_permissions()
    }

    pub fn open_privacy_settings(_kind: &str) -> Result<(), String> {
        Ok(())
    }

    pub fn check_local_sign_status() -> MacLocalSignStatus {
        MacLocalSignStatus {
            supported: false,
            has_cert: false,
            app_signed: false,
            can_sign_app: false,
            virtual_gamepad: false,
            app_path: String::new(),
        }
    }

    pub fn setup_local_sign() -> Result<MacLocalSignStatus, String> {
        Err(crate::i18n::text("仅 macOS 支持本地代码签名", "Local code signing requires macOS").to_string())
    }
}

pub use mac::{
    check_local_sign_status, check_permissions, open_privacy_settings, request_permission,
    setup_local_sign,
};
