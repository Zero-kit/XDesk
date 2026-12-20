import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useEffect, useRef, useState } from "react";
import { Device, SignalingSocket } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { dispatchControlMessage } from "../lib/streamControl";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { RemoteDisplay, StreamHudBar } from "../components/stream/StreamHudBar";
import { RemoteFileBrowser } from "../components/stream/RemoteFileBrowser";
import { StreamMetricsOverlay } from "../components/stream/StreamMetricsOverlay";
import { StreamStageOverlay } from "../components/stream/StreamStageOverlay";
import { TouchControlBar } from "../components/stream/TouchControlBar";
import { ConfirmDialog } from "../components/ui";
import { ConnState, useStreamConnection } from "../hooks/useStreamConnection";
import { AbrState, StreamStats, useStreamStatsAndAbr } from "../hooks/useStreamStatsAndAbr";
import { useStreamInput } from "../hooks/useStreamInput";
import { useTouchInput } from "../hooks/useTouchInput";
import { useMicPassthrough } from "../hooks/useMicPassthrough";
import { useRemoteFileBrowser } from "../hooks/useRemoteFileBrowser";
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

export function StreamPage({ mode, device, iceServers, prefs, onPrefsChange, onDisconnect }: StreamPageProps) {
  const isMobileViewOnly = /android|ios|iphone|ipad/i.test(device.os || "");
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const pcRef = useRef<RTCPeerConnection | null>(null);
  const inputRtRef = useRef<RTCDataChannel | null>(null);
  const ctrlChRef = useRef<RTCDataChannel | null>(null);
  const socketRef = useRef<SignalingSocket | null>(null);
  const wsRelayRef = useRef<WSRelayPlayer | null>(null);
  const retryRef = useRef(new StreamRetry());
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
  const showMetricsRef = useRef(false);
  showMetricsRef.current = showMetrics;
  const [metricsExpanded, setMetricsExpanded] = useState(false);
  const [audioHint, setAudioHint] = useState("");
  const [audioOn, setAudioOn] = useState(prefs.defaultAudioOn);
  const autoplayMutedRef = useRef(false);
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
  const lastSyncedClipRef = useRef("");
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(prefs.smartMouseMode);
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
  const statsFpsRef = useRef<number | null>(null);
  statsFpsRef.current = stats.fps;
  const relayRttRef = useRef<number | null>(null);
  const handleRelayStats = (nextStats: StreamStats) => {
    relayRttRef.current = nextStats.rttMs;
    if (showMetricsRef.current) {
      setStats(nextStats);
    }
  };
  useEffect(() => {
    if (connState !== "connected" || !showMetrics) return;
    const timer = window.setInterval(() => {
      const cur = statsFpsRef.current;
      if (cur === null) return;
      const v = Math.max(0, Math.round(cur));
      setFpsHistory((prev) => {
        const next = [...prev, v];
        return next.length > 30 ? next.slice(next.length - 30) : next;
      });
    }, 1000);
    return () => window.clearInterval(timer);
  }, [connState, showMetrics]);
  const resetReportedState = () => {
    setRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
    setFpsHistory([]);
    setPrivacyBlackout(false);
    setApplied(null);
    setHostPipeline("");
    setActiveDisplayId(null);
    setDisplays([]);
  };

  const initialDisplayAppliedRef = useRef(false);
  useEffect(() => {
    if (initialDisplayAppliedRef.current || connState !== "connected" || displays.length === 0) return;
    const raw = new URLSearchParams(window.location.search).get("display");
    const wanted = raw ? Number(raw) : NaN;
    if (Number.isFinite(wanted) && wanted > 0 && displays.some((d) => d.id === wanted)) {
      initialDisplayAppliedRef.current = true;
      if (activeDisplayId !== wanted) {
        sendCtrl(JSON.stringify({ type: "display.select", display_id: wanted }));
      }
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

  const sendInputRt = (payload: Uint8Array): boolean => {
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current) return false;
      wsRelayRef.current.sendInputBinary(payload);
      return true;
    }
    const ch = inputRtRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(payload as Uint8Array<ArrayBuffer>);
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
        abr_enabled: prefs.abrEnabled,
        remote_cursor: remoteCursorModeRef.current,
        chroma_444: chroma444Ref.current,
        ws_hevc: wsHevcSupportedRef.current && prefs.codec !== "h264",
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

  const handleToggleChroma444 = () => {
    const next = !chroma444Ref.current;
    chroma444Ref.current = next;
    setChroma444(next);
    sendCtrl(JSON.stringify({ type: "stream.prefs", chroma_444: next }));
    onPrefsChange?.({ ...prefs, chroma: next ? "444" : "420" });
    showToast(next ? "已请求 4:4:4 清晰文字模式（不支持时自动回退 4:2:0）" : "已切回 4:2:0 标准色彩模式");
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

  const sendDroppedFile = (file: File, targetDir?: string) =>
    sendDroppedFilePayload(file, sendCtrl, showToast, targetDir);

  const {
    fsOpen,
    setFsOpen,
    fsPath,
    fsParent,
    fsEntries,
    fsError,
    fsLoading,
    requestFSList,
    handleOpenFileBrowser,
    handleDownloadRemoteFile,
    handleCreateFolder,
    handleRenameEntry,
    handleDeleteEntry,
    handleUploadToDir,
    handleFSListPacket,
    handleFSOpPacket,
    handleFSFilePacket,
  } = useRemoteFileBrowser({ sendCtrl, sendDroppedFile, showToast });

  const { micOn, toggleMic } = useMicPassthrough({ connState, sendCtrl, showToast });

  const handleTogglePrivacyBlackout = () => {
    const next = !privacyBlackout;
    setPrivacyBlackout(next);
    sendCtrl(JSON.stringify({ type: "privacy.toggle", enabled: next }));
    showToast(next ? "已开启远端隐私黑屏（物理屏幕已黑，远程操控正常）" : "已关闭远端隐私黑屏");
  };

  const executePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    const labels = { lock: "锁屏", sleep: "睡眠", restart: "重启", shutdown: "关机" };
    sendCtrl(JSON.stringify({ type: "system.power", action }));
    showToast(`已发送远端${labels[action]}指令`);
  };

  const handlePowerAction = (action: "lock" | "sleep" | "restart" | "shutdown") => {
    if (action === "restart" || action === "shutdown") {
      setPendingPowerAction(action);
      return;
    }
    executePowerAction(action);
  };

  const handleOpenDisplayWindow = (displayId: number) => {
    const url = new URL(window.location.href);
    url.searchParams.set("device", device.id);
    url.searchParams.set("display", String(displayId));
    window.open(url.toString(), "_blank", "noopener,noreferrer");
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
      onFSList: handleFSListPacket,
      onFSFilePacket: handleFSFilePacket,
      onFSOpResult: handleFSOpPacket,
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
      showToast("浏览器拦截了自动发声，点击画面即可恢复声音", 3500);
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
    stats,
    setStats,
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

  const unlockAutoplayAudio = () => {
    if (!autoplayMutedRef.current) return;
    autoplayMutedRef.current = false;
    setAudioHint("");
    if (transportModeRef.current === "ws-relay") {
      if (!wsRelayRef.current?.unlockAudio()) return;
    } else if (videoRef.current) {
      const video = videoRef.current;
      video.muted = false;
      void video.play().catch(() => {
        if (video !== videoRef.current || transportModeRef.current !== "p2p") return;
        video.muted = true;
        setAudioOn(false);
        void video.play().catch(() => {});
      });
    }
    setAudioOn(true);
  };

  const handleToggleAudio = () => {
    autoplayMutedRef.current = false;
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

  const typeClipboardNow = async () => {
    try {
      const text = await navigator.clipboard.readText();
      showToast(
        !text
          ? "本地剪贴板没有文本"
          : sendCtrl(JSON.stringify({ type: "input.type", text }))
            ? "已开始模拟键入剪贴板内容"
            : "控制通道未连接",
      );
    } catch {
      showToast("无法读取剪贴板，请检查权限或使用 HTTPS");
    }
  };

  const sendShortcut = (combo: string) => {
    sendCtrl(JSON.stringify({ type: "shortcut", combo }));
  };

  const handleRefreshStream = () => {
    sendCtrl(JSON.stringify({ type: "keyframe.req" }));
    sendCtrl(JSON.stringify({ type: "capture.restart" }));
    showToast("已请求刷新画面");
  };

  const handlePickFiles = (files: FileList) => {
    if (connState !== "connected" || files.length === 0) return;
    void (async () => {
      for (let i = 0; i < files.length; i++) {
        await sendDroppedFile(files[i]);
      }
    })();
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
        void sendDroppedFile(files[0]);
      }}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked || remoteCursorMode ? "none" : remoteCursorCSS || remoteCursorShape }}
      className="relative h-screen w-screen bg-dark-background overflow-hidden select-none touch-none flex flex-col justify-between"
    >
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
        audioHint={audioHint}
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
        onToggleRemoteCursor={handleToggleRemoteCursor}
        chroma444={chroma444}
        onToggleChroma444={handleToggleChroma444}
        privacyBlackout={privacyBlackout}
        onTogglePrivacyBlackout={handleTogglePrivacyBlackout}
        onOpenFileBrowser={handleOpenFileBrowser}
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
            showToast(next === "trackpad" ? "已切换至触控板模式（更适合精准控制）" : "已切换至直触模式（指哪点哪）");
          }}
          zoomScale={viewport.scale}
          onResetZoom={resetViewport}
          onTypeClipboard={() => void typeClipboardNow()}
          sendCtrl={sendCtrl}
          onClose={() => setTouchBarOpen(false)}
        />
      )}
      <RemoteFileBrowser
        open={fsOpen}
        currentPath={fsPath}
        parentPath={fsParent}
        entries={fsEntries}
        error={fsError}
        loading={fsLoading}
        onClose={() => setFsOpen(false)}
        onNavigate={requestFSList}
        onDownload={handleDownloadRemoteFile}
        onUploadToDir={handleUploadToDir}
        onCreateFolder={handleCreateFolder}
        onRename={handleRenameEntry}
        onDelete={handleDeleteEntry}
      />
      <ConfirmDialog
        open={pendingPowerAction !== null}
        title={pendingPowerAction === "shutdown" ? "确认远端关机？" : "确认远端重启？"}
        description={`将立即对远端设备「${device.name}」执行${pendingPowerAction === "shutdown" ? "关机" : "重启"}操作，未保存的工作可能会丢失。`}
        confirmLabel={pendingPowerAction === "shutdown" ? "立即关机" : "立即重启"}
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
