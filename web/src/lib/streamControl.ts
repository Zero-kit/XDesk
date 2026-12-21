import { localizeControl, type ControlMessages } from "../i18n/errors.ts";
import { tr, powerLabel } from "../i18n/index.ts";
import { Dispatch, MutableRefObject, SetStateAction } from "react";
import type { RemoteDisplay } from "./displayWindows";
import { ClientMode, invokeTauri } from "./platform";
import { ControllerPreferences, SmartMouseMode } from "./prefs";
import { VideoWatch } from "./videoWatch";

export interface RemoteFSEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mod_time: number;
}

export interface ClipImageAssembly {
  id: string;
  hash: string;
  expected: number;
  received: number;
  chunks: Array<Uint8Array | null>;
}

export interface StreamControlPacket extends ControlMessages {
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
  cached?: boolean;
  hot_x?: number;
  hot_y?: number;
  x?: number;
  y?: number;
  displays?: RemoteDisplay[];
  active_id?: number;
  degrees?: number;
  ok?: boolean;
  path?: string;
  parent?: string;
  name?: string;
  action?: string;
  width?: number;
  height?: number;
  restored?: boolean;
  i?: number;
  large?: number;
  small?: number;
  message?: string;
  entries?: RemoteFSEntry[];
}

export interface StreamControlContext {
  mode: ClientMode;
  clipMode: string;
  autoClip: boolean;
  watchRef: MutableRefObject<VideoWatch>;
  pendingClipRef: MutableRefObject<string>;
  clipImgAsmRef: MutableRefObject<ClipImageAssembly | null>;
  cursorCacheRef: MutableRefObject<Map<string, string>>;
  videoRotationRef: MutableRefObject<number>;
  smartMouseRef: MutableRefObject<SmartMouseMode>;
  remoteCursorLockedRef: MutableRefObject<boolean>;
  setRates: Dispatch<SetStateAction<{ capture?: number; send?: number; audioFailed?: boolean }>>;
  setApplied: Dispatch<
    SetStateAction<{
      quality: ControllerPreferences["quality"] | null;
      fps: number;
      bitrate: number;
    } | null>
  >;
  setHostPipeline: Dispatch<SetStateAction<string>>;
  setConnError: Dispatch<SetStateAction<string>>;
  setConnState: Dispatch<SetStateAction<"connecting" | "connected" | "error">>;
  setDisplays: Dispatch<SetStateAction<RemoteDisplay[]>>;
  setActiveDisplayId: Dispatch<SetStateAction<number | null>>;
  setRemoteCursorShape: Dispatch<SetStateAction<string>>;
  setRemoteCursorCSS: Dispatch<SetStateAction<string>>;
  setVideoRotation: Dispatch<SetStateAction<number>>;
  setCanReceive: Dispatch<SetStateAction<boolean>>;
  setRemoteCursorLocked: Dispatch<SetStateAction<boolean>>;
  receiveClipboard: (text: string) => Promise<void>;
  showToast: (msg: string, durationMs?: number) => void;
  applyPointerLock: (shouldLock: boolean) => Promise<void>;
  onFSList?: (pkt: StreamControlPacket) => void;
  onFSFilePacket?: (pkt: StreamControlPacket) => void;
  onFSOpResult?: (pkt: StreamControlPacket) => void;
}

