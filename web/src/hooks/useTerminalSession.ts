import { useCallback, useEffect, useRef } from "react";
import { useHeadlessSession, type HeadlessControlPacket } from "./useHeadlessSession";

type Listener = (pkt: HeadlessControlPacket) => void;

// A window owns one transport. Each tab registers only its current shell;
// delayed output from a closed or restarted PTY has no destination.
export function useTerminalSession(deviceId: string, active: number) {
  const listeners = useRef(new Map<string, Listener>());
  const session = useHeadlessSession({
    initialMode: "terminal",
    deviceId,
    onControlPacket(pkt) {
      if (pkt.type.startsWith("pty.") && typeof pkt.id === "string") {
        listeners.current.get(pkt.id)?.(pkt);
      }
    },
  });
  const subscribe = useCallback((id: string, listener: Listener) => {
    listeners.current.set(id, listener);
    return () => {
      if (listeners.current.get(id) === listener) listeners.current.delete(id);
    };
  }, []);
  const previous = useRef(active);
  useEffect(() => {
    if (active !== previous.current && session.status === "connected") {
      session.sendCtrl(JSON.stringify({ type: "tool.active" }));
    }
    previous.current = active;
  }, [active, session.status, session.sendCtrl]);
  return { ...session, subscribe };
}
