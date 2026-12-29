import { controllerKey } from "../lib/pairing";
import { importEndpoint, parseInvitation, openAnswer, sealOffer } from "../lib/endpointKey.ts";
import { icePath, WarmRouteDelay } from "../lib/routeTelemetry";
import { directIceServers, offerCodec, type CodecSession } from "../lib/videoNegotiation";
import { serverMessage } from "../i18n/errors.ts";
import { type MessageKey, tr } from "../i18n/index.ts";
import { MutableRefObject, useEffect, useRef } from "react";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";
import { SignalingEnvelope, SignalingSocket } from "../lib/api";
import { ControllerPreferences } from "../lib/prefs";
import { StreamRetry } from "../lib/streamRetry";
import { receivedMediaDelta } from "../lib/mediaUsage";
import { VideoWatch, waitForVideoFrame } from "../lib/videoWatch";
import { WSRelayPlayer } from "../lib/wsRelayPlayer";
import { StreamStats } from "./useStreamStatsAndAbr";

export type ConnState = "connecting" | "connected" | "error";

interface UseStreamConnectionParams {
  deviceId: string;
  assistanceCode?: string;
  fixedProfile: boolean;
  relayCanUpgrade: MutableRefObject<() => boolean>;
  iceServers: RTCIceServer[];
  transportPrefRef: MutableRefObject<ControllerPreferences["transportMode"]>;
  codecPrefRef: MutableRefObject<ControllerPreferences["codec"]>;
  chroma444Ref: MutableRefObject<boolean>;
  setRecovering: (active: boolean) => void;
  audioEnabledRef: MutableRefObject<boolean>;
  audioOn: boolean;
  replaceCanvas: () => HTMLCanvasElement | null;
  relayPreferences: () => object;
  pendingCodecProbe: MutableRefObject<Promise<void> | null>;
  autoAV1: () => boolean;
  codecs: MutableRefObject<CodecSession>;
  onRelayCodecFailure: (codec: string) => void;
  onChromaFailure: () => boolean;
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
  setConnError: (message: string, noVideo?: boolean) => void;
  setAudioHint: (s: MessageKey) => void;
  setAudioOn: (v: boolean) => void;
  onAutoplayAudioBlocked?: () => void;
  onRelayAudioGestureWait?: (waiting: boolean) => void;
  setStats: (s: StreamStats) => void;
  stopMic: () => void;
  cancelPendingPaste: () => void;
  resetReportedState: () => void;
  presented: () => void;
  sendCtrl: (jsonText: string) => boolean;
  sendStreamPrefs: () => boolean;
  handleControlMessage: (rawText: string) => void | Promise<void>;
}

