// DDAgrab suppresses duplicate frames. Only time out a static desktop if
// another packet has arrived but the decoder has not produced a picture.
export class VideoWatch {
  private readonly began: number;
  private recovering = false;

  constructor(startedAt = performance.now()) {
    this.began = startedAt;
  }

  firstFrameMs?: number;
  private last?: number;
  private stage = 0;
  private shown = false;
  private pending = false;
  demandOnly = false;
  failed = false;

  start(now: number) { this.last ??= now; }

  resume(now: number) {
    if (this.last !== undefined) this.last = now;
    this.stage = 0;
  }

  get awaitingFirstFrame() { return !this.shown; }

  get waitingForFrame() { return this.pending; }

  packet(now: number) {
    if (this.demandOnly && this.shown && !this.pending) this.last = now;
    this.pending = true;
  }

  // A WebRTC picture can precede the control channels. Keep the measured
  // first picture independent of the time the session becomes interactive.
  noteFrame(now: number) {
    this.firstFrameMs ??= Math.max(0, Math.round(now - this.began));
  }

  show(now: number) {
    this.noteFrame(now);
    const recovered = !this.shown || this.recovering;
    this.recovering = false;
    this.last = now;
    this.stage = 0;
    this.shown = true;
    this.pending = false;
    return recovered;
  }

  next(now: number) {
    if (this.failed || this.last === undefined || (this.demandOnly && this.shown && !this.pending)) return;
    const delays = [3000, 6000, 10000];
    if (this.stage >= delays.length || now - this.last < delays[this.stage]) return;
    this.recovering = true;
    return (["keyframe.req", "capture.restart", "reconnect"] as const)[this.stage++];
  }
}

// A relay without its first picture should try RTC after one unanswered
// keyframe request. Respect forced routes and prefer a local chroma fallback
// when packets have arrived but the decoder cannot present them.
export function videoRecovery(watch: VideoWatch, now: number, autoRelay: boolean,
  relayFirst: boolean, tryChromaFallback: () => boolean) {
  const action = watch.next(now);
  if (action === "capture.restart") {
    if (watch.waitingForFrame && tryChromaFallback()) return "chroma-fallback";
    if (watch.awaitingFirstFrame && relayFirst && autoRelay) return "try-rtc";
  }
  return action;
}

// Resolve once per peer. The caller checks transport and stream ownership.
export function waitForVideoFrame(video: HTMLVideoElement, ready: () => void) {
  if (typeof video.requestVideoFrameCallback === "function") {
    const id = video.requestVideoFrameCallback(ready);
    return () => video.cancelVideoFrameCallback?.(id);
  }
  const loaded = () => {
    if (!video.videoWidth || video.readyState < 2) return;
    cancel();
    ready();
  };
  const cancel = () => {
    video.removeEventListener("loadeddata", loaded);
    video.removeEventListener("playing", loaded);
  };
  video.addEventListener("loadeddata", loaded);
  video.addEventListener("playing", loaded);
  return cancel;
}
