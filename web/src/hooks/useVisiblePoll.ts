import { useEffect } from "react";

// Start on entry/return, pause while hidden. Slow reads never stack up on a timer.
// Native IPC cannot be cancelled, so callers also check the signal before publishing.
export function useVisiblePoll(enabled: boolean, intervalMs: number, read: (signal: AbortSignal) => Promise<void>) {
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    let timer: number | undefined;
    let running = false;
    const refresh = async () => {
      window.clearTimeout(timer);
      if (running || document.hidden) return;
      running = true;
      try {
        await read(controller.signal);
      } finally {
        running = false;
        if (!controller.signal.aborted && !document.hidden) timer = window.setTimeout(refresh, intervalMs);
      }
    };
    void refresh();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [enabled, intervalMs, read]);
}