export function useStreamConnection(p: UseStreamConnectionParams) {
  // A live channel outlasts the render that created it (including view-only and ICE updates).
  const latest = useRef(p);
  useIsomorphicLayoutEffect(() => { latest.current = p; });
  const probeCleanup = useRef<(() => void) | null>(null);
  const standby = useRef<{
    relay: WSRelayPlayer;
    socket: SignalingSocket;
    session: string;
    watch: VideoWatch;
    delay: WarmRouteDelay;
    since: number;
    timer: number;
  } | null>(null);
  const relayFirst = useRef(true);
  const rtcAvcOnly = useRef(false);
  const rtcPreference = useRef(p.codecPrefRef.current);
  const rtcCodec = useRef("h264");
  const requestedCodec = () => {
    if (latest.current.fixedProfile) return "auto";
    if (rtcAvcOnly.current || p.chroma444Ref.current) return "h264";
    const pref = p.codecPrefRef.current;
    if ((p.codecs.current.rtcAV1Failed || p.codecs.current.hostAV1Failed) && (pref === "av1" || pref === "auto")) return "h265";
    return pref === "auto" && latest.current.autoAV1() ? "av1" : pref;
  };
  const nextProbeAt = useRef(0);
  const probeFailures = useRef(0);
  const p2pFallbackTimerRef = useRef<number | null>(null);

  const clearP2PFallbackTimer = () => {
    if (p2pFallbackTimerRef.current !== null) {
      window.clearTimeout(p2pFallbackTimerRef.current);
      p2pFallbackTimerRef.current = null;
    }
  };

  const usageSession = useRef(0);
  const paired = useRef<CryptoKey>();
  const loadAttempt = useRef(0);
  const invitation = p.assistanceCode ? parseInvitation(p.assistanceCode) : null;
  const firstFrame = useRef<{ peer: RTCPeerConnection; cancel: () => void }>();
  const closePeer = (pc: RTCPeerConnection | null) => {
    if (firstFrame.current?.peer === pc) {
      firstFrame.current.cancel();
      firstFrame.current = undefined;
    }
    if (!pc || pc.connectionState === "closed") return;
    const session = usageSession.current;
    // Include short failed probes and the fraction of a second since the last poll.
    void pc.getStats().then(report => {
      if (usageSession.current === session) p.mediaBytesRef.current += receivedMediaDelta(pc, report);
    }).catch(() => {});
    pc.close();
  };

  const releaseStandby = () => {
    const previous = standby.current;
    if (!previous) return;
    standby.current = null;
    window.clearTimeout(previous.timer);
    previous.socket.send({
      type: "rtc.hangup", to: p.deviceId, session_id: previous.session,
      successor_session_id: p.sessionIdRef.current,
    });
    previous.socket.close();
    previous.relay.close();
  };

  const retryConnection = (sock: SignalingSocket, message: string, noVideo = false) => {
    if (p.socketRef.current !== sock) return;
    p.setConnState("error");
    if (p.assistanceCode) {
      p.watchRef.current.failed = true;
      p.socketRef.current = null;
      sock.close();
      p.wsRelayRef.current?.close();
      p.setConnError(tr("assistEnded"));
      return;
    }
    p.setConnError(message + tr("reconnectingSuffix"), noVideo);
    p.retryRef.current.schedule(() => {
      if (p.socketRef.current === sock) startConnection();
    });
  };

  const startWSRelayFallback = (sock: SignalingSocket, reason = tr("connectingViaWsRelay")) => {
    if (p.socketRef.current !== sock || p.transportModeRef.current === "ws-relay") return;
    // Even a warm standby has its own peer and requires a new mic grant.
    latest.current.stopMic();
    latest.current.cancelPendingPaste();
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
      closePeer(p.pcRef.current);
      p.pcRef.current = null;
      p.inputRtRef.current = null;
      p.ctrlChRef.current = null;
      p.wsRelayRef.current = previous.relay;
      p.transportModeRef.current = "ws-relay";
      previous.watch.resume(performance.now());
      previous.watch.packet(performance.now()); // Expect a fresh frame even on a static desktop.
      previous.relay.setAudioEnabled(p.audioEnabledRef.current);
      p.watchRef.current = previous.watch;
      nextProbeAt.current = performance.now() + 8000;
      p.setTransportMode("ws-relay");
      p.setConnStage(reason);
      p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: document.hidden }));
      latest.current.sendStreamPrefs();
      p.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      return;
    }
    releaseStandby();
    closePeer(p.pcRef.current);
    p.pcRef.current = null;
    p.inputRtRef.current = null;
    p.ctrlChRef.current = null;

    p.transportModeRef.current = "ws-relay";
    p.resetReportedState();
    p.setTransportMode("ws-relay");
    // A new relay cannot accept input until it presents its first frame.
    p.setConnState("connecting");
    p.setConnStage(reason);

    p.wsRelayRef.current?.close();
    p.watchRef.current = new VideoWatch();
    const relayWatch = p.watchRef.current;
    nextProbeAt.current = performance.now() + 1000;
    if (!paired.current) return;
    p.wsRelayRef.current = new WSRelayPlayer({
      endpointKey: paired.current,
      sessionId: p.sessionIdRef.current,
      canvas: p.canvasRef.current,
      replaceCanvas: p.replaceCanvas,
      fixedProfile: p.fixedProfile,
      allowSoftwareAV1: p.fixedProfile || p.codecPrefRef.current === "av1",
      onRelayCodecFailure: codec => {
        if (p.watchRef.current === relayWatch) latest.current.onRelayCodecFailure(codec);
      },
      onChromaFailure: () => {
        if (p.watchRef.current === relayWatch) latest.current.onChromaFailure();
      },
      audioEnabled: p.audioEnabledRef.current,
      onAudioBlocked: (message, autoplayBlocked) => {
        if (p.watchRef.current !== relayWatch) return;
        p.setAudioHint(message);
        p.setAudioOn(false);
        if (autoplayBlocked) p.onAutoplayAudioBlocked?.();
      },
      onAudioGestureWait: waiting => {
        if (p.watchRef.current === relayWatch) latest.current.onRelayAudioGestureWait?.(waiting);
      },
      onPacket: (bytes, video) => {
        if (p.watchRef.current !== relayWatch && standby.current?.watch !== relayWatch) return;
        p.mediaBytesRef.current += bytes;
        if (video && p.watchRef.current === relayWatch) relayWatch.packet(performance.now());
      },
      onFrame: () => {
        if (p.watchRef.current === relayWatch) p.presented();
      },
      onOpen: () => {
        relayWatch.start(performance.now());
        if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
        latest.current.sendStreamPrefs();
      },
      onFirstFrame: () => {
        if (p.watchRef.current === relayWatch) latest.current.sendStreamPrefs();
      },
      onControlMessage: (text) => {
        if (p.watchRef.current === relayWatch) void latest.current.handleControlMessage(text);
      },
      onStats: (nextStats) => {
        if (p.watchRef.current === relayWatch) latest.current.setStats(nextStats);
      },
      onError: (msg) => {
        if (p.watchRef.current !== relayWatch) return;
        relayWatch.failed = true;
        if (p.assistanceCode) { retryConnection(sock, msg); return; }
        if (msg === tr("pairMismatch")) {
          p.retryRef.current.cancel();
          p.setConnState("error");
          p.setConnError(msg);
          return;
        }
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

    const requested = sock.send({
      type: "relay.request",
      payload: p.assistanceCode ? { code: invitation?.code } : latest.current.fixedProfile ? undefined : latest.current.relayPreferences(),
      to: p.deviceId,
      session_id: p.sessionIdRef.current,
    });
    if (!requested) retryConnection(sock, tr("connectionInterrupted"));
  };

  const openConnection = (probe = false) => {
    const endpoint = paired.current;
    if (!endpoint) return;
    if (!probe) {
      latest.current.stopMic();
      latest.current.cancelPendingPaste();
      releaseStandby();
      probeCleanup.current?.();
      p.watchRef.current = new VideoWatch();
      p.retryRef.current.cancel();
      clearP2PFallbackTimer();
      p.socketRef.current?.send({ type: "rtc.hangup", to: p.deviceId, session_id: p.sessionIdRef.current });
      p.socketRef.current?.close();
      closePeer(p.pcRef.current);
      if (p.videoRef.current) p.videoRef.current.srcObject = null;
      p.sessionIdRef.current = invitation?.id ?? "rtc_" + crypto.randomUUID();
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
    const sessionID = probe ? "rtc_" + crypto.randomUUID() : p.sessionIdRef.current;
    const routeWatch = probe ? new VideoWatch() : p.watchRef.current;
    let promoted = !probe;
    let abandoned = false;
    if (!probe) p.socketRef.current = sock;

    // The invitation is single-use. Never probe, hand over, or re-submit
    // it on a signaling reconnect. The host must approve before media starts.
    if (p.assistanceCode) {
      let requested = false;
      p.setConnStage(tr("assistWaiting"));
      sock.onMessage(msg => {
        if (p.socketRef.current !== sock || (msg.session_id && msg.session_id !== sessionID)) return;
        if (msg.type === "ws.ready" && !requested) {
          requested = true;
          startWSRelayFallback(sock, tr("assistWaiting"));
        } else if (["ws.ready", "protocol.error", "rtc.error", "host.disconnect"].includes(msg.type)) {
          retryConnection(sock, tr("assistEnded"));
        }
      });
      sock.connect();
      return;
    }

    const pc = new RTCPeerConnection({
      iceServers: probe ? directIceServers(latest.current.iceServers) : latest.current.iceServers,
      bundlePolicy: "max-bundle",
      rtcpMuxPolicy: "require",
      ...(p.transportPrefRef.current === "turn" ? { iceTransportPolicy: "relay" as const } : {}),
    });
    if (!probe) p.pcRef.current = pc;
    const remoteStream = new MediaStream();
    const active = () => !abandoned && (promoted ? p.socketRef.current === sock && p.pcRef.current === pc :
      p.socketRef.current === previous && p.transportModeRef.current === "ws-relay");
    let mediaTimeout: number | undefined;
    const abandonProbe = (failed = true) => {
      if (abandoned || promoted) return;
      abandoned = true;
      clearTimeout(mediaTimeout);
      probeCleanup.current = null;
      if (probe && p.socketRef.current === previous) {
        // Input or a preference change can interrupt a healthy candidate.
        const delay = failed ? 8000 * (2 ** Math.min(probeFailures.current++, 4)) : 1000;
        nextProbeAt.current = performance.now() + delay;
      }
      clearTimeout(probeTimeout);
      sock.send({ type: "rtc.hangup", to: p.deviceId, session_id: sessionID });
      sock.close();
      closePeer(pc);
      if (p.videoRef.current?.srcObject === remoteStream) p.videoRef.current.srcObject = null;
    };
    const probeTimeout = probe ? window.setTimeout(abandonProbe, 12000) : undefined;
    if (probe) probeCleanup.current = () => abandonProbe(false);
    const fallback = () => {
      if (promoted) startWSRelayFallback(sock);
      else abandonProbe();
    };
    const earlyIce: RTCIceCandidateInit[] = [];
    let signalingReady = false;

    let pref = requestedCodec();
    let negotiated = "h264";
    const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
    const preferCodec = () => {
      if (
        // A fixed screen share cannot honor our desktop codec preferences.
        // Keep every decoder offered by the browser, including HEVC and AV1.
        !latest.current.fixedProfile &&
        typeof RTCRtpReceiver !== "undefined" &&
        typeof RTCRtpReceiver.getCapabilities === "function" &&
        typeof videoTransceiver.setCodecPreferences === "function"
      ) {
        try {
          const caps = RTCRtpReceiver.getCapabilities("video")?.codecs ?? [];
          if (caps.length > 0) {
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
    };
    pc.addTransceiver("audio", { direction: "recvonly" });

    const inputRt = pc.createDataChannel("input-rt", {
      ordered: false,
      maxRetransmits: 0,
    });
    if (!probe) p.inputRtRef.current = inputRt;
    const channelClosed = () => {
      if (!active()) return;
      if (!promoted) abandonProbe();
      else if (p.transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };
    inputRt.onclose = channelClosed;

    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    if (!probe) p.ctrlChRef.current = ctrlCh;

    // A static desktop may deliver its only decoded frame before either
    // data channel opens. Re-check that same frame when both are usable.
    let earlyFrame: HTMLVideoElement | null = null;
    const resumeEarlyFrame = () => {
      if (!earlyFrame || inputRt.readyState !== "open" || ctrlCh.readyState !== "open") return;
      const video = earlyFrame;
      earlyFrame = null;
      void verifyAndPromote(video);
    };
    inputRt.onopen = resumeEarlyFrame;
    ctrlCh.onopen = () => {
      if (!active()) return;
      if (!promoted) {
        ctrlCh.send(JSON.stringify({ type: "audio.prefs", audio_enabled: false }));
        resumeEarlyFrame();
        return;
      }
      if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
      latest.current.sendStreamPrefs();
    };

    ctrlCh.onclose = channelClosed;

    const retryWithFallback = (reason?: string) => {
      if (latest.current.fixedProfile || negotiated === "h264" || rtcAvcOnly.current) return false;
      if (reason === "av1_unavailable" && negotiated === "av1" && !p.codecs.current.rtcAV1Failed) {
        p.codecs.current.rtcAV1Failed = true;
      } else if (reason === "hevc_unavailable") {
        rtcAvcOnly.current = true;
      } else return false;
      if (!promoted) {
        // Keep viewing the current relay while the next offer is prepared.
        abandonProbe(false);
        nextProbeAt.current = performance.now() + 500;
      } else if (standby.current) {
        startWSRelayFallback(sock);
        nextProbeAt.current = performance.now() + 500;
      } else {
        openConnection();
      }
      return true;
    };
    ctrlCh.onmessage = async (ev) => {
      if (!active()) return;
      if (negotiated !== "h264" && typeof ev.data === "string" && ev.data.includes("host.status")) {
        try {
          const status = JSON.parse(ev.data);
          if (status.type === "host.status" && status.status === "error" && retryWithFallback(status.error)) return;
        } catch { /* Ignore malformed status packets. */ }
      }
      if (!promoted) return;
      await latest.current.handleControlMessage(ev.data as string);
    };

    // A video track may deliver its first frame before the ICE state event.
    let frameReady = false;
    const presentDirect = () => {
      if (active() && frameReady && pc.connectionState === "connected" &&
          p.videoRef.current?.srcObject === remoteStream) p.presented();
    };
    const verifyAndPromote = async (video: HTMLVideoElement) => {
      if (!active() || promoted || video.srcObject !== remoteStream) return;
      if (!p.relayCanUpgrade.current()) { abandonProbe(false); return; }
      if (inputRt.readyState !== "open" || ctrlCh.readyState !== "open") {
        earlyFrame = video;
        return;
      }
      let direct = false;
      try {
        const stats = await pc.getStats();
        if (!active()) return;
        p.mediaBytesRef.current += receivedMediaDelta(pc, stats);
        direct = icePath(stats)?.direct === true;
      } catch {
        // The current relay continues if the browser cannot attest a direct path.
      }
      if (!active()) return;
      if (!direct) { abandonProbe(); return; }
      if (pref !== requestedCodec() || !p.relayCanUpgrade.current()) { abandonProbe(false); return; }
      if (ctrlCh.readyState !== "open" || inputRt.readyState !== "open") { abandonProbe(); return; }
      const oldSession = p.sessionIdRef.current;
      const relayWatch = p.watchRef.current;
      clearTimeout(probeTimeout);
      clearTimeout(mediaTimeout);
      probeFailures.current = 0;
      probeCleanup.current = null;
      promoted = true;
      rtcPreference.current = pref;
      rtcCodec.current = negotiated;
      relayFirst.current = false;
      p.socketRef.current = sock;
      p.sessionIdRef.current = sessionID;
      p.pcRef.current = pc;
      p.inputRtRef.current = inputRt;
      p.ctrlChRef.current = ctrlCh;
      p.transportModeRef.current = "p2p";
      p.watchRef.current = routeWatch;
      p.watchRef.current.start(performance.now());
      p.presented();
      p.setTransportMode("p2p");
      p.sendCtrl(JSON.stringify({ type: "stream.promote" }));
      latest.current.sendStreamPrefs();
      p.sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: p.audioEnabledRef.current }));
      const relay = p.wsRelayRef.current;
      p.wsRelayRef.current = null;
      if (relay && previous && relay.sendCtrl(JSON.stringify({ type: "stream.standby", standby: true }))) {
        standby.current = { relay, socket: previous, session: oldSession, watch: relayWatch,
          since: performance.now(),
          delay: new WarmRouteDelay(relay.delay?.recent(performance.now()) ?? null),
          timer: window.setTimeout(releaseStandby, 6000) };
      } else {
        relay?.close();
        previous?.send({
          type: "rtc.hangup", to: p.deviceId, session_id: oldSession, successor_session_id: sessionID,
        });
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
        if (!frameReady && !firstFrame.current && ev.track.kind === "video") {
          const video = p.videoRef.current;
          const cancel = waitForVideoFrame(video, () => {
            if (firstFrame.current?.peer !== pc || !active() || video.srcObject !== remoteStream) return;
            firstFrame.current = undefined;
            frameReady = true;
            if (probe) void verifyAndPromote(video);
            else presentDirect();
          });
          firstFrame.current = { peer: pc, cancel };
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
        // A track can be announced before ICE completes. Only bound the
        // overlapping media phase once the transport is connected.
        if (pc.connectionState === "connected" && mediaTimeout === undefined) {
          mediaTimeout = window.setTimeout(abandonProbe, 2500);
        }
        if (pc.connectionState === "failed" || pc.connectionState === "disconnected") abandonProbe();
        return;
      }
      if (pc.connectionState === "connected") {
        clearP2PFallbackTimer();
        p.watchRef.current.start(performance.now());
        if (p.watchRef.current.awaitingFirstFrame) {
          p.setConnStage(tr("waitingForFirstFrame"));
          presentDirect();
        }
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
      if (msg.type === "protocol.error" || (promoted && msg.type === "host.disconnect" && msg.from === p.deviceId)) {
        if (!promoted) { abandonProbe(); return; }
        abandoned = true;
        releaseStandby();
        clearP2PFallbackTimer();
        probeCleanup.current?.();
        p.watchRef.current.failed = true;
        p.retryRef.current.cancel();
        p.socketRef.current = null;
        sock.close();
        p.wsRelayRef.current?.close();
        closePeer(pc);
        p.setConnState("error");
        p.setConnError(tr(msg.type === "protocol.error" ? "protocolMismatch" : "hostSessionEnded"));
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
          signalingReady = true;
          // Probe in parallel with signaling. Keep a slow capability API
          // from blocking a connection, including an explicit TURN offer.
          const pending = latest.current.pendingCodecProbe.current;
          if (pending && !latest.current.fixedProfile && !p.chroma444Ref.current) {
            await Promise.race([pending, new Promise<void>(resolve => window.setTimeout(resolve, 80))]);
            if (!active()) return;
          }
          if (!probe && (p.transportPrefRef.current === "ws-relay" ||
              (p.transportPrefRef.current === "auto" && !latest.current.fixedProfile && relayFirst.current && typeof VideoDecoder !== "undefined" &&
               typeof p.videoRef.current?.requestVideoFrameCallback === "function"))) {
            startWSRelayFallback(sock, tr("connectingViaWsRelay"));
            return;
          }
          pref = requestedCodec();
          preferCodec();
          if (!probe) rtcPreference.current = pref;
          const offer = await pc.createOffer();
          if (!active()) return;
          await pc.setLocalDescription(offer);
          if (!active()) return;
          negotiated = offerCodec(pref, offer.sdp ?? "");
          if (!probe) rtcCodec.current = negotiated;
          const description = {
              type: offer.type, sdp: offer.sdp, codec: negotiated,
              auto_av1: negotiated === "av1" && p.codecPrefRef.current === "auto",
              chroma_444: !latest.current.fixedProfile && negotiated === "h264" && p.chroma444Ref.current,
          };
          const payload = await sealOffer(endpoint, sessionID, description);
          if (!active()) return;
          const offered = sock.send({
            type: "rtc.offer",
            candidate: probe || undefined,
            candidate_for: probe ? p.sessionIdRef.current : undefined,
            to: p.deviceId,
            session_id: sessionID,
            payload,
          });
          if (!offered) {
            if (probe) abandonProbe();
            else retryConnection(sock, tr("connectionInterrupted"));
            return;
          }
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
          const answer = await openAnswer(endpoint, sessionID, msg.payload);
          if (!active()) return;
          await pc.setRemoteDescription(new RTCSessionDescription(answer));
          for (const candidate of earlyIce.splice(0)) {
            if (!active()) return;
            await pc.addIceCandidate(candidate);
          }
        } else if (msg.type === "rtc.ice" && msg.payload) {
          const candidate = msg.payload as RTCIceCandidateInit;
          if (pc.remoteDescription) await pc.addIceCandidate(candidate);
          else if (earlyIce.length < 64) earlyIce.push(candidate);
        } else if (msg.type === "rtc.error") {
          if (active() && retryWithFallback(msg.error)) return;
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

  const checkDirectDelay = (pc: RTCPeerConnection, ms: number) => {
    const previous = standby.current;
    const sock = p.socketRef.current;
    if (p.pcRef.current !== pc || !sock || !previous || previous.watch.failed || !p.relayCanUpgrade.current()) return;
    const now = performance.now();
    if (previous.delay.slower(now, ms, previous.relay.delay?.recent(now, previous.since) ?? null)) {
      startWSRelayFallback(sock);
      nextProbeAt.current = now + 128000;
    }
  };

  const startConnection = () => {
    const attempt = ++loadAttempt.current;
    paired.current = undefined;
    void (async () => {
      try {
        if (p.assistanceCode && !invitation) throw new Error("invalid_invitation");
        const key = await (invitation ? importEndpoint(invitation.secret) : controllerKey(p.deviceId));
        if (attempt !== loadAttempt.current) return;
        paired.current = key;
        openConnection();
      } catch {
        if (attempt !== loadAttempt.current) return;
        p.setConnState("error");
        p.setConnError(tr(p.assistanceCode ? "assistEnded" : "pairRequired"));
      }
    })();
  };

  useEffect(() => {
    p.audioEnabledRef.current = p.audioOn;
    p.wsRelayRef.current?.setAudioEnabled(p.audioOn);
    p.sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: p.audioOn }));
  }, [p.audioOn]);

  useEffect(() => {
    // A deep link can open before device metadata identifies a mobile sender.
    usageSession.current++;
    p.mediaBytesRef.current = 0;
    rtcAvcOnly.current = false;
    probeFailures.current = 0;
    nextProbeAt.current = 0;
    // Mobile senders have no secondary capture or main-display listing,
    // so they cannot promote a relay-first connection to a direct route.
    relayFirst.current = !p.assistanceCode && !p.fixedProfile;
    startConnection();
    return () => {
      loadAttempt.current++;
      paired.current = undefined;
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
      closePeer(p.pcRef.current);
      p.pcRef.current = null;
      usageSession.current++;
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
    };
  }, [p.deviceId, p.fixedProfile]);

  const monitor = useRef<() => void>();
  useIsomorphicLayoutEffect(() => {
    monitor.current = () => {
      if (probeCleanup.current && !p.relayCanUpgrade.current()) probeCleanup.current();
      if (document.hidden || !p.socketRef.current) return;
      if (!p.assistanceCode && p.transportPrefRef.current === "auto" && p.transportModeRef.current === "ws-relay" &&
          !probeCleanup.current && performance.now() >= nextProbeAt.current && p.relayCanUpgrade.current() &&
          typeof p.videoRef.current?.requestVideoFrameCallback === "function") {
        openConnection(true);
      }
      const action = p.watchRef.current.next(performance.now());
      // RTC lacks a decoder error callback. Only try 4:2:0 when video packets
      // failed to produce a picture even after a fresh keyframe request.
      if (action === "capture.restart" && p.watchRef.current.waitingForFrame && latest.current.onChromaFailure()) return;
      if (action === "capture.restart" && p.watchRef.current.awaitingFirstFrame && relayFirst.current &&
          p.transportModeRef.current === "ws-relay" && p.transportPrefRef.current === "auto") {
        // After one unanswered keyframe request, try RTC rather than
        // restarting the same unproductive relay encoder.
        relayFirst.current = false;
        startConnection();
        return;
      }
      if (action === "reconnect") {
        // A socket can remain healthy while video never arrives. Try RTC
        // on the next attempt, including when there was no first frame.
        if (p.transportModeRef.current === "ws-relay" && p.transportPrefRef.current === "auto") {
          relayFirst.current = false;
        }
        retryConnection(p.socketRef.current, tr("noVideoFrames"), true);
      } else if (action) {
        if (!p.watchRef.current.awaitingFirstFrame) p.setRecovering(true);
        p.sendCtrl(JSON.stringify({ type: action }));
      }
    };
  });
  useEffect(() => {
    const timer = window.setInterval(() => monitor.current?.(), 500);
    return () => clearInterval(timer);
  }, []);

  const refreshCodec = () => {
    if (p.assistanceCode) return false;
    // The 4:4:4 path uses AVC. Do not promote a candidate still configured
    // for an earlier format or silently switch an existing RTP payload.
    probeCleanup.current?.();
    const pref = requestedCodec();
    if (p.transportModeRef.current === "p2p" && pref !== rtcPreference.current && pref !== rtcCodec.current) {
      if (standby.current && p.socketRef.current && p.codecs.current.overload) {
        startWSRelayFallback(p.socketRef.current);
        return true;
      }
      startConnection();
      return true;
    }
    return latest.current.sendStreamPrefs();
  };
  return { startConnection, refreshCodec, checkDirectDelay };
}
