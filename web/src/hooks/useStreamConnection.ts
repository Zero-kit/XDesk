import { controllerKey } from "../lib/pairing";
import { importEndpoint, parseInvitation, openAnswer, sealOffer } from "../lib/endpointKey.ts";
import { icePath, WarmRouteDelay } from "../lib/routeTelemetry";
import { directIceServers, offerCodec, preferRtcCodec, type CodecSession } from "../lib/videoNegotiation";
import { signalFailure, type NextStep, type SetConnectionError } from "../lib/connectionIssue";
import { type MessageKey, tr } from "../i18n/index.ts";
import { MutableRefObject, useEffect, useRef, useState } from "react";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";
import { SignalingEnvelope, SignalingSocket } from "../lib/api";
import { ControllerPreferences } from "../lib/prefs";
import { StreamRetry } from "../lib/streamRetry";
import { receivedMediaDelta } from "../lib/mediaUsage";
import { traceStream } from "../lib/diagnostics";
import { VideoWatch, videoRecovery } from "../lib/videoWatch";
import { bindDirectRoute } from "../lib/directRoute";
import { DirectLifecycle } from "../lib/directLifecycle";
import { WSRelayPlayer } from "../lib/wsRelayPlayer";
import { StreamStats } from "./useStreamStatsAndAbr";

export type ConnState = "connecting" | "connected" | "error";

interface UseStreamConnectionParams {
  deviceId: string;
  assistanceCode?: string;
  fixedProfile: boolean;
  viewOnly: boolean;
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
  setConnError: SetConnectionError;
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
  const [waitingForInput, setWaitingForInput] = useState(false);
  const directRoute = useRef<ReturnType<typeof bindDirectRoute>>();
  useIsomorphicLayoutEffect(() => {
    // A view-only session can show the desktop before either channel opens.
    // Recheck before enabling any input when the user resumes control.
    directRoute.current?.refresh();
  }, [p.viewOnly]);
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

