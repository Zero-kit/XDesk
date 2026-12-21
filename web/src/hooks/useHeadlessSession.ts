import { useLocalizedText } from "../i18n/useLocalizedText";
import { controlError, serverMessage, localizeControl, type ControlMessages } from "../i18n/errors.ts";
import { tr } from "../i18n/index.ts";
import { useCallback, useEffect, useRef, useState } from "react";
import { fetchWSTicket, SignalingEnvelope, SignalingSocket } from "../lib/api";
import { getWsBaseUrl } from "../lib/platform";

export type HeadlessMode = "files" | "terminal" | "workspace";
export type HeadlessStatus = "connecting" | "connected" | "error";

export interface HeadlessControlPacket extends ControlMessages {
  type: string;
  [key: string]: unknown;
}

interface UseHeadlessSessionOptions {
  enabled: boolean;
  deviceId: string;
  initialMode: HeadlessMode;
  onControlPacket: (pkt: HeadlessControlPacket) => void;
}

export function useHeadlessSession({
  enabled,
  deviceId,
  initialMode,
  onControlPacket,
}: UseHeadlessSessionOptions) {
  const [status, setStatus] = useState<HeadlessStatus>("connecting");
  const [error, setError] = useLocalizedText();
  const [remoteOS, setRemoteOS] = useState("");

  const onPacketRef = useRef(onControlPacket);
  onPacketRef.current = onControlPacket;

  const sockRef = useRef<SignalingSocket | null>(null);
  const relayWsRef = useRef<WebSocket | null>(null);
  const sessionIdRef = useRef("");
  const encoderRef = useRef(new TextEncoder());
  const decoderRef = useRef(new TextDecoder());
  const closedByUserRef = useRef(false);

  const sendCtrl = useCallback((jsonText: string): boolean => {
    const ws = relayWsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return false;
    const body = encoderRef.current.encode(jsonText);
    const pkt = new Uint8Array(1 + body.length);
    pkt[0] = 0x03;
    pkt.set(body, 1);
    ws.send(pkt);
    return true;
  }, []);

  const cleanup = useCallback(() => {
    const sock = sockRef.current;
    const sid = sessionIdRef.current;
    if (sock && sid) {
      sock.send({ type: "rtc.hangup", to: deviceId, session_id: sid });
    }
    sock?.close();
    sockRef.current = null;
    if (relayWsRef.current) {
      relayWsRef.current.onclose = null;
      relayWsRef.current.onerror = null;
      relayWsRef.current.onmessage = null;
      relayWsRef.current.close();
      relayWsRef.current = null;
    }
  }, [deviceId]);

  const connect = useCallback(() => {
    cleanup();
    closedByUserRef.current = false;
    setStatus("connecting");
    setError("");

    const sid = `hl_${Math.random().toString(36).slice(2, 10)}${Date.now().toString(36)}`;
    sessionIdRef.current = sid;

    const sock = new SignalingSocket("controller");
    sockRef.current = sock;

    let startedRelay = false;
    const startRelay = async () => {
      if (startedRelay || sockRef.current !== sock) return;
      startedRelay = true;
      try {
        const res = await fetchWSTicket();
        if (sockRef.current !== sock) return;
        if (!res.ticket) {
          setStatus("error");
          setError(() => tr("couldNotGetConnectionTicket"));
          cleanup();
          return;
        }
        const url = `${getWsBaseUrl()}/ws/relay?session_id=${encodeURIComponent(sid)}&role=controller&ticket=${encodeURIComponent(res.ticket)}`;
        const ws = new WebSocket(url);
        ws.binaryType = "arraybuffer";
        relayWsRef.current = ws;

        ws.onopen = () => {
          if (relayWsRef.current !== ws) return;
          sock.send({
            type: "relay.request",
            to: deviceId,
            session_id: sid,
            payload: { mode: initialMode },
          });
        };

        ws.onmessage = (ev) => {
          if (relayWsRef.current !== ws) return;
          if (!(ev.data instanceof ArrayBuffer)) return;
          const bytes = new Uint8Array(ev.data);
          if (bytes.length < 2 || bytes[0] !== 0x03) return;
          const text = decoderRef.current.decode(bytes.subarray(1));
          try {
            const pkt = JSON.parse(text) as HeadlessControlPacket;
            if (pkt.error_code || pkt.message_code) localizeControl(pkt);
            if (pkt.type === "session.denied") {
              setError(() => controlError(pkt) || tr("hostAccessDenied"));
              setStatus("error");
              cleanup();
              return;
            }
            if (pkt.type === "session.ready" && pkt.mode === initialMode) {
              setStatus("connected");
              setError("");
              if (typeof pkt.os === "string" && pkt.os) {
                setRemoteOS(pkt.os);
              }
            }
            onPacketRef.current(pkt);
          } catch {
            // ignore non-JSON control packets
          }
        };

        ws.onerror = () => {
          if (relayWsRef.current !== ws) return;
          setStatus("error");
          setError(() => tr("relayConnectionFailed"));
          cleanup();
        };

        ws.onclose = () => {
          if (relayWsRef.current !== ws || closedByUserRef.current) return;
          setStatus("error");
          setError(() => tr("disconnected"));
          cleanup();
        };
      } catch (err) {
        if (sockRef.current !== sock) return;
        setStatus("error");
        setError(() => err instanceof Error ? err.message : tr("connectionFailed"));
        cleanup();
      }
    };

    sock.onMessage((msg: SignalingEnvelope) => {
      if (sockRef.current !== sock) return;
      if (msg.type === "ws.ready") {
        void startRelay();
      } else if (msg.type === "rtc.error" && (!msg.session_id || msg.session_id === sid)) {
        setStatus("error");
        setError(() => msg.error ? serverMessage(msg.error) : tr("connectionFailed"));
        cleanup();
      }
    });

    sock.connect();
  }, [cleanup, deviceId, initialMode]);

  useEffect(() => {
    if (!enabled) return;
    connect();
    return () => {
      closedByUserRef.current = true;
      cleanup();
    };
  }, [enabled, connect, cleanup]);

  useEffect(() => {
    if (!enabled || status !== "connecting") return;
    const timeout = setTimeout(() => {
      cleanup();
      setError(() => tr("hostTimeout"));
      setStatus("error");
    }, 20000);
    return () => clearTimeout(timeout);
  }, [enabled, status, cleanup]);

  return {
    status,
    error,
    remoteOS,
    sendCtrl,
    buffered: () => relayWsRef.current?.bufferedAmount ?? 0,
    reconnect: connect,
    disconnect: () => {
      closedByUserRef.current = true;
      cleanup();
    },
  };
}
