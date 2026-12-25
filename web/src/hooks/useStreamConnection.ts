import { serverMessage } from "../i18n/errors.ts";
import { type MessageKey, tr } from "../i18n/index.ts";
import { MutableRefObject, useEffect, useRef } from "react";
import { PROTOCOL_VERSION, SignalingEnvelope, SignalingSocket } from "../lib/api";
import { ControllerPreferences } from "../lib/prefs";
import { StreamRetry } from "../lib/streamRetry";
import { VideoWatch } from "../lib/videoWatch";
import { WSRelayPlayer } from "../lib/wsRelayPlayer";
import { AbrState, StreamStats } from "./useStreamStatsAndAbr";

export type ConnState = "connecting" | "connected" | "error";

interface UseStreamConnectionParams {
  deviceId: string;
  relayCanProbe: MutableRefObject<() => boolean>;
  relayCanUpgrade: MutableRefObject<() => boolean>;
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
  const probeCleanup = useRef<(() => void) | null>(null);
  const standby = useRef<{
    relay: WSRelayPlayer;
    socket: SignalingSocket;
    session: string;
    watch: VideoWatch;
    timer: number;
  } | null>(null);
  const relayFirst = useRef(true);
  const nextProbeAt = useRef(0);
  const p2pFallbackTimerRef = useRef<number | null>(null);

  const clearP2PFallbackTimer = () => {
    if (p2pFallbackTimerRef.current !== null) {
      window.clearTimeout(p2pFallbackTimerRef.current);
      p2pFallbackTimerRef.current = null;
    }
  };