  const usageSession = useRef(0);
  const paired = useRef<CryptoKey>();
  const loadAttempt = useRef(0);
  const invitation = p.assistanceCode ? parseInvitation(p.assistanceCode) : null;
  const closePeer = (pc: RTCPeerConnection | null) => {
    if (directRoute.current?.peer === pc) {
      directRoute.current.close();
      directRoute.current = undefined;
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

  // An ended transport cannot recover from a delayed frame or channel-open
  // event. Only a fresh attempt may leave this error state.
  const endAttempt = (sock: SignalingSocket, message: string, nextStep?: NextStep, retry = false) => {
    if (p.socketRef.current !== sock) return;
    const reconnect = retry && !p.assistanceCode;
    const attempt = ++loadAttempt.current;
    p.watchRef.current.failed = true;
    p.socketRef.current = null;
    p.retryRef.current.cancel();
    probeCleanup.current?.();
    releaseStandby();
    sock.send({ type: "rtc.hangup", to: p.deviceId, session_id: p.sessionIdRef.current });
    sock.close();
    p.wsRelayRef.current?.close();
    p.wsRelayRef.current = null;
    closePeer(p.pcRef.current);
    p.pcRef.current = null;
    p.ctrlChRef.current = null;
    p.inputRtRef.current = null;
    setWaitingForInput(false);
    p.setConnState("error");
    if (p.assistanceCode) {
      p.setConnError(tr("assistEnded"));
      return;
    }
    p.setConnError(reconnect ? message + tr("reconnectingSuffix") : message, nextStep);
    if (reconnect) p.retryRef.current.schedule(() => {
      if (attempt === loadAttempt.current) startConnection();
    });
  };

  const retryConnection = (sock: SignalingSocket, message: string, nextStep: NextStep = "streamNetworkHelp") =>
    endAttempt(sock, message, nextStep, true);

  const startWSRelayFallback = (sock: SignalingSocket, reason = tr("connectingViaWsRelay")) => {
    if (p.socketRef.current !== sock || p.transportModeRef.current === "ws-relay") return;
    setWaitingForInput(false);
    // Even a warm standby has its own peer and requires a new mic grant.
    latest.current.stopMic();
    latest.current.cancelPendingPaste();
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
      if (!previous.watch.awaitingFirstFrame) p.setConnState("connected");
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
      onError: (message, reason) => {
        if (p.watchRef.current !== relayWatch) return;
        relayWatch.failed = true;
        if (p.assistanceCode || reason === "pairMismatch") {
          endAttempt(sock, message);
          return;
        }
        if (relayFirst.current && p.transportPrefRef.current === "auto") {
          relayFirst.current = false;
          startConnection();
          return;
        }
        endAttempt(sock, message);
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
      setWaitingForInput(false);
      latest.current.stopMic();
      latest.current.cancelPendingPaste();
      releaseStandby();
      probeCleanup.current?.();
      p.watchRef.current = new VideoWatch();
      p.retryRef.current.cancel();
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
    const lifecycle = new DirectLifecycle(probe);
    const active = () => lifecycle.phase !== "closed" && (lifecycle.probing
      ? p.socketRef.current === previous && p.transportModeRef.current === "ws-relay"
      : p.socketRef.current === sock && p.pcRef.current === pc);
    const abandonProbe = (failed = true) => {
      if (lifecycle.phase === "closed" || !lifecycle.probing) return;
      lifecycle.close();
      probeCleanup.current = null;
      if (p.socketRef.current === previous) {
        // Input or a preference change can interrupt a healthy candidate.
        const delay = failed ? 8000 * (2 ** Math.min(probeFailures.current++, 4)) : 1000;
        nextProbeAt.current = performance.now() + delay;
      }
      sock.send({ type: "rtc.hangup", to: p.deviceId, session_id: sessionID });
      sock.close();
      closePeer(pc);
    };
    if (probe) probeCleanup.current = () => abandonProbe(false);
    const fallback = (reason?: MessageKey) => {
      if (lifecycle.probing) abandonProbe();
      else startWSRelayFallback(sock, reason ? tr(reason) : undefined);
    };
    const earlyIce: RTCIceCandidateInit[] = [];
    let signalingReady = false;

    let pref = requestedCodec();
    let negotiated = "h264";
    const videoTransceiver = pc.addTransceiver("video", { direction: "recvonly" });
    pc.addTransceiver("audio", { direction: "recvonly" });

    const inputRt = pc.createDataChannel("input-rt", {
      ordered: false,
      maxRetransmits: 0,
    });
    if (!probe) p.inputRtRef.current = inputRt;
    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    if (!probe) p.ctrlChRef.current = ctrlCh;

    ctrlCh.onopen = () => {
      if (!active()) return;
      if (lifecycle.probing) {
        ctrlCh.send(JSON.stringify({ type: "audio.prefs", audio_enabled: false }));
      } else {
        if (document.hidden) p.sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
        latest.current.sendStreamPrefs();
      }
      route.refresh();
    };

    const retryWithFallback = (reason?: string) => {
      if (latest.current.fixedProfile || negotiated === "h264" || rtcAvcOnly.current) return false;
      if (reason === "av1_unavailable" && negotiated === "av1" && !p.codecs.current.rtcAV1Failed) {
        p.codecs.current.rtcAV1Failed = true;
      } else if (reason === "hevc_unavailable") {
        rtcAvcOnly.current = true;
      } else return false;
      if (lifecycle.probing) {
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
      if (lifecycle.probing) return;
      await latest.current.handleControlMessage(ev.data as string);
    };

    const route = bindDirectRoute({
      peer: pc, input: inputRt, control: ctrlCh, lifecycle, fixedProfile: p.fixedProfile,
      active: () => active() && !routeWatch.failed,
      viewOnly: () => latest.current.viewOnly,
      video: () => p.videoRef.current,
      onPicture: () => routeWatch.noteFrame(performance.now()),
      onTransportReady: () => {
        routeWatch.start(performance.now());
        if (routeWatch.awaitingFirstFrame) p.setConnStage(tr("waitingForFirstFrame"));
      },
      onWaitingForInput: () => {
        p.setConnState("connecting");
        setWaitingForInput(true);
      },
      onReady: (restored, controlling) => {
        setWaitingForInput(false);
        if (restored) {
          // A key-up may have been lost during the outage.
          if (controlling) p.sendCtrl(JSON.stringify({ type: "input.reset" }));
          p.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
        }
        if (routeWatch.awaitingFirstFrame) p.presented();
        else p.setConnState("connected");
      },
      onInterrupted: () => {
        setWaitingForInput(false);
        p.setConnState("connecting");
        p.setConnStage(tr("streamReconnecting"));
      },
      onPlayingBlocked: video => {
        if (!p.audioEnabledRef.current) return;
        p.setAudioHint("clickToEnableAudio");
        video.muted = true;
        p.setAudioOn(false);
        p.onAutoplayAudioBlocked?.();
        void video.play().catch(() => {});
      },
      onFallback: fallback,
      onVerify: () => void verifyAndPromote(),
    });
    directRoute.current = route;

    async function verifyAndPromote() {
      if (!active() || !lifecycle.probing) return;
      if (!p.relayCanUpgrade.current()) { abandonProbe(false); return; }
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
      if (!route.promote()) { abandonProbe(); return; }
      const oldSession = p.sessionIdRef.current;
      const relayWatch = p.watchRef.current;
      probeFailures.current = 0;
      probeCleanup.current = null;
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
    }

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
      if ((lifecycle.probing ? !active() : p.socketRef.current !== sock) || (msg.session_id && msg.session_id !== sessionID)) return;
      if (msg.type === "protocol.error") {
        if (lifecycle.probing) abandonProbe();
        else endAttempt(sock, tr("protocolMismatch"));
        return;
      }
      if (msg.type === "rtc.error" || (msg.type === "host.disconnect" && msg.from === p.deviceId)) {
        if (msg.type === "rtc.error" && active() && retryWithFallback(msg.error)) return;
        if (lifecycle.probing) { abandonProbe(); return; }
        const issue = signalFailure(msg.type === "host.disconnect" ? msg.type : msg.error);
        endAttempt(sock, tr(issue.message), issue.nextStep, issue.retry);
        return;
      }
      if (msg.type === "ws.ready" && signalingReady) {
        if (lifecycle.probing) { abandonProbe(); return; }
        if (pc.connectionState !== "connected" && p.transportModeRef.current !== "ws-relay") startConnection();
        return;
      }
      if (!active()) return;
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
          if (!latest.current.fixedProfile) preferRtcCodec(videoTransceiver, pref);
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
          route.offered(p.transportPrefRef.current === "turn");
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
        if (paired.current && p.socketRef.current) {
          endAttempt(p.socketRef.current, tr("connectionFailed"), "streamNetworkHelp");
          return;
        }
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
      const autoRelay = p.transportModeRef.current === "ws-relay" && p.transportPrefRef.current === "auto";
      const action = videoRecovery(p.watchRef.current, performance.now(), autoRelay, relayFirst.current,
        latest.current.onChromaFailure);
      if (!action) return;
      traceStream(action);
      if (action === "chroma-fallback") return;
      if (action === "try-rtc") {
        relayFirst.current = false;
        startConnection();
        return;
      }
      if (action === "reconnect") {
        if (autoRelay) relayFirst.current = false;
        retryConnection(p.socketRef.current, tr("noVideoFrames"), "video");
      } else {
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
  return { startConnection, refreshCodec, checkDirectDelay, waitingForInput };
}
