use serde::{Deserialize, Serialize};

/// Cursor state detected on the Host machine and sent over `ctrl-reliable`.
#[derive(Debug, Clone, Copy, Serialize, Deserialize, PartialEq, Eq)]
#[serde(tag = "state", rename_all = "snake_case")]
pub enum CursorLockState {
    /// 3D FPS view locked (cursor hidden, clipped to tiny rect, or warped to center).
    Locked,
    /// Desktop / inventory / menu cursor visible; carries host cursor coordinates for align-on-unlock.
    Free { x: i32, y: i32 },
}

#[derive(Debug, Clone, Copy)]
pub struct CursorSample {
    pub cursor_showing: bool,
    pub clipped_tiny_rect: bool,
    pub center_warp_detected: bool,
    pub transparent_cursor: bool,
    pub x: i32,
    pub y: i32,
}

/// Asymmetric debounce state machine (0ms lock, configurable unlock debounce ~40ms)
/// matching UU GameViewer's seamless FPS smart-mouse behavior.
pub struct SmartMouseDetector {
    unlock_debounce_ms: u64,
    current_state: CursorLockState,
    unlock_candidate_since_ms: Option<u64>,
}

impl SmartMouseDetector {
    pub fn new(unlock_debounce_ms: u64) -> Self {
        Self {
            unlock_debounce_ms,
            current_state: CursorLockState::Free { x: 0, y: 0 },
            unlock_candidate_since_ms: None,
        }
    }

    pub fn current_state(&self) -> CursorLockState {
        self.current_state
    }

    /// Evaluates a cursor sample at `now_ms` and returns `Some(new_state)` only when a transition commits.
    pub fn evaluate(&mut self, sample: CursorSample, now_ms: u64) -> Option<CursorLockState> {
        let should_lock = !sample.cursor_showing
            || sample.clipped_tiny_rect
            || sample.center_warp_detected
            || sample.transparent_cursor;

        if should_lock {
            // 0ms immediate lock transition for instant ADS / camera responsiveness.
            self.unlock_candidate_since_ms = None;
            if self.current_state != CursorLockState::Locked {
                self.current_state = CursorLockState::Locked;
                return Some(CursorLockState::Locked);
            }
            return None;
        }

        // Candidate to unlock (free cursor). Apply asymmetric debounce so 1-2 frame flickers do not unlock.
        match self.current_state {
            CursorLockState::Locked => {
                let start = *self.unlock_candidate_since_ms.get_or_insert(now_ms);
                if now_ms.saturating_sub(start) >= self.unlock_debounce_ms {
                    let next = CursorLockState::Free {
                        x: sample.x,
                        y: sample.y,
                    };
                    self.current_state = next;
                    self.unlock_candidate_since_ms = None;
                    return Some(next);
                }
                None
            }
            CursorLockState::Free { .. } => {
                self.unlock_candidate_since_ms = None;
                None
            }
        }
    }
}

/// Captures the live OS cursor sample on Windows using GetCursorInfo + GetClipCursor.
#[cfg(target_os = "windows")]
pub fn sample_os_cursor() -> CursorSample {
    use windows::Win32::Foundation::RECT;
    use windows::Win32::UI::WindowsAndMessaging::{
        GetClipCursor, GetCursorInfo, CURSORINFO, CURSOR_SHOWING,
    };

    let mut info = CURSORINFO {
        cbSize: std::mem::size_of::<CURSORINFO>() as u32,
        ..Default::default()
    };
    let ok_info = unsafe { GetCursorInfo(&mut info) }.is_ok();
    let cursor_showing = if ok_info {
        (info.flags.0 & CURSOR_SHOWING.0) != 0
    } else {
        true
    };

    let mut clip = RECT::default();
    let ok_clip = unsafe { GetClipCursor(&mut clip) }.is_ok();
    let clipped_tiny_rect = if ok_clip {
        let w = (clip.right - clip.left).abs();
        let h = (clip.bottom - clip.top).abs();
        w > 0 && h > 0 && w <= 4 && h <= 4
    } else {
        false
    };

    CursorSample {
        cursor_showing,
        clipped_tiny_rect,
        center_warp_detected: false,
        transparent_cursor: false,
        x: info.ptScreenPos.x,
        y: info.ptScreenPos.y,
    }
}

#[cfg(not(target_os = "windows"))]
pub fn sample_os_cursor() -> CursorSample {
    CursorSample {
        cursor_showing: true,
        clipped_tiny_rect: false,
        center_warp_detected: false,
        transparent_cursor: false,
        x: 0,
        y: 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn free_sample(x: i32, y: i32) -> CursorSample {
        CursorSample {
            cursor_showing: true,
            clipped_tiny_rect: false,
            center_warp_detected: false,
            transparent_cursor: false,
            x,
            y,
        }
    }

    fn locked_sample() -> CursorSample {
        CursorSample {
            cursor_showing: false,
            clipped_tiny_rect: true,
            center_warp_detected: false,
            transparent_cursor: false,
            x: 960,
            y: 540,
        }
    }

    #[test]
    fn immediate_lock_and_debounced_unlock() {
        let mut detector = SmartMouseDetector::new(40);

        // 0ms immediate lock when cursor hides
        assert_eq!(
            detector.evaluate(locked_sample(), 100),
            Some(CursorLockState::Locked)
        );

        // 1-frame flicker to visible at t=116ms must NOT unlock
        assert_eq!(detector.evaluate(free_sample(400, 300), 116), None);
        assert_eq!(detector.current_state(), CursorLockState::Locked);

        // Back to locked at t=132ms resets unlock timer
        assert_eq!(detector.evaluate(locked_sample(), 132), None);

        // Real menu open (Tab) stays visible >= 40ms -> commits Free with coordinates
        assert_eq!(detector.evaluate(free_sample(640, 360), 200), None);
        assert_eq!(detector.evaluate(free_sample(640, 360), 220), None);
        assert_eq!(
            detector.evaluate(free_sample(645, 365), 240),
            Some(CursorLockState::Free { x: 645, y: 365 })
        );
    }

    #[test]
    fn center_warp_and_transparent_fallback_trigger_lock() {
        let mut detector = SmartMouseDetector::new(40);
        let warp = CursorSample {
            cursor_showing: true,
            clipped_tiny_rect: false,
            center_warp_detected: true,
            transparent_cursor: false,
            x: 960,
            y: 540,
        };
        assert_eq!(detector.evaluate(warp, 10), Some(CursorLockState::Locked));
    }
}
