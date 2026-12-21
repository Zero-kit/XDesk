import { invokeTauriStrict } from "../lib/platform";
import { isMobileOs } from "../lib/deviceOs";
import { useStreamAudio } from "../hooks/useStreamAudio";
import { tr, powerLabel } from "../i18n/index.ts";
import { TransferTray } from "../components/TransferTray";
import { finishDisplayDetach, openDisplayWindow, streamOptions, type DisplayMode, type RemoteDisplay } from "../lib/displayWindows";
import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useEffect, useRef, useState } from "react";
import { Device, SignalingSocket } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { dispatchControlMessage } from "../lib/streamControl";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { StreamHudBar } from "../components/stream/StreamHudBar";
import { openToolWindow, type QuickTool } from "../lib/toolWindow";
import { StreamMetricsOverlay } from "../components/stream/StreamMetricsOverlay";
import { StreamStageOverlay } from "../components/stream/StreamStageOverlay";
import { TouchControlBar } from "../components/stream/TouchControlBar";
import { ConfirmDialog } from "../components/ui";
import { ConnState, useStreamConnection } from "../hooks/useStreamConnection";
import { AbrState, StreamStats, useStreamStatsAndAbr } from "../hooks/useStreamStatsAndAbr";
import { useStreamInput } from "../hooks/useStreamInput";
import { useTouchInput } from "../hooks/useTouchInput";
import { useMicPassthrough } from "../hooks/useMicPassthrough";
import { useTransfers } from "../hooks/useTransfers";
import { captureStageScreenshot } from "../lib/streamImages";
import { useStreamChannels } from "../hooks/useStreamChannels";
import { useStreamClipboard } from "../hooks/useStreamClipboard";

interface StreamPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  iceServers: RTCIceServer[];
  prefs: ControllerPreferences;
  onPrefsChange?: (next: ControllerPreferences) => void;
  onDisconnect: () => void;
}

