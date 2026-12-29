import { Dispatch, MouseEvent as ReactMouseEvent, MutableRefObject, SetStateAction, useCallback, useEffect, useRef, useState, WheelEvent as ReactWheelEvent } from "react";
import { type GamepadSample, AbsolutePointer, encodeMouseRel, WheelAccumulator } from "../lib/inputBinary";
import { unlockPoint, visibleFrame } from "../lib/videoPointer";
import { GamepadReports } from "../lib/gamepadReports";
import { domCodeToWindowsVK } from "../lib/keycodes";
import { shouldSwapCmdCtrl } from "../lib/deviceOs";
import { isApplePlatform, ClientMode, invokeTauri } from "../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { VideoWatch } from "../lib/videoWatch";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";
import { useStreamPaste } from "./useStreamPaste";

interface UseStreamInputOptions {
  viewOnly: boolean;
  activeDisplayId: number | null;
  fastPointer: () => boolean;
  inputBuffered: () => number;
  mode: ClientMode;
  deviceOs?: string;
  connState: "connecting" | "connected" | "error";
  prefs: ControllerPreferences;
  clipMode: string;
  autoClip: boolean;
  smartMouse: SmartMouseMode;
  smartMouseRef: MutableRefObject<SmartMouseMode>;
  setPointerLocked: Dispatch<SetStateAction<boolean>>;
  setNeedsLockGesture: Dispatch<SetStateAction<boolean>>;
  remoteCursorLockedRef: MutableRefObject<boolean>;
  stageRef: MutableRefObject<HTMLDivElement | null>;
  videoRef: MutableRefObject<HTMLVideoElement | null>;
  canvasRef: MutableRefObject<HTMLCanvasElement | null>;
  transportModeRef: MutableRefObject<"p2p" | "ws-relay">;
  videoRotationRef: MutableRefObject<number>;
  watchRef: MutableRefObject<VideoWatch>;
  pendingClipRef: MutableRefObject<string>;
  lastSyncedClipRef: MutableRefObject<string>;
  sendCtrl: (message: string | Uint8Array) => boolean;
  sendInputRt: (payload: Uint8Array) => boolean;
  receiveClipboard: (text: string) => Promise<void>;
  showToast: (message: string) => void;
  setHudCollapsed: Dispatch<SetStateAction<boolean>>;
  setShowMetrics: Dispatch<SetStateAction<boolean>>;
}

