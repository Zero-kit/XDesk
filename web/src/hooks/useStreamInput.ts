import { Dispatch, MouseEvent as ReactMouseEvent, MutableRefObject, SetStateAction, useEffect, useRef, WheelEvent as ReactWheelEvent } from "react";
import { domCodeToWindowsVK } from "../lib/keycodes";
import { ClientMode, invokeTauri } from "../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { VideoWatch } from "../lib/videoWatch";

interface UseStreamInputOptions {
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
  sendInputRt: (jsonText: string) => boolean;
  receiveClipboard: (text: string) => Promise<void>;
  sendClipboardImageFile: (file: Blob) => Promise<void>;
  setHudCollapsed: Dispatch<SetStateAction<boolean>>;
  setShowMetrics: Dispatch<SetStateAction<boolean>>;
}

export function useStreamInput({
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
  const absMoveRef = useRef<{ x: number; y: number; raf: number }>({
    x: 0.5,
    y: 0.5,
    raf: 0,
  });
  const pressedKeysRef = useRef<Set<number>>(new Set());
  const pressedButtonsRef = useRef<Set<number>>(new Set());

  useEffect(() => {
    return () => {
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
    const stage = stageRef.current;
    if (!shouldLock) {
      setNeedsLockGesture(false);
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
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
        const nav = navigator as Navigator & { keyboard?: { lock: (keys?: string[]) => Promise<void> } };
        await nav.keyboard?.lock(["Tab", "Escape"]).catch(() => {});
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
      setPointerLocked(locked);
      if (locked) {
        setNeedsLockGesture(false);
      }
    };
    const localIsMac = /mac/i.test(navigator.userAgent);
    const remoteIsMac = /mac|darwin/i.test(deviceOs || "");
    const swapCmdCtrl =
      prefs.cmdCtrlSwap === "on"
        ? true
        : prefs.cmdCtrlSwap === "off"
          ? false
          : localIsMac !== remoteIsMac;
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
        } else {
          pressedKeysRef.current.delete(vk);
        }
        sendCtrl(JSON.stringify({ type: "key", vk, down }));
      }
    };
    const releaseAllInputs = () => {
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
      sendCtrl(JSON.stringify({ type: "input.reset" }));
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyH") {
        e.preventDefault();
        setHudCollapsed((v) => !v);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyO") {
        e.preventDefault();
        setShowMetrics((v) => !v);
        return;
      }
      if (connState !== "connected" || e.isComposing || e.keyCode === 229) return;
      if (pointerLocked) {
        e.preventDefault();
      }
      if (!e.repeat) {
        if (autoClip && (e.ctrlKey || e.metaKey) && e.code === "KeyV") {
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
      if (connState !== "connected" || e.isComposing || e.keyCode === 229) return;
      if (pastePending && /^(KeyV|ControlLeft|ControlRight|MetaLeft|MetaRight)$/.test(e.code)) {
        deferredReleases.push(e.code);
        return;
      }
      sendKey(e.code, false);
    };
    const onPaste = (e: ClipboardEvent) => {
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
    document.addEventListener("pointerlockchange", onLockChange);
    document.addEventListener("pointerlockerror", onLockError);
    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("focus", onWindowFocus);
    window.addEventListener("blur", releaseAllInputs);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("paste", onPaste);
    return () => {
      document.removeEventListener("pointerlockchange", onLockChange);
      document.removeEventListener("pointerlockerror", onLockError);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("focus", onWindowFocus);
      window.removeEventListener("blur", releaseAllInputs);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("paste", onPaste);
    };
  }, [connState, pointerLocked, autoClip, prefs.cmdCtrlSwap]);

  const requestLockIfNeeded = async () => {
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
    const rect = (swap ? stageRef.current : el || stageRef.current)?.getBoundingClientRect();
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
    const isLocked = document.pointerLockElement === stageRef.current || pointerLocked;
    const useRelative = isLocked && smartMouseRef.current !== "absolute";
    if (useRelative) {
      // Accumulate fractional movementX/Y from high-DPI/trackpad browsers and send integers.
      relFracRef.current.dx += e.movementX;
      relFracRef.current.dy += e.movementY;
      const intDx = Math.trunc(relFracRef.current.dx);
      const intDy = Math.trunc(relFracRef.current.dy);
      if (intDx === 0 && intDy === 0) return;
      relFracRef.current.dx -= intDx;
      relFracRef.current.dy -= intDy;

      const aggMs = prefs.pollingAggregationMs;
      if (aggMs <= 0) {
        sendInputRt(JSON.stringify({ t: "mr", dx: intDx, dy: intDy }));
        return;
      }
      // Send the first delta immediately for crisp response, then coalesce rapid follow-ups.
      if (!relAccumRef.current.timer) {
        sendInputRt(JSON.stringify({ t: "mr", dx: intDx, dy: intDy }));
        relAccumRef.current.timer = window.setTimeout(() => {
          const dx = relAccumRef.current.dx;
          const dy = relAccumRef.current.dy;
          relAccumRef.current.dx = 0;
          relAccumRef.current.dy = 0;
          relAccumRef.current.timer = 0;
          if (dx !== 0 || dy !== 0) {
            sendInputRt(JSON.stringify({ t: "mr", dx, dy }));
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
          sendInputRt(
            JSON.stringify({ t: "ma", x: absMoveRef.current.x, y: absMoveRef.current.y }),
          );
        });
      }
    }
  };

  const handleMouseButton = (e: ReactMouseEvent<HTMLDivElement>, down: boolean) => {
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
    if (e.deltaY === 0) return;
    const delta = e.deltaY < 0 ? 120 : -120;
    sendInputRt(JSON.stringify({ t: "mw", d: delta }));
  };

  return {
    applyPointerLock,
    requestLockIfNeeded,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
  };
}
