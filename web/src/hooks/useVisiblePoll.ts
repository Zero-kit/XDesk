import { useEffect } from "react";

// Start on entry/return, pause while hidden. Slow reads never stack up on a timer.
// Native IPC cannot be cancelled, so callers also check the signal before publishing.
export function useVisiblePoll(enabled: boolean, intervalMs: number, read: (signal: AbortSignal) => Promise<void>, event?: string) {
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    let timer: number | undefined;
    let running = false;
    let pending = false;
    const refresh = async () => {
      window.clearTimeout(timer);
      if (controller.signal.aborted || document.hidden) return;
      if (running) {
        pending = true;
        return;
      }
      pending = false;
      running = true;
      try {
        await read(controller.signal);
      } finally {
        running = false;
        if (!controller.signal.aborted && !document.hidden) timer = window.setTimeout(refresh, pending ? 0 : intervalMs);
      }
    };
    let unlisten: (() => void) | undefined;
    if (event) {
      // Read after subscribing so changes during listener setup are included.
      void import("@tauri-apps/api/event").then(({ listen }) => listen(event, refresh))
        .then(stop => { if (controller.signal.aborted) stop(); else unlisten = stop; })
        .catch(() => { /* Older shells still get periodic reads. */ })
        .finally(refresh);
    } else void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      unlisten?.();
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [enabled, intervalMs, read, event]);
}
