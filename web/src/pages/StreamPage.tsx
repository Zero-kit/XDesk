import { isMobileOs } from "../lib/deviceOs";
import { useStreamAudio } from "../hooks/useStreamAudio";
import { tr, powerLabel } from "../i18n/index.ts";
import { TransferTray } from "../components/TransferTray";
import { displayLabel, streamOptions } from "../lib/displayWindows";
import { useStreamDisplays } from "../hooks/useStreamDisplays";
import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { accountPreferenceFields, accountSyncActive, accountSyncLoaded, subscribeAccountSync, updateAccountSync } from "../lib/accountSync.ts";
import { Device, SignalingSocket } from "../lib/api";
import { ClientMode, primaryShortcut } from "../lib/platform";
import { dispatchControlMessage } from "../lib/streamControl";
import { ControllerPreferences, SmartMouseMode, type DeviceStreamPreferences } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { StreamHudBar } from "../components/stream/StreamHudBar";
import { openToolWindow, type QuickTool } from "../lib/toolWindow";
import { StreamMetricsOverlay } from "../components/stream/StreamMetricsOverlay";
import { StreamStageOverlay } from "../components/stream/StreamStageOverlay";
import { TouchControlBar } from "../components/stream/TouchControlBar";
import { ConfirmDialog, StreamOverlayContext } from "../components/ui";
import { ConnState, useStreamConnection } from "../hooks/useStreamConnection";
import { AbrState, StreamStats, useStreamStatsAndAbr } from "../hooks/useStreamStatsAndAbr";
import { useStreamInput } from "../hooks/useStreamInput";
import { useTouchInput } from "../hooks/useTouchInput";
import { useMicPassthrough } from "../hooks/useMicPassthrough";
import { useTransfers } from "../hooks/useTransfers";
import { captureStageScreenshot } from "../lib/streamImages";
import { useStreamChannels } from "../hooks/useStreamChannels";
import { useStreamClipboard } from "../hooks/useStreamClipboard";
import { streamHintKey } from "./OnboardingPage";

function FirstStreamHint() {
  const cloudSeen = useSyncExternalStore(subscribeAccountSync, () => accountSyncActive()
    ? !accountSyncLoaded() || accountPreferenceFields().stream_hint_seen === true
    : false, () => false);
  const [visible, setVisible] = useState(() => {
    if (accountSyncActive()) return true;
    try { return !localStorage.getItem(streamHintKey); }
    catch { return false; }
  });
  const dismiss = useCallback(() => {
    setVisible(false);
    if (accountSyncActive()) {
      updateAccountSync({ stream_hint_seen: true });
      return;
    }
    try { localStorage.setItem(streamHintKey, "1"); }
    catch { /* Ignore storage policies in private windows. */ }
  }, []);
  useEffect(() => {
    if (!visible || cloudSeen) return;
    const timer = window.setTimeout(dismiss, 8000);
    return () => window.clearTimeout(timer);
  }, [visible, cloudSeen, dismiss]);
  if (!visible || cloudSeen) return null;
  return <aside className="absolute bottom-12 left-1/2 z-30 flex max-w-[calc(100%-2rem)] [translate:-50%_0] cursor-default items-center gap-3 rounded-full border border-hud-border bg-hud-surface/90 px-4 py-2 text-xs text-hud-text animate-toast-enter shadow-lg backdrop-blur-sm"
    onClick={e => e.stopPropagation()} onMouseDown={e => e.stopPropagation()}
    onMouseUp={e => e.stopPropagation()} onMouseMove={e => e.stopPropagation()}
    onTouchStart={e => e.stopPropagation()} onTouchMove={e => e.stopPropagation()} onTouchEnd={e => e.stopPropagation()}>
    <span>{tr("guideStreamShortcuts", primaryShortcut("H", true), primaryShortcut("I", true))}</span>
    <button type="button" className="shrink-0 cursor-pointer rounded-full px-2.5 py-1 hover:bg-white/15" onClick={dismiss}>{tr("guideDismissHint")}</button>
  </aside>;
}

interface StreamPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  iceServers: RTCIceServer[];
  prefs: ControllerPreferences;
  onDevicePrefsChange?: (next: Partial<DeviceStreamPreferences>) => void;
  onTransportPrefChange?: (next: ControllerPreferences["transportMode"]) => void;
  onDisconnect: () => void;
  initialViewOnly?: boolean;
}

