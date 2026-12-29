import { useStreamCodec } from "../hooks/useStreamCodec";
import { FirstStreamHint } from "../components/stream/FirstStreamHint";
import { formatOsName, isMobileOs } from "../lib/deviceOs";
import { flushSync } from "react-dom";
import { useStreamAudio } from "../hooks/useStreamAudio";
import { tr, powerLabel } from "../i18n/index.ts";
import { TransferTray } from "../components/TransferTray";
import { displayLabel, streamOptions } from "../lib/displayWindows";
import { useStreamDisplays } from "../hooks/useStreamDisplays";
import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useCallback, useEffect, useRef, useState } from "react";
import { useIsomorphicLayoutEffect } from "../hooks/useIsomorphicLayoutEffect";
import { Device, SignalingSocket } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { useCursorOverlay } from "../hooks/useCursorOverlay";
import { CursorImages, type CursorSprite } from "../lib/cursorImages";
import { dispatchControlMessage, isViewOnlyControlMessage, type StreamRates } from "../lib/streamControl";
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
import { useStreamChroma } from "../hooks/useStreamChroma";
import { usePrivacyBlackout } from "../hooks/usePrivacyBlackout";
import { useStreamClipboard } from "../hooks/useStreamClipboard";

interface StreamPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os"> & Partial<Pick<Device, "resolution" | "refresh_rate">>;
  iceServers: RTCIceServer[];
  prefs: ControllerPreferences;
  onDevicePrefsChange?: (next: Partial<DeviceStreamPreferences>) => void;
  onTransportPrefChange?: (next: ControllerPreferences["transportMode"]) => void;
  onDisconnect: () => void;
  initialViewOnly?: boolean;
}

