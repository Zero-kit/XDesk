import { useCallback, useEffect, useRef, useState } from "react";
import { useHeadlessSession, type HeadlessControlPacket, type HeadlessStatus } from "./useHeadlessSession";

export interface TerminalState {
  status: HeadlessStatus;
  remoteOS: string;
  shell: string;
  exited: boolean;
  reconnect: () => void;
}

// Each mounted tab owns its signaling socket, relay, and exactly one PTY.
export function useTerminalSession(deviceId: string, active: boolean) {
  const listener = useRef<(pkt: HeadlessControlPacket) => void>();
  const [shell, setShell] = useState("");
  const [exited, setExited] = useState(false);
  const session = useHeadlessSession({
    initialMode: "terminal",
    deviceId,
    onControlPacket(pkt) {
      if (pkt.type.startsWith("pty.")) listener.current?.(pkt);
    },
  });
  const subscribe = useCallback((fn: (pkt: HeadlessControlPacket) => void) => {
    listener.current = fn;
    return () => {
      listener.current = undefined;
    };
  }, []);
  const onShell = useCallback((name: string, ended: boolean) => {
    setShell(name);
    setExited(ended);
  }, []);
  const wasActive = useRef(active);
  useEffect(() => {
    if (active && !wasActive.current && session.status === "connected") {
      session.sendCtrl(JSON.stringify({ type: "tool.active" }));
    }
    wasActive.current = active;
  }, [active, session.status, session.sendCtrl]);
  return { ...session, shell, exited, subscribe, onShell };
}
