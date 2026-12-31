import type { SetConnectionError } from "./connectionIssue";
import { CLIP_IMAGE_CHUNK, MAX_CLIP_IMAGE, clipboardDigest } from "./streamImages";
import type { TransferPacket } from "./fileProtocol";
import { localizeControl, type ControlMessages } from "../i18n/errors.ts";
import { tr, powerLabel } from "../i18n/index.ts";
import { Dispatch, MutableRefObject, SetStateAction } from "react";
import { readDisplayEvent, type DisplayEvent, type RemoteDisplay } from "./displayProtocol";
import { ControllerPreferences, SmartMouseMode } from "./prefs";
import type { CursorImages, CursorSprite } from "./cursorImages";
import { VideoWatch } from "./videoWatch";
import { decodeBase64 } from "./base64.ts";

const viewOnlyControls = new Set([
  "stream.prefs", "stream.visibility", "keyframe.req", "capture.restart", "relay.ping", "audio.prefs",
  "file.cancel", "mic.stop", "abr.telemetry", "display.select", "display.list", "stream.promote",
]);

export function isViewOnlyControlMessage(message: string | Uint8Array): boolean {
  if (typeof message !== "string") return false;
  try {
    return viewOnlyControls.has(JSON.parse(message)?.type);
  } catch {
    return false;
  }
}

export interface ClipImageAssembly {
  id: string;
  hash: string;
  next: number;
  image: Uint8Array<ArrayBuffer>;
}

interface StreamControlPacket extends ControlMessages {
  type: string;
  enabled?: boolean;
  complete?: boolean;
  can_send_cad?: boolean;
  paste_id?: string;
  requested_chroma_444?: boolean;
  av1_fallback?: boolean;
  av1_overloaded?: boolean;
  remote_cursor_unavailable?: boolean;
  cursor_overlay?: boolean;
  visible?: boolean;
  chroma_444?: boolean;
  mic?: number;
  status?: string;
  quality?: string;
  fps_cap?: number;
  audio_failed?: boolean;
  capture_fps?: number;
  encode_fps?: number;
  send_fps?: number;
  target_kbps?: number;
  encoder_kbps?: number;
  video_send_kbps?: number;
  encode_p50_ms?: number;
  encode_p95_ms?: number;
  queue_p50_ms?: number;
  queue_p95_ms?: number;
  send_p50_ms?: number;
  send_p95_ms?: number;
  keyframe_count?: number;
  keyframe_avg_kb?: number;
  keyframe_max_kb?: number;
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
  displays?: RemoteDisplay[] | null;
  active_id?: number;
  degrees?: number;
  ok?: boolean;
  path?: string;
  name?: string;
  action?: string;
  width?: number;
  height?: number;
  restored?: boolean;
  i?: number;
  large?: number;
  small?: number;
  message?: string;
}

export interface StreamRates {
  capture?: number;
  encode?: number;
  send?: number;
  videoSendKbps?: number;
  encodeP50Ms?: number;
  encodeP95Ms?: number;
  queueP50Ms?: number;
  queueP95Ms?: number;
  sendP50Ms?: number;
  sendP95Ms?: number;
  keyframeCount?: number;
  keyframeAvgKB?: number;
  keyframeMaxKB?: number;
  audioFailed?: boolean;
  av1Overloaded?: boolean;
}

interface StreamControlContext {
  clipMode: string;
  viewOnlyRef: MutableRefObject<boolean>;
  autoClip: boolean;
  watchRef: MutableRefObject<VideoWatch>;
  pendingClipRef: MutableRefObject<string>;
  clipImgAsmRef: MutableRefObject<ClipImageAssembly | null>;
  cursorImages: CursorImages;
  videoRotationRef: MutableRefObject<number>;
  smartMouseRef: MutableRefObject<SmartMouseMode>;
  remoteCursorLockedRef: MutableRefObject<boolean>;
  reportRates: (rates: StreamRates) => void;
  setApplied: Dispatch<
    SetStateAction<{
      quality: ControllerPreferences["quality"] | null;
      fps: number;
      targetKbps?: number;
      encoderKbps?: number;
      bitrate: number;
    } | null>
  >;
  setHostPipeline: Dispatch<SetStateAction<string>>;
  setConnError: SetConnectionError;
  setConnState: Dispatch<SetStateAction<"connecting" | "connected" | "error">>;
  onDisplayEvent: (event: DisplayEvent) => void;
  setRemoteCursorShape: Dispatch<SetStateAction<string>>;
  setRemoteCursorCSS: (css: string, sprite?: CursorSprite) => void;
  onCursorOverlay: (active: boolean) => void;
  onCursorPosition: (visible: boolean, x?: number, y?: number) => void;
  setVideoRotation: Dispatch<SetStateAction<number>>;
  setCanReceive: Dispatch<SetStateAction<boolean>>;
  setRemoteCursorLocked: Dispatch<SetStateAction<boolean>>;
  receiveClipboard: (text: string) => Promise<void>;
  showToast: (msg: string, durationMs?: number) => void;
  applyPointerLock: (shouldLock: boolean, x?: unknown, y?: unknown) => Promise<void>;
  setCanSendCAD: (allowed: boolean) => void;
  onRemoteCursorUnavailable: () => void;
  onAV1Fallback: () => void;
  onChromaState: (requested: boolean, actual: boolean) => void;
  onPasteAck: (id: string, ok: boolean) => void;
  onGamepadRumble: (index: number, large: number, small: number) => void;
  onMicAck: (id: number, ok: boolean, reason?: string) => void;
  onPrivacyState: (enabled: boolean, complete: boolean, id?: string) => void;
  onTransferPacket?: (pkt: TransferPacket) => void;
}

