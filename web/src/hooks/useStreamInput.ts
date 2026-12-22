import { Dispatch, MouseEvent as ReactMouseEvent, MutableRefObject, SetStateAction, useEffect, useRef, WheelEvent as ReactWheelEvent } from "react";
import { encodeGamepad, encodeMouseAbs, encodeMouseRel, encodeMouseWheel } from "../lib/inputBinary";
import { domCodeToWindowsVK } from "../lib/keycodes";
import { shouldSwapCmdCtrl } from "../lib/deviceOs";
import { isApplePlatform, ClientMode, invokeTauri } from "../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { VideoWatch } from "../lib/videoWatch";

interface UseStreamInputOptions {
  viewOnly: boolean;
  mode: ClientMode;
  deviceOs?: string;
  connState: "connecting" | "connected" | "error";
  prefs: ControllerPreferences;
  clipMode: string;
  autoClip: boolean;
  smartMouse: SmartMouseMode;
  smartMouseRef: MutableRefObject<SmartMouseMode>;
  pointerLocked: boolean;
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
  sendCtrl: (jsonText: string) => boolean;
  sendInputRt: (payload: Uint8Array) => boolean;
  receiveClipboard: (text: string) => Promise<void>;
  sendClipboardImageFile: (file: Blob) => Promise<void>;
  setHudCollapsed: Dispatch<SetStateAction<boolean>>;
  setShowMetrics: Dispatch<SetStateAction<boolean>>;
}

