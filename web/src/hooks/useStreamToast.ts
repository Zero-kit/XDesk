import { useEffect, useRef, useState } from "react";

export function useStreamToast() {
  const [clipToast, setClipToast] = useState("");
  const clipToastTimerRef = useRef<number | null>(null);
  useEffect(() => () => {
    if (clipToastTimerRef.current === null) return;
    window.clearTimeout(clipToastTimerRef.current);
    clipToastTimerRef.current = null;
  }, []);
  const showToast = (msg: string, durationMs = 2500) => {
    setClipToast(msg);
    if (clipToastTimerRef.current !== null) {
      window.clearTimeout(clipToastTimerRef.current);
    }
    clipToastTimerRef.current = window.setTimeout(() => {
      clipToastTimerRef.current = null;
      setClipToast("");
    }, durationMs);
  };
  return {
    clipToast, clipToastTimerRef, showToast,
  };
}
