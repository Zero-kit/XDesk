import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useEffect, useRef, useState } from "react";
import { Monitor, RefreshCw } from "lucide-react";
import { Device, SignalingEnvelope, SignalingSocket } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { dispatchControlMessage } from "../lib/streamControl";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { RemoteDisplay, StreamHudBar } from "../components/stream/StreamHudBar";
import { StreamMetricsOverlay } from "../components/stream/StreamMetricsOverlay";
import { AbrState, StreamStats, useStreamStatsAndAbr } from "../hooks/useStreamStatsAndAbr";
import { useStreamInput } from "../hooks/useStreamInput";
import {
  captureStageScreenshot,
  sendClipboardImagePayload,
  sendDroppedFilePayload,
} from "../lib/streamTransfer";
import { WSRelayPlayer } from "../lib/wsRelayPlayer";

interface StreamPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  iceServers: RTCIceServer[];
  prefs: ControllerPreferences;
  onPrefsChange?: (next: ControllerPreferences) => void;
  onDisconnect: () => void;
}

type ConnState = "connecting" | "connected" | "error";

export function StreamPage({ mode, device, iceServers, prefs, onPrefsChange, onDisconnect }: StreamPageProps) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const inputRtRef = useRef<RTCDataChannel | null>(null);
  const ctrlChRef = useRef<RTCDataChannel | null>(null);
  const socketRef = useRef<SignalingSocket | null>(null);
  const wsRelayRef = useRef<WSRelayPlayer | null>(null);
  const retryRef = useRef(new StreamRetry());
  const p2pFallbackTimerRef = useRef<number | null>(null);
  const transportModeRef = useRef<"p2p" | "ws-relay">("p2p");
  const clipMode = mode === "desktop" ? prefs.desktopClipboardMode : prefs.webClipboardMode;
  const autoClip = clipMode === "text_only" || clipMode === "text_image" || clipMode === "auto_focus";
  const pendingClip = useRef("");
  const clipImgAsmRef = useRef<{
    id: string;
    hash: string;
    expected: number;
    received: number;
    chunks: Array<Uint8Array | null>;
  } | null>(null);
  const [canReceive, setCanReceive] = useState(false);

  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState("正在建立远程连接…");
  const [connError, setConnError] = useState("");
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudCollapsed, setHudCollapsed] = useState(true);
  const [showMetrics, setShowMetrics] = useState(false);
  const [metricsExpanded, setMetricsExpanded] = useState(false);
  const [audioHint, setAudioHint] = useState("");
  const [audioOn, setAudioOn] = useState(prefs.defaultAudioOn);
  const [applied, setApplied] = useState<{
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    bitrate: number;
  } | null>(null);
  const audioEnabled = useRef(audioOn);
  const requestedQuality = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const requestedFps = useRef<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const transportPrefRef = useRef<ControllerPreferences["transportMode"]>(prefs.transportMode);
  transportPrefRef.current = prefs.transportMode;
  const userCeilingQualityRef = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const abrStateRef = useRef<AbrState>({
    badStreak: 0,
    goodStreak: 0,
    lastSwitchAt: 0,
    activeQuality: prefs.quality,
  });
  const lastSyncedClipRef = useRef("");
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(prefs.smartMouseMode);
  const [remoteCursorMode, setRemoteCursorMode] = useState(false);
  const remoteCursorModeRef = useRef(false);
  const [pointerLocked, setPointerLocked] = useState(false);
  const [remoteCursorLocked, setRemoteCursorLocked] = useState(false);
  const [remoteCursorShape, setRemoteCursorShape] = useState("default");
  const [remoteCursorCSS, setRemoteCursorCSS] = useState("");
  const cursorCacheRef = useRef<Map<string, string>>(new Map());
  const [videoRotation, setVideoRotation] = useState<number>(0);
  const videoRotationRef = useRef<number>(0);
  const [needsLockGesture, setNeedsLockGesture] = useState(false);
  const smartMouseRef = useRef<SmartMouseMode>(prefs.smartMouseMode);
  const remoteCursorLockedRef = useRef(false);
  const [displays, setDisplays] = useState<RemoteDisplay[]>([]);
  const [activeDisplayId, setActiveDisplayId] = useState<number | null>(null);
  const [dragOverFile, setDragOverFile] = useState(false);
  const [clipToast, setClipToast] = useState("");
  const clipToastTimerRef = useRef<number | null>(null);
  const showToast = (msg: string, durationMs = 2500) => {
    setClipToast(msg);
    if (clipToastTimerRef.current !== null) {
      window.clearTimeout(clipToastTimerRef.current);
    }
    clipToastTimerRef.current = window.setTimeout(() => {
      clipToastTimerRef.current = null;
      setClipToast("");
    }, durationMs);
  };
  const [hostPipeline, setHostPipeline] = useState("");
  const [rates, setRates] = useState<{ capture?: number; send?: number; audioFailed?: boolean }>({});
  const [stats, setStats] = useState<StreamStats>({
    rttMs: null,
    fps: null,
    videoKbps: null,
    codec: "",
    routeType: "",
    remoteIP: "",
  });
  const resetReportedState = () => {
    setRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setApplied(null);
    setHostPipeline("");
    setActiveDisplayId(null);
    setDisplays([]);
  };

  useEffect(() => {
    document.title = device.name ? `${device.name} · XDesk` : "XDesk";
    return () => {
      document.title = "XDesk";
    };
  }, [device.name]);



  const watch = useRef(new VideoWatch());
  const mediaBytes = useRef(0);
  const presented = () => {
    if (watch.current.failed || !watch.current.show(performance.now())) return;
    retryRef.current.reset();
    setConnState("connected");
    setConnError("");
  };
  const sessionIdRef = useRef("");

  const sendInputRt = (jsonText: string): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      wsRelayRef.current.sendInput(jsonText);
      return true;
    }
    const ch = inputRtRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(jsonText);
    return true;
  };

  const sendCtrl = (jsonText: string): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      return wsRelayRef.current.sendCtrl(jsonText);
    }
    const ch = ctrlChRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(jsonText);
    return true;
  };

  const sendStreamPrefs = (
    quality: ControllerPreferences["quality"] = requestedQuality.current,
    fpsCap: ControllerPreferences["fpsCap"] = requestedFps.current,
  ) => {
    const isRelay = transportModeRef.current === "ws-relay" || transportPrefRef.current === "turn";
    return sendCtrl(
      JSON.stringify({
        type: "stream.prefs",
        quality,
        fps_cap: fpsCap,
        bitrate_kbps: getTargetBitrateKbps(quality, isRelay),
        audio_enabled: audioEnabled.current,
        remote_cursor: remoteCursorModeRef.current,
        codec: prefs.codec,
      }),
    );
  };

  const handleToggleRemoteCursor = () => {
    const next = !remoteCursorModeRef.current;
    remoteCursorModeRef.current = next;
    setRemoteCursorMode(next);
    sendCtrl(JSON.stringify({ type: "stream.prefs", remote_cursor: next }));
    showToast(next ? "已开启远端光标模式（无双鼠标）" : "已切回本地零延迟光标");
  };

  const handleQualityChange = (q: ControllerPreferences["quality"]) => {
    userCeilingQualityRef.current = q;
    requestedQuality.current = q;
    abrStateRef.current = {
      badStreak: 0,
      goodStreak: 0,
      lastSwitchAt: Date.now(),
      activeQuality: q,
    };
    sendStreamPrefs(q, requestedFps.current);
    onPrefsChange?.({ ...prefs, quality: q, fpsCap: requestedFps.current });
  };

  const handleFpsCapChange = (f: ControllerPreferences["fpsCap"]) => {
    requestedFps.current = f;
    sendStreamPrefs(requestedQuality.current, f);
    onPrefsChange?.({ ...prefs, quality: userCeilingQualityRef.current, fpsCap: f });
  };

  const handleTransportPrefChange = (next: ControllerPreferences["transportMode"]) => {
    if (next === transportPrefRef.current) return;
    transportPrefRef.current = next;
    onPrefsChange?.({ ...prefs, transportMode: next });
    startConnection();
  };

  const receiveClipboard = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      lastSyncedClipRef.current = text;
      if (pendingClip.current === text) {
        pendingClip.current = "";
        setCanReceive(false);
      }
      showToast("已接收远端文本");
    } catch {
      showToast("无法写入剪贴板，请检查权限或使用 HTTPS");
    }
  };

  const sendClipboardImageFile = (file: Blob) => sendClipboardImagePayload(file, sendCtrl, showToast);

  const sendDroppedFile = (file: File) => sendDroppedFilePayload(file, sendCtrl, showToast);

  const {
    applyPointerLock,
    requestLockIfNeeded,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
  } = useStreamInput({
    mode,
    deviceOs: device.os,
    connState,
    prefs,
    clipMode,
    autoClip,
    smartMouse,
    smartMouseRef,
    pointerLocked,
    setPointerLocked,
    setNeedsLockGesture,
    remoteCursorLockedRef,
    stageRef,
    videoRef,
    canvasRef,
    transportModeRef,
    videoRotationRef,
    watchRef: watch,
    pendingClipRef: pendingClip,
    lastSyncedClipRef,
    sendCtrl,
    sendInputRt,
    receiveClipboard,
    sendClipboardImageFile,
    setHudCollapsed,
    setShowMetrics,
  });

  const handleControlMessage = (rawText: string) =>
    dispatchControlMessage(rawText, {
      mode,
      clipMode,
      autoClip,
      watchRef: watch,
      pendingClipRef: pendingClip,
      clipImgAsmRef,
      cursorCacheRef,
      videoRotationRef,
      smartMouseRef,
      remoteCursorLockedRef,
      setRates,
      setApplied,
      setHostPipeline,
      setConnError,
      setConnState,
      setDisplays,
      setActiveDisplayId,
      setRemoteCursorShape,
      setRemoteCursorCSS,
      setVideoRotation,
      setCanReceive,
      setRemoteCursorLocked,
      receiveClipboard,
      showToast,
      applyPointerLock,
    });

  const clearP2PFallbackTimer = () => {
    if (p2pFallbackTimerRef.current !== null) {
      window.clearTimeout(p2pFallbackTimerRef.current);
      p2pFallbackTimerRef.current = null;
    }
  };

  const retryConnection = (sock: SignalingSocket, message: string) => {
    if (socketRef.current !== sock) return;
    setConnState("error");
    setConnError(message + "，正在自动重连…");
    retryRef.current.schedule(() => {
      if (socketRef.current === sock) startConnection();
    });
  };

  const startWSRelayFallback = (sock: SignalingSocket, reason = "正在建立 WS 中转连接…") => {
    if (socketRef.current !== sock || transportModeRef.current === "ws-relay") return;
    clearP2PFallbackTimer();
    pcRef.current?.close();
    pcRef.current = null;
    inputRtRef.current = null;
    ctrlChRef.current = null;

    transportModeRef.current = "ws-relay";
    resetReportedState();
    setTransportMode("ws-relay");
    setConnStage(reason);

    wsRelayRef.current?.close();
    watch.current = new VideoWatch();
    const relayWatch = watch.current;
    wsRelayRef.current = new WSRelayPlayer({
      sessionId: sessionIdRef.current,
      canvas: canvasRef.current,
      audioEnabled: audioEnabled.current,
      onAudioBlocked: (message) => {
        setAudioHint(message);
        setAudioOn(false);
      },
      onPacket: (bytes, video) => {
        if (watch.current !== relayWatch) return;
        mediaBytes.current += bytes;
        if (video) relayWatch.packet(performance.now());
      },
      onFrame: () => { if (watch.current === relayWatch) presented(); },
      onOpen: () => {
        relayWatch.start(performance.now());
        if (document.hidden) sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
        sendStreamPrefs();
      },
      onFirstFrame: () => {
        sendStreamPrefs();
      },
      onControlMessage: (text) => {
        void handleControlMessage(text);
      },
      onStats: (nextStats) => {
        setStats(nextStats);
      },
      onError: (msg) => {
        if (watch.current !== relayWatch) return;
        relayWatch.failed = true;
        setConnState("error");
        setConnError(msg);
      },
      onClose: () => {
        if (watch.current === relayWatch && transportModeRef.current === "ws-relay") {
          retryConnection(sock, "单端口中继连接已断开");
        }
      },
    });

    sock.send({
      type: "relay.request",
      to: device.id,
      session_id: sessionIdRef.current,
    });
  };

  const startConnection = () => {
    watch.current = new VideoWatch();
    retryRef.current.cancel();
    clearP2PFallbackTimer();
    requestedQuality.current = userCeilingQualityRef.current;
    abrStateRef.current = {
      badStreak: 0,
      goodStreak: 0,
      lastSwitchAt: 0,
      activeQuality: userCeilingQualityRef.current,
    };
    socketRef.current?.send({ type: "rtc.hangup", to: device.id, session_id: sessionIdRef.current });
    socketRef.current?.close();
    pcRef.current?.close();
    if (videoRef.current) videoRef.current.srcObject = null;
    sessionIdRef.current = "rtc_" + Math.random().toString(36).slice(2) + Date.now().toString(36);
    wsRelayRef.current?.close();
    wsRelayRef.current = null;
    transportModeRef.current = "p2p";
    resetReportedState();
    setTransportMode("p2p");
    setConnState("connecting");
    setConnStage(
      transportPrefRef.current === "ws-relay"
        ? "正在建立 WS 中转连接…"
        : transportPrefRef.current === "turn"
          ? "正在通过 TURN 中继连接…"
          : "正在尝试直连（P2P / TURN）…",
    );
    setConnError("");

    const sock = new SignalingSocket("controller");
    socketRef.current = sock;

    const pc = new RTCPeerConnection({
      iceServers,
      ...(transportPrefRef.current === "turn" ? { iceTransportPolicy: "relay" as const } : {}),
    });
    pcRef.current = pc;
    const remoteStream = new MediaStream();
    const active = () => socketRef.current === sock && pcRef.current === pc;
    const earlyIce: RTCIceCandidateInit[] = [];
    let signalingReady = false;

    pc.addTransceiver("video", { direction: "recvonly" });
    pc.addTransceiver("audio", { direction: "recvonly" });

    // Low-latency unreliable mouse delta channel
    const inputRt = pc.createDataChannel("input-rt", {
      ordered: false,
      maxRetransmits: 0,
    });
    inputRtRef.current = inputRt;
    inputRt.onclose = () => {
      if (active() && transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    // Reliable control + keyboard + clipboard + cursor state channel
    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    ctrlChRef.current = ctrlCh;

    ctrlCh.onopen = () => {
      if (!active()) return;
      if (document.hidden) sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: true }));
      sendStreamPrefs();
    };

    ctrlCh.onclose = () => {
      if (active() && transportModeRef.current === "p2p" && pc.connectionState === "connected") {
        startWSRelayFallback(sock);
      }
    };

    ctrlCh.onmessage = async (ev) => {
      if (!active()) return;
      await handleControlMessage(ev.data as string);
    };

    pc.ontrack = (ev) => {
      if (!active()) return;
      if (!remoteStream.getTracks().some((t) => t.id === ev.track.id)) {
        remoteStream.addTrack(ev.track);
      }
      if (videoRef.current) {
        if (videoRef.current.srcObject !== remoteStream) {
          videoRef.current.srcObject = remoteStream;
        }
        void videoRef.current.play().catch(() => {
          if (active() && videoRef.current?.srcObject === remoteStream && audioEnabled.current) {
            setAudioHint("点击开启声音");
            videoRef.current.muted = true;
            setAudioOn(false);
            void videoRef.current.play().catch(() => {});
          }
        });
      }
    };

    pc.onconnectionstatechange = () => {
      if (!active()) return;
      if (pc.connectionState === "connected") {
        clearP2PFallbackTimer();
        retryRef.current.reset();
        setConnState("connected");
        setConnError("");
        watch.current.start(performance.now());
      } else if (pc.connectionState === "failed") {
        if (transportModeRef.current === "p2p") {
          startWSRelayFallback(sock);
        } else {
          setConnState("error");
          setConnError("连接已中断，请检查目标主机是否在线");
        }
      } else if (pc.connectionState === "disconnected" && transportModeRef.current === "p2p") {
        clearP2PFallbackTimer();
        p2pFallbackTimerRef.current = window.setTimeout(() => {
          if (active() && pc.connectionState === "disconnected") startWSRelayFallback(sock);
        }, 3000);
      }
    };

    let offerSent = false;
    const localIce: RTCIceCandidateInit[] = [];
    const sendIce = (payload: RTCIceCandidateInit) =>
      sock.send({ type: "rtc.ice", to: device.id, session_id: sessionIdRef.current, payload });
    pc.onicecandidate = (ev) => {
      if (!active() || !ev.candidate) return;
      const candidate = ev.candidate.toJSON();
      if (offerSent) sendIce(candidate);
      else if (localIce.length < 64) localIce.push(candidate);
    };

    sock.onMessage(async (msg: SignalingEnvelope) => {
      if (socketRef.current !== sock || (msg.session_id && msg.session_id !== sessionIdRef.current)) return;
      if (msg.type === "ws.ready" && signalingReady) {
        if (pc.connectionState !== "connected" && transportModeRef.current !== "ws-relay") startConnection();
        return;
      }
      if (!active() && msg.type !== "rtc.error") return;
      try {
        if (msg.type === "ws.ready") {
          signalingReady = true;
          if (transportPrefRef.current === "ws-relay") {
            startWSRelayFallback(sock, "正在建立 WS 中转连接…");
            return;
          }
          const offer = await pc.createOffer();
          if (!active()) return;
          await pc.setLocalDescription(offer);
          if (!active()) return;
          sock.send({
            type: "rtc.offer",
            to: device.id,
            session_id: sessionIdRef.current,
            payload: offer,
          });
          offerSent = true;
          localIce.splice(0).forEach(sendIce);
          clearP2PFallbackTimer();
          const fallbackMs = transportPrefRef.current === "turn" ? 8000 : 5000;
          p2pFallbackTimerRef.current = window.setTimeout(() => {
            if (pcRef.current === pc && pc.connectionState !== "connected") {
              startWSRelayFallback(sock, "直连超时，正在切换 WS 中转…");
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
          watch.current.failed = true;
          setConnState("error");
          wsRelayRef.current?.close();
          retryRef.current.cancel();
          if (msg.error === "host_remote_control_disabled") {
            setConnError("目标设备已开启单向隔离（不允许被控）");
          } else if (msg.error === "target_offline") {
            retryConnection(sock, "目标设备当前不在线");
          } else {
            setConnError(msg.error || "连接建立失败");
          }
        }
      } catch {
        if (active() && msg.type !== "rtc.ice") startWSRelayFallback(sock);
      }
    });

    sock.connect();
  };

  useEffect(() => {
    if (transportMode === "ws-relay") {
      wsRelayRef.current?.setCanvas(canvasRef.current);
    }
  }, [transportMode]);

  useEffect(() => {
    audioEnabled.current = audioOn;
    wsRelayRef.current?.setAudioEnabled(audioOn);
    sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: audioOn }));
  }, [audioOn]);

  useEffect(() => {
    mediaBytes.current = 0;
    startConnection();
    return () => {
      retryRef.current.reset();
      clearP2PFallbackTimer();
      if (clipToastTimerRef.current !== null) {
        window.clearTimeout(clipToastTimerRef.current);
        clipToastTimerRef.current = null;
      }
      socketRef.current?.send({
        type: "rtc.hangup",
        to: device.id,
        session_id: sessionIdRef.current,
      });
      socketRef.current?.close();
      socketRef.current = null;
      wsRelayRef.current?.close();
      pcRef.current?.close();
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
    };
  }, [device.id]);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.hidden || !socketRef.current) return;
      const action = watch.current.next(performance.now());
      if (action === "reconnect") retryConnection(socketRef.current, "未收到可显示的视频帧");
      else if (action) sendCtrl(JSON.stringify({ type: action }));
    }, 500);
    return () => clearInterval(timer);
  }, []);

  useStreamStatsAndAbr({
    connState,
    abrEnabled: prefs.abrEnabled,
    pcRef,
    mediaBytesRef: mediaBytes,
    watchRef: watch,
    presented,
    stats,
    setStats,
    userCeilingQualityRef,
    abrStateRef,
    requestedQualityRef: requestedQuality,
    requestedFpsRef: requestedFps,
    sendStreamPrefs,
    showToast,
  });


  const captureScreenshot = () => {
    const isWS = transportModeRef.current === "ws-relay";
    const src = isWS ? canvasRef.current : videoRef.current;
    const w = isWS ? canvasRef.current?.width || 0 : videoRef.current?.videoWidth || 0;
    const h = isWS ? canvasRef.current?.height || 0 : videoRef.current?.videoHeight || 0;
    captureStageScreenshot(src, w, h, videoRotationRef.current, device.name, showToast);
  };

  const handleToggleAudio = () => {
    setAudioHint("");
    if (!audioOn) {
      if (transportModeRef.current === "ws-relay") {
        if (!wsRelayRef.current?.unlockAudio()) return;
      } else if (videoRef.current) {
        const video = videoRef.current;
        video.muted = false;
        void video.play().catch(() => {
          if (video !== videoRef.current || transportModeRef.current !== "p2p") return;
          video.muted = true;
          setAudioHint("浏览器阻止了声音播放");
          setAudioOn(false);
          void video.play().catch(() => {});
        });
      }
    }
    setAudioOn(!audioOn);
  };

  const syncClipboardNow = async () => {
    if (clipMode === "off") return;
    try {
      const text = await navigator.clipboard.readText();
      showToast(
        !text
          ? "本地剪贴板没有文本"
          : sendCtrl(JSON.stringify({ type: "clipboard.text", text }))
            ? "已发送本地文本"
            : "控制通道未连接",
      );
    } catch {
      showToast("无法读取剪贴板，请检查权限或使用 HTTPS");
    }
  };

  const sendShortcut = (combo: string) => {
    sendCtrl(JSON.stringify({ type: "shortcut", combo }));
  };

  const toggleFullscreen = async () => {
    if (!document.fullscreenElement) {
      await stageRef.current?.requestFullscreen().catch(() => {});
    } else {
      await document.exitFullscreen().catch(() => {});
    }
  };


  return (
    <div
      ref={stageRef}
      onClick={requestLockIfNeeded}
      onMouseMove={handleMouseMove}
      onMouseDown={(e) => {
        if (e.button === 3 || e.button === 4) e.preventDefault();
        handleMouseButton(e, true);
      }}
      onMouseUp={(e) => {
        if (e.button === 3 || e.button === 4) e.preventDefault();
        handleMouseButton(e, false);
      }}
      onAuxClick={(e) => {
        if (e.button === 3 || e.button === 4) e.preventDefault();
      }}
      onWheel={handleWheel}
      onDragOver={(e) => {
        if (connState !== "connected") return;
        if (e.dataTransfer?.types?.includes("Files")) {
          e.preventDefault();
          setDragOverFile(true);
        }
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setDragOverFile(false);
      }}
      onDrop={(e) => {
        setDragOverFile(false);
        if (connState !== "connected") return;
        const files = e.dataTransfer?.files;
        if (!files || files.length === 0) return;
        e.preventDefault();
        e.stopPropagation();
        void sendDroppedFile(files[0]);
      }}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked || remoteCursorMode ? "none" : remoteCursorCSS || remoteCursorShape }}
      className="relative h-screen w-screen bg-dark-background overflow-hidden select-none flex flex-col justify-between"
    >
      {dragOverFile && connState === "connected" && (
        <div className="absolute inset-0 z-40 bg-black/50 backdrop-blur-sm flex items-center justify-center pointer-events-none animate-backdrop-enter">
          <div className="px-6 py-4 rounded-xl bg-light-surface/95 dark:bg-dark-surface/95 border border-light-border dark:border-dark-border shadow-lg text-center animate-modal-enter">
            <div className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface">
              松开即可传输文件到远端
            </div>
            <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text mt-1">
              自动保存至远端 Downloads/XDesk 目录（单个最大 50 MB）
            </p>
          </div>
        </div>
      )}
      {/* Live Stream Video / WebCodecs Canvas */}
      {transportMode === "ws-relay" ? (
        <canvas
          ref={canvasRef}
          style={
            videoRotation === 90 || videoRotation === 270
              ? {
                  width: "100vh",
                  height: "100vw",
                  left: "50%",
                  top: "50%",
                  transform: `translate(-50%, -50%) rotate(${videoRotation}deg)`,
                }
              : videoRotation === 180
                ? { transform: "rotate(180deg)" }
                : undefined
          }
          className={
            videoRotation === 90 || videoRotation === 270
              ? "absolute object-contain bg-dark-background pointer-events-none select-none"
              : "absolute inset-0 w-full h-full object-contain bg-dark-background pointer-events-none select-none"
          }
        />
      ) : (
        <video
          ref={videoRef}
          onLoadedData={() => {
            if (pcRef.current && videoRef.current?.videoWidth) presented();
          }}
          autoPlay
          playsInline
          muted={!audioOn}
          style={
            videoRotation === 90 || videoRotation === 270
              ? {
                  width: "100vh",
                  height: "100vw",
                  left: "50%",
                  top: "50%",
                  transform: `translate(-50%, -50%) rotate(${videoRotation}deg)`,
                }
              : videoRotation === 180
                ? { transform: "rotate(180deg)" }
                : undefined
          }
          className={
            videoRotation === 90 || videoRotation === 270
              ? "absolute object-contain bg-dark-background pointer-events-none select-none"
              : "absolute inset-0 w-full h-full object-contain bg-dark-background pointer-events-none select-none"
          }
        />
      )}

      {/* Connecting / Error Overlay */}
      {connState !== "connected" && (
        <div
          className="absolute inset-0 z-10 flex items-center justify-center bg-light-background dark:bg-dark-background p-6"
          onClick={(e) => e.stopPropagation()}
        >
          <div className="max-w-sm w-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl p-6 text-center text-light-on-surface dark:text-dark-on-surface flex flex-col items-center gap-4 shadow-sm">
            <div className="w-10 h-10 rounded-full bg-light-border/70 dark:bg-dark-border/70 flex items-center justify-center">
              <Monitor className="w-5 h-5 text-online" />
            </div>
            <div className="flex flex-col gap-1">
              <div className="text-[15px] font-semibold">
                {connState === "connecting" ? `正在连接 ${device.name}...` : "连接未建立"}
              </div>
              <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
                {connState === "connecting"
                  ? connStage
                  : connError}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {connState === "error" && (
                <button
                  type="button"
                  onClick={startConnection}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface text-[13px] font-medium"
                >
                  <RefreshCw className="w-3.5 h-3.5" />
                  重试连接
                </button>
              )}
              <button
                type="button"
                onClick={onDisconnect}
                className="px-3.5 py-2 rounded border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface text-[13px]"
              >
                返回设备列表
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Stream controls */}
      <StreamHudBar
        mode={mode}
        deviceName={device.name}
        connState={connState}
        hudCollapsed={hudCollapsed}
        onHudCollapsedChange={setHudCollapsed}
        displays={displays}
        activeDisplayId={activeDisplayId}
        onSelectDisplay={(id) => sendCtrl(JSON.stringify({ type: "display.select", display_id: id }))}
        onSendShortcut={sendShortcut}
        clipMode={clipMode}
        canReceiveClip={canReceive}
        onSyncClipboard={() => void syncClipboardNow()}
        onReceiveClipboard={() => void receiveClipboard(pendingClip.current)}
        audioOn={audioOn}
        audioFailed={rates.audioFailed}
        audioKbps={stats.audioKbps}
        audioHint={audioHint}
        onToggleAudio={handleToggleAudio}
        onToggleFullscreen={() => void toggleFullscreen()}
        onCaptureScreenshot={captureScreenshot}
        showMetrics={showMetrics}
        onToggleMetrics={() => setShowMetrics((v) => !v)}
        onDisconnect={onDisconnect}
        transportModePref={prefs.transportMode}
        onTransportPrefChange={handleTransportPrefChange}
        smartMouse={smartMouse}
        onSmartMouseChange={setSmartMouse}
        remoteCursorMode={remoteCursorMode}
        onToggleRemoteCursor={handleToggleRemoteCursor}
        applied={applied}
        onQualityChange={handleQualityChange}
        onFpsCapChange={handleFpsCapChange}
        toast={clipToast}
        needsLockGesture={needsLockGesture}
        pointerLocked={pointerLocked}
      />

      {/* Bottom-Left Compact Telemetry Pill (Click to expand debug details) */}
      {showMetrics && connState === "connected" ? (
        <StreamMetricsOverlay
          expanded={metricsExpanded}
          onToggleExpanded={() => setMetricsExpanded((v) => !v)}
          transportMode={transportMode}
          stats={stats}
          mediaBytes={mediaBytes.current}
          rates={rates}
          audioOn={audioOn}
          hostPipeline={hostPipeline}
          abrEnabled={prefs.abrEnabled}
          appliedQuality={applied?.quality ?? null}
          ceilingQuality={userCeilingQualityRef.current}
          smartMouse={smartMouse}
          remoteCursorLocked={remoteCursorLocked}
          pointerLocked={pointerLocked}
          videoWidth={
            transportMode === "ws-relay"
              ? canvasRef.current?.width || 0
              : videoRef.current?.videoWidth || 0
          }
          videoHeight={
            transportMode === "ws-relay"
              ? canvasRef.current?.height || 0
              : videoRef.current?.videoHeight || 0
          }
        />
      ) : (
        <div />
      )}
    </div>
  );
}