export function useStreamInput({
  viewOnly,
  mode,
  deviceOs,
  connState,
  prefs,
  clipMode,
  autoClip,
  smartMouse,
  smartMouseRef,
  pointerLocked,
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
  sendClipboardImageFile,
  setHudCollapsed,
  setShowMetrics,
}: UseStreamInputOptions) {
  const relAccumRef = useRef<{ dx: number; dy: number; timer: number }>({
    dx: 0,
    dy: 0,
    timer: 0,
  });
  const relFracRef = useRef<{ dx: number; dy: number }>({ dx: 0, dy: 0 });
  const lockEnteredAtRef = useRef<number>(0);
  const absMoveRef = useRef<{ x: number; y: number; raf: number }>({
    x: 0.5,
    y: 0.5,
    raf: 0,
  });
  const releaseControls = useRef<(resetHost?: boolean) => void>();
  const releaseGamepads = useRef<() => void>();
  const pressedKeysRef = useRef<Set<number>>(new Set());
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
      if (absMoveRef.current.raf) {
        window.cancelAnimationFrame(absMoveRef.current.raf);
        absMoveRef.current.raf = 0;
      }
    };
  }, []);

  const applyPointerLock = async (shouldLock: boolean) => {
    if (viewOnly && shouldLock) return;
    const stage = stageRef.current;
    const navKb = (navigator as Navigator & { keyboard?: { lock: (keys?: string[]) => Promise<void>; unlock?: () => void } }).keyboard;
    if (!shouldLock) {
      setNeedsLockGesture(false);
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
      navKb?.unlock?.();
      if (mode === "desktop") {
        void invokeTauri("set_native_cursor_lock", {
          locked: false,
          alignX: null,
          alignY: null,
        });
      }
      return;
    }
    if (!stage || document.pointerLockElement === stage) {
      setNeedsLockGesture(false);
      return;
    }
    try {
      await stage.requestPointerLock({
        unadjustedMovement: prefs.unadjustedMovement,
      } as PointerLockOptions);
      setNeedsLockGesture(false);
      if (mode === "web" && prefs.keyboardLock) {
        await navKb?.lock().catch(() => {});
      }
    } catch {
      try {
        await stage.requestPointerLock();
        setNeedsLockGesture(false);
      } catch {
        setNeedsLockGesture(true);
      }
    }
  };

  // Sync Smart Mouse mode changes immediately across Desktop & Web
  useEffect(() => {
    smartMouseRef.current = smartMouse;
    if (smartMouse === "absolute") {
      void applyPointerLock(false);
    } else if (smartMouse === "relative") {
      void applyPointerLock(true);
    } else {
      void applyPointerLock(remoteCursorLockedRef.current);
    }
  }, [smartMouse]);

  // Track browser Pointer Lock status & forward keyboard/paste events
  useEffect(() => {
    const onLockChange = () => {
      const locked = document.pointerLockElement === stageRef.current;
      if (locked && viewOnly) {
        void applyPointerLock(false);
        setPointerLocked(false);
        return;
      }
      setPointerLocked(locked);
      if (locked) {
        lockEnteredAtRef.current = performance.now();
        relFracRef.current.dx = 0;
        relFracRef.current.dy = 0;
        setNeedsLockGesture(false);
      }
    };
    const swapCmdCtrl = shouldSwapCmdCtrl(prefs.cmdCtrlSwap, isApplePlatform(), deviceOs);
    let pastePending = false;
    const deferredReleases: string[] = [];
    let pasted = false;
    const sendKey = (code: string, down: boolean) => {
      let mappedCode = code;
      if (swapCmdCtrl) {
        if (code === "MetaLeft") mappedCode = "ControlLeft";
        else if (code === "MetaRight") mappedCode = "ControlRight";
        else if (code === "ControlLeft") mappedCode = "MetaLeft";
        else if (code === "ControlRight") mappedCode = "MetaRight";
      }
      const vk = domCodeToWindowsVK(mappedCode);
      if (vk > 0) {
        if (down) {
          pressedKeysRef.current.add(vk);
        } else if (!pressedKeysRef.current.delete(vk)) {
          // A local dialog may have consumed the matching keydown.
          return;
        }
        sendCtrl(JSON.stringify({ type: "key", vk, down }));
      }
    };
    const releaseAllInputs = (resetHost = true) => {
      for (const vk of pressedKeysRef.current) {
        sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
      }
      pressedKeysRef.current.clear();
      for (const btn of pressedButtonsRef.current) {
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: false }));
      }
      pressedButtonsRef.current.clear();
      if (absMoveRef.current.raf) {
        window.cancelAnimationFrame(absMoveRef.current.raf);
        absMoveRef.current.raf = 0;
      }
      if (relAccumRef.current.timer) {
        window.clearTimeout(relAccumRef.current.timer);
        relAccumRef.current.timer = 0;
      }
      relAccumRef.current.dx = 0;
      relAccumRef.current.dy = 0;
      relFracRef.current.dx = 0;
      relFracRef.current.dy = 0;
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
      const isPasteCombo = autoClip && (e.ctrlKey || e.metaKey) && e.code === "KeyV";
      // Always preventDefault (even when local CJK IME sets isComposing/keyCode=229) so physical e.code
      // goes straight to the remote host's IME without popping up a local candidate window.
      if (!isPasteCombo) {
        e.preventDefault();
      }
      const isMod = /^(Shift|Control|Alt|Meta)(Left|Right)$/.test(e.code);
      if (!e.repeat || !isMod) {
        if (!e.repeat && isPasteCombo) {
          if (pastePending) return;
          pastePending = true;
          pasted = false;
          void (async () => {
            try {
              const text = await navigator.clipboard?.readText();
              if (text && !pasted) {
                lastSyncedClipRef.current = text;
                sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
              }
            } catch {
              // The browser paste event can supply text without read permission.
            } finally {
              pastePending = false;
              sendKey("KeyV", true);
              for (const code of deferredReleases.splice(0)) sendKey(code, false);
            }
          })();
          return;
        }
        sendKey(e.code, true);
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
    if (viewOnly) return;
      if (isLocalEditableTarget(e.target)) return;
      if (connState !== "connected") return;
      if (pastePending && /^(KeyV|ControlLeft|ControlRight|MetaLeft|MetaRight)$/.test(e.code)) {
        deferredReleases.push(e.code);
        return;
      }
      sendKey(e.code, false);
    };
    const onPaste = (e: ClipboardEvent) => {
      if (viewOnly || isLocalEditableTarget(e.target)) return;
      if (connState !== "connected" || !autoClip) return;
      const items = e.clipboardData?.items;
      if (items && (clipMode === "text_image" || clipMode === "auto_focus")) {
        for (let i = 0; i < items.length; i++) {
          const item = items[i];
          if (item.type.startsWith("image/")) {
            const file = item.getAsFile();
            if (file && file.size > 0 && file.size <= 4 * 1024 * 1024) {
              void sendClipboardImageFile(file);
              pasted = true;
              return;
            }
          }
        }
      }
      const text = e.clipboardData?.getData("text/plain");
      if (text) {
        lastSyncedClipRef.current = text;
        pasted = sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
      }
    };
    const onWindowFocus = () => {
      if (connState !== "connected" || !autoClip) return;
      if (pendingClipRef.current) {
        void receiveClipboard(pendingClipRef.current);
        return;
      }
      void (async () => {
        try {
          const text = await navigator.clipboard?.readText();
          if (text && text !== lastSyncedClipRef.current) {
            lastSyncedClipRef.current = text;
            sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
          }
        } catch {
          // Browser may require a user gesture; Ctrl/Cmd+V will still sync automatically.
        }
      })();
    };
    const onVisibilityChange = () => {
      if (document.hidden) {
        releaseAllInputs();
      }
      watchRef.current.resume(performance.now());
      sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: document.hidden }));
      if (document.visibilityState === "visible" && connState === "connected") {
        sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
    };

    const onLockError = () => {
      setPointerLocked(false);
      setNeedsLockGesture(true);
    };
    const onFullscreenChange = () => {
      const navKb = (navigator as Navigator & { keyboard?: { lock: (keys?: string[]) => Promise<void>; unlock?: () => void } }).keyboard;
      if (!viewOnly && document.fullscreenElement && prefs.keyboardLock) {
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
    const onBlur = () => releaseAllInputs();
    window.addEventListener("blur", onBlur);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("paste", onPaste);
    return () => {
      document.removeEventListener("pointerlockchange", onLockChange);
      document.removeEventListener("pointerlockerror", onLockError);
      document.removeEventListener("fullscreenchange", onFullscreenChange);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("focus", onWindowFocus);
      window.removeEventListener("blur", onBlur);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("paste", onPaste);
      const navKb = (navigator as Navigator & { keyboard?: { unlock?: () => void } }).keyboard;
      navKb?.unlock?.();
    };
  }, [connState, pointerLocked, autoClip, prefs.cmdCtrlSwap, prefs.keyboardLock, viewOnly, deviceOs, clipMode]);

  // Poll connected Gamepads at ~125Hz and forward compact 14-byte binary XUSB reports over input-rt
  useEffect(() => {
    if (viewOnly || connState !== "connected" || typeof navigator.getGamepads !== "function") return;
    const prevHash = new Map<number, string>();
    const activeSlots = new Set<number>();
    releaseGamepads.current = () => {
      if (activeSlots.size === 0) return;
      for (const i of activeSlots) sendInputRt(encodeGamepad(i, 0, 0, 0, 0, 0, 0, 0));
      sendCtrl(JSON.stringify({ type: "gamepad.reset" }));
      activeSlots.clear();
    };
    const toI16 = (v: number) => Math.max(-32768, Math.min(32767, Math.round(v * 32767)));
    const toU8 = (v: number) => Math.max(0, Math.min(255, Math.round(v * 255)));
    const timer = window.setInterval(() => {
      const pads = navigator.getGamepads();
      if (!pads) return;
      for (let i = 0; i < 4; i++) {
        const gp = pads[i];
        if (!gp || !gp.connected) {
          if (activeSlots.delete(i)) {
            prevHash.delete(i);
            sendInputRt(encodeGamepad(i, 0, 0, 0, 0, 0, 0, 0));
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
        const sig = `${mask},${lt},${rt},${lx},${ly},${rx},${ry}`;
        if (prevHash.get(i) === sig) continue;
        prevHash.set(i, sig);
        sendInputRt(encodeGamepad(i, mask, lt, rt, lx, ly, rx, ry));
      }
    }, 8);
    return () => {
      window.clearInterval(timer);
      releaseGamepads.current = undefined;
    };
  }, [connState, viewOnly]);

  const requestLockIfNeeded = async () => {
    if (viewOnly) return;
    const shouldLock =
      smartMouse === "relative" || (smartMouse === "auto" && remoteCursorLockedRef.current);
    if (!shouldLock) return;
    await applyPointerLock(true);
  };

  const getNormalizedVideoPoint = (clientX: number, clientY: number) => {
    const isWS = transportModeRef.current === "ws-relay";
    const video = videoRef.current;
    const canvas = canvasRef.current;
    const el = isWS ? canvas : video;
    const rot = videoRotationRef.current;
    const swap = rot === 90 || rot === 270;
    const targetEl = swap ? stageRef.current : el || stageRef.current;
    let rect = cachedRectRef.current.el === targetEl ? cachedRectRef.current.rect : null;
    if (!rect && targetEl) {
      rect = targetEl.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        cachedRectRef.current = { el: targetEl, rect };
      }
    }
    if (!rect || rect.width <= 0 || rect.height <= 0) {
      return { x: 0.5, y: 0.5 };
    }
    let vx = rect.left;
    let vy = rect.top;
    let vw = rect.width;
    let vh = rect.height;
    const rawW = isWS ? canvas?.width || 0 : video?.videoWidth || 0;
    const rawH = isWS ? canvas?.height || 0 : video?.videoHeight || 0;
    const mediaW = swap ? rawH : rawW;
    const mediaH = swap ? rawW : rawH;
    if (mediaW > 0 && mediaH > 0) {
      const containerRatio = rect.width / rect.height;
      const videoRatio = mediaW / mediaH;
      if (videoRatio > containerRatio) {
        vh = rect.width / videoRatio;
        vy = rect.top + (rect.height - vh) / 2;
      } else {
        vw = rect.height * videoRatio;
        vx = rect.left + (rect.width - vw) / 2;
      }
    }
    const nx = Math.min(1, Math.max(0, (clientX - vx) / Math.max(1, vw)));
    const ny = Math.min(1, Math.max(0, (clientY - vy) / Math.max(1, vh)));
    return { x: nx, y: ny };
  };

  const handleMouseMove = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (viewOnly || (e.target instanceof Element && e.target.closest("[data-stream-local-input]"))) return;
    const isLocked = document.pointerLockElement === stageRef.current || pointerLocked;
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

      const aggMs = prefs.pollingAggregationMs;
      if (aggMs <= 0) {
        sendInputRt(encodeMouseRel(intDx, intDy));
        return;
      }
      // Send the first delta immediately for crisp response, then coalesce rapid follow-ups.
      if (!relAccumRef.current.timer) {
        sendInputRt(encodeMouseRel(intDx, intDy));
        relAccumRef.current.timer = window.setTimeout(() => {
          const dx = relAccumRef.current.dx;
          const dy = relAccumRef.current.dy;
          relAccumRef.current.dx = 0;
          relAccumRef.current.dy = 0;
          relAccumRef.current.timer = 0;
          if (dx !== 0 || dy !== 0) {
            sendInputRt(encodeMouseRel(dx, dy));
          }
        }, aggMs);
        return;
      }
      relAccumRef.current.dx += intDx;
      relAccumRef.current.dy += intDy;
    } else {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      absMoveRef.current.x = pt.x;
      absMoveRef.current.y = pt.y;
      if (!absMoveRef.current.raf) {
        absMoveRef.current.raf = window.requestAnimationFrame(() => {
          absMoveRef.current.raf = 0;
          sendInputRt(encodeMouseAbs(absMoveRef.current.x, absMoveRef.current.y));
        });
      }
    }
  };

  const handleMouseButton = (e: ReactMouseEvent<HTMLDivElement>, down: boolean) => {
    if (viewOnly) return;
    const isLocked = document.pointerLockElement === stageRef.current || pointerLocked;
    if (down && !isLocked) {
      void requestLockIfNeeded();
    }
    if (down) {
      pressedButtonsRef.current.add(e.button);
    } else {
      pressedButtonsRef.current.delete(e.button);
    }
    const useRelative = isLocked && smartMouseRef.current !== "absolute";
    if (!useRelative) {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down, has_xy: true, x: pt.x, y: pt.y }));
      return;
    }
    sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down }));
  };

  const handleWheel = (e: ReactWheelEvent<HTMLDivElement>) => {
    if (viewOnly || (e.target instanceof Element && e.target.closest("[data-stream-local-input]"))) return;
    if (e.deltaY === 0 && e.deltaX === 0) return;
    const dy = e.deltaY === 0 ? 0 : e.deltaY < 0 ? 120 : -120;
    const dx = e.deltaX === 0 ? 0 : e.deltaX > 0 ? 120 : -120;
    sendInputRt(encodeMouseWheel(dx, dy));
  };

  return {
    applyPointerLock,
    requestLockIfNeeded,
    getNormalizedVideoPoint,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
    releaseLocalInputs: () => { releaseControls.current?.(false); releaseGamepads.current?.(); },
    inputIsIdle: () => pressedKeysRef.current.size === 0 && pressedButtonsRef.current.size === 0,
  };
}
