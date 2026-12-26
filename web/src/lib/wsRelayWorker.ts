import { RelayVideo, type VideoEvent } from "./wsRelayVideo";

let video: RelayVideo | undefined;
const notify = (event: VideoEvent) => self.postMessage(event);

self.onmessage = ({ data }: MessageEvent<OffscreenCanvas | ArrayBuffer>) => {
  if (data instanceof ArrayBuffer) {
    video?.push(new Uint8Array(data));
    return;
  }
  try {
    video = new RelayVideo(data, notify);
  } catch {
    notify("render.failed");
  }
};