export function StreamPage({ mode, device, iceServers, prefs, onDevicePrefsChange, onTransportPrefChange, onDisconnect, initialViewOnly }: StreamPageProps) {
  const [options] = useState(streamOptions);
  const isMobileViewOnly = device.os ? isMobileOs(device.os) : options.mobileShare === true;
  const requiresViewOnly = isMobileViewOnly || !device.os;
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [canvasKey, setCanvasKey] = useState(0);
  const replaceCanvas = useCallback(() => {
    flushSync(() => setCanvasKey(key => key + 1));
    return canvasRef.current;
  }, []);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const { transportModeRef, inputRtRef, ctrlChRef, wsRelayRef, sendInputRt: sendInput, sendCtrl: sendControl, buffered } = useStreamChannels();
  const socketRef = useRef<SignalingSocket | null>(null);
  const retryRef = useRef(new StreamRetry());
  const preferredViewOnly = initialViewOnly ?? options.viewOnly ?? Boolean(options.extend);
  const [viewOnly, setViewOnly] = useState(() => requiresViewOnly || preferredViewOnly);
  const waitingForDeviceOS = useRef(!device.os);
  const viewOnlyRef = useRef(viewOnly);
  const sendInputRt = useCallback((payload: Uint8Array) => !viewOnlyRef.current && sendInput(payload), [sendInput]);
  const sendCtrl = useCallback((message: string | Uint8Array) => {
    if (viewOnlyRef.current && !isViewOnlyControlMessage(message)) return false;
    return sendControl(message);
  }, [sendControl]);
  const clipMode = viewOnly || options.secondary ? "off" : mode === "desktop" ? prefs.desktopClipboardMode : prefs.webClipboardMode;
  const hostClipboard = clipMode === "manual_only" ? "text_only" : clipMode === "auto_focus" ? "text_image" : clipMode;
  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connStage, setConnStage] = useState(tr("connectingToRemoteDesktop"));
  const [connError, setConnectionIssue] = useState({ message: "", noVideo: false });
  const setConnError = useCallback((message: string, noVideo = false) => {
    setConnectionIssue(previous => previous.message === message && previous.noVideo === noVideo
      ? previous : { message, noVideo });
  }, []);
  const hostOs = formatOsName(device.os);
  const noVideoHint = hostOs === "macOS" ? "noVideoMacHint" : hostOs === "Windows" ? "noVideoWindowsHint"
    : hostOs === "Linux" ? "noVideoLinuxHint" : hostOs === "Android" ? "noVideoAndroidHint" : undefined;
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudCollapsed, setHudCollapsed] = useState(false);
  const [showMetrics, setShowMetrics] = useState(false);
  const showMetricsRef = useRef(showMetrics);
  useIsomorphicLayoutEffect(() => { showMetricsRef.current = showMetrics; }, [showMetrics]);
  const [metricsExpanded, setMetricsExpanded] = useState(false);
  const {
    audioHint, setAudioHint, audioOn, setAudioOn, audioEnabled,
    autoplayMutedRef, unlockAutoplayAudio, handleToggleAudio,
  } = useStreamAudio(!options.secondary && prefs.defaultAudioOn, videoRef, transportModeRef, wsRelayRef);
  const [applied, setApplied] = useState<{
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    targetKbps?: number;
    encoderKbps?: number;
    bitrate: number;
  } | null>(null);
  const requestedQuality = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const requestedFps = useRef<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const transportPrefRef = useRef<ControllerPreferences["transportMode"]>(prefs.transportMode);
  useIsomorphicLayoutEffect(() => { transportPrefRef.current = prefs.transportMode; }, [prefs.transportMode]);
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

  const [touchBarOpen, setTouchBarOpen] = useState(() =>
    typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches,
  );
  const [pendingPowerAction, setPendingPowerAction] = useState<"restart" | "shutdown" | null>(null);
  const [pointerLocked, setPointerLocked] = useState(false);
  const [remoteCursorLocked, setRemoteCursorLocked] = useState(false);
  const remoteCursorLockedRef = useRef(false);
  const [remoteCursorShape, setRemoteCursorShape] = useState("default");
  const [remoteCursorCSS, setRemoteCursorCSS] = useState("");
  const [remoteSprite, setRemoteSprite] = useState<CursorSprite>();
  const [cursorImages] = useState(() => new CursorImages());
  useEffect(() => {
    if (connState !== "connected") {
      remoteCursorLockedRef.current = false;
      setRemoteCursorLocked(false);
      cursorImages.invalidate();
      setRemoteSprite(undefined);
      setRemoteCursorCSS("");
      setRemoteCursorShape("default");
    }
  }, [connState, cursorImages]);
  const [videoRotation, setVideoRotation] = useState<number>(0);
  const videoRotationRef = useRef<number>(0);
  const [needsLockGesture, setNeedsLockGesture] = useState(false);
  const smartMouseRef = useRef<SmartMouseMode>(prefs.smartMouseMode);
  const [dragOverFile, setDragOverFile] = useState(false);
  const [clipToast, setClipToast] = useState("");
  const clipToastTimerRef = useRef<number | null>(null);
  useEffect(() => () => {
    if (clipToastTimerRef.current === null) return;
    window.clearTimeout(clipToastTimerRef.current);
    clipToastTimerRef.current = null;
  }, []);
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
  const display = displays.find(d => d.id === activeDisplayId);
  const source = display ? `${display.width}x${display.height}` : device.resolution;
  const hz = display?.refresh_rate ?? device.refresh_rate;
  const chroma = useStreamChroma({
    initial: !isMobileViewOnly && prefs.chroma === "444",
    connected: connState === "connected" && !isMobileViewOnly,
    onConfirmed: active => onDevicePrefsChange?.({ chroma: active ? "444" : "420" }),
    showToast,
  });
  const chroma444Ref = chroma.requested;
  const codec = useStreamCodec({
    device, prefs, fixedProfile: isMobileViewOnly, source, hz, requestedQuality,
    chroma444Ref, transportModeRef,
    onRelayProfileChanged: () => sendStreamPrefs(),
    onCodecFallback: () => refreshCodec(),
  });
  const [hostPipeline, setHostPipeline] = useState("");
  const latestRates = useRef<StreamRates>({});
  const [rates, setRates] = useState(latestRates.current);
  const reportRates = (next: StreamRates) => {
    if (next.av1Overloaded) codec.avoidSlowAV1("encode");
    // The HUD only needs a render when the remote audio status changes.
    const audioChanged = !!latestRates.current.audioFailed !== !!next.audioFailed;
    latestRates.current = next;
    if (showMetricsRef.current || audioChanged) setRates(next);
  };
  const queue = useTransfers({ sendCtrl, buffered });
  const activeAudio = useRef(false);
  const [receivingAudio, setReceivingAudio] = useState(false);
  const reportAudio = (active: boolean) => {
    if (activeAudio.current === active) return;
    activeAudio.current = active;
    setReceivingAudio(active);
  };
  const [stats, setStats] = useState<StreamStats>({
    rttMs: null,
    fps: null,
    videoKbps: null,
    codec: "",
    routeType: "",
    remoteIP: "",
  });
  const [fpsHistory, setFpsHistory] = useState<number[]>([]);
  const directInputPC = useRef<RTCPeerConnection | null>(null);
  const reportStats = (sample: StreamStats) => {
    directInputPC.current = sample.direct ? pcRef.current : null;
    codec.observe(sample, wsRelayRef.current, pcRef.current, applied?.targetKbps);
    // Audio activity and transfer throttling must work with the monitor closed.
    reportAudio((sample.audioKbps ?? 0) > 0);
    const loss = sample.packetLoss ?? 0;
    const rtt = sample.rttMs ?? 0;
    queue.setRate(loss >= 3 || rtt >= 200 ? 0.125 : loss >= 1 || rtt >= 100 ? 0.5 : 0, true);
    if (!showMetricsRef.current) return;
    setStats(sample);
    // Record only fresh samples. A gap starts a new trend rather than repeating the last FPS.
    const fps = sample.fps;
    setFpsHistory(prev => fps == null ? [] : [...prev.slice(-29), Math.round(fps)]);
  };
  useEffect(() => {
    if (showMetrics) setRates(latestRates.current);
    // Wait for a fresh sample after opening the panel or changing routes.
    setFpsHistory([]);
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "" });
  }, [showMetrics, transportMode]);
  const [canSendCAD, setCanSendCAD] = useState(false);
  const privacy = usePrivacyBlackout({ sendCtrl, showToast });
  const resetReportedState = () => {
    directInputPC.current = null;
    overlay.confirm(false);
    chroma.reset();
    queue.reset();
    queue.setRate(0, true);
    reportAudio(false);
    setPendingPowerAction(null);
    setDragOverFile(false);
    reportRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setFpsHistory([]);
    privacy.reset();
    clipImgAsmRef.current = null;
    pendingClip.current = "";
    setCanReceive(false);
    setCanSendCAD(false);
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

  // Build one media profile for relay setup and subsequent control packets.
  // Clipboard settings stay on the reliable channel after authentication.
  const mediaPreferences = (quality = requestedQuality.current, fpsCap = requestedFps.current) => {
    const ws = transportModeRef.current === "ws-relay";
    const isRelay = ws || transportPrefRef.current === "turn";
    return {
      type: "stream.prefs",
      quality,
      fps_cap: fpsCap,
      bitrate_kbps: getTargetBitrateKbps(quality, isRelay, prefs.videoLimitKbps),
      video_limit_kbps: prefs.videoLimitKbps,
      audio_enabled: audioEnabled.current,
      abr_enabled: prefs.abrEnabled,
      remote_cursor: remoteCursorModeRef.current,
      cursor_overlay: remoteCursorModeRef.current && !viewOnlyRef.current,
      chroma_444: chroma444Ref.current,
      // RTC's payload is fixed by offer/answer.
      ...(ws && codec.relayFields(quality)),
    };
  };

  const sendStreamPrefs = (quality = requestedQuality.current, fpsCap = requestedFps.current) => {
    if (isMobileViewOnly) {
      return sendCtrl(JSON.stringify({ type: "audio.prefs", audio_enabled: audioEnabled.current }));
    }
    return sendCtrl(JSON.stringify({
      ...mediaPreferences(quality, fpsCap),
      clipboard_mode: viewOnlyRef.current ? "off" : hostClipboard,
    }));
  };

  const changeCursorMode = (mode: "local" | "remote" | "hidden") => {
    const remote = mode === "remote";
    remoteCursorModeRef.current = remote;
    setRemoteCursorMode(remote);
    setHiddenCursor(mode === "hidden");
    overlay.confirm(false);
    sendCtrl(JSON.stringify({ type: "stream.prefs", remote_cursor: remote, cursor_overlay: remote && !viewOnlyRef.current }));
  };

  const handleQualityChange = (q: ControllerPreferences["quality"]) => {
    if (requestedQuality.current !== q) codec.resetConstraint();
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
    codec.setFrameRate(f);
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
    receiveClipboard, syncClipboardNow, typeClipboardNow,
  } = useStreamClipboard(clipMode, sendCtrl, showToast);

  useEffect(() => {
    if (connState !== "connected" || isMobileViewOnly) return;
    // Subscription changes must also reach the host when entering view-only.
    sendControl(JSON.stringify({ type: "clipboard.prefs", clipboard_mode: hostClipboard }));
  }, [connState, hostClipboard, isMobileViewOnly, sendControl]);

  const handleOpenTool = (tool: QuickTool) => {
    if (viewOnlyRef.current || connState !== "connected") return;
    void openToolWindow(mode, device, tool, { notify: showToast });
  };
  useEffect(() => {
    if (connState === "connected") return;
    queue.reset();
    setPendingPowerAction(null);
    setDragOverFile(false);
  }, [connState, queue]);

  const { micOn, micPending, toggleMic, stopMic, onMicAck } = useMicPassthrough({ connState, sendCtrl, buffered, showToast, enabled: !viewOnly });



  const executePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (viewOnlyRef.current || connState !== "connected") return;
    if (!sendCtrl(JSON.stringify({ type: "system.power", action }))) return showToast(tr("controlChannelDisconnected"));
    showToast(tr("remoteCommandSent", powerLabel(action)));
  };

  const handlePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (viewOnlyRef.current || connState !== "connected") return;
    if (action === "restart" || action === "shutdown") {
      setPendingPowerAction(action);
      return;
    }
    executePowerAction(action);
  };

  const {
    applyPointerLock,
    pointer,
    cancelAbsoluteMove,
    getNormalizedVideoPoint,
    getStageRect,
    getFrame,
    handleMouseMove,
    handleMouseButton,
    handleWheel,
    inputIsIdle,
    releaseLocalInputs,
    onGamepadRumble,
    onPasteAck,
    pasteText,
    cancelPendingPaste,
  } = useStreamInput({
    viewOnly,
    fastPointer: () => (applied?.fps ?? 0) >= 90 && (!hz || hz >= 90) &&
      (!requestedFps.current || requestedFps.current >= 90) && !!pcRef.current && directInputPC.current === pcRef.current,
    inputBuffered: () => transportModeRef.current === "ws-relay" ? buffered() : inputRtRef.current?.bufferedAmount ?? 0,
    activeDisplayId,
    mode,
    deviceOs: device.os,
    connState,
    prefs,
    clipMode,
    autoClip,
    smartMouse,
    smartMouseRef,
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
    showToast,
    setHudCollapsed,
    setShowMetrics,
  });

  const changeViewOnly = (next: boolean) => {
    if (next === viewOnlyRef.current) return;
    if (next) {
      handleTouchCancel();
      releaseLocalInputs();
      // Cancel before blocking sends so the host can discard partial uploads.
      for (const task of queue.tasks) if (!queue.finished(task)) queue.cancel(task);
      pendingClip.current = "";
      clipImgAsmRef.current = null;
      setCanReceive(false);
      void applyPointerLock(false);
      setTouchBarOpen(false);
      setPendingPowerAction(null);
      setDragOverFile(false);
    }
    viewOnlyRef.current = next;
    setViewOnly(next);
    if (remoteCursorModeRef.current && !isMobileViewOnly) {
      overlay.confirm(false);
      sendCtrl(JSON.stringify({ type: "stream.prefs", remote_cursor: true, cursor_overlay: !next }));
    }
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
      if (event.target instanceof HTMLElement && (event.target.isContentEditable || event.target.closest("input, textarea, select, [data-stream-local-input]"))) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      toggleViewOnlyRef.current();
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  }, [requiresViewOnly]);

  const handleControlMessage = (rawText: string) =>
    dispatchControlMessage(rawText, {
      onGamepadRumble,
      onMicAck,
      onPasteAck,
      clipMode,
      viewOnlyRef,
      autoClip,
      watchRef: watch,
      pendingClipRef: pendingClip,
      clipImgAsmRef,
      cursorImages,
      videoRotationRef,
      smartMouseRef,
      remoteCursorLockedRef,
      reportRates,
      setApplied,
      setHostPipeline,
      setConnError,
      setConnState,
      onDisplayEvent,
      setRemoteCursorShape,
      setRemoteCursorCSS: (css, sprite) => {
        setRemoteCursorCSS(css);
        setRemoteSprite(sprite);
      },
      onCursorOverlay: active => overlay.confirm(active && remoteCursorModeRef.current),
      onCursorPosition: (visible, x, y) => {
        if (remoteCursorModeRef.current) overlay.position(visible, x, y);
      },
      setVideoRotation,
      setCanReceive,
      setRemoteCursorLocked,
      receiveClipboard,
      showToast,
      applyPointerLock,
      onPrivacyState: privacy.onState,
      setCanSendCAD,
      onRemoteCursorUnavailable: () => {
        if (!remoteCursorModeRef.current) return;
        remoteCursorModeRef.current = false;
        setRemoteCursorMode(false);
        showToast(tr("remoteCursorFallback"), 3500);
      },
      onChromaState: chroma.onState,
      onAV1Fallback: codec.onHostAV1Failure,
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
    getStageRect,
    getFrame,
    pointer,
    cancelAbsoluteMove,
    remoteCursorLocked,
    getNormalizedVideoPoint,
    sendCtrl,
    sendInputRt,
    onThreeFingerTap: () => setTouchBarOpen((v) => !v),
  });
  const overlay = useCursorOverlay(getStageRect, getFrame, viewport.scale,
    connState === "connected" && remoteCursorMode && !viewOnly);

  const relayCanUpgrade = useRef<() => boolean>(() => false);
  relayCanUpgrade.current = () => !document.hidden && connState === "connected" && !privacy.pending && !chroma.pending && !micOn && !micPending &&
    !options.extend && !options.secondary && !displayOperationPending() &&
    displays.some(d => d.id === activeDisplayId && d.is_main) && inputIsIdle() && touchInputIsIdle() &&
    !queue.tasks.some(t => !queue.finished(t));

  const { startConnection, refreshCodec, checkDirectDelay } = useStreamConnection({
    deviceId: device.id,
    fixedProfile: isMobileViewOnly,
    relayCanUpgrade,
    iceServers,
    transportPrefRef,
    codecPrefRef: codec.codecPrefRef,
    chroma444Ref,
    userCeilingQualityRef,
    requestedQualityRef: requestedQuality,
    abrStateRef,
    audioEnabledRef: audioEnabled,
    audioOn,
    replaceCanvas,
    onChromaFailure: () => !isMobileViewOnly && chroma.downgrade() && sendStreamPrefs(),
    pendingCodecProbe: codec.pendingCodecProbe,
    relayPreferences: () => ({ ...mediaPreferences(), hidden: document.hidden }),
    codecs: codec.codecs,
    autoAV1: codec.autoAV1,
    onRelayCodecFailure: codec.onRelayCodecFailure,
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
    onRelayAudioGestureWait: waiting => {
      if (waiting) {
        autoplayMutedRef.current = true;
        setAudioHint("clickToEnableAudio");
      } else if (autoplayMutedRef.current) {
        autoplayMutedRef.current = false;
        setAudioHint("");
      }
    },
    setStats: reportStats,
    stopMic,
    cancelPendingPaste,
    resetReportedState,
    presented,
    sendCtrl,
    sendStreamPrefs,
    handleControlMessage,
  });

  useStreamStatsAndAbr({
    connState,
    abrEnabled: prefs.abrEnabled,
    fixedProfile: isMobileViewOnly,
    wsRelayRef,
    checkDirectDelay,
    pcRef,
    mediaBytesRef: mediaBytes,
    watchRef: watch,
    presented,
    onSample: reportStats,
    showMetricsRef,
    userCeilingQualityRef,
    abrStateRef,
    requestedQualityRef: requestedQuality,
    requestedFpsRef: requestedFps,
    sendCtrl,
    sendStreamPrefs,
    showToast,
  });


  const captureScreenshot = async () => {
    const rotation = videoRotationRef.current;
    if (transportModeRef.current !== "ws-relay") {
      const video = videoRef.current;
      await captureStageScreenshot(video, video?.videoWidth ?? 0, video?.videoHeight ?? 0, rotation, device.name, showToast);
      return;
    }
    const relay = wsRelayRef.current;
    let frame: VideoFrame | null = null;
    try {
      frame = await relay?.captureFrame() ?? null;
      if (wsRelayRef.current !== relay) return;
      await captureStageScreenshot(frame, frame?.displayWidth ?? 0, frame?.displayHeight ?? 0, rotation, device.name, showToast);
    } catch {
      showToast(tr("screenshotFailed"), 2000);
    } finally {
      frame?.close();
    }
  };

  const sendShortcut = (combo: string) => {
    if (viewOnlyRef.current || connState !== "connected" || (combo === "Ctrl+Alt+Del" && !canSendCAD)) return;
    if (!sendCtrl(JSON.stringify({ type: "shortcut", combo }))) showToast(tr("controlChannelDisconnected"));
  };

  const handleRefreshStream = () => {
    if (!sendCtrl(JSON.stringify({ type: "keyframe.req" }))) return showToast(tr("controlChannelDisconnected"));
    if (!isMobileViewOnly) sendCtrl(JSON.stringify({ type: "capture.restart" }));
    showToast(tr("videoRefreshRequested"));
  };

  const handlePickFiles = (files: FileList) => {
    if (viewOnlyRef.current || connState !== "connected" || files.length === 0) return;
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
      onPointerDown={event => {
        // The touch handler owns taps. Suppress browser-synthesized mouse
        // clicks without interfering with buttons inside the HUD.
        if (event.pointerType === "touch" && event.target === event.currentTarget) event.preventDefault();
      }}
      onMouseMove={handleMouseMove}
      onMouseDown={(e) => {
        unlockAutoplayAudio();
        if (e.button === 3 || e.button === 4) e.preventDefault();
        handleMouseButton(e, true);
      }}
      onMouseUpCapture={(e) => {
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
        if (e.dataTransfer?.types?.includes("Files")) {
          e.preventDefault();
          if (viewOnly || connState !== "connected") {
            e.dataTransfer.dropEffect = "none";
            return;
          }
          setDragOverFile(true);
        }
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setDragOverFile(false);
      }}
      onDrop={(e) => {
        setDragOverFile(false);
        const files = e.dataTransfer?.files;
        if (!files || files.length === 0) return;
        e.preventDefault();
        e.stopPropagation();
        handlePickFiles(files);
      }}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked || remoteCursorMode || hiddenCursor ? "none" : viewOnly ? "default" : remoteCursorCSS || remoteCursorShape }}
      className="stream-stage relative h-dvh w-screen bg-stream-background overflow-hidden select-none touch-none flex flex-col"
    >
      <StreamStageOverlay
        deviceName={device.name}
        connState={connState}
        connStage={connStage}
        connError={connError.message}
        recoveryHint={connError.noVideo && noVideoHint ? tr(noVideoHint) : undefined}
        dragOverFile={dragOverFile}
        transportMode={transportMode}
        videoRotation={videoRotation}
        audioOn={audioOn}
        viewport={viewport}
        stageCursor={remoteCursorMode ? {
          element: overlay.element, reposition: overlay.reposition, dragging: false,
          visible: overlay.active && !viewOnly && !remoteCursorLocked && !pointerLocked,
          sprite: remoteSprite, remote: true,
        } : hiddenCursor ? undefined : localCursor}
        videoRef={videoRef}
        canvasRef={canvasRef}
        canvasKey={canvasKey}
        onVideoLoadedData={() => {
          if (pcRef.current && videoRef.current?.videoWidth) presented();
        }}
        onRetry={startConnection}
        onDisconnect={onDisconnect}
      />

      {/* Stream controls */}
      <StreamHudBar
        session={{
          mode,
          deviceName: device.name,
          deviceOs: device.os,
          viewOnly,
          fixedViewOnly: requiresViewOnly,
          canSendCAD,
          onToggleViewOnly: requiresViewOnly ? undefined : toggleViewOnly,
          connState,
          hudCollapsed,
          onHudCollapsedChange: setHudCollapsed,
          onSendShortcut: sendShortcut,
          onToggleFullscreen: () => void toggleFullscreen(),
          onCaptureScreenshot: captureScreenshot,
          onSendFiles: handlePickFiles,
          onRefreshStream: handleRefreshStream,
          showMetrics,
          onToggleMetrics: () => setShowMetrics((v) => !v),
          onDisconnect,
          onOpenTool: handleOpenTool,
          toast: clipToast,
        }}
        display={{
          displays,
          activeDisplayId,
          onExtendDisplay: viewOnly ? undefined : requestExtension,
          hiddenDisplayIds: hiddenDisplays,
          onStopViewing: stopViewing,
          onResumeViewing: resumeDisplay,
          onReturnDisplay: options.parentHwnd || options.dockToken ? returnDisplay : undefined,
          displayDockData: options.dockToken && options.display != null ? JSON.stringify({token: options.dockToken, id: options.display}) : undefined,
          onDisplayDrop,
          displayBusy,
          onRemoveDisplay: viewOnly ? undefined : removeDisplay,
          onDisplayMode: viewOnly ? undefined : changeDisplayMode,
          onSelectDisplay: selectDisplay,
          onOpenDisplayWindow: handleOpenDisplayWindow,
        }}
        audio={{
          audioOn,
          audioFailed: rates.audioFailed,
          receivingAudio,
          audioHint: audioHint && tr(audioHint),
          onToggleAudio: handleToggleAudio,
          micOn,
          micPending,
          onToggleMic: () => void toggleMic(),
        }}
        clipboard={{
          clipMode,
          canReceiveClip: canReceive,
          onSyncClipboard: () => void syncClipboardNow(),
          onTypeClipboard: () => void typeClipboardNow(),
          onReceiveClipboard: () => void receiveClipboard(pendingClip.current),
        }}
        input={{
          touchBarOpen,
          onToggleTouchBar: () => setTouchBarOpen((v) => !v),
          smartMouse,
          onSmartMouseChange: next => {
          setSmartMouse(next);
          onDevicePrefsChange?.({ smartMouseMode: next });
        },
          remoteCursorMode,
          hiddenCursor,
          onCursorModeChange: requiresViewOnly ? undefined : changeCursorMode,
          needsLockGesture,
          pointerLocked,
        }}
        quality={{
          transportModePref: prefs.transportMode,
          onTransportPrefChange: handleTransportPrefChange,
          chroma444: chroma.applied,
          chromaPending: chroma.pending,
          onToggleChroma444: () => chroma.toggle(refreshCodec),
          applied,
          onQualityChange: handleQualityChange,
          onFpsCapChange: handleFpsCapChange,
        }}
        privacy={{
          privacyBlackout: privacy.enabled,
          privacyPending: privacy.pending,
          privacyIncomplete: !privacy.complete,
          onTogglePrivacyBlackout: privacy.toggle,
          onPowerAction: handlePowerAction,
        }}
      />

      {/* Keep local controls in flow over the video. Gaps still accept remote input. */}
      <div className="stream-widgets pointer-events-none">
        {showMetrics && connState === "connected" && (
          <StreamMetricsOverlay
            expanded={metricsExpanded}
            onToggleExpanded={() => setMetricsExpanded((v) => !v)}
            transportMode={transportMode}
            stats={stats}
            codecNote={chroma.applied ? tr("codec444Help") : codec.fallbackNote(transportMode === "ws-relay", stats.codec)}
            fpsHistory={fpsHistory}
            fpsCap={applied?.fps ?? (isMobileViewOnly ? 0 : prefs.fpsCap)}
            fixedProfile={isMobileViewOnly}
            viewOnly={viewOnly}
            mediaBytes={mediaBytes.current}
            targetKbps={applied?.targetKbps}
            encoderKbps={applied?.encoderKbps}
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
        )}
        {connState === "connected" && !viewOnly && <TransferTray queue={queue}/>}
      </div>
      {connState === "connected" && <FirstStreamHint fixedViewOnly={requiresViewOnly} />}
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
          onPasteText={pasteText}
          sendCtrl={sendCtrl}
          onClose={() => setTouchBarOpen(false)}
        />
      )}
      <ConfirmDialog
        open={!viewOnly && connState === "connected" && pendingPowerAction !== null}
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
