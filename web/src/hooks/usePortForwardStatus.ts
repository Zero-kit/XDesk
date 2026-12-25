import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { forwardRequest, forwardTemplatesEvent, type ForwardStatus } from "../lib/portForward";
import { accountSyncOwner, subscribeAccountSync } from "../lib/accountSync";

export function usePortForwardStatus(enabled: boolean) {
  const owner = useSyncExternalStore(subscribeAccountSync, accountSyncOwner, () => "");
  const [state, setState] = useState<{ owner: string; rules: ForwardStatus[]; error?: unknown }>();
  const [syncError, setSyncError] = useState<{ owner: string; error: unknown }>();
  const reading = useRef("");
  const refresh = useCallback(async () => {
    if (!enabled || !owner || reading.current === owner) return;
    reading.current = owner;
    try {
      const next = await forwardRequest<ForwardStatus[]>({ action: "status" }, owner);
      if (accountSyncOwner() === owner) setState({ owner, rules: next });
    } catch (failure) {
      if (accountSyncOwner() === owner) setState({ owner, rules: [], error: failure });
    } finally {
      if (reading.current === owner) reading.current = "";
    }
  }, [enabled, owner]);
  useEffect(() => {
    if (!enabled) return;
    void refresh();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refresh();
    }, 1500);
    window.addEventListener("focus", refresh);
    const onTemplates = (event: Event) => {
      const detail = (event as CustomEvent<unknown>).detail;
      setSyncError(detail ? { owner, error: detail } : undefined);
      void refresh();
    };
    window.addEventListener(forwardTemplatesEvent, onTemplates);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("focus", refresh);
      window.removeEventListener(forwardTemplatesEvent, onTemplates);
    };
  }, [enabled, owner, refresh]);
  const error = (state?.owner === owner ? state.error : undefined) ?? (syncError?.owner === owner ? syncError.error : undefined);
  return { rules: state?.owner === owner ? state.rules : [], error, refresh };
}