export async function dispatchControlMessage(
  rawText: string,
  ctx: StreamControlContext,
): Promise<void> {
  try {
    const pkt = JSON.parse(rawText) as StreamControlPacket;
    if (pkt.error_code || pkt.message_code) localizeControl(pkt);
    if (pkt.type === "stream.metrics") {
      ctx.setRates({ capture: pkt.capture_fps, send: pkt.send_fps, audioFailed: pkt.audio_failed });
    } else if (pkt.type === "stream.state") {
      ctx.setRates({});
      const quality =
        pkt.quality === "eco" || pkt.quality === "balanced" || pkt.quality === "original"
          ? pkt.quality
          : null;
      ctx.setApplied(
        pkt.fps_cap && pkt.fps_cap > 0 && pkt.bitrate_kbps && pkt.bitrate_kbps > 0
          ? { quality, fps: pkt.fps_cap, bitrate: pkt.bitrate_kbps }
          : null,
      );
      ctx.setHostPipeline(pkt.pipeline || "");
      ctx.watchRef.current.demandOnly = !!pkt.pipeline?.includes("ddagrab");
      ctx.watchRef.current.failed = !!pkt.error;
    } else if (pkt.type === "host.status" && pkt.status === "error" && pkt.error) {
      ctx.setApplied(null);
      ctx.setHostPipeline("");
      ctx.watchRef.current.failed = true;
      ctx.setConnError(tr("hostCaptureError", pkt.error));
      ctx.setConnState("error");
    } else if (pkt.type === "host.status" && pkt.status === "ok" && pkt.error) {
      const short = pkt.error.split(" | ")[0].replace(/(?:@|\s+(?:上限 )?)\d+\s*fps$/i, "").trim();
      ctx.setHostPipeline(short);
    } else if (pkt.type === "displays.list" && Array.isArray(pkt.displays)) {
      ctx.setDisplays(pkt.displays);
      if (typeof pkt.active_id === "number") {
        ctx.setActiveDisplayId(pkt.active_id);
      }
    } else if (pkt.type === "cursor.shape" && typeof pkt.shape === "string") {
      ctx.setRemoteCursorShape(pkt.shape);
      if (pkt.shape !== "default") {
        ctx.setRemoteCursorCSS("");
      }
    } else if (pkt.type === "cursor.image") {
      const cacheKey = pkt.hash || "";
      if (pkt.cached && cacheKey) {
        const hit = ctx.cursorCacheRef.current.get(cacheKey);
        if (hit) {
          ctx.setRemoteCursorCSS(hit);
        }
        return;
      }
      if (typeof pkt.png !== "string" || !pkt.png) {
        ctx.setRemoteCursorCSS("");
        return;
      }
      if (cacheKey && ctx.cursorCacheRef.current.has(cacheKey)) {
        ctx.setRemoteCursorCSS(ctx.cursorCacheRef.current.get(cacheKey) || "");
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
          const g = c.getContext("2d");
          if (g) {
            g.imageSmoothingEnabled = true;
            g.imageSmoothingQuality = "high";
            g.drawImage(img, 0, 0, c.width, c.height);
            const scaledPng = c.toDataURL("image/png");
            cssUrl = `url(${scaledPng}) ${Math.round(rawHx * scale)} ${Math.round(rawHy * scale)}, default`;
          }
        }
        if (cacheKey) {
          if (ctx.cursorCacheRef.current.size > 64) ctx.cursorCacheRef.current.clear();
          ctx.cursorCacheRef.current.set(cacheKey, cssUrl);
        }
        ctx.setRemoteCursorCSS(cssUrl);
      };
      img.src = `data:image/png;base64,${pkt.png}`;
    } else if (pkt.type === "video.rotation") {
      const rawDeg = Number(pkt.degrees) || 0;
      const norm = ((rawDeg % 360) + 360) % 360;
      const deg = norm === 90 || norm === 180 || norm === 270 ? norm : 0;
      ctx.setVideoRotation(deg);
      ctx.videoRotationRef.current = deg;
    } else if (pkt.type === "clipboard.text" && pkt.text) {
      if (ctx.clipMode === "off") return;
      ctx.pendingClipRef.current = pkt.text;
      ctx.setCanReceive(true);
      if (ctx.autoClip && document.hasFocus()) await ctx.receiveClipboard(pkt.text);
    } else if (pkt.type === "clipboard.image.start" && pkt.id && pkt.size && pkt.chunks) {
      if (ctx.clipMode !== "text_image" && ctx.clipMode !== "auto_focus") return;
      if (pkt.size > 0 && pkt.size <= 4 * 1024 * 1024 && pkt.chunks > 0 && pkt.chunks <= 256) {
        ctx.clipImgAsmRef.current = {
          id: pkt.id,
          hash: pkt.hash || "",
          expected: pkt.chunks,
          received: 0,
          chunks: new Array<Uint8Array | null>(pkt.chunks).fill(null),
        };
      }
    } else if (
      pkt.type === "clipboard.image.chunk" &&
      pkt.id &&
      typeof pkt.index === "number" &&
      pkt.data
    ) {
      const asm = ctx.clipImgAsmRef.current;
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
          ctx.clipImgAsmRef.current = null;
          if (
            total > 0 &&
            total <= 4 * 1024 * 1024 &&
            document.hasFocus() &&
            navigator.clipboard?.write &&
            typeof ClipboardItem !== "undefined"
          ) {
            const blob = new Blob([merged], { type: "image/png" });
            await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
            ctx.showToast(tr("remoteImageReceived"));
          }
        }
      } catch {
        ctx.clipImgAsmRef.current = null;
        ctx.showToast(tr("imagePermissionError"));
      }
    } else if (pkt.type === "file.ack") {
      ctx.onFSFilePacket?.(pkt);
    } else if (pkt.type === "fs.list.res") {
      ctx.onFSList?.(pkt);
    } else if (pkt.type === "fs.file.start" || pkt.type === "fs.file.chunk" || pkt.type === "fs.file.ack") {
      ctx.onFSFilePacket?.(pkt);
    } else if (pkt.type === "fs.mkdir.res" || pkt.type === "fs.op.res" || pkt.type === "fs.rename.res" || pkt.type === "fs.delete.res") {
      ctx.onFSOpResult?.(pkt);
    } else if (pkt.type === "system.power.ack") {
      ctx.showToast(pkt.ok ? tr("remotePowerActionSent", powerLabel(pkt.action || "")) : tr("powerActionFailed", pkt.error || ""), 3500);
    } else if (pkt.type === "gp.rumble" && typeof pkt.i === "number") {
      if (typeof navigator.getGamepads === "function") {
        const gp = navigator.getGamepads()[pkt.i] as (Gamepad & {
          vibrationActuator?: {
            playEffect?: (type: string, params: Record<string, number>) => Promise<unknown>;
            reset?: () => Promise<unknown>;
          };
        }) | null;
        const actuator = gp?.vibrationActuator;
        if (actuator) {
          const strong = Math.max(0, Math.min(1, (pkt.large || 0) / 255));
          const weak = Math.max(0, Math.min(1, (pkt.small || 0) / 255));
          if (strong === 0 && weak === 0) {
            void actuator.reset?.().catch(() => {});
          } else {
            void actuator
              .playEffect?.("dual-rumble", {
                startDelay: 0,
                duration: 500,
                strongMagnitude: strong,
                weakMagnitude: weak,
              })
              .catch(() => {});
          }
        }
      }
    } else if (pkt.type === "gp.notice" && pkt.message) {
      ctx.showToast(pkt.message, 5000);
    } else if (pkt.type === "cursor.state" && typeof pkt.locked === "boolean") {
      ctx.setRemoteCursorLocked(pkt.locked);
      ctx.remoteCursorLockedRef.current = pkt.locked;
      if (ctx.smartMouseRef.current === "auto") {
        if (ctx.mode === "desktop") {
          void invokeTauri("set_native_cursor_lock", {
            locked: pkt.locked,
            alignX: typeof pkt.x === "number" ? pkt.x : null,
            alignY: typeof pkt.y === "number" ? pkt.y : null,
          });
        }
        void ctx.applyPointerLock(pkt.locked);
      }
    }
  } catch {
    // ignore malformed control packets
  }
}
