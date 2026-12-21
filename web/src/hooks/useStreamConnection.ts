import { serverMessage } from "../i18n/errors.ts";
import { type MessageKey, tr } from "../i18n/index.ts";
import { MutableRefObject, useEffect, useRef } from "react";
import { SignalingEnvelope, SignalingSocket } from "../lib/api";
import { ControllerPreferences } from "../lib/prefs";
import { StreamRetry } from "../lib/streamRetry";
import { VideoWatch } from "../lib/videoWatch";
import { WSRelayPlayer } from "../lib/wsRelayPlayer";
import { AbrState, StreamStats } from "./useStreamStatsAndAbr";

export type ConnState = "connecting" | "connected" | "error";

interface UseStreamConnectionParams {
  deviceId: string;
  iceServers: RTCIceServer[];
  transportPrefRef: MutableRefObject<ControllerPreferences["transportMode"]>;
  codecPrefRef: MutableRefObject<ControllerPreferences["codec"]>;
  userCeilingQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  requestedQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  abrStateRef: MutableRefObject<AbrState>;
  audioEnabledRef: MutableRefObject<boolean>;
  audioOn: boolean;
  transportMode: "p2p" | "ws-relay";
  transportModeRef: MutableRefObject<"p2p" | "ws-relay">;
  videoRef: MutableRefObject<HTMLVideoElement | null>;
  canvasRef: MutableRefObject<HTMLCanvasElement | null>;
  pcRef: MutableRefObject<RTCPeerConnection | null>;
  inputRtRef: MutableRefObject<RTCDataChannel | null>;
  ctrlChRef: MutableRefObject<RTCDataChannel | null>;
  socketRef: MutableRefObject<SignalingSocket | null>;
  wsRelayRef: MutableRefObject<WSRelayPlayer | null>;
  sessionIdRef: MutableRefObject<string>;
  watchRef: MutableRefObject<VideoWatch>;
  retryRef: MutableRefObject<StreamRetry>;
  mediaBytesRef: MutableRefObject<number>;
  clipToastTimerRef: MutableRefObject<number | null>;
  setTransportMode: (m: "p2p" | "ws-relay") => void;
  setConnState: (s: ConnState) => void;
  setConnStage: (s: string) => void;
  setConnError: (s: string) => void;
  setAudioHint: (s: MessageKey) => void;
  setAudioOn: (v: boolean) => void;
  onAutoplayAudioBlocked?: () => void;
  setStats: (s: StreamStats) => void;
  resetReportedState: () => void;
  presented: () => void;
  sendCtrl: (jsonText: string) => boolean;
  sendStreamPrefs: () => boolean;
  handleControlMessage: (rawText: string) => void | Promise<void>;
}

