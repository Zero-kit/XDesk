import { tr } from "../i18n/index.ts";
export const MAX_TRANSFER_FILE_MB = 512;
export const MAX_TRANSFER_FILE_BYTES = MAX_TRANSFER_FILE_MB * 1024 * 1024;

export async function sendClipboardImagePayload(
  file: Blob,
  sendCtrl: (jsonText: string) => boolean,
  notify: (msg: string, durationMs?: number) => void,
): Promise<void> {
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
      hash = Array.from(new Uint8Array(digest))
        .map((b) => b.toString(16).padStart(2, "0"))
        .join("");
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
    notify(tr("localImageSent"), 2500);
  } catch {
    notify(tr("couldNotSendImage"), 2500);
  }
}

export function captureStageScreenshot(
  src: HTMLCanvasElement | HTMLVideoElement | null,
  width: number,
  height: number,
  rotationDeg: number,
  deviceName: string,
  notify: (msg: string, durationMs?: number) => void,
): void {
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
    if (!ctx) return;
    ctx.translate(out.width / 2, out.height / 2);
    if (rotationDeg) ctx.rotate((rotationDeg * Math.PI) / 180);
    ctx.drawImage(src, -width / 2, -height / 2, width, height);
    const url = out.toDataURL("image/png");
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
