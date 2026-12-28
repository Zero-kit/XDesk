// DDAgrab suppresses duplicate frames. Only time out a static desktop if
// another packet has arrived but the decoder has not produced a picture.
export class VideoWatch {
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

  show(now: number) {
    const recovered = !this.shown || this.stage !== 0;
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
    return ["keyframe.req", "capture.restart", "reconnect"][this.stage++];
  }
}
