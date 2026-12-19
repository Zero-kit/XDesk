import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useEffect, useRef, useState } from "react";
import { Monitor, RefreshCw } from "lucide-react";
import { Device, SignalingSocket } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { dispatchControlMessage } from "../lib/streamControl";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { getTargetBitrateKbps } from "../lib/streamPresets";
import { RemoteDisplay, StreamHudBar } from "../components/stream/StreamHudBar";
import { RemoteFileBrowser } from "../components/stream/RemoteFileBrowser";
import { StreamMetricsOverlay } from "../components/stream/StreamMetricsOverlay";
import { Button, ConfirmDialog } from "../components/ui";
import { ConnState, useStreamConnection } from "../hooks/useStreamConnection";
import { AbrState, StreamStats, useStreamStatsAndAbr } from "../hooks/useStreamStatsAndAbr";
import { useStreamInput } from "../hooks/useStreamInput";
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
  const [chroma444, setChroma444] = useState(prefs.chroma === "444");
  const chroma444Ref = useRef(prefs.chroma === "444");
  const [privacyBlackout, setPrivacyBlackout] = useState(false);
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
  const resetReportedState = () => {
    setRates({});
    setStats({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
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
        chroma_444: chroma444Ref.current,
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
    handleUploadToDir,
    handleFSListPacket,
    handleFSFilePacket,
  } = useRemoteFileBrowser({ sendCtrl, sendDroppedFile, showToast });

  const handleTogglePrivacyBlackout = () => {
    const next = !privacyBlackout;
    setPrivacyBlackout(next);
    sendCtrl(JSON.stringify({ type: "privacy.toggle", enabled: next }));
    showToast(next ? "已开启远端隐私黑屏与键鼠锁定" : "已关闭远端隐私黑屏");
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

  const handleMatchResolution = () => {
    const dpr = window.devicePixelRatio || 1;
    const width = Math.round(window.screen.width * dpr);
    const height = Math.round(window.screen.height * dpr);
    sendCtrl(JSON.stringify({ type: "display.match_resolution", width, height }));
    showToast(`正在匹配远端分辨率至 ${width}×${height}…`);
  };

  const handleRestoreResolution = () => {
    sendCtrl(JSON.stringify({ type: "display.restore_resolution" }));
  };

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
      onFSList: handleFSListPacket,
      onFSFilePacket: handleFSFilePacket,
    });

  const { startConnection } = useStreamConnection({
    deviceId: device.id,
    iceServers,
    transportPrefRef,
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
    setStats,
    resetReportedState,
    presented,
    sendCtrl,
    sendStreamPrefs,
    handleControlMessage,
  });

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
                <Button variant="primary" size="md" onClick={startConnection}>
                  <RefreshCw className="w-3.5 h-3.5" />
                  重试连接
                </Button>
              )}
              <Button variant="secondary" size="md" onClick={onDisconnect}>
                返回设备列表
              </Button>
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
        onMatchResolution={handleMatchResolution}
        onRestoreResolution={handleRestoreResolution}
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
