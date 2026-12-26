import { useCallback, useRef } from "react";
import type { WSRelayPlayer } from "../lib/wsRelayPlayer";

// readyState can still be open when the RTC send buffer fills or the
// transport closes underneath us. Callers use false to retry or cancel.
function sendRTC(ch: RTCDataChannel | null, message: string | Uint8Array): boolean {
  if (!ch || ch.readyState !== "open") return false;
  try {
    if (typeof message === "string") ch.send(message);
    else ch.send(message as Uint8Array<ArrayBuffer>);
    return true;
  } catch {
    return false;
  }
}

export function useStreamChannels() {
  const inputRtRef = useRef<RTCDataChannel | null>(null);
  const ctrlChRef = useRef<RTCDataChannel | null>(null);
  const wsRelayRef = useRef<WSRelayPlayer | null>(null);
  const transportModeRef = useRef<"p2p" | "ws-relay">("p2p");

  const sendInputRt = useCallback((payload: Uint8Array): boolean => {
    if (transportModeRef.current === "ws-relay") {
      return wsRelayRef.current?.sendInputBinary(payload) ?? false;
    }
    return sendRTC(inputRtRef.current, payload);
  }, []);

  const sendCtrl = useCallback((message: string | Uint8Array): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      return wsRelayRef.current.sendCtrl(message);
    }
    return sendRTC(ctrlChRef.current, message);
  }, []);

  const buffered = () => transportModeRef.current === "ws-relay"
    ? wsRelayRef.current?.bufferedAmount ?? 0
    : ctrlChRef.current?.bufferedAmount ?? 0;

  return { transportModeRef, inputRtRef, ctrlChRef, wsRelayRef, sendInputRt, sendCtrl, buffered };
}
