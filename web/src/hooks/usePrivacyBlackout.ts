import { useEffect, useRef, useState } from "react";
import { tr } from "../i18n/index.ts";

interface Options {
  sendCtrl: (message: string) => boolean;
  showToast: (message: string, durationMs?: number) => void;
}

export function usePrivacyBlackout({ sendCtrl, showToast }: Options) {
  const [enabled, setEnabled] = useState(false);
  const [complete, setComplete] = useState(true);
  const [pending, setPending] = useState(false);
  const request = useRef<{ id: string; desired: boolean; timer: number } | null>(null);
  const sequence = useRef(0);

  const clearRequest = () => {
    if (request.current) window.clearTimeout(request.current.timer);
    request.current = null;
  };
  useEffect(() => clearRequest, []);

  const reset = () => {
    clearRequest();
    setEnabled(false);
    setComplete(true);
    setPending(false);
  };
  const toggle = () => {
    if (request.current) return;
    const id = "privacy-" + ++sequence.current;
    const desired = !enabled;
    if (!sendCtrl(JSON.stringify({ type: "privacy.toggle", id, enabled: desired }))) {
      showToast(tr("controlChannelDisconnected"));
      return;
    }
    setPending(true);
    const timer = window.setTimeout(() => {
      if (request.current?.id !== id) return;
      request.current = null;
      setPending(false);
      setComplete(false);
      showToast(tr("privacyUnconfirmed"), 5000);
    }, 12000);
    request.current = { id, desired, timer };
  };
  const onState = (active: boolean, applied: boolean, id?: string) => {
    const current = request.current;
    if (id && current && id !== current.id) return;
    setEnabled(active);
    setComplete(applied);
    // The initial snapshot and changes from another viewer aren't replies.
    const reply = current && current.id === id;
    if (reply) {
      clearRequest();
      setPending(false);
    }
    if (!applied || (reply && active !== current.desired)) {
      showToast(tr(active ? "privacyPartial" : "privacyFailed"), 5000);
    } else if (reply) {
      showToast(tr(active ? "privacyEnabled" : "physicalScreenRestored"));
    }
  };
  return { enabled, complete, pending, toggle, onState, reset };
}