  const releaseStandby = () => {
    const previous = standby.current;
    if (!previous) return;
    standby.current = null;
    window.clearTimeout(previous.timer);
    previous.socket.send({ type: "rtc.hangup", to: p.deviceId, session_id: previous.session });
    previous.socket.close();
    previous.relay.close();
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
    const previous = standby.current;
    if (previous && !previous.watch.failed && previous.relay.sendCtrl(JSON.stringify({
      type: "stream.standby", standby: false,
    }))) {
      standby.current = null;
      window.clearTimeout(previous.timer);
      sock.send({ type: "rtc.hangup", to: p.deviceId, session_id: p.sessionIdRef.current });
      p.socketRef.current = previous.socket;
      p.sessionIdRef.current = previous.session;
      sock.close();
      p.pcRef.current?.close();
      p.pcRef.current = null;
      p.inputRtRef.current = null;
      p.ctrlChRef.current = null;
      p.wsRelayRef.current = previous.relay;
      p.transportModeRef.current = "ws-relay";
      previous.watch.start(performance.now());
      p.watchRef.current = previous.watch;
      nextProbeAt.current = performance.now() + 8000;
      p.setTransportMode("ws-relay");
      p.setConnStage(reason);
      p.sendStreamPrefs();
      p.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      return;
    }
    releaseStandby();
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
    nextProbeAt.current = performance.now() + 1000;
    p.wsRelayRef.current = new WSRelayPlayer({
      sessionId: p.sessionIdRef.current,
      canvas: p.canvasRef.current,
      audioEnabled: p.audioEnabledRef.current,
      onAudioBlocked: (message, autoplayBlocked) => {
        if (p.watchRef.current !== relayWatch) return;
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
        if (p.watchRef.current === relayWatch) p.sendStreamPrefs();
      },
      onControlMessage: (text) => {
        if (p.watchRef.current === relayWatch) void p.handleControlMessage(text);
      },
      onStats: (nextStats) => {
        if (p.watchRef.current === relayWatch) p.setStats(nextStats);
      },
      onError: (msg) => {
        if (p.watchRef.current !== relayWatch) return;
        relayWatch.failed = true;
        if (relayFirst.current && p.transportPrefRef.current === "auto") {
          relayFirst.current = false;
          startConnection();
          return;
        }
        p.setConnState("error");
        p.setConnError(msg);
      },
      onClose: () => {
        if (standby.current?.watch === relayWatch) {
          releaseStandby();
          return;
        }
        if (p.watchRef.current === relayWatch && p.transportModeRef.current === "ws-relay") {
          if (relayFirst.current && p.transportPrefRef.current === "auto") relayFirst.current = false;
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

  const openConnection = (probe = false) => {
    if (!probe) {
      releaseStandby();
      probeCleanup.current?.();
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
    }

    const sock = new SignalingSocket("controller");
    const previous = p.socketRef.current;
    const sessionID = probe ? "rtc_" + Math.random().toString(36).slice(2) + Date.now().toString(36) : p.sessionIdRef.current;
    let promoted = !probe;
    let abandoned = false;
    if (!probe) p.socketRef.current = sock;

    const pc = new RTCPeerConnection({
      iceServers: p.iceServers,
      bundlePolicy: "max-bundle",
      rtcpMuxPolicy: "require",
      ...(p.transportPrefRef.current === "turn" ? { iceTransportPolicy: "relay" as const } : {}),
    });
    if (!probe) p.pcRef.current = pc;
    const remoteStream = new MediaStream();
    const active = () => !abandoned && (promoted ? p.socketRef.current === sock && p.pcRef.current === pc :
      p.socketRef.current === previous && p.transportModeRef.current === "ws-relay");
    const abandonProbe = () => {
      abandoned = true;
      probeCleanup.current = null;
      if (probe && p.socketRef.current === previous) nextProbeAt.current = performance.now() + 8000;
      clearTimeout(probeTimeout);
      sock.send({ type: "rtc.hangup", to: p.deviceId, session_id: sessionID });
      sock.close();
      pc.close();
      if (p.videoRef.current?.srcObject === remoteStream) p.videoRef.current.srcObject = null;
    };
    const probeTimeout = probe ? window.setTimeout(abandonProbe, 12000) : undefined;
    if (probe) probeCleanup.current = abandonProbe;
    const fallback = () => {
      if (promoted) startWSRelayFallback(sock);
      else abandonProbe();
    };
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
          const av1 = caps.filter((c) => c.mimeType.toLowerCase() === "video/av1");
          const rest = caps.filter((c) => {
            const m = c.mimeType.toLowerCase();
            return m !== "video/h265" && m !== "video/h264";
          });
          if (pref === "av1" && av1.length > 0) {
            videoTransceiver.setCodecPreferences([...av1, ...caps.filter(c => !av1.includes(c))]);
          } else if (pref === "h264" && h264.length > 0) {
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
    if (!probe) p.inputRtRef.current = inputRt;
    inputRt.onclose = () => {
      if (active() && p.transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    if (!probe) p.ctrlChRef.current = ctrlCh;

    ctrlCh.onopen = () => {
      if (!active()) return;
      if (!promoted) {
        ctrlCh.send(JSON.stringify({ type: "audio.prefs", audio_enabled: false }));
        return;
      }
      if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
      p.sendStreamPrefs();
    };

    ctrlCh.onclose = () => {
      if (active() && p.transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    ctrlCh.onmessage = async (ev) => {
      if (!active() || !promoted) return;
      await p.handleControlMessage(ev.data as string);
    };

    let waitingForProbeFrame = false;
    const verifyAndPromote = async (video: HTMLVideoElement) => {
      if (!active() || promoted || video.srcObject !== remoteStream) return;
      if (inputRt.readyState !== "open" || ctrlCh.readyState !== "open" || !p.relayCanUpgrade.current()) {
        video.requestVideoFrameCallback(() => void verifyAndPromote(video));
        return;
      }
      let direct = false;
      try {
        const stats = await pc.getStats();
        const pairs = [...stats.values()].filter(record => record.type === "transport" && record.selectedCandidatePairId);
        direct = pairs.some(transport => {
          const pair = stats.get(transport.selectedCandidatePairId);
          const local = pair && stats.get(pair.localCandidateId);
          const remote = pair && stats.get(pair.remoteCandidateId);
          return local && remote && local.candidateType !== "relay" && remote.candidateType !== "relay";
        });
      } catch {
        // The current relay continues if the browser cannot attest a direct path.
      }
      if (!active()) return;
      if (!direct) { abandonProbe(); return; }
      if (!p.relayCanUpgrade.current() || ctrlCh.readyState !== "open" || inputRt.readyState !== "open") {
        video.requestVideoFrameCallback(() => void verifyAndPromote(video));
        return;
      }
      const oldSession = p.sessionIdRef.current;
      const relayWatch = p.watchRef.current;
      clearTimeout(probeTimeout);
      probeCleanup.current = null;
      promoted = true;
      relayFirst.current = false;
      p.socketRef.current = sock;
      p.sessionIdRef.current = sessionID;
      p.pcRef.current = pc;
      p.inputRtRef.current = inputRt;
      p.ctrlChRef.current = ctrlCh;
      p.transportModeRef.current = "p2p";
      p.watchRef.current = new VideoWatch();
      p.watchRef.current.start(performance.now());
      p.presented();
      p.setTransportMode("p2p");
      p.sendCtrl(JSON.stringify({ type: "stream.promote" }));
      p.sendStreamPrefs();
      p.sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: p.audioEnabledRef.current }));
      const relay = p.wsRelayRef.current;
      p.wsRelayRef.current = null;
      if (relay && previous && relay.sendCtrl(JSON.stringify({ type: "stream.standby", standby: true }))) {
        standby.current = { relay, socket: previous, session: oldSession, watch: relayWatch,
          timer: window.setTimeout(releaseStandby, 6000) };
      } else {
        relay?.close();
        previous?.send({ type: "rtc.hangup", to: p.deviceId, session_id: oldSession });
        previous?.close();
      }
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
        if (!promoted && !waitingForProbeFrame && ev.track.kind === "video") {
          waitingForProbeFrame = true;
          const video = p.videoRef.current;
          video.requestVideoFrameCallback(() => void verifyAndPromote(video));
        }
        void p.videoRef.current.play().catch(() => {
          if (active() && promoted && p.videoRef.current?.srcObject === remoteStream && p.audioEnabledRef.current) {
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
      if (!promoted) {
        if (pc.connectionState === "failed" || pc.connectionState === "disconnected") abandonProbe();
        return;
      }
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
      sock.send({ type: "rtc.ice", to: p.deviceId, session_id: sessionID, payload });
    pc.onicecandidate = (ev) => {
      if (!active() || !ev.candidate) return;
      const candidate = ev.candidate.toJSON();
      if (offerSent) sendIce(candidate);
      else if (localIce.length < 64) localIce.push(candidate);
    };

    sock.onMessage(async (msg: SignalingEnvelope) => {
      if ((promoted ? p.socketRef.current !== sock : !active()) || (msg.session_id && msg.session_id !== sessionID)) return;
      if (promoted && msg.type === "host.disconnect" && msg.from === p.deviceId) {
        abandoned = true;
        releaseStandby();
        clearP2PFallbackTimer();
        probeCleanup.current?.();
        p.watchRef.current.failed = true;
        p.retryRef.current.cancel();
        p.socketRef.current = null;
        sock.close();
        p.wsRelayRef.current?.close();
        pc.close();
        p.setConnState("error");
        p.setConnError(tr("hostSessionEnded"));
        return;
      }
      if (msg.type === "ws.ready" && signalingReady) {
        if (!promoted) { abandonProbe(); return; }
        if (pc.connectionState !== "connected" && p.transportModeRef.current !== "ws-relay") startConnection();
        return;
      }
      if (!active() && msg.type !== "rtc.error") return;
      try {
        if (msg.type === "ws.ready") {
          if (msg.protocol_version !== undefined && msg.protocol_version !== PROTOCOL_VERSION) {
            if (!promoted) { abandonProbe(); return; }
            abandoned = true;
            clearP2PFallbackTimer();
            p.watchRef.current.failed = true;
            p.retryRef.current.cancel();
            p.socketRef.current = null;
            sock.close();
            pc.close();
            p.setConnError(`${tr("requestFailed")} (protocol v${msg.protocol_version} != v${PROTOCOL_VERSION})`);
            p.setConnState("error");
            return;
          }
          signalingReady = true;
          if (!probe && (p.transportPrefRef.current === "ws-relay" ||
              (p.transportPrefRef.current === "auto" && relayFirst.current && typeof VideoDecoder !== "undefined" &&
               typeof p.videoRef.current?.requestVideoFrameCallback === "function"))) {
            startWSRelayFallback(sock, tr("connectingViaWsRelay"));
            return;
          }
          const offer = await pc.createOffer();
          if (!active()) return;
          await pc.setLocalDescription(offer);
          if (!active()) return;
          sock.send({
            type: "rtc.offer",
            candidate: probe || undefined,
            candidate_for: probe ? p.sessionIdRef.current : undefined,
            to: p.deviceId,
            session_id: sessionID,
            payload: offer,
          });
          offerSent = true;
          localIce.splice(0).forEach(sendIce);
          if (probe) return;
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
          if (!promoted) { abandonProbe(); return; }
          clearP2PFallbackTimer();
          p.watchRef.current.failed = true;
          p.setConnState("error");
          p.wsRelayRef.current?.close();
          p.retryRef.current.cancel();
          p.setConnError(msg.error ? serverMessage(msg.error) : tr("connectionFailed"));
        }
      } catch {
        if (active() && msg.type !== "rtc.ice") fallback();
      }
    });

    sock.connect();
  };

  const startConnection = () => openConnection();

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
      releaseStandby();
      p.retryRef.current.reset();
      probeCleanup.current?.();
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
      if (p.transportPrefRef.current === "auto" && p.transportModeRef.current === "ws-relay" &&
          !probeCleanup.current && performance.now() >= nextProbeAt.current && p.relayCanProbe.current() &&
          typeof p.videoRef.current?.requestVideoFrameCallback === "function") {
        openConnection(true);
      }
      const action = p.watchRef.current.next(performance.now());
      if (action === "reconnect") retryConnection(p.socketRef.current, tr("noVideoFrames"));
      else if (action) p.sendCtrl(JSON.stringify({ type: action }));
    }, 500);
    return () => clearInterval(timer);
  }, []);

  return { startConnection };
}