export function useStreamConnection(p: UseStreamConnectionParams) {
  const p2pFallbackTimerRef = useRef<number | null>(null);

  const clearP2PFallbackTimer = () => {
    if (p2pFallbackTimerRef.current !== null) {
      window.clearTimeout(p2pFallbackTimerRef.current);
      p2pFallbackTimerRef.current = null;
    }
  };

  const retryConnection = (sock: SignalingSocket, message: string) => {
    if (p.socketRef.current !== sock) return;
    p.setConnState("error");
    p.setConnError(message + tr("reconnectingSuffix"));
    p.retryRef.current.schedule(() => {
      if (p.socketRef.current === sock) startConnection();
    });
  };

  const startWSRelayFallback = (sock: SignalingSocket, reason = tr("connectingViaWsRelay")) => {
    if (p.socketRef.current !== sock || p.transportModeRef.current === "ws-relay") return;
    clearP2PFallbackTimer();
    p.pcRef.current?.close();
    p.pcRef.current = null;
    p.inputRtRef.current = null;
    p.ctrlChRef.current = null;

    p.transportModeRef.current = "ws-relay";
    p.resetReportedState();
    p.setTransportMode("ws-relay");
    p.setConnStage(reason);

    p.wsRelayRef.current?.close();
    p.watchRef.current = new VideoWatch();
    const relayWatch = p.watchRef.current;
    p.wsRelayRef.current = new WSRelayPlayer({
      sessionId: p.sessionIdRef.current,
      canvas: p.canvasRef.current,
      audioEnabled: p.audioEnabledRef.current,
      onAudioBlocked: (message, autoplayBlocked) => {
        p.setAudioHint(message);
        p.setAudioOn(false);
        if (autoplayBlocked) p.onAutoplayAudioBlocked?.();
      },
      onPacket: (bytes, video) => {
        if (p.watchRef.current !== relayWatch) return;
        p.mediaBytesRef.current += bytes;
        if (video) relayWatch.packet(performance.now());
      },
      onFrame: () => {
        if (p.watchRef.current === relayWatch) p.presented();
      },
      onOpen: () => {
        relayWatch.start(performance.now());
        if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
        p.sendStreamPrefs();
      },
      onFirstFrame: () => {
        p.sendStreamPrefs();
      },
      onControlMessage: (text) => {
        void p.handleControlMessage(text);
      },
      onStats: (nextStats) => {
        if (p.watchRef.current === relayWatch) p.setStats(nextStats);
      },
      onError: (msg) => {
        if (p.watchRef.current !== relayWatch) return;
        relayWatch.failed = true;
        p.setConnState("error");
        p.setConnError(msg);
      },
      onClose: () => {
        if (p.watchRef.current === relayWatch && p.transportModeRef.current === "ws-relay") {
          retryConnection(sock, tr("singlePortRelayDisconnected"));
        }
      },
    });

    sock.send({
      type: "relay.request",
      to: p.deviceId,
      session_id: p.sessionIdRef.current,
    });
  };

  const startConnection = () => {
    p.watchRef.current = new VideoWatch();
    p.retryRef.current.cancel();
    clearP2PFallbackTimer();
    p.requestedQualityRef.current = p.userCeilingQualityRef.current;
    p.abrStateRef.current = {
      badStreak: 0,
      goodStreak: 0,
      lastSwitchAt: 0,
      activeQuality: p.userCeilingQualityRef.current,
    };
    p.socketRef.current?.send({ type: "rtc.hangup", to: p.deviceId, session_id: p.sessionIdRef.current });
    p.socketRef.current?.close();
    p.pcRef.current?.close();
    if (p.videoRef.current) p.videoRef.current.srcObject = null;
    p.sessionIdRef.current = "rtc_" + Math.random().toString(36).slice(2) + Date.now().toString(36);
    p.wsRelayRef.current?.close();
    p.wsRelayRef.current = null;
    p.transportModeRef.current = "p2p";
    p.resetReportedState();
    p.setTransportMode("p2p");
    p.setConnState("connecting");
    p.setConnStage(
      p.transportPrefRef.current === "ws-relay"
        ? tr("connectingViaWsRelay")
        : p.transportPrefRef.current === "turn"
          ? tr("connectingViaTurnRelay")
          : tr("tryingP2pTurn"),
    );
    p.setConnError("");

    const sock = new SignalingSocket("controller");
    p.socketRef.current = sock;

    const pc = new RTCPeerConnection({
      iceServers: p.iceServers,
      ...(p.transportPrefRef.current === "turn" ? { iceTransportPolicy: "relay" as const } : {}),
    });
    p.pcRef.current = pc;
    const remoteStream = new MediaStream();
    const active = () => p.socketRef.current === sock && p.pcRef.current === pc;
    const earlyIce: RTCIceCandidateInit[] = [];
    let signalingReady = false;

    const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
    if (
      typeof RTCRtpReceiver !== "undefined" &&
      typeof RTCRtpReceiver.getCapabilities === "function" &&
      typeof videoTransceiver.setCodecPreferences === "function"
    ) {
      try {
        const caps = RTCRtpReceiver.getCapabilities("video")?.codecs ?? [];
        if (caps.length > 0) {
          const pref = p.codecPrefRef.current;
          const hevc = caps.filter((c) => c.mimeType.toLowerCase() === "video/h265");
          const h264 = caps.filter((c) => c.mimeType.toLowerCase() === "video/h264");
          const rest = caps.filter((c) => {
            const m = c.mimeType.toLowerCase();
            return m !== "video/h265" && m !== "video/h264";
          });
          if (pref === "h264" && h264.length > 0) {
            videoTransceiver.setCodecPreferences([...h264, ...rest]);
          } else if (pref !== "h264" && hevc.length > 0) {
            videoTransceiver.setCodecPreferences([...hevc, ...h264, ...rest]);
          }
        }
      } catch {
        // Ignore browser-specific setCodecPreferences restrictions.
      }
    }
    pc.addTransceiver("audio", { direction: "recvonly" });

    const inputRt = pc.createDataChannel("input-rt", {
      ordered: false,
      maxRetransmits: 0,
    });
    p.inputRtRef.current = inputRt;
    inputRt.onclose = () => {
      if (active() && p.transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    p.ctrlChRef.current = ctrlCh;

    ctrlCh.onopen = () => {
      if (!active()) return;
      if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
      p.sendStreamPrefs();
    };

    ctrlCh.onclose = () => {
      if (active() && p.transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    ctrlCh.onmessage = async (ev) => {
      if (!active()) return;
      await p.handleControlMessage(ev.data as string);
    };

    pc.ontrack = (ev) => {
      if (!active()) return;
      const receiver = ev.receiver as RTCRtpReceiver & {
        playoutDelayHint?: number;
        jitterBufferTarget?: number;
      };
      if (receiver) {
        if ("playoutDelayHint" in receiver) {
          try {
            receiver.playoutDelayHint = 0;
          } catch {
            // ignore unsupported hint
          }
        }
        if ("jitterBufferTarget" in receiver) {
          try {
            receiver.jitterBufferTarget = 0;
          } catch {
            // ignore unsupported hint
          }
        }
      }
      if (!remoteStream.getTracks().some((t) => t.id === ev.track.id)) {
        remoteStream.addTrack(ev.track);
      }
      if (p.videoRef.current) {
        if (p.videoRef.current.srcObject !== remoteStream) {
          p.videoRef.current.srcObject = remoteStream;
        }
        void p.videoRef.current.play().catch(() => {
          if (active() && p.videoRef.current?.srcObject === remoteStream && p.audioEnabledRef.current) {
            p.setAudioHint("clickToEnableAudio");
            p.videoRef.current.muted = true;
            p.setAudioOn(false);
            p.onAutoplayAudioBlocked?.();
            void p.videoRef.current.play().catch(() => {});
          }
        });
      }
    };

    pc.onconnectionstatechange = () => {
      if (!active()) return;
      if (pc.connectionState === "connected") {
        clearP2PFallbackTimer();
        p.retryRef.current.reset();
        p.setConnState("connected");
        p.setConnError("");
        p.watchRef.current.start(performance.now());
      } else if (pc.connectionState === "failed") {
        if (p.transportModeRef.current === "p2p") {
          startWSRelayFallback(sock);
        } else {
          p.setConnState("error");
          p.setConnError(tr("hostDisconnected"));
        }
      } else if (pc.connectionState === "disconnected" && p.transportModeRef.current === "p2p") {
        clearP2PFallbackTimer();
        p2pFallbackTimerRef.current = window.setTimeout(() => {
          if (active() && pc.connectionState === "disconnected") startWSRelayFallback(sock);
        }, 3000);
      }
    };

    let offerSent = false;
    const localIce: RTCIceCandidateInit[] = [];
    const sendIce = (payload: RTCIceCandidateInit) =>
      sock.send({ type: "rtc.ice", to: p.deviceId, session_id: p.sessionIdRef.current, payload });
    pc.onicecandidate = (ev) => {
      if (!active() || !ev.candidate) return;
      const candidate = ev.candidate.toJSON();
      if (offerSent) sendIce(candidate);
      else if (localIce.length < 64) localIce.push(candidate);
    };

    sock.onMessage(async (msg: SignalingEnvelope) => {
      if (p.socketRef.current !== sock || (msg.session_id && msg.session_id !== p.sessionIdRef.current)) return;
      if (msg.type === "ws.ready" && signalingReady) {
        if (pc.connectionState !== "connected" && p.transportModeRef.current !== "ws-relay") startConnection();
        return;
      }
      if (!active() && msg.type !== "rtc.error") return;
      try {
        if (msg.type === "ws.ready") {
          signalingReady = true;
          if (p.transportPrefRef.current === "ws-relay") {
            startWSRelayFallback(sock, tr("connectingViaWsRelay"));
            return;
          }
          const offer = await pc.createOffer();
          if (!active()) return;
          await pc.setLocalDescription(offer);
          if (!active()) return;
          sock.send({
            type: "rtc.offer",
            to: p.deviceId,
            session_id: p.sessionIdRef.current,
            payload: offer,
          });
          offerSent = true;
          localIce.splice(0).forEach(sendIce);
          clearP2PFallbackTimer();
          const fallbackMs = p.transportPrefRef.current === "turn" ? 8000 : 5000;
          p2pFallbackTimerRef.current = window.setTimeout(() => {
            if (p.pcRef.current === pc && pc.connectionState !== "connected") {
              startWSRelayFallback(sock, tr("directTimeout"));
            }
          }, fallbackMs);
        } else if (msg.type === "rtc.answer" && msg.payload) {
          await pc.setRemoteDescription(
            new RTCSessionDescription(msg.payload as RTCSessionDescriptionInit),
          );
          for (const candidate of earlyIce.splice(0)) {
            if (!active()) return;
            await pc.addIceCandidate(candidate);
          }
        } else if (msg.type === "rtc.ice" && msg.payload) {
          const candidate = msg.payload as RTCIceCandidateInit;
          if (pc.remoteDescription) await pc.addIceCandidate(candidate);
          else if (earlyIce.length < 64) earlyIce.push(candidate);
        } else if (msg.type === "rtc.error") {
          clearP2PFallbackTimer();
          p.watchRef.current.failed = true;
          p.setConnState("error");
          p.wsRelayRef.current?.close();
          p.retryRef.current.cancel();
          p.setConnError(msg.error ? serverMessage(msg.error) : tr("connectionFailed"));
        }
      } catch {
        if (active() && msg.type !== "rtc.ice") startWSRelayFallback(sock);
      }
    });

    sock.connect();
  };

  useEffect(() => {
    if (p.transportMode === "ws-relay") {
      p.wsRelayRef.current?.setCanvas(p.canvasRef.current);
    }
  }, [p.transportMode]);

  useEffect(() => {
    p.audioEnabledRef.current = p.audioOn;
    p.wsRelayRef.current?.setAudioEnabled(p.audioOn);
    p.sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: p.audioOn }));
  }, [p.audioOn]);

  useEffect(() => {
    p.mediaBytesRef.current = 0;
    startConnection();
    return () => {
      p.retryRef.current.reset();
      clearP2PFallbackTimer();
      if (p.clipToastTimerRef.current !== null) {
        window.clearTimeout(p.clipToastTimerRef.current);
        p.clipToastTimerRef.current = null;
      }
      p.socketRef.current?.send({
        type: "rtc.hangup",
        to: p.deviceId,
        session_id: p.sessionIdRef.current,
      });
      p.socketRef.current?.close();
      p.socketRef.current = null;
      p.wsRelayRef.current?.close();
      p.pcRef.current?.close();
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
    };
  }, [p.deviceId]);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.hidden || !p.socketRef.current) return;
      const action = p.watchRef.current.next(performance.now());
      if (action === "reconnect") retryConnection(p.socketRef.current, tr("noVideoFrames"));
      else if (action) p.sendCtrl(JSON.stringify({ type: action }));
    }, 500);
    return () => clearInterval(timer);
  }, []);

  return { startConnection };
}