export async function dispatchControlMessage(
  rawText: string,
  ctx: StreamControlContext,
): Promise<void> {
  try {
    const pkt = JSON.parse(rawText) as StreamControlPacket;
    if (ctx.viewOnlyRef.current && (pkt.type.startsWith("clipboard.") || pkt.type === "gp.rumble")) return;
    const displayEvent = readDisplayEvent(pkt);
    if (displayEvent) {
      ctx.onDisplayEvent(displayEvent);
      return;
    }
    if (pkt.error_code || pkt.message_code) localizeControl(pkt);
    if (pkt.type === "privacy.state" && typeof pkt.enabled === "boolean" && typeof pkt.complete === "boolean") {
      ctx.onPrivacyState(pkt.enabled, pkt.complete, pkt.id);
    } else if (pkt.type === "stream.metrics") {
      ctx.reportRates({
        capture: pkt.capture_fps,
        encode: pkt.encode_fps,
        send: pkt.send_fps,
        videoSendKbps: pkt.video_send_kbps,
        encodeP50Ms: pkt.encode_p50_ms,
        encodeP95Ms: pkt.encode_p95_ms,
        queueP50Ms: pkt.queue_p50_ms,
        queueP95Ms: pkt.queue_p95_ms,
        sendP50Ms: pkt.send_p50_ms,
        sendP95Ms: pkt.send_p95_ms,
        keyframeCount: pkt.keyframe_count,
        keyframeAvgKB: pkt.keyframe_avg_kb,
        keyframeMaxKB: pkt.keyframe_max_kb,
        audioFailed: pkt.audio_failed,
        av1Overloaded: pkt.av1_overloaded === true,
      });
    } else if (pkt.type === "stream.state") {
      ctx.setCanSendCAD(pkt.can_send_cad === true);
      if (pkt.pipeline && !pkt.error) {
        if (pkt.av1_fallback === true) ctx.onAV1Fallback();
        ctx.onCursorOverlay(pkt.cursor_overlay === true && !pkt.remote_cursor_unavailable && !ctx.viewOnlyRef.current);
        if (pkt.remote_cursor_unavailable === true) ctx.onRemoteCursorUnavailable();
      }
      if (pkt.pipeline && !pkt.error && typeof pkt.requested_chroma_444 === "boolean" && typeof pkt.chroma_444 === "boolean") {
        ctx.onChromaState(pkt.requested_chroma_444, pkt.chroma_444);
      }
      if (!pkt.fps_cap) ctx.reportRates({});
      const quality =
        pkt.quality === "eco" || pkt.quality === "balanced" || pkt.quality === "original"
          ? pkt.quality
          : null;
      const bitrate = pkt.bitrate_kbps || pkt.target_kbps;
      ctx.setApplied(
        pkt.fps_cap && pkt.fps_cap > 0 && bitrate && bitrate > 0
          ? { quality, fps: pkt.fps_cap, bitrate, targetKbps: pkt.target_kbps, encoderKbps: pkt.encoder_kbps }
          : null,
      );
      ctx.setHostPipeline(pkt.pipeline || "");
      ctx.watchRef.current.demandOnly = !!pkt.pipeline?.includes("ddagrab");
      ctx.watchRef.current.failed = !!pkt.error;
    } else if (pkt.type === "host.status" && pkt.status === "error" && pkt.error) {
      ctx.setApplied(null);
      ctx.setHostPipeline("");
      ctx.watchRef.current.failed = true;
      ctx.setConnError(tr("hostCaptureError", pkt.error), "video");
      ctx.setConnState("error");
    } else if (pkt.type === "host.status" && pkt.status === "ok" && pkt.error) {
      const short = pkt.error.split(" | ")[0].replace(/(?:@|\s+(?:上限 )?)\d+\s*fps$/i, "").trim();
      ctx.setHostPipeline(short);
    } else if (pkt.type === "cursor.shape" && typeof pkt.shape === "string") {
      ctx.setRemoteCursorShape(pkt.shape);
      if (pkt.shape !== "default") {
        ctx.cursorImages.invalidate();
        ctx.setRemoteCursorCSS("");
      }
    } else if (pkt.type === "cursor.position" && !ctx.viewOnlyRef.current && typeof pkt.visible === "boolean") {
      ctx.onCursorPosition(pkt.visible, pkt.x, pkt.y);
    } else if (pkt.type === "cursor.image") {
      ctx.cursorImages.show(pkt, ctx.setRemoteCursorCSS);
    } else if (pkt.type === "video.rotation") {
      const rawDeg = Number(pkt.degrees) || 0;
      const norm = ((rawDeg % 360) + 360) % 360;
      const deg = norm === 90 || norm === 180 || norm === 270 ? norm : 0;
      ctx.setVideoRotation(deg);
      ctx.videoRotationRef.current = deg;
    } else if (pkt.type === "clipboard.ack" && typeof pkt.paste_id === "string" && typeof pkt.ok === "boolean") {
      ctx.onPasteAck(pkt.paste_id, pkt.ok);
    } else if (pkt.type === "clipboard.text" && pkt.text) {
      if (ctx.clipMode === "off") return;
      ctx.clipImgAsmRef.current = null;
      ctx.pendingClipRef.current = pkt.text;
      ctx.setCanReceive(true);
      if (ctx.autoClip && document.hasFocus()) await ctx.receiveClipboard(pkt.text);
    } else if (pkt.type === "clipboard.image.start" && pkt.id && pkt.size && pkt.chunks) {
      if (ctx.clipMode !== "text_image" && ctx.clipMode !== "auto_focus") return;
      ctx.clipImgAsmRef.current = null;
      if (Number.isInteger(pkt.size) && pkt.size > 0 && pkt.size <= MAX_CLIP_IMAGE &&
          pkt.chunks === Math.ceil(pkt.size / CLIP_IMAGE_CHUNK) && pkt.hash && /^[a-f0-9]{64}$/.test(pkt.hash)) {
        ctx.clipImgAsmRef.current = { id: pkt.id, hash: pkt.hash, next: 0, image: new Uint8Array(pkt.size) };
      }
    } else if (pkt.type === "clipboard.image.chunk" && pkt.id && typeof pkt.index === "number" && pkt.data) {
      if (ctx.clipMode !== "text_image" && ctx.clipMode !== "auto_focus") return;
      const asm = ctx.clipImgAsmRef.current;
      if (!asm || asm.id !== pkt.id) return;
      try {
        const offset = asm.next * CLIP_IMAGE_CHUNK;
        const expected = Math.min(asm.image.length - offset, CLIP_IMAGE_CHUNK);
        if (pkt.index !== asm.next || pkt.data.length !== Math.ceil(expected / 3) * 4) {
          ctx.clipImgAsmRef.current = null;
          return;
        }
        const bytes = decodeBase64(pkt.data);
        if (bytes.length !== expected) {
          ctx.clipImgAsmRef.current = null;
          return;
        }
        asm.image.set(bytes, offset);
        asm.next++;
        if (offset + bytes.length !== asm.image.length) return;
        const hash = await clipboardDigest(asm.image);
        if (ctx.clipImgAsmRef.current !== asm || ctx.viewOnlyRef.current) return;
        ctx.clipImgAsmRef.current = null;
        if (hash !== asm.hash) return ctx.showToast(tr("clipboardImageCorrupt"));
        if (document.hasFocus() && navigator.clipboard?.write && typeof ClipboardItem !== "undefined") {
          const blob = new Blob([asm.image], { type: "image/png" });
          await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
          ctx.showToast(tr("remoteImageReceived"));
        }
      } catch {
        if (ctx.clipImgAsmRef.current === asm) ctx.clipImgAsmRef.current = null;
        ctx.showToast(tr("imagePermissionError"));
      }
    } else if (pkt.type === "file.ack" || pkt.type === "file.probe.res") {
      ctx.onTransferPacket?.(pkt);
    } else if (pkt.type === "mic.ack" && typeof pkt.mic === "number" && typeof pkt.ok === "boolean") {
      ctx.onMicAck(pkt.mic, pkt.ok, pkt.error);
    } else if (pkt.type === "system.power.ack") {
      ctx.showToast(pkt.ok ? tr("remotePowerActionSent", powerLabel(pkt.action || "")) : tr("powerActionFailed", pkt.error || ""), 3500);
    } else if (pkt.type === "gp.rumble" && typeof pkt.i === "number") {
      ctx.onGamepadRumble(pkt.i, pkt.large ?? 0, pkt.small ?? 0);
    } else if ((pkt.type === "gp.notice" || pkt.type === "shortcut.notice" || pkt.type === "input.notice") && pkt.message) {
      ctx.showToast(pkt.message, 5000);
    } else if (pkt.type === "cursor.state" && typeof pkt.locked === "boolean") {
      if (ctx.remoteCursorLockedRef.current === pkt.locked) return;
      ctx.setRemoteCursorLocked(pkt.locked);
      ctx.remoteCursorLockedRef.current = pkt.locked;
      if (!ctx.viewOnlyRef.current && ctx.smartMouseRef.current === "auto") {
        void ctx.applyPointerLock(pkt.locked, pkt.x, pkt.y);
      }
    }
  } catch {
    // ignore malformed control packets
  }
}
