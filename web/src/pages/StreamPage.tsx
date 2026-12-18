import { VideoWatch } from "../lib/videoWatch";
import { StreamRetry } from "../lib/streamRetry";
import { useEffect, useRef, useState } from "react";
import {
  Activity,
  Camera,
  ChevronDown,
  ChevronUp,
  ClipboardCheck,
  EyeOff,
  Keyboard,
  Maximize2,
  Monitor,
  PhoneOff,
  RefreshCw,
  Volume2,
  VolumeX,
} from "lucide-react";
import { Device, SignalingEnvelope, SignalingSocket } from "../lib/api";
import { domCodeToWindowsVK } from "../lib/keycodes";
import { ClientMode, invokeTauri } from "../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../lib/prefs";
import { SegmentedControl } from "../components/ui";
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

interface RemoteDisplay {
  id: number;
  name: string;
  width: number;
  height: number;
  refresh_rate: number;
  is_main: boolean;
  is_virtual: boolean;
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
  const [connError, setConnError] = useState("");
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudExpanded, setHudExpanded] = useState(false);
  const [hudCollapsed, setHudCollapsed] = useState(true);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [shortcutsPos, setShortcutsPos] = useState<{ top: number; left: number } | null>(null);
  const shortcutsBtnRef = useRef<HTMLButtonElement | null>(null);
  const shortcutsMenuRef = useRef<HTMLDivElement | null>(null);
  const [displaysOpen, setDisplaysOpen] = useState(false);
  const [displaysPos, setDisplaysPos] = useState<{ top: number; left: number } | null>(null);
  const displaysBtnRef = useRef<HTMLButtonElement | null>(null);
  const displaysMenuRef = useRef<HTMLDivElement | null>(null);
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
  const abrStateRef = useRef<{
    badStreak: number;
    goodStreak: number;
    lastSwitchAt: number;
    activeQuality: ControllerPreferences["quality"];
  }>({ badStreak: 0, goodStreak: 0, lastSwitchAt: 0, activeQuality: prefs.quality });
  const latestStatsRef = useRef<{ rttMs: number | null; packetLoss?: number | null }>({
    rttMs: null,
    packetLoss: null,
  });
  const lastSyncedClipRef = useRef("");
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(prefs.smartMouseMode);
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
  const relAccumRef = useRef<{ dx: number; dy: number; timer: number }>({
    dx: 0,
    dy: 0,
    timer: 0,
  });
  const relFracRef = useRef<{ dx: number; dy: number }>({ dx: 0, dy: 0 });
  const absMoveRef = useRef<{ x: number; y: number; raf: number }>({
    x: 0.5,
    y: 0.5,
    raf: 0,
  });
  const pressedKeysRef = useRef<Set<number>>(new Set());
  const pressedButtonsRef = useRef<Set<number>>(new Set());
  const [rates, setRates] = useState<{ capture?: number; send?: number; audioFailed?: boolean }>({});
  const [stats, setStats] = useState<{
    rttMs: number | null;
    fps: number | null;
    videoKbps: number | null;
    audioKbps?: number | null;
    packetLoss?: number | null;
    codec: string;
    routeType?: "lan" | "p2p" | "turn" | "ws" | "";
    remoteIP?: string;
  }>({ rttMs: null, fps: null, videoKbps: null, codec: "", routeType: "", remoteIP: "" });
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

  useEffect(() => {
    if (!shortcutsOpen && !displaysOpen) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (
        shortcutsOpen &&
        !shortcutsBtnRef.current?.contains(target) &&
        !shortcutsMenuRef.current?.contains(target)
      ) {
        setShortcutsOpen(false);
      }
      if (
        displaysOpen &&
        !displaysBtnRef.current?.contains(target) &&
        !displaysMenuRef.current?.contains(target)
      ) {
        setDisplaysOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setShortcutsOpen(false);
        setDisplaysOpen(false);
      }
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [shortcutsOpen, displaysOpen]);

  const applyPointerLock = async (shouldLock: boolean) => {
    const stage = stageRef.current;
    if (!shouldLock) {
      setNeedsLockGesture(false);
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
      if (mode === "desktop") {
        void invokeTauri("set_native_cursor_lock", {
          locked: false,
          alignX: null,
          alignY: null,
        });
      }
      return;
    }
    if (!stage || document.pointerLockElement === stage) {
      setNeedsLockGesture(false);
      return;
    }
    try {
      await stage.requestPointerLock({
        unadjustedMovement: prefs.unadjustedMovement,
      } as PointerLockOptions);
      setNeedsLockGesture(false);
      if (mode === "web" && prefs.keyboardLock) {
        const nav = navigator as Navigator & { keyboard?: { lock: (keys?: string[]) => Promise<void> } };
        await nav.keyboard?.lock(["Tab", "Escape"]).catch(() => {});
      }
    } catch {
      try {
        await stage.requestPointerLock();
        setNeedsLockGesture(false);
      } catch {
        setNeedsLockGesture(true);
      }
    }
  };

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
    const bitrateMap: Record<ControllerPreferences["quality"], number> = isRelay
      ? { original: 12000, balanced: 6000, eco: 2500 }
      : { original: 35000, balanced: 15000, eco: 5000 };
    return sendCtrl(
      JSON.stringify({
        type: "stream.prefs",
        quality,
        fps_cap: fpsCap,
        bitrate_kbps: bitrateMap[quality],
        audio_enabled: audioEnabled.current,
        codec: prefs.codec,
      }),
    );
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
      setClipToast("已接收远端文本");
    } catch {
      setClipToast("无法写入剪贴板，请检查权限或使用 HTTPS");
    }
    setTimeout(() => setClipToast(""), 2500);
  };

  const sendClipboardImageFile = async (file: Blob) => {
    try {
      let pngBlob = file;
      if (file.type !== "image/png") {
        const bmp = await createImageBitmap(file);
        const c = document.createElement("canvas");
        c.width = bmp.width;
        c.height = bmp.height;
        const ctx = c.getContext("2d");
        if (!ctx) return;
        ctx.drawImage(bmp, 0, 0);
        const converted = await new Promise<Blob | null>((res) => c.toBlob(res, "image/png"));
        if (!converted) return;
        pngBlob = converted;
      }
      if (pngBlob.size === 0 || pngBlob.size > 4 * 1024 * 1024) return;
      const buf = new Uint8Array(await pngBlob.arrayBuffer());
      const chunkSize = 48 * 1024;
      const chunks = Math.ceil(buf.length / chunkSize);
      const id = `img_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
      let hash = "";
      if (crypto?.subtle) {
        const digest = await crypto.subtle.digest("SHA-256", buf);
        hash = Array.from(new Uint8Array(digest)).map((b) => b.toString(16).padStart(2, "0")).join("");
      }
      if (!sendCtrl(JSON.stringify({ type: "clipboard.image.start", id, hash, size: buf.length, chunks }))) {
        return;
      }
      for (let i = 0; i < chunks; i++) {
        const slice = buf.subarray(i * chunkSize, Math.min((i + 1) * chunkSize, buf.length));
        let bin = "";
        for (let j = 0; j < slice.length; j++) bin += String.fromCharCode(slice[j]);
        sendCtrl(JSON.stringify({ type: "clipboard.image.chunk", id, index: i, data: btoa(bin) }));
      }
      setClipToast("已发送本地图片");
      setTimeout(() => setClipToast(""), 2500);
    } catch {
      setClipToast("无法发送图片");
      setTimeout(() => setClipToast(""), 2500);
    }
  };

  const handleControlMessage = async (rawText: string) => {
    try {
      const pkt = JSON.parse(rawText) as {
        type: string;
        status?: string;
        quality?: string;
        fps_cap?: number;
        audio_failed?: boolean;
        capture_fps?: number;
        send_fps?: number;
        bitrate_kbps?: number;
        pipeline?: string;
        error?: string;
        text?: string;
        hash?: string;
        id?: string;
        size?: number;
        chunks?: number;
        index?: number;
        data?: string;
        locked?: boolean;
        shape?: string;
        png?: string;
        hot_x?: number;
        hot_y?: number;
        x?: number;
        y?: number;
        displays?: RemoteDisplay[];
        active_id?: number;
        degrees?: number;
      };
      if (pkt.type === "stream.metrics") {
        setRates({ capture: pkt.capture_fps, send: pkt.send_fps, audioFailed: pkt.audio_failed });
      } else if (pkt.type === "stream.state") {
        setRates({});
        const quality = pkt.quality === "eco" || pkt.quality === "balanced" || pkt.quality === "original"
          ? pkt.quality : null;
        setApplied(pkt.fps_cap && pkt.fps_cap > 0 && pkt.bitrate_kbps && pkt.bitrate_kbps > 0
          ? { quality, fps: pkt.fps_cap, bitrate: pkt.bitrate_kbps } : null);
        setHostPipeline(pkt.pipeline || "");
        watch.current.demandOnly = !!pkt.pipeline?.includes("ddagrab");
        watch.current.failed = !!pkt.error;
      } else if (pkt.type === "host.status" && pkt.status === "error" && pkt.error) {
        setApplied(null);
        setHostPipeline("");
        watch.current.failed = true;
        setConnError(`被控端采集异常：${pkt.error}`);
        setConnState("error");
      } else if (pkt.type === "host.status" && pkt.status === "ok" && pkt.error) {
        const short = pkt.error.split(" | ")[0].replace(/(?:@|\s+(?:上限 )?)\d+\s*fps$/i, "").trim();
        setHostPipeline(short);
      } else if (pkt.type === "displays.list" && Array.isArray(pkt.displays)) {
        setDisplays(pkt.displays);
        if (typeof pkt.active_id === "number") {
          setActiveDisplayId(pkt.active_id);
        }
      } else if (pkt.type === "cursor.shape" && typeof pkt.shape === "string") {
        setRemoteCursorShape(pkt.shape);
        if (pkt.shape !== "default") {
          setRemoteCursorCSS("");
        }
      } else if (pkt.type === "cursor.image" && typeof pkt.png === "string") {
        if (!pkt.png) {
          setRemoteCursorCSS("");
          return;
        }
        const cacheKey = pkt.hash || "";
        if (cacheKey && cursorCacheRef.current.has(cacheKey)) {
          setRemoteCursorCSS(cursorCacheRef.current.get(cacheKey) || "");
          return;
        }
        const rawHx = Math.max(0, pkt.hot_x || 0);
        const rawHy = Math.max(0, pkt.hot_y || 0);
        const img = new Image();
        img.onload = () => {
          const maxDim = Math.max(img.naturalWidth || 0, img.naturalHeight || 0);
          const scale = maxDim > 28 ? 28 / maxDim : 1;
          let cssUrl = `url(data:image/png;base64,${pkt.png}) ${Math.round(rawHx * scale)} ${Math.round(rawHy * scale)}, default`;
          if (scale < 1) {
            const c = document.createElement("canvas");
            c.width = Math.max(1, Math.round(img.naturalWidth * scale));
            c.height = Math.max(1, Math.round(img.naturalHeight * scale));
            const ctx = c.getContext("2d");
            if (ctx) {
              ctx.imageSmoothingEnabled = true;
              ctx.imageSmoothingQuality = "high";
              ctx.drawImage(img, 0, 0, c.width, c.height);
              const scaledPng = c.toDataURL("image/png");
              cssUrl = `url(${scaledPng}) ${Math.round(rawHx * scale)} ${Math.round(rawHy * scale)}, default`;
            }
          }
          if (cacheKey) {
            if (cursorCacheRef.current.size > 64) cursorCacheRef.current.clear();
            cursorCacheRef.current.set(cacheKey, cssUrl);
          }
          setRemoteCursorCSS(cssUrl);
        };
        img.src = `data:image/png;base64,${pkt.png}`;
      } else if (pkt.type === "video.rotation") {
        const rawDeg = Number(pkt.degrees) || 0;
        const norm = ((rawDeg % 360) + 360) % 360;
        const deg = norm === 90 || norm === 180 || norm === 270 ? norm : 0;
        setVideoRotation(deg);
        videoRotationRef.current = deg;
      } else if (pkt.type === "clipboard.text" && pkt.text) {
        if (clipMode === "off") return;
        pendingClip.current = pkt.text;
        setCanReceive(true);
        if (autoClip && document.hasFocus()) await receiveClipboard(pkt.text);
      } else if (pkt.type === "clipboard.image.start" && pkt.id && pkt.size && pkt.chunks) {
        if (clipMode !== "text_image" && clipMode !== "auto_focus") return;
        if (pkt.size > 0 && pkt.size <= 4 * 1024 * 1024 && pkt.chunks > 0 && pkt.chunks <= 256) {
          clipImgAsmRef.current = {
            id: pkt.id,
            hash: pkt.hash || "",
            expected: pkt.chunks,
            received: 0,
            chunks: new Array<Uint8Array | null>(pkt.chunks).fill(null),
          };
        }
      } else if (pkt.type === "clipboard.image.chunk" && pkt.id && typeof pkt.index === "number" && pkt.data) {
        const asm = clipImgAsmRef.current;
        if (!asm || asm.id !== pkt.id || pkt.index < 0 || pkt.index >= asm.expected) return;
        try {
          const bin = atob(pkt.data);
          const bytes = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
          if (!asm.chunks[pkt.index]) asm.received++;
          asm.chunks[pkt.index] = bytes;
          if (asm.received >= asm.expected) {
            const total = asm.chunks.reduce((acc, c) => acc + (c ? c.length : 0), 0);
            const merged = new Uint8Array(total);
            let off = 0;
            for (const c of asm.chunks) {
              if (c) {
                merged.set(c, off);
                off += c.length;
              }
            }
            clipImgAsmRef.current = null;
            if (total > 0 && total <= 4 * 1024 * 1024 && document.hasFocus() && navigator.clipboard?.write && typeof ClipboardItem !== "undefined") {
              const blob = new Blob([merged], { type: "image/png" });
              await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
              setClipToast("已接收远端图片");
              setTimeout(() => setClipToast(""), 2500);
            }
          }
        } catch {
          clipImgAsmRef.current = null;
          setClipToast("无法写入远端图片，请检查权限或使用 HTTPS");
          setTimeout(() => setClipToast(""), 2500);
        }
      } else if (pkt.type === "cursor.state" && typeof pkt.locked === "boolean") {
        setRemoteCursorLocked(pkt.locked);
        remoteCursorLockedRef.current = pkt.locked;
        if (smartMouseRef.current === "auto") {
          if (mode === "desktop") {
            void invokeTauri("set_native_cursor_lock", {
              locked: pkt.locked,
              alignX: typeof pkt.x === "number" ? pkt.x : null,
              alignY: typeof pkt.y === "number" ? pkt.y : null,
            });
          }
          void applyPointerLock(pkt.locked);
        }
      }
    } catch {
      // ignore
    }
  };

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

  const startWSRelayFallback = (sock: SignalingSocket) => {
    if (socketRef.current !== sock || transportModeRef.current === "ws-relay") return;
    clearP2PFallbackTimer();
    pcRef.current?.close();
    pcRef.current = null;
    inputRtRef.current = null;
    ctrlChRef.current = null;

    transportModeRef.current = "ws-relay";
    resetReportedState();
    setTransportMode("ws-relay");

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
            startWSRelayFallback(sock);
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
              startWSRelayFallback(sock);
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
      if (relAccumRef.current.timer) {
        window.clearTimeout(relAccumRef.current.timer);
        relAccumRef.current.timer = 0;
      }
      if (absMoveRef.current.raf) {
        window.cancelAnimationFrame(absMoveRef.current.raf);
        absMoveRef.current.raf = 0;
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

  // Poll WebRTC stats every second
  useEffect(() => {
    let lastPC: RTCPeerConnection | null = null;
    let lastBytes: number | undefined;
    let lastFrames: number | undefined;
    let audioPrev: { bytes: number; ts: number } | undefined;
    let packetsPrev: { lost: number; received: number } | undefined;
    let lastTs = performance.now();
    const formatCodec = (mime?: string): string => {
      if (!mime) return "";
      const lower = mime.toLowerCase();
      if (lower.includes("h264")) return "H.264";
      if (lower.includes("h265") || lower.includes("hevc")) return "H.265";
      if (lower.includes("av1")) return "AV1";
      if (lower.includes("vp9")) return "VP9";
      if (lower.includes("vp8")) return "VP8";
      return mime.replace(/^video\//i, "").toUpperCase();
    };
    const timer = window.setInterval(async () => {
      const pc = pcRef.current;
      if (!pc || pc.connectionState !== "connected") return;
      const report = await pc.getStats().catch(() => null);
      if (!report) return;
      if (pc !== pcRef.current) return;
      if (lastPC !== pc) {
        audioPrev = undefined;
        packetsPrev = undefined;
        lastFrames = undefined;
        lastBytes = undefined;
        lastPC = pc;
      }
      const codecById = new Map<string, string>();
      const localCands = new Map<string, { type?: string }>();
      const remoteCands = new Map<string, { type?: string; address?: string; ip?: string }>();
      report.forEach((stat) => {
        if (stat.type === "codec" && stat.id && typeof stat.mimeType === "string") {
          const label = formatCodec(stat.mimeType);
          if (label) codecById.set(stat.id, label);
        } else if (stat.type === "local-candidate" && stat.id) {
          localCands.set(stat.id, { type: stat.candidateType });
        } else if (stat.type === "remote-candidate" && stat.id) {
          remoteCands.set(stat.id, {
            type: stat.candidateType,
            address: stat.address,
            ip: stat.ip,
          });
        }
      });
      report.forEach((stat) => {
        if (stat.type === "inbound-rtp" && stat.kind === "audio" && typeof stat.bytesReceived === "number") {
          const ts = performance.now();
          const bytes = stat.bytesReceived;
          const audioKbps = audioPrev && ts > audioPrev.ts && bytes >= audioPrev.bytes
            ? (bytes - audioPrev.bytes) * 8 / (ts - audioPrev.ts) : null;
          mediaBytes.current += Math.max(0, bytes - (audioPrev?.bytes ?? 0));
          audioPrev = { bytes, ts };
          setStats((prev) => ({ ...prev, audioKbps }));
        } else if (stat.type === "inbound-rtp" && stat.kind === "video") {
          let packetLoss: number | null = null;
          if (typeof stat.packetsLost === "number" && typeof stat.packetsReceived === "number") {
            const lost = stat.packetsLost, received = stat.packetsReceived;
            if (packetsPrev && received >= packetsPrev.received) {
              const missing = Math.max(0, lost - packetsPrev.lost);
              const total = received - packetsPrev.received + missing;
              if (total > 0) packetLoss = missing * 100 / total;
            }
            packetsPrev = { lost, received };
          }
          const now = performance.now();
          const dt = Math.max(0.1, (now - lastTs) / 1000);
          const bytes = stat.bytesReceived as number | undefined;
          const videoKbps = bytes !== undefined && lastBytes !== undefined && bytes >= lastBytes
            ? ((bytes - lastBytes) * 8) / dt / 1000 : null;
          const frames = stat.framesDecoded as number | undefined;
          const fps = frames !== undefined && lastFrames !== undefined && frames >= lastFrames
            ? Math.round((frames - lastFrames) / dt)
            : (stat.framesPerSecond ?? null);
          if (bytes !== undefined && bytes > (lastBytes ?? 0)) {
            mediaBytes.current += bytes - (lastBytes ?? 0);
            watch.current.packet(performance.now());
          }
          if (frames !== undefined && frames > (lastFrames ?? 0)) presented();
          lastFrames = frames;
          lastBytes = bytes;
          lastTs = now;
          const codecLabel =
            typeof stat.codecId === "string" ? codecById.get(stat.codecId) || "" : "";
          setStats((prev) => ({
            ...prev,
            fps,
            videoKbps,
            packetLoss,
            codec: codecLabel || prev.codec,
          }));
        } else if (stat.type === "candidate-pair" && stat.nominated) {
          const lc = typeof stat.localCandidateId === "string" ? localCands.get(stat.localCandidateId) : undefined;
          const rc = typeof stat.remoteCandidateId === "string" ? remoteCands.get(stat.remoteCandidateId) : undefined;
          let routeType: "lan" | "p2p" | "turn" | "" = "";
          if (lc?.type === "relay" || rc?.type === "relay") {
            routeType = "turn";
          } else if (lc?.type === "host" && rc?.type === "host") {
            routeType = "lan";
          } else if (rc?.type || lc?.type) {
            routeType = "p2p";
          }
          const remoteIP = rc?.address || rc?.ip || "";
          setStats((prev) => ({
            ...prev,
            rttMs:
              typeof stat.currentRoundTripTime === "number"
                ? Math.round(stat.currentRoundTripTime * 1000)
                : prev.rttMs,
            routeType: routeType || prev.routeType,
            remoteIP: remoteIP || prev.remoteIP,
          }));
        }
      });
    }, 1000);
    return () => clearInterval(timer);
  }, []);

  // Keep latest network stats accessible to the ABR loop without resetting its timer
  useEffect(() => {
    latestStatsRef.current = { rttMs: stats.rttMs, packetLoss: stats.packetLoss };
  }, [stats.rttMs, stats.packetLoss]);

  // Adaptive Bitrate (ABR): step down under sustained packet loss or high RTT, recover up to user ceiling
  useEffect(() => {
    if (connState !== "connected") return;
    if (!prefs.abrEnabled) {
      const ceiling = userCeilingQualityRef.current;
      if (abrStateRef.current.activeQuality !== ceiling || requestedQuality.current !== ceiling) {
        abrStateRef.current = {
          badStreak: 0,
          goodStreak: 0,
          lastSwitchAt: Date.now(),
          activeQuality: ceiling,
        };
        requestedQuality.current = ceiling;
        sendStreamPrefs(ceiling, requestedFps.current);
      }
      return;
    }
    const order: ControllerPreferences["quality"][] = ["eco", "balanced", "original"];
    const labels: Record<ControllerPreferences["quality"], string> = {
      eco: "省流",
      balanced: "均衡",
      original: "原画",
    };
    const timer = window.setInterval(() => {
      const { rttMs, packetLoss } = latestStatsRef.current;
      if (rttMs == null && packetLoss == null) return;
      const isBad = (packetLoss != null && packetLoss >= 2.5) || (rttMs != null && rttMs >= 140);
      const isGood = (packetLoss == null || packetLoss <= 0.5) && (rttMs != null && rttMs <= 70);
      const abr = abrStateRef.current;
      if (isBad) {
        abr.badStreak += 1;
        abr.goodStreak = 0;
      } else if (isGood) {
        abr.goodStreak += 1;
        abr.badStreak = 0;
      } else {
        abr.badStreak = 0;
        abr.goodStreak = 0;
      }

      const now = Date.now();
      const curIdx = order.indexOf(abr.activeQuality);
      const ceilingIdx = order.indexOf(userCeilingQualityRef.current);

      if (abr.badStreak >= 2 && curIdx > 0 && now - abr.lastSwitchAt >= 12000) {
        const nextQ = order[curIdx - 1];
        abr.activeQuality = nextQ;
        abr.badStreak = 0;
        abr.goodStreak = 0;
        abr.lastSwitchAt = now;
        requestedQuality.current = nextQ;
        sendStreamPrefs(nextQ, requestedFps.current);
        showToast(`网络波动，画质已自动调整为${labels[nextQ]}`, 3000);
      } else if (abr.goodStreak >= 12 && curIdx < ceilingIdx && now - abr.lastSwitchAt >= 25000) {
        const nextQ = order[curIdx + 1];
        abr.activeQuality = nextQ;
        abr.badStreak = 0;
        abr.goodStreak = 0;
        abr.lastSwitchAt = now;
        requestedQuality.current = nextQ;
        sendStreamPrefs(nextQ, requestedFps.current);
        showToast(`网络恢复，画质已恢复为${labels[nextQ]}`, 3000);
      }
    }, 1000);
    return () => clearInterval(timer);
  }, [connState, prefs.abrEnabled]);

  // Sync Smart Mouse mode changes immediately across Desktop & Web
  useEffect(() => {
    smartMouseRef.current = smartMouse;
    if (smartMouse === "absolute") {
      void applyPointerLock(false);
    } else if (smartMouse === "relative") {
      void applyPointerLock(true);
    } else {
      void applyPointerLock(remoteCursorLockedRef.current);
    }
  }, [smartMouse]);

  // Track browser Pointer Lock status & forward keyboard/paste events
  useEffect(() => {
    const onLockChange = () => {
      const locked = document.pointerLockElement === stageRef.current;
      setPointerLocked(locked);
      if (locked) {
        setNeedsLockGesture(false);
      }
    };
    const localIsMac = /mac/i.test(navigator.userAgent);
    const remoteIsMac = /mac|darwin/i.test(device.os || "");
    const swapCmdCtrl =
      prefs.cmdCtrlSwap === "on"
        ? true
        : prefs.cmdCtrlSwap === "off"
          ? false
          : localIsMac !== remoteIsMac;
    let pastePending = false;
    const deferredReleases: string[] = [];
    let pasted = false;
    const sendKey = (code: string, down: boolean) => {
      let mappedCode = code;
      if (swapCmdCtrl) {
        if (code === "MetaLeft") mappedCode = "ControlLeft";
        else if (code === "MetaRight") mappedCode = "ControlRight";
        else if (code === "ControlLeft") mappedCode = "MetaLeft";
        else if (code === "ControlRight") mappedCode = "MetaRight";
      }
      const vk = domCodeToWindowsVK(mappedCode);
      if (vk > 0) {
        if (down) {
          pressedKeysRef.current.add(vk);
        } else {
          pressedKeysRef.current.delete(vk);
        }
        sendCtrl(JSON.stringify({ type: "key", vk, down }));
      }
    };
    const releaseAllInputs = () => {
      for (const vk of pressedKeysRef.current) {
        sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
      }
      pressedKeysRef.current.clear();
      for (const btn of pressedButtonsRef.current) {
        sendCtrl(JSON.stringify({ type: "mb", btn, dn: false }));
      }
      pressedButtonsRef.current.clear();
      if (absMoveRef.current.raf) {
        window.cancelAnimationFrame(absMoveRef.current.raf);
        absMoveRef.current.raf = 0;
      }
      if (relAccumRef.current.timer) {
        window.clearTimeout(relAccumRef.current.timer);
        relAccumRef.current.timer = 0;
      }
      relAccumRef.current.dx = 0;
      relAccumRef.current.dy = 0;
      relFracRef.current.dx = 0;
      relFracRef.current.dy = 0;
      sendCtrl(JSON.stringify({ type: "input.reset" }));
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyH") {
        e.preventDefault();
        setHudCollapsed((v) => !v);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyO") {
        e.preventDefault();
        setShowMetrics((v) => !v);
        return;
      }
      if (connState !== "connected" || e.isComposing || e.keyCode === 229) return;
      if (pointerLocked) {
        e.preventDefault();
      }
      if (!e.repeat) {
        if (autoClip && (e.ctrlKey || e.metaKey) && e.code === "KeyV") {
          if (pastePending) return;
          pastePending = true;
          pasted = false;
          void (async () => {
            try {
              const text = await navigator.clipboard?.readText();
              if (text && !pasted) {
                lastSyncedClipRef.current = text;
                sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
              }
            } catch {
              // The browser paste event can supply text without read permission.
            } finally {
              pastePending = false;
              sendKey("KeyV", true);
              for (const code of deferredReleases.splice(0)) sendKey(code, false);
            }
          })();
          return;
        }
        sendKey(e.code, true);
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (connState !== "connected" || e.isComposing || e.keyCode === 229) return;
      if (pastePending && /^(KeyV|ControlLeft|ControlRight|MetaLeft|MetaRight)$/.test(e.code)) {
        deferredReleases.push(e.code);
        return;
      }
      sendKey(e.code, false);
    };
    const onPaste = (e: ClipboardEvent) => {
      if (connState !== "connected" || !autoClip) return;
      const items = e.clipboardData?.items;
      if (items && (clipMode === "text_image" || clipMode === "auto_focus")) {
        for (let i = 0; i < items.length; i++) {
          const item = items[i];
          if (item.type.startsWith("image/")) {
            const file = item.getAsFile();
            if (file && file.size > 0 && file.size <= 4 * 1024 * 1024) {
              void sendClipboardImageFile(file);
              pasted = true;
              return;
            }
          }
        }
      }
      const text = e.clipboardData?.getData("text/plain");
      if (text) {
        lastSyncedClipRef.current = text;
        pasted = sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
      }
    };
    const onWindowFocus = () => {
      if (connState !== "connected" || !autoClip) return;
      if (pendingClip.current) {
        void receiveClipboard(pendingClip.current);
        return;
      }
      void (async () => {
        try {
          const text = await navigator.clipboard?.readText();
          if (text && text !== lastSyncedClipRef.current) {
            lastSyncedClipRef.current = text;
            sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
          }
        } catch {
          // Browser may require a user gesture; Ctrl/Cmd+V will still sync automatically.
        }
      })();
    };
    const onVisibilityChange = () => {
      if (document.hidden) {
        releaseAllInputs();
      }
      watch.current.resume(performance.now());
      sendCtrl(JSON.stringify({ type: "stream.visibility", hidden: document.hidden }));
      if (document.visibilityState === "visible" && connState === "connected") {
        sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
    };

    const onLockError = () => {
      setPointerLocked(false);
      setNeedsLockGesture(true);
    };
    document.addEventListener("pointerlockchange", onLockChange);
    document.addEventListener("pointerlockerror", onLockError);
    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("focus", onWindowFocus);
    window.addEventListener("blur", releaseAllInputs);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("paste", onPaste);
    return () => {
      document.removeEventListener("pointerlockchange", onLockChange);
      document.removeEventListener("pointerlockerror", onLockError);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("focus", onWindowFocus);
      window.removeEventListener("blur", releaseAllInputs);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("paste", onPaste);
    };
  }, [connState, pointerLocked, autoClip, prefs.cmdCtrlSwap]);

  const requestLockIfNeeded = async () => {
    const shouldLock =
      smartMouse === "relative" || (smartMouse === "auto" && remoteCursorLockedRef.current);
    if (!shouldLock) return;
    await applyPointerLock(true);
  };

  const getNormalizedVideoPoint = (clientX: number, clientY: number) => {
    const isWS = transportModeRef.current === "ws-relay";
    const video = videoRef.current;
    const canvas = canvasRef.current;
    const el = isWS ? canvas : video;
    const rot = videoRotationRef.current;
    const swap = rot === 90 || rot === 270;
    const rect = (swap ? stageRef.current : el || stageRef.current)?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) {
      return { x: 0.5, y: 0.5 };
    }
    let vx = rect.left;
    let vy = rect.top;
    let vw = rect.width;
    let vh = rect.height;
    const rawW = isWS ? canvas?.width || 0 : video?.videoWidth || 0;
    const rawH = isWS ? canvas?.height || 0 : video?.videoHeight || 0;
    const mediaW = swap ? rawH : rawW;
    const mediaH = swap ? rawW : rawH;
    if (mediaW > 0 && mediaH > 0) {
      const containerRatio = rect.width / rect.height;
      const videoRatio = mediaW / mediaH;
      if (videoRatio > containerRatio) {
        vh = rect.width / videoRatio;
        vy = rect.top + (rect.height - vh) / 2;
      } else {
        vw = rect.height * videoRatio;
        vx = rect.left + (rect.width - vw) / 2;
      }
    }
    const nx = Math.min(1, Math.max(0, (clientX - vx) / Math.max(1, vw)));
    const ny = Math.min(1, Math.max(0, (clientY - vy) / Math.max(1, vh)));
    return { x: nx, y: ny };
  };

  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    const isLocked = document.pointerLockElement === stageRef.current || pointerLocked;
    const useRelative = isLocked && smartMouseRef.current !== "absolute";
    if (useRelative) {
      // Accumulate fractional movementX/Y from high-DPI/trackpad browsers and send integers.
      relFracRef.current.dx += e.movementX;
      relFracRef.current.dy += e.movementY;
      const intDx = Math.trunc(relFracRef.current.dx);
      const intDy = Math.trunc(relFracRef.current.dy);
      if (intDx === 0 && intDy === 0) return;
      relFracRef.current.dx -= intDx;
      relFracRef.current.dy -= intDy;

      const aggMs = prefs.pollingAggregationMs;
      if (aggMs <= 0) {
        sendInputRt(JSON.stringify({ t: "mr", dx: intDx, dy: intDy }));
        return;
      }
      // Send the first delta immediately for crisp response, then coalesce rapid follow-ups.
      if (!relAccumRef.current.timer) {
        sendInputRt(JSON.stringify({ t: "mr", dx: intDx, dy: intDy }));
        relAccumRef.current.timer = window.setTimeout(() => {
          const dx = relAccumRef.current.dx;
          const dy = relAccumRef.current.dy;
          relAccumRef.current.dx = 0;
          relAccumRef.current.dy = 0;
          relAccumRef.current.timer = 0;
          if (dx !== 0 || dy !== 0) {
            sendInputRt(JSON.stringify({ t: "mr", dx, dy }));
          }
        }, aggMs);
        return;
      }
      relAccumRef.current.dx += intDx;
      relAccumRef.current.dy += intDy;
    } else {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      absMoveRef.current.x = pt.x;
      absMoveRef.current.y = pt.y;
      if (!absMoveRef.current.raf) {
        absMoveRef.current.raf = window.requestAnimationFrame(() => {
          absMoveRef.current.raf = 0;
          sendInputRt(
            JSON.stringify({ t: "ma", x: absMoveRef.current.x, y: absMoveRef.current.y }),
          );
        });
      }
    }
  };

  const captureScreenshot = () => {
    const isWS = transportModeRef.current === "ws-relay";
    const src = isWS ? canvasRef.current : videoRef.current;
    const w = isWS ? canvasRef.current?.width || 0 : videoRef.current?.videoWidth || 0;
    const h = isWS ? canvasRef.current?.height || 0 : videoRef.current?.videoHeight || 0;
    if (!src || w <= 0 || h <= 0) {
      setClipToast("当前暂无画面可截图");
      setTimeout(() => setClipToast(""), 2000);
      return;
    }
    try {
      const rot = videoRotationRef.current;
      const swap = rot === 90 || rot === 270;
      const out = document.createElement("canvas");
      out.width = swap ? h : w;
      out.height = swap ? w : h;
      const ctx = out.getContext("2d");
      if (!ctx) return;
      ctx.translate(out.width / 2, out.height / 2);
      if (rot) ctx.rotate((rot * Math.PI) / 180);
      ctx.drawImage(src, -w / 2, -h / 2, w, h);
      const url = out.toDataURL("image/png");
      const a = document.createElement("a");
      const pad = (n: number) => String(n).padStart(2, "0");
      const now = new Date();
      const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
      const safeName = (device.name || "remote").replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, "_");
      a.href = url;
      a.download = `xdesk-${safeName}-${stamp}.png`;
      a.click();
      setClipToast("已保存截图");
    } catch {
      setClipToast("截图失败");
    }
    setTimeout(() => setClipToast(""), 2000);
  };

  const activeDisplay = displays.find((d) => d.id === activeDisplayId);
  const activeDisplayLabel = activeDisplay
    ? `${activeDisplay.name}${displays.length > 1 ? ` (${displays.indexOf(activeDisplay) + 1}/${displays.length})` : ""}`
    : "显示器 —";

  const syncClipboardNow = async () => {
    if (clipMode === "off") return;
    try {
      const text = await navigator.clipboard.readText();
      setClipToast(!text ? "本地剪贴板没有文本" :
        sendCtrl(JSON.stringify({ type: "clipboard.text", text })) ? "已发送本地文本" : "控制通道未连接");
    } catch {
      setClipToast("无法读取剪贴板，请检查权限或使用 HTTPS");
    }
    setTimeout(() => setClipToast(""), 2500);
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

  const handleMouseButton = (e: React.MouseEvent<HTMLDivElement>, down: boolean) => {
    const isLocked = document.pointerLockElement === stageRef.current || pointerLocked;
    if (down && !isLocked) {
      void requestLockIfNeeded();
    }
    if (down) {
      pressedButtonsRef.current.add(e.button);
    } else {
      pressedButtonsRef.current.delete(e.button);
    }
    const useRelative = isLocked && smartMouseRef.current !== "absolute";
    if (!useRelative) {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down, has_xy: true, x: pt.x, y: pt.y }));
      return;
    }
    sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down }));
  };

  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    if (e.deltaY === 0) return;
    const delta = e.deltaY < 0 ? 120 : -120;
    sendInputRt(JSON.stringify({ t: "mw", d: delta }));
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
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked ? "none" : remoteCursorCSS || remoteCursorShape }}
      className="relative h-screen w-screen bg-dark-background overflow-hidden select-none flex flex-col justify-between"
    >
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
                  ? "正在建立远程连接"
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
      <header className={`relative z-20 px-4 flex flex-col items-center gap-2 pointer-events-none ${hudCollapsed ? "pt-1.5" : "pt-3"}`}>
        {hudCollapsed ? (
          <div className="pointer-events-auto group pt-0 pb-2 px-6 -mt-1.5 flex flex-col items-center">
            <button
              type="button"
              title="展开控制栏 (Ctrl/Cmd+Shift+H)"
              onClick={(e) => {
                e.stopPropagation();
                setHudCollapsed(false);
              }}
              onMouseDown={(e) => e.stopPropagation()}
              onMouseUp={(e) => e.stopPropagation()}
              className="h-5 px-4 rounded-full bg-light-surface/60 dark:bg-dark-surface/60 group-hover:bg-light-surface/95 dark:group-hover:bg-dark-surface/95 backdrop-blur-md border border-light-border/70 dark:border-dark-border/70 text-light-muted-text dark:text-dark-muted-text group-hover:text-light-on-surface dark:group-hover:text-dark-on-surface flex items-center gap-1 transition-all duration-150 opacity-30 group-hover:opacity-100 shadow-sm"
            >
              <ChevronDown className="w-3.5 h-3.5" />
              <span className="text-[11px] font-medium">XDesk</span>
            </button>
          </div>
        ) : (
        <div
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className="pointer-events-auto cursor-default bg-light-surface dark:bg-dark-surface max-w-full max-h-[75vh] overflow-auto border border-light-border dark:border-dark-border rounded-lg px-4 py-2 shadow-md flex flex-col gap-2"
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
        >
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5 pr-2 border-r border-light-border dark:border-dark-border">
              <span className={`w-2 h-2 rounded-full shrink-0 ${connState === "connected" ? "bg-online" : connState === "error" ? "bg-error" : "bg-warning"}`} />
              <span className="max-w-[160px] truncate text-[13px] text-light-on-surface dark:text-dark-on-surface font-semibold" title={device.name}>{device.name}</span>
            </div>

            <button
              ref={displaysBtnRef}
              type="button"
              aria-expanded={displaysOpen}
              aria-haspopup="menu"
              onClick={() => {
                if (!displaysOpen) {
                  const rect = displaysBtnRef.current?.getBoundingClientRect();
                  if (rect) {
                    setDisplaysPos({ top: rect.bottom + 6, left: rect.left });
                  }
                }
                setDisplaysOpen((v) => !v);
              }}
              disabled={!activeDisplay || displays.length < 1}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                displaysOpen ? "bg-light-border/50 dark:bg-dark-border/50" : ""
              }`}
            >
              <Monitor className="w-3.5 h-3.5" />
              <span>{activeDisplayLabel}</span>
              {displays.length > 1 && (
                <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${displaysOpen ? "rotate-180" : ""}`} />
              )}
            </button>

            <button
              ref={shortcutsBtnRef}
              type="button"
              aria-expanded={shortcutsOpen}
              aria-haspopup="menu"
              onClick={() => {
                if (!shortcutsOpen) {
                  const rect = shortcutsBtnRef.current?.getBoundingClientRect();
                  if (rect) {
                    setShortcutsPos({ top: rect.bottom + 6, left: rect.left });
                  }
                }
                setShortcutsOpen((v) => !v);
              }}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                shortcutsOpen ? "bg-light-border/50 dark:bg-dark-border/50" : ""
              }`}
            >
              <Keyboard className="w-3.5 h-3.5" />
              <span>快捷键</span>
              <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${shortcutsOpen ? "rotate-180" : ""}`} />
            </button>

            <button
              type="button"
              onClick={syncClipboardNow}
              disabled={clipMode === "off"}
              title={clipMode === "off" ? "剪贴板同步已关闭" : "发送本地文本到远端"}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                clipMode === "off"
                  ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                  : "hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface"
              }`}
            >
              <ClipboardCheck className="w-3.5 h-3.5" />
              <span>剪贴板</span>
            </button>
            {canReceive && clipMode !== "off" && (
              <button type="button" onClick={() => void receiveClipboard(pendingClip.current)}
                className="rounded-sm px-2 py-1 text-[12px] bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online">
                粘贴远端文本
              </button>
            )}

            <button
              type="button"
              title={
                audioOn
                  ? rates.audioFailed
                    ? "远端音频不可用"
                    : stats.audioKbps
                      ? "点击静音远端声音"
                      : "已开启，等待远端音频"
                  : audioHint || "点击开启远端声音"
              }
              onClick={() => {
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
              }}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                audioOn && !rates.audioFailed
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "border-transparent hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              {audioOn ? <Volume2 className="w-3.5 h-3.5" /> : <VolumeX className="w-3.5 h-3.5" />}
              <span>声音</span>
            </button>

            <button
              type="button"
              onClick={toggleFullscreen}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <Maximize2 className="w-3.5 h-3.5" />
              <span>全屏</span>
            </button>

            <button
              type="button"
              title="保存当前远端画面截图"
              onClick={captureScreenshot}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <Camera className="w-3.5 h-3.5" />
              <span>截图</span>
            </button>

            <button
              type="button"
              title={showMetrics ? "隐藏左下角性能监控 (Ctrl/Cmd+Shift+O)" : "显示左下角性能监控 (Ctrl/Cmd+Shift+O)"}
              onClick={() => setShowMetrics((v) => !v)}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                showMetrics
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "border-transparent hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              <Activity className="w-3.5 h-3.5" />
              <span>性能</span>
            </button>

            <button
              type="button"
              title="隐藏顶部菜单栏 (Ctrl/Cmd+Shift+H)"
              onClick={() => setHudCollapsed(true)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface text-[12px] font-medium"
            >
              <EyeOff className="w-3.5 h-3.5" />
              <span>隐藏</span>
            </button>

            <button
              type="button"
              title={hudExpanded ? "收起画质与鼠标设置" : "展开画质与鼠标设置"}
              aria-label={hudExpanded ? "收起画质与鼠标设置" : "展开画质与鼠标设置"}
              aria-expanded={hudExpanded}
              onClick={() => setHudExpanded((v) => !v)}
              className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
            >
              {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
            </button>

            <button
              type="button"
              onClick={onDisconnect}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-sm bg-error-surface dark:bg-hud-danger-bg border border-error-border dark:border-hud-danger/30 text-error-text dark:text-hud-danger text-[12px] font-medium hover:opacity-90"
            >
              <PhoneOff className="w-3.5 h-3.5" />
              <span>断开</span>
            </button>
          </div>

          {hudExpanded && (
            <div className="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-light-border dark:border-dark-border text-[12px] text-light-muted-text dark:text-dark-muted-text">
              <div className="flex items-center gap-2">
                连接
                <SegmentedControl ariaLabel="连接模式" value={prefs.transportMode} onChange={handleTransportPrefChange}
                  options={[{ value: "auto", label: "自动" }, { value: "turn", label: "TURN" }, { value: "ws-relay", label: "WS 中转" }]} />
              </div>
              <div className="flex items-center gap-2">
                鼠标
                <SegmentedControl ariaLabel="智能鼠标" value={smartMouse} onChange={setSmartMouse}
                  options={[{ value: "auto", label: "自动" }, { value: "relative", label: "相对" }, { value: "absolute", label: "绝对" }]} />
              </div>
              <div className="flex items-center gap-2">
                {applied ? `目标 ${applied.bitrate / 1000} Mbps` : "画质"}
                <SegmentedControl ariaLabel="画质预设" value={applied?.quality ?? null} onChange={handleQualityChange}
                  options={[{ value: "eco", label: "省流" }, { value: "balanced", label: "均衡" }, { value: "original", label: "原画" }]} />
              </div>
              <div className="flex items-center gap-2">
                {applied ? `上限 ${applied.fps} FPS` : "待主机确认"}
                <SegmentedControl ariaLabel="帧率上限" value={applied?.fps === 60 || applied?.fps === 120 || applied?.fps === 144 ? applied.fps : null} onChange={handleFpsCapChange}
                  options={(mode === "desktop" ? [60, 120, 144] as const : [60, 120] as const).map(value => ({ value, label: String(value), mono: true }))} />
              </div>
            </div>
          )}
        </div>
        )}

        {shortcutsOpen && shortcutsPos && !hudCollapsed && (
          <div
            ref={shortcutsMenuRef}
            role="menu"
            style={{ top: shortcutsPos.top, left: shortcutsPos.left }}
            onClick={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            onMouseMove={(e) => e.stopPropagation()}
            onWheel={(e) => e.stopPropagation()}
            className="fixed z-30 min-w-[180px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default"
          >
            {([
              { combo: "Ctrl+Alt+Del", label: "Ctrl+Alt+Del", hint: "安全界面" },
              { combo: "Ctrl+Shift+Esc", label: "Ctrl+Shift+Esc", hint: "任务管理器" },
              { combo: "Win", label: "Win", hint: "开始菜单" },
              { combo: "Win+D", label: "Win+D", hint: "显示桌面" },
              { combo: "Alt+Tab", label: "Alt+Tab", hint: "切换窗口" },
              { combo: "PrintScreen", label: "PrintScreen", hint: "截屏" },
            ] as const).map((item) => (
              <button
                key={item.combo}
                type="button"
                role="menuitem"
                onClick={() => {
                  sendShortcut(item.combo);
                  setShortcutsOpen(false);
                }}
                className="w-full px-3 py-1.5 flex items-center justify-between gap-4 text-left text-[12px] text-light-on-surface dark:text-dark-on-surface hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors"
              >
                <span className="font-mono font-medium">{item.label}</span>
                <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
              </button>
            ))}
          </div>
        )}

        {displaysOpen && displaysPos && !hudCollapsed && displays.length > 0 && (
          <div
            ref={displaysMenuRef}
            role="menu"
            style={{ top: displaysPos.top, left: displaysPos.left }}
            onClick={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            onMouseMove={(e) => e.stopPropagation()}
            onWheel={(e) => e.stopPropagation()}
            className="fixed z-30 min-w-[210px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default"
          >
            {displays.map((d) => {
              const isActive = d.id === activeDisplayId;
              return (
                <button
                  key={d.id}
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    sendCtrl(JSON.stringify({ type: "display.select", display_id: d.id }));
                    setDisplaysOpen(false);
                  }}
                  className={`w-full px-3 py-1.5 flex items-center justify-between gap-3 text-left text-[12px] hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors ${
                    isActive
                      ? "text-light-on-surface dark:text-dark-on-surface font-semibold"
                      : "text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <div className="flex items-center gap-1.5 min-w-0">
                    <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${isActive ? "bg-online" : "bg-transparent"}`} />
                    <span className="truncate" title={d.name}>{d.name}</span>
                    {d.is_main && (
                      <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                        主屏
                      </span>
                    )}
                    {d.is_virtual && (
                      <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                        虚拟
                      </span>
                    )}
                  </div>
                  <span className="font-mono text-[11px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                    {d.width}×{d.height}
                    {d.refresh_rate > 0 ? `@${d.refresh_rate}` : ""}
                  </span>
                </button>
              );
            })}
          </div>
        )}

        {clipToast && (
          <div className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none">
            {clipToast}
          </div>
        )}
        {needsLockGesture && !pointerLocked && connState === "connected" && (
          <div className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none">
            检测到 3D 视角，点击画面锁定鼠标
          </div>
        )}
      </header>

      {/* Bottom-Left Compact Telemetry Pill (Click to expand debug details) */}
      {showMetrics && connState === "connected" ? (
      <footer className="relative z-20 p-4 flex items-end justify-between gap-3 pointer-events-none">
        <div
          className="pointer-events-auto flex flex-col items-start gap-2"
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
          onMouseMove={(e) => e.stopPropagation()}
        >
          {metricsExpanded && (
            <div className="bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md shadow-md border border-light-border dark:border-dark-border rounded-lg px-3.5 py-2.5 font-mono text-[11px] text-light-on-surface dark:text-dark-on-surface tabular-nums grid grid-cols-2 gap-x-5 gap-y-1">
              <span className="text-light-muted-text dark:text-dark-muted-text">连接方式</span>
              <span>
                {transportMode === "ws-relay"
                  ? "WS 中转"
                  : stats.routeType === "lan"
                    ? "局域网直连 (WebRTC)"
                    : stats.routeType === "p2p"
                      ? "P2P 直连 (WebRTC)"
                      : stats.routeType === "turn"
                        ? "TURN 中转 (WebRTC)"
                        : "WebRTC"}
              </span>
              {stats.remoteIP && transportMode !== "ws-relay" && (
                <>
                  <span className="text-light-muted-text dark:text-dark-muted-text">对端 IP</span>
                  <span>{stats.remoteIP}</span>
                </>
              )}
              <span className="text-light-muted-text dark:text-dark-muted-text">累计流量</span>
              <span>{(mediaBytes.current / 1048576).toFixed(2)} MiB</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">采集 / 发送</span>
              <span>
                {rates.capture !== undefined ? `${rates.capture}` : "—"} /{" "}
                {rates.send !== undefined ? `${rates.send}` : "—"} FPS
              </span>
              <span className="text-light-muted-text dark:text-dark-muted-text">视频丢包</span>
              <span>{stats.packetLoss != null ? `${stats.packetLoss.toFixed(1)}%` : "—"}</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">音频码率</span>
              <span>
                {audioOn
                  ? stats.audioKbps != null
                    ? `${stats.audioKbps.toFixed(1)} kbps`
                    : "—"
                  : "静音"}
              </span>
              {hostPipeline && (
                <>
                  <span className="text-light-muted-text dark:text-dark-muted-text">编码管线</span>
                  <span>{hostPipeline}</span>
                </>
              )}
              {stats.codec && (
                <>
                  <span className="text-light-muted-text dark:text-dark-muted-text">编码格式</span>
                  <span>{stats.codec}</span>
                </>
              )}
              <span className="text-light-muted-text dark:text-dark-muted-text">自适应码率</span>
              <span>
                {!prefs.abrEnabled
                  ? "关闭"
                  : applied?.quality && applied.quality !== userCeilingQualityRef.current
                    ? `已降档 (${applied.quality === "eco" ? "省流" : "均衡"})`
                    : "开启"}
              </span>
              <span className="text-light-muted-text dark:text-dark-muted-text">智能鼠标</span>
              <span>
                {smartMouse === "absolute"
                  ? "绝对指针"
                  : smartMouse === "relative" || remoteCursorLocked
                    ? pointerLocked
                      ? "3D 锁定"
                      : "3D 锁定 (点击画面生效)"
                    : "菜单自由态"}
              </span>
            </div>
          )}
          <button
            type="button"
            onClick={() => setMetricsExpanded((v) => !v)}
            title={(() => {
              const rtt = stats.rttMs ?? 0;
              const loss = stats.packetLoss ?? 0;
              const health =
                rtt >= 180 || loss >= 5
                  ? "网络较差"
                  : rtt >= 80 || loss >= 1
                    ? "网络波动"
                    : "网络良好";
              return `${health} · ${metricsExpanded ? "收起调试详情" : "点击展开调试详情"}`;
            })()}
            className="bg-light-surface/90 dark:bg-dark-surface/90 hover:bg-light-surface dark:hover:bg-dark-surface shadow-sm border border-light-border dark:border-dark-border rounded-full px-3.5 py-1 inline-flex items-center gap-2 transition-colors"
          >
            <span
              className={`w-2 h-2 rounded-full shrink-0 ${
                (stats.rttMs ?? 0) >= 180 || (stats.packetLoss ?? 0) >= 5
                  ? "bg-error"
                  : (stats.rttMs ?? 0) >= 80 || (stats.packetLoss ?? 0) >= 1
                    ? "bg-warning"
                    : "bg-online"
              }`}
            />
            <span className="font-mono text-[12px] text-light-on-surface dark:text-dark-on-surface tabular-nums">
              {transportMode === "ws-relay"
                ? "WS 中转"
                : stats.routeType === "lan"
                  ? "局域网直连"
                  : stats.routeType === "p2p"
                    ? "P2P 直连"
                    : stats.routeType === "turn"
                      ? "TURN 中转"
                      : "直连"}
              {stats.rttMs !== null ? ` · ${stats.rttMs}ms` : ""}
              {` · ${stats.fps !== null ? `${stats.fps} FPS` : "— FPS"}`}
              {stats.videoKbps !== null
                ? ` · ${
                    stats.videoKbps >= 1000
                      ? `${(stats.videoKbps / 1000).toFixed(1)} Mbps`
                      : `${stats.videoKbps.toFixed(0)} kbps`
                  }`
                : ""}
              {(() => {
                const w =
                  transportMode === "ws-relay"
                    ? canvasRef.current?.width || 0
                    : videoRef.current?.videoWidth || 0;
                const h =
                  transportMode === "ws-relay"
                    ? canvasRef.current?.height || 0
                    : videoRef.current?.videoHeight || 0;
                return w > 0 && h > 0 ? ` · ${w}×${h}` : "";
              })()}
            </span>
            {metricsExpanded ? (
              <ChevronDown className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text" />
            ) : (
              <ChevronUp className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text" />
            )}
          </button>
        </div>
      </footer>
      ) : (
        <div />
      )}
    </div>
  );
}
