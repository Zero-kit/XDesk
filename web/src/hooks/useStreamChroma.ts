import { useEffect, useRef, useState } from "react";
import { tr } from "../i18n/index.ts";

interface Options {
  initial: boolean;
  connected: boolean;
  onConfirmed: (enabled: boolean) => void;
  showToast: (message: string, durationMs?: number) => void;
}

export function useStreamChroma({ initial, connected, onConfirmed, showToast }: Options) {
  const requested = useRef(initial);
  const change = useRef<"user" | "decoder" | null>(null);
  const [pending, setPending] = useState(initial);
  const [applied, setApplied] = useState(false);

  // A codec change may reconnect. Count only time spent connected.
  useEffect(() => {
    if (!pending || !connected) return;
    const timer = window.setTimeout(() => {
      if (change.current !== "decoder") requested.current = applied;
      change.current = null;
      setPending(false);
      showToast(tr("chromaUnconfirmed"), 4000);
    }, 12000);
    return () => window.clearTimeout(timer);
  }, [pending, connected, applied]);

  const reset = () => {
    setApplied(false);
    setPending(requested.current || change.current !== null);
  };
  const toggle = (refresh: () => boolean) => {
    if (!connected || pending || change.current) return;
    requested.current = !applied;
    change.current = "user";
    setPending(true);
    if (!refresh()) {
      requested.current = applied;
      change.current = null;
      setPending(false);
      showToast(tr("controlChannelDisconnected"));
    }
  };
  const downgrade = () => {
    if (!requested.current) return false;
    requested.current = false;
    change.current = "decoder";
    setPending(true);
    return true;
  };
  const onState = (wanted: boolean, actual: boolean) => {
    // Capture restarts can still report the previous encoder's state.
    if (wanted !== requested.current || (!wanted && actual)) return;
    const changed = change.current;
    change.current = null;
    requested.current = actual;
    setApplied(actual);
    setPending(false);
    if (wanted !== actual) {
      showToast(tr("chroma444Fallback"), 4000);
    } else if (changed) {
      onConfirmed(actual);
      showToast(tr(changed === "decoder" ? "chromaPlaybackFallback" : actual ? "chroma444Enabled" : "switchedToStandard420"));
    }
  };
  return { requested, applied, pending, reset, toggle, downgrade, onState };
}