export function StreamPage({ mode, device, iceServers, prefs, onDevicePrefsChange, onTransportPrefChange, onDisconnect, initialViewOnly }: StreamPageProps) {
  const isMobileViewOnly = isMobileOs(device.os);
  const requiresViewOnly = isMobileViewOnly || !device.os;
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const { transportModeRef, inputRtRef, ctrlChRef, wsRelayRef, sendInputRt: sendInput, sendCtrl: sendControl, buffered } = useStreamChannels();
  const socketRef = useRef<SignalingSocket | null>(null);
  const retryRef = useRef(new StreamRetry());
  const [options] = useState(streamOptions);
  const preferredViewOnly = initialViewOnly ?? options.viewOnly ?? Boolean(options.extend);
  const [viewOnly, setViewOnly] = useState(() => requiresViewOnly || preferredViewOnly);
  const waitingForDeviceOS = useRef(!device.os);
  const viewOnlyRef = useRef(viewOnly);
  const sendInputRt = useCallback((payload: Uint8Array) => !viewOnlyRef.current && sendInput(payload), [sendInput]);
  const sendCtrl = useCallback((json: string) => {
    if (viewOnlyRef.current) {
      const { type } = JSON.parse(json);
      if (!["stream.prefs", "stream.visibility", "keyframe.req", "capture.restart", "relay.ping", "audio.prefs", "file.cancel", "mic.stop",
        "abr.telemetry", "display.select", "display.list", "stream.promote"].includes(type)) return false;
    }
    return sendControl(json);
  }, [sendControl]);
  const clipMode = viewOnly || options.secondary ? "off" : mode === "desktop" ? prefs.desktopClipboardMode : prefs.webClipboardMode;
  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState(tr("connectingToRemoteDesktop"));
  const [connError, setConnError] = useState("");
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudCollapsed, setHudCollapsed] = useState(false);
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
  const {
    displays, activeDisplayId, hiddenDisplays, displayBusy, displayOperationPending,
    resetDisplays, onDisplayEvent, requestExtension, selectDisplay, changeDisplayMode, removeDisplay,
    resumeDisplay, stopViewing, returnDisplay, handleOpenDisplayWindow, onDisplayDrop,
  } = useStreamDisplays({ connState, mode, device, options, viewOnly, sendCtrl, sendInitialExtension: requiresViewOnly ? undefined : sendControl, showToast, onDisconnect });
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
  const resetReportedState = () => {
    relayRttRef.current = null;
    queue.reset();
    setRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setFpsHistory([]);
    setPrivacyBlackout(false);
    setApplied(null);
    setHostPipeline("");
    resetDisplays();
  };

  const windowDisplay = options.display == null ? undefined :
    displays.find(d => d.id === activeDisplayId) ?? displays.find(d => d.id === options.display);
  const windowDisplayName = windowDisplay ? displayLabel(windowDisplay) : "";
  useEffect(() => {
    const title = windowDisplayName ? `${device.name} — ${windowDisplayName}` : device.name ? `${device.name} · XDesk` : "XDesk";
    document.title = title;
    if (mode === "desktop" && options.secondary) {
      void import("@tauri-apps/api/window").then(({ getCurrentWindow }) => getCurrentWindow().setTitle(title)).catch(() => {});
    }
    return () => { document.title = "XDesk"; };
  }, [device.name, mode, options.secondary, windowDisplayName]);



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
    onDevicePrefsChange?.({ chroma: next ? "444" : "420" });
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
    onDevicePrefsChange?.({ quality: q });
  };

  const handleFpsCapChange = (f: ControllerPreferences["fpsCap"]) => {
    requestedFps.current = f;
    sendStreamPrefs(requestedQuality.current, f);
    onDevicePrefsChange?.({ fpsCap: f });
  };

  const handleTransportPrefChange = (next: ControllerPreferences["transportMode"]) => {
    if (next === transportPrefRef.current) return;
    transportPrefRef.current = next;
    onTransportPrefChange?.(next);
    startConnection();
  };

  const {
    autoClip, pendingClip, clipImgAsmRef, lastSyncedClipRef, canReceive, setCanReceive,
    receiveClipboard, sendClipboardImageFile, syncClipboardNow, typeClipboardNow,
  } = useStreamClipboard(clipMode, sendCtrl, showToast);

  const queue = useTransfers({ sendCtrl, buffered });
  const handleOpenTool = (tool: QuickTool) => {
    if (viewOnlyRef.current) return;
    void openToolWindow(mode, device, tool, { notify: showToast });
  };
  useEffect(()=>{ if (connState !== "connected") queue.reset(); },[connState,queue]);

  useEffect(() => {
    // Leave headroom for interactive traffic when RTT or recent loss increases.
    const loss = stats.packetLoss ?? 0;
    const rtt = stats.rttMs ?? 0;
    queue.setRate(loss >= 3 || rtt >= 200 ? 0.125 : loss >= 1 || rtt >= 100 ? 0.5 : 0, true);
  },[queue,stats.packetLoss,stats.rttMs]);

  const { micOn, toggleMic } = useMicPassthrough({ connState, sendCtrl, showToast, enabled: !viewOnly });

  const handleTogglePrivacyBlackout = () => {
    const next = !privacyBlackout;
    if (!sendCtrl(JSON.stringify({ type: "privacy.toggle", enabled: next }))) return;
    setPrivacyBlackout(next);
    showToast(next ? tr("privacyEnabled") : tr("physicalScreenRestored"));
  };

  const executePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (!sendCtrl(JSON.stringify({ type: "system.power", action }))) return;
    showToast(tr("remoteCommandSent", powerLabel(action)));
  };

  const handlePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (viewOnlyRef.current) return;
    if (action === "restart" || action === "shutdown") {
      setPendingPowerAction(action);
      return;
    }
    executePowerAction(action);
  };

  const {
    applyPointerLock,
    requestLockIfNeeded,
    getNormalizedVideoPoint,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
    inputIsIdle,
    releaseLocalInputs,
  } = useStreamInput({
    viewOnly,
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

  const changeViewOnly = (next: boolean) => {
    if (next === viewOnlyRef.current) return;
    if (next) {
      handleTouchCancel();
      releaseLocalInputs();
      void applyPointerLock(false);
      setTouchBarOpen(false);
      setPendingPowerAction(null);
      setDragOverFile(false);
    }
    viewOnlyRef.current = next;
    setViewOnly(next);
  };

  const toggleViewOnly = () => {
    if (!requiresViewOnly) changeViewOnly(!viewOnlyRef.current);
  };
  const changeViewOnlyRef = useRef(changeViewOnly);
  changeViewOnlyRef.current = changeViewOnly;
  useEffect(() => {
    if (requiresViewOnly) changeViewOnlyRef.current(true);
    else if (waitingForDeviceOS.current) changeViewOnlyRef.current(preferredViewOnly);
    waitingForDeviceOS.current = !device.os;
  }, [device.os, preferredViewOnly, requiresViewOnly]);

  const toggleViewOnlyRef = useRef(toggleViewOnly);
  toggleViewOnlyRef.current = toggleViewOnly;
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.repeat || event.isComposing || event.getModifierState("AltGraph") || !event.ctrlKey || !event.altKey || event.code !== "KeyV" || requiresViewOnly) return;
      if (event.target instanceof Element && event.target.closest("[data-stream-local-input]")) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      toggleViewOnlyRef.current();
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [requiresViewOnly]);

  const handleControlMessage = (rawText: string) =>
    dispatchControlMessage(rawText, {
      mode,
      clipMode,
      viewOnlyRef,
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
      onDisplayEvent,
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
    touchInputIsIdle,
  } = useTouchInput({
    activeDisplayId,
    connState,
    viewOnly,
    stageRef,
    remoteCursorLocked,
    getNormalizedVideoPoint,
    sendCtrl,
    sendInputRt,
    onThreeFingerTap: () => setTouchBarOpen((v) => !v),
  });

  const relayCanProbe = useRef<() => boolean>(() => false);
  relayCanProbe.current = () => connState === "connected" && !privacyBlackout && !micOn &&
    !options.extend && !options.secondary && !displayOperationPending() &&
    displays.some(d => d.id === activeDisplayId && d.is_main);
  const relayCanUpgrade = useRef<() => boolean>(() => false);
  relayCanUpgrade.current = () => relayCanProbe.current() && inputIsIdle() && touchInputIsIdle() &&
    !queue.tasks.some(t => !queue.finished(t));

  const { startConnection } = useStreamConnection({
    deviceId: device.id,
    relayCanProbe,
    relayCanUpgrade,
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
    <StreamOverlayContext.Provider value>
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
        if (viewOnly || connState !== "connected") return;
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
        if (viewOnly) { e.preventDefault(); return; }
        if (connState !== "connected") return;
        const files = e.dataTransfer?.files;
        if (!files || files.length === 0) return;
        e.preventDefault();
        e.stopPropagation();
        handlePickFiles(files);
      }}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked || remoteCursorMode || hiddenCursor ? "none" : viewOnly ? "default" : remoteCursorCSS || remoteCursorShape }}
      className="relative h-screen w-screen bg-dark-background overflow-hidden select-none touch-none flex flex-col justify-between"
    >
      <TransferTray queue={queue}/>
      {connState === "connected" && <FirstStreamHint />}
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
        viewOnly={viewOnly}
        fixedViewOnly={requiresViewOnly}
        onToggleViewOnly={requiresViewOnly ? undefined : toggleViewOnly}
        connState={connState}
        hudCollapsed={hudCollapsed}
        onHudCollapsedChange={setHudCollapsed}
        displays={displays}
        activeDisplayId={activeDisplayId}
        onExtendDisplay={viewOnly ? undefined : requestExtension}
        hiddenDisplayIds={hiddenDisplays}
        onStopViewing={stopViewing}
        onResumeViewing={resumeDisplay}
        onReturnDisplay={options.parentHwnd || options.dockToken ? returnDisplay : undefined}
        displayDockData={options.dockToken && options.display != null ? JSON.stringify({token: options.dockToken, id: options.display}) : undefined}
        onDisplayDrop={onDisplayDrop}
        displayBusy={displayBusy}
        onRemoveDisplay={viewOnly ? undefined : removeDisplay}
        onDisplayMode={viewOnly ? undefined : changeDisplayMode}
        onSelectDisplay={selectDisplay}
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
        onSmartMouseChange={next => {
          setSmartMouse(next);
          onDevicePrefsChange?.({ smartMouseMode: next });
        }}
        remoteCursorMode={remoteCursorMode}
        hiddenCursor={hiddenCursor}
        onCursorModeChange={requiresViewOnly ? undefined : changeCursorMode}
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
      {connState === "connected" && !viewOnly && (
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
    </StreamOverlayContext.Provider>
  );
}
