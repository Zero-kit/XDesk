import { RefObject, TouchEvent as ReactTouchEvent, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { encodeMouseAbs, encodeMouseRel, encodeMouseWheel } from "../lib/inputBinary";
import {
  IDENTITY_VIEWPORT,
  TouchControlMode,
  ViewportTransform,
  applyTrackpadAcceleration,
  computeAutoPan,
  invertViewportPoint,
  zoomAroundPoint,
} from "../lib/touchMath";

export interface LocalTouchCursor {
  nx: number;
  ny: number;
  visible: boolean;
  dragging: boolean;
}

interface UseTouchInputOptions {
  activeDisplayId: number | null;
  connState: "connecting" | "connected" | "error";
  viewOnly: boolean;
  stageRef: RefObject<HTMLDivElement | null>;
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
  stageRef,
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

  const [localCursor, setLocalCursor] = useState<LocalTouchCursor>({
    nx: 0.5,
    ny: 0.5,
    visible: false,
    dragging: false,
  });
  const cursorRef = useRef<LocalTouchCursor>(localCursor);
  cursorRef.current = localCursor;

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
    stopMomentum();
    const next = activeDisplayId == null ? IDENTITY_VIEWPORT : savedViews.current.get(activeDisplayId) ?? IDENTITY_VIEWPORT;
    viewportRef.current = next;
    setViewport(next);
    return () => {
      if (activeDisplayId != null) savedViews.current.set(activeDisplayId, viewportRef.current);
    };
  }, [activeDisplayId, stopMomentum]);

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

  useEffect(() => {
    return () => {
      clearLongPress();
      stopMomentum();
    };
  }, [clearLongPress, stopMomentum]);

  // Hide local trackpad cursor automatically when remote enters 3D locked state.
  useEffect(() => {
    if (remoteCursorLocked && cursorRef.current.visible) {
      setLocalCursor((prev) => ({ ...prev, visible: false, dragging: false }));
    }
  }, [remoteCursorLocked]);

  const getStageRect = () => {
    const rect = stageRef.current?.getBoundingClientRect();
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

    const step = () => {
      vx *= 0.9;
      vy *= 0.9;
      if (Math.hypot(vx, vy) < 0.4) {
        momentumRafRef.current = null;
        return;
      }
      emitWheelDelta(vx, vy);
      momentumRafRef.current = window.requestAnimationFrame(step);
    };
    momentumRafRef.current = window.requestAnimationFrame(step);
  };

  const handleTouchStart = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected" || e.touches.length === 0) return;
    const st = stRef.current;
    clearLongPress();
    stopMomentum();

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
      st.startX = pt.x;
      st.startY = pt.y;
      st.lastX = pt.x;
      st.lastY = pt.y;
      st.lastMoveAt = now;
      st.scrollAccumX = 0;
      st.scrollAccumY = 0;
      st.scrollVelX = 0;
      st.scrollVelY = 0;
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
    st.scrollAccumX = 0;
    st.scrollAccumY = 0;
    st.tapDragArmed = touchModeRef.current === "trackpad" && !lockedRef.current && now - st.lastTapAt <= DOUBLE_TAP_WINDOW_MS;

    if (touchModeRef.current === "direct" && !lockedRef.current) {
      const norm = getZoomAwareVideoPoint(pt.x, pt.y);
      sendInputRt(encodeMouseAbs(norm.x, norm.y));
    } else if (!lockedRef.current && !cursorRef.current.visible) {
      setLocalCursor((prev) => ({ ...prev, visible: true }));
    }

    st.longPressTimer = window.setTimeout(() => {
      if (stRef.current.mode === "pending" && stRef.current.fingerCount === 1 && !lockedRef.current) {
        stRef.current.mode = "longpress";
        const p =
          touchModeRef.current === "trackpad"
            ? { x: cursorRef.current.nx, y: cursorRef.current.ny }
            : getZoomAwareVideoPoint(stRef.current.startX, stRef.current.startY);
        sendCtrl(JSON.stringify({ type: "mb", btn: 2, dn: true, has_xy: true, x: p.x, y: p.y }));
        sendCtrl(JSON.stringify({ type: "mb", btn: 2, dn: false, has_xy: true, x: p.x, y: p.y }));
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
      const dx = pt.x - st.lastX;
      const dy = pt.y - st.lastY;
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
        st.scrollVelX = dx;
        st.scrollVelY = dy;
        emitWheelDelta(dx, dy);
      }
      return;
    }

    // Single finger move
    if (st.mode === "longpress" || st.mode === "scroll" || st.mode === "pinch") return;

    const rawDx = pt.x - st.lastX;
    const rawDy = pt.y - st.lastY;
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
        const accel = applyTrackpadAcceleration(rawDx, rawDy, dtMs, 1.15);
        sendInputRt(encodeMouseRel(accel.dx, accel.dy));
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
        sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: true, has_xy: true, x: startNorm.x, y: startNorm.y }));
      }
      if (st.mode === "drag") {
        const norm = getZoomAwareVideoPoint(pt.x, pt.y);
        sendInputRt(encodeMouseAbs(norm.x, norm.y));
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
        sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: true, has_xy: true, x: cur.nx, y: cur.ny }));
        setLocalCursor((prev) => ({ ...prev, visible: true, dragging: true }));
        haptic(10);
      } else {
        st.mode = "move";
      }
    }

    if (st.mode === "move" || st.mode === "drag") {
      const rect = getStageRect();
      const accel = applyTrackpadAcceleration(rawDx, rawDy, dtMs, 1.0);
      const scale = Math.max(1, viewportRef.current.scale);
      const dnx = accel.dx / (rect.width * scale);
      const dny = accel.dy / (rect.height * scale);
      const nextNx = Math.min(1, Math.max(0, cursorRef.current.nx + dnx));
      const nextNy = Math.min(1, Math.max(0, cursorRef.current.ny + dny));

      const nextCursor: LocalTouchCursor = {
        nx: nextNx,
        ny: nextNy,
        visible: true,
        dragging: st.mode === "drag",
      };
      cursorRef.current = nextCursor;
      setLocalCursor(nextCursor);
      sendInputRt(encodeMouseAbs(nextNx, nextNy));

      // Auto-pan zoomed viewport when cursor approaches edge
      if (scale > 1.01) {
        const panned = computeAutoPan(
          viewportRef.current,
          nextNx * rect.width,
          nextNy * rect.height,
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
      sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false, has_xy: true, x: p.x, y: p.y }));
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
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: true, has_xy: true, x: p.x, y: p.y }));
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: false, has_xy: true, x: p.x, y: p.y }));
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

  const handleTouchCancel = () => {
    const st = stRef.current;
    clearLongPress();
    stopMomentum();
    if (st.mode === "drag") {
      sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false }));
      setLocalCursor((prev) => ({ ...prev, dragging: false }));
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
    localCursor,
    handleTouchStart,
    handleTouchMove,
    handleTouchEnd,
    handleTouchCancel,
    touchInputIsIdle: () => stRef.current.mode === "none" && momentumRafRef.current == null,
  };
}
