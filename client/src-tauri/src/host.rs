use serde::Serialize;

/// Trait abstracting OS-level input injection so Phase 2/3 can swap
/// SendInput, Virtual HID driver, or ESP32/RP2040 Hardware HID seamlessly.
pub trait InputInjector: Send + Sync {
    fn move_relative(&self, dx: i32, dy: i32) -> Result<(), String>;
    fn move_absolute(&self, norm_x: f32, norm_y: f32) -> Result<(), String>;
}

pub struct DefaultInputInjector;

impl InputInjector for DefaultInputInjector {
    #[cfg(target_os = "windows")]
    fn move_relative(&self, dx: i32, dy: i32) -> Result<(), String> {
        use windows::Win32::UI::Input::KeyboardAndMouse::{
            SendInput, INPUT, INPUT_0, INPUT_MOUSE, MOUSEEVENTF_MOVE, MOUSEINPUT,
        };
        let input = INPUT {
            r#type: INPUT_MOUSE,
            Anonymous: INPUT_0 {
                mi: MOUSEINPUT {
                    dx,
                    dy,
                    mouseData: 0,
                    dwFlags: MOUSEEVENTF_MOVE,
                    time: 0,
                    dwExtraInfo: 0,
                },
            },
        };
        let sent = unsafe { SendInput(&[input], std::mem::size_of::<INPUT>() as i32) };
        if sent == 1 {
            Ok(())
        } else {
            Err("SendInput failed".to_string())
        }
    }

    #[cfg(not(target_os = "windows"))]
    fn move_relative(&self, _dx: i32, _dy: i32) -> Result<(), String> {
        Ok(())
    }

    #[cfg(target_os = "windows")]
    fn move_absolute(&self, norm_x: f32, norm_y: f32) -> Result<(), String> {
        use windows::Win32::UI::Input::KeyboardAndMouse::{
            SendInput, INPUT, INPUT_0, INPUT_MOUSE, MOUSEEVENTF_ABSOLUTE, MOUSEEVENTF_MOVE,
            MOUSEINPUT,
        };
        let abs_x = (norm_x.clamp(0.0, 1.0) * 65535.0) as i32;
        let abs_y = (norm_y.clamp(0.0, 1.0) * 65535.0) as i32;
        let input = INPUT {
            r#type: INPUT_MOUSE,
            Anonymous: INPUT_0 {
                mi: MOUSEINPUT {
                    dx: abs_x,
                    dy: abs_y,
                    mouseData: 0,
                    dwFlags: MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE,
                    time: 0,
                    dwExtraInfo: 0,
                },
            },
        };
        let sent = unsafe { SendInput(&[input], std::mem::size_of::<INPUT>() as i32) };
        if sent == 1 {
            Ok(())
        } else {
            Err("SendInput absolute failed".to_string())
        }
    }

    #[cfg(not(target_os = "windows"))]
    fn move_absolute(&self, _norm_x: f32, _norm_y: f32) -> Result<(), String> {
        Ok(())
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct HostStatus {
    pub os: String,
    pub arch: String,
    pub server_url: String,
    pub service_ready: bool,
}

pub fn collect_host_status(server_url: String) -> HostStatus {
    HostStatus {
        os: std::env::consts::OS.to_string(),
        arch: std::env::consts::ARCH.to_string(),
        server_url,
        service_ready: true,
    }
}