export function useStreamInput({
  viewOnly,
  activeDisplayId,
  fastPointer,
  inputBuffered,
  mode,
  deviceOs,
  connState,
  prefs,
  clipMode,
  autoClip,
  smartMouse,
  smartMouseRef,
  setPointerLocked,
  setNeedsLockGesture,
  remoteCursorLockedRef,
  stageRef,
  videoRef,
  canvasRef,
  transportModeRef,
  videoRotationRef,
  watchRef,
  pendingClipRef,
  lastSyncedClipRef,
  sendCtrl,
  sendInputRt,
  receiveClipboard,
  showToast,
  setHudCollapsed,
  setShowMetrics,
}: UseStreamInputOptions) {
  const relAccumRef = useRef({ dx: 0, dy: 0, timer: 0, lastSent: -Infinity });
  const relFracRef = useRef<{ dx: number; dy: number }>({ dx: 0, dy: 0 });
  const lockEnteredAtRef = useRef<number>(0);
  const [pointer] = useState(() => new AbsolutePointer());
  const [wheel] = useState(() => new WheelAccumulator());
  const absMoveRef = useRef({ x: 0, y: 0, timer: 0, lastSent: -Infinity, deferredAt: -Infinity });
  const cancelAbsoluteMove = () => {
    const move = absMoveRef.current;
    if (move.timer) window.clearTimeout(move.timer);
    move.timer = 0;
    move.lastSent = move.deferredAt = -Infinity;
  };
  const releaseControls = useRef<(resetHost?: boolean) => void>();
  const [reports] = useState(() => new GamepadReports());
  const releaseGamepads = useRef<() => void>();
  // Release the VK that was sent on keydown even if the keyboard mapping
  // or the focused element changes before keyup.
  const [pressedKeys] = useState(() => new Map<string, number>());
  const paste = useStreamPaste(sendCtrl, showToast, pressedKeys, lastSyncedClipRef);
  const pressedButtonsRef = useRef<Set<number>>(new Set());
  const cachedRectRef = useRef<{ el: HTMLElement | null; rect: DOMRect | null }>({ el: null, rect: null });

  useEffect(() => {
    const invalidateRect = () => {
      cachedRectRef.current.rect = null;
    };
    window.addEventListener("resize", invalidateRect);
    document.addEventListener("fullscreenchange", invalidateRect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(invalidateRect);
      if (stageRef.current) ro.observe(stageRef.current);
    }
    return () => {
      window.removeEventListener("resize", invalidateRect);
      document.removeEventListener("fullscreenchange", invalidateRect);
      ro?.disconnect();
      if (relAccumRef.current.timer) {
        window.clearTimeout(relAccumRef.current.timer);
        relAccumRef.current.timer = 0;
      }
      cancelAbsoluteMove();
    };
  }, []);

  const getStageRect = useCallback(() => {
    const el = stageRef.current;
    if (!el) return;
    const cache = cachedRectRef.current;
    if (cache.el !== el || !cache.rect) {
      cache.rect = el.getBoundingClientRect();
      cache.el = el;
    }
    return cache.rect;
  }, [stageRef]);

  const getFrame = useCallback((fresh = false) => {
    const relay = transportModeRef.current === "ws-relay";
    const video = videoRef.current;
    const canvas = canvasRef.current;
    // Touch input already inverts viewport zoom. Only a native warp needs the transformed media box.
    const rect = fresh ? (relay ? canvas : video)?.getBoundingClientRect() : getStageRect();
    if (!rect) return;
    return visibleFrame(rect, relay ? canvas?.width || 0 : video?.videoWidth || 0,
      relay ? canvas?.height || 0 : video?.videoHeight || 0, videoRotationRef.current);
  }, [getStageRect, transportModeRef, videoRef, canvasRef, videoRotationRef]);
  const cancelRelativeMove = () => {
    wheel.clear();
    const pending = relAccumRef.current;
    if (pending.timer) window.clearTimeout(pending.timer);
    pending.timer = pending.dx = pending.dy = 0;
    pending.lastSent = -Infinity;
    relFracRef.current.dx = relFracRef.current.dy = 0;
  };
  // A warm fallback can change channels without changing connState.
  // Check both new input and outstanding timer callbacks so neither an
  // old position nor fractional deltas carry over to the replacement.
  const motionRoute = useRef(transportModeRef.current);
  const syncMotionRoute = () => {
    if (motionRoute.current === transportModeRef.current) return true;
    motionRoute.current = transportModeRef.current;
    cancelAbsoluteMove();
    cancelRelativeMove();
    return false;
  };
  const wantsLock = useRef(false);
  const applyPointerLock = async (shouldLock: boolean, x?: unknown, y?: unknown) => {
    const stage = stageRef.current;
    const navKb = (navigator as Navigator & { keyboard?: { lock: () => Promise<void>; unlock?: () => void } }).keyboard;
    wantsLock.current = shouldLock && !viewOnly && connState === "connected" && typeof stage?.requestPointerLock === "function";
    if (!wantsLock.current) {
      cancelRelativeMove();
      setNeedsLockGesture(false);
      const locked = !!stage && document.pointerLockElement === stage;
      if (locked) document.exitPointerLock();
      navKb?.unlock?.();
      if (locked && mode === "desktop" && !viewOnly && smartMouseRef.current === "auto" &&
          !document.hidden && document.hasFocus()) {
        const point = unlockPoint(getFrame(true), x, y);
        if (point) void invokeTauri("align_stream_cursor", point);
      }
      return;
    }
    // The host is already in camera mode, even while the browser waits for a gesture.
    cancelAbsoluteMove();
    if (!stage || document.pointerLockElement === stage) {
      setNeedsLockGesture(false);
      return;
    }
    try {
      try {
        await stage.requestPointerLock({ unadjustedMovement: prefs.unadjustedMovement } as PointerLockOptions);
      } catch {
        if (!wantsLock.current) return;
        await stage.requestPointerLock();
      }
      if (!wantsLock.current) return;
      setNeedsLockGesture(false);
      if (mode === "web" && prefs.keyboardLock) await navKb?.lock().catch(() => {});
    } catch {
      setNeedsLockGesture(wantsLock.current);
    }
  };

  // A delayed move, drag or paste belongs only to its original display.
  const applyLatestPointerLock = useRef(applyPointerLock);
  useIsomorphicLayoutEffect(() => { applyLatestPointerLock.current = applyPointerLock; });

  useIsomorphicLayoutEffect(() => {
    if (viewOnly || connState !== "connected") return;
    return () => {
      wantsLock.current = false;
      releaseControls.current?.(false);
    };
  }, [connState, viewOnly, activeDisplayId]);

  // Install the current keyboard handler before a ready frame can be painted.
  useIsomorphicLayoutEffect(() => {
    const onLockChange = () => {
      const locked = !!stageRef.current && document.pointerLockElement === stageRef.current;
      if (locked && (viewOnly || !wantsLock.current)) {
        void applyLatestPointerLock.current(false);
        setPointerLocked(false);
        return;
      }
      if (!locked) {
        cancelRelativeMove();
        if (wantsLock.current) {
          releaseControls.current?.(false);
          setNeedsLockGesture(true);
        }
        if (!document.fullscreenElement) (navigator as Navigator & { keyboard?: { unlock: () => void } }).keyboard?.unlock();
      }
      setPointerLocked(locked);
      if (locked) {
        cancelAbsoluteMove();
        lockEnteredAtRef.current = performance.now();
        relFracRef.current.dx = 0;
        relFracRef.current.dy = 0;
        setNeedsLockGesture(false);
      }
    };
    const swapCmdCtrl = shouldSwapCmdCtrl(prefs.cmdCtrlSwap, isApplePlatform(), deviceOs);
    let inputGeneration = 0;
    const keyValue = (code: string) => {
      let mappedCode = code;
      if (swapCmdCtrl) {
        if (code === "MetaLeft") mappedCode = "ControlLeft";
        else if (code === "MetaRight") mappedCode = "ControlRight";
        else if (code === "ControlLeft") mappedCode = "MetaLeft";
        else if (code === "ControlRight") mappedCode = "MetaRight";
      }
      return pressedKeys.get(code) ?? domCodeToWindowsVK(mappedCode);
    };
    const sendKey = (code: string, down: boolean) => {
      const vk = keyValue(code);
      if (vk > 0) {
        if (!down && !pressedKeys.delete(code)) {
          // A local dialog may have consumed the matching keydown.
          return;
        }
        // A failed repeat still needs the keyup for the original press.
        if (sendCtrl(JSON.stringify({ type: "key", vk, down })) && down) pressedKeys.set(code, vk);
      }
    };
    const releaseAllInputs = (resetHost = true) => {
      inputGeneration++;
      paste.cancel();
      releaseGamepads.current?.();
      for (const vk of pressedKeys.values()) {
        sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
      }
      pressedKeys.clear();
      for (const btn of pressedButtonsRef.current) {
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: false }));
      }
      pressedButtonsRef.current.clear();
      cancelAbsoluteMove();
      cancelRelativeMove();
      if (resetHost) sendCtrl(JSON.stringify({ type: "input.reset" }));
    };
    releaseControls.current = releaseAllInputs;
    const isLocalEditableTarget = (target: EventTarget | null) => {
      if (!(target instanceof HTMLElement)) return false;
      if (target.closest("[data-stream-local-input]")) return true;
      const tag = target.tagName;
      return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || target.isContentEditable;
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (isLocalEditableTarget(e.target)) return;
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyH") {
        e.preventDefault();
        setHudCollapsed((v) => !v);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && (e.code === "KeyI" || e.code === "KeyO")) {
        e.preventDefault();
        setShowMetrics((v) => !v);
        return;
      }
      if (viewOnly || connState !== "connected") return;
      if (e.repeat && !pressedKeys.has(e.code)) {
        e.preventDefault();
        return;
      }
      if (autoClip && e.code === "KeyV") {
        if (e.repeat && (e.ctrlKey || e.metaKey)) {
          e.preventDefault();
          return;
        }
        if (e.ctrlKey || e.metaKey) {
          // Let the browser supply the paste event without sending V yet.
          inputGeneration++;
          const modifier = (name: string) => keyValue(name + (pressedKeys.has(name + "Right") ? "Right" : "Left"));
          const keys: number[] = [];
          if (e.ctrlKey) keys.push(modifier("Control"));
          if (e.metaKey) keys.push(modifier("Meta"));
          if (e.shiftKey) keys.push(modifier("Shift"));
          void paste.shortcut(keys);
          return;
        }
      }
      // A later keystroke can change the target or the meaning of V.
      if (!e.repeat && paste.pending()) paste.cancel();
      // Send physical codes directly to the remote IME.
      e.preventDefault();
      if (!e.repeat || !/^(Shift|Control|Alt|Meta)(Left|Right)$/.test(e.code)) sendKey(e.code, true);
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (viewOnly || connState !== "connected") return;
      if (pressedKeys.has(e.code)) sendKey(e.code, false);
    };
    const onPaste = (e: ClipboardEvent) => {
      if (viewOnly || isLocalEditableTarget(e.target)) return;
      if (connState !== "connected" || !autoClip || document.hidden || !document.hasFocus()) return;
      inputGeneration++;
      paste.onPaste(e, clipMode === "text_image" || clipMode === "auto_focus");
    };
    const onWindowFocus = () => {
      if (viewOnly || connState !== "connected" || !autoClip || paste.pending()) return;
      const generation = inputGeneration;
      if (pendingClipRef.current) {
        void receiveClipboard(pendingClipRef.current);
        return;
      }
      void (async () => {
        try {
          const text = await navigator.clipboard?.readText();
          if (generation === inputGeneration && !paste.pending() && text && text !== lastSyncedClipRef.current) {
            lastSyncedClipRef.current = text;
            sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
          }
        } catch {
          // Browser may require a user gesture; Ctrl/Cmd+V will still sync automatically.
        }
      })();
    };
    const onVisibilityChange = () => {
      if (document.hidden && !viewOnly && connState === "connected") {
        releaseAllInputs();
      }
      watchRef.current.resume(performance.now());
      sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: document.hidden }));
      if (document.visibilityState === "visible" && connState === "connected") {
        sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
    };

    const onLockError = () => {
      if (document.pointerLockElement === stageRef.current) return;
      setPointerLocked(false);
      setNeedsLockGesture(wantsLock.current && !viewOnly);
    };
    const onFullscreenChange = () => {
      const navKb = (navigator as Navigator & { keyboard?: { lock: (keys?: string[]) => Promise<void>; unlock?: () => void } }).keyboard;
      if (!viewOnly && connState === "connected" && document.fullscreenElement && prefs.keyboardLock) {
        void navKb?.lock().catch(() => {});
      } else if (!document.pointerLockElement) {
        navKb?.unlock?.();
      }
    };
    document.addEventListener("pointerlockchange", onLockChange);
    document.addEventListener("pointerlockerror", onLockError);
    document.addEventListener("fullscreenchange", onFullscreenChange);
    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("focus", onWindowFocus);
    const onBlur = () => {
      if (!viewOnly && connState === "connected") releaseAllInputs();
    };
    window.addEventListener("blur", onBlur);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp, true);
    window.addEventListener("paste", onPaste);
    window.addEventListener("pointerdown", paste.cancel, true);
    return () => {
      inputGeneration++;
      if (paste.pending()) releaseAllInputs(false);
      document.removeEventListener("pointerlockchange", onLockChange);
      document.removeEventListener("pointerlockerror", onLockError);
      document.removeEventListener("fullscreenchange", onFullscreenChange);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("focus", onWindowFocus);
      window.removeEventListener("blur", onBlur);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp, true);
      window.removeEventListener("paste", onPaste);
      window.removeEventListener("pointerdown", paste.cancel, true);
      const navKb = (navigator as Navigator & { keyboard?: { unlock?: () => void } }).keyboard;
      navKb?.unlock?.();
    };
  }, [connState, autoClip, prefs.cmdCtrlSwap, prefs.keyboardLock, viewOnly, deviceOs, clipMode]);

  useEffect(() => {
    smartMouseRef.current = smartMouse;
    void applyPointerLock(smartMouse === "relative" || (smartMouse === "auto" && remoteCursorLockedRef.current));
  }, [smartMouse, viewOnly, connState, activeDisplayId]);

  // Poll connected Gamepads at ~125Hz and forward sequenced XUSB reports over input-rt
  useEffect(() => {
    if (viewOnly || connState !== "connected" || typeof navigator.getGamepads !== "function") return;
    const padsOut = reports;
    const report = (sample: GamepadSample) => {
      const state = padsOut.update(sample, transportModeRef.current === "ws-relay", performance.now());
      if (state && !sendInputRt(state)) padsOut.sendFailed(state);
    };
    const activeSlots = new Set<number>();
    releaseGamepads.current = () => {
      if (activeSlots.size === 0 && !padsOut.hasReports) return;
      const seq = padsOut.reset();
      sendCtrl(JSON.stringify({ type: "gamepad.reset", gamepad_seq: seq }));
      activeSlots.clear();
    };
    let route = transportModeRef.current;
    const toI16 = (v: number) => Math.max(-32768, Math.min(32767, Math.round(v * 32767)));
    const toU8 = (v: number) => Math.max(0, Math.min(255, Math.round(v * 255)));
    // A connected controller needs low-latency sampling. Otherwise wait for a
    // hot-plug/focus event instead of waking every 8 ms throughout a session.
    let timer: number | undefined;
    const stop = () => {
      window.clearInterval(timer);
      timer = undefined;
      releaseGamepads.current?.();
    };
    const poll = () => {
      if (document.hidden || !document.hasFocus()) return stop();
      let pads: ReturnType<Navigator["getGamepads"]>;
      try {
        pads = navigator.getGamepads();
      } catch {
        // An embedded webview may expose the API but disallow its use.
        return stop();
      }
      if (!pads) return stop();
      if (route !== transportModeRef.current) {
        padsOut.reset();
        route = transportModeRef.current;
      }
      for (let i = 0; i < 4; i++) {
        const gp = pads[i];
        if (!gp || !gp.connected) {
          if (activeSlots.delete(i)) {
            padsOut.stopRumble(i);
            report([i, 0, 0, 0, 0, 0, 0, 0]);
          }
          continue;
        }
        activeSlots.add(i);
        const b = gp.buttons;
        let mask = 0;
        if (b[12]?.pressed) mask |= 0x0001;
        if (b[13]?.pressed) mask |= 0x0002;
        if (b[14]?.pressed) mask |= 0x0004;
        if (b[15]?.pressed) mask |= 0x0008;
        if (b[9]?.pressed) mask |= 0x0010;
        if (b[8]?.pressed) mask |= 0x0020;
        if (b[10]?.pressed) mask |= 0x0040;
        if (b[11]?.pressed) mask |= 0x0080;
        if (b[4]?.pressed) mask |= 0x0100;
        if (b[5]?.pressed) mask |= 0x0200;
        if (b[16]?.pressed) mask |= 0x0400;
        if (b[0]?.pressed) mask |= 0x1000;
        if (b[1]?.pressed) mask |= 0x2000;
        if (b[2]?.pressed) mask |= 0x4000;
        if (b[3]?.pressed) mask |= 0x8000;
        const lt = toU8(b[6]?.value ?? 0);
        const rt = toU8(b[7]?.value ?? 0);
        const lx = toI16(gp.axes[0] ?? 0);
        const ly = toI16(-(gp.axes[1] ?? 0));
        const rx = toI16(gp.axes[2] ?? 0);
        const ry = toI16(-(gp.axes[3] ?? 0));
        report([i, mask, lt, rt, lx, ly, rx, ry]);
      }
      if (!activeSlots.size) return stop();
      padsOut.retry(performance.now(), sendInputRt);
      if (timer === undefined) timer = window.setInterval(poll, 8);
    };
    window.addEventListener("gamepadconnected", poll);
    window.addEventListener("gamepaddisconnected", poll);
    window.addEventListener("focus", poll);
    window.addEventListener("blur", stop);
    document.addEventListener("visibilitychange", poll);
    poll();
    return () => {
      window.removeEventListener("gamepadconnected", poll);
      window.removeEventListener("gamepaddisconnected", poll);
      window.removeEventListener("focus", poll);
      window.removeEventListener("blur", stop);
      document.removeEventListener("visibilitychange", poll);
      stop();
      releaseGamepads.current = undefined;
    };
  }, [connState, viewOnly, reports]);

  const getNormalizedVideoPoint = (clientX: number, clientY: number) => {
    const frame = getFrame();
    if (!frame) return { x: 0.5, y: 0.5 };
    const unit = (value: number) => Math.min(1, Math.max(0, value));
    return {
      x: unit((clientX - frame.left) / Math.max(1, frame.width - 1)),
      y: unit((clientY - frame.top) / Math.max(1, frame.height - 1)),
    };
  };

  const fromTouch = (e: ReactMouseEvent) =>
    (e.nativeEvent as (MouseEvent & { sourceCapabilities?: { firesTouchEvents: boolean } }) | undefined)
      ?.sourceCapabilities?.firesTouchEvents;
  const flushRelativeMove = (send = sendInputRt) => {
    if (!syncMotionRoute()) return true;
    const batch = relAccumRef.current;
    if (batch.timer) window.clearTimeout(batch.timer);
    batch.timer = 0;
    if (!batch.dx && !batch.dy) return true;
    batch.lastSent = performance.now();
    const sent = send(encodeMouseRel(batch.dx, batch.dy));
    batch.dx = batch.dy = 0;
    return sent;
  };

  const flushAbsoluteMove = (send = sendInputRt) => {
    const move = absMoveRef.current;
    if (move.timer) window.clearTimeout(move.timer);
    move.timer = 0;
    move.deferredAt = -Infinity;
    move.lastSent = performance.now();
    return send(pointer.move(move.x, move.y));
  };

  const sendLatestPosition = () => {
    if (!syncMotionRoute()) return;
    const move = absMoveRef.current;
    // Coalesce positions while traffic (including a WS file upload) is
    // already queued. Bound the delay even when no further events arrive.
    if (inputBuffered() > 4096) {
      const now = performance.now();
      if (move.deferredAt === -Infinity) move.deferredAt = now;
      if (now - move.deferredAt < 64) {
        move.timer = window.setTimeout(sendLatestPosition, 8);
        return;
      }
    }
    flushAbsoluteMove();
  };

  const handleMouseMove = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (viewOnly || connState !== "connected" || fromTouch(e)) return;
    syncMotionRoute();
    const isLocked = document.pointerLockElement === stageRef.current;
    if (isLocked !== wantsLock.current) return;
    if (!isLocked && e.target !== stageRef.current && e.target instanceof Element &&
        e.target.closest("[data-stream-local-input]")) return;
    const useRelative = isLocked && smartMouseRef.current !== "absolute";
    if (useRelative) {
      // Guard against Chromium/WebView2 delta spikes right after Pointer Lock entry
      // or high-polling-rate mouse glitches.
      const mx = e.movementX;
      const my = e.movementY;
      if (performance.now() - lockEnteredAtRef.current < 60 && (Math.abs(mx) > 180 || Math.abs(my) > 180)) {
        return;
      }
      if (Math.abs(mx) > 800 || Math.abs(my) > 800) {
        return;
      }
      // Accumulate fractional movementX/Y from high-DPI/trackpad browsers and send integers.
      relFracRef.current.dx += mx;
      relFracRef.current.dy += my;
      const intDx = Math.trunc(relFracRef.current.dx);
      const intDy = Math.trunc(relFracRef.current.dy);
      if (intDx === 0 && intDy === 0) return;
      relFracRef.current.dx -= intDx;
      relFracRef.current.dy -= intDy;

      // Dispatch the first delta now, then accumulate until the next send window.
      const batch = relAccumRef.current;
      batch.dx += intDx;
      batch.dy += intDy;
      const wait = prefs.pollingAggregationMs - (performance.now() - batch.lastSent);
      if (wait <= 0) {
        // An overdue timer can be behind the current input task.
        flushRelativeMove();
      } else if (!batch.timer) {
        batch.timer = window.setTimeout(flushRelativeMove, Math.ceil(wait));
      }
    } else {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      const move = absMoveRef.current;
      move.x = pt.x;
      move.y = pt.y;
      // Use the acknowledged capture rate. Keep relay traffic bounded.
      const interval = fastPointer() && transportModeRef.current === "p2p" ? 4 : 8;
      const wait = interval - (performance.now() - move.lastSent);
      if (wait <= 0 && move.deferredAt === -Infinity) {
        if (move.timer) window.clearTimeout(move.timer);
        sendLatestPosition();
      } else if (!move.timer) {
        move.timer = window.setTimeout(sendLatestPosition, Math.ceil(wait));
      }
    }
  };

  const handleMouseButton = (e: ReactMouseEvent<HTMLDivElement>, down: boolean) => {
    if (viewOnly || connState !== "connected" || fromTouch(e)) return;
    syncMotionRoute();
    const isLocked = document.pointerLockElement === stageRef.current;
    if (down) {
      if (e.target instanceof Element && e.target.closest("[data-stream-local-input]")) return;
      if (isLocked !== wantsLock.current) {
        if (wantsLock.current) void applyPointerLock(true);
        return;
      }
      pressedButtonsRef.current.add(e.button);
    } else if (!pressedButtonsRef.current.delete(e.button)) {
      // Mouseup is captured before local overlays can swallow a remote drag.
      // Ignore releases originating from a local button.
      return;
    }
    if (!isLocked && !wantsLock.current) {
      cancelAbsoluteMove(); // The reliable click carries its own position.
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      sendCtrl(pointer.button(e.button, down, pt.x, pt.y));
      return;
    }
    // RTC input-rt can overtake a click. Only the unsent aim batch
    // belongs on the same ordered channel as this button edge.
    if (relAccumRef.current.timer) flushRelativeMove(transportModeRef.current === "p2p" ? sendCtrl : sendInputRt);
    sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down }));
  };

  const handleWheel = (e: ReactWheelEvent<HTMLDivElement>) => {
    if (viewOnly || connState !== "connected" || (e.target instanceof Element && e.target.closest("[data-stream-local-input]"))) return;
    syncMotionRoute();
    // Preserve the order of pending motion, modifiers and scroll. Normal
    // scrolling stays on input-rt and no already-sent packet is repeated.
    const pending = absMoveRef.current.timer || relAccumRef.current.timer;
    const modified = e.ctrlKey || e.shiftKey || e.metaKey || e.altKey;
    const send = transportModeRef.current === "p2p" && (pending || modified) ? sendCtrl : sendInputRt;
    // Wheel and relative motion share the same temporary byte buffer.
    if (absMoveRef.current.timer && !flushAbsoluteMove(send)) return;
    if (relAccumRef.current.timer && !flushRelativeMove(send)) return;
    const packet = wheel.take(e.deltaMode, e.deltaX, e.deltaY);
    if (packet) send(packet);
  };

  return {
    applyPointerLock,
    pointer,
    cancelAbsoluteMove,
    getNormalizedVideoPoint,
    getStageRect,
    getFrame,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
    releaseLocalInputs: () => releaseControls.current?.(),
    onGamepadRumble: (index: number, large: number, small: number) => {
      if (connState !== "connected" || viewOnly || document.hidden || !document.hasFocus() || !(large || small)) {
        return reports.stopRumble(index);
      }
      reports.rumble(index, large, small, navigator.getGamepads?.()[index]);
    },
    onPasteAck: paste.onPasteAck,
    pasteText: paste.pasteText,
    cancelPendingPaste: () => { if (paste.pending()) releaseControls.current?.(false); },
    inputIsIdle: () => !absMoveRef.current.timer && !relAccumRef.current.timer && !paste.pending() &&
      reports.idle && pressedKeys.size === 0 && pressedButtonsRef.current.size === 0,
  };
}
