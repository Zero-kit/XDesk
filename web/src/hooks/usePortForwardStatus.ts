import { createContext, useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { forwardRequest, forwardTemplatesEvent, type ForwardStatus } from "../lib/portForward";
import { sameRows } from "../lib/sameRows";
import { useVisiblePoll } from "./useVisiblePoll";
import { accountSyncOwner, subscribeAccountSync } from "../lib/accountSync";

export const ForwardRulesContext = createContext<ForwardStatus[]>([]);

export function usePortForwardStatus(enabled: boolean) {
  const owner = useSyncExternalStore(subscribeAccountSync, accountSyncOwner, () => "");
  const [state, setState] = useState<{ owner: string; rules: ForwardStatus[]; error?: unknown }>();
  const [syncError, setSyncError] = useState<{ owner: string; error: unknown }>();
  const reading = useRef("");
  const refresh = useCallback(async () => {
    if (!enabled || !owner || reading.current === owner) return;
    reading.current = owner;
    try {
      const rules = await forwardRequest<ForwardStatus[]>({ action: "status" }, owner);
      if (accountSyncOwner() !== owner) return;
      if (!Array.isArray(rules)) throw new Error("port_forward_protocol_error");
      setState(previous => previous?.owner === owner && !previous.error && sameRows(previous.rules, rules)
        ? previous : { owner, rules });
    } catch (failure) {
      if (accountSyncOwner() === owner) {
        setState(previous => ({ owner, rules: previous?.owner === owner ? previous.rules : [], error: failure ?? "port_forward_helper_missing" }));
      }
    } finally {
      if (reading.current === owner) reading.current = "";
    }
  }, [enabled, owner]);
  useVisiblePoll(enabled && Boolean(owner), 1500, refresh);
  useEffect(() => {
    if (!enabled || !owner) return;
    window.addEventListener("focus", refresh);
    const onTemplates = (event: Event) => {
      const detail = (event as CustomEvent<unknown>).detail;
      setSyncError(detail ? { owner, error: detail } : undefined);
      void refresh();
    };
    window.addEventListener(forwardTemplatesEvent, onTemplates);
    return () => {
      window.removeEventListener("focus", refresh);
      window.removeEventListener(forwardTemplatesEvent, onTemplates);
    };
  }, [enabled, owner, refresh]);
  const current = state?.owner === owner ? state : undefined;
  const error = current?.error ?? (syncError?.owner === owner ? syncError.error : undefined);
  return { rules: current?.rules ?? [], loading: enabled && !current && error == null, error, refresh };
}
