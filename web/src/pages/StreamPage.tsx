import { useEffect, useRef, useState } from "react";
import {
  Activity,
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
import { WSRelayPlayer } from "../lib/wsRelayPlayer";

interface StreamPageProps {
  mode: ClientMode;
  device: Device;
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

async function sha256Text(text: string): Promise<string> {
  const data = new TextEncoder().encode(text);
  const hash = await crypto.subtle.digest("SHA-256", data);
  return Array.from(new Uint8Array(hash))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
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
  const p2pFallbackTimerRef = useRef<number | null>(null);
  const transportModeRef = useRef<"p2p" | "ws-relay">("p2p");
  const lastRemoteClipHashRef = useRef<string>("");

  const [connState, setConnState] = useState<ConnState>("connecting");
  const [connError, setConnError] = useState("");
  const [transportMode, setTransportMode] = useState<"p2p" | "ws-relay">("p2p");
  const [hudExpanded, setHudExpanded] = useState(true);
  const [hudCollapsed, setHudCollapsed] = useState(false);
  const [showMetrics, setShowMetrics] = useState(true);
  const [audioOn, setAudioOn] = useState(prefs.defaultAudioOn);
  const [liveQuality, setLiveQuality] = useState<ControllerPreferences["quality"]>(prefs.quality);
  const [liveFpsCap, setLiveFpsCap] = useState<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const liveQualityRef = useRef<ControllerPreferences["quality"]>(prefs.quality);
  const liveFpsCapRef = useRef<ControllerPreferences["fpsCap"]>(prefs.fpsCap);
  const [smartMouse, setSmartMouse] = useState<SmartMouseMode>(prefs.smartMouseMode);
  const [pointerLocked, setPointerLocked] = useState(false);
  const [remoteCursorLocked, setRemoteCursorLocked] = useState(false);
  const [remoteCursorShape, setRemoteCursorShape] = useState("default");
  const [videoRotation, setVideoRotation] = useState<number>(0);
  const videoRotationRef = useRef<number>(0);
  const [needsLockGesture, setNeedsLockGesture] = useState(false);
  const smartMouseRef = useRef<SmartMouseMode>(prefs.smartMouseMode);
  const remoteCursorLockedRef = useRef(false);
  const [monitorIdx, setMonitorIdx] = useState(1);
  const [displays, setDisplays] = useState<RemoteDisplay[]>([]);
  const [activeDisplayId, setActiveDisplayId] = useState<number>(0);
  const [clipToast, setClipToast] = useState("");
  const [hostPipeline, setHostPipeline] = useState("");
  const relAccumRef = useRef<{ dx: number; dy: number; timer: number }>({
    dx: 0,
    dy: 0,
    timer: 0,
  });
  const absMoveRef = useRef<{ x: number; y: number; raf: number }>({
    x: 0.5,
    y: 0.5,
    raf: 0,
  });
  const [stats, setStats] = useState<{
    rttMs: number | null;
    fps: number;
    mbps: string;
    codec: string;
  }>({
    rttMs: null,
    fps: 0,
    mbps: "--",
    codec: "--",
  });

  useEffect(() => {
    document.title = device.name ? `${device.name} · XDesk` : "XDesk";
    return () => {
      document.title = "XDesk";
    };
  }, [device.name]);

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

  const sessionIdRef = useRef("rtc_" + Math.random().toString(36).slice(2, 10));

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
      wsRelayRef.current.sendCtrl(jsonText);
      return true;
    }
    const ch = ctrlChRef.current;
    if (!ch || ch.readyState !== "open") return false;
    ch.send(jsonText);
    return true;
  };

  const sendStreamPrefs = (
    quality: ControllerPreferences["quality"] = liveQualityRef.current,
    fpsCap: ControllerPreferences["fpsCap"] = liveFpsCapRef.current,
  ) => {
    const bitrateMap: Record<ControllerPreferences["quality"], number> = {
      original: 35000,
      balanced: 15000,
      eco: 5000,
    };
    sendCtrl(
      JSON.stringify({
        type: "stream.prefs",
        quality,
        fps_cap: fpsCap,
        bitrate_kbps: bitrateMap[quality] ?? 10000,
      }),
    );
  };

  const handleQualityChange = (q: ControllerPreferences["quality"]) => {
    setLiveQuality(q);
    liveQualityRef.current = q;
    sendStreamPrefs(q, liveFpsCapRef.current);
    onPrefsChange?.({ ...prefs, quality: q, fpsCap: liveFpsCapRef.current });
    const label = q === "original" ? "原画" : q === "balanced" ? "均衡" : "省流";
    setClipToast(`已切换画质：${label} · ${liveFpsCapRef.current} FPS`);
    setTimeout(() => setClipToast(""), 2000);
  };

  const handleFpsCapChange = (f: ControllerPreferences["fpsCap"]) => {
    setLiveFpsCap(f);
    liveFpsCapRef.current = f;
    sendStreamPrefs(liveQualityRef.current, f);
    onPrefsChange?.({ ...prefs, quality: liveQualityRef.current, fpsCap: f });
    const label =
      liveQualityRef.current === "original"
        ? "原画"
        : liveQualityRef.current === "balanced"
          ? "均衡"
          : "省流";
    setClipToast(`已切换帧率上限：${label} · ${f} FPS`);
    setTimeout(() => setClipToast(""), 2000);
  };

  const handleControlMessage = async (rawText: string) => {
    try {
      const pkt = JSON.parse(rawText) as {
        type: string;
        status?: string;
        error?: string;
        text?: string;
        hash?: string;
        locked?: boolean;
        shape?: string;
        x?: number;
        y?: number;
        displays?: RemoteDisplay[];
        active_id?: number;
        degrees?: number;
      };
      if (pkt.type === "host.status" && pkt.status === "error" && pkt.error) {
        setClipToast(`被控端采集异常: ${pkt.error}`);
        setTimeout(() => setClipToast(""), 5000);
      } else if (pkt.type === "host.status" && pkt.status === "ok" && pkt.error) {
        const short = pkt.error.split(" | ")[0].trim();
        setHostPipeline(short);
      } else if (pkt.type === "displays.list" && Array.isArray(pkt.displays)) {
        setDisplays(pkt.displays);
        if (typeof pkt.active_id === "number") {
          setActiveDisplayId(pkt.active_id);
        }
      } else if (pkt.type === "cursor.shape" && typeof pkt.shape === "string") {
        setRemoteCursorShape(pkt.shape);
      } else if (pkt.type === "video.rotation") {
        const rawDeg = Number(pkt.degrees) || 0;
        const norm = ((rawDeg % 360) + 360) % 360;
        const deg = norm === 90 || norm === 180 || norm === 270 ? norm : 0;
        setVideoRotation(deg);
        videoRotationRef.current = deg;
      } else if (pkt.type === "clipboard.text" && pkt.text) {
        const clipOff =
          mode === "desktop"
            ? prefs.desktopClipboardMode === "off"
            : prefs.webClipboardMode === "off";
        if (clipOff) return;
        lastRemoteClipHashRef.current = pkt.hash || (await sha256Text(pkt.text));
        await navigator.clipboard?.writeText(pkt.text).catch(() => {});
        setClipToast("已接收远端剪贴板");
        setTimeout(() => setClipToast(""), 2000);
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

  const startWSRelayFallback = (sock: SignalingSocket) => {
    if (transportModeRef.current === "ws-relay") return;
    clearP2PFallbackTimer();
    pcRef.current?.close();
    pcRef.current = null;
    inputRtRef.current = null;
    ctrlChRef.current = null;

    transportModeRef.current = "ws-relay";
    setTransportMode("ws-relay");

    wsRelayRef.current?.close();
    wsRelayRef.current = new WSRelayPlayer({
      sessionId: sessionIdRef.current,
      canvas: canvasRef.current,
      audioEnabled: audioOn,
      onOpen: () => {
        sendStreamPrefs();
      },
      onFirstFrame: () => {
        setConnState("connected");
      },
      onControlMessage: (text) => {
        void handleControlMessage(text);
      },
      onStats: (nextStats) => {
        setStats(nextStats);
      },
      onError: (msg) => {
        setConnState("error");
        setConnError(msg);
      },
      onClose: () => {
        if (transportModeRef.current === "ws-relay") {
          setConnState("error");
          setConnError("单端口中继连接已断开，请检查目标主机是否在线");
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
    clearP2PFallbackTimer();
    wsRelayRef.current?.close();
    wsRelayRef.current = null;
    transportModeRef.current = "p2p";
    setTransportMode("p2p");
    setConnState("connecting");
    setConnError("");

    const sock = new SignalingSocket("controller");
    socketRef.current = sock;

    const pc = new RTCPeerConnection({ iceServers });
    pcRef.current = pc;
    const remoteStream = new MediaStream();

    pc.addTransceiver("video", { direction: "recvonly" });
    pc.addTransceiver("audio", { direction: "recvonly" });

    // Low-latency unreliable mouse delta channel
    const inputRt = pc.createDataChannel("input-rt", {
      ordered: false,
      maxRetransmits: 0,
    });
    inputRtRef.current = inputRt;

    // Reliable control + keyboard + clipboard + cursor state channel
    const ctrlCh = pc.createDataChannel("ctrl-reliable", { ordered: true });
    ctrlChRef.current = ctrlCh;

    ctrlCh.onopen = () => {
      sendStreamPrefs();
    };

    ctrlCh.onmessage = async (ev) => {
      await handleControlMessage(ev.data as string);
    };

    pc.ontrack = (ev) => {
      if (!remoteStream.getTracks().some((t) => t.id === ev.track.id)) {
        remoteStream.addTrack(ev.track);
      }
      if (videoRef.current) {
        if (videoRef.current.srcObject !== remoteStream) {
          videoRef.current.srcObject = remoteStream;
        }
        void videoRef.current.play().catch(() => {
          if (videoRef.current) {
            videoRef.current.muted = true;
            setAudioOn(false);
            void videoRef.current.play().catch(() => {});
          }
        });
      }
    };

    pc.onconnectionstatechange = () => {
      if (pc.connectionState === "connected") {
        clearP2PFallbackTimer();
        setConnState("connected");
      } else if (pc.connectionState === "failed") {
        if (transportModeRef.current === "p2p") {
          startWSRelayFallback(sock);
        } else {
          setConnState("error");
          setConnError("连接已中断，请检查目标主机是否在线");
        }
      } else if (pc.connectionState === "disconnected" && transportModeRef.current === "p2p") {
        setConnState("error");
        setConnError("WebRTC 连接已中断，请检查目标主机是否在线");
      }
    };

    pc.onicecandidate = (ev) => {
      if (ev.candidate) {
        sock.send({
          type: "rtc.ice",
          to: device.id,
          session_id: sessionIdRef.current,
          payload: ev.candidate.toJSON(),
        });
      }
    };

    sock.onMessage(async (msg: SignalingEnvelope) => {
      if (msg.type === "ws.ready") {
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        sock.send({
          type: "rtc.offer",
          to: device.id,
          session_id: sessionIdRef.current,
          payload: offer,
        });
        clearP2PFallbackTimer();
        p2pFallbackTimerRef.current = window.setTimeout(() => {
          if (pcRef.current === pc && pc.connectionState !== "connected") {
            startWSRelayFallback(sock);
          }
        }, 5000);
      } else if (msg.type === "rtc.answer" && msg.payload) {
        await pc.setRemoteDescription(
          new RTCSessionDescription(msg.payload as RTCSessionDescriptionInit),
        );
      } else if (msg.type === "rtc.ice" && msg.payload) {
        await pc.addIceCandidate(new RTCIceCandidate(msg.payload as RTCIceCandidateInit));
      } else if (msg.type === "rtc.error") {
        clearP2PFallbackTimer();
        setConnState("error");
        if (msg.error === "host_remote_control_disabled") {
          setConnError("目标设备已开启单向隔离（不允许被控）");
        } else if (msg.error === "target_offline") {
          setConnError("目标设备当前不在线");
        } else {
          setConnError(msg.error || "连接建立失败");
        }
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
    wsRelayRef.current?.setAudioEnabled(audioOn);
  }, [audioOn]);

  useEffect(() => {
    startConnection();
    return () => {
      clearP2PFallbackTimer();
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
      wsRelayRef.current?.close();
      pcRef.current?.close();
      if (document.pointerLockElement) {
        document.exitPointerLock();
      }
    };
  }, [device.id]);

  // Poll WebRTC stats every second
  useEffect(() => {
    let lastBytes = 0;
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
      const report = await pc.getStats();
      const codecById = new Map<string, string>();
      report.forEach((stat) => {
        if (stat.type === "codec" && stat.id && typeof stat.mimeType === "string") {
          const label = formatCodec(stat.mimeType);
          if (label) codecById.set(stat.id, label);
        }
      });
      report.forEach((stat) => {
        if (stat.type === "inbound-rtp" && stat.kind === "video") {
          const now = performance.now();
          const dt = Math.max(0.1, (now - lastTs) / 1000);
          const bytes = (stat.bytesReceived as number) || 0;
          const mbps = lastBytes > 0 ? (((bytes - lastBytes) * 8) / dt / 1_000_000).toFixed(1) : "--";
          lastBytes = bytes;
          lastTs = now;
          const codecLabel =
            typeof stat.codecId === "string" ? codecById.get(stat.codecId) || "" : "";
          setStats((prev) => ({
            ...prev,
            fps: (stat.framesPerSecond as number) || prev.fps,
            mbps,
            codec: codecLabel || prev.codec,
          }));
        } else if (stat.type === "candidate-pair" && stat.nominated && stat.currentRoundTripTime) {
          setStats((prev) => ({
            ...prev,
            rttMs: Math.max(1, Math.round((stat.currentRoundTripTime as number) * 1000)),
          }));
        }
      });
    }, 1000);
    return () => clearInterval(timer);
  }, []);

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
    const swapCmdCtrl = localIsMac !== remoteIsMac;
    const clipOff =
      mode === "desktop"
        ? prefs.desktopClipboardMode === "off"
        : prefs.webClipboardMode === "off";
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
        sendCtrl(JSON.stringify({ type: "key", vk, down }));
      }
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
      if (connState !== "connected") return;
      if (pointerLocked) {
        e.preventDefault();
      }
      if (!e.repeat) {
        if (!clipOff && (e.ctrlKey || e.metaKey) && e.code === "KeyV") {
          void (async () => {
            try {
              const text = await navigator.clipboard?.readText();
              if (text) {
                const hash = await sha256Text(text);
                if (hash !== lastRemoteClipHashRef.current) {
                  lastRemoteClipHashRef.current = hash;
                  sendCtrl(JSON.stringify({ type: "clipboard.text", text, hash }));
                  await new Promise((r) => window.setTimeout(r, 25));
                }
              }
            } catch {
              // ignore when clipboard read permission is denied; paste event acts as fallback
            }
            sendKey(e.code, true);
          })();
          return;
        }
        sendKey(e.code, true);
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (connState !== "connected") return;
      sendKey(e.code, false);
    };
    const onPaste = async (e: ClipboardEvent) => {
      if (connState !== "connected" || clipOff) return;
      const text = e.clipboardData?.getData("text/plain");
      if (!text) return;
      const hash = await sha256Text(text);
      if (hash === lastRemoteClipHashRef.current) return;
      sendCtrl(JSON.stringify({ type: "clipboard.text", text, hash }));
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === "visible" && connState === "connected") {
        sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
    };

    document.addEventListener("pointerlockchange", onLockChange);
    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("keyup", onKeyUp);
    window.addEventListener("paste", onPaste);
    return () => {
      document.removeEventListener("pointerlockchange", onLockChange);
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("keyup", onKeyUp);
      window.removeEventListener("paste", onPaste);
    };
  }, [connState, pointerLocked]);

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
    const useRelative = pointerLocked && smartMouseRef.current !== "absolute";
    if (useRelative) {
      const aggMs = prefs.pollingAggregationMs;
      if (aggMs <= 0) {
        sendInputRt(JSON.stringify({ t: "mr", dx: e.movementX, dy: e.movementY }));
        return;
      }
      // Send the first delta immediately for crisp response, then coalesce rapid follow-ups.
      if (!relAccumRef.current.timer) {
        if (e.movementX !== 0 || e.movementY !== 0) {
          sendInputRt(JSON.stringify({ t: "mr", dx: e.movementX, dy: e.movementY }));
        }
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
      relAccumRef.current.dx += e.movementX;
      relAccumRef.current.dy += e.movementY;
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

  const cycleMonitor = () => {
    if (displays.length > 0) {
      const curIdx = displays.findIndex((d) => d.id === activeDisplayId);
      const next = displays[(curIdx + 1) % displays.length];
      if (sendCtrl(JSON.stringify({ type: "display.select", display_id: next.id }))) {
        setActiveDisplayId(next.id);
        return;
      }
    }
    setMonitorIdx((m) => (m === 1 ? 2 : 1));
  };

  const activeDisplay = displays.find((d) => d.id === activeDisplayId) ?? displays[0];
  const activeDisplayLabel = activeDisplay
    ? `${activeDisplay.name}${displays.length > 1 ? ` (${displays.indexOf(activeDisplay) + 1}/${displays.length})` : ""}`
    : `显示器 ${monitorIdx}`;

  const syncClipboardNow = async () => {
    try {
      const text = await navigator.clipboard.readText();
      if (!text) return;
      const hash = await sha256Text(text);
      if (hash === lastRemoteClipHashRef.current) return;
      if (sendCtrl(JSON.stringify({ type: "clipboard.text", text, hash }))) {
        setClipToast("已同步本地剪贴板到远端");
        setTimeout(() => setClipToast(""), 2000);
      }
    } catch {
      setClipToast("请在页面内按 Ctrl/Cmd+V 触发同步");
      setTimeout(() => setClipToast(""), 2200);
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

  const handleMouseButton = (e: React.MouseEvent<HTMLDivElement>, down: boolean) => {
    const useRelative = pointerLocked && smartMouseRef.current !== "absolute";
    if (!useRelative) {
      const pt = getNormalizedVideoPoint(e.clientX, e.clientY);
      sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down, has_xy: true, x: pt.x, y: pt.y }));
      return;
    }
    sendCtrl(JSON.stringify({ type: "mb", btn: e.button, dn: down }));
  };

  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    const delta = e.deltaY < 0 ? 120 : -120;
    sendInputRt(JSON.stringify({ t: "mw", d: delta }));
  };

  return (
    <div
      ref={stageRef}
      onClick={requestLockIfNeeded}
      onMouseMove={handleMouseMove}
      onMouseDown={(e) => handleMouseButton(e, true)}
      onMouseUp={(e) => handleMouseButton(e, false)}
      onWheel={handleWheel}
      onContextMenu={(e) => e.preventDefault()}
      style={{ cursor: pointerLocked ? "none" : remoteCursorShape }}
      className="relative h-screen w-screen bg-[#07090e] overflow-hidden select-none flex flex-col justify-between"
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
              ? "absolute object-contain bg-[#07090e] pointer-events-none select-none"
              : "absolute inset-0 w-full h-full object-contain bg-[#07090e] pointer-events-none select-none"
          }
        />
      ) : (
        <video
          ref={videoRef}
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
              ? "absolute object-contain bg-[#07090e]"
              : "absolute inset-0 w-full h-full object-contain bg-[#07090e]"
          }
        />
      )}

      {/* Connecting / Error Overlay */}
      {connState !== "connected" && (
        <div
          className="absolute inset-0 z-10 flex items-center justify-center bg-[#07090e]/90 p-6"
          onClick={(e) => e.stopPropagation()}
        >
          <div className="max-w-sm w-full bg-hud-surface border border-hud-border rounded-xl p-6 text-center text-hud-text flex flex-col items-center gap-4 shadow-2xl">
            <div className="w-10 h-10 rounded-full bg-hud-border/70 flex items-center justify-center">
              <Monitor className="w-5 h-5 text-online" />
            </div>
            <div className="flex flex-col gap-1">
              <div className="text-[15px] font-semibold">
                {connState === "connecting" ? `正在连接 ${device.name}...` : "连接未建立"}
              </div>
              <p className="text-[13px] text-hud-muted">
                {connState === "connecting"
                  ? "正在通过 WebRTC 协商 P2P / TURN 通道与硬解管线"
                  : connError}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {connState === "error" && (
                <button
                  type="button"
                  onClick={() => {
                    clearP2PFallbackTimer();
                    pcRef.current?.close();
                    wsRelayRef.current?.close();
                    socketRef.current?.close();
                    startConnection();
                  }}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded bg-hud-text text-hud-surface text-[13px] font-medium"
                >
                  <RefreshCw className="w-3.5 h-3.5" />
                  重试连接
                </button>
              )}
              <button
                type="button"
                onClick={onDisconnect}
                className="px-3.5 py-2 rounded border border-hud-border text-hud-muted hover:text-hud-text text-[13px]"
              >
                返回设备列表
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Top-Center Expandable Dark Frosted-Glass HUD */}
      <header className="relative z-20 pt-3 px-4 flex flex-col items-center gap-2 pointer-events-none">
        {hudCollapsed ? (
          <button
            type="button"
            title="展开控制栏 (Ctrl/Cmd+Shift+H)"
            onClick={(e) => {
              e.stopPropagation();
              setHudCollapsed(false);
            }}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            className="pointer-events-auto h-5 px-4 rounded-full bg-hud-surface/60 hover:bg-hud-surface/95 backdrop-blur-md border border-hud-border/80 text-hud-muted hover:text-hud-text flex items-center gap-1 transition-opacity opacity-65 hover:opacity-100 shadow"
          >
            <ChevronDown className="w-3.5 h-3.5" />
            <span className="text-[11px] font-medium">XDesk</span>
          </button>
        ) : (
        <div
          className="pointer-events-auto bg-hud-surface/85 backdrop-blur-md border border-hud-border rounded-lg px-4 py-2 shadow-lg flex flex-col gap-2"
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
        >
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5 pr-2 border-r border-hud-border">
              <span className="w-2 h-2 rounded-full bg-online shrink-0" />
              <span className="font-mono text-[12px] text-hud-text font-medium">{device.name}</span>
            </div>

            <button
              type="button"
              onClick={cycleMonitor}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-text text-[12px] font-medium"
            >
              <Monitor className="w-3.5 h-3.5" />
              <span>{activeDisplayLabel}</span>
            </button>

            <button
              type="button"
              onClick={() => sendShortcut("Ctrl+Alt+Del")}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-text text-[12px] font-medium"
            >
              <Keyboard className="w-3.5 h-3.5" />
              <span>Ctrl+Alt+Del</span>
            </button>

            <button
              type="button"
              onClick={syncClipboardNow}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-text text-[12px] font-medium"
            >
              <ClipboardCheck className="w-3.5 h-3.5" />
              <span>同步剪贴板</span>
            </button>

            <button
              type="button"
              onClick={() => setAudioOn((v) => !v)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-text text-[12px] font-medium"
            >
              {audioOn ? <Volume2 className="w-3.5 h-3.5" /> : <VolumeX className="w-3.5 h-3.5" />}
              <span>声音: {audioOn ? "开" : "关"}</span>
            </button>

            <button
              type="button"
              onClick={toggleFullscreen}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-text text-[12px] font-medium"
            >
              <Maximize2 className="w-3.5 h-3.5" />
              <span>全屏</span>
            </button>

            <button
              type="button"
              title="显示/隐藏左下角性能指标 (Ctrl/Cmd+Shift+O)"
              onClick={() => setShowMetrics((v) => !v)}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-[12px] font-medium ${
                showMetrics ? "text-hud-text" : "text-hud-muted"
              }`}
            >
              <Activity className="w-3.5 h-3.5" />
              <span>指标: {showMetrics ? "显" : "隐"}</span>
            </button>

            <button
              type="button"
              title="收起顶部菜单栏 (Ctrl/Cmd+Shift+H)"
              onClick={() => setHudCollapsed(true)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-hud-border/50 text-hud-muted hover:text-hud-text text-[12px] font-medium"
            >
              <EyeOff className="w-3.5 h-3.5" />
              <span>收起</span>
            </button>

            <button
              type="button"
              aria-expanded={hudExpanded}
              onClick={() => setHudExpanded((v) => !v)}
              className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-hud-border/50 text-hud-muted"
            >
              {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
            </button>

            <button
              type="button"
              onClick={onDisconnect}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-sm bg-hud-danger-bg border border-hud-border text-hud-danger text-[12px] font-medium hover:opacity-90"
            >
              <PhoneOff className="w-3.5 h-3.5" />
              <span>断开连接</span>
            </button>
          </div>

          {hudExpanded && (
            <div className="pt-2 border-t border-hud-border flex flex-wrap items-center justify-between gap-4">
              <div className="flex items-center gap-2">
                <span className="text-[12px] text-hud-muted font-medium">智能鼠标</span>
                <div
                  role="tablist"
                  className="inline-flex items-center p-0.5 rounded bg-hud-border/60 border border-hud-border gap-0.5"
                >
                  {(
                    [
                      { id: "auto", label: "自动" },
                      { id: "relative", label: "相对" },
                      { id: "absolute", label: "绝对" },
                    ] as const
                  ).map((m) => {
                    const active = smartMouse === m.id;
                    return (
                      <button
                        key={m.id}
                        type="button"
                        onClick={() => setSmartMouse(m.id)}
                        className={`px-2 py-0.5 rounded-sm text-[12px] font-medium ${
                          active ? "bg-hud-text text-hud-surface" : "text-hud-muted hover:text-hud-text"
                        }`}
                      >
                        {m.label}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-3">
                <div className="flex items-center gap-1.5">
                  <span className="text-[12px] text-hud-muted font-medium">画质</span>
                  <div
                    role="tablist"
                    className="inline-flex items-center p-0.5 rounded bg-hud-border/60 border border-hud-border gap-0.5"
                  >
                    {(
                      [
                        { id: "eco", label: "省流" },
                        { id: "balanced", label: "均衡" },
                        { id: "original", label: "原画" },
                      ] as const
                    ).map((q) => {
                      const active = liveQuality === q.id;
                      return (
                        <button
                          key={q.id}
                          type="button"
                          onClick={() => handleQualityChange(q.id)}
                          className={`px-2 py-0.5 rounded-sm text-[12px] font-medium ${
                            active ? "bg-hud-text text-hud-surface" : "text-hud-muted hover:text-hud-text"
                          }`}
                        >
                          {q.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="flex items-center gap-1.5">
                  <span className="text-[12px] text-hud-muted font-medium">帧率</span>
                  <div
                    role="tablist"
                    className="inline-flex items-center p-0.5 rounded bg-hud-border/60 border border-hud-border gap-0.5"
                  >
                    {(mode === "desktop" ? ([60, 120, 144] as const) : ([60, 120] as const)).map((f) => {
                      const active = liveFpsCap === f;
                      return (
                        <button
                          key={f}
                          type="button"
                          onClick={() => handleFpsCapChange(f)}
                          className={`px-2 py-0.5 rounded-sm font-mono text-[11px] font-medium tabular-nums ${
                            active ? "bg-hud-text text-hud-surface" : "text-hud-muted hover:text-hud-text"
                          }`}
                        >
                          {f}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <span className="px-2 py-0.5 rounded-sm bg-hud-border/60 border border-hud-border font-mono text-[11px] text-hud-text">
                  {stats.codec}
                </span>
              </div>
            </div>
          )}
        </div>
        )}

        {clipToast && (
          <div className="bg-hud-surface/90 border border-hud-border text-hud-text text-[12px] px-3 py-1 rounded-full pointer-events-none">
            {clipToast}
          </div>
        )}
        {needsLockGesture && !pointerLocked && connState === "connected" && (
          <div className="bg-hud-surface/90 border border-hud-border text-hud-text text-[12px] px-3 py-1 rounded-full pointer-events-none">
            检测到 3D 视角，点击画面锁定鼠标
          </div>
        )}
      </header>

      {/* Bottom-Left Monospace Telemetry Pill */}
      {showMetrics ? (
      <footer className="relative z-20 p-4 flex items-center justify-between gap-3 pointer-events-none">
        <div className="bg-hud-surface/85 backdrop-blur-md border border-hud-border rounded-full px-3.5 py-1 inline-flex items-center gap-2">
          <span className="w-2 h-2 rounded-full bg-online shrink-0" />
          <span className="font-mono text-[12px] text-hud-text tabular-nums">
            {transportMode === "ws-relay" ? "WS中继 · " : "P2P · "}
            {stats.rttMs !== null ? `RTT ${stats.rttMs}ms · ` : ""}
            {stats.fps > 0 ? `${stats.fps} FPS` : "-- FPS"} · {stats.mbps} Mbps ·{" "}
            {(() => {
              const w =
                transportMode === "ws-relay"
                  ? canvasRef.current?.width || 0
                  : videoRef.current?.videoWidth || 0;
              const h =
                transportMode === "ws-relay"
                  ? canvasRef.current?.height || 0
                  : videoRef.current?.videoHeight || 0;
              return w > 0 && h > 0 ? `${w}×${h} · ` : "";
            })()}
            {hostPipeline ? `${hostPipeline} · ` : ""}
            {stats.codec} ·{" "}
            {`智能鼠标: ${
              smartMouse === "absolute"
                ? "绝对指针"
                : smartMouse === "relative" || remoteCursorLocked
                  ? pointerLocked
                    ? "3D 锁定"
                    : "3D 锁定 (点击画面生效)"
                  : "菜单自由态"
            }`}
          </span>
        </div>
      </footer>
      ) : (
        <div />
      )}
    </div>
  );
}
