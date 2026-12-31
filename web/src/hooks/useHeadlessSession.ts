import { controllerKey } from "../lib/pairing";
import { SecureRelay } from "../lib/secureRelay";
import { RelaySender } from "../lib/wsRelaySender";
import { useLocalizedText } from "../i18n/useLocalizedText";
import { controlError, serverMessage, localizeControl, type ControlMessages } from "../i18n/errors.ts";
import { tr } from "../i18n/index.ts";
import { useCallback, useEffect, useRef, useState } from "react";
import { fetchWSTicket, SignalingEnvelope, SignalingSocket } from "../lib/api";
import type { HeadlessMode } from "../lib/toolWindow";
import { decodeFileChunk, FILE_DOWNLOAD } from "../lib/fileProtocol";
import { getWsBaseUrl } from "../lib/platform";


export type HeadlessStatus = "connecting" | "connected" | "error";

export interface HeadlessControlPacket extends ControlMessages {
  type: string;
  [key: string]: unknown;
}

interface UseHeadlessSessionOptions {
  deviceId: string;
  initialMode: HeadlessMode;
  onControlPacket: (pkt: HeadlessControlPacket) => void;
}

export function useHeadlessSession({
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
  const relayWsRef = useRef<SecureRelay | null>(null);
  const sessionIdRef = useRef("");
  const handshake = useRef<{ timer: ReturnType<typeof setTimeout>; controller: AbortController }>();
  const retryTimer = useRef<ReturnType<typeof setTimeout>>();
  const keepalive = useRef<ReturnType<typeof setInterval>>();
  const [sender] = useState(() => new RelaySender());
  const decoderRef = useRef(new TextDecoder());

  const sendCtrl = useCallback((message: string | Uint8Array): boolean => {
    return sender.send(relayWsRef.current, 0x03, message);
  }, [sender]);

  const cleanup = useCallback(() => {
    clearInterval(keepalive.current);
    keepalive.current = undefined;
    clearTimeout(retryTimer.current);
    retryTimer.current = undefined;
    clearTimeout(handshake.current?.timer);
    handshake.current?.controller.abort();
    handshake.current = undefined;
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

  const dial = useCallback(function dial(retryAvailable: boolean) {
    cleanup();
    setStatus("connecting");
    setError("");

    if (!globalThis.crypto?.subtle) {
      setStatus("error");
      setError(() => tr("pairRequired"));
      return;
    }
    const sid = "hl_" + crypto.randomUUID();
    sessionIdRef.current = sid;

    const sock = new SignalingSocket("controller");
    sockRef.current = sock;
    const controller = new AbortController();
    handshake.current = {
      controller,
      timer: setTimeout(() => {
        if (sockRef.current !== sock) return;
        cleanup();
        setError(() => tr("hostTimeout"));
        setStatus("error");
      }, 20_000),
    };

    let startedRelay = false;
    const startRelay = async () => {
      if (startedRelay || sockRef.current !== sock) return;
      startedRelay = true;
      try {
        const key = await controllerKey(deviceId).catch(() => null);
        if (sockRef.current !== sock) return;
        if (!key) {
          setStatus("error");
          setError(() => tr("pairRequired"));
          cleanup();
          return;
        }
        const res = await fetchWSTicket(controller.signal);
        if (sockRef.current !== sock) return;
        if (!res.ticket) {
          setStatus("error");
          setError(() => tr("couldNotGetConnectionTicket"));
          cleanup();
          return;
        }
        const url = `${getWsBaseUrl()}/ws/relay?session_id=${encodeURIComponent(sid)}&role=controller&ticket=${encodeURIComponent(res.ticket)}`;
        const ws = new SecureRelay(url, initialMode + "/" + sid, key);
        relayWsRef.current = ws;
        let stage: "upgrade" | "handshake" | "connected" = "upgrade";

        ws.onopen = () => {
          if (relayWsRef.current !== ws) return;
          stage = "handshake";
          const requested = sock.send({
            type: "relay.request",
            to: deviceId,
            session_id: sid,
            payload: { mode: initialMode },
          });
          if (!requested) {
            setStatus("error");
            setError(() => tr("connectionInterrupted"));
            cleanup();
          }
        };

        ws.onmessage = (ev) => {
          if (relayWsRef.current !== ws) return;
          if (!(ev.data instanceof ArrayBuffer)) return;
          const bytes = new Uint8Array(ev.data);
          if (bytes.length < 2 || bytes[0] !== 0x03) return;
          if (bytes[1] === FILE_DOWNLOAD && initialMode === "files") {
            const chunk = decodeFileChunk(bytes.subarray(1));
            if (chunk) onPacketRef.current(chunk);
            return;
          }
          const text = decoderRef.current.decode(bytes.subarray(1));
          try {
            const pkt = JSON.parse(text) as HeadlessControlPacket;
            if (pkt.type === "relay.pong") return;
            if (pkt.error_code || pkt.message_code) localizeControl(pkt);
            if (pkt.type === "session.denied") {
              setError(() => controlError(pkt) || tr("hostAccessDenied"));
              setStatus("error");
              cleanup();
              return;
            }
            if (pkt.type === "session.ready" && pkt.mode === initialMode) {
              if (stage === "connected") return;
              stage = "connected";
              clearTimeout(handshake.current?.timer);
              handshake.current = undefined;
              // Signaling owns the grant. Tool traffic only refreshes the
              // separate relay socket. Neither ping represents user activity.
              keepalive.current = setInterval(() => {
                if (sockRef.current !== sock || relayWsRef.current !== ws) return;
                sock.send({ type: "ping" });
                if (ws.bufferedAmount === 0) {
                  sendCtrl(JSON.stringify({ type: "relay.ping", ts: performance.now() }));
                }
              }, 20_000);
              if (initialMode === "files") sendCtrl(JSON.stringify({ type: "tool.active" }));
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

        ws.onerror = (authentication) => {
          if (relayWsRef.current !== ws) return;
          console.warn("[ws-relay] controller transport error", {
            session: sid, mode: initialMode, stage, authentication: !!authentication,
          });
          // No offer was sent before onopen. Retry a transient upgrade failure
          // once with a fresh ticket and session, without replaying tool work.
          if (retryAvailable && initialMode === "files" && stage === "upgrade" && !authentication) {
            cleanup();
            retryTimer.current = setTimeout(() => dial(false), 350);
            return;
          }
          setStatus("error");
          const errorKey = authentication ? "pairMismatch" : stage === "connected" ? "connectionInterrupted" : "relayConnectionFailed";
          setError(() => tr(errorKey));
          cleanup();
        };

        ws.onclose = () => {
          if (relayWsRef.current !== ws) return;
          console.warn("[ws-relay] controller transport closed", { session: sid, mode: initialMode, stage });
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
      if (msg.type === "protocol.error") {
        setStatus("error");
        setError(() => tr("protocolMismatch"));
        cleanup();
      } else if (msg.type === "ws.ready") {
        void startRelay();
      } else if (msg.type === "rtc.error" && (!msg.session_id || msg.session_id === sid)) {
        setStatus("error");
        setError(() => msg.error ? serverMessage(msg.error) : tr("connectionFailed"));
        cleanup();
      }
    });

    sock.connect();
  }, [cleanup, deviceId, initialMode, sendCtrl]);

  const connect = useCallback(() => dial(true), [dial]);

  useEffect(() => {
    connect();
    return cleanup;
  }, [connect, cleanup]);

  return {
    status,
    error,
    remoteOS,
    sendCtrl,
    buffered: () => relayWsRef.current?.bufferedAmount ?? 0,
    reconnect: connect,
  };
}
