import { sha256 } from "@noble/hashes/sha2";
import { bytesToHex } from "@noble/hashes/utils";
import { tr } from "../i18n/index.ts";

// The base64 payload plus the JSON envelope must fit in a 64 KiB DataChannel message.
export const CLIP_IMAGE_CHUNK = 36 * 1024;
export const MAX_CLIP_IMAGE = 4 * 1024 * 1024;

export async function clipboardDigest(bytes: Uint8Array<ArrayBuffer>): Promise<string> {
  return bytesToHex(crypto?.subtle
    ? new Uint8Array(await crypto.subtle.digest("SHA-256", bytes))
    : sha256(bytes));
}

export async function sendClipboardImagePayload(
  file: Blob,
  sendCtrl: (jsonText: string) => boolean,
  notify: (msg: string, durationMs?: number) => void,
  pasteId?: string,
): Promise<void> {
  try {
    let pngBlob = file;
    if (file.type !== "image/png") {
      const bmp = await createImageBitmap(file);
      const c = document.createElement("canvas");
      c.width = bmp.width;
      c.height = bmp.height;
      const ctx = c.getContext("2d");
      try {
        if (!ctx) throw new Error("canvas");
        ctx.drawImage(bmp, 0, 0);
      } finally {
        bmp.close();
      }
      const converted = await new Promise<Blob | null>((res) => c.toBlob(res, "image/png"));
      if (!converted) throw new Error("conversion");
      pngBlob = converted;
    }
    if (pngBlob.size === 0 || pngBlob.size > MAX_CLIP_IMAGE) throw new Error("size");
    const buf = new Uint8Array(await pngBlob.arrayBuffer());
    const chunkSize = CLIP_IMAGE_CHUNK;
    const chunks = Math.ceil(buf.length / chunkSize);
    const id = `img_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
    const hash = await clipboardDigest(buf);
    if (!sendCtrl(JSON.stringify({ type: "clipboard.image.start", id, hash, size: buf.length, chunks }))) {
      return notify(tr("controlChannelDisconnected"));
    }
    for (let i = 0; i < chunks; i++) {
      const slice = buf.subarray(i * chunkSize, Math.min((i + 1) * chunkSize, buf.length));
      let bin = "";
      for (let j = 0; j < slice.length; j += 8192) bin += String.fromCharCode(...slice.subarray(j, j + 8192));
      const paste_id = i === chunks - 1 ? pasteId : undefined;
      if (!sendCtrl(JSON.stringify({ type: "clipboard.image.chunk", id, index: i, data: btoa(bin), paste_id }))) {
        return notify(tr("controlChannelDisconnected"));
      }
    }
    if (!pasteId) notify(tr("localImageSent"), 2500);
  } catch {
    notify(tr("couldNotSendImage"), 2500);
  }
}

export async function captureStageScreenshot(
  src: HTMLCanvasElement | HTMLVideoElement | null,
  width: number,
  height: number,
  rotationDeg: number,
  deviceName: string,
  notify: (msg: string, durationMs?: number) => void,
): Promise<void> {
  if (!src || width <= 0 || height <= 0) {
    notify(tr("noVideoAvailableForAScreenshot"), 2000);
    return;
  }
  try {
    const swap = rotationDeg === 90 || rotationDeg === 270;
    const out = document.createElement("canvas");
    out.width = swap ? height : width;
    out.height = swap ? width : height;
    const ctx = out.getContext("2d");
    if (!ctx) throw new Error("canvas");
    ctx.translate(out.width / 2, out.height / 2);
    if (rotationDeg) ctx.rotate((rotationDeg * Math.PI) / 180);
    ctx.drawImage(src, -width / 2, -height / 2, width, height);
    const blob = await new Promise<Blob | null>(resolve => out.toBlob(resolve, "image/png"));
    if (!blob) throw new Error("PNG");
    const url = URL.createObjectURL(blob);
    window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
    const a = document.createElement("a");
    const pad = (n: number) => String(n).padStart(2, "0");
    const now = new Date();
    const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
    const safeName = (deviceName || "remote").replace(/[^a-zA-Z0-9\u4e00-\u9fa5_-]+/g, "_");
    a.href = url;
    a.download = `xdesk-${safeName}-${stamp}.png`;
    a.click();
    notify(tr("screenshotSaved"), 2000);
  } catch {
    notify(tr("screenshotFailed"), 2000);
  }
}
