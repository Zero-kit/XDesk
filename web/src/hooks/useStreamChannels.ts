import { useCallback, useRef } from "react";
import type { WSRelayPlayer } from "../lib/wsRelayPlayer";

export function useStreamChannels() {
  const inputRtRef = useRef<RTCDataChannel | null>(null);
  const ctrlChRef = useRef<RTCDataChannel | null>(null);
  const wsRelayRef = useRef<WSRelayPlayer | null>(null);
  const transportModeRef = useRef<"p2p" | "ws-relay">("p2p");

  const sendInputRt = useCallback((payload: Uint8Array): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      wsRelayRef.current.sendInputBinary(payload);
      return true;
    }
    const ch = inputRtRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(payload as Uint8Array<ArrayBuffer>);
    return true;
  }, []);

  const sendCtrl = useCallback((jsonText: string): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      return wsRelayRef.current.sendCtrl(jsonText);
    }
    const ch = ctrlChRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(jsonText);
    return true;
  }, []);

  const buffered = () => transportModeRef.current === "ws-relay"
    ? wsRelayRef.current?.bufferedAmount ?? 0
    : ctrlChRef.current?.bufferedAmount ?? 0;

  return { transportModeRef, inputRtRef, ctrlChRef, wsRelayRef, sendInputRt, sendCtrl, buffered };
}
