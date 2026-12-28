import { RelayVideo, type VideoEvent } from "./wsRelayVideo";

let video: RelayVideo | undefined;
const notify = (event: VideoEvent) => self.postMessage(event);

self.onmessage = ({ data }: MessageEvent<{canvas: OffscreenCanvas; allowSoftwareAV1: boolean} | ArrayBuffer>) => {
  if (data instanceof ArrayBuffer) {
    video?.push(new Uint8Array(data));
    return;
  }
  try {
    video = new RelayVideo(data.canvas, notify, false, data.allowSoftwareAV1);
  } catch {
    notify("render.failed");
  }
};
