use serde::Serialize;

#[derive(Debug, Clone, Serialize)]
pub struct MacPermissions {
    pub supported: bool,
    pub screen_recording: bool,
    pub accessibility: bool,
}

#[cfg(target_os = "macos")]
mod mac {
    use super::MacPermissions;
    use std::ffi::c_void;
    use std::process::Command;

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
}

#[cfg(not(target_os = "macos"))]
mod mac {
    use super::MacPermissions;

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
}

pub use mac::{check_permissions, open_privacy_settings, request_permission};
