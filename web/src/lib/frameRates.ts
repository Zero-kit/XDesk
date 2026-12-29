// Frame counters are cumulative within one RTP stream. A missing sample or
// counter reset breaks that stage's rate window, while an idle stage reports 0.
type VideoStats = Partial<RTCInboundRtpStreamStats>;
export type PresentationSource = "rendered" | "compositor" | "canvas";

function counter(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function rate(current: unknown, previous: unknown, seconds: number) {
  if (!counter(current) || !counter(previous) || current < previous || !(seconds > 0 && seconds <= 3)) return null;
  return Math.round((current - previous) / seconds);
}

export function rtcFrameRates(current: VideoStats, previous: VideoStats | undefined, dt: number,
                              presented?: number, previousPresented?: number) {
  if (current.id !== previous?.id || current.ssrc !== previous?.ssrc) previous = undefined;
  const seconds = previous && current.timestamp != null && previous.timestamp != null
    ? (current.timestamp - previous.timestamp) / 1000 : dt;
  const rendered = counter(current.framesRendered);
  const source: PresentationSource | undefined = rendered ? "rendered" : counter(presented) ? "compositor" : undefined;
  return {
    receivedFps: rate(current.framesReceived, previous?.framesReceived, seconds),
    decodedFps: rate(current.framesDecoded, previous?.framesDecoded, seconds),
    fps: rendered ? rate(current.framesRendered, previous?.framesRendered, seconds)
      : rate(presented, previous && !counter(previous.framesRendered) ? previousPresented : undefined, dt),
    presentationSource: source,
  };
}

// Read a single callback per stats interval. presentedFrames counts *all*
// submissions to the compositor, including frames between these callbacks.
export class CompositorCounter {
  private source?: HTMLVideoElement;
  private stream?: HTMLVideoElement["srcObject"];
  private pending?: number;
  private frames?: number;
  private generation = 0;

  read(video: HTMLVideoElement | null) {
    if (!video?.srcObject || typeof video.requestVideoFrameCallback !== "function") {
      this.clear();
      return;
    }
    if (this.source !== video || this.stream !== video.srcObject) {
      this.clear();
      this.source = video;
      this.stream = video.srcObject;
    }
    if (this.pending === undefined) {
      const generation = this.generation;
      this.pending = video.requestVideoFrameCallback((_, metadata) => {
        if (generation !== this.generation || video.srcObject !== this.stream) return;
        this.pending = undefined;
        this.frames = counter(metadata?.presentedFrames) ? metadata.presentedFrames : undefined;
      });
    }
    return this.frames;
  }

  clear() {
    ++this.generation;
    if (this.pending !== undefined) this.source?.cancelVideoFrameCallback?.(this.pending);
    this.source = this.stream = this.pending = this.frames = undefined;
  }
}