export function StreamPage({ mode, device, iceServers, prefs, onPrefsChange, onDisconnect }: StreamPageProps) {
  const isMobileViewOnly = isMobileOs(device.os);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const { transportModeRef, inputRtRef, ctrlChRef, wsRelayRef, sendInputRt, sendCtrl, buffered } = useStreamChannels();
  const socketRef = useRef<SignalingSocket | null>(null);
  const retryRef = useRef(new StreamRetry());
  const [options] = useState(streamOptions);
  const clipMode = options.secondary ? "off" : mode === "desktop" ? prefs.desktopClipboardMode : prefs.webClipboardMode;
  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState(tr("connectingToRemoteDesktop"));
  const [connError, setConnError] = useState("");
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudCollapsed, setHudCollapsed] = useState(!options.extend && mode !== "desktop");
  const [showMetrics, setShowMetrics] = useState(false);
  const showMetricsRef = useRef(false);
  showMetricsRef.current = showMetrics;
  const [metricsExpanded, setMetricsExpanded] = useState(false);
  const {
    audioHint, setAudioHint, audioOn, setAudioOn, audioEnabled,
    autoplayMutedRef, unlockAutoplayAudio, handleToggleAudio,
  } = useStreamAudio(!options.secondary && prefs.defaultAudioOn, videoRef, transportModeRef, wsRelayRef);
  const [applied, setApplied] = useState<{
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    bitrate: number;
  } | null>(null);
  const requestedQuality = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const requestedFps = useRef<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const transportPrefRef = useRef<ControllerPreferences["transportMode"]>(prefs.transportMode);
  transportPrefRef.current = prefs.transportMode;
  const codecPrefRef = useRef<ControllerPreferences["codec"]>(prefs.codec);
  codecPrefRef.current = prefs.codec;
  const wsHevcSupportedRef = useRef(false);
  useEffect(() => {
    if (typeof VideoDecoder === "undefined" || typeof VideoDecoder.isConfigSupported !== "function") return;
    void VideoDecoder.isConfigSupported({
      codec: "hvc1.1.6.L120.B0",
      hardwareAcceleration: "prefer-hardware",
    })
      .then((res) => {
        if (res.supported) {
          wsHevcSupportedRef.current = true;
          if (transportModeRef.current === "ws-relay" && codecPrefRef.current !== "h264") {
            sendStreamPrefs();
          }
        }
      })
      .catch(() => {});
  }, []);
  const userCeilingQualityRef = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const abrStateRef = useRef<AbrState>({
    badStreak: 0,
    goodStreak: 0,
    lastSwitchAt: 0,
    activeQuality: prefs.quality,
  });
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(prefs.smartMouseMode);
  const [hiddenCursor, setHiddenCursor] = useState(false);
  const [remoteCursorMode, setRemoteCursorMode] = useState(false);
  const remoteCursorModeRef = useRef(false);
  const [chroma444, setChroma444] = useState(prefs.chroma === "444");
  const chroma444Ref = useRef(prefs.chroma === "444");
  const [privacyBlackout, setPrivacyBlackout] = useState(false);
  const [touchBarOpen, setTouchBarOpen] = useState(() =>
    typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches,
  );
  const [pendingPowerAction, setPendingPowerAction] = useState<"restart" | "shutdown" | null>(null);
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
  const [stoppedDisplays, setStoppedDisplays] = useState<Set<number>>(() => new Set());
  const [detachedDisplays, setDetachedDisplays] = useState<Set<number>>(() => new Set());
  const hiddenDisplays = new Set([...stoppedDisplays, ...detachedDisplays]);
  const pendingDock = useRef(new Map<string, number>());
  const dockChannel = useRef<BroadcastChannel | null>(null);
  const dockGeneration = useRef(0);
  const resumeDisplay = (id: number) => {
    if (id !== activeDisplayId && !sendCtrl(JSON.stringify({ type: "display.select", display_id: id }))) return false;
    setStoppedDisplays(prev => {
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
    setDetachedDisplays(prev => {
      const next = new Set(prev); next.delete(id); return next;
    });
    return true;
  };
  const stopViewing = (id: number, temporary = false) => {
    const fallback = displays.find(d => d.is_main && d.id !== id && !hiddenDisplays.has(d.id)) ??
      displays.find(d => d.id !== id && !hiddenDisplays.has(d.id));
    if (!fallback) return;
    if (id === activeDisplayId && !sendCtrl(JSON.stringify({ type: "display.select", display_id: fallback.id }))) return;
    (temporary ? setDetachedDisplays : setStoppedDisplays)(prev => new Set(prev).add(id));
  };
  const dockReceiver = useRef<(token: string, id: number) => void>(() => {});
  dockReceiver.current = (token, id) => {
    if (pendingDock.current.get(token) !== id || !displays.some(d => d.id === id)) return;
    if (!resumeDisplay(id)) return;
    pendingDock.current.delete(token);
    dockChannel.current?.postMessage({ type: "returned", token, id });
  };
  const onDisconnectRef = useRef(onDisconnect);
  onDisconnectRef.current = onDisconnect;
  useEffect(() => {
    if (typeof BroadcastChannel === "undefined") return;
    const generation = ++dockGeneration.current;
    const channel = new BroadcastChannel(`xdesk-display-${device.id}`);
    dockChannel.current = channel;
    channel.onmessage = ({data}) => {
      if (!data || typeof data.token !== "string" || !Number.isInteger(data.id)) return;
      if (data.type === "closed") {
        if (finishDisplayDetach(pendingDock.current, data.token, data.id)) {
          setDetachedDisplays(prev => { const next = new Set(prev); next.delete(data.id); return next; });
        }
      } else if (data.type === "return") dockReceiver.current(data.token, data.id);
      else if (data.type === "returned" && data.token === options.dockToken && data.id === options.display) onDisconnectRef.current();
    };
    const notifyClosed = () => {
      if (options.dockToken && options.display != null)
        channel.postMessage({ type: "closed", token: options.dockToken, id: options.display });
    };
    window.addEventListener("pagehide", notifyClosed);
    return () => {
      window.removeEventListener("pagehide", notifyClosed);
      dockChannel.current = null;
      // React StrictMode immediately reopens the channel in development.
      // Confirm an actual unmount before notifying the parent.
      window.setTimeout(() => {
        if (dockGeneration.current === generation) notifyClosed();
        channel.close();
      }, 0);
    };
  }, [device.id, options.dockToken, options.display]);
  const returnDisplay = async (requireDrop: boolean) => {
    if (options.display == null || !displays.some(d => d.id === options.display)) return;
    if (options.parentHwnd && mode === "desktop") {
      try {
        if (await invokeTauriStrict<boolean>("return_native_display", {
          deviceId: device.id, displayId: options.display, parentHwnd: options.parentHwnd, requireDrop,
        })) onDisconnect();
      } catch (error) { showToast(String(error)); }
    } else if (!requireDrop && options.nativeDock) {
      onDisconnect();
    } else if (!requireDrop && options.dockToken) {
      dockChannel.current?.postMessage({ type: "return", token: options.dockToken, id: options.display });
    }
  };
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
  const [fpsHistory, setFpsHistory] = useState<number[]>([]);
  const relayRttRef = useRef<number | null>(null);
  const reportStats = (sample: StreamStats) => {
    setStats(sample);
    if (!showMetricsRef.current) return;
    // Record only fresh samples. A gap starts a new trend rather than repeating the last FPS.
    const fps = sample.fps;
    setFpsHistory(prev => fps == null ? [] : [...prev.slice(-29), Math.round(fps)]);
  };
  const handleRelayStats = (sample: StreamStats) => {
    relayRttRef.current = sample.rttMs;
    if (showMetricsRef.current) reportStats(sample);
  };
  useEffect(() => {
    // Wait for a new sample after reopening the panel.
    setFpsHistory([]);
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "" });
  }, [showMetrics]);
  const initialDisplayAppliedRef = useRef(false);
  const resetReportedState = () => {
    relayRttRef.current = null;
    queue.reset();
    initialDisplayAppliedRef.current = false;
    setRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setFpsHistory([]);
    setPrivacyBlackout(false);
    setApplied(null);
    setHostPipeline("");
    setActiveDisplayId(null);
    setDisplays([]);
  };

  const requestExtension = (requested?: DisplayMode) => {
    const windows = /^(win32|windows)/i.test(device.os ?? "");
    return sendCtrl(JSON.stringify({
      type: "display.extend",
      ...(windows ? { add_display: true, ...requested } : {
        width: Math.round(innerWidth * devicePixelRatio),
        height: Math.round(innerHeight * devicePixelRatio),
      }),
    }));
  };

  useEffect(() => {
    if (connState !== "connected") {
      initialDisplayAppliedRef.current = false;
      return;
    }
    if (initialDisplayAppliedRef.current || displays.length === 0) return;
    if (options.extend) {
      initialDisplayAppliedRef.current = requestExtension();
    } else if (options.display != null) {
      if (!displays.some(d => d.id === options.display)) {
        initialDisplayAppliedRef.current = true;
        showToast(tr("displayDisconnected"));
        return;
      }
      initialDisplayAppliedRef.current = activeDisplayId === options.display ||
        sendCtrl(JSON.stringify({ type: "display.select", display_id: options.display }));
    }
  }, [connState, displays, activeDisplayId]);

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
        abr_enabled: prefs.abrEnabled,
        remote_cursor: remoteCursorModeRef.current,
        chroma_444: chroma444Ref.current,
        ws_hevc: wsHevcSupportedRef.current && prefs.codec !== "h264",
        codec: prefs.codec,
      }),
    );
  };

  const changeCursorMode = (mode: "local" | "remote" | "hidden") => {
    const remote = mode === "remote";
    remoteCursorModeRef.current = remote;
    setRemoteCursorMode(remote);
    setHiddenCursor(mode === "hidden");
    sendCtrl(JSON.stringify({ type: "stream.prefs", remote_cursor: remote }));
  };

  const handleToggleChroma444 = () => {
    const next = !chroma444Ref.current;
    chroma444Ref.current = next;
    setChroma444(next);
    sendCtrl(JSON.stringify({ type: "stream.prefs", chroma_444: next }));
    onPrefsChange?.({ ...prefs, chroma: next ? "444" : "420" });
    showToast(next ? tr("requested444TextMode") : tr("switchedToStandard420"));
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

  const {
    autoClip, pendingClip, clipImgAsmRef, lastSyncedClipRef, canReceive, setCanReceive,
    receiveClipboard, sendClipboardImageFile, syncClipboardNow, typeClipboardNow,
  } = useStreamClipboard(clipMode, sendCtrl, showToast);

  const queue = useTransfers({ sendCtrl, buffered });
  const handleOpenTool = (tool: QuickTool) => {
    void openToolWindow(mode, device, tool, { notify: showToast });
  };
  useEffect(()=>{ if (connState !== "connected") queue.reset(); },[connState,queue]);

  useEffect(() => {
    // Leave headroom for interactive traffic when RTT or recent loss increases.
    const loss = stats.packetLoss ?? 0;
    const rtt = stats.rttMs ?? 0;
    queue.setRate(loss >= 3 || rtt >= 200 ? 0.125 : loss >= 1 || rtt >= 100 ? 0.5 : 0, true);
  },[queue,stats.packetLoss,stats.rttMs]);

  const { micOn, toggleMic } = useMicPassthrough({ connState, sendCtrl, showToast });

  const handleTogglePrivacyBlackout = () => {
    const next = !privacyBlackout;
    setPrivacyBlackout(next);
    sendCtrl(JSON.stringify({ type: "privacy.toggle", enabled: next }));
    showToast(next ? tr("privacyEnabled") : tr("physicalScreenRestored"));
  };

  const executePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    sendCtrl(JSON.stringify({ type: "system.power", action }));
    showToast(tr("remoteCommandSent", powerLabel(action)));
  };

  const handlePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (action === "restart" || action === "shutdown") {
      setPendingPowerAction(action);
      return;
    }
    executePowerAction(action);
  };

  const handleOpenDisplayWindow = (displayId: number) => {
    const dockToken = crypto.randomUUID?.() ?? Math.random().toString(36).slice(2);
    pendingDock.current.set(dockToken, displayId);
    void openDisplayWindow(mode, device, { display: displayId, secondary: true, dockToken })
      .then(() => { if (pendingDock.current.has(dockToken)) stopViewing(displayId, true); })
      .catch(e => { pendingDock.current.delete(dockToken); showToast(String(e)); });
  };


  const {
    applyPointerLock,
    requestLockIfNeeded,
    getNormalizedVideoPoint,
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
      onTransferPacket: (pkt) => queue.receive(pkt),
    });

  const {
    touchMode,
    setTouchMode,
    viewport,
    resetViewport,
    localCursor,
    handleTouchStart,
    handleTouchMove,
    handleTouchEnd,
    handleTouchCancel,
  } = useTouchInput({
    activeDisplayId,
    connState,
    stageRef,
    remoteCursorLocked,
    getNormalizedVideoPoint,
    sendCtrl,
    sendInputRt,
    onThreeFingerTap: () => setTouchBarOpen((v) => !v),
  });

  const { startConnection } = useStreamConnection({
    deviceId: device.id,
    iceServers,
    transportPrefRef,
    codecPrefRef,
    userCeilingQualityRef,
    requestedQualityRef: requestedQuality,
    abrStateRef,
    audioEnabledRef: audioEnabled,
    audioOn,
    transportMode,
    transportModeRef,
    videoRef,
    canvasRef,
    pcRef,
    inputRtRef,
    ctrlChRef,
    socketRef,
    wsRelayRef,
    sessionIdRef,
    watchRef: watch,
    retryRef,
    mediaBytesRef: mediaBytes,
    clipToastTimerRef,
    setTransportMode,
    setConnState,
    setConnStage,
    setConnError,
    setAudioHint,
    setAudioOn,
    onAutoplayAudioBlocked: () => {
      autoplayMutedRef.current = true;
      showToast(tr("autoplayBlocked"), 3500);
    },
    setStats: handleRelayStats,
    resetReportedState,
    presented,
    sendCtrl,
    sendStreamPrefs,
    handleControlMessage,
  });

  useStreamStatsAndAbr({
    connState,
    abrEnabled: prefs.abrEnabled,
    showMetricsRef,
    externalRttRef: relayRttRef,
    pcRef,
    mediaBytesRef: mediaBytes,
    watchRef: watch,
    presented,
    setStats: reportStats,
    userCeilingQualityRef,
    abrStateRef,
    requestedQualityRef: requestedQuality,
    requestedFpsRef: requestedFps,
    sendCtrl,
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

  const sendShortcut = (combo: string) => {
    sendCtrl(JSON.stringify({ type: "shortcut", combo }));
  };

  const handleRefreshStream = () => {
    sendCtrl(JSON.stringify({ type: "keyframe.req" }));
    sendCtrl(JSON.stringify({ type: "capture.restart" }));
    showToast(tr("videoRefreshRequested"));
  };

  const handlePickFiles = (files: FileList) => {
    if (connState !== "connected" || files.length === 0) return;
    queue.add(Array.from(files,file=>({file})));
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
        unlockAutoplayAudio();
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
      onTouchStart={(e) => {
        unlockAutoplayAudio();
        handleTouchStart(e);
      }}
      onTouchMove={handleTouchMove}
      onTouchEnd={handleTouchEnd}
      onTouchCancel={handleTouchCancel}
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
        handlePickFiles(files);
      }}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked || remoteCursorMode || hiddenCursor ? "none" : remoteCursorCSS || remoteCursorShape }}
      className="relative h-screen w-screen bg-dark-background overflow-hidden select-none touch-none flex flex-col justify-between"
    >
      <TransferTray queue={queue}/>
      <StreamStageOverlay
        deviceName={device.name}
        connState={connState}
        connStage={connStage}
        connError={connError}
        dragOverFile={dragOverFile}
        transportMode={transportMode}
        videoRotation={videoRotation}
        audioOn={audioOn}
        viewport={viewport}
        localCursor={localCursor}
        videoRef={videoRef}
        canvasRef={canvasRef}
        onVideoLoadedData={() => {
          if (pcRef.current && videoRef.current?.videoWidth) presented();
        }}
        onRetry={startConnection}
        onDisconnect={onDisconnect}
      />

      {/* Stream controls */}
      <StreamHudBar
        mode={mode}
        deviceName={device.name}
        deviceOs={device.os}
        viewOnly={isMobileViewOnly}
        connState={connState}
        hudCollapsed={hudCollapsed}
        onHudCollapsedChange={setHudCollapsed}
        displays={displays}
        activeDisplayId={activeDisplayId}
        onExtendDisplay={requestExtension}
        hiddenDisplayIds={hiddenDisplays}
        onStopViewing={stopViewing}
        onResumeViewing={resumeDisplay}
        onReturnDisplay={options.parentHwnd || options.dockToken ? returnDisplay : undefined}
        displayDockData={options.dockToken && options.display != null ? JSON.stringify({token: options.dockToken, id: options.display}) : undefined}
        onDisplayDrop={data => {
          try {
            const {token,id} = JSON.parse(data);
            if (typeof token === "string" && Number.isInteger(id)) dockReceiver.current(token,id);
          } catch { /* Ignore other applications' drag data. */ }
        }}
        onRemoveDisplay={(id) => sendCtrl(JSON.stringify({type: "display.remove", display_id: id}))}
        onDisplayMode={(id, width, height, refresh_rate) => sendCtrl(JSON.stringify({
          type: "display.mode", display_id: id, width, height, refresh_rate,
        }))}
        onSelectDisplay={(id) => sendCtrl(JSON.stringify({ type: "display.select", display_id: id }))}
        onSendShortcut={sendShortcut}
        clipMode={clipMode}
        canReceiveClip={canReceive}
        onSyncClipboard={() => void syncClipboardNow()}
        onTypeClipboard={() => void typeClipboardNow()}
        onReceiveClipboard={() => void receiveClipboard(pendingClip.current)}
        audioOn={audioOn}
        audioFailed={rates.audioFailed}
        audioKbps={stats.audioKbps}
        audioHint={audioHint && tr(audioHint)}
        onToggleAudio={handleToggleAudio}
        micOn={micOn}
        onToggleMic={() => void toggleMic()}
        touchBarOpen={touchBarOpen}
        onToggleTouchBar={() => setTouchBarOpen((v) => !v)}
        onToggleFullscreen={() => void toggleFullscreen()}
        onCaptureScreenshot={captureScreenshot}
        onSendFiles={handlePickFiles}
        onRefreshStream={handleRefreshStream}
        showMetrics={showMetrics}
        onToggleMetrics={() => setShowMetrics((v) => !v)}
        onDisconnect={onDisconnect}
        transportModePref={prefs.transportMode}
        onTransportPrefChange={handleTransportPrefChange}
        smartMouse={smartMouse}
        onSmartMouseChange={setSmartMouse}
        remoteCursorMode={remoteCursorMode}
        hiddenCursor={hiddenCursor}
        onCursorModeChange={changeCursorMode}
        chroma444={chroma444}
        onToggleChroma444={handleToggleChroma444}
        privacyBlackout={privacyBlackout}
        onTogglePrivacyBlackout={handleTogglePrivacyBlackout}
        onOpenTool={handleOpenTool}
        onPowerAction={handlePowerAction}
        onOpenDisplayWindow={handleOpenDisplayWindow}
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
          fpsHistory={fpsHistory}
          fpsCap={applied?.fps ?? prefs.fpsCap}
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
      {connState === "connected" && !isMobileViewOnly && (
        <TouchControlBar
          visible={touchBarOpen}
          deviceOs={device.os}
          touchMode={touchMode}
          onTouchModeChange={(next) => {
            setTouchMode(next);
            showToast(next === "trackpad" ? tr("trackpadEnabled") : tr("directTouchEnabled"));
          }}
          zoomScale={viewport.scale}
          onResetZoom={resetViewport}
          onTypeClipboard={() => void typeClipboardNow()}
          sendCtrl={sendCtrl}
          onClose={() => setTouchBarOpen(false)}
        />
      )}
      <ConfirmDialog
        open={pendingPowerAction !== null}
        title={pendingPowerAction === "shutdown" ? tr("shutDownRemoteDevice") : tr("restartRemoteDevice")}
        description={tr("remotePowerWarning", device.name, pendingPowerAction === "shutdown" ? tr("shutDown") : tr("restart"))}
        confirmLabel={pendingPowerAction === "shutdown" ? tr("shutDownNow") : tr("restartNow")}
        danger
        onCancel={() => setPendingPowerAction(null)}
        onConfirm={() => {
          if (pendingPowerAction) executePowerAction(pendingPowerAction);
          setPendingPowerAction(null);
        }}
      />
    </div>
  );
}
