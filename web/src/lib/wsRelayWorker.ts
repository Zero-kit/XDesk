import { RelayVideo, type VideoEvent } from "./wsRelayVideo";

let video: RelayVideo | undefined;
const notify = (event: VideoEvent) => self.postMessage(event);

self.onmessage = ({ data }: MessageEvent<{canvas: OffscreenCanvas; allowSoftwareAV1: boolean} | { capture: MessagePort } | ArrayBuffer>) => {
  if (data instanceof ArrayBuffer) {
    video?.push(new Uint8Array(data));
    return;
  }
  if ("capture" in data) {
    const frame = video?.captureFrame() ?? null;
    try {
      data.capture.postMessage(frame, frame ? [frame] : []);
    } finally {
      frame?.close();
      data.capture.close();
    }
    return;
  }
  try {
    video = new RelayVideo(data.canvas, notify, false, data.allowSoftwareAV1);
  } catch {
    notify("render.failed");
  }
};
