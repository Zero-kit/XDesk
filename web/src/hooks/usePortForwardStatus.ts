import { useCallback, useEffect, useRef, useState } from "react";
import { forwardRequest, type ForwardStatus } from "../lib/portForward";

export function usePortForwardStatus(enabled: boolean) {
  const [rules, setRules] = useState<ForwardStatus[]>([]);
  const [error, setError] = useState<unknown>();
  const reading = useRef(false);
  const refresh = useCallback(async () => {
    if (!enabled || reading.current) return;
    reading.current = true;
    try {
      const next = await forwardRequest<ForwardStatus[]>({ action: "status" });
      setRules(next);
      setError(undefined);
    } catch (failure) {
      setRules([]);
      setError(failure);
    } finally {
      reading.current = false;
    }
  }, [enabled]);
  useEffect(() => {
    if (!enabled) return;
    void refresh();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh();
    }, 1500);
    window.addEventListener("focus", refresh);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("focus", refresh);
    };
  }, [enabled, refresh]);
  return { rules, error, refresh };
}
