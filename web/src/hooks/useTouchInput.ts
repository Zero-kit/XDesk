import { TouchEvent as ReactTouchEvent, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { VideoFrame } from "../lib/videoPointer";
import { type AbsolutePointer, encodeMouseRel, encodeMouseWheel } from "../lib/inputBinary";
import {
  IDENTITY_VIEWPORT,
  TouchControlMode,
  ViewportTransform,
  applyTrackpadAcceleration,
  computeAutoPan,
  invertViewportPoint,
  zoomAroundPoint,
} from "../lib/touchMath";

interface UseTouchInputOptions {
  activeDisplayId: number | null;
  connState: "connecting" | "connected" | "error";
  viewOnly: boolean;
  pointer: AbsolutePointer;
  cancelAbsoluteMove: () => void;
  getStageRect: () => VideoFrame | undefined;
  getFrame: () => VideoFrame | undefined;
  remoteCursorLocked: boolean;
  getNormalizedVideoPoint: (clientX: number, clientY: number) => { x: number; y: number };
  sendCtrl: (jsonText: string) => boolean;
  sendInputRt: (payload: Uint8Array) => boolean;
  onThreeFingerTap?: () => void;
}

interface TouchState {
  mode: "none" | "pending" | "move" | "drag" | "scroll" | "pinch" | "longpress" | "three_finger";
  startX: number;
  startY: number;
  lastX: number;
  lastY: number;
  lastMoveAt: number;
  startAt: number;
  fingerCount: number;
  maxFingers: number;
  relativeX: number;
  relativeY: number;
  scrollAccumX: number;
  scrollAccumY: number;
  scrollVelX: number;
  scrollVelY: number;
  pinchStartDist: number;
  pinchStartScale: number;
  longPressTimer: number | null;
  lastTapAt: number;
  tapDragArmed: boolean;
}

const TOUCH_MODE_KEY = "xdesk.touch.mode";
const MOVE_THRESHOLD_PX = 8;
const LONG_PRESS_MS = 420;
const TAP_MAX_MS = 280;
const DOUBLE_TAP_WINDOW_MS = 300;
const SCROLL_STEP_PX = 10;

function loadTouchMode(): TouchControlMode {
  try {
    const raw = window.localStorage.getItem(TOUCH_MODE_KEY);
    if (raw === "direct" || raw === "trackpad") return raw;
  } catch {
    // ignore storage errors
  }
  return "trackpad";
}

function haptic(ms = 12) {
  if (typeof navigator !== "undefined" && typeof navigator.vibrate === "function") {
    navigator.vibrate(ms);
  }
}

export function useTouchInput({
  activeDisplayId,
  connState,
  viewOnly,
  pointer,
  cancelAbsoluteMove,
  getStageRect: readStageRect,
  getFrame,
  remoteCursorLocked,
  getNormalizedVideoPoint,
  sendCtrl,
  sendInputRt,
  onThreeFingerTap,
}: UseTouchInputOptions) {
  const [touchMode, setTouchModeState] = useState<TouchControlMode>(loadTouchMode);
  const touchModeRef = useRef<TouchControlMode>(touchMode);
  touchModeRef.current = touchMode;

  const [viewport, setViewport] = useState<ViewportTransform>(IDENTITY_VIEWPORT);
  const viewportRef = useRef<ViewportTransform>(IDENTITY_VIEWPORT);
  viewportRef.current = viewport;

  const [cursorState, setLocalCursor] = useState({ visible: false, dragging: false });
  const cursorRef = useRef({ nx: 0.5, ny: 0.5 });
  const cursorElement = useRef<HTMLDivElement>(null);
  const lastPositionAt = useRef(-Infinity);
  // Only visibility and drag state change the markup. Move within the visible
  // video, avoiding a full stream page render on each touch sample.
  const paintCursor = useCallback((rect: VideoFrame, frame: VideoFrame) => {
    const { nx, ny } = cursorRef.current;
    const x = frame.left - rect.left + nx * Math.max(0, frame.width - 1);
    const y = frame.top - rect.top + ny * Math.max(0, frame.height - 1);
    if (cursorElement.current) {
      cursorElement.current.style.transform = `translate3d(${x}px, ${y}px, 0) scale(${1 / viewportRef.current.scale})`;
    }
    return { x, y };
  }, []);
  const reposition = useCallback(() => {
    const rect = readStageRect();
    if (rect) paintCursor(rect, getFrame() ?? rect);
  }, [readStageRect, getFrame, paintCursor]);

  const lockedRef = useRef(remoteCursorLocked);
  lockedRef.current = remoteCursorLocked;

  const momentumRafRef = useRef<number | null>(null);

  const setTouchMode = useCallback((next: TouchControlMode) => {
    touchModeRef.current = next;
    setTouchModeState(next);
    try {
      window.localStorage.setItem(TOUCH_MODE_KEY, next);
    } catch {
      // ignore
    }
    if (next === "direct") {
      setLocalCursor((prev) => ({ ...prev, visible: false, dragging: false }));
    }
  }, []);

  const resetViewport = useCallback(() => {
    viewportRef.current = IDENTITY_VIEWPORT;
    setViewport(IDENTITY_VIEWPORT);
  }, []);

  const stopMomentum = useCallback(() => {
    if (momentumRafRef.current !== null) {
      window.cancelAnimationFrame(momentumRafRef.current);
      momentumRafRef.current = null;
    }
  }, []);

  const savedViews = useRef(new Map<number, ViewportTransform>());
  useLayoutEffect(() => {
    const next = activeDisplayId == null ? IDENTITY_VIEWPORT : savedViews.current.get(activeDisplayId) ?? IDENTITY_VIEWPORT;
    viewportRef.current = next;
    setViewport(next);
    return () => {
      if (activeDisplayId != null) savedViews.current.set(activeDisplayId, viewportRef.current);
    };
  }, [activeDisplayId]);

  const stRef = useRef<TouchState>({
    mode: "none",
    startX: 0,
    startY: 0,
    lastX: 0,
    lastY: 0,
    lastMoveAt: 0,
    startAt: 0,
    fingerCount: 0,
    maxFingers: 0,
    relativeX: 0,
    relativeY: 0,
    scrollAccumX: 0,
    scrollAccumY: 0,
    scrollVelX: 0,
    scrollVelY: 0,
    pinchStartDist: 0,
    pinchStartScale: 1,
    longPressTimer: null,
    lastTapAt: 0,
    tapDragArmed: false,
  });

  const clearLongPress = useCallback(() => {
    if (stRef.current.longPressTimer !== null) {
      window.clearTimeout(stRef.current.longPressTimer);
      stRef.current.longPressTimer = null;
    }
  }, []);

  const sendCtrlRef = useRef(sendCtrl);
  sendCtrlRef.current = sendCtrl;
  const handleTouchCancel = useCallback(() => {
    const st = stRef.current;
    clearLongPress();
    stopMomentum();
    if (st.mode === "drag") {
      sendCtrlRef.current(JSON.stringify({ type: "mb", btn: 0, dn: false }));
      setLocalCursor((prev) => ({ ...prev, dragging: false }));
    }
    st.mode = "none";
    st.fingerCount = 0;
    st.maxFingers = 0;
    st.lastTapAt = 0;
    st.tapDragArmed = false;
  }, [clearLongPress, stopMomentum]);

  useEffect(() => {
    const onVisibilityChange = () => {
      if (document.hidden) handleTouchCancel();
    };
    window.addEventListener("blur", handleTouchCancel);
    document.addEventListener("visibilitychange", onVisibilityChange);
    return () => {
      window.removeEventListener("blur", handleTouchCancel);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      handleTouchCancel();
    };
  }, [handleTouchCancel]);

  useLayoutEffect(() => {
    // A tap or drag belongs to the display and input mode where it started.
    handleTouchCancel();
    if (remoteCursorLocked || viewOnly || connState !== "connected") {
      setLocalCursor(prev => prev.visible ? { visible: false, dragging: false } : prev);
    }
  }, [activeDisplayId, touchMode, remoteCursorLocked, viewOnly, connState, handleTouchCancel]);

  const getStageRect = () => {
    const rect = readStageRect();
    return rect ?? { left: 0, top: 0, width: window.innerWidth || 1, height: window.innerHeight || 1 };
  };

  // Convert screen clientX/Y into unzoomed video normalized point (accounting for viewport zoom/pan).
  const getZoomAwareVideoPoint = (clientX: number, clientY: number) => {
    const vp = viewportRef.current;
    if (vp.scale <= 1.001) {
      return getNormalizedVideoPoint(clientX, clientY);
    }
    const rect = getStageRect();
    const unzoomed = invertViewportPoint(vp, clientX - rect.left, clientY - rect.top);
    return getNormalizedVideoPoint(rect.left + unzoomed.x, rect.top + unzoomed.y);
  };

  const midpoint = (touches: ReactTouchEvent<HTMLDivElement>["touches"]) => {
    if (touches.length >= 2) {
      return {
        x: (touches[0].clientX + touches[1].clientX) / 2,
        y: (touches[0].clientY + touches[1].clientY) / 2,
      };
    }
    return { x: touches[0].clientX, y: touches[0].clientY };
  };

  const fingerDistance = (touches: ReactTouchEvent<HTMLDivElement>["touches"]) => {
    if (touches.length < 2) return 0;
    return Math.hypot(
      touches[0].clientX - touches[1].clientX,
      touches[0].clientY - touches[1].clientY,
    );
  };

  const emitWheelDelta = (dx: number, dy: number) => {
    const st = stRef.current;
    st.scrollAccumX += dx;
    st.scrollAccumY += dy;
    let wheelY = 0;
    let wheelX = 0;
    if (Math.abs(st.scrollAccumY) >= SCROLL_STEP_PX) {
      const steps = Math.trunc(st.scrollAccumY / SCROLL_STEP_PX);
      st.scrollAccumY -= steps * SCROLL_STEP_PX;
      wheelY = steps * 80;
    }
    if (Math.abs(st.scrollAccumX) >= SCROLL_STEP_PX) {
      const steps = Math.trunc(st.scrollAccumX / SCROLL_STEP_PX);
      st.scrollAccumX -= steps * SCROLL_STEP_PX;
      wheelX = -steps * 80;
    }
    if (wheelY !== 0 || wheelX !== 0) {
      sendInputRt(encodeMouseWheel(wheelX, wheelY));
    }
  };

  const startScrollMomentum = () => {
    stopMomentum();
    const st = stRef.current;
    let vx = st.scrollVelX;
    let vy = st.scrollVelY;
    if (Math.hypot(vx, vy) < 1.2) return;

    // Integrate decay over elapsed time so 120/144 Hz displays have the
    // same inertial scroll distance and duration as 60 Hz displays.
    let last = performance.now();
    const step = (now: number) => {
      const frames = Math.min(4, Math.max(0, now - last) * 0.06);
      last = now;
      const decay = 0.9 ** frames;
      const distance = 9 * (1 - decay);
      const x = vx * distance, y = vy * distance;
      vx *= decay;
      vy *= decay;
      if (Math.hypot(vx, vy) < 0.4) {
        momentumRafRef.current = null;
        return;
      }
      emitWheelDelta(x, y);
      momentumRafRef.current = window.requestAnimationFrame(step);
    };
    momentumRafRef.current = window.requestAnimationFrame(step);
  };

  const handleTouchStart = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected" || e.touches.length === 0) return;
    const st = stRef.current;
    clearLongPress();
    stopMomentum();

    cancelAbsoluteMove();
    lastPositionAt.current = -Infinity;
    if (viewOnly && e.touches.length !== 2) {
      st.mode = "none";
      return;
    }

    const now = performance.now();
    const pt = midpoint(e.touches);
    st.fingerCount = e.touches.length;
    st.maxFingers = Math.max(st.maxFingers, e.touches.length);

    if (e.touches.length >= 3) {
      if (st.mode === "drag") {
        sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false }));
        setLocalCursor((prev) => ({ ...prev, dragging: false }));
      }
      st.mode = "three_finger";
      st.startAt = now;
      return;
    }

    if (e.touches.length === 2) {
      if (st.mode === "drag") {
        sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false }));
        setLocalCursor((prev) => ({ ...prev, dragging: false }));
      }
      st.mode = viewOnly ? "pinch" : "pending";
      st.tapDragArmed = false;
      st.lastTapAt = 0;
      st.startX = pt.x;
      st.startY = pt.y;
      st.lastX = pt.x;
      st.lastY = pt.y;
      st.lastMoveAt = now;
      st.scrollAccumX = 0;
      st.scrollAccumY = 0;
      st.scrollVelX = 0;
      st.scrollVelY = 0;
      st.startAt = now;
      st.pinchStartDist = fingerDistance(e.touches);
      st.pinchStartScale = viewportRef.current.scale;
      return;
    }

    // Single finger down
    st.mode = "pending";
    st.startX = pt.x;
    st.startY = pt.y;
    st.lastX = pt.x;
    st.lastY = pt.y;
    st.lastMoveAt = now;
    st.startAt = now;
    st.maxFingers = 1;
    st.relativeX = st.relativeY = 0;
    st.scrollAccumX = 0;
    st.scrollAccumY = 0;
    st.tapDragArmed = touchModeRef.current === "trackpad" && !lockedRef.current && st.lastTapAt > 0 && now - st.lastTapAt <= DOUBLE_TAP_WINDOW_MS;

    if (touchModeRef.current === "direct" && !lockedRef.current) {
      const norm = getZoomAwareVideoPoint(pt.x, pt.y);
      sendInputRt(pointer.move(norm.x, norm.y));
    } else if (!lockedRef.current && !cursorState.visible) {
      setLocalCursor((prev) => ({ ...prev, visible: true }));
    }

    st.longPressTimer = window.setTimeout(() => {
      if (stRef.current.mode === "pending" && stRef.current.fingerCount === 1 && !lockedRef.current) {
        stRef.current.mode = "longpress";
        const p =
          touchModeRef.current === "trackpad"
            ? { x: cursorRef.current.nx, y: cursorRef.current.ny }
            : getZoomAwareVideoPoint(stRef.current.startX, stRef.current.startY);
        sendCtrl(pointer.button(2, true, p.x, p.y));
        sendCtrl(pointer.button(2, false, p.x, p.y));
        haptic(15);
      }
    }, LONG_PRESS_MS);
  };

  const handleTouchMove = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected" || e.touches.length === 0) return;
    const st = stRef.current;
    if (viewOnly && (e.touches.length !== 2 || st.mode !== "pinch")) return;
    const now = performance.now();
    const dtMs = Math.max(4, now - st.lastMoveAt);
    const pt = midpoint(e.touches);

    if (e.touches.length >= 3 || st.mode === "three_finger") return;

    if (e.touches.length === 2) {
      clearLongPress();
      const pending = st.mode === "pending";
      const dx = pt.x - (pending ? st.startX : st.lastX);
      const dy = pt.y - (pending ? st.startY : st.lastY);
      st.lastX = pt.x;
      st.lastY = pt.y;
      st.lastMoveAt = now;

      const curDist = fingerDistance(e.touches);
      const pinchDelta = Math.abs(curDist - st.pinchStartDist);
      const totalMove = Math.hypot(pt.x - st.startX, pt.y - st.startY);

      // Decide between pinch-to-zoom and 2-finger scroll
      if (st.mode === "pending") {
        if (pinchDelta >= 14) {
          st.mode = "pinch";
        } else if (totalMove >= 10) {
          st.mode = "scroll";
        }
      }

      if (st.mode === "pinch" && st.pinchStartDist > 0) {
        const rect = getStageRect();
        const nextScale = st.pinchStartScale * (curDist / st.pinchStartDist);
        const nextVp = zoomAroundPoint(
          viewportRef.current,
          nextScale,
          pt.x - rect.left,
          pt.y - rect.top,
          dx,
          dy,
          rect.width,
          rect.height,
        );
        viewportRef.current = nextVp;
        setViewport(nextVp);
        return;
      }

      if (st.mode === "scroll") {
        const perFrame = 1000 / (60 * (pending ? Math.max(4, now - st.startAt) : dtMs));
        st.scrollVelX = dx * perFrame;
        st.scrollVelY = dy * perFrame;
        emitWheelDelta(dx, dy);
      }
      return;
    }

    moveFinger(pt, now);
  };

  const moveFinger = (pt: { x: number; y: number }, now: number) => {
    const st = stRef.current;
    // The remaining finger of a two-finger tap must never start a drag.
    if (st.maxFingers > 1 || st.mode === "none" || st.mode === "longpress" || st.mode === "scroll" || st.mode === "pinch") return;

    // Preserve the initial displacement when crossing the tap threshold.
    const pending = st.mode === "pending";
    const rawDx = pt.x - (pending ? st.startX : st.lastX);
    const rawDy = pt.y - (pending ? st.startY : st.lastY);
    const moveMs = Math.max(4, now - (pending ? st.startAt : st.lastMoveAt));
    st.lastX = pt.x;
    st.lastY = pt.y;
    st.lastMoveAt = now;

    // 3D locked smart-mouse camera mode: pure relative mouse deltas
    if (lockedRef.current) {
      if (st.mode === "pending" && Math.hypot(pt.x - st.startX, pt.y - st.startY) >= 3) {
        clearLongPress();
        st.mode = "move";
      }
      if (st.mode === "move") {
        const accel = applyTrackpadAcceleration(rawDx, rawDy, moveMs, 1.15);
        st.relativeX += accel.dx;
        st.relativeY += accel.dy;
        const dx = Math.round(st.relativeX), dy = Math.round(st.relativeY);
        if (dx || dy) {
          st.relativeX -= dx;
          st.relativeY -= dy;
          sendInputRt(encodeMouseRel(dx, dy));
        }
      }
      return;
    }

    // Direct touch mode
    if (touchModeRef.current === "direct") {
      const dist = Math.hypot(pt.x - st.startX, pt.y - st.startY);
      if (st.mode === "pending" && dist >= MOVE_THRESHOLD_PX) {
        clearLongPress();
        st.mode = "drag";
        const startNorm = getZoomAwareVideoPoint(st.startX, st.startY);
        sendCtrl(pointer.button(0, true, startNorm.x, startNorm.y));
      }
      if (st.mode === "drag") {
        const norm = getZoomAwareVideoPoint(pt.x, pt.y);
        sendInputRt(pointer.move(norm.x, norm.y));
      }
      return;
    }

    // Trackpad mode (default)
    const dist = Math.hypot(pt.x - st.startX, pt.y - st.startY);
    if (st.mode === "pending" && dist >= 4) {
      clearLongPress();
      if (st.tapDragArmed) {
        st.mode = "drag";
        const cur = cursorRef.current;
        sendCtrl(pointer.button(0, true, cur.nx, cur.ny));
        setLocalCursor((prev) => ({ ...prev, visible: true, dragging: true }));
        haptic(10);
      } else {
        st.mode = "move";
      }
    }

    if (st.mode === "move" || st.mode === "drag") {
      const rect = getStageRect();
      const accel = applyTrackpadAcceleration(rawDx, rawDy, moveMs, 1.0);
      const scale = Math.max(1, viewportRef.current.scale);
      const frame = getFrame() ?? rect;
      const dnx = accel.dx / (Math.max(1, frame.width - 1) * scale);
      const dny = accel.dy / (Math.max(1, frame.height - 1) * scale);
      const nextNx = Math.min(1, Math.max(0, cursorRef.current.nx + dnx));
      const nextNy = Math.min(1, Math.max(0, cursorRef.current.ny + dny));

      // A finger can keep sliding far beyond the video edge. Refresh an
      // unchanged position occasionally in case an unordered packet was lost.
      const changed = cursorRef.current.nx !== nextNx || cursorRef.current.ny !== nextNy;
      if (changed || now - lastPositionAt.current >= 80) {
        cursorRef.current.nx = nextNx;
        cursorRef.current.ny = nextNy;
        lastPositionAt.current = sendInputRt(pointer.move(nextNx, nextNy)) ? now : -Infinity;
      }
      if (!changed && scale === 1) return;
      const point = paintCursor(rect, frame);

      // Auto-pan zoomed viewport when cursor approaches edge
      if (scale > 1.01) {
        const panned = computeAutoPan(
          viewportRef.current,
          point.x,
          point.y,
          rect.width,
          rect.height,
        );
        if (panned !== viewportRef.current) {
          viewportRef.current = panned;
          setViewport(panned);
        }
      }
    }
  };

  const handleTouchEnd = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected") return;
    const st = stRef.current;
    clearLongPress();

    if (viewOnly) {
      st.mode = "none";
      st.fingerCount = 0;
      return;
    }

    if (e.touches.length > 0) {
      st.fingerCount = e.touches.length;
      if (st.mode === "pinch" && e.touches.length === 1) {
        // Prevent accidental jump after lifting one finger from a pinch
        st.mode = "longpress";
      }
      return;
    }

    const now = performance.now();
    // A flick can finish between browser samples. Consume its final
    // position before choosing tap vs drag and sending the reliable up.
    const end = e.changedTouches?.[0];
    if (end && st.maxFingers === 1 && (end.clientX !== st.lastX || end.clientY !== st.lastY)) {
      moveFinger({ x: end.clientX, y: end.clientY }, now);
    }
    const elapsed = now - st.startAt;

    if (st.mode === "three_finger" && elapsed <= 350) {
      onThreeFingerTap?.();
      haptic(10);
    } else if (st.mode === "scroll") {
      startScrollMomentum();
    } else if (st.mode === "drag") {
      const p =
        touchModeRef.current === "trackpad"
          ? { x: cursorRef.current.nx, y: cursorRef.current.ny }
          : getZoomAwareVideoPoint(st.lastX, st.lastY);
      sendCtrl(pointer.button(0, false, p.x, p.y));
      if (touchModeRef.current === "trackpad") {
        setLocalCursor((prev) => ({ ...prev, dragging: false }));
      }
    } else if (st.mode === "pending" && elapsed <= TAP_MAX_MS) {
      const btn = st.maxFingers >= 2 ? 2 : 0;
      if (lockedRef.current) {
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: true }));
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: false }));
      } else {
        const p =
          touchModeRef.current === "trackpad"
            ? { x: cursorRef.current.nx, y: cursorRef.current.ny }
            : getZoomAwareVideoPoint(st.startX, st.startY);
        sendCtrl(pointer.button(btn, true, p.x, p.y));
        sendCtrl(pointer.button(btn, false, p.x, p.y));
        if (btn === 0 && touchModeRef.current === "trackpad") {
          st.lastTapAt = now;
        }
      }
      if (btn === 2) haptic(12);
    }

    st.mode = "none";
    st.fingerCount = 0;
    st.maxFingers = 0;
    st.tapDragArmed = false;
  };

  return {
    touchMode,
    setTouchMode,
    viewport,
    resetViewport,
    localCursor: { ...cursorState, element: cursorElement, reposition },
    handleTouchStart,
    handleTouchMove,
    handleTouchEnd,
    handleTouchCancel,
    touchInputIsIdle: () => stRef.current.mode === "none" && momentumRafRef.current == null,
  };
}
