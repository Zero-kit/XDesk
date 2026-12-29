import { useEffect, useRef, useState } from "react";
import { CursorImages, type CursorSprite } from "../lib/cursorImages";
import type { SmartMouseMode } from "../lib/prefs";

export function useStreamCursor(initial: SmartMouseMode, connected: boolean) {
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(initial);
  const [hiddenCursor, setHiddenCursor] = useState(false);
  const [remoteCursorMode, setRemoteCursorMode] = useState(false);
  const remoteCursorModeRef = useRef(false);

  const [pointerLocked, setPointerLocked] = useState(false);
  const [remoteCursorLocked, setRemoteCursorLocked] = useState(false);
  const remoteCursorLockedRef = useRef(false);
  const [remoteCursorShape, setRemoteCursorShape] = useState("default");
  const [remoteCursorCSS, setRemoteCursorCSS] = useState("");
  const [remoteSprite, setRemoteSprite] = useState<CursorSprite>();
  const [cursorImages] = useState(() => new CursorImages());
  useEffect(() => {
    if (!connected) {
      remoteCursorLockedRef.current = false;
      setRemoteCursorLocked(false);
      cursorImages.invalidate();
      setRemoteSprite(undefined);
      setRemoteCursorCSS("");
      setRemoteCursorShape("default");
    }
  }, [connected, cursorImages]);
  const [needsLockGesture, setNeedsLockGesture] = useState(false);
  const smartMouseRef = useRef<SmartMouseMode>(initial);
  return {
    smartMouse, setSmartMouse, smartMouseRef, hiddenCursor, setHiddenCursor,
    remoteCursorMode, setRemoteCursorMode, remoteCursorModeRef, pointerLocked, setPointerLocked,
    remoteCursorLocked, setRemoteCursorLocked, remoteCursorLockedRef, remoteCursorShape,
    setRemoteCursorShape, remoteCursorCSS, setRemoteCursorCSS, remoteSprite, setRemoteSprite,
    cursorImages, needsLockGesture, setNeedsLockGesture,
  };
}
