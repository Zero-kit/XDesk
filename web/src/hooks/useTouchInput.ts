import { TouchEvent as ReactTouchEvent, useEffect, useRef } from "react";
import { encodeMouseAbs, encodeMouseWheel } from "../lib/inputBinary";

interface UseTouchInputOptions {
  connState: "connecting" | "connected" | "error";
  getNormalizedVideoPoint: (clientX: number, clientY: number) => { x: number; y: number };
  sendCtrl: (jsonText: string) => boolean;
  sendInputRt: (payload: Uint8Array) => boolean;
}

interface TouchState {
  mode: "none" | "pending" | "drag" | "scroll" | "longpress";
  startX: number;
  startY: number;
  lastX: number;
  lastY: number;
  startAt: number;
  fingerCount: number;
  maxFingers: number;
  scrollAccumX: number;
  scrollAccumY: number;
  longPressTimer: number | null;
}

const MOVE_THRESHOLD_PX = 10;
const LONG_PRESS_MS = 450;
const TAP_MAX_MS = 320;
const SCROLL_STEP_PX = 14;

export function useTouchInput({
  connState,
  getNormalizedVideoPoint,
  sendCtrl,
  sendInputRt,
}: UseTouchInputOptions) {
  const stRef = useRef<TouchState>({
    mode: "none",
    startX: 0,
    startY: 0,
    lastX: 0,
    lastY: 0,
    startAt: 0,
    fingerCount: 0,
    maxFingers: 0,
    scrollAccumX: 0,
    scrollAccumY: 0,
    longPressTimer: null,
  });

  const clearLongPress = () => {
    if (stRef.current.longPressTimer !== null) {
      window.clearTimeout(stRef.current.longPressTimer);
      stRef.current.longPressTimer = null;
    }
  };

  useEffect(() => clearLongPress, []);

  const midpoint = (touches: ReactTouchEvent<HTMLDivElement>["touches"]) => {
    if (touches.length >= 2) {
      return {
        x: (touches[0].clientX + touches[1].clientX) / 2,
        y: (touches[0].clientY + touches[1].clientY) / 2,
      };
    }
    return { x: touches[0].clientX, y: touches[0].clientY };
  };

  const handleTouchStart = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected" || e.touches.length === 0) return;
    const st = stRef.current;
    clearLongPress();

    const pt = midpoint(e.touches);
    st.fingerCount = e.touches.length;
    st.maxFingers = Math.max(st.maxFingers, e.touches.length);

    if (e.touches.length === 1) {
      st.mode = "pending";
      st.startX = pt.x;
      st.startY = pt.y;
      st.lastX = pt.x;
      st.lastY = pt.y;
      st.startAt = performance.now();
      st.maxFingers = 1;
      st.scrollAccumX = 0;
      st.scrollAccumY = 0;

      const norm = getNormalizedVideoPoint(pt.x, pt.y);
      sendInputRt(encodeMouseAbs(norm.x, norm.y));

      st.longPressTimer = window.setTimeout(() => {
        if (stRef.current.mode === "pending" && stRef.current.fingerCount === 1) {
          stRef.current.mode = "longpress";
          const p = getNormalizedVideoPoint(stRef.current.startX, stRef.current.startY);
          sendCtrl(JSON.stringify({ type: "mb", btn: 2, dn: true, has_xy: true, x: p.x, y: p.y }));
          sendCtrl(JSON.stringify({ type: "mb", btn: 2, dn: false, has_xy: true, x: p.x, y: p.y }));
          if (typeof navigator.vibrate === "function") {
            navigator.vibrate(15);
          }
        }
      }, LONG_PRESS_MS);
    } else if (e.touches.length === 2) {
      if (st.mode === "drag") {
        sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false }));
      }
      st.mode = "pending";
      st.startX = pt.x;
      st.startY = pt.y;
      st.lastX = pt.x;
      st.lastY = pt.y;
      st.scrollAccumX = 0;
      st.scrollAccumY = 0;
    }
  };

  const handleTouchMove = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected" || e.touches.length === 0) return;
    const st = stRef.current;
    const pt = midpoint(e.touches);

    if (e.touches.length >= 2) {
      clearLongPress();
      const dx = pt.x - st.lastX;
      const dy = pt.y - st.lastY;
      st.lastX = pt.x;
      st.lastY = pt.y;

      const totalDist = Math.hypot(pt.x - st.startX, pt.y - st.startY);
      if (st.mode !== "scroll" && totalDist >= 8) {
        st.mode = "scroll";
      }
      if (st.mode === "scroll") {
        st.scrollAccumX += dx;
        st.scrollAccumY += dy;
        let wheelY = 0;
        let wheelX = 0;
        if (Math.abs(st.scrollAccumY) >= SCROLL_STEP_PX) {
          const steps = Math.trunc(st.scrollAccumY / SCROLL_STEP_PX);
          st.scrollAccumY -= steps * SCROLL_STEP_PX;
          wheelY = steps * 120;
        }
        if (Math.abs(st.scrollAccumX) >= SCROLL_STEP_PX) {
          const steps = Math.trunc(st.scrollAccumX / SCROLL_STEP_PX);
          st.scrollAccumX -= steps * SCROLL_STEP_PX;
          wheelX = -steps * 120;
        }
        if (wheelY !== 0 || wheelX !== 0) {
          sendInputRt(encodeMouseWheel(wheelX, wheelY));
        }
      }
      return;
    }

    // Single finger move
    if (st.mode === "longpress" || st.mode === "scroll") return;
    const dist = Math.hypot(pt.x - st.startX, pt.y - st.startY);
    if (st.mode === "pending" && dist >= MOVE_THRESHOLD_PX) {
      clearLongPress();
      st.mode = "drag";
      const startNorm = getNormalizedVideoPoint(st.startX, st.startY);
      sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: true, has_xy: true, x: startNorm.x, y: startNorm.y }));
    }
    if (st.mode === "drag") {
      const norm = getNormalizedVideoPoint(pt.x, pt.y);
      sendInputRt(encodeMouseAbs(norm.x, norm.y));
    }
    st.lastX = pt.x;
    st.lastY = pt.y;
  };

  const handleTouchEnd = (e: ReactTouchEvent<HTMLDivElement>) => {
    if (connState !== "connected") return;
    const st = stRef.current;
    clearLongPress();

    if (e.touches.length > 0) {
      st.fingerCount = e.touches.length;
      return;
    }

    const elapsed = performance.now() - st.startAt;
    if (st.mode === "drag") {
      const norm = getNormalizedVideoPoint(st.lastX, st.lastY);
      sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false, has_xy: true, x: norm.x, y: norm.y }));
    } else if (st.mode === "pending" && elapsed <= TAP_MAX_MS) {
      const norm = getNormalizedVideoPoint(st.startX, st.startY);
      const btn = st.maxFingers >= 2 ? 2 : 0;
      sendCtrl(JSON.stringify({ type: "mb", btn, dn: true, has_xy: true, x: norm.x, y: norm.y }));
      sendCtrl(JSON.stringify({ type: "mb", btn, dn: false, has_xy: true, x: norm.x, y: norm.y }));
    }

    st.mode = "none";
    st.fingerCount = 0;
    st.maxFingers = 0;
  };

  const handleTouchCancel = () => {
    const st = stRef.current;
    clearLongPress();
    if (st.mode === "drag") {
      sendCtrl(JSON.stringify({ type: "mb", btn: 0, dn: false }));
    }
    st.mode = "none";
    st.fingerCount = 0;
    st.maxFingers = 0;
  };

  return {
    handleTouchStart,
    handleTouchMove,
    handleTouchEnd,
    handleTouchCancel,
  };
}
