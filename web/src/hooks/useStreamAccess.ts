import { useCallback, useEffect, useRef, useState } from "react";
import { isViewOnlyControlMessage } from "../lib/streamControl";
import type { useStreamChannels } from "./useStreamChannels";

interface AccessOptions {
  deviceOS?: string;
  requiresViewOnly: boolean;
  preferredViewOnly: boolean;
  sendInput: ReturnType<typeof useStreamChannels>["sendInputRt"];
  sendControl: ReturnType<typeof useStreamChannels>["sendCtrl"];
  beforeBlock: () => void;
  onChange: (next: boolean) => void;
}

// The ref gates in-flight callbacks immediately. Release held input and
// cancel pending transfers while the ordered channel still accepts them.
export function useStreamAccess({
  deviceOS, requiresViewOnly, preferredViewOnly, sendInput, sendControl, beforeBlock, onChange,
}: AccessOptions) {
  const [viewOnly, setViewOnly] = useState(() => requiresViewOnly || preferredViewOnly);
  const waitingForDeviceOS = useRef(!deviceOS);
  const viewOnlyRef = useRef(viewOnly);
  const sendInputRt = useCallback((payload: Uint8Array) => !viewOnlyRef.current && sendInput(payload), [sendInput]);
  const sendCtrl = useCallback((message: string | Uint8Array) => {
    if (viewOnlyRef.current && !isViewOnlyControlMessage(message)) return false;
    return sendControl(message);
  }, [sendControl]);

  const changeViewOnly = (next: boolean) => {
    if (next === viewOnlyRef.current) return;
    if (next) beforeBlock();
    viewOnlyRef.current = next;
    setViewOnly(next);
    onChange(next);
  };

  const toggleViewOnly = () => {
    if (!requiresViewOnly) changeViewOnly(!viewOnlyRef.current);
  };
  const changeViewOnlyRef = useRef(changeViewOnly);
  changeViewOnlyRef.current = changeViewOnly;
  useEffect(() => {
    if (requiresViewOnly) changeViewOnlyRef.current(true);
    else if (waitingForDeviceOS.current) changeViewOnlyRef.current(preferredViewOnly);
    waitingForDeviceOS.current = !deviceOS;
  }, [deviceOS, preferredViewOnly, requiresViewOnly]);

  const toggleViewOnlyRef = useRef(toggleViewOnly);
  toggleViewOnlyRef.current = toggleViewOnly;
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.repeat || event.isComposing || event.getModifierState("AltGraph") || !event.ctrlKey || !event.altKey || event.code !== "KeyV" || requiresViewOnly) return;
      if (event.target instanceof HTMLElement && (event.target.isContentEditable || event.target.closest("input, textarea, select, [data-stream-local-input]"))) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      toggleViewOnlyRef.current();
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [requiresViewOnly]);
  return { viewOnly, viewOnlyRef, toggleViewOnly, sendInputRt, sendCtrl };
}
